package toolcatalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const buildCommandTimeout = 20 * time.Minute

// installBuild runs the manifest's fixed source-build recipe. It is only
// reachable when Options.SourceBuildEnabled is true and the architecture has
// no release artifact. The source archive is checksum-verified before
// extraction; the destination is only swapped in after the recipe succeeds, so
// a failed build leaves an existing install (or absence) untouched.
func (c *Catalog) installBuild(ctx context.Context, m Manifest, force bool) (Status, error) {
	b := m.Build
	if b == nil {
		return Status{}, fmt.Errorf("manifest has no build recipe")
	}
	if err := validateBuildSpec(b); err != nil {
		return Status{}, fmt.Errorf("%w: %s: build: %v", ErrInvalidManifest, m.Name, err)
	}
	destination, err := c.resolveDestination(b.Destination)
	if err != nil {
		return Status{}, err
	}
	info, statErr := os.Stat(destination)
	existed := statErr == nil
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return Status{}, statErr
	}
	if existed {
		if info.IsDir() != b.Directory {
			if !force {
				return Status{}, fmt.Errorf("构建目标已存在且类型与清单不一致: %s", destination)
			}
			if !b.Directory {
				return Status{}, fmt.Errorf("无法用文件覆盖已存在的目录: %s", destination)
			}
		}
		if !force {
			// No automatic rebuild/upgrade unless force is requested.
			return c.statusFor(ctx, m)
		}
	}
	data, err := c.buildSource(ctx, m)
	if err != nil {
		return Status{}, err
	}
	parent := filepath.Dir(destination)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return Status{}, fmt.Errorf("创建构建目录失败: %w", err)
	}
	if err := ensureParentWithinRoot(c.opts.InstallRoot, destination); err != nil {
		return Status{}, err
	}
	workRoot, err := os.MkdirTemp(parent, ".catalog-build-*")
	if err != nil {
		return Status{}, err
	}
	defer os.RemoveAll(workRoot)
	sourceDir := filepath.Join(workRoot, "source")
	if err := extractTree(b.Archive, data, sourceDir, b.StripComponents); err != nil {
		return Status{}, fmt.Errorf("解压 %s 源码失败: %w", m.Name, err)
	}
	installedSHA, capsWarning, err := c.runBuildRecipe(ctx, m, sourceDir, destination, workRoot)
	if err != nil {
		return Status{}, err
	}
	if err := c.installBuildCommand(b, destination); err != nil {
		return Status{}, err
	}
	state := installState{
		Name:            m.Name,
		Version:         m.Version,
		Source:          SourceSourceBuild,
		SHA256:          b.SHA256,
		InstalledSHA256: installedSHA,
		InstalledAt:     time.Now().UTC().Format(time.RFC3339),
	}
	if err := c.writeState(state); err != nil {
		return Status{}, fmt.Errorf("写入安装状态失败: %w", err)
	}
	st, err := c.statusFor(ctx, m)
	if err != nil {
		return Status{}, err
	}
	if capsWarning != "" {
		st.Detail = appendDetail(st.Detail, capsWarning)
	}
	return st, nil
}

func (c *Catalog) runBuildRecipe(ctx context.Context, m Manifest, sourceDir, destination, workRoot string) (string, string, error) {
	b := m.Build
	switch b.Recipe {
	case RecipeCopy, RecipeRuby:
		entry, err := safeJoin(sourceDir, b.Entry)
		if err != nil {
			return "", "", err
		}
		entryInfo, entryErr := os.Stat(entry)
		if entryErr != nil || entryInfo.IsDir() {
			return "", "", fmt.Errorf("源码树中缺少入口文件 %s", b.Entry)
		}
		if buildRequiresExecutable(b) && entryInfo.Mode()&0o111 == 0 {
			if err := os.Chmod(entry, entryInfo.Mode().Perm()|0o755); err != nil {
				return "", "", err
			}
		}
		capsWarning, err := applyCapabilities(entry, b.Capabilities)
		if err != nil {
			return "", "", err
		}
		if err := os.Chmod(sourceDir, 0o755); err != nil {
			return "", "", err
		}
		installedSHA, err := directorySHA256(sourceDir)
		if err != nil {
			return "", "", fmt.Errorf("计算构建目录哈希失败: %w", err)
		}
		if err := replaceDirectory(destination, sourceDir); err != nil {
			return "", "", fmt.Errorf("安装构建目录失败: %w", err)
		}
		return installedSHA, capsWarning, nil

	case RecipeGo:
		outPath := filepath.Join(workRoot, "artifact")
		pkg := strings.TrimSpace(b.Package)
		if pkg == "" {
			pkg = "."
		}
		// Fixed argv, no shell, no caller-controlled flags.
		if _, err := runCommand(ctx, sourceDir, buildCommandTimeout, nil, "go", "build", "-trimpath", "-o", outPath, pkg); err != nil {
			return "", "", fmt.Errorf("go build 失败: %w", err)
		}
		return c.installBuiltBinary(b, outPath, destination, workRoot)

	case RecipeAutotools:
		configure := filepath.Join(sourceDir, "configure")
		if info, statErr := os.Stat(configure); statErr != nil {
			if _, err := runCommand(ctx, sourceDir, buildCommandTimeout, nil, "autoreconf", "-fi"); err != nil {
				return "", "", fmt.Errorf("autoreconf 失败: %w", err)
			}
		} else if info.Mode()&0o111 == 0 {
			if err := os.Chmod(configure, info.Mode().Perm()|0o755); err != nil {
				return "", "", err
			}
		}
		prefix := filepath.Join(workRoot, "prefix")
		if err := os.MkdirAll(prefix, 0o755); err != nil {
			return "", "", err
		}
		configureArgs := append([]string{"--prefix", prefix}, b.ConfigureArgs...)
		if _, err := runCommand(ctx, sourceDir, buildCommandTimeout, nil, "./configure", configureArgs...); err != nil {
			return "", "", fmt.Errorf("configure 失败: %w", err)
		}
		jobs := runtime.NumCPU()
		if jobs < 1 {
			jobs = 1
		}
		if jobs > 4 {
			jobs = 4
		}
		makeArgs := append([]string{"-j" + strconv.Itoa(jobs)}, b.MakeArgs...)
		if _, err := runCommand(ctx, sourceDir, buildCommandTimeout, nil, "make", makeArgs...); err != nil {
			return "", "", fmt.Errorf("make 失败: %w", err)
		}
		built, err := safeJoin(sourceDir, b.BuiltBinary)
		if err != nil {
			return "", "", err
		}
		builtInfo, statErr := os.Stat(built)
		if statErr != nil || builtInfo.IsDir() {
			return "", "", fmt.Errorf("构建完成但未找到产物 %s", b.BuiltBinary)
		}
		return c.installBuiltBinary(b, built, destination, workRoot)

	default:
		return "", "", fmt.Errorf("不支持的源码构建配方: %s", b.Recipe)
	}
}

// installBuiltBinary stages a compiled binary as either destination/entry (for
// directory builds) or the destination file, applying capabilities before the
// final atomic swap.
func (c *Catalog) installBuiltBinary(b *BuildSpec, builtPath, destination, workRoot string) (string, string, error) {
	raw, err := os.ReadFile(builtPath)
	if err != nil {
		return "", "", fmt.Errorf("读取构建产物失败: %w", err)
	}
	if b.Directory {
		stageDir, err := os.MkdirTemp(workRoot, "stage-*")
		if err != nil {
			return "", "", err
		}
		target, err := safeJoin(stageDir, b.Entry)
		if err != nil {
			return "", "", err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return "", "", err
		}
		if err := os.WriteFile(target, raw, 0o755); err != nil {
			return "", "", err
		}
		if err := os.Chmod(target, 0o755); err != nil {
			return "", "", err
		}
		capsWarning, err := applyCapabilities(target, b.Capabilities)
		if err != nil {
			return "", "", err
		}
		if err := os.Chmod(stageDir, 0o755); err != nil {
			return "", "", err
		}
		installedSHA, err := directorySHA256(stageDir)
		if err != nil {
			return "", "", fmt.Errorf("计算构建目录哈希失败: %w", err)
		}
		if err := replaceDirectory(destination, stageDir); err != nil {
			return "", "", fmt.Errorf("安装构建目录失败: %w", err)
		}
		return installedSHA, capsWarning, nil
	}
	sum := sha256.Sum256(raw)
	installedSHA := hex.EncodeToString(sum[:])
	parent := filepath.Dir(destination)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", "", err
	}
	temp, err := os.CreateTemp(parent, ".catalog-stage-*")
	if err != nil {
		return "", "", err
	}
	tempName := temp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tempName)
		}
	}()
	if _, err := temp.Write(raw); err != nil {
		_ = temp.Close()
		return "", "", err
	}
	if err := temp.Chmod(0o755); err != nil {
		_ = temp.Close()
		return "", "", err
	}
	if err := temp.Close(); err != nil {
		return "", "", err
	}
	capsWarning, err := applyCapabilities(tempName, b.Capabilities)
	if err != nil {
		return "", "", err
	}
	if err := os.Rename(tempName, destination); err != nil {
		return "", "", fmt.Errorf("写入构建产物失败: %w", err)
	}
	cleanup = false
	return installedSHA, capsWarning, nil
}

// installBuildCommand writes <installRoot>/bin/<command> when the manifest asks
// for a command wrapper. exec wrappers exec the target directly; python
// wrappers run it with the shared Python (GHOUL_PYTHON when set by the agent
// runtime, otherwise python3) and put the destination on PYTHONPATH.
func (c *Catalog) installBuildCommand(b *BuildSpec, destination string) error {
	command := strings.TrimSpace(b.Command)
	if command == "" {
		return nil
	}
	target := destination
	if b.Directory {
		var err error
		target, err = safeJoin(destination, b.CommandTarget)
		if err != nil {
			return err
		}
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		return fmt.Errorf("命令目标不存在: %s", target)
	}
	binDir := filepath.Join(c.opts.InstallRoot, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	var script string
	switch strings.ToLower(strings.TrimSpace(b.CommandMode)) {
	case "", CommandModeExec:
		script = "#!/bin/sh\nexec " + shellQuote(target) + " \"$@\"\n"
	case CommandModePython:
		lines := []string{
			"#!/bin/sh",
			"if [ -n \"$GHOUL_PYTHON\" ]; then",
			"  PY=\"$GHOUL_PYTHON\"",
			"else",
			"  PY=\"python3\"",
			"fi",
			"if [ -n \"$PYTHONPATH\" ]; then",
			"  PYTHONPATH=" + shellQuote(destination) + ":\"$PYTHONPATH\"",
			"else",
			"  PYTHONPATH=" + shellQuote(destination),
			"fi",
			"export PYTHONPATH",
			"exec \"$PY\" " + shellQuote(target) + " \"$@\"",
			"",
		}
		script = strings.Join(lines, "\n")
	default:
		return fmt.Errorf("不支持的源码工具命令模式: %s", b.CommandMode)
	}
	return atomicWriteFile(filepath.Join(binDir, command), []byte(script), 0o755)
}

// buildSource returns the verified source archive bytes, reusing a valid cache
// entry when present. A cache entry that exists but fails checksum verification
// is an error (never silently redownloaded), so local corruption is visible.
func (c *Catalog) buildSource(ctx context.Context, m Manifest) ([]byte, error) {
	b := m.Build
	if c.opts.CacheDir != "" {
		data, err := c.readSourceCache(b)
		if err == nil {
			return data, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("读取源码缓存失败: %w", err)
		}
	}
	data, err := c.downloadBytes(ctx, b.URL, b.SHA256, "下载 "+m.Name+" 源码")
	if err != nil {
		return nil, err
	}
	if c.opts.CacheDir != "" {
		// Cache writes are best effort: a cache permission problem should not
		// fail an otherwise valid build.
		_ = c.writeSourceCache(b, data)
	}
	return data, nil
}

func (c *Catalog) sourceCachePath(b *BuildSpec) string {
	ext := ".tar.gz"
	if b.Archive == ArchiveZip {
		ext = ".zip"
	}
	return filepath.Join(c.opts.CacheDir, strings.ToLower(b.SHA256)+ext)
}

func (c *Catalog) readSourceCache(b *BuildSpec) ([]byte, error) {
	cachePath := c.sourceCachePath(b)
	info, err := os.Stat(cachePath)
	if err != nil {
		return nil, err
	}
	if info.IsDir() || info.Size() > maxArtifactBytes {
		return nil, fmt.Errorf("源码缓存文件无效: %s", cachePath)
	}
	data, err := os.ReadFile(cachePath)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), b.SHA256) {
		return nil, fmt.Errorf("源码缓存 SHA256 与清单不一致: %s", cachePath)
	}
	return data, nil
}

func (c *Catalog) writeSourceCache(b *BuildSpec, data []byte) error {
	if err := os.MkdirAll(c.opts.CacheDir, 0o700); err != nil {
		return err
	}
	return atomicWriteFile(c.sourceCachePath(b), data, 0o600)
}

package toolcatalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultDownloadTimeout = 5 * time.Minute
	maxDownloadRedirects   = 10
	defaultVerifyArg       = "--help"
)

// verifyTimeout bounds the health-check command. It is a variable so tests can
// exercise the timeout path without sleeping for the production budget.
var verifyTimeout = 15 * time.Second

// Options configures a Catalog. StateDir/CacheDir default to paths derived
// from InstallRoot when omitted; the HTTP layer always sets them explicitly.
type Options struct {
	CatalogDir         string
	InstallRoot        string
	StateDir           string
	CacheDir           string
	SourceBuildEnabled bool
	HTTPClient         *http.Client
}

// Catalog is a manifest directory plus the filesystem locations it installs
// into. It holds no mutable state of its own; every call reloads manifests so
// edits on disk take effect without a restart.
type Catalog struct {
	opts   Options
	client *http.Client
}

// New builds a Catalog. The HTTP client always enforces a five-minute timeout
// and HTTPS-only redirects (loopback HTTP excepted); a supplied client is
// cloned and has its redirect policy wrapped, never used as-is.
func New(opts Options) *Catalog {
	opts.CatalogDir = strings.TrimSpace(opts.CatalogDir)
	opts.InstallRoot = strings.TrimSpace(opts.InstallRoot)
	opts.StateDir = strings.TrimSpace(opts.StateDir)
	opts.CacheDir = strings.TrimSpace(opts.CacheDir)
	if opts.StateDir == "" && opts.InstallRoot != "" {
		opts.StateDir = filepath.Join(opts.InstallRoot, ".catalog")
	}
	if opts.CacheDir == "" && opts.InstallRoot != "" {
		opts.CacheDir = filepath.Join(filepath.Dir(opts.InstallRoot), "tool-catalog-cache")
	}
	return &Catalog{opts: opts, client: newDownloadClient(opts.HTTPClient)}
}

func newDownloadClient(base *http.Client) *http.Client {
	client := &http.Client{Timeout: defaultDownloadTimeout}
	if base != nil {
		clone := *base
		client = &clone
		if client.Timeout == 0 {
			client.Timeout = defaultDownloadTimeout
		}
	}
	previous := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxDownloadRedirects {
			return fmt.Errorf("too many redirects (max %d)", maxDownloadRedirects)
		}
		if !allowedDownloadURL(req.URL) {
			return fmt.Errorf("download redirect must stay on HTTPS (loopback HTTP allowed)")
		}
		if previous != nil {
			return previous(req, via)
		}
		return nil
	}
	return client
}

// CatalogDir returns the configured manifest directory.
func (c *Catalog) CatalogDir() string { return c.opts.CatalogDir }

// InstallRoot returns the configured install root.
func (c *Catalog) InstallRoot() string { return c.opts.InstallRoot }

// SourceBuildEnabled reports whether the build fallback is enabled.
func (c *Catalog) SourceBuildEnabled() bool { return c.opts.SourceBuildEnabled }

func (c *Catalog) manifest(name string) (Manifest, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Manifest{}, fmt.Errorf("tool name is required")
	}
	manifests, err := LoadManifests(c.opts.CatalogDir)
	if err != nil {
		return Manifest{}, err
	}
	return findManifest(manifests, name)
}

func (c *Catalog) baseStatus(m Manifest) Status {
	return Status{
		Name:         m.Name,
		Version:      m.Version,
		Description:  m.Description,
		License:      m.License,
		Architecture: CurrentArchitecture(),
		Source:       SourceArtifact,
	}
}

// List returns one Status per manifest, sorted by name. Manifest loading
// errors fail the whole list; per-tool inspection errors are reported as
// state "error" so one broken install target does not hide the rest.
func (c *Catalog) List(ctx context.Context) ([]Status, error) {
	manifests, err := LoadManifests(c.opts.CatalogDir)
	if err != nil {
		return nil, err
	}
	items := make([]Status, 0, len(manifests))
	for _, m := range manifests {
		st, statusErr := c.statusFor(ctx, m)
		if statusErr != nil {
			st = c.baseStatus(m)
			st.State = StateError
			st.Detail = statusErr.Error()
		}
		items = append(items, st)
	}
	return items, nil
}

// Status inspects one tool. Unknown names return an error wrapping ErrNotFound.
func (c *Catalog) Status(ctx context.Context, name string) (Status, error) {
	m, err := c.manifest(name)
	if err != nil {
		return Status{}, err
	}
	return c.statusFor(ctx, m)
}

// Install downloads a pinned release artifact, or runs the manifest's source
// build when no artifact exists for this architecture and source builds are
// enabled. It never upgrades an existing install unless force is true.
func (c *Catalog) Install(ctx context.Context, name string, force bool) (Status, error) {
	m, err := c.manifest(name)
	if err != nil {
		return Status{}, err
	}
	if c.opts.InstallRoot == "" {
		return Status{}, fmt.Errorf("install root is not configured")
	}
	arch := CurrentArchitecture()
	if art, ok := m.Artifacts[arch]; ok {
		return c.installArtifact(ctx, m, art, force)
	}
	if m.Build != nil {
		if !c.opts.SourceBuildEnabled {
			return Status{}, fmt.Errorf("%w: %s has no release artifact for %s; enable source builds (GHOUL_TOOL_CATALOG_SOURCE_BUILD=on) to build it", ErrBuildDisabled, m.Name, arch)
		}
		return c.installBuild(ctx, m, force)
	}
	return Status{}, fmt.Errorf("%w: %s has no release artifact for %s", ErrUnsupported, m.Name, arch)
}

// Verify checks an installed tool: it hashes the installed file/tree against
// the install record (or the pinned artifact for direct files), confirms the
// entry is executable when required, and runs verify_args (default --help)
// with a short timeout. It never downloads or modifies anything.
func (c *Catalog) Verify(ctx context.Context, name string) (Status, error) {
	m, err := c.manifest(name)
	if err != nil {
		return Status{}, err
	}
	st, err := c.statusFor(ctx, m)
	if err != nil {
		return Status{}, err
	}
	if !st.Installed {
		return st, nil
	}
	arch := CurrentArchitecture()
	if art, ok := m.Artifacts[arch]; ok {
		return c.verifyArtifact(ctx, m, art, st)
	}
	if m.Build != nil {
		return c.verifyBuild(ctx, m, m.Build, st)
	}
	return st, nil
}

func (c *Catalog) statusFor(ctx context.Context, m Manifest) (Status, error) {
	if c.opts.InstallRoot == "" {
		return Status{}, fmt.Errorf("install root is not configured")
	}
	arch := CurrentArchitecture()
	if art, ok := m.Artifacts[arch]; ok {
		st := c.baseStatus(m)
		st.Source = SourceArtifact
		st.Installable = true
		st.SHA256 = art.SHA256
		return c.statusForArtifact(m, art, st)
	}
	if m.Build != nil {
		st := c.baseStatus(m)
		st.Source = SourceSourceBuild
		st.SHA256 = m.Build.SHA256
		return c.statusForBuild(m, m.Build, st)
	}
	st := c.baseStatus(m)
	st.Installable = false
	st.State = StateUnsupported
	st.Detail = fmt.Sprintf("当前架构 %s 没有可用的 Release 产物", arch)
	return st, nil
}

func (c *Catalog) statusForArtifact(m Manifest, art Artifact, st Status) (Status, error) {
	destination, err := c.resolveDestination(art.Destination)
	if err != nil {
		return st, err
	}
	mode, err := parseMode(art.Mode)
	if err != nil {
		return st, err
	}
	dataOnly := !art.Directory && !modeHasExec(mode)
	info, statErr := os.Stat(destination)
	if statErr != nil {
		if errors.Is(statErr, fs.ErrNotExist) {
			st.State = StateMissing
			st.Detail = "尚未安装"
			return st, nil
		}
		return st, statErr
	}
	if info.IsDir() != art.Directory {
		return st, fmt.Errorf("安装目标类型与清单不一致: %s", destination)
	}
	st.Installed = true
	executablePath := destination
	executableMode := info.Mode()
	if art.Directory {
		entry, err := safeJoin(destination, art.Entry)
		if err != nil {
			return st, err
		}
		entryInfo, entryErr := os.Stat(entry)
		if entryErr != nil {
			if errors.Is(entryErr, fs.ErrNotExist) {
				st.State = StateMissing
				st.Detail = "安装目录存在但入口文件缺失"
				return st, nil
			}
			return st, entryErr
		}
		if entryInfo.IsDir() {
			return st, fmt.Errorf("安装入口不是文件: %s", entry)
		}
		executablePath = entry
		executableMode = entryInfo.Mode()
	}
	executableOK := modeHasExec(executableMode)
	if executableOK {
		st.Executable = executablePath
	}
	state, stateErr := c.readState(m.Name)
	if stateErr != nil && !errors.Is(stateErr, fs.ErrNotExist) {
		return st, stateErr
	}
	if stateErr == nil {
		st.InstalledVersion = state.Version
	}
	switch {
	case !dataOnly && !executableOK:
		st.State = StateNotExecutable
		st.Detail = "文件存在但无可执行权限"
	case stateErr == nil && state.Version != "" && state.Version != m.Version:
		st.State = StateUpdateRequired
		st.Detail = fmt.Sprintf("已安装版本 %s 与清单版本 %s 不一致", state.Version, m.Version)
	case stateErr == nil && state.Source != "" && state.Source != SourceArtifact:
		st.State = StateUpdateRequired
		st.Detail = "安装来源与清单不一致"
	case stateErr == nil && state.SHA256 != "" && !strings.EqualFold(state.SHA256, art.SHA256):
		st.State = StateUpdateRequired
		st.Detail = "安装记录的产物哈希与清单不一致"
	default:
		st.State = StateInstalled
		if dataOnly {
			st.Detail = "数据文件已安装"
		} else {
			st.Detail = "工具已安装"
		}
	}
	return st, nil
}

func (c *Catalog) statusForBuild(m Manifest, b *BuildSpec, st Status) (Status, error) {
	destination, err := c.resolveDestination(b.Destination)
	if err != nil {
		return st, err
	}
	enabled := c.opts.SourceBuildEnabled
	st.Installable = enabled
	info, statErr := os.Stat(destination)
	if statErr != nil {
		if errors.Is(statErr, fs.ErrNotExist) {
			if !enabled {
				st.State = StateDisabled
				st.Detail = "源码构建未启用，且当前架构没有可用的 Release 产物"
				return st, nil
			}
			st.State = StateMissing
			st.Detail = "尚未构建"
			return st, nil
		}
		return st, statErr
	}
	if info.IsDir() != b.Directory {
		return st, fmt.Errorf("构建目标类型与清单不一致: %s", destination)
	}
	st.Installed = true
	requireExec := buildRequiresExecutable(b)
	target := destination
	targetMode := info.Mode()
	if b.Directory {
		entry, err := safeJoin(destination, b.Entry)
		if err != nil {
			return st, err
		}
		entryInfo, entryErr := os.Stat(entry)
		if entryErr != nil {
			if errors.Is(entryErr, fs.ErrNotExist) {
				st.State = StateMissing
				st.Detail = "构建产物入口文件缺失"
				return st, nil
			}
			return st, entryErr
		}
		if entryInfo.IsDir() {
			return st, fmt.Errorf("构建产物入口不是文件: %s", entry)
		}
		target = entry
		targetMode = entryInfo.Mode()
	}
	executableOK := modeHasExec(targetMode)
	wrapper := ""
	if b.Command != "" {
		candidate := filepath.Join(c.opts.InstallRoot, "bin", b.Command)
		if wi, werr := os.Stat(candidate); werr == nil && !wi.IsDir() {
			wrapper = candidate
		}
	}
	if requireExec && !executableOK {
		st.State = StateNotExecutable
		st.Detail = "构建产物入口不可执行"
	} else {
		st.State = StateInstalled
		st.Detail = "源码构建产物已安装"
	}
	if wrapper != "" {
		st.Executable = wrapper
	} else if executableOK {
		st.Executable = target
	}
	state, stateErr := c.readState(m.Name)
	if stateErr != nil && !errors.Is(stateErr, fs.ErrNotExist) {
		return st, stateErr
	}
	if stateErr == nil {
		st.InstalledVersion = state.Version
	}
	if st.State != StateNotExecutable {
		switch {
		case stateErr == nil && state.Version != "" && state.Version != m.Version:
			st.State = StateUpdateRequired
			st.Detail = fmt.Sprintf("已构建版本 %s 与清单版本 %s 不一致", state.Version, m.Version)
		case stateErr == nil && state.Source != "" && state.Source != SourceSourceBuild:
			st.State = StateUpdateRequired
			st.Detail = "安装来源与清单不一致"
		case stateErr == nil && state.SHA256 != "" && !strings.EqualFold(state.SHA256, b.SHA256):
			st.State = StateUpdateRequired
			st.Detail = "构建记录的源码哈希与清单不一致"
		}
	}
	if !enabled {
		st.Installable = false
		st.Detail = appendDetail(st.Detail, "源码构建当前未启用")
	}
	return st, nil
}

func (c *Catalog) verifyArtifact(ctx context.Context, m Manifest, art Artifact, st Status) (Status, error) {
	destination, err := c.resolveDestination(art.Destination)
	if err != nil {
		return st, err
	}
	mode, err := parseMode(art.Mode)
	if err != nil {
		return st, err
	}
	dataOnly := !art.Directory && !modeHasExec(mode)
	target := destination
	if art.Directory {
		target, err = safeJoin(destination, art.Entry)
		if err != nil {
			return st, err
		}
	}
	actual, err := installedPathSHA(art.Directory, destination)
	if err != nil {
		return st, fmt.Errorf("计算已安装内容哈希失败: %w", err)
	}
	state, stateErr := c.readState(m.Name)
	if stateErr != nil && !errors.Is(stateErr, fs.ErrNotExist) {
		return st, stateErr
	}
	expected := ""
	if stateErr == nil && strings.TrimSpace(state.InstalledSHA256) != "" {
		expected = state.InstalledSHA256
	} else if !art.Directory && art.Archive == ArchiveNone {
		expected = art.SHA256
	}
	if expected != "" && !strings.EqualFold(actual, expected) {
		st.State = StateChecksumMismatch
		st.Detail = "已安装内容的 SHA256 与安装记录不一致（文件可能被篡改）"
		return st, nil
	}
	hashChecked := expected != ""
	if dataOnly {
		if st.State == StateInstalled || st.State == StateUpdateRequired {
			if hashChecked {
				st.Detail = appendDetail(st.Detail, "SHA256 校验通过")
			} else {
				st.Detail = appendDetail(st.Detail, "缺少安装记录，仅检查了文件存在性")
			}
		}
		return st, nil
	}
	if st.State == StateNotExecutable {
		return st, nil
	}
	executable := target
	if st.Executable != "" {
		executable = st.Executable
	}
	args := manifestVerifyArgs(m.VerifyArgs)
	if _, err := c.runVerify(ctx, executable, args); err != nil {
		st.State = StateVerifyFailed
		st.Detail = "健康检查失败: " + truncateText(err.Error(), 500)
		return st, nil
	}
	if st.State == StateUpdateRequired {
		st.Detail = appendDetail(st.Detail, "健康检查通过")
		return st, nil
	}
	st.State = StateInstalled
	if hashChecked {
		st.Detail = "SHA256 与健康检查通过"
	} else {
		st.Detail = "健康检查通过"
	}
	return st, nil
}

func (c *Catalog) verifyBuild(ctx context.Context, m Manifest, b *BuildSpec, st Status) (Status, error) {
	destination, err := c.resolveDestination(b.Destination)
	if err != nil {
		return st, err
	}
	actual, err := installedPathSHA(b.Directory, destination)
	if err != nil {
		return st, fmt.Errorf("计算构建产物哈希失败: %w", err)
	}
	state, stateErr := c.readState(m.Name)
	if stateErr != nil && !errors.Is(stateErr, fs.ErrNotExist) {
		return st, stateErr
	}
	if stateErr == nil && strings.TrimSpace(state.InstalledSHA256) != "" && !strings.EqualFold(actual, state.InstalledSHA256) {
		st.State = StateChecksumMismatch
		st.Detail = "构建产物的 SHA256 与安装记录不一致（文件可能被篡改）"
		return st, nil
	}
	if st.State == StateNotExecutable {
		return st, nil
	}
	executable := st.Executable
	if executable == "" {
		// A copied tree without a runnable entry or command wrapper has no
		// health command to run; the hash/existence check is the verification.
		if st.State == StateUpdateRequired {
			return st, nil
		}
		st.State = StateInstalled
		if stateErr == nil && strings.TrimSpace(state.InstalledSHA256) != "" {
			st.Detail = appendDetail(st.Detail, "SHA256 校验通过")
		}
		return st, nil
	}
	args := manifestVerifyArgs(m.VerifyArgs)
	if _, err := c.runVerify(ctx, executable, args); err != nil {
		st.State = StateVerifyFailed
		st.Detail = "健康检查失败: " + truncateText(err.Error(), 500)
		return st, nil
	}
	if st.State == StateUpdateRequired {
		st.Detail = appendDetail(st.Detail, "健康检查通过")
		return st, nil
	}
	st.State = StateInstalled
	st.Detail = "构建产物 SHA256 与健康检查通过"
	return st, nil
}

func (c *Catalog) runVerify(ctx context.Context, executable string, args []string) (string, error) {
	if strings.TrimSpace(executable) == "" {
		return "", fmt.Errorf("no executable to verify")
	}
	var home string
	var err error
	if c.opts.StateDir != "" {
		if mkErr := os.MkdirAll(c.opts.StateDir, 0o700); mkErr == nil {
			home, err = os.MkdirTemp(c.opts.StateDir, ".verify-*")
		} else {
			err = mkErr
		}
	} else {
		home, err = os.MkdirTemp("", "ghoul-verify-*")
	}
	if err != nil {
		return "", fmt.Errorf("create verify sandbox: %w", err)
	}
	defer os.RemoveAll(home)
	for _, sub := range []string{"config", "cache", "tmp"} {
		if err := os.MkdirAll(filepath.Join(home, sub), 0o700); err != nil {
			return "", err
		}
	}
	// Run health checks with a throwaway HOME/TMPDIR and working directory so a
	// tool's version query cannot read or write the operator's real config or
	// the server's working directory (some ProjectDiscovery tools create temp
	// files under HOME while parsing flags).
	env := append(os.Environ(),
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, "config"),
		"XDG_CACHE_HOME="+filepath.Join(home, "cache"),
		"TMPDIR="+filepath.Join(home, "tmp"),
	)
	text, err := runCommand(ctx, home, verifyTimeout, env, executable, args...)
	if err != nil {
		return text, err
	}
	return text, nil
}

func (c *Catalog) installArtifact(ctx context.Context, m Manifest, art Artifact, force bool) (Status, error) {
	destination, err := c.resolveDestination(art.Destination)
	if err != nil {
		return Status{}, err
	}
	mode, err := parseMode(art.Mode)
	if err != nil {
		return Status{}, err
	}
	info, statErr := os.Stat(destination)
	existed := statErr == nil
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return Status{}, statErr
	}
	if existed {
		if info.IsDir() != art.Directory {
			if !force {
				return Status{}, fmt.Errorf("安装目标已存在且类型与清单不一致: %s", destination)
			}
			if !art.Directory {
				return Status{}, fmt.Errorf("无法用文件覆盖已存在的目录: %s", destination)
			}
		}
		if !force {
			// No automatic upgrade: an existing install is returned as-is, with
			// state update_required when the manifest moved on.
			return c.statusFor(ctx, m)
		}
	}
	// Download and checksum happen before any filesystem mutation, so a bad
	// download or tampered payload never leaves partial files behind.
	data, err := c.downloadBytes(ctx, art.URL, art.SHA256, "下载 "+m.Name)
	if err != nil {
		return Status{}, err
	}
	parent := filepath.Dir(destination)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return Status{}, fmt.Errorf("创建安装目录失败: %w", err)
	}
	if err := ensureParentWithinRoot(c.opts.InstallRoot, destination); err != nil {
		return Status{}, err
	}
	var installedSHA string
	var capsWarning string
	if art.Directory {
		stageDir, err := os.MkdirTemp(parent, ".catalog-stage-*")
		if err != nil {
			return Status{}, err
		}
		defer os.RemoveAll(stageDir)
		if err := extractTree(art.Archive, data, stageDir, art.StripComponents); err != nil {
			return Status{}, fmt.Errorf("解压 %s 归档失败: %w", m.Name, err)
		}
		entry, err := safeJoin(stageDir, art.Entry)
		if err != nil {
			return Status{}, err
		}
		entryInfo, entryErr := os.Stat(entry)
		if entryErr != nil || entryInfo.IsDir() {
			return Status{}, fmt.Errorf("归档中缺少入口文件 %s", art.Entry)
		}
		if entryInfo.Mode()&0o111 == 0 {
			if err := os.Chmod(entry, entryInfo.Mode().Perm()|0o755); err != nil {
				return Status{}, err
			}
		}
		capsWarning, err = applyCapabilities(entry, art.Capabilities)
		if err != nil {
			return Status{}, err
		}
		if err := os.Chmod(stageDir, 0o755); err != nil {
			return Status{}, err
		}
		installedSHA, err = directorySHA256(stageDir)
		if err != nil {
			return Status{}, fmt.Errorf("计算安装目录哈希失败: %w", err)
		}
		if err := replaceDirectory(destination, stageDir); err != nil {
			return Status{}, fmt.Errorf("安装目录替换失败: %w", err)
		}
	} else {
		content, err := extractSingle(art, data)
		if err != nil {
			return Status{}, fmt.Errorf("处理 %s 归档失败: %w", m.Name, err)
		}
		sum := sha256.Sum256(content)
		installedSHA = hex.EncodeToString(sum[:])
		temp, err := os.CreateTemp(parent, ".catalog-stage-*")
		if err != nil {
			return Status{}, err
		}
		tempName := temp.Name()
		cleanup := true
		defer func() {
			if cleanup {
				_ = os.Remove(tempName)
			}
		}()
		if _, err := temp.Write(content); err != nil {
			_ = temp.Close()
			return Status{}, err
		}
		if err := temp.Chmod(mode); err != nil {
			_ = temp.Close()
			return Status{}, err
		}
		if err := temp.Close(); err != nil {
			return Status{}, err
		}
		capsWarning, err = applyCapabilities(tempName, art.Capabilities)
		if err != nil {
			return Status{}, err
		}
		if err := os.Rename(tempName, destination); err != nil {
			return Status{}, fmt.Errorf("写入安装目标失败: %w", err)
		}
		cleanup = false
	}
	state := installState{
		Name:            m.Name,
		Version:         m.Version,
		Source:          SourceArtifact,
		SHA256:          art.SHA256,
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

func (c *Catalog) resolveDestination(relative string) (string, error) {
	root := strings.TrimSpace(c.opts.InstallRoot)
	if root == "" {
		return "", fmt.Errorf("install root is not configured")
	}
	relative = strings.TrimSpace(relative)
	if relative == "" || filepath.IsAbs(relative) {
		return "", fmt.Errorf("install destination must be a relative path")
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	destination, err := filepath.Abs(filepath.Join(rootAbs, filepath.FromSlash(relative)))
	if err != nil {
		return "", err
	}
	if destination == rootAbs || !pathWithin(rootAbs, destination) {
		return "", fmt.Errorf("install destination escapes the install root")
	}
	return destination, nil
}

// safeJoin joins a validated slash-relative path onto base and re-checks that
// the result stays strictly below base.
func safeJoin(base, relSlash string) (string, error) {
	target := filepath.Join(base, filepath.FromSlash(relSlash))
	if target == base || !pathWithin(base, target) {
		return "", fmt.Errorf("path %q escapes its base directory", relSlash)
	}
	return target, nil
}

func installedPathSHA(directory bool, destination string) (string, error) {
	if directory {
		return directorySHA256(destination)
	}
	return fileSHA256(destination)
}

func modeHasExec(mode os.FileMode) bool {
	return mode&0o111 != 0
}

func buildRequiresExecutable(b *BuildSpec) bool {
	if !b.Directory {
		return true
	}
	if b.RequireExecutable {
		return true
	}
	if strings.TrimSpace(b.Command) == "" {
		return false
	}
	return strings.ToLower(strings.TrimSpace(b.CommandMode)) != CommandModePython
}

func manifestVerifyArgs(args []string) []string {
	if len(args) == 0 {
		return []string{defaultVerifyArg}
	}
	out := make([]string, len(args))
	copy(out, args)
	return out
}

func truncateText(text string, max int) string {
	text = strings.TrimSpace(text)
	if max <= 0 || len(text) <= max {
		return text
	}
	cut := len(text) - max
	for cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut++
	}
	return "…" + text[cut:]
}

// installState is the JSON record written to <StateDir>/<name>.json after a
// successful install or build. SHA256 pins the manifest source digest;
// InstalledSHA256 pins the exact bytes/tree that were installed so Verify can
// detect later tampering.
type installState struct {
	Name            string `json:"name"`
	Version         string `json:"version"`
	Source          string `json:"source,omitempty"`
	SHA256          string `json:"sha256"`
	InstalledSHA256 string `json:"installedSHA256,omitempty"`
	InstalledAt     string `json:"installedAt"`
}

func (c *Catalog) statePath(name string) (string, error) {
	if c.opts.StateDir == "" {
		return "", fmt.Errorf("catalog state directory is not configured")
	}
	if !manifestNameRE.MatchString(name) {
		return "", fmt.Errorf("invalid tool name for state file: %q", name)
	}
	return filepath.Join(c.opts.StateDir, name+".json"), nil
}

func (c *Catalog) readState(name string) (installState, error) {
	statePath, err := c.statePath(name)
	if err != nil {
		return installState{}, err
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		return installState{}, err
	}
	if len(raw) > 1<<20 {
		return installState{}, fmt.Errorf("install state file %s is too large", statePath)
	}
	var state installState
	if err := json.Unmarshal(raw, &state); err != nil {
		return installState{}, fmt.Errorf("install state file %s is corrupt: %v", statePath, err)
	}
	if state.Name != "" && !strings.EqualFold(state.Name, name) {
		return installState{}, fmt.Errorf("install state file %s belongs to another tool", statePath)
	}
	return state, nil
}

func (c *Catalog) writeState(state installState) error {
	statePath, err := c.statePath(state.Name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.opts.StateDir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(statePath, append(raw, '\n'), 0o600)
}

package toolcatalog

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Limits are variables so tests can lower them without building huge fixtures;
// production values match the plan (256 MiB download / 256 MiB extracted tree /
// 20k files).
var (
	maxArtifactBytes int64 = 256 << 20
	maxExtractBytes  int64 = 256 << 20
	maxArchiveFiles        = 20000
)

const maxHashBytes int64 = 1 << 30

// downloadBytes fetches rawURL, enforcing the size cap and the manifest SHA256
// before returning any bytes. A checksum mismatch is always an error; callers
// only touch the filesystem after this returns successfully.
func (c *Catalog) downloadBytes(ctx context.Context, rawURL, expectedSHA, label string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	req.Header.Set("User-Agent", "ghoul-tool-catalog/1.0")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s: HTTP %d", label, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxArtifactBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%s: read body: %w", label, err)
	}
	if int64(len(data)) > maxArtifactBytes {
		return nil, fmt.Errorf("%s: download exceeds %d byte limit", label, maxArtifactBytes)
	}
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	if !strings.EqualFold(actual, expectedSHA) {
		return nil, fmt.Errorf("%s: SHA256 mismatch (expected %s, got %s)", label, strings.ToLower(expectedSHA), actual)
	}
	return data, nil
}

// extractSingle resolves the final file bytes for a non-directory artifact.
func extractSingle(a Artifact, data []byte) ([]byte, error) {
	switch a.Archive {
	case ArchiveNone:
		return data, nil
	case ArchiveGz:
		return gunzipLimited(data)
	case ArchiveTarGz:
		return extractTarGzMember(data, a.Member)
	case ArchiveZip:
		return extractZipMember(data, a.Member)
	default:
		return nil, fmt.Errorf("unsupported archive %q", a.Archive)
	}
}

func gunzipLimited(data []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decompress gz: %w", err)
	}
	defer reader.Close()
	content, err := io.ReadAll(io.LimitReader(reader, maxArtifactBytes+1))
	if err != nil {
		return nil, fmt.Errorf("decompress gz: %w", err)
	}
	if int64(len(content)) > maxArtifactBytes {
		return nil, fmt.Errorf("decompressed file exceeds %d byte limit", maxArtifactBytes)
	}
	if err := reader.Close(); err != nil {
		return nil, fmt.Errorf("decompress gz: %w", err)
	}
	return content, nil
}

// cleanArchiveEntry normalises an archive entry name and rejects absolute
// paths, traversal, backslashes, colons and control characters. It returns ""
// for the archive root ("." or "./").
func cleanArchiveEntry(name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("archive contains an entry with an empty name")
	}
	if strings.ContainsAny(name, "\\:") {
		return "", fmt.Errorf("archive entry %q contains a forbidden character", name)
	}
	for _, r := range name {
		if r == 0 || r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("archive entry name contains control characters")
		}
	}
	if path.IsAbs(name) || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("archive entry %q is an absolute path", name)
	}
	for strings.HasPrefix(name, "./") {
		name = strings.TrimPrefix(name, "./")
	}
	cleaned := path.Clean(name)
	if cleaned == "." {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || path.IsAbs(cleaned) {
		return "", fmt.Errorf("archive entry %q escapes the extraction directory", name)
	}
	return cleaned, nil
}

// strippedRelative applies strip_components to a cleaned slash path. It returns
// "" when the entry is consumed entirely by stripping.
func strippedRelative(cleaned string, strip int) string {
	if cleaned == "" {
		return ""
	}
	parts := strings.Split(cleaned, "/")
	if len(parts) <= strip {
		return ""
	}
	return path.Join(parts[strip:]...)
}

func extractTarGzMember(data []byte, member string) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decompress tar.gz: %w", err)
	}
	defer reader.Close()
	archive := tar.NewReader(reader)
	target := path.Clean(member)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar.gz: %w", err)
		}
		cleaned, err := cleanArchiveEntry(header.Name)
		if err != nil {
			return nil, err
		}
		if cleaned != target {
			continue
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			return nil, fmt.Errorf("tar.gz member %s is not a regular file", member)
		}
		content, err := io.ReadAll(io.LimitReader(archive, maxArtifactBytes+1))
		if err != nil {
			return nil, fmt.Errorf("read tar.gz member: %w", err)
		}
		if int64(len(content)) > maxArtifactBytes {
			return nil, fmt.Errorf("tar.gz member exceeds %d byte limit", maxArtifactBytes)
		}
		return content, nil
	}
	return nil, fmt.Errorf("tar.gz does not contain member %s", member)
}

func extractZipMember(data []byte, member string) ([]byte, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("open zip: %w", err)
	}
	target := path.Clean(member)
	for _, file := range reader.File {
		cleaned, err := cleanArchiveEntry(file.Name)
		if err != nil {
			return nil, err
		}
		if cleaned != target {
			continue
		}
		info := file.FileInfo()
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("zip member %s is a symbolic link", member)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("zip member %s is not a regular file", member)
		}
		source, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("open zip member: %w", err)
		}
		content, readErr := io.ReadAll(io.LimitReader(source, maxArtifactBytes+1))
		closeErr := source.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read zip member: %w", readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close zip member: %w", closeErr)
		}
		if int64(len(content)) > maxArtifactBytes {
			return nil, fmt.Errorf("zip member exceeds %d byte limit", maxArtifactBytes)
		}
		return content, nil
	}
	return nil, fmt.Errorf("zip does not contain member %s", member)
}

// extractTree unpacks an archive into destDir (which must be an empty staging
// directory), applying strip_components, rejecting traversal/symlinks/links/
// special files, and enforcing per-entry, total-size and file-count caps.
func extractTree(archiveKind string, data []byte, destDir string, strip int) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	switch archiveKind {
	case ArchiveZip:
		return extractZipTree(data, destDir, strip)
	case ArchiveTarGz:
		return extractTarGzTree(data, destDir, strip)
	default:
		return fmt.Errorf("unsupported tree archive %q", archiveKind)
	}
}

func extractZipTree(data []byte, destDir string, strip int) error {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	var total int64
	files := 0
	for _, file := range reader.File {
		cleaned, err := cleanArchiveEntry(file.Name)
		if err != nil {
			return err
		}
		rel := strippedRelative(cleaned, strip)
		if rel == "" {
			continue
		}
		target := filepath.Join(destDir, filepath.FromSlash(rel))
		if !pathWithin(destDir, target) {
			return fmt.Errorf("zip entry %q escapes the extraction directory", file.Name)
		}
		info := file.FileInfo()
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("zip contains a symbolic link: %s", file.Name)
		}
		if info.IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("zip contains an unsupported file type: %s", file.Name)
		}
		files++
		if files > maxArchiveFiles {
			return fmt.Errorf("zip contains more than %d files", maxArchiveFiles)
		}
		remaining := maxExtractBytes - total
		if remaining < 0 || file.UncompressedSize64 > uint64(remaining) {
			return fmt.Errorf("zip extraction exceeds %d byte limit", maxExtractBytes)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		source, err := file.Open()
		if err != nil {
			return fmt.Errorf("open zip entry %s: %w", file.Name, err)
		}
		output, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			_ = source.Close()
			return err
		}
		written, copyErr := io.Copy(output, io.LimitReader(source, remaining+1))
		closeOutErr := output.Close()
		closeSrcErr := source.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeOutErr != nil {
			return closeOutErr
		}
		if closeSrcErr != nil {
			return closeSrcErr
		}
		total += written
		if total > maxExtractBytes {
			return fmt.Errorf("zip extraction exceeds %d byte limit", maxExtractBytes)
		}
		perm := info.Mode().Perm()
		if perm == 0 {
			perm = 0o644
		}
		if err := os.Chmod(target, perm); err != nil {
			return err
		}
	}
	if files == 0 {
		return fmt.Errorf("zip archive contains no files")
	}
	return nil
}

func extractTarGzTree(data []byte, destDir string, strip int) error {
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("decompress tar.gz: %w", err)
	}
	defer reader.Close()
	archive := tar.NewReader(reader)
	var total int64
	files := 0
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar.gz: %w", err)
		}
		cleaned, err := cleanArchiveEntry(header.Name)
		if err != nil {
			return err
		}
		rel := strippedRelative(cleaned, strip)
		if rel == "" {
			continue
		}
		target := filepath.Join(destDir, filepath.FromSlash(rel))
		if !pathWithin(destDir, target) {
			return fmt.Errorf("tar.gz entry %q escapes the extraction directory", header.Name)
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			files++
			if files > maxArchiveFiles {
				return fmt.Errorf("tar.gz contains more than %d files", maxArchiveFiles)
			}
			remaining := maxExtractBytes - total
			if remaining < 0 || header.Size < 0 || header.Size > remaining {
				return fmt.Errorf("tar.gz extraction exceeds %d byte limit", maxExtractBytes)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			output, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
			if err != nil {
				return err
			}
			written, copyErr := io.Copy(output, io.LimitReader(archive, remaining+1))
			closeErr := output.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
			total += written
			if total > maxExtractBytes {
				return fmt.Errorf("tar.gz extraction exceeds %d byte limit", maxExtractBytes)
			}
			perm := os.FileMode(header.Mode).Perm()
			if perm == 0 {
				perm = 0o644
			}
			if err := os.Chmod(target, perm); err != nil {
				return err
			}
		case tar.TypeSymlink, tar.TypeLink:
			return fmt.Errorf("tar.gz contains a link, which is not allowed: %s", header.Name)
		default:
			return fmt.Errorf("tar.gz contains an unsupported entry type: %s", header.Name)
		}
	}
	if files == 0 {
		return fmt.Errorf("tar.gz archive contains no files")
	}
	return nil
}

// pathWithin reports whether target is root itself or lies underneath it.
func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// ensureParentWithinRoot resolves symlinks in the destination's parent and
// rejects installs whose parent directory actually points outside the install
// root (for example a pre-planted symlink under the root).
func ensureParentWithinRoot(root, destination string) error {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	realRoot, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return fmt.Errorf("resolve install root: %w", err)
	}
	parent := filepath.Dir(destination)
	realParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return fmt.Errorf("resolve install directory: %w", err)
	}
	if !pathWithin(realRoot, realParent) {
		return fmt.Errorf("install destination %q escapes the install root", destination)
	}
	return nil
}

// atomicWriteFile writes data to a temp file in the destination directory, sets
// mode, and renames it over destination. No partial destination is ever visible.
func atomicWriteFile(destination string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(destination)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".catalog-tmp-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tempName)
		}
	}()
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Chmod(mode); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempName, destination); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// replaceDirectory atomically swaps tempDir into destination, keeping the old
// destination as a backup until the rename succeeds. It works when destination
// is absent, a directory or a regular file.
func replaceDirectory(destination, tempDir string) error {
	parent := filepath.Dir(destination)
	backup, err := os.MkdirTemp(parent, ".catalog-backup-*")
	if err != nil {
		return err
	}
	if err := os.Remove(backup); err != nil {
		return err
	}
	_, statErr := os.Lstat(destination)
	existed := statErr == nil
	if statErr != nil && !os.IsNotExist(statErr) {
		return statErr
	}
	if existed {
		if err := os.Rename(destination, backup); err != nil {
			return err
		}
	}
	if err := os.Rename(tempDir, destination); err != nil {
		if existed {
			_ = os.Rename(backup, destination)
		}
		return err
	}
	if existed {
		return os.RemoveAll(backup)
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	written, err := io.Copy(hash, io.LimitReader(file, maxHashBytes+1))
	if err != nil {
		return "", err
	}
	if written > maxHashBytes {
		return "", fmt.Errorf("file %s exceeds hashing limit", path)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// directorySHA256 computes a deterministic hash of an installed tree: relative
// path, file mode and content for every entry (directories contribute their
// relative path and mode). Python runtime caches are ignored. Symlinks and
// special files anywhere in the tree are rejected.
func directorySHA256(root string) (string, error) {
	root = filepath.Clean(root)
	hash := sha256.New()
	var total int64
	err := filepath.WalkDir(root, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if current == root {
			return nil
		}
		rel, err := filepath.Rel(root, current)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if entry.IsDir() && ignoredRuntimeDir(entry.Name()) {
			return filepath.SkipDir
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("installed tree contains a symbolic link: %s", relSlash)
		}
		if entry.IsDir() {
			_, _ = fmt.Fprintf(hash, "d\x00%s\x00%o\n", relSlash, info.Mode().Perm())
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("installed tree contains an unsupported file type: %s", relSlash)
		}
		if ignoredRuntimeFile(entry.Name()) {
			return nil
		}
		_, _ = fmt.Fprintf(hash, "f\x00%s\x00%o\x00", relSlash, info.Mode().Perm())
		file, err := os.Open(current)
		if err != nil {
			return err
		}
		written, copyErr := io.Copy(hash, io.LimitReader(file, maxExtractBytes-total+1))
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		total += written
		if total > maxExtractBytes {
			return fmt.Errorf("installed tree exceeds %d byte limit", maxExtractBytes)
		}
		_, _ = hash.Write([]byte{0})
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func ignoredRuntimeDir(name string) bool {
	switch name {
	case "__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache":
		return true
	default:
		return false
	}
}

func ignoredRuntimeFile(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".pyc") || strings.HasSuffix(lower, ".pyo")
}

// applyCapabilities applies the allow-listed Linux file capabilities with a
// fixed setcap argv. Capabilities are only applied when running as root; an
// unprivileged install skips them and returns a warning for the status detail.
// Any setcap failure is fatal so the caller can roll back the staged artifact.
func applyCapabilities(target string, capabilities []string) (string, error) {
	if len(capabilities) == 0 {
		return "", nil
	}
	if !processCanSetCapabilities() {
		return "setcap skipped (requires root): " + strings.Join(capabilities, ", "), nil
	}
	for _, capability := range capabilities {
		if _, err := runCommand(context.Background(), filepath.Dir(target), 30*time.Second, nil, "setcap", capability+"+ep", target); err != nil {
			return "", fmt.Errorf("setcap %s on %s failed: %w", capability, target, err)
		}
	}
	return "", nil
}

// appendDetail joins two non-empty detail sentences with a full-width semicolon.
func appendDetail(existing, extra string) string {
	existing = strings.TrimSpace(existing)
	extra = strings.TrimSpace(extra)
	switch {
	case existing == "":
		return extra
	case extra == "":
		return existing
	default:
		return existing + "；" + extra
	}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

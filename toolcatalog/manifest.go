// Package toolcatalog implements Ghoul's pinned tool catalog: strictly
// validated manifests, checksum-verified downloads, safe archive extraction,
// install state, health verification, and an opt-in source-build fallback.
//
// Callers never supply URLs, commands, or destination paths. Everything that
// touches the filesystem or the network comes from a manifest that passed
// ValidateManifest. GitHub release artifacts are the preferred source; a build
// recipe is only used when the current architecture has no artifact, and only
// when source builds are explicitly enabled.
package toolcatalog

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Sources reported for a catalog entry.
const (
	SourceArtifact    = "artifact"
	SourceSourceBuild = "source-build"
)

// Install/verification states reported in Status.State.
const (
	StateInstalled        = "installed"
	StateMissing          = "missing"
	StateNotExecutable    = "not_executable"
	StateUpdateRequired   = "update_required"
	StateChecksumMismatch = "checksum_mismatch"
	StateVerifyFailed     = "verify_failed"
	StateUnsupported      = "unsupported"
	StateDisabled         = "disabled"
	StateError            = "error"
)

// Source build recipes. Copy and ruby install the extracted source tree as a
// directory; go and autotools compile one binary from it. Ruby does not invoke
// a Ruby interpreter at install time: the tree is copied and an optional
// command wrapper runs its entry point.
const (
	RecipeCopy      = "copy"
	RecipeGo        = "go"
	RecipeAutotools = "autotools"
	RecipeRuby      = "ruby"
)

// Archive formats understood by the extractor. The empty value means the
// download is the final file itself.
const (
	ArchiveNone  = ""
	ArchiveZip   = "zip"
	ArchiveTarGz = "tar.gz"
	ArchiveGz    = "gz"
)

// Command wrapper modes for source builds.
const (
	CommandModeExec   = "exec"
	CommandModePython = "python"
)

// Sentinel errors. The HTTP layer maps ErrNotFound to 404, ErrBuildDisabled
// to 400, ErrInvalidManifest to 500, and other install/verify failures to 400.
var (
	// ErrNotFound is returned when a requested name has no manifest.
	ErrNotFound = errors.New("tool not found in catalog")
	// ErrBuildDisabled is returned when installing a build-only manifest while
	// source builds are switched off.
	ErrBuildDisabled = errors.New("source builds are disabled")
	// ErrUnsupported is returned when a manifest has neither an artifact for
	// the current architecture nor a build recipe.
	ErrUnsupported = errors.New("tool is not installable on this architecture")
	// ErrInvalidManifest wraps manifest loading/validation failures.
	ErrInvalidManifest = errors.New("invalid tool catalog manifest")
)

// Artifact describes one pinned release download for a single architecture.
// Destination and Entry are slash-separated relative paths under the install
// root; Archive selects extraction; Member picks one file out of zip/tar.gz;
// Directory marks a tree install whose runnable Entry lives at Destination/Entry.
type Artifact struct {
	URL             string   `yaml:"url" json:"url"`
	SHA256          string   `yaml:"sha256" json:"sha256"`
	Destination     string   `yaml:"destination" json:"destination"`
	Mode            string   `yaml:"mode" json:"mode,omitempty"`
	Archive         string   `yaml:"archive" json:"archive,omitempty"`
	Member          string   `yaml:"member" json:"member,omitempty"`
	Directory       bool     `yaml:"directory" json:"directory,omitempty"`
	Entry           string   `yaml:"entry" json:"entry,omitempty"`
	StripComponents int      `yaml:"strip_components" json:"stripComponents,omitempty"`
	Capabilities    []string `yaml:"capabilities" json:"capabilities,omitempty"`
}

// BuildSpec is the opt-in source-build fallback for a manifest. It is fixed
// data: the recipe and its arguments come only from the manifest, never from
// the request. Command optionally writes a wrapper under <installRoot>/bin.
type BuildSpec struct {
	URL               string   `yaml:"url" json:"url"`
	SHA256            string   `yaml:"sha256" json:"sha256"`
	Archive           string   `yaml:"archive" json:"archive"`
	StripComponents   int      `yaml:"strip_components" json:"stripComponents,omitempty"`
	Recipe            string   `yaml:"recipe" json:"recipe"`
	Destination       string   `yaml:"destination" json:"destination"`
	Directory         bool     `yaml:"directory" json:"directory,omitempty"`
	Entry             string   `yaml:"entry" json:"entry,omitempty"`
	BuiltBinary       string   `yaml:"built_binary" json:"builtBinary,omitempty"`
	RequireExecutable bool     `yaml:"require_executable" json:"requireExecutable,omitempty"`
	Package           string   `yaml:"package" json:"package,omitempty"`
	ConfigureArgs     []string `yaml:"configure_args" json:"configureArgs,omitempty"`
	MakeArgs          []string `yaml:"make_args" json:"makeArgs,omitempty"`
	Capabilities      []string `yaml:"capabilities" json:"capabilities,omitempty"`
	Command           string   `yaml:"command" json:"command,omitempty"`
	CommandMode       string   `yaml:"command_mode" json:"commandMode,omitempty"`
	CommandTarget     string   `yaml:"command_target" json:"commandTarget,omitempty"`
}

// Manifest is one tool definition loaded from <catalogDir>/<file>.yaml.
type Manifest struct {
	Name        string              `yaml:"name" json:"name"`
	Version     string              `yaml:"version" json:"version"`
	Description string              `yaml:"description" json:"description"`
	License     string              `yaml:"license" json:"license"`
	VerifyArgs  []string            `yaml:"verify_args" json:"verifyArgs,omitempty"`
	Artifacts   map[string]Artifact `yaml:"artifacts" json:"artifacts,omitempty"`
	Build       *BuildSpec          `yaml:"build" json:"build,omitempty"`
}

// Status is the JSON view of one catalog entry. Executable is the absolute
// path of the runnable entry once installed and executable (or the generated
// command wrapper for source builds); it is empty when the tool is missing, is
// not executable, or is a data-only artifact such as a JAR.
type Status struct {
	Name             string `json:"name"`
	Version          string `json:"version"`
	Description      string `json:"description"`
	License          string `json:"license"`
	Architecture     string `json:"architecture"`
	Source           string `json:"source"`
	Installable      bool   `json:"installable"`
	Installed        bool   `json:"installed"`
	InstalledVersion string `json:"installedVersion"`
	Executable       string `json:"executable"`
	State            string `json:"state"`
	Detail           string `json:"detail"`
	SHA256           string `json:"sha256"`
}

const maxManifestBytes = 1 << 20

var (
	manifestNameRE  = regexp.MustCompile("^[a-z0-9][a-z0-9._-]{0,63}$")
	manifestVerRE   = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$")
	archKeyRE       = regexp.MustCompile("^[a-z][a-z0-9]*-[a-z0-9][a-z0-9_]*$")
	commandNameRE   = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$")
	sha256RE        = regexp.MustCompile("^[0-9a-fA-F]{64}$")
	goPkgPlainRE    = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._/@+-]*$")
	validCapsLookup = map[string]bool{
		"cap_net_bind_service": true,
		"cap_net_admin":        true,
		"cap_net_raw":          true,
	}
)

// CurrentArchitecture returns the manifest artifact key for this host, for
// example "linux-amd64".
func CurrentArchitecture() string {
	return runtime.GOOS + "-" + runtime.GOARCH
}

// ValidateManifest checks a manifest using the same strict rules as loading.
// It rejects unknown/incoherent combinations instead of guessing.
func ValidateManifest(m Manifest) error {
	if !manifestNameRE.MatchString(m.Name) {
		return fmt.Errorf("name %q is invalid: use lowercase letters, digits, dot, underscore or hyphen", m.Name)
	}
	if !manifestVerRE.MatchString(m.Version) {
		return fmt.Errorf("version %q is invalid", m.Version)
	}
	if err := validateText("description", m.Description, 500); err != nil {
		return err
	}
	if err := validateText("license", m.License, 300); err != nil {
		return err
	}
	if err := validateSafeArgs("verify_args", m.VerifyArgs); err != nil {
		return err
	}
	if len(m.Artifacts) == 0 && m.Build == nil {
		return fmt.Errorf("manifest must define at least one artifact or a build recipe")
	}
	archs := make([]string, 0, len(m.Artifacts))
	for arch := range m.Artifacts {
		archs = append(archs, arch)
	}
	sort.Strings(archs)
	for _, arch := range archs {
		if !archKeyRE.MatchString(arch) {
			return fmt.Errorf("artifact architecture key %q is invalid", arch)
		}
		if err := validateArtifact(m.Artifacts[arch]); err != nil {
			return fmt.Errorf("artifacts[%s]: %w", arch, err)
		}
	}
	if m.Build != nil {
		if err := validateBuildSpec(m.Build); err != nil {
			return fmt.Errorf("build: %w", err)
		}
	}
	return nil
}

func validateArtifact(a Artifact) error {
	if err := validateDownloadURL("url", a.URL); err != nil {
		return err
	}
	if err := validateSHA256("sha256", a.SHA256); err != nil {
		return err
	}
	if err := validateRelativePath("destination", a.Destination); err != nil {
		return err
	}
	if _, err := parseMode(a.Mode); err != nil {
		return err
	}
	archive := strings.ToLower(strings.TrimSpace(a.Archive))
	if a.Archive != archive {
		return fmt.Errorf("archive %q must be lowercase (zip, tar.gz, gz or empty)", a.Archive)
	}
	switch archive {
	case ArchiveNone, ArchiveZip, ArchiveTarGz, ArchiveGz:
	default:
		return fmt.Errorf("archive %q is not supported (zip, tar.gz, gz or empty)", a.Archive)
	}
	if a.Directory {
		if archive != ArchiveZip && archive != ArchiveTarGz {
			return fmt.Errorf("directory installs require a zip or tar.gz archive")
		}
		if a.Member != "" {
			return fmt.Errorf("directory installs do not take member")
		}
		if err := validateRelativePath("entry", a.Entry); err != nil {
			return fmt.Errorf("directory install requires entry: %w", err)
		}
		if a.StripComponents < 0 || a.StripComponents > 32 {
			return fmt.Errorf("strip_components must be between 0 and 32")
		}
	} else {
		if a.Entry != "" {
			return fmt.Errorf("entry is only valid when directory is true")
		}
		if a.StripComponents != 0 {
			return fmt.Errorf("strip_components is only valid for directory installs")
		}
		switch archive {
		case ArchiveNone, ArchiveGz:
			if a.Member != "" {
				return fmt.Errorf("member is only valid for zip and tar.gz archives")
			}
		case ArchiveZip, ArchiveTarGz:
			if err := validateRelativePath("member", a.Member); err != nil {
				return fmt.Errorf("single-file archive install requires member: %w", err)
			}
		}
	}
	return validateCapabilities(a.Capabilities)
}

func validateBuildSpec(b *BuildSpec) error {
	if err := validateDownloadURL("url", b.URL); err != nil {
		return err
	}
	if err := validateSHA256("sha256", b.SHA256); err != nil {
		return err
	}
	if err := validateRelativePath("destination", b.Destination); err != nil {
		return err
	}
	archive := strings.ToLower(strings.TrimSpace(b.Archive))
	if archive != ArchiveZip && archive != ArchiveTarGz {
		return fmt.Errorf("archive must be tar.gz or zip")
	}
	if b.Archive != archive {
		return fmt.Errorf("archive %q must be lowercase", b.Archive)
	}
	if b.StripComponents < 0 || b.StripComponents > 32 {
		return fmt.Errorf("strip_components must be between 0 and 32")
	}
	recipe := strings.ToLower(strings.TrimSpace(b.Recipe))
	if b.Recipe != recipe {
		return fmt.Errorf("recipe %q must be lowercase", b.Recipe)
	}
	switch recipe {
	case RecipeCopy, RecipeGo, RecipeAutotools, RecipeRuby:
	default:
		return fmt.Errorf("recipe %q is not supported (copy, go, autotools, ruby)", b.Recipe)
	}
	if b.Directory {
		if err := validateRelativePath("entry", b.Entry); err != nil {
			return fmt.Errorf("directory builds require entry: %w", err)
		}
	} else if b.Entry != "" {
		return fmt.Errorf("entry is only valid when directory is true")
	}
	if err := validateCapabilities(b.Capabilities); err != nil {
		return err
	}
	switch recipe {
	case RecipeCopy, RecipeRuby:
		if !b.Directory {
			return fmt.Errorf("recipe %s requires directory: true", recipe)
		}
		if b.BuiltBinary != "" || b.Package != "" || len(b.ConfigureArgs) > 0 || len(b.MakeArgs) > 0 {
			return fmt.Errorf("recipe %s does not use built_binary, package, configure_args or make_args", recipe)
		}
	case RecipeGo:
		if b.BuiltBinary != "" || len(b.ConfigureArgs) > 0 || len(b.MakeArgs) > 0 {
			return fmt.Errorf("recipe go does not use built_binary, configure_args or make_args")
		}
		if b.Package != "" {
			if err := validateGoPackage(b.Package); err != nil {
				return err
			}
		}
	case RecipeAutotools:
		if err := validateRelativePath("built_binary", b.BuiltBinary); err != nil {
			return fmt.Errorf("recipe autotools requires built_binary: %w", err)
		}
		if b.Package != "" {
			return fmt.Errorf("recipe autotools does not use package")
		}
		if err := validateSafeArgs("configure_args", b.ConfigureArgs); err != nil {
			return err
		}
		if err := validateSafeArgs("make_args", b.MakeArgs); err != nil {
			return err
		}
	}
	command := strings.TrimSpace(b.Command)
	if command != "" {
		if !commandNameRE.MatchString(command) {
			return fmt.Errorf("command %q is invalid", b.Command)
		}
		if err := validateRelativePath("command_target", b.CommandTarget); err != nil {
			return fmt.Errorf("command requires command_target: %w", err)
		}
		mode := strings.ToLower(strings.TrimSpace(b.CommandMode))
		if b.CommandMode != mode {
			return fmt.Errorf("command_mode %q must be lowercase", b.CommandMode)
		}
		switch mode {
		case "", CommandModeExec, CommandModePython:
		default:
			return fmt.Errorf("command_mode %q is not supported (exec or python)", b.CommandMode)
		}
	} else if b.CommandTarget != "" || b.CommandMode != "" {
		return fmt.Errorf("command_target/command_mode require command")
	}
	return nil
}

func validateText(field, value string, maxRunes int) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", field)
	}
	if utf8.RuneCountInString(value) > maxRunes {
		return fmt.Errorf("%s is too long (max %d characters)", field, maxRunes)
	}
	for _, r := range value {
		if r == 0 || r == '\n' || r == '\r' || (r < 0x20 && r != '\t') || r == 0x7f {
			return fmt.Errorf("%s contains control characters", field)
		}
	}
	return nil
}

func validateSafeArgs(field string, args []string) error {
	if len(args) > 32 {
		return fmt.Errorf("%s: too many arguments (max 32)", field)
	}
	for i, arg := range args {
		if arg == "" {
			return fmt.Errorf("%s[%d]: argument must not be empty", field, i)
		}
		if len(arg) > 512 {
			return fmt.Errorf("%s[%d]: argument is too long", field, i)
		}
		for _, r := range arg {
			if r == 0 || r == '\n' || r == '\r' || r < 0x20 || r == 0x7f {
				return fmt.Errorf("%s[%d]: argument contains control characters", field, i)
			}
		}
	}
	return nil
}

func validateSHA256(field, value string) error {
	if !sha256RE.MatchString(value) {
		return fmt.Errorf("%s must be a 64-character hexadecimal SHA256 digest", field)
	}
	return nil
}

func validateCapabilities(caps []string) error {
	seen := map[string]bool{}
	for _, capability := range caps {
		norm := strings.ToLower(strings.TrimSpace(capability))
		if norm != capability || !validCapsLookup[norm] {
			return fmt.Errorf("capability %q is not allowed (cap_net_bind_service, cap_net_admin, cap_net_raw)", capability)
		}
		if seen[norm] {
			return fmt.Errorf("capability %q is listed twice", capability)
		}
		seen[norm] = true
	}
	return nil
}

func validateGoPackage(pkg string) error {
	if pkg == "" || len(pkg) > 200 {
		return fmt.Errorf("package must be 1-200 characters")
	}
	if pkg == "." {
		return nil
	}
	if strings.HasPrefix(pkg, "./") {
		return validateRelativePath("package", strings.TrimPrefix(pkg, "./"))
	}
	if strings.HasPrefix(pkg, "/") || strings.HasPrefix(pkg, "-") || strings.Contains(pkg, "..") {
		return fmt.Errorf("package %q is invalid", pkg)
	}
	if !goPkgPlainRE.MatchString(pkg) {
		return fmt.Errorf("package %q is invalid", pkg)
	}
	return nil
}

// validateRelativePath accepts a clean, slash-separated path that stays under
// its base directory. Absolute paths, backslashes, colons, "." / ".." segments
// and non-clean forms such as "./a" or "a//b" are rejected.
func validateRelativePath(field, value string) error {
	if value == "" {
		return fmt.Errorf("%s is required", field)
	}
	if value != strings.TrimSpace(value) {
		return fmt.Errorf("%s must not have surrounding whitespace", field)
	}
	if len(value) > 512 {
		return fmt.Errorf("%s is too long", field)
	}
	if strings.ContainsAny(value, "\\:") {
		return fmt.Errorf("%s must be a relative path without backslashes or colons", field)
	}
	for _, r := range value {
		if r == 0 || r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s contains control characters", field)
		}
	}
	if path.IsAbs(value) || strings.HasPrefix(value, "/") {
		return fmt.Errorf("%s must be a relative path", field)
	}
	if path.Clean(value) != value {
		return fmt.Errorf("%s must be a clean relative path", field)
	}
	if value == "." || value == ".." || strings.HasPrefix(value, "../") {
		return fmt.Errorf("%s must stay inside its base directory", field)
	}
	for _, seg := range strings.Split(value, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%s must stay inside its base directory", field)
		}
	}
	return nil
}

// validateDownloadURL enforces HTTPS (with a loopback-only plain HTTP escape
// hatch for local fixtures), a non-empty host, no embedded credentials and no
// whitespace/control characters.
func validateDownloadURL(field, raw string) error {
	if raw == "" {
		return fmt.Errorf("%s is required", field)
	}
	if raw != strings.TrimSpace(raw) {
		return fmt.Errorf("%s must not have surrounding whitespace", field)
	}
	if len(raw) > 2048 {
		return fmt.Errorf("%s is too long", field)
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f {
			return fmt.Errorf("%s contains whitespace or control characters", field)
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s is not a valid URL: %v", field, err)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("%s must use https (loopback http is allowed for local fixtures)", field)
	}
	if u.Host == "" || u.Hostname() == "" {
		return fmt.Errorf("%s must be an absolute URL with a host", field)
	}
	if u.User != nil {
		return fmt.Errorf("%s must not embed credentials", field)
	}
	if u.Scheme == "http" && !isLoopbackHTTP(u) {
		return fmt.Errorf("%s: plain http is only allowed for loopback addresses", field)
	}
	return nil
}

// isLoopbackHTTP reports whether u is an http URL whose host is a loopback IP
// literal or the name "localhost".
func isLoopbackHTTP(u *url.URL) bool {
	if u == nil || u.Scheme != "http" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// allowedDownloadURL reports whether a download or redirect target may be
// fetched: HTTPS anywhere, or plain HTTP only on loopback.
func allowedDownloadURL(u *url.URL) bool {
	if u == nil {
		return false
	}
	return u.Scheme == "https" || isLoopbackHTTP(u)
}

func parseMode(raw string) (os.FileMode, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0o755, nil
	}
	if len(raw) < 3 || len(raw) > 4 {
		return 0, fmt.Errorf("mode %q is invalid: use 3-4 octal digits such as 0755", raw)
	}
	for _, r := range raw {
		if r < '0' || r > '7' {
			return 0, fmt.Errorf("mode %q is invalid: use 3-4 octal digits such as 0755", raw)
		}
	}
	v, err := strconv.ParseUint(raw, 8, 32)
	if err != nil || v > 0o777 {
		return 0, fmt.Errorf("mode %q is invalid: special bits are not allowed", raw)
	}
	return os.FileMode(v), nil
}

// LoadManifests reads and validates every *.yaml / *.yml manifest in dir.
// Unknown YAML fields, parse errors, validation errors and duplicate names are
// all reported as errors wrapped with ErrInvalidManifest; one bad manifest is
// never silently skipped.
func LoadManifests(dir string) ([]Manifest, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, fmt.Errorf("%w: catalog directory is not configured", ErrInvalidManifest)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: read catalog directory: %v", ErrInvalidManifest, err)
	}
	manifests := make([]Manifest, 0, len(entries))
	seen := map[string]string{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		lower := strings.ToLower(entry.Name())
		if !strings.HasSuffix(lower, ".yaml") && !strings.HasSuffix(lower, ".yml") {
			continue
		}
		filePath := filepath.Join(dir, entry.Name())
		info, statErr := os.Stat(filePath)
		if statErr != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrInvalidManifest, entry.Name(), statErr)
		}
		if info.Size() > maxManifestBytes {
			return nil, fmt.Errorf("%w: %s: manifest is larger than %d bytes", ErrInvalidManifest, entry.Name(), maxManifestBytes)
		}
		raw, readErr := os.ReadFile(filePath)
		if readErr != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrInvalidManifest, entry.Name(), readErr)
		}
		var m Manifest
		dec := yaml.NewDecoder(strings.NewReader(string(raw)))
		dec.KnownFields(true)
		if decErr := dec.Decode(&m); decErr != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrInvalidManifest, entry.Name(), decErr)
		}
		if err := ValidateManifest(m); err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrInvalidManifest, entry.Name(), err)
		}
		key := strings.ToLower(m.Name)
		if prev, dup := seen[key]; dup {
			return nil, fmt.Errorf("%w: %s: name %q also declared by %s", ErrInvalidManifest, entry.Name(), m.Name, prev)
		}
		seen[key] = entry.Name()
		manifests = append(manifests, m)
	}
	sort.Slice(manifests, func(i, j int) bool { return manifests[i].Name < manifests[j].Name })
	return manifests, nil
}

// findManifest returns the manifest whose name matches case-insensitively.
func findManifest(manifests []Manifest, name string) (Manifest, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Manifest{}, fmt.Errorf("tool name is required")
	}
	for _, m := range manifests {
		if strings.EqualFold(m.Name, name) {
			return m, nil
		}
	}
	return Manifest{}, fmt.Errorf("%w: %s", ErrNotFound, name)
}

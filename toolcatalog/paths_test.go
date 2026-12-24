package toolcatalog

import (
	"path/filepath"
	"testing"
)

func clearCatalogEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"GHOUL_TOOL_CATALOG_DIR", "ARTEX_TOOL_CATALOG_DIR",
		"GHOUL_TOOL_CATALOG_ROOT", "ARTEX_TOOL_CATALOG_ROOT",
	} {
		t.Setenv(key, "")
	}
}

func TestResolveOptionsDefaults(t *testing.T) {
	clearCatalogEnv(t)
	dataDir := t.TempDir()
	opts := ResolveOptions(dataDir, true)
	if opts.CatalogDir != filepath.Join(dataDir, "tool-catalog") {
		t.Fatalf("CatalogDir = %q, want %q", opts.CatalogDir, filepath.Join(dataDir, "tool-catalog"))
	}
	if opts.InstallRoot != filepath.Join(dataDir, "tools") {
		t.Fatalf("InstallRoot = %q, want %q", opts.InstallRoot, filepath.Join(dataDir, "tools"))
	}
	if opts.StateDir != filepath.Join(dataDir, ".catalog") {
		t.Fatalf("StateDir = %q, want %q", opts.StateDir, filepath.Join(dataDir, ".catalog"))
	}
	if opts.CacheDir != filepath.Join(dataDir, "tool-catalog-cache") {
		t.Fatalf("CacheDir = %q, want %q", opts.CacheDir, filepath.Join(dataDir, "tool-catalog-cache"))
	}
	if !opts.SourceBuildEnabled || opts.HTTPClient != nil {
		t.Fatalf("unexpected defaults: %+v", opts)
	}
}

func TestResolveOptionsEnvOverrides(t *testing.T) {
	clearCatalogEnv(t)
	dataDir := t.TempDir()
	catDir := filepath.Join(dataDir, "custom-catalog")
	root := filepath.Join(dataDir, "custom-root")
	t.Setenv("GHOUL_TOOL_CATALOG_DIR", catDir)
	t.Setenv("GHOUL_TOOL_CATALOG_ROOT", root)
	opts := ResolveOptions(dataDir, false)
	if opts.CatalogDir != catDir || opts.InstallRoot != root {
		t.Fatalf("env overrides not used: %+v", opts)
	}
	if opts.StateDir != filepath.Join(dataDir, ".catalog") || opts.CacheDir != filepath.Join(dataDir, "tool-catalog-cache") {
		t.Fatalf("state/cache should stay under dataDir: %+v", opts)
	}
	if opts.SourceBuildEnabled {
		t.Fatal("source build flag not propagated")
	}
}

func TestResolveOptionsLegacyEnvFallback(t *testing.T) {
	clearCatalogEnv(t)
	dataDir := t.TempDir()
	catDir := filepath.Join(dataDir, "legacy-catalog")
	root := filepath.Join(dataDir, "legacy-root")
	t.Setenv("ARTEX_TOOL_CATALOG_DIR", catDir)
	t.Setenv("ARTEX_TOOL_CATALOG_ROOT", root)
	opts := ResolveOptions(dataDir, false)
	if opts.CatalogDir != catDir || opts.InstallRoot != root {
		t.Fatalf("legacy env fallback not used: %+v", opts)
	}
	// GHOUL_* wins when both are present.
	t.Setenv("GHOUL_TOOL_CATALOG_DIR", filepath.Join(dataDir, "ghoul-catalog"))
	t.Setenv("GHOUL_TOOL_CATALOG_ROOT", filepath.Join(dataDir, "ghoul-root"))
	opts = ResolveOptions(dataDir, false)
	if opts.CatalogDir != filepath.Join(dataDir, "ghoul-catalog") || opts.InstallRoot != filepath.Join(dataDir, "ghoul-root") {
		t.Fatalf("GHOUL_* should win over ARTEX_*: %+v", opts)
	}
}

func TestResolveOptionsDerivesDataDirFromRoot(t *testing.T) {
	clearCatalogEnv(t)
	base := t.TempDir()
	root := filepath.Join(base, "custom-root")
	t.Setenv("GHOUL_TOOL_CATALOG_ROOT", root)
	// Empty dataDir: parent of the root becomes the data directory so state and
	// cache never land in the process working directory.
	opts := ResolveOptions("", false)
	if opts.InstallRoot != root {
		t.Fatalf("InstallRoot = %q, want %q", opts.InstallRoot, root)
	}
	if opts.StateDir != filepath.Join(base, ".catalog") {
		t.Fatalf("StateDir = %q, want %q", opts.StateDir, filepath.Join(base, ".catalog"))
	}
	if opts.CacheDir != filepath.Join(base, "tool-catalog-cache") {
		t.Fatalf("CacheDir = %q, want %q", opts.CacheDir, filepath.Join(base, "tool-catalog-cache"))
	}
	if opts.CatalogDir != filepath.Join(base, "tool-catalog") {
		t.Fatalf("CatalogDir = %q, want %q", opts.CatalogDir, filepath.Join(base, "tool-catalog"))
	}
}

func TestResolveOptionsDerivesDataDirFromCatalogDir(t *testing.T) {
	clearCatalogEnv(t)
	base := t.TempDir()
	catDir := filepath.Join(base, "catalog")
	t.Setenv("GHOUL_TOOL_CATALOG_DIR", catDir)
	// Only an absolute catalog dir override (common in tests): install root,
	// state and cache must stay next to it, never in the repo working dir.
	opts := ResolveOptions("", false)
	if opts.CatalogDir != catDir {
		t.Fatalf("CatalogDir = %q, want %q", opts.CatalogDir, catDir)
	}
	if opts.InstallRoot != filepath.Join(base, "tools") {
		t.Fatalf("InstallRoot = %q, want %q", opts.InstallRoot, filepath.Join(base, "tools"))
	}
	if opts.StateDir != filepath.Join(base, ".catalog") || opts.CacheDir != filepath.Join(base, "tool-catalog-cache") {
		t.Fatalf("state/cache not anchored to catalog parent: %+v", opts)
	}
}

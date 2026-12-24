package toolcatalog

import (
	"os"
	"path/filepath"
	"strings"
)

// Standard directory names used by the catalog layout.
const (
	DefaultCatalogDirName = "packaging/tool-catalog"
	DefaultCatalogSubdir  = "tool-catalog"
	DefaultInstallDirName = "tools"
	DefaultStateDirName   = ".catalog"
	DefaultCacheDirName   = "tool-catalog-cache"
)

func envFirst(primary, legacy string) string {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv(legacy))
}

// ResolveOptions computes the conventional Tool Catalog layout for dataDir and
// is shared by the HTTP layer and the ghoul doctor command so both agree on
// every path.
//
//	catalog dir : GHOUL_TOOL_CATALOG_DIR > ./packaging/tool-catalog (if it
//	              exists in the current working directory) > <dataDir>/tool-catalog
//	install root: GHOUL_TOOL_CATALOG_ROOT > <dataDir>/tools
//	state       : <dataDir>/.catalog
//	cache       : <dataDir>/tool-catalog-cache
//
// ARTEX_TOOL_CATALOG_DIR / ARTEX_TOOL_CATALOG_ROOT are honored as legacy
// fallbacks when the GHOUL_* variables are empty. When dataDir is empty but an
// install-root env override is present, the parent of that root is used as the
// data directory (keeps test runs from writing into the repository tree).
func ResolveOptions(dataDir string, sourceBuild bool) Options {
	dataDir = strings.TrimSpace(dataDir)
	rootEnv := envFirst("GHOUL_TOOL_CATALOG_ROOT", "ARTEX_TOOL_CATALOG_ROOT")
	catalogEnv := envFirst("GHOUL_TOOL_CATALOG_DIR", "ARTEX_TOOL_CATALOG_DIR")
	if dataDir == "" {
		// When a caller (often a test) overrides only the catalog root or an
		// absolute catalog directory, anchor dataDir next to it instead of the
		// process working directory.
		if rootEnv != "" {
			if abs, err := filepath.Abs(rootEnv); err == nil {
				if parent := filepath.Dir(abs); parent != "" && parent != abs && parent != string(filepath.Separator) {
					dataDir = parent
				}
			}
		}
		if dataDir == "" && catalogEnv != "" && filepath.IsAbs(catalogEnv) {
			if parent := filepath.Dir(catalogEnv); parent != "" && parent != catalogEnv && parent != string(filepath.Separator) {
				dataDir = parent
			}
		}
		if dataDir == "" {
			dataDir = "."
		}
	}
	catalogDir := catalogEnv
	if catalogDir == "" {
		candidate := filepath.Join(DefaultCatalogDirName)
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			catalogDir = candidate
		} else {
			catalogDir = filepath.Join(dataDir, DefaultCatalogSubdir)
		}
	}
	installRoot := rootEnv
	if installRoot == "" {
		installRoot = filepath.Join(dataDir, DefaultInstallDirName)
	}
	if abs, err := filepath.Abs(installRoot); err == nil {
		installRoot = abs
	}
	stateDir := filepath.Join(dataDir, DefaultStateDirName)
	if abs, err := filepath.Abs(stateDir); err == nil {
		stateDir = abs
	}
	cacheDir := filepath.Join(dataDir, DefaultCacheDirName)
	if abs, err := filepath.Abs(cacheDir); err == nil {
		cacheDir = abs
	}
	return Options{
		CatalogDir:         catalogDir,
		InstallRoot:        installRoot,
		StateDir:           stateDir,
		CacheDir:           cacheDir,
		SourceBuildEnabled: sourceBuild,
	}
}

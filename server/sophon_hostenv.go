package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// sophonHostenv is the read-only summary merged into GET /api/hostenv/status.
// It reports the Sophon-absorption feature state and live inventory counts so the
// hostenv page can show hosttools + catalog + registry together without adding
// new write paths. Detailed catalog/registry data lives at their own APIs.
func (s *Server) sophonHostenv(ctx context.Context) map[string]any {
	pg := s.pgOrNil()
	regTools, regPaths := 0, 0
	if pg != nil {
		_ = pg.QueryRowContext(ctx, `SELECT count(*) FROM agent_tool_registry`).Scan(&regTools)
		_ = pg.QueryRowContext(ctx, `SELECT count(*) FROM agent_tool_paths`).Scan(&regPaths)
	}
	jar := s.godzillaJarPath()
	jarExists := false
	if jar == "" {
		for _, c := range []string{
			filepath.Join(s.dataDir, "tools", "godzilla", "gsl5.jar"),
			filepath.Join(s.dataDir, "tools", "gsl5.jar"),
			filepath.Join("packaging", "godzilla", "gsl5.jar"),
		} {
			if info, err := os.Stat(c); err == nil && !info.IsDir() {
				jar, jarExists = c, true
				break
			}
		}
	} else if info, err := os.Stat(jar); err == nil && !info.IsDir() {
		jarExists = true
	}
	jdk := s.jdk17Dir()
	jdkExists := false
	if jdk != "" {
		if info, err := os.Stat(filepath.Join(jdk, "bin", "javac")); err == nil && !info.IsDir() {
			jdkExists = true
		}
	}
	catalogSummary := map[string]any{
		"enabled": s.toolCatalogEnabled(), "source_build_enabled": s.toolCatalogSourceBuildEnabled(),
		"agent_install_enabled": s.toolCatalogAgentInstallEnabled(), "root": filepath.Join(s.dataDir, "tools"),
	}
	if s.toolCatalogEnabled() {
		if sum, err := s.toolCatalogSummary(ctx); err == nil {
			for k, v := range sum {
				catalogSummary[k] = v
			}
		} else {
			catalogSummary["error"] = err.Error()
		}
	}
	return map[string]any{
		"yaml": map[string]any{
			"enabled": s.yamlToolsEnabled(), "mode": s.yamlToolsMode(), "dir": s.yamlToolsDir(),
		},
		"tool_catalog": catalogSummary,
		"agent_tool_registry": map[string]any{
			"enabled": s.agentToolRegistryEnabled(), "tools": regTools, "paths": regPaths,
			"tools_dir": filepath.Join(s.dataDir, "tools"), "extra_paths": s.toolsPathExtra(),
		},
		"webshell": map[string]any{
			"enabled": s.webShellEnabled(), "godzilla_enabled": s.godzillaEnabled(),
			"payload_factory_enabled": s.payloadFactoryEnabled(), "plaintext_secrets": s.payloadPlaintextSecrets(),
		},
		"godzilla": map[string]any{
			"jar": jar, "jar_exists": jarExists, "expected_sha256": "b071004c6f6df0f294bac799f95ed72e15cfe3ce72200c3dafde3827d952cf31",
			"jdk17_dir": jdk, "jdk17_ready": jdkExists, "tls_verify": s.godzillaTLSVerify(), "timeout_seconds": s.godzillaTimeoutSeconds(),
		},
		"suo5": map[string]any{
			"path": s.suo5Path(), "payloads_dir": s.suo5PayloadsDir(), "allow_proxy": s.tunnelAllowProxy(),
		},
	}
}

// splitPathList parses an os.PathListSeparator-joined PATH-extra setting.
func splitPathList(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	parts := filepath.SplitList(v)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

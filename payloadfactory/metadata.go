package payloadfactory

import "fmt"

// buildMetadata assembles metadata.json for a bundle. It never embeds plaintext
// credentials; those live only in client-config.json (mode 0600) and, when
// explicitly requested, in Result.Secrets.
func (p bundlePlan) buildMetadata(artifactID, createdAt, shellSHA string, shellBytes int64) map[string]any {
	meta := map[string]any{
		"schema_version": SchemaVersion,
		"artifact_id":    artifactID,
		"family":         p.family,
		"container":      p.container,
		"payload":        p.payload,
		"cryptor":        p.cryptor,
		"encoding":       p.encoding,
		"shell_file":     p.outputName,
		"shell_sha256":   shellSHA,
		"shell_bytes":    shellBytes,
		"created_at":     createdAt,
		"generated_by":   generatedBy(),
		"tool_version":   ToolVersion,
		"artifacts": map[string]any{
			"shell":               p.outputName,
			"client_config":       ClientConfigFile,
			"verify_python":       VerifyScriptFile,
			"start_tunnel_python": StartTunnelFile,
			"request_http":        RequestFile,
			"metadata":            MetadataFile,
			"report":              ReportFile,
		},
		"secrets_included":         false,
		"secret_material_location": "client-config.json (mode 0600, operator-side only)",
	}
	if p.targetURL != "" {
		meta["target_url"] = p.targetURL
	}
	switch p.family {
	case FamilyGodzilla:
		g := p.godzilla
		if g == nil {
			g = &godzillaProvenance{Payload: p.payload, Cryptor: p.cryptor, Encoding: p.encoding}
		}
		version := g.Version
		if version == "" {
			version = GodzillaVersion
		}
		jarSHA := g.JARSHA256
		if jarSHA == "" {
			jarSHA = GodzillaJARSHA256
		}
		meta["source"] = map[string]any{
			"project":     "GSL5",
			"repository":  GodzillaRepository,
			"release":     GodzillaVersion,
			"version":     version,
			"release_tag": version,
			"license":     GodzillaLicenseNote,
			"jar_version": version,
			"jar_sha256":  jarSHA,
		}
		meta["jar_version"] = version
		meta["jar_sha256"] = jarSHA
		meta["gsl5_release"] = GodzillaVersion
		if g.KeyFingerprint != "" {
			meta["key_fingerprint"] = g.KeyFingerprint
		}
	case FamilySuo5:
		s := p.suo5
		if s == nil {
			s = &suo5Provenance{}
		}
		meta["source"] = map[string]any{
			"repository":      Suo5Repository,
			"version":         Suo5SourceVersion,
			"commit":          Suo5SourceCommit,
			"license":         Suo5SourceLicense,
			"template":        s.Template,
			"template_sha256": s.TemplateSHA256,
			"template_bytes":  s.TemplateBytes,
			"upstream_path":   s.UpstreamPath,
		}
		meta["template"] = s.Template
		meta["template_sha256"] = s.TemplateSHA256
		meta["template_bytes"] = s.TemplateBytes
		meta["local_port"] = p.localPort
		meta["socks_listen"] = fmt.Sprintf("127.0.0.1:%d", p.localPort)
	}
	return meta
}

package server

import (
	"github.com/Autumn-27/artex/internal/envcompat"
	"strconv"
	"strings"
)

const (
	settingTaskArtifactsEnabled     = "task_artifacts_enabled"
	settingArtifactPreviewEnabled   = "artifact_preview_enabled"
	settingVisionEnabled            = "vision_enabled"
	settingCoverageLedgerEnabled    = "coverage_ledger_enabled"
	settingNoiseGovernorEnabled     = "noise_governor_enabled"
	settingNoiseProfile             = "noise_profile"
	settingUntrustedBoundaryEnabled = "untrusted_boundary_enabled"
	settingAntipollEnabled          = "antipoll_enabled"
	settingTrafficRewriteEnabled    = "traffic_rewrite_enabled"
)

func (s *Server) taskArtifactsSettingEnabled() bool {
	return s.m != nil && s.m.pg != nil && s.m.pg.GetBool(settingTaskArtifactsEnabled, false)
}

func (s *Server) artifactPreviewSettingEnabled() bool {
	v := strings.TrimSpace(envcompat.Get("GHOUL_ARTIFACT_PREVIEW", "ARTEX_ARTIFACT_PREVIEW"))
	if v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
		switch strings.ToLower(v) {
		case "on", "yes":
			return true
		default:
			return false
		}
	}
	return s.m != nil && s.m.pg != nil && s.m.pg.GetBool(settingArtifactPreviewEnabled, false)
}

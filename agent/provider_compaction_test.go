package agent

import (
	"testing"

	"github.com/Autumn-27/norma/compaction"
)

func TestCompactionConfigReadsCtxAppendMicroFlag(t *testing.T) {
	clearFlagEnv(t, FlagCtxAppendMicro)
	setFlagLookup(t, nil)

	cfg := compactionConfig(200000)
	if cfg.MicroMode != compaction.MicroModeLegacy {
		t.Fatalf("flag off MicroMode=%q, want legacy", cfg.MicroMode)
	}

	t.Setenv("GHOUL_"+FlagCtxAppendMicro, "false")
	if cfg := compactionConfig(200000); cfg.MicroMode != compaction.MicroModeLegacy {
		t.Fatalf("explicit false MicroMode=%q, want legacy", cfg.MicroMode)
	}

	t.Setenv("GHOUL_"+FlagCtxAppendMicro, "true")
	cfg = compactionConfig(200000)
	if cfg.MicroMode != compaction.MicroModeFreezeAppend {
		t.Fatalf("flag on MicroMode=%q, want freeze_append", cfg.MicroMode)
	}
	if cfg.MicroMinAgeTurns < 2 {
		t.Fatalf("flag on MicroMinAgeTurns=%d, want >=2", cfg.MicroMinAgeTurns)
	}
}

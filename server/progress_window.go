package server

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
)

// progressWindowConfig reads optional env overrides for the G3.5 cross-intent
// progress-window gate. Unset/invalid values keep the safe defaults.
func progressWindowConfig() agent.ProgressWindowConfig {
	cfg := agent.DefaultProgressWindowConfig()
	if secs := progressEnvSeconds("GHOUL_PROGRESS_WINDOW_SECONDS"); secs > 0 {
		cfg.Window = secs
	}
	if secs := progressEnvSeconds("GHOUL_PROGRESS_WARNING_GRACE_SECONDS"); secs > 0 {
		cfg.WarningGrace = secs
	}
	if raw := strings.TrimSpace(os.Getenv("GHOUL_PROGRESS_INTENT_BUDGET_FRACTION")); raw != "" {
		if f, err := strconv.ParseFloat(raw, 64); err == nil && f > 0 && f <= 1 {
			cfg.IntentBudgetFraction = f
		}
	}
	return cfg
}

func progressEnvSeconds(key string) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return time.Duration(n) * time.Second
}

// progressIntentBudget returns the optional per-intent time budget used for the
// "25m or 60% of intent budget, whichever first" rule. Zero means unset (only
// the 25m default window applies).
func progressIntentBudget() time.Duration {
	return progressEnvSeconds("GHOUL_PROGRESS_INTENT_BUDGET_SECONDS")
}

func progressTickerInterval(effectiveWindow time.Duration) time.Duration {
	if effectiveWindow <= 0 {
		effectiveWindow = agent.DefaultProgressWindow
	}
	interval := effectiveWindow / 4
	if interval > 30*time.Second {
		interval = 30 * time.Second
	}
	if interval < time.Second {
		interval = time.Second
	}
	return interval
}

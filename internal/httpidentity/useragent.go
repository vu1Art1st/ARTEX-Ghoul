// Ported from RuoJi6/ARTEX@c556195 internal/httpidentity/useragent.go
// Package httpidentity defines the explicit identity for target-facing HTTP requests.
package httpidentity

import (
	"crypto/rand"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/Autumn-27/artex/internal/envcompat"
)

// Keep these 20 standard desktop browser UA samples in sync with the standalone
// Python templates. Reviewed 2026-11-11; see HTTP_USER_AGENT.md for versions and
// vendor format references. Keep normal reduced platform/version fields and no
// tool identifiers, device-specific details or custom suffixes.
var userAgents = [...]string{
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/157.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/157.0.0.0 Safari/537.36",
	"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/157.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36",
	"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36",
	"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36",
	"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/157.0.0.0 Safari/537.36 Edg/157.0.0.0",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/157.0.0.0 Safari/537.36 Edg/157.0.0.0",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36 Edg/156.0.0.0",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36 Edg/156.0.0.0",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:159.0) Gecko/20100101 Firefox/159.0",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:159.0) Gecko/20100101 Firefox/159.0",
	"Mozilla/5.0 (X11; Linux x86_64; rv:159.0) Gecko/20100101 Firefox/159.0",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/27.1 Safari/605.1.15",
}

// UserAgent returns the configured printable ASCII value, or a random browser
// sample when unset, empty or malformed. Call once per logical request and reuse
// the selected value for redirects and retries.
func UserAgent() string {
	value := strings.Trim(envcompat.Get("GHOUL_HTTP_USER_AGENT", "ARTEX_HTTP_USER_AGENT"), " ")
	for _, c := range value {
		if c < 32 || c > 126 {
			return randomUserAgent(rand.Reader)
		}
	}
	if value != "" {
		return value
	}
	return randomUserAgent(rand.Reader)
}

func randomUserAgent(source io.Reader) string {
	index, err := rand.Int(source, big.NewInt(int64(len(userAgents))))
	if err != nil {
		return userAgents[0] // Keep a valid nonempty UA if system entropy fails.
	}
	return userAgents[index.Int64()]
}

// enabledProvider backs the UI switch: nil means "not wired", and the default
// (on) applies. The environment variable always wins so a deployment can pin it.
var enabledProvider atomic.Pointer[func() bool]

// SetEnabledProvider installs a runtime switch (usually a DB-backed setting).
func SetEnabledProvider(fn func() bool) {
	if fn == nil {
		enabledProvider.Store(nil)
		return
	}
	enabledProvider.Store(&fn)
}

// Enabled reports whether outbound HTTP should carry an explicit browser
// identity. On by default (source behavior); GHOUL_HTTP_IDENTITY=off, or the
// settings switch turned off, restores the previous Go default so operators can
// compare fingerprints.
func Enabled() bool {
	if v := strings.TrimSpace(envcompat.Get("GHOUL_HTTP_IDENTITY", "ARTEX_HTTP_IDENTITY")); v != "" {
		switch strings.ToLower(v) {
		case "off", "0", "false", "no", "disabled":
			return false
		}
		return true
	}
	if fn := enabledProvider.Load(); fn != nil {
		return (*fn)()
	}
	return true
}

// Apply selects an identity for this request; net/http preserves it on redirects.
// A disabled identity leaves the header untouched (previous behavior).
func Apply(req *http.Request) {
	if !Enabled() {
		return
	}
	req.Header.Set("User-Agent", UserAgent())
}

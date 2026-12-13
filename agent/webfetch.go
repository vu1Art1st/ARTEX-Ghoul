// Ported from RuoJi6/ARTEX@c556195 agent/webfetch.go
package agent

import (
	"github.com/Autumn-27/artex/internal/webfetch"
	"github.com/Autumn-27/norma/agentcore"
	actool "github.com/Autumn-27/norma/tool"
)

// newAgentSession installs ARTEX's configurable WebFetch before the SDK builds
// the registry, so every agent role sends the same explicit HTTP identity
// (random browser User-Agent unless GHOUL_HTTP_USER_AGENT overrides it) and
// keeps the proxy/TLS settings used for traffic recording.
//
// The SDK's own WebFetch cannot set request headers, so we replace it instead of
// enabling it; opts.EnableWebFetch is cleared to avoid registering twice.
func newAgentSession(opts agentcore.Options) *agentcore.Session {
	if opts.EnableWebFetch {
		opts.EnableWebFetch = false
		tools := make([]actool.CoreTool, 0, len(opts.Tools)+1)
		tools = append(tools, opts.Tools...)
		tools = append(tools, webfetch.New(actool.WebFetchConfig{
			Proxy:       opts.WebFetchProxy,
			CACert:      opts.WebFetchCACert,
			InsecureTLS: opts.WebFetchInsecureTLS,
		}))
		opts.Tools = tools
	}
	return agentcore.NewSession(opts)
}

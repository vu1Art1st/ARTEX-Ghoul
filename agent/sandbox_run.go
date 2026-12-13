// Ported from RuoJi6/ARTEX@c556195 agent/{chat,mainagent,planner,worker}.go
// (sandbox 分支接线)。
package agent

import (
	"context"

	"github.com/Autumn-27/artex/internal/sandbox"
	"github.com/Autumn-27/artex/traffic"
)

// beginSandboxRun switches one agent run onto its container sandbox when the
// manager is enabled. It returns the updated context (carrying the target), the
// host-side root the container workspace is mounted from, the proxy environment
// the bash tool must export, a release func, and whether the run is containerized.
//
// active=false means local mode: callers keep the P13 local isolation path.
func beginSandboxRun(ctx context.Context, target sandbox.Target, sessionID, proxyAddr, proxyCACert string) (context.Context, string, []string, func(), bool) {
	mgr := sandbox.Default()
	if mgr == nil || !mgr.Enabled() || !target.Valid() {
		return ctx, "", nil, func() {}, false
	}
	mgr.Acquire(target)
	release := func() { mgr.Release(target) }
	ctx = sandbox.WithTarget(ctx, target)
	hostRoot := mgr.Config().LocalRootFor(target)

	srcID := traffic.SourceIdentity{
		Scope:     string(target.Scope),
		OwnerID:   target.OwnerID,
		SessionID: sessionID,
	}
	var env []string
	if proxyURL := mgr.Config().ProxyURL; proxyAddr != "" && proxyCACert != "" && proxyURL != "" {
		env = mgr.ProxyEnvWithURL(traffic.FormatProxyContextURL(proxyURL, srcID))
	} else {
		env = mgr.ProxyEnv(proxyAddr != "")
	}
	return ctx, hostRoot, env, release, true
}

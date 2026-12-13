// Ported from RuoJi6/ARTEX@c556195 server/gateway_api.go（P26 透明网关）。
//
// 移植差异（如实记录）：源文件里 gateway policy 还需要「按容器代理路由」
// （proxy_routes.go 的 ContainerProxyRoute / route runtime），本仓库的代理配置是
// 全局 + 任务级 `egress_proxy_pool []string`，没有源侧那套 route 运行时，因此这里
// 只保留网关真正需要的两部分：策略下发（上游/SSRF/黑名单/容器 IP 归属）与事件
// 批量上报；容器路由部分恒为空，网关会退回「全局上游或直连」。

package server

import (
	"crypto/subtle"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"strings"

	"github.com/Autumn-27/artex/internal/envcompat"
	"github.com/Autumn-27/artex/internal/sandbox"
	"github.com/Autumn-27/artex/traffic"
)

// gatewaySettingsKey 保存网关的 UDP 策略 / DNS 上游 / 错误流量开关（设置页可改）。
const gatewaySettingsKey = "gateway_settings_json"

type gatewaySettings struct {
	UDPPolicy         string `json:"udp_policy,omitempty"`
	DNSUpstream       string `json:"dns_upstream,omitempty"`
	StoreErrorTraffic bool   `json:"store_error_traffic,omitempty"`
}

// maxGatewayBodyBytes caps the batch ingest body; events are small JSON records.
const maxGatewayBodyBytes = 4 << 20

func (s *Server) loadGatewaySettings() gatewaySettings {
	gs := gatewaySettings{UDPPolicy: "block_on_proxy"}
	if s.m == nil || s.m.pg == nil {
		return gs
	}
	raw, ok, err := s.m.pg.GetSetting(gatewaySettingsKey)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return gs
	}
	_ = json.Unmarshal([]byte(raw), &gs)
	gs.UDPPolicy = traffic.NormalizeUDPPolicy(gs.UDPPolicy)
	return gs
}

func (s *Server) gatewayToken() string {
	return strings.TrimSpace(envcompat.Get("GHOUL_GATEWAY_TOKEN", "ARTEX_GATEWAY_TOKEN"))
}

// authorizeGatewayRequest authenticates internal requests from ghoul-gateway.
// When the gateway token is configured, X-Artex-Gateway-Token must match exactly
// (constant-time). When unset, only loopback callers are permitted.
func (s *Server) authorizeGatewayRequest(r *http.Request) bool {
	expected := s.gatewayToken()
	if expected != "" {
		got := strings.TrimSpace(r.Header.Get("X-Artex-Gateway-Token"))
		return len(got) == len(expected) && subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
	}
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(strings.TrimSpace(host), "[]"))
	return ip != nil && ip.IsLoopback()
}

// getGatewayPolicy serves GET /api/internal/gateway/policy: the snapshot a
// gateway polls to decide upstream routing, SSRF blocking and attribution.
func (s *Server) getGatewayPolicy(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeGatewayRequest(r) {
		writeErr(w, http.StatusUnauthorized, "unauthorized gateway request")
		return
	}
	gs := s.loadGatewaySettings()
	snap := traffic.GatewayPolicySnapshot{
		GlobalUpstreamURL: strings.TrimSpace(s.m.GlobalProxy()),
		ContainerRoutes:   map[string]traffic.GatewayContainerRoute{},
		UDPPolicy:         gs.UDPPolicy,
		DNSUpstream:       gs.DNSUpstream,
		StoreErrorTraffic: gs.StoreErrorTraffic,
	}
	if tr := s.m.Traffic(); tr != nil {
		if ssrf := tr.SSRFGuardConfigSnapshot(); ssrf != nil && ssrf.Enabled {
			gp := &traffic.GatewaySSRFPolicy{Enabled: true, BlockPrivate: ssrf.BlockPrivate, BlockedHosts: ssrf.BlockedHosts}
			for _, c := range ssrf.BlockedCIDRs {
				if c != nil {
					gp.BlockedCIDRs = append(gp.BlockedCIDRs, c.String())
				}
			}
			for _, ip := range ssrf.InfraIPs {
				if ip != nil {
					gp.InfraIPs = append(gp.InfraIPs, ip.String())
				}
			}
			snap.SSRF = gp
		}
		snap.PassthroughHosts = tr.PassthroughHosts()
	}

	rules := s.loadCustomEgressBlacklist()
	if s.egressBlacklistSyncAssetEnabled() && s.m.pg != nil {
		if globalAssets, err := s.m.pg.ListAssetInterceptRules(); err == nil {
			rules = append(rules, translateAssetInterceptRules(globalAssets)...)
		}
	}
	snap.BlacklistRules = rules

	if mgr := sandbox.Default(); mgr != nil && mgr.Enabled() {
		ipSnap := mgr.ContainerIPSnapshot()
		snap.ContainerIPs = make(map[string]traffic.SourceIdentity, len(ipSnap))
		taskIDs := map[string]struct{}{}
		for ip, ci := range ipSnap {
			snap.ContainerIPs[ip] = traffic.SourceIdentity{
				Scope:       string(ci.Scope),
				OwnerID:     ci.OwnerID,
				ContainerID: ci.ContainerID,
				SrcIP:       ip,
			}
			if ci.Scope == sandbox.ScopeTask && ci.OwnerID != "" {
				taskIDs[ci.OwnerID] = struct{}{}
			}
		}
		if s.egressBlacklistSyncAssetEnabled() && s.m.pg != nil && len(taskIDs) > 0 {
			snap.TaskRules = make(map[string][]traffic.EgressBlacklistRule, len(taskIDs))
			for tid := range taskIDs {
				if tr := s.loadTaskEgressRules(tid); len(tr) > 0 {
					snap.TaskRules[tid] = tr
				}
			}
		}
	}
	writeJSON(w, 200, snap)
}

// postGatewayEvents serves POST /api/internal/gateway/events: gateway batches of
// net flows / DNS queries / block events are written into the traffic index.
func (s *Server) postGatewayEvents(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeGatewayRequest(r) {
		writeErr(w, http.StatusUnauthorized, "unauthorized gateway request")
		return
	}
	var batch traffic.GatewayEventBatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxGatewayBodyBytes)).Decode(&batch); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid batch payload")
		return
	}
	tr := s.m.Traffic()
	if tr == nil {
		writeJSON(w, 200, map[string]any{"ingested": 0})
		return
	}
	ingested := 0
	for _, nf := range batch.NetFlows {
		if err := tr.RecordNetFlow(nf); err == nil {
			ingested++
		}
	}
	for _, dq := range batch.DNSQueries {
		if err := tr.RecordDNSQuery(dq); err == nil {
			ingested++
		}
	}
	for _, ev := range batch.BlockEvents {
		tr.RecordBlockEvent(ev)
		ingested++
	}
	writeJSON(w, 200, map[string]any{"ingested": ingested})
}

// startEmbeddedTransparentGatewayIfConfigured optionally launches an in-process
// TransparentGateway when bare-metal Linux operators set the embedded listener
// addresses directly on ghoul (GHOUL_EMBEDDED_TRANSPARENT_TCP/DNS/UDP, with the
// ARTEX_* names accepted as fallback).
func (s *Server) startEmbeddedTransparentGatewayIfConfigured() {
	tr := s.m.Traffic()
	if tr == nil {
		return
	}
	tcpAddr := strings.TrimSpace(envcompat.Get("GHOUL_EMBEDDED_TRANSPARENT_TCP", "ARTEX_EMBEDDED_TRANSPARENT_TCP"))
	dnsAddr := strings.TrimSpace(envcompat.Get("GHOUL_EMBEDDED_TRANSPARENT_DNS", "ARTEX_EMBEDDED_TRANSPARENT_DNS"))
	udpAddr := strings.TrimSpace(envcompat.Get("GHOUL_EMBEDDED_TRANSPARENT_UDP", "ARTEX_EMBEDDED_TRANSPARENT_UDP"))
	if tcpAddr == "" && dnsAddr == "" && udpAddr == "" {
		return
	}
	mitmAddr := strings.TrimSpace(s.m.ProxyAddr())
	if strings.HasPrefix(mitmAddr, ":") {
		mitmAddr = "127.0.0.1" + mitmAddr
	}
	gw := traffic.NewTransparentGateway(traffic.TransparentConfig{
		TCPAddr:       tcpAddr,
		DNSAddr:       dnsAddr,
		UDPAddr:       udpAddr,
		MITMProxyAddr: mitmAddr,
	}, traffic.LocalTransparentBackend{T: tr})
	if err := gw.Start(); err != nil {
		log.Printf("[gateway] embedded transparent gateway start failed: %v", err)
		return
	}
	s.embeddedGW = gw
	log.Printf("[gateway] embedded transparent gateway started tcp=%q dns=%q udp=%q", tcpAddr, dnsAddr, udpAddr)
}

// stopEmbeddedTransparentGateway closes the in-process gateway (idempotent).
func (s *Server) stopEmbeddedTransparentGateway() {
	if s.embeddedGW == nil {
		return
	}
	_ = s.embeddedGW.Close()
	s.embeddedGW = nil
}

// updateGatewaySettings serves PUT /api/proxy/gateway/settings and applies the
// new UDP policy / DNS upstream / error-traffic toggle to the live proxy.
func (s *Server) updateGatewaySettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UDPPolicy         *string `json:"udp_policy"`
		DNSUpstream       *string `json:"dns_upstream"`
		StoreErrorTraffic *bool   `json:"store_error_traffic"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	gs := s.loadGatewaySettings()
	if req.UDPPolicy != nil {
		gs.UDPPolicy = traffic.NormalizeUDPPolicy(*req.UDPPolicy)
	} else {
		gs.UDPPolicy = traffic.NormalizeUDPPolicy(gs.UDPPolicy)
	}
	if req.DNSUpstream != nil {
		gs.DNSUpstream = strings.TrimSpace(*req.DNSUpstream)
	}
	if req.StoreErrorTraffic != nil {
		gs.StoreErrorTraffic = *req.StoreErrorTraffic
	}
	if s.m.pg != nil {
		if b, err := json.Marshal(gs); err == nil {
			_ = s.m.pg.SetSetting(gatewaySettingsKey, string(b))
		}
	}
	if tr := s.m.Traffic(); tr != nil {
		tr.SetGatewaySettings(gs.UDPPolicy, gs.DNSUpstream)
		tr.SetStoreErrorTraffic(gs.StoreErrorTraffic)
	}
	writeJSON(w, 200, gs)
}

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Autumn-27/artex/xlog"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/egress"
	"github.com/Autumn-27/artex/hosttools"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/internal/httpidentity"
	"github.com/Autumn-27/artex/internal/toolguard"
	"github.com/Autumn-27/artex/llmpool"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/artex/report"
	"github.com/Autumn-27/artex/session"
	"github.com/Autumn-27/artex/shared"
	stagepkg "github.com/Autumn-27/artex/stage"
	"github.com/Autumn-27/artex/traffic"
	"github.com/Autumn-27/artex/tunnel"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/Autumn-27/norma/transcript"
)

// Runtime behavior switches (default on). Stored as settings so the UI can flip
// them without a redeploy; the GHOUL_* environment variables still win.
const (
	settingRuntimeHTTPIdentity = "runtime.http_identity"
	settingRuntimeToolGuard    = "runtime.tool_guard"
)

// BuildVersion is the backend application version, injected from cmd/ghoul at
// startup (which in turn gets it from -ldflags "-X main.version=<tag>").
// Defaults to "dev" for local builds. Exposed to the frontend via GET /api/health.
var BuildVersion = "dev"

// Server exposes the Ghoul backend over a JSON HTTP API for the shadcn/ui
// frontend.
type Server struct {
	m      *Manager
	engine *Engine
	ctx    context.Context
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B1 审核闸门）
	// reviewRunner 是审核预审/自动处置轮句柄；送审/重送后经 wakeReviewRunner 即时唤醒。
	reviewRunner *ReviewRunner

	skillDir string // root directory for skill subdirectories
	dataDir  string // runtime data directory (sandbox/P26 needs it)
	// P26（RuoJi6/ARTEX@c556195 server/gateway_api.go）：进程内透明网关句柄，
	// 仅在设置了 GHOUL_EMBEDDED_TRANSPARENT_* 时非空，停机时关闭。
	embeddedGW *traffic.TransparentGateway
	jwtKey     []byte              // HS256 signing key loaded from / generated into dataDir/jwt.key
	stage      *stagepkg.Manager   // 受管文件投递暂存(F13,见 stage.go);nil = 降级关闭
	sessReg    *session.Registry   // 立足点会话注册表(期 1a,见 session.go);nil = DB 未就绪
	sessStore  *db.SessionStore    // 会话落库访问层(secret AES-GCM,密钥由 jwtKey 派生)
	credStore  *db.CredentialStore // 凭据落库访问层(期 2,secret AES-GCM,与 sessions 不同域标签)
	reverse    *PenelopeHandler    // 反弹 shell handler(期 5,见 reverse.go);nil = DB 未就绪
	tunnels    *tunnel.Manager     // 多层代理隧道(期 3a,见 tunnel.go);nil = DB 未就绪
	basicAuth  basicAuthGate
	vulnIntel  *vulnIntelService
	c2         *c2Service
	shared     *shared.Service
	installer  *hosttools.Installer
	jobs       hosttools.JobRunner

	// concMu serializes concurrency-cap decisions (admission + reconcile) so a
	// scheduler tick and an HTTP settings change / task creation can't both count
	// free slots off the same snapshot and over-promote past the limit.
	concMu sync.Mutex

	// BaaRai B3：代理池健康检查 in-flight 去重。
	proxyChecks sync.Map
	// Pojun B4：文档预览 worker 状态。
	previewMu      sync.Mutex
	previewOnce    sync.Once
	previewQ       chan int64
	previewStop    chan struct{}
	previewWG      sync.WaitGroup
	previewStopped atomic.Bool
	previewIDs     map[int64]bool

	// ssJobMu bounds ScopeSentry background sync concurrency and resume ownership.
	// Ported from sharenjun/ARTEX-main@cf084b8 server/server.go.
	ssJobMu sync.Mutex

	// P19（RuoJi6/ARTEX@c556195 server/mcp_server.go）：MCP 服务端状态。
	// mcpCreateMu 串行化「限额检查 + 建任务」，避免同一令牌的并发请求都按同一份计数通过。
	mcpCreateMu sync.Mutex
	// mcpStoreOverride 仅供测试注入内存/桩存储；生产始终走 s.m.pg。
	mcpStoreOverride mcpStore

	cfgMu     sync.Mutex
	chatAgent *agent.ChatAgent // conversational runner for the chat page; nil w/o LLM
	// llmProv is the fully-decorated global provider (recorder + failover chain)
	// installed by applyLLM. Task routers use it after an explicit chain is cleared.
	llmProv   llm.Provider
	llmDirect llm.Provider // concrete global provider, before any failover pool
	llmCfg    agent.Config // current LLM config (key not exposed)
	llmOn     bool
	llmProf   string // active LLM profile name (for llmrec tagging)

	// chatBusy guards the per-task main-agent run: the chat handler launches the
	// agent on the server's background ctx (not the request ctx) and returns
	// immediately, so a page reload / proxy timeout can't abort a live run. This
	// map serializes turns per task — one main-agent run at a time per task, so
	// concurrent messages don't corrupt the shared exp<id>-main transcript.
	chatMu   sync.Mutex
	chatBusy map[string]bool
	// chatCancel holds the cancel func for each in-flight conversation run (keyed by
	// convBusyKey), so a manual stop can abort JUST that session's agent run. Set/
	// cleared alongside chatBusy under chatMu. Aborting a run does NOT touch the P3
	// trigger queue — the drain goroutine simply proceeds to the next queued fire.
	chatCancel map[string]context.CancelCauseFunc

	// triggerQ buffers P3 trigger fires PER AGENT. A per-agent "pump" launches runs up
	// to a concurrency limit derived from the agent's策略: serial → limit 1 (+ optional
	// merge); parallel → limit = trigger_max_parallel (0=∞), no merge. triggerActive
	// counts in-flight runs per agent (replaces a boolean drain flag); a run's
	// completion decrements it and re-pumps to fill the freed slot. triggerCfg caches
	// the agent's last-read策略 so the pump never queries the DB while holding queueMu.
	// Distinct agents always run concurrently. Queue is in-memory (matches chatBusy); a
	// restart drops pending fires — the scheduler re-fires from watermarks next tick.
	queueMu       sync.Mutex
	triggerQ      map[string][]triggeredRun
	triggerActive map[string]int
	triggerCfg    map[string]triggerBehavior

	// profChatAgents caches a per-profile ChatAgent (chat page), keyed by profile id.
	// Built lazily on first use; invalidated when any profile is saved/activated/deleted
	// so edits take effect.
	profMu         sync.Mutex
	profChatAgents map[int64]*agent.ChatAgent // per-profile ChatAgent cache (chat page)

	// provByProfile caches ONE provider per LLM profile id so every agent bound or
	// pinned to the same profile shares a single provider instance — hence one rate
	// limiter. applyLLM also resolves the persisted global-active profile through this
	// cache, so global fallback and task chains do not accidentally double the
	// configured request rate. Cleared on profile edits, then repopulated by active reapply.
	provCacheMu     sync.Mutex
	provByProfile   map[int64]*provEntry
	provByRoleModel map[profileModelKey]*provEntry
	provCacheGen    uint64

	// llmHealth is the process-wide circuit-breaker state for LLM failover (轮询).
	// It deliberately lives OUTSIDE the provider caches: rebuilding the chain
	// (saving an unrelated profile, flipping a setting) must not erase what we
	// learned about which backends are out of credit / rate-limited.
	llmHealth *llmpool.Registry

	// Explicit task chains use one task-scoped dynamic provider shared by goals,
	// planner, workers, and the main agent. Bundles are stable; their runtime reads
	// the persisted current profile at every new LLM call.
	taskAgentMu sync.Mutex
	taskAgents  map[string]*taskAgentBundle

	// Cold task archives run through one persistent FIFO worker. The buffered wake
	// channel coalesces enqueue bursts; the database remains the source of truth.
	archiveWake chan struct{}
	archiveWG   sync.WaitGroup
	side        *sideQuestionState
}

// provEntry is a cached provider + its config for one LLM profile id.
type provEntry struct {
	prov llm.Provider
	cfg  agent.Config
}

// triggeredRun is one queued P3 trigger fire awaiting its turn for an agent.
// taskID + mergeable let the drainer coalesce several event triggers (finding/goal)
// from the SAME task into one conversation before it starts (interval fires don't merge).
// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B4）：显式派发调用引用，
// 会话创建后回填 finding_agent_invocations.conversation_id。
type findingInvocationRef struct {
	agentKey  string
	findingID int64
}

type triggeredRun struct {
	agentKey  string
	title     string
	message   string // 事件正文(触发语 + 工具/入参/返回等);不含任务描述/目标头
	taskID    int64  // source task for finding/goal triggers; 0 for interval/none
	taskDesc  string // 任务描述(任务级,同任务相同);合并时只渲染一次
	taskGoal  string // 任务目标(任务级,同任务相同);合并时只渲染一次
	mergeable bool   // true for finding/goal event triggers (merge by taskID)
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B4）
	invocations []findingInvocationRef
}

func New(ctx context.Context, m *Manager, skillDir string, dataDir string, keyDir string) *Server {
	key, err := loadOrCreateJWTKey(keyDir, dataDir)
	if err != nil {
		log.Fatalf("[auth] JWT key: %v", err)
	}
	if err := db.InitProxyPoolKey(key); err != nil {
		log.Printf("[proxy-pool] encryption key init failed: %v", err)
	}
	s := &Server{m: m, engine: NewEngine(m), ctx: ctx, skillDir: skillDir, dataDir: dataDir, jwtKey: key, chatBusy: map[string]bool{},
		chatCancel: map[string]context.CancelCauseFunc{}, triggerQ: map[string][]triggeredRun{},
		triggerActive: map[string]int{}, triggerCfg: map[string]triggerBehavior{},
		profChatAgents: map[int64]*agent.ChatAgent{},
		provByProfile:  map[int64]*provEntry{}, llmHealth: newLLMHealthRegistry(m.pg),
		taskAgents: map[string]*taskAgentBundle{}, archiveWake: make(chan struct{}, 1)}
	s.wireResourceReleasers()
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B3）：执行器 agent 的 LLM 装配回调。
	s.engine.providerFn = s.providerForProfile
	s.engine.roleProviderFn = func(id int64, role string) (llm.Provider, bool) {
		prov, _, ok := s.providerForRole(id, role)
		return prov, ok
	}
	s.initSideQuestions()
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B1 审核闸门）：
	// 幂等补齐审核写工具的 ask 拦截规则，并启动审核轮（周期扫描待审意图）。
	if m != nil && m.pg != nil {
		s.seedReviewIntercept()
		// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B6）：planner 拦截规则库播种 + 旧名迁移。
		s.seedPlannerInterceptRules()
		// B11（0.1.8）：worker 反蜜罐规则（禁用态播种，幂等）。
		s.seedWorkerInterceptRules()
		s.reviewRunner = newReviewRunner(s)
		go s.reviewRunner.Run(ctx)
	}
	// Ported from sharenjun/ARTEX-main@cf084b8 server/server.go —— 启动时把上次中断的同步标记为
	// interrupted 并允许在历史页恢复，避免运行记录永远停在 running。
	if err := s.recoverSSSyncRuns(); err != nil {
		log.Printf("[sync] recover interrupted runs: %v", err)
	}
	if sharedSvc, err := shared.New(dataDir, m.pg); err != nil {
		log.Printf("[shared] disabled: %v", err)
	} else {
		s.shared = sharedSvc
		s.installer = hosttools.NewInstaller(ctx, m.pg, sharedSvc, s.installProxy)
		s.jobs = s.installer
		remote := hosttools.RemoteFromEnv(s.installProxy)
		if remote != nil {
			s.jobs = remote
		}
		if remote == nil {
			if err := m.pg.RecoverHostInstallJobs(ctx); err != nil {
				log.Printf("[hostenv] recover jobs: %v", err)
			}
		}
	}
	if m.pg != nil {
		// Ported from RuoJi6/ARTEX@c556195: the UA identity and the per-command
		// resource guard are runtime switches (default on). The environment
		// variables GHOUL_HTTP_IDENTITY / GHOUL_TOOL_GUARD still take precedence.
		httpidentity.SetEnabledProvider(func() bool { return m.pg.GetBool(settingRuntimeHTTPIdentity, true) })
		toolguard.SetEnabledProvider(func() bool { return m.pg.GetBool(settingRuntimeToolGuard, true) })
		if err := s.basicAuth.load(m.pg); err != nil {
			log.Printf("[auth] HTTP Basic Auth 配置加载失败，已保持关闭: %v", err)
		}
		// P17 审批页旁路问答的保留策略：只清「审批已终结且超过保留期」的历史。
		s.startApprovalSideRetention(ctx)
		s.vulnIntel = newVulnIntelService(m.pg, dataDir)
		if s.m != nil {
			s.vulnIntel.resources = s.m.resources
		}
		s.vulnIntel.wireAgentTools()
		go s.vulnIntel.Run(ctx)
		if c2 := newC2Service(m.pg, key); c2 != nil {
			s.c2 = c2
			c2.start(ctx)
		}
	}
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B8）：启动时应用已存日志级别。
	if m.pg != nil {
		if v, ok, err := m.pg.GetSetting("log_level"); err == nil && ok {
			xlog.SetLevel(v)
		}
	}
	// 熔断阈值/冷却是失败路径上的热参数，启动时把全局重试策略推给 Registry 一次；
	// 之后每次保存策略再推一次（saveLLMRetryPolicy）。
	s.applyRetryPolicy()
	// Every task uses a stable task router. An empty explicit chain is resolved by
	// that router through Agent bindings and then the global provider, so adding a
	// first chain to a running task takes effect on its very next LLM call.
	s.engine.SetAuthoritativeAgentResolver(func(t *Task) (*agent.Planner, *agent.Worker) {
		if !s.taskRuntimeAvailable(t, "planner", "worker") {
			return nil, nil
		}
		b := s.agentsForTask(t)
		return b.pl, b.wk
	})
	// Ported from sharenjun/ARTEX-main@cf084b8 server/server.go（B6）：Worker 模型池按
	// 稳定槽位解析 runtime；池为空时 workerForTask 原样返回任务级单 worker。
	s.engine.SetWorkerResolver(func(t *Task, name string) *agent.Worker {
		if !s.taskRuntimeAvailable(t, "worker") {
			return nil
		}
		return s.workerForTask(t, name)
	})
	// Global readiness (Ready()/llm_configured): a global active LLM provider is
	// installed. Task-level runnability is separate (ReadyFor → the resolver above).
	s.engine.SetReadiness(func() bool {
		s.cfgMu.Lock()
		defer s.cfgMu.Unlock()
		return s.llmOn
	})
	// Wire DB-stored prompt templates into the agents (新版方案 §3.3 / §5a). With no
	// override row, agents keep their built-in defaults — behavior is unchanged.
	if m.pg != nil {
		agent.PromptOverride = func(key string) (string, bool) {
			a, err := m.pg.GetAgentByKey(key)
			if err != nil || a == nil {
				return "", false
			}
			t, err := m.pg.CurrentPrompt(a.ID)
			if err != nil || t == "" {
				return "", false
			}
			return t, true
		}
		// Wire DB-stored wrap-up (settlement) prompts. Empty column → built-in default.
		agent.WrapupOverride = func(key string) (string, bool) {
			a, err := m.pg.GetAgentByKey(key)
			if err != nil || a == nil || a.WrapupPrompt == "" {
				return "", false
			}
			return a.WrapupPrompt, true
		}
		// Wire DB-stored wrap-up turn budgets. 0 / missing → built-in per-agent default.
		agent.WrapupMaxTurnsOverride = func(key string) (int, bool) {
			a, err := m.pg.GetAgentByKey(key)
			if err != nil || a == nil || a.WrapupMaxTurns <= 0 {
				return 0, false
			}
			return a.WrapupMaxTurns, true
		}
		// Wire DB-stored TASK-TIMEOUT wrap-up prompt/turns (worker/planner). Empty/0 → default.
		agent.WrapupTaskTimeoutOverride = func(key string) (string, bool) {
			a, err := m.pg.GetAgentByKey(key)
			if err != nil || a == nil || a.TaskTimeoutWrapupPrompt == "" {
				return "", false
			}
			return a.TaskTimeoutWrapupPrompt, true
		}
		agent.WrapupTaskTimeoutTurnsOverride = func(key string) (int, bool) {
			a, err := m.pg.GetAgentByKey(key)
			if err != nil || a == nil || a.TaskTimeoutWrapupMaxTurns <= 0 {
				return 0, false
			}
			return a.TaskTimeoutWrapupMaxTurns, true
		}
		mcpRuntimeHook = func() (int, int, bool) {
			return s.mcpMaxConcurrentPerServer(), s.mcpMaxConcurrentTotal(), s.mcpStructuredContentEnabled()
		}
		// Sophon absorption B4: dynamic PATH provider (registry paths + tools dirs + extra).
		agent.ToolPathProvider = func(ctx context.Context) []string { return s.agentToolSearchPaths(ctx) }
		yamlToolPathProvider = func(ctx context.Context) []string { return s.agentToolSearchPaths(ctx) }
		wireAgentAugment(m.pg, s.skillDir, s.hostTools) // 可见 skills/MCP + 流量/编排 host 工具装配进 agent 工具集
		domainReg := buildDomainReg(m.Assets())
		wireTools(m.pg, domainReg) // 内置工具表：按 agent 过滤 + 覆盖描述/schema + 注入默认值
		s.seedC2Tools()
		s.seedToshellMCP()
		// Ported from sharenjun/ARTEX-main@cf084b8 server/orchestration.go（B3）：
		// 给已存在的 prove_goal/goal_met 工具行补上可选的 remaining_work 参数
		// （幂等、只补缺失属性，不重置用户自定义 schema）。开关关闭时不补——保持
		// 关闭态 tools 表与移植前一致。
		if completionReviewEnabled() {
			s.seedCompletionTools()
		}
		seedPrompts(m.pg) // 内置 agent 默认提示词正文播种进 agent_prompts(仅空时)
		// Ported from IcebergN2026/artex-ld@f89a374 server/assembly.go（B2）：
		// 内置模板库（planner/worker 默认+五领域）与六场景分类预设的幂等播种。
		seedPromptTemplateLibrary(m.pg)
		// Ported from IcebergN2026/artex-ld@f89a374 server/credential_migration.go（B7）：
		// 存量 assets.auth 一次性回填为 asset_credentials 的 discovered 关系。
		s.migrateLegacyAssetAuth()
		s.seedOrchestrationTools()                          // P2 跨任务编排工具 seed 进 tools 表(可按 agent 绑定)
		s.seedAgentToolTools(ctx)                           // Sophon B4: 注册表 5 工具 seed + 默认绑定（运行时按开关过滤）
		if err := s.seedToolCatalogTools(ctx); err != nil { // Sophon B3: catalog 4 工具 seed + 绑定
			log.Printf("[tool-catalog] seed 失败: %v", err)
		}
		toolCatalogStatusForProbe = func(ctx context.Context, name string) (map[string]any, bool) {
			return s.toolCatalogProbeStatus(ctx, name)
		}
		toolCatalogPathLookup = func(ctx context.Context, name string) (string, bool) {
			p := s.registeredToolPath(ctx, name)
			return p, p != ""
		}
		s.wirePayloadArtifactHook()
		s.wirePayloadGodzillaGenerator()
		s.seedPayloadTools(ctx)
		if err := s.seedYAMLTools(ctx); err != nil { // Sophon B2: YAML 工具 seed（关闭时 no-op；不覆盖已有行）
			log.Printf("[yaml-tools] seed 失败: %v", err)
		}
		s.ensureYAMLInterceptTools() // 执行类 YAML 工具默认进入拦截规则体系（与 Bash 同链）
		s.initStage(dataDir)         // F13 受管文件投递暂存;失败降级为关闭
		s.initSessions()             // 期 1a 立足点会话:Registry + 启动恢复
		s.seedSessionTools()
		s.initCredentials() // 期 2 凭据一等实体
		s.seedCredentialTools()
		if err := s.seedFindingVerifier(); err != nil { // 反证验证 agent(需求二方案甲)
			log.Printf("[verifier] seed 失败: %v", err)
		}
		s.initReverse(dataDir) // 期 5 反弹 handler:penelope 受管进程 + 上期 reverse 会话诚实标 dead
		s.seedReverseTools()
		s.initTunnels(dataDir) // 期 3a:chisel/suo5 受管隧道 + 健康巡检
		s.seedTunnelTools()
		// P26（RuoJi6/ARTEX@c556195 server/server.go）：装配容器沙箱管理器、应用设置页
		// 覆盖项、按需启动进程内透明网关；默认 mode=local 时只记一行日志。
		s.initSandbox()
		if err := m.pg.RecoverInterruptedFindingMergeJobs(ctx); err != nil {
			log.Printf("[finding-merger] 恢复中断任务失败: %v", err)
		}
		if err := m.pg.EnsureTaskArtifactsTable(); err != nil {
			log.Printf("[artifacts] task_artifacts 建表失败: %v", err)
		}
		if err := s.seedFindingRetester(); err != nil {
			log.Printf("[retester] seed: %v", err)
		}
		go s.evidenceStore().RunGC(s.ctx)
		go s.runTrafficRetention(s.ctx)
		s.reloadRewriteRules()
		egress.SetProfile(startupNoiseProfile(m.pg))
		s.seedPythonInterpreter()     // 自定义脚本工具:开机检测 python 解释器入库(仅空时)
		go newScheduler(s).Run(s.ctx) // P3 触发器调度(定时/finding/目标事件),仅自定义 agent
		// 漏洞 IM 推送投递引擎。与 Scheduler 并列但独立：推送的实时性要求(3s)
		// 与触发器的业务节奏不同，且两者失败互不牵连——推送卡住不该影响 agent 触发。
		go newNotifier(s).Run(s.ctx)
		// Fill the tool cache for any enabled MCP that has none yet (notably the
		// seeded browser MCP on first run). Async so it never blocks startup.
		go s.discoverEmptyMCPsOnStartup()
		logSink.SetDB(ctx, m.pg) // restore last 100 log rows and enable async persistence
	}
	// precedence: persisted DB config > env.
	if cfg, ok := s.loadLLMConfig(); ok {
		if err := s.applyLLM(cfg); err != nil {
			log.Printf("[engine] saved LLM config init failed — engine idle: %v", err)
		} else {
			log.Printf("[engine] LLM configured from DB: %s / %s", cfg.Provider(), cfg.Model)
		}
	} else if cfg, ok := agent.FromEnv(); ok {
		if err := s.applyLLM(cfg); err != nil {
			log.Printf("[engine] env provider init failed — engine idle: %v", err)
		} else {
			log.Printf("[engine] LLM configured from env: %s / %s", cfg.Provider(), cfg.Model)
		}
	} else {
		log.Printf("[engine] no LLM provider configured — engine idle until set via /api/llm or env")
	}
	s.restoreTaskRuntimes()
	if s.m != nil {
		recoveryCtx := context.Background()
		if ctx != nil {
			recoveryCtx = context.WithoutCancel(ctx)
		}
		s.m.reconcileResourceRecovery(recoveryCtx)
	}
	if m.pg != nil {
		go s.runWindowGuard(s.ctx)
	}
	// 批 5 B2 出口审查:启动时向进程级共享 EgressGuard 注册平台敏感指纹。
	s.registerEgressFingerprints()
	go s.reconcileConcurrency()
	s.startTaskArchiveWorker()
	s.wireInterceptReviewer() // LLM 兜底审批:未命中拦截规则的命令交给模型判定
	// C1（B12）：内建 worker 反蜜罐规则 deny → 资产排除 + 系统事实 + 停止 work。
	s.wireInterceptHoneypot()
	if m != nil && m.pg != nil {
		s.auditResolvedFeatureFlags()
	}
	return s
}

// Restored deadline and worker loops must inherit the same context as new tasks,
// including the side-question checkpoint publisher installed during startup.
func (s *Server) restoreTaskRuntimes() {
	m := s.m
	// reload tasks persisted on disk so the task list survives a restart, and
	// restore persisted paused state (so a task paused before restart stays paused).
	for _, t := range m.LoadExisting() {
		lifecycle := t.lifecycleSnapshot()
		// clear stale 'running' intents from a prior crash/restart (no live worker
		// owns them) so they re-claim instead of spinning forever in the UI.
		if n, _ := t.Store.ResetRunningIntents(); n > 0 {
			log.Printf("[engine] task %s 重置 %d 个残留 running 意图为 open", t.ID, n)
		}
		if lifecycle.Paused {
			s.engine.Pause(t.ID, agent.AbortPausedOnReload)
		}
		// 任务级超时:为每个未终态、带 timeout 的任务起 deadline 协调器,独立于 planner/worker
		// loop——非活跃任务重启后也能在到点后被收尾(deadline 已过则立即走收尾时序)。
		if !isTerminalStatus(lifecycle.Status) {
			s.engine.startDeadlineCoordinator(s.ctx, t)
		}
	}
	s.pauseOutsideRunWindows()
	// Restore every task that had already been admitted before shutdown. Starting
	// only the active UI task left other non-queued tasks counted as concurrency
	// occupants without live loops, which could permanently block the persistent
	// FIFO. Paused loops remain idle; queued tasks are admitted below as slots allow.
	for _, t := range m.List() {
		lifecycle := t.lifecycleSnapshot()
		window := t.windowSnapshot()
		if !(lifecycle.Status == "created" && !window.startsAt.IsZero()) && !lifecycle.Queued && !isTerminalStatus(lifecycle.Status) && window.allowed(time.Now()) {
			s.engine.Run(s.ctx, t)
		}
	}
}

// agentMaxTurns returns the configured max_turns for an agent key (0 = unlimited,
// also the fallback when no DB or no row).
func (s *Server) agentMaxTurns(key string) int {
	if s.m.pg == nil {
		return 0
	}
	a, err := s.m.pg.GetAgentByKey(key)
	if err != nil || a == nil {
		return 0
	}
	return a.MaxTurns
}

// agentRunSeconds returns the configured wall-clock run budget (seconds) for an
// agent key (0 = unlimited; 1200 fallback when no DB or no row, matching schema).
func (s *Server) agentRunSeconds(key string) int {
	if s.m.pg == nil {
		return 1200
	}
	a, err := s.m.pg.GetAgentByKey(key)
	if err != nil || a == nil {
		return 1200
	}
	return a.RunSecs
}

// loadLLMConfig reads the active LLM profile from PG (llm_profiles).
func (s *Server) loadLLMConfig() (agent.Config, bool) {
	p, err := s.m.pg.ActiveProfile()
	if err != nil || p == nil {
		return agent.Config{}, false
	}
	cfg := agent.ConfigFrom(p.Format, p.Model, p.BaseURL, p.APIKey, p.Proxy)
	cfg.RatePerSecond, cfg.RatePerMinute = p.RatePerSecond, p.RatePerMinute
	cfg.ContextWindowK = p.ContextWindowK
	cfg.ThinkingType = p.ThinkingType
	cfg.ReasoningEffort = p.ReasoningEffort
	cfg.Stream = p.Streaming
	cfg.MaxTokens, cfg.MaxTokensField = p.MaxTokens, p.MaxTokensField
	cfg.SessionHeaderKey = p.SessionHeaderKey
	cfg.Vision = s.profileVisionEnabled(p)
	s.applyProfileRetry(&cfg, p)
	if cfg.APIKey == "" {
		return cfg, false
	}
	s.cfgMu.Lock()
	s.llmProf = p.Name
	s.cfgMu.Unlock()
	return cfg, true
}

// saveLLMConfig persists the LLM config as the active "default" profile in PG.
func (s *Server) saveLLMConfig(cfg agent.Config) error {
	// cfg.Provider() already returns one of the three valid format strings
	// (anthropic / openai / openai-responses), matching the DB CHECK constraint.
	format := cfg.Provider()
	var id int64
	// 这个 legacy 端点的请求体不含轮询/收发/输出上限参数,故把库里已存的值原样带回 —
	// 否则每次保存都会把 profile 的 priority、pool_exclude、streaming 以及输出上限
	// (max_tokens / max_tokens_field)悄悄重置成零值。
	var priority int
	var poolExclude bool
	streaming := true // 旧库/新建默认流式
	var maxTokens int
	var maxTokensField string
	var sessionHeaderKey string
	var retry db.RetryOverride
	var vision string
	var roleModelOverrides map[string]string
	if profs, _ := s.m.pg.ListProfiles(); profs != nil {
		for _, p := range profs {
			if p.Name == "default" {
				id, priority, poolExclude, streaming = p.ID, p.Priority, p.PoolExclude, p.Streaming
				maxTokens, maxTokensField = p.MaxTokens, p.MaxTokensField
				sessionHeaderKey = p.SessionHeaderKey
				retry = p.Retry
				vision = p.Vision
				roleModelOverrides = p.RoleModelOverrides
				break
			}
		}
	}
	newID, err := s.m.pg.SaveProfile(&db.LLMProfile{
		ID: id, Name: "default", Format: format, Model: cfg.Model, BaseURL: cfg.BaseURL, Proxy: cfg.Proxy,
		APIKey: cfg.APIKey, RatePerSecond: cfg.RatePerSecond, RatePerMinute: cfg.RatePerMinute,
		ContextWindowK: cfg.ContextWindowK, ThinkingType: cfg.ThinkingType, ReasoningEffort: cfg.ReasoningEffort, IsDefault: true,
		Priority: priority, PoolExclude: poolExclude, Streaming: streaming,
		MaxTokens: maxTokens, MaxTokensField: maxTokensField, SessionHeaderKey: sessionHeaderKey,
		Retry: retry, Vision: vision,
		RoleModelOverrides: roleModelOverrides,
	})
	if err != nil {
		return err
	}
	return s.m.pg.SetActiveProfile(newID)
}

// reapplyActiveProfile hot-reloads the engine from the active DB profile so that
// saving or activating a profile takes effect without a restart. Best-effort:
// logs on failure and leaves the running engine untouched.
func (s *Server) reapplyActiveProfile() {
	cfg, ok := s.loadLLMConfig()
	if !ok {
		return
	}
	if err := s.applyLLM(cfg); err != nil {
		log.Printf("[engine] reapply active profile failed: %v", err)
		return
	}
	log.Printf("[engine] LLM reapplied from active profile: %s / %s", cfg.Provider(), cfg.Model)
}

// webSearchFor gates the global web-search opts (backend/key) by an agent's own
// web_search flag: the backend/key come from the global config, each agent decides on/off.
func (s *Server) webSearchFor(key string) agent.WebSearchOpts {
	o := s.m.WebSearchOpts()
	if a, err := s.m.pg.GetAgentByKey(key); err != nil || a == nil || !a.WebSearch {
		o.Enabled = false
	}
	return o
}

// uaForTask 返回本任务稳定分配的客户端 UA(批 5 B4):池子读 settings 键
// web_ua_pool(JSON 字符串数组,每次 run 现读、改池即时生效),未配置用默认池;
// 选择是 hash(taskID) % len(pool),同一任务永远同一个。
func (s *Server) uaForTask(taskID int64) string {
	if s.m == nil || s.m.pg == nil {
		return agent.PickUA(nil, taskID)
	}
	raw, _, err := s.m.pg.GetSetting(settingWebUAPool)
	if err != nil {
		raw = ""
	}
	return agent.PickUA(agent.UAPoolFromSetting(raw), taskID)
}

// nonStreamingResolver returns a resolver capturing a profile's streaming choice.
// The agents read it per run; a profile change rebuilds the agents (applyLLM),
// so the captured value is always the one in effect for this build.
func nonStreamingResolver(cfg agent.Config) func() bool {
	nonStreaming := !cfg.Stream
	return func() bool { return nonStreaming }
}

// maxTokensResolver mirrors nonStreamingResolver for the per-reply output cap.
func maxTokensResolver(cfg agent.Config) func() int {
	maxTokens := cfg.MaxTokens
	return func() int { return maxTokens }
}

// applyLLM (re)builds the planner/worker/main-agent from cfg and installs them on
// the running engine as the GLOBAL active pair. Safe to call at runtime (UI configures LLM).
func (s *Server) applyLLM(cfg agent.Config) error {
	var prov llm.Provider
	// A persisted active profile must use the same cached provider as task chains
	// and Agent bindings, otherwise each path owns a separate rate limiter.
	if active, _ := s.m.pg.ActiveProfile(); active != nil {
		if activeCfg, ok := s.loadProfileConfig(active.ID); ok && activeCfg == cfg {
			prov, _, _ = s.providerForProfile(active.ID)
		}
	}
	if prov == nil {
		var err error
		prov, err = cfg.NewProvider()
		if err != nil {
			return err
		}
		// Non-persisted/env configs do not have a profile cache key.
		s.cfgMu.Lock()
		profName := s.llmProf
		s.cfgMu.Unlock()
		prov = llmrec.Wrap(prov, s.m.PG(), cfg.Model, profName, cfg.ThinkingType, cfg.ReasoningEffort, s.m.LLMRecordEnabled)
		prov = bindSideProvider(prov, cfg, 0, profName)
	}
	s.cfgMu.Lock()
	s.llmDirect = prov
	s.cfgMu.Unlock()
	// LLM 轮询(默认关):把激活配置包进故障转移链,当前配置不可用时自动切下一个。
	// 只影响「走全局激活配置」的这条路径——agent 绑定 / 任务 pin 的走 providerForProfile,
	// 默认仍然独占该配置(见 poolForBinding)。关闭或无备选时返回原 provider,行为不变。
	if act, err := s.m.pg.ActiveProfile(); err == nil && act != nil {
		prov = s.poolForActive(act.ID, prov, cfg)
	}
	// No global planner/worker pair: every task runs on its own task-routed pair
	// (agentsForTask), resolved through the engine's authoritative resolver. Global
	// readiness (Ready()/llm_configured) is reported from s.llmOn, set below.

	tx := transcript.NewStore(filepath.Join(s.m.dir, "transcripts"))
	win := cfg.CompactionWindow()
	// chat stays the GLOBAL fallback since one ChatAgent serves many agent keys — its
	// per-agent binding is resolved at Chat time (runConversationSync →
	// chatAgentForProfile). The main-agent has no global instance: each task builds its
	// own via agentsForTask (task-routed), so nothing is constructed for it here.
	s.cfgMu.Lock()
	// chat agent serves MANY custom agents by key → it holds the GLOBAL opts
	// (backend/key) and gates Enabled per-conversation-agent at Chat time. 对话始终用激活配置。
	s.chatAgent = agent.NewChatAgent(prov, cfg.Model, s.m.dir, tx, win) // chat page runner
	s.chatAgent.SetProxy(s.m.ProxyAddr(), s.m.ProxyCACert())
	s.chatAgent.SetWebSearch(s.m.WebSearchOpts())
	s.chatAgent.SetGuard(s.chatGuard())
	s.chatAgent.SetNonStreaming(nonStreamingResolver(cfg))
	s.chatAgent.SetMaxTokens(maxTokensResolver(cfg))
	s.chatAgent.SetNoaEnabled(s.m.NoaCompactionEnabled) // 实验功能:noa 上下文压缩(每 run 读)
	s.llmProv = prov
	s.llmCfg = cfg
	s.llmOn = true
	s.cfgMu.Unlock()
	s.invalidateTaskAgents()
	// 批 5 B2:applyLLM 是 LLM profile 变更的唯一漏斗,在这里整体刷新 llm_api_key 指纹。
	s.registerEgressFingerprints()

	// wake the active task so a task created while idle starts exploring.
	if t := s.m.ActiveTask(); t != nil {
		t.Notify()
	}
	return nil
}

// loadProfileConfig builds an agent.Config from a specific profile id (with its key).
// ok=false when the profile is missing or has no api key.
func (s *Server) loadProfileConfig(id int64) (agent.Config, bool) {
	p, err := s.m.pg.ProfileByID(id)
	if err != nil || p == nil {
		return agent.Config{}, false
	}
	cfg := agent.ConfigFrom(p.Format, p.Model, p.BaseURL, p.APIKey, p.Proxy)
	cfg.RatePerSecond, cfg.RatePerMinute = p.RatePerSecond, p.RatePerMinute
	cfg.ContextWindowK = p.ContextWindowK
	cfg.ThinkingType = p.ThinkingType
	cfg.ReasoningEffort = p.ReasoningEffort
	cfg.Stream = p.Streaming
	cfg.MaxTokens, cfg.MaxTokensField = p.MaxTokens, p.MaxTokensField
	cfg.SessionHeaderKey = p.SessionHeaderKey
	cfg.Vision = s.profileVisionEnabled(p)
	s.applyProfileRetry(&cfg, p)
	if cfg.APIKey == "" {
		return cfg, false
	}
	return cfg, true
}

// profileVisionEnabled resolves a profile's three-state vision setting:
// "" follows the global vision_enabled switch (off by default), "on" forces
// native image input on, and "off" forces it off. This value feeds
// agent.Config.Vision, which gates VisionGuard's image passthrough.
func (s *Server) profileVisionEnabled(p *db.LLMProfile) bool {
	if p != nil {
		switch p.Vision {
		case "on":
			return true
		case "off":
			return false
		}
	}
	return s.m != nil && s.m.pg != nil && s.m.pg.GetBool(settingVisionEnabled, false)
}

// effectiveProfileForAgent resolves the LLM profile id an agent should run on, by
// precedence: agent binding (agents.llm_profile_id) → pin (task/conversation) → nil
// (caller falls back to the global active profile). A binding to a deleted profile
// can't happen (FK ON DELETE SET NULL); an otherwise-invalid one is dropped downstream
// by loadProfileConfig, letting the caller fall back.
func (s *Server) effectiveProfileForAgent(agentKey string, pinID *int64) *int64 {
	if s.m.pg != nil && agentKey != "" {
		if a, _ := s.m.pg.GetAgentByKey(agentKey); a != nil && a.LLMProfileID != nil {
			return a.LLMProfileID
		}
	}
	return pinID
}

// resolveChatAgent picks the ChatAgent for one conversation: the agent's own
// binding or this conversation's chosen profile first, the global active config
// only as a fallback. Both the send precheck and the background runner MUST use
// this — resolving differently in the two paths is how a conversation that had
// picked a valid profile still got rejected with "LLM 未配置" when no global
// config was active.
func (s *Server) resolveChatAgent(c *db.Conversation) *agent.ChatAgent {
	ca := s.chatAgentRef()
	if eff := s.effectiveProfileForAgent(c.AgentKey, c.LLMProfileID); eff != nil {
		if pa := s.chatAgentForProfile(*eff); pa != nil {
			ca = pa
		}
	}
	return ca
}

// chatUnavailableReason explains why no ChatAgent could be resolved, so the user
// knows whether to add a config, activate one, or pick one for this conversation
// — rather than a flat "not configured" that hides which of those it is.
func (s *Server) chatUnavailableReason() string {
	if s.m.pg != nil {
		if profiles, err := s.m.pg.ListProfiles(); err == nil && len(profiles) == 0 {
			return "尚未配置 LLM：请到 系统 → LLM 配置 添加一个配置"
		}
		if active, err := s.m.pg.ActiveProfile(); err == nil && active == nil {
			return "没有已激活的 LLM 配置：请到 系统 → LLM 配置 激活一个，或在本对话为该会话指定一个配置"
		}
	}
	return "LLM 未就绪，无法对话：请检查 系统 → LLM 配置是否有可用且已激活的配置"
}

// providerForProfile returns a cached provider+cfg for a profile id, so every agent
// bound/pinned to the same profile shares one provider instance (one rate limiter).
// ok=false when the profile is missing/invalid → caller falls back to the global pair.
func (s *Server) providerForProfile(id int64) (llm.Provider, agent.Config, bool) {
	s.provCacheMu.Lock()
	if e := s.provByProfile[id]; e != nil {
		s.provCacheMu.Unlock()
		return e.prov, e.cfg, true
	}
	generation := s.provCacheGen
	s.provCacheMu.Unlock()
	cfg, ok := s.loadProfileConfig(id)
	if !ok {
		return nil, agent.Config{}, false
	}
	prov, err := cfg.NewProvider()
	if err != nil {
		log.Printf("[engine] build provider for LLM profile %d failed: %v", id, err)
		return nil, agent.Config{}, false
	}
	// Wrap with recorder, tagged with this profile's name.
	if p, _ := s.m.pg.ProfileByID(id); p != nil {
		prov = llmrec.WrapWithProfileID(prov, s.m.PG(), id, cfg.Model, p.Name, cfg.ThinkingType, cfg.ReasoningEffort, s.m.LLMRecordEnabled)
		prov = bindSideProvider(prov, cfg, id, p.Name)
	}
	s.provCacheMu.Lock()
	if generation != s.provCacheGen {
		s.provCacheMu.Unlock()
		return s.providerForProfile(id)
	}
	if e := s.provByProfile[id]; e != nil { // lost the race → keep the winner
		prov, cfg = e.prov, e.cfg
	} else {
		s.provByProfile[id] = &provEntry{prov: prov, cfg: cfg}
		log.Printf("[engine] built provider for LLM profile %d (%s / %s)", id, cfg.Provider(), cfg.Model)
	}
	s.provCacheMu.Unlock()
	return prov, cfg, true
}

// chatAgentForProfile returns a ChatAgent built from a specific LLM profile, cached
// per profile id. Returns nil if the profile is missing or has no API key.
func (s *Server) chatAgentForProfile(id int64) *agent.ChatAgent {
	s.profMu.Lock()
	cached := s.profChatAgents[id]
	s.profMu.Unlock()
	if cached != nil {
		return cached
	}
	prov, cfg, ok := s.providerForProfile(id)
	if !ok {
		return nil
	}
	tx := transcript.NewStore(filepath.Join(s.m.dir, "transcripts"))
	ca := agent.NewChatAgent(s.poolForBinding(id, prov, cfg), cfg.Model, s.m.dir, tx, cfg.CompactionWindow())
	ca.SetProxy(s.m.ProxyAddr(), s.m.ProxyCACert())
	ca.SetWebSearch(s.m.WebSearchOpts())
	ca.SetGuard(s.chatGuard())
	ca.SetNonStreaming(nonStreamingResolver(cfg))
	ca.SetMaxTokens(maxTokensResolver(cfg))
	ca.SetNoaEnabled(s.m.NoaCompactionEnabled) // 实验功能:noa 上下文压缩(每 run 读)
	s.profMu.Lock()
	if ex := s.profChatAgents[id]; ex != nil { // lost the race → keep the winner
		ca = ex
	} else {
		s.profChatAgents[id] = ca
	}
	s.profMu.Unlock()
	return ca
}

// invalidateProfileAgents drops the per-profile ChatAgent + provider caches so a profile
// save/activate/delete — or an agent's binding change — rebuilds pinned tasks' agents
// (and re-resolves each agent's bound model) on their next round.
func (s *Server) invalidateProfileAgents() {
	s.profMu.Lock()
	s.profChatAgents = map[int64]*agent.ChatAgent{}
	s.profMu.Unlock()
	s.provCacheMu.Lock()
	s.provCacheGen++
	s.provByProfile = map[int64]*provEntry{}
	s.provByRoleModel = map[profileModelKey]*provEntry{}
	s.provCacheMu.Unlock()
	s.invalidateTaskAgents()
}

func (s *Server) chatAgentRef() *agent.ChatAgent {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.chatAgent
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.registerSideRoutes(mux)

	// Auth routes — exempt from JWT check (handled in requireAuth)
	mux.HandleFunc("GET /api/auth/status", s.authStatus)
	mux.HandleFunc("POST /api/auth/init", s.authInit)
	mux.HandleFunc("POST /api/auth/login", s.authLogin)
	mux.HandleFunc("POST /api/auth/change-password", s.authChangePassword)
	mux.HandleFunc("GET /api/basic-auth/check", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/settings/basic-auth", s.getBasicAuthSettings)
	mux.HandleFunc("PUT /api/settings/basic-auth", s.saveBasicAuthSettings)

	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/stats", s.stats)
	mux.HandleFunc("POST /api/repeater/send", s.repeaterSend)
	mux.HandleFunc("GET /api/logs", s.getLogs)
	mux.HandleFunc("GET /api/logs/history", s.getLogsHistory)
	mux.HandleFunc("GET /api/logs/stream", s.streamLogs)

	// 页面一键更新。走的是默认的 JWT 鉴权（auth.go 只放行 /api/auth/* 和
	// /api/health），所以这几个改动程序自身的接口天然需要登录。
	mux.HandleFunc("GET /api/update/check", s.updateCheck)
	mux.HandleFunc("POST /api/update/apply", s.updateApply)
	mux.HandleFunc("POST /api/update/rollback", s.updateRollback)
	mux.HandleFunc("GET /api/update/stream", s.updateStream)

	mux.HandleFunc("GET /api/tasks", s.listTasks)
	mux.HandleFunc("POST /api/tasks", s.createTask)
	mux.HandleFunc("GET /api/task-categories", s.pgListTaskCategories)
	mux.HandleFunc("POST /api/task-categories", s.pgCreateTaskCategory)
	mux.HandleFunc("PATCH /api/task-categories/{id}", s.pgRenameTaskCategory)
	// B13（0.1.8 场景独立组件）：目录与类别组件编辑。
	mux.HandleFunc("GET /api/scenario-components", s.scenarioComponentCatalog)
	mux.HandleFunc("PUT /api/task-categories/{id}/scenario-components", s.updateTaskCategoryScenarioComponents)
	mux.HandleFunc("DELETE /api/task-categories/{id}", s.pgDeleteTaskCategory)
	mux.HandleFunc("POST /api/tasks/category/batch", s.updateTasksCategoryBatch)
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B2 模板库端点）
	mux.HandleFunc("GET /api/planner-templates", s.pgListPlannerTemplates)
	mux.HandleFunc("POST /api/planner-templates", s.pgCreatePlannerTemplate)
	mux.HandleFunc("PATCH /api/planner-templates/{id}", s.pgUpdatePlannerTemplate)
	mux.HandleFunc("DELETE /api/planner-templates/{id}", s.pgDeletePlannerTemplate)
	mux.HandleFunc("POST /api/planner-templates/{id}/default", s.pgSetDefaultPlannerTemplate)
	mux.HandleFunc("POST /api/planner-templates/validate", s.pgValidatePlannerTemplate)
	mux.HandleFunc("GET /api/worker-templates", s.pgListWorkerTemplates)
	mux.HandleFunc("POST /api/worker-templates", s.pgCreateWorkerTemplate)
	mux.HandleFunc("PATCH /api/worker-templates/{id}", s.pgUpdateWorkerTemplate)
	mux.HandleFunc("DELETE /api/worker-templates/{id}", s.pgDeleteWorkerTemplate)
	mux.HandleFunc("POST /api/worker-templates/{id}/default", s.pgSetDefaultWorkerTemplate)
	mux.HandleFunc("POST /api/worker-templates/validate", s.pgValidateWorkerTemplate)
	mux.HandleFunc("GET /api/task-templates", s.pgListTaskTemplates)
	mux.HandleFunc("POST /api/task-templates", s.pgCreateTaskTemplate)
	mux.HandleFunc("PATCH /api/task-templates/{id}", s.pgUpdateTaskTemplate)
	mux.HandleFunc("DELETE /api/task-templates/{id}", s.pgDeleteTaskTemplate)
	mux.HandleFunc("GET /api/tasks/{id}", s.getTask)
	mux.HandleFunc("PATCH /api/tasks/{id}", s.updateTaskMetadata)
	// P11（RuoJi6/ARTEX@c556195）：只读任务文件浏览器。所有访问都在 os.Root 内，
	// 任务根软链接/路径穿越一律拒绝；GET 语义，无写入面。
	mux.HandleFunc("GET /api/tasks/{id}/files", s.taskFilesList)
	mux.HandleFunc("GET /api/tasks/{id}/files/all", s.taskFilesAll)
	mux.HandleFunc("GET /api/tasks/{id}/files/read", s.taskFilesServe)
	mux.HandleFunc("GET /api/tasks/{id}/files/download", s.taskFilesServe)
	mux.HandleFunc("GET /api/tasks/{id}/files/preview", s.taskFilesServe)
	mux.HandleFunc("GET /api/tasks/{id}/files/archive", s.taskFilesArchive)
	mux.HandleFunc("PATCH /api/tasks/{id}/category", s.updateTaskCategory)
	// 任务级资产拦截/允许规则
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B5 内网拓扑）
	mux.HandleFunc("GET /api/tasks/{id}/topology", s.topologyEditorGet)
	mux.HandleFunc("POST /api/tasks/{id}/topology/nodes", s.addTopologyEditorNode)
	mux.HandleFunc("PATCH /api/tasks/{id}/topology/nodes/{ip}", s.patchTopologyEditorNode)
	mux.HandleFunc("DELETE /api/tasks/{id}/topology/nodes/{ip}", s.deleteTopologyEditorNode)
	mux.HandleFunc("POST /api/tasks/{id}/topology/edges", s.addTopologyEditorEdge)
	mux.HandleFunc("PATCH /api/tasks/{id}/topology/edges/{eid}", s.patchTopologyEditorEdge)
	mux.HandleFunc("DELETE /api/tasks/{id}/topology/edges/{eid}", s.deleteTopologyEditorEdge)
	mux.HandleFunc("POST /api/tasks/{id}/topology/groups", s.upsertTopologyEditorGroup)
	mux.HandleFunc("PATCH /api/tasks/{id}/topology/groups/{gid}", s.upsertTopologyEditorGroup)
	mux.HandleFunc("DELETE /api/tasks/{id}/topology/groups/{gid}", s.deleteTopologyEditorGroup)
	mux.HandleFunc("POST /api/tasks/{id}/topology/notes", s.addTopologyEditorNote)
	mux.HandleFunc("POST /api/tasks/{id}/topology/seed", s.seedTopologyEditor)
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B1 审核闸门）
	mux.HandleFunc("GET /api/tasks/{id}/review/proposed", s.reviewListProposed)
	mux.HandleFunc("POST /api/tasks/{id}/review/{intentID}/approve", s.reviewApprove)
	mux.HandleFunc("POST /api/tasks/{id}/review/{intentID}/reject", s.reviewReject)
	mux.HandleFunc("POST /api/tasks/{id}/review/chat", s.reviewChat)
	mux.HandleFunc("GET /api/tasks/{id}/review/messages", s.reviewMessages)
	mux.HandleFunc("GET /api/tasks/{id}/intercept-rules", s.taskInterceptListRules)
	mux.HandleFunc("POST /api/tasks/{id}/intercept-rules", s.taskInterceptCreateRule)
	mux.HandleFunc("PUT /api/tasks/{id}/intercept-rules/{rid}", s.taskInterceptUpdateRule)
	mux.HandleFunc("DELETE /api/tasks/{id}/intercept-rules/{rid}", s.taskInterceptDeleteRule)
	mux.HandleFunc("POST /api/tasks/{id}/intercept-rules/{rid}/toggle", s.taskInterceptToggleRule)
	mux.HandleFunc("POST /api/tasks/control/batch", s.controlTasksBatch)
	mux.HandleFunc("GET /api/task-archives", s.listTaskArchives)
	mux.HandleFunc("GET /api/task-archives/{id}", s.getTaskArchive)
	mux.HandleFunc("POST /api/tasks/{id}/archive", s.queueTaskArchive)
	mux.HandleFunc("POST /api/tasks/archive/batch", s.queueTaskArchivesBatch)
	mux.HandleFunc("POST /api/task-archives/{id}/restore", s.queueTaskArchiveRestore)
	mux.HandleFunc("POST /api/task-archives/restore/batch", s.restoreTaskArchivesBatch)
	mux.HandleFunc("DELETE /api/task-archives/{id}", s.queueTaskArchiveDelete)
	mux.HandleFunc("POST /api/task-archives/delete/batch", s.deleteTaskArchivesBatch)
	mux.HandleFunc("GET /api/tasks/{id}/coverage", s.taskCoverage)
	mux.HandleFunc("GET /api/tasks/{id}/coverage/frontier", s.taskCoverageFrontier)
	mux.HandleFunc("GET /api/tasks/{id}/coverage-matrix", s.taskCoverageMatrix)
	mux.HandleFunc("POST /api/tasks/{id}/coverage/waive", s.waiveTaskCoverageFrontier)
	mux.HandleFunc("GET /api/tasks/{id}/coverage-graph", s.taskCoverageGraph)
	mux.HandleFunc("GET /api/tasks/{id}/asset-refs", s.taskAssetRefs)
	mux.HandleFunc("POST /api/tasks/{id}/assets", s.attachTaskAssets)
	mux.HandleFunc("DELETE /api/tasks/{id}/assets/{assetID}", s.detachTaskAsset)
	mux.HandleFunc("GET /api/tasks/{id}/intent-assets", s.taskIntentAssets)

	// 工作空间文件管理器（针对 workDir）
	mux.HandleFunc("GET /api/workspace/list", s.wsList)
	mux.HandleFunc("GET /api/workspace/read", s.wsRead)
	mux.HandleFunc("POST /api/workspace/write", s.wsWrite)
	mux.HandleFunc("POST /api/workspace/mkdir", s.wsMkdir)
	mux.HandleFunc("DELETE /api/workspace/delete", s.wsDelete)
	mux.HandleFunc("GET /api/workspace/download", s.wsDownload)
	mux.HandleFunc("POST /api/workspace/upload", s.wsUpload)
	// Host environment inventory/install jobs and the reviewed shared-artifact catalog.
	mux.HandleFunc("GET /api/hostenv/status", s.hostenvStatus)
	mux.HandleFunc("POST /api/hostenv/install", s.hostenvInstall)
	mux.HandleFunc("POST /api/hostenv/install-batch", s.hostenvInstallBatch)
	mux.HandleFunc("GET /api/hostenv/jobs", s.hostenvJobs)
	mux.HandleFunc("GET /api/hostenv/jobs/{id}", s.hostenvJob)
	mux.HandleFunc("POST /api/hostenv/jobs/{id}/cancel", s.hostenvCancel)
	mux.HandleFunc("PUT /api/hostenv/proxy", s.hostenvProxy)
	mux.HandleFunc("POST /api/hostenv/proxy-check", s.hostenvProxyCheck)
	mux.HandleFunc("GET /api/shared/assets", s.sharedList)
	mux.HandleFunc("POST /api/shared/assets", s.sharedPublish)
	mux.HandleFunc("GET /api/shared/assets/{id}", s.sharedGet)
	mux.HandleFunc("PATCH /api/shared/assets/{id}", s.sharedPatch)
	mux.HandleFunc("POST /api/shared/assets/{id}/status", s.sharedStatus)
	mux.HandleFunc("GET /api/shared/assets/{id}/versions", s.sharedVersions)
	mux.HandleFunc("GET /api/shared/assets/{id}/versions/{version}/files", s.sharedFiles)
	mux.HandleFunc("GET /api/shared/assets/{id}/versions/{version}/file", s.sharedFile)
	mux.HandleFunc("GET /api/shared/assets/{id}/versions/{version}/download", s.sharedDownload)
	mux.HandleFunc("GET /api/shared/assets/{id}/events", s.sharedEvents)
	mux.HandleFunc("GET /api/shared/packages", s.sharedPackages)
	mux.HandleFunc("POST /api/shared/packages/install", s.sharedPackageInstall)
	mux.HandleFunc("POST /api/shared/packages/install-system", s.sharedPackageInstallSystem)
	mux.HandleFunc("DELETE /api/shared/packages", s.sharedPackageRemove)
	mux.HandleFunc("GET /api/shared/runtime/doctor", s.sharedRuntimeDoctor)
	mux.HandleFunc("GET /api/knowledge/pocs", s.pocSearch)
	mux.HandleFunc("POST /api/knowledge/pocs", s.pocCreate)
	mux.HandleFunc("POST /api/knowledge/pocs/{id}/verify", s.pocVerify)
	mux.HandleFunc("POST /api/knowledge/pocs/{id}/materialize", s.pocMaterialize)
	mux.HandleFunc("GET /api/knowledge/tasks/suggest", s.taskRelatedSuggestions)
	mux.HandleFunc("GET /api/tasks/{id}/scope", s.taskScopeList)
	mux.HandleFunc("POST /api/tasks/{id}/scope", s.taskScopeAdd)
	mux.HandleFunc("DELETE /api/tasks/{id}/scope/{sid}", s.taskScopeDelete)
	mux.HandleFunc("GET /api/tasks/{id}/goals", s.listGoals)           // 目标管理:列出本任务全部目标
	mux.HandleFunc("POST /api/tasks/{id}/goals", s.addGoal)            // 目标管理:人工新增目标(复活任务)
	mux.HandleFunc("PATCH /api/tasks/{id}/goals/{gid}", s.editGoal)    // 目标管理:修改目标(复活任务)
	mux.HandleFunc("DELETE /api/tasks/{id}/goals/{gid}", s.deleteGoal) // 目标管理:硬删除目标(不复活)
	// Ported from sharenjun/ARTEX-main@cf084b8 server/routes.go —— B4 目标证据纠错与 Engagement 原子更新。
	mux.HandleFunc("POST /api/tasks/{id}/goals/{gid}/reopen", s.reopenGoal) // 目标证据纠错:撤销错误 met(保留原证明与审核留痕)
	mux.HandleFunc("PUT /api/tasks/{id}/engagement", s.updateEngagement)    // Engagement:目标/说明/约束/范围一次提交(仅暂停态)
	// Ported from sharenjun/ARTEX-main@cf084b8 server/routes.go —— B3 收官复核失败后申请重试。
	mux.HandleFunc("POST /api/tasks/{id}/completion/retry", s.retryTaskCompletion)
	mux.HandleFunc("GET /api/tasks/{id}/constraints", s.listConstraints)           // 约束管理:列出本任务操作约束
	mux.HandleFunc("POST /api/tasks/{id}/constraints", s.addConstraint)            // 约束管理:新增约束(不通知 planner)
	mux.HandleFunc("PATCH /api/tasks/{id}/constraints/{cid}", s.editConstraint)    // 约束管理:修改约束
	mux.HandleFunc("DELETE /api/tasks/{id}/constraints/{cid}", s.deleteConstraint) // 约束管理:删除约束
	mux.HandleFunc("POST /api/tasks/{id}/control", s.control)
	mux.HandleFunc("PUT /api/tasks/{id}/run-window", s.updateTaskRunWindow)
	// P9（RuoJi6/ARTEX@c556195）：原地恢复/重开——暂停任务恢复，或终态任务在仍有
	// 未完成目标/待执行意图时重新打开，保留探索图与发现，不新建重复任务。
	mux.HandleFunc("POST /api/tasks/{id}/resume", s.resumeTaskHTTP)
	mux.HandleFunc("PUT /api/tasks/{id}/llm", s.updateTaskLLMProfiles)
	mux.HandleFunc("GET /api/tasks/{id}/llm/resolution", s.taskLLMResolutionHandler)
	// Ported from sharenjun/ARTEX-main@cf084b8 server/server.go（B5）：交接只读管理视图
	// （?history=1 附历史）；读它不创建 Agent、不恢复待办、不启动执行。
	mux.HandleFunc("GET /api/tasks/{id}/planner-handoff", s.getPlannerHandoff)
	mux.HandleFunc("POST /api/tasks/{id}/intents/{iid}/control", s.controlIntent)
	mux.HandleFunc("POST /api/tasks/{id}/intents/{iid}/messages", s.sendWorkerMessage)
	mux.HandleFunc("POST /api/tasks/{id}/intents/{iid}/rerun", s.rerunIntent)    // 重跑单条 blocked/exhausted/stopped 意图
	mux.HandleFunc("POST /api/tasks/{id}/intents/rerun-blocked", s.rerunBlocked) // 批量重跑本任务全部 blocked 意图
	mux.HandleFunc("POST /api/active", s.setActive)

	mux.HandleFunc("GET /api/llm", s.getLLM)
	mux.HandleFunc("POST /api/llm", s.setLLM)
	mux.HandleFunc("POST /api/llm/test", s.testLLM)
	// ARTEX-Pro B3：固定样本报告评测（默认关闭，handler 内 404 门禁）。
	mux.HandleFunc("GET /api/report-eval", s.reportEvalInfo)
	mux.HandleFunc("POST /api/report-eval/{case_id}", s.runReportEvalCase)

	// asset system
	// Ported from IcebergN2026/artex-ld@f89a374 server/assets.go（B7 内网资产端点）
	mux.HandleFunc("GET /api/credentials/intranet/assets", s.getIntranetTaskAssets)
	mux.HandleFunc("GET /api/assets", s.listAssets)
	mux.HandleFunc("GET /api/assets/counts", s.assetCounts)
	mux.HandleFunc("POST /api/assets", s.insertAssets)
	mux.HandleFunc("DELETE /api/assets", s.deleteAssets)

	// company system
	mux.HandleFunc("GET /api/companies", s.listCompanies)
	mux.HandleFunc("POST /api/companies", s.createCompany)
	mux.HandleFunc("GET /api/companies/{id}", s.getCompany)
	mux.HandleFunc("DELETE /api/companies/{id}", s.deleteCompany)
	mux.HandleFunc("POST /api/companies/{id}/scope", s.addCompanyScope)
	mux.HandleFunc("POST /api/companies/reattribute", s.reattribute)

	mux.HandleFunc("GET /api/exploration/frontier", s.frontier)
	mux.HandleFunc("GET /api/exploration/findings", s.findings)
	mux.HandleFunc("GET /api/exploration/findings/groups", s.findingGroups)
	mux.HandleFunc("GET /api/exploration/findings/asset-tree", s.findingAssetTree)
	mux.HandleFunc("GET /api/exploration/findings/stats", s.findingStats)
	mux.HandleFunc("GET /api/exploration/findings/export", s.findingsExport)
	s.registerFindingTraffic(mux)
	mux.HandleFunc("GET /api/exploration/findings/{id}", s.getFinding)
	mux.HandleFunc("GET /api/exploration/findings/{id}/lineage", s.findingLineage)
	mux.HandleFunc("POST /api/exploration/findings/{id}/deepen", s.deepenFinding)
	mux.HandleFunc("POST /api/exploration/findings/{id}/verify", s.verifyFinding)
	mux.HandleFunc("POST /api/exploration/findings/{id}/dispatch", s.dispatchFinding)
	mux.HandleFunc("GET /api/exploration/findings/{id}/evidence", s.findingEvidenceTimeline)
	mux.HandleFunc("POST /api/exploration/findings/{id}/evidence", s.addFindingEvidence)
	mux.HandleFunc("GET /api/exploration/findings/{id}/evidence/{evidenceId}/content", s.findingEvidenceContent)
	mux.HandleFunc("DELETE /api/exploration/findings/{id}/evidence/{evidenceId}", s.deleteFindingEvidence)
	mux.HandleFunc("GET /api/exploration/findings/{id}/retests", s.listFindingRetests)
	mux.HandleFunc("GET /api/exploration/findings/retests/active", s.listActiveFindingRetests)
	mux.HandleFunc("POST /api/exploration/findings/{id}/retests", s.startFindingRetest)
	mux.HandleFunc("PATCH /api/exploration/findings/{id}", s.patchFinding)
	// P15（RuoJi6/ARTEX@c556195）：漏洞一键清理——必须显式 scope（selected/all/filtered），
	// 原子删除并与证据写锁串行；命中归档/软删任务整批 409，前端二次确认。
	mux.HandleFunc("DELETE /api/exploration/findings", s.deleteFindings)
	mux.HandleFunc("DELETE /api/exploration/findings/{id}", s.deleteFinding)
	mux.HandleFunc("GET /api/exploration/finding-cases", s.listFindingCases)
	mux.HandleFunc("POST /api/exploration/finding-cases", s.mergeFindingCase)
	mux.HandleFunc("POST /api/exploration/finding-cases/suggest", s.suggestFindingCase)
	// Ported from sharenjun/ARTEX-main@cf084b8 server/routes.go —— 归并建议池（B9 判断融合）。
	mux.HandleFunc("GET /api/exploration/finding-case-suggestions", s.caseSuggestions)
	mux.HandleFunc("POST /api/exploration/finding-case-suggestions/{id}", s.resolveCaseSuggestion)
	mux.HandleFunc("POST /api/exploration/finding-cases/agent-jobs", s.createFindingMergeJob)
	mux.HandleFunc("GET /api/exploration/finding-cases/agent-jobs", s.latestAutoFindingMergeJob)
	mux.HandleFunc("GET /api/exploration/finding-cases/agent-jobs/{id}", s.getFindingMergeJob)
	mux.HandleFunc("GET /api/exploration/finding-cases/{id}", s.getFindingCase)
	mux.HandleFunc("PATCH /api/exploration/finding-cases/{id}", s.updateFindingCase)
	mux.HandleFunc("DELETE /api/exploration/finding-cases/{id}", s.deleteFindingCase)
	mux.HandleFunc("POST /api/exploration/finding-cases/{id}/regenerate", s.regenerateFindingCase)
	mux.HandleFunc("POST /api/exploration/finding-cases/{id}/members", s.addFindingCaseMembers)
	mux.HandleFunc("DELETE /api/exploration/finding-cases/{id}/members/{findingId}", s.detachFindingCaseMember)
	mux.HandleFunc("GET /api/exploration/intents", s.intents)
	mux.HandleFunc("GET /api/exploration/graph", s.explorationGraph)
	mux.HandleFunc("GET /api/exploration/nodes", s.explorationNodes)
	mux.HandleFunc("GET /api/exploration/activity", s.activity)
	mux.HandleFunc("GET /api/exploration/activity/history", s.activityHistory)
	mux.HandleFunc("GET /api/exploration/main-sessions", s.mainSessions)
	mux.HandleFunc("POST /api/exploration/main-session/new", s.newMainSession)
	mux.HandleFunc("GET /api/exploration/activity/stream", s.streamActivity)
	mux.HandleFunc("GET /api/exploration/activity/{seq}", s.activityDetail)
	mux.HandleFunc("GET /api/exploration/tokens", s.tokenStats)
	mux.HandleFunc("GET /api/tokens/daily", s.tokenDailyStats)
	mux.HandleFunc("GET /api/tokens/conversations", s.conversationTokens)
	mux.HandleFunc("GET /api/tokens/usage", s.pgUsageStats) // 全局 llm_usage 聚合（仪表盘新版视图）

	mux.HandleFunc("GET /api/audit", s.getAudit)
	mux.HandleFunc("POST /api/gc", s.gc)
	mux.HandleFunc("GET /api/traffic", s.getTraffic)
	mux.HandleFunc("POST /api/traffic/ingest", s.ingestTraffic)
	mux.HandleFunc("POST /api/traffic/import/har", s.importTrafficHAR)
	mux.HandleFunc("GET /api/traffic/export/har", s.exportTrafficHAR)
	mux.HandleFunc("POST /api/traffic/retention/run", s.pruneTrafficRetention)
	mux.HandleFunc("GET /api/traffic/rewrite-rules", s.rewriteListRules)
	mux.HandleFunc("PUT /api/traffic/rewrite-rules", s.rewriteSaveRules)
	mux.HandleFunc("GET /api/traffic/hooks", s.tamperListHooks)
	mux.HandleFunc("POST /api/traffic/hooks", s.tamperCreateHook)
	mux.HandleFunc("PUT /api/traffic/hooks/{id}", s.tamperUpdateHook)
	mux.HandleFunc("DELETE /api/traffic/hooks/{id}", s.tamperDeleteHook)
	mux.HandleFunc("POST /api/traffic/hooks/{id}/toggle", s.tamperToggleHook)
	mux.HandleFunc("POST /api/traffic/hooks/dry-run", s.tamperDryRunHook)
	mux.HandleFunc("GET /api/traffic/hooks/{id}/versions", s.tamperListHookVersions)
	mux.HandleFunc("POST /api/traffic/hooks/{id}/rollback", s.tamperRollbackHook)
	mux.HandleFunc("GET /api/traffic/hosts", s.getTrafficHosts)
	mux.HandleFunc("DELETE /api/traffic", s.deleteTraffic)
	mux.HandleFunc("DELETE /api/traffic/hosts", s.deleteTrafficHosts)
	mux.HandleFunc("DELETE /api/traffic/all", s.deleteAllTraffic)
	mux.HandleFunc("GET /api/traffic/exchange", s.getTrafficExchange)
	mux.HandleFunc("GET /api/traffic/blob", s.getTrafficBlob)
	mux.HandleFunc("GET /api/commands", s.pgListCommands)
	mux.HandleFunc("GET /api/commands/stats", s.pgToolStats) // 按工具聚合调用次数
	mux.HandleFunc("GET /api/llm/records", s.pgListLLMRecords)
	mux.HandleFunc("DELETE /api/llm/records", s.pgDeleteLLMRecords)
	mux.HandleFunc("GET /api/llm/records/tasks", s.pgLLMTasks)
	mux.HandleFunc("GET /api/llm/records/by-model", s.pgTokenByModel) // 按模型聚合本任务 token 用量
	mux.HandleFunc("GET /api/llm/records/{id}", s.pgGetLLMRecord)
	// P26（RuoJi6/ARTEX@c556195 server/server.go）：容器沙箱、出口黑名单与透明网关。
	mux.HandleFunc("GET /api/sandbox/status", s.sandboxStatus)
	mux.HandleFunc("PUT /api/sandbox/settings", s.updateSandboxSettings)
	mux.HandleFunc("POST /api/sandbox/prune", s.pruneSandboxContainers)
	mux.HandleFunc("GET /api/sandbox/containers/{scope}/{id}", s.getSandboxContainer)
	mux.HandleFunc("POST /api/sandbox/containers/{scope}/{id}/start", s.startSandboxContainer)
	mux.HandleFunc("POST /api/sandbox/containers/{scope}/{id}/stop", s.stopSandboxContainer)
	mux.HandleFunc("POST /api/sandbox/containers/{scope}/{id}/recreate", s.recreateSandboxContainer)
	mux.HandleFunc("DELETE /api/sandbox/containers/{scope}/{id}", s.removeSandboxContainer)
	mux.HandleFunc("GET /api/tasks/{id}/sandbox", s.getTaskSandbox)
	mux.HandleFunc("POST /api/tasks/{id}/sandbox/start", s.startTaskSandbox)
	mux.HandleFunc("POST /api/tasks/{id}/sandbox/stop", s.stopTaskSandbox)
	mux.HandleFunc("POST /api/tasks/{id}/sandbox/recreate", s.recreateTaskSandbox)
	// G0.6 资源复核入口：未回收/失败/归属不明资源与重启未确认动作的只读清单和人工处置。
	mux.HandleFunc("GET /api/resources/review", s.resourceReviewList)
	mux.HandleFunc("GET /api/resources/review/{id}", s.resourceReviewGet)
	mux.HandleFunc("POST /api/resources/review/{id}/retry", s.resourceReviewRetry)
	mux.HandleFunc("POST /api/resources/review/{id}/resolve", s.resourceReviewResolve)
	mux.HandleFunc("POST /api/resources/review/{id}/assign-owner", s.resourceReviewAssignOwner)
	mux.HandleFunc("GET /api/proxy/blacklist", s.getEgressBlacklist)
	mux.HandleFunc("PUT /api/proxy/blacklist/settings", s.updateEgressBlacklistSettings)
	mux.HandleFunc("POST /api/proxy/blacklist/rules", s.createEgressBlacklistRule)
	mux.HandleFunc("PUT /api/proxy/blacklist/rules/{id}", s.updateEgressBlacklistRule)
	mux.HandleFunc("DELETE /api/proxy/blacklist/rules/{id}", s.deleteEgressBlacklistRule)
	mux.HandleFunc("DELETE /api/proxy/blacklist/events", s.clearEgressBlockEvents)
	mux.HandleFunc("PUT /api/proxy/gateway/settings", s.updateGatewaySettings)
	mux.HandleFunc("GET /api/internal/gateway/policy", s.getGatewayPolicy)
	mux.HandleFunc("POST /api/internal/gateway/events", s.postGatewayEvents)
	mux.HandleFunc("GET /api/settings", s.getSettings)
	mux.HandleFunc("GET /api/settings/noise", s.noiseStatus)
	mux.HandleFunc("PUT /api/settings", s.putSettingsWithAudit)
	// BaaRai B3：受管代理池（默认无条目；激活需显式操作）。
	mux.HandleFunc("GET /api/proxy-pool", s.proxyPoolList)
	mux.HandleFunc("POST /api/proxy-pool", s.proxyPoolCreate)
	mux.HandleFunc("PATCH /api/proxy-pool/{id}", s.proxyPoolUpdate)
	mux.HandleFunc("DELETE /api/proxy-pool/{id}", s.proxyPoolDelete)
	mux.HandleFunc("POST /api/proxy-pool/{id}/activate", s.proxyPoolActivate)
	mux.HandleFunc("POST /api/proxy-pool/{id}/check", s.proxyPoolCheck)
	mux.HandleFunc("POST /api/settings/proxy/test", s.proxyTest)
	// 漏洞 IM 推送。渠道是「多实例 + 各自过滤规则」的资源，因此独立成一组
	// REST 接口，而不是塞进扁平的 /api/settings 键值里。
	mux.HandleFunc("GET /api/notify/meta", s.notifyMeta)
	mux.HandleFunc("GET /api/notify/channels", s.notifyListChannels)
	mux.HandleFunc("POST /api/notify/channels", s.notifyCreateChannel)
	mux.HandleFunc("PATCH /api/notify/channels/{id}", s.notifyUpdateChannel)
	mux.HandleFunc("DELETE /api/notify/channels/{id}", s.notifyDeleteChannel)
	mux.HandleFunc("POST /api/notify/channels/{id}/test", s.notifyTestChannel)
	mux.HandleFunc("GET /api/notify/deliveries", s.notifyListDeliveries)
	mux.HandleFunc("POST /api/notify/deliveries/{id}/retry", s.notifyRetryDelivery)
	mux.HandleFunc("POST /api/settings/web-search/test", s.testWebSearch)
	mux.HandleFunc("GET /api/report", s.getReport)
	mux.HandleFunc("GET /api/report/docx", s.exportTaskDocx)
	mux.HandleFunc("GET /api/exploration/findings/{id}/docx", s.exportFindingDocx)
	mux.HandleFunc("GET /api/vulnintel/status", s.vulnintelStatus)
	mux.HandleFunc("GET /api/vulnintel/search", s.vulnintelSearch)
	mux.HandleFunc("GET /api/vulnintel/pocs/{cveId}", s.vulnintelPoCs)
	mux.HandleFunc("GET /api/vulnintel/{cveId}", s.vulnintelDetail)
	mux.HandleFunc("POST /api/vulnintel/sync", s.vulnintelSyncNow)
	mux.HandleFunc("POST /api/vulnintel/cancel", s.vulnintelSyncCancel)
	mux.HandleFunc("PATCH /api/vulnintel/config", s.vulnintelSaveConfig)
	mux.HandleFunc("GET /api/c2/health", s.c2Status)
	mux.HandleFunc("GET /api/c2/instances", s.c2Instances)
	mux.HandleFunc("GET /api/c2/sessions", s.c2Sessions)
	mux.HandleFunc("POST /api/c2/sessions/{id}/bind", s.c2BindSession)
	mux.HandleFunc("DELETE /api/c2/sessions/{id}/bind", s.c2UnbindSession)
	mux.HandleFunc("GET /api/c2/listeners", s.c2Listeners)
	mux.HandleFunc("GET /api/c2/tasks", s.c2Tasks)
	mux.HandleFunc("GET /api/c2/events", s.c2Events)
	mux.HandleFunc("GET /api/c2/security", s.c2Security)
	mux.HandleFunc("GET /api/c2/operations", s.c2Operations)
	mux.HandleFunc("POST /api/c2/operations", s.c2CreateOperation)
	mux.HandleFunc("GET /api/c2/operations/{id}", s.c2OperationDetail)
	mux.HandleFunc("POST /api/c2/operations/{id}/challenge", s.c2ChallengeOperation)
	mux.HandleFunc("POST /api/c2/operations/{id}/approve", s.c2ApproveOperation)
	mux.HandleFunc("POST /api/c2/operations/{id}/reject", s.c2RejectOperation)
	mux.HandleFunc("POST /api/c2/operations/{id}/execute", s.c2ExecuteOperation)
	mux.HandleFunc("POST /api/c2/evidence/{id}/bind-finding", s.c2BindEvidenceFinding)
	mux.HandleFunc("GET /api/chat/mentions", s.searchChatMentions)
	mux.HandleFunc("POST /api/chat", s.chat)
	mux.HandleFunc("POST /api/chat/upload", s.chatUpload) // 方式1 文件上传:落到会话/任务工作目录 uploads/
	mux.HandleFunc("GET /api/tasks/{id}/chat/status", s.taskChatStatus)
	mux.HandleFunc("POST /api/tasks/{id}/chat/stop", s.stopChat)

	// --- 管理后台 API (PostgreSQL 数据源; 新版数据库与管理后台方案) ---
	mux.HandleFunc("DELETE /api/tasks/{id}", s.pgDeleteTask)
	// Agents
	// conversations (chat page)
	mux.HandleFunc("GET /api/conversations", s.pgListConversations)
	mux.HandleFunc("POST /api/conversations", s.pgCreateConversation)
	mux.HandleFunc("POST /api/conversations/delete/batch", s.pgDeleteConversationsBatch)
	mux.HandleFunc("PATCH /api/conversations/{id}", s.pgRenameConversation)
	mux.HandleFunc("PATCH /api/conversations/{id}/profile", s.pgUpdateConversation)
	mux.HandleFunc("DELETE /api/conversations/{id}", s.pgDeleteConversation)
	mux.HandleFunc("GET /api/conversations/{id}/messages", s.pgConversationMessages)
	mux.HandleFunc("POST /api/conversations/{id}/messages", s.pgSendConversationMessage)
	mux.HandleFunc("POST /api/conversations/{id}/stop", s.pgStopConversation)
	mux.HandleFunc("GET /api/conversations/{id}/messages/{seq}", s.pgConversationMsgDetail)

	mux.HandleFunc("GET /api/agents", s.pgListAgents)
	mux.HandleFunc("POST /api/agents", s.pgCreateAgent)
	mux.HandleFunc("GET /api/agents/{key}", s.pgGetAgent)
	mux.HandleFunc("PATCH /api/agents/{key}", s.pgUpdateAgent)
	mux.HandleFunc("DELETE /api/agents/{key}", s.pgDeleteAgent)
	mux.HandleFunc("PUT /api/agents/{key}/config", s.pgSaveAgentConfig)
	mux.HandleFunc("PUT /api/agents/{key}/prompt", s.pgSavePrompt)
	mux.HandleFunc("POST /api/agents/{key}/prompt/reset", s.pgResetPrompt)
	mux.HandleFunc("PUT /api/agents/{key}/wrapup", s.pgSaveWrapup)
	mux.HandleFunc("POST /api/agents/{key}/wrapup/reset", s.pgResetWrapup)
	mux.HandleFunc("PUT /api/agents/{key}/wrapup/task-timeout", s.pgSaveTaskTimeoutWrapup)
	mux.HandleFunc("POST /api/agents/{key}/wrapup/task-timeout/reset", s.pgResetTaskTimeoutWrapup)
	mux.HandleFunc("GET /api/agents/{key}/triggers", s.pgListTriggers)
	mux.HandleFunc("POST /api/agents/{key}/triggers", s.pgCreateTrigger)
	mux.HandleFunc("PATCH /api/triggers/{id}", s.pgUpdateTrigger)
	mux.HandleFunc("DELETE /api/triggers/{id}", s.pgDeleteTrigger)
	mux.HandleFunc("GET /api/agents/{key}/prompts", s.pgListPromptVersions)
	mux.HandleFunc("GET /api/agents/{key}/variables", s.pgPromptVars)
	mux.HandleFunc("POST /api/agents/{key}/prompt/preview", s.pgPreviewPrompt)
	mux.HandleFunc("GET /api/agents/{key}/visibility", s.pgGetAgentVisibility)
	mux.HandleFunc("PUT /api/agents/{key}/visibility", s.pgSetAgentVisibility)
	// 内置工具目录（描述/参数默认值可改、按 agent 绑定；key 与 handler 在代码层）
	mux.HandleFunc("GET /api/tools", s.pgListTools)
	// Ported from sharenjun/ARTEX-main@cf084b8 server/routes.go —— 工具调用账本按任务/角色统计。
	mux.HandleFunc("GET /api/tools/usage", s.pgToolUsage)
	mux.HandleFunc("PUT /api/tools/{key}", s.pgUpdateTool)
	mux.HandleFunc("POST /api/tools/custom", s.pgCreateCustomTool)
	mux.HandleFunc("POST /api/tools/custom/test", s.pgTestCustomTool)
	mux.HandleFunc("PUT /api/tools/custom/{key}", s.pgUpdateCustomTool)
	mux.HandleFunc("DELETE /api/tools/custom/{key}", s.pgDeleteCustomTool)
	mux.HandleFunc("POST /api/settings/python/detect", s.pgDetectPython)
	mux.HandleFunc("POST /api/tools/{key}/reset", s.pgResetTool)
	s.registerAgentToolRoutes(mux)                        // Sophon B4: GET /api/tools/registry, DELETE /api/tools/registry/{id}
	s.toolCatalogRoutes(mux)                              // Sophon B3: /api/tools/catalog* (404 when disabled)
	mux.HandleFunc("GET /api/tools/yaml", s.yamlToolsAPI) // Sophon B2: YAML 工具定义/自检只读视图
	// MCP CRUD
	mux.HandleFunc("GET /api/mcp", s.pgListMCP)
	mux.HandleFunc("POST /api/mcp", s.pgSaveMCP)
	mux.HandleFunc("DELETE /api/mcp/{id}", s.pgDeleteMCP)
	mux.HandleFunc("GET /api/mcp/{id}/tools", s.pgMCPTools)
	mux.HandleFunc("POST /api/mcp/{id}/refresh", s.pgRefreshMCP)
	// Sophon absorption B1: MCP runtime state, connection test, per-tool switches, inventory.
	mux.HandleFunc("POST /api/mcp/{id}/test", s.mcpTestConnection)
	mux.HandleFunc("GET /api/mcp/tools", s.pgMCPToolSettings)
	mux.HandleFunc("PUT /api/mcp/tools", s.pgSaveMCPToolSettings)
	mux.HandleFunc("GET /api/mcp/tool-inventory", s.mcpToolInventory)
	// 资产同步 — ScopeSentry 数据源
	mux.HandleFunc("GET /api/sync/scopesentry/status", s.syncSSStatus)
	mux.HandleFunc("POST /api/sync/scopesentry/datasource", s.syncSSDatasource)
	mux.HandleFunc("GET /api/sync/scopesentry/projects", s.syncSSProjects)
	mux.HandleFunc("GET /api/sync/scopesentry/tasks", s.syncSSTasks)
	mux.HandleFunc("POST /api/sync/scopesentry/sync", s.syncSSRun)
	// Ported from sharenjun/ARTEX-main@cf084b8 server/routes.go —— ScopeSentry 后台同步作业与历史。
	mux.HandleFunc("POST /api/sync/scopesentry/jobs", s.syncSSStartJob)
	mux.HandleFunc("POST /api/sync/scopesentry/history/{id}/resume", s.syncSSResumeJob)
	mux.HandleFunc("GET /api/sync/scopesentry/history", s.syncSSHistory)
	mux.HandleFunc("GET /api/sync/scopesentry/history/{id}", s.syncSSHistoryDetail)
	// Skill CRUD (文件系统)
	mux.HandleFunc("GET /api/skills", s.fsListSkills)
	mux.HandleFunc("POST /api/skills", s.fsCreateSkill)
	mux.HandleFunc("POST /api/skills/upload", s.fsUploadSkill)
	mux.HandleFunc("DELETE /api/skills/{name}", s.fsDeleteSkill)
	mux.HandleFunc("GET /api/skills/missing", s.fsMissingSkills)   // 未命中(想调但不存在)的 skill 名
	mux.HandleFunc("GET /api/skills/{name}/usage", s.fsSkillUsage) // 单个 skill 的最近调用
	mux.HandleFunc("PUT /api/skills/{name}/meta", s.fsUpdateSkillMeta)
	mux.HandleFunc("POST /api/skills/{name}/dirs", s.fsCreateDir)
	mux.HandleFunc("GET /api/skills/{name}/files", s.fsListFiles)
	// {file...} captures path segments including slashes (e.g. scripts/extract.py)
	mux.HandleFunc("GET /api/skills/{name}/files/{file...}", s.fsReadFile)
	mux.HandleFunc("PUT /api/skills/{name}/files/{file...}", s.fsWriteFile)
	mux.HandleFunc("DELETE /api/skills/{name}/files/{file...}", s.fsDeletePath)
	// MCP 资源侧可见性（更具体的 skill 路由会优先匹配）
	mux.HandleFunc("GET /api/visibility/{kind}/{id}", s.pgResourceVisibility)
	mux.HandleFunc("POST /api/visibility/toggle", s.pgToggleVisibility)
	// Skill 可见性（按名称，更具体，优先于上面的通配路由）
	mux.HandleFunc("GET /api/visibility/skill/{name}", s.pgSkillVisibility)
	mux.HandleFunc("POST /api/visibility/skill/toggle", s.pgToggleSkillVisibility)
	// LLM 多 profile
	mux.HandleFunc("GET /api/llm/profiles", s.pgListProfiles)
	mux.HandleFunc("POST /api/llm/profiles", s.pgSaveProfile)
	mux.HandleFunc("DELETE /api/llm/profiles/{id}", s.pgDeleteProfile)
	mux.HandleFunc("POST /api/llm/profiles/active", s.pgActivateProfile)
	mux.HandleFunc("GET /api/llm/retry-policy", s.pgGetLLMRetryPolicy)
	mux.HandleFunc("POST /api/llm/retry-policy", s.pgSaveLLMRetryPolicy)
	mux.HandleFunc("GET /api/llm/pool", s.pgLLMPoolStatus)
	mux.HandleFunc("POST /api/llm/pool/reset", s.pgLLMPoolReset)
	mux.HandleFunc("POST /api/llm/models", s.pgListModels)

	// 拦截规则管理
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B6 标签管理端点）
	mux.HandleFunc("GET /api/intercept/tags", s.interceptListTags)
	mux.HandleFunc("PUT /api/intercept/tags", s.interceptSaveTags)
	mux.HandleFunc("POST /api/intercept/tags/{name}/rename", s.interceptRenameTag)
	mux.HandleFunc("POST /api/intercept/tags/{name}/apply-agents", s.interceptApplyAgentsForTag)
	mux.HandleFunc("POST /api/intercept/tags/{name}/tag-untagged", s.interceptTagUntagged)
	mux.HandleFunc("DELETE /api/intercept/tags/{name}", s.interceptDeleteTag)
	mux.HandleFunc("POST /api/intercept/rules/tags", s.interceptBatchSetTags)
	mux.HandleFunc("GET /api/intercept/rules", s.interceptListRules)
	mux.HandleFunc("POST /api/intercept/rules", s.interceptCreateRule)
	mux.HandleFunc("PUT /api/intercept/rules/{id}", s.interceptUpdateRule)
	mux.HandleFunc("DELETE /api/intercept/rules/{id}", s.interceptDeleteRule)
	mux.HandleFunc("POST /api/intercept/rules/{id}/toggle", s.interceptToggleRule)

	// 资产拦截规则管理（全局黑名单：域名/IP/URL/CIDR）
	mux.HandleFunc("GET /api/asset-intercept/rules", s.assetInterceptListRules)
	mux.HandleFunc("POST /api/asset-intercept/rules", s.assetInterceptCreateRule)
	mux.HandleFunc("PUT /api/asset-intercept/rules/{id}", s.assetInterceptUpdateRule)
	mux.HandleFunc("DELETE /api/asset-intercept/rules/{id}", s.assetInterceptDeleteRule)
	mux.HandleFunc("POST /api/asset-intercept/rules/{id}/toggle", s.assetInterceptToggleRule)

	mux.HandleFunc("GET /api/intercept/pending", s.interceptListPending)
	// P18（RuoJi6/ARTEX@c556195）：审批列表轻量轮询——只读计数/待审 agent 名，
	// 不加载 tool_input 与历史行；前端隐藏页签时停止轮询。
	mux.HandleFunc("GET /api/intercept/pending/summary", s.interceptPendingSummary)
	mux.HandleFunc("GET /api/intercept/pending/{id}", s.interceptGetOne)
	mux.HandleFunc("POST /api/intercept/pending/{id}/decide", s.interceptDecide)
	mux.HandleFunc("GET /api/intercept/history", s.interceptHistory)
	mux.HandleFunc("GET /api/intercept/history/{id}", s.interceptDetail)
	// 一键放行(guard auto-allow):带时限的 ask 审批自动放行开关
	mux.HandleFunc("GET /api/exploration/findings/{id}/checks", s.listFindingChecks)
	mux.HandleFunc("POST /api/exploration/findings/{id}/checks", s.startFindingCheck)
	if deliveryReportV2Enabled() {
		mux.HandleFunc("GET /api/tasks/{id}/findings/{finding_id}/delivery-report", s.getFindingDeliveryReport)
		mux.HandleFunc("PUT /api/tasks/{id}/findings/{finding_id}/delivery-report", s.saveFindingDeliveryReport)
		mux.HandleFunc("POST /api/tasks/{id}/findings/{finding_id}/delivery-report/generate", s.generateFindingDeliveryReport)
		mux.HandleFunc("GET /api/tasks/{id}/findings/{finding_id}/burp-package", s.downloadFindingBurpPackage)
	}
	// Pojun B3/B4：任务证据附件与预览（handler 内按开关门禁，支持设置页热切换）。
	mux.HandleFunc("GET /api/tasks/{id}/artifacts", s.listTaskArtifacts)
	mux.HandleFunc("PATCH /api/tasks/{id}/artifacts/{aid}", s.patchTaskArtifact)
	mux.HandleFunc("DELETE /api/tasks/{id}/artifacts/{aid}", s.deleteTaskArtifact)
	mux.HandleFunc("POST /api/tasks/{id}/artifacts/scan", s.scanTaskArtifacts)
	mux.HandleFunc("POST /api/tasks/{id}/artifacts/auto-bind", s.autoBindArtifactsHandler)
	mux.HandleFunc("GET /api/tasks/{id}/artifacts/export", s.exportTaskArtifacts)
	mux.HandleFunc("GET /api/tasks/{id}/artifacts/{aid}", s.serveTaskArtifact)
	mux.HandleFunc("GET /api/tasks/{id}/artifacts/{aid}/preview/{page}", s.serveArtifactPreviewHandler)
	mux.HandleFunc("GET /api/tasks/{id}/artifacts/{aid}/data-preview", s.serveArtifactDataPreviewHandler)
	mux.HandleFunc("POST /api/tasks/{id}/artifacts/{aid}/preview", s.regenerateArtifactPreviewHandler)
	mux.HandleFunc("GET /api/guard/auto-allow", s.guardAutoAllowGet)
	mux.HandleFunc("PUT /api/guard/auto-allow", s.guardAutoAllowSet)
	mux.HandleFunc("GET /api/intercept/history/{id}/execution", s.interceptExecution)
	mux.HandleFunc("GET /api/intercept/task/{taskID}", s.interceptListTaskItems)
	mux.HandleFunc("GET /api/intercept/tool-config", s.interceptGetToolConfig)
	mux.HandleFunc("PUT /api/intercept/tool-config", s.interceptSetToolConfig)
	mux.HandleFunc("GET /api/intercept/judge", s.interceptGetJudgeConfig)
	mux.HandleFunc("PUT /api/intercept/judge", s.interceptSetJudgeConfig)
	mux.HandleFunc("GET /api/intercept/judge/usage", s.interceptJudgeUsage) // 兜底审批累计 token 用量

	// 内网作战:会话台账 / 人工 exec / 文件列读写删(F1)
	mux.HandleFunc("GET /api/sessions", s.intranetListSessions)
	mux.HandleFunc("GET /api/sessions/{id}", s.intranetGetSession)
	mux.HandleFunc("POST /api/sessions/{id}/exec", s.intranetExec)
	mux.HandleFunc("POST /api/sessions/{id}/probe", s.intranetProbeSession)
	mux.HandleFunc("POST /api/sessions/{id}/list", s.intranetListDir)
	mux.HandleFunc("POST /api/sessions/{id}/read", s.intranetReadFile)
	mux.HandleFunc("POST /api/sessions/{id}/write", s.intranetWriteFile)
	mux.HandleFunc("DELETE /api/sessions/{id}", s.intranetDeleteSession)
	mux.HandleFunc("POST /api/sessions/{id}/handoff", s.sessionHandoff) // 期 4:外网→内网任务移交
	mux.HandleFunc("GET /api/tunnels", s.intranetListTunnels)
	mux.HandleFunc("POST /api/tunnels/{id}/teardown", s.intranetTeardownTunnel)
	mux.HandleFunc("GET /api/credentials", s.intranetListCredentials)
	mux.HandleFunc("GET /api/intranet/topology", s.intranetTopology)
	mux.HandleFunc("POST /api/stage", s.stageCreate)
	mux.HandleFunc("GET /api/stage", s.stageList)
	mux.HandleFunc("DELETE /api/stage/{token}", s.stageDelete)
	// 期 4:被动侦察发现的未授权网段,人工批准后才扩 scope
	mux.HandleFunc("GET /api/tasks/{id}/pending-scope", s.pendingScopeList)
	// P21（RuoJi6/ARTEX@c556195）：一键备份/恢复。导出常开；恢复需 GHOUL_RESTORE=on
	// 且请求带 confirm=restore（见 system_backup_gate.go）。
	mux.HandleFunc("GET /api/system/backup/status", s.backupStatus)
	mux.HandleFunc("GET /api/system/backup/export", s.backupExport)
	mux.HandleFunc("HEAD /api/system/backup/export", s.backupExport)
	mux.HandleFunc("POST /api/system/backup/restore", s.gateBackupRestore)
	// P19（RuoJi6/ARTEX@c556195）：MCP 服务端管理面（JWT + 可选 Basic Auth，与其它 /api 一致）。
	mux.HandleFunc("GET /api/mcp-server/settings", s.getMCPServerSettings)
	mux.HandleFunc("PUT /api/mcp-server/settings", s.putMCPServerSettings)
	mux.HandleFunc("GET /api/mcp-server/tokens", s.listMCPServerTokens)
	mux.HandleFunc("POST /api/mcp-server/tokens", s.createMCPServerToken)
	mux.HandleFunc("POST /api/mcp-server/tokens/{id}/revoke", s.revokeMCPServerToken)
	mux.HandleFunc("DELETE /api/mcp-server/tokens/{id}", s.deleteMCPServerToken)
	mux.HandleFunc("GET /api/mcp-server/audit", s.listMCPServerAudit)
	mux.HandleFunc("POST /api/pending-scope/{id}/decide", s.pendingScopeDecide)

	// /api/* goes through CORS + JWT; everything else is served by the embedded
	// frontend (public — auth is enforced client-side and on the API). With the
	// no-embed build the webui handler just 404s (run `next dev` separately).
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B8）：HTTP 访问日志（4xx/5xx/慢请求）。
	api := cors(accessLog(s.requireAuth(mux)))
	root := http.NewServeMux()
	root.Handle("/api/", api)
	// 受管暂存下载面(F13):目标机 curl/wget 直取,无 JWT,靠随机 token + 一致性 404。
	root.HandleFunc("GET /s/{token}/{name}", s.stageDownload)
	root.Handle("/", s.webuiHandler())
	// /mcp 有意放在 Basic Auth 门之外：外部 MCP 客户端只有一个 Authorization 头，
	// 里面装的是访问令牌，无法同时满足 Basic 凭证；该端点只认访问令牌。
	top := http.NewServeMux()
	top.HandleFunc(mcpEndpointPath, s.serveMCP)
	top.Handle("/", s.requireBasicAuth(root))
	return top
}

// --- handlers ---

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true, "service": "ghoul", "version": BuildVersion})
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{}
	out["engine_mode"] = "idle"              // spec enum; overridden below when a task is active
	out["llm_configured"] = s.engine.Ready() // is an LLM provider installed at all
	if tr := s.m.Traffic(); tr != nil {
		c, _ := tr.Count()
		out["traffic"] = c
		out["traffic_enabled"] = true
	}
	if counts, err := s.m.Assets().CountsByType(); err == nil {
		total := 0
		for _, n := range counts {
			total += n
		}
		out["assets"] = total
		out["asset_counts"] = counts
	}

	// resolve the task: explicit ?task=<id> binds to that task (so a detail view
	// never silently follows a globally-changed active task); empty = active.
	taskParam := r.URL.Query().Get("task")
	t := s.m.ResolveTask(taskParam)
	if t == nil {
		if taskParam != "" && taskParam != "active" {
			writeErr(w, 404, "task not found")
			return
		}
		writeJSON(w, 200, out) // no task selected: only global fields
		return
	}
	out["llm_configured"] = s.engine.ReadyFor(t)

	st, _ := t.Store.Stats()
	out["exploration"] = st

	// per-task running state + heartbeat (distinct from "LLM configured").
	intents, _ := t.Store.ListByKind(db.KindIntent, 100000)
	inFlight := 0
	for _, in := range intents {
		if in.State == "running" {
			inFlight++
		}
	}
	goals, _ := t.Store.ListByKind(db.KindGoal, 10000)
	goalsMet := 0
	for _, g := range goals {
		if g.State == "met" {
			goalsMet++
		}
	}
	last := s.engine.LastActivity(t.ID)
	paused := s.engine.IsPaused(t.ID)
	activeCalls := s.engine.ActiveLLMCalls(t.ID)
	running := s.engine.ReadyFor(t) && s.engine.Started(t.ID) && !paused
	// A live event-driven engine with no work is healthy idle. Only a persisted
	// running intent without any corresponding LLM call can be considered stalled.
	stalled := running && activeCalls == 0 && inFlight > 0 && last > 0 && time.Now().Unix()-last > 120

	// engine_mode follows the spec enum (exploring|paused|stalled|idle).
	engineMode := "idle"
	switch {
	case paused:
		engineMode = "paused"
	case stalled:
		engineMode = "stalled"
	case running && activeCalls > 0:
		engineMode = "exploring"
	}
	out["engine_mode"] = engineMode

	out["active_task"] = map[string]any{
		"id": t.ID, "description": t.Description, "goal": t.Goal,
		"running":       running,
		"paused":        paused,
		"engine_mode":   engineMode,
		"in_flight":     inFlight,
		"llm_in_flight": activeCalls,
		"last_activity": last,
		"stalled":       stalled,
		"goals_total":   len(goals),
		"goals_met":     goalsMet,
	}
	writeJSON(w, 200, out)
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	paged := listPageRequested(q)
	page, limit, offset := parseListPageParams(q, defaultListPageSize, maxListPageSize)
	query := strings.ToLower(strings.TrimSpace(q.Get("q")))
	statusFilter := strings.TrimSpace(q.Get("status"))
	if statusFilter == "all" {
		statusFilter = ""
	}
	categoryFilter := strings.TrimSpace(q.Get("category"))
	if categoryFilter == "all" {
		categoryFilter = ""
	}
	sortField := strings.TrimSpace(q.Get("sort"))
	if sortField == "" {
		sortField = "id"
	}
	sortDir := strings.ToLower(strings.TrimSpace(q.Get("direction")))
	if sortDir == "" {
		sortDir = strings.ToLower(strings.TrimSpace(q.Get("order")))
	}
	if sortDir != "asc" {
		sortDir = "desc"
	}

	active := ""
	if t := s.m.ActiveTask(); t != nil {
		active = t.ID
	}
	list := s.m.List()
	allTotal := len(list)
	statusCounts := make(map[string]int, 7)
	nowUnix := time.Now().Unix()

	type taskEntry struct {
		task      *Task
		lifecycle taskLifecycleState
		status    string
		duration  int64
		liveAct   int64
	}
	filtered := make([]taskEntry, 0, len(list))
	for _, t := range list {
		lc := t.lifecycleSnapshot()
		st := s.resolvedTaskStatusFromSnapshot(t, lc)
		statusCounts[st]++
		if statusFilter != "" && st != statusFilter {
			continue
		}
		if categoryFilter == "uncategorized" {
			if lc.CategoryID != nil {
				continue
			}
		} else if categoryFilter != "" {
			if lc.CategoryID == nil || strconv.FormatInt(*lc.CategoryID, 10) != categoryFilter {
				continue
			}
		}
		if query != "" {
			if !strings.Contains(strings.ToLower(lc.Name), query) &&
				!strings.Contains(strings.ToLower(lc.CategoryName), query) &&
				!strings.Contains(strings.ToLower(t.Description), query) &&
				!strings.Contains(strings.ToLower(t.Goal), query) &&
				!strings.Contains(strings.ToLower(t.ID), query) {
				continue
			}
		}
		filtered = append(filtered, taskEntry{
			task:      t,
			lifecycle: lc,
			status:    st,
			duration:  taskRunSeconds(lc.ActiveRunSeconds, lc.RunSegmentStartedAt, nowUnix, st, lc.Paused, lc.Queued),
			liveAct:   s.engine.LastActivity(t.ID),
		})
	}

	// Ported from RuoJi6/ARTEX@c556195 server/server.go：置顶优先，再按 sort 字段排序，
	// 同值回退 id，保证分页稳定不重叠。
	sort.Slice(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		if sortField != "activity" {
			aPinned, bPinned := a.lifecycle.PinnedAt > 0, b.lifecycle.PinnedAt > 0
			if aPinned != bPinned {
				return aPinned
			}
			if aPinned && a.lifecycle.PinnedAt != b.lifecycle.PinnedAt {
				return a.lifecycle.PinnedAt > b.lifecycle.PinnedAt
			}
		}
		var cmp int
		switch sortField {
		case "created":
			if a.task.CreatedAt < b.task.CreatedAt {
				cmp = -1
			} else if a.task.CreatedAt > b.task.CreatedAt {
				cmp = 1
			}
		case "duration":
			if a.duration < b.duration {
				cmp = -1
			} else if a.duration > b.duration {
				cmp = 1
			}
		case "status":
			cmp = taskStatusSortRank[a.status] - taskStatusSortRank[b.status]
		case "activity":
			aa := a.liveAct
			if aa == 0 {
				aa = a.task.CreatedAt
			}
			bb := b.liveAct
			if bb == 0 {
				bb = b.task.CreatedAt
			}
			if aa < bb {
				cmp = -1
			} else if aa > bb {
				cmp = 1
			}
		default:
			cmp = compareTaskIDStrings(a.task.ID, b.task.ID)
		}
		if cmp != 0 {
			if sortDir == "asc" {
				return cmp < 0
			}
			return cmp > 0
		}
		return compareTaskIDStrings(a.task.ID, b.task.ID) > 0
	})

	total := len(filtered)
	start := 0
	if paged {
		start = offset
		if start > total {
			start = total
		}
	}
	end := total
	if paged {
		end = start + limit
		if end > total {
			end = total
		}
	}
	pageItems := filtered[start:end]

	metrics, _ := s.m.PG().TaskListMetricsAll()
	archiveBlockers, _ := s.m.PG().TaskArchiveBlockers()
	// Ported from sharenjun/ARTEX-main@cf084b8 server/task_api.go（B3）：一次取全量收官
	// 状态，避免每任务一查。
	completions, _ := s.m.PG().TaskCompletionSummaries(r.Context())
	dtos := make([]TaskDTO, 0, len(pageItems))
	for _, item := range pageItems {
		t := item.task
		dto := taskDTO(t, item.status)
		s.fillWindowDrainState(&dto, t)
		if id, err := strconv.ParseInt(t.ID, 10, 64); err == nil {
			dto.Completion = completionDTO(completions[id])
		}
		applyTaskArchiveBlocker(&dto, archiveBlockers)
		metric := metrics[t.ExpID]
		if dto.Status == "paused" && dto.RunWindowStatus == "closed" {
			setPausedTaskReportStatus(&dto, metric.IncompleteFindingReports)
		}
		dto.Tokens = tokenTotalDTO(metric.Tokens)
		// prefer the live in-memory heartbeat (fresher) and fall back to the
		// persisted max activity time (survives restarts) for run-duration display.
		dto.LastActivity = metric.LastActivity
		if live := s.engine.LastActivity(t.ID); live > dto.LastActivity {
			dto.LastActivity = live
		}
		dto.GoalsTotal = metric.Goals.Total
		dto.GoalsMet = metric.Goals.Met
		dto.InFlight = metric.RunningIntents
		dto.Findings = FindingSeverityDTO{
			Critical: metric.Findings.Critical,
			High:     metric.Findings.High,
			Medium:   metric.Findings.Medium,
			Low:      metric.Findings.Low,
		}
		dtos = append(dtos, dto)
	}
	resp := map[string]any{
		"tasks":         dtos,
		"active":        active,
		"all_total":     allTotal,
		"total":         total,
		"status_counts": statusCounts,
	}
	if paged {
		resp["page"] = page
		resp["page_size"] = limit
		resp["has_more"] = offset+len(dtos) < total
	}
	writeJSON(w, 200, resp)
}

// resolvedTaskStatusFromSnapshot resolves a task status from an already-taken
// lifecycle snapshot (avoids a second lock in list paths).
func setPausedTaskReportStatus(dto *TaskDTO, incompleteReports int) {
	if dto.Status != "paused" || dto.RunWindowStatus != "closed" {
		return
	}
	if incompleteReports > 0 {
		dto.ReportStatus = "writing"
		return
	}
	dto.ReportStatus = "complete"
}

func (s *Server) resolvedTaskStatusFromSnapshot(t *Task, lifecycle taskLifecycleState) string {
	if t == nil {
		return "created"
	}
	switch {
	case isTerminalStatus(lifecycle.Status):
		return lifecycle.Status
	case lifecycle.Queued:
		return "queued"
	case lifecycle.Paused || s.engine.IsPaused(t.ID):
		return "paused"
	case t.llmStateSnapshot().FailoverState == "chain_exhausted" && s.engine.Started(t.ID):
		return "running"
	case s.engine.ReadyFor(t) && s.engine.Started(t.ID):
		return "running"
	default:
		return "created"
	}
}

func (s *Server) resolvedTaskStatus(t *Task) string {
	if t == nil {
		return "created"
	}
	lifecycle := t.lifecycleSnapshot()
	switch {
	case isTerminalStatus(lifecycle.Status):
		return lifecycle.Status
	case lifecycle.Queued:
		return "queued"
	case lifecycle.Paused || s.engine.IsPaused(t.ID):
		return "paused"
	case t.llmStateSnapshot().FailoverState == "chain_exhausted" && s.engine.Started(t.ID):
		// LLM readiness is an execution dependency, not lifecycle state. Keeping
		// an exhausted task running lets the user edit/reset its chain directly.
		return "running"
	case s.engine.ReadyFor(t) && s.engine.Started(t.ID):
		return "running"
	default:
		return "created"
	}
}

// resumeTaskHTTP 原地恢复或重开任务。Ported from RuoJi6/ARTEX@c556195 server/server.go。
func (s *Server) resumeTaskHTTP(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	result, err := s.resumeOrReopenTask(t, agent.AbortPausedByUser)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	writeJSON(w, 200, result)
}

func (s *Server) setActive(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !s.m.SetActive(req.ID) {
		writeErr(w, 404, "task not found")
		return
	}
	// resume the engine for the opened task (idempotent — no-op if already running).
	// 排队中的任务:仅设为活跃可查看,不启动引擎(维持并发上限,由 reconcile 补位)。
	if t, ok := s.m.Task(req.ID); ok && !t.lifecycleSnapshot().Queued {
		s.engine.Run(s.ctx, t)
	}
	writeJSON(w, 200, map[string]any{"active": req.ID})
}

// control pauses/resumes a task's autonomous execution (planner + workers).
func (s *Server) control(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if req.Action != "pause" && req.Action != "resume" {
		writeErr(w, 400, "action must be pause|resume")
		return
	}
	result, err := s.applyTaskControl(t, req.Action)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	writeJSON(w, 200, result)
}

// controlIntent pauses, resumes, or cancels one local worker intent. A running
// worker is always stopped before state mutation/cleanup, preventing tool output
// that arrives after the user action from recreating deleted blackboard records.
func (s *Server) controlIntent(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	if !s.engine.beginTaskOperation(t.ID) {
		writeErr(w, 409, "任务正在删除，无法控制意图")
		return
	}
	defer s.engine.decInflight(t.ID)

	iid, err := strconv.ParseInt(r.PathValue("iid"), 10, 64)
	if err != nil || iid <= 0 {
		writeErr(w, 400, "bad intent id")
		return
	}
	var req struct {
		Action string `json:"action"`
		Reason string `json:"reason"` // cancel(删除)时必填:删除原因
		Mode   string `json:"mode"`   // cancel 专用:soft(默认,假删除)| hard(真删除,级联移除独占子孙)
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "bad json: "+err.Error())
		return
	}
	if req.Action != "pause" && req.Action != "resume" && req.Action != "cancel" {
		writeErr(w, 400, "action must be pause|resume|cancel")
		return
	}

	result, err := s.applyIntentControl(r.Context(), t, iid, req.Action, req.Reason, req.Mode)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	writeJSON(w, 200, result)
}

// rerunIntent 重跑一条没跑成功的意图(blocked/exhausted/stopped):把它置回 open,worker
// 会重新认领、从头再跑(已写回图谱的 fact/finding/asset 保留);若任务已终态/暂停则顺带复活。
// 用于「出错的 work 点击继续运行」——网络/LLM 抖动导致 blocked 后可一键重试。
func restoreRerunIntent(t *Task, before *db.Node) error {
	if t == nil || before == nil {
		return fmt.Errorf("missing intent rollback snapshot")
	}
	if before.State == "blocked" && before.BlockedReason != "" {
		return t.Store.SetIntentBlockedReason(before.ID, before.BlockedReason)
	}
	return t.Store.SetIntentState(before.ID, before.State)
}

func writeRerunAdmissionError(w http.ResponseWriter, err error) {
	if errors.Is(err, errRunWindowClosed) {
		writeErr(w, http.StatusConflict, errRunWindowClosed.Error())
		return
	}
	writeErr(w, http.StatusInternalServerError, err.Error())
}

func (s *Server) rerunIntent(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	iid, err := strconv.ParseInt(r.PathValue("iid"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad intent id")
		return
	}
	if !s.engine.beginTaskOperation(t.ID) {
		writeErr(w, 409, "任务正在删除，无法重跑意图")
		return
	}
	defer s.engine.decInflight(t.ID)
	if t.windowSnapshot().blocksAdmission(t.lifecycleSnapshot(), time.Now()) {
		writeRerunAdmissionError(w, errRunWindowClosed)
		return
	}
	before, err := t.Store.GetNode(iid)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	reopened, err := t.Store.ReopenIntent(iid)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if !reopened {
		writeErr(w, 409, "该意图不是可重跑状态(仅 blocked/exhausted/stopped 可重跑)")
		return
	}
	queued, err := s.admitTask(t, "resume")
	if err != nil {
		if rollbackErr := restoreRerunIntent(t, before); rollbackErr != nil {
			err = fmt.Errorf("%w; restore intent %d after admission failure: %v", err, iid, rollbackErr)
		}
		writeRerunAdmissionError(w, err)
		return
	}
	log.Printf("[task] #%s 意图 #%d 已重开(重跑)", t.ID, iid)
	writeJSON(w, 200, map[string]any{"id": t.ID, "reopened": iid, "queued": queued})
}

// rerunBlocked 批量重跑本任务全部 blocked 意图(适合一次网络/LLM 断连导致多条 blocked 后
// 一键全部重试),置回 open 并复活任务;返回重开的条数。
func (s *Server) rerunBlocked(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	if !s.engine.beginTaskOperation(t.ID) {
		writeErr(w, 409, "任务正在删除，无法重跑意图")
		return
	}
	defer s.engine.decInflight(t.ID)
	if t.windowSnapshot().blocksAdmission(t.lifecycleSnapshot(), time.Now()) {
		writeRerunAdmissionError(w, errRunWindowClosed)
		return
	}
	intents, err := t.Store.ListByKind(db.KindIntent, 1000000)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	before := make([]*db.Node, 0)
	for _, intent := range intents {
		if intent.State == "blocked" {
			copy := *intent
			before = append(before, &copy)
		}
	}
	n, err := t.Store.ReopenBlockedIntents()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	queued := false
	if n > 0 {
		queued, err = s.admitTask(t, "resume")
		if err != nil {
			rollbackErrors := make([]string, 0)
			for _, intent := range before {
				if rollbackErr := restoreRerunIntent(t, intent); rollbackErr != nil {
					rollbackErrors = append(rollbackErrors, fmt.Sprintf("intent %d: %v", intent.ID, rollbackErr))
				}
			}
			if len(rollbackErrors) > 0 {
				err = fmt.Errorf("%w; restore blocked intents after admission failure: %s", err, strings.Join(rollbackErrors, "; "))
			}
			writeRerunAdmissionError(w, err)
			return
		}
		log.Printf("[task] #%s 批量重开 %d 条 blocked 意图", t.ID, n)
	}
	writeJSON(w, 200, map[string]any{"id": t.ID, "reopened": n, "queued": queued})
}

// getLLM returns the current LLM config (key never exposed).
func (s *Server) getLLM(w http.ResponseWriter, r *http.Request) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	writeJSON(w, 200, map[string]any{
		"configured":       s.llmOn,
		"provider":         s.llmCfg.Provider(),
		"model":            s.llmCfg.Model,
		"base_url":         s.llmCfg.BaseURL,
		"proxy":            s.llmCfg.Proxy,
		"key_set":          s.llmCfg.APIKey != "",
		"rate_per_second":  s.llmCfg.RatePerSecond,
		"rate_per_minute":  s.llmCfg.RatePerMinute,
		"context_window_k": s.llmCfg.ContextWindowK,
		"thinking_type":    s.llmCfg.ThinkingType,
		"reasoning_effort": s.llmCfg.ReasoningEffort,
	})
}

// setLLM configures the LLM at runtime. A blank api_key keeps the existing key.
func (s *Server) setLLM(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider        string  `json:"provider"`
		Model           string  `json:"model"`
		BaseURL         string  `json:"base_url"`
		Proxy           string  `json:"proxy"`
		APIKey          string  `json:"api_key"`
		RatePerSecond   float64 `json:"rate_per_second"`
		RatePerMinute   float64 `json:"rate_per_minute"`
		ContextWindowK  int     `json:"context_window_k"`
		ThinkingType    string  `json:"thinking_type"`
		ReasoningEffort string  `json:"reasoning_effort"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	cfg := agent.ConfigFrom(req.Provider, req.Model, req.BaseURL, req.APIKey, req.Proxy)
	cfg.RatePerSecond, cfg.RatePerMinute = req.RatePerSecond, req.RatePerMinute
	cfg.ThinkingType = req.ThinkingType
	cfg.ReasoningEffort = req.ReasoningEffort
	if k := req.ContextWindowK; k > 0 { // 0 = keep default (200K); cap at 1M
		if k > 1000 {
			k = 1000
		}
		cfg.ContextWindowK = k
	}
	if cfg.APIKey == "" {
		s.cfgMu.Lock()
		cfg.APIKey = s.llmCfg.APIKey // keep existing key if not re-entered
		s.cfgMu.Unlock()
	}
	if cfg.APIKey == "" {
		writeErr(w, 400, "api_key required")
		return
	}
	// Validate provider construction before persisting it as the active profile.
	if _, err := cfg.NewProvider(); err != nil {
		writeErr(w, 400, "provider init failed: "+err.Error())
		return
	}
	if err := s.saveLLMConfig(cfg); err != nil {
		writeErr(w, 500, "persist provider failed: "+err.Error())
		return
	}
	s.invalidateProfileAgents()
	if _, ok := s.loadLLMConfig(); !ok {
		writeErr(w, 500, "saved provider is unavailable")
		return
	}
	if err := s.applyLLM(cfg); err != nil {
		writeErr(w, 400, "provider init failed: "+err.Error())
		return
	}
	log.Printf("[engine] LLM configured via UI: %s / %s", cfg.Provider(), cfg.Model)
	s.getLLM(w, r)
}

// testLLM makes a real minimal completion to verify the config works.
func (s *Server) testLLM(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider         string `json:"provider"`
		Model            string `json:"model"`
		BaseURL          string `json:"base_url"`
		Proxy            string `json:"proxy"`
		APIKey           string `json:"api_key"`
		ThinkingType     string `json:"thinking_type"`
		ReasoningEffort  string `json:"reasoning_effort"`
		ProfileID        *int64 `json:"profile_id"`         // 测已存 profile 时传入：api_key 为空则用它存的 key
		Streaming        *bool  `json:"streaming"`          // 省略=流式，与保存 profile 时同一套默认
		SessionHeaderKey string `json:"session_header_key"` // 非空=测试时也带该自定义会话头，值为一次性随机 session id
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	cfg := agent.ConfigFrom(req.Provider, req.Model, req.BaseURL, req.APIKey, req.Proxy)
	// mirror production: send the SAME thinking params so a provider that rejects the
	// reasoning_effort/thinking field fails the test too (no false "test ok, run 400").
	cfg.ThinkingType = req.ThinkingType
	cfg.ReasoningEffort = req.ReasoningEffort
	// 同理，收发模式也照该 profile 的选择来：只支持其中一种通道的端点必须在这里就
	// 暴露，而不是等会话里才发现"测试通过的配置根本跑不动"。
	if req.Streaming != nil {
		cfg.Stream = *req.Streaming
	}
	// 自定义会话头名照该配置来：非空则测试请求也发这个头(值为一次性随机 session id，
	// 见 TestConnection)。opencode zen 等强制要求 x-opencode-session 的端点，缺了它
	// 直接 400，必须在测试路径上也带上，否则"对话通、测试 400"。
	cfg.SessionHeaderKey = req.SessionHeaderKey
	// API Key 解析优先级：表单输入 > 指定 profile 存的 key > 全局配置的 key。
	// 已存 profile 的 key 不回传浏览器，所以测试已存配置时表单为空，需从 DB 取。
	// 会话头名同理：表单未带时用已存 profile 的值兜底。
	if req.ProfileID != nil && (cfg.APIKey == "" || cfg.SessionHeaderKey == "") {
		if p, err := s.m.pg.ProfileByID(*req.ProfileID); err == nil && p != nil {
			if cfg.APIKey == "" {
				cfg.APIKey = p.APIKey
			}
			if cfg.SessionHeaderKey == "" {
				cfg.SessionHeaderKey = p.SessionHeaderKey
			}
		}
	}
	if cfg.APIKey == "" {
		s.cfgMu.Lock()
		cfg.APIKey = s.llmCfg.APIKey
		s.cfgMu.Unlock()
	}
	if cfg.APIKey == "" {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "未提供 API Key"})
		return
	}
	// 重试参数【不】带进连接测试:测试有 30s 硬超时,把配置的重试次数/长间隔叠上去
	// 只会让一个本来能用的端点测成"超时失败"。测试看的是"这个端点通不通",重试节奏
	// 是跑起来之后的事。
	lat, reply, err := agent.TestConnection(r.Context(), cfg)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	// 回传模型实际回复，让"测试通过"有据可查：看得见它确实说了话，而不只是 HTTP 200。
	writeJSON(w, 200, map[string]any{
		"ok": true, "latency_ms": lat.Milliseconds(), "model": cfg.Model, "reply": truncateReply(reply),
	})
}

// truncateReply clips a connection-test reply for display. A model told to answer
// "OK" can still ramble (or think out loud); the UI only needs enough to show it
// really said something. Rune-based so multibyte text never splits mid-character.
func truncateReply(s string) string {
	const max = 200
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

type createTaskReq struct {
	Name                 string   `json:"name,omitempty"` // 可选任务名称;省略/空=未命名
	CategoryID           *int64   `json:"category_id,omitempty"`
	Description          string   `json:"description"`
	Goal                 string   `json:"goal"`
	LLMProfileID         *int64   `json:"llm_profile_id,omitempty"`  // 指定运行本任务的 LLM 配置;省略/null=用激活配置
	LLMProfileIDs        []int64  `json:"llm_profile_ids,omitempty"` // 有序任务级配置链;第一项初始生效
	LLMRotate            *bool    `json:"llm_rotate,omitempty"`
	SourceTaskIDs        []string `json:"source_task_ids,omitempty"`   // 仅直接、只读继承的来源任务
	CompanyIDs           []int64  `json:"company_ids,omitempty"`       // 关联企业范围并快照关联当前企业资产;不复制资产或强制生成意图
	TimeoutSeconds       int      `json:"timeout_seconds"`             // 任务级超时(秒);0/省略=不限时
	PlanHeartbeatSeconds int      `json:"plan_heartbeat_seconds"`      // planner 心跳触发间隔(秒);0/省略=默认600(10min);下限=默认=600,低于自动抬到600
	SeedFirstIntent      *bool    `json:"seed_first_intent,omitempty"` // 创建时直接下发一条种子意图(内容=描述+目标),让 worker 免等首轮 planner 直接开跑;省略/null=默认关闭,走标准先规划再执行。显式传 true 才开(CTF 常一 work 解决时可省掉开跑前的 planner 轮)。
	CoverageEnabled      *bool    `json:"coverage_enabled,omitempty"`  // 资产覆盖度功能;省略/null=默认开(true)。false=关闭覆盖度计算/展示/自动累积范围+隐藏 add_task_scope/list_untested_assets。company 关联不受影响。
	// InterceptRules 任务级资产拦截/允许规则(创建时录入,存 task_intercept_rules,不进全局表)。
	InterceptRules []taskInterceptRuleReq `json:"intercept_rules,omitempty"`
	RunWindow      *db.TaskRunWindow      `json:"run_window,omitempty"`
	// P10（RuoJi6/ARTEX@c556195）：无成果止损。no_result_seconds=0 关闭，正数最低 60 秒。
	NoResultSeconds     int    `json:"no_result_seconds"`
	NoResultMinFindings int    `json:"no_result_min_findings"`
	NoResultMinSeverity string `json:"no_result_min_severity"`
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B1 审核闸门）：
	// 任务级意图审核总开关；nil=未传→按分类预设兜底→默认关。
	ReviewEnabled *bool `json:"review_enabled,omitempty"`
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B2 模板与提示词快照）：
	// 建任务时渲染并固化提示词；手填 prompt 优先于 template_id。
	PlannerPrompt     string `json:"planner_prompt,omitempty"`
	PlannerTemplateID int64  `json:"planner_template_id,omitempty"`
	WorkerPrompt      string `json:"worker_prompt,omitempty"`
	WorkerTemplateID  int64  `json:"worker_template_id,omitempty"`
	WorkerCount       int    `json:"worker_count,omitempty"`
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B3）：
	// 种子意图预选执行器 executor_key（仅 seed_first_intent=true 时有意义）。
	PreAgent string `json:"pre_agent,omitempty"`
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var req createTaskReq
	// Ported from IcebergN2026/artex-ld@f89a374 server/jsonbody.go（B2）：建任务请求体 1MiB 上限，
	// 空 body 400 / 超限 413，避免无界读取。
	if !decodeJSON(w, r, &req, maxCreateTaskBodyBytes) {
		return
	}
	window, err := db.ValidateTaskRunWindow(req.RunWindow)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if window != nil && !window.IsDailyPause() && !window.PauseTime(time.Now()).After(time.Now()) {
		writeErr(w, http.StatusBadRequest, "自动暂停时间必须晚于当前时间")
		return
	}
	if strings.TrimSpace(req.Description) == "" {
		req.Description = "未命名任务"
	}
	if len(req.LLMProfileIDs) == 0 && req.LLMProfileID != nil {
		req.LLMProfileIDs = []int64{*req.LLMProfileID}
	}
	if err := s.validateTaskProfileIDs(req.LLMProfileIDs); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if req.TimeoutSeconds < 0 {
		req.TimeoutSeconds = 0
	}
	if err := db.NormalizeNoResultOptions(&db.TaskCreateOptions{
		NoResultSeconds: req.NoResultSeconds, NoResultMinFindings: req.NoResultMinFindings, NoResultMinSeverity: req.NoResultMinSeverity,
	}); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if len(req.SourceTaskIDs) > db.MaxTaskSourceCount {
		writeErr(w, 400, fmt.Sprintf("关联任务最多选择 %d 个", db.MaxTaskSourceCount))
		return
	}
	sourceIDs := make([]int64, 0, len(req.SourceTaskIDs))
	seenSources := map[int64]bool{}
	for _, raw := range req.SourceTaskIDs {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 || seenSources[id] {
			writeErr(w, 400, "关联任务 id 无效或重复")
			return
		}
		if _, ok := s.m.Task(strconv.FormatInt(id, 10)); !ok {
			writeErr(w, 400, fmt.Sprintf("关联任务 #%d 不存在", id))
			return
		}
		seenSources[id] = true
		sourceIDs = append(sourceIDs, id)
	}
	companyIDs, err := db.NormalizeTaskCompanyIDs(req.CompanyIDs)
	if err != nil {
		writeErr(w, 400, fmt.Sprintf("关联企业无效：最多选择 %d 个有效企业", db.MaxTaskCompanyCount))
		return
	}
	req.CompanyIDs = companyIDs
	interceptRules, err := buildTaskInterceptRules(req.InterceptRules)
	if err != nil {
		writeErr(w, 400, "任务级拦截规则无效："+err.Error())
		return
	}
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B2 场景预设 + 提示词快照）：
	// 分类预设只给默认值（模板 id/审核开关/默认描述），落任务后互不影响。
	var scenario *db.ScenarioDefaults
	if s.m != nil && s.m.pg != nil {
		if defs, defErr := s.m.pg.GetScenarioDefaults(req.CategoryID); defErr == nil && defs != nil {
			scenario = defs
		}
	}
	reviewEnabled := false
	if req.ReviewEnabled != nil {
		reviewEnabled = *req.ReviewEnabled
	} else if scenario != nil {
		reviewEnabled = scenario.ReviewEnabled
	}
	if scenario != nil {
		if req.PlannerTemplateID == 0 && scenario.PlannerTemplateID > 0 {
			req.PlannerTemplateID = scenario.PlannerTemplateID
		}
		if req.WorkerTemplateID == 0 && scenario.WorkerTemplateID > 0 {
			req.WorkerTemplateID = scenario.WorkerTemplateID
		}
		if req.Description == "未命名任务" && strings.TrimSpace(scenario.DefaultDescription) != "" {
			req.Description = scenario.DefaultDescription
		}
		// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B3 场景预设）：
		// 种子意图与预选执行器按分类默认带出（人显式传了则以人为准）。
		if req.SeedFirstIntent == nil && scenario.SeedFirstIntent {
			seed := true
			req.SeedFirstIntent = &seed
		}
		if strings.TrimSpace(req.PreAgent) == "" && scenario.SeedExecutor != "" {
			req.PreAgent = strings.TrimSpace(scenario.SeedExecutor)
		}
	}
	if strings.TrimSpace(req.PreAgent) != "" {
		if err := validatePreAgent(s.m.pg, strings.TrimSpace(req.PreAgent)); err != nil {
			writeErr(w, 400, fmt.Sprintf("前置执行器 %q 不可用（须为已启用自定义 agent 的 executor_key）", strings.TrimSpace(req.PreAgent)))
			return
		}
		req.PreAgent = strings.TrimSpace(req.PreAgent)
	}
	pg := s.m.pg
	if pg == nil {
		writeErr(w, 500, "database unavailable")
		return
	}
	// planner 提示词三级快照链（手改 prompt > template_id 模板 > 默认模板）：
	// 解析结果快照进 tasks.planner_prompt_override，此后模板改/删/换默认不影响本任务。
	plannerPrompt := strings.TrimSpace(req.PlannerPrompt)
	if plannerPrompt != "" {
		if err := validatePlannerTemplateBody(plannerPrompt); err != nil {
			writeErr(w, 400, "规划提示词覆盖无效："+err.Error())
			return
		}
	} else if req.PlannerTemplateID > 0 {
		tpl, terr := pg.GetPlannerTemplate(req.PlannerTemplateID)
		if terr != nil {
			writeErr(w, 500, terr.Error())
			return
		}
		if tpl == nil {
			tpls, _ := pg.ListPlannerTemplates()
			names := make([]string, 0, len(tpls))
			for _, it := range tpls {
				names = append(names, fmt.Sprintf("#%d %s", it.ID, it.Name))
			}
			writeErr(w, 400, fmt.Sprintf("规划模板 #%d 不存在；可用模板：%s", req.PlannerTemplateID, strings.Join(names, "、")))
			return
		}
		plannerPrompt = tpl.Body
	} else {
		body, berr := defaultPlannerPrompt(pg)
		if berr != nil {
			writeErr(w, 500, berr.Error())
			return
		}
		plannerPrompt = body
	}
	workerPrompt := strings.TrimSpace(req.WorkerPrompt)
	if workerPrompt != "" {
		if err := validateWorkerTemplateBody(workerPrompt); err != nil {
			writeErr(w, 400, "Worker 提示词覆盖无效："+err.Error())
			return
		}
	} else if req.WorkerTemplateID > 0 {
		tpl, terr := pg.GetWorkerTemplate(req.WorkerTemplateID)
		if terr != nil {
			writeErr(w, 500, terr.Error())
			return
		}
		if tpl == nil {
			writeErr(w, 400, fmt.Sprintf("Worker 模板 #%d 不存在", req.WorkerTemplateID))
			return
		}
		workerPrompt = tpl.Body
	} else {
		body, berr := defaultWorkerPrompt(pg)
		if berr != nil {
			writeErr(w, 500, berr.Error())
			return
		}
		workerPrompt = body
	}
	if req.WorkerCount < 0 || req.WorkerCount > 16 {
		writeErr(w, 400, "worker_count 取值 0~16（0=跟随全局）")
		return
	}
	t, err := s.m.CreateTaskWithOptions(req.Description, req.Goal, db.TaskCreateOptions{
		Name: strings.TrimSpace(req.Name), CategoryID: req.CategoryID,
		SourceTaskIDs: sourceIDs, CompanyIDs: req.CompanyIDs, LLMProfileIDs: req.LLMProfileIDs, LLMRotate: req.LLMRotate,
		TimeoutSeconds: req.TimeoutSeconds, PlanHeartbeatSeconds: req.PlanHeartbeatSeconds,
		CoverageEnabled: req.CoverageEnabled,
		InterceptRules:  interceptRules,
		RunWindow:       window,
		NoResultSeconds: req.NoResultSeconds, NoResultMinFindings: req.NoResultMinFindings, NoResultMinSeverity: req.NoResultMinSeverity,
		ReviewEnabled: reviewEnabled,
		PlannerPrompt: plannerPrompt,
		WorkerPrompt:  workerPrompt,
		WorkerCount:   req.WorkerCount,
		PreAgent:      req.PreAgent,
	})
	if err != nil {
		if errors.Is(err, db.ErrTaskCategoryInvalid) || errors.Is(err, db.ErrTaskCategoryNotFound) {
			writeErr(w, 400, "任务分类不存在或无效")
			return
		}
		if errors.Is(err, db.ErrTaskCompanyIDsInvalid) || errors.Is(err, db.ErrTaskCompanyNotFound) {
			writeErr(w, 400, "关联企业不存在或无效")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	// P26（RuoJi6/ARTEX@c556195 server/server.go）：把草稿阶段上传、在描述/目标里以
	// uploads/ 相对路径引用的附件搬进任务工作目录，并把引用重写为任务内路径。
	if newDesc, newGoal, copied := transferDraftUploadsToTask(s.m.dir, t.ID, t.Description, t.Goal); copied > 0 {
		if id, convErr := strconv.ParseInt(t.ID, 10, 64); convErr == nil && (newDesc != t.Description || newGoal != t.Goal) {
			if _, err := s.m.pg.Exec(`UPDATE tasks SET description=$2, goal=$3 WHERE id=$1`, id, newDesc, newGoal); err == nil {
				t.Description, t.Goal = newDesc, newGoal
			}
		}
		log.Printf("[task] 任务 #%s 迁入 %d 个草稿附件", t.ID, copied)
	}
	log.Printf("[task] 新建任务 #%s «%s» 目标: %s", t.ID, req.Description, req.Goal)
	// 共享的建后流程(seed + 种子意图 + 后台目标分解 + engine.Run),与 spawn_task 复用同一段。
	// launchTask 内部异步,不阻塞 UI —— 目标分解在后台可见地进行。
	s.launchTask(t, req.Description+" "+req.Goal, req.SeedFirstIntent != nil && *req.SeedFirstIntent)
	writeJSON(w, 201, taskDTO(t, s.resolvedTaskStatus(t)))
}

func (s *Server) validateTaskProfileIDs(ids []int64) error {
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			return fmt.Errorf("LLM 配置 id 无效或重复")
		}
		seen[id] = true
		if _, ok := s.loadProfileConfig(id); !ok {
			return fmt.Errorf("LLM 配置 #%d 不存在或未设置 API Key", id)
		}
	}
	return nil
}

func (s *Server) updateTaskLLMProfiles(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	// 任何生命周期状态(含终态)都可以改链:任务结束后主 Agent 对话仍走这条链,
	// 模型不可用时不换链就等于把已完成任务的交互一起锁死。
	before := t.llmStateSnapshot()
	var req struct {
		LLMProfileIDs      []int64 `json:"llm_profile_ids"`
		ActiveLLMProfileID *int64  `json:"active_llm_profile_id"`
		LLMRotate          *bool   `json:"llm_rotate"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "bad json: "+err.Error())
		return
	}
	if err := s.validateTaskProfileIDs(req.LLMProfileIDs); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	active := int64(0)
	if req.ActiveLLMProfileID != nil {
		active = *req.ActiveLLMProfileID
	}
	reopened, err := s.m.ReplaceTaskLLMProfiles(t.ID, req.LLMProfileIDs, active, req.LLMRotate)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	// Profile edits affect only subsequent LLM calls. Existing in-flight calls
	// retain their provider. Concurrency reconciliation treats ActiveLLMCalls as a
	// live slot and postpones an unavailable task's pause/queue transition until
	// the call returns; a nudge lets an idle running task resume promptly.
	t.Notify()
	// 批 5 B2 出口审查:启动时向进程级共享 EgressGuard 注册平台敏感指纹。
	s.registerEgressFingerprints()
	go s.reconcileConcurrency()
	llmState := t.llmStateSnapshot()
	result := map[string]any{
		"id": t.ID, "llm_profile_ids": llmState.ProfileIDs,
		"llm_rotate":            llmState.Rotate,
		"active_llm_profile_id": llmState.ActiveID,
		"llm_failover_state":    llmState.FailoverState, "reopened_intents": reopened,
	}
	if !sameOptionalID(before.ActiveID, llmState.ActiveID) {
		event := s.emitManualTaskLLMSwitch(t, before.ActiveID, llmState.ActiveID)
		result["switch_event"] = activityDTO(event)
	}
	writeJSON(w, 200, result)
}

var (
	reURL    = regexp.MustCompile(`https?://[^\s'"]+`)
	reIPPort = regexp.MustCompile(`\b((?:\d{1,3}\.){3}\d{1,3})(?::(\d{1,5}))?`)
	reDomain = regexp.MustCompile(`\b((?:[a-zA-Z0-9-]+\.)+[a-zA-Z]{2,})(?::(\d{1,5}))?`)
)

// parseTarget extracts a target (scheme, host, port) from free text, supporting
// full URLs, IP[:port] and domain[:port]. ok=false when nothing parseable.
func parseTarget(text string) (scheme, host string, port int, ok bool) {
	text = strings.TrimSpace(text)
	if m := reURL.FindString(text); m != "" {
		if u, err := url.Parse(m); err == nil && u.Hostname() != "" {
			scheme = strings.ToLower(u.Scheme)
			host = strings.ToLower(u.Hostname())
			port = portOr(u.Port(), defaultPort(scheme))
			return scheme, host, port, true
		}
	}
	if m := reIPPort.FindStringSubmatch(text); m != nil {
		host = m[1]
		port = portOr(m[2], 80)
		return schemeForPort(port), host, port, true
	}
	if m := reDomain.FindStringSubmatch(text); m != nil {
		host = strings.ToLower(m[1])
		if m[2] == "" {
			return "https", host, 443, true
		}
		port = portOr(m[2], 443)
		return schemeForPort(port), host, port, true
	}
	return "", "", 0, false
}

func portOr(s string, d int) int {
	if n, err := strconv.Atoi(s); err == nil && n > 0 {
		return n
	}
	return d
}
func defaultPort(scheme string) int {
	if scheme == "http" {
		return 80
	}
	return 443
}
func schemeForPort(p int) string {
	if p == 443 || p == 8443 {
		return "https"
	}
	return "http"
}

// llmHost returns the host of the configured LLM endpoint (to keep it out of scope).
func (s *Server) llmHost() string {
	s.cfgMu.Lock()
	base := s.llmCfg.BaseURL
	s.cfgMu.Unlock()
	if base == "" {
		return ""
	}
	if u, err := url.Parse(base); err == nil {
		return strings.ToLower(u.Hostname())
	}
	return ""
}

func (s *Server) seed(t *Task, text string) {
	scheme, host, port, ok := parseTarget(text)
	if !ok {
		log.Printf("[seed] task %s: 未能从 %q 解析出目标 host/IP，不创建站点（请手动配置 scope）", t.ID, text)
		return
	}
	// P0-1 guard: never treat the configured LLM gateway as a target.
	if gw := s.llmHost(); gw != "" && host == gw {
		log.Printf("[seed] task %s: 目标 %q 是 LLM 网关，拒绝作为渗透目标", t.ID, host)
		return
	}

	u := scheme + "://" + host
	if !(scheme == "https" && port == 443) && !(scheme == "http" && port == 80) {
		u += ":" + strconv.Itoa(port)
	}
	var rootID int64
	if as := s.m.Assets(); as != nil {
		taskID, _ := strconv.ParseInt(t.ID, 10, 64)
		if net.ParseIP(host) != nil {
			rootID, _ = as.UpsertIP(db.UpsertIPReq{IP: host, TaskID: taskID})
		} else if scheme == "https" || scheme == "http" {
			rootID, _ = as.UpsertHTTPService(db.UpsertHTTPServiceReq{URL: u, TaskID: taskID})
		} else {
			rootID, _ = as.UpsertRootDomain(db.UpsertRootDomainReq{Domain: host, TaskID: taskID})
		}
		if rootID > 0 {
			_ = as.SetTaskAssetSource(taskID, rootID, "task", "由任务描述或目标初始化", nil)
		}
	}
	// anchor the seeded assets to this task's begin root as lineage/provenance
	// (the asset graph is global and shared; anchoring no longer gates reads).
	if rootID > 0 {
		if begin, _ := t.Store.OriginFactID(); begin > 0 {
			_ = t.Store.Anchor(begin, rootID)
		}
	}
	log.Printf("[seed] task %s: 目标站点 %s", t.ID, u)
	// 不在这里 Notify:首轮是否触发统一由 engine.Run 的 HasActiveIntent 决定(种子意图任务
	// 跳过首轮)。seed 早于 Run 执行,若在此 Notify 会 buffered 到通道、被 plannerLoop 启动时
	// 消费掉而绕过 Run 的门控 → 种子任务仍误触发首轮。
}

// seedFirstIntent writes ONE open intent (summary = 描述+目标) into the task's
// frontier at creation, so a worker can claim and run it immediately without first
// waiting a planner round. Mirrors a planner top-level intent: it links from the
// origin fact (RelDerivedFrom) so it still traces back to a fact node. Best-effort —
// a failure just falls back to the normal planner-driven flow.
func (s *Server) seedFirstIntent(t *Task) {
	summary := fmt.Sprintf("完成任务目标：%s（任务：%s）", t.Goal, t.Description)
	payload := map[string]any{"summary": summary}
	var id int64
	var err error
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B3）：
	// pre_agent 种子保持 custom proposed，由 exec:<executor_key> 原子领取；
	// 未指定 pre_agent 时继续创建 open（默认 worker 领取）。
	if t.PreAgent != "" {
		payload["executor"] = t.PreAgent
		id, err = t.Store.AddNode(db.KindIntent, payload, 8, "proposed", "seed", nil)
		if err != nil {
			log.Printf("[seed] task %s: 下发种子意图失败: %v", t.ID, err)
			return
		}
		log.Printf("[seed] task %s: 已下发 custom proposed 种子意图（预选执行器 %q，等待执行器领取）", t.ID, t.PreAgent)
	} else {
		id, err = t.Store.AddIntent(payload, 8, nil, "seed")
		if err != nil {
			log.Printf("[seed] task %s: 下发种子意图失败: %v", t.ID, err)
			return
		}
	}
	if origin, _ := t.Store.OriginFactID(); origin > 0 {
		_ = t.Store.Link(origin, db.RelDerivedFrom, id)
	}
	if t.PreAgent == "" {
		log.Printf("[seed] task %s: 已下发种子意图 #%d", t.ID, id)
	}
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	dto := taskDTO(t, s.resolvedTaskStatus(t))
	s.fillWindowDrainState(&dto, t)
	if dto.Status == "paused" && dto.RunWindowStatus == "closed" {
		if incomplete, err := s.m.PG().IncompleteFindingReportsForExploration(t.ExpID); err == nil {
			setPausedTaskReportStatus(&dto, incomplete)
		}
	}
	// Ported from sharenjun/ARTEX-main@cf084b8 server/task_api.go（B3）：单任务详情同样
	// 带上收官终验状态。
	if id, err := strconv.ParseInt(t.ID, 10, 64); err == nil {
		if c, err := s.m.PG().TaskCompletion(r.Context(), id); err == nil {
			dto.Completion = completionDTO(c)
		}
	}
	archiveBlockers, _ := s.m.PG().TaskArchiveBlockers()
	applyTaskArchiveBlocker(&dto, archiveBlockers)
	writeJSON(w, 200, dto)
}

// taskCoverage returns a task's rough asset test coverage (denominator/tested/backlog).
func (s *Server) taskCoverage(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	as := s.m.Assets()
	if as == nil {
		writeErr(w, 503, "asset store 未启用")
		return
	}
	// 资产覆盖度功能关闭 → 短路返回 {enabled:false}，前端据此隐藏覆盖度卡片/进度。
	if !t.CoverageEnabled {
		writeJSON(w, 200, &db.Coverage{Enabled: false, ByType: []db.CoverageByType{}})
		return
	}
	taskID, _ := strconv.ParseInt(t.ID, 10, 64)
	cov, err := as.TaskCoverageWithSources(taskID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	cov.Enabled = true
	if cov.CoverageLedger, err = as.CoverageLedger(taskID); err != nil {
		log.Printf("[coverage] ledger query failed for task %d: %v", taskID, err)
		writeErr(w, 500, "coverage ledger query failed")
		return
	}
	_, _, _ = as.RefreshFrontierFromTaskAssets(taskID)
	if frontier, ferr := as.CoverageFrontierSummary(taskID, 50); ferr == nil {
		cov.Frontier = frontier
	}
	writeJSON(w, 200, cov)
}

// taskCoverageGraph returns the force-directed asset coverage graph for a task:
// all in-scope assets (每种类型) + 连接用的根域名/公司节点, each carrying tested/in_scope.
func (s *Server) taskCoverageGraph(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	as := s.m.Assets()
	if as == nil {
		writeErr(w, 503, "asset store 未启用")
		return
	}
	taskID, _ := strconv.ParseInt(t.ID, 10, 64)
	g, err := as.BuildCoverageGraph(taskID, t.ExpID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, g)
}

// taskAssetRefs returns the intents / facts / findings in this task anchored to a
// given asset id — powers the coverage-graph node drawer's「关联意图 / 关联事实」。
func (s *Server) taskAssetRefs(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	assetID, _ := strconv.ParseInt(r.URL.Query().Get("asset_id"), 10, 64)
	if assetID <= 0 {
		writeErr(w, 400, "需要 asset_id")
		return
	}
	refs, err := t.Store.AssetRefsWithSources(assetID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	intents := []CoverageAssetRefDTO{}
	facts := []CoverageAssetRefDTO{}
	findings := []CoverageAssetRefDTO{}
	for _, ref := range refs {
		dto := coverageAssetRefDTO(ref)
		switch ref.Kind {
		case "intent":
			intents = append(intents, dto)
		case "fact":
			facts = append(facts, dto)
		case "finding":
			findings = append(findings, dto)
		}
	}
	writeJSON(w, 200, map[string]any{"intents": intents, "facts": facts, "findings": findings})
}

// taskScopeList returns a task's scope rows (coverage denominator sources).
func (s *Server) taskScopeList(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	as := s.m.Assets()
	if as == nil {
		writeErr(w, 503, "asset store 未启用")
		return
	}
	taskID, _ := strconv.ParseInt(t.ID, 10, 64)
	rows, err := as.ListTaskScopeWithSources(taskID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"scope": rows})
}

func (s *Server) taskScopeAdd(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	as := s.m.Assets()
	if as == nil {
		writeErr(w, 503, "asset store 未启用")
		return
	}
	var body struct {
		Kind   string `json:"kind"`
		Value  string `json:"value"`
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, "invalid JSON")
		return
	}
	taskID, _ := strconv.ParseInt(t.ID, 10, 64)
	ts, err := as.AddAgentScope(taskID, body.Kind, body.Value, body.Reason, "manual")
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, ts)
}

func (s *Server) taskScopeDelete(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	as := s.m.Assets()
	if as == nil {
		writeErr(w, 503, "asset store 未启用")
		return
	}
	taskID, _ := strconv.ParseInt(t.ID, 10, 64)
	scopeID, err := strconv.ParseInt(r.PathValue("sid"), 10, 64)
	if err != nil {
		writeErr(w, 400, "invalid scope id")
		return
	}
	deleted, err := as.DeleteTaskScope(taskID, scopeID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if !deleted {
		writeErr(w, 404, "scope row not found")
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) frontier(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeJSON(w, 200, []any{})
		return
	}
	fr, _ := t.Store.Frontier(atoiDefault(r.URL.Query().Get("limit"), 100))
	writeJSON(w, 200, taskNodeDTOs(fr))
}

func (s *Server) findings(w http.ResponseWriter, r *http.Request) {
	// 无 task 参数 → 全局「发现」页：从独立 findings 表读取（任务删除后 finding 依然保留）。
	// 带 task 参数 → 仅该任务（任务概览/发现 Tab 用），从 exploration_nodes 读（任务在则节点在）。
	q := r.URL.Query()
	taskParam := q.Get("task")
	if taskParam == "" {
		// 带 page/limit → 服务端分页 {items,total,...}；不带 → 裸数组（dashboard 汇总用，
		// 与 intents 端点的兼容策略一致）。筛选/排序统一下推到 SQL。
		if q.Get("page") == "" && q.Get("limit") == "" {
			fs, _ := s.m.pg.ListFindings(500)
			assets := s.resolveFindingAssets(fs)
			out := make([]FindingDTO, 0, len(fs))
			for _, f := range fs {
				out = append(out, findingFromDB(f, assets))
			}
			writeJSON(w, 200, out)
			return
		}
		page := findingPaginationParam(q.Get("page"), 1, 0)
		limit := findingPaginationParam(q.Get("limit"), 20, 200)
		fs, total, err := s.m.pg.ListFindingsPage(findingFilterFromQuery(q), page, limit)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		assets := s.resolveFindingAssets(fs)
		out := make([]FindingDTO, 0, len(fs))
		for _, f := range fs {
			out = append(out, findingFromDB(f, assets))
		}
		writeJSON(w, 200, map[string]any{"items": out, "total": total, "page": page, "page_size": limit})
		return
	}
	t := s.m.ResolveTask(taskParam)
	if t == nil {
		writeJSON(w, 200, []any{})
		return
	}
	f, err := t.Store.ListByKind(db.KindFinding, 200)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	tid, _ := strconv.ParseInt(t.ID, 10, 64)
	meta, err := s.m.pg.FindingMetaByNodeID(tid)
	if err != nil {
		log.Printf("[findings] task=%s meta: %v", t.ID, err)
	}
	var aidSet []int64
	for _, m := range meta {
		aidSet = append(aidSet, m.AssetIDs...)
	}
	assets := s.resolveAssetIDs(aidSet)
	out := findingDTOsForTask(t, f, meta, assets)

	// Related-task findings are a live, read-only view. Provenance metadata lets
	// the task UI suppress mutation affordances while retaining stable ids.
	sources, err := t.Store.DirectSourceStores()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for _, source := range sources {
		nodes, listErr := source.Store.ListByKind(db.KindFinding, 200)
		if listErr != nil {
			writeErr(w, 500, listErr.Error())
			return
		}
		for _, node := range nodes {
			node.SourceTaskID = source.Task.TaskID
			node.Inherited = true
		}
		sourceMeta, metaErr := s.m.pg.FindingMetaByNodeID(source.Task.TaskID)
		if metaErr != nil {
			log.Printf("[findings] source_task=%d meta: %v", source.Task.TaskID, metaErr)
		}
		var sourceAssetIDs []int64
		for _, item := range sourceMeta {
			sourceAssetIDs = append(sourceAssetIDs, item.AssetIDs...)
		}
		out = append(out, findingDTOsForOwner(
			i64s(source.Task.TaskID),
			source.Task.Description,
			nodes,
			sourceMeta,
			s.resolveAssetIDs(sourceAssetIDs),
		)...)
	}
	writeJSON(w, 200, out)
}

// normFilter maps the frontend's "all" sentinel (and empty) to "" so the DB layer
// treats it as no filter.
func normFilter(v string) string {
	if v == "all" {
		return ""
	}
	return v
}

// resolveFindingAssets loads every asset anchored by the given findings, keyed by
// id, so each finding DTO can render its assets' labels.
func (s *Server) resolveFindingAssets(fs []*db.DBFinding) map[int64]*db.Asset {
	var ids []int64
	for _, f := range fs {
		ids = append(ids, f.AssetIDs...)
	}
	return s.resolveAssetIDs(ids)
}

// resolveAssetIDs de-dupes ids and loads their asset rows into an id→asset map.
func (s *Server) resolveAssetIDs(ids []int64) map[int64]*db.Asset {
	assets := map[int64]*db.Asset{}
	seen := map[int64]bool{}
	var uniq []int64
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	if len(uniq) == 0 {
		return assets
	}
	list, err := s.m.pg.Assets().GetByIDs(uniq)
	if err != nil {
		log.Printf("[findings] resolve assets: %v", err)
	}
	for _, a := range list {
		assets[a.ID] = a
	}
	return assets
}

// findingStats serves the whole-table aggregates (stat cards + vuln-class filter)
// for the paginated 发现 page.
func (s *Server) findingStats(w http.ResponseWriter, r *http.Request) {
	st, err := s.m.pg.FindingStats()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, st)
}

// getFinding returns one finding by its standalone-table id (DTO finding_id),
// with anchored assets resolved for display.
func (s *Server) getFinding(w http.ResponseWriter, r *http.Request) {
	id := int64(atoiDefault(r.PathValue("id"), 0))
	if id <= 0 {
		writeErr(w, 400, "bad finding id")
		return
	}
	f, err := s.m.pg.GetFinding(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if f == nil {
		writeErr(w, 404, "finding not found")
		return
	}
	assets := s.resolveAssetIDs(f.AssetIDs)
	dto := findingFromDB(f, assets)
	if deliveryReportV2Enabled() && f.TaskID != nil {
		delivery, err := s.m.pg.GetFindingDeliveryReport(*f.TaskID, f.ID)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if delivery != nil && delivery.Exists {
			dto.DeliveryReport = delivery.Content
			dto.DeliveryReportCVSSVector = delivery.CVSSVector
			dto.DeliveryReportEvidenceVersion = &delivery.EvidenceVersion
			dto.DeliveryReportCurrentEvidenceVersion = &delivery.CurrentEvidenceVersion
			dto.DeliveryReportStale = delivery.EvidenceVersion != delivery.CurrentEvidenceVersion
		}
	}
	if contextTaskID := strings.TrimSpace(r.URL.Query().Get("context_task")); contextTaskID != "" {
		contextTask := s.m.ResolveTask(contextTaskID)
		if contextTask == nil {
			writeErr(w, 404, "context task not found")
			return
		}
		sourceTaskID, inherited, allowed := findingProvenanceInTask(contextTask, f.TaskID)
		if !allowed {
			writeErr(w, 404, "finding not available in task context")
			return
		}
		dto.SourceTaskID = sourceTaskID
		dto.Inherited = inherited
	}
	writeJSON(w, 200, dto)
}

// findingsExport 导出发现页的漏洞。
//
//	scope   = filtered（沿用页面筛选）| all（全部）| selected（勾选的 ids）
//	format  = md-single（整合一份 .md）| md-zip（一漏洞一 .md,打包 zip）
//	          | csv | json
//	ids     = 逗号分隔的 finding id（scope=selected 时必填）
//	筛选参数 severity/status/vulnclass/task_id/q/sort 与列表接口一致（scope=filtered 用）。
func (s *Server) findingsExport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	scope := q.Get("scope")
	format := q.Get("format")

	var ids []int64
	var filter db.FindingFilter
	switch scope {
	case "selected":
		for _, part := range strings.Split(q.Get("ids"), ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			id, err := strconv.ParseInt(part, 10, 64)
			if err != nil || id <= 0 {
				writeErr(w, 400, "bad finding id: "+part)
				return
			}
			ids = append(ids, id)
		}
		if len(ids) == 0 {
			writeErr(w, 400, "no findings selected")
			return
		}
	case "all":
		// 空 filter = 不加任何条件。
	case "filtered", "":
		filter = findingFilterFromQuery(q)
	default:
		writeErr(w, 400, "bad scope: "+scope)
		return
	}

	fs, err := s.m.pg.ListFindingsForExport(filter, ids)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}

	stage, err := os.MkdirTemp("", "ghoul-finding-export-")
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer os.RemoveAll(stage)
	if err = s.evidenceStore().StageFindingsExport(r.Context(), fs, stage, format == "md-zip"); err != nil {
		evidenceError(w, err)
		return
	}
	now := time.Now()
	stamp := now.Format("20060102-150405")
	setDownload := func(contentType, filename string) {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	}

	switch format {
	case "docx-zip":
		s.exportFindingsDocxZip(w, r, fs, stage, stamp, now)
	case "md-single":
		setDownload("text/markdown; charset=utf-8", "findings-"+stamp+".md")
		_, _ = w.Write([]byte(report.FindingsMarkdown(fs, now)))
	case "md-zip":
		path := filepath.Join(stage, "findings.zip")
		if err := buildFindingsEvidenceZip(path, fs, stage, now); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		file, err := os.Open(path)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		defer file.Close()
		setDownload("application/zip", "findings-"+stamp+".zip")
		http.ServeContent(w, r, "findings.zip", now, file)
	case "csv":
		setDownload("text/csv; charset=utf-8", "findings-"+stamp+".csv")
		_, _ = w.Write(report.FindingsCSV(fs))
	case "json":
		assets := s.resolveFindingAssets(fs)
		out := make([]FindingDTO, 0, len(fs))
		for _, f := range fs {
			for i := range f.TrafficBindings {
				f.TrafficBindings[i].Snapshot.ReqHead = ""
				f.TrafficBindings[i].Snapshot.RespHead = ""
			}
			out = append(out, findingFromDB(f, assets))
		}
		setDownload("application/json; charset=utf-8", "findings-"+stamp+".json")
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
	default:
		writeErr(w, 400, "bad format: "+format)
	}
}

func findingProvenanceInTask(contextTask *Task, findingTaskID *int64) (sourceTaskID string, inherited, allowed bool) {
	if contextTask == nil || findingTaskID == nil {
		return "", false, false
	}
	contextID, err := strconv.ParseInt(contextTask.ID, 10, 64)
	if err != nil {
		return "", false, false
	}
	if *findingTaskID == contextID {
		return "", false, true
	}
	for _, sourceID := range contextTask.lifecycleSnapshot().SourceTaskIDs {
		if sourceID == *findingTaskID {
			return i64s(sourceID), true, true
		}
	}
	return "", false, false
}

// findingLineage returns the exploration sub-DAG from the task root to this
// finding's node — the finding node + all its ancestors + edges among them — so
// the detail page can show "how this finding was reached". Empty {nodes,edges}
// when the finding has no node/task (e.g. the originating task was deleted).
func (s *Server) findingLineage(w http.ResponseWriter, r *http.Request) {
	id := int64(atoiDefault(r.PathValue("id"), 0))
	if id <= 0 {
		writeErr(w, 400, "bad finding id")
		return
	}
	f, err := s.m.pg.GetFinding(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if f == nil {
		writeErr(w, 404, "finding not found")
		return
	}
	empty := map[string]any{"nodes": []any{}, "edges": []any{}}
	if f.NodeID == nil || f.TaskID == nil {
		writeJSON(w, 200, empty)
		return
	}
	t := s.m.ResolveTask(i64s(*f.TaskID))
	if t == nil {
		writeJSON(w, 200, empty)
		return
	}
	nodes, edges, err := t.Store.FindingLineage(*f.NodeID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"nodes": taskNodeDTOs(nodes), "edges": edgeDTOs(edges)})
}

// patchFinding partially updates a finding: any subset of {status, severity}.
// The id is the standalone findings-table id (DTO finding_id). Severity edits are
// mirrored onto the originating exploration node so the per-task view stays in
// sync. Returns the updated finding DTO.
func (s *Server) patchFinding(w http.ResponseWriter, r *http.Request) {
	id := int64(atoiDefault(r.PathValue("id"), 0))
	if id <= 0 {
		writeErr(w, 400, "bad finding id")
		return
	}
	// P14（RuoJi6/ARTEX@c556195）：漏洞编辑扩展到摘要/证据/报告/备注。
	var body struct {
		Status    *string `json:"status"`
		Severity  *string `json:"severity"`
		Name      *string `json:"name"`
		VulnClass *string `json:"vulnclass"`
		Summary   *string `json:"summary"`
		Evidence  *string `json:"evidence"`
		Report    *string `json:"report"`
		Remark    *string `json:"remark"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, "bad json: "+err.Error())
		return
	}
	if body.Status == nil && body.Severity == nil && body.Name == nil && body.VulnClass == nil &&
		body.Summary == nil && body.Evidence == nil && body.Report == nil && body.Remark == nil {
		writeErr(w, 400, "nothing to update: provide status/severity/name/vulnclass/summary/evidence/report/remark")
		return
	}
	// 备注按字符数限长，先校验再落库，避免写一半失败。
	var remark string
	if body.Remark != nil {
		remark = strings.TrimSpace(*body.Remark)
		if utf8.RuneCountInString(remark) > db.MaxFindingRemarkRunes {
			writeErr(w, 400, fmt.Sprintf("备注最多 %d 个字符", db.MaxFindingRemarkRunes))
			return
		}
	}
	if body.Status != nil {
		if !db.ValidFindingStatus(*body.Status) {
			writeErr(w, 400, "bad status: "+*body.Status)
			return
		}
		// 走带通知的版本：状态更新与「状态变更推送事件」在同一事务里落库，
		// 避免出现状态已改而推送事件丢失的窗口。事件登记失败不影响状态更新，
		// 所以只记日志、不向调用方报错。
		from, found, notified, err := s.m.pg.SetFindingStatusWithNotify(r.Context(), id, *body.Status)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if !found {
			writeErr(w, 404, "finding not found")
			return
		}
		if !notified && from != *body.Status {
			log.Printf("[notify] 状态变更事件未登记 finding=%d %s→%s（状态已更新）", id, from, *body.Status)
		}
	}
	if body.Severity != nil {
		if !db.ValidSeverity(*body.Severity) {
			writeErr(w, 400, "bad severity: "+*body.Severity)
			return
		}
		n, err := s.m.pg.SetFindingSeverity(id, *body.Severity)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if n == 0 {
			writeErr(w, 404, "finding not found")
			return
		}
	}
	if body.Name != nil {
		n, err := s.m.pg.SetFindingName(id, strings.TrimSpace(*body.Name))
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if n == 0 {
			writeErr(w, 404, "finding not found")
			return
		}
	}
	if body.VulnClass != nil {
		n, err := s.m.pg.SetFindingVulnClass(id, strings.TrimSpace(*body.VulnClass))
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if n == 0 {
			writeErr(w, 404, "finding not found")
			return
		}
	}
	if body.Summary != nil {
		n, err := s.m.pg.SetFindingSummary(id, strings.TrimSpace(*body.Summary))
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if n == 0 {
			writeErr(w, 404, "finding not found")
			return
		}
	}
	if body.Evidence != nil {
		ev := *body.Evidence
		if strings.TrimSpace(ev) == "" {
			ev = ""
		}
		n, err := s.m.pg.SetFindingEvidence(id, ev)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if n == 0 {
			writeErr(w, 404, "finding not found")
			return
		}
	}
	if body.Report != nil {
		rep := *body.Report
		if strings.TrimSpace(rep) == "" {
			rep = ""
		}
		n, err := s.m.pg.SetFindingReport(id, rep)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if n == 0 {
			writeErr(w, 404, "finding not found")
			return
		}
	}
	if body.Remark != nil {
		n, err := s.m.pg.SetFindingRemark(id, remark)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if n == 0 {
			writeErr(w, 404, "finding not found")
			return
		}
	}
	f, err := s.m.pg.GetFinding(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if f == nil {
		writeErr(w, 404, "finding not found")
		return
	}
	writeJSON(w, 200, findingFromDB(f, s.resolveAssetIDs(f.AssetIDs)))
}

// deleteFindings 批量删除漏洞：scope=selected（ids）/all/filtered（filters 或查询串）。
// Ported from RuoJi6/ARTEX@c556195 server/server.go（P15）。
func (s *Server) deleteFindings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Scope   string            `json:"scope"`
		IDs     []json.RawMessage `json:"ids"`
		Filters *struct {
			Severity   string `json:"severity"`
			Status     string `json:"status"`
			VulnClass  string `json:"vulnclass"`
			TaskID     string `json:"task_id"`
			Query      string `json:"q"`
			From       string `json:"from"`
			To         string `json:"to"`
			AssetScope string `json:"asset_scope"`
		} `json:"filters"`
	}
	if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, 400, "invalid body")
			return
		}
	}

	q := r.URL.Query()
	scope := strings.TrimSpace(req.Scope)
	if scope == "" {
		scope = strings.TrimSpace(q.Get("scope"))
	}

	var (
		ids    []int64
		filter db.FindingFilter
	)
	switch scope {
	case "selected":
		if len(req.IDs) > 0 {
			for _, raw := range req.IDs {
				var (
					id  int64
					str string
				)
				if err := json.Unmarshal(raw, &id); err != nil {
					if err2 := json.Unmarshal(raw, &str); err2 != nil {
						writeErr(w, 400, "bad finding id")
						return
					}
					parsed, err2 := strconv.ParseInt(strings.TrimSpace(str), 10, 64)
					if err2 != nil {
						writeErr(w, 400, "bad finding id: "+str)
						return
					}
					id = parsed
				}
				if id <= 0 {
					writeErr(w, 400, "bad finding id")
					return
				}
				ids = append(ids, id)
			}
		} else {
			for _, part := range strings.Split(q.Get("ids"), ",") {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				id, err := strconv.ParseInt(part, 10, 64)
				if err != nil || id <= 0 {
					writeErr(w, 400, "bad finding id: "+part)
					return
				}
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			writeErr(w, 400, "no findings selected")
			return
		}
	case "all":
		// 空筛选 = 清空独立 findings 表（仅限未归档任务，命中归档会整批 409）。
	case "filtered":
		if req.Filters != nil {
			filter = db.FindingFilter{
				Severity:   normFilter(req.Filters.Severity),
				Status:     normFilter(req.Filters.Status),
				VulnClass:  normFilter(req.Filters.VulnClass),
				TaskID:     normFilter(req.Filters.TaskID),
				Query:      req.Filters.Query,
				From:       strings.TrimSpace(req.Filters.From),
				To:         strings.TrimSpace(req.Filters.To),
				AssetScope: strings.TrimSpace(req.Filters.AssetScope),
			}
		} else {
			filter = findingFilterFromQuery(q)
		}
	default:
		writeErr(w, 400, "bad scope: "+scope)
		return
	}

	n, err := s.m.pg.DeleteFindings(r.Context(), filter, ids)
	if err != nil {
		if errors.Is(err, db.ErrTaskArchiveState) {
			writeErr(w, 409, err.Error())
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": n})
}

// deleteFinding removes a finding (findings row + originating exploration node).
// id is the standalone findings-table id (DTO finding_id).
func (s *Server) deleteFinding(w http.ResponseWriter, r *http.Request) {
	id := int64(atoiDefault(r.PathValue("id"), 0))
	if id <= 0 {
		writeErr(w, 400, "bad finding id")
		return
	}
	n, err := s.m.pg.DeleteFinding(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if n == 0 {
		writeErr(w, 404, "finding not found")
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": true, "id": id})
}

func (s *Server) intents(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		// Back-compat: bare list shape when the task can't be resolved.
		writeJSON(w, 200, []any{})
		return
	}
	q := r.URL.Query()
	limit := min(atoiDefault(q.Get("limit"), 300), 500)
	// No paging params → preserve the legacy bare-array response so existing callers
	// (and the poll) keep working unchanged.
	if q.Get("before") == "" && q.Get("page") == "" {
		in, err := t.Store.ListByKind(db.KindIntent, limit)
		if err != nil {
			log.Printf("[intents] task=%s limit=%d: %v", t.ID, limit, err)
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, taskNodeDTOs(in))
		return
	}
	// Paged form: ?before=<id> (or ?page as a marker) → {items, has_more} so the
	// worker session list can reach past the old fixed 300 boundary on scroll. It
	// also includes immutable intent results from directly related tasks; those
	// rows never participate in this task's frontier or claim path.
	before := int64(atoiDefault(q.Get("before"), 0))
	in, hasMore, err := taskIntentHistoryPage(t.Store, before, limit, false, 0)
	if err != nil {
		log.Printf("[intents] task=%s before=%d limit=%d: %v", t.ID, before, limit, err)
		writeErr(w, 500, err.Error())
		return
	}
	sources, err := t.Store.DirectSourceStores()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for _, source := range sources {
		items, sourceMore, sourceErr := taskIntentHistoryPage(source.Store, before, limit, true, source.Task.TaskID)
		if sourceErr != nil {
			writeErr(w, 500, sourceErr.Error())
			return
		}
		in = append(in, items...)
		hasMore = hasMore || sourceMore
	}
	sort.Slice(in, func(i, j int) bool { return in[i].ID > in[j].ID })
	if len(in) > limit {
		in = in[:limit]
		hasMore = true
	}
	writeJSON(w, 200, map[string]any{"items": taskNodeDTOs(in), "has_more": hasMore})
}

func inheritedIntentResult(state string) bool {
	switch state {
	case "done", "blocked", "exhausted", "stopped":
		return true
	default:
		return false
	}
}

// inheritedGraphSnapshot exposes immutable source-task history without leaking
// work that is still open or running. Edges are filtered with the nodes so the
// response cannot contain dangling ids that reveal hidden live intent topology.
func inheritedGraphSnapshot(nodes []*db.Node, edges []db.Edge, sourceTaskID int64) ([]*db.Node, []db.Edge) {
	visible := make(map[int64]struct{}, len(nodes))
	filteredNodes := make([]*db.Node, 0, len(nodes))
	for _, node := range nodes {
		if node == nil || (node.Kind == db.KindIntent && !inheritedIntentResult(node.State)) {
			continue
		}
		node.SourceTaskID = sourceTaskID
		node.Inherited = true
		visible[node.ID] = struct{}{}
		filteredNodes = append(filteredNodes, node)
	}
	filteredEdges := make([]db.Edge, 0, len(edges))
	for _, edge := range edges {
		if _, ok := visible[edge.From]; !ok {
			continue
		}
		if _, ok := visible[edge.To]; !ok {
			continue
		}
		filteredEdges = append(filteredEdges, edge)
	}
	return filteredNodes, filteredEdges
}

// taskIntentHistoryPage returns one newest-first page for an exploration.
// A source may have many open/running intents, so keep paging until enough
// historical results are collected instead of leaking its frontier into the UI.
func taskIntentHistoryPage(store *db.ExplorationStore, before int64, limit int, inherited bool, sourceTaskID int64) ([]*db.Node, bool, error) {
	if !inherited {
		return store.ListByKindPage(db.KindIntent, before, limit)
	}
	batch := max(limit, 300)
	cursor := before
	out := make([]*db.Node, 0, limit+1)
	for {
		page, more, err := store.ListByKindPage(db.KindIntent, cursor, batch)
		if err != nil {
			return nil, false, err
		}
		for _, node := range page {
			if !inheritedIntentResult(node.State) {
				continue
			}
			node.SourceTaskID = sourceTaskID
			node.Inherited = true
			out = append(out, node)
			if len(out) > limit {
				return out[:limit], true, nil
			}
		}
		if !more || len(page) == 0 {
			return out, false, nil
		}
		cursor = page[len(page)-1].ID
	}
}

// explorationGraph returns the whole exploration chain (task graph) as nodes+edges.
func (s *Server) explorationGraph(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeJSON(w, 200, map[string]any{"nodes": []any{}, "edges": []any{}})
		return
	}
	nodes, err := t.Store.Nodes(2000)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	edges, err := t.Store.Edges(5000)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	sources, err := t.Store.DirectSourceStores()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for _, source := range sources {
		sourceNodes, nodeErr := source.Store.Nodes(2000)
		if nodeErr != nil {
			writeErr(w, 500, nodeErr.Error())
			return
		}
		sourceEdges, edgeErr := source.Store.Edges(5000)
		if edgeErr != nil {
			writeErr(w, 500, edgeErr.Error())
			return
		}
		sourceNodes, sourceEdges = inheritedGraphSnapshot(sourceNodes, sourceEdges, source.Task.TaskID)
		nodes = append(nodes, sourceNodes...)
		edges = append(edges, sourceEdges...)
	}
	writeJSON(w, 200, map[string]any{"nodes": taskNodeDTOs(nodes), "edges": edgeDTOs(edges)})
}

// explorationNodes serves the 播报板: this task's own exploration nodes as a
// paged time series (newest first unless ?order=asc), filterable by kind/state
// and a payload substring. Inherited nodes are deliberately out of scope — the
// board reports what this task is doing right now, and paging across the source
// tasks' stores would make the cursor meaningless.
// Response also carries the edges touching the page plus the neighbour nodes
// they point at, so each row can state where it came from and what it produced.
func (s *Server) explorationNodes(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page := atoiDefault(q.Get("page"), 1)
	size := atoiDefault(q.Get("size"), 20)
	t := s.m.ResolveTask(q.Get("task"))
	if t == nil {
		writeJSON(w, 200, map[string]any{
			"items": []any{}, "total": 0, "page": page, "size": size,
			"edges": []any{}, "refs": map[string]any{},
		})
		return
	}
	filter := db.NodeFilter{
		Kinds:  csvValues(q.Get("kind")),
		States: csvValues(q.Get("state")),
		Query:  q.Get("q"),
		Asc:    q.Get("order") == "asc",
	}
	nodes, total, err := t.Store.NodesPage(filter, page, size)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	ids := make([]int64, 0, len(nodes))
	onPage := make(map[int64]bool, len(nodes))
	for _, n := range nodes {
		ids = append(ids, n.ID)
		onPage[n.ID] = true
	}
	edges, err := t.Store.EdgesTouching(ids)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	neighbourSet := map[int64]bool{}
	for _, e := range edges {
		if !onPage[e.From] {
			neighbourSet[e.From] = true
		}
		if !onPage[e.To] {
			neighbourSet[e.To] = true
		}
	}
	neighbourIDs := make([]int64, 0, len(neighbourSet))
	for id := range neighbourSet {
		neighbourIDs = append(neighbourIDs, id)
	}
	neighbours, err := t.Store.NodesByIDs(neighbourIDs)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	refs := make(map[string]TaskNodeDTO, len(neighbours))
	for _, n := range neighbours {
		refs[i64s(n.ID)] = taskNodeDTO(n)
	}
	writeJSON(w, 200, map[string]any{
		"items":  taskNodeDTOs(nodes),
		"total":  total,
		"page":   page,
		"size":   size,
		"edges":  edgeDTOs(edges),
		"refs":   refs,
		"assets": s.nodeAnchoredAssets(t, append(ids, neighbourIDs...)),
	})
}

// nodeAnchoredAssets resolves the exploration_anchors of the given nodes into
// display-ready asset labels, keyed by node id. Anchors are provenance decoration
// for the 播报板 — a failure here must not cost the caller its page, so errors are
// logged and degrade to "no assets".
func (s *Server) nodeAnchoredAssets(t *Task, nodeIDs []int64) map[string][]FindingAssetDTO {
	out := map[string][]FindingAssetDTO{}
	anchors, err := t.Store.NodeAssets(nodeIDs)
	if err != nil {
		log.Printf("[broadcast] node assets: %v", err)
		return out
	}
	var flat []int64
	for _, ids := range anchors {
		flat = append(flat, ids...)
	}
	assets := s.resolveAssetIDs(flat)
	for nodeID, ids := range anchors {
		if dtos := findingAssetDTOs(ids, assets); len(dtos) > 0 {
			out[i64s(nodeID)] = dtos
		}
	}
	return out
}

// csvValues splits a comma-separated query parameter, dropping empty entries.
func csvValues(s string) []string {
	out := []string{}
	for _, part := range strings.Split(s, ",") {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// activity returns the worker execution step log (incremental via ?since=seq).
func (s *Server) activity(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeJSON(w, 200, map[string]any{"items": []any{}, "cursor": 0})
		return
	}
	since := int64(atoiDefault(r.URL.Query().Get("since"), 0))
	limit := atoiDefault(r.URL.Query().Get("limit"), 300)
	var intentPtr *int64
	if iv := r.URL.Query().Get("intent"); iv != "" {
		if n, err := strconv.ParseInt(iv, 10, 64); err == nil {
			intentPtr = &n
		}
	}
	var (
		items  []db.Activity
		cursor int64
		err    error
	)
	if intentPtr != nil {
		items, cursor, err = t.Store.ActivityListWithSources(*intentPtr, since, limit)
	} else {
		items, cursor, err = t.Store.ActivityList(nil, since, limit)
	}
	if err != nil {
		log.Printf("[activity] task=%s since=%d limit=%d intent=%v: %v", t.ID, since, limit, intentPtr, err)
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": activityDTOs(items), "cursor": cursor})
}

// parseActivitySession maps a stable session key (main | plan | intent:<ID>) to a
// DB session filter. Goal Agent + Planner both live under worker="planner" (the
// single Plan session); a Worker session is one intent, keyed by its node id.
func parseActivitySession(sess string) (db.ActivitySessionFilter, bool) {
	switch {
	case sess == "" || sess == "main":
		// bare "main" = the current segment; caller resolves MainSeg via the store.
		return db.ActivitySessionFilter{Main: true}, true
	case strings.HasPrefix(sess, "main:"):
		seg, err := strconv.Atoi(strings.TrimPrefix(sess, "main:"))
		if err != nil || seg < 0 {
			return db.ActivitySessionFilter{}, false
		}
		return db.ActivitySessionFilter{Main: true, MainSeg: &seg}, true
	case sess == "all":
		// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B8）：整个任务全部 lane 不过滤。
		return db.ActivitySessionFilter{}, true
	case sess == "plan":
		return db.ActivitySessionFilter{Worker: "planner"}, true
	case strings.HasPrefix(sess, "intent:"):
		id, err := strconv.ParseInt(strings.TrimPrefix(sess, "intent:"), 10, 64)
		if err != nil {
			return db.ActivitySessionFilter{}, false
		}
		return db.ActivitySessionFilter{NodeID: &id}, true
	}
	return db.ActivitySessionFilter{}, false
}

// activitySessionStore resolves a worker session against the current task and
// its direct sources. Planner/main always stay local; inherited intent sessions
// are immutable history and use the source exploration only for reads.
func activitySessionStore(t *Task, filter db.ActivitySessionFilter) (*db.ExplorationStore, int64, error) {
	if filter.NodeID == nil {
		return t.Store, 0, nil
	}
	node, err := t.Store.GetNodeWithSources(*filter.NodeID)
	if err != nil {
		return nil, 0, err
	}
	if node == nil || node.Kind != db.KindIntent {
		return nil, 0, nil
	}
	if !node.Inherited {
		return t.Store, 0, nil
	}
	if !inheritedIntentResult(node.State) {
		return nil, 0, nil
	}
	sources, err := t.Store.DirectSourceStores()
	if err != nil {
		return nil, 0, err
	}
	for _, source := range sources {
		if source.Task.TaskID == node.SourceTaskID {
			return source.Store, source.Task.TaskID, nil
		}
	}
	return nil, 0, nil
}

// activityHistory serves one reverse-paginated page of a session's activity history.
// The latest page (no ?before) opens a session; ?before=<id> pulls the older page on
// scroll-up. snapshot_cursor is the TASK-level max id at query time — the client uses
// it to open the single task SSE at since=snapshot_cursor so history (id<=cursor) and
// the live tail (id>cursor) meet with no gap and no overlap.
func (s *Server) activityHistory(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "task not found")
		return
	}
	q := r.URL.Query()
	sess := q.Get("session")
	filter, ok := parseActivitySession(sess)
	if !ok {
		writeErr(w, 400, "bad session")
		return
	}
	if filter.Main && filter.MainSeg == nil { // bare "main" → the current segment
		seg, err := t.Store.CurrentMainSeg()
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		filter.MainSeg = &seg
	}
	before := int64(atoiDefault(q.Get("before"), 0))
	limit := min(atoiDefault(q.Get("limit"), 200), 500) // cap so one request can't pull an unbounded slice
	store, sourceTaskID, err := activitySessionStore(t, filter)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if store == nil {
		writeErr(w, 404, "session not found")
		return
	}
	// The browser tails only this task's broadcaster. Keep the SSE join cursor
	// local even when the opened worker transcript comes from a related task.
	snapshot, err := t.Store.ActivityMaxID()
	if err != nil {
		log.Printf("[activity/history] task=%s session=%s snapshot: %v", t.ID, sess, err)
		writeErr(w, 500, err.Error())
		return
	}
	var items []db.Activity
	var hasMore bool
	if sourceTaskID > 0 {
		// Source sessions are readable only while the intent remains terminal. The
		// DB query also removes model reasoning/accounting rows from inherited data.
		items, hasMore, err = store.ActivityPageForTerminalIntent(*filter.NodeID, before, limit)
	} else {
		items, hasMore, err = store.ActivityPage(filter, before, limit)
	}
	if err != nil {
		log.Printf("[activity/history] task=%s session=%s before=%d limit=%d: %v", t.ID, sess, before, limit, err)
		writeErr(w, 500, err.Error())
		return
	}
	if sourceTaskID > 0 {
		for i := range items {
			items[i].SourceTaskID = sourceTaskID
			items[i].Inherited = true
		}
	}
	earliest := before
	if len(items) > 0 {
		earliest = items[0].ID
	}
	writeJSON(w, 200, map[string]any{
		"items":           activityDTOs(items),
		"snapshot_cursor": snapshot,
		"earliest_cursor": earliest,
		"has_more":        hasMore,
	})
}

// tokenStats returns per-worker token usage (input/output/cache read/write) for a
// task — main agent, planner, and each work#N.
func (s *Server) tokenStats(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeJSON(w, 200, map[string]any{
			"workers":  []db.TokenUsage{},
			"sessions": []db.SessionTokenUsage{},
			"total":    tokenTotalDTO(db.TokenUsage{}),
		})
		return
	}
	stats, err := t.Store.TokenStatsByWorker()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	sessions, err := t.Store.TokenStatsBySession()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	total, err := t.Store.TokenTotal() // whole-task total (all agents)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"workers": stats, "sessions": sessions, "total": tokenTotalDTO(total)})
}

// tokenDailyStats returns global token consumption aggregated by calendar day
// (UTC) across all tasks for the past ?days=N days (default 30).
func (s *Server) tokenDailyStats(w http.ResponseWriter, r *http.Request) {
	days := atoiDefault(r.URL.Query().Get("days"), 30)
	if s.m.pg == nil {
		writeJSON(w, 200, []any{})
		return
	}
	buckets, err := s.m.pg.TokenDailyAll(days)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if buckets == nil {
		buckets = []db.DailyTokenBucket{}
	}
	writeJSON(w, 200, buckets)
}

// conversationTokens returns per-conversation token summaries so the dashboard can
// merge chat (conversation) usage into its per-profile / daily token stats — which
// otherwise count only task (exploration) usage.
func (s *Server) conversationTokens(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeJSON(w, 200, []any{})
		return
	}
	rows, err := s.m.pg.ConversationTokenSummaries()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, rows)
}

// streamActivity is the live SSE tail: it replays history after ?since=<seq>, then
// pushes each newly appended activity for the task. The seq cursor makes history +
// live join gap-free; on reconnect the client passes its last seq to catch any
// dropped events. Optional ?intent=<id> scopes the stream to one worker session.
// getLogs returns recent backend log lines (Seq > since), newest-last.
func (s *Server) getLogs(w http.ResponseWriter, r *http.Request) {
	since := int64(atoiDefault(r.URL.Query().Get("since"), 0))
	limit := atoiDefault(r.URL.Query().Get("limit"), 500)
	lines, cursor := logSink.recent(since, limit)
	writeJSON(w, 200, map[string]any{"items": lines, "cursor": cursor})
}

// getLogsHistory returns older log lines from the DB (before a given db_id).
// GET /api/logs/history?before=<db_id>&limit=200
// Returns {items:[LogLine], has_more: bool}.
func (s *Server) getLogsHistory(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeJSON(w, 200, map[string]any{"items": []any{}, "has_more": false})
		return
	}
	before := int64(atoiDefault(r.URL.Query().Get("before"), 0))
	limit := atoiDefault(r.URL.Query().Get("limit"), 200)
	if limit > 500 {
		limit = 500
	}
	// If no before given, return the most recent DB rows (mirrors ring restore).
	var (
		rows []*db.DBLog
		err  error
	)
	if before <= 0 {
		rows, err = s.m.pg.RecentLogs(limit)
	} else {
		rows, err = s.m.pg.ListLogsBefore(before, limit)
	}
	if err != nil {
		writeErr(w, 500, "db: "+err.Error())
		return
	}
	items := make([]LogLine, 0, len(rows))
	for _, r := range rows {
		items = append(items, LogLine{
			DBID:  r.ID,
			TS:    r.CreatedAt.Format(time.RFC3339),
			Level: r.Level,
			Tag:   r.Tag,
			Text:  r.Text,
		})
	}
	writeJSON(w, 200, map[string]any{"items": items, "has_more": len(rows) == limit})
}

// streamLogs is the live SSE tail of the backend log: replays history after
// ?since=<seq>, then pushes each new line.
func (s *Server) streamLogs(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "streaming unsupported")
		return
	}
	since := int64(atoiDefault(r.URL.Query().Get("since"), 0))
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := logSink.subscribe()
	defer unsub()
	send := func(l LogLine) {
		b, _ := json.Marshal(l)
		fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
	}
	lines, cursor := logSink.recent(since, 1000)
	for _, l := range lines {
		send(l)
	}
	if cursor > since {
		since = cursor
	}
	flusher.Flush()

	ctx := r.Context()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case l, ok := <-ch:
			if !ok {
				return
			}
			if l.Seq <= since {
				continue
			}
			since = l.Seq
			send(l)
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) streamActivity(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "task not found")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "streaming unsupported")
		return
	}
	var intentPtr *int64
	if iv := r.URL.Query().Get("intent"); iv != "" {
		if n, err := strconv.ParseInt(iv, 10, 64); err == nil {
			intentPtr = &n
		}
	}
	// Cursor precedence: the browser's automatic reconnect sends Last-Event-ID (the
	// last id it received) — trust it over the query so an auto-reconnect resumes
	// exactly where it dropped. A fresh/manual connect has no header and passes
	// since=<snapshot_cursor> from the history page instead.
	since := int64(atoiDefault(r.URL.Query().Get("since"), 0))
	if le := r.Header.Get("Last-Event-ID"); le != "" {
		if n, err := strconv.ParseInt(le, 10, 64); err == nil {
			since = n
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no") // disable proxy buffering

	// Subscribe BEFORE replaying history so events in between aren't lost; dedup the
	// overlap by skipping channel events whose id was already replayed.
	ch, unsub := s.engine.Broadcaster().Subscribe(t.ID)
	defer unsub()

	// Emit a standard SSE id: line so the browser echoes it as Last-Event-ID on
	// auto-reconnect (see cursor precedence above).
	sendSSE := func(a db.Activity) {
		b, _ := json.Marshal(activityDTO(a))
		fmt.Fprintf(w, "id: %d\ndata: %s\n\n", a.ID, b)
		flusher.Flush()
	}

	// Compensate the DB backlog after `since` in batches until caught up. This is the
	// gap between the history snapshot and the live tail — NOT the first-page history
	// (that's the /activity/history endpoint). A long task can have far more than one
	// batch, so loop instead of a single fixed read; on a query error log it and close
	// so the client reconnects and retries from its last id (broadcast is lossy — the
	// DB is the source of truth). The Broadcaster keeps buffering live events meanwhile;
	// the id<=since skip below drops any that this replay already covered.
	const replayBatch = 500
	for {
		items, cursor, err := t.Store.ActivityList(intentPtr, since, replayBatch)
		if err != nil {
			log.Printf("[activity/stream] task=%s replay since=%d: %v", t.ID, since, err)
			return
		}
		for _, a := range items {
			sendSSE(a)
		}
		if cursor > since {
			since = cursor
		}
		if len(items) < replayBatch {
			break
		}
	}
	flusher.Flush()

	ctx := r.Context()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case a, ok := <-ch:
			if !ok {
				return
			}
			if a.ID <= since {
				continue // already replayed
			}
			if intentPtr != nil && (a.NodeID == nil || *a.NodeID != *intentPtr) {
				continue // scoped session: only this intent's steps
			}
			since = a.ID
			sendSSE(a)
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

// activityDetail lazily returns the full detail blob for one step.
func (s *Server) activityDetail(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "no task")
		return
	}
	seq, _ := strconv.ParseInt(r.PathValue("seq"), 10, 64)
	d, err := taskActivityDetail(t, seq)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"detail": d})
}

// taskActivityDetail keeps the legacy local-task behavior (including thinking
// rows), while inherited details are restricted to terminal worker intents.
// This prevents a guessed global activity id from exposing source planner/main
// or in-flight transcripts.
func taskActivityDetail(t *Task, seq int64) (string, error) {
	return t.Store.ActivityDetailWithSources(seq)
}

func (s *Server) getTraffic(w http.ResponseWriter, r *http.Request) {
	tr := s.m.Traffic()
	if tr == nil {
		writeJSON(w, 200, map[string]any{"enabled": false, "exchanges": []any{}})
		return
	}
	q := r.URL.Query()
	page := atoiDefault(q.Get("page"), 0)
	size := atoiDefault(q.Get("size"), 100)
	pq, err := parseTrafficPageQuery(q)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.applyTrafficCompanyFilter(&pq, q); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	ex, matched, _ := tr.Page(pq, page, size)
	count, _ := tr.Count() // global total, for the stat card
	writeJSON(w, 200, map[string]any{
		"enabled":   s.m.TrafficEnabled(), // reflect the capture toggle
		"proxy":     s.m.ProxyAddr(),
		"count":     count,   // total recorded (unfiltered)
		"total":     matched, // rows matching the current filter (for pagination)
		"page":      page,
		"size":      size,
		"exchanges": trafficDTOs(ex),
	})
}

// getTrafficHosts returns distinct recorded hosts with counts, for the page's
// target picker (pick a host → filter the list, then delete it).
func (s *Server) getTrafficHosts(w http.ResponseWriter, r *http.Request) {
	tr := s.m.Traffic()
	if tr == nil {
		writeJSON(w, 200, map[string]any{"hosts": []any{}})
		return
	}
	hosts, err := tr.Hosts()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"hosts": hosts})
}

// deleteTraffic removes recorded traffic for every host containing the query's
// host substring (the page's host filter is substring-based, so what you
// filtered is what gets deleted): index rows + each host's file tree, then
// garbage-collects blobs no remaining exchange references. Empty host → 400.
// Returns the number of exchanges deleted.
func (s *Server) deleteTraffic(w http.ResponseWriter, r *http.Request) {
	tr := s.m.Traffic()
	if tr == nil {
		writeErr(w, 404, "traffic disabled")
		return
	}
	host := strings.TrimSpace(r.URL.Query().Get("host"))
	if host == "" {
		writeErr(w, 400, "missing host")
		return
	}
	n, err := tr.DeleteHost(host)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": n})
}

// deleteTrafficHosts removes traffic for a set of EXACT hosts (JSON body
// {"hosts": [...]}) — the batch path for the page's multi-select delete. Exact
// match, so picking "api.example.com" never sweeps "api.example.com.cn".
// Returns the number of exchanges deleted.
func (s *Server) deleteTrafficHosts(w http.ResponseWriter, r *http.Request) {
	tr := s.m.Traffic()
	if tr == nil {
		writeErr(w, 404, "traffic disabled")
		return
	}
	var req struct {
		Hosts []string `json:"hosts"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid body")
		return
	}
	hosts := make([]string, 0, len(req.Hosts))
	for _, h := range req.Hosts {
		if h = strings.TrimSpace(h); h != "" {
			hosts = append(hosts, h)
		}
	}
	if len(hosts) == 0 {
		writeErr(w, 400, "missing hosts")
		return
	}
	n, err := tr.DeleteHostsExact(hosts)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": n})
}

// deleteAllTraffic purges every recorded exchange, then compacts the index so
// the space is actually returned to the filesystem — an emptied index is the one
// moment a full rewrite is cheap. Evidence already bound to a finding lives in
// the evidence store and is deliberately left alone. Returns the number of
// exchanges deleted and the bytes of index reclaimed.
func (s *Server) deleteAllTraffic(w http.ResponseWriter, r *http.Request) {
	tr := s.m.Traffic()
	if tr == nil {
		writeErr(w, 404, "traffic disabled")
		return
	}
	n, reclaimed, err := tr.DeleteAll()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": n, "reclaimed": reclaimed})
}

// getTrafficExchange returns the full raw request/response of one exchange,
// read on demand from the traffic tree (bodies are not in the paged list).
func (s *Server) getTrafficExchange(w http.ResponseWriter, r *http.Request) {
	tr := s.m.Traffic()
	if tr == nil {
		writeErr(w, 404, "traffic disabled")
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" {
		writeErr(w, 400, "missing id")
		return
	}
	req, resp, err := tr.Get(id)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"req": req, "resp": resp})
}

// getTrafficBlob streams one oversized body by its sha256. Bodies past the inline
// threshold are not carried by the exchange endpoint — it returns a preview plus
// an "@blob sha256:<hash>" pointer — so this is how the UI fetches them whole.
// Streamed rather than buffered: these are the bodies too large to hold in memory.
func (s *Server) getTrafficBlob(w http.ResponseWriter, r *http.Request) {
	tr := s.m.Traffic()
	if tr == nil {
		writeErr(w, 404, "traffic disabled")
		return
	}
	hash := strings.TrimSpace(r.URL.Query().Get("hash"))
	if hash == "" {
		writeErr(w, 400, "missing hash")
		return
	}
	f, size, err := tr.Blob(hash)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", hash+".bin"))
	if _, err := io.Copy(w, f); err != nil {
		log.Printf("[traffic] 下载 blob %s 中断：%v", hash, err)
	}
}

// getSettings returns the runtime app settings the UI toggles. The Brave API key
// is returned as a boolean presence flag (brave_key_set), never the value itself,
// so the UI can show "configured" without echoing the secret back.
func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.settingsPayload())
}

func (s *Server) settingsPayload() map[string]any {
	on, backend, braveKey, tavilyKey, proxy := s.m.WebSearch()
	globalProxy, poolEntry := s.globalProxyView()
	proxyCheckURL, _, _ := s.m.pg.GetSetting(settingProxyCheckURL)
	pyStored, _, _ := s.m.pg.GetSetting(settingPythonInterp)
	concOn, concLimit := s.m.ConcurrencyLimit()
	if concLimit == 0 {
		concLimit = defaultConcurrencyLimit // 关闭时也回显一个合理默认值给 UI
	}
	out := map[string]any{
		"traffic_capture":            s.m.TrafficEnabled(),
		"traffic_retention_days":     trafficRetentionDays(s.m.pg),
		"task_artifacts_enabled":     s.m.pg.GetBool(settingTaskArtifactsEnabled, false),
		"artifact_preview_enabled":   s.m.pg.GetBool(settingArtifactPreviewEnabled, false),
		"vision_enabled":             s.m.pg.GetBool(settingVisionEnabled, false),
		"coverage_ledger_enabled":    s.m.pg.GetBool(settingCoverageLedgerEnabled, false),
		"coverage_matrix_enabled":    s.m.pg.GetBool(settingCoverageMatrixEnabled, false),
		"noise_governor_enabled":     s.m.pg.GetBool(settingNoiseGovernorEnabled, false),
		"noise_profile":              egress.CurrentProfile().Name,
		"untrusted_boundary_enabled": s.m.pg.GetBool(settingUntrustedBoundaryEnabled, false),
		"antipoll_enabled":           s.m.pg.GetBool(settingAntipollEnabled, false),
		"traffic_rewrite_enabled":    s.m.pg.GetBool(settingTrafficRewriteEnabled, false),
		"agent_traffic_binding":      s.m.pg.GetBool(settingAgentTrafficBinding, false),
		"finding_auto_merge_enabled": s.findingAutoMergeEnabled(),
		"finding_verify_mode":        findingVerifyMode(s.m.pg),
		"llm_record":                 s.m.LLMRecordEnabled(),
		"web_search_enabled":         on,
		"web_search_backend":         backend,
		"brave_key_set":              strings.TrimSpace(braveKey) != "",
		"tavily_key_set":             strings.TrimSpace(tavilyKey) != "",
		"web_search_proxy":           proxy,                       // 独立出口代理(http/https/socks5)，空=直连
		"global_proxy":               maskedSecret(globalProxy),   // 全局出口代理；掩码回显（保留旧字段读兼容）
		"global_proxy_pool_entry":    poolEntry,                   // 激活的受管代理池条目 {id,label}，null=手动/未激活
		"proxy_check_url":            maskedSecret(proxyCheckURL), // 代理健康检查 echo URL；掩码回显
		"proxy_check_url_set":        strings.TrimSpace(proxyCheckURL) != "",
		"egress_proxy_pool":          s.m.ProxyPool(),             // 捕获关闭时轮询使用的出口代理池
		"python_interpreter":         strings.TrimSpace(pyStored), // 用户/自动设的值(空=用运行时检测)
		"workers":                    s.m.Workers(),               // 并发工作 agent 数(默认3)；对之后启动的任务生效
		"worker_pool_profile_ids":    s.m.WorkerPoolProfileIDs(),  // Worker 模型池（按槽位循环分配）；空=沿用角色绑定/模型链/全局
		"task_concurrency_enabled":   concOn,                      // 任务并发上限开关(默认关)
		"task_concurrency_limit":     concLimit,                   // 同时运行任务上限(开启后默认5)
		// LLM 轮询(故障转移)。默认关；开启后走全局激活配置的 agent 在当前配置不可用时
		// 自动切到下一个配置。bind_fallback 仅在轮询开启时有意义(默认关)。
		"llm_pool_enabled":       s.m.LLMPoolEnabled(),
		"llm_pool_bind_fallback": s.m.LLMPoolBindFallback(),
		// 操作约束注入范围(默认都开):把本任务的 allow/deny 约束拼进对应 agent 的系统提示。
		"constraints_inject_planner": s.constraintInjectPlanner(),
		"constraints_inject_worker":  s.constraintInjectWorker(),
		// 实验功能:noa 模型驱动上下文压缩(默认关)。开启后平台接入的四类 agent 由 noa
		// 接管上下文压缩,取代内置 compaction;每 run 读一次,对之后启动的 run 生效。
		"noa_compaction": s.m.NoaCompactionEnabled(),
		// 意图级软预算：usage 累计到顶后注入一次收尾提醒，不杀进程。
		"intent_budget_enabled":   s.m.pg.GetBool(settingIntentBudgetEnabled, defaultIntentBudgetEnabled),
		"intent_budget_tokens":    int(intentBudgetFromPG(s.m.pg).Tokens),
		"planner_handoff_save":    s.m.pg.GetBool(db.PlannerHandoffSaveSetting, true),
		"planner_handoff_restore": s.m.pg.GetBool(db.PlannerHandoffRestoreSetting, true),
		// 漏洞 IM 推送的全局项。渠道本身是独立资源，走 /api/notify/* 管理；
		// 这里只放「作用于全部渠道」的三项。
		// 运行期行为开关（默认开）：出站 HTTP 身份、命令资源限制。改完即时生效。
		"http_identity_enabled":      s.m.pg.GetBool(settingRuntimeHTTPIdentity, true),
		"tool_guard_enabled":         s.m.pg.GetBool(settingRuntimeToolGuard, true),
		"log_level":                  xlog.LevelString(),
		"llm_judge_pre_ask_enabled":  s.m.pg.GetBool("llm_judge_pre_ask_enabled", false),
		"notify_enabled":             s.m.pg.GetBool(settingNotifyEnabled, true),
		"notify_public_base_url":     notifyPublicBaseURL(s.m.pg),
		"notify_digest_interval_min": notifyDigestIntervalMin(s.m.pg),
	}
	for k, v := range s.sophonSettingsPayload() {
		out[k] = v
	}
	for _, d := range featureFlagDefs {
		if d.Stage != "" && d.Stage != "existing" && d.JSONKey != "" {
			out[d.SettingKey] = d.Resolve(s).Enabled
		}
	}
	out["feature_flags"] = s.featureFlagsPayload()
	return out
}

// notifyPublicBaseURL 读推送回链用的外部地址。
func notifyPublicBaseURL(pg *db.DB) string {
	v, _, _ := pg.GetSetting(settingNotifyPublicBaseURL)
	return v
}

// notifyDigestIntervalMin 读汇总周期（分钟），非法或未配置时回落到默认值。
// 回显默认值而不是空串，UI 才能把当前生效值填进输入框。
func notifyDigestIntervalMin(pg *db.DB) int {
	v, ok, _ := pg.GetSetting(settingNotifyDigestMinutes)
	if !ok {
		return notifyDefaultDigestMinutes
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		return notifyDefaultDigestMinutes
	}
	return n
}

// pgDetectPython re-runs interpreter detection, stores + returns it.
func (s *Server) pgDetectPython(w http.ResponseWriter, r *http.Request) {
	p := detectPython()
	if p == "" {
		writeErr(w, 404, "未检测到 python(python3/python 均不在 PATH)")
		return
	}
	if err := s.m.pg.SetSetting(settingPythonInterp, p); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"python_interpreter": p})
}

// putSettings applies a settings change. Toggling traffic_capture rebuilds the
// agents (applyLLM) so the new proxy/traffic-tools/prompt state takes hold — when
// off, agents get no proxy config, no traffic tools, and no proxy prompt content.
func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TrafficCapture      *bool   `json:"traffic_capture"`
		AgentTrafficBinding *bool   `json:"agent_traffic_binding"`
		FindingAutoMerge    *bool   `json:"finding_auto_merge_enabled"`
		FindingVerifyMode   *string `json:"finding_verify_mode"`
		LLMRecord           *bool   `json:"llm_record"` // LLM 录制开关（默认关）；即时生效，无需重建 agent
		// Web search. WebSearchEnabled/Backend toggle the tool + backend; BraveKey/TavilyKey
		// are optional — omit (null) to leave a stored key untouched, send "" to clear.
		WebSearchEnabled     *bool     `json:"web_search_enabled"`
		WebSearchBackend     *string   `json:"web_search_backend"`
		BraveKey             *string   `json:"brave_search_api_key"`
		TavilyKey            *string   `json:"tavily_search_api_key"`
		WebSearchProxy       *string   `json:"web_search_proxy"`       // 独立出口代理(http/https/socks5)；null=不改，""=清空
		GlobalProxy          *string   `json:"global_proxy"`           // 全局出口代理(http/https/socks5)；null=不改，""=清空(直连)
		ProxyCheckURL        *string   `json:"proxy_check_url"`        // 可选：代理健康检查 echo URL；null/掩码=不改，""=清空
		EgressProxyPool      *[]string `json:"egress_proxy_pool"`      // 捕获关闭时的出口代理池
		TrafficRetentionDays *int      `json:"traffic_retention_days"` // 流量保留天数；0=永久保留
		PythonInterp         *string   `json:"python_interpreter"`     // 自定义脚本工具的 python 解释器路径
		Workers              *int      `json:"workers"`                // 并发工作 agent 数(>0)；对之后启动的任务生效
		// Ported from sharenjun/ARTEX-main@cf084b8 server/settings_api.go（B6）：Worker
		// 模型池（按 work#1、work#2… 循环分配，最多 32 个；同一槽位在任务内固定）。
		WorkerPoolProfileIDs *[]int64 `json:"worker_pool_profile_ids"`
		// 任务并发上限:同时「运行中」的任务数上限。关闭=不限;开启后新建任务超限则排队,有空位自动启动。
		ConcurrencyEnabled *bool `json:"task_concurrency_enabled"`
		ConcurrencyLimit   *int  `json:"task_concurrency_limit"`
		// LLM 轮询(故障转移)开关 + 「绑定配置失败也兜底回轮询链」开关。两者都需要
		// 重建 provider 链才生效，走下面的 changed → applyLLM 路径。
		LLMPoolEnabled      *bool `json:"llm_pool_enabled"`
		LLMPoolBindFallback *bool `json:"llm_pool_bind_fallback"`
		// 操作约束注入范围开关(默认都开);即时生效(planner/worker 每轮读),无需重建 agent。
		ConstraintsInjectPlanner *bool `json:"constraints_inject_planner"`
		ConstraintsInjectWorker  *bool `json:"constraints_inject_worker"`
		// 实验功能:noa 上下文压缩开关(默认关);每 run 读,对之后启动的 run 生效,无需重建 agent。
		NoaCompaction *bool `json:"noa_compaction"`
		// 意图级软预算。每 run 读取，修改后对之后启动的意图生效。
		IntentBudgetEnabled   *bool `json:"intent_budget_enabled"`
		IntentBudgetTokens    *int  `json:"intent_budget_tokens"`
		PlannerHandoffSave    *bool `json:"planner_handoff_save"`
		PlannerHandoffRestore *bool `json:"planner_handoff_restore"`
		// 漏洞 IM 推送的全局项。三者都由投递引擎每轮读一次，改完即时生效，
		// 不需要重建 agent 或重启。
		// 运行期行为开关（默认开），即时生效，无需重建 agent。
		HTTPIdentity *bool `json:"http_identity_enabled"`
		ToolGuard    *bool `json:"tool_guard_enabled"`
		// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B8）：日志级别热切换。
		LogLevel *string `json:"log_level"`
		// B10：ask 规则模型预审总开关（0.1.8 新特性，默认关闭）。
		JudgePreAskEnabled       *bool   `json:"llm_judge_pre_ask_enabled"`
		NotifyEnabled            *bool   `json:"notify_enabled"`
		NotifyBaseURL            *string `json:"notify_public_base_url"`
		NotifyDigestMins         *int    `json:"notify_digest_interval_min"`
		TaskArtifactsEnabled     *bool   `json:"task_artifacts_enabled"`
		ArtifactPreviewEnabled   *bool   `json:"artifact_preview_enabled"`
		VisionEnabled            *bool   `json:"vision_enabled"`
		CoverageLedgerEnabled    *bool   `json:"coverage_ledger_enabled"`
		CoverageMatrixEnabled    *bool   `json:"coverage_matrix_enabled"`
		NoiseGovernorEnabled     *bool   `json:"noise_governor_enabled"`
		NoiseProfile             *string `json:"noise_profile"`
		UntrustedBoundaryEnabled *bool   `json:"untrusted_boundary_enabled"`
		AntipollEnabled          *bool   `json:"antipoll_enabled"`
		TrafficRewriteEnabled    *bool   `json:"traffic_rewrite_enabled"`
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var sp sophonSettingsPatch
	if err := json.Unmarshal(body, &sp); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.applyNewFeatureFlagSettings(body); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.applySophonSettings(sp); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	req.GlobalProxy = keepIfMasked(req.GlobalProxy)
	req.ProxyCheckURL = keepIfMasked(req.ProxyCheckURL)
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B8）：log_level 即时生效并落 settings。
	if req.JudgePreAskEnabled != nil {
		if err := s.m.pg.SetBool("llm_judge_pre_ask_enabled", *req.JudgePreAskEnabled); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.LogLevel != nil {
		lv := strings.ToLower(strings.TrimSpace(*req.LogLevel))
		if _, ok := xlog.ParseLevel(lv); !ok {
			writeErr(w, 400, "log_level 必须是 debug/info/warn/error")
			return
		}
		if err := s.m.pg.SetSetting("log_level", lv); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		xlog.SetLevel(lv)
	}
	if req.HTTPIdentity != nil {
		if err := s.m.pg.SetBool(settingRuntimeHTTPIdentity, *req.HTTPIdentity); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.ToolGuard != nil {
		if err := s.m.pg.SetBool(settingRuntimeToolGuard, *req.ToolGuard); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.ConstraintsInjectPlanner != nil {
		if err := s.m.pg.SetBool(settingConstraintsInjectPlanner, *req.ConstraintsInjectPlanner); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.FindingAutoMerge != nil {
		if err := s.m.pg.SetBool(settingFindingAutoMergeEnabled, *req.FindingAutoMerge); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.FindingVerifyMode != nil {
		mode := strings.ToLower(strings.TrimSpace(*req.FindingVerifyMode))
		if mode != "auto" && mode != "off" {
			writeErr(w, 400, "finding_verify_mode 只能是 auto 或 off")
			return
		}
		if err := s.m.pg.SetSetting(settingFindingVerifyMode, mode); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.ConstraintsInjectWorker != nil {
		if err := s.m.pg.SetBool(settingConstraintsInjectWorker, *req.ConstraintsInjectWorker); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.NoaCompaction != nil {
		// 每 run 读的解析器,切换即时对之后启动的 run 生效,无需 applyLLM 重建。
		if err := s.m.SetNoaCompaction(*req.NoaCompaction); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.IntentBudgetTokens != nil {
		n := int64(*req.IntentBudgetTokens)
		if n < minIntentBudgetTokens || n > maxIntentBudgetTokens {
			writeErr(w, 400, fmt.Sprintf("intent_budget_tokens 必须在 %d–%d 之间", minIntentBudgetTokens, maxIntentBudgetTokens))
			return
		}
	}
	if req.PlannerHandoffSave != nil || req.PlannerHandoffRestore != nil {
		// Ported from sharenjun/ARTEX-main@cf084b8 server/settings_api.go（B5）：两个开关
		// 在同一把任务级门锁下原子写入，任何任务正在提交交接时整体拒绝而不是半改。
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		err := s.m.pg.SetPlannerHandoffSettings(ctx, req.PlannerHandoffSave, req.PlannerHandoffRestore)
		cancel()
		if errors.Is(err, db.ErrPlannerHandoffBusy) {
			writeErr(w, http.StatusConflict, "任务正在提交状态，交接设置未修改，请稍后重试")
			return
		}
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.IntentBudgetEnabled != nil {
		if err := s.m.pg.SetBool(settingIntentBudgetEnabled, *req.IntentBudgetEnabled); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.IntentBudgetTokens != nil {
		if err := s.m.pg.SetSetting(settingIntentBudgetTokens, strconv.Itoa(*req.IntentBudgetTokens)); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	// 推送全局项:投递引擎每轮重新读取,所以即时生效、无需重启。
	if req.NotifyEnabled != nil {
		if err := s.m.pg.SetBool(settingNotifyEnabled, *req.NotifyEnabled); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.NotifyBaseURL != nil {
		// 统一裁掉尾部斜杠:回链拼接用的是 fmt.Sprintf("%s/function/..."),
		// 留着尾部斜杠会产出 "//function/..." 这种双斜杠路径。
		base := trimTrailingSlash(strings.TrimSpace(*req.NotifyBaseURL))
		if base != "" && !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
			writeErr(w, 400, "回链地址需以 http:// 或 https:// 开头")
			return
		}
		if err := s.m.pg.SetSetting(settingNotifyPublicBaseURL, base); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.NotifyDigestMins != nil {
		// 下限 1 分钟:更短的周期等于实时推送,那样应该直接把渠道改成 realtime 模式。
		if *req.NotifyDigestMins < 1 || *req.NotifyDigestMins > 24*60 {
			writeErr(w, 400, "汇总周期需在 1 到 1440 分钟之间")
			return
		}
		if err := s.m.pg.SetSetting(settingNotifyDigestMinutes, strconv.Itoa(*req.NotifyDigestMins)); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.Workers != nil {
		if err := s.m.SetWorkers(*req.Workers); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		// P8：全局并发变化即时同步到「跟随全局」的运行中任务（有任务级覆盖的不动）。
		s.engine.ReconcileDefaultWorkers()
	}
	if req.WorkerPoolProfileIDs != nil {
		// Ported from sharenjun/ARTEX-main@cf084b8 server/settings_api.go（B6）：先校验
		// （数量上限/重复/配置存在）再落库；空数组=清空模型池，回到既有链路。
		if err := s.validateWorkerPoolProfiles(*req.WorkerPoolProfileIDs); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		raw, _ := json.Marshal(*req.WorkerPoolProfileIDs)
		if err := s.m.pg.SetSetting(settingWorkerPoolProfiles, string(raw)); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.ConcurrencyEnabled != nil || req.ConcurrencyLimit != nil {
		// 部分 PUT:未给的字段用当前值兜底,避免只改一个把另一个重置。
		curOn, curLimit := s.m.ConcurrencyLimit()
		if curLimit == 0 {
			curLimit = defaultConcurrencyLimit
		}
		on, limit := curOn, curLimit
		if req.ConcurrencyEnabled != nil {
			on = *req.ConcurrencyEnabled
		}
		if req.ConcurrencyLimit != nil {
			limit = *req.ConcurrencyLimit
		}
		if err := s.m.SetConcurrency(on, limit); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		// 立即协调一次:关闭时放行全部排队,调高上限时补位启动,不必等下一个 tick。
		// 批 5 B2 出口审查:启动时向进程级共享 EgressGuard 注册平台敏感指纹。
		s.registerEgressFingerprints()
		go s.reconcileConcurrency()
	}
	if req.PythonInterp != nil {
		if err := s.m.pg.SetSetting(settingPythonInterp, strings.TrimSpace(*req.PythonInterp)); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.LLMRecord != nil {
		// 录制器每次调用读取该标志，切换即时生效，无需 applyLLM 重建。
		if err := s.m.SetLLMRecordEnabled(*req.LLMRecord); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	for key, v := range map[string]*bool{
		settingTaskArtifactsEnabled: req.TaskArtifactsEnabled, settingArtifactPreviewEnabled: req.ArtifactPreviewEnabled,
		settingVisionEnabled: req.VisionEnabled, settingCoverageLedgerEnabled: req.CoverageLedgerEnabled, settingCoverageMatrixEnabled: req.CoverageMatrixEnabled,
		settingNoiseGovernorEnabled: req.NoiseGovernorEnabled, settingUntrustedBoundaryEnabled: req.UntrustedBoundaryEnabled,
		settingAntipollEnabled: req.AntipollEnabled, settingTrafficRewriteEnabled: req.TrafficRewriteEnabled,
	} {
		if v != nil {
			if err := s.m.pg.SetBool(key, *v); err != nil {
				writeErr(w, 500, err.Error())
				return
			}
		}
	}
	if req.NoiseGovernorEnabled != nil {
		name := "off"
		if *req.NoiseGovernorEnabled {
			name = "balanced"
		}
		_ = s.m.pg.SetSetting(settingNoiseProfile, name)
		egress.SetProfile(egress.ProfileByNameOrOff(name))
	}
	if req.TrafficRewriteEnabled != nil {
		s.reloadRewriteRules()
	}
	if req.NoiseProfile != nil {
		name := strings.ToLower(strings.TrimSpace(*req.NoiseProfile))
		p, ok := egress.ProfileByName(name)
		if !ok {
			writeErr(w, 400, "noise_profile must be off, quiet, balanced or aggressive")
			return
		}
		if err := s.m.pg.SetSetting(settingNoiseProfile, name); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		egress.SetProfile(p)
	}
	changed := false
	if req.LLMPoolEnabled != nil {
		if err := s.m.SetLLMPoolEnabled(*req.LLMPoolEnabled); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		changed = true // the provider chain itself changes shape → rebuild
	}
	if req.LLMPoolBindFallback != nil {
		if err := s.m.SetLLMPoolBindFallback(*req.LLMPoolBindFallback); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		changed = true
	}
	if req.LLMPoolEnabled != nil || req.LLMPoolBindFallback != nil {
		// Pinned tasks' planner/worker and per-profile chat agents hold providers
		// built under the OLD switch state — drop them so they pick up the new one.
		s.invalidateProfileAgents()
	}
	if req.AgentTrafficBinding != nil {
		if err := s.m.pg.SetBool(settingAgentTrafficBinding, *req.AgentTrafficBinding); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.TrafficCapture != nil {
		if err := s.m.SetTrafficEnabled(*req.TrafficCapture); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		changed = true
	}
	if req.GlobalProxy != nil {
		// Validation failure (bad scheme/host) is a client error, not a 500.
		if err := s.m.SetGlobalProxy(*req.GlobalProxy); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		changed = true // capture-off egress is baked into agents at build time → rebuild
	}
	if req.ProxyCheckURL != nil {
		v := strings.TrimSpace(*req.ProxyCheckURL)
		if v != "" {
			if _, err := validateProxyCheckURL(v); err != nil {
				writeErr(w, 400, err.Error())
				return
			}
		}
		if err := s.m.pg.SetSetting(settingProxyCheckURL, v); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.EgressProxyPool != nil {
		if err := s.m.SetProxyPool(*req.EgressProxyPool); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		changed = true
	}
	if req.TrafficRetentionDays != nil {
		if *req.TrafficRetentionDays < 0 || *req.TrafficRetentionDays > maxTrafficRetentionDays {
			writeErr(w, 400, fmt.Sprintf("traffic_retention_days 必须在 0–%d 之间", maxTrafficRetentionDays))
			return
		}
		if err := s.m.pg.SetSetting(settingTrafficRetentionDays, strconv.Itoa(*req.TrafficRetentionDays)); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if req.WebSearchEnabled != nil || req.WebSearchBackend != nil || req.BraveKey != nil || req.TavilyKey != nil || req.WebSearchProxy != nil {
		// Fill unspecified fields from current state so a partial PUT doesn't reset them.
		on, backend, _, _, _ := s.m.WebSearch()
		if req.WebSearchEnabled != nil {
			on = *req.WebSearchEnabled
		}
		if req.WebSearchBackend != nil {
			backend = *req.WebSearchBackend
		}
		if err := s.m.SetWebSearch(on, backend, req.BraveKey, req.TavilyKey, req.WebSearchProxy); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		changed = true
	}
	if changed {
		// rebuild agents so the new proxy/tools/prompt/web-search take hold (only if LLM configured).
		s.cfgMu.Lock()
		cfg, on := s.llmCfg, s.llmOn
		s.cfgMu.Unlock()
		if on {
			if err := s.applyLLM(cfg); err != nil {
				writeErr(w, 500, err.Error())
				return
			}
		}
	}
	writeJSON(w, 200, s.settingsPayload())
}

// testWebSearch runs a real "test" search with the given (or currently saved)
// backend/proxy/key to verify the config can actually reach a search backend —
// mirroring testLLM. Backend/proxy come from the request (so the form's unsaved
// edits are tested); empty API keys fall back to stored values so the user need
// not retype them. Always 200 with {ok, error?, count?, backend?}.
func (s *Server) testWebSearch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Backend   string `json:"web_search_backend"`
		Proxy     string `json:"web_search_proxy"`
		BraveKey  string `json:"brave_search_api_key"`
		TavilyKey string `json:"tavily_search_api_key"`
	}
	// Empty body is fine — fall back entirely to the saved config below.
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err != io.EOF {
		writeErr(w, 400, err.Error())
		return
	}
	_, backend, storedBraveKey, storedTavilyKey, _ := s.m.WebSearch()
	if strings.TrimSpace(req.Backend) != "" {
		backend = req.Backend
	}
	// Proxy is taken from the form as-is (empty = direct), so testing reflects exactly
	// what's shown — including an intentional "clear proxy to test direct" before saving.
	proxy := strings.TrimSpace(req.Proxy)
	// API keys are secrets the form omits when already saved, so fall back to stored.
	braveKey := storedBraveKey
	if strings.TrimSpace(req.BraveKey) != "" {
		braveKey = req.BraveKey
	}
	tavilyKey := storedTavilyKey
	if strings.TrimSpace(req.TavilyKey) != "" {
		tavilyKey = req.TavilyKey
	}
	cfg := actool.WebSearchConfig{Backend: backend, BraveAPIKey: braveKey, TavilyAPIKey: tavilyKey, Proxy: proxy}
	// Hard cap so a slow/blocked proxy can't hang the request.
	wall := 30 * time.Second
	// deepseek 的凭据不在表单里，来自当前激活的 LLM 配置；同时它每次搜索都跑一次
	// 模型推理，30s 的通用上限偏紧，单独放宽。这里不预判配置能不能用——测这一下
	// 本来就是给用户自己确认的手段，真跑不通时下面的报错比预判更有信息量。
	probeQuery := "test"
	if strings.TrimSpace(backend) == deepSeekWebSearchBackend {
		cfg.DeepSeekBaseURL, cfg.DeepSeekAPIKey, cfg.DeepSeekModel = s.m.deepSeekSearchCreds()
		wall = 120 * time.Second
		// 搜索词由 DeepSeek 端的模型自行决定，"test" 太空泛会让它跳过搜索直接作答。
		probeQuery = "DeepSeek company official website"
	}
	ctx, cancel := context.WithTimeout(r.Context(), wall)
	defer cancel()
	results, err := actool.WebSearchProbe(ctx, cfg, probeQuery, 3)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "backend": backend})
		return
	}
	if len(results) == 0 {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "搜索返回 0 条结果（可能被限流或代理不通）", "backend": backend})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "count": len(results), "backend": backend})
}

// mainSessions lists the task's main-agent conversation segments (newest-first) and
// the current one. The frontend renders these as switchable sessions under 主 Agent.
func (s *Server) mainSessions(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "task not found")
		return
	}
	list, err := t.Store.ListMainSessions()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	current := 0
	if len(list) > 0 {
		current = list[0].Seq // newest-first
	}
	writeJSON(w, 200, map[string]any{"sessions": list, "current": current})
}

// newMainSession starts a fresh main-agent conversation segment. Only the segment
// counter advances — the task's exploration graph, assets and goal are untouched, so
// the main agent continues over the same task with a clean transcript/context.
func (s *Server) newMainSession(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "task not found")
		return
	}
	if s.engine.IsDeleting(t.ID) {
		writeErr(w, 409, "任务正在删除，无法新建会话")
		return
	}
	m, err := t.Store.NewMainSession()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"seq": m.Seq, "created_at": rfc3339(m.CreatedAt), "current": m.Seq})
}

// mainChatTurnTimeout 是主 Agent 单轮会话的最终兜底：LLM 网关僵死时到点强制结束。
const mainChatTurnTimeout = 10 * time.Minute

var errMainChatTimeout = errors.New("主 Agent 会话超时(10 分钟兜底)")

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "no active task")
		return
	}
	if s.engine.IsDeleting(t.ID) {
		writeErr(w, 409, "任务正在删除，无法发送新消息")
		return
	}
	// 注意:任务暂停(paused)不拦截主 Agent 对话。主 Agent 编排会话独立于 planner/
	// worker 的暂停,暂停中仍可继续对话(暂停只终止其正在进行的那一轮,见 control())。
	var req struct {
		Message     string           `json:"message"`
		Attachments []chatAttachment `json:"attachments,omitempty"` // 方式1 上传的文件(路径相对任务工作目录)
		Seg         *int             `json:"seg,omitempty"`         // 目标主会话分段;缺省=最新段
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	agentMessage, ok := s.prepareChatMentionMessage(w, req.Message)
	if !ok {
		return
	}
	// Admission is serialized with deletion's chat cancellation. Mark every chat
	// turn busy before its first activity/file write, including rule-mode turns.
	// If deletion wins the race, the second barrier check rejects this request.
	s.chatMu.Lock()
	if s.engine.IsDeleting(t.ID) {
		s.chatMu.Unlock()
		writeErr(w, 409, "任务正在删除，无法发送新消息")
		return
	}
	if s.chatBusy[t.ID] {
		s.chatMu.Unlock()
		writeErr(w, 409, "主 Agent 正在处理上一条消息，请稍候")
		return
	}
	window := t.windowSnapshot()
	now := time.Now()
	if !window.allowed(now) {
		s.chatMu.Unlock()
		if window.waitingToStart(now) {
			writeErr(w, http.StatusConflict, "任务尚未到自动启动时间，请等待定时启动")
		} else {
			writeErr(w, http.StatusConflict, "渗透测试暂停时间已到，请先修改暂停时间")
		}
		return
	}
	parent, endWindow := window.context(s.ctx)
	// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B9）：主 Agent 单轮兜底超时
	// （LLM 网关僵死时强制结束，避免 goroutine 悬挂 + chatBusy 永远占槽）。
	deadlineCtx, stop := context.WithTimeoutCause(parent, mainChatTurnTimeout, errMainChatTimeout)
	ctx, cancelCause := context.WithCancelCause(deadlineCtx)
	cancel := context.CancelCauseFunc(func(cause error) {
		cancelCause(cause)
		stop()
		endWindow()
	})
	ctx = intercept.WithReviewContext(ctx, "", intercept.ReviewBackground{Source: intercept.BackgroundUserMessage, Text: req.Message})
	s.chatBusy[t.ID] = true
	s.chatCancel[t.ID] = cancel
	s.chatMu.Unlock()

	// The turn belongs to whichever main-agent segment the user is chatting in (any
	// segment is interactive, like the top-level chat conversations). Stamp every
	// mainagent row with it so this turn's transcript + activity land in that segment.
	// Missing seg (older clients) falls back to the newest segment.
	mainSeg := 0
	if req.Seg != nil && *req.Seg >= 0 {
		mainSeg = *req.Seg
	} else {
		mainSeg, _ = t.Store.CurrentMainSeg()
	}
	segPtr := &mainSeg

	// Persist + broadcast the human turn so the 主 Agent 编排会话 survives page
	// reloads and updates live: the conversation lives in the activity stream as
	// worker="mainagent" (the per-task activity table, replayed via SSE). With
	// attachments, the activity's Detail carries {text, attachments} so the transcript
	// renders attachment cards.
	humanTurn := userActivityWithAttachments("mainagent", req.Message, req.Attachments)
	humanTurn.MainSeg = segPtr
	s.engine.emitActivity(t, humanTurn)
	var ma *agent.MainAgent
	if s.taskRuntimeAvailable(t, "mainagent") {
		ma = s.agentsForTask(t).main
	}
	if ma != nil {
		// Run the agent on a per-turn cancellable ctx (NOT r.Context()): the turn can
		// take minutes (multi-tool loop), and binding it to the request lifecycle meant
		// a page reload / proxy timeout cancelled it mid-run ("context canceled"). The
		// steps + final answer stream back live via SSE (worker="mainagent"), so the
		// handler returns immediately and the browser never needs to hold the request.
		go func() {
			defer func() {
				s.finishTaskChat(t.ID, cancel)
			}()
			// emit every step (thinking/tool_use/tool_result/text/result) so the main
			// agent session shows its work live, like worker/planner. The final answer
			// is the captured "result" step — no separate reply emit (would duplicate).
			emit := func(rec db.Activity) {
				rec.MainSeg = segPtr
				s.engine.emitActivity(t, rec)
			}
			maTaskID, _ := strconv.ParseInt(t.ID, 10, 64)
			resume := func() { s.reviveTask(t) } // set_goals 新增目标 → 把任务拉回 running
			// 把上传附件的【绝对路径】清单拼进发给 agent 的消息,它据此用 Read/Bash 打开文件。
			// taskDir = agent 的工作目录(CWD),与 chatUpload 落盘、ensureRunDir 一致。
			taskDir := filepath.Join(s.m.dir, "tasks", t.ID)
			agentMsg := composeAgentMessage(agentMessage, req.Attachments, taskDir)
			s.engine.BeginLLMCall(t.ID)
			_, err := ma.Chat(ctx, maTaskID, mainSeg, s.m.Assets(), t.Store, t.Goal, agentMsg, emit, t.Notify, resume, t.NotifyGoal, t.NotifyHint)
			s.engine.EndLLMCall(t.ID)
			if err != nil && ctx.Err() == nil {
				s.engine.emitActivity(t, db.Activity{Worker: "mainagent", Kind: "text", IsError: true, Summary: "（主 Agent 出错：" + err.Error() + "）", MainSeg: segPtr})
			}
		}()
		writeJSON(w, 202, map[string]any{"status": "accepted", "mode": "llm"})
		return
	}
	reply := s.fallbackChat(t, req.Message)
	s.engine.emitActivity(t, db.Activity{Worker: "mainagent", Kind: "text", Summary: reply, MainSeg: segPtr})
	s.finishTaskChat(t.ID, cancel)
	writeJSON(w, 200, map[string]any{"reply": reply, "mode": "rule"})
}

func (s *Server) cancelTaskChat(taskID string, cause error) bool {
	s.chatMu.Lock()
	cancel := s.chatCancel[taskID]
	if cancel != nil {
		cancel(cause)
	}
	s.chatMu.Unlock()
	return cancel != nil
}

func (s *Server) finishTaskChat(taskID string, cancel context.CancelCauseFunc) {
	cancel(agent.AbortChatTurnFinished)
	s.chatMu.Lock()
	delete(s.chatBusy, taskID)
	delete(s.chatCancel, taskID)
	s.chatMu.Unlock()
}

// taskChatStatus reports the authoritative state of the task's main-agent turn.
// Activity timestamps are not a reliable proxy because a tool or LLM call may run
// for minutes without emitting an intermediate frame.
func (s *Server) taskChatStatus(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.PathValue("id"))
	if t == nil {
		writeErr(w, http.StatusNotFound, "task not found")
		return
	}
	s.chatMu.Lock()
	running := s.chatBusy[t.ID]
	s.chatMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]bool{"running": running})
}

// stopChat aborts the in-flight main-agent turn for a task (manual stop button).
// Mirrors pgStopConversation: cancels only the current turn; planner/workers are
// unaffected and continue running. The user can send a new message immediately.
func (s *Server) stopChat(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.PathValue("id"))
	if t == nil {
		writeErr(w, 404, "task not found")
		return
	}
	if !s.cancelTaskChat(t.ID, agent.AbortChatStoppedByUser) {
		writeJSON(w, 200, map[string]any{"status": "idle"})
		return
	}
	writeJSON(w, 200, map[string]any{"status": "stopping"})
}

// fallbackChat is the no-LLM human-steering handler: simple命令 + 态势摘要.
func (s *Server) fallbackChat(t *Task, msg string) string {
	m := strings.TrimSpace(msg)
	lower := strings.ToLower(m)
	switch {
	case strings.HasPrefix(m, "意图") || strings.HasPrefix(lower, "intent"):
		text := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(m, "意图"), "intent"))
		_, _ = t.Store.AddIntent(map[string]any{"summary": text}, 9, nil, "human")
		return "已注入一条高优先级意图：" + text
	case strings.HasPrefix(m, "提示") || strings.HasPrefix(lower, "hint"):
		text := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(m, "提示"), "hint"))
		_, _ = t.Store.AddNode(db.KindHint, map[string]any{"text": text}, 0, "active", "human", nil)
		return "已记录提示，规划者下次会读到：" + text
	default:
		assetCounts, _ := s.m.Assets().CountsByType()
		assets := 0
		for _, c := range assetCounts {
			assets += c
		}
		fnd, _ := t.Store.ListByKind(db.KindFinding, 1000)
		fr, _ := t.Store.Frontier(1000)
		return fmt.Sprintf("（规则模式，未配置 LLM）当前态势：资产 %d，待领意图 %d，确认发现 %d。\n可用指令：以\"意图 ...\"注入意图，\"提示 ...\"给规划者提示。", assets, len(fr), len(fnd))
	}
}

func (s *Server) getReport(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "no active task")
		return
	}
	taskNum, _ := strconv.ParseInt(t.ID, 10, 64)
	// Prefer the persisted finding rows: they contain the detailed report written
	// by the reporter. Exploration nodes only carry the original summary/PoC, so
	// rendering them directly silently drops the delivery sections.
	detailed, err := s.m.pg.ListFindingsForExport(db.FindingFilter{
		TaskID: t.ID, ExcludeStatuses: exportExcludeStatuses,
	}, nil)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	caseViews, caseMemberIDs, caseErr := s.activeFindingCaseViews(r.Context(), taskNum)
	if caseErr != nil {
		writeErr(w, 500, caseErr.Error())
		return
	}
	if len(caseMemberIDs) > 0 {
		filtered := detailed[:0]
		for _, finding := range detailed {
			if finding != nil && caseMemberIDs[finding.ID] {
				continue
			}
			filtered = append(filtered, finding)
		}
		detailed = filtered
	}
	warnings := reportExportWarnings(detailed, caseViews)
	// Legacy tasks may not have a persisted finding row yet. Fall back to graph
	// findings so their report tab does not become empty.
	var graphFindings []*db.Node
	if len(detailed) == 0 && len(caseViews) == 0 {
		graphFindings, _ = t.Store.ListByKind(db.KindFinding, 1000)
	}
	counts := map[string]int{}
	for _, ty := range []string{"root_domain", "ip", "subdomain", "app", "service", "endpoint"} {
		ns, _ := s.m.Assets().QueryByType(ty, 100000, 0)
		if len(ns) > 0 {
			counts[ty] = len(ns)
		}
	}
	goals, _ := t.Store.ListByKind(db.KindGoal, 1000)
	md := report.Markdown(report.Input{
		Title: t.Description, Goal: t.Goal, GeneratedAt: time.Now(),
		AssetCounts: counts, Findings: graphFindings, DetailedFindings: detailed,
		Cases: caseViews, Warnings: warnings, Goals: report.GoalLines(goals),
		Coverage: s.reportCoverage(t),
	})
	if agent.CoverageLedgerEnabled() {
		if ledger, err := s.m.Assets().CoverageLedger(taskNum); err == nil && ledger != nil {
			md += report.LedgerCoverageSection(ledger)
		}
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.WriteHeader(200)
	_, _ = w.Write([]byte(md))
}

func (s *Server) getAudit(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeJSON(w, 200, []any{})
		return
	}
	writeJSON(w, 200, map[string]any{"entries": t.Guard.Audit(), "attributions": t.Guard.Attributions()})
}

// gc is a no-op stub (GC not yet implemented in the new asset store).
func (s *Server) gc(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"removed": 0})
}

// --- utils ---

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,DELETE,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(204)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

func atoiDefault(s string, d int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return d
}

// lookupTask resolves a task by exact id string or canonical numeric id.
// Ported from RuoJi6/ARTEX@c556195 server/orchestration.go（沙箱 API 用）。
func (s *Server) lookupTask(raw string) (*Task, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false
	}
	if t, ok := s.m.Task(trimmed); ok {
		return t, true
	}
	if id, ok := canonicalTaskID(trimmed); ok {
		return s.m.Task(id)
	}
	return nil, false
}

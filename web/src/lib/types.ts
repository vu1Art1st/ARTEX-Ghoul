export interface TaskCompletion {
  attempt_id: number;
  phase: "idle" | "draining" | "reviewing" | "completed" | "interrupted";
  reason: string;
  started_at: string;
  deadline_at: string;
  updated_at: string;
  review?: string;
  goal_gaps?: { goal_id: number; expected_version: number; reason: string }[];
  remaining_work?: {
    intent_id: number;
    state: string;
    summary: string;
    kind?: string;
    reason?: string;
    reference_id?: number;
  }[];
  review_deadline_at?: string;
  failure_kind?: string;
  failure_count?: number;
  next_retry_at?: string;
  recovery_action?: string;
  recovery_history?: { at: string; actor: string; reason: string; failure_kind: string; failure_count: number }[];
}
// Ported from sharenjun/ARTEX-main@cf084b8 web/src/lib/types.ts（B3）：任务收官复核状态。

// Ghoul domain model — types used across the UI.
// Derived from the functional spec (section 7: 关键数据形状).

export type TaskStatus = "created" | "queued" | "running" | "paused" | "done" | "failed" | "timeout";
export type EngineMode = "exploring" | "paused" | "stalled" | "idle";

export interface Task {
  // Ported from sharenjun/ARTEX-main@cf084b8 web/src/lib/types.ts（B3）
  completion?: TaskCompletion;
  // Ported from IcebergN2026/artex-ld@f89a374 web/src/lib/api/tasks.ts（B1 审核闸门）
  review_enabled?: boolean;
  review_auto?: boolean;
  id: string;
  name?: string; // 可选任务名称;空/缺省=未命名,展示时回退到描述
  category_id?: number;
  category_name?: string;
  pinned?: boolean;
  pinned_at?: string | null;
  description: string;
  goal: string;
  status: TaskStatus;
  created_at: string;
  created_unix?: number; // created_at as unix seconds (run-duration calc)
  completed_at?: string; // RFC3339 finish time (done/failed); "" if unfinished
  deadline_at?: string;
  run_window_status?: string;
  report_status?: "writing" | "complete";
  completed_unix?: number; // completed_at as unix seconds (0/undef if unfinished)
  last_activity_unix?: number; // unix seconds of the last activity (0/undef if none)
  paused?: boolean;
  queued?: boolean;
  active?: boolean;
  in_flight?: number;
  findings?: { critical: number; high: number; medium: number; low: number }; // 已登记漏洞数(按严重度分档)
  last_activity?: string;
  stalled?: boolean;
  goals_total?: number;
  goals_met?: number;
  engine_mode?: EngineMode;
  tokens?: TokenTotal; // whole-task token consumption
  llm_profile_id?: number; // LLM profile used; absent = default profile
  llm_profile_ids?: number[]; // ordered task-level failover chain
  llm_rotate?: boolean;
  active_llm_profile_id?: number; // profile used by the next LLM call
  llm_failover_state?: "default" | "ready" | "chain_exhausted" | string;
  llm_failover_reason?: string;
  source_task_ids?: string[]; // directly related tasks inherited as read-only context
  archive_blocked_by_task_id?: string; // live direct dependent that must be archived first
  company_ids?: number[]; // associated company scopes; current company assets join the task at creation
  // P10（RuoJi6/ARTEX@c556195）：累计实际运行秒数 + 无成果止损检查点/停止原因。
  active_run_seconds?: number;
  no_result_seconds?: number;
  no_result_min_findings?: number;
  no_result_min_severity?: string;
  no_result_checked_at?: string;
  stop_reason?: string;
  worker_count?: number; // 任务级 worker 并发：0=跟随全局，1..50=固定槽位（P8 热更新）
  worker_target_count?: number; // 目标并发（0 表示跟随全局，由后端按全局设置解析）
  worker_actual_count?: number; // 当前存活的 worker 循环数
  coverage_enabled?: boolean; // 资产覆盖度功能开关(创建时定,默认开)；false=不计算/不展示覆盖度
}

export interface TaskCategory {
  id: number;
  name: string;
  task_count: number;
  // B13（0.1.8 场景独立组件）：类别启用的组件 key 列表（空 = 未配置）。
  scenario_components?: string[];
  created_at: string;
  updated_at: string;
}

// B13（0.1.8 场景独立组件）：组件声明。
export interface ScenarioComponent {
  key: string;
  title: string;
  group: string;
  order: number;
  roles: string[];
  body: string;
  exclusive_tools?: string[];
}

export interface TaskTemplate {
  id: number;
  name: string;
  description: string;
  goal: string;
  category_id?: number | null; // 预设分类；null/缺省=无
  intercept_rules?: AssetInterceptRuleInput[]; // 预设的任务级拦截/允许规则
  created_at: string;
  updated_at: string;
}

export interface DeleteTaskOptions {
  delete_assets: boolean;
  delete_traffic: boolean;
  delete_files: boolean;
  delete_findings: boolean;
  delete_llm_records: boolean;
}

export interface DeleteTaskResult {
  deleted: string;
  assets_deleted: number;
  assets_detached: number;
  traffic_deleted: number;
  files_deleted: boolean;
  findings_deleted: number;
  llm_records_deleted: number;
  cleanup_warning?: string;
}

export type TaskArchiveState =
  | "archive_queued"
  | "archiving"
  | "archive_failed"
  | "ready"
  | "restore_queued"
  | "restoring"
  | "restore_failed"
  | "delete_queued"
  | "deleting"
  | "delete_failed";

export interface TaskArchiveTokenStats {
  calls?: number;
  input_tokens?: number;
  output_tokens?: number;
  cache_read_tokens?: number;
  cache_write_tokens?: number;
}

export interface TaskArchive {
  id: number;
  task_id: number;
  state: TaskArchiveState;
  phase: string;
  progress: number;
  error?: string;
  warnings?: string[];
  format_version: number;
  sha256?: string;
  original_size: number;
  compressed_size: number;
  task_name: string;
  task_description: string;
  task_goal: string;
  original_status: TaskStatus;
  category_id?: number;
  category_name?: string;
  source_task_ids: number[];
  remaining_timeout_seconds: number;
  data_counts: Record<string, number>;
  aggregate_stats: {
    tokens?: TaskArchiveTokenStats;
    skills?: Record<string, number>;
    tools?: Record<string, number>;
    findings?: Record<string, number>;
  };
  archived_at?: string;
  requested_at: string;
  created_at: string;
  updated_at: string;
}

export interface TaskArchivePage {
  items: TaskArchive[];
  total: number;
  page: number;
  size: number;
}

export interface ArchiveBatchItem {
  id: string;
  archive_id?: number;
  ok: boolean;
  queued: boolean;
  error?: string;
}

// ---- Asset graph (global, shared across tasks) ----
export type AssetType =
  | "company"
  | "domain"
  | "ip"
  | "port"
  | "service"
  | "site"
  | "endpoint"
  | "parameter"
  | "tech"
  | "credential"
  | "data";

export type NodeState = "observed" | "confirmed" | "tombstoned";

export interface AssetNode {
  id: string;
  type: AssetType;
  name: string;
  key: string; // nkey
  value?: string;
  company_id?: string; // 归属公司资产 id；空=未归属
  state: NodeState;
  confidence: number; // 0..1
  attrs?: Record<string, unknown>;
  first_seen: string;
  last_seen: string;
}

export type AssetRel =
  | "owns"
  | "resolves"
  | "exposes"
  | "runs"
  | "serves"
  | "has_endpoint"
  | "has_param"
  | "fingerprinted"
  | "authenticates_as"
  | "reachable"
  | "has_subdomain";

export interface Edge {
  src: string;
  dst: string;
  rel: AssetRel | ExploreRel;
}

// Task asset view — server-side enriched, paginated.
export interface TaskAssetRef {
  id: string;
  name?: string;
  key: string;
  attrs?: Record<string, unknown>;
}

export interface TaskAssetItem extends AssetNode {
  techs?: TaskAssetRef[];
  auth?: TaskAssetRef[];
  params?: TaskAssetRef[];
}

export interface TaskAssetView {
  counts: Record<string, number>;
  total: number;
  items: TaskAssetItem[];
}

// ---- New unified asset model (new backend) ----
export type NewAssetType = "root_domain" | "ip" | "subdomain" | "app" | "service" | "endpoint";

export interface Asset {
  id: number;
  type: NewAssetType;
  company_id?: number;
  task_ids: number[];
  domain?: string;
  root_domain?: string;
  ip?: string;
  c_segment?: string;
  port?: number;
  icp?: string;
  bound_domains?: string[];
  open_ports?: { port: number; service?: string }[];
  record_type?: string;
  record_value?: string[] | string;
  bundle_id?: string;
  app_name?: string;
  category?: string;
  app_description?: string;
  app_icp?: string;
  url?: string;
  service_type?: string;
  service_name?: string;
  favicon_mmh3?: string;
  status_code?: number;
  content_length?: number;
  page_title?: string;
  honeypot_score?: number;
  honeypot_evidence?: string;
  technologies?: string[];
  auth?: Record<string, unknown>[];
  method?: string;
  params?: Record<string, unknown>[];
  extra?: Record<string, unknown>;
  last_seen: string;
  task_source?: string;
  task_source_summary?: string;
  task_source_node_id?: number;
}

export interface IntentAsset {
  intent_id: number | string;
  asset_id: number;
  type: NewAssetType;
  label: string;
  source: string;
  source_summary: string;
  source_node_id?: number;
  source_task_id: number;
  inherited: boolean;
}

export interface TaskAssetMutation {
  requested: number;
  attached: number;
  existing: number;
}

export interface TaskAssetScopeMutation {
  requested: number;
  assets_linked: number;
  assets_existing: number;
  scopes_added: number;
  scopes_existing: number;
}

// ---- Asset coverage graph (per task) ----
// 力导向「资产覆盖图」的一个节点。key 唯一：资产="a:<id>"、公司="c:<id>"、
// 无资产行的根域名="r:<domain>"。in_scope=false 的是仅用于连线的灰色上下文节点。
export interface CoverageGraphNode {
  key: string;
  kind: "company" | "root_domain" | "subdomain" | "ip" | "service" | "app" | "endpoint";
  label: string;
  tested: boolean;
  in_scope: boolean;
  asset_id?: number;
  company_id?: number;
  domain?: string;
  root_domain?: string;
  ip?: string;
  url?: string;
  port?: number;
  service_type?: string;
  app_name?: string;
  page_title?: string;
  status_code?: number;
}

export interface CoverageGraphEdge {
  src: string;
  dst: string;
}

export interface CoverageGraphData {
  nodes: CoverageGraphNode[];
  edges: CoverageGraphEdge[];
}

// 某资产在本任务探索图里关联到的意图/事实/发现（覆盖图节点抽屉用）。
export interface CoverageAssetRef {
  id: number;
  kind: string;
  state: string;
  summary: string;
  source_task_id?: string;
  inherited?: boolean;
}
export interface CoverageAssetRefs {
  intents: CoverageAssetRef[];
  facts: CoverageAssetRef[];
  findings: CoverageAssetRef[];
}

// ---- Workspace file manager (workDir) ----
export interface WorkspaceEntry {
  name: string;
  path: string; // workspace-relative, forward slashes
  dir: boolean;
  size: number;
  mtime: number; // unix millis
}
export interface WorkspaceListing {
  path: string;
  entries: WorkspaceEntry[];
}
export interface WorkspaceFile {
  path: string;
  size: number;
  binary: boolean;
  too_large?: boolean;
  content?: string;
}

// P11（RuoJi6/ARTEX@c556195）：只读任务文件浏览器。
export interface TaskFileEntry extends WorkspaceEntry {
  symlink: boolean;
  intent_id?: number;
  intent_title?: string;
  intent_state?: string;
}
export interface TaskFileListing {
  path: string;
  entries: TaskFileEntry[];
  total: number;
  size: number;
  truncated: boolean;
  missing: boolean;
}

// ---- Host environment and shared artifact library ----
export interface HostTool {
  id: string;
  name: string;
  purpose: string;
  category: string;
  kind: "apt" | "github" | "python" | "manual";
  package?: string;
  import?: string;
  available: boolean;
  path?: string;
  version?: string;
  installable: boolean;
  install?: string;
}

export interface PythonPackage {
  name: string;
  version?: string;
}

export interface HostInstallJob {
  id: string;
  kind: string;
  target: string;
  state: "queued" | "running" | "done" | "failed" | "cancelled" | "interrupted";
  exit_code: number;
  error?: string;
  log: string;
  runtime_id?: number;
  language?: string;
  resolved_version?: string;
  created_at: string;
  started_at?: string;
  ended_at?: string;
}

export interface HostenvStatus {
  deploy_mode: string;
  os: string;
  arch: string;
  tools: HostTool[];
  python: {
    available: boolean;
    interpreter: string;
    manager?: string;
    uv?: string;
    mise?: string;
    system_python?: string;
    venvs_root?: string;
    uv_root?: string;
    mise_root?: string;
    packages: PythonPackage[];
  };
  installer: {
    available: boolean;
    privileged_helper: boolean;
    proxy: string;
  };
}

export interface RuntimeDoctor {
  task_runtime: {
    shared_dir: string;
    venv_python?: string;
    python?: string;
    python_source: "shared" | "uv" | "system" | "missing";
    uv?: string;
    mise?: string;
    java?: string;
    java_home?: string;
    node?: string;
    fallback: boolean;
    warning?: string;
  };
  shared_python: HostenvStatus["python"];
  tools: HostTool[];
}

export interface SharedAsset {
  id: number;
  name: string;
  display_name: string;
  kind: "script" | "tool" | "library" | "skill" | "template" | "ctf_report";
  description: string;
  tags: string[];
  language: string;
  entrypoint: string;
  usage: string;
  dependencies: string[];
  runtime_id?: number;
  runtime_spec?: string;
  healthcheck: Record<string, unknown>;
  current_version: number;
  status: "pending_review" | "published" | "disabled" | "archived";
  source_task_id: number;
  source_intent_id: number;
  created_at: string;
  updated_at: string;
}

export interface PocRecord {
  id: number;
  name: string;
  scope_type: "target" | "product" | "component" | "ctf";
  target_key?: string;
  vendor?: string;
  product?: string;
  component?: string;
  affected_versions?: string;
  fingerprint?: Record<string, unknown>;
  metadata?: Record<string, unknown>;
  cve_ids?: string[];
  cwe_ids?: string[];
  exploit_method?: string;
  prerequisites?: string;
  impact?: string;
  validation_status: "draft" | "reproduced" | "verified" | "stale" | "retired";
  confidence: string;
  source_task_id?: number;
  source_intent_id?: number;
  finding_id?: number;
  asset_ids?: number[];
  artifact_asset_id?: number;
  artifact_version: number;
  last_verified_at?: string;
  created_at: string;
  updated_at: string;
}

export interface TaskRelationSuggestion {
  task_id: number;
  name?: string;
  status: string;
  goal?: string;
  reason: string;
  confidence: number;
  updated_at: string;
}

export interface SharedPublishInput {
  name: string;
  display_name: string;
  kind: SharedAsset["kind"];
  description: string;
  tags: string[];
  language: string;
  entrypoint: string;
  usage: string;
  dependencies: string[];
  runtime_id?: number;
  runtime_spec?: string;
  healthcheck?: Record<string, unknown>;
  source_path: string;
  source_task_id?: number;
  source_intent_id?: number;
  asset_id?: number;
}

export interface SharedAssetVersion {
  id: number;
  asset_id: number;
  version: number;
  source_path: string;
  content_hash: string;
  validation: Record<string, unknown>;
  created_at: string;
}

export interface SharedAssetFileEntry {
  name: string;
  path: string;
  dir: boolean;
  size: number;
  modified_at: string;
}

export interface SharedAssetFile {
  path: string;
  size: number;
  binary: boolean;
  too_large: boolean;
  content?: string;
  modified_at: string;
}

export interface SharedAssetMetaPatch {
  display_name?: string;
  description?: string;
  tags?: string[];
  language?: string;
  usage?: string;
  dependencies?: string[];
  runtime_spec?: string;
  expected_updated_at?: string;
}

export interface SharedAssetEvent {
  id: number;
  asset_id: number;
  action: string;
  actor: string;
  detail: Record<string, unknown>;
  created_at: string;
}

// 任务测试范围的一条（覆盖度分母 + 授权边界）。
export interface TaskScopeRow {
  id: number;
  task_id: number;
  kind: "company" | "root_domain" | "subdomain" | "ip" | "cidr" | "icp" | "keyword";
  company_id?: number;
  company_name?: string; // 后端 JOIN companies 解析，仅 kind=company 有值
  domain?: string;
  net?: string;
  value?: string;
  source: "auto" | "agent" | "manual";
  reason?: string;
}

export type CompanyScopeKind = "domain" | "ip" | "cidr" | "icp" | "keyword";

// 新增企业时提交的结构化资产范围规则。
export interface CompanyScopeRule {
  kind: CompanyScopeKind;
  value: string;
}

// 资产范围写入的结果。errors 是本次提交里不合法的行；warnings 是与本次提交无关、
// 但会让归属结果不符合预期的既有数据问题（如 ip 字段存了主机名的资产）。
export interface CompanyScopeMutation {
  added: number;
  skipped: number;
  invalid: number;
  errors?: string[];
  warnings?: string[];
}

// 公司资产范围规则的一条（归属唯一真值来源）。
export interface ScopeRow {
  id: number;
  company_id: number;
  kind: CompanyScopeKind;
  domain?: string; // kind=domain 时有值
  net?: string; // kind=ip|cidr 时有值
  value?: string; // kind=icp|keyword 时可能由后端直接返回
  raw: string; // 原始用户输入，用于显示和回填
  reason?: string;
}

// 企业：type=company 的资产节点 + 图标 + 资产计数 + 资产范围规则。
export interface Company {
  id: number;
  name: string;
  logo?: string; // 远程图标 URL；空则前端用名称首字母
  asset_count: number;
  scope?: ScopeRow[];
}

// ---- Exploration graph (per task) ----
export type ExploreKind = "task" | "begin" | "goal" | "intent" | "fact" | "finding" | "hint" | "digest";
export type GoalState = "open" | "met" | "abandoned";
export type IntentState = "open" | "running" | "paused" | "done" | "blocked" | "exhausted" | "stopped";
export type FindingState = "confirmed" | "dismissed";
export type HintState = "active" | "consumed";
export type ExploreRel = "spawns" | "derived_from" | "yields" | "proves" | "covers";

export interface TaskNode {
  id: string;
  type: ExploreKind;
  payload?: string;
  priority: number; // 0..10
  state: string; // GoalState | IntentState | FindingState | HintState
  origin: string;
  ts: string;
  source_task_id?: string;
  inherited?: boolean;
  delete_reason?: string; // 意图假删除(state='deleted')时的删除原因
}

// 播报板一页:按创建顺序分页的节点 + 这一页涉及的边 + 边另一端的节点(refs,按 id 索引),
// 这样每条播报都能说清「从哪来、产出了什么」,而不用把整张图拉下来。
export interface ExplorationNodePage {
  items: TaskNode[];
  total: number;
  page: number;
  size: number;
  edges: Edge[];
  refs: Record<string, TaskNode>;
  // 节点 id → 该节点锚定的资产(播报板展开时顺带展示,含本页节点与其邻居)。
  assets: Record<string, FindingAsset[]>;
}

export interface ExplorationNodeQuery {
  page?: number;
  size?: number;
  kinds?: ExploreKind[];
  states?: string[];
  q?: string;
  order?: "asc" | "desc";
}

// 目标管理卡片用的目标(后端已把 payload 拆成 text/vulnclass)。
export interface TaskGoal {
  // Ported from sharenjun/ARTEX-main@cf084b8 web/src/lib/types.ts（B4）：目标检查契约。
  goal_type?: "inspection" | "outcome";
  required_checks?: string[];
  id: string;
  text: string;
  vulnclass?: string;
  state: string; // GoalState
  origin?: string;
  ts: string;
  content_version?: number;
  audit?: {
    at: string;
    event: "prove" | "reject" | "reopen" | "edit";
    actor: string;
    reason: string;
    previous_state: string;
    evidence_id?: number;
  }[];
}

// 约束管理卡片用的操作约束(allow=允许 / deny=禁止)。
export type ConstraintKind = "allow" | "deny";
export interface TaskConstraint {
  id: string;
  kind: ConstraintKind;
  text: string;
  origin?: string;
  ts?: string;
}

// ---- Findings ----
export type Severity = "critical" | "high" | "medium" | "low";

// ---- Task evidence artifacts (Pojun B4) ----
// Data file online preview: backend parses JSON/JSONL/CSV/TSV/text by extension.
export interface DataPreviewPayload {
  type: "json" | "jsonl" | "csv" | "text";
  name: string;
  kind: string;
  bound_finding: number;
  total_rows: number;
  truncated: boolean;
  columns?: string[];
  rows?: unknown[][];
  text?: string;
  total_size: number;
}

// Task-level evidence attachment: screenshots/data samples/logs that ship with
// the report as an evidence bundle.
export interface TaskArtifact {
  id: number;
  task_id: string;
  finding_id?: number;
  name: string;
  kind: string; // image|document|spreadsheet|presentation|pdf|data|log|html|other
  mime?: string;
  size_bytes: number;
  sha256?: string;
  source_url?: string;
  note?: string;
  // Document preview (Office/PDF rendered to page images): state and page count.
  preview_state?: "pending" | "ready" | "failed" | "skipped" | "";
  preview_pages?: number;
  preview_error?: string;
  created_at: string;
}

// 漏洞处置状态:待处理 / 处理中 / 已确认 / 已处理 / 已修复 / 误报 / 忽略 / 重复 / 风险接受。
export type FindingStatus =
  | "pending"
  | "in_progress"
  | "confirmed"
  | "resolved"
  | "fixed"
  | "false_positive"
  | "ignored"
  | "duplicate"
  | "risk_accepted";

// FindingAsset 是一个漏洞绑定的资产(已在后端预渲染 label)。
export interface FindingAsset {
  id: string;
  type: string;
  label: string;
}

export interface Finding {
  traffic_count?: number;
  evidence_version?: number;
  report_evidence_version?: number;
  report_stale?: boolean;
  evidence_grade?: string;
  evidence_check_status?: "matched" | "unmatched" | "not_assessed";
  // BaaRai/ARTEX B1 proof-strength metadata (independent of evidence_grade).
  poe_level?: number;
  verification_status?: string;
  verification_note?: string;
  report_state?: string;
  counterevidence?: string;
  confidence_rationale?: string;
  fingerprint?: string;
  evidence_audit?: unknown[];
  verification?: FindingVerification;
  counter_evidence?: string[];
  pivot_hints?: string[];
  id: string;
  finding_id?: string; // 独立 findings 表的行 id,状态更新的句柄(任务内旧节点可能缺失)
  vulnclass: string;
  name?: string; // 漏洞名称;为空时展示回退到 vulnclass
  severity: Severity;
  status: FindingStatus;
  summary: string;
  evidence: string;
  report?: string; // 详细报告(Markdown);仅详情接口返回,列表为空
  delivery_report?: string;
  delivery_report_cvss_vector?: string;
  delivery_report_evidence_version?: number;
  delivery_report_current_evidence_version?: number;
  delivery_report_stale?: boolean;
  remark?: string; // 人工备注(P14);仅详情/编辑接口返回
  intent_id?: string;
  param_id?: string;
  task_id?: string;
  task_description?: string;
  source_task_id?: string;
  inherited?: boolean;
  assets?: FindingAsset[];
  case_id?: string;
  case_title?: string;
  case_severity?: Severity;
  case_reason?: string;
  case_count?: number;
  ts: string;
}

export interface FindingVerification {
  verdict?: "verified" | "false_positive" | "inconclusive";
  summary?: string;
  evidence?: string;
  counter_evidence?: string[];
  pivot_hints?: string[];
  actor?: string;
  verified_at?: string;
  evidence_version?: number;
}

export interface FindingEvidence {
  id: string;
  finding_id: string;
  kind: string;
  title: string;
  content?: string;
  storage_ref?: string;
  sha256?: string;
  size: number;
  redacted: boolean;
  metadata: Record<string, unknown>;
  created_at: string;
}

export interface FindingEvidenceTimeline {
  finding_id: string;
  version: number;
  report_version: number;
  generic: FindingEvidence[];
  traffic?: FindingTraffic;
  verification?: FindingVerification;
  counter_evidence?: string[];
  pivot_hints?: string[];
}

export interface FindingCase {
  id: string;
  task_id?: string;
  title: string;
  reason: string;
  root_cause_key?: string;
  severity: Severity | "";
  severity_reason: string;
  report?: string;
  version: number;
  report_version: number;
  report_source_version: number;
  report_stale: boolean;
  managed_by: "auto" | "manual";
  locked: boolean;
  active: boolean;
  count: number;
  critical: number;
  high: number;
  medium: number;
  low: number;
  created_at: string;
}

export interface FindingCaseEvent {
  id: string;
  action: string;
  actor: string;
  reason: string;
  finding_ids: number[];
  created_at: string;
}

export interface FindingCaseDetail {
  case: FindingCase;
  members: Finding[];
  events: FindingCaseEvent[];
}

export interface FindingCaseSuggestion {
  title: string;
  reason: string;
  task_id?: string;
}

export interface FindingMergeJob {
  id: string;
  task_id?: string;
  finding_ids: number[];
  case_id?: string;
  case_ids: number[];
  ungrouped_finding_ids: number[];
  group_count: number;
  mode: "cluster" | "regenerate" | "auto";
  input_hash?: string;
  attempts: number;
  status: "queued" | "clustering" | "reporting" | "saving" | "running" | "succeeded" | "failed";
  error?: string;
  created_at: string;
  updated_at: string;
}

// FindingsPage 是发现列表的服务端分页响应。
export interface FindingsPage {
  items: Finding[];
  total: number;
  page: number;
  page_size: number;
}

export interface FindingGroup {
  task_id: string | number | null;
  task_name?: string; // 可选任务名称;空/缺省=未命名
  task_description: string;
  task_status: string;
  count: number;
  critical: number;
  high: number;
  medium: number;
  low: number;
  last_found_at: string;
}

export interface FindingGroupsPage {
  items: FindingGroup[];
  total: number;
  finding_total: number;
  page: number;
  page_size: number;
}

export interface FindingDeepenResponse {
  task_id: string;
  intent_id: string;
  state: IntentState;
  queued: boolean;
}

// FindingStats 是发现全表聚合(统计卡 + 漏洞类型下拉),服务端计算,不受分页影响。
export interface FindingStats {
  total: number;
  pending: number;
  critical: number;
  high: number;
  medium: number;
  low: number;
  vulnclasses: string[];
  tasks: FindingTaskOption[];
}

// FindingTaskOption 是发现页「按任务」筛选下拉的一项:有漏洞的任务(描述为空表示任务已删除,
// 前端回退展示 id)及其漏洞条数。
export interface FindingTaskOption {
  id: string | number;
  name?: string; // 可选任务名称;空/缺省=未命名
  description: string;
  count: number;
}

// FindingQuery 是发现列表分页/筛选/排序参数。
export interface FindingQuery {
  page: number;
  pageSize: number;
  severity?: "all" | Severity;
  status?: "all" | FindingStatus;
  vulnclass?: string;
  task?: string; // 任务 id;"all"/空 = 不按任务筛选
  query?: string;
  sort?: "severity" | "time";
  // 资产树节点 key;选中一个节点 = 选中它的整棵子树。空 = 不按资产筛选。
  assetScope?: string;
  // Ported from IcebergN2026/artex-ld@f89a374 web/src/lib/types.ts（B7）：精确资产 id 集合筛选。
  assetIDs?: number[];
}

// ---- Findings by asset (资产视图) ----
export type FindingAssetKind = "company" | "root_domain" | "subdomain" | "ip" | "service" | "app" | "endpoint" | "none";

// FindingAssetNode 是资产树的一个节点。key 形如 a:<id>(资产)、c:<id>(企业)、
// r:<domain>(库里没有资产行的根域名)、__none__(未关联资产)。
export interface FindingAssetNode {
  key: string;
  parent?: string;
  kind: FindingAssetKind;
  label: string;
  asset_id?: number;
  company_id?: number;
  self: number; // 直接挂在该资产上的发现数
  total: number; // 含子孙、按发现去重
  critical: number;
  high: number;
  medium: number;
  low: number;
  last_found_at: string;
}

export interface FindingAssetTree {
  nodes: FindingAssetNode[];
  finding_total: number;
  truncated: boolean;
  dropped_kinds?: string[];
}

// FINDING_UNASSIGNED_ASSET 与后端 db.FindingUnassignedAsset 对应。
export const FINDING_UNASSIGNED_ASSET = "__none__";

// ---- Activity / sessions ----
export type ActivityKind =
  | "tool_use"
  | "tool_result"
  | "text"
  | "thinking"
  | "result"
  | "user"
  | "intent" // LLM-generated exploration objective leading a worker session (UI-synthesized)
  | "round" // planner round boundary marker (engine-emitted)
  | "usage" // live cumulative token usage (per model turn); not rendered
  | "llm_switch" // automatic/manual task-level LLM switch
  | "llm_failover" // task-level provider switch / chain exhaustion audit event
  | "intercept_request"; // user-approval request from the intercept layer

// ChatAttachment 是一次上传的文件:path 相对该会话/任务工作目录(即 agent 的 CWD)。
export interface ChatAttachment {
  name: string;
  path: string;
  size: number;
  abs?: string; // 绝对路径(scope=staging 暂存上传时返回;建任务前把它写进描述)
}

export interface Activity {
  seq: number;
  intent_id?: string;
  worker: string; // session owner: planner | mainagent | work#1 ...
  ts: string;
  kind: ActivityKind;
  tool?: string;
  tool_use_id?: string;
  is_error?: boolean;
  summary: string;
  detail?: string;
  metadata?: {
    llm_transition?: LLMTransition;
  };
  source_task_id?: string;
  inherited?: boolean;
  main_seg?: number; // main-agent conversation segment (present only on worker="mainagent" rows)
  // token usage (present only on kind='result')
  input_tokens?: number;
  output_tokens?: number;
  cache_read_tokens?: number;
  cache_write_tokens?: number;
}

export interface LLMAuditProfile {
  id: number;
  name: string;
  format: string;
  model: string;
}

export interface LLMTransition {
  mode: "automatic" | "manual" | "exhausted";
  reason: string;
  previous?: LLMAuditProfile;
  next?: LLMAuditProfile;
}

export interface TaskLLMResolution {
  profile_id?: number;
  name: string;
  format: string;
  model: string;
  // Ported from sharenjun/ARTEX-main@cf084b8 web/src/lib/types.ts（B6）：worker_pool 来源。
  source: "task_chain" | "agent_binding" | "worker_pool" | "global_profile" | "environment" | "global";
  available: boolean;
  reason?: string;
}

export interface TaskLLMResolutions {
  mainagent: TaskLLMResolution;
  planner: TaskLLMResolution;
  worker: TaskLLMResolution;
  // Ported from sharenjun/ARTEX-main@cf084b8 web/src/lib/types.ts（B6）：work#1、work#2
  // 等槽位各自的下一次调用配置（多模型池）。
  worker_slots?: Record<string, TaskLLMResolution>;
}

// ---- Agent triggers (P3 调度，仅自定义 agent) ----
export interface AgentTrigger {
  id: number;
  agent_key: string;
  enabled: boolean;
  interval_sec: number; // 定时:每 N 秒(0=不定时)
  on_finding: boolean; // 任意任务发现 finding 时触发
  on_goal_met: boolean; // 任意任务达成目标时触发
  on_task_timeout: boolean; // 任意任务超时时触发
  on_tool_call: boolean; // 选中工具被调用(执行完成)时触发
  on_task_create: boolean; // 任意任务被创建时触发
  interval_message: string; // 各触发条件的独立用户消息
  finding_message: string;
  goal_message: string;
  task_timeout_message: string;
  tool_call_message: string;
  task_create_message: string;
  tool_names: string[]; // on_tool_call 选中的工具 key(至少一个)
  last_fire?: string;
}

// ---- Conversations (chat page) ----
export interface ActiveFindingRetest {
  id: number;
  finding_id: string;
  conversation_id: number;
  status: "pending" | "running";
}

export interface FindingRetest {
  id: number;
  finding_id: number;
  conversation_id: number | null;
  status: "pending" | "running" | "completed" | "failed" | "stopped";
  verdict: "" | "reproduced" | "fixed" | "inconclusive";
  notes: string;
  summary: string;
  evidence: string;
  error: string;
  created_at: string;
  started_at: string | null;
  finished_at: string | null;
}

export interface Conversation {
  id: number;
  running?: boolean; // live server state, returned with the conversation list
  agent_key: string;
  title: string;
  llm_profile_id?: number;
  pinned?: boolean;
  pinned_at?: string | null;
  created_at: string;
  updated_at: string;
}

// ---- Backend logs (/logs page) ----
export interface LogLine {
  seq: number;
  db_id?: number; // server_logs.id; present for DB-persisted lines
  ts: string;
  // Ported from IcebergN2026/artex-ld@f89a374（B8）：xlog 四级日志
  level: "debug" | "info" | "warn" | "error";
  tag: string;
  text: string;
}

export type SessionRole = "mainagent" | "planner" | "worker" | "system";
export type SessionStatus = "running" | "paused" | "done" | "blocked" | "exhausted" | "pending" | "stopped" | "deleted";

// Daily token aggregate bucket (GET /api/tokens/daily).
export interface DailyTokenBucket {
  date: string; // "YYYY-MM-DD"
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

// Per-worker token usage (GET /api/exploration/tokens).
export interface TokenUsage {
  worker: string;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

export interface SessionTokenUsage {
  session: string;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

export interface BatchControlItem {
  id: string;
  ok: boolean;
  status?: string;
  queued?: boolean;
  error?: string;
}

// 批量改分类的逐任务结果。失败只可能是任务已被删除，分类本身的写入是原子的。
export interface BatchCategoryItem {
  id: string;
  ok: boolean;
  error?: string;
}

// Whole-task (all agents) token aggregate.
export interface TokenTotal {
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

// Global per-profile token spend from the llm_usage ledger (GET /api/tokens/usage).
export interface ProfileUsage {
  profile_name: string;
  calls: number;
  tasks: number;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

// One (profile, UTC day) token bucket for the dashboard's daily chart (new source).
export interface ProfileDayUsage {
  profile_name: string;
  date: string; // YYYY-MM-DD
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
}

// Response of GET /api/tokens/usage — the dashboard's "new" (llm_usage) token view.
export interface UsageStats {
  by_profile: ProfileUsage[];
  daily: ProfileDayUsage[];
}

// Per-model token usage for one task (GET /api/llm/records/by-model), from the
// always-on llm_usage metering ledger. calls = number of LLM calls on this model.
export interface ModelTokenStat {
  model: string;
  calls: number;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

export interface Session {
  id: string;
  role: SessionRole;
  title: string;
  status: SessionStatus;
  live: boolean;
  last_activity: string;
  intent_id?: string;
  source_task_id?: string;
  inherited?: boolean;
  seg?: number; // main-agent session: which conversation segment (0 = original)
}

// ---- Security ----
export interface AuditEntry {
  ts: string;
  tool: string;
  action: "allow" | "block";
  reason?: string;
  command?: string;
}

export interface Audit {
  entries?: AuditEntry[];
  attributions?: Record<string, number>;
}

// ---- Traffic ----
export interface TrafficExchange {
  id: string;
  ts: string;
  host: string;
  method: string;
  url: string;
  status: number;
  content_type: string;
  resp_len: number;
}

export interface TrafficResp {
  enabled: boolean;
  proxy?: string;
  count?: number; // global total (unfiltered)
  total?: number; // rows matching the current filter (for pagination)
  page?: number;
  size?: number;
  exchanges?: TrafficExchange[];
}

// Full raw request/response of one exchange (lazy-loaded on row select).
export interface TrafficDetail {
  req: string;
  resp: string;
}

// One distinct recorded host with its exchange count (target picker).
export interface TrafficHost {
  host: string;
  count: number;
}

// ---- App settings (runtime toggles) ----
export interface Settings {
  traffic_capture: boolean;
  agent_traffic_binding: boolean; // Agent 自动绑定流量证据，默认关闭；不影响人工绑定
  finding_auto_merge_enabled?: boolean; // 任务完成后自动复用漏洞归并 Agent
  // Ported from RuoJi6/ARTEX@c556195: 运行期行为开关（默认开，环境变量可锁定）。
  http_identity_enabled?: boolean; // 出站 HTTP 使用浏览器 UA 身份
  tool_guard_enabled?: boolean; // 命令执行内存/超时/PID/输出限制
  llm_record: boolean; // LLM 录制开关（默认关）；关闭时不记录任何 LLM 调用
  // Web search. brave_key_set / tavily_key_set reflect whether a key is stored
  // (the values are never returned). On PUT, send the corresponding field to set/clear.
  web_search_enabled: boolean;
  web_search_backend: string; // "ddgs" | "brave-free" | "tavily" | "deepseek"
  brave_key_set: boolean;
  tavily_key_set: boolean;
  // write-only: only sent on PUT to store/clear the key.
  brave_search_api_key?: string;
  tavily_search_api_key?: string;
  // 独立出口代理(http/https/socks5)，用于访问搜索端点；与记录流量的 MITM 代理无关。空=直连。
  web_search_proxy?: string;
  // 全局出口代理(http/https/socks5，可带 user:pass)，所有目标流量走它。开启流量捕获时作为
  // MITM 上游；关闭捕获时直接注入 agent 的 bash/WebFetch。空=直连。
  global_proxy?: string;
  global_proxy_pool_entry?: { id: number; label: string } | null;
  proxy_check_url?: string;
  proxy_check_url_set?: boolean;
  traffic_retention_days?: number;
  noise_profile?: string;
  task_artifacts_enabled?: boolean;
  artifact_preview_enabled?: boolean;
  vision_enabled?: boolean;
  coverage_ledger_enabled?: boolean;
  noise_governor_enabled?: boolean;
  untrusted_boundary_enabled?: boolean;
  antipoll_enabled?: boolean;
  traffic_rewrite_enabled?: boolean;
  egress_proxy_pool?: string[];
  python_interpreter?: string; // 自定义脚本工具的 python 解释器路径(空=运行时检测)
  workers?: number; // 并发工作 agent 数(默认3)；对之后启动的任务生效
  // Ported from sharenjun/ARTEX-main@cf084b8 web/src/lib/types.ts（B6）：有序 Worker
  // 模型池；空=沿用现有模型选择；按工作槽位循环分配。
  worker_pool_profile_ids?: number[];
  // 任务并发上限:同时「运行中」的任务数上限。关闭=不限;开启后新建任务超限则排队,有空位自动启动。
  task_concurrency_enabled?: boolean; // 默认 false
  task_concurrency_limit?: number; // 开启后默认 5
  // LLM 轮询(故障转移)。默认关；开启后「未指定模型」的 agent 在当前配置不可用
  // （余额不足/key 失效/限流/服务异常）时自动切到下一个配置。
  llm_pool_enabled?: boolean; // 默认 false
  // 绑定了指定配置的 agent/任务失败时是否也回落到轮询链。默认 false = 绑定即独占。
  llm_pool_bind_fallback?: boolean;
  // 操作约束注入范围(默认都开):把任务的 allow/deny 约束拼进对应 agent 的系统提示。
  constraints_inject_planner?: boolean;
  constraints_inject_worker?: boolean;
  // 实验功能:noa 模型驱动上下文压缩(默认关)。开启后平台接入的四类 agent(planner/
  // worker/主 agent/对话)由 noa 接管上下文压缩,取代内置 compaction;每 run 读一次,对
  // 之后启动的 run 生效。
  noa_compaction?: boolean;
  // 意图级软预算：单条意图累计 token 到顶后注入一次收尾提醒（不杀进程）。
  intent_budget_enabled?: boolean; // 默认 true
  intent_budget_tokens?: number; // 默认 3000000，范围 500000–20000000
  planner_handoff_save?: boolean; // 默认 true
  planner_handoff_restore?: boolean; // 默认 true
  // ---- 漏洞 IM 推送（渠道本身是独立资源，见 /api/notify/*，这里只有三项全局配置）----
  notify_enabled?: boolean; // 推送总开关，默认开；用于维护期一键止血
  notify_public_base_url?: string; // 漏洞详情回链的外部访问地址；空=消息不带回链
  notify_digest_interval_min?: number; // 汇总模式周期（分钟），默认 30
  // ---- 工具扩展 / WebShell 与隧道（可由环境变量覆盖并锁定）----
  yaml_tools_enabled?: "off" | "on" | "reviewed"; // YAML 本地工具模式
  yaml_tools_dir?: string; // YAML 定义目录，空=默认目录
  tools_path_extra?: string; // 额外注入 Agent PATH 的目录（按分隔符拆分）
  agent_tool_registry_enabled?: boolean; // Agent 工具注册表与动态 PATH 总开关
  tool_catalog_enabled?: boolean; // Tool Catalog 只读状态/校验/安装
  tool_catalog_source_build_enabled?: boolean; // 允许源码构建兜底（默认关）
  tool_catalog_agent_install_enabled?: boolean; // 允许 Agent 触发 Catalog 安装（默认关）
  mcp_max_concurrent_per_server?: number; // 单个 MCP 服务并发上限，0=不限
  mcp_max_concurrent_total?: number; // MCP 全局并发上限，0=不限
  mcp_structured_content_enabled?: boolean; // 透传 MCP structuredContent（默认关）
  webshell_enabled?: boolean; // WebShell 扩展（Godzilla 桥/会话/Payload）总门
  godzilla_enabled?: boolean; // Godzilla 会话驱动
  godzilla_jar?: string; // gsl5.jar 路径，空=自动查找
  godzilla_tls_verify?: boolean; // Godzilla 连接校验 TLS 证书
  godzilla_timeout?: number; // Godzilla 请求超时（秒）
  jdk17_dir?: string; // JDK17 目录，空=自动查找
  payload_factory_enabled?: boolean; // Payload Factory
  payload_plaintext_secrets?: boolean; // Payload 配置中明文回显密钥（默认关）
  tunnel_allow_proxy?: boolean; // 允许隧道经代理（默认关）
  suo5_path?: string; // suo5 可执行文件路径
  suo5_payloads_dir?: string; // suo5 模板目录
  // 被显式环境变量固定的设置项（键=设置名）；对应控件应禁用并提示。
  sophon_env_overrides?: Record<string, boolean>;
}

export interface ProxyPoolEntry {
  id: number;
  label: string;
  address: string;
  address_set: boolean;
  enabled: boolean;
  active: boolean;
  egress_ip: string | null;
  last_check_at: string | null;
  last_check_ok: boolean | null;
  created_at: string;
  updated_at: string;
  check?: { ok: boolean; mode?: string; handshake?: string; egress_ip?: string; error?: string };
}

// ---- 漏洞 IM 推送 ----

// NotificationFilter 是渠道的过滤条件，字段全部可选，缺省即不过滤。
// 后端对所有字段都不加校验：配置畸形时按「命中」处理（宁可多推不可漏推）。
export interface NotificationFilter {
  min_severity?: string; // "" | low | medium | high | critical
  task_ids?: number[]; // 空=不限；非空则要求与漏洞所属任务有交集
  asset_ids?: number[]; // 空=不限；非空则要求与漏洞锚定资产有交集
  vulnclass_include?: string[]; // 空=全收；非空则要求漏洞类型命中任一关键词（大小写不敏感子串）
  vulnclass_exclude?: string[]; // 命中任一关键词即排除（排除优先于包含）
  on_status_change?: boolean; // 是否也接收漏洞处置状态变更事件
}

// NotificationChannel 是一个渠道实例。config 的字段随 kind 而异，
// 且凭据字段在读取时被替换成 "__masked__" 开头的掩码值——原样回传即表示「不改」。
export interface NotificationChannel {
  id: number;
  name: string;
  kind: string;
  enabled: boolean;
  mode: "realtime" | "digest";
  config: Record<string, unknown>;
  filter: NotificationFilter;
  rate_per_min: number;
  created_at: string;
  updated_at: string;
  // secret_keys 由后端按渠道类型给出，前端据此渲染密码框与「留空即不改」提示，
  // 不硬编码任何渠道知识。
  secret_keys: string[];
}

// NotificationKind 是 /api/notify/meta 返回的渠道类型元数据。
export interface NotificationKind {
  kind: string;
  default_rate_per_min: number;
  secret_keys: string[];
}

export interface NotificationMeta {
  kinds: NotificationKind[];
  enabled: boolean;
  public_base_url: string;
  digest_interval_min: string;
  defaults: { digest_interval_min: number };
  stats: {
    channels: number;
    channels_on: number;
    pending: number;
    failed: number;
    sent_today: number;
    backlog_age_ms: number;
  };
}

// NotificationDelivery 是一条投递记录，用于投递历史与失败重发。
export interface NotificationDelivery {
  id: number;
  finding_id: string;
  event_kind: string; // finding_created | finding_status_changed
  channel_id: number;
  channel_name: string;
  channel_kind: string;
  state: "pending" | "sending" | "sent" | "failed" | "skipped";
  attempts: number;
  last_error: string;
  batch_id?: number;
  created_at: string;
  sent_at?: string;
  next_attempt_at: string;
  title: string;
  severity: string;
}

// ---- LLM config ----
export interface LLMProfile {
  id: string;
  name: string;
  format: "openai" | "anthropic" | "openai-responses";
  base_url?: string;
  proxy?: string;
  model: string;
  api_key_hint?: string;
  rate_per_second: number;
  rate_per_minute: number;
  context_window_k?: number;
  // 思考开关(thinking.type): ""=不发送(默认) | "disabled"=关闭 | "enabled"=开启
  thinking_type?: string;
  // 思考强度: ""=不发送(默认) | "low"/"medium"/"high"/"xhigh"/"max"
  reasoning_effort?: string;
  is_default: boolean;
  // 轮询顺位：越大越先被选中。激活配置恒为链首，与本值无关。
  priority?: number;
  // true = 不作为故障转移目标（仍可被 agent/任务显式绑定使用）。
  pool_exclude?: boolean;
  // true（默认）= 流式(SSE) | false = 真·非流式(stream:false，一次性返回)。
  streaming?: boolean;
  // 单次回复的输出上限(token)。0 = 不发送该字段，由服务端默认值决定。
  // 注意与 context_window_k 区分：后者是模型总容量，只在本地用于压缩阈值。
  max_tokens?: number;
  // 上限用哪个请求字段名，仅 format="openai" 有意义：
  // ""=max_tokens(默认) | "max_completion_tokens"(OpenAI 推理模型只认它)
  max_tokens_field?: string;
  // 自定义会话头名：非空时每次请求带该 HTTP 头，头值=当前会话/意图的 session id。
  // ""=不发送。用于按 session-id 头做提示缓存/粘性路由的网关。
  session_header_key?: string;
  // 本配置对重试的覆盖（建连/空响应/同 provider 安全窗口）。留空/全 0 = 跟随全局策略。
  retry?: LLMRetryOverride;
  // 原生视觉三态：""=自动（跟随全局 vision_enabled）| "on"=强制支持 | "off"=强制不支持。
  vision?: "" | "on" | "off";
}

// ---- LLM 重试策略 ----
// 一层重试的两个旋钮。两者都是「0 = 未配置」：
//   attempts    0=用默认次数 | -1=关闭该层重试 | >0=重试次数
//   interval_ms 0=用默认的指数退避 | >0=改用这个固定毫秒间隔
export interface LLMRetryRule {
  attempts: number;
  interval_ms: number;
}

// 单个 LLM 配置能覆盖的三层（都是「跟着端点走」的重试）。
export interface LLMRetryOverride {
  connect: LLMRetryRule; // 建连重试：连接重置/超时/429/5xx，流开始前
  empty: LLMRetryRule; // 空响应重试：完成但没有任何内容（仅 openai 格式）
  stream: LLMRetryRule; // 同 provider 安全窗口重试：未交付输出前的断流重放
}

// 全局策略 = 上面三层的默认值 + 两层只有全局的：
//   breaker 轮询熔断（attempts=连续几次瞬时失败熔断，interval_ms=固定冷却时长）
//   intent  意图重跑（worker 以 model_error 收场后整条意图重跑）
export interface LLMRetryPolicy extends LLMRetryOverride {
  breaker: LLMRetryRule;
  intent: LLMRetryRule;
}

// ---- LLM 轮询（故障转移）----
// 一个配置在轮询链中的位置与健康状态。state:
//   ok       正常
//   degraded 有连续失败但未达熔断阈值
//   tripped  已熔断，冷却期内被跳过（cooldown_secs 为剩余秒数）
export interface LLMPoolMember {
  profile_id: string;
  name: string;
  model: string;
  format: string;
  priority: number;
  active: boolean; // 是否为当前激活配置（恒为链首）
  excluded: boolean; // pool_exclude：不参与轮询
  state: "ok" | "degraded" | "tripped";
  fails: number;
  trips: number;
  cooldown_secs: number;
  last_error?: string;
  last_at?: string;
}

export interface LLMPoolStatus {
  enabled: boolean;
  bind_fallback: boolean;
  chain: LLMPoolMember[];
}

// ---- Agents ----
export interface Agent {
  id: string;
  key: string; // 内置为 goals/planner/mainagent/worker；自定义为用户自定 key
  name: string;
  description?: string;
  role: string;
  builtin: boolean;
  enabled: boolean;
  llm_profile_id?: number | null; // 绑定的 LLM 配置；null/absent = 跟随任务/会话/全局
  max_turns?: number; // 0 = 无限制
  run_seconds?: number; // worker 单次运行墙钟上限(秒)；0 = 无限制
  web_search?: boolean; // 是否启用网络搜索(受系统全局开关门控)
  interactive_shell?: boolean; // 是否启用交互式 shell(持久 PTY 会话工具族)
  // P3 触发后处理策略(仅自定义 agent 有意义)
  trigger_run_mode?: "serial" | "parallel"; // 串行排队 / 每次触发各自并发一个会话
  trigger_merge_mode?: "by_task" | "all" | "none"; // 仅 serial：同任务合并 / 全部合并 / 不合并
  trigger_max_parallel?: number; // 仅 parallel：每 agent 并发上限；0=不限
  // 绑定数量(仅列表接口返回)：可见 MCP / 可见 Skill / 绑定工具
  mcp_count?: number;
  skill_count?: number;
  tool_count?: number;
}

export interface PromptVar {
  name: string;
  description: string;
  example: string;
  source: "exploration" | "runtime" | "distilled";
}

export interface PromptVersion {
  version: number;
  ts: string;
  note: string;
  template_text: string;
}

export interface AgentDetail {
  agent: Agent;
  prompt: string;
  variables: PromptVar[];
  versions: PromptVersion[];
  visibility: { mcp: number[]; skill: string[] };
  // 可绑定的 LLM 配置候选(供「默认模型」下拉)；当前绑定见 agent.llm_profile_id
  llm_profiles?: { id: number; name: string; model: string; is_default: boolean }[];
  wrapup_prompt?: string; // 已保存的收尾提示词(空=用内置默认)
  wrapup_default?: string; // 内置默认收尾提示词(占位/恢复默认)
  wrapup_max_turns?: number; // 已保存的收尾轮数(0=用内置默认)
  wrapup_max_turns_default?: number; // 内置默认收尾轮数(供 "0=默认N" 提示)
  // 任务级超时收尾词(仅 worker/planner，task_timeout_wrapup_supported=true 时才显示该分区)
  task_timeout_wrapup_supported?: boolean;
  task_timeout_wrapup_prompt?: string;
  task_timeout_wrapup_default?: string;
  task_timeout_wrapup_max_turns?: number;
  task_timeout_wrapup_max_turns_default?: number;
}

// ---- MCP ----
export interface MCPServer {
  id: number;
  name: string;
  transport: "stdio" | "http" | "sse";
  command?: string;
  args: string[];
  env: Record<string, string>;
  url?: string;
  enabled: boolean;
  insecure?: boolean; // http: skip TLS cert verification (self-signed servers)
  tool_allowlist?: string[]; // Ghoul-side allowlist applied after MCP tools/list
  tools?: string[]; // mcp_tools_cache (names only, for the count)
  status?: string; // 最近一次连接/发现状态（如 connected / error / unknown）
  last_error?: string; // 最近一次失败原因
  tool_count?: number; // 最近一次发现的工具数
}

// MCP 按工具启停设置。未设置=启用。
export interface McpToolSetting {
  server_name: string;
  tool_name: string;
  enabled: boolean;
  updated_at?: string;
}

export interface McpTestResult {
  ok: boolean;
  status?: string;
  last_error?: string;
  tool_count?: number;
  tools?: Array<{ name: string; description?: string }>;
}

export interface McpInventoryTool {
  name: string;
  source?: string;
  description?: string;
  server?: string;
  deferred?: boolean;
  enabled?: boolean;
}

export interface McpInventoryServer {
  name: string;
  status?: string;
  tool_count?: number;
  last_error?: string;
}

export interface McpInventory {
  tools: McpInventoryTool[];
  servers?: McpInventoryServer[];
}

// ---- Tool Catalog ----
export interface CatalogItem {
  name: string;
  version: string;
  description: string;
  license?: string;
  architecture: string;
  source: string;
  installable: boolean;
  installed: boolean;
  installedVersion?: string;
  executable: string; // 可执行入口的绝对路径；空=无可用入口（如数据型 JAR 或未安装）
  toolDefinitionExists?: boolean; // 可选：后端可能不返回
  state: string;
  detail?: string;
  sha256?: string;
}

export interface ToolCatalogResponse {
  items: CatalogItem[];
  sourceBuildEnabled: boolean;
  agentInstallEnabled: boolean;
}

// ---- Agent 工具注册表 / 动态 PATH / YAML 工具 ----
export type AgentToolScope = "session" | "project" | "global";

export interface AgentTool {
  id: number;
  scope: AgentToolScope | string;
  owner_user_id?: string;
  conversation_id?: string;
  project_id?: string; // 任务作用域关联的任务 ID（字符串）
  name: string;
  command: string;
  args: string[];
  env?: Record<string, string>; // 后端脱敏：值以 *** 回显
  env_keys?: string[]; // 环境变量名列表（值不回传）
  version?: string;
  source?: string;
  health_check?: string[];
  enabled?: boolean;
  status?: string;
  last_error?: string;
  shared_asset_id?: number | string;
  shared_version?: number | string;
  created_at?: string;
  updated_at?: string;
}

export interface AgentToolPath {
  id: number;
  scope: AgentToolScope | string;
  owner_user_id?: string;
  conversation_id?: string;
  project_id?: string;
  path: string;
  created_at?: string;
  updated_at?: string;
}

export interface ToolRegistryResponse {
  tools: AgentTool[];
  paths: AgentToolPath[];
  // 被环境变量覆盖的相关设置项（键=设置名）。
  env_overrides?: Record<string, boolean>;
}

export interface YamlToolCheck {
  name: string;
  ok: boolean;
  detail?: string;
}

export interface YamlTool {
  name: string;
  description: string;
  enabled: boolean;
  checks?: YamlToolCheck[];
  error?: string;
}

export interface YamlToolsResponse {
  items: YamlTool[];
  mode?: string;
  dir?: string;
}

export interface MCPTool {
  name: string;
  description: string;
}

// ---- Skills ----
// Fields align with the agentskills.io open specification.
// description covers both "what the skill does" and "when to use it".
export interface SkillItem {
  name: string; // unique key = directory name
  description?: string; // required per spec; covers what + when to use
  license?: string; // optional: SPDX identifier or free text
  compatibility?: string; // optional: environment requirements
  mcps?: string[]; // MCP server names this skill unlocks on load
  files: string[]; // files in the skill directory
  // 调用统计（skill_usage 账本）。从未被调用过的 skill：calls=0、last_used 缺省。
  calls: number;
  tasks: number; // 加载过它的任务数（chat 会话不计入）
  usage_agents: string[]; // 加载过它的 agent key
  last_used?: string;
}

// SkillCall 是一次 Skill() 调用（单个 skill 的最近调用列表）。
export interface SkillCall {
  ts: string;
  agent_key: string;
  task_id: number; // 0 = 非任务场景（对话会话）
  session_id: string;
  args_len: number;
}

// MissingSkill 是被点名但不存在的 skill —— "想用但没有"的缺口。
export interface MissingSkill {
  skill: string;
  calls: number;
  agents: string[];
  last_used?: string;
}

// ---- Tools (内置工具目录) ----
// key + handler live in Go; only these fields are page-editable. system tools lock
// the key and the parameter *structure* (name/type/required) — the per-param
// description/default and the agent binding are what move.
export interface Tool {
  key: string;
  system: boolean;
  description: string;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  schema: Record<string, any>; // full JSON-Schema (object with properties)
  agents: string[]; // bound agent keys
  enabled: boolean;
  kind?: "builtin" | "shell" | "command" | "script" | "http"; // 自定义工具类型
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  exec?: Record<string, any>; // 自定义工具执行规格(kind!=builtin)
  deferred?: boolean; // schema 延迟(SearchExtraTools/ExecuteExtraTool)
  calls?: number; // persistent runtime invocation count (older APIs may omit it)
}

// ---- Stats ----
export interface Stats {
  assets: number;
  engine_mode: EngineMode;
  llm_configured: boolean;
  roe_enabled: boolean;
  findings_confirmed: number;
  active_task?: Partial<Task>;
}

// ---- Intercept Rules ----
// B10（0.1.8）：规则级 judge 动作与 signal 匹配类型。
export type InterceptAction = "allow" | "deny" | "ask" | "judge";
export type InterceptMatchTarget = "tool_name" | "tool_input";
export type InterceptMatchType = "string" | "regex" | "signal";

export interface InterceptRule {
  id: number;
  name: string;
  enabled: boolean;
  priority: number;
  match_target: InterceptMatchTarget;
  match_type: InterceptMatchType;
  pattern: string;
  action: InterceptAction;
  message: string;
  timeout_enabled: boolean;
  timeout_seconds: number;
  timeout_action: "deny" | "allow";
  // B10/B11：judge 降级动作、内置身份、工具范围、标签与适用 agent。
  fallback_action?: "allow" | "ask" | "deny";
  seed_key?: string;
  tool_names?: string[];
  tags?: string[];
  agents?: string[];
  created_at: string;
  updated_at: string;
}

// ---- Asset Intercept Rules（资产拦截：全局黑名单） ----
export type AssetInterceptKind =
  | "exact_domain"
  | "exact_ip"
  | "exact_url"
  | "fuzzy_domain"
  | "fuzzy_ip"
  | "fuzzy_url"
  | "cidr";

// action 仅用于任务级规则：block=拦截(禁止测试) allow=允许(白名单)。
export type AssetInterceptAction = "block" | "allow";

// 任务级资产拦截/允许规则的录入项（创建任务、任务详情编辑使用）。
export interface AssetInterceptRuleInput {
  action: AssetInterceptAction;
  kind: AssetInterceptKind;
  pattern: string;
  note: string;
  enabled: boolean;
}

export interface AssetInterceptRule {
  id: number;
  enabled: boolean;
  action?: AssetInterceptAction; // 全局规则不带此字段（恒为拦截）；任务级规则区分 block/allow
  kind: AssetInterceptKind;
  pattern: string;
  note: string;
  builtin: boolean;
  created_at: string;
  updated_at: string;
}

export interface InterceptPending {
  decision_source?: "rule" | "model" | "unknown" | "";
  id: number;
  rule_id?: number;
  conversation_id?: number;
  task_id?: string;
  agent_name: string;
  tool_name: string;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  tool_input: Record<string, any>;
  status: "pending" | "allowed" | "denied" | "timeout";
  reason: string; // 规则 message 或模型判定理由(模型判定带 [模型] 前缀)
  decided_at?: string;
  created_at: string;
}

// JudgeConfig: 模型兜底审批(仅当没有任何拦截规则命中时由模型判断)的全局配置。
export interface JudgeConfig {
  enabled: boolean;
  profile_id: number; // 0 = 跟随激活/默认配置
  prompt: string; // 判定提示词;GET 未设置时后端回填内置模板全文
  timeout_seconds: number; // 模型调用超时
  fail_action: "allow" | "ask" | "deny"; // 模型出错/超时/不可解析时的回退
  ask_timeout_seconds: number; // 模型判 ask 转人工后的审批等待超时
  ask_timeout_action: "allow" | "deny"; // 审批超时后的默认动作
}

// JudgeUsage: 模型兜底审批(judge 通道)的累计 token 用量 + 近 N 天每日序列。
export interface JudgeDayUsage {
  date: string; // YYYY-MM-DD (UTC)
  calls: number;
  input_tokens: number;
  output_tokens: number;
}
export interface JudgeUsage {
  calls: number;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  daily: JudgeDayUsage[];
}

export interface InterceptApprovalFilter {
  status?: InterceptPending["status"];
  decision_source?: "rule" | "model" | "unknown";
}

// InterceptApprovalRow enriches InterceptPending with conversation/task and rule context.
export interface InterceptApprovalRow extends InterceptPending {
  conv_title: string; // "" if no linked conversation
  conv_agent_key: string; // "" if no linked conversation
  rule_name: string; // "" if rule was deleted
}

// ── 资产同步 (ScopeSentry 数据源) ──────────────────────────────────────────────
export interface SSProject {
  id: string; // MongoDB ObjectID — used as filter.project
  name: string;
  logo?: string;
  AssetCount?: number;
  tag?: string;
}

export interface SSTask {
  id: string;
  name: string; // used as filter.task
  status?: number;
  progress?: number;
  creatTime?: string;
  endTime?: string;
}

// ConvTokenSummary — one conversation's token total (+ profile/date) for merging
// chat usage into the dashboard token stats. GET /api/tokens/conversations.
export interface ConvTokenSummary {
  llm_profile_id: number | null;
  created_at: string;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

// ---- Command recording (Bash execution history) ----
export interface CommandRecord {
  id: number;
  exploration_id: number;
  worker: string;
  tool: string;
  command: string; // raw tool input (JSON)
  output: string;
  is_error: boolean;
  created_at: string;
}

// 单个工具的调用统计（/commands/stats）；errors 为其中失败的次数。
export interface ToolStat {
  tool: string;
  total: number;
  errors: number;
}

// ---- LLM recording ----
export interface LLMRecordItem {
  id: number;
  ts: string;
  model: string;
  profile_name: string;
  session_id: string;
  task_id: string;
  worker: string;
  latency_ms: number;
  input_tokens: number;
  output_tokens: number;
  cache_read: number;
  cache_write: number;
  status: string;
  error?: string;
}

export interface LLMRecordDetail extends LLMRecordItem {
  request_body: string;
  response_body: string;
  // provider 实际收发的 HTTP 原文：请求为 buildBody() 发出的完整 body（含工具
  // schema），响应为原始 SSE 帧。上面的 request_body/response_body 是归一化视图，
  // 丢弃了工具 schema 与 tool_use 块。旧记录为空。
  raw_request?: string;
  raw_response?: string;
}

// One distinct task with its LLM-record count (task picker on the records page).
export interface LLMTask {
  task_id: string;
  count: number;
}

// The exact JSON sent to the review model, retained for all model verdicts.
export interface InterceptReviewInput {
  version: number;
  background?: {
    // worker_summary is retained only for immutable v2/v3 snapshots.
    source: "user_message" | "worker_summary";
    text: string;
    truncated?: boolean;
  };
  // Version 1 snapshots are immutable and remain readable in historical audits.
  task?: {
    task_id: number;
    description: string;
    goal: string;
    constraints: { id: number; kind: string; text: string; origin: string; created_at: number }[];
    truncated?: boolean;
  };
  working_directory?: string;
  worker_intent?: string;
  turn_input?: string;
  background_truncated?: boolean;
  // Legacy v1/v2 snapshots only; v3 never sends execution history.
  history?: {
    tool_use_id: string;
    tool: string;
    arguments_preview: string;
    result: string;
    status: "succeeded" | "failed";
    truncated?: boolean;
  }[];
  history_truncated?: boolean;
  correlation?: "exact" | "ambiguous" | "unavailable";
  tool_name: string;
  arguments: Record<string, unknown>;
}

// Immutable review snapshot plus separately recorded execution outcome.
export interface InterceptAudit {
  model_input?: InterceptReviewInput;
  model_input_digest?: string;
  run_id?: string;
  tool_use_id?: string;
  correlation: "exact" | "ambiguous" | "unavailable";
  input_digest: string;
  user_message: string;
  user_truncated?: boolean;
  context:
    | { kind: string; tool?: string; tool_use_id?: string; text: string; is_error?: boolean; truncated?: boolean }[]
    | null;
  context_truncated?: boolean;
  captured_at: string;
  model_fallback?: boolean;
  initial_action: "allow" | "ask" | "deny";
  initial_reason: string;
  effective_action?: "allow" | "deny";
  decision_reason?: string;
  rule_name?: string;
  config_digest?: string;
  profile_id?: number;
  execution_status: "not_started" | "not_executed" | "awaiting_result" | "succeeded" | "failed" | "unknown";
  output?: string;
  output_truncated?: boolean;
  execution_ended_at?: string;
}
export interface InterceptDetail extends InterceptApprovalRow {
  audit: InterceptAudit | null;
}

export type TrafficEvidenceRole = "baseline" | "proof" | "verification" | "supporting";
export interface TrafficEvidenceRef {
  traffic_id: string;
  role?: TrafficEvidenceRole;
  note?: string;
}
export interface TrafficEvidenceSnapshot {
  id: string;
  source_traffic_id: string;
  captured_at: number;
  url: string;
  method: string;
  status: number;
  content_type: string;
  req_head?: string;
  resp_head?: string;
  req_hash: string;
  resp_hash: string;
  req_len: number;
  resp_len: number;
}
export interface FindingTrafficBinding {
  id: string;
  finding_id: string;
  snapshot_id: string;
  role: TrafficEvidenceRole;
  note: string;
  position: number;
  created_at: string;
  snapshot: TrafficEvidenceSnapshot;
}
export interface FindingTraffic {
  finding_id: string;
  version: number;
  report_version: number;
  bindings: FindingTrafficBinding[];
}
export interface EvidenceBodyPreview {
  content: string;
  offset: number;
  total: number;
  next_offset: number;
  truncated: boolean;
  binary: boolean;
}
export interface FindingTrafficDetail {
  binding: FindingTrafficBinding;
  request: EvidenceBodyPreview;
  response: EvidenceBodyPreview;
}

/** GET /api/update/check —— 当前版本与 GitHub 最新正式版的比较结果。 */
export interface UpdateCheck {
  /** 当前运行的版本；开发构建为 "dev" 或 git describe 的带后缀形式。 */
  current: string;
  /** 运行形态。docker 下换装只作用于容器可写层，重建容器会退回镜像版本。 */
  mode: "docker" | "binary";
  os: string;
  arch: string;
  repo: string;
  /** 是否存在可回滚的上一版本（ghoul.old）。 */
  has_backup: boolean;
  /** 本次启动时自更新自举的结论（换装失败 / 已回滚等），无事发生时为空。 */
  boot_notice?: string;
  rolled_back?: boolean;
  /** 查询 GitHub 失败时给出原因，此时下面的字段都不会有。 */
  error?: string;
  latest?: string;
  notes?: string;
  html_url?: string;
  published_at?: string;
  /** 当前平台对应的发布包名，以及该 Release 是否真的带了它。 */
  asset?: string;
  asset_available?: boolean;
  size?: number;
  has_update?: boolean;
  /** 双方版本号是否可比较；开发构建为 false，此时禁用一键更新。 */
  comparable?: boolean;
  /** comparable 为 false 时的说明。 */
  reason?: string;
}

/** /api/update/stream 推送的一条更新进度。 */
export interface UpdateProgress {
  phase: "idle" | "downloading" | "verifying" | "extracting" | "staged" | "failed";
  /** 仅下载阶段有意义（0-100）；其余阶段为 -1。 */
  percent: number;
  message: string;
  version?: string;
  error?: string;
}

// Original execution selected from an approval, never submitted to the reviewer.
export interface InterceptExecution {
  conversation_id: number | null;
  task_id: string | null;
  session: string;
  seq: number;
  items: Activity[];
}

export interface VulnIntelConfig {
  enabled: boolean;
  nvd_api_key: string;
  nvd_key_set: boolean;
  github_token: string;
  github_token_set: boolean;
  proxy: string;
  poc_enabled: boolean;
  backfill_days: number;
  max_runtime_minutes: number;
}

export interface VulnIntelConfigPatch {
  enabled?: boolean;
  nvd_api_key?: string;
  github_token?: string;
  proxy?: string;
  poc_enabled?: boolean;
  backfill_days?: number;
  max_runtime_minutes?: number;
}

export interface VulnIntelSource {
  source: string;
  last_sync_at?: string;
  cursor: string;
  total_synced: number;
  last_error: string;
  enabled: boolean;
}

export interface VulnIntelHit {
  cve_id: string;
  severity: string;
  cvss_score?: number;
  kev: boolean;
  published?: string;
  title: string;
  matched?: string[];
  version_seen_in_criteria?: boolean;
  version_in_range?: boolean;
  source?: string;
  cwes?: string[];
}

export interface VulnIntelStatus {
  enabled: boolean;
  sources: VulnIntelSource[];
  counts: { cves: number; kev: number; pocs: number; ghsa?: number };
  config?: VulnIntelConfig;
  sync_running?: boolean;
  sync_started_at?: string;
  sync_phase?: string;
  nuclei?: {
    dir: string;
    exists: boolean;
    templates: number;
    hint: string;
  };
}

export interface C2Instance {
  id: string;
  name: string;
  base_url: string;
  version?: string;
  commit?: string;
  enabled: boolean;
  status: string;
  last_health_at?: string;
  last_sync_at?: string;
  health: Record<string, unknown>;
  channels: Record<string, unknown>;
}

export interface C2Binding {
  id: string;
  c2_session_id: string;
  task_id: string;
  asset_id?: string;
  company_id?: string;
  binding_reason: string;
  bound_by: string;
  bound_at: string;
  active: boolean;
}

export interface C2Session {
  id: string;
  instance_id: string;
  session_id: string;
  hostname: string;
  username: string;
  os: string;
  arch: string;
  remote_addr: string;
  listener_id: string;
  status: string;
  capabilities: string[];
  last_seen_at?: string;
  binding?: C2Binding;
}

export interface C2Task {
  id: string;
  task_id: number;
  session_id: string;
  task_type: string;
  command: string;
  status: string;
  exit_code: number;
  output_summary: string;
  completed_at?: string;
}

export interface C2Listener {
  id: string;
  listener_id: string;
  name: string;
  type: string;
  protocol: string;
  bind_addr: string;
  bind_port: number;
  public_addr: string;
  status: string;
  connections: number;
}

export interface C2Event {
  id: string;
  type: string;
  event_key: string;
  time?: string;
  payload: Record<string, unknown>;
}

export interface C2Status {
  enabled: boolean;
  status: string;
  instance?: C2Instance;
  console_url?: string;
  mcp?: {
    configured: boolean;
    enabled?: boolean;
    url?: string;
    tool_count?: number;
    allowlist_count?: number;
    expected_readonly?: number;
    missing_tools?: string[];
    console_url?: string;
    version_hint?: string;
  };
  cursor?: {
    last_event_id: string;
    last_event_at?: string;
    last_resync_at?: string;
    status: string;
  };
  last_error?: string;
  last_sync_at?: string;
  counts?: {
    sessions: number;
    listeners: number;
    tasks: number;
    operations?: number;
    pending_approvals?: number;
  };
  policy?: {
    allow_confirm: boolean;
    allow_danger: boolean;
    allow_tunnel: boolean;
    approval_ttl_seconds: number;
    danger_approvals: number;
  };
}

export type C2Level = "read" | "confirm" | "danger";
export type C2OperationStatus =
  | "pending_approval"
  | "approved"
  | "dispatching"
  | "dispatched"
  | "running"
  | "completed"
  | "failed"
  | "denied"
  | "expired"
  | "cancelled";

export interface C2Operation {
  id: string;
  instance_id: string;
  task_id: string;
  c2_session_id?: string;
  binding_id?: string;
  tool: string;
  action: string;
  level: C2Level;
  actor: string;
  source: string;
  params: Record<string, unknown>;
  params_hash: string;
  idempotency_key: string;
  status: C2OperationStatus;
  approval_required: boolean;
  approval_stages: number;
  scope_snapshot: Array<Record<string, string>>;
  external_task_id?: number;
  output_summary?: string;
  output_sha256?: string;
  error?: string;
  requested_at: string;
  approved_at?: string;
  dispatched_at?: string;
  completed_at?: string;
  expires_at?: string;
  approval?: C2OperationApproval;
}

export interface C2OperationApproval {
  id: string;
  operation_id: string;
  stage: number;
  params_hash: string;
  task_snapshot: Record<string, unknown>;
  session_snapshot: Record<string, unknown>;
  status: "pending" | "approved" | "rejected" | "consumed" | "expired";
  approved_by?: string;
  approved_at?: string;
  consumed_at?: string;
  reason?: string;
  expires_at: string;
  created_at: string;
}

export interface C2Evidence {
  id: string;
  operation_id: string;
  task_id: string;
  c2_session_id?: string;
  finding_id?: string;
  kind: string;
  title: string;
  mime: string;
  content?: string;
  storage_ref?: string;
  sha256: string;
  size: number;
  redacted: boolean;
  metadata: Record<string, unknown>;
  created_at: string;
}

export interface C2OperationDetail {
  operation: C2Operation;
  approvals: C2OperationApproval[];
  evidence: C2Evidence[];
  scope: Array<Record<string, string>>;
}

export interface C2Security {
  ok: boolean;
  checks: Array<{ name: string; ok: boolean; detail: string }>;
  warnings?: string[];
  notes?: string[];
  policy?: Record<string, unknown>;
}

// ---------------------------------------------------------------------------
// 内网作战（/intranet）：拓扑 / 会话（webshell) / 隧道 / 凭据。
// 形状与后端契约一一对应；Go 侧 nil slice 序列化为 null,api 层统一 arr() 兜底。
// ---------------------------------------------------------------------------

/** GET /api/intranet/topology 的主机节点。 */
export interface IntranetNode {
  id: string;
  ip: string;
  segment: string;
  has_session: boolean;
  alive_sessions: number;
  is_callback: boolean;
}

export interface IntranetEdge {
  id: string;
  kind: string;
  from: string;
  to: string;
  state: string;
}

export interface IntranetSegment {
  name: string;
  color_key: string;
}

export interface IntranetTopology {
  nodes: IntranetNode[];
  edges: IntranetEdge[];
  segments: IntranetSegment[];
}

/** GET /api/sessions 的会话（webshell）记录。status: alive / dead。 */
export interface ShellSession {
  id: string;
  kind: string;
  url: string;
  lang: string;
  platform: string;
  host_asset_id: string;
  status: string;
  last_beat: string;
  created_by_task?: number;
}

export interface SessionExecResult {
  stdout: string;
  stderr: string;
  ms: number;
  timed_out: boolean;
  error?: string;
}

export interface SessionFsEntry {
  name: string;
  is_dir: boolean;
  size: number;
}

export interface SessionReadResult {
  content?: string;
  content_base64?: string;
  truncated: boolean;
}

export interface TunnelInfo {
  id: string;
  task_id: number;
  kind: string;
  state: string;
  listen_host: string;
  listen_port: number;
  target_host?: string;
  target_port?: number;
  via_session_id: string;
  last_check: string;
  error?: string;
}

export interface Credential {
  id: string;
  cred_type: string;
  username: string;
  domain: string;
  secret_masked: string;
  source: string;
  verified: boolean;
  created_at: string;
  task_id?: number;
}

export interface AutoAllowState {
  enabled: boolean;
  expires_at: number;
  remaining_seconds: number;
}

export interface PendingScopeRow {
  id: number;
  task_id: number;
  kind: string;
  value: string;
  status: "pending" | "approved" | "dismissed";
  hits: number;
  first_seen: string;
  last_seen: string;
  decided_at?: string;
}

// Ported from sharenjun/ARTEX-main@cf084b8 web/src/lib/types.ts —— 请求重发（Repeater）请求/响应类型。
export interface RepeaterSendRequest {
  task_id: string;
  method: string;
  url: string;
  http_version?: string;
  headers: Record<string, string>;
  body: string;
  use_recording_proxy: boolean;
  insecure_skip_verify: boolean;
}

export interface RepeaterSendResponse {
  status: number;
  status_text: string;
  proto: string;
  headers: Record<string, string[]>;
  body: string;
  body_truncated: boolean;
  body_bytes: number;
  elapsed_ms: number;
  url: string;
  error?: string;
}

// Ported from sharenjun/ARTEX-main@cf084b8 web/src/lib/types.ts —— ScopeSentry 后台同步类型。
export type SSSyncStatus = "running" | "success" | "partial" | "failed" | "interrupted";

export interface SSSyncRequest {
  background?: boolean;
  retry_run_id?: number;
  dimension: "project" | "task";
  targets: string[];
  target_ids?: Record<string, string>;
  asset_types: string[];
  create_company?: boolean;
  page_size?: number;
}

export interface SSSyncStats {
  fetched: number;
  written: number;
  skipped: number;
  failed: number;
  derived_ip_written: number;
  derived_ip_failed: number;
  created?: number;
  updated?: number;
  unchanged?: number;
}

export interface SSSyncTarget {
  target: string;
  source_target_id?: string;
  asset_type: string;
  status: SSSyncStatus;
  stats: SSSyncStats;
  truncated: boolean;
  error?: string;
}

export interface SSSyncResult {
  run_id?: number;
  status?: SSSyncStatus;
  synced: Record<string, number>;
  companies: string[] | null;
  warnings: string[] | null;
  errors: string[] | null;
  stats?: SSSyncStats;
  counting?: string;
  targets?: SSSyncTarget[];
  started_at?: string;
  finished_at?: string;
  unique_assets?: {
    total: number;
    created: number;
    updated: number;
    unchanged: number;
    direct: number;
    derived: number;
  };
}

export interface SSSyncRun {
  id: number;
  status: SSSyncStatus;
  started_at: string;
  finished_at?: string;
  request: SSSyncRequest;
  result: SSSyncResult | null;
}

export interface SSSyncItem {
  raw?: Record<string, unknown> | null;
  raw_omitted?: boolean;
  id: number;
  target: string;
  source_target_id?: string;
  asset_type: string;
  source_asset_id?: string;
  status: string;
  reason?: string;
  asset_id?: number;
  derived_ip_written: number;
  derived_ip_failed: number;
  outcome?: "created" | "updated" | "unchanged";
  asset_changes?: { asset_id: number; type: string; outcome: "created" | "updated" | "unchanged"; direct: boolean }[];
}

// Ported from sharenjun/ARTEX-main@cf084b8 web/src/lib/types.ts（B5）
export interface PlannerHandoffReference {
  kind: "node" | "finding";
  id: number;
  version?: number;
  fingerprint?: string;
  available: boolean;
  reason?: string;
}

export interface PlannerHandoffContent {
  format_version: number;
  todos: {
    id: string;
    content: string;
    status: "pending" | "in_progress" | "completed";
    needs_review?: boolean;
    references?: PlannerHandoffReference[];
  }[];
  decision?: string;
  deferred_reason?: string;
  reconsider_when?: string;
  next_dependencies?: string;
  background_missing: boolean;
  background_generated_at?: string;
  basis: { contract_fingerprint: string; evidence_fingerprint?: string; references?: PlannerHandoffReference[] };
}

export interface PlannerHandoffSnapshot {
  version: number;
  generated_at: string;
  committed_at: string;
  checked_at: string;
  content: PlannerHandoffContent;
}

export interface PlannerHandoffView {
  options: { save: boolean; restore: boolean };
  status: {
    state: "unsubmitted" | "submitted" | "failed" | "unknown" | "disabled";
    last_error?: string;
    version: number;
    committed_at?: string;
    recovery_state: "none" | "restored" | "degraded" | "disabled";
    recovery_reason?: string;
  };
  snapshot: PlannerHandoffSnapshot | null;
  projection: PlannerHandoffContent | null;
  projection_error?: string;
  history: PlannerHandoffSnapshot[];
  limits: { bytes: number; todos: number; references: number; history: number };
}


// ---- P19（RuoJi6/ARTEX@c556195）：MCP 服务端 ----

/** MCP 访问令牌权限范围。工具只能被带对应 scope 的令牌调用。 */
export type McpServerScope = "read" | "task:create" | "task:control";

export interface McpServerSettings {
  enabled: boolean;
  path: string;
  basic_auth_enabled: boolean;
  allowed_ips: string[];
  trusted_proxies: string[];
  /** 服务端按 /mcp 的解析规则看到的调用方地址；把它填进白名单即可。 */
  client_ip?: string;
}

export interface McpServerToken {
  id: number;
  name: string;
  token_prefix: string;
  scopes: McpServerScope[];
  company_ids: number[];
  max_active_tasks: number;
  max_tasks_per_hour: number;
  expires_at: string | null;
  last_used_at: string | null;
  revoked_at: string | null;
  created_at: string;
}

export interface McpServerAuditEntry {
  id: number;
  token_id: number;
  token_name: string;
  tool: string;
  args: string;
  ok: boolean;
  result: string;
  remote_addr: string;
  duration_ms: number;
  created_at: string;
}

// ---- P21（RuoJi6/ARTEX@c556195）：一键备份/恢复 ----

/** 上一次启动时应用待恢复备份的结果（失败也会回报原因）。 */
export interface BackupRestoreResult {
  id?: string;
  applied: boolean;
  error?: string;
  at: string;
  source_version?: string;
  backup_created_at?: string;
}

// ---------- P26 容器沙箱（RuoJi6/ARTEX@c556195 web/src/lib/types.ts） ----------

export type SandboxScope = "task" | "session" | "local";

export interface SandboxContainerInfo {
  scope: SandboxScope;
  owner_id: string;
  owner_title?: string;
  task_running?: boolean;
  name: string;
  container_id?: string;
  short_id?: string;
  ip_address?: string;
  image: string;
  state: "running" | "exited" | "created" | "missing" | "local" | "error";
  status_text?: string;
  created_at?: string;
  started_at?: string;
  active_runs: number;
  cpu_percent?: number;
  mem_usage_bytes?: number;
  mem_limit_bytes?: number;
  pids_current?: number;
  work_dir_container: string;
  network?: string;
  runtime?: string;
  error?: string;
}

export interface SandboxGlobalStatus {
  mode: "local" | "docker";
  enabled: boolean;
  available: boolean;
  error?: string;
  docker_proxy_needs_upgrade?: boolean;
  image: string;
  network: string;
  runtime: string;
  memory_mb: number;
  cpus: number;
  pids_limit: number;
  shm_size_mb: number;
  auto_stop_on_complete: boolean;
  session_idle_minutes: number;
  containers: SandboxContainerInfo[];
}

// ═══ Ported from IcebergN2026/artex-ld@f89a374 web/src/lib/api/tasks.ts（B1 审核闸门）═══
// 待审意图（GET /api/tasks/{id}/review/proposed）
export interface ReviewIntent {
  id: number;
  summary?: string;
  priority: number;
  origin?: string;
  pending_executor?: string;
  review_note?: string;
  replaces?: unknown;
  created_at?: number;
  content_version: number;
}

// 审核会话消息（GET /api/tasks/{id}/review/messages）
export interface ReviewMessage {
  id: number;
  worker: string;
  kind: string;
  summary?: string;
  detail?: string;
  is_error?: boolean;
  created_at?: number;
}

// ═══ Ported from IcebergN2026/artex-ld@f89a374 web/src/lib/types.ts（B5 内网拓扑）═══
export type TopologyEdgeKind = "solid" | "reachable";
export type TopologyEntryStatus = "" | "suspected" | "confirmed";

// 节点坐标是相对坐标：group_id 非空时相对于分组框左上角，为空时是画布绝对坐标。
export interface TopologyGraphNode {
  ip: string;
  hostname: string;
  display_label: string;
  group_id: number | null;
  x: number;
  y: number;
  entry_status: TopologyEntryStatus;
  color: string;
  description: string;
  updated_by?: string;
  updated_at?: string;
}
export interface TopologyGraphEdge {
  id: number;
  src_ip: string;
  dst_ip: string;
  label: string;
  kind: TopologyEdgeKind;
  evidence_ref: string;
  color: string;
  updated_by?: string;
  updated_at?: string;
}
export interface TopologyGraphGroup {
  id: number;
  name: string;
  x: number;
  y: number;
  width: number;
  height: number;
  color: string;
  updated_by?: string;
  updated_at?: string;
}
export interface TopologyNote {
  id: number;
  body: string;
  created_by: string;
  created_at: string;
}
export interface TopologyGraph {
  nodes: TopologyGraphNode[];
  edges: TopologyGraphEdge[];
  groups: TopologyGraphGroup[];
  notes: Record<string, TopologyNote[]>;
}
// 新增节点的首个联系：dst_ip 留空由后端改成新节点，src_ip 留空由后端自动连入口。
export interface TopologyEdgeInput {
  src_ip?: string;
  dst_ip?: string;
  label?: string;
  kind?: TopologyEdgeKind;
  evidence_ref?: string;
  color?: string;
}
export interface TopologyNodeInput {
  ip: string;
  hostname?: string;
  display_label?: string;
  group_id?: number | null;
  x?: number;
  y?: number;
  entry_status?: TopologyEntryStatus;
}
export interface TopologyNodePatch {
  hostname?: string;
  display_label?: string;
  x?: number;
  y?: number;
  group_id?: number | null;
  entry_status?: TopologyEntryStatus;
  color?: string;
  description?: string;
}
export interface TopologyEdgePatch {
  src_ip?: string;
  dst_ip?: string;
  label?: string;
  kind?: TopologyEdgeKind;
  color?: string;
}
export interface TopologyGroupInput {
  name: string;
  x: number;
  y: number;
  width: number;
  height: number;
  color?: string;
}

// ═══ Ported from IcebergN2026/artex-ld@f89a374 web/src/lib/types.ts（B7 资产与凭据）═══
export interface AssetHostService {
  asset_id: number;
  type: "app" | "service" | "endpoint";
  label: string;
  url?: string;
  method?: string;
  // 指纹展示(资产页「服务明细」表):端口归并与技术/标题/状态码。
  port?: number;
  technologies?: string[];
  page_title?: string;
  status_code?: number;
}

export interface AssetHostRow {
  key: string;
  company_id?: number;
  company_name?: string;
  root_domain?: string;
  subdomains: string[];
  ip: string;
  services: AssetHostService[];
  asset_ids: number[];
  finding_count: number;
  critical: number;
  high: number;
  medium: number;
  low: number;
  // intranet：IP 落在 RFC1918 私网段（后端拓扑同一口径）。
  intranet?: boolean;
  // ports：宿主 IP 资产 open_ports 的去重合并;product/version 为服务指纹(可选)。
  ports?: { port: number; service?: string; product?: string; version?: string }[];
  // 凭据关系计数：credential_count = discovered + verified，verified_count 为其子集。
  credential_count?: number;
  verified_count?: number;
}

export interface AssetAuthItem {
  id?: number;
  type?: string;
  username?: string;
  domain?: string;
  relation?: "discovered" | "verified" | string;
  target?: string;
  description?: string;
  secret?: string;
  created_at?: string;
  last_seen?: string;
}

export interface TamperHook {
  id: number;
  name: string;
  phase: "request" | "response";
  enabled: boolean;
  priority?: number;
  actions?: unknown[];
  matchers?: Record<string, unknown>;
  source?: string;
  source_sha256?: string;
  note?: string;
  version?: number;
  created_at: string;
  updated_at: string;
}

export interface TamperHookInput {
  name: string;
  phase: "request" | "response";
  enabled?: boolean;
  actions?: unknown[];
  matchers?: Record<string, unknown>;
  priority?: number;
  source?: string;
  note?: string;
}

// G0.6 资源回收与复核台账。
export interface ResourceReviewItem {
  ref: string;
  type: "resource" | "action" | string;
  id: string;
  kind?: string;
  owner: string;
  responsible: string;
  last_status: string;
  state?: string;
  reason?: string;
  last_error?: string;
  updated_at: string;
}

export interface ResourceReviewStats {
  display_enabled: boolean;
  total?: number;
  by_state?: Record<string, number>;
  by_kind?: Record<string, number>;
  release_successes?: number;
  suppressed_releases?: number;
  blocked_actions?: number;
  revoked_scopes?: number;
  revoked_permissions?: number;
}

export interface ResourceReviewReport {
  generated_at: string;
  stats: ResourceReviewStats;
  unreleased?: ResourceReviewItem[] | null;
}

export interface ResourceReleaseOutcome {
  resource_id: string;
  state: string;
  released_now: boolean;
  already_released: boolean;
  in_progress: boolean;
  skipped: boolean;
  skip_reason?: string;
  error?: string;
}

export interface ResourceRetryResult {
  outcome: ResourceReleaseOutcome;
  item: ResourceReviewItem;
}

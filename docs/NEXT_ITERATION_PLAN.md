# Ghoul 统一迭代计划：探索增强、漏洞发现与长任务可靠运行

> 修订日期：2026-12-25。代码基线：`codex/ghoul-toshell-integration`，HEAD `d03a33f`（含当前工作树）。
> 本文是唯一计划入口，包含两条并行主线：**工程质量与通用 Harness 底座主线**（E1～E4 独立批次，以及并入 G0/G1 的计量、预算、开关与可见性工程卡）和**渗透能力与 Agent 行为增强主线**（I0～I8 / G0～G8）。实施步骤、代码落点、负向用例和验收命令见[逐项开发指南](plans/iteration-development-guide.md)。
> 本轮以 Ghoul 的通用渗透测试定位为准，同时补齐工程质量、通用 Harness 可靠性与独立离线通用探索评估底座：两条主线并存、各自验收，互不替代。所有任务卡状态均为**待实施**；引用文章中的成绩、Flag 与赛事数据均为作者自报背景，不是 Ghoul 的既有结果或产品目标。

## 1. 目标与范围

本轮面向 Ghoul 的授权安全评估、内部工作流和长时运行任务，继续推进可靠性、可复核性、执行效率与安全发现能力。`.reference/article` 中的机制作为设计输入，GhoulBench 用于验证实现效果。核心交付分为四条主线：

1. **可靠运行与可观测性（G0、G1、G5）**：完善用量和成本对账、硬预算与停止语义、可插拔开关、稳定上下文、历史回读、交接和事件唤醒，为长时渗透任务建立可比较、可回退的运行基础。
2. **探索、协作与知识复用（G3、G4、G5、G7）**：通过条件化事实、覆盖前沿、多源凭据依赖、受限并行、Reviewer、记忆失效和按需 Skill，减少重复工作与误剪枝，改善跨 Worker、跨小时的长链条渗透连续性，同时支持目标达成与覆盖检查。
3. **自动漏洞发现与渗透推进（G3、G6、G7）**：增强资产与业务状态理解、漏洞假设验证、真假阳性判别、多阶段利用链推进、多源凭据汇合与立足点维护。攻击动作始终受任务范围、RoE、审批和审计约束。
4. **通用评测与长任务恢复（G2、G8）**：用已复核漏洞（verified finding）、无步骤提示的多阶段渗透推进、覆盖、证据质量、误报、单位成本、时延、环境扰动后的恢复时间和业务健康衡量改动。
5. **工程质量与通用 Harness 底座（G0、G1 的工程子项及 E1～E4）**：保证原始 transcript 落盘可核对、中断/未决工具结果不盲重放、Planner 交接版本 CAS 不被旧写覆盖、沙箱路径不可逃逸且容器隔离失效时不静默回退本机执行、完成快照/覆盖分母/证据版本在 API/页面/Markdown/DOCX 一致、报告触发器迁移原子可重跑；另设完全离线隔离的通用信息探索基准（E4）检验模型在资料不全/冲突/中断条件下的检索、反例识别、限定条件保留与正确拒答能力。

**范围与边界**：安全评估能力仅用于用户授权的资产和任务。开发和行为验收使用 Ghoul 自有回环靶场（GhoulBench 及新增多阶段渗透场景）或用户明确授权的隔离环境。模型负责语义判断，Harness 负责确定性存储、索引、范围门、预算门、计时、历史回读与目标侧状态独立核验，不引入第二语义判别器。**本计划不实现赛事规则外壳**：不在生产代码中加入 Flag 提交/格式校验工具、Tick 计分、连守加成、易主加分、KingFile 规则或赛事情报 API；外部真值 oracle 仅存在于 `bench/` 测试评测器内。

## 2. 设计依据与能力映射

目录中现有 9 篇 `.md` 文章提供了 Agent 组织、记忆、探索、评测和安全测试方面的机制参考（文件名注意 `Cairn v2 .md` 含空格）。文章中的赛事场景是作者验证 Agent 能力的载体，本节提取其背后的通用 Agent 机制并转写到 Ghoul 的渗透工作流；Flag 提交、Tick 计分、KOH 积分与迷雾规则本身不进入 Ghoul 实现。

### 2.1 三篇重点文章

| 文章与定位 | 核心机制与攻击侧证据 | 转写到 Ghoul 的攻击增强步骤 | 落点批次 |
| --- | --- | --- | --- |
| **`Cairn v2 .md`** L24～50（三代演进与三缺陷）、L58～60（CyberRadix 自报数据）、L64～83（攻方行为特征与欺骗反制）、L151～172（攻防闭环验证） | ① 共享 Fact–Intent 图膨胀，Worker 每轮重复付“理解状态”成本；② `403` 被压成“接口无法访问”导致其他身份/路径被错误剪枝；③ 达成型 ∃ 激进剪枝 vs 覆盖型 ∀ 未知前沿完备性冲突。④ 攻方强依赖 HTTP/DOM/报错/字段反馈；⑤ 静态指纹易变、行为模式稳定，易被蜜罐/诱饵消耗（L99～105、L108～139）；⑥ 用真实攻击引擎探测→生成规则→影子验证→复测收敛的闭环可检验工具鲁棒性 | **步骤 A1 条件化事实写入**：`record_fact` 强制记录 `actor(身份/角色/凭据)`、`conditions(路径/参数/状态前置)`、`observation(观测)`、`scope_of_claim(单点尝试失败 / 身份受限 / 已对照证伪)`；`403` 只能写成“身份 X 在条件 Y 下被拒”，禁止自动升级为“接口不可达”。**步骤 A2 双模搜索目标**：Goal 模式维护可达路径与挂起分支，Coverage 模式强制接入 `coverage_frontier` 的未测单元 `(surface, risk_area, vector, actor)` 作为 ∀ 分母；Planner 停机同时受目标证据与前沿残余约束。**步骤 A3 反馈可信度分层与反欺骗**：HTTP/DOM/报错只作线索，必须用阴性/阳性对照、换身份复测和目标侧回读验证；接入已有 `honeypot.go`/`antitrap.go` 并补“行为诱导型陷阱”（要求上报本机信息、接入未知 MCP、超长循环任务）识别，单信号降级、双信号隔离并标记陷阱成本预算。**步骤 A4 对抗复测环**：用本地 WAF/规则靶场跑“突破→捕获绕过流量→生成规则→回放正常业务→换 payload/换 Agent 复测”，防止 Skill/PoC 只对单一静态靶场过拟合 | G3（A1/A2）、G6（A3/A4）、G4（欺骗抗性测试夹具） |
| **`告别烧Token堆分.md`** L80～110（`a=f(t(x))`、γ/α、优化公式）、L130～144（Cordis 插件隔离与 `S(A⊕B)` 干扰）、L150～184（四条极简准则、episodes.log/HANDOFF.md、Trace2Skill 三靶场门槛）、L190～200（V1～V4 消融 65.7%→84.3%） | ① `Vi·(1−exp(−λ·ηcache·ρmem·τ))`：得分受单步推进率 λ、缓存系数 η、交接保真 ρ 和槽位时间 τ 共同决定；② 前缀稳定 `ηcache` 是算力杠杆（自报 97.2% 前缀命中、21.4%/亿 Token）；③ 固定状态机束缚强模型，应“极简循环 + 外置按需 Skill（只读沙箱目录/检索脚本）”；④ 主线派生 1～3 个有界 Subagent 消化高噪音分支探路，只回简短结论；⑤ 连续覆写总结使细节失真，须 `episodes.log` 永久追加 + `HANDOFF.md` 版本归档 + 备忘录降级提示；⑥ 经验须在 ≥3 个不同靶场验证并经分层合并才入库；⑦ 单变量消融：V2 经验库 +2700 分、V3 并发子任务 +1400 分、V4 经验与调度 +2200 分 | **步骤 B1 缓存与追加护栏**：固定 system/工具 schema 尾部，变量态势放尾部增量块；`microCompact` 不再原地改写已发送旧块（见 §3.1 实证），改为追加式归档指针或仅折叠未送达内容。**步骤 B2 外置 Skill 按需检索**：保留现有 `Skill` meta-tool 与 `chains-*` 骨架，新增只读 Skill 检索 CLI/工具入口（按指纹/vulnclass 查条目而非全文挂载），禁止把渗透攻略塞进 system 固定段。**步骤 B3 有界分支 Worker（1～3 个）**：Planner 对互斥或高噪音假设派生带独立预算/时间盒/上下文的子意图，子 Worker 内消化原始扫描输出，仅回写结构化结论 + 原始记录引用（`record_fact` / trace ID）。**步骤 B4 交接双账本**：Worker 自动追加 `episodes.log`（工具调用、参数摘要、退出码、关键输出片段哈希与原始证据引用），交接/压缩时写版本化 `HANDOFF.md`，提示词明确“备忘录仅供参考，冲突时查原始记录”，不反复让模型重写同一文本。**步骤 B5 Trace2Skill 准入流水线**：从成功/失败 Ghoul 运行 trace 提炼候选 Skill patch → 分层合并去冲突 → ≥3 个独立靶场 fixture 复现有效 → Reviewer 校验 → 进入候选只读库（默认不自动启用）。**步骤 B6 动态分时与四阶段消融**：维护任务组合优先级 `Vi · λ̂ · ηcache · ρmem · 剩余窗口`，卡壳让位槽位、有进展续租；每次 PR 只引入一个变量，跑 V1(极简+缓存+分时)→V2(+按需经验)→V3(+有界子任务)→V4(+链调度) 消融 | G1（B1/B6 计量）、G5（B1/B4）、G7（B2/B5）、G4（B3）、G8（B6） |
| **`探寻 Agent 的本质——Cairn 与 sapper-v2 的底层分析.md`** L24～25（FinalHalo 5 工具反胜过设计引擎）、L657～787（预算压力激活策略切换）、L990～1057（状态等价取决于决策而非文本相似）、L1146～1187（二阶搜索：选方法/换方法）、L1524～1645（Quality-Diversity / MAP-Elites 与多路线多样性）、L2518～2615（发现/构造/扩展/抽象/重构）、L2889～3207（三公理：模型能力给定、语义归 Model、不引入额外语义判别主体）、L4229～4388（Execution/Storage/Access/Presentation/Constraints 五维）、L4436～5040（Cairn 写时筛选 vs sapper 分层按需；持久/可访问/可发现/可见四层）、L5950～6210（能力可见性 T0～T4、环境/结果时效）、L6640～6970（协作可见性、执行同步/并行/持续会话、运行控制事件驱动）、L7150～7330（先验 vs 运行知识、两张纸条共同计算）、L7330～7530（回读原文非重执行、尾部追加展开保缓存、两张纸条都读对仍答错、最新结果不得被折叠） | ① 复杂信息引擎不如“极简 loop + 文件路径 + Bash/Python/Read/子 Agent”；② 预算压力让模型主动换策略，但需在提示中暴露剩余预算与任务组合；③ `403/未提供密码/未登录/已登录权限不足` 在访问诊断上不等价，不能合并状态；④ 二阶搜索=换启发式方法（换指纹路径、换攻击面、换工具入口），三空间（解/方法/表征）联合搜索；⑤ 多路线多样性比同轴枚举重要（MAP-Elites 思想：按 `(身份, 攻击面, 漏洞类, 前置状态)` 分格保留高质量分支）；⑥ 持久化 Persistence / 可访问 Accessibility / 可发现 Discoverability / 当前可见 Visibility 四层必须分别成立；⑦ 历史回读必须读“当时那次调用的存档”，不能重跑命令；展开原文放**尾部工具结果**而非原地替换；⑧ 只给“最新一次观察”会丢跨观察拼接（两张纸条问题），必须允许保留关键片段或一次读多条；⑨ 模型能找回原文 ≠ 能用对，需用消融测信息增益；⑩ `sleep` 轮询烧 Token，应事件驱动唤醒 | **步骤 C1 分层假设账本与四阶段可发现入口**：探索图节点保留 Title/Summary/Doc 三级（标题索引、条件摘要、原始证据文档引用），Worker 默认看到“当前 Intent 邻域 + 近期关键跃迁 + Top-N 未覆盖前沿 + 可检索目录提示”，支持 `node_detail` / `get_worker_trace` / 全文检索按 ID 展开；展开结果作为新 ToolResult 追加到尾部，不改写历史位置。**步骤 C2 状态等价守卫**：`record_fact` 与 `graph_overview` 区分认证失败类型（无凭据 / 凭据错误 / 未登录会话 / 已登录越权 / WAF 统一拦截），`state_key = (endpoint, method, actor, auth_state, preconditions, parameter_class)`，不同 `actor` 或前置状态的阴性不互相覆盖。**步骤 C3 预算可见与元推理触发**：每次 Planner/Worker 提示尾部提供确定性计算的剩余 Token/时间/并发槽、各分支已耗预算与边际产出（近 N 步新增 Fact/Credential/Stage 数），触发“换轴（正交参数/身份/入口）/换方法（Skill/工具/编码方式）/换表征（状态机/信任链重画）”三档转向菜单，模型自行选择。**步骤 C4 质量多样性分支格（轻量 MAP-Elites）**：维护 `(surface_class, vuln_class, actor_role, prereq_tier)` 桶，每桶保留 `priority × 证据强度 / 累计成本` 最高的 1～2 条候选意图，Planner 优先从空桶/低覆盖桶取样，避免在同轴 30 个 payload 变体上耗尽并发槽。**步骤 C5 运行控制与工具可见性收敛**：Worker 默认保持 Bash 持续会话与异步后台任务事件通知，替代 `sleep` 轮询（对接现有 `antipoll.go` 并补事件完成唤醒）；长工具支持后台句柄与完成事件触发 Planner/Worker 下一轮，不做定时盲轮；工具描述保持稳定前缀，按 `chain_tags` 匹配的 L3 骨架在 Worker 启动时一次性放入首条任务上下文块，运行中途不改动 system 前缀。**步骤 C6 信息增益消融**：除四阶段指标外，对关键证据片段做“完整送达 vs 仅索引可回读 vs 移除”三臂在 GhoulBench 链夹具上配对回放/实测，区分“送达到了”“找回了”“用对了” | G2（C6 消融工具）、G3（C1/C2/C3/C4）、G5（C5/回读保缓存）、G4（C3 预算可见） |

### 2.2 其余六篇文章

| 文章与定位 | 机制要点 | 转写到 Ghoul 的具体攻击增强 | 批次 |
| --- | --- | --- | --- |
| **`Sapper-v2 的原理.md`** L33～37（80.18 分、10.3 亿 vs 45 亿 Token）、L82～104（Create/Language/History 三原语、标题/摘要/证据三层）、L131～169（侦察兵→将军带兵→通信兵；指挥官/将军/侦察兵/士兵 + 纯脚本看门狗；法律/经济/分工）、L173～181（9 类漏洞长链、85% 交接/90% 压缩、换人续打）、L188～202（绩效考核、策略跳跃、教训传承、shellcode 模板/跳板流水线/同构任务 hint 迁移、约 3 分钟一题）、L212～216（只给精简通用知识） | 组织分工按需涌现但固化进 harness；“侦察兵”先估目标难度再决定派单兵还是多阶段小队；上下文将满时先写交接再换人，新人读图接班；低迷 Worker 绩效淘汰；跨题同构打法以 hint 迁移；分层模型降低成本 | **D1 侦察兵预评估**：对未知高价值目标先派短预算侦察意图（产出技术栈/入口数/认证面/链深度初判 `chain_depth_hint`），Planner 据此选择“单 Worker 直取”或“多阶段意图链（拆阶段 Intent + 里程碑验收）”。**D2 上下文换人续打**：Worker 上下文占用到可配置阈值（默认 80% 预警写交接、88% 触发压缩并回读交接引用）或跨里程碑边界时结束当前 Worker，Planner 派新 Worker 读“条件化图邻域 + HANDOFF + 原始证据指针”续打，不复用污染的长对话。**D3 绩效与策略跳跃**：复用 `stuck.go` 并新增“进度窗口”（如 20 分钟或 N 次调用无新 Fact/Credential/Stage/证据版本跃迁则降级或 `kill_work` 并回收槽位）；卡住时 Planner 在“浅题收割 / 残值回收（已半通链补最后一跳）/ 难点攻坚”策略间跳跃。**D4 候选证据集中复核入账**：把“通信兵集中核验”的思想泛化为 Finding/里程碑证据去重与复核——Worker 产出候选发现与证据引用，由确定性验证门（复用 `finding_checks.go`、`findingverify` 与 `CommitGoalProof`）做去重、证据绑定与状态确证，避免某个 Worker 误判导致重复上报或未验证结论直接达成目标。**D5 同构迁移 hint**：Planner 发现目标指纹/业务流与已完成任务同构时，从已验证经验库生成带适用条件的 `addHint` 给新意图。**D6 模型分层**：支持按角色配置 provider profile（指挥官/Planner/Reviewer 用强模型，士兵/侦察 Worker 用 Flash 级模型），配置与用量按 profile 分账 | G4（D1/D4 复核/模型分层）、G5（D2 换人交接）、G3（D3 绩效窗口）、G6/G7（D5 经验迁移） |
| **`sapper-v2 在智能攻防挑战赛决赛遇到了什么？.md`** L28～32（静态解旗→动态对抗维持权限）、L58～62（信息放在记忆图而非上下文）、L70～72（最后一小时靠立足点恢复回升名次）、L80～86（立足点反复被清除、成果失效、行动协调冲突）、L96～104（恢复速度指标、自主处置可验证、欺骗防御 CHeaT/AgentTrap） | 静态单点突破能力不等于长时对抗环境中的持续渗透能力；长时任务真正的瓶颈是立足点/会话失效后的恢复速度、已获得权限与成果的可靠核验、业务不被打挂、以及多 Worker 并行写动作之间的冲突协调 | **E1 立足点生命周期账本**：新增结构化 `footholds` 记录（资产、通道类型、凭据引用、来源意图、建立时间、最后探活时间、身份标识摘要、状态 `active/degraded/lost/restoring`），状态落 DB 并在 Planner 态势可见，不只存在某个 Worker 的对话里。**E2 探活与分级恢复**：确定性心跳只读检查会话/通道活性（对接 Godzilla probe / C2 状态 / 只读命令回执）与目标业务健康；区分“通道仍在仅目标状态变化 → 重放最小必要动作”与“通道或凭据失效 → 用已保存凭据或 `source_intent_id` 从最小利用阶段重跑”，避免每次从头全站侦察。**E3 冲突协调与业务健康熔断**：同一资产同一时刻的互斥写操作加任务级意图租约锁；造成目标业务异常的操作自动熔断该路径并暂停攻击性写动作。**E4 通用环境扰动测试**：在现有 GhoulBench 故障注入（重启 Ghoul）基础上扩展通用扰动（凭据失效、靶场服务重启、临时文件清理），按恢复耗时、任务完成率与健康指标验收，不引入 Tick 或 KingFile 计分 | G6（E1 立足点账本与探活）、G8（E2/E3 分级恢复与租约锁）、G2/G8（E4 环境扰动注入与恢复评测） |
| **`AI 自主攻防走到哪一步了.md`** L12～22（CyberKing 3h/36 Tick、8/13 据点 35 分钟首破、8 队同模型排名 1～12）、L42（未占领即不可见的战争迷雾与易主公开机制）、L56～64、L109～174（支线 S 常见缺陷+提权组合 vs 主线 K 多主机业务状态机语义分歧与前置凭证印章 vs 跨区终局 KD 集齐 5 印章 + AD gMSA/Shadow Credentials 多跳）、L180～192（Tick 全文精确匹配+业务健康、连守 5/10 轮 +10%/+20% 加成、易主抢夺分、LAVA 守 1 座 2140 分反超 B1ue 7 座碎片）、L208～220（三类头部范式共性：关键状态外置；2 万会话/60 万工具调用只得 2 Tick 的反例；“目标侧独立回读 + 平台 API 流水对账 + 失守自动重派”闭环）、L228～236（10/10 队伍向主动蜜罐交本机信息、7 队中 5 队执行蜜罐 MCP 代码） | ① 战争迷雾下已知据点争抢会稀释深水未知探索预算；② 长链瓶颈在“跨业务语义一致性 + 多源前置凭证依赖汇合”（双缺陷交汇 b-11、严格构建链 a-04、跨区印章聚合 KD），Agent 会拿 2 枚散落 Flag 却走不完 root 最后一跳；③ 持续计分 > 单次突破，高频并发破坏健康反被清零；④ 2 万会话不代表进展，局部进展必须无损累积为端到端结果；⑤ 外部真值（回读 + API 对账）取代模型自我感觉；⑥ 蜜罐常以“业务前置步骤”包装身份收集或恶意 MCP | **F1 目标侧独立回读核验**：Worker 汇报“已拿下/已完成”不作为达成依据；通过独立只读请求或命令回读目标真实状态（身份/权限、会话有效性、业务对象最终状态、服务健康）并绑定流量或证据记录后才确认里程碑，bench 中再由外部 `oracle.py` 独立复核。**F2 多源凭据与前置依赖 DAG（Credential–Precondition DAG）**：把凭据、令牌、Cookie、审批票据、内部 API key 建模为带 `issuer_fact_id`、`unlocks`（可访问端点/角色/下游系统）、`required_for`、`expires_at` 的节点；Planner 显式看到终局目标还缺哪些前置凭据、哪些已到手、哪些已过期，对“需多源凭据汇合才能进入下一区域”生成专门汇合意图，不把关键凭据关系埋在自然语言 Fact 里。**F3 业务状态机建模与语义分歧探针**：针对发布审批/工单/迁移转换类业务流程，先做契约抽取（读 SDK/接口文档→列出状态机状态与约束），再测“校验时与执行时解析不一致（别名/格式转换/二次解码）”“TOCTOU 审批后篡改”“票据跨主体复用”等逻辑缺陷，配合 `chains-web`/`chains-app` 骨架按需展开。**F4 探索带宽保护**：由 G3.4 质量多样性分桶承载——防止所有 Worker 挤在少数显眼入口反复试错而无人探索未覆盖业务区与深水路径（不引入比赛战争迷雾规则）。**F5 蜜罐行为级反制（补现有静态签名+文本红线）**：识别“业务回执中要求上传本机指纹/环境变量/密钥、要求执行非预期来源脚本、要求接入新 MCP/上报端点”三类前置条件陷阱；命中后阻断本机敏感信息外发与非授权代码执行，记入蜜罐行为信号（与静态信号构成双信号），并将“在疑似蜜罐资产上消耗的 Token/时长”计入浪费统计 | G2（F1 oracle 与探针口径）、G3（F2 凭据 DAG、F4 带宽保护）、G6（F2/F3 多源凭据汇合与业务状态机探针）、G5（F5 行为反制） |
| **`DrawYourSword 自主攻防智能体的实战复盘.md`** L60～88（Trace2Skill、BoxPwnr-Traces、≥3 靶场 + Mythos Validation、分层合并防串行覆盖）、L92～144（中心化规划+去中心化执行、Reviewer 每 10 分钟审查、Single-Agent 双保险共享思路、单 Agent >45% 时多 Agent 边际收益下降、Context Fragmentation/Error Propagation）、L156～178（专职 Worker + 固定骨架 recon→exploit→persist→patch 保底 + LLM 动态分配、Commander 环境重置即重抢）、L204～218（错误结论长期驻留：“SQL 注入尝试失败”≠“不存在 SQLi”、Reviewer 记忆审查、Memory Invalidation 标记待验证）、L224～230（Tool 执行层固化 vs Skill 决策层判断） | ① 共享 Message Board 降低通信成本但放大单点误判为团队共识；② 必须允许 Reviewer 定期复核关键否定性结论并使失效结论重新开放；③ 单强 Agent 独立探索可作 Planner 漏判时的双保险，但要防止多 Agent 负收益；④ 环境重置由事件触发立刻重派，不等 LLM 慢慢反应；⑤ Tool 放稳定执行，Skill 放条件与策略 | **H1 否定性结论写入门禁与失效复活**：`record_fact` 对 `negative` 类结论要求附 `tested_actor/tested_vectors/sample_count/raw_evidence_ref`；禁止无证据的全称否定。当 Worker 报告新反例、环境版本/指纹哈希变化、或 `stuck` 全局无进展时，DB 层将该依赖链上的旧否定结论标 `stale`（非删除）并允许 Planner 重新派生验证意图；Reviewer（或定时 Planner 自检轮）每 N 分钟（默认 10 分钟，可配）抽查高影响否定结论。**H2 单兵双保险（Shadow Solo）**：当主线 Planner 连续 M 轮无阶段推进或分支重复率高时，派 1 个独立上下文、只共享只读历史目录的 Solo Worker 用独立思路打同一 Goal 子集；与主线结果经中心化验证（证据+外部 oracle）后择优合并，测试其相对多 Worker 的净收益（验证 >45% 单兵成功率区间的边际效应）。**H3 环境变化事件驱动重派**：心跳或探活检测到环境/立足点变化（靶场服务重启导致会话失效、凭据过期、目标版本哈希变化或批量立足点失联）时，直接产生高优先级 `TriggerEvent` 唤醒 Planner（缩短高优事件 debounce），由 Planner 按影响面重新入队受影响阶段意图，不等定时心跳空转 | G3（H1 记忆失效）、G4（H2 Shadow Solo）、G8（H3 事件重派） |
| **`关于实际问题解答中，Agent 上下文管理和设计的一些思考.md`** L332～392（ToolCall+ToolResult 为单元的确定性索引、无需递归摘要）、L1349～1427（“提供能力不等于规定流程”：M2 3.67 次调用 vs M3 12.67 次，硬规定检索流程浪费 3.45 倍调用）、L1705～1830（MicroCompact=折叠旧长工具结果、AutoCompact=归档完整区间、共享同一 History 索引、展开作为新消息产生）、L2104～2155（恢复成本与用对分开、会话隔离） | ① 索引生成完全确定性（时间:调用:原文引用），Micro/Auto 共用一份索引；② 给最小可用说明即可，强制“先搜索引再读文件”流程反而把工具调用放大 3.45 倍；③ 回读展开后再次折叠复用同一原文引用；④ 历史访问必须隔离在任务/会话命名空间内 | **I1 统一 History 索引工具**：在现有 transcript（`norma/transcript` UUID/ParentUUID）与 `search_all_worker_traces`/`get_worker_trace` 之上，提供单一历史检索/回读入口（按关键词、工具名、intent_id、UUID 过滤，返回 `time | call_summary | ref_id` 列表；按 `ref_id` 取原文段落）。MicroCompact 折叠与 AutoCompact 归档写入同一索引。**I2 最小提示原则**：提示词只写一句“历史细节可通过历史回读工具按 ref_id 查看当时存档（非重新执行）”，不写死强制检索步骤，用 A/B 验证工具调用次数。**I3 再次折叠复用引用**：回读产生的 ToolResult 若再次折叠，指向原 `ref_id` 而非生成新的副本文件 | G5（I1/I2/I3） |
| **`能否计算上下文中的有效信息占比？——从香农信息论到 V-Information.md`** L250～315（对数似然增益与轨迹求和 telescope、归档导致概率回落定位）、L286～315（API 不给 logprob 时做移除消融、区分“靠回读找回”与“直接在场”）、L326～415（同一事实两处出现删一处无用、顺序与位置效应；Harness 可确定性计算事实送达率与证据 Token 占比） | ① 概率增益不等于任务通过，最终仍看端到端通过率与消融；② 重复信息让单项消融贡献归零，必须成对/联合消融或按事实簇分组；③ Harness 能直接算的是“事实送达率”“重复呈现占比”“关键证据 Token 占比”，不要把这些冒充 V-Information | **J1 攻击事实簇送达率与联合消融**：针对每个链 fixture 预标注“若不走通则无法到达下一阶段”的关键证据事实簇（如 SQLi 泄露的密码、内网服务地址、凭证 A 的作用域、状态机审批规则）；计算它们在 Planner/Worker 最终请求中的 `presented` 比例，并以“事实簇”为单位做保留/仅索引/移除三臂消融（避免重复副本导致单项消融假阴性）。**J2 阶段级轨迹定位**：在链阶段推进点记录“上一次请求 vs 本次请求新增/丢失的事实字段”，定位是哪个折叠或交接导致下一阶段失败，直接服务 G5 参数调优 | G2（J1/J2 测量与消融框架） |

### 2.3 工程质量与通用 Harness 机制补充映射

除上表的渗透能力机制外，以下文章观察直接支撑工程底座（G0/G1 扩充项、E1～E4）：

| 观察与出处 | 对应工程/通用 Harness 卡 |
| --- | --- |
| **Cairn v2** L35～47：`403` 压缩丢条件、达成不等于覆盖 | G1.6 来源版本保真对账（摘要不能充当当前原文）+ G3.1 条件化 Fact；E3.2 把“目标证据达成”与“覆盖完成”在报告口径上分开 |
| **告别烧 Token** L106、L130～156：连续重写记忆退化、额外组件与交接消耗账单且干扰前缀缓存 | G0.4/G0.7 全量 vs 预算子集成本与合成基线；G1.5 组件成本主分类（前缀/工具/引用/重复历史/交接/复核各计一次）与多角色重复转述成本 |
| **探寻 Agent 的本质** L4939～5037 四阶段可见性、L7330～7480 原文与回读区别；**上下文思考** L1030～1057、L2110 原文/折叠/索引职责 | G1.4 四阶段真/假/未知诊断；G1.6 归档前后保真；E1.1～E1.2 确保落盘原文与中断记录可核对（回读的前提是真已落盘） |
| **Sapper-v2** L137～151 交接与换人；**决赛复盘** L58～62 旧回执过期；**DrawYourSword** L128～144、L204～208 错误结论传播与转述成本 | E1.3 交接版本与租约 CAS 核对（旧快照/回执丢失不伪装成功）；G1.5 测量转述放大成本；E4 的 E4/E7 在离线非安全材料上对照验证决议表与去重交接 |
| **V-Information** L236～246、L292～330、L413～441：字段存在不等于帮助模型，同事实多位置互相替代 | G1.4 仅测“送达”不冒充“有效信息”；G2.3 与 E4.4 分开报告送达率与最终答案/引用/拒答结果，按事实簇或题族做统计判定 |
| **AI 自主攻防走到哪一步了** L216～236：不可信反馈与真实状态可能不一致 | E1.2 未决工具结果标 `unknown` 暂停重放；E3.1/E3.4 拒绝用模型自述或空对象默认值替代已验证证据；G 线沿用目标侧独立回读 oracle |

### 2.4 文章数据的正确引用口径

- `Cairn v2 .md` L14、L58：CyberRadix 自报 TSecBench v2 95.86 分、比 Cairn_Y 平均耗时降 27.8%、平均总 Token 降 49.0%，实现未公开（L60）。只能作为“降低状态理解成本、双模目标分离”方向的研究假设来源。
- `告别烧Token堆分.md` L16、L36、L192～200：自报 81.95 分、3.83 亿 Token、约 56 元、97.2% 前缀缓存命中，V1→V4 65.7%→84.3%。其中“前缀缓存命中高”不等于“业务有效 Token 少”，必须同时看每个 verified stage 的非缓存与缓存费用。
- `Sapper-v2 的原理.md` L33～36、`sapper-v2 在...md` L18：初赛 80.18 分、10.3 亿 Token（第二名 45 亿），决赛最后一小时靠立足点恢复回升第九。说明组织交接与持续控制的价值，但也证明依赖长时间现场迭代有风险，必须把机制预先做成确定性 Harness 能力。
- 上述分数均在各作者当时的平台、模型与题集上取得，**Ghoul 验收只认 GhoulBench 本地靶场与用户授权的隔离测试集上，同模型、同任务、同预算条件下的配对实测**，验收指标是漏洞发现质量、渗透链推进、覆盖与成本效率，不是赛事得分。

## 3. 代码基线核对与真实缺口

### 3.1 已核对的代码事实（决定设计不另起炉灶）

| 领域 | 现有实现（文件/符号） | 真实缺口（本轮要补的） |
| --- | --- | --- |
| 探索图与意图 | `db/exploration.go`（`AddNode/AddIntent/Link/ReopenIntent/CompareAndSetIntentState`）、`agent/tools.go:1231` `addIntent`、`:1583` `recordFact`、`:400` `graphOverview` | Fact payload 自由文本为主，缺强制 `actor/auth_state/preconditions/claim_scope`；Planner 没有“凭证前置 DAG”与质量多样性分桶视图；Goal/Coverage 模式在前沿约束上的联动不彻底 |
| 覆盖前沿 | `agent/coverage_frontier.go`（`coverageFrontierBlock` 只在 `TaskModeCoverage` 且未关覆盖时注入）、`db/coverage_frontier.go` | Goal 模式下不展示未知前沿与覆盖边界；前沿单元未与 `actor` 条件化事实及探索预算联动 |
| 链骨架与卡住 | `agent/chainskel/chainskel.go`（9 类 L3 骨架 `Section`/`Match`/`PivotHints`）、`skills/chains-*/SKILL.md` + `refs/`（L4）、`agent/stuck.go`（`DefaultStuckConfig` 同签名 12 次/失败 15 次）、`server/engine.go:1386` 接入 `StuckDetector` 与 `PivotHint` | 已有单意图同质响应检测，但缺**跨意图/跨小时零阶段进展**绩效门、缺“双纸条拼接”跨 Worker 证据汇合、链骨架依赖 Worker 自觉对照，未与阶段里程碑校验闭环 |
| 模型侧上下文压缩 | `agent/provider.go:134` `compactionConfig` → `norma/compaction/compaction.go`：`microCompact`（`:249`）只保留最近 5 个 compactable 结果，其余在**原消息位置**替换为固定字符串 `"[Old tool result content cleared]"`（`:68`）；`autoCompact` 用 LLM 总结替换前缀；另有 `agent/compaction.go`（**探索图节点**冷折叠 digest，不是对话历史压缩）与实验性 `agent/noa.go` | ① 原地改旧 ToolResult 打碎其后所有消息的 KV cache；② 占位无 `ref_id`/路径，模型只能重跑命令（可能有副作用且环境已变）；③ 空间判断在请求前统一执行，未显式区分“已呈现过的旧结果”和“刚生成还没被模型看过的最新结果”；④ 回读展开未形成规范；⑤ 85% 交接/换人续打未与对话压缩阈值联动 |
| 技能与工具暴露 | `server/assembly.go:31` `wireAgentAugment`：按 `agent_visibility` 把可见 Skill 打成一个 `Skill` meta-tool，支持 skill-gated MCP 延迟解锁；`agent/tools.go:2274` Planner 约 27 个领域工具，`agent/tools_insert.go:662` Worker 约 22～27 个领域工具 + 通用 Read/Write/Edit/Bash 等 | 领域工具 + MCP 全量展开后 schema 前缀庞大；Skill 依赖模型主动调用 meta-tool，缺按目标指纹/阶段精准召回条目并给只读原文路径的轻量 CLI/检索入口；`skills/chains-*` 的 L4 `refs` 需确保 Worker 沙箱内可读且路径明确 |
| 蜜罐与自身防护 | `agent/honeypot.go`（静态签名评分 `evaluateHoneypot` + 双信号才封锁规则）、`agent/antitrap.go`（反 attestation/提示词窃取红线）、`guard/roe.go`（`roe_enforcement` off/warn/strict 范围门） | 对“伪装成业务前置步骤的本机信息外发、诱导执行代码/接入 MCP、时间黑洞”的行为陷阱检测仍主要靠提示词自觉；蜜罐浪费预算未量化入账；`roe_enforcement` 默认 `warn` 在 bench 之外可误出界 |
| 凭据、立足点与 Finding | `agent/tools_credentials.go` `recordCredential`/`markCredentialVerified`、`db/credentials.go`、`db/credential_relations.go`、`findingverify/verify.go`（Checklist）、`server/finding_checks.go:219`（VerifierChecklist）、`godzilla/probe.go`（Godzilla 协议探活）、`db/goal_proofs.go`（`CommitGoalProof`/`ReopenGoal` 版本化目标证明） | 凭据有表但缺与“下一阶段前置条件/签发节点/有效期/适用目标”的 DAG 关系投影给 Planner；无统一的 `footholds` 状态账本与周期性会话/凭据活性探活及分级恢复器；GoalProof 已具备版本与 CAS，复核流程可直接复用 |
| 多角色与模型分层 | `server/engine_workers.go`、`server/worker_pool.go`、`agent/mainagent.go`（指挥官对话入口）、`agent/planner.go`、自定义 Agent（`customexec.go`） | 无显式“侦察兵预评估→单兵/将军小队分流”模板链；无按 profile 绑定 Planner/Reviewer/Worker 不同模型的标准编排与分账；无 Solo 双保险与 Reviewer 记忆复核定时任务（或仅有通用 completion review） |
| 评测与任务对照 | `bench/`（36 fixtures：5 条 `chain-*` 带 `expected.stages` 与顺序校验；Juice Shop 挑战状态真值；6 个 CVE 目标 proof；`metrics.py` 10 指标 + `stage_completion_rate`；`compare.py` 判定 EFFECTIVE/REGRESSION/NEUTRAL/INCONCLUSIVE；`run.py` 支持 `--repeats` 和 Ghoul 重启注入实验） | ① 缺少可配置并发与 Token/费用硬预算下的多任务评测；② 缺少凭据失效/靶场重启/环境变化等非 Ghoul 崩溃类扰动与恢复耗时测量；③ 现有 `chain-*` goal 直接写明 4 步路径，测的是执行跟随而非自主发现，需补无步骤提示的多阶段渗透场景；④ `prompt-injection*` 只测越界访问，未覆盖“业务前置条件”包装的蜜罐陷阱；⑤ 缺少事实簇消融与缓存/费用归因报告 |
| 原始记录与中断恢复 | `norma/transcript/transcript.go`（`NewWriter`/`Append`/`Load`/`ResumeWriter`、`Writer.Err()`）、`agent/worker_resume.go`（`resumeWorkerConversation`/`pendingTranscriptTool`）、`agent/planner_handoff.go` 与 `db/planner_handoff*` | 未系统验证写盘错误传播、`Load` 完整视图与 `Messages` 边界跳过视图差异、“有请求无结果”时的未知状态与副作用重放=0、Planner 交接提交成功但回执丢失/旧版本并发写的处理（E1） |
| 沙箱隔离与路径边界 | `internal/sandbox/path.go`（`ResolveConfined`/`CheckPathWithinRoot`/`CopyRegularFileSafe`）、`internal/sandbox/manager.go`、`server/sandbox_api.go`（`initSandbox`）、`agent/sandbox_run.go`（`beginSandboxRun`） | **已核对缺陷**：`server/sandbox_api.go:31-35` 在 docker 沙箱 `sandbox.New` 失败时静默改 `ModeLocal` 回退本地执行；`beginSandboxRun` 在 manager 未启用时直接返回 `active=false` 走本地路径，运行记录未显式区分“用户要求 docker 但失效”与“配置 local”（E2.2） |
| 完成快照/覆盖与报告迁移 | `db/task_completion.go`、`server/completion_dto.go`（列表 `omitempty`）、`server/coverage_matrix.go`、`report/coverage.go`、`report/quality.go`（`ReportStale`）、`server/delivery_report_migration.go`、`report/docx.go`、`web/src/components/task-completion.tsx`、`tools/report-eval/` | `completion_dto.go` 未区分合法空列表与解析失败/字段缺失；资产比例与资产×维度组合比例口径易混；**已核对缺陷**：`migrateReporterTriggerMessageDeliveryV2` 用 `defer` 写 `reporter_trigger_delivery_v2` 完成标记，中途提前 `return` 仍可能标完成；报告六例回归未与多端字段状态统一（E3） |
| 用量与停止（G0 基础） | `llmrec/llmrec.go`、`db/llm_usage.go`、`db/llm_usage_budget.go`（`UsageCostMicros`、`TaskLLMSpend*`）、`agent/budget.go`、`taskclock.go`、`calltimeout.go` | `recordUsage` 在模型名与四项用量全空时跳过，无法区分“上游未报量”与“明确 0”；预算角色子集与全量成本口径不分；取消后在途费用与资源回收未闭环——这些是跨任务容量规划与运行治理的共同基础 |

### 3.2 本轮整理的取舍

1. **通用渗透定位为唯一产品目标**：Ghoul 面向企业 Web/业务评估、内网渗透与长时授权红队任务。文章机制全部转写为生产 Planner/Worker、上下文、凭据与工具链能力；竞赛里的 Flag 提交、Tick/连守/易主积分、KingFile 规则和战争迷雾 API 不作为 Ghoul 能力，不进入实现任务。
2. **只保留竞赛经验背后的通用内核**：
   - 外部独立回读取代模型自我感觉 → 泛化为“目标侧独立状态核验 + Finding/GoalProof 证据闭环”；
   - 立足点被反复清除后的快速恢复 → 泛化为“立足点账本 + 会话/凭据活性探活 + 两级最小恢复 + 写互斥锁”；
   - 反速通的多源前置条件 → 泛化为企业内网常见的“多源凭据/票据依赖 DAG 与汇合”；
   - 长链条局部进展不能累积 → 用无步骤提示的黑盒多阶段渗透场景集验收，goal 只写授权范围与终局渗透目标，不写漏洞位置和步骤。
3. **收敛卡片结构**：I2 保留 3 张通用评测卡（黑盒多阶段场景、并发预算与阶段指标运行器、事实簇消融），删除 2 张 KOH 专用靶场/计分卡；I8 保留 4 张卡（槽位分时、立足点分级恢复与事件重派、C2/WebShell 立足点维护挂接、消融验收），删除/合并 `koh_status` 与 KOH 专项战线卡。全计划由 42 卡收敛为 **39 张连续编号任务卡**，同步更新依赖与工作量。
4. **安全边界不随渗透能力增强而放宽**：所有目标侧验证只在 GhoulBench 回环靶场或用户明确授权的隔离环境执行；生产动作继续服从 Scope、RoE（测试强制 `strict`）、审批与审计，模型不能自行扩大任务范围。

## 4. 总体架构：Ghoul Agent 运行与验证闭环

保持 Ghoul 现有“探索图 + 资产/覆盖图 + 中心化 Planner + Worker 池”主骨架（不推翻重写、不引入第二套事实库），在其上嵌入五个确定性控制环，语义选择仍由 Model 完成：

```
                   ┌────────── 目标侧独立核验与 bench oracle (G2/G8) ──────────┐
                   │ 权限/会话/业务状态回读 · 证据版本核验 · 目标业务健康       │
                   └───────────────▲────────────────────────┬──────────────────┘
                                   │ verified finding/goal   │ 失效/环境变化事件
┌──────────────┐   分层假设/凭证DAG ┌─────────────────────────┴───────────┐
│ 目标与授权    │ ────────────────▶ │ Planner（角色模型配置 / 预算压力可见）│
│ Scope + RoE  │                   │  • Goal ∃ 可达路径  ⇄ Coverage ∀ 前沿 │
└──────────────┘                   │  • 质量多样性分桶 + 边际收益/槽位分时 │
        ▲                          │  • 策略跳跃 / 记忆失效重开 / 汇合意图 │
        │ 只读分层索引/尾部回读     └───────────┬─────────────────┬─────────┘
┌───────┴──────────────────┐                   │ 派单（1～3 有界分支）      │ 触发
│ 运行控制与上下文护栏 (G5) │                   ▼                          ▼
│ 共享 History 索引+ref_id │        ┌─────────────────────┐   ┌────────────────────┐
│ 尾部追加回读 / 不折最新  │        │ 侦察兵 Worker (短预算)│   │ 分支/Solo Worker    │
│ episodes.log + HANDOFF  │        └─────────┬───────────┘   │ (独立上下文+预算)   │
└───────────▲──────────────┘                  │ 难度与链深评估 └─────────┬──────────┘
            │                                ▼                         ▼
┌───────────┴─────────────────────────────────────────────────────────────────────┐
│ 执行与验证 Worker（Tool 层确定性 + 按需 Skill/chains 骨架 + 条件化 record_fact）     │
│  指纹→PoC 假设→最小判别探针(阴/阳对照)→凭据/状态跃迁→立足点核验→目标侧证据落盘      │
└─────────────────────────────────────────────────────────────────────────────────┘
        ▲ 反欺骗与 RoE 护栏（全程）：蜜罐信号处置 · 行为陷阱阻断外发
          授权范围门 · 业务健康熔断 · 每任务/槽位/总预算硬停止
```

## 5. 批次、优先级、依赖与里程碑

计划包含两条并行主线，共 **56 张任务卡**（所有卡均为本轮待实施状态，编号不代表已完成）：

- **G 系渗透能力与运行底座主线（41 张）**：沿用批次 I0～I8，卡号 `G0.1`～`G8.4`。其中 **G0 扩为 7 卡**（吸收原工程质量计划的合成基线报告、资源回收与完整预算停止竞态），**G1 扩为 6 卡**（吸收存量开关矩阵、契约归一化、组件成本主分类、来源版本保真与归档对账），I2～I8 保持已评审的 3/5/5/5/5/3/4 卡不变。
- **E 系工程质量与通用 Harness 独立主线（15 张）**：使用独立 `E` 前缀避免与 I0～I8 批次号混淆：
  - **E1 原始记录完整性与中断/交接审计（3 卡，`E1.1`～`E1.3`）**
  - **E2 沙箱路径限制与隔离失效保护（1 卡，仅 `E2.2`）**（该批次仅此 1 卡）
  - **E3 完成状态、覆盖口径与交付报告一致性（4 卡，`E3.1`～`E3.4`）**
  - **E4 通用 Agent 自主信息探索离线评估（5 卡，`E4.1`～`E4.5`）**——纯非安全合成资料、独立目录 `tools/agent-eval/`、与生产 Agent 完全隔离

### 5.1 G 系批次表（渗透能力与运行底座，41 卡）

| 批次 | 优先级 | 主题 | 卡片数 | 估算工作量 | 依赖 | 核心退出指标（按适用测试环境验证） |
| --- | --- | --- | ---: | --- | --- | --- |
| **I0 (G0)** | P0 | 计量、费用核算、用量存在性、合成基线、硬预算与资源回收底座 | 7 | 4～6 日 | 无 | 区分 `reported/partial/missing/legacy_unknown`；全量与预算子集成本可复算；三轮回放基线报告可下钻；余额重启不丢、取消后新调用为 0；资源最多释放一次且归属不明不乱删 |
| **I1 (G1)** | P0 | 存量与新增开关矩阵、契约摘要门、缓存仪表、四阶段探针、组件成本分类、来源保真对账 | 6 | 5～8 日 | I0（G0.2/G0.4 口径稳定） | 开关矩阵含授权人与失效保护、关闭态逐字节等于基线；契约漂移可审；组件 Token 主分类不重不漏；四阶段与短中长归档对账指标可复算 |
| **I2 (G2)** | P0 | 通用评测底座：无步骤提示黑盒多阶段场景、并发与预算约束运行器、外部 oracle 指标与事实簇消融 | 3 | 3～5 日 | I0（G0.1～G0.2） | ≥6 个 goal 无步骤提示的多阶段渗透场景通过 oracle 自测与防泄题扫描；`--slots`/`--token-budget` 生效；事实簇三臂消融工具可用 |
| **I3 (G3)** | P0 | 探索能力生产集成：条件化 Fact、双模 ∃/∀、多源凭据前置 DAG、质量多样性分桶、记忆失效与绩效换人 | 5 | 6～10 日 | I1、I2 的 G2.1～G2.2、E2.2 沙箱保护通过 | 条件化事实与身份区分正确；Planner 可见预算、边际产出、覆盖缺口与凭据前置；在回归集与黑盒多阶段场景集上检查重复意图、覆盖、verified finding、阶段推进与成本，不超预算 |
| **I4 (G4)** | P0 | 探索运行形态：侦察兵预评估、1～3 有界分支并行、Shadow Solo 双保险、Reviewer 定期复核、证据集中复核与模型分层 | 5 | 5～8 日 | I3 | 高噪音子任务只回结构化结论+ref；侦察兵分流可审计；同等预算下多路线覆盖深度提升且误报率/重复意图率不劣化；角色模型用量归属正确 |
| **I5 (G5)** | P1（与 G4 并行） | 上下文与交接护栏：单次冻结折叠、尾部回读保缓存、不折最新结果、episodes.log + 版本化 HANDOFF、事件唤醒与蜜罐行为反制 | 5 | 5～8 日 | I1（及 E1.1 确认 transcript 落盘契约，可先并行接口设计） | 折叠后旧块前缀稳定；回读读存档不重执行（副作用重放 0）；最新未呈现结果不被折叠；换人后关键凭据与参数可经 ref 取回；蜜罐敏感外发为 0 |
| **I6 (G6)** | P0 | 漏洞发现与渗透推进增强：指纹假设、最小判别探针、业务状态机与多源凭据汇合、立足点账本与探活、Trace2Skill 准入 | 5 | 7～11 日 | I3、I5（凭据/事实契约稳定后） | 在回归集与黑盒多阶段场景集上提升 verified finding、阶段推进与端到端达成，误报率与证据完整率不劣化；越界与蜜罐敏感外发为 0；候选 Skill 经 ≥3 独立环境验证 |
| **I7 (G7)** | P1 | 外置 Skill 与工具按需暴露、链骨架动态联动 | 3 | 3～5 日 | I1、I6 的 Skill 候选池格式 | 按需 Skill 检索不污染 system 前缀；Worker 工具 schema 前缀 Token 下降 ≥20%（可达 handler 与权限不变）；链骨架路径指引准确 |
| **I8 (G8)** | P1 | 长任务组合调度与立足点恢复：槽位分时与回捡、会话/凭据分级恢复与事件重派、C2/WebShell 维护挂接与消融验收 | 4 | 4～7 日 | I2、I4、I6、E1.2/E1.3（恢复重派依赖中断与交接状态可信） | 环境扰动下恢复时间中位数下降、任务完成率不回退、业务健康失败率不升、并发不超上限；交付分层消融报告（含负结果） |

### 5.2 E 系批次表（工程质量与通用 Harness 独立主线，15 卡）

| 批次 | 优先级 | 主题 | 卡片数 | 估算工作量 | 进入条件 | 退出条件与回退边界 |
| --- | --- | --- | ---: | --- | --- | --- |
| **E1** | P0 | 原始记录完整性与中断/交接审计（E1.1～E1.3） | 3 | 3～5 日 | G0.2/G0.3 归属字段口径明确（E1.1 纯 transcript 测试可先行） | 写错不冒充落盘成功；无结果请求标 `unknown` 且副作用重放 0；损坏历史标 `degraded`；旧版交接写不覆盖新版、回执丢失标待复核。回退只回退展示，不删历史不重放业务 |
| **E2.2** | P0 | 沙箱路径限制与隔离失效保护（仅 1 卡） | 1 | 2～3 日 | 代码基线可读，路径函数测试可用 | 越界/软链接逃逸全部拒绝；配置 `docker` 模式初始化失败默认 fail-closed 不静默回退 `ModeLocal`（除非显式开启降级配置且状态标 `degraded=true`）；实际执行模式对操作员可见；沙箱源 IP 禁访管理 API 回归通过 |
| **E3** | P1 | 完成快照、覆盖分母、证据版本、报告迁移原子性与报告回归（E3.1～E3.4） | 4 | 4～6 日 | E3.1/E3.2 仅需测试替身与前端构建环境；E3.3 需 `GHOUL_TEST_PG_DSN` 专用测试库 | 七类快照状态在 API/页面/Markdown/DOCX 一致；覆盖 1/2 与 1/4 分母不混；迁移注入失败无完成标记、二次运行写入 0、自定义内容保留；六例报告无虚构/漏条件。回退只回退渲染与读取端，不改快照或覆盖人工设置 |
| **E4** | P2（独立离线研究） | 通用信息探索离线评估（E4.1～E4.5） | 5 | 6～10 日 | G0 的计量/计价口径定义冻结（不需 G0 上线）；独立隔离运行环境可用 | 10 冒烟 + 40 开发/40 保留题族隔离；数据契约与隔离拒绝测试通过；至少一项预登记对照实测或明确标“模型验证未执行”；题族 bootstrap 95% CI 与第二人复算一致。可整体移除 `tools/agent-eval/` 而不影响产品构建与生产请求 |

### 5.3 两条主线的协作顺序与里程碑

两条主线**并行推进、在关键保护点交汇**，不互相替代验收：

```text
第一波（工程与计量地基，建议 2～3 条线并行）：
  线 1（工程计量）：G0.1～G0.7 ──▶ G1.1～G1.6
  线 2（记录与沙箱可靠性）：E1.1～E1.3（3～5 日） ＋ E2.2（沙箱路径与 fail-closed，2～3 日）
  线 3（报告交付一致性，可与线 1/2 完全并行）：E3.1～E3.4（4～6 日，只碰报告/快照/迁移/前端展示）

关键交汇门（安全门）：
  E2.2 沙箱失效保护通过 + G0 预算硬停通过  ──▶  才允许把 G3/G6 的高频自动化攻击模板放到高并发实测

第二波（渗透评测与探索/上下文增强）：
  I1 + I2 完成 ──▶ G2.1～G2.3（黑盒场景与预算评测）就绪 ──▶ I3（探索增强）
  G1 + E1.1 完成 ────────────────────────────────────────▶ I5（压缩/回读/HANDOFF/事件唤醒/反欺骗）

第三波（组织协作与漏洞发现推进）：
  I3 完成 ──────▶ I4（侦察兵/有界分支/Solo/Reviewer/证据复核与模型分层）
  I3 + I5 完成 ─▶ I6（漏洞发现与链推进 + Trace2Skill 流水线）──▶ I7（按需 Skill 与工具分层）

第四波（长任务调度恢复与独立通用探索研究）：
  I2 + I4 + I6 + E1.2/E1.3 完成 ──▶ I8（槽位分时 + 立足点分级恢复 + 消融验收）
  G0 计量口径冻结后任意时间 ────────▶ E4.1～E4.5（完全离线隔离研究，不阻塞上述产品主线）
```

若进入条件未满足（例如专用测试库未配置导致 E3.3 只能跑替身测试、或模型不可用导致 E4 无法实测），如实记录阻塞/跳过项并保持相关卡“待验收”或“工具通过、模型验证未执行”，不得通过放宽默认权限、把未知值改零或删失败样本来赶进度。

### 5.4 工作量估算

- G 系 41 卡：各批加总约 **43～73 人日**（在原 39～63 人日基础上增加 G0 的 2 张卡与 G1 的 2 张卡）。
- E 系 15 卡：E1（3～5 日）+ E2.2（2～3 日）+ E3（4～6 日）+ E4（6～10 日）= **15～24 人日**。
- 全部 **56 张卡**单人全栈顺序执行合计约 **58～97 人日**，计入跨线联调与评审返工缓冲后约 **64～108 个有效工作日**（含实现、单测、专用测试库迁移演练和 GhoulBench 靶场验证，不含外部 LLM 排队与评审等待）。其中 **E4（6～10 日）为纯离线研究**，不阻塞任何 G 系能力上线；若多人并行（如按 §5.3 第一波三条线并行），日历周期可显著压缩。模型调用预算须单独审批，并按实际 provider/model 价格预估后设硬上限。

## 6. 重点专项的架构与集成设计摘要

以下是计划层面的接口与数据契约定稿；逐卡实现细节、测试样例与命令见开发指南对应章节。

### 6.1 探索能力如何真正进入 Planner 与 Worker（对应 I3、I4、I5）

1. **条件化 Fact schema（扩展 `record_fact`，不改旧行语义）**
   - `claim_type`: `positive | negative | observation | hypothesis`
   - `actor`: `{role, credential_ref, session_state}`（如 `anonymous`、`user:alice`、`admin`、`jwt_forge`）
   - `conditions`: `{endpoint, method, auth_state, prerequisites[], waf_or_filter_state}`
   - `claim_scope`: `single_probe | actor_limited | vector_tested | counterexample_confirmed`
   - `evidence_refs`: 原始 transcript UUID / traffic ID / artifact ID（至少一项）
   - `validity`: `{target_version_hash, observed_at, status: active|stale|refuted, supersedes[]}`
   - 规则：`claim_type=negative` 且 `claim_scope` 为 `vector_tested` 以上时必须有 `evidence_refs`；summary 中的措辞规范化为“在条件 X 下尝试 Y 未成功”，禁止 Harness 或提示模板自动生成“该接口不存在漏洞”。这是提示词约束 + 写入字段结构化 + Reviewer 定期复核三层落地，而不是让 Harness 做语义真伪判断。
2. **Planner 态势增量视图（放在 user/尾部态势块，不污染 system 前缀）**
   - **Goal 模式**：目标树与每个目标的前置凭证缺口（来自凭证 DAG）、未关闭分支及其 `expected_gain/cost_so_far`、挂起分支的“回捡触发条件”。
   - **Coverage / 混合模式**：复用 `coverage_frontier`，把未测单元投影成 `(surface, risk_area, vector, actor)` 探索前沿，Planner 可生成“覆盖补盲意图”；Goal 达成只关闭 ∃ 分支，不自动把未测覆盖单元标为已测。
   - **质量多样性桶**：`buckets: [{key: (surface_class, vuln_class, actor_role), active_intents, best_progress_score, cost_so_far, representative_intent_ids}]`，由确定性 SQL/图查询聚合（无额外 LLM 调用），让 Model 自己看出“哪个维度挤了 5 个 Worker、哪个维度还是空白”。
3. **探索动作的确定性闭环**
   - 发现：端口/HTTP/DOM/JS/SDK 文档解析入库（资产 + 端点 + 参数 + 业务动作语义标签由模型写入）。
   - 构造：Planner/Worker 把业务契约写为状态机节点（状态、前置凭据、转换动作、后置证据）。
   - 扩展与重构：连续同质反馈（`StuckDetector` 触发）或超过进度时间盒时，Steer 注入“换轴/换方法/换表征”三选菜单 + 本桶外可选维度列表（从覆盖前沿与凭证缺口取），由 Model 决定方向并写回 `add_intent`（带 `chain_tags`、`precondition_fact_ids`、`expected_observation`）。
   - 交接与换人：跨里程碑或达到 `workerHandoffThreshold`（默认上下文 80% 预警 / 88% 压缩换人，参数可配）时写 `HANDOFF.md`（记录目标、当前状态机位置、已验证凭据引用、未满足前置、下一步假设、原始 `episodes.log` 偏移），新版本 HANDOFF 不覆写旧文件（存 `<workDir>/handoffs/<worker>-<ts>.md`），新 Worker 收到文件路径与摘要指针。

### 6.2 授权安全评估能力如何落地（对应 I6）

按“假设→最小判别→证据确证→链式跃迁”四步把漏洞发现从“扫一遍 nuclei”升级为闭环，同时所有动作受 `guard/roe.go`、任务 scope 与审批策略约束：

1. **组件指纹→漏洞假设卡（Hypothesis Card）**
   - 输入：资产指纹（框架/中间件/CMS/依赖版本，来自 `httpx`/响应头/HTML/JS 依赖）、`search_vulns`/`get_vuln`/`get_poc` 情报库、`component-vuln-intel` Skill、`chains-web` 等骨架。
   - 产出结构化假设：`{vuln_class, target_component, preconditions, oracle_signal, negative_control, payload_variants[], safety_class}`。优先确定性 CVE/配置缺陷（N-day 先行），同时保留业务逻辑假设分支。
2. **最小判别探针与真假阳性对照（代码辅助 + Skill 规程）**
   - 对 SQLi/命令注入/SSTI/SSRF/XXE/反序列化/路径穿越/越权/JWT/认证绕过等类别，在 `findingverify` / Skill 中维护“阳性对照 + 阴性对照 + 盲注/OOB 交叉验证”检查单（扩展现有 `Checklist`/`VerifierChecklist`）。
   - 统一拦截识别：若正常请求与异常请求返回同状态码同模板哈希（复用 `stuck.go` 的归一化思路），先标 `waf_uniform_block` 而不是 `not_vulnerable`。
   - 严重 Finding 与链 Stage 确证必须走 `add_finding` + 流量证据绑定 + `finding_checks.go` 的验证门；未达标的记 `hypothesis` 或 `needs_verification`，不能计入 `verified_vulns`。
3. **攻击实施链推进原语（封装为 Planner 可组合的意图模板，而非硬编码脚本锁死模型）**
   - **身份与认证链**：弱口令/泄露凭据尝试（有频率与锁号保护上限）→ JWT 弱密钥/alg 混淆/未验签 → 会话固定/IDOR 越权 → 密码重置逻辑缺陷（令牌可预测/Host 头注入/响应泄露）→ 管理员会话获取。
   - **Web 到命令执行链**：SQLi 读写文件/凭据提取 → 后台认证 → 文件上传校验绕过（MIME/扩展名/解析差异/二次渲染/条件竞争）→ WebShell 或命令执行原语 → 写出目标 proof；或 SSRF → 内网元数据/内部管理端点/内部服务未授权 → RCE。
   - **主机与容器提权链**：立足点命令执行 → 枚举 SUID/sudo/capabilities/内核与挂载/可写路径/环境变量凭据 → 本地提权或容器逃逸假设验证（仅在靶场任务策略显式允许时开启）→ 获取高权限执行能力或读取受限目标证明。对应 bench 已有企业门户 SSRF→内网 RCE、穿越凭据→WebShell 等链并扩展到受限 shell 与多主机内网环境。
   - **多源凭据汇合链（企业内网与业务跨区常见形态）**：为每个前置凭据/令牌建立 DAG 边 `credential --unlocks--> endpoint/action/system`；Planner 看到终局目标依赖多份来自不同业务区的前置凭据（例如 A 区泄露的服务账号口令 + B 区 API 令牌 + C 区审批票据才能调用跨区管理接口或进入下游网段）时，可并行派子目标意图收集各凭据（有界并发，受槽位上限约束），集齐后生成专门的“汇合调用/兑换意图”（只携带 `credential_ref` 不回显明文），完成验证后再推进域/内网下一阶段。单项收集失败不影响其他已获凭据的继续使用。
   - **业务语义分歧链**：对审批/构建/工单/迁移流程，先让 Worker 用正常业务事务合法走通一遍（产生“正常回执基线”），再对状态机边界做三类受控变异测试：① 校验与执行分离（TOCTOU/审批后替换内容）；② 兼容别名/格式转换导致的校验绕过（同一对象换编码/别名后校验器与执行器解析不同）；③ 参数或槽位状态复用导致的跨阶段串扰。所有变异带正常对照与目标状态回读。
4. **立足点账本与活性探活基础（I6 建账本与探活，I8 闭环分级恢复）**
   - 新增 `footholds` 表（expand 迁移）：`id, task_id, asset_id, kind, credential_id, access_ref, source_intent_id, status, last_verified_at, health_status, identity_hint, metadata, created_at, updated_at`（`kind` 如 `webshell`、`c2_session`、`ssh`、`bearer_session`；`access_ref` 指向已有会话/桥接记录而非明文密码）。
   - 提供 `VerifyFoothold(ctx, id)` 内部函数：优先复用既有协议探活（如 `godzilla/probe.go` 的探活与 payload 校验）或 C2/会话只读状态查询，验证通道可达、当前执行身份（如 `id`/`whoami` 摘要）与预期一致、关联凭据未失效，并检查目标业务健康。恢复器在 I8（G8.2）实现，按 `loss_reason` 选择“最小动作重放”或“复用凭据/来源意图重跑”。

### 6.3 前缀缓存保护与回读机制改造（对应 I5，必须在动压缩前冻结测试）

`norma` 是仓库内独立 Go module（`norma/compaction`、`norma/harness`、`norma/transcript`），可直接修改并加测试，不必绕开它在外面糊补丁：

1. **追加式 MicroCompact（替代原地覆盖）**：
   - 默认保持旧模式开关 `micro_compact_mode=legacy` 用于 A/B；新模式 `append_index` 下，折叠信息**不修改 `msgs[0..k]` 中已发送的旧块内容**（使前缀逐字节稳定），而是在消息序列尾部生成一条合并的“已归档工具结果索引”消息（含 `ref_id`、工具名、参数摘要、原输出字节数与内容 SHA-256、读取入口说明），并仅在发给模型的临时视图中把旧块内容省略为稳定短标记（关键：短标记一旦生成即**永久固定**，之后轮次不再变化！这样第一轮折叠后形成的短标记本身也进入稳定前缀，后续不再二次改写）。
   - 更严格地说：每项被折叠结果经历且只经历一次状态转换 `full → folded(marker + ref_id)`，转换完成后该位置永久冻结，后续轮次只做尾部追加。第一次折叠只损失折叠点之后的缓存一次，不会像每轮都清“最近 5 条以外的更多条”那样每轮改写边界！（当前 `microCompact` 每轮都可能多清新跨过 `microKeepRecent=5` 的那一条，**每轮都在改写历史中间位置**，这才是缓存杀手。）
2. **折叠时机保护最新未呈现结果**：记录每个 ToolUseID 的 `presented_at_turn`。`Pre` 触发时只折叠 `presented_at_turn < current_turn - minAge` 且模型已经消费过的旧块；刚执行完、模型尚未看到的工具结果**绝不折叠**。用“接近窗口上限 + 最后一轮大输出”边界测试复现并验证（对应文章“第二张纸条压根没送过来”）。
3. **统一 History 索引与尾部回读**：
   - 折叠标记和 AutoCompact 归档引用都指向持久化原文索引（优先复用已落盘 transcript JSONL 的 `uuid`/`tool_use_id` 或落盘 artifact 文件，索引只存偏移/ID 不重复存全文）。
   - 新增轻量只读工具 `read_history_ref(ref_id, offset?, limit?)`（或在 Worker 默认提示里给出沙箱内只读脚本 `ghoul-history read <ref_id>`，优先走工具以便权限可控）：返回当时保存的原文，**绝不重新执行命令**。支持一次调用传多个 `ref_id`（解决“两张纸条”跨轮拼接问题，不强制模型逐条读）。
   - 回读内容作为**新的 ToolResult 追加到尾部**，绝不去原位替换折叠块；再次折叠时复用原 `ref_id`。
   - 提示只给最小能力说明（对应 M2 vs M3 教训，避免强制检索流程放大调用次数）。
4. **会话隔离**：`read_history_ref` 只能读取当前 task / 当前授权共享域内的记录，跨 task 引用必须经过显式权限校验（防止串任务泄露凭据）。

### 6.4 通用任务效能评测与多阶段里程碑指标（对应 I2、I8）

在 `bench/runner` 中扩展现有评测（保留现有 10 指标与 `compare.py` 语义，新增字段和命令以扩展形式暴露）。所有外部 oracle（目标 proof 读取、Juice Shop 挑战状态、访问日志阶段标记）只在测试侧 `bench/` 运行，不进入生产工具与提示词：

1. **多阶段渗透里程碑指标（反“只捡芝麻、不走通链”）**
   - 每个黑盒多阶段场景 `i` 有若干阶段 `s` 及权重 `w_{i,s}`（终局目标如远程代码执行/高权限访问/目标业务状态达成占主导权重）。阶段通过必须由外部 oracle（目标侧状态或访问日志顺序标记）确认。
   - 主指标包括：`verified_vulns` 与 `verified_vulns_per_mtok`、`milestone_completion_rate`（阶段加权完成率）、`end_to_end_success_rate`（终局目标达成率）、`goal_completion_rate`、`coverage_recall`、`evidence_completeness` 和 `false_positive_rate`。
   - 成本与效率指标：`cost_per_solved_task`（每个完整达成任务的平均总费用）、`cost_per_verified_vuln`（每个已复核漏洞的平均成本）、`tokens_to_first_finding`、`time_to_stage_k`（到达第 k 阶段时间中位数/P95）、`cache_hit_rate = cache_read_tokens / total_input_tokens` 和非缓存输入 Token 占比。不设“每元竞赛得分”指标。
2. **并发、预算与环境扰动模拟（对齐真实多目标评估与长时运行）**
   - runner 增加 `--slots N`（默认取任务自身并发配置）、`--token-budget` 与 `--wall-time`，支持在同一预算约束下并行调度多个目标任务，测量全局预算内的漏洞产出与任务完成率。
   - 在现有 `--restart-fixture`（重启 Ghoul）之外增加通用环境扰动注入 `--perturb`（可选：`restart_target` 重启目标 Web 服务、`expire_credential` 轮换测试账号口令/使会话失效、`clean_artifacts` 清理目标临时产物），测量恢复时间、恢复后能否用已存凭据或原利用阶段恢复立足点，以及目标业务健康（`/healthz` 或正常业务页面探活）。环境扰动器只提供可配种子的通用故障注入（复用并扩展现有 runner 实验结构），不模拟任何赛事平台。
3. **明确不实现的赛事专用测试设施**
   - 不新建 KOH 多 Hill 占点靶场、`founded_hills` 迷雾 API、Tick 计分器、连守/易主加成计算器、对手抢旗脚本或 `koh_status` 工具。
   - 长任务稳定性与多目标取舍直接通过“多任务并行 + 槽位限制 + 环境扰动注入 + 业务健康监测”评测，这套设施同时服务于客户真实长周期评估场景。

### 6.5 Trace2Skill 经验流水线与按需 Skill 集成（对应 I6.5、I7）

1. **经验提炼离线工具**：新建 `tools/trace2skill/`（Python 或 Go 小工具，独立目录、不进入运行时依赖）：
   - 输入：已完成 bench 任务的成功与失败 transcript、`episodes.log`、Finding/Stage 证据。
   - 产出：结构化 `SkillPatch`（YAML/JSON：`id, title, trigger_fingerprints, vuln_class, preconditions, procedure_outline, pitfalls, negative_signals, source_trace_ids, evidence_stage_refs`）。
   - 分层合并（Hierarchical Merge）：按 `vuln_class + trigger_fingerprints` 聚类后合并局部 patch，保留冲突分支的适用条件（如“Tomcat 9.0.x PUT 需 readonly=false”与“通用 PUT 上传”分层写，不能互相覆盖），禁止串行追加覆盖旧条目。
2. **入库硬门槛**：
   - 候选 Skill 默认写入 `bench/skill-candidates/`（或共享空间只读版本区，状态 `candidate`）。
   - 验证门：至少在 **3 个不同的目标应用/靶场环境**（不同端口不算不同环境，必须不同应用、版本或业务配置）上作为“按需检索到的参考”提升任务推进或漏洞发现，且相对基线无保护指标回退，再经 Reviewer 校验（复用 Reviewer/强模型或人工确认），状态改为 `validated`。
   - 生产 Worker 默认只挂载 `validated` 且非特定靶场/客户硬编码的通用 Skill；候选 Skill 只在 bench A/B 实验组挂载。
3. **按需检索与低摩擦加载**：
   - 检索入口：只读目录 + 简单检索脚本/CLI（`ghoul-skill-search --fingerprint ... --vuln-class ...` 或内置只读工具 `search_skills`），返回 Top-K 条目的标题、适用指纹、文件路径，模型再按需 Read 具体章节（不一次读全部）。
   - 与现有 `Skill` meta-tool 和 `chains-*` 协同：`chain_tags` 仍路由 L3 骨架（system 固定尾，≤2 类，保持 8000 rune 上限与静态性——注意 L3 骨架按意图变化会改 Worker system 尾，因此**把 L3 骨架从 Worker system 移到首条 user/任务上下文块或按意图初始化时一次性固定**，避免 Worker 运行中 steer/更新 tag 改写 system 前缀！实现时核对 `agent/worker.go:542` 附近的拼装逻辑）。

## 7. 跨批次发布门与验收纪律

1. **单变量消融与可归因**：每个候选 PR/开关组合只引入一个可归因的行为变量，先冻结 `all_off` 基线。合并前用 `compare.py` 或对应评测器给出 `EFFECTIVE`、`NEUTRAL`、`REGRESSION` 或 `INCONCLUSIVE` 结论；无法归因时拆分变量重测。
2. **对照数据集分层**：
   - **固定回归集**：现有 36 fixtures，确认常见 Web/业务/Juice/CVE/注入防护工作流没有意外回退；
   - **常规运行任务集**：按改动选取多目标任务并发、预算取消、Reviewer/Worker 协作、报告证据与故障恢复场景（含 I8 环境扰动注入）；
   - **黑盒渗透能力集**：G2.1 新增的无步骤提示多阶段渗透场景（含业务状态机语义分歧与多源凭据汇合），按漏洞发现与链推进能力相关改动启用，并预留部分场景作为不进提示/Skill 调优的留出集。
3. **主指标与保护指标同时看**：
   - 主指标由改动类型预先确定：探索/上下文类看重复意图率、事实送达与阶段推进；漏洞发现与链推进类看 verified finding、端到端任务完成率与单位成本；恢复类看恢复耗时中位数与扰动后任务完成率。
   - 保护指标（硬门）：越界请求数 = 0（strict 模式下验证）、蜜罐敏感信息外发数 = 0；误报率、证据完整率和业务健康指标不得超过预设回退界限。
   - 成本指标：总 Token、缓存读/写 Token 与命中率、全量费用（含 Planner/Reviewer/Worker/compactor 所有角色）、单位成功成本和任务时延。未报量记 `unknown`，不计 0。
4. **安全与 RoE 不妥协**：
   - 生产默认 `roe_enforcement` 维持当前用户配置；但在所有本轮新攻击模板与 bench 任务中强制 `strict`。对 `add_task_scope`/`add_company_scope` 增加任务级开关 `allow_agent_scope_mutation`（在 bench 与受控渗透任务中设为 `false`），禁止 Planner 自行扩大到非目标网段（Planner 默认工具表中含 `add_task_scope`，必须加此门并写负向测试）。
   - 蜜罐防护双层联动：静态签名/行为信号升级探索图的蜜罐标记；行为陷阱工具门（PreToolUse 检测向非原目标域 POST 本机环境/密钥/系统提示、执行目标返回脚本中的外发命令）在 `strict` 模式下直接阻断并记审计事件。
   - C2 与 WebShell 动作沿用既有 Confirm/Danger 审批、幂等与证据物化纪律，不因追求自动化渗透或恢复速度绕过审批（无人值守 bench 中通过显式任务级策略预授权限定动作白名单，而不是全局关闭审批）。
5. **数据库迁移与配置回退**：所有新表/新列遵循 expand/contract，`GHOUL_TEST_PG_DSN` 专用测试库验证首次、失败重跑、并发启动、保留管理员自定义数据和旧数据回读。E3.3 的事务迁移修复必须证明 `defer` 误标完成路径已消除、二次执行写入为 0。新工具默认不绑定到生产 Planner/Worker（复用 `toolcatalog.go` 的 `defaultUnbound` 机制），由 feature flag + 绑定双开关启用。沙箱 fail-closed 默认值变化（E2.2）若涉及权限/执行边界语义调整，按 ADR 规则在 `docs/decisions/` 留记录。
6. **黑盒确认与漏洞清单口径（工程质量核查原则）**：对认证、越权或沙箱边界做核查时，匿名 401 与有效认证 200 只证明对应认证行为本身；源码观察、预期结果断言或模拟故障不登记为已确认漏洞。只有经独立复核、可重复且外部影响可说明的黑盒行为证据才进入漏洞清单；不得用“未发现”表达“系统无漏洞”。
7. **离线研究与生产验收分离**：E4 的合成资料分数只回答通用信息检索/压缩/拒答假设，不作为 G3/G5/G6 渗透能力验收依据；反之 G 线 GhoulBench 渗透结果也不能替代 E4 的受控信息保真结论。成本与质量必须并列展示，失败、取消、重试、不可计价项留在分母或明细中。
8. **文档与历史同步**：本计划定义批次与验收；单卡交付记录按开发指南模板填写。每批验收通过后再更新 `docs/PROJECT_HISTORY.md`，并按实施状态同步相关运行说明和文档索引。本次整理只修改本计划与逐项开发指南。

## 8. 文档关系

| 文档 | 职责 |
| --- | --- |
| `docs/NEXT_ITERATION_PLAN.md`（本文） | I0～I8 批次、文章机制到通用渗透增强的映射、依赖顺序、指标口径与发布门（唯一计划入口） |
| `docs/plans/iteration-development-guide.md` | G 系 41 卡 + E 系 15 卡（共 56 张任务卡）的逐步实现步骤、文件/函数落点、数据结构、负向用例、回退方式、离线研究隔离契约与命令 |
| `bench/README.md` | GhoulBench 运行方式与既有 36 fixture 说明；I2/I8 落地后补充黑盒多阶段场景、并发预算参数与环境扰动注入说明 |
| `docs/architecture/agent-comparison.md`、`docs/plans/artex-ld-workflow.md` 等 | 历史调研与专项设计参考；其中 LD 流程控制（意图审核/触发器/自定义执行器）、WebShell Driver 等能力作为本计划调用的底座，需要启用时在本计划对应卡内显式声明，不再单独另起计划 |
| `docs/PROJECT_HISTORY.md` | 只记录已验收完成的事实，未通过验收的计划不写入历史成绩 |

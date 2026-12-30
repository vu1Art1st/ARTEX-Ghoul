# 共享空间与运行时优化方案

> 阶段 0～4 的主体工作已落地。阶段 5～6 是历史设计内容，不构成当前实施计划。现行范围以[统一迭代计划](../NEXT_ITERATION_PLAN.md)为准。
> 现行能力说明见 `host-env-shared-space.md`；已完成结论见 `docs/PROJECT_HISTORY.md` 第 5 节。

## 1. 背景

当前共享空间已经具备脚本、工具、Python 语言库的版本化发布能力，以及基于
`data/shared/python/venv` 的 Python 包安装能力。但实际使用中暴露出以下问题：

1. `GHOUL_PYTHON` 在共享 venv 未初始化时仍指向不存在的路径。
2. Agent 被提示“不要向系统 Python 安装依赖”，但没有获得等价的受控安装工具。
3. Agent 在缺依赖时容易自行重写基础库，例如重新实现 WebSocket 客户端。
4. 共享空间只管理 Python 库，无法统一管理 Java、Node.js、Go 等语言运行时。
5. 缺失的运行时没有系统回退，导致任务因共享空间故障整体阻塞。
6. 任务空间中的大量可复用能力没有经过筛选进入共享空间。

本方案的目标是把共享空间从“脚本和 Python 包仓库”升级为
“可追踪、可修复、可回退的共享运行时平台”，同时保留 Agent 在共享环境异常时继续工作的能力。

## 2. 设计原则

1. **共享优先，系统回退**：优先使用任务绑定或全局共享运行时；共享运行时不可用时，允许 Agent
   调用系统 Python、Java、Node.js 等已安装运行时继续执行。
2. **运行与依赖分离**：`uv` 统一管理 Python 解释器、venv 和 Python 包，`mise` 管理 Java、
   Node.js、Go 等非 Python 语言工具链，系统包管理器管理 OS 依赖。三者不混用。
3. **执行可以回退，修改分级允许**：Agent 可以直接执行系统运行时。共享 Python 包安装失败且
   无法修复时，允许 Agent 向系统 Python 安装包，但必须记录命令、版本、影响范围和易失性警告。
4. **结构化状态优先**：运行时解析结果、降级原因、版本和健康状态必须可查询，不能只依赖环境变量
   或提示词。
5. **不静默失败**：共享环境缺失、损坏或版本冲突时，返回可操作的错误和明确的降级路径。
6. **兼容现有数据**：保留 `data/shared/python/venv`、`GHOUL_PYTHON` 和
   `requirements-freeze.txt` 的兼容语义；新 venv 使用
   `data/shared/python/venvs/default`，旧路径通过符号链接或迁移记录兼容。
7. **任务产物分级沉淀**：通用工具、PoC、完整赛题报告和任务关联分别建模，
   不把 Flag、POA、利用方式和通用脚本混在同一种资产里。

## 3. 目标能力

### 3.1 mise 与 uv 的职责边界

共享空间支持以下运行方式：

- 使用 `uv` 安装和固定 Python 解释器版本，并管理 venv、依赖解析、锁文件和 Python 包。
- 使用 `mise` 安装和固定 Java、Node.js、Go 等非 Python 语言版本。
- `mise` 可用于安装 `uv` 自身，但 Python 解释器和 Python 包不交给 mise 管理。
- 支持任务级 `.python-version`、`pyproject.toml`、`uv.lock`。
- 支持任务级 `.mise.toml` / `mise.toml` / `.tool-versions`。
- 支持全局共享默认版本和任务级版本绑定。
- 使用 `uv run`、`uv python find`、`uv pip` 管理 Python。
- 使用 `mise exec -- <tool>` 或 `mise x -- <tool>` 生成 Java、Node.js、Go 运行时。
- 共享 `mise` 的数据、配置、缓存和 shim 全部保存在 `data/shared` 下，跨容器重建保留。

建议目录：

```text
data/shared/
├── assets/                    # 现有共享资产版本
├── lib/                       # 现有 Python 导入目录
├── mise/
│   ├── config.toml
│   ├── data/
│   ├── cache/
│   ├── state/
│   └── shims/
├── python/
│   ├── uv/
│   │   ├── cache/
│   │   ├── python/
│   │   └── bin/
│   ├── locks/
│   └── venvs/
│       ├── default/
│       └── <runtime-name>/
└── runtimes/
    └── <runtime-id>/
        ├── manifest.json
        ├── health.json
        └── env.json
```

`uv` 负责 Python 解释器、venv 和 Python 包。`mise` 负责其他语言工具链。Java 依赖仍由
Maven/Gradle 或共享工具目录处理。

### 3.2 使用 uv 管理 Python 与 venv

共享空间允许从以下解释器创建 uv venv：

1. `uv` 安装并管理的 Python。
2. 任务绑定的共享 uv venv。
3. 系统 `python3`。
4. 系统 `python`。

创建流程：

```text
selected base interpreter
  -> uv venv --python <interpreter> data/shared/python/venvs/<name>
  -> uv pip install --python <venv-python> <packages>
  -> uv pip freeze --python <venv-python> > locks/<name>.txt
  -> uv pip check --python <venv-python>
  -> smoke test
  -> mark runtime healthy
```

也可以从系统 Python 创建 uv venv：

```bash
uv venv --python /usr/local/bin/python3 \
  /app/data/shared/python/venvs/default
```

系统 Python 创建的 venv 作为兼容和降级能力保留。若基础镜像升级导致 venv 无法启动，运行时
医生应自动识别并使用 `uv venv --clear` 重建，不应让任务永久阻塞。

现有 `hosttools/installer.go` 中的 `ensureVenv` 已实现“查找系统 Python 并创建 venv”的基础逻辑，
后续应改为调用 `uv venv`，并复用其系统解释器探测逻辑，而不是继续执行 `python -m venv`。

### 3.3 共享运行时异常时允许系统回退

运行时解析顺序：

1. 任务显式绑定的共享运行时。
2. 全局默认共享运行时。
3. `uv` 管理的匹配 Python 版本。
4. 系统已安装运行时。
5. 返回结构化阻塞原因和修复建议。

Python 示例：

```text
task pinned venv
  -> default shared venv
  -> uv managed python
  -> system python3
  -> system python
```

Java 示例：

```text
task pinned JAVA_HOME
  -> shared mise java
  -> system JAVA_HOME
  -> java in PATH
```

系统回退必须满足：

- 记录回退来源：`shared | mise | system`。
- 记录回退原因：`missing_venv | broken_runtime | missing_package | permission_denied |
  version_mismatch | mise_unavailable | uv_unavailable | shared_install_failed |
  healthcheck_failed`。
- 在 Agent 的运行时状态和任务活动记录中显示警告。
- 继续执行时保留 Guard、流量代理、超时和命令拦截策略。
- 不允许因回退而绕过授权范围或目标代理。

### 3.4 系统 Python 包安装回退

共享空间缺少 Python 包且无法完成共享安装时，允许 Agent 安装到系统 Python。

触发条件必须同时满足：

1. 共享 venv、uv 环境或共享安装器不可用。
2. 目标包导入失败。
3. 向共享 venv 安装失败，或当前会话没有共享写入权限。
4. 任务必须继续执行。

系统安装优先命令：

```bash
uv pip install --system --python /usr/local/bin/python3 <validated-package-spec>
```

如果目标镜像启用了 PEP 668，允许使用：

```bash
python3 -m pip install --break-system-packages <validated-package-spec>
```

系统安装必须满足：

- 只接受明确的 PyPI 包名和版本约束，不接受 URL、本地路径或依赖文件。
- 安装前记录目标解释器、Python 版本、包规格和共享安装失败原因。
- 安装后执行 import 检查。
- 将实际安装结果写入任务目录的
  `runtime/system-python-packages.txt`。
- 在任务活动和 Agent 回复中明确标记 `system-install` 和
  `ephemeral`，提示容器重建后可能丢失。
- 不得因为系统安装成功而跳过任务收口和依赖风险说明。

## 4. 运行时状态模型

新增 `runtime_environments`：

```sql
CREATE TABLE runtime_environments (
    id              BIGSERIAL PRIMARY KEY,
    name            TEXT NOT NULL UNIQUE,
    language        TEXT NOT NULL,
    provider        TEXT NOT NULL,       -- uv | mise | system
    version_spec    TEXT NOT NULL DEFAULT '',
    root_path       TEXT NOT NULL DEFAULT '',
    base_interpreter TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'pending', -- pending | installing | healthy | broken | disabled
    manifest        JSONB NOT NULL DEFAULT '{}',
    health          JSONB NOT NULL DEFAULT '{}',
    source_task_id  BIGINT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

新增 `runtime_bindings`：

```sql
CREATE TABLE runtime_bindings (
    id              BIGSERIAL PRIMARY KEY,
    task_id         BIGINT,
    role            TEXT NOT NULL DEFAULT '*',
    language        TEXT NOT NULL,
    environment_id  BIGINT NOT NULL REFERENCES runtime_environments(id) ON DELETE CASCADE,
    priority        INTEGER NOT NULL DEFAULT 100,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

`task_id = NULL` 表示全局默认绑定。

`host_install_jobs` 增加：

- `runtime_id`
- `language`
- `resolved_version`

`shared_assets` 增加：

- `runtime_id`
- `runtime_spec`
- `healthcheck`

并建议增加资产类型：

- `skill`
- `template`
- `ctf_report`

避免把 Skill、报告模板和 WP 伪装成可执行工具。

## 5. 运行时解析与环境注入

### 5.1 Go 侧运行时解析器

新增统一解析器，建议放在 `agent/runtime.go` 或独立 `runtimeenv` 包中：

```go
type ResolvedRuntime struct {
    Name        string
    Language    string
    Provider    string
    Executable  string
    Home        string
    Version     string
    Source      string
    Fallback    bool
    Warning     string
}
```

解析结果必须缓存为任务级 `env.json`，但每次任务启动和运行时医生检查时重新验证。

建议注入：

```text
GHOUL_SHARED_DIR
GHOUL_MISE
GHOUL_UV
GHOUL_PYTHON
GHOUL_PYTHONPATH
GHOUL_JAVA
GHOUL_JAVA_HOME
GHOUL_NODE
GHOUL_RUNTIME_MODE=prefer-shared
GHOUL_RUNTIME_SOURCE=shared|uv|mise|system
GHOUL_RUNTIME_WARNING
GHOUL_ALLOW_SYSTEM_PYTHON_INSTALL=1
UV_PYTHON_INSTALL_DIR
UV_PYTHON_BIN_DIR
UV_CACHE_DIR
UV_PROJECT_ENVIRONMENT
MISE_DATA_DIR
MISE_CONFIG_DIR
MISE_CACHE_DIR
MISE_STATE_DIR
```

`PATH` 顺序：

1. 任务绑定运行时 bin。
2. 默认共享 uv venv bin。
3. uv 管理的 Python bin。
4. mise shims。
5. 系统 PATH。

只有路径实际存在时才加入 PATH，避免再次出现“已注入但不存在”的假可用状态。

### 5.2 系统运行时发现

增加系统运行时探测：

- Python: `uv python find`, `python3`, `python`
- Java: `java`, `javac`
- Node: `node`
- Go: `go`
- uv: `uv`
- mise: `mise`

探测结果包含：

- 可执行文件绝对路径
- 版本
- 来源
- 是否可用于当前任务
- Java 的 `JAVA_HOME`

建议环境变量：

```text
GHOUL_SYSTEM_PYTHON
GHOUL_SYSTEM_JAVA
GHOUL_SYSTEM_NODE
GHOUL_SYSTEM_UV
```

Python 运行时必须优先通过以下命令解析：

```bash
uv python find
uv python find <version-request>
```

### 5.3 提示词调整

当前提示：

```text
需要共享包时使用 GHOUL_PYTHON，不要向系统 Python 安装依赖。
```

调整为：

```text
Python 解释器、venv 和 Python 包优先使用 uv 和共享运行时。
共享运行时缺失、损坏或不兼容时，允许使用 uv 管理的 Python 或
系统 Python、Java、Node.js 等已安装运行时继续执行。
缺少 Python 包时先尝试安装到共享 uv venv；如果共享空间不可写、
共享安装失败或当前会话无法完成安装，允许使用 uv 向系统 Python
安装包，并记录 system-install、ephemeral 和实际安装结果。
不要自行重写成熟基础库；系统安装也失败时再报告操作员所需动作。
```

## 6. Agent 工具与权限

### 6.1 最小 Agent 工具面

后端可以有完整管理 API，但不能把每个 API 都包装成 Agent CoreTool。最终只新增三个
Agent 工具，其余能力复用现有工具或仅存在于管理面：

- `runtime_status`
  - 合并 list / probe / resolve / doctor。
  - 返回实际解释器、来源、版本、健康状态和回退原因。
- `runtime_ensure`
  - 通过严格 action 枚举执行受控变更。
  - `ensure_venv`
  - `install_python`
  - `install_package`
  - `sync_packages`
  - `repair`
  - `install_system_package`
  - `install_mise_tool`
- `knowledge_search`
  - 统一检索 `tasks | poc | ctf | cve`。
  - 返回任务、PoC、赛题和公开漏洞情报的紧凑结果。

继续复用：

- `shared_search`
- `shared_get`
- `shared_materialize`
- `Skill`
- 现有 graph/finding/assets 工具

权限建议：

| 工具 | Agent 权限 | 约束 |
|---|---|---|
| `runtime_status` | 全部角色只读 | 不修改环境 |
| `runtime_ensure` | MainAgent/Worker，需审计 | Planner 默认只读 |
| `knowledge_search` | 全部角色只读 | 统一检索，不产生写入 |
| `shared_materialize` | 现有权限 | PoC 文件按共享资产版本复制 |

`source_task_ids` 推荐、PoC 发布、CTF 归档、任务关系编辑属于创建任务/管理面动作，
不单独暴露成 Agent 工具。

### 6.2 权限边界

- 允许 Agent 通过 Bash 调用系统 Python、Java、Node.js。
- 允许 Agent 使用 `uv pip install --system` 或
  `python3 -m pip install --break-system-packages` 向系统 Python 安装包，
  但仅限共享安装失败后的回退路径，并必须记录审计信息。
- 不允许 Agent 直接修改共享运行时目录。
- 共享 Python 包安装必须经过安装器串行执行。
- mise 安装只允许白名单工具和版本约束，不接受任意插件 URL。
- 所有回退、安装、修复动作写入任务活动和审计日志。

### 6.3 Agent 阻塞策略

当缺少标准依赖时：

1. 先使用 `uv python find` 查询 Python，并使用 `uv pip show` 查询包状态。
2. 先尝试安装到任务绑定或默认共享 uv venv。
3. 共享空间不可写、运行时损坏或安装失败时，允许安装到系统 Python。
4. 系统安装后执行 import 检查，并记录易失依赖。
5. 系统安装也失败时，再报告明确的操作员动作。
6. 不允许未经确认重写 WebSocket、HTTP、加密、解析器等成熟基础能力。
7. 只有在明确说明原因、风险和测试结果后，才允许任务内临时 shim。

## 7. API 与界面

### 7.1 API

以下 API 是管理面和前端接口，不会自动注入 Agent 工具面。Agent 只看到
`runtime_status`、`runtime_ensure`、`knowledge_search` 三个新增 CoreTool。

建议新增：

```text
GET  /api/shared/runtimes
POST /api/shared/runtimes
POST /api/shared/runtimes/{id}/install
POST /api/shared/runtimes/{id}/repair
POST /api/shared/runtimes/{id}/disable
GET  /api/shared/runtime/doctor
POST /api/shared/uv/python/install
POST /api/shared/uv/venv
POST /api/shared/uv/sync
POST /api/shared/packages/install       # 增加 runtime_id，使用 uv pip
POST /api/shared/packages/uninstall     # 增加 runtime_id，使用 uv pip
POST /api/shared/packages/install-system
GET  /api/shared/runtime/events
GET  /api/pocs/search
POST /api/pocs
POST /api/pocs/{id}/verify
POST /api/pocs/{id}/materialize
GET  /api/ctf/search
POST /api/ctf
GET  /api/tasks/related-suggestions
POST /api/tasks/{id}/relations
```

### 7.2 共享空间界面

增加“运行时环境”页签：

- 语言与版本
- 来源：uv / mise / system
- 状态：healthy / broken / installing
- 绑定任务
- Python 包列表
- 健康检查结果
- uv Python 版本、venv、`uv.lock` 和依赖解析状态
- 修复、重建 venv、重新安装运行时的操作

Python 依赖页增加：

- 目标 uv venv 选择
- 基础解释器来源
- 安装日志
- `uv.lock` / freeze 文件
- 导入烟雾测试
- 系统 Python 回退安装记录

新增“PoC 与赛题”页签：

- 按目标、产品、组件、版本、CVE/CWE、CTF 赛事检索。
- 展示来源任务、finding、验证状态、最近验证时间和关联资产版本。
- 提供 PoC materialize、重新验证、标记 stale 和发布新版本。
- 展示完整 CTF 报告、Flag、POA、利用链和附件。
- 新建任务时展示推荐关联任务、命中原因和置信度。

Git 版本控制、HTTP 代理、密码和 Token 不进入运行时环境页面。

## 8. 赛题、PoC 与任务关联沉淀模型

共享空间、PoC 情报和任务关联不是同一层能力，应分别承担不同职责：

- 共享空间：保存经过审核的通用工具、脚本、语言库、模板和 Skill。
- PoC 目录 / 漏洞情报：保存按目标、产品、组件、版本、CVE/CWE 组织的漏洞利用知识。
- 任务关联：在新建任务时自动推荐可只读继承的历史任务，减少重复探索。

执行文件的版本仍由共享空间管理，PoC 目录保存业务语义和检索索引。二者通过
`shared_asset_id + version` 关联，避免 PoC 文件和元数据各自维护一套版本。

### 8.1 CTF 赛题档案

CTF 题目是比赛产物，默认不脱敏。完整赛题档案应包含：

- 题目名称、赛事、系列、目标地址和题目描述。
- 完整 Flag。
- 完整 POA。
- 漏洞类型、利用链、关键脚本和 PoC。
- 完整 Writeup / 报告。
- 附件、源码、固件、流量和解题产物。
- 来源任务、意图、求解时间和验证状态。

CTF 档案使用独立的 `ctf_report` 资产类型或独立赛题库，不与通用脚本库混排。
它可以通过共享空间和任务关联被检索，但默认只在赛题上下文中展示，避免普通目标测试误用。

### 8.2 PoC 目录与漏洞情报

PoC 是任务沉淀的核心资产，按以下维度建立索引：

- 目标：域名、URL、IP、靶场题目、CTF 赛题。
- 产品或厂商。
- 组件与版本。
- 指纹或识别条件。
- CVE、CWE、CNVD、GHSA 等漏洞编号。
- 攻击类型和利用前置条件。
- 验证状态：`draft | reproduced | verified | stale | retired`。
- 来源任务、意图、finding、资产和共享资产版本。

建议新增 `poc_records`：

```sql
CREATE TABLE poc_records (
    id                  BIGSERIAL PRIMARY KEY,
    name                TEXT NOT NULL,
    scope_type          TEXT NOT NULL, -- target | product | component | ctf
    target_key          TEXT NOT NULL DEFAULT '',
    vendor              TEXT NOT NULL DEFAULT '',
    product             TEXT NOT NULL DEFAULT '',
    component           TEXT NOT NULL DEFAULT '',
    affected_versions   TEXT NOT NULL DEFAULT '',
    fingerprint         JSONB NOT NULL DEFAULT '{}',
    cve_ids             TEXT[] NOT NULL DEFAULT '{}',
    cwe_ids             TEXT[] NOT NULL DEFAULT '{}',
    exploit_method      TEXT NOT NULL DEFAULT '',
    prerequisites       TEXT NOT NULL DEFAULT '',
    impact              TEXT NOT NULL DEFAULT '',
    validation_status   TEXT NOT NULL DEFAULT 'draft',
    confidence          TEXT NOT NULL DEFAULT 'observed',
    source_task_id      BIGINT,
    source_intent_id    BIGINT,
    finding_id          BIGINT,
    asset_ids           BIGINT[] NOT NULL DEFAULT '{}',
    artifact_asset_id   BIGINT REFERENCES shared_assets(id) ON DELETE SET NULL,
    artifact_version    INTEGER NOT NULL DEFAULT 0,
    last_verified_at    TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

PoC 元数据不复制文件内容，执行文件由 `shared_assets` 或任务归档保存。这样既可按
产品/组件检索，也可按版本复现。

现有 `vuln_pocs` 继续保存 NVD/GHSA 等公开 PoC 链接，不替换。内部任务沉淀使用
`poc_records`，检索页可统一展示两类来源：

- `source=public`：公开漏洞情报和外部 PoC 链接。
- `source=internal`：本系统任务验证过的 PoC、利用脚本和报告。

`poc_records` 是可重建的检索读模型，不是第三套权威事实源：

- Finding 仍是漏洞结论的权威来源。
- 探索图仍是任务血缘和事实的权威来源。
- 资产图仍是目标、产品、组件和版本识别的权威来源。
- 共享资产版本仍是 PoC 文件内容的权威来源。
- `poc_records` 只组合这些来源，删除后必须能从权威数据重建。

### 8.3 新建任务的历史关联

现有 `source_task_ids` 已经支持直接、只读继承历史任务，并限制最多 8 个直接来源。
该机制适合“同一目标继续测试”和“后续测试依赖前序结果”的场景，不应重复设计。

在此基础上增加创建任务时的推荐：

1. 从任务描述、目标 URL、域名、IP、公司、产品和组件中提取检索键。
2. 查询相同目标、相同产品/组件、相同 CVE/CWE、匹配 PoC 的历史任务。
3. 在新建任务表单中展示候选任务、命中原因、置信度和最近验证时间。
4. 由操作员或主 Agent 确认是否加入 `source_task_ids`。
5. 关联后只读继承任务事实、finding、终端 worker 结果和历史 PoC 引用。
6. 不自动复制历史任务的运行目录、凭据、流量和临时文件。

建议扩展 `task_relations`：

```sql
ALTER TABLE task_relations
    ADD COLUMN relation_type TEXT NOT NULL DEFAULT 'related',
    ADD COLUMN reason        TEXT NOT NULL DEFAULT '',
    ADD COLUMN confidence    REAL NOT NULL DEFAULT 1.0,
    ADD COLUMN created_by    TEXT NOT NULL DEFAULT 'manual';
```

`relation_type` 可取：

- `same_target`
- `same_product`
- `same_component`
- `same_ctf_series`
- `exploit_dependency`
- `retest`
- `manual`

任务关联是上下文关系，不是 PoC 存储。PoC 目录负责跨任务检索，任务关联负责把检索结果
带入当前任务的只读上下文。

### 8.4 推荐组合

对于同一目标的后续测试，优先使用任务关联：

- 直接带出历史事实、漏洞、验证结果和 PoC 引用。
- 避免重复指纹识别、登录分析和已确认漏洞。
- 保留历史任务只读语义和来源追踪。

对于不同目标上的相同产品/组件，优先使用 PoC 目录和漏洞情报：

- 按产品、组件、版本和指纹检索。
- 匹配后按需 materialize 可执行 PoC。
- 每次复用都要记录验证状态，避免把历史有效误认为当前有效。

推荐同时建设两者，但按场景分流：

- 相同目标或直接依赖：优先推荐关联任务。
- 相同产品/组件/版本但不同目标：优先检索内部 PoC 目录。
- 只知道 CVE/组件且没有内部验证：检索公开漏洞情报。
- 新建任务时：先推荐关联任务。
- 测试过程中：检索 PoC 目录。
- 任务收口时：把已验证 PoC 自动生成候选记录。
- 人工审核后：发布为共享 PoC，并关联 finding、资产和任务。

## 9. 共享资产首批迁移

### 9.1 直接发布

1. `ruishu-waf-bypass`
   - 来源：任务 4
   - 内容：服务、客户端、README、SKILL
   - 依赖：`websocket-client`
   - 目标域和启动 URL 改为环境变量
   - 不发布 JWT、Cookie、证书、runtime、报告

2. `browser-cdp-harness`
   - 来源：任务 4、20
   - 内容：CDP 连接、页面执行、Cookie/响应提取
   - 参数化 CDP 端口、目标 URL 和匹配规则

3. `sm2-crypto`
   - 来源：任务 20
   - 内容：SM2/SM3 加密
   - 移除硬编码公钥
   - 增加标准测试向量

4. `captcha-auth-harness`
   - 来源：任务 5、19、22、29
   - 内容：验证码图片处理、ddddocr 识别、表单发现、登录重试
   - 删除手机号、账号、密码、Cookie、目标地址

5. `http-desync-probe`
   - 来源：任务 6
   - 注意：`i847/sm2.py` 和 `sm4.py` 实际是 HTTP desync 脚本，文件名不可信
   - 参数化 Host、SNI、目标路径和探测类型

6. `mcp-probe`
   - 来源：任务 4
   - 内容：MCP initialize、session、tools/list、tools/call
   - 复用共享 Ruishu 客户端

### 9.2 改为引用外部工具

`jwt-test-kit` 不再共享任务 2 的 `forge_jwt.py`。改用
`E:\SecTools\JWT\jwt_tool\jwt_tool.py` 或固定版本的官方 `jwt_tool`：

- 当前本地版本：`v2.2.7`
- 许可证：GPLv3
- 依赖：`pycryptodomex`、`requests`、`termcolor`、`cprint`
- 使用隔离的 `HOME`，避免任务间密钥和日志混用
- 共享资产保留 LICENSE、版本、来源和调用示例

任务 2 的脚本只保留为任务内目标验证记录，不再作为共享工具。

### 9.3 放入 Skills 与赛题库

- 瑞数 WAF 方法论
- K8S、容器逃逸、云原生攻击方法
- OWASP 检查表与报告结构
- 完整的 CTF 赛题档案、WP、Flag、POA 和利用链

第三方上传材料和参考实现必须完成许可证与来源审查后再发布。

### 9.4 不进入通用共享空间

- 未经过 PoC/CTF 档案流程处理的 JWT、Cookie、Session、密码和私钥。
- 浏览器 profile。
- 普通任务的未归档源码快照、APK、JAR、二进制和模型权重。
- 普通任务的未归档上传附件、原始流量和临时响应。
- `node_modules`、虚拟环境本体、编译缓存。

以下内容可以进入对应专用空间，但不应混入通用脚本库：

- 真实目标 PoC、WebShell、反弹 Shell 和利用脚本进入 PoC 目录。
- CTF 的 Flag、POA、附件、源码、流量、完整 WP 和利用方式进入赛题档案。
- 目标报告和漏洞利用方式进入任务归档或 PoC 记录，并保留授权和来源信息。

## 10. 实施阶段

### 阶段 0：兼容层与运行时医生

- 实现运行时解析器和 `runtime doctor`。
- 检测 `GHOUL_PYTHON` 是否存在。
- 不存在时允许回退到系统 Python。
- 修复提示词，不再宣称共享运行时一定可用。
- 增加单元测试，覆盖 Linux/Windows 路径和无 venv 场景。

### 阶段 1：uv 与共享 venv 生命周期

- 在工具目录增加 `uv`，并设置共享 uv 缓存和 Python 安装目录。
- 将 `ensureVenv` 从 `python -m venv` 改为 `uv venv`。
- 支持从 uv Python 或系统 Python 创建 venv。
- 首次使用时自动创建空 venv。
- 使用 `uv pip install`、`uv pip sync`、`uv pip check` 和 `uv lock`。
- 增加修复、重建、冻结和烟雾测试。
- 增加 `shared_package_install` Agent 工具。
- 增加共享安装失败后的系统 Python 安装回退。

### 阶段 2：mise 非 Python 语言集成

- 在工具目录增加 `mise`。
- 增加共享 mise 目录和环境变量。
- 支持 `mise install`、`mise exec`、版本绑定和健康检查。
- 支持 Java、Node.js、Go 等非 Python 语言白名单。
- `mise` 可用于安装 `uv`，Python 本身仍由 `uv` 管理。

### 阶段 3：Agent 工具与权限

- 只新增 `runtime_status`、`runtime_ensure`、`knowledge_search` 三个 CoreTool。
- `runtime_ensure` 内部完成 uv、venv、包安装、系统 Python 回退和 mise 安装。
- PoC materialize 复用现有 `shared_materialize`。
- 任务关联推荐进入管理 API 和新建任务界面，不增加 Agent 工具。
- 增加审计日志、易失性提示和失败处理。

### 阶段 4：PoC、赛题与任务关联

- 新增 `poc_records` 和 `task_relations` 扩展。
- 任务收口时自动生成 PoC 草稿。
- 新增完整 CTF 赛题档案，不脱敏 Flag、POA 和利用链。
- 新建任务时基于目标、产品或组件推荐历史任务。
- 支持只读关联、PoC materialize 和重新验证。

### 阶段 5：界面与迁移

- 增加运行时页签和 venv 管理。
- 增加 PoC 和赛题库页签。
- 迁移首批共享资产。
- 将任务 20、21 的 Ruishu 副本标记为 deprecated。
- 将任务 2 JWT 脚本标记为目标记录。

### 阶段 6：验收与清理

- 完成任务 20 瑞数服务回归。
- 验证容器重建后 uv Python、共享 venv 和 mise 工具仍可用。
- 验证共享运行时损坏时自动回退。
- 验证共享安装失败时系统 Python 安装回退可用且可审计。
- 清理重复副本和敏感产物。

## 11. 验收标准

### 11.1 基础运行时

- 全新环境没有共享 venv 时，Agent 仍可调用系统 Python。
- `runtime_status` 明确返回 `source=system` 和告警原因。
- `uv` 可发现 uv 管理的 Python 和系统 Python。
- 系统 Python 可通过 `uv venv --python` 创建共享 venv。
- venv 创建后 `GHOUL_PYTHON` 指向实际存在的解释器。

### 11.2 Python 包

- Agent 可通过受控工具安装 `websocket-client`。
- 共享安装使用 `uv pip install --python <venv-python>`。
- 共享安装成功时不修改系统 Python。
- 共享安装失败且满足回退条件时，允许安装到系统 Python。
- `uv pip install --system --python <interpreter>` 和
  `python3 -m pip install --break-system-packages` 两条回退命令均可审计。
- 系统安装记录解释器、版本、包规格和 `ephemeral` 标记。
- 安装完成后 `import websocket` 成功。
- `uv.lock` 或 `requirements-freeze.txt` 正确更新。
- 共享安装的包在容器重建后仍可导入。
- 系统安装的包在容器重建后允许丢失，但必须可追溯。

### 11.3 uv

- 可通过 `uv python install 3.12` 安装 Python。
- 可通过 `uv python find` 解析实际解释器。
- 可通过 `uv venv` 创建、重建和清除 venv。
- 可通过 `uv pip check` 检查依赖一致性。
- uv 不可用时回退系统 Python。

### 11.4 mise

- 可通过 mise 安装 Java 21。
- 任务可绑定特定版本。
- `mise exec -- java -version` 返回正确版本。
- mise 不可用时回退系统运行时并记录告警。

### 11.5 共享空间故障

- venv 路径不存在时，任务不因 `GHOUL_PYTHON` 缺失而整体阻塞。
- venv 损坏时，运行时医生给出 `broken_runtime` 和修复建议。
- 共享资产损坏不影响系统运行时调用。
- 共享包安装失败时，系统 Python 安装回退不会绕过范围、Guard 和代理。
- 所有回退事件可审计。

### 11.6 任务 20

- 使用共享 `ruishu-waf-bypass` 启动服务。
- 优先使用 uv 管理并安装 `websocket-client` 到共享 venv。
- 共享安装失败时才允许系统 Python 安装回退。
- Chromium 路径自动发现。
- `/health` 返回 `ok:true`。
- 不再创建任务级 `websocket.py` shim。

### 11.7 PoC 与任务关联

- 同一目标的新任务能推荐历史任务，并说明是域名、产品或组件命中。
- 关联任务只读，不复制凭据和临时文件。
- PoC 能按产品、组件、版本和 CVE/CWE 检索。
- PoC 记录包含来源任务、finding、验证状态和共享资产版本。
- 复用 PoC 后可重新验证并更新状态。

### 11.8 CTF 赛题档案

- 完整报告包含题目、Flag、POA、利用链、PoC 和附件。
- CTF 内容不脱敏。
- 可跨任务检索赛事、题目和目标。
- CTF 档案与通用脚本库隔离，不污染普通目标测试。

## 12. 风险与控制

| 风险 | 控制 |
|---|---|
| 系统 Python 版本漂移 | 记录基础解释器版本，venv 健康检查，必要时用 uv 重建 |
| uv Python 下载失败 | 安装代理、镜像、超时、重试、系统 Python 回退 |
| mise 下载失败 | 安装代理、镜像、超时、重试、系统回退 |
| 任意插件执行代码 | 仅允许官方白名单插件和固定版本 |
| Agent 污染系统 Python | 仅共享安装失败后允许，包规格校验，系统安装审计和易失性标记 |
| 系统安装随容器重建丢失 | 将包清单写入任务目录，失败或重建后可重新安装 |
| 共享运行时被并发修改 | 安装任务串行化，运行时版本不可变，修复使用新版本 |
| 任务间密钥混用 | 每任务隔离 HOME、配置和日志 |
| GPL 工具混入分发 | 外部工具保留 LICENSE 和来源，不复制核心代码进闭源模块 |
| 回退绕过安全策略 | 回退只影响可执行路径，不绕过 Guard、代理、超时和范围约束 |
| PoC 历史有效但当前失效 | 记录版本指纹、最近验证时间和 stale 状态，复用后默认复验 |
| 跨目标误用 PoC | 仅在授权范围内 materialize，保留目标和产品匹配原因 |
| CTF Flag 混入普通任务 | 使用独立赛题空间和任务类型，按需检索 |

## 13. 代码触点

| 模块 | 修改内容 |
|---|---|
| `agent/runtime.go` | uv 解析、系统回退、环境注入、提示词 |
| `agent/shared_tools.go` | uv、运行时和系统包安装工具 |
| `shared/service.go` | uv/mise 多运行时目录、状态、env、健康检查 |
| `hosttools/installer.go` | uv venv、uv pip、mise 任务、运行时绑定 |
| `hosttools/catalog.go` | 增加 uv、mise、Java、常用 Python 包 |
| `server/shared_api.go` | uv Python/venv API、运行时 API、包安装 runtime_id |
| `server/server.go` | 路由注册 |
| `db/schema.sql` | runtime_environments、runtime_bindings、job/asset 扩展 |
| `db/poc.go` | PoC 记录、搜索、验证状态和共享资产关联 |
| `db/tasks.go` | task_relations 扩展和推荐关联 |
| `server/poc_api.go` | PoC、CTF 和任务关联推荐 API |
| `agent/runtime_tools.go` | runtime_status、runtime_ensure |
| `agent/knowledge_tools.go` | knowledge_search，统一 tasks/poc/ctf/cve |
| `host-env-shared-space.md` | 更新运行时和权限说明 |
| `web/src/app/(main)/function/shared/page.tsx` | 运行时页签和 uv venv 管理 |
| `web/src/app/(main)/function/tasks/page.tsx` | 新建任务时展示推荐关联任务 |
| `web/src/app/(main)/function/pocs/page.tsx` | PoC 与完整 CTF 赛题检索 |

## 14. Ghoul 设计意图兼容性评估

结论：**原稿按完整接口展开实施会存在设计意图偏离风险；按以下收敛约束实施则不违背。**

### 14.1 兼容的部分

- 运行时管理属于基础设施，不改变 Planner/Worker/MainAgent 分工。
- uv/mise 通过环境变量和 Bash 生效，不需要给模型增加大量工具。
- 共享资产、安装任务和运行时状态延续现有 `shared`、`hosttools` 模式。
- `source_task_ids` 已经存在，只读继承和直接来源限制符合 Ghoul 的跨任务上下文设计。
- PoC 和 CTF 可以复用任务归档、finding、shared asset 和资产图，不需要新 Agent 角色。

### 14.2 主要偏离风险

| 风险 | 如果不收敛会怎样 | 必须采取的措施 |
|---|---|---|
| Agent 工具面膨胀 | 新增十多个工具，增加 schema token、选错工具和低价值调用 | 只增加 3 个 CoreTool，其余走管理 API |
| PoC 变成第三张图 | 与 exploration/finding/assets 冲突，产生重复真值 | `poc_records` 定位为可重建索引 |
| 任务关联变成第二套规划 | 自动扩大范围、复制上下文、破坏直接来源语义 | 继续使用 `source_task_ids`，只增加推荐和命中原因 |
| CTF 数据污染普通测试 | Flag、POA 被普通任务误当目标证据 | 独立 `ctf_report` 空间和检索 scope |
| 管理 API 暴露给模型 | 每个操作都成为工具，模型承担过多运维职责 | API 与 Agent CoreTool 分层 |
| 系统 Python 安装失控 | 环境漂移、依赖冲突、容器重建丢失 | 只有共享安装失败后允许，审计并标记 ephemeral |

### 14.3 设计护栏

1. **双图仍是唯一权威**
   - Goal/Intent/Fact/Finding 写入探索图。
   - 目标/产品/组件/版本写入资产图。
   - PoC 目录只做检索和关联，不产生新的计划节点。

2. **CoreTool 数量受控**
   - 新增 CoreTool 不超过 3 个。
   - 单角色新增工具 schema 预算目标低于 2,000 estimated tokens。
   - 低频能力通过 Skill、deferred tool 或管理 API 提供。

3. **角色边界不变**
   - Planner 保持只读工具面。
   - Worker 可以执行和安装，但受 Guard、目标范围和审计约束。
   - MainAgent 仍是操舵接口，不接管 Planner 的自主规划循环。

4. **任务关联只读且有限**
   - 继续最多 8 个直接来源任务。
   - 不递归继承、不自动扩大 scope、不复制凭据和临时文件。
   - 推荐结果由用户或主 Agent 确认后写入 `task_relations`。

5. **管理面与模型面分离**
   - 安装任务队列、运行时修复、PoC 审核、CTF 归档和关系编辑属于管理 API/UI。
   - Agent 只能看到完成任务所需的最小工具。

6. **新增能力必须可降级**
   - uv/mise 不可用时回退系统运行时。
   - PoC 索引损坏时仍能直接查询 finding、shared asset 和任务归档。
   - CTF 检索不可用不影响普通渗透任务。

### 14.4 最终评价

本方案不改变 Ghoul 的核心设计：

- 双图仍是真值。
- Planner 仍是唯一自主意图生成者。
- Worker 仍以单意图闭环执行。
- MainAgent 仍是人类操舵接口。
- Skill/MCP 仍按角色和渐进式工具面加载。

方案增加的是基础设施控制面、可重建知识索引和创建任务时的关联推荐，而不是新的 Agent
角色或第三套规划图。只要实施时遵守 3 个新增 CoreTool、双图权威和 `source_task_ids`
只读继承三条护栏，就不会违背 Ghoul 的设计意图。

## 15. 最终结论

共享空间不应成为 Agent 的能力上限。正确边界是：

- 共享空间负责持久化、版本化、可审计和优先复用。
- 系统运行时负责在共享空间缺失或损坏时提供降级执行能力。
- uv 负责 Python 解释器、venv、锁文件和 Python 包。
- mise 负责 Java、Node.js、Go 等非 Python 语言工具链。
- 受控安装器负责依赖变更。
- Agent 可以执行系统运行时；共享安装失败时，也可以向系统 Python 安装包，
  但必须记录为易失环境。
- PoC 目录按目标、产品、组件、版本和漏洞编号沉淀。
- 新建任务通过 `source_task_ids` 关联同目标历史任务。
- CTF 赛题档案保留完整 Flag、POA、利用链和报告，不做脱敏。

这样既解决了任务 20 这类“共享环境未初始化导致缺库”的问题，也保留了原版 ARTEX
在环境异常时继续工作的自主性，同时把 PoC 和赛题转化为可检索、可复用的长期资产。

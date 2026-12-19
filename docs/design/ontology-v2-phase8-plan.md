# WeKnora 智能问数 V2（Phase 8：文件问数可视化统一、模型分层/精排、PII 敏感治理与可回答性预检）实施规划与任务清单

> 本文档承接 V1 蓝图 [ontology-text2sql-plan.md](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/docs/design/ontology-text2sql-plan.md)（Phase 1 ~ Phase 6 已完成）与 V2 Phase 7 蓝图 [ontology-v2-phase7-plan.md](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/docs/design/ontology-v2-phase7-plan.md)（`P7.1` ~ `P7.7` 已全部在 `main` 完成），作为 **智能问数 V2 · Phase 8** 的唯一权威执行蓝图与进度追踪文档。
>
> **核心工作流约定**：每次仅执行 **1 个小任务**（`P8.1` ~ `P8.7`），完成编码、跑通该任务规定的全部验收命令并更新本文档进度表后，**立即停下来等待人工验收**，确认通过后再继续下一个小任务。

---

## 新对话启动 Prompt 模板（复制即可使用）

```text
请先阅读 docs/design/ontology-v2-phase8-plan.md，严格遵守文档中的「全局约束」与「逐项验收工作流（SOP）」。

本次对话负责执行 Phase 8 的当前首个未完成小任务（请先检查第 3 节进度表确认任务编号，例如 P8.1），仅执行这 1 个小任务：
1. 完成该小任务的设计对齐、代码编写与对应单元测试/集成测试；
2. 运行该小任务列出的全部验收命令并确保通过；
3. 更新 docs/design/ontology-v2-phase8-plan.md 中该小任务的勾选状态（附完成日期与简要验证记录）；
4. 汇报修改文件、关键实现与命令输出摘要，然后立即停下等待我验收确认，不要自动开始下一个小任务。
```

---

## 1. V2 路线图定位与 Phase 8 范围边界

### 1.1 V2 四阶段演进全景

| 阶段 | 优先级 | 主题 | 状态 / 核心目标 |
| :--- | :--- | :--- | :--- |
| Phase 7 | P0 | 人机协同认证工作台 + 指标口径层 + 关系图谱 | 已完成（`Draft -> 人工修正 -> Certify 锁定 -> 即时生效` 闭环、`ont_sql_attributes` 与 ECharts 关系图谱） |
| **Phase 8（本文档范围）** | **P0 / P1** | **文件问数可视化统一 + 模型分层/精排 + PII 治理 + 可回答性预检** | **打通 `data_analysis.go` 图表卡片闭环、支持 `fast_chat_model_id` / `rerank_model_id`、落地四道 PII 防线与 `check_answerable` 预检** |
| Phase 9（后续） | P1 | 数仓方言扩展 + 定时同步 + 历史 SQL 挖掘 | 扩展 ClickHouse / Doris / SQL Server / DuckDB 等外部连接器、Cron 定时增量编译、历史 SQL 日志挖掘候选指标与外键 |
| Phase 10（后续） | P2 | 开放生态与定量评测 | MCP Server / CLI 暴露语义层、Apache Ossie YAML 导入导出、真实 LLM 基准评测框架（对标 `auto-ontology-eval`） |

### 1.2 Phase 8 显式 Non-Goals（本阶段不做）

- 不将 DuckDB 接入多表 Ontology 外部连接器体系（归 Phase 9）；本阶段聚焦让单文件 CSV/Excel 工具 `data_analysis.go` 复用 `viz` 图表推荐引擎与前端 `OntologyQueryResult.vue` 卡片；
- 不新增 ClickHouse / Doris / SQL Server 等外部数仓连接器或定时增量编译调度器（归 Phase 9）；
- 不做历史 SQL 日志挖掘（归 Phase 9）、MCP Server / CLI 暴露或 Ossie YAML 导入导出（归 Phase 10）；
- **严禁改动 `migrations/sqlite/`**（Lite 模式继续优雅禁用 Postgres Ontology 能力；同时确保 `data_analysis.go` 在标准版与 Lite 模式下均可正常享受图表推荐与卡片渲染，不把 `data_analysis` 与 Postgres Ontology 底座强耦合）。

---

## 2. 核心架构定稿（不可违背的全局约束）

1. **安全、多租户与 Lite 模式红线**
   - `fast_chat_model_id` 与 `rerank_model_id` 在创建/更新数据库配置时，必须校验目标模型归属当前 `tenant_id` 且模型类型匹配（`fast_chat_model_id` 为对话模型，`rerank_model_id` 为 `types.ModelTypeRerank`），跨租户模型 ID 或类型不匹配一律拒绝；允许传空字符串清空绑定。
   - 新增 `check-answerable` 端点必须逐个校验 `database_ids` 归属当前 `tenant_id`（防跨租户探测，任意越权 ID 返回 `404`）；RBAC 限 `Viewer+`，挂载于 `g.apiKeyGroup(..., apiKeyFullAccess())`；Lite 模式安全返回 `types.ErrOntologyUnavailable`（HTTP 503）。
   - `data_analysis.go` 仅依赖 `internal/ontology/viz`（纯 Go/ChatModel 包，无 Postgres/pgvector 依赖）与前端 `OntologyQueryResult.vue`，确保 **SQLite Lite 模式下的 CSV/Excel 文件分析同样获得完整图表推荐与交互卡片体验**。

2. **PII 敏感治理全链路防泄漏契约（四道防线）**
   - **防线 1（编译期自动识别与样本清洗）**：Stage 2 数据画像期间对未认证（`pii_certified = FALSE`）的列执行多信号 PII 检测，默认赋策略：`secret`/`password`/`token` 默认 `block`；`phone`/`email`/`id_card`/`bank_card`/`ip_address` 默认 `mask`。`pii_certified = TRUE` 锁定人工策略，后续增量或全量重编严禁覆盖。写库前强制清洗样本：`block` 列清空 `sample_values` 与 `distinct_values`；`mask` 列仅持久化脱敏后的 `sample_values`，不落库原始 `distinct_values`。
   - **防线 2（检索与 Prompt 感知）**：[format.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/ontology/retrieval/format.go) 在表/列上下文渲染中明确标注 `[PII:<type> policy=mask|block]`，并跳过 `block` 列的样本输出，引导大模型主动避开禁查列。
   - **防线 3（执行前 AST 拦截与空值探针防护）**：`sqlguard.CheckPII` 在执行前检查整棵 AST，拦截在任意子句（`SELECT` 含 `*`/`t.*` 展开、`WHERE`、`HAVING`、`GROUP BY`、`ORDER BY`、`JOIN ON`）引用 `block` 列的查询（仅纯 `COUNT(*)` 豁免）；[empty_result.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/ontology/sqlguard/empty_result.go) 严禁对任何 `mask` 或 `block` 列执行滤值探针，防止将真实 PII Top-10 明文泄露进 LLM 上下文。
   - **防线 4（结果集血缘脱敏）**：在 `ontology_run_sql`、`ontology_submit`（进入 `viz.Planner`、会话缓存与前端卡片前）以及 `sql-attributes/validate` 的 `dry_run` 预览中，基于 `SelectItem` 输出列血缘对暴露原始/值域聚合（`MIN`/`MAX`/`STRING_AGG`/`GROUP_CONCAT` 等）的 `mask` 列执行确定性按类型掩码（如 `138****5678`、`a***@example.com`、`1101**********1234`），同时保持 `COUNT(col)` / `COUNT(DISTINCT col)` 等数值计数结果不被误掩码。

3. **模型角色分层与 Rerank 软降级契约**
   - `fast_chat_model_id` 为空时无缝回退至主 `chat_model_id`；仅用于高吞吐低复杂度批量描述任务（Stage 2 缺失列描述、Stage 3 列属性一句话描述），复杂推理任务（Term/桥表识别、语义外键仲裁、默认 Join 选择）始终使用主 `chat_model_id`。
   - `rerank_model_id` 为空时完全跳过精排，保持 V1 行为零回归；配置后复用 `internal/models/rerank.Reranker`，受独立超时保护（默认 5 秒），任何模型异常或超时必须软降级回退至向量+名称混合排序，不得中断离线编译或在线问数。

4. **可回答性预检（`check_answerable`）轻量无副作用契约**
   - 仅查询内部语义元数据表与 `ont_embeddings` 向量库，**不建立外部业务库连接、不执行外部 SQL、不启动 ReAct 循环**；
   - 默认 `use_llm = false` 提供亚秒级确定性评估，可选 `use_llm = true` 补充自然语言实体缺口说明。

5. **`data_analysis.go` 向后兼容契约**
   - 保留原有 `display_type: "data_analysis"`、`rows`、`row_count`、`query`、`session_id`、`warnings` 字段及原有文档范围鉴权/DuckDB SQL 护栏，不破坏已有调用方与历史消息渲染；
   - 通过增量扩展字段（`columns`、`sql`、`truncated`、`chart_spec`、`dialect: "duckdb"`、`database_name`、`assumptions`）接入 `OntologyQueryResult.vue`，历史会话中缺少新字段的旧消息自动优雅降级为纯数据表展示。

---

## 3. 全局进度追踪总表

| 任务 ID | 任务名称 | 状态 | 核心交付产物 |
| :--- | :--- | :--- | :--- |
| `P8.1` | Phase 8 增量迁移、模型分层与 PII 领域模型扩展 | [x] (2026-12-17: 已完成 `000141` PG 迁移、PII/模型领域扩展、仓储与严格同租户模型校验及单测，验收命令全绿) | `migrations/versioned/000141_ontology_v2_phase8.{up,down}.sql`, `types/ontology.go`, `types/interfaces/ontology.go`, `repository/ontology_catalog.go`, `service/ontology_database.go` |
| `P8.2` | PII 自动检测与脱敏引擎（Stage 2 画像与治理覆写） | [x] (2026-12-17: 已完成 `internal/ontology/pii` 多信号检测与确定性掩码、Stage 1/2 清洗、Prompt 标记与治理覆写/统计，验收命令全绿) | `internal/ontology/pii/{detector,masker,pii_test}.go`, `compiler/profile.go`, `compiler/ingest.go`, `retrieval/format.go`, `service/ontology_governance.go` |
| `P8.3` | PII 查询期强制护栏与结果血缘脱敏 | [x] (2026-12-18: 已完成 Query IR 输出列血缘与纯 COUNT 判定、双端方言 `CheckPII` 阻断与血缘脱敏（含 CTE/表显式列重命名）、`ApplyPIIMasking`、空结果探针跳过 PII 列及 `run_sql`/`submit`/`ValidateSQLAttribute` 全链路接入与测试，验收命令全绿) | `sqlguard/{ir,pg_parser,mysql_parser,pii_guard,empty_result}.go`, `agent/tools/ontology_{state,run_sql,submit}.go`, `service/ontology_governance.go` |
| `P8.4` | 编译期模型分层（`fast_chat_model_id`）与 Rerank 精排 | [x] (2026-12-18: 已完成 Stage 2/3 `fast_chat_model_id` 分层路由与回退、Stage 3 语义外键 Rerank 与问数检索期 2x 候选池 Rerank+certified 加权及 5s 超时软降级，服务/DI 透传及验收命令全绿) | `compiler/{compile,table_semantic,semantic_fk}.go`, `retrieval/search.go`, `container/container.go`, `service/agent_service.go` |
| `P8.5` | 可回答性预检引擎（`check_answerable`）、REST API 与契约 | [x] (2026-12-19: 已完成轻量可回答性预检引擎 answerable.go、默认 use_llm=false 零模型调用纯内部元数据预检（禁用 Rerank，use_llm=true 下嵌入带 2s 超时软降级）与模型调用次数单测、单库/多库 check-answerable REST API 与逐库租户校验、ontology_retrieve 零命中 unanswerable_hint 及 Swagger 契约同步，验收命令全绿) | `retrieval/answerable.go`, `service/ontology_governance.go`, `handler/ontology_governance.go`, `router/ontology.go`, `agent/tools/ontology_retrieve.go`, `docs/swagger.*` |
| `P8.6` | 文件问数（`data_analysis.go`）接入统一 `viz` 与结果卡片 | [x] (2026-12-19: 已完成 `viz.BuildChartSpecFromMapping` 导出与表格意图正则增强、`DataAnalysisTool` 有类型行查询/200 行截断/真实用户问题透传（绝不回退文档标题）/显式 `chart` 与软降级 `viz.Planner` 接入及向后兼容字段扩展、`agent_service.go` 与 `engine.go` 透传用户问题并独立挂载 `viz.Planner`（含 Lite 模式）、前端 `normalizeQueryResultData` 与统一卡片渲染及双端意图测试验证) | `agent/tools/data_analysis.go`, `service/agent_service.go`, `frontend/src/types/tool-results.ts`, `ToolResultRenderer.vue`, `AgentStreamDisplay.vue`, `ontologyQueryResultHelpers.ts` |
| `P8.7` | 前端模型/PII/预检工作台、6 语种 i18n 与全链路回归验收 | [x] (2026-12-19: 已完成前端 `fast_chat_model_id`/`rerank_model_id` 配置、PII 标签/敏感列计数/策略锁定与 Viewer 只读展示、`AnswerabilityCheckModal` 可回答性预检工作台、6 语种 i18n 同步、跨租户模型绑定拒绝与 `e2e_pii_test.go` 全链路闭环测试及全量验收命令验证) | `frontend/src/views/ontology/{DatabaseFormModal,OntologyDetail}.vue`, `TableColumnEditorDrawer.vue`, `AnswerabilityCheckModal.vue`, `i18n/locales/*`, 全链路安全与回归测试 |

---

## 4. 细粒度任务拆解（`P8.1` ~ `P8.7`）

---

### `P8.1` Phase 8 增量迁移、模型分层与 PII 领域模型扩展

- **前置依赖**：Phase 7 完成（确认 `migrations/versioned/` 最新编号为 `000140`）。
- **目标与涉及文件**：
  - 新增 `migrations/versioned/000141_ontology_v2_phase8.up.sql` 与 `migrations/versioned/000141_ontology_v2_phase8.down.sql`；
  - 修改 `internal/types/ontology.go` 与 `internal/types/ontology_test.go`；
  - 修改 `internal/types/interfaces/ontology.go`；
  - 修改 `internal/application/repository/ontology_catalog.go` 与 `internal/application/repository/ontology_repository_test.go`；
  - 修改 `internal/application/service/ontology_database.go` 与 `internal/application/service/ontology_database_test.go`。
- **关键设计、接口契约与坑点**：
  - **PostgreSQL 迁移 `000141_ontology_v2_phase8.up.sql`**：
    - `ALTER TABLE ont_databases ADD COLUMN IF NOT EXISTS fast_chat_model_id VARCHAR(36) NOT NULL DEFAULT '';`
    - `ALTER TABLE ont_databases ADD COLUMN IF NOT EXISTS rerank_model_id VARCHAR(36) NOT NULL DEFAULT '';`
    - `ALTER TABLE ont_columns ADD COLUMN IF NOT EXISTS pii_type VARCHAR(32) NOT NULL DEFAULT '';`
    - `ALTER TABLE ont_columns ADD COLUMN IF NOT EXISTS pii_policy VARCHAR(16) NOT NULL DEFAULT '';`
    - `ALTER TABLE ont_columns ADD COLUMN IF NOT EXISTS pii_certified BOOLEAN NOT NULL DEFAULT FALSE;`
    - `CREATE INDEX IF NOT EXISTS idx_ont_columns_db_pii ON ont_columns (tenant_id, database_id, pii_policy) WHERE pii_type <> '' OR pii_policy <> '';`
    - `000141_ontology_v2_phase8.down.sql` 对称回滚索引与列；**严禁改动 `migrations/sqlite/`**。
  - **领域常量、哨兵错误与结构体（`internal/types/ontology.go`）**：
    - 定义 PII 类型常量：`OntologyPIITypeNone = ""`、`OntologyPIITypePhone = "phone"`、`OntologyPIITypeEmail = "email"`、`OntologyPIITypeIDCard = "id_card"`、`OntologyPIITypeBankCard = "bank_card"`、`OntologyPIITypeIPAddress = "ip_address"`、`OntologyPIITypeSecret = "secret"`、`OntologyPIITypeCustom = "custom"`；
    - 定义 PII 策略常量：`OntologyPIIPolicyAllow = "allow"`、`OntologyPIIPolicyMask = "mask"`、`OntologyPIIPolicyBlock = "block"`（空字符串等效于 `allow`）；
    - 提供 `IsValidOntologyPIIType`、`IsValidOntologyPIIPolicy` 及默认策略映射 `DefaultPIIPolicyForType`；
    - 新增哨兵错误 `ErrOntologyPIIBlocked`；
    - `OntologyDatabase` 新增 `FastChatModelID`、`RerankModelID`；`OntologyColumn` 新增 `PIIType`、`PIIPolicy`、`PIICertified`。
  - **数据库服务与多模型校验（`ontology_database.go`）**：
    - `OntologyDatabaseCreateInput`、`OntologyDatabaseUpdateInput`、`OntologyDatabaseDTO` 同步增加 `fast_chat_model_id` 与 `rerank_model_id`；
    - `validateModels` 扩展校验：`fast_chat_model_id` 非空时须属于当前 `tenantID` 且为对话模型；`rerank_model_id` 非空时须属于当前 `tenantID` 且 `model.Type == types.ModelTypeRerank`。
  - **仓储持久化保护（`ontology_catalog.go`）**：
    - `UpdateColumnProfile` 仅在列未认证（`pii_certified = FALSE`）或未传人工覆写时更新 `pii_type` / `pii_policy`；
    - `UpdateColumnGovernance` 扩展支持更新 `pii_type` / `pii_policy` / `pii_certified`。
- **独立验收标准与验证命令**：
  - `go test -count=1 -v ./internal/database/...`（含 `TestMigrationDirectoriesLoad` 与 `TestSQLiteMigrationsExcludeOntologyTables`）；
  - `go test -count=1 -v ./internal/types/...`；
  - `go test -count=1 -v ./internal/application/repository/... -run Ontology`；
  - `go test -count=1 -v ./internal/application/service/... -run OntologyDatabase`。

---

### `P8.2` PII 自动检测与脱敏引擎（Stage 2 画像与治理覆写）

- **前置依赖**：`P8.1`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/pii/detector.go`、`internal/ontology/pii/masker.go`、`internal/ontology/pii/pii_test.go`；
  - 修改 `internal/ontology/compiler/profile.go` 与 `internal/ontology/compiler/profile_test.go`；
  - 修改 `internal/ontology/compiler/ingest.go` 与 `internal/ontology/compiler/ingest_test.go`；
  - 修改 `internal/ontology/retrieval/format.go` 与 `internal/ontology/retrieval/join_graph_test.go`（或新增格式测试）；
  - 修改 `internal/types/interfaces/ontology.go` 与 `internal/application/service/ontology_governance.go`（及对应单测）。
- **关键设计、接口契约与坑点**：
  - **多信号高精度 PII 检测器（`detector.go`）**：
    - 结合列名特征词与抽样非空值校验：
      - `id_card`：18 位身份证号正则 + MOD-11-2 校验位验证；
      - `bank_card`：16 ~ 19 位银行卡号 + Luhn 校验（配合列名提示，避免误判普通订单流水号）；
      - `phone`：中国大陆 11 位手机号 / E.164 国际格式 + 列名/数值命中率门槛（>= 60% 非空样本命中或列名强命中 + 样本确认）；
      - `email`：标准邮箱格式 >= 60% 非空样本命中；
      - `ip_address`：IPv4/IPv6 格式（需列名辅助提示防版本号误判）；
      - `secret`：高置信度列名启发式（`password`、`passwd`、`pwd`、`secret`、`api_key`、`access_token`、`private_key`、`salt` 等），默认策略 `block`。
    - 返回 `DetectResult{PIIType, Policy, Confidence, MatchedBy}`。
  - **确定性掩码器（`masker.go`）**：
    - 实现 `MaskValue(piiType string, raw any) any` 与 `MaskSampleValues(piiType string, samples []any) []any`；
    - 保留基本可读格式且不泄露核心身份信息：`phone` -> `138****5678`、`email` -> `a***@example.com`、`id_card` -> `1101**********1234`、`bank_card` -> `6222********1234`、`ip_address` -> `192.168.*.*`、`custom` -> 首尾各留 1 位（过短则全 `*`）、`secret`/`block` -> `"[REDACTED]"`；
    - 使用 rune 切片操作确保中文与多字节 UTF-8 字符安全截断，不产生乱码。
  - **Stage 1/2 集成与样本清洗（`ingest.go` + `profile.go`）**：
    - `IngestCatalog` 差分同步物理列时保留既有 `PIIType` / `PIIPolicy` / `PIICertified`；
    - `ProfileTable` 在 `!col.PIICertified` 时运行 `pii.DetectColumn`，写入建议 `PIIType` 与 `PIIPolicy`；若生效策略为 `block`，强制清空 `SampleValues` 与 `DistinctValues`；若策略为 `mask`，仅保存掩码后的 `SampleValues` 并置空 `DistinctValues`（防止高基数或键值枚举残留明文）。
  - **Prompt 渲染与治理同步（`format.go` + `ontology_governance.go`）**：
    - `format.go` 在列清单中追加 `[PII:<type> policy=mask|block]` 标记，且当 `policy == block` 时不输出任何样本值；
    - `OntologyColumnUpdateInput` 新增 `PIIType`、`PIIPolicy`、`PIICertified`；当管理员将列策略升级为 `mask` 或 `block` 时，服务端立即清洗该列已落库的 `sample_values` / `distinct_values`，并在 `OntologyGraphDTO.Stats` 补充 `pii_columns_count`。
- **独立验收标准与验证命令**：
  - `go test -count=1 -v ./internal/ontology/pii/...`；
  - `go test -count=1 -v ./internal/ontology/compiler/...`；
  - `go test -count=1 -v ./internal/ontology/retrieval/...`；
  - `go test -count=1 -v ./internal/application/service/... -run "OntologyGovernance|Ontology"`。

---

### `P8.3` PII 查询期强制护栏与结果血缘脱敏

- **前置依赖**：`P8.2`。
- **目标与涉及文件**：
  - 修改 `internal/ontology/sqlguard/ir.go`、`pg_parser.go`、`mysql_parser.go`、`empty_result.go`；
  - 新增 `internal/ontology/sqlguard/pii_guard.go` 与 `internal/ontology/sqlguard/pii_guard_test.go`；
  - 修改 `internal/ontology/sqlguard/empty_result_test.go`；
  - 修改 `internal/agent/tools/ontology_state.go`、`ontology_run_sql.go`、`ontology_submit.go`、`ontology_tools_test.go`；
  - 修改 `internal/application/service/ontology_governance.go` 与 `internal/application/service/ontology_sql_attribute_test.go`。
- **关键设计、接口契约与坑点**：
  - **输出列血缘扩展（`ir.go` + 双端 AST 解析器）**：
    - `SelectItem` 新增 `ReferencedColumns []ColumnRef` 与 `IsCountAggregate bool`；
    - 在 `pg_parser.go` 与 `mysql_parser.go` 中为 `SELECT` 投影列表补齐嵌套表达式列引用抽取（如 `COALESCE(u.phone, '') AS contact`、`LOWER(u.email)`、`CASE WHEN ... THEN u.id_card END`），并准确标记纯 `COUNT(...)` / `COUNT(DISTINCT ...)` 聚合项。
  - **PII 护栏核心逻辑（`pii_guard.go`）**：
    - 定义 `PIIPolicyInfo{PIIType, Policy}` 与 `PIIPolicyLookup` 接口（以及 `StaticPIIPolicies` 测试实现）；
    - `CheckPII(parsed *ParsedQuery, catalog Catalog, policies PIIPolicyLookup) PIIResult`：
      - **阻断检查（`block`）**：遍历全部 `SelectScope`，凡在 `SELECT`（含 `SELECT *` / `t.*` 展开物理列）、`WHERE`、`JOIN ON`、`GROUP BY`、`HAVING`、`ORDER BY`、`FILTER` 引用 `policy == block` 的列，直接拒绝并给出友好报错（引导移除敏感列或改写查询；仅纯 `COUNT(*)` 放行）；
      - **输出列脱敏映射（`mask`）**：沿 CTE / 派生子查询向上传播输出列血缘，构建输出列名（`Alias` 或物理列名）到 `piiType` 的映射；`IsCountAggregate == true` 的计数结果豁免脱敏，而 `MIN`/`MAX`/`STRING_AGG`/`GROUP_CONCAT` 等会暴露原值的聚合必须继续脱敏；若输出列在同查询中有同名重名列，按 `ExecuteReadOnly` 去重逻辑对齐列名。
    - `ApplyPIIMasking(res *connector.QueryResult, maskMap map[string]string) (*connector.QueryResult, []string)`：返回脱敏后的副本及被脱敏的列名列表，不原地篡改入参指针。
  - **空值探针防护（`empty_result.go`）**：
    - 为 `ProbeEmptyResult`（或新增 `EmptyResultOptions`）注入可选 `PIIPolicyLookup`；遇到命中 `mask` 或 `block` 的谓词列直接跳过探针（不查询 `MIN`/`MAX`/Top-10 样本），杜绝探针反向泄露 PII 明文。
  - **全链路接入**：
    - `OntologyTurnState` 按库缓存 `PIIPolicyLookup`；
    - `ontology_run_sql` 与 `ontology_submit` 在 `validateSQLBeforeExec` 后立即执行 `CheckPII`，执行返回后立即调用 `ApplyPIIMasking`（**在写入缓存、传给 `viz.Planner` 与组装前端 `ToolResult` 之前**）；若发生脱敏，在 `ontology_submit` 的 `assumptions` 追加说明；
    - `OntologyGovernanceService.ValidateSQLAttribute` 同样执行 `CheckPII` 拦截 `block` 列并对 `dry_run` 预览行脱敏。
- **独立验收标准与验证命令**：
  - `go test -count=1 -v ./internal/ontology/sqlguard/...`；
  - `go test -count=1 -v ./internal/agent/tools/... -run "Ontology|ToolPolicy"`；
  - `go test -count=1 -v ./internal/application/service/... -run "OntologySQLAttribute|OntologyGovernance|Ontology"`。

---

### `P8.4` 编译期模型分层（`fast_chat_model_id`）与 Rerank 精排

- **前置依赖**：`P8.1`。
- **目标与涉及文件**：
  - 修改 `internal/ontology/compiler/compile.go`、`table_semantic.go`、`semantic_fk.go` 及对应 `*_test.go`；
  - 修改 `internal/ontology/retrieval/search.go` 与 `internal/ontology/retrieval/search_test.go`；
  - 修改 `internal/application/service/ontology_compile.go`、`internal/application/service/agent_service.go`、`internal/container/container.go`。
- **关键设计、接口契约与坑点**：
  - **编译器模型分层与 Rerank 接入（`internal/ontology/compiler/`）**：
    - 定义 `RerankModelLoader` 接口（`GetRerankModel(ctx context.Context, modelID string) (rerank.Reranker, error)`，由 `interfaces.ModelService` 满足）；
    - `CompileDeps` 增加 `RerankLoader RerankModelLoader`；
    - 编译入口同时解析主对话模型（`db.ChatModelID`）与轻量对话模型（`db.FastChatModelID`，为空或加载失败时静默回退主对话模型）：
      - 轻量任务（Stage 2 缺失列一句话描述、Stage 3 列属性一句话描述）优先使用 `fastChatModel`；
      - 复杂推理任务（Term 与桥表判定、语义外键目标列仲裁、默认 Join 选择）保持使用主 `chatModel`。
    - 当 `db.RerankModelID != ""` 且 `deps.RerankLoader != nil` 时：
      - Stage 3 语义外键候选召回（`semantic_fk.go`）在向量召回候选集上调用 Reranker（带 5s 超时保护）重排候选目标列/属性，提高无外键库隐式关联命中率；
      - 任何 Rerank 错误或超时软降级回退至原向量分排序，在编译 `stats` 记录 `fast_chat_model_used` 与 `rerank_applied`。
  - **问数检索期 Rerank 精排（`internal/ontology/retrieval/search.go`）**：
    - `Searcher` 新增可选 `RerankLoader` 依赖；从 `ont_databases` 加载库配置的 `rerank_model_id`；
    - 对配置的库，在混合召回阶段按 `2x` 候选池取回 `Term` / `ColumnAttribute` / `SQLAttribute`（或合并后的表/术语候选项），使用 Reranker 按用户 `query` 计算相关性分数并叠加既有 `certified` 优先加权后截断至目标 `TopK`；
    - `rerank_model_id == ""` 时零额外开销，直接走 V1 混合召回；Reranker 失败/超时软降级不报错。
- **独立验收标准与验证命令**：
  - `go test -count=1 -v ./internal/ontology/compiler/...`；
  - `go test -count=1 -v ./internal/ontology/retrieval/...`；
  - `go test -count=1 -v ./internal/application/service/... -run "OntologyCompile|Ontology"`；
  - `go test -count=1 -v ./internal/container/...`。

---

### `P8.5` 可回答性预检引擎（`check_answerable`）、REST API 与契约

- **前置依赖**：`P8.3`、`P8.4`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/retrieval/answerable.go` 与 `internal/ontology/retrieval/answerable_test.go`；
  - 修改 `internal/types/interfaces/ontology.go`；
  - 修改 `internal/application/service/ontology_governance.go`（及对应单测）；
  - 修改 `internal/handler/ontology_governance.go`（及 `ontology_test.go`、`ontology_governance_security_test.go`）；
  - 修改 `internal/router/ontology.go` 与 `internal/router/ontology_test.go`；
  - 修改 `internal/agent/tools/ontology_retrieve.go`（及 `ontology_tools_test.go`）；
  - 更新 `docs/swagger.json`、`docs/swagger.yaml`、`docs/docs.go`、`docs/swagger_contract_test.go`。
- **关键设计、接口契约与坑点**：
  - **轻量预检引擎（`answerable.go`）**：
    - 输入 `CheckAnswerableRequest{TenantID, DatabaseIDs, Question, UseLLM}`；
    - 执行流程（全内部查询，零外部业务库连接）：
      1. 检查目标数据库是否存在且已完成至少一次有效编译（存在已入库表/术语，否则直接给出未编译提示）；
      2. 复用 `Searcher` 检索命中的 `Terms`、`ColumnAttributes`、`SQLAttributes`、`Tables`、`Columns`；
      3. 基于命中分数、已认证对象占比与 `JoinGraph` 连通性（多表是否可通过非拒绝语义外键连通）计算综合覆盖度与 `Status`（`answerable` / `partial` / `unanswerable`）及 `Confidence`（0~1）；
      4. 检查高频命中列是否被标记为 `pii_policy = block`，若核心条件/目标列全部被阻断则提示 `unanswerable`（原因明确指向敏感列策略限制）；
      5. 若 `UseLLM == true` 且存在 ChatModelLoader，则做单次轻量总结生成友好中文/双语缺口解释（失败软降级回确定性 `Reason`）。
  - **REST API 与权限契约**：
    - `POST /api/v1/ontology/databases/:id/check-answerable`（`Viewer+`，`apiKeyFullAccess()`）：单库预检；
    - `POST /api/v1/ontology/check-answerable`（`Viewer+`，`apiKeyFullAccess()`）：多库联合预检（请求体传 `database_ids` 与 `question`，服务端逐库校验 `tenant_id` 归属，任意不存在或跨租户库 ID 返回 `404`）；
    - 在 `ontology_retrieve.go` 中：当问题命中数为 0 且无候选表时，在返回文本附带明确的 `unanswerable_hint`，引导 Agent 礼貌告知数据覆盖范围不足，避免空转耗尽 ReAct 步数。
  - **Swagger 同步**：运行 `make docs` 并扩展 `docs/swagger_contract_test.go` 校验新增端点 `401/403/404/503` 契约。
- **独立验收标准与验证命令**：
  - `make docs`；
  - `go test -count=1 -v ./docs/...`；
  - `go test -count=1 -v ./internal/ontology/retrieval/...`；
  - `go test -count=1 -v ./internal/agent/tools/... -run Ontology`；
  - `go test -count=1 -v ./internal/handler/... -run Ontology && go test -count=1 -v ./internal/router/...`。

---

### `P8.6` 文件问数（`data_analysis.go`）接入统一 `viz` 与结果卡片

- **前置依赖**：无强阻塞（可基于 V1 `internal/ontology/viz` 与 `OntologyQueryResult.vue` 独立推进，建议按序在 `P8.5` 后实施）。
- **目标与涉及文件**：
  - 修改 `internal/agent/tools/data_analysis.go`，新增 `internal/agent/tools/data_analysis_viz_test.go`（或扩展既有测试）；
  - 修改 `internal/application/service/agent_service.go`（为 `NewDataAnalysisTool` 注入 `viz.Planner`）；
  - 修改 `frontend/src/types/tool-results.ts`；
  - 修改 `frontend/src/views/chat/components/tool-results/ontologyQueryResultHelpers.ts` 与 `ontologyQueryResultHelpers.test.ts`；
  - 修改 `frontend/src/views/chat/components/ToolResultRenderer.vue` 与 `frontend/src/views/chat/components/AgentStreamDisplay.vue`。
- **关键设计、接口契约与坑点**：
  - **后端 `DataAnalysisTool` 升级（保持向后兼容与 Lite 可用）**：
    - `DataAnalysisInput` 增加可选字段 `Chart *viz.ChartMapping`（`json:"chart,omitempty"`），并在工具描述中提示可按需传 `chart` 列映射；
    - 保留 DuckDB 单表 `"dataset"`、`WithSearchTargets` 范围鉴权、`validateDataAnalysisSQL`、`reconcileSQLColumnsWithSchema` 与原有文本 `Output` 格式化；
    - 新增/扩展有类型查询执行辅助函数，同步返回有序 `columns []string` 与原生 JSON 类型 `rows []map[string]any`（兼容整数/浮点/布尔/字符串/`[]byte`），以便 `viz.Planner` 准确识别数值列与维度列；
    - 结果行数上限截断（例如 UI 卡片保留最多 `200` 行并设置 `truncated = true`）；
    - 若传入 `input.Chart` 且非空，直接调用 `viz.BuildChartSpecFromMapping`；否则若注入了 `viz.Planner`，执行两步轻量图表推荐（带超时保护，失败软降级为仅表格）；
    - `ToolResult.Data` 保持 `display_type: "data_analysis"`、`rows`、`row_count`、`query`、`session_id`、`warnings`，同时补充 `columns`、`sql`、`truncated`、`chart_spec`、`dialect: "duckdb"`、`database_name`（文档标题）、`assumptions`（若存在 `warnings`）。
  - **前端统一卡片渲染与历史消息兼容**：
    - 在 `ontologyQueryResultHelpers.ts` 新增 `normalizeQueryResultData(displayType, rawData)`：统一适配 `ontology_query_result` 与 `data_analysis`（包含旧版仅含 `{rows, query}` 的持久化历史消息——自动推导 `columns` 并映射 `sql = query`）；
    - `ToolResultRenderer.vue` 将 `displayType === 'data_analysis'` 交由异步加载的 `OntologyQueryResult` 渲染（复用 KPI 卡片、ECharts 图表、分页数据表、防公式注入 UTF-8 BOM CSV 导出与可折叠 SQL 面板）；
    - `AgentStreamDisplay.vue` 同步支持将成功完成的 `data_analysis` 结果卡片固定展示在最终回答下方（遵循既有 `ontology_query_result` 展示与去重规则，确保原有 `AgentStreamDisplay` 相关测试不退化）。
- **独立验收标准与验证命令**：
  - `go test -count=1 -v ./internal/agent/tools/... -run DataAnalysis`；
  - `go test -count=1 -v ./internal/application/service/... -run "Agent|DataAnalysis"`；
  - `cd frontend && pnpm type-check`；
  - `cd frontend && pnpm test src/views/chat/components/tool-results/ontologyQueryResultHelpers.test.ts`；
  - `cd frontend && pnpm build`。

---

### `P8.7` 前端模型/PII/预检工作台、6 语种 i18n 与全链路回归验收

- **前置依赖**：`P8.1` ~ `P8.6` 全部完成。
- **目标与涉及文件**：
  - 修改 `frontend/src/types/ontology.ts` 与 `frontend/src/api/ontology/index.ts`；
  - 修改 `frontend/src/views/ontology/DatabaseFormModal.vue`；
  - 修改 `frontend/src/views/ontology/OntologyDetail.vue` 与 `frontend/src/views/ontology/components/TableColumnEditorDrawer.vue`（及可选抽离的 `AnswerabilityCheckModal.vue`）；
  - 修改 `frontend/src/views/ontology/ontologyState.ts` 与 `ontologyState.test.ts`；
  - 更新 `frontend/src/i18n/locales/{zh-CN,en-US,zh-TW,ja-JP,ko-KR,ru-RU}/...`（补齐 Phase 8 全部 6 语种文案，严禁使用 emoji）；
  - 新增/扩展后端端到端与安全回归测试：
    - `internal/handler/ontology_governance_security_test.go`（覆盖跨租户模型绑定拒绝、跨租户 `check-answerable` 404）
    - `internal/ontology/e2e_pii_test.go`（覆盖 `block` 列编译不留样本+查询拦截、`mask` 列脱敏输出+跳过空值探针+不脱敏 `COUNT`、人工 `pii_certified` 重编保留、Rerank 软降级及 `check_answerable` 预检全闭环）。
- **关键设计、接口契约与坑点**：
  - **前端表单与工作台扩展**：
    - `DatabaseFormModal.vue` 增加「轻量对话模型（可选）」与「精排 Rerank 模型（可选）」下拉选择（按模型类型过滤，支持清空回退默认）；
    - `OntologyDetail.vue` 列明细表新增 PII 标签列（区分 `Mask` / `Block` 与 `pii_type`），治理统计条增加「敏感列（PII）」计数；
    - `TableColumnEditorDrawer.vue` 为 Admin 提供 `pii_type`、`pii_policy`、`pii_certified` 编辑与锁定控件；`!canManage` 的 Viewer 仅展示只读 PII 徽章；
    - `OntologyDetail.vue` 顶部提供「可回答性预检」入口（Viewer+ 可用），输入业务问题后即时调用 `POST /databases/:id/check-answerable` 展示 `answerable/partial/unanswerable` 状态、命中术语/表/指标、Join 连通性及被 PII 策略阻断的字段提示。
  - **全链路回归与基线说明**：
    - 确认所有新增测试不破坏 `migrations/sqlite/` 与 Lite 模式启动；
    - 前端单测按文件显式路径运行 `pnpm test src/views/ontology/ontologyState.test.ts src/views/ontology/ontologyGraphEcharts.test.ts src/views/chat/components/tool-results/ontologyQueryResultHelpers.test.ts`。
- **独立验收标准与验证命令**：
  - `go test -count=1 ./docs/...`；
  - `go test -count=1 ./internal/ontology/... ./internal/router/... ./internal/database/...`；
  - `go test -count=1 ./internal/handler/... -run Ontology`；
  - `go test -count=1 ./internal/application/repository/... -run Ontology && go test -count=1 ./internal/application/service/... -run "Ontology|DataAnalysis"`；
  - `go test -count=1 ./internal/agent/tools/... -run "Ontology|DataAnalysis|ToolPolicy"`；
  - `cd frontend && pnpm check-i18n && pnpm type-check && pnpm test src/views/ontology/ontologyState.test.ts src/views/ontology/ontologyGraphEcharts.test.ts src/views/chat/components/tool-results/ontologyQueryResultHelpers.test.ts && pnpm build`；
  - `git diff --check` 无空白错误与临时残留。

# WeKnora 智能问数 V2（Phase 7：人机协同认证工作台、指标口径层与实体关系图谱）实施规划与任务清单

> 本文档承接 V1 蓝图 [ontology-text2sql-plan.md](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/docs/design/ontology-text2sql-plan.md)（Phase 1 ~ Phase 6 已全部在 `main` 完成），作为 **智能问数 V2 · Phase 7** 的唯一权威执行蓝图与进度追踪文档。
>
> **核心工作流约定**：每次仅执行 **1 个小任务**（`P7.1` ~ `P7.7`），完成编码、跑通该任务规定的全部验收命令并更新本文档进度表后，**立即停下来等待人工验收**，确认通过后再继续下一个小任务。

---

## 新对话启动 Prompt 模板（复制即可使用）

```text
请先阅读 docs/design/ontology-v2-phase7-plan.md，严格遵守文档中的「全局约束」与「逐项验收工作流（SOP）」。

本次对话负责执行 Phase 7 的当前首个未完成小任务（请先检查第 3 节进度表确认任务编号，例如 P7.1），仅执行这 1 个小任务：
1. 完成该小任务的设计对齐、代码编写与对应单元测试/集成测试；
2. 运行该小任务列出的全部验收命令并确保通过；
3. 更新 docs/design/ontology-v2-phase7-plan.md 中该小任务的勾选状态（附完成日期与简要验证记录）；
4. 汇报修改文件、关键实现与命令输出摘要，然后立即停下等待我验收确认，不要自动开始下一个小任务。
```

---

## 1. V2 总体路线图定位与 Phase 7 范围边界

### 1.1 V2 四阶段演进全景

| 阶段 | 优先级 | 主题 | 核心目标 |
| :--- | :--- | :--- | :--- |
| **Phase 7（本文档范围）** | **P0** | 人机协同认证工作台 + 指标口径层 + 关系图谱 | 打通 `Draft -> 人工修正 -> Certify 锁定 -> 即时生效` 闭环，落地 `ont_sql_attributes` 标准指标层与 ER 关系图谱 |
| Phase 8（后续） | P0 / P1 | 文件问数融合 + 检索精度与 PII 合规 | `data_analysis.go` 接入 `viz` 与 `OntologyQueryResult.vue`、模型分层与 Rerank 精排、PII 自动检测脱敏、`check_answerable` 预检 |
| Phase 9（后续） | P1 | 数仓方言扩展 + 定时同步 + 历史 SQL 挖掘 | 扩展 ClickHouse / Doris / SQL Server 等连接器、Cron 定时增量编译、历史 SQL 日志挖掘候选指标与外键 |
| Phase 10（后续） | P2 | 开放生态与定量评测 | MCP Server / CLI 暴露本体工具、Apache Ossie YAML 导入导出、真实 LLM 基准评测框架（对标 `auto-ontology-eval`） |

### 1.2 Phase 7 显式 Non-Goals（本阶段不做）

- 不新增定时增量编译调度器（Phase 9）；
- 不修改 `internal/agent/tools/data_analysis.go` 或 `database_query.go`（Phase 8）；
- 不新增 ClickHouse / Doris / DuckDB 等外部数仓连接器（Phase 9）；
- 不做 PII 敏感列检测脱敏、Rerank 精排、`check_answerable` 预检（Phase 8）；
- 不改动 `mcp-server/`、`cli/` 或 Ossie YAML 导入导出（Phase 10）；
- **严禁改动 `migrations/sqlite/`**（Lite 模式继续保持零侵入与优雅禁用）。

---

## 2. 核心架构定稿（不可违背的全局约束）

1. **安全与租户隔离红线（防 IDOR 与越权）**
   - 所有新增仓储读/写方法与治理服务必须同时校验 `tenant_id` 与 URL 路径中的 `database_id` 联合归属（例如更新 `:table_id` / `:column_id` / `:term_id` / `:attr_id` / `:fk_id` / `:family_id` 时，必须验证目标对象属于当前租户且属于当前 `:id` 数据库，跨库或跨租户操作一律返回 `NotFound`）。
   - RBAC 与 API-Key 策略延续 [internal/router/ontology.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/router/ontology.go)：
     - 读接口（新增 `GET /sql-attributes`、`GET /graph`）限 `Viewer+`；
     - 所有治理写接口（编辑、认证、增删外键/表族/指标）与只读试跑接口（`POST /sql-attributes/validate`）限 `Admin+`；
     - 全部挂载在 `g.apiKeyGroup(..., apiKeyFullAccess())` 之下。
   - 严禁在治理接口返回值或错误日志中输出数据库明文/密文凭据（复用既有 `redactingConnector` 与脱敏逻辑）。

2. **Lite 模式优雅降级**
   - `migrations/sqlite/` 不新增任何 `ont_*` 表或字段；
   - 所有新增 Repository / `OntologyGovernanceService` / Handler 方法在非 PostgreSQL 环境下安全返回 `types.ErrOntologyUnavailable`（HTTP 503）；
   - 前端依赖既有 `deploymentCapabilities.ontology` 开关，Lite 模式下不暴露任何入口。

3. **防重编覆盖与认证锁定契约（关键底层改造）**
   - **`ont_semantic_fks` 增量扩展**：`source_type` 新增 `manual`（常量 `OntologyFKSourceManual = "manual"`），新增 `certified BOOLEAN NOT NULL DEFAULT FALSE`、`is_rejected BOOLEAN NOT NULL DEFAULT FALSE`。
     - 编译器 [semantic_fk.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/ontology/compiler/semantic_fk.go) 与仓储 `ReplaceSemanticFKs`：保留所有 `source_type = 'manual'`、`certified = TRUE` 与 `is_rejected = TRUE` 的既有记录；自动推断阶段跳过任何已处于 `is_rejected = TRUE` 的列对（含双向配对检查），防止人工拉黑的错误推断边在重编时“复活”。
     - 检索寻路 [join_graph.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/ontology/retrieval/join_graph.go)：彻底跳过 `is_rejected = TRUE` 的边（包括当某条物理 `declared` 外键被人工标记为 `is_rejected = TRUE` 时，必须在构图阶段屏蔽该 `declared` 边）；对 `source_type = 'manual'` 或 `certified = TRUE` 的边视为最高可信边，即使 `is_data_backed = FALSE` 也允许参与 BFS 最短 Join 寻路，且在 `edgePriority` 中优先于未认证的 `inferred` 边。
   - **`ont_term_families` 增量扩展**：新增 `certified BOOLEAN NOT NULL DEFAULT FALSE`。`ReplaceTermFamilies` 与 [term_families.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/ontology/compiler/term_families.go) 保留所有 `certified = TRUE` 的表族，自动归族算法跳过已属于已认证表族的 Term ID。
   - **`ont_terms` 与 `ont_sql_attributes` 级联保护**：[ontology_semantic.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/application/repository/ontology_semantic.go) 的 `ResetTableUncertifiedSemantics` 在清理孤儿未认证 `ont_terms` 时，必须增加保护条件：若 Term 下存在任意 `ont_sql_attributes` 或存在 `certified = TRUE` 的 `ont_column_attributes`，禁止删除该 Term 及其表绑定。
   - **Stage 3 指标向量同步**：在 [compile.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/ontology/compiler/compile.go) / `semantic_fk.go` Stage 3 尾部增加对本库所有 `ont_sql_attributes` 的向量同步与孤儿清理（写入 `OntologyObjectTypeSQLAttribute`，并调用 `DeleteByObjectTypeNotIn`），保证切换 `embedding_model_id` 后全量重编能刷新全部指标向量。

4. **单对象即时重向量化（Immediate Re-embed）与软降级**
   - 抽取共享向量文本构造函数（`internal/ontology/compiler/embed_text.go`），由编译器与 `OntologyGovernanceService` 共同调用，确保离线编译与在线人工编辑生成的检索文本格式完全一致（覆盖 `table`、`column`、`term`、`column_attribute`、`sql_attribute`）。
   - 用户编辑/认证上述对象时，先完成 PostgreSQL 事务提交，再同步调用该库绑定的 `embedding_model_id` 与 `vector.Store.UpsertBatch` 刷新单条记录；删除 `ont_sql_attributes` 时调用新增的 `vector.Store.DeleteByObjectIDs` 精准删向量。
   - **软降级约定**：若数据库记录已更新但外部 Embedding 服务短暂不可用或未配置模型，**不回滚**用户的人工编辑，记录告警日志并在响应载荷 `OntologyMutationResult` 中返回 `embedding_synced: false` 与脱敏 `embedding_warning` 字段，前端展示非阻断提示（引导稍后重试保存或运行增量编译）。

5. **标准指标口径层（`ont_sql_attributes`）校验与只读试跑策略**
   - 支持两种合法 `sql_expression` 形态：
     - **完整查询（`query`）**：只读 `SELECT` 或 `WITH ... SELECT` 语句；
     - **指标表达式（`expression`）**：聚合或标量 SQL 表达式片段（如 `SUM(amount - discount)`），服务端自动按所属 Term 关联主表包装为 `SELECT (<expr>) AS metric_value FROM <schema>.<table> LIMIT 1` 再送入 `sqlguard` 校验。
   - 保存（Create / Update）前强制通过 `sqlguard.CheckReadOnly` + `sqlguard.CheckCatalog` 校验（拦截写语句、多语句、危险函数、虚构表或列）；
   - 提供 `POST /api/v1/ontology/databases/:id/sql-attributes/validate`：执行静态护栏校验，并支持可选 `dry_run: true` 在目标业务库只读事务中试跑（强制包一层外层 `LIMIT 5` 与语句超时），返回校验错误、识别的引用表列与最多 5 行样例预览。

6. **前端图谱技术选型**
   - 复用 `frontend/package.json` 已安装的 `echarts@^6.1.0`，按需注册 `GraphChart` 并沿用 `frontend/vite.config.ts` 既有的 `vendor-echarts` 独立异步分包策略，不引入 Cytoscape / G6 / VueFlow 等额外大型图谱库。

---

## 3. 全局进度追踪总表

| 任务 ID | 任务名称 | 状态 | 核心交付产物 |
| :--- | :--- | :--- | :--- |
| `P7.1` | V2 治理增量迁移、领域类型扩展与单对象向量删除 | [x] | `migrations/versioned/000140_ontology_v2.{up,down}.sql`, `internal/types/ontology.go`, `internal/types/ontology_test.go`, `internal/ontology/vector/store.go`, `internal/ontology/vector/store_test.go`, `internal/database/migration_sqlite_ontology_test.go`（2026-12-17 已完成：新增 000140 迁移、`OntologyFKSourceManual` 与 5 个治理哨兵错误、结构体 `Certified`/`IsRejected` 字段及 `DeleteByObjectIDs` 租户/库隔离删除，未改动 `migrations/sqlite/`；`./internal/database/...`、`./internal/types/...`、`./internal/ontology/...`、`./internal/application/repository/... -run Ontology`、`./internal/application/service/... -run Ontology` 全过） |
| `P7.2` | 防重编覆盖改造（外键/表族/指标保护/Join 寻路/Stage 3 指标向量） | [x] | `internal/types/interfaces/ontology.go`, `repository/ontology_semantic.go`, `repository/ontology_repository_test.go`, `compiler/prompts.go`, `compiler/term_families.go`, `compiler/semantic_fk.go`, `compiler/compile.go`, `retrieval/join_graph.go`, `retrieval/format.go`（2026-12-17 已完成：保护含指标或已认证列属性的术语不被表重置清理；全量/增量编译保留已认证表族与 `manual`/`certified`/`is_rejected` 外键、双向屏蔽已拒绝列对，并在 `ReplaceSemanticFKs` 中同步持久化同 ID 活跃受保护边的 `is_default_join` 变更；BFS Join 图屏蔽 `is_rejected`、支持 `manual`/`certified` 并调整 `edgePriority`；Stage 3 尾部同步并清理 `ont_sql_attributes` 向量；`repository/... -run Ontology`（含编译到仓储回归测试）、`compiler/...`、`retrieval/...`、`./internal/ontology/...` 全过） |
| `P7.3` | 语义治理仓储与 `OntologyGovernanceService`（编修/认证/重向量化/图谱） | [x] | `compiler/embed_text.go`, `compiler/table_semantic.go`, `types/interfaces/ontology.go`, `repository/ontology_catalog.go`, `repository/ontology_semantic.go`, `service/ontology_compile.go`, `service/ontology_governance.go`, `service/ontology_governance_test.go`（2026-12-17 已完成：抽离共享 5 类向量文本构造函数 `Format*EmbeddingText`；补齐目录/术语/列属性/外键/表族治理仓储（`tenant_id + database_id` 防 IDOR）；实现 `OntologyGovernanceService` 单对象即时重向量化与软降级（含部分空向量降级告警）、物理删除/软拒绝语义外键、`GetGraph` 图谱聚合及 `GetCatalog`/`GetTerms` `certified` 过滤；全量编译与仓储层同步保护已认证表的 `is_junction_table` 与已认证列的 `is_not_useful`；`./internal/ontology/compiler/...`、`./internal/application/repository/... -run Ontology`、`./internal/application/service/... -run "OntologyGovernance|Ontology"`、`./internal/ontology/...` 与 `./internal/handler/... -run Ontology` 全过） |
| `P7.4` | 标准指标口径层（`ont_sql_attributes` CRUD、认证、`sqlguard` 校验与试跑） | [x] | `types/interfaces/ontology.go`, `repository/ontology_semantic.go`, `repository/ontology_repository_test.go`, `service/ontology_governance.go`, `service/ontology_compile.go`, `service/ontology_sql_attribute_test.go`（2026-12-17 已完成：补齐 `ont_sql_attributes` 条件分页检索/详情/创建/更新/删除仓储（`tenant_id + database_id` 防 IDOR、冲突映射 `ErrOntologySQLAttributeConflict`）；实现 `ValidateSQLAttribute`（支持 `query`/`expression` 双形态、引号/注释感知剥离尾部分号、返回 `referenced_tables` 与 `referenced_columns`、`sqlguard.CheckReadOnly + CheckCatalog` 静态防幻觉校验、`dry_run` 外层 `LIMIT 6` + 连接器 `maxRows=5` 准确判别截断及凭据脱敏）；完成标准指标 CRUD、单对象即时重向量化及删除删向量闭环，`GetTerms` 补全 `sql_attributes` 与搜索匹配；`./internal/application/service/... -run "OntologySQLAttribute|OntologyGovernance|Ontology"`、`./internal/ontology/retrieval/...`、`./internal/application/repository/... -run Ontology`、`./internal/ontology/...` 与 `./internal/handler/... -run Ontology` 全过） |
| `P7.5` | 治理与图谱 REST Handler、路由鉴权、Dig DI 装配与 Swagger 契约 | [x] | `internal/handler/ontology.go`, `internal/handler/ontology_governance.go`, `internal/handler/ontology_test.go`, `internal/handler/ontology_security_test.go`, `internal/router/ontology.go`, `internal/router/ontology_test.go`, `internal/router/deployment_capabilities_test.go`, `internal/container/container.go`, `docs/swagger.*`, `docs/docs.go`, `docs/swagger_contract_test.go`（2026-12-17 已完成：扩展 `OntologyHandler` 与错误码映射（`400`/`404`/`409`/`503`），新增 16 个治理/标准指标/图谱 Handler 与 Swagger 注释；`/api/v1/ontology/databases/:id` 下注册全部 16 条路由及 `Viewer+`/`Admin+` RBAC 与 `apiKeyFullAccess` 策略；Dig 容器装配 `NewOntologyGovernanceService`；重生成 `docs/swagger.*` 并扩展 `TestOntologyAPIContract` 覆盖全量 28 个本体端点、查询参数与指标校验字段；`./docs/...`、`./internal/handler/... -run Ontology`、`./internal/router/...`、`./internal/container/...`、`go build ./cmd/...` 全过） |
| `P7.6` | 前端 API/类型层与可编辑认证工作台（目录/术语/外键/表族/标准指标） | [x] | `frontend/src/types/ontology.ts`, `frontend/src/api/ontology/index.ts`, `frontend/src/views/ontology/{OntologyDetail.vue,ontologyState.ts,ontologyState.test.ts}`, `frontend/src/views/ontology/components/{TableColumnEditorDrawer.vue,TermEditorDrawer.vue,SemanticFKManager.vue,SQLAttributeWorkbench.vue}`, `frontend/src/i18n/locales/*/datasource.ts`（2026-12-17 已完成：补齐 V2 治理/标准指标/图谱 TS 类型与 `@/utils/request` API 层；`OntologyDetail.vue` 新增治理概览条、`all`/`certified`/`draft` 筛选与可关闭 `embedding_synced` 告警条，拆出表列抽屉、术语及列属性抽屉、语义外键/表族管理及标准指标校验试跑工作台 4 个子组件，严格遵守 `!canManage` 只读隐藏写控件并同步 6 语种文案；物理表与业务术语选择器改为多页全量分页拉取（`page_size=200` 最多 25 页）+ 超限防抖远程搜索，并通过 `filterSelectOptionsWithSelected` 对传给 `<t-select>` 的 `:options` 显式按关键词过滤且保留已选项与远程命中项；`pnpm check-i18n`（17/17）、`pnpm type-check`、`pnpm test src/views/ontology/ontologyState.test.ts`（15/15）、`pnpm build` 与 `git diff --check` 全过） |
| `P7.7` | 交互式实体关系图谱视图、6 语种 i18n 与全链路安全回归验收 | [x] | `frontend/src/views/ontology/ontologyGraphEcharts.ts`, `frontend/src/views/ontology/ontologyGraphEcharts.test.ts`, `frontend/src/views/ontology/components/OntologyGraphView.vue`, `frontend/src/views/ontology/components/SQLAttributeWorkbench.vue`, `frontend/src/views/ontology/OntologyDetail.vue`, `frontend/src/i18n/locales/{zh-CN,en-US,zh-TW,ja-JP,ko-KR,ru-RU}/datasource.ts`, `internal/handler/ontology_governance_security_test.go`, `internal/ontology/e2e_test.go`, `internal/ontology/e2e_governance_test.go`（2026-12-17 已完成并验收：实现按需注册的 ECharts `GraphChart` 关系图谱与防 XSS Tooltip 转义、`force`/`schema` 双布局、`schema`/`certified` 双着色、物理表与桥表形态区分、`manual`/`declared`/`inferred`/`is_default_join`/`is_rejected` 边样式区分、关键字+1 跳邻居/Schema/认证/拒绝边筛选、零尺寸容器延迟初始化、右侧节点抽屉（按术语分页拉取标准指标与列结构并支持一键跳转目录或指标 Tab）与全量 6 语种文案；补充 `ontology_governance_security_test.go` 覆盖跨租户 404、同租户跨库 IDOR 404（含 `sql-attributes/validate`）、Viewer RBAC 403 与 `sqlguard` 恶意口径拦截，以及 `e2e_governance_test.go` 验证人工治理即时生效于混合检索/BFS 寻路/ReAct 问数且在增量与全量重编后 100% 保留；`./docs/...`、`./internal/ontology/...`、`./internal/router/...`、`./internal/database/...`、`./internal/handler/... -run Ontology`、`./internal/application/repository/... -run Ontology`、`./internal/application/service/... -run Ontology`、`pnpm check-i18n`（17/17）、`pnpm type-check`、显式单测路径 `pnpm test src/views/ontology/ontologyState.test.ts src/views/ontology/ontologyGraphEcharts.test.ts`（18/18）、`pnpm build`（产物含 `vendor-echarts-*.js`）与 `git diff --check` 全过；基线与执行说明：1）计划中的 `pnpm test -- ontology` 因 `tsx --test` 参数按路径解析无法执行，已用上述明确文件路径验证 18 项本体单测全过；2）全量 `./internal/handler/...` 存在 2 项非本体既有基线失败（`TestPatchAgentSkills`、`TestPutTenantParserConfigAdminPreservesRedactedSecrets`）；3）全量前端 `pnpm test` 存在 8 项非本体既有基线失败） |

---

## 4. 细粒度任务拆解（`P7.1` ~ `P7.7`）

---

### `P7.1` V2 治理增量迁移、领域类型扩展与单对象向量删除

- **前置依赖**：V1 Phase 1 ~ Phase 6 完成（确认 `migrations/versioned/` 最新编号为 `000139`）。
- **目标与涉及文件**：
  - 新增 `migrations/versioned/000140_ontology_v2.up.sql` 与 `migrations/versioned/000140_ontology_v2.down.sql`；
  - 修改 `internal/types/ontology.go`（及对应单测 `internal/types/ontology_test.go`）；
  - 修改 `internal/ontology/vector/store.go` 与 `internal/ontology/vector/store_test.go`。
- **关键设计、接口契约与坑点**：
  - **PostgreSQL 迁移 `000140_ontology_v2.up.sql`**：
    - `ALTER TABLE ont_semantic_fks ADD COLUMN IF NOT EXISTS certified BOOLEAN NOT NULL DEFAULT FALSE;`
    - `ALTER TABLE ont_semantic_fks ADD COLUMN IF NOT EXISTS is_rejected BOOLEAN NOT NULL DEFAULT FALSE;`
    - `ALTER TABLE ont_term_families ADD COLUMN IF NOT EXISTS certified BOOLEAN NOT NULL DEFAULT FALSE;`
    - 可选辅助索引：`CREATE INDEX IF NOT EXISTS idx_ont_semantic_fks_db_flags ON ont_semantic_fks (tenant_id, database_id, is_rejected, certified);`
    - `000140_ontology_v2.down.sql` 必须对称回滚索引与列；**严禁改动 `migrations/sqlite/`**。
  - **领域常量与类型扩展（`internal/types/ontology.go`）**：
    - 新增常量 `OntologyFKSourceManual = "manual"`，校验辅助函数 `IsValidOntologyFKSource`；
    - 新增哨兵错误：
      - `ErrOntologyObjectNotFound`（目标表/列/术语/外键/表族/指标不存在或不属于指定数据库/租户，映射 404）；
      - `ErrOntologySemanticFKConflict`（同列对已存在语义外键，映射 409）；
      - `ErrOntologyTermFamilyConflict`（同库下存在同名表族，映射 409）；
      - `ErrOntologySQLAttributeConflict`（同术语下存在同名指标，映射 409）；
      - `ErrOntologyInvalidSQLAttribute`（`sql_expression` 未通过只读或目录校验，映射 400）；
    - `OntologySemanticFK` 新增 `Certified bool`（`json:"certified"`）与 `IsRejected bool`（`json:"is_rejected"`）；
    - `OntologyTermFamily` 新增 `Certified bool`（`json:"certified"`）。
  - **向量库单对象删除（`internal/ontology/vector/store.go`）**：
    - `Store` 接口新增 `DeleteByObjectIDs(ctx context.Context, tenantID uint64, databaseID, objectType string, objectIDs []string) error`；
    - 强制校验 `tenantID`、`databaseID` 与 `objectType` 合法性，`len(objectIDs) == 0` 时直接返回 `nil`，非 Postgres 环境返回 `types.ErrOntologyUnavailable`。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/database/...`（含 `TestMigrationDirectoriesLoad` 与 `TestSQLiteMigrationsExcludeOntologyTables`）；
  - `go test -v ./internal/types/...`；
  - `go test -v ./internal/ontology/vector/...`（覆盖 `DeleteByObjectIDs` 租户/库隔离与空切片幂等）。

---

### `P7.2` 防重编覆盖改造（外键/表族/指标保护/Join 寻路/Stage 3 指标向量）

- **前置依赖**：`P7.1`。
- **目标与涉及文件**：
  - 修改 `internal/application/repository/ontology_semantic.go` 与 `internal/application/repository/ontology_repository_test.go`；
  - 修改 `internal/ontology/compiler/semantic_fk.go`、`semantic_fk_test.go`、`term_families.go`、`term_families_test.go`、`compile.go`、`compile_test.go`；
  - 修改 `internal/ontology/retrieval/join_graph.go` 与 `join_graph_test.go`。
- **关键设计、接口契约与坑点**：
  - **表级语义重置防误伤（`ResetTableUncertifiedSemantics`）**：
    - 删除孤儿未认证 `ont_terms` 前增加保护条件：`NOT EXISTS (SELECT 1 FROM ont_sql_attributes sa WHERE sa.tenant_id = ont_terms.tenant_id AND sa.term_id = ont_terms.id)` 与 `NOT EXISTS (SELECT 1 FROM ont_column_attributes ca WHERE ca.tenant_id = ont_terms.tenant_id AND ca.term_id = ont_terms.id AND ca.certified = TRUE)`；同步在 `DELETE FROM ont_table_terms` 中排除仍受上述指标/已认证列属性保护的 Term。
  - **表族防覆盖（`ReplaceTermFamilies` + `term_families.go`）**：
    - `ReplaceTermFamilies` 在事务内仅替换 `certified = FALSE` 的表族；若编译器输出的表族名与既有 `certified = TRUE` 表族冲突，跳过覆盖。
    - `DetectTermFamilies` 接收已有已认证表族信息，自动归族跳过已被已认证表族认领的 Term ID。
  - **语义外键防覆盖（`ReplaceSemanticFKs` + `semantic_fk.go`）**：
    - `ReplaceSemanticFKs` 事务内保留全部 `source_type = 'manual'`、`certified = TRUE` 或 `is_rejected = TRUE` 的行；仅清理并写入未锁定且未被拒绝的 `declared` / `inferred` 边；对同一个 `(source_column_id, target_column_id)`，若库内已存在 `manual`、`certified = TRUE` 或 `is_rejected = TRUE` 记录，则编译器本次结果不覆盖该记录。
    - `ResolveSemanticFKs` 接收全量 `ExistingSemanticFKs`（而不仅限于 `incremental` 模式），过滤掉双向已被标记 `is_rejected = TRUE` 的列对，且默认 Join 选举尊重人工已认证的 `is_default_join`。
  - **Join 寻路适配（`internal/ontology/retrieval/join_graph.go`）**：
    - 构图时先收集所有 `is_rejected = TRUE` 的列对集合（无向对称）；
    - 添加 `declaredFKs` 与 `semanticFKs` 时，命中 `is_rejected` 集合的边一律丢弃（实现人工屏蔽错误物理外键或误推断外键）；
    - `addCandidate` 条件放宽为：允许 `srcType == types.OntologyFKSourceDeclared || srcType == types.OntologyFKSourceManual || certified || isDataBacked`；
    - `edgePriority` 排序优先级：`is_default_join` > `manual / certified` > `declared` > `inferred (data_backed)`。
  - **Stage 3 指标向量同步（`compile.go` / `semantic_fk.go`）**：
    - 补充 `ListSQLAttributes(ctx, tenantID, databaseID)` 仓储方法；在 Stage 3 3.3 末尾读取本库全部 `ont_sql_attributes` 并生成 `OntologyObjectTypeSQLAttribute` 向量，调用 `DeleteByObjectTypeNotIn` 清理已删指标向量。
- **独立验收标准与验证命令**：
  - `go test -count=1 -v ./internal/application/repository/... -run Ontology`；
  - `go test -count=1 -v ./internal/ontology/compiler/...`；
  - `go test -count=1 -v ./internal/ontology/retrieval/...`。

---

### `P7.3` 语义治理仓储与 `OntologyGovernanceService`（编修/认证/重向量化/图谱）

- **前置依赖**：`P7.1`、`P7.2`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/compiler/embed_text.go`（抽离并统一 Table/Column/Term/ColumnAttribute/SQLAttribute 向量文本格式，供 `ingest.go`、`table_semantic.go`、`semantic_fk.go` 与治理服务共享）；
  - 修改 `internal/types/interfaces/ontology.go`（新增治理 DTO、入参校验结构与 `OntologyGovernanceService` 接口）；
  - 修改 `internal/application/repository/ontology_catalog.go` 与 `internal/application/repository/ontology_semantic.go`；
  - 新增 `internal/application/service/ontology_governance.go` 与 `internal/application/service/ontology_governance_test.go`。
- **关键设计、接口契约与坑点**：
  - **共享向量文本构造（`embed_text.go`）**：
    - 定义 `FormatTableEmbeddingText`、`FormatColumnEmbeddingText`、`FormatTermEmbeddingText`、`FormatColumnAttributeEmbeddingText`、`FormatSQLAttributeEmbeddingText`（与 V1 已有格式保持一致，避免任何检索召回漂移）。
  - **仓储治理读写方法（均强制 `tenant_id` + `database_id` 过滤，零影响返 `ErrOntologyObjectNotFound`）**：
    - Catalog：`GetSchemaByID`、`GetColumnByID`、`UpdateTableGovernance`（更新 `description`、`description_certified`、`is_junction_table`）、`UpdateColumnGovernance`（更新 `description`、`description_certified`、`is_not_useful`）；
    - Semantic：`GetTermByID`、`UpdateTermGovernance`（更新 `display_name`、`description`、`synonyms`、`certified`）、`GetColumnAttributeByID`、`UpdateColumnAttributeGovernance`（更新 `name`、`description`、`certified`）、`GetSemanticFKByID`、`CreateSemanticFK`、`UpdateSemanticFK`、`DeleteSemanticFK`、`GetTermFamilyByID`、`CreateTermFamily`、`UpdateTermFamily`、`DeleteTermFamily`。
  - **语义外键删除与拒绝语义**：
    - `DeleteSemanticFK`：若目标外键 `source_type == 'manual'`，直接物理删除；若为 `declared` 或 `inferred`，将其软更新为 `is_rejected = TRUE, is_default_join = FALSE`（前端也可通过 `PUT /semantic-fks/:fk_id` 取消拒绝恢复）。
    - `CreateManualSemanticFK`：校验 `source_column_id != target_column_id`、两列属于同一 `tenant_id` 与 `database_id` 且来自不同物理表；如 `verify_join = true`（可选参数），在返回时附带 `is_data_backed` 实数校验结果（不阻止人工强制创建无历史数据的新表关联）。
  - **单对象即时重向量化**：
    - 治理变更返回统一包装或附带 `OntologySyncResult`（`EmbeddingSynced bool`, `EmbeddingWarning string`）；
    - 表述编辑同步更新对应 Table/Column/Term/ColumnAttribute 向量；修改 Table 描述同时按需联动更新关联列/术语展示。
  - **图谱聚合（`GetGraph` -> `OntologyGraphDTO`）**：
    - 返回 `database_id`、`nodes`（表节点：ID、Schema、Name、TableType、IsJunctionTable、RowCountEst、DescriptionCertified、ColumnCount、LinkedTerms、FamilyIDs）、`edges`（语义外键：ID、SourceTableID/Column、TargetTableID/Column、SourceType、IsDataBacked、IsDefaultJoin、Certified、IsRejected）、`families` 与统计计数（`certified_tables`、`certified_terms`、`manual_fks`、`rejected_fks`、`sql_attributes_count`）。
  - **列表查询扩展**：`OntologyCatalogQuery` 与 `OntologyTermsQuery` 新增可选过滤参数 `Certified string`（`""` / `"all"` / `"certified"` / `"draft"`），支持工作台快速筛选未认证草稿项。
- **独立验收标准与验证命令**：
  - `go test -count=1 -v ./internal/ontology/compiler/...`（确认抽取 `embed_text.go` 后编译结果无回归）；
  - `go test -count=1 -v ./internal/application/repository/... -run Ontology`；
  - `go test -count=1 -v ./internal/application/service/... -run "OntologyGovernance|Ontology"`。

---

### `P7.4` 标准指标口径层（`ont_sql_attributes` CRUD、认证、`sqlguard` 校验与试跑）

- **前置依赖**：`P7.3`。
- **目标与涉及文件**：
  - 修改 `internal/types/interfaces/ontology.go`（新增 `OntologySQLAttributeDTO`、`OntologySQLAttributeCreateInput`、`OntologySQLAttributeUpdateInput`、`OntologySQLAttributeValidateInput`、`OntologySQLAttributeValidateResult`、`OntologySQLAttributesQuery`、`OntologySQLAttributesDTO`；并在 `OntologyTermDetailDTO` 中补充 `SQLAttributes []OntologySQLAttributeDTO`）；
  - 修改 `internal/application/repository/ontology_semantic.go`（补充 `GetSQLAttributeByID`、`ListSQLAttributesFiltered`、`CreateSQLAttribute`、`UpdateSQLAttribute`、`DeleteSQLAttribute`）；
  - 修改 `internal/application/service/ontology_governance.go` 与 `internal/application/service/ontology_compile.go`（`GetTerms` 补全每个 Term 下属 `SQLAttributes`）；
  - 新增 `internal/application/service/ontology_sql_attribute_test.go`。
- **关键设计、接口契约与坑点**：
  - **指标校验器（集成 `internal/ontology/sqlguard/`）**：
    - `ValidateSQLAttribute` 解析 `sql_expression`：
      - 若去除空白/注释后以 `SELECT` 或 `WITH` 开头（大小写不敏感），判定为 `mode = "query"`；否则判定为 `mode = "expression"`，依据 `term_id` 关联的物理表（若关联多表则取首个非桥表主表，或要求前端指定或由多表引用检测）构造探测查询 `SELECT (<expr>) AS metric_value FROM <schema>.<table> LIMIT 1`；
      - 基于库物理表与列构造 `sqlguard.StaticCatalog`，依次执行 `sqlguard.CheckReadOnly(dialect, sql)` 与 `sqlguard.CheckCatalog(dialect, sql, catalog, nil)`；
      - 创建/更新 `ont_sql_attributes` 前强制跑一遍静态护栏校验，校验不通过返回 `ErrOntologyInvalidSQLAttribute`（带具体错误原因与列纠偏提示）。
  - **可选只读试跑（`dry_run: true`）**：
    - 校验通过后，通过 `OntologyDatabaseService.OpenConnector` 获取只读连接器；
    - 对 `query` 模式外层包 `SELECT * FROM (<trimmed_sql>) AS _ont_metric_preview LIMIT 5`（防用户 SQL 内漏写大 `LIMIT`）；对 `expression` 模式直接执行 `SELECT (<expr>) AS metric_value FROM <schema>.<table> LIMIT 5`；
    - 返回 `valid`、`mode`、`referenced_tables`、`errors`、`preview_columns`、`preview_rows`（最多 5 行）、`truncated`、`latency_ms`；连接错误须经脱敏后返回，不泄漏凭据。
  - **向量生命周期闭环**：
    - `CreateSQLAttribute` / `UpdateSQLAttribute` 落库后同步写入 `OntologyObjectTypeSQLAttribute` 向量；
    - `DeleteSQLAttribute` 删除记录后同步调用 `vector.Store.DeleteByObjectIDs` 清除对应向量；
    - 同 `term_id` 下 `name` 冲突映射为 `ErrOntologySQLAttributeConflict`（HTTP 409）。
- **独立验收标准与验证命令**：
  - `go test -count=1 -v ./internal/application/service/... -run "OntologySQLAttribute|OntologyGovernance|Ontology"`；
  - `go test -count=1 -v ./internal/ontology/retrieval/...`（验证 `ont_sql_attributes` 检索、Prompt 渲染与 `GetTerms` 联动）。

---

### `P7.5` 治理与图谱 REST Handler、路由鉴权、Dig DI 装配与 Swagger 契约

- **前置依赖**：`P7.3`、`P7.4`。
- **目标与涉及文件**：
  - 修改 `internal/handler/ontology.go` 或新增 `internal/handler/ontology_governance.go`（与 `ontology_test.go`、`ontology_security_test.go`）；
  - 修改 `internal/router/ontology.go` 与 `internal/router/ontology_test.go`；
  - 修改 `internal/container/container.go`；
  - 更新 `docs/swagger.json`、`docs/swagger.yaml`（通过 `make docs`）与 `docs/swagger_contract_test.go`。
- **关键设计、接口契约与坑点**：
  - **新增 REST 端点矩阵**（全部挂在 `/api/v1/ontology/databases/:id` 下，统一接入 `apiKeyFullAccess()`）：

| 方法 | 路径 | 权限 | 说明 |
| :--- | :--- | :--- | :--- |
| `PUT` | `/tables/:table_id` | `Admin+` | 编辑并认证表描述 / 桥表标记 |
| `PUT` | `/columns/:column_id` | `Admin+` | 编辑并认证列描述 / `is_not_useful` |
| `PUT` | `/terms/:term_id` | `Admin+` | 编辑并认证业务术语与同义词 |
| `PUT` | `/column-attributes/:attr_id` | `Admin+` | 编辑并认证列属性语义 |
| `POST` | `/semantic-fks` | `Admin+` | 人工新增语义外键（可选实时连表验证） |
| `PUT` | `/semantic-fks/:fk_id` | `Admin+` | 切换默认 Join / 认证 / 恢复或拒绝语义外键 |
| `DELETE` | `/semantic-fks/:fk_id` | `Admin+` | 删除人工外键或拒绝声明/推断外键 |
| `POST` | `/term-families` | `Admin+` | 创建并认证同构表族 |
| `PUT` | `/term-families/:family_id` | `Admin+` | 编辑并认证同构表族成员与模式 |
| `DELETE` | `/term-families/:family_id` | `Admin+` | 删除同构表族 |
| `GET` | `/sql-attributes` | `Viewer+` | 分页检索标准指标列表（支持 `term_id` / `certified` / `search`） |
| `POST` | `/sql-attributes` | `Admin+` | 新增标准指标（含静态护栏校验与向量化） |
| `PUT` | `/sql-attributes/:attr_id` | `Admin+` | 编辑并认证标准指标 |
| `DELETE` | `/sql-attributes/:attr_id` | `Admin+` | 删除标准指标及向量 |
| `POST` | `/sql-attributes/validate` | `Admin+` | 指标表达式静态校验与只读试跑预览 |
| `GET` | `/graph` | `Viewer+` | 获取表/术语/外键实体关系图谱数据 |

  - **既有用例接口增强**：`GET /databases/:id/catalog` 与 `GET /databases/:id/terms` 支持 `certified=all|certified|draft` 查询参数。
  - **错误码映射与 Swagger 规范**：
    - `ErrOntologyObjectNotFound` -> `404`；`ErrOntologyInvalidSQLAttribute` -> `400`；`ErrOntologySemanticFKConflict` / `ErrOntologyTermFamilyConflict` / `ErrOntologySQLAttributeConflict` -> `409`；`ErrOntologyUnavailable` -> `503`。
    - 所有新增 Handler 必须完整标注 `@Failure 403 {object} handler.ErrorMessageResponse` 与对应 Swagger 注释，并在 `docs/swagger_contract_test.go` 扩展断言全部 28 个 Ontology 操作契约。
- **独立验收标准与验证命令**：
  - `make docs`（或 `go run ./scripts/swagger-gen -o ./docs`）成功生成；
  - `go test -count=1 -v ./docs/...`；
  - `go test -count=1 -v ./internal/handler/... -run Ontology`；
  - `go test -count=1 -v ./internal/router/...`；
  - `go test -count=1 -v ./internal/container/...`；
  - `go build ./cmd/...`。

---

### `P7.6` 前端 API/类型层与可编辑认证工作台（目录/术语/外键/表族/标准指标）

- **前置依赖**：`P7.5`。
- **目标与涉及文件**：
  - 修改 `frontend/src/types/ontology.ts` 与 `frontend/src/api/ontology/index.ts`；
  - 重构并扩展 `frontend/src/views/ontology/OntologyDetail.vue`，按职责拆分子组件（避免单文件过度膨胀）：
    - `frontend/src/views/ontology/components/TableColumnEditorDrawer.vue`（表/列描述编辑、认证开关、`is_junction_table`、`is_not_useful`）
    - `frontend/src/views/ontology/components/TermEditorDrawer.vue`（术语展示名/描述/`synonyms` 标签编辑/认证与下属 `ColumnAttribute` 内联编辑）
    - `frontend/src/views/ontology/components/SemanticFKManager.vue`（人工新增外键级联选择器 + 可选连表验证、切换默认 Join、拒绝/恢复/删除与表族编辑）
    - `frontend/src/views/ontology/components/SQLAttributeWorkbench.vue`（标准指标独立 Tab：列表筛选、SQL 口径编辑器、「校验并试跑」结果预览表、认证开关、`embedding_synced` 非阻断告警条）
  - 修改/补充前端状态工具与单元测试（`ontologyState.ts` / `ontologyState.test.ts`）。
- **关键设计、接口契约与坑点**：
  - **权限自适应**：当 `!canManage`（Viewer 角色）时，隐藏所有编辑/新增/删除/认证按钮，保留完整的只读预览、认证徽章展示与 Draft/Certified 筛选能力。
  - **Draft -> Certified 工作流视觉闭环**：
    - 在详情页顶部或 Tab 工具栏展示当前库的治理概览指标（已认证表数、已认证术语数、人工/默认 Join 数、标准指标数），支持按 `全部 / 已认证 / 待审核草稿` 快速筛选。
    - 任何对象保存时若响应 `embedding_synced === false`，弹出可关闭 Warning 提示说明数据已保存但向量未同步。
  - **风格与质量门禁**：遵循 WeKnora 现有 TDesign Vue Next 组件体系与 CSS 变量，禁止硬编码 emoji 或绕过 `request.ts` 发请求。
- **独立验收标准与验证命令**：
  - `cd frontend && pnpm type-check`；
  - `cd frontend && pnpm test -- ontology`（及新增治理辅助函数单元测试全过）；
  - `cd frontend && pnpm build`。

---

### `P7.7` 交互式实体关系图谱视图、6 语种 i18n 与全链路安全回归验收

- **前置依赖**：`P7.6`。
- **目标与涉及文件**：
  - 新增 `frontend/src/views/ontology/components/OntologyGraphView.vue` 与 `frontend/src/views/ontology/ontologyGraphEcharts.ts`（及对应单测 `ontologyGraphEcharts.test.ts`）；
  - 修改 `frontend/src/views/ontology/OntologyDetail.vue`（挂载「关系图谱」Tab）；
  - 更新 `frontend/src/i18n/locales/{zh-CN,en-US,zh-TW,ja-JP,ko-KR,ru-RU}/...` 补齐 Phase 7 全部 6 语种文案（不含 emoji）；
  - 新增/扩展后端端到端与安全回归测试：
    - `internal/handler/ontology_governance_security_test.go`（或并入 `ontology_security_test.go`）
    - `internal/ontology/e2e_governance_test.go`（验证“人工编辑认证表/列/术语 + 人工新增语义外键 + 新增标准指标”立即生效于混合检索/BFS 寻路/ReAct 问数，且在后续增量与全量编译后依然 100% 保留）。
- **关键设计、接口契约与坑点**：
  - **ECharts 关系图谱（`OntologyGraphView.vue` + `ontologyGraphEcharts.ts`）**：
    - 按需从 `echarts/core`、`echarts/charts`（`GraphChart`）、`echarts/components`、`echarts/renderers` 导入，构建输出归入现有 `vendor-echarts` 异步 chunk；
    - 支持 `force` 力导向与按 Schema 分组布局切换；节点按 Schema 或认证状态着色，区分物理表与桥表；边按 `manual` / `declared` / `inferred` / `is_default_join` / `is_rejected`（可选显示开关）区分线型与粗细；
    - 支持关键字搜索定位、Schema 过滤、只看已认证、点击节点在右侧抽屉查看表字段/关联术语/标准指标并支持一键跳转至目录或指标 Tab；
    - Tooltip 所有文本严格做 HTML 实体转义防 XSS，组件销毁前正确 `dispose()` ECharts 实例。
  - **全链路安全回归要点**：
    - 租户 A 尝试调用租户 B 数据库的任意治理写接口/试跑接口/图谱接口均返回 `404`；
    - 同租户下使用数据库 A 的 `:id` 传入数据库 B 的 `table_id` / `column_id` / `term_id` / `attr_id` / `fk_id` 均返回 `404`（防跨库 IDOR）；
    - Viewer 角色调用全部写接口与 `sql-attributes/validate` 均返回 `403`；
    - `sql-attributes/validate` 注入 `DELETE` / `DROP` / 多语句 / 危险函数 / 幻觉列名被 `sqlguard` 拦截。
- **独立验收标准与验证命令**：
  - `go test -count=1 ./docs/...`；
  - `go test -count=1 ./internal/ontology/... ./internal/handler/... ./internal/router/... ./internal/database/...`；
  - `go test -count=1 ./internal/application/repository/... -run Ontology && go test -count=1 ./internal/application/service/... -run Ontology`；
  - `cd frontend && pnpm check-i18n && pnpm type-check && pnpm test -- ontology && pnpm build`；
  - `git diff --check` 无空白错误与临时残留。

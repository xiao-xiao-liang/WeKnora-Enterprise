# WeKnora 智能问数（Auto-Ontology Go 原生移植）实施规划与任务清单

> 本文档作为「将 `E:\Code\Projects\Github\auto-ontology` 智能问数能力全量 Go 原生移植至 WeKnora-Enterprise」的唯一权威执行蓝图与进度追踪文档。
>
> **核心工作流约定**：每个 Phase 使用一个**全新对话**独立执行；对话内**每次仅执行 1 个小任务**，完成验证并更新本文档状态后**立即停下来等待人工验收**，确认通过后再继续下一个小任务。

---

## 1. 核心架构定稿（不可违背的全局约束）

1. **集成方案：方案 B —— 全量 Go 原生移植**
   - 领域代码统一落地在 `internal/ontology/`，不引入 Python Sidecar 或额外常驻服务进程。
   - 算法思路、语义编译逻辑、AST 护栏与检索格式参照源项目 `E:\Code\Projects\Github\auto-ontology` 进行 Go 惯用法重写，不做机械逐行翻译。
2. **产品归属：独立一级模块**
   - 作为独立一级模块（「数据本体 / 智能问数」），不污染现有 `KnowledgeBase`（`document` / `faq` / `wiki`）模型。
   - 在 Agent 配置（`CustomAgentConfig`）与单次对话请求（`AgentConfig` / QA API）中通过 `ontology_database_ids` 按需绑定业务库；当同时绑定知识库与业务数据库时，天然支持**“非结构化文档 + 结构化业务库”混合问答**。
3. **V1 交付范围（完整核心闭环）**
   - 覆盖：PostgreSQL + MySQL 业务数据库连接管理 → 离线语义本体编译（数据画像 / Term / 语义外键实数验证 / 向量化） → ReAct 智能问数（双路检索 + BFS Join 寻路 + 只读/防幻觉/Fanout/空值探针护栏） → 对话内 SQL / 表格 / CSV / ECharts 图表可视化。
   - V2 预留字段（表结构一次到位，V1 不强制做 UI/编排）：`certified` 人工认证工作台在线编辑、`ont_sql_attributes` 历史查询指标提炼、`ont_term_families` 复杂治理、Ossie YAML 导入导出、PII 自动检测、ClickHouse / Doris / Snowflake 等更多方言连接器。
4. **底座约束：仅支持标准版**
   - 依赖 PostgreSQL + `pgvector`（`halfvec` + HNSW）+ `pg_trgm` + Redis/Asynq。
   - SQLite Lite 模式（`DB_DRIVER=sqlite` / `Edition == "lite"`）**必须优雅禁用/跳过**：不得破坏 Lite 编译、启动、迁移测试（`migrations/sqlite/` 不新增 `ont_*` 表），相关接口返回明确不可用错误，前端能力开关自动隐藏菜单。
5. **不可妥协的安全红线**
   - **租户强制隔离**：所有 `ont_*` 业务表与 `ont_embeddings` 表必带 `tenant_id`；所有仓储查询强制按 `tenant_id` 过滤；HTTP 路由接入 `rbacGuards` 与 `apiKeyAuthorizer`。
   - **凭据密文存储**：连接密码与敏感连接串使用 `internal/utils/crypto.go` 的 `GetAESKey` / `EncryptAESGCM` / `DecryptAESGCM` 加密落库；未配置 AES Key 时拒绝落库敏感凭据；API 响应DTO**永不回显**明文或密文密码。
   - **SSRF 防护**：外连 PostgreSQL 必须通过 `pgx.ConnConfig.DialFunc` 调用 `utils.SSRFSafeDialContext`（`internal/utils/security.go`）；外连 MySQL 必须调用 `utils.RegisterMySQLSSRFDialer()` 并使用 `utils.MySQLSSRFNetwork`（`internal/utils/mysql_ssrf.go`）；同时支持部署级私网白名单配置以兼容合法内网业务库。
   - **SQL 三层只读防线**：① `sqlguard` AST 只读校验（拦截 CTE DML、`SELECT INTO`、`FOR UPDATE/SHARE`、危险系统函数） → ② 数据库只读事务（PG `BEGIN READ ONLY` / MySQL `SET TRANSACTION READ ONLY`） → ③ 语句超时与最大返回行数硬限制。

---

## 2. 多对话隔离执行与逐项验收工作流（SOP）

### 执行规则（所有执行对话必须严格遵守）

1. **一阶段一对话**：Phase 1 ~ Phase 6 分别在**独立的全新对话**中执行，避免上下文膨胀与跨阶段耦合。
2. **一次一小任务**：每次对话推进时，严格按序号**只实施 1 个小任务**（例如 `P1.1`）。禁止未经确认提前写下一小任务的代码。
3. **小任务完成动作**：每个小任务编码完成后，Agent 必须依次执行：
   - 运行该小任务指定的**全部验收命令**并确认通过；
   - 向用户汇报：① 修改/新增的文件列表与职责；② 关键实现说明；③ 实际运行的命令与关键输出摘要；
   - 将本文档「3. 全局进度追踪总表」及对应任务条目的 `[ ]` 更新为 `[x]`（附完成日期与简要验证记录）；
   - **立即停下来等待用户验收确认**。用户确认"通过/继续"后，方可执行下一个小任务。
4. **范围控制**：严禁顺手重构无关代码、修改已有不相关注释或跨任务抢跑；若发现前置设计假设与实际代码存在冲突，先停下说明情况并请求更新本文档后再动代码。

### 新对话启动 Prompt 模板（复制即可使用）

```text
请先阅读 e:\Code\Projects\Github\WeKnora-Enterprise\docs\design\ontology-text2sql-plan.md，严格遵守文档中的「全局约束」与「多对话隔离执行和逐项验收工作流（SOP）」。

本次对话负责执行：【Phase X】（例如：Phase 1）。
请先检查进度表，确认当前首个未完成的小任务（例如：P1.1），仅执行这 1 个小任务：
1. 如需对照原版算法/护栏细节，可按需只读查阅 E:\Code\Projects\Github\auto-ontology 对应源码；
2. 完成该小任务的代码编写与对应测试；
3. 运行该小任务列出的全部验收命令并确保通过；
4. 更新 docs/design/ontology-text2sql-plan.md 中该小任务的勾选状态；
5. 汇报结果并立即停下等待我验收确认，不要自动开始下一个小任务。
```

---

## 3. 全局进度追踪总表

| 阶段 | 任务 ID | 任务名称 | 状态 | 核心交付产物 |
| :--- | :--- | :--- | :--- | :--- |
| **Phase 1** | `P1.1` | Postgres 数据库迁移与领域类型定义 | [x] | `migrations/versioned/000139_ontology_core.*`, `internal/types/ontology.go`, `internal/types/ontology_test.go`（2026-12-10 已完成：字符串数组列采用 `JSONB NOT NULL DEFAULT '[]'::jsonb` 配合 `OntologyStringList`） |
| **Phase 1** | `P1.2` | PostgreSQL 连接器（SSRF/只读/画像） | [x] | `internal/ontology/connector/types.go`, `dialer.go`, `postgres.go`, `postgres_test.go`（2026-12-10 已完成：专用数据库 SSRF Dialer `SafeDBDialContext`，支持 `WEKNORA_ONTOLOGY_DB_ALLOWLIST` 与 `SSRF_WHITELIST`） |
| **Phase 1** | `P1.3` | MySQL 连接器与统一连接器工厂 | [x] | `internal/ontology/connector/mysql.go`, `factory.go`, `mysql_test.go`（2026-12-11 已完成：注册专用 MySQL SSRF Dialer `OntologyMySQLSSRFNetwork` 路由至 `SafeDBDialContext`，统一支持 3306 与白名单） |
| **Phase 1** | `P1.4` | 持久化仓储与数据源管理服务 | [x] | `internal/types/interfaces/ontology.go`, `repository/ontology_*.go`, `service/ontology_database.go`（2026-12-11 已完成：AES-GCM 信封绑定防跨行重放、强租户隔离与 Lite 模式降级 `ErrOntologyUnavailable`） |
| **Phase 1** | `P1.5` | HTTP Handler、路由鉴权与 DI 装配 | [x] | `internal/handler/ontology.go`, `internal/router/ontology.go`, `router.go`, `container.go`（2026-12-11 已完成：8 个 REST 端点、RBAC Viewer/Admin 矩阵、Full-Access API-Key 鉴权与 Dig DI 双模式装配） |
| **Phase 2** | `P2.1` | 统一查询 IR 与 MySQL AST 解析库选型验证 | [x] | `internal/ontology/sqlguard/ir.go`, `dialect.go`, `ir_test.go`, `go.mod`（2026-12-11 已完成：选定纯 Go `github.com/pingcap/tidb/pkg/parser v0.0.0-20241107151534-1a9f0fa25580`，保持 `go 1.26.0` 兼容并覆盖 MySQL 8 CTE/窗口/子查询/锁/导出 AST 检测） |
| **Phase 2** | `P2.2` | PG & MySQL 双解析器与只读安全拦截器 | [x] | `pg_parser.go`, `pg_parser_cgo.go`, `pg_parser_nocgo.go`, `mysql_parser.go`, `readonly.go`, `readonly_test.go`（2026-12-11 已完成：PG `protoreflect` 全树遍历 + `cgo`/`!cgo` 构建标签兼容、MySQL `tidb/pkg/parser` AST 遍历与双端 IR 抽取、只读/多语句/CTE DML/行锁/导出/危险函数拦截并通过 `CGO_ENABLED=0` 构建验证） |
| **Phase 2** | `P2.3` | 目录防幻觉校验、列名纠偏与已见表约束 | [x] | `catalog_check.go`, `catalog_check_test.go`, `pg_parser.go`（2026-12-11 已完成：实现 `Catalog`/`StaticCatalog`、`SeenTableSet` 多 Schema 歧义与未检索表拦截、Levenshtein Top-3 模糊纠偏及 CTE/派生表/输出别名防误报，并修复 PG 表达式嵌套 `protoreflect` 遍历） |
| **Phase 2** | `P2.4` | Join 扇出（Fanout）膨胀检测器 | [x] | `fanout.go`, `fanout_test.go`（2026-12-11 已完成：实现逐作用域 Fanout 检测、`KeyProfile`/`StaticKeyProfiles`、单值/复合主键/关联子查询/`GROUP BY`/`FILTER` 豁免、`COUNT(DISTINCT)`/`COUNT(*)`/窗口豁免与 `FanoutTracker` 同规范化 SQL 最多拦截 1 次） |
| **Phase 2** | `P2.5` | 空结果自动滤值探针 | [x] | `empty_result.go`, `empty_result_test.go`（2026-12-11 已完成：实现 0 行与全 NULL/bare COUNT 0 聚合触发、最多 4 个单表字面量谓词只读探针、忽略大小写匹配/Top-10 频次样本/MIN-MAX 值域与类型错配提示、单条件全有行放行及 `EmptyResultTracker` 同 SQL 最多探针 1 次） |
| **Phase 3** | `P3.1` | Asynq 队列注册与编译任务生命周期骨架 | [x] | `internal/types/task.go`, `internal/types/interfaces/ontology.go`, `repository/ontology_catalog.go`, `service/ontology_compile.go`, `router/task.go`, `router/sync_task.go`, `container/container.go`（2026-12-11 已完成：注册 `QueueOntology`（enrichment 池、SharedWeight=0）与 `TypeOntologyCompile`，补齐 `ont_compilation_runs` 仓储方法及基于 `SELECT ... FOR UPDATE` 的数据库原子防重入 `TryStartCompilationRun` 事务、跨实例防并发与单调阶段推进状态机，完成 Standard/Lite 处理器及 DI 装配） |
| **Phase 3** | `P3.2` | Stage 1 Catalog 差分入库与 pgvector 存储 | [x] | `internal/ontology/vector/store.go`, `store_test.go`, `internal/ontology/compiler/ingest.go`, `ingest_test.go`（2026-12-11 已完成：实现 `ont_embeddings` `halfvec` 批量写入、动态局部表达式 HNSW 索引与余弦检索，实现 Stage 1 Schema/Table/Column/FK 差分入库、保留 `description_certified = true` 描述、清理过期列/表/Schema/外键与批量物理向量化） |
| **Phase 3** | `P3.3` | Stage 2 Per-Table SQL 数据画像与日期格式推断 | [x] | `internal/ontology/compiler/profile.go`, `date_format.go`, `profile_test.go`, `repository/ontology_catalog.go`（2026-12-11 已完成：实现 1000 行抽样计算 `distinct_ratio`/`is_unique`、低基数枚举 `<= 30` 采集、500 列批量全空探针、主外键升序 `distinct_values` 采样、纯 Go 日期格式推断及防混入枚举保护，并补齐 `UpdateColumnProfile` 仓储持久化） |
| **Phase 3** | `P3.4` | Stage 2 Per-Table LLM 语义提炼 | [x] | `internal/ontology/compiler/table_semantic.go`, `prompts.go`, `json_helper.go`, `table_semantic_test.go`（2026-12-11 已完成：实现表级并发 3（`errgroup.SetLimit(3)`）+ 全局 LLM 信号量 6、容错 JSON 提取与重试、候选外键/桥表/无用列/缺失列描述/`ont_terms` 与 `ont_column_attributes` 提炼、Term 向量化、增量跳过与单表 `fallback` 容错兜底） |
| **Phase 3** | `P3.5` | Stage 3 Cross-Table 语义外键验证与编译/浏览 API | [x] | `term_families.go`, `semantic_fk.go`, `compile.go`, `repository/ontology_semantic.go`, `handler/ontology.go`, `router/ontology.go`（2026-12-11 已完成：实现前缀/分区后缀同构表族识别与跨族拦截、`distinct_values` 初筛 + `Connector.VerifyJoin` 实数验证语义外键、默认 Join 挑选、列属性一句话描述与全量向量化、全阶段编排入口、语义仓储及 4 个 REST 编译/浏览接口并接入 Dig DI） |
| **Phase 4** | `P4.1` | 双路混合检索与物理未覆盖兜底 | [x] | `internal/ontology/retrieval/search.go`, `search_test.go`（2026-12-12 已完成：实现纯确定性三路混合检索（语义向量 Term 8/ColumnAttribute 15/SQLAttribute 3、物理未覆盖 Table 3/Column 5 兜底、反引号/双引号/标识符词 `ILIKE`/`pg_trgm` 名称检索与 `synonyms` 整词匹配），支持多库按 Embedding 模型分组向量化、强租户/库隔离、去重溯源及 SQLite Lite 模式安全降级，`go test -v ./internal/ontology/retrieval/... -run Search` 7/7 通过） |
| **Phase 4** | `P4.2` | 一跳图扩展与跨表最短 Join 路径 BFS | [x] | `internal/ontology/retrieval/join_graph.go`, `format.go`, `join_graph_test.go`（2026-12-12 已完成：实现基于声明外键与 `is_data_backed` 语义外键的 6 跳上限确定性 BFS 最短 Join 寻路与异构类型 `CAST` 渲染、6 表/25 列裁剪/`is_not_useful` 过滤/5 样本值/日期 `format`/同构兄弟表识别/8000 rune 硬截断与 `shortTableBlock` 回退、以及 `purpose=information` 多库同名术语精准隔离展开与空查询全库概览渲染，`go test -count=1 -v ./internal/ontology/retrieval/...` 15/15 通过） |
| **Phase 4** | `P4.3` | 图表推荐引擎 `internal/ontology/viz/` | [x] | `internal/ontology/viz/spec.go`, `planner.go`, `planner_test.go`（2026-12-12 已完成：实现 `ChartSpec`（`kpi`/`bar`/`line`/`pie`/`scatter`）与字段严格校验、两步轻量 `LLMPlanner`（`table` vs `chart` 决策 + 图表映射、单行数值强制 KPI、多行 60 行截断/常量拦截、超时与异常全软失败降级），`go test -count=1 -v ./internal/ontology/viz/...` 5/5 通过） |
| **Phase 4** | `P4.4` | 三个 ReAct 问数工具与请求级状态机 | [x] | `internal/agent/tools/ontology_*.go`, `definitions.go`, `capabilities.go`, `internal/modelcontext/tool_policy.go`（2026-12-12 已完成：实现并发安全且按库隔离的 `OntologyTurnState`（`seenTables`/`sqlRuns=10`/结果缓存/按库 `FanoutTracker` 与 `EmptyResultTracker`/防重调用）、`ontology_retrieve`/`ontology_run_sql`/`ontology_submit` 三个 ReAct 工具与全套护栏/`viz.Planner` 串联、`ToolGroupOntology` 与 `modelcontext` 策略注册，`go test -count=1 -v ./internal/agent/tools/... -run "Ontology|ToolPolicy"` 9/9 及工具目录/Schema/策略覆盖测试全过） |
| **Phase 4** | `P4.5` | 接入 `AgentEngine`、内置问数 Agent 与对话绑定 | [x] | `config/builtin_agents.yaml`, `types/agent.go`, `types/custom_agent.go`, `agent_service.go`, `session_agent_qa.go`, `custom_agent.go`, `handler/session/qa.go`, `agent/prompts.go`, `agent/observe.go`, `container.go`（2026-12-12 已完成：注册内置 `builtin-data-ontology`、补全对话/恢复链路 `ontology_database_ids` 透传、保存期/运行期强租户隔离与共享作用域拦截、Prompt 极简引导与 `<bound_ontology_databases>` 元信息注入、混合问答双工具共存与 Lite 安全降级） |
| **Phase 5** | `P5.1` | 部署能力开关、前端 API 层、路由与一级菜单 | [x] | `handler/deployment_capabilities.go`, `router/deployment_capabilities.go`, `frontend/src/config/deploymentCapabilities.ts`, `frontend/src/types/ontology.ts`, `frontend/src/api/ontology/index.ts`, `router/index.ts`, `stores/menu.ts`, `components/menu.vue`, `i18n`（2026-12-13 已完成：后端 `ontology` 部署能力在标准版按 `OntologyHandler.IsAvailable()` 开启、Lite 模式返回 `not_supported_in_lite`；前端配置 fail-closed 并在 Lite 隐藏路由与一级菜单，补全 12 个 REST API 封装与 6 语种国际化，`DeploymentCapabilities`/`Ontology` Go 测试、`check-i18n`、`deploymentCapabilities.test.ts` 与 `pnpm type-check` 全过） |
| **Phase 5** | `P5.2` | 数据连接管理与语义本体概览页 | [x] | `frontend/src/views/ontology/OntologyList.vue`, `DatabaseFormModal.vue`, `OntologyDetail.vue`, `CompilationProgress.vue`, `ontologyState.ts`, `ontologyState.test.ts`, `router/index.ts`, `i18n`（2026-12-13 已完成：实现连接管理列表与增删改弹窗（留空保密码/已存与未存连通性测试/远端 Schema 拉取/Chat 与 Embedding 模型绑定）、增量与全量编译控制台及 2.5s 状态轮询、左侧 Schema/Table 树与列画像/样本/日期格式/语义外键/Terms 只读浏览器，`check-i18n` 17/17、`ontologyState.test.ts` + `deploymentCapabilities.test.ts` 21/21、`pnpm type-check` 与 `pnpm build` 全过） |
| **Phase 5** | `P5.3` | Agent 编辑器与聊天输入栏绑定业务数据库 | [x] | `frontend/src/api/agent/index.ts`, `utils/agent-mode.ts`, `utils/tool-capabilities.ts`, `views/agent/AgentEditorModal.vue`, `components/OntologyDatabaseSelector.vue`, `components/Input-field.vue`, `components/ontologyChatBinding.ts`, `stores/settings.ts`, `stores/settingsStorage.ts`, `stores/auth.ts`, `api/chat/streame.ts`, `views/chat/index.vue`, `views/creatChat/creatChat.vue`, `i18n`（2026-12-13 已完成：Agent 编辑器按部署能力展示 `ontology` 工具组并支持多选 `config.ontology_database_ids`；聊天输入栏新增独立业务数据库选择器与芯片及 `builtin-data-ontology` 引导提示并全链路透传/恢复 `ontology_database_ids`，并在 UI/Store/发包链路对跨租户共享 Agent 彻底隐藏与屏蔽选库/透传；`check-i18n` 17/17、9 组定向单测 81/81、`pnpm type-check` 与 `pnpm build` 通过，全量 `pnpm test` 仅剩 `AgentStreamDisplay.vue`/`botmsg.vue`（commit `d93d10ae2`）等 35 项与本次无关的既有基线失败） |
| **Phase 5** | `P5.4` | 引入 ECharts 与问数结果卡片 `OntologyQueryResult.vue` | [x] | `frontend/package.json`, `package-lock.json`, `vite.config.ts`, `types/tool-results.ts`, `ToolResultRenderer.vue`, `AgentStreamDisplay.vue`, `tool-results/ontologyEcharts.ts`, `OntologyQueryResult.vue`, `ontologyQueryResultHelpers.ts`, `ontologyQueryResultHelpers.test.ts`, `i18n`（2026-12-13 已完成：按 `package-lock.json` 安装 `echarts@6.1.0` 并按需注册 Bar/Line/Pie/Scatter 与独立 `vendor-echarts` 异步分包；实现元信息栏/KPI 卡片/ECharts 自适应图表（Tooltip HTML 实体转义防 XSS）/带 UTF-8 BOM 一键导出 CSV 数据表（防电子表格公式注入）与可折叠 SQL 语法高亮复制及 `assumptions` 展示，6 语种文案、`check-i18n` 17/17、8 组相关单测 67/67、`pnpm type-check` 与 `pnpm build` 通过，无新增 `styleGuard` 违规） |
| **Phase 6** | `P6.1` | 多租户、凭据脱敏、SSRF 与 Lite 降级安全回归 | [x] | `middleware/logger.go`, `middleware/logger_test.go`, `connector/types.go`, `dialer_security_test.go`, `service/ontology_database.go`, `service/ontology_compile.go`, `service/ontology_security_test.go`, `handler/ontology_security_test.go`, `database/migration_sqlite_ontology_test.go`（2026-12-13 已完成：补齐 `/api/v1/ontology/databases*` 跳过 HTTP 请求/响应体日志、`redactingConnector` 包装连接池后全方法错误脱敏及编译失败路径明文/URL/JSON/密文兜底脱敏，新增 12 组跨租户/脱敏/SSRF/Lite 降级专项测试；`internal/middleware`、`internal/handler`、`internal/ontology`、`internal/application/service`（Windows 需通过 `CGO_CFLAGS` 提供 `mattn/go-sqlite3` 的 `sqlite3.h` 以编译既有 `sqlite-vec-go-bindings/cgo`）、`TestSQLiteMigrationsExcludeOntologyTables` 与前端 `deploymentCapabilities.test.ts` 12/12 全过；`internal/database/...` 仅既有 `TestMigrationDirectoriesLoad` 与 `TestMigrationSourcesHaveUniqueVersions` 因 Windows `file://` URL 基线失败） |
| **Phase 6** | `P6.2` | 真实 PG + MySQL 端到端智能问数验收套件 | [x] | `internal/ontology/e2e_test.go`, `connector/postgres.go`, `connector/postgres_test.go`, `viz/planner_test.go`（2026-12-13 已完成：新增 6 表业务模型与双模态 SQLite 只读执行夹具 + 环境变量门控真库隔离测试并修复 `pgtype.Numeric` 输出边界转为保留精度 `json.Number` 及真库 LIFO 清理顺序，串联真实 `compiler`、`retrieval`、`sqlguard`、`viz`、`agent.AgentEngine` 跑通 7 大核心场景；`go test -count=1 -v ./internal/ontology/...` 离线 PG & MySQL 14/14 全过，独立临时实例真库复验 PostgreSQL 19.0 7/7 通过（残留 0 Schema）与 MySQL 8.0.36 7/7 通过（残留 0 Database），均使用确定性 LLM 桩） |
| **Phase 6** | `P6.3` | Swagger 契约同步、运维文档与全量收口检查 | [x] | `internal/handler/ontology.go`, `ontology_test.go`, `swagger_response.go`, `internal/ontology/connector/postgres.go`, `postgres_test.go`, `internal/router/ontology_test.go`, `docs/swagger.json`, `docs/swagger.yaml`, `docs/swagger_contract_test.go`, `.env.example`, `website-docs/01-getting-started/04-configuration.md`（2026-12-13 已完成：补齐 `ontology.go` `apperrors.AppError`、导出负载类型及全部 12 个 Ontology 接口 `403` `handler.ErrorMessageResponse`（`{"error":...}`，匹配 RBAC/API-Key 响应），重生成 `docs/swagger.*` 并在 `TestOntologyAPIContract` 校验 12 条操作 `401/403/503` 响应模型与字段及路由 `403` 载荷；`buildPostgresPoolConfig` 显式传入 `host/port/sslmode` 并锁定 `Fallbacks` 主机/端口/SNI 与 `LookupFunc` 透传，避免 `sslmode=prefer` 回退受 `PGHOST`/`PGPORT` 影响；同步 `.env.example` 与 `04-configuration.md` 并集白名单/端口黑名单/域名匹配与模型要求；`./docs/...`、`./internal/ontology/...`、`./internal/router` 与 Ontology 定向 `handler`/`handler/session`/`agent/tools`/`database`/`application/service`（经 `CGO_CFLAGS` 提供 `sqlite3.h`）及前端 `check-i18n`/`type-check`/`build`/Ontology 定向 34/34 全过；Windows/历史基线中后端全量与前端全量仍存在既有非 Ontology 失败） |

---

## 4. 六大阶段细粒度任务拆解

---

### Phase 1：数据底座、连接器与连接管理 API

#### `P1.1` Postgres 数据库迁移与领域类型定义
- **前置依赖**：无（开工前确认 `migrations/versioned/` 最新编号为 `000138`）。
- **目标与涉及文件**：
  - 新增 `migrations/versioned/000139_ontology_core.up.sql` 与 `migrations/versioned/000139_ontology_core.down.sql`；
  - 新增 `internal/types/ontology.go`。
  - 参考源结构：`E:\Code\Projects\Github\auto-ontology\auto_ontology\dal\schema.py` 与 `vdb\postgres.py`。
- **关键约束与坑点**：
  - 创建以下 13 张表，所有业务主表均包含 `tenant_id BIGINT NOT NULL` 与级联删除外键：
    1. `ont_databases`（`id`, `tenant_id`, `name`, `dialect`, `connection_config` 加密存储, `schema_whitelist` `text[]`, `chat_model_id`, `embedding_model_id`, `compile_status`, `last_compiled_at`, `created_by`, `created_at`, `updated_at`；唯一约束 `(tenant_id, name)`）
    2. `ont_schemas`（`id`, `tenant_id`, `database_id`, `name`, `description`, `created_at`；唯一约束 `(database_id, name)`）
    3. `ont_tables`（`id`, `tenant_id`, `schema_id`, `name`, `table_type`, `pk` `text[]`, `is_junction_table`, `row_count_est`, `description`, `description_certified`；唯一约束 `(schema_id, name)`；`pg_trgm` GIN 索引支持 `name` 子串检索）
    4. `ont_columns`（`id`, `tenant_id`, `table_id`, `name`, `data_type`, `is_nullable`, `ordinal_position`, `sample_values` `jsonb`, `distinct_values` `jsonb`, `format`, `is_unique`, `distinct_ratio`, `is_not_useful`, `description`, `description_certified`；唯一约束 `(table_id, name)`；`pg_trgm` GIN 索引）
    5. `ont_foreign_keys`（`tenant_id`, `source_column_id`, `target_column_id`, `last_seen`；联合主键 `(source_column_id, target_column_id)`）
    6. `ont_terms`（`id`, `tenant_id`, `database_id`, `name`, `display_name`, `description`, `synonyms` `text[]`, `generation_status`, `certified`；唯一约束 `(database_id, name)`；`pg_trgm` GIN 索引）
    7. `ont_table_terms`（`tenant_id`, `table_id`, `term_id`；联合主键 `(table_id, term_id)`）
    8. `ont_term_families`（`id`, `tenant_id`, `database_id`, `name`, `pattern`, `term_ids` `text[]`）
    9. `ont_column_attributes`（`id`, `tenant_id`, `term_id`, `column_id`, `name`, `description`, `certified`；唯一约束 `(term_id, column_id)`）
    10. `ont_semantic_fks`（`id`, `tenant_id`, `database_id`, `source_column_id`, `target_column_id`, `source_type`, `is_data_backed`, `is_default_join`；唯一约束 `(source_column_id, target_column_id)`）
    11. `ont_sql_attributes`（`id`, `tenant_id`, `database_id`, `term_id`, `name`, `description`, `sql_expression`, `certified`）
    12. `ont_compilation_runs`（`id`, `tenant_id`, `database_id`, `status`, `stage`, `progress`, `error_message`, `stats` `jsonb`, `started_at`, `finished_at`）
    13. `ont_embeddings`（`id`, `tenant_id`, `database_id`, `object_type`, `object_id`, `content`, `dimension`, `embedding` `halfvec`, `updated_at`；唯一约束 `(database_id, object_type, object_id)`）。
  - 需检查并按需执行 `CREATE EXTENSION IF NOT EXISTS pg_trgm;`（若权限受限应在设计说明中标注），`halfvec` 不在迁移内写死固定维度 HNSW（与现有 `retriever/postgres` 一致，由代码按实际维度动态建局部表达式 HNSW 索引）。
  - 注：字符串列表列（`schema_whitelist`、`pk`、`synonyms`、`term_ids`）在迁移中统一采用 `JSONB NOT NULL DEFAULT '[]'::jsonb`，与 WeKnora 的 GORM/pgx JSONB 约定及 `OntologyStringList` 类型对齐。
  - **严禁改动 `migrations/sqlite/`**。
- **独立验收标准与验证命令**：
  - `go test ./internal/database/...` 全部通过（含 `TestMigrationDirectoriesLoad`）；
  - `go vet ./internal/types/...` 无报错；
  - 检查 `000139_ontology_core.down.sql` 与 `.up.sql` 对称可回滚。

#### `P1.2` PostgreSQL 连接器（SSRF 防护、只读查询与元数据/画像接口）
- **前置依赖**：`P1.1`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/connector/types.go`（定义 `Dialect`、`ConnectionConfig`、`CatalogSnapshot`、`ColumnStats`、`QueryResult` 与 `Connector` 接口）；
  - 新增 `internal/ontology/connector/postgres.go` 与 `internal/ontology/connector/postgres_test.go`。
  - 参考：`E:\Code\Projects\Github\auto-ontology\auto_ontology\connectors\postgres.py`、`base.py`。
- **关键约束与坑点**：
  - 使用 `github.com/jackc/pgx/v5/pgxpool`；因通用 `utils.SSRFSafeDialContext` 禁用 `5432`/`3306` 端口，故在 `dialer.go` 实现专用数据库拨号器 `SafeDBDialContext`（放行 `5432`/`3306` 等数据库端口、禁止非 DB 高危端口与内网/元数据地址、支持 DNS IP 固定防重绑定），并支持 `WEKNORA_ONTOLOGY_DB_ALLOWLIST`（精确主机、`*.domain`、IP、CIDR）与 `SSRF_WHITELIST` 显式放行合法内网库。
  - 实现 `Connector` 全方法：`Dialect`、`Ping`、`ListSchemas`（排除 `pg_catalog`/`information_schema`/`pg_toast`）、`ExtractCatalog`（含主键数组、声明外键、`pg_class.reltuples` 估算行数、布尔化 `is_nullable`）、`SampleTable`、`ProbeDistinctValues`、`CountNonNullBatch`、`VerifyJoin`（含文本强转兜底）、`ExecuteReadOnly`。
  - `ExecuteReadOnly` 必须在 `BEGIN READ ONLY` 事务中设置 `SET LOCAL statement_timeout = '...'`，严格截断超过 `maxRows` 的结果（标记 `Truncated = true`），并对重复列名自动加 `_1` / `_2` 后缀避免 JSON Map 覆盖，单单元格超长截断保护。
  - 所有表名/列名拼装必须使用严格标识符转义（`pgx.Identifier.Sanitize()`）。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/ontology/connector/...` 全部通过（涵盖标识符转义、重复列名去重、截断、SSRF Dialer 拦截、PG 目录 SQL 解析 mock/单元测试；若本地有 PG 实例可附加集成测试 tag）。

#### `P1.3` MySQL 连接器与统一连接器工厂
- **前置依赖**：`P1.2`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/connector/mysql.go`、`internal/ontology/connector/factory.go`、`internal/ontology/connector/mysql_test.go`。
  - 参考：`E:\Code\Projects\Github\auto-ontology\auto_ontology\connectors\mysql.py`。
- **关键约束与坑点**：
  - 因通用 `utils.MySQLSSRFNetwork`（基于 `utils.SSRFSafeDialContext`）默认封禁 `3306` 端口且不支持 `WEKNORA_ONTOLOGY_DB_ALLOWLIST`，故注册专用 MySQL SSRF Dialer `OntologyMySQLSSRFNetwork`（`"tcp-ontology-db-ssrf"`）路由至 `SafeDBDialContext`，放行 `3306` 等数据库端口、执行 DNS IP 固定并统一支持 `WEKNORA_ONTOLOGY_DB_ALLOWLIST` 与 `SSRF_WHITELIST`。
  - 强制使用 `parseTime=true` 与 `multiStatements=false` 防止多语句执行。
  - `ExecuteReadOnly` 开启只读事务（`SET TRANSACTION READ ONLY`），利用 `context.WithTimeout` 与 `/*+ MAX_EXECUTION_TIME(ms) */` 控制超时，同样执行 `maxRows` 硬上限与重复列名去重。
  - `ExtractCatalog` 从 `information_schema.TABLES`/`COLUMNS`/`KEY_COLUMN_USAGE`/`TABLE_CONSTRAINTS` 完整抽取表、视图、列、PK、声明 FK 与估算行数。
  - `factory.go` 提供 `NewConnector(ctx, dialect, decryptedCfg)`，按需返回 PG/MySQL 连接器并做基础参数校验（禁止空 Host/DB）。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/ontology/connector/...` 全部通过；使用 `go-sqlmock` 验证 MySQL 只读事务开启、Catalog 抽取、列名去重与 `VerifyJoin` 行为。

#### `P1.4` 持久化仓储与数据源管理服务（AES-GCM 加密 + Lite 降级）
- **前置依赖**：`P1.1`、`P1.3`。
- **目标与涉及文件**：
  - 新增 `internal/types/interfaces/ontology.go`；
  - 新增 `internal/application/repository/ontology_database.go`、`internal/application/repository/ontology_catalog.go`；
  - 新增 `internal/application/service/ontology_database.go` 及对应 `*_test.go`。
- **关键约束与坑点**：
  - **AES-GCM 加密**：写入密码前调用 `utils.GetAESKey()`；若为空则返回明确错误拒绝保存明文密码（复用 `credential/vault.go` 安全思想）。
  - **更新语义**：更新连接配置时若请求中 `password` 为空（或未提供），保留数据库已有加密密码，不误覆盖为空。
  - **租户强制校验**：所有 Get/Update/Delete/List 必须显式带 `tenant_id` 条件；校验绑定的 `chat_model_id` / `embedding_model_id` 属于当前租户。
  - **Lite 降级**：当检测到当前主库不是 Postgres（如 `gorm.DB.Dialector.Name() != "postgres"`）时，所有方法安全返回 `ErrOntologyUnavailable`，绝不 panic 或执行 PG 专属 SQL。
  - 服务层提供 `TestConnection`（既支持未保存表单直测，也支持已保存连接复用库中密码测试）与 `ListRemoteSchemas`。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/application/repository/... -run Ontology` 与 `go test -v ./internal/application/service/... -run Ontology` 通过；
  - 验证返回 DTO 中绝对不包含明文/密文密码，跨租户查询返回 NotFound。

#### `P1.5` HTTP Handler、路由注册、RBAC/API-Key 鉴权与 DI 装配
- **前置依赖**：`P1.4`。
- **目标与涉及文件**：
  - 新增 `internal/handler/ontology.go` 与 `internal/handler/ontology_test.go`；
  - 新增 `internal/router/ontology.go`；
  - 修改 `internal/router/router.go`、`internal/container/container.go`（按需检查 `internal/router/rbac.go` 或权限配置）。
- **关键约束与坑点**：
  - 提供 REST 接口（全部挂在 `/api/v1/ontology` 下）：
    - `GET /api/v1/ontology/databases`
    - `POST /api/v1/ontology/databases`
    - `GET /api/v1/ontology/databases/:id`
    - `PUT /api/v1/ontology/databases/:id`
    - `DELETE /api/v1/ontology/databases/:id`
    - `POST /api/v1/ontology/databases/test`（未保存配置测试）与 `POST /api/v1/ontology/databases/:id/test`
    - `GET /api/v1/ontology/databases/:id/schemas`
  - 接入 `rbacGuards`（写操作限 Admin/Owner 或对应权限角色，读操作按 workspace 成员权限）及 `apiKeyAuthorizer`。
  - Handler 注释按 WeKnora Swagger 规范编写（为 Phase 6 契约检查打基础）。
  - `container.go` 中需兼容非 Postgres 环境（Lite 模式下服务可初始化为降级实例或安全处理 nil）。
- **独立验收标准与验证命令**：
  - `go test ./internal/handler/... -run Ontology`、`go test ./internal/router/...`、`go test ./internal/container/...` 通过；
  - `go build ./cmd/...` 编译成功。

---

### Phase 2：双引擎 SQL AST 护栏库 `internal/ontology/sqlguard/`

#### `P2.1` 统一查询 IR 定义与 MySQL AST 解析库选型验证
- **前置依赖**：Phase 1 完成。
- **目标与涉及文件**：
  - 新增 `internal/ontology/sqlguard/ir.go`、`internal/ontology/sqlguard/dialect.go`；
  - 更新 `go.mod`、`go.sum`（引入最终选定的纯 Go MySQL 解析器）。
- **关键约束与坑点**：
  - 在写业务代码前，先做最小编译验证：优先测试 `github.com/pingcap/tidb/pkg/parser`（或轻量纯 Go MySQL 8 解析库）在当前 Go 1.26 下的 `go get`、传递依赖、单测编译耗时与语法覆盖率（必须支持 MySQL 8 CTE `WITH`、窗口函数 `OVER (...)`、子查询、`JOIN ... ON/USING`、`HAVING`、`LIMIT`）。
  - `ir.go` 定义方言无关的统一中间结构：`ParsedQuery`、`SelectScope`（支持嵌套作用域）、`TableRef`、`ColumnRef`、`JoinClause`、`Predicate`、`AggregateExpr`、`FuncCall`、`WriteOrLockNode`。
  - 所有上层护栏（`readonly` / `catalog_check` / `fanout` / `empty_result`）只消费 `QueryIR`，不直接耦合底层 Parser 类型。
- **独立验收标准与验证命令**：
  - `go test ./internal/ontology/sqlguard/...` 通过；
  - 在本任务汇报中写明最终选定的 MySQL 解析库版本及其选型验证结论。

#### `P2.2` PG & MySQL 双解析器与只读安全拦截器
- **前置依赖**：`P2.1`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/sqlguard/pg_parser.go`（使用现有 `github.com/pganalyze/pg_query_go/v6`）；
  - 新增 `internal/ontology/sqlguard/mysql_parser.go`；
  - 新增 `internal/ontology/sqlguard/readonly.go`、`internal/ontology/sqlguard/readonly_test.go`。
  - 参考：`E:\Code\Projects\Github\auto-ontology\auto_ontology\retrieval\text_to_sql\react\run_sql.py`（`_WRITING_NODES`、`_FORBIDDEN_FUNCTIONS`）。
- **关键约束与坑点**：
  - 校验必须满足：① 解析失败直接拒绝；② 仅允许单条 SQL 语句（拒绝 `;` 堆叠注入）；③ 根节点只能是 `SELECT`（含 `WITH ... SELECT` / `UNION`）；④ 遍历整棵 AST，拒绝任何内嵌 `INSERT`/`UPDATE`/`DELETE`/`MERGE`/`CREATE`/`DROP`/`ALTER`/`TRUNCATE`/`COPY`/`CALL`/`SELECT INTO`/`FOR UPDATE`/`FOR SHARE`/`LOCK`。
  - 禁用危险函数：
    - PostgreSQL：`currval`/`lastval`/`nextval`/`setval`/`set_config`/`query_to_xml*`/`cursor_to_xml*`、所有 `dblink*`/`lo_*`/`pg_*`（仅显式白名单放行 `pg_typeof`/`pg_column_size`/`pg_size_pretty`）；
    - MySQL：`LOAD_FILE`/`SLEEP`/`BENCHMARK`/`GET_LOCK`/`RELEASE_LOCK`/`IS_FREE_LOCK`/`INTO OUTFILE`/`INTO DUMPFILE`。
  - 必须考虑 `pg_query_nocgo.go` 相关构建标签兼容（如 WeKnora 已有处理，需保持一致）。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/ontology/sqlguard/... -run ReadOnly` 全部通过（需覆盖 PG 与 MySQL 的正常 CTE/窗口查询放行，以及 CTE 写注入、多语句、危险函数、行锁拦截用例）。

#### `P2.3` 目录防幻觉校验、列名模糊纠偏与已见表约束
- **前置依赖**：`P2.2`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/sqlguard/catalog_check.go`、`internal/ontology/sqlguard/catalog_check_test.go`。
  - 参考：`E:\Code\Projects\Github\auto-ontology\auto_ontology\retrieval\text_to_sql\react\run_sql.py`（`find_unknown_names`、`_suggest`、`tables_not_shown`）。
- **关键约束与坑点**：
  - 精确区分**物理表**与**派生名**（CTE 名、子查询别名），派生名不做物理表检查；忽略 `SELECT *`、`COUNT(*)`；对非限定列，若所在作用域存在派生表或属于 `SELECT` 输出列别名（在 `ORDER BY`/`GROUP BY`/`HAVING` 中引用），不得误报"未知列"。
  - 当表名或列名在目录中不存在时，使用 Levenshtein / 编辑距离算法从合法候选列表中找出最多 3 个最接近名称（`did you mean: ...`）。
  - **已见表约束**：当传入 `seenTables` 集合时，若 SQL 引用了本轮 `ontology_retrieve` 从未展示过的物理表，必须明确报错提示先检索该表。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/ontology/sqlguard/... -run Catalog` 全部通过（涵盖 PG/MySQL 双语法：表别名、多表 Join、CTE、子查询输出别名、错列名推荐 Top-3、未检索表拦截）。

#### `P2.4` Join 扇出（Fanout）膨胀检测器
- **前置依赖**：`P2.2`、`P2.3`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/sqlguard/fanout.go`、`internal/ontology/sqlguard/fanout_test.go`。
  - 参考：`E:\Code\Projects\Github\auto-ontology\auto_ontology\retrieval\text_to_sql\react\fanout.py`。
- **关键约束与坑点**：
  - 逐个 `SelectScope` 独立检查（子查询/CTE 已预聚合的不会误伤外层）。
  - 检查聚合函数 `SUM`、`AVG`、`COUNT`（**显式豁免 `COUNT(DISTINCT ...)`、`COUNT(*)` 与窗口函数**）。
  - 判断依据仅以画像事实为准：`KeyProfile` 中声明单列 PK 或 `is_unique == true`（且 `distinct_ratio` 为空或 `== 1.0`）视为唯一；`distinct_ratio != nil && *distinct_ratio < 1.0` 且非单列 PK 视为可重复。
  - 若被 Join 的明细表连接键存在重复，且既未被 `WHERE`/`ON` 锁定为单值（如 `col = literal`、`col IN (one)`）、也未被 `GROUP BY` 包含该表唯一键，则返回清晰的 Fanout 提示（建议子查询/CTE 预聚合或 `COUNT(DISTINCT key)`）。
  - 实现调用方去重状态约定：同一规范化 SQL 最多拒绝 1 次，第二次提交放行。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/ontology/sqlguard/... -run Fanout` 全部通过（覆盖：1:N Join 求和拦截、CTE 预聚合放行、`COUNT(DISTINCT)` 放行、唯一键过滤豁免、同 SQL 二次提交放行）。

#### `P2.5` 空结果自动滤值探针
- **前置依赖**：`P2.3`、`P1.2`/`P1.3`（`connector.Connector`）。
- **目标与涉及文件**：
  - 新增 `internal/ontology/sqlguard/empty_result.go`、`internal/ontology/sqlguard/empty_result_test.go`。
  - 参考：`E:\Code\Projects\Github\auto-ontology\auto_ontology\retrieval\text_to_sql\react\empty_result.py`。
- **关键约束与坑点**：
  - 触发条件：执行返回 0 行；或者无 `GROUP BY` 的全聚合查询仅返回 1 行且全为 `NULL` 或 bare `COUNT` 为 `0`。
  - 从 `WHERE`/`HAVING` 提取最多 4 个单表列与字面量比较谓词（`=`, `IN`, `LIKE`/`ILIKE`, `>`, `>=`, `<`, `<=`, `BETWEEN`），排除含子查询/窗口函数/聚合的条件。
  - 每个谓词通过 `Connector` 只读执行单表探针（严格参数化或安全转义）：若单条件匹配 0 行，则继续探测大小写不敏感匹配值、Top-10 高频样本或 `MIN/MAX` 值域，拼装成可读的纠正证据退回模型。
  - 同一条 SQL 最多探针 1 次；如果所有单条件各自都有行（说明是组合交集为空）或最后一次尝试机会，直接放行不拦截。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/ontology/sqlguard/...` 全包测试通过（Mock `Connector` 验证 0 行结果触发探针、全 NULL/0 聚合触发探针、返回真实枚举样本、二次提交放行）。

---

### Phase 3：离线语义本体编译管线与向量索引

#### `P3.1` Asynq 队列注册与编译任务生命周期骨架
- **前置依赖**：Phase 1 完成。
- **目标与涉及文件**：
  - 修改 `internal/types/task.go`、`internal/types/task_queue_test.go`；
  - 修改 `internal/router/task.go`、`internal/router/sync_task.go`；
  - 新增 `internal/application/service/ontology_compile.go`（与接口定义 `internal/types/interfaces/ontology.go`）。
- **关键约束与坑点**：
  - 在 `internal/types/task.go` 新增 `QueueOntology = "ontology"`（挂载到 `WorkerPoolEnrichment` 或独立权重，不抢占 `QueueDefault`/`QueueChatAttachment`）及 `TypeOntologyCompile = "ontology:compile"`。
  - **防重入与状态机**：同一 `database_id` 已有 `pending`/`running` 编译任务时拒绝重复入队（返回明确冲突提示）；每次触发在 `ont_compilation_runs` 创建记录，支持阶段更新（`ingest` → `per_table` → `cross_table` → `succeeded`/`failed`）。
  - 确认 `router/sync_task.go` 与 `router/task.go` 在 Lite 模式（无 Redis/Postgres）下不崩溃。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/types/... -run Queue` 与 `go test -v ./internal/application/service/... -run OntologyCompile` 通过；
  - `go build ./cmd/...` 成功。

#### `P3.2` Stage 1 Catalog 差分入库与 pgvector 向量存储
- **前置依赖**：`P3.1`、`P1.2`、`P1.3`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/vector/store.go`、`internal/ontology/vector/store_test.go`；
  - 新增 `internal/ontology/compiler/ingest.go`、`internal/ontology/compiler/ingest_test.go`。
  - 参考：`E:\Code\Projects\Github\auto-ontology\auto_ontology\ingestion_service\ingest.py`、`vdb\postgres.py`。
- **关键约束与坑点**：
  - **Vector Store**：向 `ont_embeddings` 写入 `halfvec` 向量；首次写入某维度时检查并异步/安全创建局部表达式 HNSW 索引（`CREATE INDEX IF NOT EXISTS ... USING hnsw ((embedding::halfvec(D)) halfvec_cosine_ops) WHERE dimension = D`），复用 `retriever/postgres` 相同经验避免 pgvector 2000 维限制问题；支持按 `(tenant_id, database_id, object_type, filter)` 进行余弦相似度检索。
  - **Catalog 差分入库**：Upsert `ont_schemas` / `ont_tables` / `ont_columns` / `ont_foreign_keys`；**必须保留 `description_certified = true` 的人工描述**不被覆盖；清理源库已删除的列/表与过期外键（通过 `last_seen` 比对）。
  - 调用 `ModelService.GetEmbeddingModel` 批量生成物理 `table` 与 `column` 向量（表名 + 列名列表 + 描述）。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/ontology/vector/... ./internal/ontology/compiler/... -run Ingest` 通过（含增量同步保留已认证描述、删除过期 FK、Embedding 批处理单测）。

#### `P3.3` Stage 2 Per-Table SQL 数据画像与日期格式推断
- **前置依赖**：`P3.2`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/compiler/profile.go`、`internal/ontology/compiler/date_format.go`、`internal/ontology/compiler/profile_test.go`。
  - 参考：`E:\Code\Projects\Github\auto-ontology\auto_ontology\semantic\visit_enter.py`、`date_format.py`。
- **关键约束与坑点**：
  - 对每张表抽样最多 1,000 行计算每个非大对象列的 `distinct_ratio` 与 `is_unique`（`>= 0.95` 为 true）。
  - 对低基数字符串/枚举列（例如基数 `<= 30`）采集高频 `sample_values`（JSONB）；对疑似外键/主键列额外保存底部有序 `distinct_values`（供 Stage 3 语义外键对比值域）。
  - 对样本中全 NULL 的列，按每 500 列合并为一条 `COUNT(col)` 语句探测是否整表全空；全空列记为无样本值。
  - `date_format.go` 使用纯 Go 正则/规则从样本识别日期/时间存储格式（如 `YYYY-MM-DD`、`YYYY/MM/DD`、`YYMMDD`、`YYYYMMDD`、`YYYY-MM-DD HH:MM:SS` 等）并写入 `ont_columns.format`（日期列不把样本值混入枚举展示，避免误导模型）。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/ontology/compiler/... -run "Profile|DateFormat"` 全部通过。

#### `P3.4` Stage 2 Per-Table LLM 语义提炼（外键候选、桥表、列描述、Term）
- **前置依赖**：`P3.3`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/compiler/table_semantic.go`、`internal/ontology/compiler/prompts.go`、`internal/ontology/compiler/json_helper.go`、`internal/ontology/compiler/table_semantic_test.go`。
  - 参考：`E:\Code\Projects\Github\auto-ontology\auto_ontology\semantic\fk_suggester.py`、`deterministic.py`、`term_extractor.py`。
- **关键约束与坑点**：
  - 并发控制：表级并发 3（`errgroup.SetLimit(3)`），全局 LLM 调用信号量上限 6。
  - 增量模式：若某张表在 `ont_table_terms` 中已有非 fallback Term，则跳过 LLM 重编，保护既有/人工编辑成果；全量重编模式才重置非认证内容。
  - 使用数据库绑定的 `chat_model_id`（通过 `ModelService.GetChatModel`），封装健壮的 JSON 提取与解析失败重试（兼容不同模型返回 Markdown 代码块或非严格 JSON）。
  - 产出：候选外键、是否关联桥表 `is_junction_table`、列业务描述与无用列标记 `is_not_useful`、业务概念 `ont_terms`（名称、展示名、描述、同义词）及向量化入库。单表 LLM 彻底失败时写入 `generation_status = 'fallback'` 占位 Term 并记日志，不中断整库编译。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/ontology/compiler/... -run TableSemantic` 全部通过（Mock `chat.Chat` 与 `Embedder`，验证并发限制、JSON 容错、增量跳过、fallback 占位）。

#### `P3.5` Stage 3 Cross-Table 语义外键实数验证、表族、列属性描述与编译/浏览 API
- **前置依赖**：`P3.4`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/compiler/term_families.go`、`internal/ontology/compiler/semantic_fk.go`、`internal/ontology/compiler/compile.go` 及测试；
  - 扩展 `internal/application/service/ontology_compile.go`、`internal/handler/ontology.go`、`internal/router/ontology.go`。
  - 参考：`E:\Code\Projects\Github\auto-ontology\auto_ontology\semantic\compile.py`、`term_families.py`、`semantic_fk.py`、`attribute_descriptions.py`。
- **关键约束与坑点**：
  - `term_families`：纯规则识别共享前缀/后缀且列结构高度重合的同构表（如 `orders_2024` / `orders_2025`），归入 `ont_term_families`，防止语义外键跨族乱连。
  - `semantic_fk`：声明外键直接记 `source_type='declared', is_data_backed=true`；LLM 候选外键通过向量检索目标列 + LLM 选择 + `distinct_values` 交集初筛 + **调用 `Connector.VerifyJoin` 在真实库执行 `JOIN ... LIMIT 1`（不匹配时强转文本重试）确认有交集才存库**；多条路径选出默认 Join（`is_default_join=true`）。
  - 生成 `ont_column_attributes` 与一句话属性描述，将 `term` 与 `column_attribute` 全部向量化写入 `ont_embeddings`。
  - 新增 API 路由：
    - `POST /api/v1/ontology/databases/:id/compile`（支持 `mode: incremental | full`）
    - `GET /api/v1/ontology/databases/:id/compile/status`
    - `GET /api/v1/ontology/databases/:id/catalog`（树状/分页返回 Schema → Table → Column + 画像统计）
    - `GET /api/v1/ontology/databases/:id/terms`（返回 Terms、关联表/列属性、语义外键关系）
- **独立验收标准与验证命令**：
  - `go test -v ./internal/ontology/compiler/...`、`go test ./internal/handler/... -run Ontology` 通过；
  - 端到端 Mock 编译管线测试跑通 Stage 1→2→3 并更新 `ont_compilation_runs` 状态为 `succeeded`。

---

### Phase 4：在线检索、图寻路、图表推荐与 Agent 工具链

#### `P4.1` 双路混合检索与物理未覆盖兜底
- **前置依赖**：Phase 3 完成。
- **目标与涉及文件**：
  - 新增 `internal/ontology/retrieval/search.go`、`internal/ontology/retrieval/search_test.go`。
  - 参考：`E:\Code\Projects\Github\auto-ontology\auto_ontology\retrieval\text_to_sql\react\catalog.py`（`_meaning_hits`、`_uncovered_physical_hits`、`_name_hits`）。
- **关键约束与坑点**：
  - **纯确定性，禁止在检索工具内调用 LLM**。
  - **路径 A（语义向量召回）**：对 `ont_embeddings` 中 `term`（Top 8）、`column_attribute`（Top 15）、`sql_attribute`（Top 3）做余弦检索（按 `tenant_id` 与本轮允许的 `database_ids` 过滤）。
  - **路径 B（物理兜底召回）**：检索 `table` / `column` 物理向量，过滤掉已被语义层覆盖的对象（专补外键列和无 Term 的关联桥表）。
  - **路径 C（名称精确/子串召回）**：解析查询中反引号 `` `...` `` / 双引号 `"..."` 包裹的词，以及含下划线/连字符/数字/内部大写的标识符（或单词查询），对表名/列名/Term 名走 `ILIKE` / `pg_trgm` 精确与分词子串匹配（防止代码型字段如 `CDSCode` 被向量漏召回）。
  - 所有命中结果按表/列去重并保留来源分数与关联上下文。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/ontology/retrieval/... -run Search` 全部通过（涵盖中英文语义、反引号代码字段精确匹配、未覆盖外键列兜底、多库作用域隔离）。

#### `P4.2` 一跳图扩展与跨表最短 Join 路径 BFS（含 `purpose=information`）
- **前置依赖**：`P4.1`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/retrieval/join_graph.go`、`internal/ontology/retrieval/format.go`、`internal/ontology/retrieval/join_graph_test.go`。
  - 参考：`E:\Code\Projects\Github\auto-ontology\auto_ontology\dal\attributes.py`（`find_join_path`）、`react\catalog.py`、`react\information.py`。
- **关键约束与坑点**：
  - **BFS 最短 Join 路径**：基于 `ont_foreign_keys` 与 `ont_semantic_fks`（仅使用 `is_data_backed = true` 或声明外键）构建无向表连接图；对本次检索新引入的表，计算其到本轮 `seenTables` 已有表的最短 Join 跳数与精确 `t1.col = t2.col` 条件（路径深度上限控制如 <= 6 跳表）。
  - **一跳扩展与预算截断**：遵循 `auto-ontology` 紧凑渲染原则——单次最多引入 6 张新表、宽表最多展示 25 列（优先展示 PK、FK、命中列、描述列，跳过 `is_not_useful = true` 的列）、展示样本值（最多 5 个）与日期 `format`、同构兄弟表信息、已关联 `sql_attribute`，单次返回文本硬截断在 8,000 字符内。
  - **信息咨询模式（`purpose="information"`）**：直接渲染 Term 定义、同义词、映射物理表/列与指标公式（空 query 列出库内所有表与核心 Term 概览），无需后续跑 SQL。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/ontology/retrieval/...` 全包通过（覆盖：3 跳以上多表 BFS 路径、宽表列裁剪、8000 字符上限、`is_not_useful` 过滤、`purpose=information`）。

#### `P4.3` 图表推荐引擎 `internal/ontology/viz/`
- **前置依赖**：无强依赖（可与 `P4.1`/`P4.2` 独立验证）。
- **目标与涉及文件**：
  - 新增 `internal/ontology/viz/spec.go`、`internal/ontology/viz/planner.go`、`internal/ontology/viz/planner_test.go`。
  - 参考：`E:\Code\Projects\Github\auto-ontology\auto_ontology\retrieval\text_to_sql\visualization\analyze.py`、`chart_specs.py`、`prompts.py`。
- **关键约束与坑点**：
  - 定义 `ChartSpec` 结构体：`Type`（`kpi` / `bar` / `line` / `pie` / `scatter`）、`Title`、`Subtitle`、`XField`、`YFields`、`SeriesField`、`Data` / `Options`（供前端直接映射 ECharts 或 KPI 卡片）。
  - 两步轻量判定：① 判定适合 `table` 还是 `chart`（明细清单类优先表格，趋势/对比/占比/单值指标适合图表）；② 若为 `chart` 则生成推荐字段映射并做严格结构校验（字段名必须真实存在于查询结果列中）。
  - **单行强制 KPI**：当结果只有 1 行且含数值列时，强制输出 `kpi` 类型，避免模型随机生成一根柱子的柱状图。
  - **软失败原则**：空结果、超时、JSON 解析失败或字段校验不通过时返回 `nil, nil`，绝不中断主问答与表格返回。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/ontology/viz/...` 全部通过（覆盖单行 KPI 强制、多行柱/折/饼推荐、明细表跳过、非法字段与模型故障软降级）。

#### `P4.4` 三个 ReAct 问数工具与请求级状态机
- **前置依赖**：`P4.2`、`P4.3`、Phase 2（`sqlguard`）。
- **目标与涉及文件**：
  - 新增 `internal/agent/tools/ontology_state.go`、`ontology_retrieve.go`、`ontology_run_sql.go`、`ontology_submit.go` 及对应 `*_test.go`；
  - 修改 `internal/agent/tools/definitions.go`、`internal/agent/tools/catalog.go`（同步检查 `tool_policy_coverage_test.go`）。
- **关键约束与坑点**：
  - `OntologyTurnState`（单次请求共享、并发安全）：记录 `DatabaseIDs`、`seenTables`、`sqlRuns`（默认上限 10）、`fanoutRetriedSQL`、`emptyProbedSQL`、`lastRunSQL` & `lastRunResult`（`submit` 与上次 `run_sql` 相同则复用结果不重复打库）、重复 tool call 检测。
  - `ontology_retrieve`：参数 `query`、`kinds`（可选 `term`/`attribute`/`definition`）、`purpose`（`sql`/`information`）、`database_id`（多库绑定时可选指定）。
  - `ontology_run_sql`：参数 `database_id`（单库绑定时自动缺省填充）、`sql`；依次过 `CheckReadOnly` → `CheckCatalog(seenTables)` → `ExecuteReadOnly(maxRows=100)`。
  - `ontology_submit`：参数 `database_id`、`sql`（`information` 模式允许为空）、`response`、`assumptions`；依次过 `CheckReadOnly` → `CheckCatalog(seenTables)` → `CheckFanout` → 执行/复用缓存 → `ProbeEmptyResult` → `viz.PlanChart`；最终 `ToolResult.Data` 固定包含 `display_type: "ontology_query_result"`、`database_id`、`database_name`、`dialect`、`sql`、`columns`、`rows`、`row_count`、`truncated`、`chart_spec`、`used_terms`、`assumptions`。
  - 工具常量定义：`ToolOntologyRetrieve = "ontology_retrieve"`、`ToolOntologyRunSQL = "ontology_run_sql"`、`ToolOntologySubmit = "ontology_submit"`，新增工具组 `ToolGroupOntology = "ontology"`。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/agent/tools/... -run "Ontology|ToolPolicy"` 全部通过（Mock Connector/Retriever/Planner 验证完整状态机、预算扣减、结果缓存、Fanout/Empty 退回重写与最终结构化输出）。

- [x] **`P4.5` 接入 `AgentEngine`、内置问数 Agent 与对话绑定透传**
- **前置依赖**：`P4.4`。
- **目标与涉及文件**：
  - 修改 `internal/types/agent.go`、`internal/types/custom_agent.go`、`internal/types/custom_agent_builtin.go`（或内置 Agent 注册所在文件，先定位确认）；
  - 修改 `internal/application/service/custom_agent.go`、`internal/application/service/agent_service.go`、`internal/application/service/session_agent_qa.go`、`internal/handler/session/qa.go`、`internal/agent/prompts.go` 及相关测试。
- **关键约束与坑点**：
  - 在 `CustomAgentConfig` 与运行时 `AgentConfig`、QA 请求体中新增 `ontology_database_ids []string`。
  - 在服务端解析阶段校验每个 `database_id` 必须属于当前 `tenant_id`（越权直接拒绝），并将库元数据（名称、方言、简介）注入 `runtime_context` 提示词。
  - 仅当存在有效 `ontology_database_ids` 且配置允许工具（或使用内置问数 Agent）时，注册 3 个问数工具并挂载极简系统提示词（参考 `auto-ontology/retrieval/text_to_sql/react/prompts.py`：强调先 `ontology_retrieve` 再写 SQL、利用 `ontology_run_sql` 验证取值、最后 `ontology_submit` 提交，避免堆砌长规则降低模型准确率）。
  - 注册内置 Agent `BuiltinDataOntologyID = "builtin-data-ontology"`（智能问数助手，绑定 `ToolGroupOntology` + `ask_user` + `thinking`）；普通自定义 Agent 勾选 `ontology` 工具并绑定业务库 + 知识库时可同时挂载两套工具实现混合问答。
- **独立验收标准与验证命令**：
  - `go test ./internal/agent/... -run "Prompt|Engine|Ontology"`、`go test ./internal/application/service/... -run "Agent|Ontology"`、`go test ./internal/handler/session/...` 通过。

---

### Phase 5：前端数据本体管理与对话图表可视化

#### [x] `P5.1` 部署能力开关、前端 API 层、路由与侧边栏一级菜单（2026-12-13 已完成）
- **前置依赖**：Phase 1（及 Phase 3 API 可用）。
- **目标与涉及文件**：
  - 修改 `internal/handler/deployment_capabilities.go`（新增 `ontology` 能力标识：标准版 Postgres 启用、Lite 模式 `supported: false`）；
  - 修改 `frontend/src/config/deploymentCapabilities.ts`、`frontend/src/router/index.ts`、`frontend/src/components/menu.vue`；
  - 新增 `frontend/src/api/ontology/index.ts` 与 `frontend/src/types/ontology.ts`；
  - 同步更新 `frontend/src/i18n/locales/*.ts`（覆盖所有语言文件）。
- **关键约束与坑点**：
  - 能力键参考现有 `settings.sandbox.docker` 的 fail-closed/capability 策略，在 Lite 模式下彻底隐藏「数据本体 / 智能问数」一级菜单与路由访问。
  - 新增国际化 key 后必须运行 i18n 审计测试确保各语言包零缺失。
- **独立验收标准与验证命令**：
  - `go test ./internal/handler/... -run DeploymentCapabilities` 通过；
  - 在 `frontend/` 目录运行 `pnpm check-i18n` 与 `pnpm type-check` 通过。

#### [x] `P5.2` 数据连接管理与语义本体概览页（2026-12-13 已完成）
- **前置依赖**：`P5.1`、Phase 3 API。
- **目标与涉及文件**：
  - 新增 `frontend/src/views/ontology/OntologyList.vue`、`DatabaseFormModal.vue`、`OntologyDetail.vue`、`CompilationProgress.vue` 及对应状态测试。
- **关键约束与坑点**：
  - **连接表单**：支持选择方言（PostgreSQL / MySQL）、Host/Port/Database/Username/Password、SSL 模式；编辑时密码留空表示保持原密码；提供「测试连接」与「拉取并勾选 Schema 白名单」交互；支持选择该库编译专用的 Chat 模型与 Embedding 模型。
  - **编译控制台**：展示当前编译状态与最后编译时间；支持「增量编译」与「全量重编」按钮，运行中轮询 `/compile/status` 展示阶段进度条（`ingest` → `per_table` → `cross_table`）与失败错误信息。
  - **语义目录浏览器**：左侧 Schema/Table 树，右侧展示列元数据（类型、唯一率、`sample_values`、日期 `format`、描述、语义外键关系）及提炼出的 Terms 列表（V1 只读预览，样式与 WeKnora 现有 TDesign 风格一致）。
- **独立验收标准与验证命令**：
  - `cd frontend && pnpm type-check && pnpm build` 通过；手动验证（或单测验证）列表、弹窗校验、状态轮询逻辑正确。

#### [x] `P5.3` Agent 编辑器与聊天输入栏绑定业务数据库（2026-12-13 已完成）
- **前置依赖**：`P5.1`、`P4.5`。
- **目标与涉及文件**：
  - 修改 `frontend/src/views/agent/AgentEditorModal.vue`（及对应类型/测试文件）；
  - 修改聊天页输入区组件（定位 `frontend/src/views/chat/` 或 `creatChat/` 中的工具/知识库选择器）。
- **关键约束与坑点**：
  - `AgentEditorModal.vue` 适配新工具组 `ontology` 展示，并增加「绑定业务数据库」多选下拉框（保存至 `config.ontology_database_ids`）。
  - 对话输入栏允许在发起对话时临时勾选/切换业务数据库（与知识库 `@` / 选择器并列清晰区分），并在调用 QA 接口时透传 `ontology_database_ids`。
  - 当检测到选择的是 `builtin-data-ontology` 且未绑定任何业务库时，给出友好的引导提示。
- **独立验收标准与验证命令**：
  - `cd frontend && pnpm type-check && pnpm test && pnpm build` 通过。

#### [x] `P5.4` 引入 ECharts 与对话问数结果卡片 `OntologyQueryResult.vue`（2026-12-13 已完成）
- **前置依赖**：`P5.1`、`P4.4`。
- **目标与涉及文件**：
  - 修改 `frontend/package.json`（安装 `echarts` 并按需注册核心模块：Bar/Line/Pie/Scatter + Grid/Tooltip/Legend/Title，控制包体积）；
  - 修改 `frontend/src/types/tool-results.ts`、`frontend/src/views/chat/components/ToolResultRenderer.vue`；
  - 新增 `frontend/src/views/chat/components/tool-results/OntologyQueryResult.vue` 及辅助函数单元测试（如 CSV 导出、图表配置转换）。
- **关键约束与坑点**：
  - 卡片顶部展示：目标数据库名（方言标签）、返回行数（若 `truncated=true` 提示已截断）、所用业务术语标签；
  - 支持**图表 / 数据表 Tab 切换**：
    - `chart_spec.type === 'kpi'` 时渲染醒目的数值 KPI 卡片；
    - 其他类型通过 ECharts 渲染自适应宽度的交互图表（支持窗口 resize 自适应与容器销毁清理）；
    - 数据表支持列自适应展示与滚动，表格底部或右上角提供**一键导出 CSV**（含 UTF-8 BOM `\uFEFF`，正确处理含逗号/双引号/换行的单元格）；
  - **可折叠 SQL 面板**：默认折叠或紧凑展示生成 SQL，支持语法高亮与一键复制，展示假设说明（`assumptions`）。
- **独立验收标准与验证命令**：
  - `cd frontend && pnpm type-check && pnpm test && pnpm build` 通过。

---

### Phase 6：端到端验收、安全加固与文档收口

#### [x] `P6.1` 多租户越权、凭据脱敏、SSRF 与 Lite 降级安全回归（2026-12-13 已完成）
- **前置依赖**：Phase 1 ~ Phase 5 全部完成。
- **目标与涉及文件**：
  - 补充跨模块安全回归测试（`internal/handler/ontology_security_test.go`、`internal/application/service/ontology_security_test.go`、`internal/database/migration_sqlite_ontology_test.go`）。
- **关键约束与坑点**：
  - 验证租户 A 无法查看、修改、编译、或在对话中绑定租户 B 的 `ont_databases`（包括直接传 `ontology_database_ids` 越权攻击）。
  - 验证所有 GET/LIST/详情/报错日志中均不出现明文或密文密码。
  - 验证未授权内网 IP（如 `127.0.0.1` / `169.254.169.254` / `10.0.0.1` 在默认严格模式下）被 SSRF Dialer 拦截。
  - 验证 `DB_DRIVER=sqlite`（Lite 模式）下服务初始化、迁移、系统能力接口、`AgentService` 均正常运行且无报错，Lite 前端不渲染入口。
- **独立验收标准与验证命令**：
  - `go test -v ./internal/handler/... -run Ontology`、`go test -v ./internal/database/...`、`go test -v ./internal/ontology/...` 全部通过。

#### [x] `P6.2` 真实 PostgreSQL + MySQL 端到端问数验收套件（2026-12-13 已完成）
- **前置依赖**：`P6.1`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/e2e_test.go`（使用 build tag 或环境变量控制真实 PG/MySQL 测试实例，并附带内置可离线跑通的集成验证夹具）。
- **关键约束与坑点**：
  - 构造贴近真实业务的测试库（例如：`customers`、`orders`、`order_items`、`products`、`regions`，故意去掉部分外键约束、混入 `YYMMDD` 日期字符串列与多状态枚举列，再加一张无描述纯桥表）。
  - 验证完整 7 大核心场景：
    1. 连接测试与全量编译（产出 Term、画像、实数确认的语义外键）；
    2. 多表 Join 聚合问数（返回正确 SQL + 行数据 + 图表）；
    3. 错列名自纠（`sqlguard` 拦截并给出纠偏建议，Agent 下一轮修正成功）；
    4. Join 扇出拦截自纠（1:N `SUM` 被 `Fanout` 退回，Agent 改用 CTE 预聚合通过）；
    5. 空结果滤值探针自纠（故意查大小写/编码不匹配的过滤词，探针返回真实值后修正成功）；
    6. 元数据问答（`purpose=information` 不执行 SQL 直接准确回答表结构与概念）；
    7. 文档知识库 + 业务数据库混合问答（同一会话同时调用 `search_knowledge` 与 `ontology_*`）。
- **独立验收标准与验证命令**：
  - 运行离线夹具测试全过；如本机具备 PG + MySQL + LLM 环境，跑通真库 E2E 用例并记录测试结果报告。

#### [x] `P6.3` Swagger 契约同步、配置运维文档与全量收口检查（2026-12-13 已完成）
- **前置依赖**：`P6.2`。
- **目标与涉及文件**：
  - 更新 Swagger 生成文档（`docs/swagger.json`、`docs/swagger.yaml`、`docs/docs.go`，按项目 Makefile / `swag` 命令生成）；
  - 补充部署与配置说明文档（`.env.example` / `docs/` 中说明 AES 加密密钥、内网业务库 SSRF 白名单配置、编译模型要求）；
  - 更新本文档所有状态勾选并收口。
- **独立验收标准与验证命令**：
  - `go test ./docs/...`（`swagger_sync_test.go`、`swagger_contract_test.go`）全部通过；
  - `go test ./internal/ontology/... ./internal/agent/... ./internal/application/... ./internal/handler/... ./internal/router/... ./internal/database/...` 通过；
  - `cd frontend && pnpm check-i18n && pnpm type-check && pnpm test && pnpm build` 通过；
  - `git status --short` 与 `git diff --check` 无空白错误与临时残留文件。

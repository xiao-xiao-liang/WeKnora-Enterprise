# WeKnora 智能问数 V2（Phase 9：企业数仓方言扩展、定时增量编译调度与历史 SQL 挖掘）实施规划与任务清单

> 本文档承接 V1 蓝图 [ontology-text2sql-plan.md](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/docs/design/ontology-text2sql-plan.md)（Phase 1 ~ Phase 6）、V2 Phase 7 蓝图 [ontology-v2-phase7-plan.md](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/docs/design/ontology-v2-phase7-plan.md)（`P7.1` ~ `P7.7`）以及 V2 Phase 8 蓝图 [ontology-v2-phase8-plan.md](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/docs/design/ontology-v2-phase8-plan.md)（`P8.1` ~ `P8.7` 已全部在 `main` 完成），作为 **智能问数 V2 · Phase 9** 的唯一权威执行蓝图与进度追踪文档。
>
> **核心工作流约定**：每次仅执行 **1 个小任务**（`P9.1` ~ `P9.7`），完成编码、跑通该任务规定的全部验收命令并更新本文档进度表后，**立即停下来等待人工验收**，确认通过后再继续下一个小任务。

---

## 新对话启动 Prompt 模板（复制即可使用）

```text
请先阅读 docs/design/ontology-v2-phase9-plan.md，严格遵守文档中的「全局约束」与「逐项验收工作流（SOP）」。

本次对话负责执行 Phase 9 的当前首个未完成小任务（请先检查第 3 节进度表确认任务编号，例如 P9.1），仅执行这 1 个小任务：
1. 完成该小任务的设计对齐、代码编写与对应单元测试/集成测试；
2. 运行该小任务列出的全部验收命令并确保通过；
3. 更新 docs/design/ontology-v2-phase9-plan.md 中该小任务的勾选状态（附完成日期与简要验证记录）；
4. 汇报修改文件、关键实现与命令输出摘要，然后立即停下等待我验收确认，不要自动开始下一个小任务。
```

---

## 1. V2 路线图定位与 Phase 9 范围边界

### 1.1 V2 四阶段演进全景

| 阶段 | 优先级 | 主题 | 状态 / 核心目标 |
| :--- | :--- | :--- | :--- |
| Phase 7 | P0 | 人机协同认证工作台 + 指标口径层 + 关系图谱 | 已完成（`Draft -> 人工修正 -> Certify 锁定 -> 即时生效` 闭环、`ont_sql_attributes` 与 ECharts 关系图谱） |
| Phase 8 | P0 / P1 | 文件问数可视化统一 + 模型分层/精排 + PII 治理 + 可回答性预检 | 已完成（`data_analysis.go` 卡片统一、`fast_chat_model_id` / `rerank_model_id`、四道 PII 防线与 `check_answerable`） |
| **Phase 9（本文档范围）** | **P1** | **企业数仓方言扩展 + 定时增量编译调度 + 历史 SQL 挖掘** | **扩展 Doris/StarRocks、DuckDB、ClickHouse、SQL Server（MSSQL）四类连接器与 AST 护栏，落地 Cron 增量编译调度与历史 SQL 候选挖掘闭环** |
| Phase 10（后续） | P2 | 开放生态与定量评测 | MCP Server / CLI 暴露语义层、Apache Ossie YAML 导入导出、真实 LLM 基准评测框架（对标 `auto-ontology-eval`） |

### 1.2 Phase 9 显式 Non-Goals（本阶段不做）

- 暂不纳入海外云数仓（Snowflake / BigQuery / Databricks / Trino，后续按需沿用本阶段沉淀的“连接器 + `sqlguard.Parser`”抽象增量扩展）；
- 不在 `mcp-server/` 或 `cli/` 中暴露本体工具（归 Phase 10）；
- 不做 Apache Ossie YAML 导入导出或真实 LLM 基准评测框架（归 Phase 10）；
- **严禁改动 `migrations/sqlite/`**（Lite 模式继续优雅禁用 Ontology、定时调度器与历史挖掘任务）。

---

## 2. 核心架构定稿（不可违背的全局约束）

1. **新方言强制 AST 护栏与协议级只读防线（绝不退化为正则黑名单）**
   - 每新增一种方言（`doris`、`duckdb`、`clickhouse`、`mssql`），必须同步实现 `sqlguard.Parser` 并产出完整 `ParsedQuery` IR（含 `SelectItem.ReferencedColumns` 与 `IsCountAggregate`），确保既有的只读拦截、目录防幻觉、Join Fanout、空结果探针以及 Phase 8 的 PII 四道防线对全部 **6 种方言** 100% 生效。
   - **四类新增方言连接与安全红线**：
     - **Doris / StarRocks（`doris`）**：复用 `go-sql-driver/mysql` 与专用 `OntologyMySQLSSRFNetwork`（路由至 `SafeDBDialContext`），默认端口 `9030`；查询前通过会话变量 `SET query_timeout = ...` + `context.WithTimeout` + `maxRows` 限制资源（不依赖 Doris 不支持的 `SET TRANSACTION READ ONLY`）；`sqlguard` 封禁 `INTO OUTFILE`、`LOAD_FILE`、`s3`、`hdfs`、`http`、`local` 等外部表函数与写入/导出节点。
     - **DuckDB（`duckdb`）**：复用 `go.mod` 已有的 `github.com/duckdb/duckdb-go/v2 v2.10502.0` 与 `pg_query_go`（PG 兼容 SQL 语法）；**本地文件防路径遍历/LFI 红线**：必须通过环境变量 `WEKNORA_ONTOLOGY_DUCKDB_ALLOWLIST_DIR` 配置允许根目录（未配置时默认 fail-closed 拒绝），经 `filepath.Clean` + `filepath.EvalSymlinks` 校验真实绝对路径严格位于白名单目录内且为常规 `.duckdb` / `.db` 文件；打开连接强制 `access_mode=READ_ONLY` 并立即执行 `SET enable_external_access = false; SET allow_community_extensions = false; SET lock_configuration = true;`，`sqlguard` 同时封禁 `read_csv` / `read_parquet` / `read_json` / `httpfs` / `ATTACH` / `COPY` 等外部访问函数与语句。
     - **ClickHouse（`clickhouse`）**：采用 `github.com/ClickHouse/clickhouse-go/v2`（自定义 `DialContext` 路由至 `SafeDBDialContext`），默认端口 `9000`（兼容 `9440` / `8123` / `8443`）；查询协议级强制下发 `SETTINGS readonly = 1, max_execution_time = ..., max_result_rows = ..., result_overflow_mode = 'break'`；`sqlguard` 封禁 DDL/DML/`SYSTEM`/`KILL`/`EXCHANGE`/`ATTACH` 及 `url`、`remote`、`remoteSecure`、`s3`、`s3Cluster`、`hdfs`、`file`、`mysql`、`postgresql`、`jdbc`、`odbc`、`mongodb`、`redis`、`executable`、`cluster`、`sleep` 等 SSRF 与本地文件读取函数。
     - **SQL Server / MSSQL（`mssql`）**：采用 `github.com/microsoft/go-mssqldb`（自定义 `Dialer` 路由至 `SafeDBDialContext`），默认端口 `1433`，连接参数强制 `ApplicationIntent=ReadOnly` 并下发 `SET TRANSACTION ISOLATION LEVEL READ UNCOMMITTED` + `SET LOCK_TIMEOUT`；`sqlguard.QuoteIdentifier` 使用 `[ident]`（将内部 `]` 转义为 `]]`）；`sqlguard` 封禁 `INSERT`/`UPDATE`/`DELETE`/`MERGE`/`EXEC`/`EXECUTE`/`SELECT ... INTO`/`BULK INSERT`/`WAITFOR`/`OPENROWSET`/`OPENDATASOURCE`/`OPENQUERY`/`xp_*`/`sp_*`。

2. **定时增量编译调度契约（多实例安全 + 人工资产零破坏）**
   - 复用 WeKnora 既有 `github.com/robfig/cron/v3` + Asynq + `cleaner.RegisterWithName` 模式（参考 [scheduler.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/datasource/scheduler.go) 与 [container.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/container/container.go) 中的 `startDataSourceScheduler`）；
   - **双层去重防并发**：① 确定性 `asynq.TaskID`（`ont-sync:<db_id>:<YYYYMMDDHHMM>`）防止多副本在同一分钟重复入队；② 复用 `OntologyCompileService.TriggerCompile` 内部基于数据库行锁的原子 `TryStartCompilationRun`，已有排队或执行中任务时静默跳过；
   - 定时调度**严格只触发 `incremental` 模式**，100% 保留 Phase 7/8 所有 `certified` 描述、`manual`/`certified`/`is_rejected` 语义外键、`certified` 表族、`ont_sql_attributes` 与 `pii_certified` 策略；
   - Cron 表达式校验禁止高频风暴（强制相邻两次触发最小间隔 >= 15 分钟），支持 IANA 时区（经 `time.LoadLocation` 校验，默认 `UTC`）；Lite 模式不启动调度器。

3. **历史 SQL 挖掘“先候审、后入库”安全契约**
   - 挖掘产出的候选语义外键与候选指标**绝不直接写入**正式 `ont_semantic_fks` / `ont_sql_attributes` 或参与生产检索/BFS Join 图，必须落入 `ont_mining_candidates`（初始状态 `pending`）；管理员审阅点击「采纳」后统一经 `OntologyGovernanceService`（`CreateManualSemanticFK` / `CreateSQLAttribute`）写入正式本体并触发单对象即时重向量化；点击「拒绝」后保留记录指纹防止后续重复推荐；
   - **PII 字面量脱敏**：历史 SQL 在落库样本与送入 LLM 归纳前必须经过字面量脱敏（`miner/redact.go` 将 `WHERE`/`HAVING`/`ON` 中的字符串与数字字面量替换为 `?`），严禁将生产查询日志里的真实客户信息或敏感筛选值发送给大模型；
   - **候选指标护栏校验**：每条产出的候选指标必须通过 `sqlguard.CheckReadOnly` + `sqlguard.CheckCatalog` + `sqlguard.CheckPII`，严禁生成引用 `pii_policy = block` 列的候选指标。

4. **多租户、RBAC 与 Lite 降级红线**
   - 所有新增表（`ont_query_history_runs`、`ont_mining_candidates`）必带 `tenant_id` 与 `database_id` 外键级联删除，所有读写接口强制 `tenant_id + database_id` 联合归属校验防 IDOR；
   - 读接口（`GET /query-history/runs`、`GET /query-history/candidates`）限 `Viewer+`，写接口（`PUT /schedule`、`POST /query-history/mine`、`POST /query-history/candidates/:candidate_id/review`）限 `Admin+`，全部挂载于 `g.apiKeyGroup(..., apiKeyFullAccess())`；
   - Lite 模式（`DB_DRIVER=sqlite`）下全部新增接口返回 `types.ErrOntologyUnavailable`（HTTP 503），Asynq 任务注册为安全 no-op。

---

## 3. 全局进度追踪总表

| 任务 ID | 任务名称 | 状态 | 核心交付产物 |
| :--- | :--- | :--- | :--- |
| `P9.1` | Phase 9 增量迁移、定时调度与历史挖掘领域模型扩展 | [x] (2026-12-19: 已完成 000142 PG 迁移与复合外键约束（uq_ont_databases_tenant_id / fk_ont_query_history_runs_tenant_db / uq_ont_query_history_runs_tenant_db_id / fk_ont_mining_candidates_tenant_db / fk_ont_mining_candidates_tenant_db_run）、6 调度列/2 张挖掘表、方言常量与分阶段开关、Cron 最小 15m 校验、OntologyMiningRepository（UpsertCandidate 强制初始 status='pending' 并清零审核字段、先校验 run 归属，且 ON CONFLICT DO UPDATE WHERE 限制同租户且 status='pending'）与数据库调度服务校验及单测；types/repository/ontology_database service/database ontology 迁移测试与跨包编译全绿；Windows 宿主机因缺少 sqlite3.h 及既有 file:// 盘符路径问题未跑通 retriever/sqlite、service 整包测试与 TestMigrationDirectoriesLoad) | `migrations/versioned/000142_ontology_v2_phase9.{up,down}.sql`, `types/ontology.go`, `types/interfaces/ontology.go`, `repository/ontology_database.go`, `repository/ontology_mining.go`, `service/ontology_database.go` |
| `P9.2` | Doris/StarRocks 与 DuckDB 只读连接器及 AST 护栏 | [~] (已跳过：当前仅保留 PostgreSQL/MySQL，暂不接入新数仓方言) | `connector/{doris,duckdb}.go`, `connector/{types,factory}.go`, `sqlguard/{dialect,readonly}.go`, `types/ontology.go` |
| `P9.3` | ClickHouse 与 SQL Server（MSSQL）只读连接器及 AST 护栏 | [~] (已跳过：当前仅保留 PostgreSQL/MySQL，暂不接入新数仓方言) | `go.mod`, `connector/{clickhouse,mssql,dialer,types,factory}.go`, `sqlguard/{clickhouse_parser,mssql_parser,dialect,readonly}.go`, `.env.example`, `website-docs/01-getting-started/04-configuration.md` |
| `P9.4` | 定时增量编译调度器（`OntologySyncScheduler`）与生命周期集成 | [x] (2026-12-20: 已完成 OntologySyncScheduler（多时区 CRON_TZ、禁用相对 @every 与宿主相关 Local 时区强制显式固定墙钟 Cron、Start 首次对账失败仍注册周期 reconcileSchedules 自动恢复、触发期 expectedSpec 陈旧防线自愈、确定性 ont-sync TaskID 与 DB 行锁双层去重、移除内存队列改用数据库原子事务 CancelPendingCompilationRun/ClaimPendingCompilationRun/RestoreOrphanedPendingDatabaseStatus 持久化恢复与并发互斥、TriggerCompile 持久化内部 _asynq_task_id 并在对外 DTO/认领后剥离、OntologyCompileTaskInspector.HasLiveOntologyCompileTask 支持按 taskID O(1) 直查及无 taskID 时单次 Redis Lua 原子快照防跨页漏检与 fail-closed 保护、Worker 原子 pending->running CAS 杜绝复活已取消 run、孤儿 pending 库状态无需等待 TTL 立即自愈、已删/已禁用库自动摘除、Lite 安全 no-op 与 StopWithin 优雅停机）、OntologyDatabaseService 独立 UpdateDatabaseSchedule 与 Create/Update/Delete 热更新钩子及 container.go 生命周期/TaskInspector 装配；补充 router 队列移位/并发消费回归测试及 service 直查/存活保护/并发竞争回归测试) | `service/ontology_scheduler.go`, `service/ontology_scheduler_test.go`, `service/ontology_database.go`, `service/ontology_compile.go`, `repository/ontology_catalog.go`, `router/task_inspector.go`, `container/container.go` |
| `P9.5` | 历史查询日志抽取与挖掘引擎（候选外键与候选指标） | [x] (2026-12-20: 适配 PostgreSQL/MySQL 双方言完成 QueryHistoryExtractor（PG pg_stat_statements / MySQL performance_schema.events_statements_summary_by_digest 只读抽取，独立 16KB 截断上限防长 SQL 破坏 AST、过滤非 SELECT/WITH 与 <insufficient privilege> 并映射友好权限/未启用错误，redactingConnector 完整转发并脱敏错误）、internal/ontology/miner（RedactSQL 全覆盖单/双引号、美元引用、0x/0b/0o 基数字面量、E/X/B/N/U&/_charset 前缀引号字面量、下划线数字分隔符、注释剥离以及敏感带引号/AS 别名安全校验替换为 redacted_alias，sanitizeObservedAlias 结合 pii.DetectColumn 阻断敏感别名进入候选与 LLM 提示词、metric_miner 升级 tokenizeMetricExpr（支持 <=> 与 ::）+ hasUnsafeMetricLiteral 严格正向 CASE WHEN 状态机与 4 类数值位置白名单（WHEN 仅允许纯零值符号判断、IS [NOT] NULL 及纯列比较；WHEN 外严禁比较符与 IS/IN/BETWEEN/DISTINCT FROM 等谓词关键字，彻底封堵 PG `((customer_id IS DISTINCT FROM 1)::int)`、MySQL `<=>` 与复合算术探测；数值仅放行 CASE THEN/ELSE 的 0/1、COALESCE/IFNULL/NULLIF 末尾 0、ROUND/TRUNC/TRUNCATE 末尾精度 0~4 及至多 1 个乘除缩放因子），fallbackMetricDescription 使用 RedactSQL 脱敏，metricFingerprint 保留字符串字面量与 PG 双引号大写标识符大小写避免误合并，严格对最终入库 SQLExpression 执行三层 sqlguard CheckReadOnly+CheckCatalogQuery+CheckPII，LLM 提示词仅接收 RedactSQL 脱敏文本、ParseUploadedQueryHistory json/csv/sql 解析与 2MB/500 条硬上限、join_miner 显式 ON/USING 及隐式逗号/CrossJoin 挖掘与双向指纹归一、剔除已有/已拒绝外键与同表族分表、fast_chat_model_id 优先与失败降级命名）与 OntologyMiningService（上传 SQL 经 AES-256-GCM 加密为 enc:v1 写入 Redis/Asynq 载荷确保零明文且保留完整指标语义、事务外只读校验/慢速 VerifyJoin + 单 PostgreSQL 事务 FOR UPDATE 原子执行 AcceptCandidateAsSemanticFK / AcceptCandidateAsSQLAttribute，并统一在 AcceptCandidateAsSemanticFK / CreateSemanticFK / UpdateSemanticFK / ReplaceSemanticFKs 全部写入路径共享按无序表对计算的 pg_advisory_xact_lock（ReplaceSemanticFKs 覆盖库内既有 + 输入外键全部表对并升序加锁），同时将 `is_default_join = TRUE` 纳入受保护集合且 `DELETE` 附加 `AND is_default_join = FALSE`，彻底防止陈旧编译删除或覆盖未认证的用户默认 join、事务提交后 best-effort 调用 SyncSQLAttributeEmbedding，Lite 503 降级）；connector/miner(-race)/repository/service(-race 含 governance)/types 与 go build 全绿) | `connector/query_history.go`, `connector/{postgres,mysql}.go`, `internal/ontology/miner/{miner,redact,join_miner,metric_miner}.go`, `repository/{ontology_mining,ontology_semantic}.go`, `service/{ontology_mining,ontology_database,ontology_governance}.go` |
| `P9.6` | 调度/挖掘 REST API、Asynq 任务注册、DI 装配与 Swagger 契约 | [ ] (适配：Swagger 契约维持 PostgreSQL/MySQL 2 方言) | `types/task.go`, `router/{task,sync_task,ontology}.go`, `handler/ontology_mining.go`, `container/container.go`, `docs/swagger.*`, `docs/swagger_contract_test.go` |
| `P9.7` | 前端 6 方言表单/调度/挖掘审阅工作台、6 语种 i18n 与全链路回归 | [ ] (适配：表单仅新增定时调度区，不做 6 方言/DuckDB 表单；e2e 改用内存/Stub 连接器) | `frontend/src/types/ontology.ts`, `api/ontology/index.ts`, `views/ontology/{DatabaseFormModal,CompilationProgress,OntologyDetail}.vue`, `components/QueryHistoryMiningPanel.vue`, `i18n/locales/*`, 安全与端到端回归测试 |

---

## 4. 细粒度任务拆解（`P9.1` ~ `P9.7`）

---

### `P9.1` Phase 9 增量迁移、定时调度与历史挖掘领域模型扩展

- **前置依赖**：Phase 8 完成（确认 `migrations/versioned/` 最新编号为 `000141`）。
- **目标与涉及文件**：
  - 新增 `migrations/versioned/000142_ontology_v2_phase9.up.sql` 与 `migrations/versioned/000142_ontology_v2_phase9.down.sql`；
  - 修改 `internal/types/ontology.go` 与 `internal/types/ontology_test.go`；
  - 修改 `internal/types/interfaces/ontology.go`；
  - 修改 `internal/application/repository/ontology_database.go` 与 `internal/application/repository/ontology_repository_test.go`；
  - 新增 `internal/application/repository/ontology_mining.go`（与对应仓储测试）；
  - 修改 `internal/application/service/ontology_database.go` 与 `internal/application/service/ontology_database_test.go`。
- **关键设计、接口契约与坑点**：
  - **PostgreSQL 迁移 `000142_ontology_v2_phase9.up.sql`**：
    - `ont_databases` 新增 6 个定时调度字段：
      - `sync_enabled BOOLEAN NOT NULL DEFAULT FALSE`
      - `sync_cron VARCHAR(128) NOT NULL DEFAULT ''`
      - `sync_timezone VARCHAR(64) NOT NULL DEFAULT 'UTC'`
      - `next_sync_at TIMESTAMPTZ`
      - `last_scheduled_compile_at TIMESTAMPTZ`
      - `last_schedule_error TEXT NOT NULL DEFAULT ''`
      - 部分索引：`CREATE INDEX IF NOT EXISTS idx_ont_databases_sync_enabled ON ont_databases (sync_enabled) WHERE sync_enabled = TRUE;`
    - 新增 `ont_query_history_runs` 表（`id`, `tenant_id`, `database_id` FK 级联删除, `source_type` (`upload`/`db_stats`), `status` (`pending`/`running`/`succeeded`/`failed`), `total_queries`, `parsed_queries`, `fk_candidates`, `metric_candidates`, `error_message`, `stats` `jsonb`, `created_by`, `started_at`, `finished_at`, `created_at`, `updated_at`）；索引 `(database_id, created_at DESC)` 与 `(tenant_id, status)`。
    - 新增 `ont_mining_candidates` 表（`id`, `tenant_id`, `database_id` FK 级联删除, `run_id` FK 级联删除, `candidate_type` (`semantic_fk`/`sql_attribute`), `fingerprint` `varchar(64)`, `status` (`pending`/`accepted`/`rejected`), `payload` `jsonb`, `frequency` `integer`, `sample_sql_redacted` `text`, `reviewed_by`, `reviewed_at`, `reject_reason`, `accepted_object_id`, `created_at`, `updated_at`）；唯一索引 `(database_id, candidate_type, fingerprint)` 与查询索引 `(tenant_id, database_id, status, candidate_type)`。
    - `000142_ontology_v2_phase9.down.sql` 对称回滚两张新表、索引与列；**严禁改动 `migrations/sqlite/`**。
  - **领域常量、校验与哨兵错误（`internal/types/ontology.go`）**：
    - 定义 4 个新方言常量：`OntologyDialectDoris = "doris"`、`OntologyDialectDuckDB = "duckdb"`、`OntologyDialectClickHouse = "clickhouse"`、`OntologyDialectMSSQL = "mssql"`；
    - **分阶段启用策略**：在 `P9.1` 中 `IsValidOntologyDialect` 仍仅放行已具备连接器+护栏的 `postgres` / `mysql`（`P9.2` 启用 `doris`/`duckdb`，`P9.3` 启用 `clickhouse`/`mssql`），防止中间态提交出现半成品方言；
    - 新增调度校验 `ValidateOntologySyncCron(expr, timezone string) (nextRun time.Time, err error)`：使用 `robfig/cron/v3`（5 字段标准语法 + `@hourly`/`@daily`/`@weekly` 等描述符）与 `time.LoadLocation` 校验时区，并检测相邻两次触发间隔必须 `>= 15 * time.Minute`；
    - 新增挖掘状态/来源/类型常量及哨兵错误：`ErrOntologyInvalidCron`、`ErrOntologyMiningRunNotFound`、`ErrOntologyMiningCandidateNotFound`、`ErrOntologyQueryHistoryUnsupported`。
  - **仓储与数据库服务扩展**：
    - `ontology_database.go` 新增 `ListScheduledDatabases(ctx)` 与 `UpdateScheduleState(ctx, tenantID, id, nextSyncAt, lastScheduledAt, lastErr)`；
    - `ontology_mining.go` 实现 `OntologyMiningRepository`（所有方法强制 `tenant_id + database_id` 联合过滤与非 Postgres 优雅降级）；
    - `OntologyDatabaseService` 在创建/更新配置时兼容调度字段校验（若 `sync_enabled = true` 但 `sync_cron` 为空或非法则返回 400），并计算初始 `next_sync_at`。
- **独立验收标准与验证命令**：
  - `go test -count=1 -v ./internal/database/...`（含 `TestMigrationDirectoriesLoad` 与 `TestSQLiteMigrationsExcludeOntologyTables`）；
  - `go test -count=1 -v ./internal/types/...`；
  - `go test -count=1 -v ./internal/application/repository/... -run Ontology`；
  - `go test -count=1 -v ./internal/application/service/... -run OntologyDatabase`。

---

### `P9.2` Doris/StarRocks 与 DuckDB 只读连接器及 AST 护栏

- **前置依赖**：`P9.1`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/connector/doris.go`、`doris_test.go`；
  - 新增 `internal/ontology/connector/duckdb.go`、`duckdb_test.go`；
  - 修改 `internal/ontology/connector/types.go` 与 `internal/ontology/connector/factory.go`；
  - 修改 `internal/ontology/sqlguard/dialect.go`、`readonly.go`、`readonly_test.go`；
  - 修改 `internal/types/ontology.go`（`IsValidOntologyDialect` 放行 `doris` 与 `duckdb`）。
- **关键设计、接口契约与坑点**：
  - **Doris / StarRocks 连接器（`doris.go`）**：
    - 复用 `go-sql-driver/mysql` 与专用 `OntologyMySQLSSRFNetwork`（路由至 `SafeDBDialContext`），`types.ConnectionConfig.Validate` 默认端口 `9030`；
    - 强制 `multiStatements=false` 与 `parseTime=true`；
    - `ExecuteReadOnly` 不调用 Doris 可能不支持的 `SET TRANSACTION READ ONLY`，改用会话级 `SET query_timeout = <sec>` + `context.WithTimeout` + `maxRows` 硬上限截断 + `DeduplicateColumnNames` + `NormalizeCellValue`；
    - `ExtractCatalog` 从 `information_schema.TABLES` / `COLUMNS` 抽取目录元数据（OLAP 无声明外键则返回空切片，由 Stage 3 实数验证语义外键自动补全）；
    - `sqlguard` 复用 `NewMySQLParser()`，`readonly.go` 新增 Doris 禁用函数（`s3`、`hdfs`、`http`、`local`、`file`、`tvf` 等外部表函数及 `INTO OUTFILE` / `LOAD_FILE`）。
  - **DuckDB 连接器（`duckdb.go`）**：
    - 复用 `go.mod` 已有的 `github.com/duckdb/duckdb-go/v2`；`ConnectionConfig.Validate` 对 `duckdb` 豁免 `Host`/`Port`/`Username`，改为强制校验 `Database`（本地文件路径）：
      - 必须配置 `WEKNORA_ONTOLOGY_DUCKDB_ALLOWLIST_DIR`（支持逗号分隔多根目录，未配置一律 fail-closed 拒绝）；
      - 经 `filepath.Abs` -> `filepath.Clean` -> `filepath.EvalSymlinks` 校验真实路径严格位于某个白名单目录之下（防 `../` 与符号链接逃逸），且文件扩展名为 `.duckdb` 或 `.db`、非目录/设备文件；
    - 打开连接参数强制 `access_mode=READ_ONLY`，初始化立即执行 `SET enable_external_access = false; SET allow_community_extensions = false; SET lock_configuration = true;`；
    - `ExtractCatalog` 查询 `information_schema.schemata` / `tables` / `columns` / `table_constraints` / `key_column_usage`；
    - `sqlguard` 复用 `NewPostgresParser()`（覆盖绝大多数 DuckDB SQL 语法），并在 `readonly.go` 新增 DuckDB 危险函数拦截（`read_csv`、`read_csv_auto`、`read_parquet`、`read_json`、`read_json_auto`、`read_text`、`read_blob`、`glob`、`httpfs`、`load`、`install`、`ATTACH`、`COPY`、`PRAGMA`）。
- **独立验收标准与验证命令**：
  - `go test -count=1 -v ./internal/ontology/connector/...`（覆盖 Doris `go-sqlmock` 目录/只读/超时与真实临时 DuckDB 文件端到端只读查询、白名单越界拦截、符号链接逃逸拦截与 `enable_external_access=false`）；
  - `go test -count=1 -v ./internal/ontology/sqlguard/...`（验证 `doris` / `duckdb` 只读拦截、防幻觉、Fanout、PII 脱敏兼容）；
  - `go test -count=1 -v ./internal/types/...`。

---

### `P9.3` ClickHouse 与 SQL Server（MSSQL）只读连接器及 AST 护栏

- **前置依赖**：`P9.2`。
- **目标与涉及文件**：
  - 更新 `go.mod`、`go.sum`（引入 `github.com/ClickHouse/clickhouse-go/v2`、`github.com/microsoft/go-mssqldb` 及评估后的 ClickHouse 纯 Go AST 解析器 `github.com/AfterShip/clickhouse-sql-parser`）；
  - 新增 `internal/ontology/connector/clickhouse.go`、`clickhouse_test.go`；
  - 新增 `internal/ontology/connector/mssql.go`、`mssql_test.go`；
  - 修改 `internal/ontology/connector/dialer.go`、`types.go`、`factory.go`；
  - 新增 `internal/ontology/sqlguard/clickhouse_parser.go`、`clickhouse_parser_test.go`；
  - 新增 `internal/ontology/sqlguard/mssql_parser.go`、`mssql_parser_test.go`；
  - 修改 `internal/ontology/sqlguard/dialect.go`、`readonly.go`；
  - 修改 `internal/types/ontology.go`（`IsValidOntologyDialect` 放行 `clickhouse` 与 `mssql`）；
  - 更新 `.env.example` 与 `website-docs/01-getting-started/04-configuration.md`（补充 `WEKNORA_ONTOLOGY_DUCKDB_ALLOWLIST_DIR` 及 6 方言端口/配置说明）。
- **关键设计、接口契约与坑点**：
  - **依赖预检**：先在当前 Go 1.26 环境验证 `clickhouse-go/v2`、`AfterShip/clickhouse-sql-parser` 与 `go-mssqldb` 的 `go get`、传递依赖与编译耗时；
  - **ClickHouse 连接器与 AST 护栏**：
    - `clickhouse.go` 通过 `clickhouse.Options.DialContext` 路由至 `SafeDBDialContext`，默认端口 `9000`（兼容 `9440`/`8123`/`8443`）；
    - `ExecuteReadOnly` 强制使用 `clickhouse.WithSettings(clickhouse.Settings{"readonly": 1, "max_execution_time": sec, "max_result_rows": maxRows, "result_overflow_mode": "break"})`；
    - `ExtractCatalog` 从 `system.databases` / `system.tables` / `system.columns` 抽取（排除 `system` / `INFORMATION_SCHEMA` / `information_schema`）；
    - `clickhouse_parser.go` 解析 AST 产出统一 `ParsedQuery` IR（含 `WITH` CTE、子查询、`JOIN`、`SelectItem.ReferencedColumns` 与 `IsCountAggregate`），并拦截 DDL/DML/`SYSTEM`/`KILL`/`EXCHANGE`/`ATTACH`/`INTO OUTFILE` 与 `url`/`remote`/`remoteSecure`/`s3`/`s3Cluster`/`hdfs`/`file`/`mysql`/`postgresql`/`jdbc`/`odbc`/`mongodb`/`redis`/`executable`/`cluster`/`sleep` 等函数。
  - **SQL Server（MSSQL）连接器与 AST 护栏**：
    - `mssql.go` 通过自定义 `mssql.Connector` / `Dialer` 路由至 `SafeDBDialContext`，默认端口 `1433`，强制 `ApplicationIntent=ReadOnly`；查询前下发 `SET TRANSACTION ISOLATION LEVEL READ UNCOMMITTED; SET LOCK_TIMEOUT <ms>;`；
    - `ExtractCatalog` 从 `sys.schemas` / `sys.tables` / `sys.views` / `sys.columns` / `sys.types` / `sys.foreign_keys` / `sys.partitions` 抽取完整表、列、主键、声明外键与估算行数；
    - `sqlguard/dialect.go` 的 `QuoteIdentifier` 支持 MSSQL `[ident]` 转义；
    - `mssql_parser.go`：若存在兼容 Go 1.26 的成熟纯 Go T-SQL AST 解析库则优先采用；否则实现严格 **fail-closed** 的 T-SQL 只读递归下降解析器（完整覆盖 `WITH` CTE、`SELECT TOP (N)`、`[bracket]` 标识符、`JOIN`、`CROSS/OUTER APPLY`、`OFFSET ... FETCH`、窗口函数、`UNION`、`SelectItem.ReferencedColumns` 与 `IsCountAggregate`），无法安全解析的语法一律拒绝，封禁 `INSERT`/`UPDATE`/`DELETE`/`MERGE`/`EXEC`/`EXECUTE`/`SELECT ... INTO`/`BULK INSERT`/`WAITFOR`/`OPENROWSET`/`OPENDATASOURCE`/`OPENQUERY`/`xp_*`/`sp_*`。
- **独立验收标准与验证命令**：
  - `go test -count=1 -v ./internal/ontology/connector/...`；
  - `go test -count=1 -v ./internal/ontology/sqlguard/...`（涵盖 ClickHouse 与 MSSQL 的 CTE/窗口/子查询放行、危险函数/命令拦截、目录防幻觉、Fanout 与 PII 血缘脱敏测试）；
  - `go test -count=1 -v ./internal/types/...`；
  - `go build ./cmd/...`。

---

### `P9.4` 定时增量编译调度器（`OntologySyncScheduler`）与生命周期集成

- **前置依赖**：`P9.1`。
- **目标与涉及文件**：
  - 新增 `internal/application/service/ontology_scheduler.go` 与 `internal/application/service/ontology_scheduler_test.go`；
  - 修改 `internal/types/interfaces/ontology.go`（补充 `OntologyScheduleUpdateInput`、`UpdateDatabaseSchedule`、`OntologySyncScheduler` 接口）；
  - 修改 `internal/application/service/ontology_database.go`（支持注入可选调度热更新钩子，Create/Update/Delete 自动同步 Cron）；
  - 修改 `internal/container/container.go`（注册 `OntologySyncScheduler` 并通过 `startOntologySyncScheduler` 挂载启动与优雅停机 `cleaner.RegisterWithName`）。
- **关键设计、接口契约与坑点**：
  - **调度器结构与时区处理**：
    - 参考 [scheduler.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/datasource/scheduler.go)，使用 `robfig/cron/v3` 维护 `entries map[string]cron.EntryID`（以 `databaseID` 为键）；
    - 按每个库自身的 `sync_timezone`（`CRON_TZ=<tz> <expr>`）注册，确保多租户跨时区定时编译准确触发；
    - `Start(ctx)` 在非 Postgres（Lite）环境下直接安全 no-op 返回 `nil`。
  - **多实例去重与安全触发**：
    - 触发回调先计算分钟级确定性任务 ID：`ont-sync:<databaseID>:<YYYYMMDDHHMM>`，调用 `OntologyCompileService.TriggerCompile(ctx, db.TenantID, db.ID, types.OntologyCompileModeIncremental)`；
    - 遇到 `types.ErrOntologyCompileInProgress` 或 Redis `asynq.ErrTaskIDConflict` 时视为正常的并发去重跳过，不记录为 `last_schedule_error`；
    - 成功投递后通过 `UpdateScheduleState` 回写 `last_scheduled_compile_at`、`next_sync_at` 与清空 `last_schedule_error`；失败则脱敏错误消息写入 `last_schedule_error`。
  - **优雅停机与热更新**：
    - `UpsertSchedule(db)` / `RemoveSchedule(dbID)` 线程安全加锁热替换 Cron 条目；
    - `StopWithin(timeout)` 与 `container.go` 的 `cleanupStepTimeout` 对齐。
- **独立验收标准与验证命令**：
  - `go test -count=1 -v ./internal/application/service/... -run "OntologyScheduler|OntologyDatabase|OntologyCompile"`；
  - `go test -count=1 -v ./internal/container/...`。

---

### `P9.5` 历史查询日志抽取与挖掘引擎（候选外键与候选指标）

- **前置依赖**：`P9.2`、`P9.3`。
- **目标与涉及文件**：
  - 新增 `internal/ontology/connector/query_history.go`（定义可选接口 `QueryHistoryExtractor` 与 `QueryHistoryEntry`）；
  - 为 `postgres.go`、`mysql.go`、`doris.go`、`clickhouse.go`、`mssql.go` 实现 `ExtractQueryHistory`（无权限时优雅返回明确提示错误；`duckdb.go` 返回 `types.ErrOntologyQueryHistoryUnsupported`）；
  - 新增 `internal/ontology/miner/miner.go`、`redact.go`、`join_miner.go`、`metric_miner.go`、`miner_test.go`；
  - 新增 `internal/application/service/ontology_mining.go` 与 `internal/application/service/ontology_mining_test.go`。
- **关键设计、接口契约与坑点**：
  - **源库查询日志抽取（`QueryHistoryExtractor`）**：
    - PG：`pg_stat_statements`（按 `calls` 降序）；
    - MySQL：`performance_schema.events_statements_summary_by_digest`（按 `count_star` 降序）；
    - ClickHouse：`system.query_log`（`type = 'QueryFinish'`、`query_kind = 'Select'`）；
    - Doris：`__internal_schema.audit_log`（`is_query = 1`）；
    - MSSQL：`sys.dm_exec_query_stats` + `sys.dm_exec_sql_text`；
    - 统一限制抽取上限（默认最多 500 条 SQL，仅拉取 `SELECT` / `WITH` 只读查询）。
  - **上传解析与安全限制**：
    - 支持三种输入格式：`json`（字符串数组或 `{sql, count}` 对象数组）、`csv`（含 `sql` 列与可选 `count` 列）、`sql`（`;` 分隔脚本文本）；
    - 单次硬上限：体积 <= 2MB、有效 SQL <= 500 条。
  - **字面量脱敏（`miner/redact.go`）**：
    - 在落库 `sample_sql_redacted` 与发送给 LLM 归纳前，基于引号/注释感知词法扫描器将单引号字符串字面量与独立数值字面量统一替换为 `?`（保留关键字、标识符与常见 `LIMIT`/`TOP` 常量）；杜绝真实业务值/PII 流出。
  - **候选挖掘算法**：
    - `join_miner.go`：解析每条 SQL 的 `JoinClause`，提取跨物理表 `ON` 等值列对（规范化双向有序指纹），统计频次，剔除已有（含 `manual`/`declared`/`inferred`/`is_rejected`）的列对以及跨同构表族配对，可选调用 `VerifyJoin` 标记 `is_data_backed` -> 产出 `semantic_fk` 候选；
    - `metric_miner.go`：抽取高频聚合/标量指标表达式（如 `SUM(...)`、`AVG(...)`、`COUNT(DISTINCT ...)`、`CASE WHEN ...` 聚合），按命中主表关联到所属 `Term`，经 `fast_chat_model_id`（回退主 `chat_model_id`）生成建议指标名与业务说明；**每条候选写入前强制通过 `sqlguard.CheckReadOnly` + `CheckCatalog` + `CheckPII`（命中 `block` 列直接丢弃）** -> 产出 `sql_attribute` 候选；
    - 写入 `ont_mining_candidates` 时尊重既有 `(database_id, candidate_type, fingerprint)` 唯一键：已处于 `accepted` 或 `rejected` 的指纹仅忽略不复活，确保人工拒绝的候选不会反复打扰。
  - **审阅采纳闭环（`ontology_mining.go`）**：
    - `ReviewMiningCandidate` 支持 `action: "accept" | "reject"` 及采纳时可选的微调覆盖（如修改指标名称、描述、表达式、是否默认 Join、是否直接认证）；
    - `accept` 内部直接复用 `OntologyGovernanceService.CreateManualSemanticFK` / `CreateSQLAttribute` 完成护栏校验、正式落库与单对象即时重向量化，并回写 `accepted_object_id`；`reject` 记录 `reject_reason` 与 `reviewed_by`。
- **独立验收标准与验证命令**：
  - `go test -count=1 -v ./internal/ontology/miner/...`；
  - `go test -count=1 -v ./internal/ontology/connector/...`；
  - `go test -count=1 -v ./internal/application/service/... -run "OntologyMining|Ontology"`。

---

### `P9.6` 调度/挖掘 REST API、Asynq 任务注册、DI 装配与 Swagger 契约

- **前置依赖**：`P9.4`、`P9.5`。
- **目标与涉及文件**：
  - 修改 `internal/types/task.go`、`internal/router/task.go`、`internal/router/sync_task.go`；
  - 新增 `internal/handler/ontology_mining.go`（或扩展 `ontology_governance.go`）及对应单测与安全测试；
  - 修改 `internal/router/ontology.go` 与 `internal/router/ontology_test.go`；
  - 修改 `internal/container/container.go`；
  - 更新 `docs/swagger.json`、`docs/swagger.yaml`、`docs/docs.go`、`docs/swagger_contract_test.go`。
- **关键设计、接口契约与坑点**：
  - **Asynq 任务注册**：
    - 在 [task.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/types/task.go) 新增 `TypeOntologyMineHistory = "ontology:mine_history"` 并加入 `QueueOntology` 的 `TaskTypes` 列表；
    - 在 [internal/router/task.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/router/task.go) 与 [sync_task.go](file:///Users/a11/Desktop/Projects/Github/WeKnora-Enterprise/internal/router/sync_task.go) 注册处理器（Lite 模式安全 no-op）。
  - **新增 5 个 REST 端点**（均挂在 `/api/v1/ontology/databases/:id` 下，接入 `apiKeyFullAccess()`）：

| 方法 | 路径 | 权限 | 说明 |
| :--- | :--- | :--- | :--- |
| `PUT` | `/schedule` | `Admin+` | 更新定时增量编译开关、Cron 表达式与时区并热更新调度器 |
| `POST` | `/query-history/mine` | `Admin+` | 触发历史 SQL 挖掘任务（支持 `source_type = db_stats` 或 `upload` 文本/JSON/CSV） |
| `GET` | `/query-history/runs` | `Viewer+` | 分页查看历史挖掘任务记录 |
| `GET` | `/query-history/candidates` | `Viewer+` | 分页筛选候选外键与候选指标（支持 `status` / `candidate_type`） |
| `POST` | `/query-history/candidates/:candidate_id/review` | `Admin+` | 审阅采纳或拒绝候选（采纳支持覆写名称/描述/认证状态并即时向量化） |

  - **错误码映射**：`ErrOntologyInvalidCron` -> `400`；`ErrOntologyQueryHistoryUnsupported` -> `400`；`ErrOntologyMiningRunNotFound` / `ErrOntologyMiningCandidateNotFound` -> `404`；`ErrOntologyUnavailable` -> `503`。
  - **Swagger 同步**：运行 `make docs`，在 `docs/swagger_contract_test.go` 扩展断言全部新增端点（含 `401/403/404/503` 响应模型）与 6 方言契约。
- **独立验收标准与验证命令**：
  - `make docs`；
  - `go test -count=1 -v ./docs/...`；
  - `go test -count=1 -v ./internal/handler/... -run Ontology`；
  - `go test -count=1 -v ./internal/router/...`；
  - `go test -count=1 -v ./internal/container/...`；
  - `go build ./cmd/...`。

---

### `P9.7` 前端 6 方言表单/调度/挖掘审阅工作台、6 语种 i18n 与全链路回归验收

- **前置依赖**：`P9.1` ~ `P9.6` 全部完成。
- **目标与涉及文件**：
  - 修改 `frontend/src/types/ontology.ts` 与 `frontend/src/api/ontology/index.ts`；
  - 修改 `frontend/src/views/ontology/DatabaseFormModal.vue`、`CompilationProgress.vue`、`OntologyDetail.vue`、`ontologyState.ts`、`ontologyState.test.ts`；
  - 新增 `frontend/src/views/ontology/components/QueryHistoryMiningPanel.vue`；
  - 更新 `frontend/src/i18n/locales/{zh-CN,en-US,zh-TW,ja-JP,ko-KR,ru-RU}/...`（补齐 Phase 9 全部 6 语种文案，严禁使用 emoji）；
  - 新增/扩展后端安全与端到端回归测试：
    - `internal/handler/ontology_mining_security_test.go`（覆盖跨租户/跨库 IDOR 404、Viewer RBAC 403、非法 Cron 400、DuckDB 路径穿越拦截）；
    - `internal/ontology/e2e_phase9_test.go`（串联 DuckDB 真实文件库只读编译问数 + 定时调度去重 + 历史 SQL 脱敏挖掘 -> 采纳候选指标与外键 -> 即时检索生效 + 增量重编保留全闭环）。
- **关键设计、接口契约与坑点**：
  - **6 方言连接表单（`DatabaseFormModal.vue`）**：
    - 支持 `PostgreSQL` / `MySQL` / `Doris / StarRocks` / `DuckDB` / `ClickHouse` / `SQL Server` 六种方言，切换方言自动填入默认端口（`5432` / `3306` / `9030` / 无 / `9000` / `1433`）；
    - 选择 `DuckDB` 时自动切换为「本地文件路径」专用表单（隐藏 Host/Port/Username/Password/SSL 字段，并提示白名单目录要求）；
    - 增加「定时增量编译」配置区：开关、常用预设（每小时/每天凌晨 2 点/每周一）+ 自定义 Cron 输入、IANA 时区选择及下次执行时间展示。
  - **编译与历史挖掘审阅面板（`CompilationProgress.vue` + `QueryHistoryMiningPanel.vue`）**：
    - `CompilationProgress.vue` 展示定时调度启用状态、下次自动增量编译时间与最近调度告警（如有）；
    - `QueryHistoryMiningPanel.vue` 作为详情页新 Tab「历史挖掘」（`!canManage` 时隐藏触发与采纳/拒绝按钮，保留只读查看）：
      - 支持「从源库抽取统计视图」（DuckDB 自动禁用并提示原因）与「上传/粘贴历史 SQL（SQL/JSON/CSV）」两种方式；
      - 任务状态自动轮询，展示解析条数与产出候选数；
      - 候选列表按 `全部 / 待审核 / 已采纳 / 已拒绝` 与 `语义外键 / 标准指标` 筛选，展示频次、脱敏后 SQL 样本与校验结论；支持内联微调后一键「采纳」或「拒绝」。
  - **质量与回归门禁**：
    - 验证 `migrations/sqlite/` 零改动且 Lite 模式所有新端点返回 503；
    - 前端单测按显式文件路径执行 `pnpm test`。
- **独立验收标准与验证命令**：
  - `go test -count=1 ./docs/...`；
  - `go test -count=1 ./internal/ontology/... ./internal/router/... ./internal/database/...`；
  - `go test -count=1 ./internal/handler/... -run Ontology`；
  - `go test -count=1 ./internal/application/repository/... -run Ontology && go test -count=1 ./internal/application/service/... -run "Ontology|DataAnalysis"`；
  - `go test -count=1 ./internal/container/...`；
  - `cd frontend && pnpm check-i18n && pnpm type-check && pnpm test src/views/ontology/ontologyState.test.ts src/views/ontology/ontologyGraphEcharts.test.ts src/views/chat/components/tool-results/ontologyQueryResultHelpers.test.ts && pnpm build`；
  - `git diff --check` 无空白错误与临时残留。

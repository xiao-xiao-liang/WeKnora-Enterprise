package ontology_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/ontology/compiler"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/retrieval"
	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/ontology/viz"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

const (
	envE2EPGDSN     = "WEKNORA_ONTOLOGY_E2E_PG_DSN"
	envTestPGDSN    = "WEKNORA_ONTOLOGY_TEST_PG_DSN"
	envE2EMySQLDSN  = "WEKNORA_ONTOLOGY_E2E_MYSQL_DSN"
	envTestMySQLDSN = "WEKNORA_ONTOLOGY_TEST_MYSQL_DSN"
)

// TestOntologyE2E_OfflineFixture 在零外部依赖环境下通过双模态 SQLite 只读夹具（PostgreSQL / MySQL 方言），
// 端到端串联 P1~P5 编译、检索、AST/Fanout/空结果探针护栏、图表规划与 ReAct 引擎跑通 7 大核心验收场景。
func TestOntologyE2E_OfflineFixture(t *testing.T) {
	cases := []struct {
		name    string
		dialect string
		schema  string
	}{
		{name: "postgres", dialect: types.OntologyDialectPostgres, schema: "public"},
		{name: "mysql", dialect: types.OntologyDialectMySQL, schema: "shop"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			conn := newSQLiteE2EConnector(t, tc.dialect, tc.schema)
			runOntologyE2ESuite(t, tc.dialect, tc.schema, conn)
		})
	}
}

// TestOntologyE2E_LivePostgres 连接真实 PostgreSQL 实例并创建隔离的临时 Schema，
// 跑通完整 7 大端到端问数场景并在退出时自动 CASCADE 清理。
func TestOntologyE2E_LivePostgres(t *testing.T) {
	dsn := firstNonEmptyEnv(envE2EPGDSN, envTestPGDSN)
	if dsn == "" {
		t.Skipf("live PostgreSQL E2E skipped: set %s (or %s) to run against a real PostgreSQL instance", envE2EPGDSN, envTestPGDSN)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err, "parse live PostgreSQL DSN")

	cleanupAllowlist := allowHostInOntologyAllowlist(t, poolCfg.ConnConfig.Host)
	t.Cleanup(cleanupAllowlist)

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	require.NoError(t, err, "connect to live PostgreSQL for seeding")
	t.Cleanup(pool.Close)
	require.NoError(t, pool.Ping(ctx), "ping live PostgreSQL")

	schemaName := "weknora_ont_e2e_" + randomHexSuffix(t, 4)
	_, err = pool.Exec(ctx, fmt.Sprintf(`CREATE SCHEMA %s`, quoteIdent(types.OntologyDialectPostgres, schemaName)))
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanCancel()
		_, dropErr := pool.Exec(cleanCtx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE`, quoteIdent(types.OntologyDialectPostgres, schemaName)))
		require.NoError(t, dropErr, "drop temporary PostgreSQL schema %s", schemaName)
	})

	for _, stmt := range buildPostgresDDLAndSeed(schemaName) {
		_, execErr := pool.Exec(ctx, stmt)
		require.NoError(t, execErr, "seed live PostgreSQL: %s", stmt)
	}

	port := int(poolCfg.ConnConfig.Port)
	if port == 0 {
		port = 5432
	}
	sslMode := extractPGSSLMode(dsn)
	conn, err := connector.NewPostgresConnector(ctx, connector.ConnectionConfig{
		Host:           poolCfg.ConnConfig.Host,
		Port:           port,
		Database:       poolCfg.ConnConfig.Database,
		Username:       poolCfg.ConnConfig.User,
		Password:       poolCfg.ConnConfig.Password,
		SSLMode:        sslMode,
		ConnectTimeout: 10 * time.Second,
		QueryTimeout:   30 * time.Second,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, conn.Close(), "close PostgreSQL connector")
	})

	runOntologyE2ESuite(t, types.OntologyDialectPostgres, schemaName, newCountingE2EConnector(conn))
}

// TestOntologyE2E_LiveMySQL 连接真实 MySQL 实例并创建隔离的临时 Database，
// 绝不触碰任何既有用户库，并在退出时自动 DROP DATABASE 清理。
func TestOntologyE2E_LiveMySQL(t *testing.T) {
	dsn := firstNonEmptyEnv(envE2EMySQLDSN, envTestMySQLDSN)
	if dsn == "" {
		t.Skipf("live MySQL E2E skipped: set %s (or %s) to run against a real MySQL instance", envE2EMySQLDSN, envTestMySQLDSN)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	mcfg, err := mysql.ParseDSN(dsn)
	require.NoError(t, err, "parse live MySQL DSN")
	host, portStr, splitErr := splitHostPortDefault(mcfg.Addr, "3306")
	require.NoError(t, splitErr)
	port, err := strconv.Atoi(portStr)
	require.NoError(t, err)

	cleanupAllowlist := allowHostInOntologyAllowlist(t, host)
	t.Cleanup(cleanupAllowlist)

	// 先使用管理 DSN 创建独立临时库，绝不写入任何既有业务库。
	adminCfg := *mcfg
	adminCfg.DBName = ""
	adminCfg.ParseTime = true
	adminDB, err := sql.Open("mysql", adminCfg.FormatDSN())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, adminDB.Close(), "close MySQL admin connection")
	})
	require.NoError(t, adminDB.PingContext(ctx), "ping live MySQL")

	tempDB := "weknora_ont_e2e_" + randomHexSuffix(t, 4)
	_, err = adminDB.ExecContext(ctx, fmt.Sprintf("CREATE DATABASE %s CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci", quoteIdent(types.OntologyDialectMySQL, tempDB)))
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanCancel()
		_, dropErr := adminDB.ExecContext(cleanCtx, fmt.Sprintf("DROP DATABASE IF EXISTS %s", quoteIdent(types.OntologyDialectMySQL, tempDB)))
		require.NoError(t, dropErr, "drop temporary MySQL database %s", tempDB)
	})

	for _, stmt := range buildMySQLDDLAndSeed(tempDB) {
		_, execErr := adminDB.ExecContext(ctx, stmt)
		require.NoError(t, execErr, "seed live MySQL: %s", stmt)
	}

	sslMode := mapMySQLTLSConfigToSSLMode(mcfg.TLSConfig)
	conn, err := connector.NewMySQLConnector(ctx, connector.ConnectionConfig{
		Host:           host,
		Port:           port,
		Database:       tempDB,
		Username:       mcfg.User,
		Password:       mcfg.Passwd,
		SSLMode:        sslMode,
		ConnectTimeout: 10 * time.Second,
		QueryTimeout:   30 * time.Second,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, conn.Close(), "close MySQL connector")
	})

	runOntologyE2ESuite(t, types.OntologyDialectMySQL, tempDB, newCountingE2EConnector(conn))
}

// ============================================================================
// 共享 7 大端到端核心验收场景
// ============================================================================

func runOntologyE2ESuite(t *testing.T, dialect, schemaName string, conn e2eTrackedConnector) {
	t.Helper()

	ctx := context.Background()
	tenantID := uint64(9001)
	ctx = context.WithValue(ctx, types.TenantIDContextKey, tenantID)

	db := &types.OntologyDatabase{
		ID:               "db-e2e-" + dialect,
		TenantID:         tenantID,
		Name:             "Commerce Analytics (" + dialect + ")",
		Dialect:          dialect,
		DatabaseName:     schemaName,
		SchemaWhitelist:  types.OntologyStringList{schemaName},
		ChatModelID:      "chat-e2e",
		EmbeddingModelID: "emb-e2e",
		Description:      "订单、商品、客户、区域及标签关联分析业务库",
	}

	env := newMemOntologyEnv()
	env.registerDatabase(db)
	embedder := &hashEmbedder{modelID: "emb-e2e", dims: 64}
	compilerChat := &scriptedCompilerChat{env: env, schemaName: schemaName}
	reporter := &recordingProgressReporter{}

	// ------------------------------------------------------------------------
	// 场景 1：连接测试与全量编译（Stage 1 -> Stage 2 -> Stage 3）
	// ------------------------------------------------------------------------
	t.Run("Scenario1_ConnectionAndFullCompile", func(t *testing.T) {
		require.NoError(t, conn.Ping(ctx))
		schemas, err := conn.ListSchemas(ctx)
		require.NoError(t, err)
		require.Contains(t, schemas, schemaName)

		stats, err := compiler.CompileDatabase(ctx, conn, db, types.OntologyCompileModeFull, reporter, compiler.CompileDeps{
			CatalogRepo:       env,
			SemanticRepo:      env,
			VectorStore:       env,
			ChatLoader:        staticChatLoader{model: compilerChat},
			EmbeddingLoader:   staticEmbeddingLoader{embedder: embedder},
			TableConcurrency:  2,
			MaxLLMConcurrency: 2,
		})
		require.NoError(t, err)
		require.Equal(t, 1, stats["schemas"])
		require.Equal(t, 6, stats["tables"])
		require.Equal(t, 2, stats["foreign_keys"])
		require.GreaterOrEqual(t, stats["terms"], 5)
		require.GreaterOrEqual(t, stats["inferred_semantic_fks"], 2)

		// 验证三阶段进度单调上报。
		require.NotEmpty(t, reporter.updates)
		require.Equal(t, types.OntologyCompileStageIngest, reporter.updates[0].Stage)
		require.Equal(t, types.OntologyCompileStageCrossTable, reporter.updates[len(reporter.updates)-1].Stage)

		// 验证桥表识别、YYMMDD 日期格式、多状态枚举与唯一率画像。
		tables, err := env.ListTables(ctx, tenantID, db.ID)
		require.NoError(t, err)
		tblByName := make(map[string]*types.OntologyTable, len(tables))
		for _, tbl := range tables {
			tblByName[tbl.Name] = tbl
		}
		require.NotNil(t, tblByName["customer_tags"])
		require.True(t, tblByName["customer_tags"].IsJunctionTable, "customer_tags 应识别为纯桥表")

		cols, err := env.ListColumnsByDatabase(ctx, tenantID, db.ID)
		require.NoError(t, err)
		findCol := func(tableName, colName string) *types.OntologyColumn {
			tbl := tblByName[tableName]
			require.NotNil(t, tbl)
			for _, c := range cols {
				if c.TableID == tbl.ID && c.Name == colName {
					return c
				}
			}
			t.Fatalf("column %s.%s not found", tableName, colName)
			return nil
		}

		orderDateCol := findCol("orders", "order_date_str")
		require.Equal(t, "YYMMDD", orderDateCol.Format, "order_date_str 应识别为 YYMMDD 日期格式")

		statusCol := findCol("orders", "status")
		var statusSamples []string
		require.NoError(t, json.Unmarshal(statusCol.SampleValues, &statusSamples))
		require.ElementsMatch(t, []string{"PAID", "PENDING", "REFUNDED", "CANCELLED"}, statusSamples)

		oiOrderIDCol := findCol("order_items", "order_id")
		require.NotNil(t, oiOrderIDCol.IsUnique)
		require.False(t, *oiOrderIDCol.IsUnique, "order_items.order_id 在 1:N 明细表中应为非唯一")
		require.NotNil(t, oiOrderIDCol.DistinctRatio)
		require.Less(t, *oiOrderIDCol.DistinctRatio, 0.95)

		// 验证实数确认的语义外键（包含被故意省略的 customers.region_id 与 order_items.order_id）。
		sfks, err := env.ListSemanticFKs(ctx, tenantID, db.ID)
		require.NoError(t, err)
		colByID := make(map[string]*types.OntologyColumn, len(cols))
		tblByID := make(map[string]*types.OntologyTable, len(tables))
		for _, c := range cols {
			colByID[c.ID] = c
		}
		for _, tbl := range tables {
			tblByID[tbl.ID] = tbl
		}
		fkEdges := make(map[string]*types.OntologySemanticFK)
		for _, fk := range sfks {
			sc, tc := colByID[fk.SourceColumnID], colByID[fk.TargetColumnID]
			st, tt := tblByID[sc.TableID], tblByID[tc.TableID]
			key := fmt.Sprintf("%s.%s->%s.%s", st.Name, sc.Name, tt.Name, tc.Name)
			fkEdges[key] = fk
		}
		require.Contains(t, fkEdges, "customers.region_id->regions.region_id")
		require.True(t, fkEdges["customers.region_id->regions.region_id"].IsDataBacked)
		require.Equal(t, types.OntologyFKSourceInferred, fkEdges["customers.region_id->regions.region_id"].SourceType)
		require.Contains(t, fkEdges, "order_items.order_id->orders.order_id")
		require.True(t, fkEdges["order_items.order_id->orders.order_id"].IsDataBacked)
		require.Equal(t, types.OntologyFKSourceInferred, fkEdges["order_items.order_id->orders.order_id"].SourceType)
	})

	searcher := retrieval.NewSearcher(retrieval.SearcherDeps{
		Store:           env,
		VectorStore:     env,
		EmbeddingLoader: staticEmbeddingLoader{embedder: embedder},
		DefaultEmbedder: embedder,
	})
	retriever := retrieval.NewRetriever(searcher, env)
	sqlExec := &memSQLExecutor{env: env, conn: conn}
	vizPlanner := viz.NewLLMPlanner(&scriptedVizChat{}, 5*time.Second)

	newTurnHarness := func(t *testing.T, question string, script func(ctx context.Context, msgs []chat.Message) types.StreamResponse, kbInfos []*agent.KnowledgeBaseInfo, extraTools ...types.Tool) (*agent.AgentEngine, *[]event.AgentToolResultData, *tools.OntologyTurnState) {
		t.Helper()
		state := tools.NewOntologyTurnState(tenantID, question, []tools.OntologyDatabaseMeta{{
			ID:          db.ID,
			Name:        db.Name,
			Dialect:     dialect,
			Description: db.Description,
		}})

		reg := tools.NewToolRegistry()
		reg.RegisterTool(tools.NewOntologyRetrieveTool(state, retriever))
		reg.RegisterTool(tools.NewOntologyRunSQLTool(state, sqlExec))
		reg.RegisterTool(tools.NewOntologySubmitTool(state, sqlExec, vizPlanner))
		for _, extra := range extraTools {
			reg.RegisterTool(extra)
		}

		eb := event.NewEventBus()
		var recorded []event.AgentToolResultData
		var recMu sync.Mutex
		eb.On(event.EventAgentToolResult, func(_ context.Context, evt event.Event) error {
			data, ok := evt.Data.(event.AgentToolResultData)
			if ok {
				recMu.Lock()
				recorded = append(recorded, data)
				recMu.Unlock()
			}
			return nil
		})

		cfg := &types.AgentConfig{
			MaxIterations:    10,
			MaxContextTokens: 200000,
			Temperature:      0,
		}
		engine := agent.NewAgentEngine(cfg, &scriptedAgentChat{handler: script}, reg, eb, kbInfos, nil, "sess-e2e-"+t.Name(), "You are a WeKnora data analyst assistant.")
		require.NotNil(t, engine)
		engine.SetOntologyDatabases([]*agent.OntologyDatabaseInfo{{
			ID:          db.ID,
			Name:        db.Name,
			Dialect:     dialect,
			Description: db.Description,
		}})
		return engine, &recorded, state
	}

	qOrders := quoteQualified(dialect, schemaName, "orders")
	qCustomers := quoteQualified(dialect, schemaName, "customers")
	qRegions := quoteQualified(dialect, schemaName, "regions")
	qOrderItems := quoteQualified(dialect, schemaName, "order_items")

	// ------------------------------------------------------------------------
	// 场景 2：多表 Join 聚合问数 + 缓存复用 + 图表推荐
	// ------------------------------------------------------------------------
	t.Run("Scenario2_MultiTableJoinAndChart", func(t *testing.T) {
		joinSQL := fmt.Sprintf(
			"SELECT r.region_name, SUM(o.order_amount) AS total_revenue "+
				"FROM %s o "+
				"JOIN %s c ON o.customer_id = c.customer_id "+
				"JOIN %s r ON c.region_id = r.region_id "+
				"WHERE o.status = 'PAID' "+
				"GROUP BY r.region_name "+
				"ORDER BY total_revenue DESC",
			qOrders, qCustomers, qRegions,
		)

		beforeExec := conn.ExecCount()
		var retrievedText string
		round := 0
		engine, toolResults, _ := newTurnHarness(t, "统计各区域已支付订单总销售额", func(_ context.Context, msgs []chat.Message) types.StreamResponse {
			round++
			switch round {
			case 1:
				return singleToolCallResponse("call-s2-1", tools.ToolOntologyRetrieve, mustJSON(map[string]any{
					"query":   "各区域已支付订单销售额 SKU_PRO_001 regions customers orders",
					"purpose": "sql",
				}))
			case 2:
				retrievedText = lastToolMessageContent(msgs)
				return singleToolCallResponse("call-s2-2", tools.ToolOntologyRunSQL, mustJSON(map[string]any{
					"database_id": db.ID,
					"sql":         joinSQL,
				}))
			case 3:
				return singleToolCallResponse("call-s2-3", tools.ToolOntologySubmit, mustJSON(map[string]any{
					"database_id": db.ID,
					"sql":         joinSQL,
					"response":    "各区域已支付订单总销售额：East China 为 800，North China 为 400。",
				}))
			default:
				return finalTextResponse("已完成统计：East China 已支付销售额 800，North China 已支付销售额 400。")
			}
		}, nil)

		state, err := engine.Execute(ctx, "sess-s2", "msg-s2", "统计各区域已支付订单总销售额", nil)
		require.NoError(t, err)
		require.True(t, state.IsComplete)

		// 验证检索包含精确标识符、语义外键 Join 路径与日期格式提示。
		require.Contains(t, retrievedText, "sku_code")
		require.Contains(t, retrievedText, "customers.region_id")
		require.Contains(t, retrievedText, "regions.region_id")

		// run_sql + 同 SQL submit 应严格复用缓存，底层连接器仅执行 1 次 SQL。
		require.Equal(t, int64(1), conn.ExecCount()-beforeExec, "相同 SQL 的 submit 应复用 run_sql 缓存")

		submitEvt := findLastToolResult(*toolResults, tools.ToolOntologySubmit)
		require.True(t, submitEvt.Success)
		require.Equal(t, tools.OntologyDisplayTypeQueryResult, submitEvt.Data["display_type"])
		require.Equal(t, 2, submitEvt.Data["row_count"])

		rows := extractResultRows(t, submitEvt.Data["rows"])
		require.Equal(t, "East China", fmt.Sprint(rows[0]["region_name"]))
		require.InDelta(t, 800.0, toFloat64(t, rows[0]["total_revenue"]), 0.01)
		require.Equal(t, "North China", fmt.Sprint(rows[1]["region_name"]))
		require.InDelta(t, 400.0, toFloat64(t, rows[1]["total_revenue"]), 0.01)

		chart, ok := submitEvt.Data["chart_spec"].(*viz.ChartSpec)
		require.True(t, ok, "chart_spec 应由真实 viz.LLMPlanner 生成")
		require.NotNil(t, chart)
		require.Equal(t, "bar", chart.Type)
		require.Equal(t, "region_name", chart.XField)
		require.Equal(t, []string{"total_revenue"}, chart.YFields)

		_, marshalErr := json.Marshal(submitEvt.Data)
		require.NoError(t, marshalErr, "结果负载与 chart_spec 必须可正常序列化为 JSON")
	})

	// ------------------------------------------------------------------------
	// 场景 3：错列名（Levenshtein 防幻觉）拦截与下一轮自纠
	// ------------------------------------------------------------------------
	t.Run("Scenario3_WrongColumnSelfCorrection", func(t *testing.T) {
		badSQL := fmt.Sprintf("SELECT SUM(o.ordr_amount) AS paid_total FROM %s o WHERE o.status = 'PAID'", qOrders)
		goodSQL := fmt.Sprintf("SELECT SUM(o.order_amount) AS paid_total FROM %s o WHERE o.status = 'PAID'", qOrders)

		round := 0
		var sawLevenshteinHint bool
		engine, toolResults, turnState := newTurnHarness(t, "计算已支付订单总额", func(_ context.Context, msgs []chat.Message) types.StreamResponse {
			round++
			switch round {
			case 1:
				return singleToolCallResponse("call-s3-1", tools.ToolOntologyRetrieve, mustJSON(map[string]any{
					"query":   "orders 订单金额 状态",
					"purpose": "sql",
				}))
			case 2:
				return singleToolCallResponse("call-s3-2", tools.ToolOntologyRunSQL, mustJSON(map[string]any{
					"database_id": db.ID,
					"sql":         badSQL,
				}))
			case 3:
				// 必须真实收到 sqlguard 对 order_amount 的纠偏建议才允许进入修正轮次。
				errText := lastToolMessageContent(msgs)
				if strings.Contains(errText, "order_amount") {
					sawLevenshteinHint = true
				}
				return singleToolCallResponse("call-s3-3", tools.ToolOntologyRunSQL, mustJSON(map[string]any{
					"database_id": db.ID,
					"sql":         goodSQL,
				}))
			case 4:
				return singleToolCallResponse("call-s3-4", tools.ToolOntologySubmit, mustJSON(map[string]any{
					"database_id": db.ID,
					"sql":         goodSQL,
					"response":    "已支付订单总额为 1200。",
				}))
			default:
				return finalTextResponse("已修正列名并返回正确总额 1200。")
			}
		}, nil)

		state, err := engine.Execute(ctx, "sess-s3", "msg-s3", "计算已支付订单总额", nil)
		require.NoError(t, err)
		require.True(t, state.IsComplete)
		require.True(t, sawLevenshteinHint, "sqlguard 必须在工具错误中给出 order_amount 列名纠偏建议")
		// 仅正确的那次 run_sql 消耗了 1 个 SQL 预算（防幻觉拦截不扣预算）。
		require.Equal(t, tools.DefaultOntologyMaxSQLRuns-1, turnState.SQLBudgetRemaining())

		submitEvt := findLastToolResult(*toolResults, tools.ToolOntologySubmit)
		require.True(t, submitEvt.Success)
		rows := extractResultRows(t, submitEvt.Data["rows"])
		require.Len(t, rows, 1)
		require.InDelta(t, 1200.0, toFloat64(t, rows[0]["paid_total"]), 0.01)
	})

	// ------------------------------------------------------------------------
	// 场景 4：Join 扇出膨胀（1:N）拦截与 CTE 预聚合自纠
	// ------------------------------------------------------------------------
	t.Run("Scenario4_JoinFanoutSelfCorrection", func(t *testing.T) {
		inflatedSQL := fmt.Sprintf(
			"SELECT r.region_name, SUM(o.order_amount) AS total_revenue "+
				"FROM %s o "+
				"JOIN %s oi ON o.order_id = oi.order_id "+
				"JOIN %s c ON o.customer_id = c.customer_id "+
				"JOIN %s r ON c.region_id = r.region_id "+
				"WHERE o.status = 'PAID' "+
				"GROUP BY r.region_name",
			qOrders, qOrderItems, qCustomers, qRegions,
		)
		cteSQL := fmt.Sprintf(
			"WITH item_totals AS ("+
				"SELECT order_id, SUM(qty) AS total_qty FROM %s GROUP BY order_id"+
				") "+
				"SELECT r.region_name, SUM(o.order_amount) AS total_revenue, SUM(it.total_qty) AS total_qty "+
				"FROM %s o "+
				"JOIN item_totals it ON it.order_id = o.order_id "+
				"JOIN %s c ON o.customer_id = c.customer_id "+
				"JOIN %s r ON c.region_id = r.region_id "+
				"WHERE o.status = 'PAID' "+
				"GROUP BY r.region_name "+
				"ORDER BY total_revenue DESC",
			qOrderItems, qOrders, qCustomers, qRegions,
		)

		round := 0
		var sawFanoutRejection bool
		question := "按区域统计已支付订单金额与明细总件数，用饼图展示件数占比"
		engine, toolResults, _ := newTurnHarness(t, question, func(_ context.Context, msgs []chat.Message) types.StreamResponse {
			round++
			switch round {
			case 1:
				return singleToolCallResponse("call-s4-1", tools.ToolOntologyRetrieve, mustJSON(map[string]any{
					"query":   "orders order_items customers regions order_amount qty",
					"purpose": "sql",
				}))
			case 2:
				return singleToolCallResponse("call-s4-2", tools.ToolOntologySubmit, mustJSON(map[string]any{
					"database_id": db.ID,
					"sql":         inflatedSQL,
					"response":    "按区域统计金额",
				}))
			case 3:
				errText := strings.ToLower(lastToolMessageContent(msgs))
				if strings.Contains(errText, "cte") || strings.Contains(errText, "pre-aggregate") || strings.Contains(errText, "fanout") || strings.Contains(errText, "duplicate") {
					sawFanoutRejection = true
				}
				return singleToolCallResponse("call-s4-3", tools.ToolOntologySubmit, mustJSON(map[string]any{
					"database_id": db.ID,
					"sql":         cteSQL,
					"chart":       map[string]any{"type": "pie", "x_field": "region_name", "y_fields": []string{"total_qty"}},
					"response":    "使用 CTE 对订单明细预聚合后，East China 销售额 800（6 件），North China 400（4 件）。",
				}))
			default:
				return finalTextResponse("已通过 CTE 预聚合消除 1:N 扇出膨胀并得出准确结果。")
			}
		}, nil)

		state, err := engine.Execute(ctx, "sess-s4", "msg-s4", question, nil)
		require.NoError(t, err)
		require.True(t, state.IsComplete)
		require.True(t, sawFanoutRejection, "1:N 扇出 SUM 必须被 Fanout 护栏拦截并提示 CTE/预聚合")

		submitEvt := findLastToolResult(*toolResults, tools.ToolOntologySubmit)
		require.True(t, submitEvt.Success)
		rows := extractResultRows(t, submitEvt.Data["rows"])
		require.Len(t, rows, 2)
		require.Equal(t, "East China", fmt.Sprint(rows[0]["region_name"]))
		require.InDelta(t, 800.0, toFloat64(t, rows[0]["total_revenue"]), 0.01)
		require.InDelta(t, 6.0, toFloat64(t, rows[0]["total_qty"]), 0.01)
		require.Equal(t, "North China", fmt.Sprint(rows[1]["region_name"]))
		require.InDelta(t, 400.0, toFloat64(t, rows[1]["total_revenue"]), 0.01)
		require.InDelta(t, 4.0, toFloat64(t, rows[1]["total_qty"]), 0.01)
		chart, _ := submitEvt.Data["chart_spec"].(*viz.ChartSpec)
		require.NotNil(t, chart)
		require.Equal(t, viz.ChartTypePie, chart.Type)
		require.Equal(t, []string{"total_qty"}, chart.YFields)
		require.Equal(t, 6.0, chart.Data[0]["total_qty"])
	})

	// ------------------------------------------------------------------------
	// 场景 5：空结果滤值探针拦截与基于真实存储值的下一轮自纠
	// ------------------------------------------------------------------------
	t.Run("Scenario5_EmptyResultProbeSelfCorrection", func(t *testing.T) {
		// 使用 'SETTLED' 确保无论 PG 区分大小写还是 MySQL utf8mb4_0900_ai_ci 大小写不敏感均稳定返回 0 行。
		wrongFilterSQL := fmt.Sprintf("SELECT o.order_id, o.order_amount FROM %s o WHERE o.status = 'SETTLED'", qOrders)
		fixedFilterSQL := fmt.Sprintf("SELECT o.order_id, o.order_amount FROM %s o WHERE o.status = 'PAID' ORDER BY o.order_id", qOrders)

		round := 0
		var sawProbeValues bool
		engine, toolResults, _ := newTurnHarness(t, "列出已结算完成的订单", func(_ context.Context, msgs []chat.Message) types.StreamResponse {
			round++
			switch round {
			case 1:
				return singleToolCallResponse("call-s5-1", tools.ToolOntologyRetrieve, mustJSON(map[string]any{
					"query":   "orders status order_amount",
					"purpose": "sql",
				}))
			case 2:
				return singleToolCallResponse("call-s5-2", tools.ToolOntologySubmit, mustJSON(map[string]any{
					"database_id": db.ID,
					"sql":         wrongFilterSQL,
					"response":    "已结算订单如下",
				}))
			case 3:
				probeMsg := lastToolMessageContent(msgs)
				if strings.Contains(probeMsg, "Not accepted yet") && strings.Contains(probeMsg, "'PAID'") {
					sawProbeValues = true
				}
				return singleToolCallResponse("call-s5-3", tools.ToolOntologySubmit, mustJSON(map[string]any{
					"database_id": db.ID,
					"sql":         fixedFilterSQL,
					"response":    "根据数据库真实状态枚举 'PAID'，共查到 3 笔已支付订单。",
				}))
			default:
				return finalTextResponse("已根据探针返回的真实枚举值 'PAID' 完成修正查询。")
			}
		}, nil)

		state, err := engine.Execute(ctx, "sess-s5", "msg-s5", "列出已结算完成的订单", nil)
		require.NoError(t, err)
		require.True(t, state.IsComplete)
		require.True(t, sawProbeValues, "空结果探针必须执行只读探测并在报错中返回真实值 'PAID'")

		submitEvt := findLastToolResult(*toolResults, tools.ToolOntologySubmit)
		require.True(t, submitEvt.Success)
		require.Equal(t, 3, submitEvt.Data["row_count"])
	})

	// ------------------------------------------------------------------------
	// 场景 6：纯元数据问答（purpose="information"，零 SQL 执行）
	// ------------------------------------------------------------------------
	t.Run("Scenario6_MetadataInformationOnly", func(t *testing.T) {
		beforeExec := conn.ExecCount()
		var infoText string
		round := 0
		engine, toolResults, _ := newTurnHarness(t, "解释 Order 术语定义及 order_date_str 字段格式", func(_ context.Context, msgs []chat.Message) types.StreamResponse {
			round++
			switch round {
			case 1:
				return singleToolCallResponse("call-s6-1", tools.ToolOntologyRetrieve, mustJSON(map[string]any{
					"query":   "Order order_date_str status",
					"purpose": "information",
				}))
			case 2:
				infoText = lastToolMessageContent(msgs)
				return singleToolCallResponse("call-s6-2", tools.ToolOntologySubmit, mustJSON(map[string]any{
					"database_id": db.ID,
					"sql":         "",
					"response":    "Order 表示客户下单记录，其中 order_date_str 采用 6 位 YYMMDD 格式编码，status 包含 PAID/PENDING/REFUNDED/CANCELLED。",
				}))
			default:
				return finalTextResponse("Order 术语定义及日期格式已说明完毕。")
			}
		}, nil)

		state, err := engine.Execute(ctx, "sess-s6", "msg-s6", "解释 Order 术语定义及 order_date_str 字段格式", nil)
		require.NoError(t, err)
		require.True(t, state.IsComplete)
		require.Equal(t, int64(0), conn.ExecCount()-beforeExec, "purpose=information 不得执行任何外部 SQL")
		require.Contains(t, infoText, "Order")
		require.Contains(t, infoText, "order_date_str")

		submitEvt := findLastToolResult(*toolResults, tools.ToolOntologySubmit)
		require.True(t, submitEvt.Success)
		require.Equal(t, "", submitEvt.Data["sql"])
		require.Equal(t, 0, submitEvt.Data["row_count"])
	})

	// ------------------------------------------------------------------------
	// 场景 7：文档知识库 + 业务数据库混合问答
	// ------------------------------------------------------------------------
	t.Run("Scenario7_HybridKnowledgeBaseAndDatabase", func(t *testing.T) {
		kbTool := &stubHybridKnowledgeTool{}
		kbInfos := []*agent.KnowledgeBaseInfo{{
			ID:          "kb-finance-policy",
			Name:        "财务指标口径规范库",
			Description: "包含净销售额、退款剔除与结算统计口径规则",
			Type:        "document",
			DocCount:    1,
		}}

		hybridSQL := fmt.Sprintf("SELECT SUM(o.order_amount) AS net_sales FROM %s o WHERE o.status = 'PAID'", qOrders)
		round := 0
		var kbPolicySeen string
		engine, toolResults, _ := newTurnHarness(t, "依据公司财务规范计算当前净销售额", func(_ context.Context, msgs []chat.Message) types.StreamResponse {
			round++
			switch round {
			case 1:
				return singleToolCallResponse("call-s7-1", tools.ToolSearchKnowledge, mustJSON(map[string]any{
					"query": "净销售额 口径 退款 取消",
				}))
			case 2:
				kbPolicySeen = lastToolMessageContent(msgs)
				return singleToolCallResponse("call-s7-2", tools.ToolOntologyRetrieve, mustJSON(map[string]any{
					"query":   "orders order_amount status",
					"purpose": "sql",
				}))
			case 3:
				return singleToolCallResponse("call-s7-3", tools.ToolOntologyRunSQL, mustJSON(map[string]any{
					"database_id": db.ID,
					"sql":         hybridSQL,
				}))
			case 4:
				return singleToolCallResponse("call-s7-4", tools.ToolOntologySubmit, mustJSON(map[string]any{
					"database_id": db.ID,
					"sql":         hybridSQL,
					"response":    "依据《财务指标口径规范》，净销售额仅统计 status='PAID' 订单并剔除 REFUNDED/CANCELLED，当前净销售额为 1200。",
					"assumptions": []string{"依据财务指标口径规范库：净销售额仅统计 status='PAID' 订单，已剔除退款与取消订单"},
				}))
			default:
				return finalTextResponse("结合文档规范与业务库实算，当前净销售额为 1200。")
			}
		}, kbInfos, kbTool)

		state, err := engine.Execute(ctx, "sess-s7", "msg-s7", "依据公司财务规范计算当前净销售额", nil)
		require.NoError(t, err)
		require.True(t, state.IsComplete)
		require.Equal(t, 1, kbTool.calls, "同一会话必须调用 search_knowledge 查询文档口径")
		require.Contains(t, kbPolicySeen, "PAID")

		kbEvt := findLastToolResult(*toolResults, tools.ToolSearchKnowledge)
		require.True(t, kbEvt.Success)
		retEvt := findLastToolResult(*toolResults, tools.ToolOntologyRetrieve)
		require.True(t, retEvt.Success)
		submitEvt := findLastToolResult(*toolResults, tools.ToolOntologySubmit)
		require.True(t, submitEvt.Success)
		require.Equal(t, tools.OntologyDisplayTypeQueryResult, submitEvt.Data["display_type"])

		rows := extractResultRows(t, submitEvt.Data["rows"])
		require.Len(t, rows, 1)
		require.InDelta(t, 1200.0, toFloat64(t, rows[0]["net_sales"]), 0.01)
		assumptions, ok := submitEvt.Data["assumptions"].([]string)
		require.True(t, ok)
		require.NotEmpty(t, assumptions)
	})
}

// ============================================================================
// 共享 Schema DDL & 种子数据生成（离线 SQLite 与真实 PG / MySQL 一致）
// ============================================================================

func buildPostgresDDLAndSeed(schemaName string) []string {
	qS := quoteIdent(types.OntologyDialectPostgres, schemaName)
	qRegions := quoteQualified(types.OntologyDialectPostgres, schemaName, "regions")
	qCustomers := quoteQualified(types.OntologyDialectPostgres, schemaName, "customers")
	qProducts := quoteQualified(types.OntologyDialectPostgres, schemaName, "products")
	qOrders := quoteQualified(types.OntologyDialectPostgres, schemaName, "orders")
	qOrderItems := quoteQualified(types.OntologyDialectPostgres, schemaName, "order_items")
	qCustomerTags := quoteQualified(types.OntologyDialectPostgres, schemaName, "customer_tags")

	_ = qS
	stmts := []string{
		fmt.Sprintf(`CREATE TABLE %s (region_id INT PRIMARY KEY, region_code VARCHAR(16) NOT NULL, region_name VARCHAR(64) NOT NULL)`, qRegions),
		fmt.Sprintf(`CREATE TABLE %s (customer_id INT PRIMARY KEY, customer_name VARCHAR(64) NOT NULL, tier VARCHAR(32) NOT NULL, region_id INT NOT NULL)`, qCustomers),
		fmt.Sprintf(`CREATE TABLE %s (product_id INT PRIMARY KEY, sku_code VARCHAR(32) NOT NULL, category VARCHAR(32) NOT NULL, unit_price NUMERIC(10,2) NOT NULL)`, qProducts),
		fmt.Sprintf(`CREATE TABLE %s (order_id INT PRIMARY KEY, customer_id INT NOT NULL REFERENCES %s(customer_id), order_date_str VARCHAR(16) NOT NULL, status VARCHAR(32) NOT NULL, order_amount NUMERIC(10,2) NOT NULL)`, qOrders, qCustomers),
		fmt.Sprintf(`CREATE TABLE %s (item_id INT PRIMARY KEY, order_id INT NOT NULL, product_id INT NOT NULL REFERENCES %s(product_id), qty INT NOT NULL, line_amount NUMERIC(10,2) NOT NULL)`, qOrderItems, qProducts),
		fmt.Sprintf(`CREATE TABLE %s (customer_id INT NOT NULL, tag_code VARCHAR(32) NOT NULL, assigned_by VARCHAR(32) NOT NULL, PRIMARY KEY (customer_id, tag_code))`, qCustomerTags),
	}
	return append(stmts, buildCommonSeedSQL(types.OntologyDialectPostgres, schemaName)...)
}

func buildMySQLDDLAndSeed(schemaName string) []string {
	qRegions := quoteQualified(types.OntologyDialectMySQL, schemaName, "regions")
	qCustomers := quoteQualified(types.OntologyDialectMySQL, schemaName, "customers")
	qProducts := quoteQualified(types.OntologyDialectMySQL, schemaName, "products")
	qOrders := quoteQualified(types.OntologyDialectMySQL, schemaName, "orders")
	qOrderItems := quoteQualified(types.OntologyDialectMySQL, schemaName, "order_items")
	qCustomerTags := quoteQualified(types.OntologyDialectMySQL, schemaName, "customer_tags")

	stmts := []string{
		fmt.Sprintf("CREATE TABLE %s (region_id INT PRIMARY KEY, region_code VARCHAR(16) NOT NULL, region_name VARCHAR(64) NOT NULL) ENGINE=InnoDB", qRegions),
		fmt.Sprintf("CREATE TABLE %s (customer_id INT PRIMARY KEY, customer_name VARCHAR(64) NOT NULL, tier VARCHAR(32) NOT NULL, region_id INT NOT NULL) ENGINE=InnoDB", qCustomers),
		fmt.Sprintf("CREATE TABLE %s (product_id INT PRIMARY KEY, sku_code VARCHAR(32) NOT NULL, category VARCHAR(32) NOT NULL, unit_price DECIMAL(10,2) NOT NULL) ENGINE=InnoDB", qProducts),
		fmt.Sprintf("CREATE TABLE %s (order_id INT PRIMARY KEY, customer_id INT NOT NULL, order_date_str VARCHAR(16) NOT NULL, status VARCHAR(32) NOT NULL, order_amount DECIMAL(10,2) NOT NULL, CONSTRAINT fk_orders_customer FOREIGN KEY (customer_id) REFERENCES %s(customer_id)) ENGINE=InnoDB", qOrders, qCustomers),
		fmt.Sprintf("CREATE TABLE %s (item_id INT PRIMARY KEY, order_id INT NOT NULL, product_id INT NOT NULL, qty INT NOT NULL, line_amount DECIMAL(10,2) NOT NULL, CONSTRAINT fk_items_product FOREIGN KEY (product_id) REFERENCES %s(product_id)) ENGINE=InnoDB", qOrderItems, qProducts),
		fmt.Sprintf("CREATE TABLE %s (customer_id INT NOT NULL, tag_code VARCHAR(32) NOT NULL, assigned_by VARCHAR(32) NOT NULL, PRIMARY KEY (customer_id, tag_code)) ENGINE=InnoDB", qCustomerTags),
	}
	return append(stmts, buildCommonSeedSQL(types.OntologyDialectMySQL, schemaName)...)
}

func buildCommonSeedSQL(dialect, schemaName string) []string {
	qRegions := quoteQualified(dialect, schemaName, "regions")
	qCustomers := quoteQualified(dialect, schemaName, "customers")
	qProducts := quoteQualified(dialect, schemaName, "products")
	qOrders := quoteQualified(dialect, schemaName, "orders")
	qOrderItems := quoteQualified(dialect, schemaName, "order_items")
	qCustomerTags := quoteQualified(dialect, schemaName, "customer_tags")

	return []string{
		fmt.Sprintf("INSERT INTO %s (region_id, region_code, region_name) VALUES (1, 'EAST', 'East China'), (2, 'NORTH', 'North China'), (3, 'SOUTH', 'South China')", qRegions),
		fmt.Sprintf("INSERT INTO %s (customer_id, customer_name, tier, region_id) VALUES (1, 'Acme Corp', 'ENTERPRISE', 1), (2, 'Beta Tech', 'VIP', 2), (3, 'Gamma Retail', 'STANDARD', 3), (4, 'Delta Lab', 'VIP', 1)", qCustomers),
		fmt.Sprintf("INSERT INTO %s (product_id, sku_code, category, unit_price) VALUES (10, 'SKU_PRO_001', 'Hardware', 200.00), (20, 'SKU_PRO_002', 'Software', 100.00), (30, 'SKU_STD_003', 'Service', 150.00), (40, 'SKU_ENT_004', 'Cloud', 50.00)", qProducts),
		// 6 笔订单覆盖 4 种枚举与清晰可验证的 YYMMDD 日期串（年份 26 不与 YYYYMM 冲突）。
		fmt.Sprintf("INSERT INTO %s (order_id, customer_id, order_date_str, status, order_amount) VALUES (101, 1, '260115', 'PAID', 500.00), (102, 1, '260118', 'PAID', 300.00), (103, 2, '260220', 'PAID', 400.00), (104, 2, '260224', 'REFUNDED', 150.00), (105, 3, '260328', 'PENDING', 200.00), (106, 4, '260425', 'CANCELLED', 100.00)", qOrders),
		// 每笔订单 2 条明细，order_items.order_id 刻意呈现 1:N 重复（distinct_ratio = 0.50）。
		// Paid 明细总件数：East China = (2+1)+(1+2) = 6, North China = (3+1) = 4。
		fmt.Sprintf("INSERT INTO %s (item_id, order_id, product_id, qty, line_amount) VALUES (1, 101, 10, 2, 400.00), (2, 101, 20, 1, 100.00), (3, 102, 20, 1, 100.00), (4, 102, 10, 2, 200.00), (5, 103, 20, 3, 300.00), (6, 103, 40, 1, 100.00), (7, 104, 30, 1, 150.00), (8, 104, 40, 1, 50.00), (9, 105, 10, 1, 150.00), (10, 105, 40, 1, 50.00), (11, 106, 20, 1, 50.00), (12, 106, 40, 1, 50.00)", qOrderItems),
		fmt.Sprintf("INSERT INTO %s (customer_id, tag_code, assigned_by) VALUES (1, 'KEY_ACCT', 'ops'), (1, 'RENEWAL', 'ops'), (2, 'KEY_ACCT', 'ops'), (3, 'PILOT', 'ops')", qCustomerTags),
	}
}

// ============================================================================
// 离线双模态 SQLite Connector（真实 SQL 执行，零虚假返回值）
// ============================================================================

type e2eTrackedConnector interface {
	connector.Connector
	ExecCount() int64
}

type countingConnector struct {
	connector.Connector
	execCount atomic.Int64
}

func newCountingE2EConnector(inner connector.Connector) *countingConnector {
	return &countingConnector{Connector: inner}
}

func (c *countingConnector) Close() error { return nil }

func (c *countingConnector) ExecuteReadOnly(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error) {
	c.execCount.Add(1)
	return c.Connector.ExecuteReadOnly(ctx, query, timeout, maxRows)
}

func (c *countingConnector) ExecCount() int64 {
	return c.execCount.Load()
}

type sqliteE2EConnector struct {
	dialect   string
	schema    string
	db        *sql.DB
	execCount atomic.Int64
}

func newSQLiteE2EConnector(t *testing.T, dialect, schema string) *sqliteE2EConnector {
	t.Helper()

	db, err := sql.Open("sqlite3", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	// 通过 ATTACH DATABASE ':memory:' 挂载同名 schema，使 SQLite 原生支持 schema.table 限定引用。
	_, err = db.Exec(fmt.Sprintf("ATTACH DATABASE ':memory:' AS %s", quoteIdent(dialect, schema)))
	require.NoError(t, err)

	// SQLite DDL 不允许 REFERENCES 中携带 schema.table 限定名，但仍可创建在同一 attached schema 内。
	qRegions := quoteQualified(dialect, schema, "regions")
	qCustomers := quoteQualified(dialect, schema, "customers")
	qProducts := quoteQualified(dialect, schema, "products")
	qOrders := quoteQualified(dialect, schema, "orders")
	qOrderItems := quoteQualified(dialect, schema, "order_items")
	qCustomerTags := quoteQualified(dialect, schema, "customer_tags")
	seedStmts := []string{
		fmt.Sprintf("CREATE TABLE %s (region_id INT PRIMARY KEY, region_code VARCHAR(16) NOT NULL, region_name VARCHAR(64) NOT NULL)", qRegions),
		fmt.Sprintf("CREATE TABLE %s (customer_id INT PRIMARY KEY, customer_name VARCHAR(64) NOT NULL, tier VARCHAR(32) NOT NULL, region_id INT NOT NULL)", qCustomers),
		fmt.Sprintf("CREATE TABLE %s (product_id INT PRIMARY KEY, sku_code VARCHAR(32) NOT NULL, category VARCHAR(32) NOT NULL, unit_price DECIMAL(10,2) NOT NULL)", qProducts),
		fmt.Sprintf("CREATE TABLE %s (order_id INT PRIMARY KEY, customer_id INT NOT NULL REFERENCES customers(customer_id), order_date_str VARCHAR(16) NOT NULL, status VARCHAR(32) NOT NULL, order_amount DECIMAL(10,2) NOT NULL)", qOrders),
		fmt.Sprintf("CREATE TABLE %s (item_id INT PRIMARY KEY, order_id INT NOT NULL, product_id INT NOT NULL REFERENCES products(product_id), qty INT NOT NULL, line_amount DECIMAL(10,2) NOT NULL)", qOrderItems),
		fmt.Sprintf("CREATE TABLE %s (customer_id INT NOT NULL, tag_code VARCHAR(32) NOT NULL, assigned_by VARCHAR(32) NOT NULL, PRIMARY KEY (customer_id, tag_code))", qCustomerTags),
	}
	seedStmts = append(seedStmts, buildCommonSeedSQL(dialect, schema)...)

	for _, stmt := range seedStmts {
		_, err = db.Exec(stmt)
		require.NoError(t, err, "seed sqlite fixture (%s): %s", dialect, stmt)
	}

	return &sqliteE2EConnector{
		dialect: dialect,
		schema:  schema,
		db:      db,
	}
}

func (c *sqliteE2EConnector) Dialect() string  { return c.dialect }
func (c *sqliteE2EConnector) Close() error     { return nil }
func (c *sqliteE2EConnector) ExecCount() int64 { return c.execCount.Load() }

func (c *sqliteE2EConnector) Ping(ctx context.Context) error {
	return c.db.PingContext(ctx)
}

func (c *sqliteE2EConnector) ListSchemas(context.Context) ([]string, error) {
	return []string{c.schema}, nil
}

func (c *sqliteE2EConnector) ExtractCatalog(_ context.Context, schemaWhitelist []string) (*connector.CatalogSnapshot, error) {
	if len(schemaWhitelist) > 0 {
		allowed := connector.NormalizeSchemaWhitelist(schemaWhitelist)
		if _, ok := allowed[strings.ToLower(c.schema)]; !ok {
			return &connector.CatalogSnapshot{}, nil
		}
	}

	intType := "integer"
	textType := "character varying"
	numType := "numeric"
	if c.dialect == types.OntologyDialectMySQL {
		intType = "int"
		textType = "varchar"
		numType = "decimal"
	}

	notNull := false
	col := func(table, name, dt string, pos int) connector.ColumnInfo {
		return connector.ColumnInfo{
			Schema:          c.schema,
			Table:           table,
			Name:            name,
			DataType:        dt,
			IsNullable:      &notNull,
			OrdinalPosition: pos,
		}
	}

	return &connector.CatalogSnapshot{
		Schemas: []connector.SchemaInfo{{Name: c.schema}},
		Tables: []connector.TableInfo{
			{
				Schema:      c.schema,
				Name:        "regions",
				TableType:   connector.TableTypeBaseTable,
				PrimaryKeys: []string{"region_id"},
				RowCountEst: 3,
				Columns: []connector.ColumnInfo{
					col("regions", "region_id", intType, 1),
					col("regions", "region_code", textType, 2),
					col("regions", "region_name", textType, 3),
				},
			},
			{
				Schema:      c.schema,
				Name:        "customers",
				TableType:   connector.TableTypeBaseTable,
				PrimaryKeys: []string{"customer_id"},
				RowCountEst: 4,
				Columns: []connector.ColumnInfo{
					col("customers", "customer_id", intType, 1),
					col("customers", "customer_name", textType, 2),
					col("customers", "tier", textType, 3),
					col("customers", "region_id", intType, 4),
				},
			},
			{
				Schema:      c.schema,
				Name:        "products",
				TableType:   connector.TableTypeBaseTable,
				PrimaryKeys: []string{"product_id"},
				RowCountEst: 4,
				Columns: []connector.ColumnInfo{
					col("products", "product_id", intType, 1),
					col("products", "sku_code", textType, 2),
					col("products", "category", textType, 3),
					col("products", "unit_price", numType, 4),
				},
			},
			{
				Schema:      c.schema,
				Name:        "orders",
				TableType:   connector.TableTypeBaseTable,
				PrimaryKeys: []string{"order_id"},
				RowCountEst: 6,
				Columns: []connector.ColumnInfo{
					col("orders", "order_id", intType, 1),
					col("orders", "customer_id", intType, 2),
					col("orders", "order_date_str", textType, 3),
					col("orders", "status", textType, 4),
					col("orders", "order_amount", numType, 5),
				},
			},
			{
				Schema:      c.schema,
				Name:        "order_items",
				TableType:   connector.TableTypeBaseTable,
				PrimaryKeys: []string{"item_id"},
				RowCountEst: 12,
				Columns: []connector.ColumnInfo{
					col("order_items", "item_id", intType, 1),
					col("order_items", "order_id", intType, 2),
					col("order_items", "product_id", intType, 3),
					col("order_items", "qty", intType, 4),
					col("order_items", "line_amount", numType, 5),
				},
			},
			{
				Schema:      c.schema,
				Name:        "customer_tags",
				TableType:   connector.TableTypeBaseTable,
				PrimaryKeys: []string{"customer_id", "tag_code"},
				RowCountEst: 4,
				Columns: []connector.ColumnInfo{
					col("customer_tags", "customer_id", intType, 1),
					col("customer_tags", "tag_code", textType, 2),
					col("customer_tags", "assigned_by", textType, 3),
				},
			},
		},
		// 仅暴露 2 条显式声明外键，刻意隐藏 customers.region_id 与 order_items.order_id 验证 Stage 3 发现。
		ForeignKeys: []connector.ForeignKeyInfo{
			{
				SourceSchema: c.schema, SourceTable: "orders", SourceColumn: "customer_id",
				TargetSchema: c.schema, TargetTable: "customers", TargetColumn: "customer_id",
			},
			{
				SourceSchema: c.schema, SourceTable: "order_items", SourceColumn: "product_id",
				TargetSchema: c.schema, TargetTable: "products", TargetColumn: "product_id",
			},
		},
	}, nil
}

func (c *sqliteE2EConnector) SampleTable(ctx context.Context, schema, table string, columns []string, limit int) (*connector.QueryResult, error) {
	if len(columns) == 0 {
		return &connector.QueryResult{Columns: []string{}, Rows: []map[string]any{}}, nil
	}
	if limit <= 0 {
		limit = connector.DefaultSampleLimit
	}
	quotedCols := make([]string, len(columns))
	for i, col := range columns {
		quotedCols[i] = quoteIdent(c.dialect, col)
	}
	query := fmt.Sprintf("SELECT %s FROM %s LIMIT %d", strings.Join(quotedCols, ", "), quoteQualified(c.dialect, schema, table), limit)
	return c.runSQL(ctx, query, limit)
}

func (c *sqliteE2EConnector) ProbeDistinctValues(ctx context.Context, schema, table, column string, limit int, orderAsc bool) ([]any, error) {
	if limit <= 0 {
		limit = 20
	}
	qCol := quoteIdent(c.dialect, column)
	qTbl := quoteQualified(c.dialect, schema, table)
	var query string
	if orderAsc {
		query = fmt.Sprintf("SELECT DISTINCT %s FROM %s WHERE %s IS NOT NULL ORDER BY %s ASC LIMIT %d", qCol, qTbl, qCol, qCol, limit)
	} else {
		query = fmt.Sprintf("SELECT %s FROM %s WHERE %s IS NOT NULL GROUP BY %s ORDER BY COUNT(*) DESC LIMIT %d", qCol, qTbl, qCol, qCol, limit)
	}
	res, err := c.runSQL(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	vals := make([]any, 0, len(res.Rows))
	for _, r := range res.Rows {
		if len(res.Columns) > 0 {
			vals = append(vals, r[res.Columns[0]])
		}
	}
	return vals, nil
}

func (c *sqliteE2EConnector) CountNonNullBatch(ctx context.Context, schema, table string, columns []string) (map[string]int64, error) {
	out := make(map[string]int64, len(columns))
	if len(columns) == 0 {
		return out, nil
	}
	exprs := make([]string, len(columns))
	for i, col := range columns {
		exprs[i] = fmt.Sprintf("COUNT(%s) AS %s", quoteIdent(c.dialect, col), quoteIdent(c.dialect, col))
	}
	query := fmt.Sprintf("SELECT %s FROM %s", strings.Join(exprs, ", "), quoteQualified(c.dialect, schema, table))
	res, err := c.runSQL(ctx, query, 1)
	if err != nil {
		return nil, err
	}
	if len(res.Rows) > 0 {
		for _, col := range columns {
			if raw, ok := res.Rows[0][col]; ok {
				switch v := raw.(type) {
				case int64:
					out[col] = v
				case float64:
					out[col] = int64(v)
				}
			}
		}
	}
	return out, nil
}

func (c *sqliteE2EConnector) VerifyJoin(ctx context.Context, leftSchema, leftTable, leftCol, rightSchema, rightTable, rightCol string) (bool, error) {
	query := fmt.Sprintf(
		"SELECT 1 FROM %s l JOIN %s r ON CAST(l.%s AS TEXT) = CAST(r.%s AS TEXT) LIMIT 1",
		quoteQualified(c.dialect, leftSchema, leftTable),
		quoteQualified(c.dialect, rightSchema, rightTable),
		quoteIdent(c.dialect, leftCol),
		quoteIdent(c.dialect, rightCol),
	)
	res, err := c.runSQL(ctx, query, 1)
	if err != nil {
		return false, err
	}
	return len(res.Rows) > 0, nil
}

func (c *sqliteE2EConnector) ExecuteReadOnly(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error) {
	c.execCount.Add(1)
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	return c.runSQL(ctx, query, maxRows)
}

func (c *sqliteE2EConnector) runSQL(ctx context.Context, query string, maxRows int) (*connector.QueryResult, error) {
	if c.dialect == types.OntologyDialectMySQL {
		// TiDB AST Restore 在探测 SQL 中会带出 _UTF8MB4'...' 字符集前导符，真 MySQL 原生支持，SQLite 需剥离前导符。
		query = strings.ReplaceAll(query, "_UTF8MB4'", "'")
		query = strings.ReplaceAll(query, "_utf8mb4'", "'")
	}
	rows, err := c.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	rawCols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	cols := connector.DeduplicateColumnNames(rawCols)
	resultRows := make([]map[string]any, 0)
	truncated := false

	scanDest := make([]any, len(cols))
	scanPtrs := make([]any, len(cols))
	for i := range scanDest {
		scanPtrs[i] = &scanDest[i]
	}

	for rows.Next() {
		if maxRows > 0 && len(resultRows) >= maxRows {
			truncated = true
			break
		}
		if err := rows.Scan(scanPtrs...); err != nil {
			return nil, err
		}
		rowMap := make(map[string]any, len(cols))
		for i, colName := range cols {
			rowMap[colName] = connector.NormalizeCellValue(scanDest[i], connector.DefaultMaxCellChars)
		}
		resultRows = append(resultRows, rowMap)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &connector.QueryResult{
		Columns:   cols,
		Rows:      resultRows,
		RowCount:  len(resultRows),
		Truncated: truncated,
	}, nil
}

// ============================================================================
// 全功能内存仓储 / 向量库 / 检索 Store / 工具执行器（复用真实生产算法）
// ============================================================================

type memOntologyEnv struct {
	mu           sync.RWMutex
	databases    map[string]*types.OntologyDatabase
	schemas      map[string]*types.OntologySchema
	tables       map[string]*types.OntologyTable
	columns      map[string]*types.OntologyColumn
	foreignKeys  map[string]*types.OntologyForeignKey
	runs         map[string]*types.OntologyCompilationRun
	terms        map[string]*types.OntologyTerm
	tableTerms   map[string]types.OntologyTableTerm
	colAttrs     map[string]*types.OntologyColumnAttribute
	sqlAttrs     map[string]*types.OntologySQLAttribute
	termFamilies map[string]*types.OntologyTermFamily
	semanticFKs  map[string]*types.OntologySemanticFK
	embeddings   map[string]vector.Record
}

func newMemOntologyEnv() *memOntologyEnv {
	return &memOntologyEnv{
		databases:    make(map[string]*types.OntologyDatabase),
		schemas:      make(map[string]*types.OntologySchema),
		tables:       make(map[string]*types.OntologyTable),
		columns:      make(map[string]*types.OntologyColumn),
		foreignKeys:  make(map[string]*types.OntologyForeignKey),
		runs:         make(map[string]*types.OntologyCompilationRun),
		terms:        make(map[string]*types.OntologyTerm),
		tableTerms:   make(map[string]types.OntologyTableTerm),
		colAttrs:     make(map[string]*types.OntologyColumnAttribute),
		sqlAttrs:     make(map[string]*types.OntologySQLAttribute),
		termFamilies: make(map[string]*types.OntologyTermFamily),
		semanticFKs:  make(map[string]*types.OntologySemanticFK),
		embeddings:   make(map[string]vector.Record),
	}
}

func (e *memOntologyEnv) IsAvailable() bool { return true }

func (e *memOntologyEnv) registerDatabase(db *types.OntologyDatabase) {
	e.mu.Lock()
	defer e.mu.Unlock()
	cp := *db
	e.databases[db.ID] = &cp
}

// --- OntologyCatalogRepository ---

func (e *memOntologyEnv) ListSchemas(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologySchema, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []*types.OntologySchema
	for _, s := range e.schemas {
		if s.TenantID == tenantID && s.DatabaseID == databaseID {
			cp := *s
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (e *memOntologyEnv) UpsertSchema(_ context.Context, schema *types.OntologySchema) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, existing := range e.schemas {
		if existing.DatabaseID == schema.DatabaseID && existing.Name == schema.Name {
			existing.Description = schema.Description
			existing.UpdatedAt = schema.UpdatedAt
			return nil
		}
	}
	cp := *schema
	e.schemas[schema.ID] = &cp
	return nil
}

func (e *memOntologyEnv) DeleteSchemasNotIn(_ context.Context, tenantID uint64, databaseID string, keepIDs []string) error {
	keep := stringSet(keepIDs)
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, s := range e.schemas {
		if s.TenantID == tenantID && s.DatabaseID == databaseID {
			if _, ok := keep[id]; !ok {
				delete(e.schemas, id)
			}
		}
	}
	return nil
}

func (e *memOntologyEnv) GetSchemaByID(_ context.Context, tenantID uint64, databaseID, schemaID string) (*types.OntologySchema, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	s, ok := e.schemas[schemaID]
	if !ok || s.TenantID != tenantID || s.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *s
	return &cp, nil
}

func (e *memOntologyEnv) ListTables(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTable, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []*types.OntologyTable
	for _, tbl := range e.tables {
		if tbl.TenantID == tenantID && tbl.DatabaseID == databaseID {
			cp := *tbl
			cp.PK = append(types.OntologyStringList{}, tbl.PK...)
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (e *memOntologyEnv) GetTableByID(_ context.Context, tenantID uint64, tableID string) (*types.OntologyTable, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	tbl, ok := e.tables[tableID]
	if !ok || tbl.TenantID != tenantID {
		return nil, nil
	}
	cp := *tbl
	cp.PK = append(types.OntologyStringList{}, tbl.PK...)
	return &cp, nil
}

func (e *memOntologyEnv) UpsertTable(_ context.Context, table *types.OntologyTable) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, existing := range e.tables {
		if existing.SchemaID == table.SchemaID && existing.Name == table.Name {
			existing.TableType = table.TableType
			existing.PK = append(types.OntologyStringList{}, table.PK...)
			existing.RowCountEst = table.RowCountEst
			if !existing.DescriptionCertified {
				existing.IsJunctionTable = table.IsJunctionTable
				existing.Description = table.Description
			}
			existing.UpdatedAt = table.UpdatedAt
			return nil
		}
	}
	cp := *table
	cp.PK = append(types.OntologyStringList{}, table.PK...)
	e.tables[table.ID] = &cp
	return nil
}

func (e *memOntologyEnv) DeleteTablesNotIn(_ context.Context, tenantID uint64, databaseID string, keepIDs []string) error {
	keep := stringSet(keepIDs)
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, tbl := range e.tables {
		if tbl.TenantID == tenantID && tbl.DatabaseID == databaseID {
			if _, ok := keep[id]; !ok {
				delete(e.tables, id)
			}
		}
	}
	return nil
}

func (e *memOntologyEnv) UpdateTableGovernance(
	_ context.Context,
	tenantID uint64,
	databaseID, tableID string,
	description *string,
	descriptionCertified *bool,
	isJunctionTable *bool,
) (*types.OntologyTable, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	tbl, ok := e.tables[tableID]
	if !ok || tbl.TenantID != tenantID || tbl.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if description != nil {
		tbl.Description = *description
	}
	if descriptionCertified != nil {
		tbl.DescriptionCertified = *descriptionCertified
	}
	if isJunctionTable != nil {
		tbl.IsJunctionTable = *isJunctionTable
	}
	cp := *tbl
	cp.PK = append(types.OntologyStringList{}, tbl.PK...)
	return &cp, nil
}

func (e *memOntologyEnv) ListColumnsByTable(_ context.Context, tenantID uint64, tableID string) ([]*types.OntologyColumn, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []*types.OntologyColumn
	for _, col := range e.columns {
		if col.TenantID == tenantID && col.TableID == tableID {
			cp := *col
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OrdinalPosition < out[j].OrdinalPosition })
	return out, nil
}

func (e *memOntologyEnv) ListColumnsByDatabase(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumn, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []*types.OntologyColumn
	for _, col := range e.columns {
		if col.TenantID == tenantID && col.DatabaseID == databaseID {
			cp := *col
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OrdinalPosition < out[j].OrdinalPosition })
	return out, nil
}

func (e *memOntologyEnv) UpsertColumn(_ context.Context, col *types.OntologyColumn) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, existing := range e.columns {
		if existing.TableID == col.TableID && existing.Name == col.Name {
			existing.DataType = col.DataType
			existing.IsNullable = col.IsNullable
			existing.OrdinalPosition = col.OrdinalPosition
			if !existing.DescriptionCertified {
				existing.Description = col.Description
			}
			existing.UpdatedAt = col.UpdatedAt
			return nil
		}
	}
	cp := *col
	e.columns[col.ID] = &cp
	return nil
}

func (e *memOntologyEnv) UpdateColumnProfile(_ context.Context, col *types.OntologyColumn) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	existing, ok := e.columns[col.ID]
	if !ok || existing.TenantID != col.TenantID {
		return errors.New("column not found")
	}
	existing.SampleValues = col.SampleValues
	existing.DistinctValues = col.DistinctValues
	existing.Format = col.Format
	existing.IsUnique = col.IsUnique
	existing.DistinctRatio = col.DistinctRatio
	if !existing.PIICertified && !col.PIICertified {
		existing.PIIType = col.PIIType
		existing.PIIPolicy = col.PIIPolicy
	}
	existing.UpdatedAt = col.UpdatedAt
	return nil
}

func (e *memOntologyEnv) DeleteColumnsNotIn(_ context.Context, tenantID uint64, tableID string, keepIDs []string) error {
	keep := stringSet(keepIDs)
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, col := range e.columns {
		if col.TenantID == tenantID && col.TableID == tableID {
			if _, ok := keep[id]; !ok {
				delete(e.columns, id)
			}
		}
	}
	return nil
}

func (e *memOntologyEnv) GetColumnByID(_ context.Context, tenantID uint64, databaseID, columnID string) (*types.OntologyColumn, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	col, ok := e.columns[columnID]
	if !ok || col.TenantID != tenantID || col.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *col
	return &cp, nil
}

func (e *memOntologyEnv) UpdateColumnGovernance(
	_ context.Context,
	tenantID uint64,
	databaseID, columnID string,
	patch *interfaces.OntologyColumnGovernancePatch,
) (*types.OntologyColumn, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	col, ok := e.columns[columnID]
	if !ok || col.TenantID != tenantID || col.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if patch != nil {
		if patch.Description != nil {
			col.Description = *patch.Description
		}
		if patch.DescriptionCertified != nil {
			col.DescriptionCertified = *patch.DescriptionCertified
		}
		if patch.IsNotUseful != nil {
			col.IsNotUseful = *patch.IsNotUseful
		}
		if patch.PIIType != nil {
			col.PIIType = *patch.PIIType
		}
		if patch.PIIPolicy != nil {
			col.PIIPolicy = *patch.PIIPolicy
		}
		if patch.PIICertified != nil {
			col.PIICertified = *patch.PIICertified
		}
		if patch.UpdateSampleValues {
			if len(patch.SampleValues) > 0 {
				col.SampleValues = patch.SampleValues
			} else {
				col.SampleValues = nil
			}
		}
		if patch.ClearDistinctValues {
			col.DistinctValues = nil
		}
	}
	cp := *col
	return &cp, nil
}

func (e *memOntologyEnv) ListForeignKeys(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyForeignKey, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []*types.OntologyForeignKey
	for _, fk := range e.foreignKeys {
		if fk.TenantID == tenantID && fk.DatabaseID == databaseID {
			cp := *fk
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (e *memOntologyEnv) UpsertForeignKey(_ context.Context, fk *types.OntologyForeignKey) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	cp := *fk
	e.foreignKeys[fk.SourceColumnID+"\x00"+fk.TargetColumnID] = &cp
	return nil
}

func (e *memOntologyEnv) DeleteStaleForeignKeys(_ context.Context, tenantID uint64, databaseID string, keepBefore time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for key, fk := range e.foreignKeys {
		if fk.TenantID == tenantID && fk.DatabaseID == databaseID && fk.LastSeen.Before(keepBefore) {
			delete(e.foreignKeys, key)
		}
	}
	return nil
}

func (e *memOntologyEnv) TryStartCompilationRun(_ context.Context, run *types.OntologyCompilationRun) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	cp := *run
	e.runs[run.ID] = &cp
	return nil
}

func (e *memOntologyEnv) CreateCompilationRun(ctx context.Context, run *types.OntologyCompilationRun) error {
	return e.TryStartCompilationRun(ctx, run)
}

func (e *memOntologyEnv) GetCompilationRunByID(_ context.Context, tenantID uint64, runID string) (*types.OntologyCompilationRun, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	r := e.runs[runID]
	if r == nil || r.TenantID != tenantID {
		return nil, nil
	}
	cp := *r
	return &cp, nil
}

func (e *memOntologyEnv) GetActiveCompilationRun(context.Context, uint64, string) (*types.OntologyCompilationRun, error) {
	return nil, nil
}

func (e *memOntologyEnv) UpdateCompilationRun(_ context.Context, run *types.OntologyCompilationRun) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	cp := *run
	e.runs[run.ID] = &cp
	return nil
}

func (e *memOntologyEnv) GetLatestCompilationRun(context.Context, uint64, string) (*types.OntologyCompilationRun, error) {
	return nil, nil
}

func (e *memOntologyEnv) ListCompilationRuns(context.Context, uint64, string, int) ([]*types.OntologyCompilationRun, error) {
	return nil, nil
}

// --- OntologySemanticRepository ---

func (e *memOntologyEnv) HasNonFallbackTermForTable(_ context.Context, tenantID uint64, tableID string) (bool, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, tt := range e.tableTerms {
		if tt.TenantID == tenantID && tt.TableID == tableID {
			if term, ok := e.terms[tt.TermID]; ok && term.GenerationStatus != types.OntologyTermStatusFallback {
				return true, nil
			}
		}
	}
	return false, nil
}

func (e *memOntologyEnv) ResetTableUncertifiedSemantics(_ context.Context, tenantID uint64, databaseID, tableID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	protectedTerms := make(map[string]struct{})
	for _, sa := range e.sqlAttrs {
		if sa.TenantID == tenantID && sa.DatabaseID == databaseID && sa.TermID != "" {
			protectedTerms[sa.TermID] = struct{}{}
		}
	}
	for _, attr := range e.colAttrs {
		if attr.TenantID == tenantID && attr.DatabaseID == databaseID && attr.Certified && attr.TermID != "" {
			protectedTerms[attr.TermID] = struct{}{}
		}
	}
	for k, tt := range e.tableTerms {
		if tt.TenantID != tenantID || tt.TableID != tableID {
			continue
		}
		if _, protected := protectedTerms[tt.TermID]; protected {
			continue
		}
		if term, ok := e.terms[tt.TermID]; ok && term.DatabaseID == databaseID && !term.Certified {
			delete(e.tableTerms, k)
			delete(e.terms, tt.TermID)
		}
	}
	for id, attr := range e.colAttrs {
		if attr.TenantID == tenantID && attr.DatabaseID == databaseID && !attr.Certified {
			if col, ok := e.columns[attr.ColumnID]; ok && col.TableID == tableID {
				delete(e.colAttrs, id)
			}
		}
	}
	return nil
}

func (e *memOntologyEnv) SetTableJunctionFlag(_ context.Context, tenantID uint64, tableID string, isJunction bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	tbl, ok := e.tables[tableID]
	if !ok || tbl.TenantID != tenantID {
		return errors.New("table not found")
	}
	if !tbl.DescriptionCertified {
		tbl.IsJunctionTable = isJunction
	}
	return nil
}

func (e *memOntologyEnv) UpdateColumnSemantics(_ context.Context, tenantID uint64, columnID, description string, isNotUseful bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	col, ok := e.columns[columnID]
	if !ok || col.TenantID != tenantID {
		return errors.New("column not found")
	}
	if !col.DescriptionCertified {
		col.Description = description
		col.IsNotUseful = isNotUseful
	}
	return nil
}

func (e *memOntologyEnv) UpsertTableTerm(_ context.Context, tableID string, term *types.OntologyTerm) (*types.OntologyTerm, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	cp := *term
	cp.Synonyms = append(types.OntologyStringList{}, term.Synonyms...)
	e.terms[cp.ID] = &cp
	e.tableTerms[tableID+"\x00"+cp.ID] = types.OntologyTableTerm{
		TenantID: cp.TenantID,
		TableID:  tableID,
		TermID:   cp.ID,
	}
	out := cp
	return &out, nil
}

func (e *memOntologyEnv) UpsertColumnAttribute(_ context.Context, attr *types.OntologyColumnAttribute) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	cp := *attr
	e.colAttrs[cp.ID] = &cp
	return nil
}

func (e *memOntologyEnv) ListTerms(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTerm, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []*types.OntologyTerm
	for _, tm := range e.terms {
		if tm.TenantID == tenantID && tm.DatabaseID == databaseID {
			cp := *tm
			cp.Synonyms = append(types.OntologyStringList{}, tm.Synonyms...)
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (e *memOntologyEnv) ListTableTerms(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTableTerm, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []*types.OntologyTableTerm
	for _, tt := range e.tableTerms {
		if tt.TenantID != tenantID {
			continue
		}
		if tbl := e.tables[tt.TableID]; tbl != nil && tbl.DatabaseID == databaseID {
			cp := tt
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (e *memOntologyEnv) ListColumnAttributes(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumnAttribute, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []*types.OntologyColumnAttribute
	for _, attr := range e.colAttrs {
		if attr.TenantID == tenantID && attr.DatabaseID == databaseID {
			cp := *attr
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (e *memOntologyEnv) UpdateColumnAttributeDescription(_ context.Context, tenantID uint64, attrID, description string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	attr, ok := e.colAttrs[attrID]
	if !ok || attr.TenantID != tenantID {
		return errors.New("column attribute not found")
	}
	if !attr.Certified {
		attr.Description = description
	}
	return nil
}

func (e *memOntologyEnv) ListTermFamilies(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTermFamily, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []*types.OntologyTermFamily
	for _, fam := range e.termFamilies {
		if fam.TenantID == tenantID && fam.DatabaseID == databaseID {
			cp := *fam
			cp.TermIDs = append(types.OntologyStringList{}, fam.TermIDs...)
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (e *memOntologyEnv) ReplaceTermFamilies(_ context.Context, tenantID uint64, databaseID string, families []*types.OntologyTermFamily) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	certNames := make(map[string]struct{})
	for id, fam := range e.termFamilies {
		if fam.TenantID == tenantID && fam.DatabaseID == databaseID {
			if fam.Certified {
				certNames[fam.Name] = struct{}{}
				continue
			}
			delete(e.termFamilies, id)
		}
	}
	for _, fam := range families {
		if fam == nil || fam.Certified {
			continue
		}
		if _, ok := certNames[fam.Name]; ok {
			continue
		}
		cp := *fam
		cp.TermIDs = append(types.OntologyStringList{}, fam.TermIDs...)
		e.termFamilies[cp.ID] = &cp
	}
	return nil
}

func (e *memOntologyEnv) ListSemanticFKs(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologySemanticFK, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []*types.OntologySemanticFK
	for _, fk := range e.semanticFKs {
		if fk.TenantID == tenantID && fk.DatabaseID == databaseID {
			cp := *fk
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (e *memOntologyEnv) ReplaceSemanticFKs(_ context.Context, tenantID uint64, databaseID string, fks []*types.OntologySemanticFK) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	protected := make(map[string]*types.OntologySemanticFK)
	for id, fk := range e.semanticFKs {
		if fk.TenantID == tenantID && fk.DatabaseID == databaseID {
			if fk.SourceType == types.OntologyFKSourceManual || fk.Certified || fk.IsRejected {
				protected[fk.SourceColumnID+"\x00"+fk.TargetColumnID] = fk
				continue
			}
			delete(e.semanticFKs, id)
		}
	}
	for _, fk := range fks {
		if fk == nil {
			continue
		}
		dirKey := fk.SourceColumnID + "\x00" + fk.TargetColumnID
		if pf, ok := protected[dirKey]; ok {
			if !pf.IsRejected && !fk.IsRejected && pf.ID != "" && fk.ID == pf.ID {
				pf.IsDefaultJoin = fk.IsDefaultJoin
			}
			continue
		}
		if fk.SourceType == types.OntologyFKSourceManual || fk.Certified || fk.IsRejected {
			continue
		}
		cp := *fk
		e.semanticFKs[cp.ID] = &cp
	}
	return nil
}

func (e *memOntologyEnv) ListSQLAttributes(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologySQLAttribute, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []*types.OntologySQLAttribute
	for _, sa := range e.sqlAttrs {
		if sa.TenantID == tenantID && sa.DatabaseID == databaseID {
			cp := *sa
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (e *memOntologyEnv) GetSQLAttributeByID(_ context.Context, tenantID uint64, databaseID, attrID string) (*types.OntologySQLAttribute, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, sa := range e.sqlAttrs {
		if sa.ID == attrID && sa.TenantID == tenantID && sa.DatabaseID == databaseID {
			cp := *sa
			return &cp, nil
		}
	}
	return nil, types.ErrOntologyObjectNotFound
}

func (e *memOntologyEnv) ListSQLAttributesFiltered(_ context.Context, tenantID uint64, databaseID, termID, certifiedFilter, search string, page, pageSize int) ([]*types.OntologySQLAttribute, int, error) {
	all, err := e.ListSQLAttributes(context.Background(), tenantID, databaseID)
	if err != nil {
		return nil, 0, err
	}
	var filtered []*types.OntologySQLAttribute
	for _, sa := range all {
		if termID != "" && sa.TermID != termID {
			continue
		}
		if certifiedFilter == "certified" && !sa.Certified {
			continue
		}
		if certifiedFilter == "draft" && sa.Certified {
			continue
		}
		if search != "" {
			q := strings.ToLower(strings.TrimSpace(search))
			if !strings.Contains(strings.ToLower(sa.Name), q) &&
				!strings.Contains(strings.ToLower(sa.Description), q) &&
				!strings.Contains(strings.ToLower(sa.SQLExpression), q) {
				continue
			}
		}
		filtered = append(filtered, sa)
	}
	return filtered, len(filtered), nil
}

func (e *memOntologyEnv) CreateSQLAttribute(_ context.Context, attr *types.OntologySQLAttribute) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, sa := range e.sqlAttrs {
		if sa.TermID == attr.TermID && sa.Name == attr.Name {
			return types.ErrOntologySQLAttributeConflict
		}
	}
	cp := *attr
	e.sqlAttrs[cp.ID] = &cp
	return nil
}

func (e *memOntologyEnv) UpdateSQLAttribute(_ context.Context, tenantID uint64, databaseID, attrID string, termID, name, description, sqlExpression *string, certified *bool) (*types.OntologySQLAttribute, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	sa, ok := e.sqlAttrs[attrID]
	if !ok || sa.TenantID != tenantID || sa.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if termID != nil {
		sa.TermID = *termID
	}
	if name != nil {
		sa.Name = *name
	}
	if description != nil {
		sa.Description = *description
	}
	if sqlExpression != nil {
		sa.SQLExpression = *sqlExpression
	}
	if certified != nil {
		sa.Certified = *certified
	}
	cp := *sa
	return &cp, nil
}

func (e *memOntologyEnv) DeleteSQLAttribute(_ context.Context, tenantID uint64, databaseID, attrID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	sa, ok := e.sqlAttrs[attrID]
	if !ok || sa.TenantID != tenantID || sa.DatabaseID != databaseID {
		return types.ErrOntologyObjectNotFound
	}
	delete(e.sqlAttrs, attrID)
	return nil
}

func (e *memOntologyEnv) GetTermByID(_ context.Context, tenantID uint64, databaseID, termID string) (*types.OntologyTerm, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	t, ok := e.terms[termID]
	if !ok || t.TenantID != tenantID || t.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *t
	cp.Synonyms = append(types.OntologyStringList{}, t.Synonyms...)
	return &cp, nil
}

func (e *memOntologyEnv) UpdateTermGovernance(
	_ context.Context,
	tenantID uint64,
	databaseID, termID string,
	displayName *string,
	description *string,
	synonyms *[]string,
	certified *bool,
) (*types.OntologyTerm, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, ok := e.terms[termID]
	if !ok || t.TenantID != tenantID || t.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if displayName != nil {
		t.DisplayName = *displayName
	}
	if description != nil {
		t.Description = *description
	}
	if synonyms != nil {
		t.Synonyms = append(types.OntologyStringList{}, (*synonyms)...)
	}
	if certified != nil {
		t.Certified = *certified
	}
	cp := *t
	cp.Synonyms = append(types.OntologyStringList{}, t.Synonyms...)
	return &cp, nil
}

func (e *memOntologyEnv) GetColumnAttributeByID(_ context.Context, tenantID uint64, databaseID, attrID string) (*types.OntologyColumnAttribute, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	a, ok := e.colAttrs[attrID]
	if !ok || a.TenantID != tenantID || a.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *a
	return &cp, nil
}

func (e *memOntologyEnv) UpdateColumnAttributeGovernance(
	_ context.Context,
	tenantID uint64,
	databaseID, attrID string,
	name *string,
	description *string,
	certified *bool,
) (*types.OntologyColumnAttribute, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, ok := e.colAttrs[attrID]
	if !ok || a.TenantID != tenantID || a.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if name != nil {
		a.Name = *name
	}
	if description != nil {
		a.Description = *description
	}
	if certified != nil {
		a.Certified = *certified
	}
	cp := *a
	return &cp, nil
}

func (e *memOntologyEnv) GetTermFamilyByID(_ context.Context, tenantID uint64, databaseID, familyID string) (*types.OntologyTermFamily, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	f, ok := e.termFamilies[familyID]
	if !ok || f.TenantID != tenantID || f.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *f
	cp.TermIDs = append(types.OntologyStringList{}, f.TermIDs...)
	return &cp, nil
}

func (e *memOntologyEnv) CreateTermFamily(_ context.Context, family *types.OntologyTermFamily) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, f := range e.termFamilies {
		if f.DatabaseID == family.DatabaseID && f.Name == family.Name {
			return types.ErrOntologyTermFamilyConflict
		}
	}
	cp := *family
	cp.TermIDs = append(types.OntologyStringList{}, family.TermIDs...)
	e.termFamilies[cp.ID] = &cp
	return nil
}

func (e *memOntologyEnv) UpdateTermFamily(
	_ context.Context,
	tenantID uint64,
	databaseID, familyID string,
	name *string,
	pattern *string,
	termIDs *[]string,
	certified *bool,
) (*types.OntologyTermFamily, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	f, ok := e.termFamilies[familyID]
	if !ok || f.TenantID != tenantID || f.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if name != nil {
		for id, other := range e.termFamilies {
			if id != familyID && other.DatabaseID == databaseID && other.Name == *name {
				return nil, types.ErrOntologyTermFamilyConflict
			}
		}
		f.Name = *name
	}
	if pattern != nil {
		f.Pattern = *pattern
	}
	if termIDs != nil {
		f.TermIDs = append(types.OntologyStringList{}, (*termIDs)...)
	}
	if certified != nil {
		f.Certified = *certified
	}
	cp := *f
	cp.TermIDs = append(types.OntologyStringList{}, f.TermIDs...)
	return &cp, nil
}

func (e *memOntologyEnv) DeleteTermFamily(_ context.Context, tenantID uint64, databaseID, familyID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	f, ok := e.termFamilies[familyID]
	if !ok || f.TenantID != tenantID || f.DatabaseID != databaseID {
		return types.ErrOntologyObjectNotFound
	}
	delete(e.termFamilies, familyID)
	return nil
}

func (e *memOntologyEnv) GetSemanticFKByID(_ context.Context, tenantID uint64, databaseID, fkID string) (*types.OntologySemanticFK, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	fk, ok := e.semanticFKs[fkID]
	if !ok || fk.TenantID != tenantID || fk.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *fk
	return &cp, nil
}

func (e *memOntologyEnv) CreateSemanticFK(_ context.Context, fk *types.OntologySemanticFK) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, existing := range e.semanticFKs {
		if existing.SourceColumnID == fk.SourceColumnID && existing.TargetColumnID == fk.TargetColumnID {
			return types.ErrOntologySemanticFKConflict
		}
	}
	cp := *fk
	e.semanticFKs[cp.ID] = &cp
	return nil
}

func (e *memOntologyEnv) UpdateSemanticFK(
	_ context.Context,
	tenantID uint64,
	databaseID, fkID string,
	isDefaultJoin *bool,
	certified *bool,
	isRejected *bool,
) (*types.OntologySemanticFK, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	fk, ok := e.semanticFKs[fkID]
	if !ok || fk.TenantID != tenantID || fk.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if isDefaultJoin != nil {
		fk.IsDefaultJoin = *isDefaultJoin
	}
	if certified != nil {
		fk.Certified = *certified
	}
	if isRejected != nil {
		fk.IsRejected = *isRejected
		if *isRejected {
			fk.IsDefaultJoin = false
		}
	}
	cp := *fk
	return &cp, nil
}

func (e *memOntologyEnv) DeleteSemanticFK(_ context.Context, tenantID uint64, databaseID, fkID string) (bool, *types.OntologySemanticFK, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	fk, ok := e.semanticFKs[fkID]
	if !ok || fk.TenantID != tenantID || fk.DatabaseID != databaseID {
		return false, nil, types.ErrOntologyObjectNotFound
	}
	if fk.SourceType == types.OntologyFKSourceManual {
		delete(e.semanticFKs, fkID)
		return true, nil, nil
	}
	fk.IsRejected = true
	fk.IsDefaultJoin = false
	cp := *fk
	return false, &cp, nil
}

// --- vector.Store ---

func (e *memOntologyEnv) UpsertBatch(_ context.Context, records []vector.Record) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, rec := range records {
		key := rec.DatabaseID + "\x00" + rec.ObjectType + "\x00" + rec.ObjectID
		cp := rec
		cp.Embedding = append([]float32(nil), rec.Embedding...)
		e.embeddings[key] = cp
	}
	return nil
}

func (e *memOntologyEnv) DeleteByDatabase(_ context.Context, tenantID uint64, databaseID string, objectTypes ...string) error {
	typeFilter := stringSet(objectTypes)
	e.mu.Lock()
	defer e.mu.Unlock()
	for key, rec := range e.embeddings {
		if rec.TenantID == tenantID && rec.DatabaseID == databaseID {
			if len(typeFilter) == 0 {
				delete(e.embeddings, key)
			} else if _, ok := typeFilter[rec.ObjectType]; ok {
				delete(e.embeddings, key)
			}
		}
	}
	return nil
}

func (e *memOntologyEnv) DeleteByObjectTypeNotIn(_ context.Context, tenantID uint64, databaseID, objectType string, keepObjectIDs []string) error {
	keep := stringSet(keepObjectIDs)
	e.mu.Lock()
	defer e.mu.Unlock()
	for key, rec := range e.embeddings {
		if rec.TenantID == tenantID && rec.DatabaseID == databaseID && rec.ObjectType == objectType {
			if _, ok := keep[rec.ObjectID]; !ok {
				delete(e.embeddings, key)
			}
		}
	}
	return nil
}

func (e *memOntologyEnv) DeleteByObjectIDs(_ context.Context, tenantID uint64, databaseID, objectType string, objectIDs []string) error {
	if len(objectIDs) == 0 {
		return nil
	}
	del := stringSet(objectIDs)
	e.mu.Lock()
	defer e.mu.Unlock()
	for key, rec := range e.embeddings {
		if rec.TenantID == tenantID && rec.DatabaseID == databaseID && rec.ObjectType == objectType {
			if _, ok := del[rec.ObjectID]; ok {
				delete(e.embeddings, key)
			}
		}
	}
	return nil
}

func (e *memOntologyEnv) Search(_ context.Context, queryVector []float32, filter vector.SearchFilter, topK int) ([]vector.SearchHit, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()

	dbSet := stringSet(filter.DatabaseIDs)
	if filter.DatabaseID != "" {
		if dbSet == nil {
			dbSet = map[string]struct{}{}
		}
		dbSet[filter.DatabaseID] = struct{}{}
	}
	typeSet := stringSet(filter.ObjectTypes)
	if filter.ObjectType != "" {
		if typeSet == nil {
			typeSet = map[string]struct{}{}
		}
		typeSet[filter.ObjectType] = struct{}{}
	}
	excl := stringSet(filter.ExcludeObjectIDs)

	var hits []vector.SearchHit
	for _, rec := range e.embeddings {
		if filter.TenantID != 0 && rec.TenantID != filter.TenantID {
			continue
		}
		if len(dbSet) > 0 {
			if _, ok := dbSet[rec.DatabaseID]; !ok {
				continue
			}
		}
		if len(typeSet) > 0 {
			if _, ok := typeSet[rec.ObjectType]; !ok {
				continue
			}
		}
		if _, skip := excl[rec.ObjectID]; skip {
			continue
		}
		score := cosineSim(queryVector, rec.Embedding)
		if filter.MinScore > 0 && score < filter.MinScore {
			continue
		}
		hits = append(hits, vector.SearchHit{
			ID:         rec.ID,
			TenantID:   rec.TenantID,
			DatabaseID: rec.DatabaseID,
			ObjectType: rec.ObjectType,
			ObjectID:   rec.ObjectID,
			Content:    rec.Content,
			Dimension:  len(rec.Embedding),
			Score:      score,
		})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].ObjectID < hits[j].ObjectID
	})
	if topK > 0 && len(hits) > topK {
		hits = hits[:topK]
	}
	return hits, nil
}

// --- retrieval.SearchStore ---

func (e *memOntologyEnv) ListDatabaseEmbeddingModels(_ context.Context, tenantID uint64, databaseIDs []string) (map[string]string, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]string, len(databaseIDs))
	for _, id := range databaseIDs {
		if db, ok := e.databases[id]; ok && db.TenantID == tenantID {
			out[id] = db.EmbeddingModelID
		}
	}
	return out, nil
}

func (e *memOntologyEnv) ListDatabaseRerankModels(_ context.Context, tenantID uint64, databaseIDs []string) (map[string]string, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]string, len(databaseIDs))
	for _, id := range databaseIDs {
		if db, ok := e.databases[id]; ok && db.TenantID == tenantID {
			out[id] = db.RerankModelID
		}
	}
	return out, nil
}

func (e *memOntologyEnv) FetchSemanticCoverage(_ context.Context, tenantID uint64, databaseIDs []string, tableIDs, columnIDs []string) (map[string]struct{}, map[string]struct{}, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	dbSet := stringSet(databaseIDs)
	tblWant := stringSet(tableIDs)
	colWant := stringSet(columnIDs)

	coveredTables := make(map[string]struct{})
	for _, tt := range e.tableTerms {
		if tt.TenantID != tenantID {
			continue
		}
		if _, want := tblWant[tt.TableID]; !want {
			continue
		}
		if tbl := e.tables[tt.TableID]; tbl != nil {
			if _, ok := dbSet[tbl.DatabaseID]; ok {
				coveredTables[tt.TableID] = struct{}{}
			}
		}
	}
	coveredColumns := make(map[string]struct{})
	for _, attr := range e.colAttrs {
		if attr.TenantID != tenantID {
			continue
		}
		if _, ok := dbSet[attr.DatabaseID]; !ok {
			continue
		}
		if _, want := colWant[attr.ColumnID]; want {
			coveredColumns[attr.ColumnID] = struct{}{}
		}
	}
	return coveredTables, coveredColumns, nil
}

func (e *memOntologyEnv) SearchByName(_ context.Context, req retrieval.NameSearchQuery) ([]retrieval.NameHit, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	dbSet := stringSet(req.DatabaseIDs)
	typeSet := stringSet(req.ObjectTypes)

	matchTokens := func(candidates ...string) (matched bool, exact bool) {
		for _, tok := range req.Tokens {
			lt := strings.ToLower(strings.TrimSpace(tok))
			if lt == "" {
				continue
			}
			for _, c := range candidates {
				lc := strings.ToLower(strings.TrimSpace(c))
				if lc == "" {
					continue
				}
				if lc == lt {
					return true, true
				}
				if strings.Contains(lc, lt) {
					matched = true
				}
			}
		}
		return matched, false
	}

	var hits []retrieval.NameHit
	appendHit := func(h retrieval.NameHit) {
		if req.Limit > 0 && len(hits) >= req.Limit {
			return
		}
		hits = append(hits, h)
	}

	allowType := func(t string) bool {
		if len(typeSet) == 0 {
			return true
		}
		_, ok := typeSet[t]
		return ok
	}

	if allowType(types.OntologyObjectTypeTable) {
		for _, tbl := range e.tables {
			if tbl.TenantID != req.TenantID {
				continue
			}
			if _, ok := dbSet[tbl.DatabaseID]; !ok {
				continue
			}
			cands := []string{tbl.Name}
			if req.IncludeDescription {
				cands = append(cands, tbl.Description)
			}
			if ok, exact := matchTokens(cands...); ok {
				appendHit(retrieval.NameHit{
					DatabaseID: tbl.DatabaseID, ObjectType: types.OntologyObjectTypeTable, ObjectID: tbl.ID,
					Name: tbl.Name, Description: tbl.Description, Exact: exact,
				})
			}
		}
	}
	if allowType(types.OntologyObjectTypeColumn) {
		for _, col := range e.columns {
			if col.TenantID != req.TenantID {
				continue
			}
			if _, ok := dbSet[col.DatabaseID]; !ok {
				continue
			}
			cands := []string{col.Name}
			if req.IncludeDescription {
				cands = append(cands, col.Description)
			}
			if ok, exact := matchTokens(cands...); ok {
				appendHit(retrieval.NameHit{
					DatabaseID: col.DatabaseID, ObjectType: types.OntologyObjectTypeColumn, ObjectID: col.ID,
					Name: col.Name, Description: col.Description, Exact: exact,
				})
			}
		}
	}
	if allowType(types.OntologyObjectTypeTerm) {
		for _, tm := range e.terms {
			if tm.TenantID != req.TenantID {
				continue
			}
			if _, ok := dbSet[tm.DatabaseID]; !ok {
				continue
			}
			cands := append([]string{tm.Name, tm.DisplayName}, tm.Synonyms...)
			if req.IncludeDescription {
				cands = append(cands, tm.Description)
			}
			if ok, exact := matchTokens(cands...); ok {
				appendHit(retrieval.NameHit{
					DatabaseID: tm.DatabaseID, ObjectType: types.OntologyObjectTypeTerm, ObjectID: tm.ID,
					Name: tm.Name, DisplayName: tm.DisplayName, Description: tm.Description, Exact: exact,
				})
			}
		}
	}
	if allowType(types.OntologyObjectTypeColumnAttribute) {
		for _, attr := range e.colAttrs {
			if attr.TenantID != req.TenantID {
				continue
			}
			if _, ok := dbSet[attr.DatabaseID]; !ok {
				continue
			}
			cands := []string{attr.Name}
			if req.IncludeDescription {
				cands = append(cands, attr.Description)
			}
			if ok, exact := matchTokens(cands...); ok {
				appendHit(retrieval.NameHit{
					DatabaseID: attr.DatabaseID, ObjectType: types.OntologyObjectTypeColumnAttribute, ObjectID: attr.ID,
					Name: attr.Name, Description: attr.Description, Exact: exact,
				})
			}
		}
	}
	if allowType(types.OntologyObjectTypeSQLAttribute) {
		for _, sa := range e.sqlAttrs {
			if sa.TenantID != req.TenantID {
				continue
			}
			if _, ok := dbSet[sa.DatabaseID]; !ok {
				continue
			}
			cands := []string{sa.Name, sa.SQLExpression}
			if req.IncludeDescription {
				cands = append(cands, sa.Description)
			}
			if ok, exact := matchTokens(cands...); ok {
				appendHit(retrieval.NameHit{
					DatabaseID: sa.DatabaseID, ObjectType: types.OntologyObjectTypeSQLAttribute, ObjectID: sa.ID,
					Name: sa.Name, Description: sa.Description, Exact: exact,
				})
			}
		}
	}
	return hits, nil
}

func (e *memOntologyEnv) ResolveHitContexts(_ context.Context, tenantID uint64, databaseIDs []string, req retrieval.ContextResolveRequest) (*retrieval.ResolvedContexts, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	dbSet := stringSet(databaseIDs)

	out := &retrieval.ResolvedContexts{
		Tables:           make(map[string]retrieval.ResolvedTable),
		Columns:          make(map[string]retrieval.ResolvedColumn),
		Terms:            make(map[string]retrieval.ResolvedTerm),
		ColumnAttributes: make(map[string]retrieval.ResolvedColumnAttribute),
		SQLAttributes:    make(map[string]retrieval.ResolvedSQLAttribute),
	}

	addTable := func(tid string) {
		if _, exists := out.Tables[tid]; exists {
			return
		}
		tbl := e.tables[tid]
		if tbl == nil || tbl.TenantID != tenantID {
			return
		}
		if _, ok := dbSet[tbl.DatabaseID]; !ok {
			return
		}
		schemaName := ""
		if sc := e.schemas[tbl.SchemaID]; sc != nil {
			schemaName = sc.Name
		}
		out.Tables[tid] = retrieval.ResolvedTable{
			DatabaseID: tbl.DatabaseID, SchemaID: tbl.SchemaID, SchemaName: schemaName,
			TableID: tbl.ID, TableName: tbl.Name, TableType: tbl.TableType,
			PK: append([]string{}, tbl.PK...), IsJunctionTable: tbl.IsJunctionTable,
			RowCountEst: tbl.RowCountEst, Description: tbl.Description, DescriptionCertified: tbl.DescriptionCertified,
		}
	}

	addColumn := func(cid string) {
		if _, exists := out.Columns[cid]; exists {
			return
		}
		col := e.columns[cid]
		if col == nil || col.TenantID != tenantID {
			return
		}
		if _, ok := dbSet[col.DatabaseID]; !ok {
			return
		}
		addTable(col.TableID)
		rt := out.Tables[col.TableID]
		out.Columns[cid] = retrieval.ResolvedColumn{
			DatabaseID: col.DatabaseID, SchemaName: rt.SchemaName,
			TableID: col.TableID, TableName: rt.TableName,
			ColumnID: col.ID, ColumnName: col.Name, DataType: col.DataType,
			Description: col.Description, DescriptionCertified: col.DescriptionCertified,
			IsNotUseful: col.IsNotUseful, Format: col.Format,
		}
	}

	for _, tid := range req.TableIDs {
		addTable(tid)
	}
	for _, cid := range req.ColumnIDs {
		addColumn(cid)
	}
	for _, termID := range req.TermIDs {
		tm := e.terms[termID]
		if tm == nil || tm.TenantID != tenantID {
			continue
		}
		if _, ok := dbSet[tm.DatabaseID]; !ok {
			continue
		}
		var tids []string
		for _, tt := range e.tableTerms {
			if tt.TermID == termID && tt.TenantID == tenantID {
				tids = append(tids, tt.TableID)
				addTable(tt.TableID)
			}
		}
		out.Terms[termID] = retrieval.ResolvedTerm{
			DatabaseID: tm.DatabaseID, TermID: tm.ID, Name: tm.Name, DisplayName: tm.DisplayName,
			Description: tm.Description, Synonyms: append([]string{}, tm.Synonyms...),
			GenerationStatus: tm.GenerationStatus, Certified: tm.Certified, TableIDs: tids,
		}
	}
	for _, attrID := range req.ColumnAttributeIDs {
		attr := e.colAttrs[attrID]
		if attr == nil || attr.TenantID != tenantID {
			continue
		}
		if _, ok := dbSet[attr.DatabaseID]; !ok {
			continue
		}
		addColumn(attr.ColumnID)
		rc := out.Columns[attr.ColumnID]
		termName := ""
		if tm := e.terms[attr.TermID]; tm != nil {
			termName = tm.Name
		}
		out.ColumnAttributes[attrID] = retrieval.ResolvedColumnAttribute{
			DatabaseID: attr.DatabaseID, AttributeID: attr.ID, TermID: attr.TermID, TermName: termName,
			ColumnID: attr.ColumnID, TableID: rc.TableID, SchemaName: rc.SchemaName,
			TableName: rc.TableName, ColumnName: rc.ColumnName,
			Name: attr.Name, Description: attr.Description, Certified: attr.Certified,
		}
	}
	for _, saID := range req.SQLAttributeIDs {
		sa := e.sqlAttrs[saID]
		if sa == nil || sa.TenantID != tenantID {
			continue
		}
		if _, ok := dbSet[sa.DatabaseID]; !ok {
			continue
		}
		termName := ""
		if tm := e.terms[sa.TermID]; tm != nil {
			termName = tm.Name
		}
		out.SQLAttributes[saID] = retrieval.ResolvedSQLAttribute{
			DatabaseID: sa.DatabaseID, AttributeID: sa.ID, TermID: sa.TermID, TermName: termName,
			Name: sa.Name, Description: sa.Description, SQLExpression: sa.SQLExpression, Certified: sa.Certified,
		}
	}
	return out, nil
}

// --- retrieval.ExpansionStore ---

func (e *memOntologyEnv) LoadTableDetails(_ context.Context, tenantID uint64, databaseIDs []string, tableIDs []string) (map[string]retrieval.TableDetail, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	dbSet := stringSet(databaseIDs)
	wantSet := stringSet(tableIDs)
	out := make(map[string]retrieval.TableDetail, len(tableIDs))

	// 构建外键引用说明，便于模型一眼识别关联列。
	refsByColID := make(map[string][]string)
	addRef := func(srcID, tgtID string) {
		tgtCol := e.columns[tgtID]
		if tgtCol == nil {
			return
		}
		tgtTbl := e.tables[tgtCol.TableID]
		if tgtTbl == nil {
			return
		}
		tgtSchema := ""
		if sc := e.schemas[tgtTbl.SchemaID]; sc != nil {
			tgtSchema = sc.Name
		}
		ref := tgtTbl.Name + "." + tgtCol.Name
		if tgtSchema != "" {
			ref = tgtSchema + "." + ref
		}
		refsByColID[srcID] = append(refsByColID[srcID], ref)
	}
	for _, fk := range e.foreignKeys {
		if fk.TenantID == tenantID {
			addRef(fk.SourceColumnID, fk.TargetColumnID)
		}
	}
	for _, fk := range e.semanticFKs {
		if fk.TenantID == tenantID && fk.IsDataBacked {
			addRef(fk.SourceColumnID, fk.TargetColumnID)
		}
	}

	for _, tid := range tableIDs {
		if len(wantSet) > 0 {
			if _, ok := wantSet[tid]; !ok {
				continue
			}
		}
		tbl := e.tables[tid]
		if tbl == nil || tbl.TenantID != tenantID {
			continue
		}
		if _, ok := dbSet[tbl.DatabaseID]; !ok {
			continue
		}
		db := e.databases[tbl.DatabaseID]
		sc := e.schemas[tbl.SchemaID]
		var colList []*types.OntologyColumn
		for _, c := range e.columns {
			if c.TableID == tid && c.TenantID == tenantID {
				colList = append(colList, c)
			}
		}
		sort.Slice(colList, func(i, j int) bool { return colList[i].OrdinalPosition < colList[j].OrdinalPosition })
		colDetails := make([]retrieval.ColumnDetail, 0, len(colList))
		for _, c := range colList {
			var samples []string
			_ = json.Unmarshal(c.SampleValues, &samples)
			colDetails = append(colDetails, retrieval.ColumnDetail{
				ColumnID: c.ID, Name: c.Name, DataType: c.DataType, OrdinalPosition: c.OrdinalPosition,
				SampleValues: samples, Format: c.Format, IsUnique: c.IsUnique, DistinctRatio: c.DistinctRatio,
				IsNotUseful: c.IsNotUseful, Description: c.Description, DescriptionCertified: c.DescriptionCertified,
				References: refsByColID[c.ID],
			})
		}
		td := retrieval.TableDetail{
			DatabaseID: tbl.DatabaseID, TableID: tbl.ID, TableName: tbl.Name, TableType: tbl.TableType,
			PK: append([]string{}, tbl.PK...), IsJunctionTable: tbl.IsJunctionTable, RowCountEst: tbl.RowCountEst,
			Description: tbl.Description, DescriptionCertified: tbl.DescriptionCertified, Columns: colDetails,
		}
		if db != nil {
			td.DatabaseName = db.Name
			td.Dialect = db.Dialect
		}
		if sc != nil {
			td.SchemaName = sc.Name
		}
		out[tid] = td
	}
	return out, nil
}

func (e *memOntologyEnv) LoadDatabaseJoinGraphs(_ context.Context, tenantID uint64, databaseIDs []string) (map[string]*retrieval.JoinGraph, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]*retrieval.JoinGraph, len(databaseIDs))
	for _, dbID := range databaseIDs {
		var tables []*types.OntologyTable
		schemas := make(map[string]string)
		var cols []*types.OntologyColumn
		var dfks []*types.OntologyForeignKey
		var sfks []*types.OntologySemanticFK
		for _, sc := range e.schemas {
			if sc.TenantID == tenantID && sc.DatabaseID == dbID {
				schemas[sc.ID] = sc.Name
			}
		}
		for _, tbl := range e.tables {
			if tbl.TenantID == tenantID && tbl.DatabaseID == dbID {
				tables = append(tables, tbl)
			}
		}
		for _, c := range e.columns {
			if c.TenantID == tenantID && c.DatabaseID == dbID {
				cols = append(cols, c)
			}
		}
		for _, fk := range e.foreignKeys {
			if fk.TenantID == tenantID && fk.DatabaseID == dbID {
				dfks = append(dfks, fk)
			}
		}
		for _, fk := range e.semanticFKs {
			if fk.TenantID == tenantID && fk.DatabaseID == dbID {
				sfks = append(sfks, fk)
			}
		}
		out[dbID] = retrieval.BuildJoinGraph(dbID, tables, schemas, cols, dfks, sfks)
	}
	return out, nil
}

func (e *memOntologyEnv) LoadTermDetails(_ context.Context, tenantID uint64, databaseIDs []string, termIDs []string) (map[string]retrieval.TermDetail, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	dbSet := stringSet(databaseIDs)
	out := make(map[string]retrieval.TermDetail, len(termIDs))
	for _, termID := range termIDs {
		tm := e.terms[termID]
		if tm == nil || tm.TenantID != tenantID {
			continue
		}
		if _, ok := dbSet[tm.DatabaseID]; !ok {
			continue
		}
		var tblNames []string
		for _, tt := range e.tableTerms {
			if tt.TermID == termID && tt.TenantID == tenantID {
				if tbl := e.tables[tt.TableID]; tbl != nil {
					tblNames = append(tblNames, tbl.Name)
				}
			}
		}
		var attrs []retrieval.TermAttributeDetail
		for _, attr := range e.colAttrs {
			if attr.TermID == termID && attr.TenantID == tenantID {
				col := e.columns[attr.ColumnID]
				if col == nil {
					continue
				}
				tbl := e.tables[col.TableID]
				if tbl == nil {
					continue
				}
				scName := ""
				if sc := e.schemas[tbl.SchemaID]; sc != nil {
					scName = sc.Name
				}
				attrs = append(attrs, retrieval.TermAttributeDetail{
					Name: attr.Name, Description: attr.Description,
					SchemaName: scName, TableName: tbl.Name, ColumnName: col.Name, Certified: attr.Certified,
				})
			}
		}
		var sqlAttrs []retrieval.SQLAttributeMatch
		for _, sa := range e.sqlAttrs {
			if sa.TermID == termID && sa.TenantID == tenantID {
				sqlAttrs = append(sqlAttrs, retrieval.SQLAttributeMatch{
					DatabaseID:    sa.DatabaseID,
					AttributeID:   sa.ID,
					TermID:        sa.TermID,
					TermName:      tm.Name,
					Name:          sa.Name,
					Description:   sa.Description,
					SQLExpression: sa.SQLExpression,
					Certified:     sa.Certified,
				})
			}
		}
		out[termID] = retrieval.TermDetail{
			DatabaseID: tm.DatabaseID, TermID: tm.ID, Name: tm.Name, DisplayName: tm.DisplayName,
			Description: tm.Description, Synonyms: append([]string{}, tm.Synonyms...),
			Certified: tm.Certified, TableNames: tblNames, Attributes: attrs, SQLAttributes: sqlAttrs,
		}
	}
	return out, nil
}

func (e *memOntologyEnv) LoadCatalogOverview(_ context.Context, tenantID uint64, databaseIDs []string) (*retrieval.CatalogOverview, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	dbSet := stringSet(databaseIDs)
	ov := &retrieval.CatalogOverview{}
	for _, tbl := range e.tables {
		if tbl.TenantID == tenantID {
			if _, ok := dbSet[tbl.DatabaseID]; ok {
				scName := ""
				if sc := e.schemas[tbl.SchemaID]; sc != nil {
					scName = sc.Name
				}
				ov.Tables = append(ov.Tables, retrieval.TableOverview{
					DatabaseID: tbl.DatabaseID, SchemaName: scName, TableID: tbl.ID,
					TableName: tbl.Name, Description: tbl.Description,
				})
			}
		}
	}
	for _, tm := range e.terms {
		if tm.TenantID == tenantID {
			if _, ok := dbSet[tm.DatabaseID]; ok {
				ov.Terms = append(ov.Terms, retrieval.TermOverview{
					DatabaseID: tm.DatabaseID, TermID: tm.ID, Name: tm.Name,
					DisplayName: tm.DisplayName, Description: tm.Description, Synonyms: append([]string{}, tm.Synonyms...),
				})
			}
		}
	}
	return ov, nil
}

// --- tools.OntologySQLExecutor ---

type memSQLExecutor struct {
	env  *memOntologyEnv
	conn e2eTrackedConnector
}

func (x *memSQLExecutor) OpenConnector(context.Context, uint64, string) (connector.Connector, error) {
	return x.conn, nil
}

func (x *memSQLExecutor) LoadCatalogAndProfiles(ctx context.Context, tenantID uint64, databaseID string) (sqlguard.Catalog, sqlguard.KeyProfileLookup, error) {
	cat, prof, _, err := x.LoadCatalogProfilesAndPII(ctx, tenantID, databaseID)
	return cat, prof, err
}

func (x *memSQLExecutor) LoadCatalogProfilesAndPII(ctx context.Context, tenantID uint64, databaseID string) (sqlguard.Catalog, sqlguard.KeyProfileLookup, sqlguard.PIIPolicyLookup, error) {
	schemas, err := x.env.ListSchemas(ctx, tenantID, databaseID)
	if err != nil {
		return nil, nil, nil, err
	}
	tables, err := x.env.ListTables(ctx, tenantID, databaseID)
	if err != nil {
		return nil, nil, nil, err
	}
	columns, err := x.env.ListColumnsByDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, nil, nil, err
	}
	return tools.BuildStaticCatalogAndProfiles(schemas, tables, columns),
		tools.BuildStaticKeyProfiles(schemas, tables, columns).Lookup,
		tools.BuildStaticPIIPolicies(schemas, tables, columns), nil
}

// ============================================================================
// 确定性 Embedder / 编译器 LLM / 图表规划 LLM / ReAct Agent LLM 与混合检索工具桩
// ============================================================================

type hashEmbedder struct {
	modelID string
	dims    int
}

func (e *hashEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	vec := make([]float32, e.dims)
	lower := strings.ToLower(text)
	for _, tok := range strings.FieldsFunc(lower, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r > 127)
	}) {
		if tok == "" {
			continue
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(tok))
		vec[int(h.Sum32())%e.dims] += 2.0
		runes := []rune(tok)
		for i := 0; i+2 < len(runes); i++ {
			h.Reset()
			_, _ = h.Write([]byte(string(runes[i : i+3])))
			vec[int(h.Sum32())%e.dims] += 1.0
		}
	}
	var sum float64
	for _, v := range vec {
		sum += float64(v) * float64(v)
	}
	if sum == 0 {
		vec[0] = 1
		return vec, nil
	}
	norm := float32(math.Sqrt(sum))
	for i := range vec {
		vec[i] /= norm
	}
	return vec, nil
}

func (e *hashEmbedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, txt := range texts {
		v, err := e.Embed(ctx, txt)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func (e *hashEmbedder) GetModelName() string { return e.modelID }
func (e *hashEmbedder) GetDimensions() int   { return e.dims }
func (e *hashEmbedder) GetModelID() string   { return e.modelID }
func (e *hashEmbedder) BatchEmbedWithPool(ctx context.Context, _ embedding.Embedder, texts []string) ([][]float32, error) {
	return e.BatchEmbed(ctx, texts)
}

type staticEmbeddingLoader struct{ embedder embedding.Embedder }

func (l staticEmbeddingLoader) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return l.embedder, nil
}

type staticChatLoader struct{ model chat.Chat }

func (l staticChatLoader) GetChatModel(context.Context, string) (chat.Chat, error) {
	return l.model, nil
}

type scriptedCompilerChat struct {
	env        *memOntologyEnv
	schemaName string
}

func (c *scriptedCompilerChat) GetModelName() string { return "compiler-e2e" }
func (c *scriptedCompilerChat) GetModelID() string   { return "chat-e2e" }

func (c *scriptedCompilerChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not used in compiler")
}

func (c *scriptedCompilerChat) Chat(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	sys := messages[0].Content
	user := messages[1].Content

	switch {
	case strings.Contains(sys, "fk_suggestions"):
		switch {
		case strings.Contains(user, "Table: "+c.schemaName+".customer_tags\n"):
			return &types.ChatResponse{Content: `{"fk_suggestions":[],"pk_column_names":["customer_id","tag_code"],"is_junction_table":true,"junction_table_rationale":"many-to-many bridge between customers and tags","not_useful_column_names":[]}`}, nil
		case strings.Contains(user, "Table: "+c.schemaName+".customers\n"):
			return &types.ChatResponse{Content: `{"fk_suggestions":[{"column_name":"region_id","rationale":"references regions.region_id"}],"pk_column_names":["customer_id"],"is_junction_table":false,"junction_table_rationale":"","not_useful_column_names":[]}`}, nil
		case strings.Contains(user, "Table: "+c.schemaName+".order_items\n"):
			return &types.ChatResponse{Content: `{"fk_suggestions":[{"column_name":"order_id","rationale":"references orders.order_id"}],"pk_column_names":["item_id"],"is_junction_table":false,"junction_table_rationale":"","not_useful_column_names":[]}`}, nil
		case strings.Contains(user, "Table: "+c.schemaName+".regions\n"):
			return &types.ChatResponse{Content: `{"fk_suggestions":[],"pk_column_names":["region_id"],"is_junction_table":false,"junction_table_rationale":"","not_useful_column_names":[]}`}, nil
		case strings.Contains(user, "Table: "+c.schemaName+".products\n"):
			return &types.ChatResponse{Content: `{"fk_suggestions":[],"pk_column_names":["product_id"],"is_junction_table":false,"junction_table_rationale":"","not_useful_column_names":[]}`}, nil
		default:
			return &types.ChatResponse{Content: `{"fk_suggestions":[],"pk_column_names":["order_id"],"is_junction_table":false,"junction_table_rationale":"","not_useful_column_names":[]}`}, nil
		}

	case strings.Contains(sys, "documenting columns"):
		return &types.ChatResponse{Content: `{"descriptions":[
			{"column_name":"region_id","description":"Region primary identifier"},
			{"column_name":"region_code","description":"Region short code"},
			{"column_name":"region_name","description":"Sales region display name"},
			{"column_name":"customer_id","description":"Customer identifier"},
			{"column_name":"customer_name","description":"Customer display name"},
			{"column_name":"tier","description":"Customer tier level"},
			{"column_name":"product_id","description":"Product identifier"},
			{"column_name":"sku_code","description":"Unique product SKU code"},
			{"column_name":"category","description":"Product category"},
			{"column_name":"unit_price","description":"Product catalog unit price"},
			{"column_name":"order_id","description":"Order identifier"},
			{"column_name":"order_date_str","description":"Compact YYMMDD order date string"},
			{"column_name":"status","description":"Order fulfillment status"},
			{"column_name":"order_amount","description":"Total order revenue amount"},
			{"column_name":"item_id","description":"Order line item identifier"},
			{"column_name":"qty","description":"Purchased item quantity"},
			{"column_name":"line_amount","description":"Line subtotal amount"},
			{"column_name":"tag_code","description":"Customer classification tag"}
		]}`}, nil

	case strings.Contains(sys, "propose business Terms"):
		switch {
		case strings.Contains(user, "Table: regions"):
			return &types.ChatResponse{Content: `{"terms":[{"name":"Region","display_name":"销售区域","description":"地理销售大区主数据","synonyms":["大区","地区"],"attributes":[{"source_column":"region_id","display_name":"区域ID"},{"source_column":"region_code","display_name":"区域编码"},{"source_column":"region_name","display_name":"区域名称"}]}]}`}, nil
		case strings.Contains(user, "Table: customers"):
			return &types.ChatResponse{Content: `{"terms":[{"name":"Customer","display_name":"客户","description":"下单企业与个人客户","synonyms":["买家","客户主数据"],"attributes":[{"source_column":"customer_id","display_name":"客户ID"},{"source_column":"customer_name","display_name":"客户名称"},{"source_column":"tier","display_name":"客户等级"},{"source_column":"region_id","display_name":"所属区域ID"}]}]}`}, nil
		case strings.Contains(user, "Table: products"):
			return &types.ChatResponse{Content: `{"terms":[{"name":"Product","display_name":"商品","description":"在售商品与 SKU 主数据","synonyms":["SKU","产品"],"attributes":[{"source_column":"product_id","display_name":"商品ID"},{"source_column":"sku_code","display_name":"SKU编码"},{"source_column":"category","display_name":"品类"},{"source_column":"unit_price","display_name":"单价"}]}]}`}, nil
		case strings.Contains(user, "Table: order_items"):
			return &types.ChatResponse{Content: `{"terms":[{"name":"OrderItem","display_name":"订单明细","description":"订单关联的商品行项目","synonyms":["明细行","订单项"],"attributes":[{"source_column":"item_id","display_name":"明细ID"},{"source_column":"order_id","display_name":"订单ID"},{"source_column":"product_id","display_name":"商品ID"},{"source_column":"qty","display_name":"数量"},{"source_column":"line_amount","display_name":"行金额"}]}]}`}, nil
		case strings.Contains(user, "Table: orders"):
			return &types.ChatResponse{Content: `{"terms":[{"name":"Order","display_name":"订单","description":"客户交易订单记录与销售额","synonyms":["交易单","销售额"],"attributes":[{"source_column":"order_id","display_name":"订单ID"},{"source_column":"customer_id","display_name":"客户ID"},{"source_column":"order_date_str","display_name":"下单日期(YYMMDD)"},{"source_column":"status","display_name":"订单状态"},{"source_column":"order_amount","display_name":"订单金额"}]}]}`}, nil
		default:
			return &types.ChatResponse{Content: `{"terms":[]}`}, nil
		}

	case strings.Contains(sys, "select the target column"):
		targetTable, targetCol := "", ""
		switch {
		case strings.Contains(user, "Source Column: region_id ("):
			targetTable, targetCol = "regions", "region_id"
		case strings.Contains(user, "Source Column: order_id ("):
			targetTable, targetCol = "orders", "order_id"
		}
		if targetTable != "" {
			c.env.mu.RLock()
			var targetID string
			for _, col := range c.env.columns {
				if tbl := c.env.tables[col.TableID]; tbl != nil && tbl.Name == targetTable && col.Name == targetCol {
					targetID = col.ID
					break
				}
			}
			c.env.mu.RUnlock()
			if targetID != "" {
				return &types.ChatResponse{Content: fmt.Sprintf(`{"target_column_id":%q,"rationale":"exact entity key match"}`, targetID)}, nil
			}
		}
		return &types.ChatResponse{Content: `{"target_column_id":null,"rationale":"no match"}`}, nil

	case strings.Contains(sys, "one-sentence business descriptions"):
		var items []string
		for _, line := range strings.Split(user, "\n") {
			if idx := strings.Index(line, `attribute_id: "`); idx >= 0 {
				rest := line[idx+len(`attribute_id: "`):]
				if end := strings.Index(rest, `"`); end > 0 {
					attrID := rest[:end]
					items = append(items, fmt.Sprintf(`{"attribute_id":%q,"description":"Verified semantic business attribute."}`, attrID))
				}
			}
		}
		return &types.ChatResponse{Content: `{"descriptions":[` + strings.Join(items, ",") + `]}`}, nil

	default:
		return &types.ChatResponse{Content: `{}`}, nil
	}
}

type scriptedVizChat struct{}

func (c *scriptedVizChat) GetModelName() string { return "viz-e2e" }
func (c *scriptedVizChat) GetModelID() string   { return "viz-e2e" }

func (c *scriptedVizChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not used in viz")
}

func (c *scriptedVizChat) Chat(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	user := messages[len(messages)-1].Content
	if strings.Contains(user, "render_as") || strings.Contains(messages[0].Content, "render_as") {
		return &types.ChatResponse{Content: `{"render_as":"chart"}`}, nil
	}
	if strings.Contains(user, "region_name") && strings.Contains(user, "total_revenue") {
		return &types.ChatResponse{Content: `{"type":"bar","title":"Paid Revenue by Region","x_field":"region_name","y_fields":["total_revenue"]}`}, nil
	}
	return &types.ChatResponse{Content: `{"type":"kpi","title":"Metric Summary","y_fields":["net_sales"]}`}, nil
}

type scriptedAgentChat struct {
	handler func(ctx context.Context, msgs []chat.Message) types.StreamResponse
}

func (c *scriptedAgentChat) GetModelName() string { return "agent-e2e" }
func (c *scriptedAgentChat) GetModelID() string   { return "agent-e2e" }
func (c *scriptedAgentChat) Chat(context.Context, []chat.Message, *chat.ChatOptions) (*types.ChatResponse, error) {
	return nil, errors.New("not used in agent stream")
}

func (c *scriptedAgentChat) ChatStream(ctx context.Context, messages []chat.Message, _ *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	resp := c.handler(ctx, messages)
	ch := make(chan types.StreamResponse, 1)
	ch <- resp
	close(ch)
	return ch, nil
}

type recordingProgressReporter struct {
	mu      sync.Mutex
	updates []struct {
		Stage    string
		Progress int
	}
}

func (r *recordingProgressReporter) UpdateStage(_ context.Context, stage string, progress int, _ types.JSONMap) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updates = append(r.updates, struct {
		Stage    string
		Progress int
	}{Stage: stage, Progress: progress})
	return nil
}

type stubHybridKnowledgeTool struct {
	calls int
}

func (t *stubHybridKnowledgeTool) Name() string { return tools.ToolSearchKnowledge }
func (t *stubHybridKnowledgeTool) Description() string {
	return "Search unstructured document knowledge bases for company policies and metric definitions."
}
func (t *stubHybridKnowledgeTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}`)
}
func (t *stubHybridKnowledgeTool) Execute(context.Context, json.RawMessage) (*types.ToolResult, error) {
	t.calls++
	return &types.ToolResult{
		Success: true,
		Output:  "文档《财务指标口径规范》：净销售额（Net Sales）仅统计 status='PAID' 的已完成订单，且必须剔除 REFUNDED 与 CANCELLED 订单。",
		Data: map[string]any{
			"hits": 1,
		},
	}, nil
}

// ============================================================================
// 测试辅助函数
// ============================================================================

func singleToolCallResponse(id, toolName, argsJSON string) types.StreamResponse {
	return types.StreamResponse{
		ResponseType: types.ResponseTypeAnswer,
		ToolCalls: []types.LLMToolCall{{
			ID:   id,
			Type: "function",
			Function: types.FunctionCall{
				Name:      toolName,
				Arguments: argsJSON,
			},
		}},
		Done:         true,
		FinishReason: "tool_calls",
	}
}

func finalTextResponse(text string) types.StreamResponse {
	return types.StreamResponse{
		ResponseType: types.ResponseTypeAnswer,
		Content:      text,
		Done:         true,
		FinishReason: "stop",
	}
}

func lastToolMessageContent(msgs []chat.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "tool" {
			return msgs[i].Content
		}
	}
	return ""
}

func findLastToolResult(events []event.AgentToolResultData, toolName string) event.AgentToolResultData {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].ToolName == toolName {
			return events[i]
		}
	}
	return event.AgentToolResultData{}
}

func extractResultRows(t *testing.T, raw any) []map[string]any {
	t.Helper()
	rows, ok := raw.([]map[string]any)
	require.True(t, ok, "expected []map[string]any, got %T", raw)
	return rows
}

func toFloat64(t *testing.T, v any) float64 {
	t.Helper()
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int32:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		f, err := x.Float64()
		require.NoError(t, err)
		return f
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		require.NoError(t, err)
		return f
	case []byte:
		f, err := strconv.ParseFloat(strings.TrimSpace(string(x)), 64)
		require.NoError(t, err)
		return f
	default:
		t.Fatalf("unexpected numeric value %T (%v)", v, v)
		return 0
	}
}

func mustJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func quoteIdent(dialect, ident string) string {
	d, err := sqlguard.NormalizeDialect(dialect)
	if err != nil {
		return `"` + ident + `"`
	}
	return sqlguard.QuoteIdentifier(d, ident)
}

func quoteQualified(dialect, schema, table string) string {
	d, err := sqlguard.NormalizeDialect(dialect)
	if err != nil {
		return schema + "." + table
	}
	return sqlguard.QuoteQualifiedTable(d, schema, table)
}

func stringSet(items []string) map[string]struct{} {
	if len(items) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(items))
	for _, item := range items {
		out[item] = struct{}{}
	}
	return out
}

func cosineSim(a, b []float32) float64 {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	var dot float64
	for i := 0; i < n; i++ {
		dot += float64(a[i]) * float64(b[i])
	}
	return dot
}

func firstNonEmptyEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func randomHexSuffix(t *testing.T, numBytes int) string {
	t.Helper()
	buf := make([]byte, numBytes)
	_, err := rand.Read(buf)
	require.NoError(t, err)
	return hex.EncodeToString(buf)
}

func allowHostInOntologyAllowlist(t *testing.T, host string) func() {
	t.Helper()
	orig := os.Getenv(connector.EnvOntologyDBAllowlist)
	var entries []string
	if strings.TrimSpace(orig) != "" {
		entries = append(entries, orig)
	}
	if strings.TrimSpace(host) != "" {
		entries = append(entries, strings.TrimSpace(host))
	}
	_ = os.Setenv(connector.EnvOntologyDBAllowlist, strings.Join(entries, ","))
	utils.ResetSSRFWhitelistForTest()
	return func() {
		_ = os.Setenv(connector.EnvOntologyDBAllowlist, orig)
		utils.ResetSSRFWhitelistForTest()
	}
}

func extractPGSSLMode(dsn string) string {
	if u, err := url.Parse(dsn); err == nil {
		if m := strings.TrimSpace(u.Query().Get("sslmode")); m != "" {
			return m
		}
	}
	for _, part := range strings.Fields(dsn) {
		if strings.HasPrefix(strings.ToLower(part), "sslmode=") {
			return strings.TrimSpace(part[len("sslmode="):])
		}
	}
	return "disable"
}

func splitHostPortDefault(addr, defaultPort string) (string, string, error) {
	if strings.TrimSpace(addr) == "" {
		return "127.0.0.1", defaultPort, nil
	}
	if !strings.Contains(addr, ":") {
		return addr, defaultPort, nil
	}
	idx := strings.LastIndex(addr, ":")
	return addr[:idx], addr[idx+1:], nil
}

func mapMySQLTLSConfigToSSLMode(tlsName string) string {
	switch strings.ToLower(strings.TrimSpace(tlsName)) {
	case "", "false":
		return "disable"
	case "preferred":
		return "prefer"
	case "skip-verify":
		return "require"
	case "true":
		return "verify-ca"
	default:
		return "disable"
	}
}

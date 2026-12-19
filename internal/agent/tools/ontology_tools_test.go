package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/retrieval"
	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/ontology/viz"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type stubOntologyRetriever struct {
	calls int
	reqs  []retrieval.RetrieveRequest
	fn    func(ctx context.Context, req retrieval.RetrieveRequest) (*retrieval.RetrieveResult, error)
}

func (r *stubOntologyRetriever) Retrieve(ctx context.Context, req retrieval.RetrieveRequest) (*retrieval.RetrieveResult, error) {
	r.calls++
	r.reqs = append(r.reqs, req)
	if r.fn != nil {
		return r.fn(ctx, req)
	}
	return &retrieval.RetrieveResult{}, nil
}

type stubOntologyConnector struct {
	dialect   string
	execCalls int
	queries   []string
	fn        func(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error)
}

func (c *stubOntologyConnector) Dialect() string { return c.dialect }
func (c *stubOntologyConnector) Close() error    { return nil }
func (c *stubOntologyConnector) Ping(ctx context.Context) error {
	return nil
}
func (c *stubOntologyConnector) ListSchemas(ctx context.Context) ([]string, error) {
	return nil, nil
}
func (c *stubOntologyConnector) ExtractCatalog(ctx context.Context, schemaWhitelist []string) (*connector.CatalogSnapshot, error) {
	return nil, nil
}
func (c *stubOntologyConnector) SampleTable(ctx context.Context, schema, table string, columns []string, limit int) (*connector.QueryResult, error) {
	return nil, nil
}
func (c *stubOntologyConnector) ProbeDistinctValues(ctx context.Context, schema, table, column string, limit int, orderAsc bool) ([]any, error) {
	return nil, nil
}
func (c *stubOntologyConnector) CountNonNullBatch(ctx context.Context, schema, table string, columns []string) (map[string]int64, error) {
	return nil, nil
}
func (c *stubOntologyConnector) VerifyJoin(ctx context.Context, leftSchema, leftTable, leftCol, rightSchema, rightTable, rightCol string) (bool, error) {
	return false, nil
}
func (c *stubOntologyConnector) ExecuteReadOnly(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error) {
	c.execCalls++
	c.queries = append(c.queries, query)
	if c.fn != nil {
		return c.fn(ctx, query, timeout, maxRows)
	}
	return &connector.QueryResult{}, nil
}

type stubOntologySQLExecutor struct {
	conn        connector.Connector
	catalog     sqlguard.Catalog
	profiles    sqlguard.KeyProfileLookup
	piiPolicies sqlguard.PIIPolicyLookup
	openErr     error
}

func (e *stubOntologySQLExecutor) OpenConnector(ctx context.Context, tenantID uint64, databaseID string) (connector.Connector, error) {
	if e.openErr != nil {
		return nil, e.openErr
	}
	return e.conn, nil
}

func (e *stubOntologySQLExecutor) LoadCatalogAndProfiles(ctx context.Context, tenantID uint64, databaseID string) (sqlguard.Catalog, sqlguard.KeyProfileLookup, error) {
	return e.catalog, e.profiles, nil
}

func (e *stubOntologySQLExecutor) LoadCatalogProfilesAndPII(ctx context.Context, tenantID uint64, databaseID string) (sqlguard.Catalog, sqlguard.KeyProfileLookup, sqlguard.PIIPolicyLookup, error) {
	return e.catalog, e.profiles, e.piiPolicies, nil
}

type stubVizPlanner struct {
	calls int
	reqs  []viz.PlanRequest
	spec  *viz.ChartSpec
	err   error
}

func (p *stubVizPlanner) PlanChart(ctx context.Context, req viz.PlanRequest) (*viz.ChartSpec, error) {
	p.calls++
	p.reqs = append(p.reqs, req)
	if p.err != nil {
		return nil, p.err
	}
	return p.spec, nil
}

func newDefaultSalesCatalog() (*sqlguard.StaticCatalog, *sqlguard.StaticKeyProfiles) {
	cat := sqlguard.NewStaticCatalog().
		AddTable("public", "orders", []string{"id", "customer_id", "region", "amount", "status"}).
		AddTable("public", "order_items", []string{"id", "order_id", "qty", "unit_price"}).
		AddTable("public", "customers", []string{"id", "name", "tier"})

	profiles := sqlguard.NewStaticKeyProfiles()
	rDup := 0.25
	rUniq := 1.0
	profiles.Add("public", "orders", sqlguard.NewKeyProfile([]string{"id"}, map[string]sqlguard.ColumnKeyStats{
		"id": {IsUnique: true, DistinctRatio: &rUniq},
	}))
	profiles.Add("public", "order_items", sqlguard.NewKeyProfile([]string{"id"}, map[string]sqlguard.ColumnKeyStats{
		"order_id": {IsUnique: false, DistinctRatio: &rDup},
	}))
	return cat, profiles
}

func TestOntologyTools_DefinitionsCatalogAndSchemaValidity(t *testing.T) {
	cat := BuildAgentToolCatalog()
	found := make(map[string]AvailableTool)
	for _, item := range cat.Tools {
		if item.Group == ToolGroupOntology {
			found[item.Name] = item.AvailableTool
		}
	}
	require.Len(t, found, 3)
	require.Contains(t, found, ToolOntologyRetrieve)
	require.Contains(t, found, ToolOntologyRunSQL)
	require.Contains(t, found, ToolOntologySubmit)

	for _, tool := range []types.Tool{
		NewOntologyRetrieveTool(nil, nil),
		NewOntologyRunSQLTool(nil, nil),
		NewOntologySubmitTool(nil, nil, nil),
	} {
		var parsed map[string]any
		require.NoError(t, json.Unmarshal(tool.Parameters(), &parsed))
		require.Equal(t, "object", parsed["type"])
		props, _ := parsed["properties"].(map[string]any)
		require.NotEmpty(t, props)
		if tool.Name() == ToolOntologySubmit {
			chart, _ := props["chart"].(map[string]any)
			fields, _ := chart["properties"].(map[string]any)
			require.Contains(t, fields, "type")
			require.Contains(t, fields, "x_field")
			require.Contains(t, fields, "y_fields")
			require.NotContains(t, fields, "data")
		}
	}
}

func TestOntologyTools_EndToEndStateMachineAndResultCache(t *testing.T) {
	ctx := context.Background()
	cat, profiles := newDefaultSalesCatalog()

	state := NewOntologyTurnState(7, "各区域已支付订单总金额", []OntologyDatabaseMeta{
		{ID: "db-pg", Name: "sales_pg", Dialect: "postgres"},
	})

	ret := &stubOntologyRetriever{
		fn: func(ctx context.Context, req retrieval.RetrieveRequest) (*retrieval.RetrieveResult, error) {
			return &retrieval.RetrieveResult{
				Purpose: retrieval.PurposeSQL,
				Text:    "TABLE public.orders ...",
				TableDetails: map[string]retrieval.TableDetail{
					"t-ord": {DatabaseID: "db-pg", SchemaName: "public", TableID: "t-ord", TableName: "orders"},
				},
				ShownFullTableIDs: []string{"t-ord"},
				ShownTableNames:   []string{"public.orders"},
				UsedTerms:         []string{"Order"},
			}, nil
		},
	}

	conn := &stubOntologyConnector{
		dialect: "postgres",
		fn: func(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error) {
			require.Equal(t, DefaultOntologyMaxRunRows, maxRows)
			return &connector.QueryResult{
				Columns:  []string{"region", "total_gmv"},
				Rows:     []map[string]any{{"region": "East", "total_gmv": 1200.5}},
				RowCount: 1,
			}, nil
		},
	}
	exec := &stubOntologySQLExecutor{conn: conn, catalog: cat, profiles: profiles.Lookup}
	planner := &stubVizPlanner{
		spec: &viz.ChartSpec{
			Type:  viz.ChartTypeKPI,
			Title: "区域 GMV",
			KPIs:  []viz.KPIItem{{Label: "total_gmv", Value: "1,200.50", RawValue: 1200.5}},
		},
	}

	retrieveTool := NewOntologyRetrieveTool(state, ret)
	runTool := NewOntologyRunSQLTool(state, exec)
	submitTool := NewOntologySubmitTool(state, exec, planner)

	// 1. 先检索表结构
	r1, err := retrieveTool.Execute(ctx, json.RawMessage(`{"query":"orders region amount"}`))
	require.NoError(t, err)
	require.True(t, r1.Success)
	require.Contains(t, r1.Output, "TABLE public.orders")
	require.Equal(t, []string{"Order"}, state.UsedTermsSnapshot())

	// 重复相同 retrieve 调用被防重拦截
	rDup, err := retrieveTool.Execute(ctx, json.RawMessage(`{"query":"orders region amount"}`))
	require.NoError(t, err)
	require.False(t, rDup.Success)
	require.Contains(t, rDup.Error, "duplicate ontology_retrieve")
	require.Equal(t, 1, ret.calls)

	// 2. run_sql 试跑（单库自动缺省 database_id）
	sqlStr := `SELECT region, SUM(amount) AS total_gmv FROM public.orders WHERE status = 'paid' GROUP BY region`
	runArgs, _ := json.Marshal(OntologyRunSQLInput{SQL: sqlStr})
	runRes, err := runTool.Execute(ctx, runArgs)
	require.NoError(t, err)
	require.True(t, runRes.Success)
	require.Equal(t, 1, conn.execCalls)
	require.Equal(t, 9, state.SQLBudgetRemaining())

	// 3. submit 提交相同规范化 SQL（末尾多出分号与空格）直接命中缓存，绝不二次打库也不扣预算
	submitArgs, _ := json.Marshal(OntologySubmitInput{
		SQL:         sqlStr + " ; ",
		Response:    "华东区已支付订单总金额为 1,200.50。",
		Assumptions: []string{"仅统计 status='paid' 订单", "仅统计 status='paid' 订单"},
	})
	subRes, err := submitTool.Execute(ctx, submitArgs)
	require.NoError(t, err)
	require.True(t, subRes.Success)
	require.Equal(t, 1, conn.execCalls)
	require.Equal(t, 9, state.SQLBudgetRemaining())
	require.Equal(t, 1, planner.calls)

	// 验证全部 12 个约定输出字段
	expectedKeys := []string{
		"display_type", "database_id", "database_name", "dialect",
		"sql", "columns", "rows", "row_count", "truncated",
		"chart_spec", "used_terms", "assumptions",
	}
	for _, k := range expectedKeys {
		require.Contains(t, subRes.Data, k)
	}
	require.Equal(t, OntologyDisplayTypeQueryResult, subRes.Data["display_type"])
	require.Equal(t, "db-pg", subRes.Data["database_id"])
	require.Equal(t, "sales_pg", subRes.Data["database_name"])
	require.Equal(t, "postgres", subRes.Data["dialect"])
	require.Equal(t, 1, subRes.Data["row_count"])
	require.Equal(t, false, subRes.Data["truncated"])
	require.Equal(t, []string{"Order"}, subRes.Data["used_terms"])
	require.Equal(t, []string{"仅统计 status='paid' 订单"}, subRes.Data["assumptions"])
	require.NotNil(t, subRes.Data["chart_spec"])
}

func TestOntologyTools_GuardrailsReadOnlyCatalogAndUnseenTable(t *testing.T) {
	ctx := context.Background()
	cat, profiles := newDefaultSalesCatalog()

	state := NewOntologyTurnState(1, "test", []OntologyDatabaseMeta{
		{ID: "db-1", Name: "sales", Dialect: "postgres"},
	})
	// 模拟仅展示了 public.orders，没有展示 public.customers
	state.RecordRetrieveResult(retrieval.PurposeSQL, &retrieval.RetrieveResult{
		TableDetails: map[string]retrieval.TableDetail{
			"t-ord": {DatabaseID: "db-1", SchemaName: "public", TableID: "t-ord", TableName: "orders"},
		},
		ShownFullTableIDs: []string{"t-ord"},
		ShownTableNames:   []string{"public.orders"},
	})

	conn := &stubOntologyConnector{dialect: "postgres"}
	exec := &stubOntologySQLExecutor{conn: conn, catalog: cat, profiles: profiles.Lookup}
	runTool := NewOntologyRunSQLTool(state, exec)

	// 1. 只读拦截（DELETE / CTE DML / 危险函数）
	res, err := runTool.Execute(ctx, json.RawMessage(`{"sql":"DELETE FROM public.orders"}`))
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "Only read queries")

	// 2. 错列名纠偏
	res, err = runTool.Execute(ctx, json.RawMessage(`{"sql":"SELECT amout FROM public.orders"}`))
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "did you mean")
	require.Contains(t, res.Error, "amount")

	// 3. 未检索表拦截（customers 在物理目录中存在，但本轮尚未检索）
	res, err = runTool.Execute(ctx, json.RawMessage(`{"sql":"SELECT id FROM public.customers"}`))
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "Not in view")

	// 以上护栏拦截均不得触发打库或扣减 SQL 预算
	require.Equal(t, 0, conn.execCalls)
	require.Equal(t, DefaultOntologyMaxSQLRuns, state.SQLBudgetRemaining())
}

func TestOntologyTools_SQLBudgetExhaustionAndMultiDBSelection(t *testing.T) {
	ctx := context.Background()
	cat, profiles := newDefaultSalesCatalog()
	conn := &stubOntologyConnector{
		dialect: "postgres",
		fn: func(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error) {
			return &connector.QueryResult{Columns: []string{"id"}, Rows: []map[string]any{{"id": 1}}, RowCount: 1}, nil
		},
	}
	exec := &stubOntologySQLExecutor{conn: conn, catalog: cat, profiles: profiles.Lookup}

	state := NewOntologyTurnState(1, "multi db", []OntologyDatabaseMeta{
		{ID: "db-1", Name: "sales_pg", Dialect: "postgres"},
		{ID: "db-2", Name: "finance_mysql", Dialect: "mysql"},
	})
	state.MaxSQLRuns = 2
	state.RecordRetrieveResult(retrieval.PurposeSQL, &retrieval.RetrieveResult{
		TableDetails: map[string]retrieval.TableDetail{
			"t-ord": {DatabaseID: "db-1", SchemaName: "public", TableID: "t-ord", TableName: "orders"},
		},
		ShownFullTableIDs: []string{"t-ord"},
	})

	runTool := NewOntologyRunSQLTool(state, exec)
	submitTool := NewOntologySubmitTool(state, exec, nil)

	// 多库未传 database_id 被拦截
	res, err := runTool.Execute(ctx, json.RawMessage(`{"sql":"SELECT id FROM public.orders"}`))
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "specify database_id")

	// 越权 database_id 被拒绝
	res, err = runTool.Execute(ctx, json.RawMessage(`{"database_id":"db-evil","sql":"SELECT id FROM public.orders"}`))
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "not accessible")

	// 执行两次不同 SQL 耗尽预算=2
	res, err = runTool.Execute(ctx, json.RawMessage(`{"database_id":"db-1","sql":"SELECT id FROM public.orders WHERE id = 1"}`))
	require.NoError(t, err)
	require.True(t, res.Success)
	res, err = runTool.Execute(ctx, json.RawMessage(`{"database_id":"db-1","sql":"SELECT id FROM public.orders WHERE id = 2"}`))
	require.NoError(t, err)
	require.True(t, res.Success)
	require.Equal(t, 0, state.SQLBudgetRemaining())

	// 第 3 次新 SQL 无论 run_sql 还是 submit 均因预算耗尽被拒
	res, err = runTool.Execute(ctx, json.RawMessage(`{"database_id":"db-1","sql":"SELECT id FROM public.orders WHERE id = 3"}`))
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "budget exhausted")

	res, err = submitTool.Execute(ctx, json.RawMessage(`{"database_id":"db-1","sql":"SELECT id FROM public.orders WHERE id = 4","response":"ok"}`))
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "budget exhausted")

	// 但如果 submit 复用上次 run_sql 的相同 SQL（id=2），不耗预算可顺利提交
	res, err = submitTool.Execute(ctx, json.RawMessage(`{"database_id":"db-1","sql":"SELECT id FROM public.orders WHERE id = 2","response":"ok"}`))
	require.NoError(t, err)
	require.True(t, res.Success)
}

func TestOntologyTools_SubmitFanoutRetryAndSecondPass(t *testing.T) {
	ctx := context.Background()
	cat, profiles := newDefaultSalesCatalog()

	state := NewOntologyTurnState(1, "orders sum", []OntologyDatabaseMeta{
		{ID: "db-1", Name: "sales", Dialect: "postgres"},
	})
	state.RecordRetrieveResult(retrieval.PurposeSQL, &retrieval.RetrieveResult{
		TableDetails: map[string]retrieval.TableDetail{
			"t-ord":  {DatabaseID: "db-1", SchemaName: "public", TableID: "t-ord", TableName: "orders"},
			"t-item": {DatabaseID: "db-1", SchemaName: "public", TableID: "t-item", TableName: "order_items"},
		},
		ShownFullTableIDs: []string{"t-ord", "t-item"},
	})

	conn := &stubOntologyConnector{
		dialect: "postgres",
		fn: func(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error) {
			return &connector.QueryResult{Columns: []string{"s"}, Rows: []map[string]any{{"s": 500}}, RowCount: 1}, nil
		},
	}
	exec := &stubOntologySQLExecutor{conn: conn, catalog: cat, profiles: profiles.Lookup}
	submitTool := NewOntologySubmitTool(state, exec, nil)

	// orders (1) JOIN order_items (N) 后直接 SUM(o.amount) 触发 Fanout 拦截
	fanoutSQL := `SELECT SUM(o.amount) AS s FROM public.orders o JOIN public.order_items oi ON oi.order_id = o.id`
	args, _ := json.Marshal(OntologySubmitInput{SQL: fanoutSQL, Response: "总金额 500"})

	res1, err := submitTool.Execute(ctx, args)
	require.NoError(t, err)
	require.False(t, res1.Success)
	require.Contains(t, res1.Error, "order_items")
	require.Equal(t, 0, conn.execCalls)

	// 二次原样提交放行并成功执行
	res2, err := submitTool.Execute(ctx, args)
	require.NoError(t, err)
	require.True(t, res2.Success)
	require.Equal(t, 1, conn.execCalls)
}

func TestOntologyTools_SubmitEmptyResultProbeAndSecondPass(t *testing.T) {
	ctx := context.Background()
	cat, profiles := newDefaultSalesCatalog()

	state := NewOntologyTurnState(1, "orders", []OntologyDatabaseMeta{
		{ID: "db-1", Name: "sales", Dialect: "postgres"},
	})
	state.RecordRetrieveResult(retrieval.PurposeSQL, &retrieval.RetrieveResult{
		TableDetails: map[string]retrieval.TableDetail{
			"t-ord": {DatabaseID: "db-1", SchemaName: "public", TableID: "t-ord", TableName: "orders"},
		},
		ShownFullTableIDs: []string{"t-ord"},
	})

	conn := &stubOntologyConnector{
		dialect: "postgres",
		fn: func(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error) {
			lower := strings.ToLower(query)
			if strings.Contains(lower, "group by") && strings.Contains(lower, "order by count(*)") {
				// Top-10 高频枚举样本探针返回真实存储值
				return &connector.QueryResult{
					Columns:  []string{"value"},
					Rows:     []map[string]any{{"value": "PAID"}, {"value": "PENDING"}},
					RowCount: 2,
				}, nil
			}
			// 主查询或单条件探针均返回 0 行
			return &connector.QueryResult{
				Columns:  []string{"id", "amount"},
				Rows:     []map[string]any{},
				RowCount: 0,
			}, nil
		},
	}
	exec := &stubOntologySQLExecutor{conn: conn, catalog: cat, profiles: profiles.Lookup}
	submitTool := NewOntologySubmitTool(state, exec, nil)

	sqlStr := `SELECT id, amount FROM public.orders WHERE status = 'paid'`
	args, _ := json.Marshal(OntologySubmitInput{SQL: sqlStr, Response: "暂无已支付订单"})

	// 首次提交触发空结果探针拦截，提示库内真实值为 'PAID', 'PENDING'
	res1, err := submitTool.Execute(ctx, args)
	require.NoError(t, err)
	require.False(t, res1.Success)
	require.Contains(t, res1.Error, "PAID")
	execAfterFirst := conn.execCalls

	// 二次相同 SQL 提交直接放行并复用暂存的 0 行结果（不重打主库）
	res2, err := submitTool.Execute(ctx, args)
	require.NoError(t, err)
	require.True(t, res2.Success)
	require.Equal(t, execAfterFirst, conn.execCalls)
	require.Equal(t, 0, res2.Data["row_count"])
}

func TestOntologyTools_InformationSubmitWithoutSQL(t *testing.T) {
	ctx := context.Background()
	state := NewOntologyTurnState(1, "什么是净 GMV？", []OntologyDatabaseMeta{
		{ID: "db-1", Name: "sales_pg", Dialect: "postgres"},
	})
	ret := &stubOntologyRetriever{
		fn: func(ctx context.Context, req retrieval.RetrieveRequest) (*retrieval.RetrieveResult, error) {
			require.Equal(t, retrieval.PurposeInformation, req.Purpose)
			return &retrieval.RetrieveResult{
				Purpose:   retrieval.PurposeInformation,
				Text:      "TERM Order ...",
				UsedTerms: []string{"Order"},
			}, nil
		},
	}

	retrieveTool := NewOntologyRetrieveTool(state, ret)
	submitTool := NewOntologySubmitTool(state, nil, nil)

	// 尚未调用 purpose="information" 检索时，不允许空 SQL 提交
	resFail, err := submitTool.Execute(ctx, json.RawMessage(`{"response":"净 GMV 指已支付订单总额"}`))
	require.NoError(t, err)
	require.False(t, resFail.Success)
	require.Contains(t, resFail.Error, "purpose='information'")

	// 调用 information 检索后再提交空 SQL，应顺利放行
	rInfo, err := retrieveTool.Execute(ctx, json.RawMessage(`{"query":"净 GMV","purpose":"information"}`))
	require.NoError(t, err)
	require.True(t, rInfo.Success)

	// 即使在信息模式下，显式传入未授权的 database_id 也必须被拒绝
	resUnauthorized, err := submitTool.Execute(ctx, json.RawMessage(`{"database_id":"db-evil","response":"净 GMV 指已支付订单总额"}`))
	require.NoError(t, err)
	require.False(t, resUnauthorized.Success)
	require.Contains(t, resUnauthorized.Error, "not accessible")

	resOK, err := submitTool.Execute(ctx, json.RawMessage(`{"response":"净 GMV 是指剔除退款后的已支付订单总额。"}`))
	require.NoError(t, err)
	require.True(t, resOK.Success)
	require.Equal(t, OntologyDisplayTypeQueryResult, resOK.Data["display_type"])
	require.Equal(t, "", resOK.Data["sql"])
	require.Equal(t, []string{"Order"}, resOK.Data["used_terms"])
}

func TestOntologyTurnState_ConcurrencySafe(t *testing.T) {
	state := NewOntologyTurnState(1, "concurrent", []OntologyDatabaseMeta{
		{ID: "db-1", Name: "sales", Dialect: "postgres"},
	})
	state.MaxSQLRuns = 50

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			state.RecordRetrieveResult(retrieval.PurposeSQL, &retrieval.RetrieveResult{
				TableDetails: map[string]retrieval.TableDetail{
					fmt.Sprintf("t-%d", idx): {
						DatabaseID: "db-1",
						SchemaName: "public",
						TableID:    fmt.Sprintf("t-%d", idx),
						TableName:  fmt.Sprintf("tbl_%d", idx),
					},
				},
				ShownFullTableIDs: []string{fmt.Sprintf("t-%d", idx)},
				UsedTerms:         []string{fmt.Sprintf("Term%d", idx)},
			})
			_ = state.ConsumeSQLBudget()
			_ = state.SeenTableSetSnapshot("db-1")
			_ = state.UsedTermsSnapshot()
		}(i)
	}
	wg.Wait()

	require.Equal(t, 30, state.SQLBudgetRemaining())
	require.Len(t, state.UsedTermsSnapshot(), 20)
	seen := state.SeenTableSetSnapshot("db-1")
	require.True(t, seen.WasShown("public", "tbl_0", []string{"public"}))
	require.True(t, seen.WasShown("public", "tbl_19", []string{"public"}))
}

func TestOntologyTools_RunSQLPreservesLiteralCaseInDedup(t *testing.T) {
	ctx := context.Background()
	cat, profiles := newDefaultSalesCatalog()

	state := NewOntologyTurnState(1, "check status case", []OntologyDatabaseMeta{
		{ID: "db-1", Name: "sales", Dialect: "postgres"},
	})
	state.RecordRetrieveResult(retrieval.PurposeSQL, &retrieval.RetrieveResult{
		TableDetails: map[string]retrieval.TableDetail{
			"t-ord": {DatabaseID: "db-1", SchemaName: "public", TableID: "t-ord", TableName: "orders"},
		},
		ShownFullTableIDs: []string{"t-ord"},
	})

	conn := &stubOntologyConnector{
		dialect: "postgres",
		fn: func(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error) {
			if strings.Contains(query, "'PAID'") {
				return &connector.QueryResult{Columns: []string{"id"}, Rows: []map[string]any{{"id": 1}}, RowCount: 1}, nil
			}
			return &connector.QueryResult{Columns: []string{"id"}, Rows: []map[string]any{}, RowCount: 0}, nil
		},
	}
	exec := &stubOntologySQLExecutor{conn: conn, catalog: cat, profiles: profiles.Lookup}
	runTool := NewOntologyRunSQLTool(state, exec)

	// 1. 先执行小写字面量 'paid'
	resLower, err := runTool.Execute(ctx, json.RawMessage(`{"sql":"SELECT id FROM public.orders WHERE status = 'paid'"}`))
	require.NoError(t, err)
	require.True(t, resLower.Success)
	require.Equal(t, 0, resLower.Data["row_count"])

	// 2. 改为大写字面量 'PAID' 不得被误判为重复 SQL，且应正常查询返回 1 行
	resUpper, err := runTool.Execute(ctx, json.RawMessage(`{"sql":"SELECT id FROM public.orders WHERE status = 'PAID'"}`))
	require.NoError(t, err)
	require.True(t, resUpper.Success)
	require.Equal(t, 1, resUpper.Data["row_count"])
	require.Equal(t, 2, conn.execCalls)

	// 3. 相同字面量大小写仅空白/分号不同的 SQL 仍应被去重拦截
	resDup, err := runTool.Execute(ctx, json.RawMessage(`{"sql":"SELECT id FROM public.orders WHERE status = 'paid' ; "}`))
	require.NoError(t, err)
	require.False(t, resDup.Success)
	require.Contains(t, resDup.Error, "duplicate ontology_run_sql")
	require.Equal(t, 2, conn.execCalls)
}

func TestOntologyTools_PIIBlockingMaskingAndEmptyProbeProtection(t *testing.T) {
	ctx := context.Background()
	cat := sqlguard.NewStaticCatalog().
		AddTable("public", "users", []string{"id", "name", "phone", "email", "secret_key", "ip_address"})
	policies := sqlguard.NewStaticPIIPolicies().
		Add("public", "users", "phone", types.OntologyPIITypePhone, types.OntologyPIIPolicyMask).
		Add("public", "users", "email", types.OntologyPIITypeEmail, types.OntologyPIIPolicyMask).
		Add("public", "users", "ip_address", types.OntologyPIITypeIPAddress, types.OntologyPIIPolicyMask).
		Add("public", "users", "secret_key", types.OntologyPIITypeSecret, types.OntologyPIIPolicyBlock)

	state := NewOntologyTurnState(1, "find customer contact", []OntologyDatabaseMeta{
		{ID: "db-1", Name: "sales", Dialect: "postgres"},
	})
	state.RecordRetrieveResult(retrieval.PurposeSQL, &retrieval.RetrieveResult{
		TableDetails: map[string]retrieval.TableDetail{
			"t-users": {DatabaseID: "db-1", SchemaName: "public", TableID: "t-users", TableName: "users"},
		},
		ShownFullTableIDs: []string{"t-users"},
	})

	conn := &stubOntologyConnector{
		dialect: "postgres",
		fn: func(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error) {
			if strings.Contains(query, "13999998888") {
				return &connector.QueryResult{
					Columns:  []string{"id", "phone"},
					Rows:     []map[string]any{},
					RowCount: 0,
				}, nil
			}
			return &connector.QueryResult{
				Columns: []string{"id", "phone", "contact_email", "ip_address"},
				Rows: []map[string]any{
					{
						"id":            1,
						"phone":         "13812345678",
						"contact_email": "alice@example.com",
						"ip_address":    "192.168.10.25",
					},
				},
				RowCount: 1,
			}, nil
		},
	}
	planner := &stubVizPlanner{
		spec: &viz.ChartSpec{Type: "bar", Title: "Users"},
	}
	exec := &stubOntologySQLExecutor{
		conn:        conn,
		catalog:     cat,
		piiPolicies: policies,
	}
	runTool := NewOntologyRunSQLTool(state, exec)
	submitTool := NewOntologySubmitTool(state, exec, planner)

	budgetBefore := state.SQLBudgetRemaining()

	// 1. block 列在 run_sql 与 submit 均被拦截，不执行查询且不消耗预算
	blockedRun, err := runTool.Execute(ctx, json.RawMessage(`{"sql":"SELECT id FROM public.users WHERE secret_key = 'abc'"}`))
	require.NoError(t, err)
	require.False(t, blockedRun.Success)
	require.Contains(t, blockedRun.Error, types.ErrOntologyPIIBlocked.Error())
	require.Equal(t, 0, conn.execCalls)
	require.Equal(t, budgetBefore, state.SQLBudgetRemaining())

	blockedSubmit, err := submitTool.Execute(ctx, json.RawMessage(`{"sql":"SELECT * FROM public.users","response":"users"}`))
	require.NoError(t, err)
	require.False(t, blockedSubmit.Success)
	require.Contains(t, blockedSubmit.Error, types.ErrOntologyPIIBlocked.Error())
	require.Equal(t, 0, conn.execCalls)
	require.Equal(t, budgetBefore, state.SQLBudgetRemaining())

	// 2. run_sql 查询含 mask 列：返回预览、Data 与缓存均已脱敏，不含明文
	maskSQL := `SELECT id, phone, LOWER(email) AS contact_email, ip_address FROM public.users`
	runPayload, _ := json.Marshal(OntologyRunSQLInput{SQL: maskSQL})
	runRes, err := runTool.Execute(ctx, runPayload)
	require.NoError(t, err)
	require.True(t, runRes.Success)
	require.Equal(t, 1, conn.execCalls)
	require.NotContains(t, runRes.Output, "13812345678")
	require.NotContains(t, runRes.Output, "alice@example.com")
	require.NotContains(t, runRes.Output, "192.168.10.25")
	require.Contains(t, runRes.Output, "138****5678")
	require.Contains(t, runRes.Output, "a***@example.com")
	require.Contains(t, runRes.Output, "192.168.*.*")

	runRows := runRes.Data["rows"].([]map[string]any)
	require.Equal(t, "138****5678", runRows[0]["phone"])
	require.Equal(t, "a***@example.com", runRows[0]["contact_email"])
	require.Equal(t, "192.168.*.*", runRows[0]["ip_address"])

	// 3. submit 复用 run_sql 缓存结果：不重复查库、传给 viz.Planner 的行已脱敏、不二次破坏 IP 掩码且 assumptions 含脱敏说明
	submitPayload, _ := json.Marshal(OntologySubmitInput{
		SQL:         maskSQL,
		Response:    "Queried masked user contact info.",
		Assumptions: []string{"Active users only"},
	})
	submitRes, err := submitTool.Execute(ctx, submitPayload)
	require.NoError(t, err)
	require.True(t, submitRes.Success)
	require.Equal(t, 1, conn.execCalls)
	require.Equal(t, 1, planner.calls)
	require.Equal(t, "138****5678", planner.reqs[0].Rows[0]["phone"])
	require.Equal(t, "192.168.*.*", planner.reqs[0].Rows[0]["ip_address"])

	submitRows := submitRes.Data["rows"].([]map[string]any)
	require.Equal(t, "138****5678", submitRows[0]["phone"])
	require.Equal(t, "a***@example.com", submitRows[0]["contact_email"])
	require.Equal(t, "192.168.*.*", submitRows[0]["ip_address"])
	assumptions := submitRes.Data["assumptions"].([]string)
	require.Len(t, assumptions, 2)
	require.Contains(t, assumptions[1], "Sensitive PII columns were automatically masked")
	require.Contains(t, assumptions[1], "phone")

	// 4. submit 直接执行未缓存 SQL 返回空结果且 WHERE 命中 mask 列：跳过空结果探针，不触发额外 SQL
	emptyPayload, _ := json.Marshal(OntologySubmitInput{
		SQL:      "SELECT id, phone FROM public.users WHERE phone = '13999998888'",
		Response: "No matching phone.",
	})
	emptyRes, err := submitTool.Execute(ctx, emptyPayload)
	require.NoError(t, err)
	require.True(t, emptyRes.Success)
	require.Equal(t, 2, conn.execCalls)
}

func TestOntologyTools_RetrieveZeroHitsIncludesUnanswerableHint(t *testing.T) {
	ctx := context.Background()
	state := NewOntologyTurnState(1, "attendance anomalies", []OntologyDatabaseMeta{
		{ID: "db-1", Name: "sales", Dialect: "postgres"},
	})
	retriever := &stubOntologyRetriever{
		fn: func(_ context.Context, req retrieval.RetrieveRequest) (*retrieval.RetrieveResult, error) {
			if req.Query == "" {
				return &retrieval.RetrieveResult{Purpose: retrieval.PurposeInformation, Text: "Overview"}, nil
			}
			if req.Query == "orders" {
				return &retrieval.RetrieveResult{
					Purpose:         retrieval.PurposeSQL,
					Text:            "Table public.orders",
					ShownTableNames: []string{"public.orders"},
				}, nil
			}
			return &retrieval.RetrieveResult{
				Purpose:      req.Purpose,
				Text:         "No matching schema objects found.",
				SearchResult: &retrieval.SearchResult{},
			}, nil
		},
	}

	tool := NewOntologyRetrieveTool(state, retriever)

	// 1. 零命中且无候选表/术语时附带 unanswerable_hint
	zeroRes, err := tool.Execute(ctx, json.RawMessage(`{"query":"员工考勤异常"}`))
	require.NoError(t, err)
	require.True(t, zeroRes.Success)
	require.Contains(t, zeroRes.Output, "[unanswerable_hint]")
	require.NotEmpty(t, zeroRes.Data["unanswerable_hint"])

	// 2. 正常命中不得附带 unanswerable_hint
	hitRes, err := tool.Execute(ctx, json.RawMessage(`{"query":"orders"}`))
	require.NoError(t, err)
	require.True(t, hitRes.Success)
	require.NotContains(t, hitRes.Output, "[unanswerable_hint]")
	_, hasHint := hitRes.Data["unanswerable_hint"]
	require.False(t, hasHint)

	// 3. 空查询 purpose='information' 概览不得误触发 unanswerable_hint
	ovRes, err := tool.Execute(ctx, json.RawMessage(`{"purpose":"information"}`))
	require.NoError(t, err)
	require.True(t, ovRes.Success)
	require.NotContains(t, ovRes.Output, "[unanswerable_hint]")
}

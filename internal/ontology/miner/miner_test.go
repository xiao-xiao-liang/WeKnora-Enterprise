package miner

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type stubChatLoader struct {
	models      map[string]*stubChatModel
	lastModelID string
	err         error
}

func (l *stubChatLoader) GetChatModel(_ context.Context, modelID string) (chat.Chat, error) {
	l.lastModelID = modelID
	if l.err != nil {
		return nil, l.err
	}
	if m, ok := l.models[modelID]; ok {
		return m, nil
	}
	return nil, errors.New("model not found")
}

type stubChatModel struct {
	resp      string
	err       error
	lastInput string
	calls     int
}

func (m *stubChatModel) Chat(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	m.calls++
	if len(messages) > 0 {
		m.lastInput = messages[len(messages)-1].Content
	}
	if m.err != nil {
		return nil, m.err
	}
	return &types.ChatResponse{Content: m.resp}, nil
}

func (m *stubChatModel) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not implemented")
}

func (m *stubChatModel) GetModelName() string { return "stub" }
func (m *stubChatModel) GetModelID() string   { return "stub-id" }

func TestRedactSQL(t *testing.T) {
	t.Run("PostgreSQL strips comments, redacts strings/numbers, preserves identifiers/$1/LIMIT/OFFSET", func(t *testing.T) {
		raw := `/* secret comment */ SELECT "col_1", t2.amount FROM "orders" t2 -- phone 13800138000
WHERE t2.phone = '13800138000' AND t2.note = E'O\'Brien' AND t2.tag = $$vip-tier$$
  AND t2.tenant_id = $1 AND t2.amount > 99.5
LIMIT 20 OFFSET 40`
		got := RedactSQL(sqlguard.DialectPostgres, raw)
		require.NotContains(t, got, "13800138000")
		require.NotContains(t, got, "secret comment")
		require.NotContains(t, got, "O\\'Brien")
		require.NotContains(t, got, "vip-tier")
		require.NotContains(t, got, "99.5")
		require.Contains(t, got, `"col_1"`)
		require.Contains(t, got, `"orders"`)
		require.Contains(t, got, "$1")
		require.Contains(t, got, "LIMIT 20 OFFSET 40")
		require.Contains(t, got, "= ?")
		require.Contains(t, got, "> ?")
	})

	t.Run("MySQL preserves backtick identifiers and redacts double-quoted strings and hash comments", func(t *testing.T) {
		raw := "# email user@corp.com\nSELECT `order_id`, `amount` FROM `orders` WHERE `email` = \"alice@example.com\" AND `status` = 'paid' LIMIT 10, 50"
		got := RedactSQL(sqlguard.DialectMySQL, raw)
		require.NotContains(t, got, "user@corp.com")
		require.NotContains(t, got, "alice@example.com")
		require.NotContains(t, got, "paid")
		require.Contains(t, got, "`order_id`")
		require.Contains(t, got, "`orders`")
		require.Contains(t, got, "LIMIT 10, 50")
	})

	t.Run("redacts hex, binary, octal, prefixed quoted literals, underscore numbers, and LIMIT 0x10", func(t *testing.T) {
		mysqlRaw := "SELECT SUM(o.amount) AS gmv FROM `orders` o JOIN `customers` c ON o.customer_id = c.id WHERE c.name = 0x616C696365 AND c.tag = 0XDEADBEEF AND c.flag = 0b01100001 AND c.code = X'616C696365' AND c.bits = B'0101' AND c.cname = N'张三' LIMIT 0x10"
		mysqlRedacted := RedactSQL(sqlguard.DialectMySQL, mysqlRaw)
		for _, leaked := range []string{"616C696365", "DEADBEEF", "01100001", "0101", "张三", "0x10"} {
			require.NotContains(t, mysqlRedacted, leaked)
		}
		require.NotContains(t, mysqlRedacted, "?x")

		pgRaw := `SELECT SUM(o.amount) AS gmv FROM "orders" o JOIN "customers" c ON o.customer_id = c.id WHERE o.phone = 138_0013_8000 AND o.note = U&'\0061' AND o.mask = 0o755 LIMIT 20`
		pgRedacted := RedactSQL(sqlguard.DialectPostgres, pgRaw)
		for _, leaked := range []string{"138_0013_8000", "0013_8000", "0061", "0o755"} {
			require.NotContains(t, pgRedacted, leaked)
		}
		require.Contains(t, pgRedacted, "LIMIT 20")
	})

	t.Run("redacts sensitive quoted and bare aliases in PostgreSQL and MySQL", func(t *testing.T) {
		mysqlCases := []string{
			"SELECT SUM(o.amount) AS `alice@example.com` FROM `orders` o",
			"SELECT SUM(o.amount) `alice@example.com` FROM `orders` o",
			"SELECT SUM(o.amount) AS `13800138000` FROM `orders` o",
			"SELECT SUM(o.amount) AS user_13800138000 FROM `orders` o",
		}
		for _, raw := range mysqlCases {
			got := RedactSQL(sqlguard.DialectMySQL, raw)
			require.NotContains(t, got, "alice@example.com")
			require.NotContains(t, got, "13800138000")
			require.Contains(t, got, "redacted_alias")
		}

		pgCases := []string{
			`SELECT SUM(o.amount) AS "alice@example.com" FROM "orders" o`,
			`SELECT SUM(o.amount) AS "13800138000" FROM "orders" o`,
			`SELECT SUM(o.amount) AS user_13800138000 FROM "orders" o`,
		}
		for _, raw := range pgCases {
			got := RedactSQL(sqlguard.DialectPostgres, raw)
			require.NotContains(t, got, "alice@example.com")
			require.NotContains(t, got, "13800138000")
			require.Contains(t, got, "redacted_alias")
		}
	})
}

func TestParseUploadedQueryHistory(t *testing.T) {
	t.Run("parses JSON string array and object array", func(t *testing.T) {
		entries, err := ParseUploadedQueryHistory("json", []byte(`["SELECT 1", "  ", "SELECT 2"]`))
		require.NoError(t, err)
		require.Len(t, entries, 2)
		require.Equal(t, 1, entries[0].Count)

		objs, err := ParseUploadedQueryHistory("", []byte(`[{"sql":"SELECT 1","count":5},{"query":"SELECT 2","calls":9}]`))
		require.NoError(t, err)
		require.Len(t, objs, 2)
		require.Equal(t, 5, objs[0].Count)
		require.Equal(t, 9, objs[1].Count)
	})

	t.Run("parses CSV with UTF-8 BOM and optional count column", func(t *testing.T) {
		csvData := append([]byte{0xEF, 0xBB, 0xBF}, []byte("sql,count\n\"SELECT a, b FROM t\",12\n\"SELECT c FROM t\",\n")...)
		entries, err := ParseUploadedQueryHistory("csv", csvData)
		require.NoError(t, err)
		require.Len(t, entries, 2)
		require.Equal(t, "SELECT a, b FROM t", entries[0].SQL)
		require.Equal(t, 12, entries[0].Count)
		require.Equal(t, 1, entries[1].Count)
	})

	t.Run("splits SQL script respecting quoted semicolons and comments", func(t *testing.T) {
		script := `-- header; ignore
SELECT ';' AS semi FROM orders;
/* block; comment */
SELECT id FROM customers WHERE name = 'a;b';`
		entries, err := ParseUploadedQueryHistory("sql", []byte(script))
		require.NoError(t, err)
		require.Len(t, entries, 2)
		require.Contains(t, entries[0].SQL, "SELECT ';'")
		require.Contains(t, entries[1].SQL, "'a;b'")
	})

	t.Run("enforces 2MB size limit and 500 statement cap", func(t *testing.T) {
		oversized := strings.Repeat("a", MaxUploadBytes+1)
		_, err := ParseUploadedQueryHistory("sql", []byte(oversized))
		require.ErrorContains(t, err, "maximum size")

		var b strings.Builder
		for i := 0; i < MaxHistoryQueries+1; i++ {
			b.WriteString("SELECT 1;\n")
		}
		_, err = ParseUploadedQueryHistory("sql", []byte(b.String()))
		require.ErrorContains(t, err, "maximum allowed")

		_, err = ParseUploadedQueryHistory("xml", []byte("<x/>"))
		require.ErrorContains(t, err, "unsupported")
	})
}

func testMiningCatalogInput(dialect sqlguard.Dialect) MineInput {
	return MineInput{
		Dialect:      dialect,
		DatabaseName: "sales",
		Schemas: []*types.OntologySchema{
			{ID: "sch-1", Name: "sales"},
		},
		Tables: []*types.OntologyTable{
			{ID: "tbl-orders", SchemaID: "sch-1", Name: "orders", PK: types.OntologyStringList{"id"}},
			{ID: "tbl-customers", SchemaID: "sch-1", Name: "customers", PK: types.OntologyStringList{"id"}},
			{ID: "tbl-products", SchemaID: "sch-1", Name: "products", PK: types.OntologyStringList{"id"}},
			{ID: "tbl-orders-2025", SchemaID: "sch-1", Name: "orders_2025", PK: types.OntologyStringList{"id"}},
		},
		Columns: []*types.OntologyColumn{
			{ID: "c-ord-id", TableID: "tbl-orders", Name: "id"},
			{ID: "c-ord-cust", TableID: "tbl-orders", Name: "customer_id"},
			{ID: "c-ord-prod", TableID: "tbl-orders", Name: "product_id"},
			{ID: "c-ord-amt", TableID: "tbl-orders", Name: "amount"},
			{ID: "c-ord-status", TableID: "tbl-orders", Name: "status"},
			{ID: "c-ord-secret", TableID: "tbl-orders", Name: "id_card_no", PIIType: types.OntologyPIITypeIDCard, PIIPolicy: types.OntologyPIIPolicyBlock},
			{ID: "c-cust-id", TableID: "tbl-customers", Name: "id"},
			{ID: "c-cust-name", TableID: "tbl-customers", Name: "name"},
			{ID: "c-prod-id", TableID: "tbl-products", Name: "id"},
			{ID: "c-ord25-id", TableID: "tbl-orders-2025", Name: "id"},
			{ID: "c-ord25-cust", TableID: "tbl-orders-2025", Name: "customer_id"},
		},
		Terms: []*types.OntologyTerm{
			{ID: "term-order", Name: "order", GenerationStatus: types.OntologyTermStatusGenerated, Certified: true},
			{ID: "term-order-2025", Name: "order_2025", GenerationStatus: types.OntologyTermStatusGenerated},
			{ID: "term-customer", Name: "customer", GenerationStatus: types.OntologyTermStatusGenerated},
		},
		TableTerms: []*types.OntologyTableTerm{
			{TableID: "tbl-orders", TermID: "term-order"},
			{TableID: "tbl-orders-2025", TermID: "term-order-2025"},
			{TableID: "tbl-customers", TermID: "term-customer"},
		},
		TermFamilies: []*types.OntologyTermFamily{
			{ID: "fam-orders", Name: "orders_family", TermIDs: types.OntologyStringList{"term-order", "term-order-2025"}},
		},
	}
}

func TestMine_JoinAndMetricMiningMySQL(t *testing.T) {
	input := testMiningCatalogInput(sqlguard.DialectMySQL)
	// 预先声明或拒绝 product_id -> products.id，应被过滤。
	input.ExistingSemanticFKs = []*types.OntologySemanticFK{
		{ID: "fk-rej", SourceColumnID: "c-ord-prod", TargetColumnID: "c-prod-id", SourceType: types.OntologyFKSourceInferred, IsRejected: true},
	}
	// 预先存在 SUM(amount) 指标，应被去重过滤。
	input.ExistingSQLAttributes = []*types.OntologySQLAttribute{
		{ID: "sa-existing", TermID: "term-order", Name: "gmv", SQLExpression: "SUM(amount)"},
	}
	input.ChatModelID = "main-chat"
	input.FastChatModelID = "fast-chat"
	input.Entries = []connector.QueryHistoryEntry{
		{
			SQL:   "SELECT o.customer_id, AVG(o.amount) AS avg_order_amount FROM `orders` o JOIN `customers` c ON o.customer_id = c.id WHERE c.name = 'Alice Secret' GROUP BY o.customer_id",
			Count: 10,
		},
		{
			// 反向写法应与上一条合并到同一个双向指纹并累加频次。
			SQL:   "SELECT COUNT(DISTINCT o.customer_id) AS unique_buyers FROM `customers` c INNER JOIN `orders` o ON c.id = o.customer_id",
			Count: 5,
		},
		{
			// 已拒绝外键与同表族分表连接必须被剔除。
			SQL:   "SELECT SUM(o.amount) FROM `orders` o JOIN `products` p ON o.product_id = p.id JOIN `orders_2025` o25 ON o.id = o25.id",
			Count: 20,
		},
		{
			// 命中 PII block 列的指标必须被直接丢弃。
			SQL:   "SELECT COUNT(DISTINCT o.id_card_no) AS unique_id_cards FROM `orders` o",
			Count: 15,
		},
		{
			// 写语句与包含未定义列的指标必须被跳过。
			SQL:   "DELETE FROM orders WHERE id = 1",
			Count: 99,
		},
		{
			SQL:   "SELECT SUM(o.nonexistent_col) AS bad_metric FROM `orders` o",
			Count: 8,
		},
		{
			// 含字符串字面量的条件聚合（如 'Alice'）必须被彻底丢弃，严禁进入候选、描述或向量模型。
			SQL:   "SELECT SUM(CASE WHEN o.status = 'Alice' THEN o.amount ELSE 0 END) AS alice_gmv FROM `orders` o",
			Count: 12,
		},
		{
			// 含敏感数字 ID 的条件聚合与括号布尔乘法绕过均必须被彻底丢弃。
			SQL:   "SELECT SUM(CASE WHEN o.customer_id = 12345 THEN o.amount ELSE 0 END) AS cust_gmv FROM `orders` o",
			Count: 14,
		},
		{
			SQL:   "SELECT SUM(o.amount * (o.customer_id = (1))) AS paren_bypass_gmv FROM `orders` o",
			Count: 16,
		},
		{
			SQL:   "SELECT SUM(IF(o.customer_id = (1), o.amount, 0)) AS if_bypass_gmv FROM `orders` o",
			Count: 16,
		},
		{
			// 零值符号判断条件聚合保留合法可执行表达式（无 "?"），且送入 LLM 仍必须全脱敏。
			SQL:   "SELECT SUM(CASE WHEN o.amount > 0 THEN o.amount ELSE 0 END) AS positive_gmv FROM `orders` o",
			Count: 7,
		},
	}

	fastLLM := &stubChatModel{
		resp: `{"metrics":[{"index":0,"name":"avg_order_amt","description":"平均订单金额"},{"index":1,"name":"positive_gmv","description":"正向订单总额"},{"index":2,"name":"unique_buyers_cnt","description":"去重下单客户数"}]}`,
	}
	loader := &stubChatLoader{
		models: map[string]*stubChatModel{"fast-chat": fastLLM},
	}

	var verifiedCalls int
	res, err := Mine(context.Background(), input, MineConfig{
		JoinVerifier: func(_ context.Context, ls, lt, lc, rs, rt, rc string) (bool, error) {
			verifiedCalls++
			return lt == "orders" && lc == "customer_id" && rt == "customers" && rc == "id", nil
		},
		ChatLoader: loader,
	})
	require.NoError(t, err)
	require.Equal(t, 11, res.TotalQueries)
	require.Equal(t, 10, res.ParsedQueries)
	require.Equal(t, 1, res.SkippedQueries)

	// 1. 验证外键候选：仅保留 orders.customer_id -> customers.id，频次 10+5=15，方向为非主键 -> 主键。
	require.Len(t, res.FKCandidates, 1)
	fk := res.FKCandidates[0]
	require.Equal(t, "orders", fk.SourceTable)
	require.Equal(t, "customer_id", fk.SourceColumn)
	require.Equal(t, "customers", fk.TargetTable)
	require.Equal(t, "id", fk.TargetColumn)
	require.Equal(t, 15, fk.Frequency)
	require.True(t, fk.IsDataBacked)
	require.True(t, fk.Verified)
	require.Equal(t, 1, verifiedCalls)
	require.NotContains(t, fk.SampleSQLRedacted, "Alice Secret")

	// 2. 验证指标候选：剔除了已存在的 SUM(amount)、PII block 列、幻觉列、字符串字面量 'Alice' 与数字 ID 12345。
	require.Len(t, res.MetricCandidates, 3)
	require.Equal(t, "fast-chat", loader.lastModelID)
	require.NotContains(t, fastLLM.lastInput, "Alice Secret")
	require.NotContains(t, fastLLM.lastInput, "Alice")
	require.NotContains(t, fastLLM.lastInput, "12345")

	foundByExpr := make(map[string]MinedMetricCandidate, len(res.MetricCandidates))
	for _, m := range res.MetricCandidates {
		require.True(t, m.GuardrailPassed)
		require.Equal(t, "term-order", m.TermID)
		require.NotContains(t, m.SQLExpression, "Alice")
		require.NotContains(t, m.Description, "Alice")
		require.NotContains(t, m.SQLExpression, "12345")
		require.NotContains(t, m.Description, "12345")
		foundByExpr[strings.ToUpper(m.SQLExpression)] = m
	}
	require.Contains(t, foundByExpr, "AVG(`AMOUNT`)")
	require.Contains(t, foundByExpr, "COUNT(DISTINCT `CUSTOMER_ID`)")
	foundPositive := false
	for expr, m := range foundByExpr {
		if strings.Contains(expr, "CASE") {
			foundPositive = true
			require.NotContains(t, expr, "?", "stored metric SQL expression must stay valid and parseable")
			require.Contains(t, strings.ReplaceAll(expr, " ", ""), ">0")
			require.Equal(t, "positive_gmv", m.Name)
			checkRes := sqlguard.CheckReadOnly(sqlguard.DialectMySQL, "SELECT "+m.SQLExpression+" AS metric_val FROM `sales`.`orders`")
			require.True(t, checkRes.Valid(), "stored metric SQL expression must parse cleanly in MySQL: %s", m.SQLExpression)
		}
	}
	require.True(t, foundPositive)
}

func TestMine_MetricLLMFailureFallsBackDeterministically(t *testing.T) {
	input := testMiningCatalogInput(sqlguard.DialectMySQL)
	input.ChatModelID = "main-chat"
	input.Entries = []connector.QueryHistoryEntry{
		{SQL: "SELECT MIN(o.amount) AS min_amt FROM `orders` o", Count: 3},
	}

	loader := &stubChatLoader{
		models: map[string]*stubChatModel{"main-chat": {err: errors.New("llm unavailable")}},
	}
	res, err := Mine(context.Background(), input, MineConfig{ChatLoader: loader})
	require.NoError(t, err)
	require.Len(t, res.MetricCandidates, 1)
	require.Equal(t, "min_amt", res.MetricCandidates[0].Name)
	require.Contains(t, res.MetricCandidates[0].Description, "频次 3")
}

func TestMine_JoinMiningImplicitCommaAndUsingMySQL(t *testing.T) {
	input := testMiningCatalogInput(sqlguard.DialectMySQL)
	// 给 orders 增加一个与 customers.name 同名列测试 USING 语义。
	input.Columns = append(input.Columns, &types.OntologyColumn{ID: "c-ord-name", TableID: "tbl-orders", Name: "name"})
	input.Entries = []connector.QueryHistoryEntry{
		{SQL: "SELECT o.id FROM `orders` o, `customers` c WHERE o.customer_id = c.id", Count: 4},
		{SQL: "SELECT o.id FROM `orders` o JOIN `customers` c USING (`name`)", Count: 2},
	}

	res, err := Mine(context.Background(), input, MineConfig{})
	require.NoError(t, err)
	require.Len(t, res.FKCandidates, 2)
}

func TestMine_PostgresSmokeIfCGOAvailable(t *testing.T) {
	if _, err := sqlguard.Parse(sqlguard.DialectPostgres, "SELECT 1"); errors.Is(err, sqlguard.ErrParserUnavailable) {
		t.Skip("pg_query parser unavailable without CGO on this host")
	}
	input := testMiningCatalogInput(sqlguard.DialectPostgres)
	input.Entries = []connector.QueryHistoryEntry{
		{SQL: `SELECT o.customer_id, AVG(o.amount) AS avg_amt FROM "orders" o JOIN "customers" c ON o.customer_id = c.id WHERE c.name = 'Bob Secret' GROUP BY o.customer_id`, Count: 6},
	}
	res, err := Mine(context.Background(), input, MineConfig{})
	require.NoError(t, err)
	require.Len(t, res.FKCandidates, 1)
	require.Len(t, res.MetricCandidates, 1)
	require.NotContains(t, res.FKCandidates[0].SampleSQLRedacted, "Bob Secret")
}

func TestMine_PostgresMetricExpressionsDirectlyParseable(t *testing.T) {
	if _, err := sqlguard.Parse(sqlguard.DialectPostgres, "SELECT 1"); errors.Is(err, sqlguard.ErrParserUnavailable) {
		t.Skip("pg_query parser unavailable without CGO on this host")
	}
	input := testMiningCatalogInput(sqlguard.DialectPostgres)
	input.FastChatModelID = "fast-chat"
	input.Entries = []connector.QueryHistoryEntry{
		{SQL: `SELECT SUM(o.amount * 0.9) AS net_rev FROM "orders" o`, Count: 5},
		{SQL: `SELECT SUM(o.amount * 0.8) AS disc_rev FROM "orders" o`, Count: 3},
		{SQL: `SELECT SUM(CASE WHEN o.amount > 0 THEN o.amount ELSE 0 END) AS positive_gmv FROM "orders" o`, Count: 7},
		{SQL: `SELECT ROUND(SUM(o.amount) / 100.0, 2) AS amt_hundreds FROM "orders" o`, Count: 4},
		// 以下包含任意字符串字面量、基数、谓词数值或非白名单常量的表达式必须全部丢弃。
		{SQL: `SELECT SUM(CASE WHEN o.customer_id = 12345 THEN o.amount ELSE 0 END) AS cid_12345_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.customer_id = 1 THEN o.amount ELSE 0 END) AS cid_1_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.customer_id = (1) THEN o.amount ELSE 0 END) AS cid_paren_1_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN (((o.customer_id)) = ((1))) THEN o.amount ELSE 0 END) AS cid_nested_paren_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.customer_id = 0 + 1 THEN o.amount ELSE 0 END) AS cid_expr_eq_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.customer_id > (1) THEN o.amount ELSE 0 END) AS cid_gt_paren_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.customer_id > 0 + 1 THEN o.amount ELSE 0 END) AS cid_gt_expr_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.customer_id - 12345 > 0 THEN o.amount ELSE 0 END) AS cid_sub_gt_0_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.customer_id BETWEEN (0) AND (1) THEN o.amount ELSE 0 END) AS cid_between_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.customer_id IN (1, 2) THEN o.amount ELSE 0 END) AS cid_in_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.amount > 100 THEN o.amount ELSE 0 END) AS gt_100_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(o.amount + 12345) AS add_12345_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(o.amount * 12345) AS mul_12345_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(COALESCE(o.customer_id, 12345)) AS coal_12345_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.status = 'Alice' THEN o.amount ELSE 0 END) AS alice_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.status = 'paid' THEN o.amount ELSE 0 END) AS paid_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.status = 'PAID' THEN o.amount ELSE 0 END) AS paid_upper_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.status = 'alice@example.com' THEN o.amount ELSE 0 END) AS email_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.status = 'Alice Secret' THEN o.amount ELSE 0 END) AS space_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.id = 13800138000 THEN o.amount ELSE 0 END) AS phone_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.status = E'secret\nvalue' THEN o.amount ELSE 0 END) AS esc_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.status = $$secret value$$ THEN o.amount ELSE 0 END) AS dollar_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.id = 0x616C696365 THEN o.amount ELSE 0 END) AS hex_gmv FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(o.amount * ((o.customer_id IS DISTINCT FROM 1)::int)) AS pg_distinct_1 FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(o.amount * ((o.customer_id IS NOT DISTINCT FROM 0)::int)) AS pg_not_distinct_0 FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN o.customer_id IS DISTINCT FROM 1 THEN o.amount ELSE 0 END) AS pg_case_distinct FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(CASE WHEN NULLIF(o.customer_id, 0) IS NULL THEN o.amount ELSE 0 END) AS pg_nullif_eq FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM(o.amount * (1 - ABS(SIGN(o.customer_id - 1)))) AS pg_arith_eq FROM "orders" o`, Count: 9},
		{SQL: `SELECT SUM((o.amount * 10000) * 0.1234) AS pg_multi_scale FROM "orders" o`, Count: 9},
	}

	llm := &stubChatModel{resp: `{"metrics":[]}`}
	loader := &stubChatLoader{models: map[string]*stubChatModel{"fast-chat": llm}}
	res, err := Mine(context.Background(), input, MineConfig{ChatLoader: loader})
	require.NoError(t, err)

	require.Len(t, res.MetricCandidates, 4)
	cat := sqlguard.NewStaticCatalog().AddTable("sales", "orders", []string{
		"id", "customer_id", "product_id", "amount", "status", "id_card_no",
	})
	seenExpr := map[string]bool{}
	for _, m := range res.MetricCandidates {
		require.NotContains(t, m.SQLExpression, "?")
		require.NotContains(t, m.SQLExpression, "12345")
		// 默认回退描述必须脱敏，不得把原始数值常量带入嵌入向量文本。
		require.NotContains(t, m.Description, "0.9")
		require.NotContains(t, m.Description, "0.8")
		require.NotContains(t, m.Description, "100.0")
		require.NotContains(t, m.Description, "12345")
		checkSQL := `SELECT ` + m.SQLExpression + ` AS metric_val FROM "sales"."orders"`
		checkRes := sqlguard.CheckReadOnly(sqlguard.DialectPostgres, checkSQL)
		require.True(t, checkRes.Valid(), "PG metric expression must parse cleanly: %s (%v)", m.SQLExpression, checkRes.Problems)
		require.Empty(t, sqlguard.CheckCatalogQuery(checkRes.Query, cat, nil))
		require.False(t, sqlguard.CheckPII(checkRes.Query, cat, nil).Blocked)
		seenExpr[strings.ToLower(m.SQLExpression)] = true
	}
	require.Len(t, seenExpr, 4)

	// LLM 提示词仍必须保持全脱敏（不含真实系数、阈值、敏感 ID 或任何字符串字面量）。
	require.NotContains(t, llm.lastInput, "0.9")
	require.NotContains(t, llm.lastInput, "0.8")
	require.NotContains(t, llm.lastInput, "100.0")
	require.NotContains(t, llm.lastInput, "12345")
	require.NotContains(t, llm.lastInput, "Alice")
	require.NotContains(t, llm.lastInput, "paid")
	require.NotContains(t, llm.lastInput, "alice@example.com")
	require.NotContains(t, llm.lastInput, "13800138000")

	// 直接校验原始表达式词法过滤器（不受 PG deparser 折叠括号影响）：括号包裹与布尔乘法一律拦截。
	require.True(t, hasUnsafeMetricLiteral(sqlguard.DialectMySQL, "SUM(o.amount * (o.customer_id = (1)))"))
	require.True(t, hasUnsafeMetricLiteral(sqlguard.DialectMySQL, "SUM(o.amount * (((o.customer_id)) = ((1))))"))
	require.True(t, hasUnsafeMetricLiteral(sqlguard.DialectMySQL, "SUM(IF(o.customer_id = (1), o.amount, 0))"))
	require.True(t, hasUnsafeMetricLiteral(sqlguard.DialectMySQL, "SUM(o.amount * (o.customer_id > (0)))"))
	require.True(t, hasUnsafeMetricLiteral(sqlguard.DialectMySQL, "SUM(o.amount * (o.customer_id <=> 1))"))
	require.True(t, hasUnsafeMetricLiteral(sqlguard.DialectMySQL, "SUM(o.amount * (o.customer_id <=> 0))"))
	require.True(t, hasUnsafeMetricLiteral(sqlguard.DialectPostgres, "SUM(o.amount * ((o.customer_id IS DISTINCT FROM 1)::int))"))
	require.True(t, hasUnsafeMetricLiteral(sqlguard.DialectPostgres, "SUM(o.amount * ((o.customer_id IS NOT DISTINCT FROM 0)::int))"))
	require.True(t, hasUnsafeMetricLiteral(sqlguard.DialectPostgres, "SUM(CASE WHEN o.customer_id > (0) THEN o.amount ELSE 0 END)"))
	require.True(t, hasUnsafeMetricLiteral(sqlguard.DialectPostgres, "SUM((o.amount * 10000) * 0.1234)"))
	require.True(t, hasUnsafeMetricLiteral(sqlguard.DialectPostgres, "SUM(o.amount * (1 - ABS(SIGN(o.customer_id - 1))))"))
	require.False(t, hasUnsafeMetricLiteral(sqlguard.DialectPostgres, "SUM(CASE WHEN o.amount > 0 THEN o.amount ELSE 0 END)"))
}

func TestMetricFingerprint_PreservesStringAndPGQuotedIdentifierCase(t *testing.T) {
	// PG / MySQL 中字符串字面量大小写敏感，'PAID' 与 'paid' 必须生成不同指纹。
	require.NotEqual(t,
		metricFingerprint(sqlguard.DialectPostgres, "term-1", `SUM(CASE WHEN status = 'PAID' THEN amount ELSE 0 END)`),
		metricFingerprint(sqlguard.DialectPostgres, "term-1", `SUM(CASE WHEN status = 'paid' THEN amount ELSE 0 END)`),
	)
	require.NotEqual(t,
		metricFingerprint(sqlguard.DialectMySQL, "term-1", `SUM(CASE WHEN status = 'PAID' THEN amount ELSE 0 END)`),
		metricFingerprint(sqlguard.DialectMySQL, "term-1", `SUM(CASE WHEN status = 'paid' THEN amount ELSE 0 END)`),
	)
	// PostgreSQL 双引号大写标识符必须与小写区分，纯小写双引号标识符与裸标识符对齐。
	require.NotEqual(t,
		metricFingerprint(sqlguard.DialectPostgres, "term-1", `SUM("Amount")`),
		metricFingerprint(sqlguard.DialectPostgres, "term-1", `SUM("amount")`),
	)
	require.Equal(t,
		metricFingerprint(sqlguard.DialectPostgres, "term-1", `SUM("amount")`),
		metricFingerprint(sqlguard.DialectPostgres, "term-1", `sum(amount)`),
	)
	// MySQL 反引号标识符大小写不敏感，与裸标识符对齐去重。
	require.Equal(t,
		metricFingerprint(sqlguard.DialectMySQL, "term-1", "SUM(`Amount`)"),
		metricFingerprint(sqlguard.DialectMySQL, "term-1", "sum(amount)"),
	)
}

func TestMine_SensitiveAliasAndDistinctMetricSemantics(t *testing.T) {
	input := testMiningCatalogInput(sqlguard.DialectMySQL)
	input.ChatModelID = "fast-chat"
	input.Entries = []connector.QueryHistoryEntry{
		{
			SQL:   "SELECT SUM(o.amount * 0.9) AS `alice@example.com` FROM `orders` o",
			Count: 4,
		},
		{
			SQL:   "SELECT SUM(o.amount * 0.8) AS `13800138000` FROM `orders` o",
			Count: 2,
		},
	}

	llm := &stubChatModel{
		resp: `{"metrics":[{"index":0,"name":"discounted_gmv_90","description":"九折金额"},{"index":1,"name":"discounted_gmv_80","description":"八折金额"}]}`,
	}
	loader := &stubChatLoader{models: map[string]*stubChatModel{"fast-chat": llm}}

	res, err := Mine(context.Background(), input, MineConfig{ChatLoader: loader})
	require.NoError(t, err)

	// 1. 0.9 与 0.8 必须保留各自指纹与频次，严禁被压扁合并为同一候选。
	require.Len(t, res.MetricCandidates, 2)
	require.NotEqual(t, res.MetricCandidates[0].Fingerprint, res.MetricCandidates[1].Fingerprint)
	require.Equal(t, 4, res.MetricCandidates[0].Frequency)
	require.Equal(t, 2, res.MetricCandidates[1].Frequency)

	// 2. 敏感别名绝不能进入候选字段或 LLM 提示词。
	require.NotContains(t, llm.lastInput, "alice@example.com")
	require.NotContains(t, llm.lastInput, "13800138000")
	for _, m := range res.MetricCandidates {
		require.Empty(t, m.ObservedAlias)
		require.NotContains(t, m.SampleSQLRedacted, "alice@example.com")
		require.NotContains(t, m.SampleSQLRedacted, "13800138000")
		require.NotContains(t, m.Name, "alice")
		require.NotContains(t, m.Name, "13800138000")
		require.NotContains(t, m.Description, "alice@example.com")
		require.NotContains(t, m.Description, "13800138000")
	}
}

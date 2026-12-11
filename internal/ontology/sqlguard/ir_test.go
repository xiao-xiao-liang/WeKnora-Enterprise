package sqlguard

import (
	"errors"
	"strings"
	"testing"

	"github.com/pingcap/tidb/pkg/parser"
	"github.com/pingcap/tidb/pkg/parser/ast"
	_ "github.com/pingcap/tidb/pkg/parser/test_driver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeDialect(t *testing.T) {
	cases := []struct {
		raw     string
		want    Dialect
		wantErr bool
	}{
		{raw: "postgres", want: DialectPostgres},
		{raw: "POSTGRESQL", want: DialectPostgres},
		{raw: " pg ", want: DialectPostgres},
		{raw: "mysql", want: DialectMySQL},
		{raw: "MySQL ", want: DialectMySQL},
		{raw: "mariadb", want: DialectMySQL},
		{raw: "sqlite", wantErr: true},
		{raw: "", wantErr: true},
	}

	for _, tc := range cases {
		got, err := NormalizeDialect(tc.raw)
		if tc.wantErr {
			require.Error(t, err, "input=%q", tc.raw)
			assert.True(t, errors.Is(err, ErrUnsupportedDialect), "input=%q err=%v", tc.raw, err)
			assert.False(t, IsSupportedDialect(got))
			continue
		}
		require.NoError(t, err, "input=%q", tc.raw)
		assert.Equal(t, tc.want, got)
		assert.True(t, IsSupportedDialect(got))
	}
}

func TestQuoteHelpers(t *testing.T) {
	assert.Equal(t, `"orders"`, QuoteIdentifier(DialectPostgres, "orders"))
	assert.Equal(t, `"a""b"`, QuoteIdentifier(DialectPostgres, `a"b`))
	assert.Equal(t, "`orders`", QuoteIdentifier(DialectMySQL, "orders"))
	assert.Equal(t, "`a``b`", QuoteIdentifier(DialectMySQL, "a`b"))

	assert.Equal(t, `"public"."orders"`, QuoteQualifiedTable(DialectPostgres, "public", "orders"))
	assert.Equal(t, `"orders"`, QuoteQualifiedTable(DialectPostgres, " ", "orders"))
	assert.Equal(t, "`sales`.`orders`", QuoteQualifiedTable(DialectMySQL, "sales", "orders"))
	assert.Equal(t, "`orders`", QuoteQualifiedTable(DialectMySQL, "", "orders"))

	assert.Equal(t, `'active'`, QuoteStringLiteral("active"))
	assert.Equal(t, `'O''Reilly'`, QuoteStringLiteral("O'Reilly"))
}

func TestNormalizeSQL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty and semicolons",
			in:   "   ;  ; ",
			want: "",
		},
		{
			name: "collapse whitespace outside quotes and strip trailing semicolons",
			in:   "  SELECT\n\tid,\tname\n  FROM   public.users\n  WHERE  status = 'OPEN   NOW' ; ; ",
			want: "SELECT id, name FROM public.users WHERE status = 'OPEN   NOW'",
		},
		{
			name: "preserve double quoted and backtick quoted contents",
			in:   "SELECT   \"col   name\", `my   col`  FROM   `my   tbl` WHERE  note = 'a''  b' AND x = 'esc\\'  y';",
			want: "SELECT \"col   name\", `my   col` FROM `my   tbl` WHERE note = 'a''  b' AND x = 'esc\\'  y'",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, NormalizeSQL(tc.in))
		})
	}
}

func TestParsedQueryTraversalAndHelpers(t *testing.T) {
	// Nil-safety checks
	var nilQuery *ParsedQuery
	assert.Nil(t, nilQuery.AllScopes())
	assert.Empty(t, nilQuery.AllDerivedNames())
	assert.Empty(t, nilQuery.AllTables())
	assert.Empty(t, nilQuery.AllColumns())
	assert.False(t, nilQuery.HasAnyWhere())
	assert.False(t, nilQuery.HasAnyWhereOrHaving())
	assert.Equal(t, "", nilQuery.CanonicalSQL())

	var nilScope *SelectScope
	assert.Nil(t, nilScope.AllSources())
	assert.Nil(t, nilScope.OutputAliases())

	assert.True(t, StatementSelect.IsReadRoot())
	assert.True(t, StatementSetOp.IsReadRoot())
	assert.False(t, StatementInsert.IsReadRoot())
	assert.False(t, StatementDDL.IsReadRoot())

	assert.True(t, OpEq.IsEquality())
	assert.True(t, OpIn.IsEquality())
	assert.True(t, OpBetween.IsRange())
	assert.True(t, OpILike.IsPattern())
	assert.True(t, OpGt.IsProbeable())
	assert.False(t, OpIsNull.IsProbeable())

	assert.True(t, (LiteralValue{Kind: LiteralString, Value: "a"}).IsPlain())
	assert.True(t, (LiteralValue{Kind: LiteralNumber, Value: "42"}).IsPlain())
	assert.False(t, (LiteralValue{Kind: LiteralExpr, RawSQL: "NOW()"}).IsPlain())

	cteScope := &SelectScope{
		FromTables: []TableRef{{Schema: "public", Name: "orders", Alias: "o"}},
		HasWhere:   true,
		Columns:    []ColumnRef{{Table: "o", Name: "id", Clause: ClauseSelect}},
	}
	derivedScope := &SelectScope{
		FromTables: []TableRef{{Schema: "public", Name: "customers", Alias: "c"}},
		Columns:    []ColumnRef{{Table: "c", Name: "id", Clause: ClauseSelect}},
	}
	scalarScope := &SelectScope{
		FromTables: []TableRef{{Schema: "public", Name: "payments", Alias: "p"}},
		HasHaving:  true,
		Columns:    []ColumnRef{{Table: "p", Name: "amount", Clause: ClauseSelect}},
	}
	branchScope := &SelectScope{
		FromTables: []TableRef{{Name: "cte_orders", IsCTE: true}},
		Columns:    []ColumnRef{{Name: "id", Clause: ClauseSelect}},
	}
	rootScope := &SelectScope{
		IsSetOp:       true,
		SetOp:         "UNION",
		SetOpBranches: []*SelectScope{branchScope},
		CTEs: []CTEDef{
			{Name: "CTE_Orders", Scope: cteScope},
		},
		SelectItems: []SelectItem{
			{Alias: "TotalAmount", ExprSQL: "SUM(d.total)"},
		},
		FromTables: []TableRef{
			{Alias: "sub_cust", IsDerived: true, Subquery: derivedScope},
		},
		Joins: []JoinClause{
			{
				JoinType: JoinInner,
				Right:    TableRef{Name: "cte_orders", IsCTE: true},
			},
		},
		Columns:    []ColumnRef{{Table: "sub_cust", Name: "id", Clause: ClauseJoinOn}},
		Subqueries: []*SelectScope{scalarScope},
	}
	// 故意构造自引用环以验证 AllScopes 的防环逻辑。
	scalarScope.Subqueries = append(scalarScope.Subqueries, rootScope)

	q := &ParsedQuery{
		Dialect:        DialectPostgres,
		RawSQL:         "  SELECT * FROM public.orders ; ",
		StatementCount: 1,
		RootKind:       StatementSetOp,
		RootScope:      rootScope,
	}

	scopes := q.AllScopes()
	assert.Len(t, scopes, 5)
	assert.Equal(t, map[string]struct{}{
		"cte_orders": {},
		"sub_cust":   {},
	}, q.AllDerivedNames())

	allTables := q.AllTables()
	assert.Len(t, allTables, 6)
	assert.True(t, allTables[0].IsDerived)
	assert.False(t, allTables[0].IsPhysical())
	assert.True(t, allTables[2].IsPhysical())
	assert.Equal(t, "public.orders", allTables[2].QualifiedName())
	assert.Equal(t, "o", allTables[2].EffectiveName())

	assert.Len(t, q.AllColumns(), 5)
	assert.True(t, q.HasAnyWhere())
	assert.True(t, q.HasAnyWhereOrHaving())
	assert.Equal(t, map[string]struct{}{"totalamount": {}}, rootScope.OutputAliases())
	assert.Equal(t, "SELECT * FROM public.orders", q.CanonicalSQL())

	q.NormalizedSQL = "SELECT 1"
	assert.Equal(t, "SELECT 1", q.CanonicalSQL())
}

// TestMySQLParserSelectionVerification 验证选定的纯 Go MySQL 解析器
// (github.com/pingcap/tidb/pkg/parser) 对 MySQL 8 常见分析语法与安全护栏节点的可解析性。
func TestMySQLParserSelectionVerification(t *testing.T) {
	p := parser.New()

	t.Run("mysql8_analytical_syntax", func(t *testing.T) {
		queries := []struct {
			name string
			sql  string
		}{
			{
				name: "cte_and_window_and_join_on_having_limit",
				sql: `
					WITH monthly_sales AS (
						SELECT
							o.customer_id,
							DATE_FORMAT(o.created_at, '%Y-%m') AS ym,
							SUM(oi.amount) AS total_amt
						FROM orders o
						INNER JOIN order_items oi ON oi.order_id = o.id
						WHERE o.status = 'PAID'
						GROUP BY o.customer_id, DATE_FORMAT(o.created_at, '%Y-%m')
						HAVING SUM(oi.amount) > 100
					)
					SELECT
						c.name,
						ms.ym,
						ms.total_amt,
						SUM(ms.total_amt) OVER (
							PARTITION BY ms.customer_id
							ORDER BY ms.ym
							ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW
						) AS running_total
					FROM monthly_sales ms
					LEFT JOIN customers c USING (customer_id)
					ORDER BY ms.ym DESC
					LIMIT 20 OFFSET 0
				`,
			},
			{
				name: "recursive_cte_and_subqueries",
				sql: `
					WITH RECURSIVE org_tree AS (
						SELECT id, parent_id, 1 AS depth FROM departments WHERE parent_id IS NULL
						UNION ALL
						SELECT d.id, d.parent_id, ot.depth + 1
						FROM departments d
						JOIN org_tree ot ON d.parent_id = ot.id
					)
					SELECT ot.id, sub.cnt
					FROM org_tree ot
					JOIN (SELECT dept_id, COUNT(*) AS cnt FROM employees GROUP BY dept_id) sub
						ON sub.dept_id = ot.id
					WHERE ot.id IN (SELECT dept_id FROM active_depts)
						AND EXISTS (SELECT 1 FROM budgets b WHERE b.dept_id = ot.id)
				`,
			},
			{
				name: "set_operations_union_intersect_except",
				sql: `
					SELECT id FROM table_a
					UNION ALL
					SELECT id FROM table_b
					EXCEPT
					SELECT id FROM table_c
				`,
			},
		}

		for _, tc := range queries {
			t.Run(tc.name, func(t *testing.T) {
				stmts, warns, err := p.ParseSQL(tc.sql)
				require.NoError(t, err)
				assert.Empty(t, warns)
				require.Len(t, stmts, 1)
				switch stmts[0].(type) {
				case *ast.SelectStmt, *ast.SetOprStmt:
				default:
					t.Fatalf("expected SelectStmt or SetOprStmt, got %T", stmts[0])
				}
			})
		}
	})

	t.Run("security_ast_detection", func(t *testing.T) {
		// 多语句检测
		stmts, _, err := p.ParseSQL("SELECT 1; DROP TABLE users")
		require.NoError(t, err)
		assert.Len(t, stmts, 2)

		// 行锁 FOR UPDATE / FOR SHARE
		for _, lockSQL := range []string{
			"SELECT * FROM orders WHERE id = 1 FOR UPDATE",
			"SELECT * FROM orders WHERE id = 1 FOR SHARE",
			"SELECT * FROM orders WHERE id = 1 LOCK IN SHARE MODE",
		} {
			stmts, _, err := p.ParseSQL(lockSQL)
			require.NoError(t, err, lockSQL)
			require.Len(t, stmts, 1)
			sel, ok := stmts[0].(*ast.SelectStmt)
			require.True(t, ok)
			assert.NotNil(t, sel.LockInfo, lockSQL)
		}

		// SELECT ... INTO OUTFILE
		stmts, _, err = p.ParseSQL("SELECT id FROM users INTO OUTFILE '/tmp/out.csv'")
		require.NoError(t, err)
		require.Len(t, stmts, 1)
		sel, ok := stmts[0].(*ast.SelectStmt)
		require.True(t, ok)
		assert.NotNil(t, sel.SelectIntoOpt)

		// 危险函数可由 AST 节点提取
		stmts, _, err = p.ParseSQL("SELECT SLEEP(5), LOAD_FILE('/etc/passwd')")
		require.NoError(t, err)
		require.Len(t, stmts, 1)
		sel = stmts[0].(*ast.SelectStmt)
		var fnNames []string
		for _, field := range sel.Fields.Fields {
			if fn, ok := field.Expr.(*ast.FuncCallExpr); ok {
				fnNames = append(fnNames, strings.ToUpper(fn.FnName.L))
			}
		}
		assert.Equal(t, []string{"SLEEP", "LOAD_FILE"}, fnNames)

		// 写语句与 DDL 非只读根节点
		for _, writeSQL := range []string{
			"INSERT INTO orders(id) VALUES (1)",
			"UPDATE orders SET status = 'X'",
			"DELETE FROM orders WHERE id = 1",
			"DROP TABLE orders",
			"CALL dangerous_proc()",
		} {
			stmts, _, err := p.ParseSQL(writeSQL)
			require.NoError(t, err, writeSQL)
			require.Len(t, stmts, 1)
			switch stmts[0].(type) {
			case *ast.SelectStmt, *ast.SetOprStmt:
				t.Fatalf("write/call statement unexpectedly parsed as read root: %s", writeSQL)
			}
		}

		// 语法错误必须返回 error
		_, _, err = p.ParseSQL("SELECT * FROM WHERE")
		require.Error(t, err)
	})
}

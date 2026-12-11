package sqlguard

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func buildTestCatalog() *StaticCatalog {
	return NewStaticCatalog().
		AddTable("public", "customers", []string{"id", "customer_name", "email", "country", "created_at"}).
		AddTable("public", "orders", []string{"id", "customer_id", "status", "total_amount", "order_date"}).
		AddTable("public", "order_items", []string{"id", "order_id", "product_id", "quantity", "unit_price"})
}

func TestCatalog_ValidQueriesDualDialect(t *testing.T) {
	catalog := buildTestCatalog()

	queries := []struct {
		name string
		sql  string
	}{
		{
			name: "aliases_and_multi_table_join_and_using",
			sql: `
				SELECT o.id, c.customer_name, oi.quantity
				FROM orders o
				JOIN customers c ON c.id = o.customer_id
				JOIN order_items oi ON oi.order_id = o.id
				WHERE o.status = 'PAID'
			`,
		},
		{
			name: "star_and_count_star",
			sql:  "SELECT o.*, COUNT(*) AS cnt FROM orders o GROUP BY o.id",
		},
		{
			name: "cte_qualified_and_unqualified_columns",
			sql: `
				WITH paid_orders AS (
					SELECT id, customer_id, total_amount
					FROM orders
					WHERE status = 'PAID'
				)
				SELECT po.customer_id, total_amount, c.customer_name
				FROM paid_orders po
				JOIN customers c ON c.id = po.customer_id
			`,
		},
		{
			name: "derived_subquery_output_columns",
			sql: `
				SELECT sub.customer_id, sub.sum_amt
				FROM (
					SELECT customer_id, SUM(total_amount) AS sum_amt
					FROM orders
					GROUP BY customer_id
				) sub
				WHERE sub.sum_amt > 100
			`,
		},
		{
			name: "output_aliases_in_group_having_order",
			sql: `
				SELECT
					c.country AS nation,
					SUM(o.total_amount) AS gross_sales
				FROM orders o
				JOIN customers c ON c.id = o.customer_id
				GROUP BY nation
				HAVING gross_sales > 1000
				ORDER BY gross_sales DESC
			`,
		},
		{
			name: "correlated_subquery_referencing_outer_alias",
			sql: `
				SELECT o.id
				FROM orders o
				WHERE EXISTS (
					SELECT 1
					FROM order_items oi
					WHERE oi.order_id = o.id AND oi.quantity > 1
				)
			`,
		},
	}

	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			for _, tc := range queries {
				t.Run(tc.name, func(t *testing.T) {
					res := CheckCatalog(dialect, tc.sql, catalog, nil)
					assert.True(t, res.Valid(), "dialect=%s query=%s problems=%v", dialect, tc.name, res.Problems)
				})
			}
		})
	}
}

func TestCatalog_UnknownTableAndColumnSuggestionsDualDialect(t *testing.T) {
	catalog := buildTestCatalog()

	cases := []struct {
		name        string
		sql         string
		wantContain []string
	}{
		{
			name:        "unknown_table_with_suggestion",
			sql:         "SELECT id FROM ordrs",
			wantContain: []string{"Unknown table: ordrs", "did you mean: orders"},
		},
		{
			name:        "unknown_qualified_column_with_suggestion",
			sql:         "SELECT o.totl_amount FROM orders o",
			wantContain: []string{"Unknown column: o.totl_amount", "did you mean: total_amount"},
		},
		{
			name:        "unknown_unqualified_column_with_suggestion",
			sql:         "SELECT custmer_name FROM customers",
			wantContain: []string{"Unknown column: custmer_name", "did you mean: customer_name"},
		},
		{
			name: "unknown_column_inside_cte_body",
			sql: `
				WITH bad_cte AS (
					SELECT o.id, o.non_existent_col
					FROM orders o
				)
				SELECT id FROM bad_cte
			`,
			wantContain: []string{"Unknown column: o.non_existent_col"},
		},
		{
			name: "unknown_outer_column_inside_correlated_subquery",
			sql: `
				SELECT o.id
				FROM orders o
				WHERE EXISTS (
					SELECT 1 FROM order_items oi WHERE oi.order_id = o.missing_key
				)
			`,
			wantContain: []string{"Unknown column: o.missing_key"},
		},
		{
			name:        "unknown_column_in_join_using",
			sql:         "SELECT o.id FROM orders o JOIN customers c USING (cust_id)",
			wantContain: []string{"Unknown column: c.cust_id"},
		},
	}

	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					res := CheckCatalog(dialect, tc.sql, catalog, nil)
					assert.False(t, res.Valid())
					require.NotEmpty(t, res.Problems)
					for _, substr := range tc.wantContain {
						assert.Contains(t, res.Problems[0], substr)
					}
				})
			}
		})
	}
}

func TestCatalog_SuggestClosestTop3(t *testing.T) {
	candidates := []string{
		"total_amount",
		"total_amt",
		"total_amount_usd",
		"total_amnt",
		"totl_amount",
		"created_at",
		"unrelated_xyz",
		"TOTAL_AMT", // duplicate case-insensitively
	}

	suggestions := SuggestClosest("total_amout", candidates, 3)
	require.Len(t, suggestions, 3)
	assert.Equal(t, []string{"total_amount", "total_amnt", "total_amt"}, suggestions)

	assert.Empty(t, SuggestClosest("zzzzzzzz", candidates, 3))
}

func TestCatalog_SeenTablesConstraintDualDialect(t *testing.T) {
	singleSchemaCatalog := buildTestCatalog()

	multiSchemaCatalog := NewStaticCatalog().
		AddTable("sales", "orders", []string{"id", "amount"}).
		AddTable("archive", "orders", []string{"id", "amount"}).
		AddTable("sales", "customers", []string{"id", "name"})

	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			// 空 seenTables 拦截未检索物理表
			emptySeen := NewSeenTableSet()
			res := CheckCatalog(dialect, "SELECT id FROM orders", singleSchemaCatalog, emptySeen)
			assert.False(t, res.Valid())
			require.NotEmpty(t, res.Problems)
			assert.Contains(t, res.Problems[0], "Not in view: orders")

			// 已见 orders 但未见 customers
			partialSeen := NewSeenTableSet("public.orders")
			res = CheckCatalog(dialect, "SELECT o.id FROM orders o JOIN customers c ON c.id = o.customer_id", singleSchemaCatalog, partialSeen)
			assert.False(t, res.Valid())
			require.NotEmpty(t, res.Problems)
			assert.Contains(t, res.Problems[0], "Not in view: customers")

			// CTE 名称不触发 Not in view，其依赖的物理表 orders 已在 seenTables 中则放行
			res = CheckCatalog(dialect, "WITH o_cte AS (SELECT id FROM orders) SELECT id FROM o_cte", singleSchemaCatalog, partialSeen)
			assert.True(t, res.Valid(), "problems=%v", res.Problems)

			// 多 Schema 同名表歧义拦截与限定 Schema 放行
			salesSeen := NewSeenTableSet("sales.orders")

			okRes := CheckCatalog(dialect, "SELECT id FROM sales.orders", multiSchemaCatalog, salesSeen)
			assert.True(t, okRes.Valid(), "problems=%v", okRes.Problems)

			archiveRes := CheckCatalog(dialect, "SELECT id FROM archive.orders", multiSchemaCatalog, salesSeen)
			assert.False(t, archiveRes.Valid())
			require.NotEmpty(t, archiveRes.Problems)
			assert.Contains(t, archiveRes.Problems[0], "Not in view: archive.orders")

			ambigRes := CheckCatalog(dialect, "SELECT id FROM orders", multiSchemaCatalog, salesSeen)
			assert.False(t, ambigRes.Valid())
			require.NotEmpty(t, ambigRes.Problems)
			assert.Contains(t, ambigRes.Problems[0], "Ambiguous table: orders exists in archive, sales. Name its schema.")
		})
	}
}

func TestCatalog_ReadOnlyGateRunsFirst(t *testing.T) {
	catalog := buildTestCatalog()
	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		res := CheckCatalog(dialect, "DELETE FROM orders WHERE id = 1", catalog, NewSeenTableSet("orders"))
		assert.False(t, res.Valid())
		require.NotEmpty(t, res.Problems)
		assert.Contains(t, res.Problems[0], "Only read queries")
	}
}

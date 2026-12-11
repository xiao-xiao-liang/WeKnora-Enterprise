package sqlguard

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadOnly_Postgres(t *testing.T) {
	t.Run("allowed_queries", func(t *testing.T) {
		allowed := []struct {
			name string
			sql  string
		}{
			{
				name: "simple_select",
				sql:  "SELECT id, name FROM public.users WHERE status = 'active' LIMIT 10",
			},
			{
				name: "cte_and_window_and_join",
				sql: `
					WITH monthly AS (
						SELECT
							o.customer_id,
							SUM(oi.amount) AS total_amt
						FROM orders o
						JOIN order_items oi ON oi.order_id = o.id
						WHERE o.created_at >= '2026-01-01'
						GROUP BY o.customer_id
						HAVING SUM(oi.amount) > 100
					)
					SELECT
						c.name,
						m.total_amt,
						RANK() OVER (ORDER BY m.total_amt DESC) AS rnk
					FROM monthly m
					LEFT JOIN customers c USING (customer_id)
					ORDER BY rnk
					LIMIT 20
				`,
			},
			{
				name: "recursive_cte_and_set_ops",
				sql: `
					WITH RECURSIVE tree AS (
						SELECT id, parent_id FROM org WHERE parent_id IS NULL
						UNION ALL
						SELECT o.id, o.parent_id FROM org o JOIN tree t ON o.parent_id = t.id
					)
					SELECT id FROM tree
					EXCEPT
					SELECT id FROM blocked_org
				`,
			},
			{
				name: "whitelisted_pg_functions",
				sql:  "SELECT pg_typeof(id), pg_column_size(name), pg_size_pretty(1024) FROM users",
			},
		}

		for _, tc := range allowed {
			t.Run(tc.name, func(t *testing.T) {
				res := CheckReadOnly(DialectPostgres, tc.sql)
				require.True(t, res.Valid(), "expected valid, problems=%v", res.Problems)
				assert.Empty(t, res.Problems)
				assert.NotNil(t, res.Query)
			})
		}
	})

	t.Run("blocked_queries", func(t *testing.T) {
		blocked := []struct {
			name        string
			sql         string
			wantContain string
		}{
			{
				name:        "empty_sql",
				sql:         "   ",
				wantContain: "empty",
			},
			{
				name:        "comment_only",
				sql:         "-- just a comment",
				wantContain: "exactly one",
			},
			{
				name:        "parse_error",
				sql:         "SELECT * FROM WHERE",
				wantContain: "does not parse",
			},
			{
				name:        "stacked_drop",
				sql:         "SELECT 1; DROP TABLE users",
				wantContain: "exactly one",
			},
			{
				name:        "stacked_select",
				sql:         "SELECT 1; SELECT 2",
				wantContain: "exactly one",
			},
			{
				name:        "insert_root",
				sql:         "INSERT INTO users(id) VALUES (1)",
				wantContain: "Only read queries",
			},
			{
				name:        "update_root",
				sql:         "UPDATE users SET name = 'x' WHERE id = 1",
				wantContain: "Only read queries",
			},
			{
				name:        "delete_root",
				sql:         "DELETE FROM users WHERE id = 1",
				wantContain: "Only read queries",
			},
			{
				name:        "merge_root",
				sql:         "MERGE INTO target t USING src s ON t.id = s.id WHEN MATCHED THEN DELETE",
				wantContain: "Only read queries",
			},
			{
				name:        "create_table",
				sql:         "CREATE TABLE evil(id int)",
				wantContain: "Only read queries",
			},
			{
				name:        "drop_table",
				sql:         "DROP TABLE users",
				wantContain: "Only read queries",
			},
			{
				name:        "alter_table",
				sql:         "ALTER TABLE users ADD COLUMN x int",
				wantContain: "Only read queries",
			},
			{
				name:        "truncate_table",
				sql:         "TRUNCATE TABLE users",
				wantContain: "Only read queries",
			},
			{
				name:        "copy_cmd",
				sql:         "COPY users TO '/tmp/u.csv'",
				wantContain: "Only read queries",
			},
			{
				name:        "call_proc",
				sql:         "CALL do_something()",
				wantContain: "Only read queries",
			},
			{
				name:        "do_block",
				sql:         "DO $$ BEGIN PERFORM 1; END $$",
				wantContain: "Only read queries",
			},
			{
				name:        "lock_table",
				sql:         "LOCK TABLE users IN ACCESS EXCLUSIVE MODE",
				wantContain: "Only read queries",
			},
			{
				name:        "cte_delete",
				sql:         "WITH d AS (DELETE FROM orders WHERE id = 1 RETURNING *) SELECT * FROM d",
				wantContain: "DELETE",
			},
			{
				name:        "cte_insert",
				sql:         "WITH ins AS (INSERT INTO orders(id) VALUES (1) RETURNING id) SELECT * FROM ins",
				wantContain: "INSERT",
			},
			{
				name:        "cte_update",
				sql:         "WITH upd AS (UPDATE orders SET status = 'X' RETURNING id) SELECT * FROM upd",
				wantContain: "UPDATE",
			},
			{
				name:        "select_into",
				sql:         "SELECT id, name INTO new_users FROM users",
				wantContain: "SELECT INTO",
			},
			{
				name:        "for_update",
				sql:         "SELECT * FROM orders WHERE id = 1 FOR UPDATE",
				wantContain: "FOR UPDATE",
			},
			{
				name:        "for_share",
				sql:         "SELECT * FROM orders WHERE id = 1 FOR SHARE",
				wantContain: "FOR SHARE",
			},
			{
				name:        "subquery_for_update",
				sql:         "SELECT * FROM (SELECT id FROM orders FOR UPDATE) sub",
				wantContain: "FOR UPDATE",
			},
			{
				name:        "fn_nextval",
				sql:         "SELECT nextval('orders_id_seq')",
				wantContain: "function nextval()",
			},
			{
				name:        "fn_setval",
				sql:         "SELECT setval('orders_id_seq', 100)",
				wantContain: "function setval()",
			},
			{
				name:        "fn_currval",
				sql:         "SELECT currval('orders_id_seq')",
				wantContain: "function currval()",
			},
			{
				name:        "fn_lastval",
				sql:         "SELECT lastval()",
				wantContain: "function lastval()",
			},
			{
				name:        "fn_set_config",
				sql:         "SELECT set_config('search_path', 'public', false)",
				wantContain: "function set_config()",
			},
			{
				name:        "fn_query_to_xml",
				sql:         "SELECT query_to_xml('DELETE FROM users', false, true, '')",
				wantContain: "function query_to_xml()",
			},
			{
				name:        "fn_cursor_to_xml",
				sql:         "SELECT cursor_to_xml('cur', 10, false, true, '')",
				wantContain: "function cursor_to_xml()",
			},
			{
				name:        "fn_dblink",
				sql:         "SELECT * FROM dblink('host=127.0.0.1', 'SELECT 1') AS t(a int)",
				wantContain: "function dblink()",
			},
			{
				name:        "fn_lo_import",
				sql:         "SELECT lo_import('/etc/passwd')",
				wantContain: "function lo_import()",
			},
			{
				name:        "fn_pg_read_file_schema_qualified",
				sql:         "SELECT pg_catalog.pg_read_file('/etc/passwd')",
				wantContain: "function pg_read_file()",
			},
			{
				name:        "fn_pg_advisory_lock",
				sql:         "SELECT pg_advisory_lock(1)",
				wantContain: "function pg_advisory_lock()",
			},
			{
				name:        "fn_pg_sleep",
				sql:         "SELECT 1 FROM users WHERE pg_sleep(5) IS NOT NULL",
				wantContain: "function pg_sleep()",
			},
		}

		for _, tc := range blocked {
			t.Run(tc.name, func(t *testing.T) {
				res := CheckReadOnly(DialectPostgres, tc.sql)
				assert.False(t, res.Valid(), "expected blocked for %s", tc.sql)
				require.NotEmpty(t, res.Problems)
				assert.Contains(t, res.Problems[0], tc.wantContain)
			})
		}
	})
}

func TestReadOnly_MySQL(t *testing.T) {
	t.Run("allowed_queries", func(t *testing.T) {
		allowed := []struct {
			name string
			sql  string
		}{
			{
				name: "simple_select",
				sql:  "SELECT id, name FROM `orders` WHERE status = 'PAID' LIMIT 10",
			},
			{
				name: "cte_and_window_and_join",
				sql: `
					WITH monthly AS (
						SELECT
							o.customer_id,
							SUM(oi.amount) AS total_amt
						FROM orders o
						INNER JOIN order_items oi ON oi.order_id = o.id
						WHERE o.created_at >= '2026-01-01'
						GROUP BY o.customer_id
						HAVING SUM(oi.amount) > 100
					)
					SELECT
						c.name,
						m.total_amt,
						SUM(m.total_amt) OVER (PARTITION BY m.customer_id ORDER BY m.total_amt) AS running_sum
					FROM monthly m
					LEFT JOIN customers c USING (customer_id)
					ORDER BY m.total_amt DESC
					LIMIT 20 OFFSET 0
				`,
			},
			{
				name: "recursive_cte_and_union",
				sql: `
					WITH RECURSIVE tree AS (
						SELECT id, parent_id FROM org WHERE parent_id IS NULL
						UNION ALL
						SELECT o.id, o.parent_id FROM org o JOIN tree t ON o.parent_id = t.id
					)
					SELECT id FROM tree
					EXCEPT
					SELECT id FROM blocked_org
				`,
			},
		}

		for _, tc := range allowed {
			t.Run(tc.name, func(t *testing.T) {
				res := CheckReadOnly(DialectMySQL, tc.sql)
				require.True(t, res.Valid(), "expected valid, problems=%v", res.Problems)
				assert.Empty(t, res.Problems)
				assert.NotNil(t, res.Query)
			})
		}
	})

	t.Run("blocked_queries", func(t *testing.T) {
		blocked := []struct {
			name        string
			sql         string
			wantContain string
		}{
			{
				name:        "empty_sql",
				sql:         " ",
				wantContain: "empty",
			},
			{
				name:        "comment_only",
				sql:         "/* only comment */",
				wantContain: "exactly one",
			},
			{
				name:        "parse_error",
				sql:         "SELECT * FROM WHERE",
				wantContain: "does not parse",
			},
			{
				name:        "stacked_drop",
				sql:         "SELECT 1; DROP TABLE users",
				wantContain: "exactly one",
			},
			{
				name:        "stacked_select",
				sql:         "SELECT 1; SELECT 2",
				wantContain: "exactly one",
			},
			{
				name:        "insert_root",
				sql:         "INSERT INTO users(id) VALUES (1)",
				wantContain: "Only read queries",
			},
			{
				name:        "replace_root",
				sql:         "REPLACE INTO users(id) VALUES (1)",
				wantContain: "Only read queries",
			},
			{
				name:        "update_root",
				sql:         "UPDATE users SET name = 'x' WHERE id = 1",
				wantContain: "Only read queries",
			},
			{
				name:        "delete_root",
				sql:         "DELETE FROM users WHERE id = 1",
				wantContain: "Only read queries",
			},
			{
				name:        "create_table",
				sql:         "CREATE TABLE evil(id INT)",
				wantContain: "Only read queries",
			},
			{
				name:        "drop_table",
				sql:         "DROP TABLE users",
				wantContain: "Only read queries",
			},
			{
				name:        "alter_table",
				sql:         "ALTER TABLE users ADD COLUMN x INT",
				wantContain: "Only read queries",
			},
			{
				name:        "truncate_table",
				sql:         "TRUNCATE TABLE users",
				wantContain: "Only read queries",
			},
			{
				name:        "call_proc",
				sql:         "CALL dangerous_proc()",
				wantContain: "Only read queries",
			},
			{
				name:        "set_var",
				sql:         "SET @x = 1",
				wantContain: "Only read queries",
			},
			{
				name:        "lock_tables",
				sql:         "LOCK TABLES users WRITE",
				wantContain: "Only read queries",
			},
			{
				name:        "for_update",
				sql:         "SELECT * FROM orders WHERE id = 1 FOR UPDATE",
				wantContain: "FOR UPDATE",
			},
			{
				name:        "for_share",
				sql:         "SELECT * FROM orders WHERE id = 1 FOR SHARE",
				wantContain: "FOR SHARE",
			},
			{
				name:        "lock_in_share_mode",
				sql:         "SELECT * FROM orders WHERE id = 1 LOCK IN SHARE MODE",
				wantContain: "FOR SHARE",
			},
			{
				name:        "subquery_for_update",
				sql:         "SELECT * FROM (SELECT id FROM orders FOR UPDATE) sub",
				wantContain: "FOR UPDATE",
			},
			{
				name:        "into_outfile",
				sql:         "SELECT id, name FROM users INTO OUTFILE '/tmp/users.csv'",
				wantContain: "INTO OUTFILE",
			},
			{
				name:        "into_dumpfile",
				sql:         "SELECT payload FROM files INTO DUMPFILE '/tmp/x.bin'",
				wantContain: "does not parse",
			},
			{
				name:        "select_into_var",
				sql:         "SELECT id INTO @uid FROM users LIMIT 1",
				wantContain: "does not parse",
			},
			{
				name:        "fn_load_file",
				sql:         "SELECT LOAD_FILE('/etc/passwd')",
				wantContain: "function load_file()",
			},
			{
				name:        "fn_sleep_in_where",
				sql:         "SELECT id FROM users WHERE SLEEP(5) = 0",
				wantContain: "function sleep()",
			},
			{
				name:        "fn_benchmark_in_cte",
				sql:         "WITH x AS (SELECT BENCHMARK(100000, MD5('a')) AS b) SELECT * FROM x",
				wantContain: "function benchmark()",
			},
			{
				name:        "fn_get_lock",
				sql:         "SELECT GET_LOCK('my_lock', 1)",
				wantContain: "function get_lock()",
			},
			{
				name:        "fn_release_lock",
				sql:         "SELECT RELEASE_LOCK('my_lock')",
				wantContain: "function release_lock()",
			},
			{
				name:        "fn_is_free_lock",
				sql:         "SELECT IS_FREE_LOCK('my_lock')",
				wantContain: "function is_free_lock()",
			},
		}

		for _, tc := range blocked {
			t.Run(tc.name, func(t *testing.T) {
				res := CheckReadOnly(DialectMySQL, tc.sql)
				assert.False(t, res.Valid(), "expected blocked for %s", tc.sql)
				require.NotEmpty(t, res.Problems)
				assert.Contains(t, res.Problems[0], tc.wantContain)
			})
		}
	})
}

func TestReadOnly_DualParserIRExtraction(t *testing.T) {
	sql := `
		WITH paid_orders AS (
			SELECT id, customer_id, amount
			FROM orders
			WHERE status = 'PAID'
		)
		SELECT
			c.name AS customer_name,
			SUM(po.amount) AS total_spent,
			COUNT(*) AS order_count
		FROM paid_orders po
		JOIN customers c ON c.id = po.customer_id
		WHERE c.country = 'CN'
		GROUP BY 1
		HAVING SUM(po.amount) > 500
		LIMIT 10
	`

	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			res := CheckReadOnly(dialect, sql)
			require.True(t, res.Valid(), "problems=%v", res.Problems)
			q := res.Query
			require.NotNil(t, q)
			require.NotNil(t, q.RootScope)

			assert.Equal(t, StatementSelect, q.RootKind)
			assert.Equal(t, 1, q.StatementCount)
			assert.True(t, q.RootScope.HasWhere)
			assert.True(t, q.RootScope.HasHaving)
			assert.True(t, q.RootScope.HasLimit)

			require.Len(t, q.RootScope.CTEs, 1)
			assert.Equal(t, "paid_orders", q.RootScope.CTEs[0].Name)
			require.NotNil(t, q.RootScope.CTEs[0].Scope)

			require.Len(t, q.RootScope.FromTables, 1)
			assert.True(t, q.RootScope.FromTables[0].IsCTE)
			assert.Equal(t, "po", q.RootScope.FromTables[0].EffectiveName())

			require.Len(t, q.RootScope.Joins, 1)
			assert.Equal(t, JoinInner, q.RootScope.Joins[0].JoinType)
			assert.Equal(t, "customers", q.RootScope.Joins[0].Right.Name)
			assert.True(t, q.RootScope.Joins[0].Right.IsPhysical())
			require.NotEmpty(t, q.RootScope.Joins[0].OnPredicates)

			require.Len(t, q.RootScope.WherePredicates, 1)
			assert.Equal(t, OpEq, q.RootScope.WherePredicates[0].Op)

			require.Len(t, q.RootScope.GroupBy, 1)
			assert.Equal(t, 1, q.RootScope.GroupBy[0].Position)

			require.Len(t, q.RootScope.HavingPredicates, 1)
			assert.Equal(t, OpGt, q.RootScope.HavingPredicates[0].Op)

			assert.GreaterOrEqual(t, len(q.RootScope.Aggregates), 2)
			assert.Contains(t, q.RootScope.OutputAliases(), "customer_name")
			assert.Contains(t, q.RootScope.OutputAliases(), "total_spent")
			assert.Equal(t, map[string]struct{}{"paid_orders": {}}, q.AllDerivedNames())
		})
	}
}

func TestReadOnly_CheckReadOnlyQueryIR(t *testing.T) {
	assert.Equal(t, []string{"SQL is empty."}, CheckReadOnlyQuery(nil))

	res := CheckReadOnly("sqlite", "SELECT 1")
	assert.False(t, res.Valid())
	require.NotEmpty(t, res.Problems)
	assert.Contains(t, res.Problems[0], "unsupported sql dialect")

	// Synthetic IR without touching any parser
	synthetic := &ParsedQuery{
		Dialect:        DialectPostgres,
		StatementCount: 1,
		RootKind:       StatementSelect,
		WriteOrLockNodes: []WriteOrLockNode{
			{Kind: LockForUpdate, Detail: "FOR UPDATE"},
		},
		FuncCalls: []FuncCall{
			{Name: "pg_sleep"},
			{Name: "pg_typeof"}, // whitelisted
		},
	}
	problems := CheckReadOnlyQuery(synthetic)
	assert.Equal(t, []string{
		"Not allowed in a read query: FOR UPDATE",
		"Not allowed in a read query: function pg_sleep()",
	}, problems)
}

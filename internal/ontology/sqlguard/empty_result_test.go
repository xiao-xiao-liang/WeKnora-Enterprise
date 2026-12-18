package sqlguard

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockProbeHandler func(query string) (*connector.QueryResult, error)

type mockReadOnlyExecutor struct {
	dialect string
	queries []string
	handler mockProbeHandler
}

func (m *mockReadOnlyExecutor) Dialect() string {
	return m.dialect
}

func (m *mockReadOnlyExecutor) ExecuteReadOnly(_ context.Context, query string, _ time.Duration, _ int) (*connector.QueryResult, error) {
	m.queries = append(m.queries, query)
	if m.handler != nil {
		return m.handler(query)
	}
	return &connector.QueryResult{Columns: []string{"ok"}, Rows: nil, RowCount: 0}, nil
}

func emptyQueryResult(cols ...string) *connector.QueryResult {
	return &connector.QueryResult{Columns: cols, Rows: nil, RowCount: 0}
}

func TestEmptyResult_ZeroRowsEqualityCaseInsensitiveMatchDualDialect(t *testing.T) {
	catalog := buildTestCatalog()

	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			tracker := NewEmptyResultTracker()
			exec := &mockReadOnlyExecutor{
				dialect: string(dialect),
				handler: func(q string) (*connector.QueryResult, error) {
					if strings.HasPrefix(q, "SELECT 1 ") {
						return emptyQueryResult("1"), nil
					}
					if strings.Contains(q, "LOWER(TRIM(CAST(") {
						return &connector.QueryResult{
							Columns:  []string{"value"},
							Rows:     []map[string]any{{"value": "PAID"}},
							RowCount: 1,
						}, nil
					}
					return emptyQueryResult("value"), nil
				},
			}

			sql := "SELECT id FROM orders WHERE status = 'paid'"
			query, err := Parse(dialect, sql)
			require.NoError(t, err)
			res := emptyQueryResult("id")

			msg := tracker.ProbeAndCheck(context.Background(), "db-1", query, res, catalog, exec, false)
			require.NotEmpty(t, msg)
			assert.Contains(t, msg, "matches no row of orders on its own")
			assert.Contains(t, msg, "Stored values equal to it as text, ignoring case: 'PAID'.")
			assert.Len(t, exec.queries, 2)

			if dialect == DialectPostgres {
				assert.Contains(t, exec.queries[1], "CAST(status AS TEXT)")
			} else {
				assert.Contains(t, exec.queries[1], "CAST(`status` AS CHAR)")
			}

			// 暂存结果可被二次提交复用
			assert.Same(t, res, tracker.HeldResult("db-1", query))

			// 同一规范化 SQL 二次提交直接放行，不再发起探针
			reformatted, err := Parse(dialect, "  SELECT id\n  FROM orders\n  WHERE status = 'paid' ; ")
			require.NoError(t, err)
			msg2 := tracker.ProbeAndCheck(context.Background(), "db-1", reformatted, res, catalog, exec, false)
			assert.Empty(t, msg2)
			assert.Len(t, exec.queries, 2)
		})
	}
}

func TestEmptyResult_ZeroRowsSampleTop10AndTypeMismatchNote(t *testing.T) {
	catalog := buildTestCatalog()
	tracker := NewEmptyResultTracker()

	exec := &mockReadOnlyExecutor{
		dialect: string(DialectPostgres),
		handler: func(q string) (*connector.QueryResult, error) {
			if strings.HasPrefix(q, "SELECT 1 ") {
				return emptyQueryResult("1"), nil
			}
			if strings.Contains(q, "LOWER(TRIM(CAST(") {
				return emptyQueryResult("value"), nil
			}
			if strings.Contains(q, "ORDER BY COUNT(*) DESC") {
				return &connector.QueryResult{
					Columns: []string{"value"},
					Rows: []map[string]any{
						{"value": int64(1)},
						{"value": int64(2)},
						{"value": int64(3)},
					},
					RowCount: 3,
				}, nil
			}
			return emptyQueryResult("value"), nil
		},
	}

	query, err := Parse(DialectPostgres, "SELECT id FROM orders WHERE customer_id = '99'")
	require.NoError(t, err)

	msg := tracker.ProbeAndCheck(context.Background(), "db-1", query, emptyQueryResult("id"), catalog, exec, false)
	require.NotEmpty(t, msg)
	assert.Contains(t, msg, "Stored values: 1, 2, 3.")
	assert.Contains(t, msg, "They are stored as numbers: compare without quotes.")
	assert.Len(t, exec.queries, 3)
}

func TestEmptyResult_AllAggregateNullAndZeroCount(t *testing.T) {
	catalog := buildTestCatalog()

	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			tracker := NewEmptyResultTracker()
			exec := &mockReadOnlyExecutor{
				dialect: string(dialect),
				handler: func(q string) (*connector.QueryResult, error) {
					if strings.HasPrefix(q, "SELECT 1 ") {
						return emptyQueryResult("1"), nil
					}
					if strings.Contains(q, "LOWER(TRIM(CAST(") {
						return emptyQueryResult("value"), nil
					}
					return &connector.QueryResult{
						Columns: []string{"value"},
						Rows: []map[string]any{
							{"value": "PAID"},
							{"value": "CANCELLED"},
						},
						RowCount: 2,
					}, nil
				},
			}

			query, err := Parse(dialect, "SELECT COUNT(*) AS cnt, SUM(total_amount) AS total FROM orders WHERE status = 'NOPE'")
			require.NoError(t, err)

			// 无 GROUP BY 的全聚合查询返回 1 行且为 COUNT=0 + SUM=NULL -> 触发探针
			zeroAggRes := &connector.QueryResult{
				Columns:  []string{"cnt", "total"},
				Rows:     []map[string]any{{"cnt": int64(0), "total": nil}},
				RowCount: 1,
			}
			msg := tracker.ProbeAndCheck(context.Background(), "db-1", query, zeroAggRes, catalog, exec, false)
			require.NotEmpty(t, msg)
			assert.Contains(t, msg, "returned only NULL or a zero count")
			assert.Contains(t, msg, "'PAID', 'CANCELLED'")

			// 非零结果不触发探针
			nonZeroRes := &connector.QueryResult{
				Columns:  []string{"cnt", "total"},
				Rows:     []map[string]any{{"cnt": int64(3), "total": 120.5}},
				RowCount: 1,
			}
			assert.Empty(t, tracker.ProbeAndCheck(context.Background(), "db-1", query, nonZeroRes, catalog, exec, false))

			// 非 COUNT 的 SUM 返回 0 可能是真实数据求和，不触发全聚合空探针
			sumQuery, err := Parse(dialect, "SELECT SUM(total_amount) AS total FROM orders WHERE status = 'PAID'")
			require.NoError(t, err)
			sumZeroRes := &connector.QueryResult{
				Columns:  []string{"total"},
				Rows:     []map[string]any{{"total": int64(0)}},
				RowCount: 1,
			}
			assert.Empty(t, tracker.ProbeAndCheck(context.Background(), "db-1", sumQuery, sumZeroRes, catalog, exec, false))
		})
	}
}

func TestEmptyResult_RangeProbeMinMax(t *testing.T) {
	catalog := buildTestCatalog()
	tracker := NewEmptyResultTracker()

	exec := &mockReadOnlyExecutor{
		dialect: string(DialectMySQL),
		handler: func(q string) (*connector.QueryResult, error) {
			if strings.HasPrefix(q, "SELECT 1 ") {
				return emptyQueryResult("1"), nil
			}
			if strings.Contains(q, "MIN(") && strings.Contains(q, "MAX(") {
				return &connector.QueryResult{
					Columns:  []string{"low", "high"},
					Rows:     []map[string]any{{"low": "2024-01-01", "high": "2025-12-31"}},
					RowCount: 1,
				}, nil
			}
			return emptyQueryResult("value"), nil
		},
	}

	query, err := Parse(DialectMySQL, "SELECT id FROM orders WHERE order_date >= '2099-01-01'")
	require.NoError(t, err)

	msg := tracker.ProbeAndCheck(context.Background(), "db-1", query, emptyQueryResult("id"), catalog, exec, false)
	require.NotEmpty(t, msg)
	assert.Contains(t, msg, "Stored range: '2024-01-01' to '2025-12-31'.")
	assert.Len(t, exec.queries, 2)
}

func TestEmptyResult_AllSingleFiltersMatchRowsAllowed(t *testing.T) {
	catalog := buildTestCatalog()
	tracker := NewEmptyResultTracker()

	exec := &mockReadOnlyExecutor{
		dialect: string(DialectPostgres),
		handler: func(q string) (*connector.QueryResult, error) {
			// 所有单条件探针都匹配到行，说明是组合交集为空
			return &connector.QueryResult{
				Columns:  []string{"1"},
				Rows:     []map[string]any{{"1": int64(1)}},
				RowCount: 1,
			}, nil
		},
	}

	query, err := Parse(DialectPostgres, "SELECT id FROM orders WHERE status = 'PAID' AND total_amount > 10000")
	require.NoError(t, err)

	msg := tracker.ProbeAndCheck(context.Background(), "db-1", query, emptyQueryResult("id"), catalog, exec, false)
	assert.Empty(t, msg)
	assert.Len(t, exec.queries, 2)
	assert.True(t, tracker.WasProbed(query))
	assert.Nil(t, tracker.HeldResult("db-1", query))

	// 放行后的同一规范化 SQL 再次提交不得重复发起探针
	reformatted, err := Parse(DialectPostgres, "  SELECT id\n  FROM orders\n  WHERE status = 'PAID' AND total_amount > 10000 ; ")
	require.NoError(t, err)
	msg2 := tracker.ProbeAndCheck(context.Background(), "db-1", reformatted, emptyQueryResult("id"), catalog, exec, false)
	assert.Empty(t, msg2)
	assert.Len(t, exec.queries, 2)
}

func TestEmptyResult_ExclusionsAndLimits(t *testing.T) {
	catalog := buildTestCatalog()

	t.Run("last_attempt_and_no_where_skip_probes", func(t *testing.T) {
		tracker := NewEmptyResultTracker()
		exec := &mockReadOnlyExecutor{dialect: string(DialectPostgres)}

		qWhere, err := Parse(DialectPostgres, "SELECT id FROM orders WHERE status = 'NOPE'")
		require.NoError(t, err)
		assert.Empty(t, tracker.ProbeAndCheck(context.Background(), "db-1", qWhere, emptyQueryResult("id"), catalog, exec, true))
		assert.Empty(t, exec.queries)

		qNoWhere, err := Parse(DialectPostgres, "SELECT id FROM orders")
		require.NoError(t, err)
		assert.Empty(t, tracker.ProbeAndCheck(context.Background(), "db-1", qNoWhere, emptyQueryResult("id"), catalog, exec, false))
		assert.Empty(t, exec.queries)
	})

	t.Run("negated_aggregate_and_subquery_filters_excluded", func(t *testing.T) {
		query, err := Parse(DialectPostgres, `
			SELECT o.customer_id
			FROM orders o
			WHERE o.status != 'PAID'
				AND NOT (o.total_amount > 10)
				AND o.customer_id IN (SELECT id FROM customers)
			GROUP BY o.customer_id
			HAVING SUM(o.total_amount) > 500
		`)
		require.NoError(t, err)
		filters := ExtractLiteralFilters(query, catalog)
		// 仅 HAVING SUM(...) > 500 会被提取，但其 Table 必须为 nil（包含聚合不能单表探针）
		require.Len(t, filters, 1)
		assert.Nil(t, filters[0].Table)
	})

	t.Run("cap_at_4_filters_and_grouped_scalar_note", func(t *testing.T) {
		tracker := NewEmptyResultTracker()
		exec := &mockReadOnlyExecutor{
			dialect: string(DialectPostgres),
			handler: func(q string) (*connector.QueryResult, error) {
				return emptyQueryResult("value"), nil
			},
		}

		query, err := Parse(DialectPostgres, `
			SELECT COUNT(*) AS cnt
			FROM orders o
			WHERE o.status = 'X'
				AND o.customer_id = 1
				AND o.total_amount > 100
				AND o.order_date >= '2025-01-01'
				AND o.id > 5
			GROUP BY o.status
		`)
		require.NoError(t, err)

		msg := tracker.ProbeAndCheck(context.Background(), "db-1", query, emptyQueryResult("cnt"), catalog, exec, false)
		require.NotEmpty(t, msg)
		assert.Contains(t, msg, "- Not checked:")
		assert.Contains(t, msg, "It groups by o.status but returns only aggregates")
		assert.Contains(t, msg, "SELECT COUNT(*) FROM (<this query>) AS g")
	})
}

func TestEmptyResult_SkipsProtectedPIIFilterProbesDualDialect(t *testing.T) {
	cat := NewStaticCatalog().
		AddTable("public", "users", []string{"id", "status", "phone", "secret_key"})
	policies := NewStaticPIIPolicies().
		Add("public", "users", "phone", "phone", "mask").
		Add("public", "users", "secret_key", "secret", "block")

	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			t.Run("only_pii_filter_executes_zero_probes", func(t *testing.T) {
				tracker := NewEmptyResultTracker()
				exec := &mockReadOnlyExecutor{
					dialect: string(dialect),
					handler: func(q string) (*connector.QueryResult, error) {
						t.Fatalf("unexpected probe SQL executed on PII column: %s", q)
						return nil, nil
					},
				}

				for _, col := range []string{"phone", "secret_key"} {
					sql := "SELECT id FROM users WHERE " + col + " = '13800000000'"
					query, err := Parse(dialect, sql)
					require.NoError(t, err)

					msg := tracker.ProbeAndCheckWithOptions(
						context.Background(),
						"db-1",
						query,
						emptyQueryResult("id"),
						cat,
						exec,
						false,
						EmptyResultOptions{PIIPolicies: policies},
					)
					assert.Empty(t, msg)
					assert.Empty(t, exec.queries)
				}
			})

			t.Run("mixed_filters_only_probe_non_pii_column", func(t *testing.T) {
				tracker := NewEmptyResultTracker()
				exec := &mockReadOnlyExecutor{
					dialect: string(dialect),
					handler: func(q string) (*connector.QueryResult, error) {
						if strings.HasPrefix(q, "SELECT 1 ") {
							return emptyQueryResult("1"), nil
						}
						if strings.Contains(q, "LOWER(TRIM(CAST(") {
							return &connector.QueryResult{
								Columns:  []string{"value"},
								Rows:     []map[string]any{{"value": "ACTIVE"}},
								RowCount: 1,
							}, nil
						}
						return emptyQueryResult("value"), nil
					},
				}

				query, err := Parse(dialect, "SELECT id FROM users WHERE status = 'active' AND phone = '13800000000'")
				require.NoError(t, err)

				msg := tracker.ProbeAndCheckWithOptions(
					context.Background(),
					"db-1",
					query,
					emptyQueryResult("id"),
					cat,
					exec,
					false,
					EmptyResultOptions{PIIPolicies: policies},
				)
				require.NotEmpty(t, msg)
				assert.Contains(t, msg, "status")
				assert.Contains(t, msg, "ACTIVE")
				assert.NotContains(t, msg, "phone")
				assert.Len(t, exec.queries, 2)
				for _, q := range exec.queries {
					assert.NotContains(t, strings.ToLower(q), "phone")
				}
			})
		})
	}
}

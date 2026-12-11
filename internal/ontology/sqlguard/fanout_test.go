package sqlguard

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func float64Ptr(v float64) *float64 {
	return &v
}

func buildFanoutFixture() (Catalog, *StaticKeyProfiles) {
	catalog := NewStaticCatalog().
		AddTable("public", "suppliers", []string{"id", "name", "rate", "default_seq"}).
		AddTable("public", "asn", []string{"id", "supplier_id", "seq_no", "qty", "status"}).
		AddTable("public", "asn_composite", []string{"supplier_id", "seq_no", "qty"}).
		AddTable("public", "unprofiled_notes", []string{"id", "supplier_id", "note"})

	profiles := NewStaticKeyProfiles().
		Add("public", "suppliers", NewKeyProfile([]string{"id"}, map[string]ColumnKeyStats{
			"id":   {IsUnique: true, DistinctRatio: float64Ptr(1.0)},
			"rate": {IsUnique: false, DistinctRatio: float64Ptr(0.4)},
		})).
		Add("public", "asn", NewKeyProfile([]string{"id"}, map[string]ColumnKeyStats{
			"id":          {IsUnique: true, DistinctRatio: float64Ptr(1.0)},
			"supplier_id": {IsUnique: false, DistinctRatio: float64Ptr(0.25)},
			"seq_no":      {IsUnique: false, DistinctRatio: float64Ptr(0.3)},
			"status":      {IsUnique: false, DistinctRatio: float64Ptr(0.1)},
		})).
		Add("public", "asn_composite", NewKeyProfile([]string{"supplier_id", "seq_no"}, map[string]ColumnKeyStats{
			"supplier_id": {IsUnique: false, DistinctRatio: float64Ptr(0.25)},
			"seq_no":      {IsUnique: false, DistinctRatio: float64Ptr(0.5)},
		})).
		Add("public", "unprofiled_notes", NewKeyProfile(nil, map[string]ColumnKeyStats{
			"id": {IsUnique: true},
		}))

	return catalog, profiles
}

func TestFanout_1ToNJoinAggregationDetectedDualDialect(t *testing.T) {
	catalog, profiles := buildFanoutFixture()

	cases := []struct {
		name string
		sql  string
	}{
		{
			name: "sum_on_1_to_n_join",
			sql:  "SELECT SUM(s.rate) FROM suppliers s JOIN asn a ON a.supplier_id = s.id",
		},
		{
			name: "avg_on_1_to_n_join",
			sql:  "SELECT AVG(s.rate) FROM suppliers s JOIN asn a ON a.supplier_id = s.id",
		},
		{
			name: "count_col_on_1_to_n_join",
			sql:  "SELECT COUNT(s.id) FROM suppliers s JOIN asn a ON a.supplier_id = s.id",
		},
		{
			name: "case_branch_picks_detail_but_sums_master",
			sql:  "SELECT SUM(CASE WHEN a.qty > 0 THEN s.rate END) FROM suppliers s JOIN asn a ON a.supplier_id = s.id",
		},
		{
			name: "non_pinning_status_filter",
			sql:  "SELECT SUM(s.rate) FROM suppliers s JOIN asn a ON a.supplier_id = s.id WHERE a.status = 'OPEN'",
		},
		{
			name: "multi_value_in_filter_not_pinned",
			sql:  "SELECT SUM(s.rate) FROM suppliers s JOIN asn a ON a.supplier_id = s.id WHERE a.id IN (1, 2)",
		},
		{
			name: "range_filter_not_pinned",
			sql:  "SELECT SUM(s.rate) FROM suppliers s JOIN asn a ON a.supplier_id = s.id WHERE a.qty > 0",
		},
		{
			name: "comma_join_in_where",
			sql:  "SELECT SUM(s.rate) FROM suppliers s, asn a WHERE a.supplier_id = s.id",
		},
	}

	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					fanouts, err := CheckFanout(dialect, tc.sql, catalog, profiles.Lookup)
					require.NoError(t, err)
					require.Len(t, fanouts, 1, "expected 1 fanout for %s", tc.sql)
					assert.Equal(t, "asn", fanouts[0].Detail)
					assert.Equal(t, "a", fanouts[0].DetailAlias)
					assert.Equal(t, "supplier_id", fanouts[0].Key)
					assert.Equal(t, []string{"suppliers"}, fanouts[0].Measured)
					assert.Contains(t, fanouts[0].Describe(), "a.supplier_id")
				})
			}
		})
	}
}

func TestFanout_ExemptionsDualDialect(t *testing.T) {
	catalog, profiles := buildFanoutFixture()

	exemptSQL := []struct {
		name string
		sql  string
	}{
		{
			name: "cte_pre_aggregation",
			sql: `
				WITH asn_agg AS (
					SELECT supplier_id, SUM(qty) AS total_qty
					FROM asn
					GROUP BY supplier_id
				)
				SELECT SUM(s.rate), SUM(a.total_qty)
				FROM suppliers s
				JOIN asn_agg a ON a.supplier_id = s.id
			`,
		},
		{
			name: "derived_subquery_pre_aggregation",
			sql: `
				SELECT SUM(s.rate), SUM(a.total_qty)
				FROM suppliers s
				JOIN (
					SELECT supplier_id, SUM(qty) AS total_qty
					FROM asn
					GROUP BY supplier_id
				) a ON a.supplier_id = s.id
			`,
		},
		{
			name: "count_distinct_exempt",
			sql:  "SELECT COUNT(DISTINCT s.id) FROM suppliers s JOIN asn a ON a.supplier_id = s.id",
		},
		{
			name: "count_star_exempt",
			sql:  "SELECT COUNT(*) FROM suppliers s JOIN asn a ON a.supplier_id = s.id",
		},
		{
			name: "count_constant_exempt",
			sql:  "SELECT COUNT(1) FROM suppliers s JOIN asn a ON a.supplier_id = s.id",
		},
		{
			name: "window_function_exempt",
			sql:  "SELECT SUM(s.rate) OVER (PARTITION BY s.id) FROM suppliers s JOIN asn a ON a.supplier_id = s.id",
		},
		{
			name: "aggregating_detail_joined_to_unique_master",
			sql:  "SELECT SUM(a.qty) FROM asn a JOIN suppliers s ON s.id = a.supplier_id",
		},
		{
			name: "composite_join_exempt",
			sql:  "SELECT SUM(s.rate) FROM suppliers s JOIN asn a ON a.supplier_id = s.id AND a.seq_no = s.default_seq",
		},
		{
			name: "unprofiled_join_column_exempt",
			sql:  "SELECT SUM(s.rate) FROM suppliers s JOIN unprofiled_notes n ON n.supplier_id = s.id",
		},
	}

	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			for _, tc := range exemptSQL {
				t.Run(tc.name, func(t *testing.T) {
					fanouts, err := CheckFanout(dialect, tc.sql, catalog, profiles.Lookup)
					require.NoError(t, err)
					assert.Empty(t, fanouts, "expected no fanout for %s, got=%+v", tc.name, fanouts)
				})
			}
		})
	}
}

func TestFanout_PinningAndGroupByExemptionsDualDialect(t *testing.T) {
	catalog, profiles := buildFanoutFixture()

	pinnedSQL := []struct {
		name string
		sql  string
	}{
		{
			name: "unique_key_eq_literal",
			sql:  "SELECT SUM(s.rate) FROM suppliers s JOIN asn a ON a.supplier_id = s.id WHERE a.id = 42",
		},
		{
			name: "unique_key_single_in",
			sql:  "SELECT SUM(s.rate) FROM suppliers s JOIN asn a ON a.supplier_id = s.id WHERE a.id IN (42)",
		},
		{
			name: "composite_pk_other_part_pinned",
			sql:  "SELECT SUM(s.rate) FROM suppliers s JOIN asn_composite ac ON ac.supplier_id = s.id WHERE ac.seq_no = 1",
		},
		{
			name: "correlated_scalar_subquery_pinning",
			sql: `
				SELECT SUM(s.rate)
				FROM suppliers s
				JOIN asn a ON a.supplier_id = s.id
				WHERE a.id = (
					SELECT MAX(a2.id)
					FROM asn a2
					WHERE a2.supplier_id = a.supplier_id
				)
			`,
		},
		{
			name: "group_by_unique_key",
			sql:  "SELECT a.id, SUM(s.rate) FROM suppliers s JOIN asn a ON a.supplier_id = s.id GROUP BY a.id",
		},
		{
			name: "group_by_ordinal_referencing_unique_key",
			sql:  "SELECT a.id, SUM(s.rate) FROM suppliers s JOIN asn a ON a.supplier_id = s.id GROUP BY 1",
		},
	}

	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			for _, tc := range pinnedSQL {
				t.Run(tc.name, func(t *testing.T) {
					fanouts, err := CheckFanout(dialect, tc.sql, catalog, profiles.Lookup)
					require.NoError(t, err)
					assert.Empty(t, fanouts, "expected pinned/grouped query to pass (%s), got=%+v", tc.name, fanouts)
				})
			}
		})
	}

	// Postgres 专属 FILTER (WHERE ...) 聚合局部条件单值锁定
	pgFilterSQL := "SELECT SUM(s.rate) FILTER (WHERE a.id = 2) FROM suppliers s JOIN asn a ON a.supplier_id = s.id"
	fanouts, err := CheckFanout(DialectPostgres, pgFilterSQL, catalog, profiles.Lookup)
	require.NoError(t, err)
	assert.Empty(t, fanouts)
}

func TestFanout_TrackerOncePerNormalizedSQL(t *testing.T) {
	catalog, profiles := buildFanoutFixture()
	tracker := NewFanoutTracker()

	sql1 := "SELECT SUM(s.rate) FROM suppliers s JOIN asn a ON a.supplier_id = s.id"
	sql1Formatted := "  SELECT   SUM(s.rate)\n  FROM suppliers s\n  JOIN asn a ON a.supplier_id = s.id ; "
	sql2 := "SELECT AVG(s.rate) FROM suppliers s JOIN asn a ON a.supplier_id = s.id"

	q1, err := Parse(DialectMySQL, sql1)
	require.NoError(t, err)
	f1 := CheckFanoutQuery(q1, catalog, profiles.Lookup)
	require.Len(t, f1, 1)

	// 第一次提交拒绝
	msg1 := tracker.CheckSubmit(q1, f1, false)
	assert.NotEmpty(t, msg1)
	assert.Contains(t, msg1, "asn")
	assert.Contains(t, msg1, "supplier_id")

	// 同规范化 SQL 第二次提交放行
	q1Reformatted, err := Parse(DialectMySQL, sql1Formatted)
	require.NoError(t, err)
	msg2 := tracker.CheckSubmit(q1Reformatted, f1, false)
	assert.Empty(t, msg2)

	// 不同 SQL 仍会拦截一次
	q2, err := Parse(DialectMySQL, sql2)
	require.NoError(t, err)
	f2 := CheckFanoutQuery(q2, catalog, profiles.Lookup)
	require.Len(t, f2, 1)
	assert.NotEmpty(t, tracker.CheckSubmit(q2, f2, false))

	// lastAttempt == true 直接放行
	q3, err := Parse(DialectMySQL, "SELECT COUNT(s.id) FROM suppliers s JOIN asn a ON a.supplier_id = s.id")
	require.NoError(t, err)
	f3 := CheckFanoutQuery(q3, catalog, profiles.Lookup)
	require.Len(t, f3, 1)
	assert.Empty(t, tracker.CheckSubmit(q3, f3, true))

	// run_sql 非阻塞提示与截断
	hint := FormatFanoutHint(f1, 40)
	assert.NotEmpty(t, hint)
	assert.Equal(t, 40, len([]rune(hint)))
	assert.Empty(t, FormatFanoutHint(nil, 100))
}

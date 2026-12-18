package compiler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type stubProfileConnector struct {
	stubIngestConnector
	sampledCols      []string
	sampledLimit     int
	sampleResult     *connector.QueryResult
	sampleErr        error
	distinctCalls    []distinctProbeCall
	distinctValuesFn func(schema, table, column string, limit int, orderAsc bool) ([]any, error)
	countBatches     [][]string
	countResultFn    func(columns []string) (map[string]int64, error)
}

type distinctProbeCall struct {
	schema   string
	table    string
	column   string
	limit    int
	orderAsc bool
}

func (c *stubProfileConnector) SampleTable(_ context.Context, _ string, _ string, columns []string, limit int) (*connector.QueryResult, error) {
	c.sampledCols = append([]string(nil), columns...)
	c.sampledLimit = limit
	if c.sampleErr != nil {
		return nil, c.sampleErr
	}
	return c.sampleResult, nil
}

func (c *stubProfileConnector) ProbeDistinctValues(_ context.Context, schema, table, column string, limit int, orderAsc bool) ([]any, error) {
	c.distinctCalls = append(c.distinctCalls, distinctProbeCall{
		schema:   schema,
		table:    table,
		column:   column,
		limit:    limit,
		orderAsc: orderAsc,
	})
	if c.distinctValuesFn != nil {
		return c.distinctValuesFn(schema, table, column, limit, orderAsc)
	}
	return nil, nil
}

func (c *stubProfileConnector) CountNonNullBatch(_ context.Context, _ string, _ string, columns []string) (map[string]int64, error) {
	c.countBatches = append(c.countBatches, append([]string(nil), columns...))
	if c.countResultFn != nil {
		return c.countResultFn(columns)
	}
	out := make(map[string]int64, len(columns))
	for _, col := range columns {
		out[col] = 0
	}
	return out, nil
}

func TestDateFormat_InferFormats(t *testing.T) {
	cases := []struct {
		name     string
		dataType string
		values   []any
		want     string
	}{
		{
			name:     "ISO date",
			dataType: "varchar",
			values:   []any{"2024-03-15", "2024-03-16", nil},
			want:     "YYYY-MM-DD",
		},
		{
			name:     "slash YYYY/MM/DD",
			dataType: "text",
			values:   []any{"2024/03/15", "2024/12/01"},
			want:     "YYYY/MM/DD",
		},
		{
			name:     "compact YYMMDD",
			dataType: "varchar",
			values:   []any{"950324", "960105"},
			want:     "YYMMDD",
		},
		{
			name:     "compact YYYYMMDD",
			dataType: "integer",
			values:   []any{20240315, 20240316},
			want:     "YYYYMMDD",
		},
		{
			name:     "compact YYYYMM",
			dataType: "varchar",
			values:   []any{"202403", "202412"},
			want:     "YYYYMM",
		},
		{
			name:     "timestamp with seconds",
			dataType: "varchar",
			values:   []any{"2024-03-15 10:20:30", "2024-03-16 08:00:00"},
			want:     "YYYY-MM-DD HH:MM:SS",
		},
		{
			name:     "fractional seconds widened to widest width",
			dataType: "varchar",
			values:   []any{"2024-03-15 10:20:30.0", "2024-03-15 10:20:31.123456"},
			want:     "YYYY-MM-DD HH:MM:SS.ffffff",
		},
		{
			name:     "unambiguous DD/MM/YYYY",
			dataType: "text",
			values:   []any{"13/07/2011", "05/08/2011"},
			want:     "DD/MM/YYYY",
		},
		{
			name:     "unpadded unambiguous D/M/YY",
			dataType: "text",
			values:   []any{"13/4/20", "5/4/20"},
			want:     "D/M/YY",
		},
		{
			name:     "ambiguous DD/MM/YYYY vs MM/DD/YYYY returns empty",
			dataType: "text",
			values:   []any{"01/02/2024", "05/06/2024"},
			want:     "",
		},
		{
			name:     "mixed formats returns empty",
			dataType: "text",
			values:   []any{"2024-03-15", "2024/03/16"},
			want:     "",
		},
		{
			name:     "DATE column normalized as midnight RFC3339 collapses to YYYY-MM-DD",
			dataType: "date",
			values:   []any{"2024-03-15T00:00:00Z", "2024-03-16T00:00:00Z"},
			want:     "YYYY-MM-DD",
		},
		{
			name:     "TIMESTAMPTZ retains RFC3339 format",
			dataType: "timestamptz",
			values:   []any{"2024-03-15T00:00:00Z", "2024-03-15T12:30:00Z"},
			want:     "YYYY-MM-DDTHH:MM:SSZ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := InferDateFormatForType(tc.dataType, tc.values)
			require.Equal(t, tc.want, got)
		})
	}

	shapes := DetectMixedDateShapes([]any{"2024-03-15", "2024/03/16", "2024-03-17"})
	require.Equal(t, []string{"YYYY-MM-DD", "YYYY/MM/DD"}, shapes)
}

func TestProfileTable_UniquenessEnumsDateAndKeyProbes(t *testing.T) {
	ctx := context.Background()
	repo := newStubIngestCatalogRepo(true)

	tbl := &types.OntologyTable{
		ID:         "tbl-orders",
		TenantID:   10,
		DatabaseID: "db-1",
		SchemaID:   "sch-1",
		Name:       "orders",
		PK:         types.OntologyStringList{"id"},
	}
	cols := []*types.OntologyColumn{
		{ID: "col-id", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders", Name: "id", DataType: "bigint"},
		{ID: "col-cust", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders", Name: "customer_id", DataType: "bigint"},
		{ID: "col-status", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders", Name: "status", DataType: "varchar"},
		{ID: "col-created", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders", Name: "created_at", DataType: "timestamp"},
		{ID: "col-ymd", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders", Name: "order_date", DataType: "integer"},
		{ID: "col-payload", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders", Name: "raw_blob", DataType: "bytea"},
	}
	for _, c := range cols {
		repo.columns[c.ID] = c
	}

	// Build 20 sampled rows:
	// - id: 20 distinct => ratio 1.0, is_unique = true
	// - customer_id: 5 distinct => ratio 0.25, is_unique = false (suspected FK -> ascending distinct probe)
	// - status: 2 distinct in sample ("paid", "pending"), low-card probe adds rare "refunded"
	// - created_at: "2024-03-15 10:00:00" => format set, sample_values nil
	// - order_date (integer): 20240315 => format "YYYYMMDD", sample_values nil
	// - raw_blob (bytea): excluded from SampleTable
	rows := make([]map[string]any, 0, 20)
	for i := 0; i < 20; i++ {
		status := "paid"
		if i == 19 {
			status = "pending"
		}
		rows = append(rows, map[string]any{
			"id":          int64(100 + i),
			"customer_id": int64(1 + (i % 5)),
			"status":      status,
			"created_at":  fmt.Sprintf("2024-03-%02d 10:00:00", 1+(i%9)),
			"order_date":  20240301 + i,
		})
	}

	conn := &stubProfileConnector{
		sampleResult: &connector.QueryResult{
			Columns:  []string{"id", "customer_id", "status", "created_at", "order_date"},
			Rows:     rows,
			RowCount: len(rows),
		},
		distinctValuesFn: func(_, _, column string, _ int, orderAsc bool) ([]any, error) {
			if column == "status" && !orderAsc {
				return []any{"paid", "pending", "refunded"}, nil
			}
			if column == "id" && orderAsc {
				return []any{int64(100), int64(101), int64(102)}, nil
			}
			if column == "customer_id" && orderAsc {
				return []any{int64(1), int64(2), int64(3)}, nil
			}
			return nil, nil
		},
	}

	res, err := ProfileTable(ctx, conn, "public", tbl, cols, ProfileConfig{CatalogRepo: repo})
	require.NoError(t, err)
	require.Equal(t, 20, res.SampledRows)
	require.Equal(t, DefaultProfileSampleLimit, conn.sampledLimit)
	// LOB column raw_blob must not be requested in SampleTable.
	require.NotContains(t, conn.sampledCols, "raw_blob")
	require.True(t, res.Profiles["raw_blob"].SkippedLOB)

	// Uniqueness checks
	require.NotNil(t, cols[0].IsUnique)
	require.True(t, *cols[0].IsUnique)
	require.InDelta(t, 1.0, *cols[0].DistinctRatio, 1e-6)

	require.NotNil(t, cols[1].IsUnique)
	require.False(t, *cols[1].IsUnique)
	require.InDelta(t, 0.25, *cols[1].DistinctRatio, 1e-6)

	// Low-cardinality enum probe captured rare "refunded" in sample_values.
	var statusSamples []string
	require.NoError(t, json.Unmarshal(cols[2].SampleValues, &statusSamples))
	require.Equal(t, []string{"paid", "pending", "refunded"}, statusSamples)

	// Date columns must populate Format and keep SampleValues empty so dates don't pollute enum display.
	require.Equal(t, "YYYY-MM-DD HH:MM:SS", cols[3].Format)
	require.Nil(t, cols[3].SampleValues)
	require.Equal(t, "YYYYMMDD", cols[4].Format)
	require.Nil(t, cols[4].SampleValues)

	// Suspected PK/FK columns must store ascending distinct_values.
	var custDistinct []int64
	require.NoError(t, json.Unmarshal(cols[1].DistinctValues, &custDistinct))
	require.Equal(t, []int64{1, 2, 3}, custDistinct)

	var idDistinct []int64
	require.NoError(t, json.Unmarshal(cols[0].DistinctValues, &idDistinct))
	require.Equal(t, []int64{100, 101, 102}, idDistinct)

	// Verify CatalogRepo persisted the updates.
	require.Equal(t, "YYYYMMDD", repo.columns["col-ymd"].Format)
	require.Nil(t, repo.columns["col-ymd"].SampleValues)
	require.NotNil(t, repo.columns["col-cust"].DistinctValues)
}

func TestProfileTable_AllNullBatchedCount500(t *testing.T) {
	ctx := context.Background()
	repo := newStubIngestCatalogRepo(true)

	tbl := &types.OntologyTable{
		ID:         "tbl-wide",
		TenantID:   10,
		DatabaseID: "db-1",
		SchemaID:   "sch-1",
		Name:       "wide_table",
	}

	const totalNullCols = 505
	cols := make([]*types.OntologyColumn, 0, totalNullCols)
	row := make(map[string]any, totalNullCols)
	for i := 0; i < totalNullCols; i++ {
		name := fmt.Sprintf("col_%03d", i)
		col := &types.OntologyColumn{
			ID:           fmt.Sprintf("c-%03d", i),
			TenantID:     10,
			DatabaseID:   "db-1",
			TableID:      "tbl-wide",
			Name:         name,
			DataType:     "varchar",
			SampleValues: types.JSON(`["stale"]`),
		}
		cols = append(cols, col)
		repo.columns[col.ID] = col
		row[name] = nil
	}

	conn := &stubProfileConnector{
		sampleResult: &connector.QueryResult{
			Rows:     []map[string]any{row},
			RowCount: 1,
		},
		countResultFn: func(batch []string) (map[string]int64, error) {
			out := make(map[string]int64, len(batch))
			for _, name := range batch {
				if name == "col_504" {
					out[name] = 12 // Non-empty outside sample window
				} else {
					out[name] = 0
				}
			}
			return out, nil
		},
	}

	res, err := ProfileTable(ctx, conn, "public", tbl, cols, ProfileConfig{CatalogRepo: repo})
	require.NoError(t, err)
	require.Len(t, conn.countBatches, 2)
	require.Len(t, conn.countBatches[0], 500)
	require.Len(t, conn.countBatches[1], 5)

	require.Len(t, res.AllNullColumns, 504)
	require.True(t, res.Profiles["col_000"].AllNull)
	require.Nil(t, cols[0].SampleValues)
	require.Nil(t, repo.columns["c-000"].SampleValues)
	require.False(t, res.Profiles["col_504"].AllNull)
}

func TestProfileTable_EmptyTableAndGracefulProbeFallback(t *testing.T) {
	ctx := context.Background()
	tbl := &types.OntologyTable{
		ID:   "tbl-1",
		Name: "events",
	}
	cols := []*types.OntologyColumn{
		{ID: "c1", Name: "kind", DataType: "varchar"},
	}

	// 1. Empty table returns cleanly without errors.
	emptyConn := &stubProfileConnector{
		sampleResult: &connector.QueryResult{Rows: []map[string]any{}, RowCount: 0},
	}
	res, err := ProfileTable(ctx, emptyConn, "public", tbl, cols, ProfileConfig{})
	require.NoError(t, err)
	require.Equal(t, 0, res.SampledRows)

	// 2. ProbeDistinctValues error falls back gracefully to sample Top-5.
	fallbackConn := &stubProfileConnector{
		sampleResult: &connector.QueryResult{
			Rows: []map[string]any{
				{"kind": "click"},
				{"kind": "view"},
			},
			RowCount: 2,
		},
		distinctValuesFn: func(_, _, _ string, _ int, _ bool) ([]any, error) {
			return nil, errors.New("probe timeout")
		},
	}
	res, err = ProfileTable(ctx, fallbackConn, "public", tbl, cols, ProfileConfig{})
	require.NoError(t, err)
	require.ElementsMatch(t, []any{"click", "view"}, res.Profiles["kind"].SampleValues)
}

func TestProfileTable_CapsSampleLimitAt1000(t *testing.T) {
	ctx := context.Background()
	tbl := &types.OntologyTable{
		ID:   "tbl-1",
		Name: "events",
	}
	cols := []*types.OntologyColumn{
		{ID: "c1", Name: "kind", DataType: "varchar"},
	}

	cases := []struct {
		name      string
		requested int
		want      int
	}{
		{name: "excessive limit capped at 1000", requested: 5000, want: DefaultProfileSampleLimit},
		{name: "smaller custom limit honored", requested: 250, want: 250},
		{name: "zero defaults to 1000", requested: 0, want: DefaultProfileSampleLimit},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn := &stubProfileConnector{
				sampleResult: &connector.QueryResult{Rows: []map[string]any{}},
			}
			_, err := ProfileTable(ctx, conn, "public", tbl, cols, ProfileConfig{
				SampleLimit: tc.requested,
			})
			require.NoError(t, err)
			require.Equal(t, tc.want, conn.sampledLimit)
		})
	}
}

func TestProfileTable_PIIDetectionAndSampleScrubbing(t *testing.T) {
	ctx := context.Background()
	repo := newStubIngestCatalogRepo(true)

	tbl := &types.OntologyTable{
		ID:         "tbl-users",
		TenantID:   10,
		DatabaseID: "db-1",
		SchemaID:   "sch-1",
		Name:       "users",
		PK:         types.OntologyStringList{"id"},
	}

	cols := []*types.OntologyColumn{
		{ID: "c-id", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-users", Name: "id", DataType: "bigint"},
		{ID: "c-pwd", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-users", Name: "password_hash", DataType: "varchar(128)"},
		{ID: "c-phone", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-users", Name: "mobile", DataType: "varchar(20)"},
		{ID: "c-email", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-users", Name: "email", DataType: "varchar(128)"},
		// Certified allow must not be overwritten even if samples look like phones.
		{
			ID:           "c-cert-allow",
			TenantID:     10,
			DatabaseID:   "db-1",
			TableID:      "tbl-users",
			Name:         "hotline",
			DataType:     "varchar(32)",
			PIIType:      types.OntologyPIITypeNone,
			PIIPolicy:    types.OntologyPIIPolicyAllow,
			PIICertified: true,
		},
		// Certified block must scrub samples even if column name is generic.
		{
			ID:           "c-cert-block",
			TenantID:     10,
			DatabaseID:   "db-1",
			TableID:      "tbl-users",
			Name:         "internal_note",
			DataType:     "varchar(64)",
			PIIType:      types.OntologyPIITypeCustom,
			PIIPolicy:    types.OntologyPIIPolicyBlock,
			PIICertified: true,
			SampleValues: types.JSON(`["stale-secret"]`),
		},
		// Certified mask with empty PIIType must still fall back to custom masking without leaking plaintext.
		{
			ID:           "c-cert-mask-empty-type",
			TenantID:     10,
			DatabaseID:   "db-1",
			TableID:      "tbl-users",
			Name:         "remark_tag",
			DataType:     "varchar(64)",
			PIIType:      "",
			PIIPolicy:    types.OntologyPIIPolicyMask,
			PIICertified: true,
		},
	}
	for _, c := range cols {
		require.NoError(t, repo.UpsertColumn(ctx, c))
	}

	conn := &stubProfileConnector{
		sampleResult: &connector.QueryResult{
			Columns: []string{"id", "password_hash", "mobile", "email", "hotline", "internal_note", "remark_tag"},
			Rows: []map[string]any{
				{
					"id":            int64(1),
					"password_hash": "$2a$10$secretvalue1",
					"mobile":        "13812345678",
					"email":         "alice@example.com",
					"hotline":       "13900001111",
					"internal_note": "confidential-1",
					"remark_tag":    "secret-tag-1",
				},
				{
					"id":            int64(2),
					"password_hash": "$2a$10$secretvalue2",
					"mobile":        "13987654321",
					"email":         "bob@example.com",
					"hotline":       "13900002222",
					"internal_note": "confidential-2",
					"remark_tag":    "secret-tag-2",
				},
			},
			RowCount: 2,
		},
		distinctValuesFn: func(_, _, column string, _ int, orderAsc bool) ([]any, error) {
			if orderAsc {
				return []any{"raw-" + column}, nil
			}
			return nil, nil
		},
	}

	res, err := ProfileTable(ctx, conn, "public", tbl, cols, ProfileConfig{CatalogRepo: repo})
	require.NoError(t, err)

	// secret column => block, zero samples & zero distinct_values, never probed.
	require.Equal(t, types.OntologyPIITypeSecret, cols[1].PIIType)
	require.Equal(t, types.OntologyPIIPolicyBlock, cols[1].PIIPolicy)
	require.Nil(t, cols[1].SampleValues)
	require.Nil(t, cols[1].DistinctValues)
	require.Nil(t, res.Profiles["password_hash"].SampleValues)

	// phone & email => mask, only masked samples stored, zero distinct_values even though unique=true.
	require.Equal(t, types.OntologyPIITypePhone, cols[2].PIIType)
	require.Equal(t, types.OntologyPIIPolicyMask, cols[2].PIIPolicy)
	require.Nil(t, cols[2].DistinctValues)
	require.NotContains(t, string(cols[2].SampleValues), "13812345678")
	require.Contains(t, string(cols[2].SampleValues), "138****5678")

	require.Equal(t, types.OntologyPIITypeEmail, cols[3].PIIType)
	require.Equal(t, types.OntologyPIIPolicyMask, cols[3].PIIPolicy)
	require.Nil(t, cols[3].DistinctValues)
	require.NotContains(t, string(cols[3].SampleValues), "alice@example.com")
	require.Contains(t, string(cols[3].SampleValues), "a***@example.com")

	// Certified allow preserved.
	require.Equal(t, types.OntologyPIIPolicyAllow, cols[4].PIIPolicy)
	require.True(t, cols[4].PIICertified)
	require.Contains(t, string(cols[4].SampleValues), "13900001111")

	// Certified block preserved and scrubbed.
	require.Equal(t, types.OntologyPIIPolicyBlock, cols[5].PIIPolicy)
	require.Nil(t, cols[5].SampleValues)
	require.Nil(t, cols[5].DistinctValues)

	// Certified mask with empty PIIType still masks samples and clears distinct_values.
	require.Equal(t, types.OntologyPIIPolicyMask, cols[6].PIIPolicy)
	require.Nil(t, cols[6].DistinctValues)
	require.NotContains(t, string(cols[6].SampleValues), "secret-tag-1")
	require.Contains(t, string(cols[6].SampleValues), "s**********1")

	// ProbeDistinctValues must only have been called for non-PII unique key columns (id, hotline), not mobile/email/password_hash/internal_note/remark_tag.
	for _, call := range conn.distinctCalls {
		require.NotEqual(t, "password_hash", call.column)
		require.NotEqual(t, "mobile", call.column)
		require.NotEqual(t, "email", call.column)
		require.NotEqual(t, "internal_note", call.column)
		require.NotEqual(t, "remark_tag", call.column)
	}
}

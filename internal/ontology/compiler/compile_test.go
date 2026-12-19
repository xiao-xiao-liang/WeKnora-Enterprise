package compiler

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type stubFullPipelineConnector struct {
	snapshot      *connector.CatalogSnapshot
	samples       map[string]*connector.QueryResult
	distinctVals  map[string][]any
	verifyJoinFn  func(ls, lt, lc, rs, rt, rc string) (bool, error)
}

func (c *stubFullPipelineConnector) Dialect() string { return types.OntologyDialectPostgres }
func (c *stubFullPipelineConnector) Close() error    { return nil }
func (c *stubFullPipelineConnector) Ping(context.Context) error {
	return nil
}
func (c *stubFullPipelineConnector) ListSchemas(context.Context) ([]string, error) {
	return []string{"public"}, nil
}
func (c *stubFullPipelineConnector) ExtractCatalog(context.Context, []string) (*connector.CatalogSnapshot, error) {
	return c.snapshot, nil
}
func (c *stubFullPipelineConnector) SampleTable(_ context.Context, schema, table string, _ []string, _ int) (*connector.QueryResult, error) {
	if qr, ok := c.samples[schema+"."+table]; ok {
		return qr, nil
	}
	return &connector.QueryResult{}, nil
}
func (c *stubFullPipelineConnector) ProbeDistinctValues(_ context.Context, schema, table, column string, _ int, _ bool) ([]any, error) {
	return c.distinctVals[schema+"."+table+"."+column], nil
}
func (c *stubFullPipelineConnector) CountNonNullBatch(context.Context, string, string, []string) (map[string]int64, error) {
	return map[string]int64{}, nil
}
func (c *stubFullPipelineConnector) VerifyJoin(_ context.Context, ls, lt, lc, rs, rt, rc string) (bool, error) {
	if c.verifyJoinFn != nil {
		return c.verifyJoinFn(ls, lt, lc, rs, rt, rc)
	}
	return false, nil
}
func (c *stubFullPipelineConnector) ExecuteReadOnly(context.Context, string, time.Duration, int) (*connector.QueryResult, error) {
	return &connector.QueryResult{}, nil
}

type recordedStageProgress struct {
	Stage    string
	Progress int
}

type stubProgressReporter struct {
	mu      sync.Mutex
	updates []recordedStageProgress
}

func (r *stubProgressReporter) UpdateStage(_ context.Context, stage string, progress int, _ types.JSONMap) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updates = append(r.updates, recordedStageProgress{Stage: stage, Progress: progress})
	return nil
}

func TestCompileDatabase_EndToEndStage1To3(t *testing.T) {
	ctx := context.Background()
	db := &types.OntologyDatabase{
		ID:               "db-e2e",
		TenantID:         123,
		Dialect:          types.OntologyDialectPostgres,
		ChatModelID:      "chat-1",
		EmbeddingModelID: "emb-1",
	}

	isNotNull := false
	isNull := true
	conn := &stubFullPipelineConnector{
		snapshot: &connector.CatalogSnapshot{
			Schemas: []connector.SchemaInfo{{Name: "public"}},
			Tables: []connector.TableInfo{
				{
					Schema:      "public",
					Name:        "customers",
					TableType:   connector.TableTypeBaseTable,
					PrimaryKeys: []string{"id"},
					RowCountEst: 2,
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "customers", Name: "id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 1},
						{Schema: "public", Table: "customers", Name: "name", DataType: "varchar(64)", IsNullable: &isNotNull, OrdinalPosition: 2},
					},
				},
				{
					Schema:      "public",
					Name:        "orders_2024",
					TableType:   connector.TableTypeBaseTable,
					PrimaryKeys: []string{"id"},
					RowCountEst: 2,
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "orders_2024", Name: "id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 1},
						{Schema: "public", Table: "orders_2024", Name: "customer_id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 2},
						{Schema: "public", Table: "orders_2024", Name: "order_date", DataType: "varchar(16)", IsNullable: &isNull, OrdinalPosition: 3},
					},
				},
				{
					Schema:      "public",
					Name:        "orders_2025",
					TableType:   connector.TableTypeBaseTable,
					PrimaryKeys: []string{"id"},
					RowCountEst: 2,
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "orders_2025", Name: "id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 1},
						{Schema: "public", Table: "orders_2025", Name: "customer_id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 2},
						{Schema: "public", Table: "orders_2025", Name: "order_date", DataType: "varchar(16)", IsNullable: &isNull, OrdinalPosition: 3},
					},
				},
			},
		},
		samples: map[string]*connector.QueryResult{
			"public.customers": {
				Columns:  []string{"id", "name"},
				RowCount: 2,
				Rows:     []map[string]any{{"id": 1, "name": "Alice"}, {"id": 2, "name": "Bob"}},
			},
			"public.orders_2024": {
				Columns:  []string{"id", "customer_id", "order_date"},
				RowCount: 2,
				Rows:     []map[string]any{{"id": 10, "customer_id": 1, "order_date": "2024-05-01"}, {"id": 11, "customer_id": 2, "order_date": "2024-06-15"}},
			},
			"public.orders_2025": {
				Columns:  []string{"id", "customer_id", "order_date"},
				RowCount: 2,
				Rows:     []map[string]any{{"id": 20, "customer_id": 1, "order_date": "2025-01-10"}, {"id": 21, "customer_id": 2, "order_date": "2025-02-14"}},
			},
		},
		distinctVals: map[string][]any{
			"public.customers.id":           {1, 2},
			"public.orders_2024.customer_id": {1, 2},
			"public.orders_2025.customer_id": {1, 2},
		},
		verifyJoinFn: func(ls, lt, lc, rs, rt, rc string) (bool, error) {
			return (lt == "orders_2024" || lt == "orders_2025") && lc == "customer_id" && rt == "customers" && rc == "id", nil
		},
	}

	catalogRepo := newStubIngestCatalogRepo(true)
	semanticRepo := newStubFullSemanticRepo()
	vecStore := &stubSearchVectorStore{
		stubIngestVectorStore: newStubIngestVectorStore(true),
		searchFn: func(_ context.Context, _ []float32, filter vector.SearchFilter, _ int) ([]vector.SearchHit, error) {
			var hits []vector.SearchHit
			for _, col := range catalogRepo.columns {
				if col.Name == "id" {
					hits = append(hits, vector.SearchHit{
						ObjectType: types.OntologyObjectTypeColumn,
						ObjectID:   col.ID,
						Score:      0.92,
					})
				}
			}
			return hits, nil
		},
	}

	chatModel := &stubSemanticChatModel{
		fn: func(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
			sys := messages[0].Content
			user := messages[1].Content

			switch {
			case strings.Contains(sys, "fk_suggestions"):
				if strings.Contains(user, "Table: public.orders_2024") || strings.Contains(user, "Table: public.orders_2025") {
					return &types.ChatResponse{
						Content: `{"fk_suggestions":[{"column_name":"customer_id","rationale":"references customers.id"}],"pk_column_names":["id"],"is_junction_table":false,"junction_table_rationale":"","not_useful_column_names":[]}`,
					}, nil
				}
				return &types.ChatResponse{
					Content: `{"fk_suggestions":[],"pk_column_names":["id"],"is_junction_table":false,"junction_table_rationale":"","not_useful_column_names":[]}`,
				}, nil
			case strings.Contains(sys, "documenting columns"):
				switch {
				case strings.Contains(user, "customers"):
					return &types.ChatResponse{Content: `{"descriptions":[{"column_name":"id","description":"Customer ID"},{"column_name":"name","description":"Customer name"}]}`}, nil
				default:
					return &types.ChatResponse{Content: `{"descriptions":[{"column_name":"id","description":"Order ID"},{"column_name":"customer_id","description":"Ref to customer"},{"column_name":"order_date","description":"Order date"}]}`}, nil
				}
			case strings.Contains(sys, "propose business Terms"):
				switch {
				case strings.Contains(user, "Table: customers"):
					return &types.ChatResponse{
						Content: `{"terms":[{"name":"Customer","display_name":"Customer","description":"Customers","synonyms":[],"attributes":[{"source_column":"id","display_name":"ID"},{"source_column":"name","display_name":"Name"}]}]}`,
					}, nil
				case strings.Contains(user, "Table: orders_2024"):
					return &types.ChatResponse{
						Content: `{"terms":[{"name":"Order 2024","display_name":"Order 2024","description":"2024 Orders","synonyms":[],"attributes":[{"source_column":"id","display_name":"ID"},{"source_column":"customer_id","display_name":"Customer ID"},{"source_column":"order_date","display_name":"Order Date"}]}]}`,
					}, nil
				default:
					return &types.ChatResponse{
						Content: `{"terms":[{"name":"Order 2025","display_name":"Order 2025","description":"2025 Orders","synonyms":[],"attributes":[{"source_column":"id","display_name":"ID"},{"source_column":"customer_id","display_name":"Customer ID"},{"source_column":"order_date","display_name":"Order Date"}]}]}`,
					}, nil
				}
			case strings.Contains(sys, "select the target column"):
				// 找到 customers.id 对应的 target_column_id
				for _, col := range catalogRepo.columns {
					tbl := catalogRepo.tables[col.TableID]
					if tbl != nil && tbl.Name == "customers" && col.Name == "id" {
						return &types.ChatResponse{
							Content: `{"target_column_id":"` + col.ID + `","rationale":"customer FK"}`,
						}, nil
					}
				}
				return &types.ChatResponse{Content: `{"target_column_id":null,"rationale":"not found"}`}, nil
			case strings.Contains(sys, "one-sentence business descriptions"):
				var items []string
				for _, line := range strings.Split(user, "\n") {
					if idx := strings.Index(line, `attribute_id: "`); idx >= 0 {
						rest := line[idx+len(`attribute_id: "`):]
						if end := strings.Index(rest, `"`); end > 0 {
							attrID := rest[:end]
							items = append(items, `{"attribute_id":"`+attrID+`","description":"One sentence attribute summary."}`)
						}
					}
				}
				return &types.ChatResponse{Content: `{"descriptions":[` + strings.Join(items, ",") + `]}`}, nil
			default:
				return &types.ChatResponse{Content: `{}`}, nil
			}
		},
	}

	reporter := &stubProgressReporter{}
	stats, err := CompileDatabase(ctx, conn, db, types.OntologyCompileModeFull, reporter, CompileDeps{
		CatalogRepo:     catalogRepo,
		SemanticRepo:    semanticRepo,
		VectorStore:     vecStore,
		ChatLoader:      &stubChatModelLoader{chatModel: chatModel},
		EmbeddingLoader: &stubEmbeddingModelLoader{embedder: &stubIngestEmbedder{}},
	})
	require.NoError(t, err)
	require.Equal(t, 1, stats["schemas"])
	require.Equal(t, 3, stats["tables"])
	require.Equal(t, 8, stats["columns"])
	require.Equal(t, 3, stats["terms"])
	require.Equal(t, 1, stats["term_families"])
	require.Equal(t, 2, stats["semantic_fks"])
	require.Equal(t, 2, stats["inferred_semantic_fks"])
	require.Greater(t, stats["attribute_descriptions_updated"], 0)
	require.Equal(t, 3, stats["term_embeddings"])
	require.Equal(t, 6, stats["attribute_embeddings"])

	// 验证单调三阶段上报：ingest -> per_table -> cross_table
	require.NotEmpty(t, reporter.updates)
	require.Equal(t, types.OntologyCompileStageIngest, reporter.updates[0].Stage)
	require.Equal(t, types.OntologyCompileStageCrossTable, reporter.updates[len(reporter.updates)-1].Stage)
	require.Equal(t, 95, reporter.updates[len(reporter.updates)-1].Progress)

	// 验证同构表族、语义外键、列属性描述和向量化均已持久化
	require.Len(t, semanticRepo.families, 1)
	require.Equal(t, "orders", semanticRepo.families[0].Name)
	require.Len(t, semanticRepo.semanticFKs, 2)
	for _, fk := range semanticRepo.semanticFKs {
		require.Equal(t, types.OntologyFKSourceInferred, fk.SourceType)
		require.True(t, fk.IsDataBacked)
		require.True(t, fk.IsDefaultJoin)
	}
	termVecCount := 0
	attrVecCount := 0
	for _, rec := range vecStore.records {
		switch rec.ObjectType {
		case types.OntologyObjectTypeTerm:
			termVecCount++
		case types.OntologyObjectTypeColumnAttribute:
			attrVecCount++
		}
	}
	require.Equal(t, 3, termVecCount)
	require.Equal(t, 6, attrVecCount)
}

func TestCompileDatabase_IncrementalRunPreservesExistingInferredFKs(t *testing.T) {
	ctx := context.Background()
	db := &types.OntologyDatabase{
		ID:               "db-inc-e2e",
		TenantID:         321,
		Dialect:          types.OntologyDialectPostgres,
		ChatModelID:      "chat-1",
		EmbeddingModelID: "emb-1",
	}

	isNotNull := false
	conn := &stubFullPipelineConnector{
		snapshot: &connector.CatalogSnapshot{
			Schemas: []connector.SchemaInfo{{Name: "public"}},
			Tables: []connector.TableInfo{
				{
					Schema:      "public",
					Name:        "customers",
					TableType:   connector.TableTypeBaseTable,
					PrimaryKeys: []string{"id"},
					RowCountEst: 2,
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "customers", Name: "id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 1},
						{Schema: "public", Table: "customers", Name: "name", DataType: "varchar(64)", IsNullable: &isNotNull, OrdinalPosition: 2},
					},
				},
				{
					Schema:      "public",
					Name:        "orders",
					TableType:   connector.TableTypeBaseTable,
					PrimaryKeys: []string{"id"},
					RowCountEst: 2,
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "orders", Name: "id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 1},
						{Schema: "public", Table: "orders", Name: "customer_id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 2},
					},
				},
			},
		},
		samples: map[string]*connector.QueryResult{
			"public.customers": {Columns: []string{"id", "name"}, RowCount: 2, Rows: []map[string]any{{"id": 1, "name": "Alice"}, {"id": 2, "name": "Bob"}}},
			"public.orders":    {Columns: []string{"id", "customer_id"}, RowCount: 2, Rows: []map[string]any{{"id": 10, "customer_id": 1}, {"id": 11, "customer_id": 2}}},
		},
		distinctVals: map[string][]any{
			"public.customers.id":        {1, 2},
			"public.orders.customer_id":  {1, 2},
			"public.invoices.customer_id": {1, 2},
		},
		verifyJoinFn: func(_, lt, lc, _, rt, rc string) (bool, error) {
			return (lt == "orders" || lt == "invoices") && lc == "customer_id" && rt == "customers" && rc == "id", nil
		},
	}

	catalogRepo := newStubIngestCatalogRepo(true)
	semanticRepo := newStubFullSemanticRepo()
	vecStore := &stubSearchVectorStore{
		stubIngestVectorStore: newStubIngestVectorStore(true),
		searchFn: func(_ context.Context, _ []float32, _ vector.SearchFilter, _ int) ([]vector.SearchHit, error) {
			var hits []vector.SearchHit
			for _, col := range catalogRepo.columns {
				if col.Name == "id" {
					hits = append(hits, vector.SearchHit{ObjectType: types.OntologyObjectTypeColumn, ObjectID: col.ID, Score: 0.95})
				}
			}
			return hits, nil
		},
	}
	chatModel := &stubSemanticChatModel{
		fn: func(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
			sys := messages[0].Content
			user := messages[1].Content
			switch {
			case strings.Contains(sys, "fk_suggestions"):
				if strings.Contains(user, "Table: public.orders") || strings.Contains(user, "Table: public.invoices") {
					return &types.ChatResponse{Content: `{"fk_suggestions":[{"column_name":"customer_id","rationale":"refs customers.id"}],"pk_column_names":["id"],"is_junction_table":false,"junction_table_rationale":"","not_useful_column_names":[]}`}, nil
				}
				return &types.ChatResponse{Content: `{"fk_suggestions":[],"pk_column_names":["id"],"is_junction_table":false,"junction_table_rationale":"","not_useful_column_names":[]}`}, nil
			case strings.Contains(sys, "documenting columns"):
				return &types.ChatResponse{Content: `{"descriptions":[{"column_name":"id","description":"Primary ID"},{"column_name":"name","description":"Customer name"},{"column_name":"customer_id","description":"Ref to customer"}]}`}, nil
			case strings.Contains(sys, "propose business Terms"):
				switch {
				case strings.Contains(user, "Table: customers"):
					return &types.ChatResponse{Content: `{"terms":[{"name":"Customer","display_name":"Customer","description":"Customers","synonyms":[],"attributes":[{"source_column":"id","display_name":"ID"},{"source_column":"name","display_name":"Name"}]}]}`}, nil
				case strings.Contains(user, "Table: orders"):
					return &types.ChatResponse{Content: `{"terms":[{"name":"Order","display_name":"Order","description":"Orders","synonyms":[],"attributes":[{"source_column":"id","display_name":"ID"}]}]}`}, nil
				default:
					return &types.ChatResponse{Content: `{"terms":[{"name":"Invoice","display_name":"Invoice","description":"Invoices","synonyms":[],"attributes":[{"source_column":"id","display_name":"ID"}]}]}`}, nil
				}
			case strings.Contains(sys, "select the target column"):
				for _, col := range catalogRepo.columns {
					if tbl := catalogRepo.tables[col.TableID]; tbl != nil && tbl.Name == "customers" && col.Name == "id" {
						return &types.ChatResponse{Content: `{"target_column_id":"` + col.ID + `","rationale":"customer ID"}`}, nil
					}
				}
				return &types.ChatResponse{Content: `{"target_column_id":null,"rationale":"missing"}`}, nil
			case strings.Contains(sys, "one-sentence business descriptions"):
				return &types.ChatResponse{Content: `{"descriptions":[]}`}, nil
			default:
				return &types.ChatResponse{Content: `{}`}, nil
			}
		},
	}

	deps := CompileDeps{
		CatalogRepo:     catalogRepo,
		SemanticRepo:    semanticRepo,
		VectorStore:     vecStore,
		ChatLoader:      &stubChatModelLoader{chatModel: chatModel},
		EmbeddingLoader: &stubEmbeddingModelLoader{embedder: &stubIngestEmbedder{}},
	}

	// 第 1 次全量编译生成 orders.customer_id -> customers.id 推断外键
	fullStats, err := CompileDatabase(ctx, conn, db, types.OntologyCompileModeFull, nil, deps)
	require.NoError(t, err)
	require.Equal(t, 1, fullStats["inferred_semantic_fks"])
	require.Len(t, semanticRepo.semanticFKs, 1)
	firstRunFKID := semanticRepo.semanticFKs[0].ID

	// 源库新增第三张表 invoices，再执行增量编译：orders/customers 将在 Stage 2 被跳过
	conn.snapshot.Tables = append(conn.snapshot.Tables, connector.TableInfo{
		Schema:      "public",
		Name:        "invoices",
		TableType:   connector.TableTypeBaseTable,
		PrimaryKeys: []string{"id"},
		RowCountEst: 2,
		Columns: []connector.ColumnInfo{
			{Schema: "public", Table: "invoices", Name: "id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 1},
			{Schema: "public", Table: "invoices", Name: "customer_id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 2},
		},
	})
	conn.samples["public.invoices"] = &connector.QueryResult{
		Columns:  []string{"id", "customer_id"},
		RowCount: 2,
		Rows:     []map[string]any{{"id": 100, "customer_id": 1}, {"id": 101, "customer_id": 2}},
	}

	incStats, err := CompileDatabase(ctx, conn, db, types.OntologyCompileModeIncremental, nil, deps)
	require.NoError(t, err)
	require.Equal(t, 2, incStats["skipped_tables"])
	require.Equal(t, 1, incStats["preserved_inferred_semantic_fks"])
	require.Equal(t, 2, incStats["inferred_semantic_fks"])
	require.Equal(t, 2, incStats["semantic_fks"])
	require.Len(t, semanticRepo.semanticFKs, 2)

	foundPreserved := false
	for _, fk := range semanticRepo.semanticFKs {
		require.Equal(t, types.OntologyFKSourceInferred, fk.SourceType)
		require.True(t, fk.IsDataBacked)
		require.True(t, fk.IsDefaultJoin)
		if fk.ID == firstRunFKID {
			foundPreserved = true
		}
	}
	require.True(t, foundPreserved, "existing inferred FK on skipped table orders must be preserved across incremental compile")
}

func TestCompileDatabase_FullRecompilePreservesGovernanceAndSyncsSQLAttributes(t *testing.T) {
	ctx := context.Background()
	db := &types.OntologyDatabase{
		ID:               "db-gov-e2e",
		TenantID:         404,
		Dialect:          types.OntologyDialectPostgres,
		ChatModelID:      "chat-1",
		EmbeddingModelID: "emb-1",
	}

	isNotNull := false
	conn := &stubFullPipelineConnector{
		snapshot: &connector.CatalogSnapshot{
			Schemas: []connector.SchemaInfo{{Name: "public"}},
			Tables: []connector.TableInfo{
				{
					Schema:      "public",
					Name:        "customers",
					TableType:   connector.TableTypeBaseTable,
					PrimaryKeys: []string{"id"},
					RowCountEst: 2,
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "customers", Name: "id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 1},
					},
				},
				{
					Schema:      "public",
					Name:        "orders_2024",
					TableType:   connector.TableTypeBaseTable,
					PrimaryKeys: []string{"id"},
					RowCountEst: 2,
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "orders_2024", Name: "id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 1},
						{Schema: "public", Table: "orders_2024", Name: "customer_id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 2},
					},
				},
				{
					Schema:      "public",
					Name:        "orders_2025",
					TableType:   connector.TableTypeBaseTable,
					PrimaryKeys: []string{"id"},
					RowCountEst: 2,
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "orders_2025", Name: "id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 1},
						{Schema: "public", Table: "orders_2025", Name: "customer_id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 2},
					},
				},
			},
		},
		samples: map[string]*connector.QueryResult{
			"public.customers":   {Columns: []string{"id"}, RowCount: 2, Rows: []map[string]any{{"id": 1}, {"id": 2}}},
			"public.orders_2024": {Columns: []string{"id", "customer_id"}, RowCount: 2, Rows: []map[string]any{{"id": 10, "customer_id": 1}, {"id": 11, "customer_id": 2}}},
			"public.orders_2025": {Columns: []string{"id", "customer_id"}, RowCount: 2, Rows: []map[string]any{{"id": 20, "customer_id": 1}, {"id": 21, "customer_id": 2}}},
		},
		distinctVals: map[string][]any{
			"public.customers.id":           {1, 2},
			"public.orders_2024.customer_id": {1, 2},
			"public.orders_2025.customer_id": {1, 2},
		},
	}

	catalogRepo := newStubIngestCatalogRepo(true)
	semanticRepo := newStubFullSemanticRepo()
	vecStore := newStubIngestVectorStore(true)
	chatModel := &stubSemanticChatModel{
		fn: func(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
			sys := messages[0].Content
			user := messages[1].Content
			switch {
			case strings.Contains(sys, "fk_suggestions"):
				return &types.ChatResponse{Content: `{"fk_suggestions":[],"pk_column_names":["id"],"is_junction_table":false,"junction_table_rationale":"","not_useful_column_names":[]}`}, nil
			case strings.Contains(sys, "documenting columns"):
				return &types.ChatResponse{Content: `{"descriptions":[]}`}, nil
			case strings.Contains(sys, "propose business Terms"):
				if strings.Contains(user, "Table: customers") {
					return &types.ChatResponse{Content: `{"terms":[{"name":"Customer","display_name":"Customer","description":"Customers","synonyms":[],"attributes":[{"source_column":"id","display_name":"ID"}]}]}`}, nil
				}
				return &types.ChatResponse{Content: `{"terms":[{"name":"Orders","display_name":"Orders","description":"Orders","synonyms":[],"attributes":[{"source_column":"id","display_name":"ID"}]}]}`}, nil
			default:
				return &types.ChatResponse{Content: `{"descriptions":[]}`}, nil
			}
		},
	}

	deps := CompileDeps{
		CatalogRepo:     catalogRepo,
		SemanticRepo:    semanticRepo,
		VectorStore:     vecStore,
		ChatLoader:      &stubChatModelLoader{chatModel: chatModel},
		EmbeddingLoader: &stubEmbeddingModelLoader{embedder: &stubIngestEmbedder{}},
	}

	// First compile creates catalog/terms/columns.
	_, err := CompileDatabase(ctx, conn, db, types.OntologyCompileModeFull, nil, deps)
	require.NoError(t, err)

	var custIDCol, ord24CustCol, ord25CustCol string
	for _, col := range catalogRepo.columns {
		tbl := catalogRepo.tables[col.TableID]
		if tbl == nil {
			continue
		}
		if tbl.Name == "customers" && col.Name == "id" {
			custIDCol = col.ID
		}
		if tbl.Name == "orders_2024" && col.Name == "customer_id" {
			ord24CustCol = col.ID
		}
		if tbl.Name == "orders_2025" && col.Name == "customer_id" {
			ord25CustCol = col.ID
		}
	}
	var orderTermID string
	for _, term := range semanticRepo.terms {
		if term.Name == "Orders" {
			orderTermID = term.ID
		}
	}
	require.NotEmpty(t, custIDCol)
	require.NotEmpty(t, ord24CustCol)
	require.NotEmpty(t, ord25CustCol)
	require.NotEmpty(t, orderTermID)

	// Seed governance artifacts: certified term family, manual FK, rejected FK, and SQL attribute.
	semanticRepo.families = []*types.OntologyTermFamily{
		{
			ID:         "fam-cert",
			TenantID:   404,
			DatabaseID: "db-gov-e2e",
			Name:       "orders",
			Pattern:    "orders_*",
			TermIDs:    types.OntologyStringList{orderTermID},
			Certified:  true,
		},
	}
	semanticRepo.semanticFKs = []*types.OntologySemanticFK{
		{
			ID:             "sfk-manual",
			TenantID:       404,
			DatabaseID:     "db-gov-e2e",
			SourceColumnID: ord24CustCol,
			TargetColumnID: custIDCol,
			SourceType:     types.OntologyFKSourceManual,
			IsDefaultJoin:  false,
			Certified:      true,
		},
		{
			ID:             "sfk-rejected",
			TenantID:       404,
			DatabaseID:     "db-gov-e2e",
			SourceColumnID: ord25CustCol,
			TargetColumnID: custIDCol,
			SourceType:     types.OntologyFKSourceInferred,
			IsRejected:     true,
		},
	}
	semanticRepo.sqlAttrs = []*types.OntologySQLAttribute{
		{
			ID:            "sa-gmv",
			TenantID:      404,
			DatabaseID:    "db-gov-e2e",
			TermID:        orderTermID,
			Name:          "order_count",
			Description:   "Total order count",
			SQLExpression: "COUNT(*)",
			Certified:     true,
		},
	}

	// Full recompile must keep certified family, manual/rejected FKs, and sync sql_attribute embeddings.
	stats, err := CompileDatabase(ctx, conn, db, types.OntologyCompileModeFull, nil, deps)
	require.NoError(t, err)
	require.Equal(t, 1, stats["sql_attributes"])
	require.Equal(t, 1, stats["sql_attribute_embeddings"])

	require.Len(t, semanticRepo.families, 1)
	require.Equal(t, "fam-cert", semanticRepo.families[0].ID)
	require.True(t, semanticRepo.families[0].Certified)

	fkIDs := map[string]*types.OntologySemanticFK{}
	for _, fk := range semanticRepo.semanticFKs {
		fkIDs[fk.ID] = fk
	}
	require.Contains(t, fkIDs, "sfk-manual")
	require.True(t, fkIDs["sfk-manual"].Certified)
	require.True(t, fkIDs["sfk-manual"].IsDefaultJoin, "manual FK promoted as default join must be persisted in repository")
	require.Contains(t, fkIDs, "sfk-rejected")
	require.True(t, fkIDs["sfk-rejected"].IsRejected)

	_, hasSQLAttrVec := vecStore.records["db-gov-e2e\x00"+types.OntologyObjectTypeSQLAttribute+"\x00sa-gmv"]
	require.True(t, hasSQLAttrVec)
}

func TestCompileDatabase_ModelTieringAndRerankStats(t *testing.T) {
	ctx := context.Background()
	db := &types.OntologyDatabase{
		ID:               "db-tier-e2e",
		TenantID:         405,
		Dialect:          types.OntologyDialectPostgres,
		ChatModelID:      "chat-main",
		FastChatModelID:  "chat-fast",
		EmbeddingModelID: "emb-1",
		RerankModelID:    "rk-1",
	}

	isNotNull := false
	conn := &stubFullPipelineConnector{
		snapshot: &connector.CatalogSnapshot{
			Schemas: []connector.SchemaInfo{{Name: "public"}},
			Tables: []connector.TableInfo{
				{
					Schema:      "public",
					Name:        "customers",
					TableType:   connector.TableTypeBaseTable,
					PrimaryKeys: []string{"id"},
					RowCountEst: 2,
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "customers", Name: "id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 1},
						{Schema: "public", Table: "customers", Name: "name", DataType: "text", OrdinalPosition: 2},
					},
				},
				{
					Schema:      "public",
					Name:        "orders",
					TableType:   connector.TableTypeBaseTable,
					PrimaryKeys: []string{"id"},
					RowCountEst: 2,
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "orders", Name: "id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 1},
						{Schema: "public", Table: "orders", Name: "cust_ref", DataType: "bigint", OrdinalPosition: 2},
					},
				},
			},
		},
		verifyJoinFn: func(_, lt, lc, _, rt, rc string) (bool, error) {
			return lt == "orders" && lc == "cust_ref" && rt == "customers" && rc == "id", nil
		},
	}

	primaryLLM := &stubSemanticChatModel{fn: func(_ context.Context, msgs []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
		sys := msgs[0].Content
		prompt := msgs[len(msgs)-1].Content
		switch {
		case strings.Contains(sys, "target_column_id"):
			return &types.ChatResponse{Content: `{"target_column_id":"` + extractPromptTargetColID(prompt, "customers", "id") + `","rationale":"customer id"}`}, nil
		case strings.Contains(sys, "fk_suggestions"):
			if strings.Contains(prompt, "Table: public.orders") {
				return &types.ChatResponse{Content: `{"fk_suggestions":[{"column_name":"cust_ref","rationale":"links to customers"}],"pk_column_names":["id"],"is_junction_table":false,"not_useful_column_names":[]}`}, nil
			}
			return &types.ChatResponse{Content: `{"fk_suggestions":[],"pk_column_names":["id"],"is_junction_table":false,"not_useful_column_names":[]}`}, nil
		default:
			if strings.Contains(prompt, "orders") {
				return &types.ChatResponse{Content: `{"terms":[{"name":"Order","display_name":"Order","description":"Order","synonyms":[],"attributes":[{"source_column":"id","display_name":"Order ID"}]}]}`}, nil
			}
			return &types.ChatResponse{Content: `{"terms":[{"name":"Customer","display_name":"Customer","description":"Customer","synonyms":[],"attributes":[{"source_column":"id","display_name":"Customer ID"},{"source_column":"name","display_name":"Name"}]}]}`}, nil
		}
	}}

	fastLLM := &stubSemanticChatModel{fn: func(_ context.Context, msgs []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
		sys := msgs[0].Content
		if strings.Contains(sys, "attribute_id") {
			return &types.ChatResponse{Content: `{"descriptions":[]}`}, nil
		}
		return &types.ChatResponse{Content: `{"descriptions":[{"column_name":"name","description":"Customer full name"},{"column_name":"cust_ref","description":"Customer ref"}]}`}, nil
	}}

	rk := &stubFKTestReranker{
		modelID: "rk-1",
		fn: func(_ context.Context, _ string, docs []string) ([]rerank.RankResult, error) {
			out := make([]rerank.RankResult, len(docs))
			for i := range docs {
				out[i] = rerank.RankResult{Index: i, RelevanceScore: float64(len(docs)-i) / float64(len(docs))}
			}
			return out, nil
		},
	}

	catRepo := newStubIngestCatalogRepo(true)
	semRepo := newStubFullSemanticRepo()
	baseVecStore := newStubIngestVectorStore(true)
	vecStore := &stubSearchVectorStore{
		stubIngestVectorStore: baseVecStore,
		searchFn: func(_ context.Context, _ []float32, filter vector.SearchFilter, topK int) ([]vector.SearchHit, error) {
			baseVecStore.mu.Lock()
			defer baseVecStore.mu.Unlock()
			var hits []vector.SearchHit
			for _, rec := range baseVecStore.records {
				if rec.DatabaseID == filter.DatabaseID && rec.ObjectType == types.OntologyObjectTypeColumn {
					hits = append(hits, vector.SearchHit{ObjectType: rec.ObjectType, ObjectID: rec.ObjectID, Score: 0.7})
				}
			}
			if len(hits) > topK {
				hits = hits[:topK]
			}
			return hits, nil
		},
	}

	stats, err := CompileDatabase(ctx, conn, db, types.OntologyCompileModeFull, nil, CompileDeps{
		CatalogRepo:     catRepo,
		SemanticRepo:    semRepo,
		VectorStore:     vecStore,
		ChatLoader:      &multiChatModelLoader{models: map[string]chat.Chat{"chat-main": primaryLLM, "chat-fast": fastLLM}},
		EmbeddingLoader: &stubEmbeddingModelLoader{embedder: &stubIngestEmbedder{}},
		RerankLoader:    &stubFKRerankLoader{reranker: rk},
	})
	require.NoError(t, err)
	require.Equal(t, true, stats["fast_chat_model_used"])
	require.Equal(t, true, stats["rerank_applied"])
	require.Equal(t, 1, stats["inferred_semantic_fks"])
}

func extractPromptTargetColID(prompt, tableName, colName string) string {
	marker := " : public." + tableName + "." + colName + " "
	idx := strings.Index(prompt, marker)
	if idx < 0 {
		return ""
	}
	sub := prompt[:idx]
	key := `target_column_id="`
	kIdx := strings.LastIndex(sub, key)
	if kIdx < 0 {
		return ""
	}
	rest := sub[kIdx+len(key):]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return rest[:end]
}

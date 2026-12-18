package compiler

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type stubIngestConnector struct {
	snapshot *connector.CatalogSnapshot
	err      error
}

func (c *stubIngestConnector) Dialect() string { return types.OntologyDialectPostgres }
func (c *stubIngestConnector) Close() error    { return nil }
func (c *stubIngestConnector) Ping(context.Context) error {
	return nil
}
func (c *stubIngestConnector) ListSchemas(context.Context) ([]string, error) {
	return nil, nil
}
func (c *stubIngestConnector) ExtractCatalog(context.Context, []string) (*connector.CatalogSnapshot, error) {
	if c.err != nil {
		return nil, c.err
	}
	return c.snapshot, nil
}
func (c *stubIngestConnector) SampleTable(context.Context, string, string, []string, int) (*connector.QueryResult, error) {
	return nil, nil
}
func (c *stubIngestConnector) ProbeDistinctValues(context.Context, string, string, string, int, bool) ([]any, error) {
	return nil, nil
}
func (c *stubIngestConnector) CountNonNullBatch(context.Context, string, string, []string) (map[string]int64, error) {
	return nil, nil
}
func (c *stubIngestConnector) VerifyJoin(context.Context, string, string, string, string, string, string) (bool, error) {
	return false, nil
}
func (c *stubIngestConnector) ExecuteReadOnly(context.Context, string, time.Duration, int) (*connector.QueryResult, error) {
	return nil, nil
}

type stubIngestCatalogRepo struct {
	mu          sync.Mutex
	available   bool
	schemas     map[string]*types.OntologySchema
	tables      map[string]*types.OntologyTable
	columns     map[string]*types.OntologyColumn
	foreignKeys map[string]*types.OntologyForeignKey
}

func newStubIngestCatalogRepo(available bool) *stubIngestCatalogRepo {
	return &stubIngestCatalogRepo{
		available:   available,
		schemas:     make(map[string]*types.OntologySchema),
		tables:      make(map[string]*types.OntologyTable),
		columns:     make(map[string]*types.OntologyColumn),
		foreignKeys: make(map[string]*types.OntologyForeignKey),
	}
}

func (r *stubIngestCatalogRepo) IsAvailable() bool { return r.available }

func (r *stubIngestCatalogRepo) ListSchemas(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologySchema, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologySchema
	for _, s := range r.schemas {
		if s.TenantID == tenantID && s.DatabaseID == databaseID {
			cp := *s
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *stubIngestCatalogRepo) UpsertSchema(_ context.Context, schema *types.OntologySchema) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.schemas {
		if existing.DatabaseID == schema.DatabaseID && existing.Name == schema.Name {
			existing.Description = schema.Description
			existing.UpdatedAt = schema.UpdatedAt
			return nil
		}
	}
	cp := *schema
	r.schemas[schema.ID] = &cp
	return nil
}

func (r *stubIngestCatalogRepo) DeleteSchemasNotIn(_ context.Context, tenantID uint64, databaseID string, keepIDs []string) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	keep := toSet(keepIDs)
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, s := range r.schemas {
		if s.TenantID == tenantID && s.DatabaseID == databaseID {
			if _, ok := keep[id]; !ok {
				delete(r.schemas, id)
			}
		}
	}
	return nil
}

func (r *stubIngestCatalogRepo) GetSchemaByID(_ context.Context, tenantID uint64, databaseID, schemaID string) (*types.OntologySchema, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.schemas[schemaID]
	if !ok || s.TenantID != tenantID || s.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *s
	return &cp, nil
}

func (r *stubIngestCatalogRepo) ListTables(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTable, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyTable
	for _, tbl := range r.tables {
		if tbl.TenantID == tenantID && tbl.DatabaseID == databaseID {
			cp := *tbl
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *stubIngestCatalogRepo) GetTableByID(_ context.Context, tenantID uint64, tableID string) (*types.OntologyTable, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	tbl, ok := r.tables[tableID]
	if !ok || tbl.TenantID != tenantID {
		return nil, nil
	}
	cp := *tbl
	return &cp, nil
}

func (r *stubIngestCatalogRepo) UpsertTable(_ context.Context, table *types.OntologyTable) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.tables {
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
	r.tables[table.ID] = &cp
	return nil
}

func (r *stubIngestCatalogRepo) DeleteTablesNotIn(_ context.Context, tenantID uint64, databaseID string, keepIDs []string) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	keep := toSet(keepIDs)
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, tbl := range r.tables {
		if tbl.TenantID == tenantID && tbl.DatabaseID == databaseID {
			if _, ok := keep[id]; !ok {
				delete(r.tables, id)
			}
		}
	}
	return nil
}

func (r *stubIngestCatalogRepo) UpdateTableGovernance(context.Context, uint64, string, string, *string, *bool, *bool) (*types.OntologyTable, error) {
	return nil, types.ErrOntologyObjectNotFound
}

func (r *stubIngestCatalogRepo) ListColumnsByTable(_ context.Context, tenantID uint64, tableID string) ([]*types.OntologyColumn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyColumn
	for _, col := range r.columns {
		if col.TenantID == tenantID && col.TableID == tableID {
			cp := *col
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *stubIngestCatalogRepo) ListColumnsByDatabase(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumn, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyColumn
	for _, col := range r.columns {
		if col.TenantID == tenantID && col.DatabaseID == databaseID {
			cp := *col
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *stubIngestCatalogRepo) UpsertColumn(_ context.Context, col *types.OntologyColumn) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.columns {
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
	r.columns[col.ID] = &cp
	return nil
}

func (r *stubIngestCatalogRepo) UpdateColumnProfile(_ context.Context, col *types.OntologyColumn) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.columns[col.ID]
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

func (r *stubIngestCatalogRepo) DeleteColumnsNotIn(_ context.Context, tenantID uint64, tableID string, keepIDs []string) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	keep := toSet(keepIDs)
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, col := range r.columns {
		if col.TenantID == tenantID && col.TableID == tableID {
			if _, ok := keep[id]; !ok {
				delete(r.columns, id)
			}
		}
	}
	return nil
}

func (r *stubIngestCatalogRepo) GetColumnByID(_ context.Context, tenantID uint64, databaseID, columnID string) (*types.OntologyColumn, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.columns[columnID]
	if !ok || c.TenantID != tenantID || c.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *c
	return &cp, nil
}

func (r *stubIngestCatalogRepo) UpdateColumnGovernance(context.Context, uint64, string, string, *interfaces.OntologyColumnGovernancePatch) (*types.OntologyColumn, error) {
	return nil, types.ErrOntologyObjectNotFound
}

func (r *stubIngestCatalogRepo) ListForeignKeys(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyForeignKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyForeignKey
	for _, fk := range r.foreignKeys {
		if fk.TenantID == tenantID && fk.DatabaseID == databaseID {
			cp := *fk
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *stubIngestCatalogRepo) UpsertForeignKey(_ context.Context, fk *types.OntologyForeignKey) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := fk.SourceColumnID + "\x00" + fk.TargetColumnID
	cp := *fk
	r.foreignKeys[key] = &cp
	return nil
}

func (r *stubIngestCatalogRepo) DeleteStaleForeignKeys(_ context.Context, tenantID uint64, databaseID string, keepBefore time.Time) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, fk := range r.foreignKeys {
		if fk.TenantID == tenantID && fk.DatabaseID == databaseID && fk.LastSeen.Before(keepBefore) {
			delete(r.foreignKeys, key)
		}
	}
	return nil
}

func (r *stubIngestCatalogRepo) TryStartCompilationRun(context.Context, *types.OntologyCompilationRun) error {
	return nil
}
func (r *stubIngestCatalogRepo) CreateCompilationRun(context.Context, *types.OntologyCompilationRun) error {
	return nil
}
func (r *stubIngestCatalogRepo) GetCompilationRunByID(context.Context, uint64, string) (*types.OntologyCompilationRun, error) {
	return nil, nil
}
func (r *stubIngestCatalogRepo) GetActiveCompilationRun(context.Context, uint64, string) (*types.OntologyCompilationRun, error) {
	return nil, nil
}
func (r *stubIngestCatalogRepo) UpdateCompilationRun(context.Context, *types.OntologyCompilationRun) error {
	return nil
}
func (r *stubIngestCatalogRepo) GetLatestCompilationRun(context.Context, uint64, string) (*types.OntologyCompilationRun, error) {
	return nil, nil
}
func (r *stubIngestCatalogRepo) ListCompilationRuns(context.Context, uint64, string, int) ([]*types.OntologyCompilationRun, error) {
	return nil, nil
}

type stubIngestVectorStore struct {
	mu        sync.Mutex
	available bool
	records   map[string]vector.Record
}

func newStubIngestVectorStore(available bool) *stubIngestVectorStore {
	return &stubIngestVectorStore{
		available: available,
		records:   make(map[string]vector.Record),
	}
}

func (s *stubIngestVectorStore) IsAvailable() bool { return s.available }

func (s *stubIngestVectorStore) UpsertBatch(_ context.Context, records []vector.Record) error {
	if !s.available {
		return types.ErrOntologyUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range records {
		key := rec.DatabaseID + "\x00" + rec.ObjectType + "\x00" + rec.ObjectID
		s.records[key] = rec
	}
	return nil
}

func (s *stubIngestVectorStore) DeleteByDatabase(_ context.Context, tenantID uint64, databaseID string, objectTypes ...string) error {
	typeSet := toSet(objectTypes)
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, rec := range s.records {
		if rec.TenantID == tenantID && rec.DatabaseID == databaseID {
			if len(typeSet) == 0 {
				delete(s.records, key)
			} else if _, ok := typeSet[rec.ObjectType]; ok {
				delete(s.records, key)
			}
		}
	}
	return nil
}

func (s *stubIngestVectorStore) DeleteByObjectTypeNotIn(_ context.Context, tenantID uint64, databaseID, objectType string, keepObjectIDs []string) error {
	keep := toSet(keepObjectIDs)
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, rec := range s.records {
		if rec.TenantID == tenantID && rec.DatabaseID == databaseID && rec.ObjectType == objectType {
			if _, ok := keep[rec.ObjectID]; !ok {
				delete(s.records, key)
			}
		}
	}
	return nil
}

func (s *stubIngestVectorStore) DeleteByObjectIDs(_ context.Context, tenantID uint64, databaseID, objectType string, objectIDs []string) error {
	if !s.available {
		return types.ErrOntologyUnavailable
	}
	if len(objectIDs) == 0 {
		return nil
	}
	del := toSet(objectIDs)
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, rec := range s.records {
		if rec.TenantID == tenantID && rec.DatabaseID == databaseID && rec.ObjectType == objectType {
			if _, ok := del[rec.ObjectID]; ok {
				delete(s.records, key)
			}
		}
	}
	return nil
}

func (s *stubIngestVectorStore) Search(context.Context, []float32, vector.SearchFilter, int) ([]vector.SearchHit, error) {
	return nil, nil
}

type stubIngestEmbedder struct {
	mu      sync.Mutex
	batches [][]string
	err     error
}

func (e *stubIngestEmbedder) Embed(_ context.Context, _ string) ([]float32, error) {
	return []float32{0.1, 0.2, 0.3}, nil
}
func (e *stubIngestEmbedder) BatchEmbed(_ context.Context, texts []string) ([][]float32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.batches = append(e.batches, append([]string(nil), texts...))
	if e.err != nil {
		return nil, e.err
	}
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{float32(i + 1), 0.5, 0.25}
	}
	return out, nil
}
func (e *stubIngestEmbedder) GetModelName() string { return "stub-embed" }
func (e *stubIngestEmbedder) GetDimensions() int   { return 3 }
func (e *stubIngestEmbedder) GetModelID() string   { return "emb-1" }
func (e *stubIngestEmbedder) BatchEmbedWithPool(ctx context.Context, _ embedding.Embedder, texts []string) ([][]float32, error) {
	return e.BatchEmbed(ctx, texts)
}

type stubEmbeddingModelLoader struct {
	embedder    embedding.Embedder
	err         error
	seenModelID string
	seenTenant  uint64
}

func (l *stubEmbeddingModelLoader) GetEmbeddingModel(ctx context.Context, modelID string) (embedding.Embedder, error) {
	l.seenModelID = modelID
	if tid, ok := ctx.Value(types.TenantIDContextKey).(uint64); ok {
		l.seenTenant = tid
	}
	if l.err != nil {
		return nil, l.err
	}
	return l.embedder, nil
}

func toSet(items []string) map[string]struct{} {
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		set[item] = struct{}{}
	}
	return set
}

func boolPtr(v bool) *bool { return &v }

func TestIngestCatalog_InitialSyncAndEmbeddings(t *testing.T) {
	ctx := context.Background()
	repo := newStubIngestCatalogRepo(true)
	vecStore := newStubIngestVectorStore(true)
	embedder := &stubIngestEmbedder{}
	loader := &stubEmbeddingModelLoader{embedder: embedder}

	conn := &stubIngestConnector{
		snapshot: &connector.CatalogSnapshot{
			Schemas: []connector.SchemaInfo{{Name: "public"}},
			Tables: []connector.TableInfo{
				{
					Schema:      "public",
					Name:        "customers",
					TableType:   connector.TableTypeBaseTable,
					PrimaryKeys: []string{"id"},
					RowCountEst: 100,
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "customers", Name: "id", DataType: "bigint", IsNullable: boolPtr(false), OrdinalPosition: 1},
						{Schema: "public", Table: "customers", Name: "email", DataType: "varchar", IsNullable: boolPtr(true), OrdinalPosition: 2},
					},
				},
				{
					Schema:      "public",
					Name:        "orders",
					TableType:   connector.TableTypeBaseTable,
					PrimaryKeys: []string{"id"},
					RowCountEst: 500,
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "orders", Name: "id", DataType: "bigint", IsNullable: boolPtr(false), OrdinalPosition: 1},
						{Schema: "public", Table: "orders", Name: "customer_id", DataType: "bigint", IsNullable: boolPtr(false), OrdinalPosition: 2},
					},
				},
			},
			ForeignKeys: []connector.ForeignKeyInfo{
				{
					SourceSchema: "public",
					SourceTable:  "orders",
					SourceColumn: "customer_id",
					TargetSchema: "public",
					TargetTable:  "customers",
					TargetColumn: "id",
				},
			},
		},
	}

	db := &types.OntologyDatabase{
		ID:               "db-1",
		TenantID:         42,
		Name:             "sales_pg",
		Dialect:          types.OntologyDialectPostgres,
		EmbeddingModelID: "emb-1",
	}

	res, err := IngestCatalog(ctx, conn, db, IngestConfig{
		CatalogRepo: repo,
		VectorStore: vecStore,
		ModelLoader: loader,
	})
	require.NoError(t, err)
	require.Equal(t, 1, res.SchemaCount)
	require.Equal(t, 2, res.TableCount)
	require.Equal(t, 4, res.ColumnCount)
	require.Equal(t, 1, res.ForeignKeyCount)
	require.Equal(t, 6, res.EmbeddingsWritten)
	require.Equal(t, uint64(42), loader.seenTenant)
	require.Equal(t, "emb-1", loader.seenModelID)

	// Verify table and column vectors include expected identifiers and schema context.
	tableVecCount := 0
	colVecCount := 0
	var ordersTableVec vector.Record
	for _, rec := range vecStore.records {
		switch rec.ObjectType {
		case types.OntologyObjectTypeTable:
			tableVecCount++
			if strings.Contains(rec.Content, "table_name: orders") {
				ordersTableVec = rec
			}
		case types.OntologyObjectTypeColumn:
			colVecCount++
		}
	}
	require.Equal(t, 2, tableVecCount)
	require.Equal(t, 4, colVecCount)
	require.Contains(t, ordersTableVec.Content, "database_name: sales_pg")
	require.Contains(t, ordersTableVec.Content, "schema_name: public")
	require.Contains(t, ordersTableVec.Content, "{name: customer_id, data_type: bigint}")
}

func TestIngestCatalog_DifferentialSyncPreservesCertifiedAndPrunesStale(t *testing.T) {
	ctx := context.Background()
	repo := newStubIngestCatalogRepo(true)
	vecStore := newStubIngestVectorStore(true)
	embedder := &stubIngestEmbedder{}
	loader := &stubEmbeddingModelLoader{embedder: embedder}

	oldTime := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	syncTime := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	// Seed pre-existing catalog with certified descriptions + stale objects/FKs.
	repo.schemas["sch-public"] = &types.OntologySchema{ID: "sch-public", TenantID: 42, DatabaseID: "db-1", Name: "public", CreatedAt: oldTime}
	repo.schemas["sch-legacy"] = &types.OntologySchema{ID: "sch-legacy", TenantID: 42, DatabaseID: "db-1", Name: "legacy", CreatedAt: oldTime}

	repo.tables["tbl-orders"] = &types.OntologyTable{
		ID:                   "tbl-orders",
		TenantID:             42,
		DatabaseID:           "db-1",
		SchemaID:             "sch-public",
		Name:                 "orders",
		Description:          "Curated orders table description",
		DescriptionCertified: true,
		IsJunctionTable:      true,
		CreatedAt:            oldTime,
	}
	repo.tables["tbl-deleted"] = &types.OntologyTable{
		ID:         "tbl-deleted",
		TenantID:   42,
		DatabaseID: "db-1",
		SchemaID:   "sch-legacy",
		Name:       "old_events",
		CreatedAt:  oldTime,
	}

	repo.columns["col-orders-id"] = &types.OntologyColumn{
		ID:                   "col-orders-id",
		TenantID:             42,
		DatabaseID:           "db-1",
		TableID:              "tbl-orders",
		Name:                 "id",
		DataType:             "integer",
		Description:          "Primary order identifier",
		DescriptionCertified: true,
		PIIType:              types.OntologyPIITypeCustom,
		PIIPolicy:            types.OntologyPIIPolicyMask,
		PIICertified:         true,
		SampleValues:         types.JSON(`["1001","1002"]`),
		CreatedAt:            oldTime,
	}
	repo.columns["col-orders-stale"] = &types.OntologyColumn{
		ID:         "col-orders-stale",
		TenantID:   42,
		DatabaseID: "db-1",
		TableID:    "tbl-orders",
		Name:       "dropped_col",
		DataType:   "text",
		CreatedAt:  oldTime,
	}
	repo.columns["col-deleted-id"] = &types.OntologyColumn{
		ID:         "col-deleted-id",
		TenantID:   42,
		DatabaseID: "db-1",
		TableID:    "tbl-deleted",
		Name:       "id",
		DataType:   "bigint",
		CreatedAt:  oldTime,
	}

	// Pre-seed stale FK & stale embeddings that must be pruned after sync.
	repo.foreignKeys["col-orders-stale\x00col-deleted-id"] = &types.OntologyForeignKey{
		TenantID:       42,
		DatabaseID:     "db-1",
		SourceColumnID: "col-orders-stale",
		TargetColumnID: "col-deleted-id",
		LastSeen:       oldTime,
	}
	require.NoError(t, vecStore.UpsertBatch(ctx, []vector.Record{
		{TenantID: 42, DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTable, ObjectID: "tbl-deleted", Content: "stale", Embedding: []float32{1, 0}},
		{TenantID: 42, DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumn, ObjectID: "col-orders-stale", Content: "stale", Embedding: []float32{1, 0}},
		{TenantID: 42, DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTerm, ObjectID: "term-keep", Content: "semantic term", Embedding: []float32{1, 0}},
	}))

	conn := &stubIngestConnector{
		snapshot: &connector.CatalogSnapshot{
			Schemas: []connector.SchemaInfo{{Name: "public"}},
			Tables: []connector.TableInfo{
				{
					Schema:      "public",
					Name:        "orders",
					TableType:   connector.TableTypeBaseTable,
					PrimaryKeys: []string{"id"},
					RowCountEst: 1200,
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "orders", Name: "id", DataType: "bigint", OrdinalPosition: 1},
						{Schema: "public", Table: "orders", Name: "status", DataType: "varchar", OrdinalPosition: 2},
					},
				},
			},
		},
	}

	db := &types.OntologyDatabase{
		ID:               "db-1",
		TenantID:         42,
		Name:             "sales_pg",
		Dialect:          types.OntologyDialectPostgres,
		EmbeddingModelID: "emb-1",
	}

	res, err := IngestCatalog(ctx, conn, db, IngestConfig{
		CatalogRepo: repo,
		VectorStore: vecStore,
		ModelLoader: loader,
		Now:         func() time.Time { return syncTime },
	})
	require.NoError(t, err)
	require.Equal(t, 1, res.SchemaCount)
	require.Equal(t, 1, res.TableCount)
	require.Equal(t, 2, res.ColumnCount)
	require.Equal(t, 0, res.ForeignKeyCount)
	require.Equal(t, 3, res.EmbeddingsWritten)

	// Existing IDs and certified descriptions must be preserved.
	require.Len(t, repo.schemas, 1)
	require.Contains(t, repo.schemas, "sch-public")
	require.NotContains(t, repo.schemas, "sch-legacy")

	require.Len(t, repo.tables, 1)
	require.Equal(t, "tbl-orders", res.Tables[0].ID)
	require.Equal(t, "Curated orders table description", repo.tables["tbl-orders"].Description)
	require.True(t, repo.tables["tbl-orders"].DescriptionCertified)
	require.True(t, repo.tables["tbl-orders"].IsJunctionTable)

	require.NotContains(t, repo.columns, "col-orders-stale")
	require.Equal(t, "Primary order identifier", repo.columns["col-orders-id"].Description)
	require.True(t, repo.columns["col-orders-id"].DescriptionCertified)
	require.Equal(t, types.OntologyPIITypeCustom, repo.columns["col-orders-id"].PIIType)
	require.Equal(t, types.OntologyPIIPolicyMask, repo.columns["col-orders-id"].PIIPolicy)
	require.True(t, repo.columns["col-orders-id"].PIICertified)
	require.Equal(t, "bigint", repo.columns["col-orders-id"].DataType)

	// Stale FK deleted.
	require.Empty(t, repo.foreignKeys)

	// Stale table/column embeddings pruned, while semantic term vector remains untouched.
	require.NotContains(t, vecStore.records, "db-1\x00table\x00tbl-deleted")
	require.NotContains(t, vecStore.records, "db-1\x00column\x00col-orders-stale")
	require.Contains(t, vecStore.records, "db-1\x00term\x00term-keep")

	tableVec := vecStore.records["db-1\x00table\x00tbl-orders"]
	require.Contains(t, tableVec.Content, "table_description: Curated orders table description")
	colVec := vecStore.records["db-1\x00column\x00col-orders-id"]
	require.Contains(t, colVec.Content, "column_description: Primary order identifier")
	require.Contains(t, colVec.Content, "sample_values: 1001, 1002")
}

func TestIngestCatalog_EmbeddingBatchingAndFailureSafety(t *testing.T) {
	ctx := context.Background()
	repo := newStubIngestCatalogRepo(true)
	vecStore := newStubIngestVectorStore(true)

	// Seed an existing vector to prove a failed embed does not wipe prior vectors.
	require.NoError(t, vecStore.UpsertBatch(ctx, []vector.Record{
		{TenantID: 42, DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTable, ObjectID: "prev-tbl", Content: "previous", Embedding: []float32{1, 0}},
	}))

	conn := &stubIngestConnector{
		snapshot: &connector.CatalogSnapshot{
			Schemas: []connector.SchemaInfo{{Name: "public"}},
			Tables: []connector.TableInfo{
				{
					Schema: "public",
					Name:   "items",
					Columns: []connector.ColumnInfo{
						{Schema: "public", Table: "items", Name: "c1", DataType: "int", OrdinalPosition: 1},
						{Schema: "public", Table: "items", Name: "c2", DataType: "int", OrdinalPosition: 2},
						{Schema: "public", Table: "items", Name: "c3", DataType: "int", OrdinalPosition: 3},
						{Schema: "public", Table: "items", Name: "c4", DataType: "int", OrdinalPosition: 4},
					},
				},
			},
		},
	}

	// 1. Missing embedding_model_id fails cleanly.
	_, err := IngestCatalog(ctx, conn, &types.OntologyDatabase{ID: "db-1", TenantID: 42, Name: "db"}, IngestConfig{
		CatalogRepo: repo,
		VectorStore: vecStore,
		ModelLoader: &stubEmbeddingModelLoader{embedder: &stubIngestEmbedder{}},
	})
	require.ErrorIs(t, err, ErrEmbeddingModelRequired)
	require.Contains(t, vecStore.records, "db-1\x00table\x00prev-tbl")

	// 2. Embedder error aborts before pruning existing vectors.
	failEmbedder := &stubIngestEmbedder{err: errors.New("embedding API timeout")}
	_, err = IngestCatalog(ctx, conn, &types.OntologyDatabase{ID: "db-1", TenantID: 42, Name: "db", EmbeddingModelID: "emb-1"}, IngestConfig{
		CatalogRepo:    repo,
		VectorStore:    vecStore,
		ModelLoader:    &stubEmbeddingModelLoader{embedder: failEmbedder},
		EmbedBatchSize: 2,
	})
	require.ErrorContains(t, err, "embedding API timeout")
	require.Contains(t, vecStore.records, "db-1\x00table\x00prev-tbl")

	// 3. Batch size = 2 across 1 table + 4 columns = 5 items => 3 BatchEmbed calls (2, 2, 1).
	batchEmbedder := &stubIngestEmbedder{}
	res, err := IngestCatalog(ctx, conn, &types.OntologyDatabase{ID: "db-1", TenantID: 42, Name: "db", EmbeddingModelID: "emb-1"}, IngestConfig{
		CatalogRepo:    repo,
		VectorStore:    vecStore,
		ModelLoader:    &stubEmbeddingModelLoader{embedder: batchEmbedder},
		EmbedBatchSize: 2,
	})
	require.NoError(t, err)
	require.Equal(t, 5, res.EmbeddingsWritten)
	require.Len(t, batchEmbedder.batches, 3)
	require.Len(t, batchEmbedder.batches[0], 2)
	require.Len(t, batchEmbedder.batches[1], 2)
	require.Len(t, batchEmbedder.batches[2], 1)
	require.NotContains(t, vecStore.records, "db-1\x00table\x00prev-tbl")
}

func TestIngestCatalog_LiteDegradation(t *testing.T) {
	ctx := context.Background()
	repo := newStubIngestCatalogRepo(false)
	_, err := IngestCatalog(ctx, &stubIngestConnector{}, &types.OntologyDatabase{
		ID:       "db-1",
		TenantID: 1,
		Name:     "db",
	}, IngestConfig{CatalogRepo: repo})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
}

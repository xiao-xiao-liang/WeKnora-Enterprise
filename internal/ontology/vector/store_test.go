package vector

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newVectorPostgresMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{
		SkipDefaultTransaction: true,
	})
	require.NoError(t, err)
	return db, mock
}

func newVectorSQLiteDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func TestStore_LiteDegradation(t *testing.T) {
	ctx := context.Background()
	sqliteDB := newVectorSQLiteDB(t)

	for _, tc := range []struct {
		name string
		db   *gorm.DB
	}{
		{name: "nil db", db: nil},
		{name: "sqlite db", db: sqliteDB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := NewStore(tc.db)
			require.False(t, store.IsAvailable())

			require.ErrorIs(t, store.UpsertBatch(ctx, []Record{{
				TenantID:   1,
				DatabaseID: "db-1",
				ObjectType: types.OntologyObjectTypeTable,
				ObjectID:   "tbl-1",
				Content:    "orders",
				Embedding:  []float32{0.1, 0.2},
			}}), types.ErrOntologyUnavailable)

			require.ErrorIs(t, store.DeleteByDatabase(ctx, 1, "db-1"), types.ErrOntologyUnavailable)
			require.ErrorIs(t, store.DeleteByObjectTypeNotIn(ctx, 1, "db-1", types.OntologyObjectTypeTable, []string{"tbl-1"}), types.ErrOntologyUnavailable)
			require.ErrorIs(t, store.DeleteByObjectIDs(ctx, 1, "db-1", types.OntologyObjectTypeSQLAttribute, []string{"attr-1"}), types.ErrOntologyUnavailable)

			_, err := store.Search(ctx, []float32{0.1, 0.2}, SearchFilter{TenantID: 1}, 5)
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
		})
	}
}

func TestStore_ValidationErrors(t *testing.T) {
	ctx := context.Background()
	db, _ := newVectorPostgresMockDB(t)
	store := newStoreWithOptions(db, false, nil)

	require.NoError(t, store.UpsertBatch(ctx, nil))
	require.Error(t, store.UpsertBatch(ctx, []Record{{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTable, ObjectID: "t1", Embedding: []float32{1}}}))
	require.Error(t, store.UpsertBatch(ctx, []Record{{TenantID: 1, ObjectType: types.OntologyObjectTypeTable, ObjectID: "t1", Embedding: []float32{1}}}))
	require.Error(t, store.UpsertBatch(ctx, []Record{{TenantID: 1, DatabaseID: "db-1", ObjectType: "bad_type", ObjectID: "t1", Embedding: []float32{1}}}))
	require.Error(t, store.UpsertBatch(ctx, []Record{{TenantID: 1, DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTable, Embedding: []float32{1}}}))
	require.Error(t, store.UpsertBatch(ctx, []Record{{TenantID: 1, DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTable, ObjectID: "t1"}}))

	require.Error(t, store.DeleteByObjectTypeNotIn(ctx, 1, "db-1", "invalid", nil))

	require.Error(t, store.DeleteByObjectIDs(ctx, 0, "db-1", types.OntologyObjectTypeSQLAttribute, []string{"attr-1"}))
	require.Error(t, store.DeleteByObjectIDs(ctx, 1, "  ", types.OntologyObjectTypeSQLAttribute, []string{"attr-1"}))
	require.Error(t, store.DeleteByObjectIDs(ctx, 1, "db-1", "invalid", []string{"attr-1"}))
	require.NoError(t, store.DeleteByObjectIDs(ctx, 1, "db-1", types.OntologyObjectTypeSQLAttribute, nil))
	require.NoError(t, store.DeleteByObjectIDs(ctx, 1, "db-1", types.OntologyObjectTypeSQLAttribute, []string{"", "   "}))

	_, err := store.Search(ctx, []float32{1}, SearchFilter{}, 5)
	require.Error(t, err)
	_, err = store.Search(ctx, nil, SearchFilter{TenantID: 1}, 5)
	require.Error(t, err)

	hits, err := store.Search(ctx, []float32{1, 0}, SearchFilter{TenantID: 1}, 0)
	require.NoError(t, err)
	require.Empty(t, hits)
}

func TestStore_IngestBatchDedupAndHNSWScheduling(t *testing.T) {
	ctx := context.Background()
	db, mock := newVectorPostgresMockDB(t)

	var mu sync.Mutex
	builtDims := make([]int, 0)
	doneCh := make(chan int, 4)

	store := newStoreWithOptions(db, true, func(dim int) {
		mu.Lock()
		builtDims = append(builtDims, dim)
		mu.Unlock()
		doneCh <- dim
	})

	// Duplicate (database_id, object_type, object_id) keeps only the last entry so PostgreSQL
	// ON CONFLICT DO UPDATE never hits "affect row a second time".
	records := []Record{
		{
			TenantID:   10,
			DatabaseID: "db-1",
			ObjectType: types.OntologyObjectTypeTable,
			ObjectID:   "tbl-1",
			Content:    "old orders text",
			Embedding:  []float32{0.1, 0.2, 0.3},
		},
		{
			TenantID:   10,
			DatabaseID: "db-1",
			ObjectType: types.OntologyObjectTypeTable,
			ObjectID:   "tbl-1",
			Content:    "new orders text",
			Embedding:  []float32{0.4, 0.5, 0.6},
		},
		{
			TenantID:   10,
			DatabaseID: "db-1",
			ObjectType: types.OntologyObjectTypeColumn,
			ObjectID:   "col-1",
			Content:    "order_id",
			Embedding:  []float32{0.7, 0.8, 0.9},
		},
	}

	mock.ExpectExec(`INSERT INTO "ont_embeddings" .* ON CONFLICT \("database_id","object_type","object_id"\) DO UPDATE SET .*`).
		WillReturnResult(sqlmock.NewResult(0, 2))

	require.NoError(t, store.UpsertBatch(ctx, records))
	require.NoError(t, mock.ExpectationsWereMet())

	select {
	case dim := <-doneCh:
		require.Equal(t, 3, dim)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for HNSW index scheduling")
	}

	// Second write of the same dimension must not re-schedule index build.
	mock.ExpectExec(`INSERT INTO "ont_embeddings" .* ON CONFLICT \("database_id","object_type","object_id"\) DO UPDATE SET .*`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, store.UpsertBatch(ctx, []Record{records[2]}))
	require.NoError(t, mock.ExpectationsWereMet())

	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	require.Equal(t, []int{3}, builtDims)
	mu.Unlock()
}

func TestStore_CreateHNSWIndexSequenceAndDimensionLimit(t *testing.T) {
	db, mock := newVectorPostgresMockDB(t)
	store := newStoreWithOptions(db, true, nil)

	// Dimensions > 4000 cannot get halfvec HNSW index and return nil without issuing DDL.
	require.NoError(t, store.createHNSWIndex(maxHNSWHalfvecDimension+1))

	mock.ExpectQuery(`SELECT pg_try_advisory_lock\(\$1, \$2\)`).
		WithArgs(ontHNSWAdvisoryLockKey, 1536).
		WillReturnRows(sqlmock.NewRows([]string{"pg_try_advisory_lock"}).AddRow(true))
	mock.ExpectQuery(`FROM pg_index i`).
		WithArgs("%halfvec(1536)%", "(dimension = 1536)").
		WillReturnRows(sqlmock.NewRows([]string{"name", "valid"}))
	mock.ExpectExec(`SET statement_timeout = 0`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`CREATE INDEX CONCURRENTLY IF NOT EXISTS ont_embeddings_embedding_idx_1536 ON ont_embeddings USING hnsw \(\(embedding::halfvec\(1536\)\) halfvec_cosine_ops\) WITH \(m = 16, ef_construction = 64\) WHERE \(dimension = 1536\)`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(`SELECT indisvalid`).
		WithArgs("%halfvec(1536)%", "(dimension = 1536)", "ont_embeddings_embedding_idx_1536").
		WillReturnRows(sqlmock.NewRows([]string{"indisvalid"}).AddRow(true))
	mock.ExpectExec(`RESET statement_timeout`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`SELECT pg_advisory_unlock\(\$1, \$2\)`).
		WithArgs(ontHNSWAdvisoryLockKey, 1536).
		WillReturnResult(sqlmock.NewResult(0, 0))

	require.NoError(t, store.createHNSWIndex(1536))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStore_DeleteHelpers(t *testing.T) {
	ctx := context.Background()
	db, mock := newVectorPostgresMockDB(t)
	store := newStoreWithOptions(db, false, nil)

	mock.ExpectExec(`DELETE FROM "ont_embeddings" WHERE \(tenant_id = \$1 AND database_id = \$2\) AND object_type IN \(\$3,\$4\)`).
		WithArgs(uint64(10), "db-1", types.OntologyObjectTypeTable, types.OntologyObjectTypeColumn).
		WillReturnResult(sqlmock.NewResult(0, 5))
	require.NoError(t, store.DeleteByDatabase(ctx, 10, "db-1", types.OntologyObjectTypeTable, types.OntologyObjectTypeColumn))

	mock.ExpectExec(`DELETE FROM "ont_embeddings" WHERE \(tenant_id = \$1 AND database_id = \$2 AND object_type = \$3\) AND object_id NOT IN \(\$4,\$5\)`).
		WithArgs(uint64(10), "db-1", types.OntologyObjectTypeTable, "tbl-1", "tbl-2").
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, store.DeleteByObjectTypeNotIn(ctx, 10, "db-1", types.OntologyObjectTypeTable, []string{"tbl-1", "tbl-2"}))

	// Empty keep list deletes all rows of that object_type in that database.
	mock.ExpectExec(`DELETE FROM "ont_embeddings" WHERE tenant_id = \$1 AND database_id = \$2 AND object_type = \$3`).
		WithArgs(uint64(10), "db-1", types.OntologyObjectTypeColumn).
		WillReturnResult(sqlmock.NewResult(0, 2))
	require.NoError(t, store.DeleteByObjectTypeNotIn(ctx, 10, "db-1", types.OntologyObjectTypeColumn, nil))

	// DeleteByObjectIDs trims, deduplicates, enforces tenant/database/type isolation, and propagates errors.
	mock.ExpectExec(`DELETE FROM "ont_embeddings" WHERE tenant_id = \$1 AND database_id = \$2 AND object_type = \$3 AND object_id IN \(\$4,\$5\)`).
		WithArgs(uint64(10), "db-1", types.OntologyObjectTypeSQLAttribute, "attr-1", "attr-2").
		WillReturnResult(sqlmock.NewResult(0, 2))
	require.NoError(t, store.DeleteByObjectIDs(ctx, 10, " db-1 ", types.OntologyObjectTypeSQLAttribute, []string{" attr-1 ", "", "attr-2", "attr-1"}))

	mock.ExpectExec(`DELETE FROM "ont_embeddings" WHERE tenant_id = \$1 AND database_id = \$2 AND object_type = \$3 AND object_id IN \(\$4\)`).
		WithArgs(uint64(10), "db-1", types.OntologyObjectTypeTerm, "term-1").
		WillReturnError(errors.New("db delete failure"))
	err := store.DeleteByObjectIDs(ctx, 10, "db-1", types.OntologyObjectTypeTerm, []string{"term-1"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "db delete failure")

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStore_SearchAndGUCFallback(t *testing.T) {
	ctx := context.Background()
	db, mock := newVectorPostgresMockDB(t)
	store := newStoreWithOptions(db, false, nil)

	queryVec := []float32{0.5, 0.5}
	filter := SearchFilter{
		TenantID:         10,
		DatabaseIDs:      []string{"db-1", "db-2"},
		ObjectTypes:      []string{types.OntologyObjectTypeTable, types.OntologyObjectTypeColumn},
		ExcludeObjectIDs: []string{"tbl-skip"},
		MinScore:         0.75,
	}

	mock.ExpectBegin()
	mock.ExpectExec(`SET LOCAL hnsw\.ef_search = 40`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`SET LOCAL hnsw\.iterative_scan = strict_order`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(`SELECT\s+id, tenant_id, database_id, object_type, object_id, content, dimension,\s+\(1 - distance\) AS score\s+FROM \(\s+SELECT\s+id, tenant_id, database_id, object_type, object_id, content, dimension,\s+embedding::halfvec\(2\) <=> \$1::halfvec\(2\) AS distance\s+FROM ont_embeddings\s+WHERE tenant_id = \$2 AND dimension = \$3 AND database_id IN \(\$4, \$5\) AND object_type IN \(\$6, \$7\) AND object_id NOT IN \(\$8\)\s+ORDER BY embedding::halfvec\(2\) <=> \$1::halfvec\(2\)\s+LIMIT \$9\s+\) AS candidates\s+WHERE distance <= \$10\s+ORDER BY distance ASC\s+LIMIT \$11`).
		WithArgs(sqlmock.AnyArg(), uint64(10), 2, "db-1", "db-2", types.OntologyObjectTypeTable, types.OntologyObjectTypeColumn, "tbl-skip", 20, 0.25, 5).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "object_type", "object_id", "content", "dimension", "score"}).
			AddRow("emb-1", uint64(10), "db-1", types.OntologyObjectTypeTable, "tbl-1", "orders table", 2, 0.92))
	mock.ExpectCommit()

	hits, err := store.Search(ctx, queryVec, filter, 5)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, "tbl-1", hits[0].ObjectID)
	require.InDelta(t, 0.92, hits[0].Score, 1e-6)

	// GUC fallback on older pgvector without hnsw.iterative_scan
	mock.ExpectBegin()
	mock.ExpectExec(`SET LOCAL hnsw\.ef_search = 40`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`SET LOCAL hnsw\.iterative_scan = strict_order`).
		WillReturnError(errors.New(`ERROR: unrecognized configuration parameter "hnsw.iterative_scan"`))
	mock.ExpectRollback()
	mock.ExpectQuery(`embedding::halfvec\(2\) <=> \$1::halfvec\(2\)`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "object_type", "object_id", "content", "dimension", "score"}).
			AddRow("emb-2", uint64(10), "db-1", types.OntologyObjectTypeColumn, "col-1", "total_amount", 2, 0.88))

	hits, err = store.Search(ctx, queryVec, SearchFilter{TenantID: 10, DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumn}, 5)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, "col-1", hits[0].ObjectID)

	require.NoError(t, mock.ExpectationsWereMet())
}

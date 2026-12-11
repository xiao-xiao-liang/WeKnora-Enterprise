package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newOntologyPostgresMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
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

func newOntologySQLiteDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func TestOntologyDatabaseRepository_LiteDegradation(t *testing.T) {
	ctx := context.Background()
	sqliteDB := newOntologySQLiteDB(t)

	for _, tc := range []struct {
		name string
		db   *gorm.DB
	}{
		{name: "nil db", db: nil},
		{name: "sqlite db", db: sqliteDB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := NewOntologyDatabaseRepository(tc.db)
			require.False(t, repo.IsAvailable())

			require.ErrorIs(t, repo.Create(ctx, &types.OntologyDatabase{ID: "db-1", TenantID: 1}), types.ErrOntologyUnavailable)
			_, err := repo.GetByID(ctx, 1, "db-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, err = repo.GetByName(ctx, 1, "prod")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, err = repo.List(ctx, 1)
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.Update(ctx, &types.OntologyDatabase{ID: "db-1", TenantID: 1}), types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.UpdateCompileStatus(ctx, 1, "db-1", types.OntologyCompileStatusRunning, nil), types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.Delete(ctx, 1, "db-1"), types.ErrOntologyUnavailable)
		})
	}
}

func TestOntologyCatalogRepository_LiteDegradation(t *testing.T) {
	ctx := context.Background()
	sqliteDB := newOntologySQLiteDB(t)

	for _, tc := range []struct {
		name string
		db   *gorm.DB
	}{
		{name: "nil db", db: nil},
		{name: "sqlite db", db: sqliteDB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := NewOntologyCatalogRepository(tc.db)
			require.False(t, repo.IsAvailable())

			_, err := repo.ListSchemas(ctx, 1, "db-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.UpsertSchema(ctx, &types.OntologySchema{ID: "s-1", TenantID: 1, DatabaseID: "db-1", Name: "public"}), types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.DeleteSchemasNotIn(ctx, 1, "db-1", nil), types.ErrOntologyUnavailable)

			_, err = repo.ListTables(ctx, 1, "db-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, err = repo.GetTableByID(ctx, 1, "t-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.UpsertTable(ctx, &types.OntologyTable{ID: "t-1", TenantID: 1, DatabaseID: "db-1", SchemaID: "s-1", Name: "orders"}), types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.DeleteTablesNotIn(ctx, 1, "db-1", nil), types.ErrOntologyUnavailable)

			_, err = repo.ListColumnsByTable(ctx, 1, "t-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, err = repo.ListColumnsByDatabase(ctx, 1, "db-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.UpsertColumn(ctx, &types.OntologyColumn{ID: "c-1", TenantID: 1, DatabaseID: "db-1", TableID: "t-1", Name: "id"}), types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.DeleteColumnsNotIn(ctx, 1, "t-1", nil), types.ErrOntologyUnavailable)

			_, err = repo.ListForeignKeys(ctx, 1, "db-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.UpsertForeignKey(ctx, &types.OntologyForeignKey{TenantID: 1, DatabaseID: "db-1", SourceColumnID: "c-1", TargetColumnID: "c-2"}), types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.DeleteStaleForeignKeys(ctx, 1, "db-1", time.Now()), types.ErrOntologyUnavailable)

			_, err = repo.GetLatestCompilationRun(ctx, 1, "db-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, err = repo.ListCompilationRuns(ctx, 1, "db-1", 10)
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
		})
	}
}

func TestOntologyDatabaseRepository_PostgresCRUDAndTenantIsolation(t *testing.T) {
	ctx := context.Background()
	db, mock := newOntologyPostgresMockDB(t)
	repo := NewOntologyDatabaseRepository(db)
	require.True(t, repo.IsAvailable())

	now := time.Now().UTC()
	entity := &types.OntologyDatabase{
		ID:                   "db-1",
		TenantID:             100,
		Name:                 "sales-pg",
		Dialect:              types.OntologyDialectPostgres,
		ConnectionCiphertext: "enc:v1:cipher",
		Host:                 "db.example.com",
		Port:                 5432,
		DatabaseName:         "sales",
		Username:             "ro",
		SSLMode:              "prefer",
		SchemaWhitelist:      types.OntologyStringList{"public"},
		CompileStatus:        types.OntologyCompileStatusIdle,
		CreatedAt:            now,
		UpdatedAt:            now,
	}

	// Create 正常路径与唯一约束冲突映射（SchemaWhitelist 等带 default 标签字段会触发 Postgres RETURNING）
	mock.ExpectQuery(`INSERT INTO "ont_databases"`).
		WillReturnRows(sqlmock.NewRows([]string{"schema_whitelist"}).AddRow(`["public"]`))
	require.NoError(t, repo.Create(ctx, entity))

	mock.ExpectQuery(`INSERT INTO "ont_databases"`).
		WillReturnError(errors.New(`ERROR: duplicate key value violates unique constraint "uq_ont_databases_tenant_name" (SQLSTATE 23505)`))
	require.ErrorIs(t, repo.Create(ctx, entity), types.ErrOntologyDatabaseConflict)

	// GetByID 命中与跨租户 NotFound
	mock.ExpectQuery(`SELECT \* FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2`).
		WithArgs("db-1", uint64(100), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "name", "dialect", "connection_ciphertext", "schema_whitelist"}).
			AddRow("db-1", uint64(100), "sales-pg", "postgres", "enc:v1:cipher", `["public"]`))
	got, err := repo.GetByID(ctx, 100, "db-1")
	require.NoError(t, err)
	require.Equal(t, "sales-pg", got.Name)
	require.Equal(t, types.OntologyStringList{"public"}, got.SchemaWhitelist)

	mock.ExpectQuery(`SELECT \* FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2`).
		WithArgs("db-1", uint64(200), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	_, err = repo.GetByID(ctx, 200, "db-1")
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)

	// List 按 tenant_id 过滤
	mock.ExpectQuery(`SELECT \* FROM "ont_databases" WHERE tenant_id = \$1 ORDER BY created_at DESC, name ASC`).
		WithArgs(uint64(100)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "name"}).
			AddRow("db-1", uint64(100), "sales-pg"))
	items, err := repo.List(ctx, 100)
	require.NoError(t, err)
	require.Len(t, items, 1)

	// Update 携带 tenant_id 且受 RowsAffected==0 保护
	mock.ExpectExec(`UPDATE "ont_databases" SET .* WHERE id = \$14 AND tenant_id = \$15`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.Update(ctx, entity))

	mock.ExpectExec(`UPDATE "ont_databases" SET .* WHERE id = \$14 AND tenant_id = \$15`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	require.ErrorIs(t, repo.Update(ctx, entity), types.ErrOntologyDatabaseNotFound)

	// UpdateCompileStatus 校验与更新
	require.Error(t, repo.UpdateCompileStatus(ctx, 100, "db-1", "invalid", nil))
	finished := time.Now().UTC()
	mock.ExpectExec(`UPDATE "ont_databases" SET .* WHERE id = \$4 AND tenant_id = \$5`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.UpdateCompileStatus(ctx, 100, "db-1", types.OntologyCompileStatusSucceeded, &finished))

	// Delete 跨租户返回 NotFound
	mock.ExpectExec(`DELETE FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2`).
		WithArgs("db-1", uint64(200)).
		WillReturnResult(sqlmock.NewResult(0, 0))
	require.ErrorIs(t, repo.Delete(ctx, 200, "db-1"), types.ErrOntologyDatabaseNotFound)

	mock.ExpectExec(`DELETE FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2`).
		WithArgs("db-1", uint64(100)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.Delete(ctx, 100, "db-1"))

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestOntologyCatalogRepository_PostgresOperations(t *testing.T) {
	ctx := context.Background()
	db, mock := newOntologyPostgresMockDB(t)
	repo := NewOntologyCatalogRepository(db)
	require.True(t, repo.IsAvailable())

	// UpsertTable 保护 description_certified = true 不被覆盖
	mock.ExpectQuery(`INSERT INTO "ont_tables".*ON CONFLICT \("schema_id","name"\) DO UPDATE SET.*CASE WHEN ont_tables\.description_certified THEN ont_tables\.description ELSE EXCLUDED\.description END`).
		WillReturnRows(sqlmock.NewRows([]string{"pk"}).AddRow(`["id"]`))
	require.NoError(t, repo.UpsertTable(ctx, &types.OntologyTable{
		ID:         "tbl-1",
		TenantID:   100,
		DatabaseID: "db-1",
		SchemaID:   "sch-1",
		Name:       "orders",
		TableType:  "BASE TABLE",
		PK:         types.OntologyStringList{"id"},
	}))

	// UpsertColumn 保护 description_certified = true 不被覆盖
	mock.ExpectExec(`INSERT INTO "ont_columns".*ON CONFLICT \("table_id","name"\) DO UPDATE SET.*CASE WHEN ont_columns\.description_certified THEN ont_columns\.description ELSE EXCLUDED\.description END`).
		WillReturnResult(sqlmock.NewResult(1, 1))
	require.NoError(t, repo.UpsertColumn(ctx, &types.OntologyColumn{
		ID:         "col-1",
		TenantID:   100,
		DatabaseID: "db-1",
		TableID:    "tbl-1",
		Name:       "id",
		DataType:   "bigint",
	}))

	// DeleteTablesNotIn 空 keepIDs 时按 tenant_id + database_id 清理
	mock.ExpectExec(`DELETE FROM "ont_tables" WHERE tenant_id = \$1 AND database_id = \$2`).
		WithArgs(uint64(100), "db-1").
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.DeleteTablesNotIn(ctx, 100, "db-1", nil))

	// DeleteTablesNotIn 非空 keepIDs 时排除 keepIDs
	mock.ExpectExec(`DELETE FROM "ont_tables" WHERE \(tenant_id = \$1 AND database_id = \$2\) AND id NOT IN \(\$3\)`).
		WithArgs(uint64(100), "db-1", "tbl-1").
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.DeleteTablesNotIn(ctx, 100, "db-1", []string{"tbl-1"}))

	// GetLatestCompilationRun 返回 nil 而不是报错
	mock.ExpectQuery(`SELECT \* FROM "ont_compilation_runs" WHERE tenant_id = \$1 AND database_id = \$2 ORDER BY created_at DESC`).
		WithArgs(uint64(100), "db-1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	run, err := repo.GetLatestCompilationRun(ctx, 100, "db-1")
	require.NoError(t, err)
	require.Nil(t, run)

	require.NoError(t, mock.ExpectationsWereMet())
}

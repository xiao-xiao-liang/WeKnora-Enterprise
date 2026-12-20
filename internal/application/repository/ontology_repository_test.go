package repository

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/ontology/compiler"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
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
			_, err = repo.ListScheduledDatabases(ctx)
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.UpdateScheduleState(ctx, 1, "db-1", nil, nil, ""), types.ErrOntologyUnavailable)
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
			require.ErrorIs(t, repo.UpdateColumnProfile(ctx, &types.OntologyColumn{ID: "c-1", TenantID: 1}), types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.DeleteColumnsNotIn(ctx, 1, "t-1", nil), types.ErrOntologyUnavailable)

			_, err = repo.ListForeignKeys(ctx, 1, "db-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.UpsertForeignKey(ctx, &types.OntologyForeignKey{TenantID: 1, DatabaseID: "db-1", SourceColumnID: "c-1", TargetColumnID: "c-2"}), types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.DeleteStaleForeignKeys(ctx, 1, "db-1", time.Now()), types.ErrOntologyUnavailable)

			require.ErrorIs(t, repo.TryStartCompilationRun(ctx, &types.OntologyCompilationRun{
				ID:         "run-1",
				TenantID:   1,
				DatabaseID: "db-1",
				Mode:       types.OntologyCompileModeIncremental,
				Status:     types.OntologyCompileStatusPending,
			}), types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.CreateCompilationRun(ctx, &types.OntologyCompilationRun{
				ID:         "run-1",
				TenantID:   1,
				DatabaseID: "db-1",
				Mode:       types.OntologyCompileModeIncremental,
				Status:     types.OntologyCompileStatusPending,
			}), types.ErrOntologyUnavailable)
			_, err = repo.GetCompilationRunByID(ctx, 1, "run-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, err = repo.GetActiveCompilationRun(ctx, 1, "db-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.UpdateCompilationRun(ctx, &types.OntologyCompilationRun{
				ID:       "run-1",
				TenantID: 1,
				Status:   types.OntologyCompileStatusRunning,
			}), types.ErrOntologyUnavailable)
			_, err = repo.GetLatestCompilationRun(ctx, 1, "db-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, err = repo.ListCompilationRuns(ctx, 1, "db-1", 10)
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)

			_, err = repo.GetSchemaByID(ctx, 1, "db-1", "s-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, err = repo.GetColumnByID(ctx, 1, "db-1", "c-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, err = repo.UpdateTableGovernance(ctx, 1, "db-1", "t-1", nil, nil, nil)
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, err = repo.UpdateColumnGovernance(ctx, 1, "db-1", "c-1", nil)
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
		ChatModelID:          "chat-1",
		FastChatModelID:      "fast-chat-1",
		EmbeddingModelID:     "emb-1",
		RerankModelID:        "rerank-1",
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
	mock.ExpectExec(`UPDATE "ont_databases" SET .* WHERE id = \$21 AND tenant_id = \$22`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.Update(ctx, entity))

	mock.ExpectExec(`UPDATE "ont_databases" SET .* WHERE id = \$21 AND tenant_id = \$22`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	require.ErrorIs(t, repo.Update(ctx, entity), types.ErrOntologyDatabaseNotFound)

	// ListScheduledDatabases 仅查询已启用且表达式非空的库
	mock.ExpectQuery(`SELECT \* FROM "ont_databases" WHERE sync_enabled = \$1 AND sync_cron <> '' ORDER BY created_at ASC, id ASC`).
		WithArgs(true).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "sync_enabled", "sync_cron"}).
			AddRow("db-1", uint64(100), true, "0 2 * * *"))
	scheduled, err := repo.ListScheduledDatabases(ctx)
	require.NoError(t, err)
	require.Len(t, scheduled, 1)
	require.Equal(t, "db-1", scheduled[0].ID)

	// UpdateScheduleState 携带 tenant_id 与 RowsAffected==0 保护
	nextRun := time.Now().UTC().Add(time.Hour)
	lastRun := time.Now().UTC()
	mock.ExpectExec(`UPDATE "ont_databases" SET .* WHERE id = \$5 AND tenant_id = \$6`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.UpdateScheduleState(ctx, 100, "db-1", &nextRun, &lastRun, ""))

	mock.ExpectExec(`UPDATE "ont_databases" SET .* WHERE id = \$3 AND tenant_id = \$4`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	require.ErrorIs(t, repo.UpdateScheduleState(ctx, 200, "db-1", nil, nil, "err"), types.ErrOntologyDatabaseNotFound)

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

	// UpsertTable 保护 description_certified = true 不被覆盖（含 description 与 is_junction_table）
	mock.ExpectQuery(`INSERT INTO "ont_tables".*ON CONFLICT \("schema_id","name"\) DO UPDATE SET.*CASE WHEN ont_tables\.description_certified THEN ont_tables\.description ELSE EXCLUDED\.description END.*CASE WHEN ont_tables\.description_certified THEN ont_tables\.is_junction_table ELSE EXCLUDED\.is_junction_table END`).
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

	// UpdateColumnProfile 更新画像字段（未认证 PII 时同时受 pii_certified 保护写回 pii_type/pii_policy）
	isUniq := true
	ratio := 1.0
	mock.ExpectExec(`UPDATE "ont_columns" SET .*CASE WHEN pii_certified THEN pii_policy ELSE \$5 END.*CASE WHEN pii_certified THEN pii_type ELSE \$6 END.* WHERE id = \$9 AND tenant_id = \$10`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.UpdateColumnProfile(ctx, &types.OntologyColumn{
		ID:            "col-1",
		TenantID:      100,
		Format:        "YYYY-MM-DD",
		IsUnique:      &isUniq,
		DistinctRatio: &ratio,
		PIIType:       types.OntologyPIITypePhone,
		PIIPolicy:     types.OntologyPIIPolicyMask,
	}))

	// UpdateColumnProfile 当列已人工认证 PII 时，跳过 pii_type/pii_policy 更新
	mock.ExpectExec(`UPDATE "ont_columns" SET .* WHERE id = \$7 AND tenant_id = \$8`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.UpdateColumnProfile(ctx, &types.OntologyColumn{
		ID:            "col-1",
		TenantID:      100,
		Format:        "YYYY-MM-DD",
		IsUnique:      &isUniq,
		DistinctRatio: &ratio,
		PIIType:       types.OntologyPIITypeEmail,
		PIIPolicy:     types.OntologyPIIPolicyAllow,
		PIICertified:  true,
	}))

	// UpdateColumnProfile 校验非法 PII 类型与策略
	require.Error(t, repo.UpdateColumnProfile(ctx, &types.OntologyColumn{
		ID:       "col-1",
		TenantID: 100,
		PIIType:  "invalid_type",
	}))
	require.Error(t, repo.UpdateColumnProfile(ctx, &types.OntologyColumn{
		ID:        "col-1",
		TenantID:  100,
		PIIPolicy: "invalid_policy",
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

	// CreateCompilationRun, GetCompilationRunByID, GetActiveCompilationRun, UpdateCompilationRun
	now := time.Now().UTC()
	newRun := &types.OntologyCompilationRun{
		ID:         "run-1",
		TenantID:   100,
		DatabaseID: "db-1",
		Mode:       types.OntologyCompileModeIncremental,
		Status:     types.OntologyCompileStatusPending,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	mock.ExpectQuery(`INSERT INTO "ont_compilation_runs"`).
		WillReturnRows(sqlmock.NewRows([]string{"mode", "status", "stage", "progress", "error_message", "stats"}).
			AddRow("incremental", "pending", "", 0, "", `{}`))
	require.NoError(t, repo.CreateCompilationRun(ctx, newRun))

	mock.ExpectQuery(`SELECT \* FROM "ont_compilation_runs" WHERE id = \$1 AND tenant_id = \$2`).
		WithArgs("run-1", uint64(100), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "mode", "status"}).
			AddRow("run-1", uint64(100), "db-1", "incremental", "pending"))
	gotRun, err := repo.GetCompilationRunByID(ctx, 100, "run-1")
	require.NoError(t, err)
	require.NotNil(t, gotRun)
	require.Equal(t, "run-1", gotRun.ID)

	mock.ExpectQuery(`SELECT \* FROM "ont_compilation_runs" WHERE tenant_id = \$1 AND database_id = \$2 AND status IN \(\$3,\$4\) ORDER BY created_at DESC`).
		WithArgs(uint64(100), "db-1", types.OntologyCompileStatusPending, types.OntologyCompileStatusRunning, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "status"}).
			AddRow("run-1", uint64(100), "db-1", "pending"))
	activeRun, err := repo.GetActiveCompilationRun(ctx, 100, "db-1")
	require.NoError(t, err)
	require.NotNil(t, activeRun)
	require.Equal(t, "run-1", activeRun.ID)

	newRun.Status = types.OntologyCompileStatusRunning
	newRun.Stage = types.OntologyCompileStageIngest
	newRun.Progress = 0
	mock.ExpectExec(`UPDATE "ont_compilation_runs" SET .* WHERE id = \$9 AND tenant_id = \$10`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.UpdateCompilationRun(ctx, newRun))

	mock.ExpectExec(`UPDATE "ont_compilation_runs" SET .* WHERE id = \$9 AND tenant_id = \$10`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	require.Error(t, repo.UpdateCompilationRun(ctx, newRun))

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestOntologyCatalogRepository_TryStartCompilationRun_AtomicLocking(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()

	makeRun := func(id string) *types.OntologyCompilationRun {
		return &types.OntologyCompilationRun{
			ID:         id,
			TenantID:   100,
			DatabaseID: "db-1",
			Mode:       types.OntologyCompileModeIncremental,
			Status:     types.OntologyCompileStatusPending,
			CreatedAt:  now,
			UpdatedAt:  now,
		}
	}

	t.Run("locks database row FOR UPDATE, inserts run, and updates database status to pending", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologyCatalogRepository(db)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "id","compile_status" FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2 ORDER BY "ont_databases"\."id" LIMIT \$3 FOR UPDATE`).
			WithArgs("db-1", uint64(100), 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "compile_status"}).AddRow("db-1", "idle"))
		mock.ExpectQuery(`SELECT count\(\*\) FROM "ont_compilation_runs" WHERE tenant_id = \$1 AND database_id = \$2 AND status IN \(\$3,\$4\)`).
			WithArgs(uint64(100), "db-1", types.OntologyCompileStatusPending, types.OntologyCompileStatusRunning).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(0)))
		mock.ExpectQuery(`INSERT INTO "ont_compilation_runs"`).
			WillReturnRows(sqlmock.NewRows([]string{"mode", "status", "stage", "progress", "error_message", "stats"}).
				AddRow("incremental", "pending", "", 0, "", `{}`))
		mock.ExpectExec(`UPDATE "ont_databases" SET .* WHERE id = \$3 AND tenant_id = \$4`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		require.NoError(t, repo.TryStartCompilationRun(ctx, makeRun("run-1")))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("rejects and rolls back without INSERT when database status is already active", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologyCatalogRepository(db)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "id","compile_status" FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2 ORDER BY "ont_databases"\."id" LIMIT \$3 FOR UPDATE`).
			WithArgs("db-1", uint64(100), 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "compile_status"}).AddRow("db-1", "running"))
		mock.ExpectRollback()

		err := repo.TryStartCompilationRun(ctx, makeRun("run-2"))
		require.ErrorIs(t, err, types.ErrOntologyCompileInProgress)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("rejects and rolls back without INSERT when active compilation run exists", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologyCatalogRepository(db)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "id","compile_status" FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2 ORDER BY "ont_databases"\."id" LIMIT \$3 FOR UPDATE`).
			WithArgs("db-1", uint64(100), 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "compile_status"}).AddRow("db-1", "idle"))
		mock.ExpectQuery(`SELECT count\(\*\) FROM "ont_compilation_runs" WHERE tenant_id = \$1 AND database_id = \$2 AND status IN \(\$3,\$4\)`).
			WithArgs(uint64(100), "db-1", types.OntologyCompileStatusPending, types.OntologyCompileStatusRunning).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))
		mock.ExpectRollback()

		err := repo.TryStartCompilationRun(ctx, makeRun("run-3"))
		require.ErrorIs(t, err, types.ErrOntologyCompileInProgress)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("returns not found and rolls back when database is missing or belongs to another tenant", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologyCatalogRepository(db)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "id","compile_status" FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2 ORDER BY "ont_databases"\."id" LIMIT \$3 FOR UPDATE`).
			WithArgs("db-1", uint64(100), 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "compile_status"}))
		mock.ExpectRollback()

		err := repo.TryStartCompilationRun(ctx, makeRun("run-4"))
		require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestOntologyCatalogRepository_CancelAndRecoverStalePending(t *testing.T) {
	ctx := context.Background()

	t.Run("Lite mode degrades safely", func(t *testing.T) {
		repo := NewOntologyCatalogRepository(newOntologySQLiteDB(t)).(*ontologyCatalogRepository)
		_, err := repo.CancelPendingCompilationRun(ctx, 1, "db-1", "run-1", "dedup")
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)
		_, err = repo.ClaimPendingCompilationRun(ctx, 1, "db-1", "run-1", time.Now().UTC())
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)
		_, err = repo.RestoreOrphanedPendingDatabaseStatus(ctx, 1, "db-1")
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	})

	t.Run("CancelPendingCompilationRun atomically cancels unstarted run and restores database status", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologyCatalogRepository(db).(*ontologyCatalogRepository)
		lastCompiled := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "id","compile_status","last_compiled_at" FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2 ORDER BY "ont_databases"\."id" LIMIT \$3 FOR UPDATE`).
			WithArgs("db-1", uint64(42), 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "compile_status", "last_compiled_at"}).
				AddRow("db-1", types.OntologyCompileStatusPending, lastCompiled))
		mock.ExpectExec(`UPDATE "ont_compilation_runs" SET .* WHERE id = \$5 AND tenant_id = \$6 AND database_id = \$7 AND status = \$8 AND started_at IS NULL`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(`SELECT count\(\*\) FROM "ont_compilation_runs" WHERE tenant_id = \$1 AND database_id = \$2 AND status IN \(\$3,\$4\)`).
			WithArgs(uint64(42), "db-1", types.OntologyCompileStatusPending, types.OntologyCompileStatusRunning).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		mock.ExpectExec(`UPDATE "ont_databases" SET .* WHERE id = \$3 AND tenant_id = \$4`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		canceled, err := repo.CancelPendingCompilationRun(ctx, 42, "db-1", "run-1", "deduplicated")
		require.NoError(t, err)
		require.True(t, canceled)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("CancelPendingCompilationRun keeps database status when sibling run is active", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologyCatalogRepository(db).(*ontologyCatalogRepository)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "id","compile_status","last_compiled_at" FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2 ORDER BY "ont_databases"\."id" LIMIT \$3 FOR UPDATE`).
			WithArgs("db-1", uint64(42), 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "compile_status", "last_compiled_at"}).
				AddRow("db-1", types.OntologyCompileStatusPending, nil))
		mock.ExpectExec(`UPDATE "ont_compilation_runs" SET .* WHERE id = \$5 AND tenant_id = \$6 AND database_id = \$7 AND status = \$8 AND started_at IS NULL`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(`SELECT count\(\*\) FROM "ont_compilation_runs" WHERE tenant_id = \$1 AND database_id = \$2 AND status IN \(\$3,\$4\)`).
			WithArgs(uint64(42), "db-1", types.OntologyCompileStatusPending, types.OntologyCompileStatusRunning).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectCommit()

		canceled, err := repo.CancelPendingCompilationRun(ctx, 42, "db-1", "run-1", "deduplicated")
		require.NoError(t, err)
		require.True(t, canceled)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("CancelPendingCompilationRun returns false when run was already claimed", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologyCatalogRepository(db).(*ontologyCatalogRepository)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "id","compile_status","last_compiled_at" FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2 ORDER BY "ont_databases"\."id" LIMIT \$3 FOR UPDATE`).
			WithArgs("db-1", uint64(42), 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "compile_status", "last_compiled_at"}).
				AddRow("db-1", types.OntologyCompileStatusRunning, nil))
		mock.ExpectExec(`UPDATE "ont_compilation_runs" SET .* WHERE id = \$5 AND tenant_id = \$6 AND database_id = \$7 AND status = \$8 AND started_at IS NULL`).
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectQuery(`SELECT count\(\*\) FROM "ont_compilation_runs" WHERE tenant_id = \$1 AND database_id = \$2 AND status IN \(\$3,\$4\)`).
			WithArgs(uint64(42), "db-1", types.OntologyCompileStatusPending, types.OntologyCompileStatusRunning).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectCommit()

		canceled, err := repo.CancelPendingCompilationRun(ctx, 42, "db-1", "run-1", "recovered stale pending compilation run")
		require.NoError(t, err)
		require.False(t, canceled)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("ClaimPendingCompilationRun transitions pending run and database to running", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologyCatalogRepository(db).(*ontologyCatalogRepository)
		startedAt := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "id" FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2 ORDER BY "ont_databases"\."id" LIMIT \$3 FOR UPDATE`).
			WithArgs("db-1", uint64(42), 1).
			WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("db-1"))
		mock.ExpectExec(`UPDATE "ont_compilation_runs" SET .* WHERE id = \$8 AND tenant_id = \$9 AND database_id = \$10 AND status = \$11 AND started_at IS NULL`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`UPDATE "ont_databases" SET .* WHERE id = \$3 AND tenant_id = \$4`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		claimed, err := repo.ClaimPendingCompilationRun(ctx, 42, "db-1", "run-1", startedAt)
		require.NoError(t, err)
		require.True(t, claimed)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("ClaimPendingCompilationRun refuses canceled run without touching database status", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologyCatalogRepository(db).(*ontologyCatalogRepository)
		startedAt := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "id" FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2 ORDER BY "ont_databases"\."id" LIMIT \$3 FOR UPDATE`).
			WithArgs("db-1", uint64(42), 1).
			WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("db-1"))
		mock.ExpectExec(`UPDATE "ont_compilation_runs" SET .* WHERE id = \$8 AND tenant_id = \$9 AND database_id = \$10 AND status = \$11 AND started_at IS NULL`).
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()

		claimed, err := repo.ClaimPendingCompilationRun(ctx, 42, "db-1", "run-1", startedAt)
		require.NoError(t, err)
		require.False(t, claimed)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("ClaimPendingCompilationRun returns not found when database is missing", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologyCatalogRepository(db).(*ontologyCatalogRepository)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "id" FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2 ORDER BY "ont_databases"\."id" LIMIT \$3 FOR UPDATE`).
			WithArgs("db-1", uint64(42), 1).
			WillReturnRows(sqlmock.NewRows([]string{"id"}))
		mock.ExpectRollback()

		claimed, err := repo.ClaimPendingCompilationRun(ctx, 42, "db-1", "run-1", time.Now().UTC())
		require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
		require.False(t, claimed)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("RestoreOrphanedPendingDatabaseStatus restores only when no active run exists", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologyCatalogRepository(db).(*ontologyCatalogRepository)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "id","compile_status","last_compiled_at" FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2 ORDER BY "ont_databases"\."id" LIMIT \$3 FOR UPDATE`).
			WithArgs("db-1", uint64(42), 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "compile_status", "last_compiled_at"}).
				AddRow("db-1", types.OntologyCompileStatusPending, nil))
		mock.ExpectQuery(`SELECT count\(\*\) FROM "ont_compilation_runs" WHERE tenant_id = \$1 AND database_id = \$2 AND status IN \(\$3,\$4\)`).
			WithArgs(uint64(42), "db-1", types.OntologyCompileStatusPending, types.OntologyCompileStatusRunning).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		mock.ExpectExec(`UPDATE "ont_databases" SET .* WHERE id = \$3 AND tenant_id = \$4`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		restored, err := repo.RestoreOrphanedPendingDatabaseStatus(ctx, 42, "db-1")
		require.NoError(t, err)
		require.True(t, restored)
		require.NoError(t, mock.ExpectationsWereMet())

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "id","compile_status","last_compiled_at" FROM "ont_databases" WHERE id = \$1 AND tenant_id = \$2 ORDER BY "ont_databases"\."id" LIMIT \$3 FOR UPDATE`).
			WithArgs("db-1", uint64(42), 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "compile_status", "last_compiled_at"}).
				AddRow("db-1", types.OntologyCompileStatusPending, nil))
		mock.ExpectQuery(`SELECT count\(\*\) FROM "ont_compilation_runs" WHERE tenant_id = \$1 AND database_id = \$2 AND status IN \(\$3,\$4\)`).
			WithArgs(uint64(42), "db-1", types.OntologyCompileStatusPending, types.OntologyCompileStatusRunning).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectCommit()

		restored, err = repo.RestoreOrphanedPendingDatabaseStatus(ctx, 42, "db-1")
		require.NoError(t, err)
		require.False(t, restored)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestOntologySemanticRepository_LiteDegradation(t *testing.T) {
	ctx := context.Background()
	sqliteDB := newOntologySQLiteDB(t)
	repo := NewOntologySemanticRepository(sqliteDB)
	require.False(t, repo.IsAvailable())

	_, err := repo.HasNonFallbackTermForTable(ctx, 1, "tbl-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	err = repo.ResetTableUncertifiedSemantics(ctx, 1, "db-1", "tbl-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	err = repo.SetTableJunctionFlag(ctx, 1, "tbl-1", true)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	err = repo.UpdateColumnSemantics(ctx, 1, "col-1", "desc", false)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	_, err = repo.UpsertTableTerm(ctx, "tbl-1", &types.OntologyTerm{TenantID: 1, DatabaseID: "db-1", Name: "orders"})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	err = repo.UpsertColumnAttribute(ctx, &types.OntologyColumnAttribute{
		TenantID: 1, DatabaseID: "db-1", TermID: "t-1", ColumnID: "c-1", Name: "order_id",
	})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	_, err = repo.ListTerms(ctx, 1, "db-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	_, err = repo.ListTableTerms(ctx, 1, "db-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	_, err = repo.ListColumnAttributes(ctx, 1, "db-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	err = repo.UpdateColumnAttributeDescription(ctx, 1, "attr-1", "desc")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	_, err = repo.ListTermFamilies(ctx, 1, "db-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	err = repo.ReplaceTermFamilies(ctx, 1, "db-1", nil)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	_, err = repo.ListSemanticFKs(ctx, 1, "db-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	err = repo.ReplaceSemanticFKs(ctx, 1, "db-1", nil)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	_, err = repo.ListSQLAttributes(ctx, 1, "db-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	_, err = repo.GetTermByID(ctx, 1, "db-1", "term-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = repo.UpdateTermGovernance(ctx, 1, "db-1", "term-1", nil, nil, nil, nil)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = repo.GetColumnAttributeByID(ctx, 1, "db-1", "attr-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = repo.UpdateColumnAttributeGovernance(ctx, 1, "db-1", "attr-1", nil, nil, nil)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = repo.GetTermFamilyByID(ctx, 1, "db-1", "fam-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	require.ErrorIs(t, repo.CreateTermFamily(ctx, &types.OntologyTermFamily{TenantID: 1, DatabaseID: "db-1", Name: "f"}), types.ErrOntologyUnavailable)
	_, err = repo.UpdateTermFamily(ctx, 1, "db-1", "fam-1", nil, nil, nil, nil)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	require.ErrorIs(t, repo.DeleteTermFamily(ctx, 1, "db-1", "fam-1"), types.ErrOntologyUnavailable)
	_, err = repo.GetSemanticFKByID(ctx, 1, "db-1", "fk-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	require.ErrorIs(t, repo.CreateSemanticFK(ctx, &types.OntologySemanticFK{TenantID: 1, DatabaseID: "db-1", SourceColumnID: "c1", TargetColumnID: "c2"}), types.ErrOntologyUnavailable)
	_, err = repo.UpdateSemanticFK(ctx, 1, "db-1", "fk-1", nil, nil, nil)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, _, err = repo.DeleteSemanticFK(ctx, 1, "db-1", "fk-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = repo.GetSQLAttributeByID(ctx, 1, "db-1", "sa-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, _, err = repo.ListSQLAttributesFiltered(ctx, 1, "db-1", "", "", "", 1, 20)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	require.ErrorIs(t, repo.CreateSQLAttribute(ctx, &types.OntologySQLAttribute{TenantID: 1, DatabaseID: "db-1", TermID: "t-1", Name: "n", SQLExpression: "COUNT(*)"}), types.ErrOntologyUnavailable)
	_, err = repo.UpdateSQLAttribute(ctx, 1, "db-1", "sa-1", nil, nil, nil, nil, nil)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	require.ErrorIs(t, repo.DeleteSQLAttribute(ctx, 1, "db-1", "sa-1"), types.ErrOntologyUnavailable)
}

func TestOntologySemanticRepository_PostgresOperations(t *testing.T) {
	ctx := context.Background()

	t.Run("SetTableJunctionFlag protects description_certified and filters tenant_id", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(db)
		require.True(t, repo.IsAvailable())

		mock.ExpectExec(`UPDATE "ont_tables" SET "is_junction_table"=CASE WHEN description_certified THEN is_junction_table ELSE \$1 END,"updated_at"=\$2 WHERE tenant_id = \$3 AND id = \$4`).
			WithArgs(true, sqlmock.AnyArg(), uint64(42), "tbl-1").
			WillReturnResult(sqlmock.NewResult(0, 1))

		require.NoError(t, repo.SetTableJunctionFlag(ctx, 42, "tbl-1", true))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("UpdateColumnSemantics protects description_certified and filters tenant_id", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(db)
		require.True(t, repo.IsAvailable())

		mock.ExpectExec(`UPDATE "ont_columns" SET "description"=CASE WHEN description_certified THEN description ELSE \$1 END,"is_not_useful"=CASE WHEN description_certified THEN is_not_useful ELSE \$2 END,"updated_at"=\$3 WHERE tenant_id = \$4 AND id = \$5`).
			WithArgs("auto desc", true, sqlmock.AnyArg(), uint64(42), "col-1").
			WillReturnResult(sqlmock.NewResult(0, 1))

		require.NoError(t, repo.UpdateColumnSemantics(ctx, 42, "col-1", "auto desc", true))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("UpdateColumnAttributeDescription skips certified attributes and enforces tenant isolation", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(db)

		mock.ExpectExec(`UPDATE "ont_column_attributes" SET "description"=\$1,"updated_at"=\$2 WHERE tenant_id = \$3 AND id = \$4 AND certified = FALSE`).
			WithArgs("One sentence description.", sqlmock.AnyArg(), uint64(42), "attr-1").
			WillReturnResult(sqlmock.NewResult(0, 1))

		require.NoError(t, repo.UpdateColumnAttributeDescription(ctx, 42, "attr-1", "One sentence description."))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("ResetTableUncertifiedSemantics protects terms with sql_attributes or certified column_attributes", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(db)

		mock.ExpectBegin()
		mock.ExpectExec(`DELETE FROM "ont_column_attributes" WHERE tenant_id = \$1 AND database_id = \$2 AND certified = FALSE AND column_id IN \(SELECT "id" FROM "ont_columns" WHERE tenant_id = \$3 AND database_id = \$4 AND table_id = \$5\)`).
			WithArgs(uint64(42), "db-1", uint64(42), "db-1", "tbl-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`DELETE FROM ont_table_terms .* ont_sql_attributes sa .* ont_column_attributes ca .* ca\.certified = TRUE`).
			WithArgs(uint64(42), "tbl-1", uint64(42), "db-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`DELETE FROM ont_terms .* ont_sql_attributes sa .* ont_column_attributes ca .* ca\.certified = TRUE`).
			WithArgs(uint64(42), "db-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		require.NoError(t, repo.ResetTableUncertifiedSemantics(ctx, 42, "db-1", "tbl-1"))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("ListSQLAttributes filters by tenant_id and database_id", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(db)

		mock.ExpectQuery(`SELECT \* FROM "ont_sql_attributes" WHERE tenant_id = \$1 AND database_id = \$2 ORDER BY name ASC, id ASC`).
			WithArgs(uint64(42), "db-1").
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "term_id", "name", "sql_expression", "certified"}).
				AddRow("sa-1", uint64(42), "db-1", "term-1", "total_gmv", "SUM(amount)", true))

		items, err := repo.ListSQLAttributes(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Len(t, items, 1)
		require.Equal(t, "total_gmv", items[0].Name)
		require.True(t, items[0].Certified)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("ReplaceTermFamilies preserves certified families and skips name conflicts", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(db)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT \* FROM "ont_term_families" WHERE tenant_id = \$1 AND database_id = \$2 AND certified = TRUE`).
			WithArgs(uint64(42), "db-1").
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "name", "pattern", "term_ids", "certified"}).
				AddRow("fam-cert", uint64(42), "db-1", "orders", "orders_*", `["term-1"]`, true))
		mock.ExpectExec(`DELETE FROM "ont_term_families" WHERE tenant_id = \$1 AND database_id = \$2 AND certified = FALSE`).
			WithArgs(uint64(42), "db-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(`INSERT INTO "ont_term_families"`).
			WillReturnRows(sqlmock.NewRows([]string{"term_ids", "certified"}).AddRow(`["term-3","term-4"]`, false))
		mock.ExpectCommit()

		err := repo.ReplaceTermFamilies(ctx, 42, "db-1", []*types.OntologyTermFamily{
			{
				ID:      "fam-conflict",
				Name:    "orders",
				Pattern: "orders_*",
				TermIDs: types.OntologyStringList{"term-1", "term-2"},
			},
			{
				ID:        "fam-cert-input",
				Name:      "manual_certified",
				Certified: true,
				TermIDs:   types.OntologyStringList{"term-9"},
			},
			{
				ID:      "fam-2",
				Name:    "invoices",
				Pattern: "invoices_*",
				TermIDs: types.OntologyStringList{"term-3", "term-4"},
			},
		})
		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("ReplaceSemanticFKs preserves manual certified and rejected rows and blocks bidirectional rejected pairs", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(db)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "source_column_id","target_column_id" FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2`).
			WithArgs(uint64(42), "db-1").
			WillReturnRows(sqlmock.NewRows([]string{"source_column_id", "target_column_id"}).
				AddRow("col-m1", "col-m2").
				AddRow("col-r1", "col-r2"))
		mock.ExpectQuery(`SELECT "id","table_id" FROM "ont_columns" WHERE tenant_id = \$1 AND database_id = \$2 AND id IN \(\$3,\$4,\$5,\$6,\$7,\$8\)`).
			WithArgs(uint64(42), "db-1", "col-cust-id", "col-m1", "col-m2", "col-order-cust", "col-r1", "col-r2").
			WillReturnRows(sqlmock.NewRows([]string{"id", "table_id"}).
				AddRow("col-cust-id", "t-customers").
				AddRow("col-m1", "t-orders").
				AddRow("col-m2", "t-users").
				AddRow("col-order-cust", "t-orders").
				AddRow("col-r1", "t-a").
				AddRow("col-r2", "t-b"))
		lockKeys := []int64{
			defaultJoinPairLockKey(42, "db-1", "t-orders", "t-customers"),
			defaultJoinPairLockKey(42, "db-1", "t-orders", "t-users"),
			defaultJoinPairLockKey(42, "db-1", "t-a", "t-b"),
		}
		sort.Slice(lockKeys, func(i, j int) bool { return lockKeys[i] < lockKeys[j] })
		for _, k := range lockKeys {
			mock.ExpectExec(`SELECT pg_advisory_xact_lock\(\$1\)`).
				WithArgs(k).
				WillReturnResult(sqlmock.NewResult(0, 1))
		}
		mock.ExpectQuery(`SELECT \* FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2 AND \(source_type = \$3 OR certified = TRUE OR is_rejected = TRUE OR is_default_join = TRUE\)`).
			WithArgs(uint64(42), "db-1", types.OntologyFKSourceManual).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "source_column_id", "target_column_id", "source_type", "is_data_backed", "is_default_join", "certified", "is_rejected"}).
				AddRow("sfk-manual", uint64(42), "db-1", "col-m1", "col-m2", types.OntologyFKSourceManual, false, true, true, false).
				AddRow("sfk-rej", uint64(42), "db-1", "col-r1", "col-r2", types.OntologyFKSourceInferred, true, false, false, true))
		mock.ExpectExec(`DELETE FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2 AND source_type <> \$3 AND certified = FALSE AND is_rejected = FALSE AND is_default_join = FALSE`).
			WithArgs(uint64(42), "db-1", types.OntologyFKSourceManual).
			WillReturnResult(sqlmock.NewResult(0, 2))
		mock.ExpectExec(`INSERT INTO "ont_semantic_fks"`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		err := repo.ReplaceSemanticFKs(ctx, 42, "db-1", []*types.OntologySemanticFK{
			// Protected manual collision -> skipped
			{
				ID:             "sfk-dup-manual",
				SourceColumnID: "col-m1",
				TargetColumnID: "col-m2",
				SourceType:     types.OntologyFKSourceInferred,
			},
			// Rejected pair in reverse direction -> skipped
			{
				ID:             "sfk-rev-rejected",
				SourceColumnID: "col-r2",
				TargetColumnID: "col-r1",
				SourceType:     types.OntologyFKSourceDeclared,
			},
			// Valid unlocked edge -> inserted
			{
				ID:             "sfk-1",
				SourceColumnID: "col-order-cust",
				TargetColumnID: "col-cust-id",
				SourceType:     types.OntologyFKSourceInferred,
				IsDataBacked:   true,
				IsDefaultJoin:  true,
			},
		})
		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("ReplaceSemanticFKs promotes inactive manual default join without downgrading protected default or touching rejected rows", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(db)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "source_column_id","target_column_id" FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2`).
			WithArgs(uint64(42), "db-1").
			WillReturnRows(sqlmock.NewRows([]string{"source_column_id", "target_column_id"}).
				AddRow("col-c1", "col-c2").
				AddRow("col-m1", "col-m2").
				AddRow("col-r1", "col-r2"))
		mock.ExpectQuery(`SELECT "id","table_id" FROM "ont_columns" WHERE tenant_id = \$1 AND database_id = \$2 AND id IN \(\$3,\$4,\$5,\$6,\$7,\$8\)`).
			WithArgs(uint64(42), "db-1", "col-c1", "col-c2", "col-m1", "col-m2", "col-r1", "col-r2").
			WillReturnRows(sqlmock.NewRows([]string{"id", "table_id"}).
				AddRow("col-c1", "t-c1").
				AddRow("col-c2", "t-c2").
				AddRow("col-m1", "t-m1").
				AddRow("col-m2", "t-m2").
				AddRow("col-r1", "t-r1").
				AddRow("col-r2", "t-r2"))
		lockKeys := []int64{
			defaultJoinPairLockKey(42, "db-1", "t-c1", "t-c2"),
			defaultJoinPairLockKey(42, "db-1", "t-m1", "t-m2"),
			defaultJoinPairLockKey(42, "db-1", "t-r1", "t-r2"),
		}
		sort.Slice(lockKeys, func(i, j int) bool { return lockKeys[i] < lockKeys[j] })
		for _, k := range lockKeys {
			mock.ExpectExec(`SELECT pg_advisory_xact_lock\(\$1\)`).
				WithArgs(k).
				WillReturnResult(sqlmock.NewResult(0, 1))
		}
		mock.ExpectQuery(`SELECT \* FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2 AND \(source_type = \$3 OR certified = TRUE OR is_rejected = TRUE OR is_default_join = TRUE\)`).
			WithArgs(uint64(42), "db-1", types.OntologyFKSourceManual).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "source_column_id", "target_column_id", "source_type", "is_data_backed", "is_default_join", "certified", "is_rejected"}).
				AddRow("sfk-cert-off", uint64(42), "db-1", "col-c1", "col-c2", types.OntologyFKSourceInferred, true, true, true, false).
				AddRow("sfk-manual-on", uint64(42), "db-1", "col-m1", "col-m2", types.OntologyFKSourceManual, false, false, true, false).
				AddRow("sfk-rej", uint64(42), "db-1", "col-r1", "col-r2", types.OntologyFKSourceInferred, true, false, false, true))
		mock.ExpectExec(`DELETE FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2 AND source_type <> \$3 AND certified = FALSE AND is_rejected = FALSE AND is_default_join = FALSE`).
			WithArgs(uint64(42), "db-1", types.OntologyFKSourceManual).
			WillReturnResult(sqlmock.NewResult(0, 0))
		// 不得降级已设为 true 的受保护行 sfk-cert-off；仅允许将未占用的 sfk-manual-on 提升为 true。
		mock.ExpectExec(`UPDATE "ont_semantic_fks" SET "is_default_join"=\$1,"updated_at"=\$2 WHERE tenant_id = \$3 AND database_id = \$4 AND id = \$5 AND is_rejected = FALSE`).
			WithArgs(true, sqlmock.AnyArg(), uint64(42), "db-1", "sfk-manual-on").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		err := repo.ReplaceSemanticFKs(ctx, 42, "db-1", []*types.OntologySemanticFK{
			{
				ID:             "sfk-manual-on",
				SourceColumnID: "col-m1",
				TargetColumnID: "col-m2",
				SourceType:     types.OntologyFKSourceManual,
				IsDefaultJoin:  true,
				Certified:      true,
			},
			{
				ID:             "sfk-cert-off",
				SourceColumnID: "col-c1",
				TargetColumnID: "col-c2",
				SourceType:     types.OntologyFKSourceInferred,
				IsDataBacked:   true,
				IsDefaultJoin:  false,
				Certified:      true,
			},
			{
				ID:             "sfk-rej",
				SourceColumnID: "col-r1",
				TargetColumnID: "col-r2",
				SourceType:     types.OntologyFKSourceInferred,
				IsDefaultJoin:  true,
				IsRejected:     true,
			},
		})
		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestOntologySemanticRepository_CompileToReplaceSemanticFKsPersistsDefaultJoin(t *testing.T) {
	ctx := context.Background()
	dbMeta := &types.OntologyDatabase{
		ID:       "db-c2r",
		TenantID: 55,
	}
	schema := &types.OntologySchema{ID: "sch-1", TenantID: 55, DatabaseID: "db-c2r", Name: "public"}
	tables := []*types.OntologyTable{
		{ID: "t-orders", TenantID: 55, DatabaseID: "db-c2r", SchemaID: "sch-1", Name: "orders"},
		{ID: "t-users", TenantID: 55, DatabaseID: "db-c2r", SchemaID: "sch-1", Name: "users"},
	}
	columns := []*types.OntologyColumn{
		{ID: "c-ord-owner", TenantID: 55, DatabaseID: "db-c2r", TableID: "t-orders", Name: "owner_id", DataType: "bigint"},
		{ID: "c-ord-user", TenantID: 55, DatabaseID: "db-c2r", TableID: "t-orders", Name: "user_id", DataType: "bigint"},
		{ID: "c-usr-id", TenantID: 55, DatabaseID: "db-c2r", TableID: "t-users", Name: "id", DataType: "bigint"},
	}

	t.Run("single manual edge promoted to default join is persisted to postgres", func(t *testing.T) {
		existing := []*types.OntologySemanticFK{
			{
				ID:             "sfk-manual-1",
				TenantID:       55,
				DatabaseID:     "db-c2r",
				SourceColumnID: "c-ord-owner",
				TargetColumnID: "c-usr-id",
				SourceType:     types.OntologyFKSourceManual,
				IsDataBacked:   false,
				IsDefaultJoin:  false,
				Certified:      true,
			},
		}

		res, err := compiler.ResolveSemanticFKs(ctx, nil, dbMeta, compiler.SemanticFKInput{
			Mode:                types.OntologyCompileModeFull,
			Schemas:             []*types.OntologySchema{schema},
			Tables:              tables,
			Columns:             columns,
			ExistingSemanticFKs: existing,
		}, compiler.SemanticFKConfig{})
		require.NoError(t, err)
		require.Len(t, res.SemanticFKs, 1)
		require.True(t, res.SemanticFKs[0].IsDefaultJoin)

		pgDB, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(pgDB)

		pairLockKey := defaultJoinPairLockKey(55, "db-c2r", "t-orders", "t-users")
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "source_column_id","target_column_id" FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2`).
			WithArgs(uint64(55), "db-c2r").
			WillReturnRows(sqlmock.NewRows([]string{"source_column_id", "target_column_id"}).
				AddRow("c-ord-owner", "c-usr-id"))
		mock.ExpectQuery(`SELECT "id","table_id" FROM "ont_columns" WHERE tenant_id = \$1 AND database_id = \$2 AND id IN \(\$3,\$4\)`).
			WithArgs(uint64(55), "db-c2r", "c-ord-owner", "c-usr-id").
			WillReturnRows(sqlmock.NewRows([]string{"id", "table_id"}).
				AddRow("c-ord-owner", "t-orders").
				AddRow("c-usr-id", "t-users"))
		mock.ExpectExec(`SELECT pg_advisory_xact_lock\(\$1\)`).
			WithArgs(pairLockKey).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(`SELECT \* FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2 AND \(source_type = \$3 OR certified = TRUE OR is_rejected = TRUE OR is_default_join = TRUE\)`).
			WithArgs(uint64(55), "db-c2r", types.OntologyFKSourceManual).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "source_column_id", "target_column_id", "source_type", "is_data_backed", "is_default_join", "certified", "is_rejected"}).
				AddRow("sfk-manual-1", uint64(55), "db-c2r", "c-ord-owner", "c-usr-id", types.OntologyFKSourceManual, false, false, true, false))
		mock.ExpectExec(`DELETE FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2 AND source_type <> \$3 AND certified = FALSE AND is_rejected = FALSE AND is_default_join = FALSE`).
			WithArgs(uint64(55), "db-c2r", types.OntologyFKSourceManual).
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectExec(`UPDATE "ont_semantic_fks" SET "is_default_join"=\$1,"updated_at"=\$2 WHERE tenant_id = \$3 AND database_id = \$4 AND id = \$5 AND is_rejected = FALSE`).
			WithArgs(true, sqlmock.AnyArg(), uint64(55), "db-c2r", "sfk-manual-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		require.NoError(t, repo.ReplaceSemanticFKs(ctx, 55, "db-c2r", res.SemanticFKs))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("manual edge competing with declared FK persists default true on manual and false on declared", func(t *testing.T) {
		existing := []*types.OntologySemanticFK{
			{
				ID:             "sfk-manual-1",
				TenantID:       55,
				DatabaseID:     "db-c2r",
				SourceColumnID: "c-ord-owner",
				TargetColumnID: "c-usr-id",
				SourceType:     types.OntologyFKSourceManual,
				IsDataBacked:   false,
				IsDefaultJoin:  false,
				Certified:      true,
			},
		}

		res, err := compiler.ResolveSemanticFKs(ctx, nil, dbMeta, compiler.SemanticFKInput{
			Mode:    types.OntologyCompileModeFull,
			Schemas: []*types.OntologySchema{schema},
			Tables:  tables,
			Columns: columns,
			DeclaredFKs: []*types.OntologyForeignKey{
				{TenantID: 55, DatabaseID: "db-c2r", SourceColumnID: "c-ord-user", TargetColumnID: "c-usr-id"},
			},
			ExistingSemanticFKs: existing,
		}, compiler.SemanticFKConfig{})
		require.NoError(t, err)
		require.Len(t, res.SemanticFKs, 2)
		for _, fk := range res.SemanticFKs {
			if fk.ID == "sfk-manual-1" {
				require.True(t, fk.IsDefaultJoin)
			} else {
				require.Equal(t, types.OntologyFKSourceDeclared, fk.SourceType)
				require.False(t, fk.IsDefaultJoin)
			}
		}

		pgDB, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(pgDB)

		pairLockKey := defaultJoinPairLockKey(55, "db-c2r", "t-orders", "t-users")
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "source_column_id","target_column_id" FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2`).
			WithArgs(uint64(55), "db-c2r").
			WillReturnRows(sqlmock.NewRows([]string{"source_column_id", "target_column_id"}).
				AddRow("c-ord-owner", "c-usr-id"))
		mock.ExpectQuery(`SELECT "id","table_id" FROM "ont_columns" WHERE tenant_id = \$1 AND database_id = \$2 AND id IN \(\$3,\$4,\$5\)`).
			WithArgs(uint64(55), "db-c2r", "c-ord-owner", "c-ord-user", "c-usr-id").
			WillReturnRows(sqlmock.NewRows([]string{"id", "table_id"}).
				AddRow("c-ord-owner", "t-orders").
				AddRow("c-ord-user", "t-orders").
				AddRow("c-usr-id", "t-users"))
		mock.ExpectExec(`SELECT pg_advisory_xact_lock\(\$1\)`).
			WithArgs(pairLockKey).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(`SELECT \* FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2 AND \(source_type = \$3 OR certified = TRUE OR is_rejected = TRUE OR is_default_join = TRUE\)`).
			WithArgs(uint64(55), "db-c2r", types.OntologyFKSourceManual).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "source_column_id", "target_column_id", "source_type", "is_data_backed", "is_default_join", "certified", "is_rejected"}).
				AddRow("sfk-manual-1", uint64(55), "db-c2r", "c-ord-owner", "c-usr-id", types.OntologyFKSourceManual, false, false, true, false))
		mock.ExpectExec(`DELETE FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2 AND source_type <> \$3 AND certified = FALSE AND is_rejected = FALSE AND is_default_join = FALSE`).
			WithArgs(uint64(55), "db-c2r", types.OntologyFKSourceManual).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`UPDATE "ont_semantic_fks" SET "is_default_join"=\$1,"updated_at"=\$2 WHERE tenant_id = \$3 AND database_id = \$4 AND id = \$5 AND is_rejected = FALSE`).
			WithArgs(true, sqlmock.AnyArg(), uint64(55), "db-c2r", "sfk-manual-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`INSERT INTO "ont_semantic_fks"`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		require.NoError(t, repo.ReplaceSemanticFKs(ctx, 55, "db-c2r", res.SemanticFKs))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("stale compile snapshot never downgrades concurrent user default join or inserts competing default", func(t *testing.T) {
		pgDB, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(pgDB)

		pairLockKey := defaultJoinPairLockKey(55, "db-c2r", "t-orders", "t-users")
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "source_column_id","target_column_id" FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2`).
			WithArgs(uint64(55), "db-c2r").
			WillReturnRows(sqlmock.NewRows([]string{"source_column_id", "target_column_id"}).
				AddRow("c-ord-owner", "c-usr-id"))
		mock.ExpectQuery(`SELECT "id","table_id" FROM "ont_columns" WHERE tenant_id = \$1 AND database_id = \$2 AND id IN \(\$3,\$4,\$5\)`).
			WithArgs(uint64(55), "db-c2r", "c-ord-owner", "c-ord-user", "c-usr-id").
			WillReturnRows(sqlmock.NewRows([]string{"id", "table_id"}).
				AddRow("c-ord-owner", "t-orders").
				AddRow("c-ord-user", "t-orders").
				AddRow("c-usr-id", "t-users"))
		mock.ExpectExec(`SELECT pg_advisory_xact_lock\(\$1\)`).
			WithArgs(pairLockKey).
			WillReturnResult(sqlmock.NewResult(0, 1))
		// 数据库中用户已将 sfk-manual-1 设为默认 join=true。
		mock.ExpectQuery(`SELECT \* FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2 AND \(source_type = \$3 OR certified = TRUE OR is_rejected = TRUE OR is_default_join = TRUE\)`).
			WithArgs(uint64(55), "db-c2r", types.OntologyFKSourceManual).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "source_column_id", "target_column_id", "source_type", "is_data_backed", "is_default_join", "certified", "is_rejected"}).
				AddRow("sfk-manual-1", uint64(55), "db-c2r", "c-ord-owner", "c-usr-id", types.OntologyFKSourceManual, false, true, true, false))
		mock.ExpectExec(`DELETE FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2 AND source_type <> \$3 AND certified = FALSE AND is_rejected = FALSE AND is_default_join = FALSE`).
			WithArgs(uint64(55), "db-c2r", types.OntologyFKSourceManual).
			WillReturnResult(sqlmock.NewResult(0, 0))
		// 不得出现 UPDATE 将 sfk-manual-1 降级为 false；且新插入的 declared FK 的 is_default_join 必须被强制置为 false。
		mock.ExpectExec(`INSERT INTO "ont_semantic_fks"`).
			WithArgs(
				"sfk-decl-new", uint64(55), "db-c2r", "c-ord-user", "c-usr-id",
				types.OntologyFKSourceDeclared, false, false, false, false,
				sqlmock.AnyArg(), sqlmock.AnyArg(),
			).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		// 编译器持有陈旧快照：将 sfk-manual-1 标为 false，将 sfk-decl-new 标为 true。
		err := repo.ReplaceSemanticFKs(ctx, 55, "db-c2r", []*types.OntologySemanticFK{
			{
				ID:             "sfk-manual-1",
				SourceColumnID: "c-ord-owner",
				TargetColumnID: "c-usr-id",
				SourceType:     types.OntologyFKSourceManual,
				IsDefaultJoin:  false,
				Certified:      true,
			},
			{
				ID:             "sfk-decl-new",
				SourceColumnID: "c-ord-user",
				TargetColumnID: "c-usr-id",
				SourceType:     types.OntologyFKSourceDeclared,
				IsDefaultJoin:  true,
			},
		})
		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("uncertified user default join is preserved from deletion and blocks competing stale default", func(t *testing.T) {
		pgDB, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(pgDB)

		pairLockKey := defaultJoinPairLockKey(55, "db-c2r", "t-orders", "t-users")
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "source_column_id","target_column_id" FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2`).
			WithArgs(uint64(55), "db-c2r").
			WillReturnRows(sqlmock.NewRows([]string{"source_column_id", "target_column_id"}).
				AddRow("c-ord-owner", "c-usr-id"))
		mock.ExpectQuery(`SELECT "id","table_id" FROM "ont_columns" WHERE tenant_id = \$1 AND database_id = \$2 AND id IN \(\$3,\$4,\$5\)`).
			WithArgs(uint64(55), "db-c2r", "c-ord-owner", "c-ord-user", "c-usr-id").
			WillReturnRows(sqlmock.NewRows([]string{"id", "table_id"}).
				AddRow("c-ord-owner", "t-orders").
				AddRow("c-ord-user", "t-orders").
				AddRow("c-usr-id", "t-users"))
		mock.ExpectExec(`SELECT pg_advisory_xact_lock\(\$1\)`).
			WithArgs(pairLockKey).
			WillReturnResult(sqlmock.NewResult(0, 1))
		// 库内存在未认证但用户刚设为默认的外键 sfk-uncert-default。
		mock.ExpectQuery(`SELECT \* FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2 AND \(source_type = \$3 OR certified = TRUE OR is_rejected = TRUE OR is_default_join = TRUE\)`).
			WithArgs(uint64(55), "db-c2r", types.OntologyFKSourceManual).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "source_column_id", "target_column_id", "source_type", "is_data_backed", "is_default_join", "certified", "is_rejected"}).
				AddRow("sfk-uncert-default", uint64(55), "db-c2r", "c-ord-owner", "c-usr-id", types.OntologyFKSourceInferred, true, true, false, false))
		mock.ExpectExec(`DELETE FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2 AND source_type <> \$3 AND certified = FALSE AND is_rejected = FALSE AND is_default_join = FALSE`).
			WithArgs(uint64(55), "db-c2r", types.OntologyFKSourceManual).
			WillReturnResult(sqlmock.NewResult(0, 0))
		// 竞争边 sfk-decl-competing 必须被强制降级为 is_default_join = false。
		mock.ExpectExec(`INSERT INTO "ont_semantic_fks"`).
			WithArgs(
				"sfk-decl-competing", uint64(55), "db-c2r", "c-ord-user", "c-usr-id",
				types.OntologyFKSourceDeclared, false, false, false, false,
				sqlmock.AnyArg(), sqlmock.AnyArg(),
			).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		err := repo.ReplaceSemanticFKs(ctx, 55, "db-c2r", []*types.OntologySemanticFK{
			{
				ID:             "sfk-decl-competing",
				SourceColumnID: "c-ord-user",
				TargetColumnID: "c-usr-id",
				SourceType:     types.OntologyFKSourceDeclared,
				IsDefaultJoin:  true,
			},
		})
		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestOntologyGovernanceRepositories_PostgresOperations(t *testing.T) {
	ctx := context.Background()

	t.Run("Catalog governance methods enforce tenant and database scoping", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologyCatalogRepository(db)

		mock.ExpectQuery(`SELECT \* FROM "ont_schemas" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
			WithArgs("sch-1", uint64(42), "db-other", 1).
			WillReturnRows(sqlmock.NewRows([]string{"id"}))
		_, err := repo.GetSchemaByID(ctx, 42, "db-other", "sch-1")
		require.ErrorIs(t, err, types.ErrOntologyObjectNotFound)

		desc := "Verified orders table"
		cert := true
		mock.ExpectExec(`UPDATE "ont_tables" SET .* WHERE id = \$4 AND tenant_id = \$5 AND database_id = \$6`).
			WithArgs(desc, cert, sqlmock.AnyArg(), "tbl-1", uint64(42), "db-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(`SELECT \* FROM "ont_tables" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
			WithArgs("tbl-1", uint64(42), "db-1", 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "schema_id", "name", "description", "description_certified"}).
				AddRow("tbl-1", uint64(42), "db-1", "sch-1", "orders", desc, true))
		tbl, err := repo.UpdateTableGovernance(ctx, 42, "db-1", "tbl-1", &desc, &cert, nil)
		require.NoError(t, err)
		require.Equal(t, desc, tbl.Description)
		require.True(t, tbl.DescriptionCertified)

		// Cross-DB update returns ErrOntologyObjectNotFound on zero RowsAffected.
		mock.ExpectExec(`UPDATE "ont_columns" SET .* WHERE id = \$4 AND tenant_id = \$5 AND database_id = \$6`).
			WithArgs(desc, cert, sqlmock.AnyArg(), "col-1", uint64(42), "db-other").
			WillReturnResult(sqlmock.NewResult(0, 0))
		_, err = repo.UpdateColumnGovernance(ctx, 42, "db-other", "col-1", &interfaces.OntologyColumnGovernancePatch{
			Description:          &desc,
			DescriptionCertified: &cert,
		})
		require.ErrorIs(t, err, types.ErrOntologyObjectNotFound)

		// UpdateColumnGovernance persists PII type, policy, certified flag, and atomic sample/distinct scrub.
		piiType := types.OntologyPIITypePhone
		piiPolicy := types.OntologyPIIPolicyBlock
		piiCert := true
		mock.ExpectExec(`UPDATE "ont_columns" SET "distinct_values"=\$1,"pii_certified"=\$2,"pii_policy"=\$3,"pii_type"=\$4,"sample_values"=\$5,"updated_at"=\$6 WHERE id = \$7 AND tenant_id = \$8 AND database_id = \$9`).
			WithArgs(nil, true, piiPolicy, piiType, nil, sqlmock.AnyArg(), "col-1", uint64(42), "db-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(`SELECT \* FROM "ont_columns" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
			WithArgs("col-1", uint64(42), "db-1", 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "table_id", "name", "pii_type", "pii_policy", "pii_certified"}).
				AddRow("col-1", uint64(42), "db-1", "tbl-1", "mobile", piiType, piiPolicy, true))
		col, err := repo.UpdateColumnGovernance(ctx, 42, "db-1", "col-1", &interfaces.OntologyColumnGovernancePatch{
			PIIType:             &piiType,
			PIIPolicy:           &piiPolicy,
			PIICertified:        &piiCert,
			UpdateSampleValues:  true,
			SampleValues:        nil,
			ClearDistinctValues: true,
		})
		require.NoError(t, err)
		require.Equal(t, types.OntologyPIITypePhone, col.PIIType)
		require.Equal(t, types.OntologyPIIPolicyBlock, col.PIIPolicy)
		require.True(t, col.PIICertified)

		badType := "passport"
		_, err = repo.UpdateColumnGovernance(ctx, 42, "db-1", "col-1", &interfaces.OntologyColumnGovernancePatch{
			PIIType: &badType,
		})
		require.Error(t, err)

		badPolicy := "encrypt"
		_, err = repo.UpdateColumnGovernance(ctx, 42, "db-1", "col-1", &interfaces.OntologyColumnGovernancePatch{
			PIIPolicy: &badPolicy,
		})
		require.Error(t, err)

		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("Semantic governance methods handle conflicts, not-found, and DeleteSemanticFK hard vs soft", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(db)

		// CreateSemanticFK conflict mapping
		mock.ExpectExec(`INSERT INTO "ont_semantic_fks"`).
			WillReturnError(errors.New(`ERROR: duplicate key value violates unique constraint "uq_ont_semantic_fks_src_tgt" (SQLSTATE 23505)`))
		err := repo.CreateSemanticFK(ctx, &types.OntologySemanticFK{
			ID:             "fk-1",
			TenantID:       42,
			DatabaseID:     "db-1",
			SourceColumnID: "col-1",
			TargetColumnID: "col-2",
			SourceType:     types.OntologyFKSourceManual,
		})
		require.ErrorIs(t, err, types.ErrOntologySemanticFKConflict)

		// UpdateSemanticFK with is_rejected=true forces is_default_join=false
		rej := true
		mock.ExpectExec(`UPDATE "ont_semantic_fks" SET "is_default_join"=\$1,"is_rejected"=\$2,"updated_at"=\$3 WHERE id = \$4 AND tenant_id = \$5 AND database_id = \$6`).
			WithArgs(false, true, sqlmock.AnyArg(), "fk-1", uint64(42), "db-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(`SELECT \* FROM "ont_semantic_fks" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
			WithArgs("fk-1", uint64(42), "db-1", 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "is_default_join", "is_rejected"}).
				AddRow("fk-1", uint64(42), "db-1", false, true))
		fk, err := repo.UpdateSemanticFK(ctx, 42, "db-1", "fk-1", nil, nil, &rej)
		require.NoError(t, err)
		require.True(t, fk.IsRejected)
		require.False(t, fk.IsDefaultJoin)

		// CreateSemanticFK with is_default_join=true acquires shared pair advisory lock and clears competing default joins inside the same tx.
		pairLockKey := defaultJoinPairLockKey(42, "db-1", "tbl-orders", "tbl-customers")
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "id","table_id" FROM "ont_columns" WHERE tenant_id = \$1 AND database_id = \$2 AND id IN \(\$3,\$4\)`).
			WithArgs(uint64(42), "db-1", "col-src", "col-tgt").
			WillReturnRows(sqlmock.NewRows([]string{"id", "table_id"}).
				AddRow("col-src", "tbl-orders").
				AddRow("col-tgt", "tbl-customers"))
		mock.ExpectExec(`SELECT pg_advisory_xact_lock\(\$1\)`).
			WithArgs(pairLockKey).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`UPDATE ont_semantic_fks SET is_default_join = FALSE`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`INSERT INTO "ont_semantic_fks"`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		require.NoError(t, repo.CreateSemanticFK(ctx, &types.OntologySemanticFK{
			ID:             "fk-default-create",
			TenantID:       42,
			DatabaseID:     "db-1",
			SourceColumnID: "col-src",
			TargetColumnID: "col-tgt",
			SourceType:     types.OntologyFKSourceManual,
			IsDefaultJoin:  true,
		}))

		// UpdateSemanticFK with is_default_join=true acquires the exact same pair advisory lock (order-independent) and locks the FK row before clearing competitors.
		tTrue := true
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT "source_column_id","target_column_id" FROM "ont_semantic_fks" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
			WithArgs("fk-default-upd", uint64(42), "db-1", 1).
			WillReturnRows(sqlmock.NewRows([]string{"source_column_id", "target_column_id"}).
				AddRow("col-tgt", "col-src"))
		mock.ExpectQuery(`SELECT "id","table_id" FROM "ont_columns" WHERE tenant_id = \$1 AND database_id = \$2 AND id IN \(\$3,\$4\)`).
			WithArgs(uint64(42), "db-1", "col-src", "col-tgt").
			WillReturnRows(sqlmock.NewRows([]string{"id", "table_id"}).
				AddRow("col-src", "tbl-orders").
				AddRow("col-tgt", "tbl-customers"))
		mock.ExpectExec(`SELECT pg_advisory_xact_lock\(\$1\)`).
			WithArgs(pairLockKey).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(`SELECT \* FROM "ont_semantic_fks" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3 ORDER BY "ont_semantic_fks"\."id" LIMIT \$4 FOR UPDATE`).
			WithArgs("fk-default-upd", uint64(42), "db-1", 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "source_column_id", "target_column_id", "is_default_join", "is_rejected"}).
				AddRow("fk-default-upd", uint64(42), "db-1", "col-tgt", "col-src", false, false))
		mock.ExpectExec(`UPDATE ont_semantic_fks SET is_default_join = FALSE`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`UPDATE "ont_semantic_fks" SET "is_default_join"=\$1,"updated_at"=\$2 WHERE id = \$3 AND tenant_id = \$4 AND database_id = \$5`).
			WithArgs(true, sqlmock.AnyArg(), "fk-default-upd", uint64(42), "db-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		updDefaultFK, err := repo.UpdateSemanticFK(ctx, 42, "db-1", "fk-default-upd", &tTrue, nil, nil)
		require.NoError(t, err)
		require.True(t, updDefaultFK.IsDefaultJoin)

		// DeleteSemanticFK hard deletes manual edges
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT \* FROM "ont_semantic_fks" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
			WithArgs("fk-manual", uint64(42), "db-1", 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "source_type"}).
				AddRow("fk-manual", uint64(42), "db-1", types.OntologyFKSourceManual))
		mock.ExpectExec(`DELETE FROM "ont_semantic_fks" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
			WithArgs("fk-manual", uint64(42), "db-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		hardDeleted, updatedFK, err := repo.DeleteSemanticFK(ctx, 42, "db-1", "fk-manual")
		require.NoError(t, err)
		require.True(t, hardDeleted)
		require.Nil(t, updatedFK)

		// DeleteSemanticFK soft rejects declared/inferred edges
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT \* FROM "ont_semantic_fks" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
			WithArgs("fk-inf", uint64(42), "db-1", 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "source_type", "is_default_join", "is_rejected"}).
				AddRow("fk-inf", uint64(42), "db-1", types.OntologyFKSourceInferred, true, false))
		mock.ExpectExec(`UPDATE "ont_semantic_fks" SET "is_default_join"=\$1,"is_rejected"=\$2,"updated_at"=\$3 WHERE id = \$4 AND tenant_id = \$5 AND database_id = \$6`).
			WithArgs(false, true, sqlmock.AnyArg(), "fk-inf", uint64(42), "db-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		hardDeleted, updatedFK, err = repo.DeleteSemanticFK(ctx, 42, "db-1", "fk-inf")
		require.NoError(t, err)
		require.False(t, hardDeleted)
		require.NotNil(t, updatedFK)
		require.True(t, updatedFK.IsRejected)
		require.False(t, updatedFK.IsDefaultJoin)

		// CreateTermFamily conflict mapping
		mock.ExpectQuery(`INSERT INTO "ont_term_families"`).
			WillReturnError(errors.New(`ERROR: duplicate key value violates unique constraint "uq_ont_term_families_db_name" (SQLSTATE 23505)`))
		err = repo.CreateTermFamily(ctx, &types.OntologyTermFamily{
			ID:         "fam-1",
			TenantID:   42,
			DatabaseID: "db-1",
			Name:       "orders",
			TermIDs:    types.OntologyStringList{"term-1"},
		})
		require.ErrorIs(t, err, types.ErrOntologyTermFamilyConflict)

		// DeleteTermFamily cross-DB not found
		mock.ExpectExec(`DELETE FROM "ont_term_families" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
			WithArgs("fam-1", uint64(42), "db-other").
			WillReturnResult(sqlmock.NewResult(0, 0))
		require.ErrorIs(t, repo.DeleteTermFamily(ctx, 42, "db-other", "fam-1"), types.ErrOntologyObjectNotFound)

		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("SQL attribute repository methods enforce scoping, filters, and conflict mapping", func(t *testing.T) {
		db, mock := newOntologyPostgresMockDB(t)
		repo := NewOntologySemanticRepository(db)

		// GetSQLAttributeByID cross-DB not found
		mock.ExpectQuery(`SELECT \* FROM "ont_sql_attributes" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
			WithArgs("sa-1", uint64(42), "db-other", 1).
			WillReturnError(gorm.ErrRecordNotFound)
		_, err := repo.GetSQLAttributeByID(ctx, 42, "db-other", "sa-1")
		require.ErrorIs(t, err, types.ErrOntologyObjectNotFound)

		// CreateSQLAttribute conflict mapping
		mock.ExpectExec(`INSERT INTO "ont_sql_attributes"`).
			WillReturnError(errors.New(`ERROR: duplicate key value violates unique constraint "uq_ont_sql_attributes_term_name" (SQLSTATE 23505)`))
		err = repo.CreateSQLAttribute(ctx, &types.OntologySQLAttribute{
			ID:            "sa-1",
			TenantID:      42,
			DatabaseID:    "db-1",
			TermID:        "term-1",
			Name:          "gmv",
			SQLExpression: "SUM(amount)",
		})
		require.ErrorIs(t, err, types.ErrOntologySQLAttributeConflict)

		// ListSQLAttributesFiltered with term_id, certified, search, pagination
		mock.ExpectQuery(`SELECT count\(\*\) FROM "ont_sql_attributes" WHERE \(tenant_id = \$1 AND database_id = \$2\) AND term_id = \$3 AND certified = \$4 AND \(LOWER\(name\) LIKE \$5 ESCAPE '\\' OR LOWER\(description\) LIKE \$6 ESCAPE '\\' OR LOWER\(sql_expression\) LIKE \$7 ESCAPE '\\'\)`).
			WithArgs(uint64(42), "db-1", "term-1", true, "%gmv\\%%", "%gmv\\%%", "%gmv\\%%").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectQuery(`SELECT \* FROM "ont_sql_attributes" WHERE \(tenant_id = \$1 AND database_id = \$2\) AND term_id = \$3 AND certified = \$4 AND \(LOWER\(name\) LIKE \$5 ESCAPE '\\' OR LOWER\(description\) LIKE \$6 ESCAPE '\\' OR LOWER\(sql_expression\) LIKE \$7 ESCAPE '\\'\) ORDER BY certified DESC, name ASC, id ASC LIMIT \$8`).
			WithArgs(uint64(42), "db-1", "term-1", true, "%gmv\\%%", "%gmv\\%%", "%gmv\\%%", 10).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "term_id", "name", "sql_expression", "certified"}).
				AddRow("sa-1", uint64(42), "db-1", "term-1", "gmv%", "SUM(amount)", true))
		items, total, err := repo.ListSQLAttributesFiltered(ctx, 42, "db-1", "term-1", "certified", "GMV%", 1, 10)
		require.NoError(t, err)
		require.Equal(t, 1, total)
		require.Len(t, items, 1)
		require.Equal(t, "gmv%", items[0].Name)

		// UpdateSQLAttribute succeeds and reloads
		certTrue := true
		newName := "net_gmv"
		mock.ExpectExec(`UPDATE "ont_sql_attributes" SET "certified"=\$1,"name"=\$2,"updated_at"=\$3 WHERE id = \$4 AND tenant_id = \$5 AND database_id = \$6`).
			WithArgs(true, "net_gmv", sqlmock.AnyArg(), "sa-1", uint64(42), "db-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(`SELECT \* FROM "ont_sql_attributes" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
			WithArgs("sa-1", uint64(42), "db-1", 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "term_id", "name", "certified"}).
				AddRow("sa-1", uint64(42), "db-1", "term-1", "net_gmv", true))
		updatedSA, err := repo.UpdateSQLAttribute(ctx, 42, "db-1", "sa-1", nil, &newName, nil, nil, &certTrue)
		require.NoError(t, err)
		require.Equal(t, "net_gmv", updatedSA.Name)
		require.True(t, updatedSA.Certified)

		// UpdateSQLAttribute cross-DB not found
		mock.ExpectExec(`UPDATE "ont_sql_attributes" SET "name"=\$1,"updated_at"=\$2 WHERE id = \$3 AND tenant_id = \$4 AND database_id = \$5`).
			WithArgs("x", sqlmock.AnyArg(), "sa-1", uint64(42), "db-other").
			WillReturnResult(sqlmock.NewResult(0, 0))
		xName := "x"
		_, err = repo.UpdateSQLAttribute(ctx, 42, "db-other", "sa-1", nil, &xName, nil, nil, nil)
		require.ErrorIs(t, err, types.ErrOntologyObjectNotFound)

		// DeleteSQLAttribute cross-DB not found then success
		mock.ExpectExec(`DELETE FROM "ont_sql_attributes" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
			WithArgs("sa-1", uint64(42), "db-other").
			WillReturnResult(sqlmock.NewResult(0, 0))
		require.ErrorIs(t, repo.DeleteSQLAttribute(ctx, 42, "db-other", "sa-1"), types.ErrOntologyObjectNotFound)

		mock.ExpectExec(`DELETE FROM "ont_sql_attributes" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
			WithArgs("sa-1", uint64(42), "db-1").
			WillReturnResult(sqlmock.NewResult(0, 1))
		require.NoError(t, repo.DeleteSQLAttribute(ctx, 42, "db-1", "sa-1"))

		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestOntologyMiningRepository_LiteDegradation(t *testing.T) {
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
			repo := NewOntologyMiningRepository(tc.db)
			require.False(t, repo.IsAvailable())

			require.ErrorIs(t, repo.CreateRun(ctx, &types.OntologyQueryHistoryRun{
				ID: "r-1", TenantID: 1, DatabaseID: "db-1",
				SourceType: types.OntologyMiningSourceUpload, Status: types.OntologyMiningRunStatusPending,
			}), types.ErrOntologyUnavailable)
			_, err := repo.GetRunByID(ctx, 1, "db-1", "r-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.UpdateRun(ctx, &types.OntologyQueryHistoryRun{
				ID: "r-1", TenantID: 1, DatabaseID: "db-1", Status: types.OntologyMiningRunStatusRunning,
			}), types.ErrOntologyUnavailable)
			_, _, err = repo.ListRuns(ctx, 1, "db-1", 1, 20)
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			require.ErrorIs(t, repo.UpsertCandidate(ctx, &types.OntologyMiningCandidate{
				ID: "c-1", TenantID: 1, DatabaseID: "db-1", RunID: "r-1",
				CandidateType: types.OntologyMiningCandidateTypeSemanticFK, Fingerprint: "fp-1",
			}), types.ErrOntologyUnavailable)
			_, err = repo.GetCandidateByID(ctx, 1, "db-1", "c-1")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, _, err = repo.ListCandidates(ctx, 1, "db-1", "", "", 1, 20)
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, err = repo.UpdateCandidateReview(ctx, 1, "db-1", "c-1", types.OntologyMiningCandidateStatusAccepted, "u-1", "", "obj-1", time.Now())
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, err = repo.AcceptCandidateAsSemanticFK(ctx, 1, "db-1", "c-1", "u-1", time.Now(), &types.OntologySemanticFK{
				SourceColumnID: "col-1", TargetColumnID: "col-2",
			}, "tbl-1", "tbl-2")
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
			_, err = repo.AcceptCandidateAsSQLAttribute(ctx, 1, "db-1", "c-1", "u-1", time.Now(), &types.OntologySQLAttribute{
				TermID: "term-1", Name: "gmv", SQLExpression: "SUM(amount)",
			})
			require.ErrorIs(t, err, types.ErrOntologyUnavailable)
		})
	}
}

func TestOntologyMiningRepository_PostgresOperations(t *testing.T) {
	ctx := context.Background()
	db, mock := newOntologyPostgresMockDB(t)
	repo := NewOntologyMiningRepository(db)
	require.True(t, repo.IsAvailable())

	// CreateRun（nil Stats 必须初始化为空 map 防止写 NULL）
	run := &types.OntologyQueryHistoryRun{
		ID:         "run-1",
		TenantID:   42,
		DatabaseID: "db-1",
		SourceType: types.OntologyMiningSourceUpload,
		Status:     types.OntologyMiningRunStatusPending,
	}
	mock.ExpectQuery(`INSERT INTO "ont_query_history_runs"`).
		WillReturnRows(sqlmock.NewRows([]string{"stats"}).AddRow(`{}`))
	require.NoError(t, repo.CreateRun(ctx, run))
	require.NotNil(t, run.Stats)

	// Invalid enum rejected before DB call
	require.Error(t, repo.CreateRun(ctx, &types.OntologyQueryHistoryRun{
		ID: "run-bad", TenantID: 42, DatabaseID: "db-1",
		SourceType: "invalid", Status: types.OntologyMiningRunStatusPending,
	}))

	// GetRunByID 命中与跨租户/跨库 NotFound
	mock.ExpectQuery(`SELECT \* FROM "ont_query_history_runs" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
		WithArgs("run-1", uint64(42), "db-1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "source_type", "status"}).
			AddRow("run-1", uint64(42), "db-1", "upload", "pending"))
	gotRun, err := repo.GetRunByID(ctx, 42, "db-1", "run-1")
	require.NoError(t, err)
	require.Equal(t, "run-1", gotRun.ID)

	mock.ExpectQuery(`SELECT \* FROM "ont_query_history_runs" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
		WithArgs("run-1", uint64(99), "db-1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	_, err = repo.GetRunByID(ctx, 99, "db-1", "run-1")
	require.ErrorIs(t, err, types.ErrOntologyMiningRunNotFound)

	// UpdateRun 携带 tenant_id 与 database_id
	run.Status = types.OntologyMiningRunStatusSucceeded
	run.TotalQueries = 12
	run.ParsedQueries = 10
	mock.ExpectExec(`UPDATE "ont_query_history_runs" SET .* WHERE id = \$11 AND tenant_id = \$12 AND database_id = \$13`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.UpdateRun(ctx, run))

	mock.ExpectExec(`UPDATE "ont_query_history_runs" SET .* WHERE id = \$11 AND tenant_id = \$12 AND database_id = \$13`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	require.ErrorIs(t, repo.UpdateRun(ctx, run), types.ErrOntologyMiningRunNotFound)

	// ListRuns 分页查询
	mock.ExpectQuery(`SELECT count\(\*\) FROM "ont_query_history_runs" WHERE tenant_id = \$1 AND database_id = \$2`).
		WithArgs(uint64(42), "db-1").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(`SELECT \* FROM "ont_query_history_runs" WHERE tenant_id = \$1 AND database_id = \$2 ORDER BY created_at DESC, id DESC LIMIT \$3`).
		WithArgs(uint64(42), "db-1", 10).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "status"}).
			AddRow("run-1", uint64(42), "db-1", "succeeded"))
	runs, totalRuns, err := repo.ListRuns(ctx, 42, "db-1", 1, 10)
	require.NoError(t, err)
	require.Equal(t, 1, totalRuns)
	require.Len(t, runs, 1)

	// UpsertCandidate 初始状态限制：禁止直接以 accepted/rejected 或非法状态插入，且不触发任何 SQL
	for _, badStatus := range []string{
		types.OntologyMiningCandidateStatusAccepted,
		types.OntologyMiningCandidateStatusRejected,
		"unknown",
	} {
		err := repo.UpsertCandidate(ctx, &types.OntologyMiningCandidate{
			ID:            "cand-bad-status",
			TenantID:      42,
			DatabaseID:    "db-1",
			RunID:         "run-1",
			CandidateType: types.OntologyMiningCandidateTypeSemanticFK,
			Fingerprint:   "fp-orders-users",
			Status:        badStatus,
		})
		require.Error(t, err, "expected status %q to be rejected", badStatus)
		require.Contains(t, err.Error(), "pending")
	}

	// UpsertCandidate 归属校验：跨租户/跨库 run_id 直接返回 ErrOntologyMiningRunNotFound，不触发 INSERT
	badOwnerCand := &types.OntologyMiningCandidate{
		ID:            "cand-bad-owner",
		TenantID:      99,
		DatabaseID:    "db-1",
		RunID:         "run-1",
		CandidateType: types.OntologyMiningCandidateTypeSemanticFK,
		Fingerprint:   "fp-orders-users",
	}
	mock.ExpectQuery(`SELECT "id" FROM "ont_query_history_runs" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
		WithArgs("run-1", uint64(99), "db-1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	require.ErrorIs(t, repo.UpsertCandidate(ctx, badOwnerCand), types.ErrOntologyMiningRunNotFound)

	// UpsertCandidate 先校验 run 归属，再以 ON CONFLICT ... DO UPDATE ... WHERE 限定同租户且 status = 'pending'
	cand := &types.OntologyMiningCandidate{
		ID:                "cand-1",
		TenantID:          42,
		DatabaseID:        "db-1",
		RunID:             "run-1",
		CandidateType:     types.OntologyMiningCandidateTypeSemanticFK,
		Fingerprint:       "fp-orders-users",
		SampleSQLRedacted: "SELECT * FROM orders o JOIN users u ON o.user_id = u.id",
	}
	mock.ExpectQuery(`SELECT "id" FROM "ont_query_history_runs" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
		WithArgs("run-1", uint64(42), "db-1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("run-1"))
	mock.ExpectQuery(`INSERT INTO "ont_mining_candidates".*ON CONFLICT \("database_id","candidate_type","fingerprint"\) DO UPDATE SET.*"run_id"="excluded"\."run_id".*WHERE ont_mining_candidates\.tenant_id = EXCLUDED\.tenant_id AND ont_mining_candidates\.status = \$`).
		WillReturnRows(sqlmock.NewRows([]string{"payload"}).AddRow(`{}`))
	require.NoError(t, repo.UpsertCandidate(ctx, cand))
	require.Equal(t, types.OntologyMiningCandidateStatusPending, cand.Status)
	require.NotNil(t, cand.Payload)
	require.Equal(t, 1, cand.Frequency)

	// GetCandidateByID 跨库返回 NotFound
	mock.ExpectQuery(`SELECT \* FROM "ont_mining_candidates" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
		WithArgs("cand-1", uint64(42), "db-other", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	_, err = repo.GetCandidateByID(ctx, 42, "db-other", "cand-1")
	require.ErrorIs(t, err, types.ErrOntologyMiningCandidateNotFound)

	// ListCandidates 筛选与分页
	mock.ExpectQuery(`SELECT count\(\*\) FROM "ont_mining_candidates" WHERE \(tenant_id = \$1 AND database_id = \$2\) AND status = \$3 AND candidate_type = \$4`).
		WithArgs(uint64(42), "db-1", "pending", "semantic_fk").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(`SELECT \* FROM "ont_mining_candidates" WHERE \(tenant_id = \$1 AND database_id = \$2\) AND status = \$3 AND candidate_type = \$4 ORDER BY frequency DESC, created_at DESC, id DESC LIMIT \$5`).
		WithArgs(uint64(42), "db-1", "pending", "semantic_fk", 20).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "candidate_type", "status", "frequency"}).
			AddRow("cand-1", uint64(42), "db-1", "semantic_fk", "pending", 5))
	cands, totalCands, err := repo.ListCandidates(ctx, 42, "db-1", "pending", "semantic_fk", 1, 20)
	require.NoError(t, err)
	require.Equal(t, 1, totalCands)
	require.Len(t, cands, 1)

	// ListCandidates 非法筛选值拦截
	_, _, err = repo.ListCandidates(ctx, 42, "db-1", "bad-status", "", 1, 20)
	require.Error(t, err)

	// UpdateCandidateReview 非法状态拦截
	_, err = repo.UpdateCandidateReview(ctx, 42, "db-1", "cand-1", "pending", "admin-1", "", "", time.Now())
	require.Error(t, err)

	// UpdateCandidateReview 采纳并重载（严格限制 status = 'pending'）
	reviewedAt := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	mock.ExpectExec(`UPDATE "ont_mining_candidates" SET .* WHERE id = \$7 AND tenant_id = \$8 AND database_id = \$9 AND status = \$10`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT \* FROM "ont_mining_candidates" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
		WithArgs("cand-1", uint64(42), "db-1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "status", "reviewed_by", "accepted_object_id"}).
			AddRow("cand-1", uint64(42), "db-1", "accepted", "admin-1", "sfk-1"))
	reviewed, err := repo.UpdateCandidateReview(ctx, 42, "db-1", "cand-1", types.OntologyMiningCandidateStatusAccepted, "admin-1", "", "sfk-1", reviewedAt)
	require.NoError(t, err)
	require.Equal(t, types.OntologyMiningCandidateStatusAccepted, reviewed.Status)
	require.Equal(t, "sfk-1", reviewed.AcceptedObjectID)

	// UpdateCandidateReview 已被其他请求审阅返回 ErrOntologyMiningCandidateAlreadyReviewed
	mock.ExpectExec(`UPDATE "ont_mining_candidates" SET .* WHERE id = \$7 AND tenant_id = \$8 AND database_id = \$9 AND status = \$10`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(`SELECT "status" FROM "ont_mining_candidates" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
		WithArgs("cand-1", uint64(42), "db-1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("accepted"))
	_, err = repo.UpdateCandidateReview(ctx, 42, "db-1", "cand-1", types.OntologyMiningCandidateStatusRejected, "admin-2", "noise", "", reviewedAt)
	require.ErrorIs(t, err, types.ErrOntologyMiningCandidateAlreadyReviewed)

	// UpdateCandidateReview 拒绝跨租户未命中返回 NotFound
	mock.ExpectExec(`UPDATE "ont_mining_candidates" SET .* WHERE id = \$7 AND tenant_id = \$8 AND database_id = \$9 AND status = \$10`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(`SELECT "status" FROM "ont_mining_candidates" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3`).
		WithArgs("cand-1", uint64(99), "db-1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"status"}))
	_, err = repo.UpdateCandidateReview(ctx, 99, "db-1", "cand-1", types.OntologyMiningCandidateStatusRejected, "admin-2", "noise", "", reviewedAt)
	require.ErrorIs(t, err, types.ErrOntologyMiningCandidateNotFound)

	// defaultJoinPairLockKey 必须对表对顺序对称，且按租户/库/表对隔离。
	lockKey := defaultJoinPairLockKey(42, "db-1", "tbl-orders", "tbl-customers")
	require.Equal(t, lockKey, defaultJoinPairLockKey(42, "db-1", "tbl-customers", "tbl-orders"))
	require.NotEqual(t, lockKey, defaultJoinPairLockKey(99, "db-1", "tbl-orders", "tbl-customers"))
	require.NotEqual(t, lockKey, defaultJoinPairLockKey(42, "db-2", "tbl-orders", "tbl-customers"))
	require.NotEqual(t, lockKey, defaultJoinPairLockKey(42, "db-1", "tbl-orders", "tbl-products"))

	// AcceptCandidateAsSemanticFK 单事务成功提交（FOR UPDATE -> 咨询锁串行化 -> 清理竞争默认 join -> INSERT FK -> UPDATE candidate accepted）
	fk := &types.OntologySemanticFK{
		ID:             "sfk-tx-1",
		SourceColumnID: "col-src",
		TargetColumnID: "col-tgt",
		SourceType:     types.OntologyFKSourceManual,
		IsDataBacked:   true,
		IsDefaultJoin:  true,
		Certified:      true,
	}
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "ont_mining_candidates" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3 ORDER BY "ont_mining_candidates"\."id" LIMIT \$4 FOR UPDATE`).
		WithArgs("cand-fk", uint64(42), "db-1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "candidate_type", "status"}).
			AddRow("cand-fk", uint64(42), "db-1", "semantic_fk", "pending"))
	mock.ExpectExec(`SELECT pg_advisory_xact_lock\(\$1\)`).
		WithArgs(lockKey).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE ont_semantic_fks SET is_default_join = FALSE`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO "ont_semantic_fks"`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE "ont_mining_candidates" SET .* WHERE id = \$7 AND tenant_id = \$8 AND database_id = \$9 AND status = \$10`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	acceptedFKCand, err := repo.AcceptCandidateAsSemanticFK(ctx, 42, "db-1", "cand-fk", "admin-1", reviewedAt, fk, "tbl-orders", "tbl-customers")
	require.NoError(t, err)
	require.Equal(t, types.OntologyMiningCandidateStatusAccepted, acceptedFKCand.Status)
	require.Equal(t, "sfk-tx-1", acceptedFKCand.AcceptedObjectID)

	// AcceptCandidateAsSemanticFK 候选已被审核 -> 回滚并返回 ErrOntologyMiningCandidateAlreadyReviewed
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "ont_mining_candidates" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3 ORDER BY "ont_mining_candidates"\."id" LIMIT \$4 FOR UPDATE`).
		WithArgs("cand-fk", uint64(42), "db-1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "candidate_type", "status"}).
			AddRow("cand-fk", uint64(42), "db-1", "semantic_fk", "rejected"))
	mock.ExpectRollback()
	_, err = repo.AcceptCandidateAsSemanticFK(ctx, 42, "db-1", "cand-fk", "admin-1", reviewedAt, &types.OntologySemanticFK{
		ID: "sfk-tx-2", SourceColumnID: "col-src", TargetColumnID: "col-tgt",
	}, "tbl-orders", "tbl-customers")
	require.ErrorIs(t, err, types.ErrOntologyMiningCandidateAlreadyReviewed)

	// AcceptCandidateAsSemanticFK 唯一约束冲突 -> 整笔回滚并返回 ErrOntologySemanticFKConflict
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "ont_mining_candidates" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3 ORDER BY "ont_mining_candidates"\."id" LIMIT \$4 FOR UPDATE`).
		WithArgs("cand-fk", uint64(42), "db-1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "candidate_type", "status"}).
			AddRow("cand-fk", uint64(42), "db-1", "semantic_fk", "pending"))
	mock.ExpectExec(`INSERT INTO "ont_semantic_fks"`).
		WillReturnError(errors.New(`ERROR: duplicate key value violates unique constraint "uq_ont_semantic_fks_src_tgt" (SQLSTATE 23505)`))
	mock.ExpectRollback()
	_, err = repo.AcceptCandidateAsSemanticFK(ctx, 42, "db-1", "cand-fk", "admin-1", reviewedAt, &types.OntologySemanticFK{
		ID: "sfk-tx-dup", SourceColumnID: "col-src", TargetColumnID: "col-tgt",
	}, "tbl-orders", "tbl-customers")
	require.ErrorIs(t, err, types.ErrOntologySemanticFKConflict)

	// AcceptCandidateAsSQLAttribute 单事务成功提交
	attr := &types.OntologySQLAttribute{
		ID:            "sa-tx-1",
		TermID:        "term-order",
		Name:          "net_rev",
		Description:   "net revenue",
		SQLExpression: "sum(amount * 0.9)",
		Certified:     true,
	}
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "ont_mining_candidates" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3 ORDER BY "ont_mining_candidates"\."id" LIMIT \$4 FOR UPDATE`).
		WithArgs("cand-sa", uint64(42), "db-1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "candidate_type", "status"}).
			AddRow("cand-sa", uint64(42), "db-1", "sql_attribute", "pending"))
	mock.ExpectExec(`INSERT INTO "ont_sql_attributes"`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE "ont_mining_candidates" SET .* WHERE id = \$7 AND tenant_id = \$8 AND database_id = \$9 AND status = \$10`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	acceptedAttrCand, err := repo.AcceptCandidateAsSQLAttribute(ctx, 42, "db-1", "cand-sa", "admin-1", reviewedAt, attr)
	require.NoError(t, err)
	require.Equal(t, types.OntologyMiningCandidateStatusAccepted, acceptedAttrCand.Status)
	require.Equal(t, "sa-tx-1", acceptedAttrCand.AcceptedObjectID)

	// AcceptCandidateAsSQLAttribute 唯一约束冲突 -> 整笔回滚并返回 ErrOntologySQLAttributeConflict
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "ont_mining_candidates" WHERE id = \$1 AND tenant_id = \$2 AND database_id = \$3 ORDER BY "ont_mining_candidates"\."id" LIMIT \$4 FOR UPDATE`).
		WithArgs("cand-sa", uint64(42), "db-1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "candidate_type", "status"}).
			AddRow("cand-sa", uint64(42), "db-1", "sql_attribute", "pending"))
	mock.ExpectExec(`INSERT INTO "ont_sql_attributes"`).
		WillReturnError(errors.New(`ERROR: duplicate key value violates unique constraint "uq_ont_sql_attributes_term_name" (SQLSTATE 23505)`))
	mock.ExpectRollback()
	_, err = repo.AcceptCandidateAsSQLAttribute(ctx, 42, "db-1", "cand-sa", "admin-1", reviewedAt, &types.OntologySQLAttribute{
		ID: "sa-tx-dup", TermID: "term-order", Name: "net_rev", SQLExpression: "sum(amount * 0.9)",
	})
	require.ErrorIs(t, err, types.ErrOntologySQLAttributeConflict)

	require.NoError(t, mock.ExpectationsWereMet())
}

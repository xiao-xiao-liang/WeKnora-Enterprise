package database

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4/source"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/stretchr/testify/require"
)

var postgresOntologyTables = []string{
	"ont_databases",
	"ont_schemas",
	"ont_tables",
	"ont_columns",
	"ont_foreign_keys",
	"ont_terms",
	"ont_table_terms",
	"ont_term_families",
	"ont_column_attributes",
	"ont_semantic_fks",
	"ont_sql_attributes",
	"ont_compilation_runs",
	"ont_embeddings",
}

func TestSQLiteMigrationsExcludeOntologyTables(t *testing.T) {
	repoRoot := sqliteRepoRoot(t)
	chdirAndRestore(t, repoRoot)

	dbPath := filepath.Join(t.TempDir(), "lite-ontology.db")
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{SQLiteDBPath: dbPath}))
	// 重复执行验证迁移幂等性
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{SQLiteDBPath: dbPath}))

	db := openSQLiteDB(t, dbPath)
	version, dirty := sqliteMigrationState(t, db)
	require.Equal(t, expectedSQLiteMigrationVersion, version)
	require.False(t, dirty)

	for _, table := range postgresOntologyTables {
		require.Falsef(t, sqliteTableExists(t, db, table), "SQLite Lite database must not create ontology table %s", table)
	}

	var ontTableCount int
	require.NoError(t, db.QueryRow(
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name LIKE 'ont\\_%' ESCAPE '\\'",
	).Scan(&ontTableCount))
	require.Zero(t, ontTableCount, "SQLite Lite database must contain zero ont_* tables")

	// 确认 migrations/sqlite/*.sql 中没有任何 ont_* 引用
	sqliteDir := filepath.Join(repoRoot, "migrations", "sqlite")
	entries, err := os.ReadDir(sqliteDir)
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(sqliteDir, entry.Name()))
		require.NoError(t, readErr)
		require.NotContains(t, strings.ToLower(string(raw)), "ont_", "SQLite migration %s must not reference ont_*", entry.Name())
	}

	// 确认标准版 PostgreSQL 迁移 000139_ontology_core.up.sql 完整包含全部 13 张表定义
	pgMigration, err := os.ReadFile(filepath.Join(repoRoot, "migrations", "versioned", "000139_ontology_core.up.sql"))
	require.NoError(t, err)
	pgSQL := string(pgMigration)
	for _, table := range postgresOntologyTables {
		require.Contains(t, pgSQL, table, "PostgreSQL migration 000139 must define %s", table)
	}
}

func TestPostgresOntologyV2MigrationFiles(t *testing.T) {
	repoRoot := sqliteRepoRoot(t)

	upBytes, err := os.ReadFile(filepath.Join(repoRoot, "migrations", "versioned", "000140_ontology_v2.up.sql"))
	require.NoError(t, err)
	upSQL := string(upBytes)
	require.Contains(t, upSQL, "ont_semantic_fks")
	require.Contains(t, upSQL, "certified BOOLEAN NOT NULL DEFAULT FALSE")
	require.Contains(t, upSQL, "is_rejected BOOLEAN NOT NULL DEFAULT FALSE")
	require.Contains(t, upSQL, "ont_term_families")
	require.Contains(t, upSQL, "idx_ont_semantic_fks_db_flags")

	downBytes, err := os.ReadFile(filepath.Join(repoRoot, "migrations", "versioned", "000140_ontology_v2.down.sql"))
	require.NoError(t, err)
	downSQL := string(downBytes)
	require.Contains(t, downSQL, "DROP INDEX IF EXISTS idx_ont_semantic_fks_db_flags")
	require.Contains(t, downSQL, "ont_term_families")
	require.Contains(t, downSQL, "DROP COLUMN IF EXISTS certified")
	require.Contains(t, downSQL, "ont_semantic_fks")
	require.Contains(t, downSQL, "DROP COLUMN IF EXISTS is_rejected")
}

func TestPostgresOntologyV2Phase8MigrationFiles(t *testing.T) {
	repoRoot := sqliteRepoRoot(t)

	upBytes, err := os.ReadFile(filepath.Join(repoRoot, "migrations", "versioned", "000141_ontology_v2_phase8.up.sql"))
	require.NoError(t, err)
	upSQL := string(upBytes)
	require.Contains(t, upSQL, "ont_databases")
	require.Contains(t, upSQL, "fast_chat_model_id VARCHAR(36) NOT NULL DEFAULT ''")
	require.Contains(t, upSQL, "rerank_model_id VARCHAR(36) NOT NULL DEFAULT ''")
	require.Contains(t, upSQL, "ont_columns")
	require.Contains(t, upSQL, "pii_type VARCHAR(32) NOT NULL DEFAULT ''")
	require.Contains(t, upSQL, "pii_policy VARCHAR(16) NOT NULL DEFAULT ''")
	require.Contains(t, upSQL, "pii_certified BOOLEAN NOT NULL DEFAULT FALSE")
	require.Contains(t, upSQL, "idx_ont_columns_db_pii")

	downBytes, err := os.ReadFile(filepath.Join(repoRoot, "migrations", "versioned", "000141_ontology_v2_phase8.down.sql"))
	require.NoError(t, err)
	downSQL := string(downBytes)
	require.Contains(t, downSQL, "DROP INDEX IF EXISTS idx_ont_columns_db_pii")
	require.Contains(t, downSQL, "ont_columns")
	require.Contains(t, downSQL, "DROP COLUMN IF EXISTS pii_certified")
	require.Contains(t, downSQL, "DROP COLUMN IF EXISTS pii_policy")
	require.Contains(t, downSQL, "DROP COLUMN IF EXISTS pii_type")
	require.Contains(t, downSQL, "ont_databases")
	require.Contains(t, downSQL, "DROP COLUMN IF EXISTS rerank_model_id")
	require.Contains(t, downSQL, "DROP COLUMN IF EXISTS fast_chat_model_id")
}

func TestPostgresOntologyV2Phase9MigrationFiles(t *testing.T) {
	repoRoot := sqliteRepoRoot(t)

	upBytes, err := os.ReadFile(filepath.Join(repoRoot, "migrations", "versioned", "000142_ontology_v2_phase9.up.sql"))
	require.NoError(t, err)
	upSQL := string(upBytes)
	for _, want := range []string{
		"ont_databases",
		"sync_enabled BOOLEAN NOT NULL DEFAULT FALSE",
		"sync_cron VARCHAR(128) NOT NULL DEFAULT ''",
		"sync_timezone VARCHAR(64) NOT NULL DEFAULT 'UTC'",
		"next_sync_at TIMESTAMPTZ",
		"last_scheduled_compile_at TIMESTAMPTZ",
		"last_schedule_error TEXT NOT NULL DEFAULT ''",
		"idx_ont_databases_sync_enabled",
		"uq_ont_databases_tenant_id",
		"ont_query_history_runs",
		"fk_ont_query_history_runs_tenant_db",
		"uq_ont_query_history_runs_tenant_db_id",
		"idx_ont_query_history_runs_db_created",
		"idx_ont_query_history_runs_tenant_status",
		"ont_mining_candidates",
		"fk_ont_mining_candidates_tenant_db",
		"fk_ont_mining_candidates_tenant_db_run",
		"uq_ont_mining_candidates_db_type_fp",
		"idx_ont_mining_candidates_tenant_db_status_type",
	} {
		require.Contains(t, upSQL, want)
	}

	downBytes, err := os.ReadFile(filepath.Join(repoRoot, "migrations", "versioned", "000142_ontology_v2_phase9.down.sql"))
	require.NoError(t, err)
	downSQL := string(downBytes)
	for _, want := range []string{
		"DROP INDEX IF EXISTS idx_ont_mining_candidates_tenant_db_status_type",
		"DROP INDEX IF EXISTS uq_ont_mining_candidates_db_type_fp",
		"DROP TABLE IF EXISTS ont_mining_candidates",
		"DROP INDEX IF EXISTS idx_ont_query_history_runs_tenant_status",
		"DROP INDEX IF EXISTS idx_ont_query_history_runs_db_created",
		"DROP TABLE IF EXISTS ont_query_history_runs",
		"DROP CONSTRAINT IF EXISTS uq_ont_databases_tenant_id",
		"DROP INDEX IF EXISTS idx_ont_databases_sync_enabled",
		"DROP COLUMN IF EXISTS last_schedule_error",
		"DROP COLUMN IF EXISTS last_scheduled_compile_at",
		"DROP COLUMN IF EXISTS next_sync_at",
		"DROP COLUMN IF EXISTS sync_timezone",
		"DROP COLUMN IF EXISTS sync_cron",
		"DROP COLUMN IF EXISTS sync_enabled",
	} {
		require.Contains(t, downSQL, want)
	}

	// 使用相对路径校验 migrations/versioned 全量加载无版本冲突，并确认 142 up/down 可读。
	chdirAndRestore(t, repoRoot)
	src, err := source.Open("file://migrations/versioned")
	require.NoError(t, err)
	defer func() { _ = src.Close() }()

	upReader, upID, err := src.ReadUp(142)
	require.NoError(t, err)
	require.Equal(t, "ontology_v2_phase9", upID)
	require.NoError(t, upReader.Close())

	downReader, downID, err := src.ReadDown(142)
	require.NoError(t, err)
	require.Equal(t, "ontology_v2_phase9", downID)
	require.NoError(t, downReader.Close())
}

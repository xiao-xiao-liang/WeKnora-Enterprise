package connector

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
)

func TestQuoteMySQLIdentifiers(t *testing.T) {
	require.Equal(t, "`bad``col`", quoteMySQLIdent("bad`col\x00"))
	require.Equal(t, "`sales`.`orders`", quoteMySQLTable("sales", "orders"))
	require.Equal(t, "`orders`", quoteMySQLTable("", "orders"))
}

func TestBuildMySQLDSN(t *testing.T) {
	dsn, err := buildMySQLDSN(ConnectionConfig{
		Host:     "mysql.example.com",
		Database: "shop",
		Username: "ro_user",
		Password: "p@ss:word/1?x=1",
	})
	require.NoError(t, err)

	parsed, err := mysql.ParseDSN(dsn)
	require.NoError(t, err)
	require.Equal(t, OntologyMySQLSSRFNetwork, parsed.Net)
	require.Equal(t, "mysql.example.com:3306", parsed.Addr)
	require.Equal(t, "shop", parsed.DBName)
	require.Equal(t, "ro_user", parsed.User)
	require.Equal(t, "p@ss:word/1?x=1", parsed.Passwd)
	require.True(t, parsed.ParseTime)
	require.False(t, parsed.MultiStatements)
	require.Equal(t, "preferred", parsed.TLSConfig)

	cases := []struct {
		sslMode string
		wantTLS string
	}{
		{sslMode: "disable", wantTLS: "false"},
		{sslMode: "prefer", wantTLS: "preferred"},
		{sslMode: "require", wantTLS: "skip-verify"},
		{sslMode: "verify-ca", wantTLS: "true"},
		{sslMode: "verify-full", wantTLS: "true"},
	}
	for _, tc := range cases {
		raw, err := buildMySQLDSN(ConnectionConfig{
			Host:     "mysql.example.com",
			Port:     3307,
			Database: "shop",
			Username: "ro_user",
			SSLMode:  tc.sslMode,
		})
		require.NoError(t, err, "ssl_mode=%s", tc.sslMode)
		cfg, err := mysql.ParseDSN(raw)
		require.NoError(t, err)
		require.Equal(t, tc.wantTLS, cfg.TLSConfig)
		require.Equal(t, "mysql.example.com:3307", cfg.Addr)
	}

	_, err = buildMySQLDSN(ConnectionConfig{
		Host:     "mysql.example.com",
		Database: "shop",
		Username: "ro_user",
		SSLMode:  "invalid-mode",
	})
	require.Error(t, err)
}

func TestInjectMySQLMaxExecutionTime(t *testing.T) {
	require.Equal(
		t,
		"SELECT /*+ MAX_EXECUTION_TIME(5000) */ id FROM orders",
		injectMySQLMaxExecutionTime("SELECT id FROM orders", 5*time.Second),
	)
	require.Equal(
		t,
		"  select /*+ MAX_EXECUTION_TIME(1) */(1)",
		injectMySQLMaxExecutionTime("  select(1)", 0),
	)
	already := "SELECT /*+ MAX_EXECUTION_TIME(200) */ 1"
	require.Equal(t, already, injectMySQLMaxExecutionTime(already, 5*time.Second))

	cte := "WITH t AS (SELECT 1) SELECT * FROM t"
	require.Equal(t, cte, injectMySQLMaxExecutionTime(cte, 5*time.Second))
}

func TestMySQLConnectorExecuteReadOnly(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT /\*\+ MAX_EXECUTION_TIME\(5000\) \*/ 1`).
		WillReturnRows(
			sqlmock.NewRows([]string{"id", "id", ""}).
				AddRow(int64(1), int64(2), []byte(strings.Repeat("x", DefaultMaxCellChars+10))).
				AddRow(int64(3), int64(4), "row2").
				AddRow(int64(5), int64(6), "row3"),
		)
	mock.ExpectRollback()

	conn := newMySQLConnectorWithDB(ConnectionConfig{QueryTimeout: 5 * time.Second}, db)
	require.Equal(t, types.OntologyDialectMySQL, conn.Dialect())

	res, err := conn.ExecuteReadOnly(context.Background(), "SELECT 1", 5*time.Second, 2)
	require.NoError(t, err)
	require.True(t, res.Truncated)
	require.Equal(t, 2, res.RowCount)
	require.Equal(t, []string{"id", "id_1", "column_3"}, res.Columns)
	require.Equal(t, strings.Repeat("x", DefaultMaxCellChars)+"...", res.Rows[0]["column_3"])
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMySQLConnectorPingAndListSchemas(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT /\*\+ MAX_EXECUTION_TIME\(3000\) \*/ SCHEMA_NAME FROM information_schema\.SCHEMATA LIMIT 1`).
		WillReturnRows(sqlmock.NewRows([]string{"SCHEMA_NAME"}).AddRow("shop"))
	mock.ExpectRollback()

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT /\*\+ MAX_EXECUTION_TIME\(5000\) \*/ SCHEMA_NAME\s+FROM information_schema\.SCHEMATA`).
		WillReturnRows(sqlmock.NewRows([]string{"SCHEMA_NAME"}).AddRow("analytics").AddRow("shop"))
	mock.ExpectRollback()

	conn := newMySQLConnectorWithDB(ConnectionConfig{
		ConnectTimeout: 3 * time.Second,
		QueryTimeout:   5 * time.Second,
	}, db)

	require.NoError(t, conn.Ping(context.Background()))
	schemas, err := conn.ListSchemas(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"analytics", "shop"}, schemas)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMySQLConnectorExtractCatalog(t *testing.T) {
	t.Run("filters by explicit whitelist and ignores cross-schema FKs", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		mock.ExpectBegin()
		mock.ExpectQuery(`FROM information_schema\.TABLES`).
			WillReturnRows(
				sqlmock.NewRows([]string{"TABLE_SCHEMA", "TABLE_NAME", "TABLE_TYPE", "row_count_est"}).
					AddRow("sales", "orders", "BASE TABLE", int64(1200)).
					AddRow("sales", "v_orders", "VIEW", nil).
					AddRow("audit", "logs", "BASE TABLE", int64(9000)),
			)
		mock.ExpectQuery(`FROM information_schema\.COLUMNS`).
			WillReturnRows(
				sqlmock.NewRows([]string{"TABLE_SCHEMA", "TABLE_NAME", "COLUMN_NAME", "COLUMN_TYPE", "IS_NULLABLE", "ORDINAL_POSITION"}).
					AddRow("sales", "orders", "id", "bigint unsigned", "NO", 1).
					AddRow("sales", "orders", "customer_id", "bigint unsigned", "NO", 2).
					AddRow("sales", "orders", "note", "varchar(255)", "YES", 3).
					AddRow("sales", "v_orders", "id", "bigint unsigned", "NO", 1).
					AddRow("audit", "logs", "id", "bigint", "NO", 1),
			)
		mock.ExpectQuery(`CONSTRAINT_TYPE = 'PRIMARY KEY'`).
			WillReturnRows(
				sqlmock.NewRows([]string{"TABLE_SCHEMA", "TABLE_NAME", "COLUMN_NAME", "ORDINAL_POSITION"}).
					AddRow("sales", "orders", "id", 1),
			)
		mock.ExpectQuery(`CONSTRAINT_TYPE = 'FOREIGN KEY'`).
			WillReturnRows(
				sqlmock.NewRows([]string{"TABLE_SCHEMA", "TABLE_NAME", "COLUMN_NAME", "REFERENCED_TABLE_SCHEMA", "REFERENCED_TABLE_NAME", "REFERENCED_COLUMN_NAME"}).
					AddRow("sales", "orders", "id", "sales", "v_orders", "id").
					AddRow("sales", "orders", "customer_id", "audit", "logs", "id"),
			)
		mock.ExpectRollback()

		conn := newMySQLConnectorWithDB(ConnectionConfig{
			Database:     "other_db",
			QueryTimeout: 10 * time.Second,
		}, db)
		snap, err := conn.ExtractCatalog(context.Background(), []string{"SALES"})
		require.NoError(t, err)

		require.Len(t, snap.Schemas, 1)
		require.Equal(t, "sales", snap.Schemas[0].Name)
		require.Len(t, snap.Tables, 2)
		require.Equal(t, []string{"id"}, snap.Tables[0].PrimaryKeys)
		require.Len(t, snap.Tables[0].Columns, 3)
		require.NotNil(t, snap.Tables[0].Columns[0].IsNullable)
		require.False(t, *snap.Tables[0].Columns[0].IsNullable)
		require.NotNil(t, snap.Tables[0].Columns[2].IsNullable)
		require.True(t, *snap.Tables[0].Columns[2].IsNullable)
		require.Equal(t, int64(0), snap.Tables[1].RowCountEst)
		require.Len(t, snap.ForeignKeys, 1)
		require.Equal(t, "v_orders", snap.ForeignKeys[0].TargetTable)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("defaults to configured database when whitelist is empty", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		mock.ExpectBegin()
		mock.ExpectQuery(`FROM information_schema\.TABLES`).
			WillReturnRows(
				sqlmock.NewRows([]string{"TABLE_SCHEMA", "TABLE_NAME", "TABLE_TYPE", "row_count_est"}).
					AddRow("shop", "items", "BASE TABLE", int64(50)).
					AddRow("unrelated", "users", "BASE TABLE", int64(100)),
			)
		mock.ExpectQuery(`FROM information_schema\.COLUMNS`).
			WillReturnRows(sqlmock.NewRows([]string{"TABLE_SCHEMA", "TABLE_NAME", "COLUMN_NAME", "COLUMN_TYPE", "IS_NULLABLE", "ORDINAL_POSITION"}))
		mock.ExpectQuery(`CONSTRAINT_TYPE = 'PRIMARY KEY'`).
			WillReturnRows(sqlmock.NewRows([]string{"TABLE_SCHEMA", "TABLE_NAME", "COLUMN_NAME", "ORDINAL_POSITION"}))
		mock.ExpectQuery(`CONSTRAINT_TYPE = 'FOREIGN KEY'`).
			WillReturnRows(sqlmock.NewRows([]string{"TABLE_SCHEMA", "TABLE_NAME", "COLUMN_NAME", "REFERENCED_TABLE_SCHEMA", "REFERENCED_TABLE_NAME", "REFERENCED_COLUMN_NAME"}))
		mock.ExpectRollback()

		conn := newMySQLConnectorWithDB(ConnectionConfig{
			Database:     "shop",
			QueryTimeout: 10 * time.Second,
		}, db)
		snap, err := conn.ExtractCatalog(context.Background(), nil)
		require.NoError(t, err)
		require.Len(t, snap.Schemas, 1)
		require.Equal(t, "shop", snap.Schemas[0].Name)
		require.Len(t, snap.Tables, 1)
		require.Equal(t, "items", snap.Tables[0].Name)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestMySQLConnectorSampleTableAndProbeDistinctValues(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT /\\*\\+ MAX_EXECUTION_TIME\\(5000\\) \\*/ `id`, `name` FROM `sales`\\.`orders` LIMIT \\?").
		WithArgs(10).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(int64(1), "A"))
	mock.ExpectRollback()

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT /\\*\\+ MAX_EXECUTION_TIME\\(5000\\) \\*/ DISTINCT `code` AS val FROM `sales`\\.`orders` WHERE `code` IS NOT NULL ORDER BY `code` ASC LIMIT \\?").
		WithArgs(5).
		WillReturnRows(sqlmock.NewRows([]string{"val"}).AddRow("A").AddRow("B"))
	mock.ExpectRollback()

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT /\\*\\+ MAX_EXECUTION_TIME\\(5000\\) \\*/ `status` AS val FROM `sales`\\.`orders` WHERE `status` IS NOT NULL GROUP BY `status` ORDER BY COUNT\\(\\*\\) DESC, `status` ASC LIMIT \\?").
		WithArgs(5).
		WillReturnRows(sqlmock.NewRows([]string{"val"}).AddRow("PAID").AddRow("PENDING"))
	mock.ExpectRollback()

	conn := newMySQLConnectorWithDB(ConnectionConfig{QueryTimeout: 5 * time.Second}, db)

	sample, err := conn.SampleTable(context.Background(), "sales", "orders", []string{"id", "name"}, 10)
	require.NoError(t, err)
	require.Equal(t, 1, sample.RowCount)

	ascVals, err := conn.ProbeDistinctValues(context.Background(), "sales", "orders", "code", 5, true)
	require.NoError(t, err)
	require.Equal(t, []any{"A", "B"}, ascVals)

	freqVals, err := conn.ProbeDistinctValues(context.Background(), "sales", "orders", "status", 5, false)
	require.NoError(t, err)
	require.Equal(t, []any{"PAID", "PENDING"}, freqVals)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMySQLConnectorCountNonNullBatch(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	cols := make([]string, DefaultCountBatchSize+2)
	for i := range cols {
		cols[i] = fmt.Sprintf("col_%d", i)
	}

	batch1Cols := make([]string, DefaultCountBatchSize)
	batch1Vals := make([]driver.Value, DefaultCountBatchSize)
	for i := 0; i < DefaultCountBatchSize; i++ {
		batch1Cols[i] = fmt.Sprintf("c_%d", i)
		batch1Vals[i] = int64(i)
	}

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT /\\*\\+ MAX_EXECUTION_TIME\\(5000\\) \\*/ COUNT\\(`col_0`\\) AS c_0.*FROM `sales`\\.`wide_tbl`").
		WillReturnRows(sqlmock.NewRows(batch1Cols).AddRow(batch1Vals...))
	mock.ExpectRollback()

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT /\\*\\+ MAX_EXECUTION_TIME\\(5000\\) \\*/ COUNT\\(`col_500`\\) AS c_0, COUNT\\(`col_501`\\) AS c_1 FROM `sales`\\.`wide_tbl`").
		WillReturnRows(sqlmock.NewRows([]string{"c_0", "c_1"}).AddRow([]byte("10"), int64(0)))
	mock.ExpectRollback()

	conn := newMySQLConnectorWithDB(ConnectionConfig{QueryTimeout: 5 * time.Second}, db)
	counts, err := conn.CountNonNullBatch(context.Background(), "sales", "wide_tbl", cols)
	require.NoError(t, err)
	require.Len(t, counts, DefaultCountBatchSize+2)
	require.Equal(t, int64(0), counts["col_0"])
	require.Equal(t, int64(42), counts["col_42"])
	require.Equal(t, int64(10), counts[fmt.Sprintf("col_%d", DefaultCountBatchSize)])
	require.Equal(t, int64(0), counts[fmt.Sprintf("col_%d", DefaultCountBatchSize+1)])
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMySQLConnectorVerifyJoin(t *testing.T) {
	t.Run("direct join returns true when row matches", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		mock.ExpectBegin()
		mock.ExpectQuery("SELECT /\\*\\+ MAX_EXECUTION_TIME\\(5000\\) \\*/ 1 AS hit FROM `sales`\\.`orders` AS l JOIN `sales`\\.`customers` AS r ON l\\.`cid` = r\\.`id` LIMIT 1").
			WillReturnRows(sqlmock.NewRows([]string{"hit"}).AddRow(int64(1)))
		mock.ExpectRollback()

		conn := newMySQLConnectorWithDB(ConnectionConfig{QueryTimeout: 5 * time.Second}, db)
		ok, err := conn.VerifyJoin(context.Background(), "sales", "orders", "cid", "sales", "customers", "id")
		require.NoError(t, err)
		require.True(t, ok)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("empty join returns false", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		mock.ExpectBegin()
		mock.ExpectQuery("SELECT /\\*\\+ MAX_EXECUTION_TIME\\(5000\\) \\*/ 1 AS hit FROM `sales`\\.`orders` AS l JOIN `sales`\\.`customers` AS r ON l\\.`cid` = r\\.`id` LIMIT 1").
			WillReturnRows(sqlmock.NewRows([]string{"hit"}))
		mock.ExpectRollback()

		conn := newMySQLConnectorWithDB(ConnectionConfig{QueryTimeout: 5 * time.Second}, db)
		ok, err := conn.VerifyJoin(context.Background(), "sales", "orders", "cid", "sales", "customers", "id")
		require.NoError(t, err)
		require.False(t, ok)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("retries with CAST AS CHAR on collation mismatch 1267", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		mock.ExpectBegin()
		mock.ExpectQuery("ON l\\.`cid` = r\\.`id` LIMIT 1").
			WillReturnError(&mysql.MySQLError{Number: 1267, Message: "Illegal mix of collations"})
		mock.ExpectRollback()

		mock.ExpectBegin()
		mock.ExpectQuery("ON CAST\\(l\\.`cid` AS CHAR\\) = CAST\\(r\\.`id` AS CHAR\\) LIMIT 1").
			WillReturnRows(sqlmock.NewRows([]string{"hit"}).AddRow(int64(1)))
		mock.ExpectRollback()

		conn := newMySQLConnectorWithDB(ConnectionConfig{QueryTimeout: 5 * time.Second}, db)
		ok, err := conn.VerifyJoin(context.Background(), "sales", "orders", "cid", "sales", "customers", "id")
		require.NoError(t, err)
		require.True(t, ok)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("does not retry non-type error", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		mock.ExpectBegin()
		mock.ExpectQuery("ON l\\.`cid` = r\\.`id` LIMIT 1").
			WillReturnError(errors.New("permission denied"))
		mock.ExpectRollback()

		conn := newMySQLConnectorWithDB(ConnectionConfig{QueryTimeout: 5 * time.Second}, db)
		ok, err := conn.VerifyJoin(context.Background(), "sales", "orders", "cid", "sales", "customers", "id")
		require.Error(t, err)
		require.False(t, ok)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestNewConnectorFactory(t *testing.T) {
	ctx := context.Background()

	pgConn, err := NewConnector(ctx, " Postgres ", ConnectionConfig{
		Host:     "db.example.com",
		Database: "analytics",
		Username: "ro",
	})
	require.NoError(t, err)
	require.Equal(t, types.OntologyDialectPostgres, pgConn.Dialect())
	require.NoError(t, pgConn.Close())

	mysqlConn, err := NewConnector(ctx, "MYSQL", ConnectionConfig{
		Host:     "mysql.example.com",
		Database: "shop",
		Username: "ro",
	})
	require.NoError(t, err)
	require.Equal(t, types.OntologyDialectMySQL, mysqlConn.Dialect())
	require.NoError(t, mysqlConn.Close())

	_, err = NewConnector(ctx, "oracle", ConnectionConfig{
		Host:     "db.example.com",
		Database: "orcl",
		Username: "ro",
	})
	require.Error(t, err)

	_, err = NewConnector(ctx, types.OntologyDialectMySQL, ConnectionConfig{
		Database: "shop",
		Username: "ro",
	})
	require.Error(t, err)
}

func TestMySQLConnectorLiveOptional(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("WEKNORA_ONTOLOGY_TEST_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("set WEKNORA_ONTOLOGY_TEST_MYSQL_DSN to run live MySQL connector test")
	}
	parsed, err := mysql.ParseDSN(dsn)
	require.NoError(t, err)

	host, portStr, splitErr := strings.Cut(parsed.Addr, ":")
	port := 3306
	if splitErr && portStr != "" {
		_, _ = fmt.Sscanf(portStr, "%d", &port)
	}
	conn, err := NewMySQLConnector(context.Background(), ConnectionConfig{
		Host:     host,
		Port:     port,
		Database: parsed.DBName,
		Username: parsed.User,
		Password: parsed.Passwd,
	})
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	require.NoError(t, conn.Ping(context.Background()))
	schemas, err := conn.ListSchemas(context.Background())
	require.NoError(t, err)
	require.NotEmpty(t, schemas)
}

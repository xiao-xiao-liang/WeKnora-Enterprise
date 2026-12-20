package connector

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

func TestPostgresExtractQueryHistory(t *testing.T) {
	ctx := context.Background()

	t.Run("extracts long read-only SQL without 500-char cell truncation and filters unsafe entries", func(t *testing.T) {
		longSQL := "SELECT o.id, o.amount, " + strings.Repeat("o.status, ", 70) + "c.name FROM orders o JOIN customers c ON o.customer_id = c.id"
		require.Greater(t, len(longSQL), DefaultMaxCellChars)

		backend := &mockPGBackend{
			onQuery: func(sql string, args []any) (pgRows, error) {
				require.Contains(t, sql, "pg_stat_statements")
				require.Len(t, args, 1)
				require.Equal(t, MaxQueryHistoryLimit, args[0])
				return newMockRowSet(
					[]string{"query", "calls"},
					[][]any{
						{longSQL, int64(42)},
						{"  /* note */ WITH cte AS (SELECT id FROM orders) SELECT * FROM cte", int64(7)},
						{"INSERT INTO orders VALUES (1)", int64(100)},
						{"UPDATE orders SET amount = 0", int64(50)},
						{"<insufficient privilege>", int64(99)},
						{"   ", int64(10)},
						{"SELECT id FROM customers", int64(0)},
					},
				), nil
			},
		}
		conn := &PostgresConnector{
			cfg:     ConnectionConfig{QueryTimeout: 5 * time.Second},
			backend: backend,
		}

		entries, err := conn.ExtractQueryHistory(ctx, 9999)
		require.NoError(t, err)
		require.Equal(t, 1, backend.beginReadOnlyCount)
		require.Equal(t, 1, backend.rollbackCount)
		require.Len(t, entries, 3)
		require.Equal(t, longSQL, entries[0].SQL)
		require.Equal(t, 42, entries[0].Count)
		require.Equal(t, 7, entries[1].Count)
		require.Equal(t, "SELECT id FROM customers", entries[2].SQL)
		require.Equal(t, 1, entries[2].Count)
	})

	t.Run("maps permission and missing extension errors clearly", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			code string
			want string
		}{
			{name: "permission denied", code: "42501", want: "pg_read_all_stats"},
			{name: "missing view", code: "42P01", want: "not enabled"},
			{name: "extension not preloaded", code: "55000", want: "not enabled"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				backend := &mockPGBackend{
					onQuery: func(string, []any) (pgRows, error) {
						return nil, &pgconn.PgError{Code: tc.code, Message: "pg_stat_statements error"}
					},
				}
				conn := &PostgresConnector{
					cfg:     ConnectionConfig{QueryTimeout: 5 * time.Second},
					backend: backend,
				}
				_, err := conn.ExtractQueryHistory(ctx, 10)
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.want)
			})
		}
	})
}

func TestMySQLExtractQueryHistory(t *testing.T) {
	ctx := context.Background()

	t.Run("extracts long read-only digests and filters writes", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		longSQL := "SELECT `o`.`id`, " + strings.Repeat("`o`.`amount`, ", 70) + "`c`.`name` FROM `orders` `o` JOIN `customers` `c` ON `o`.`customer_id` = `c`.`id`"
		require.Greater(t, len(longSQL), DefaultMaxCellChars)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT /\*\+ MAX_EXECUTION_TIME\(5000\) \*/`).
			WithArgs(100).
			WillReturnRows(
				sqlmock.NewRows([]string{"DIGEST_TEXT", "COUNT_STAR"}).
					AddRow(longSQL, uint64(18)).
					AddRow("# comment\nWITH t AS (SELECT 1) SELECT * FROM t", uint64(5)).
					AddRow("DELETE FROM orders WHERE id = ?", uint64(30)).
					AddRow(nil, uint64(2)),
			)
		mock.ExpectRollback()

		conn := newMySQLConnectorWithDB(ConnectionConfig{QueryTimeout: 5 * time.Second}, db)
		entries, err := conn.ExtractQueryHistory(ctx, 100)
		require.NoError(t, err)
		require.Len(t, entries, 2)
		require.Equal(t, longSQL, entries[0].SQL)
		require.Equal(t, 18, entries[0].Count)
		require.Equal(t, 5, entries[1].Count)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("maps permission and missing performance_schema errors clearly", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			code uint16
			want string
		}{
			{name: "select denied", code: 1142, want: "insufficient privilege"},
			{name: "missing table", code: 1146, want: "performance_schema"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				db, mock, err := sqlmock.New()
				require.NoError(t, err)
				defer func() { _ = db.Close() }()

				mock.ExpectBegin()
				mock.ExpectQuery(`SELECT /\*\+ MAX_EXECUTION_TIME\(5000\) \*/`).
					WithArgs(DefaultQueryHistoryLimit).
					WillReturnError(&mysql.MySQLError{Number: tc.code, Message: "denied"})
				mock.ExpectRollback()

				conn := newMySQLConnectorWithDB(ConnectionConfig{QueryTimeout: 5 * time.Second}, db)
				_, err = conn.ExtractQueryHistory(ctx, 0)
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.want)
				require.NoError(t, mock.ExpectationsWereMet())
			})
		}
	})
}

package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"
)

func TestConnectionConfigValidate(t *testing.T) {
	cfg := ConnectionConfig{
		Host:     "db.example.com",
		Database: "analytics",
		Username: "readonly",
	}
	require.NoError(t, cfg.Validate(types.OntologyDialectPostgres))
	require.Equal(t, 5432, cfg.Port)
	require.Equal(t, DefaultConnectTimeout, cfg.ConnectTimeout)
	require.Equal(t, DefaultQueryTimeout, cfg.QueryTimeout)

	mysqlCfg := ConnectionConfig{
		Host:     "mysql.example.com",
		Database: "shop",
		Username: "ro",
	}
	require.NoError(t, mysqlCfg.Validate(types.OntologyDialectMySQL))
	require.Equal(t, 3306, mysqlCfg.Port)

	require.Error(t, (&ConnectionConfig{Host: "h", Database: "d", Username: "u"}).Validate("oracle"))
	require.Error(t, (&ConnectionConfig{Database: "d", Username: "u"}).Validate(types.OntologyDialectPostgres))
	require.Error(t, (&ConnectionConfig{Host: "h", Port: 70000, Database: "d", Username: "u"}).Validate(types.OntologyDialectPostgres))
	require.Error(t, (&ConnectionConfig{Host: "h", Username: "u"}).Validate(types.OntologyDialectPostgres))
	require.Error(t, (&ConnectionConfig{Host: "h", Database: "d"}).Validate(types.OntologyDialectPostgres))
}

func TestDeduplicateColumnNames(t *testing.T) {
	got := DeduplicateColumnNames([]string{"id", "name", "id", "", "id_1", "id"})
	require.Equal(t, []string{"id", "name", "id_1", "column_4", "id_1_1", "id_2"}, got)
	require.Empty(t, DeduplicateColumnNames(nil))
}

func TestNormalizeCellValue(t *testing.T) {
	require.Nil(t, NormalizeCellValue(nil, 10))
	require.Equal(t, "hello", NormalizeCellValue([]byte("hello"), 10))
	require.Equal(t, 42, NormalizeCellValue(42, 10))

	ts := time.Date(2026, 12, 10, 8, 30, 0, 0, time.UTC)
	require.Equal(t, "2026-12-10T08:30:00Z", NormalizeCellValue(ts, 100))

	longChinese := "一二三四五六"
	require.Equal(t, "一二三四...", NormalizeCellValue(longChinese, 4))
}

func TestQuotePGIdentifiers(t *testing.T) {
	require.Equal(t, `"bad""col"`, quotePGIdent(`bad"col`))
	require.Equal(t, `"sales"."orders"`, quotePGTable("sales", "orders"))
	require.Equal(t, `"orders"`, quotePGTable("", "orders"))
}

func TestSafeDBDialContext(t *testing.T) {
	origLookup := dbLookupIPAddr
	origDial := dbDialRaw
	origDBAllowlist := os.Getenv(EnvOntologyDBAllowlist)
	origSSRFWhitelist := os.Getenv("SSRF_WHITELIST")
	t.Cleanup(func() {
		dbLookupIPAddr = origLookup
		dbDialRaw = origDial
		_ = os.Setenv(EnvOntologyDBAllowlist, origDBAllowlist)
		_ = os.Setenv("SSRF_WHITELIST", origSSRFWhitelist)
		utils.ResetSSRFWhitelistForTest()
	})

	_ = os.Unsetenv(EnvOntologyDBAllowlist)
	_ = os.Unsetenv("SSRF_WHITELIST")
	utils.ResetSSRFWhitelistForTest()

	var dialedAddrs []string
	dbDialRaw = func(_ context.Context, _ string, addr string, _ time.Duration) (net.Conn, error) {
		dialedAddrs = append(dialedAddrs, addr)
		c1, c2 := net.Pipe()
		_ = c2.Close()
		return c1, nil
	}

	dnsMap := map[string][]net.IPAddr{
		"public-pg.example.com":      {{IP: net.ParseIP("93.184.216.34")}},
		"private.example.com":        {{IP: net.ParseIP("10.0.0.5")}},
		"meta.example.com":           {{IP: net.ParseIP("169.254.169.254")}},
		"loopback.example.com":       {{IP: net.ParseIP("127.0.0.1")}},
		"db.internal":                {{IP: net.ParseIP("10.0.0.20")}},
		"orders.corp.local":          {{IP: net.ParseIP("10.0.0.21")}},
		"whitelisted-db.example.com": {{IP: net.ParseIP("10.0.0.30")}},
	}
	dbLookupIPAddr = func(_ context.Context, host string) ([]net.IPAddr, error) {
		if ip := net.ParseIP(host); ip != nil {
			return []net.IPAddr{{IP: ip}}, nil
		}
		if ips, ok := dnsMap[host]; ok {
			return ips, nil
		}
		return nil, fmt.Errorf("no such host %s", host)
	}

	t.Run("allows public IP on 5432 and 3306 with IP pinning", func(t *testing.T) {
		dialedAddrs = nil
		conn, err := SafeDBDialContext(context.Background(), "tcp", "public-pg.example.com:5432")
		require.NoError(t, err)
		_ = conn.Close()
		conn, err = SafeDBDialContext(context.Background(), "tcp", "public-pg.example.com:3306")
		require.NoError(t, err)
		_ = conn.Close()
		require.Equal(t, []string{"93.184.216.34:5432", "93.184.216.34:3306"}, dialedAddrs)
	})

	t.Run("blocks loopback, private, metadata, localhost, and non-DB restricted ports", func(t *testing.T) {
		blockedTargets := []string{
			"127.0.0.1:5432",
			"169.254.169.254:5432",
			"10.0.0.5:5432",
			"localhost:5432",
			"private.example.com:5432",
			"meta.example.com:3306",
			"loopback.example.com:5432",
			"db.internal:5432",
			"public-pg.example.com:22",
			"public-pg.example.com:6379",
		}
		for _, target := range blockedTargets {
			_, err := SafeDBDialContext(context.Background(), "tcp", target)
			require.Error(t, err, "expected %s to be blocked", target)
		}
	})

	t.Run("allows private hosts via WEKNORA_ONTOLOGY_DB_ALLOWLIST host, wildcard, and CIDR with IP pinning", func(t *testing.T) {
		_ = os.Setenv(EnvOntologyDBAllowlist, "db.internal,*.corp.local,10.0.0.0/8")
		dialedAddrs = nil

		for _, target := range []string{
			"db.internal:5432",
			"orders.corp.local:3306",
			"10.0.0.5:5432",
			"private.example.com:5432",
		} {
			conn, err := SafeDBDialContext(context.Background(), "tcp", target)
			require.NoError(t, err, "expected %s to be allowlisted", target)
			_ = conn.Close()
		}
		require.Equal(t, []string{
			"10.0.0.20:5432",
			"10.0.0.21:3306",
			"10.0.0.5:5432",
			"10.0.0.5:5432",
		}, dialedAddrs)
	})

	t.Run("blocks restricted non-DB ports even when matched by WEKNORA_ONTOLOGY_DB_ALLOWLIST", func(t *testing.T) {
		_ = os.Setenv(EnvOntologyDBAllowlist, "db.internal,*.corp.local,10.0.0.0/8")
		dialedAddrs = nil

		for _, target := range []string{
			"db.internal:22",
			"orders.corp.local:6379",
			"10.0.0.5:2379",
		} {
			_, err := SafeDBDialContext(context.Background(), "tcp", target)
			require.Error(t, err, "expected restricted port on %s to be blocked", target)
		}
		require.Empty(t, dialedAddrs)
	})

	t.Run("allows private hosts via SSRF_WHITELIST with IP pinning and blocks restricted ports", func(t *testing.T) {
		_ = os.Unsetenv(EnvOntologyDBAllowlist)
		_ = os.Setenv("SSRF_WHITELIST", "10.0.0.5,whitelisted-db.example.com")
		utils.ResetSSRFWhitelistForTest()
		dialedAddrs = nil

		conn, err := SafeDBDialContext(context.Background(), "tcp", "10.0.0.5:5432")
		require.NoError(t, err)
		_ = conn.Close()
		conn, err = SafeDBDialContext(context.Background(), "tcp", "whitelisted-db.example.com:3306")
		require.NoError(t, err)
		_ = conn.Close()
		require.Equal(t, []string{"10.0.0.5:5432", "10.0.0.30:3306"}, dialedAddrs)

		dialedAddrs = nil
		for _, target := range []string{
			"10.0.0.5:22",
			"whitelisted-db.example.com:6379",
		} {
			_, err := SafeDBDialContext(context.Background(), "tcp", target)
			require.Error(t, err, "expected restricted port on %s to be blocked", target)
		}
		require.Empty(t, dialedAddrs)
	})

	t.Run("fails closed when allowlisted hostname fails DNS resolution", func(t *testing.T) {
		_ = os.Setenv(EnvOntologyDBAllowlist, "unresolvable.internal")
		_ = os.Unsetenv("SSRF_WHITELIST")
		utils.ResetSSRFWhitelistForTest()
		dialedAddrs = nil

		_, err := SafeDBDialContext(context.Background(), "tcp", "unresolvable.internal:5432")
		require.Error(t, err)
		require.Empty(t, dialedAddrs)
	})
}

// --- Mock pgBackend 实现用于单元测试 ---

type mockCall struct {
	sql  string
	args []any
}

type mockRowSet struct {
	fields []pgconn.FieldDescription
	rows   [][]any
	idx    int
	err    error
}

func newMockRowSet(cols []string, rows [][]any) *mockRowSet {
	fds := make([]pgconn.FieldDescription, len(cols))
	for i, c := range cols {
		fds[i] = pgconn.FieldDescription{Name: c}
	}
	return &mockRowSet{fields: fds, rows: rows, idx: -1}
}

func (r *mockRowSet) FieldDescriptions() []pgconn.FieldDescription { return r.fields }
func (r *mockRowSet) Next() bool {
	r.idx++
	return r.idx < len(r.rows)
}
func (r *mockRowSet) Values() ([]any, error) { return r.rows[r.idx], nil }
func (r *mockRowSet) Err() error             { return r.err }
func (r *mockRowSet) Close()                 {}

type mockPGBackend struct {
	beginReadOnlyCount int
	rollbackCount      int
	execCalls          []mockCall
	queryCalls         []mockCall
	onQuery            func(sql string, args []any) (pgRows, error)
}

func (m *mockPGBackend) BeginReadOnly(_ context.Context) (pgTx, error) {
	m.beginReadOnlyCount++
	return &mockPGTx{parent: m}, nil
}

func (m *mockPGBackend) Close() {}

type mockPGTx struct {
	parent *mockPGBackend
}

func (t *mockPGTx) Query(_ context.Context, sql string, args ...any) (pgRows, error) {
	t.parent.queryCalls = append(t.parent.queryCalls, mockCall{sql: sql, args: args})
	if t.parent.onQuery != nil {
		return t.parent.onQuery(sql, args)
	}
	return newMockRowSet(nil, nil), nil
}

func (t *mockPGTx) Exec(_ context.Context, sql string, args ...any) error {
	t.parent.execCalls = append(t.parent.execCalls, mockCall{sql: sql, args: args})
	return nil
}

func (t *mockPGTx) Rollback(_ context.Context) error {
	t.parent.rollbackCount++
	return nil
}

func TestPostgresConnectorExecuteReadOnly(t *testing.T) {
	backend := &mockPGBackend{
		onQuery: func(sql string, _ []any) (pgRows, error) {
			return newMockRowSet(
				[]string{"id", "id", ""},
				[][]any{
					{1, 2, []byte(strings.Repeat("x", DefaultMaxCellChars+10))},
					{3, 4, "row2"},
					{5, 6, "row3"},
				},
			), nil
		},
	}
	conn := newPostgresConnectorWithBackend(ConnectionConfig{QueryTimeout: 5 * time.Second}, backend)

	res, err := conn.ExecuteReadOnly(context.Background(), "SELECT 1", 5*time.Second, 2)
	require.NoError(t, err)
	require.Equal(t, 1, backend.beginReadOnlyCount)
	require.Equal(t, 1, backend.rollbackCount)
	require.Len(t, backend.execCalls, 1)
	require.Contains(t, backend.execCalls[0].sql, "statement_timeout")
	require.Equal(t, []any{"5000"}, backend.execCalls[0].args)

	require.True(t, res.Truncated)
	require.Equal(t, 2, res.RowCount)
	require.Equal(t, []string{"id", "id_1", "column_3"}, res.Columns)
	require.Equal(t, strings.Repeat("x", DefaultMaxCellChars)+"...", res.Rows[0]["column_3"])
}

func TestPostgresConnectorExtractCatalog(t *testing.T) {
	backend := &mockPGBackend{
		onQuery: func(sql string, _ []any) (pgRows, error) {
			switch {
			case strings.Contains(sql, "FROM pg_class c"):
				return newMockRowSet(
					[]string{"table_schema", "table_name", "table_type", "row_count_est"},
					[][]any{
						{"sales", "orders", "BASE TABLE", int64(1200)},
						{"sales", "customers", "BASE TABLE", int64(300)},
						{"audit", "logs", "BASE TABLE", int64(9000)},
					},
				), nil
			case strings.Contains(sql, "FROM pg_attribute a"):
				return newMockRowSet(
					[]string{"table_schema", "table_name", "column_name", "data_type", "is_nullable", "ordinal_position"},
					[][]any{
						{"sales", "orders", "id", "bigint", false, int64(1)},
						{"sales", "orders", "customer_id", "bigint", false, int64(2)},
						{"sales", "customers", "id", "bigint", false, int64(1)},
						{"audit", "logs", "id", "bigint", false, int64(1)},
					},
				), nil
			case strings.Contains(sql, "con.contype = 'p'"):
				return newMockRowSet(
					[]string{"table_schema", "table_name", "column_name", "ordinal_position"},
					[][]any{
						{"sales", "orders", "id", int64(1)},
						{"sales", "customers", "id", int64(1)},
					},
				), nil
			case strings.Contains(sql, "con.contype = 'f'"):
				return newMockRowSet(
					[]string{"table_schema", "table_name", "column_name", "referenced_schema", "referenced_table", "referenced_column"},
					[][]any{
						{"sales", "orders", "customer_id", "sales", "customers", "id"},
						// 跨到被白名单过滤掉的 audit schema 的外键应自动忽略
						{"sales", "orders", "id", "audit", "logs", "id"},
					},
				), nil
			default:
				return newMockRowSet(nil, nil), nil
			}
		},
	}

	conn := newPostgresConnectorWithBackend(ConnectionConfig{QueryTimeout: 10 * time.Second}, backend)
	snap, err := conn.ExtractCatalog(context.Background(), []string{"SALES"})
	require.NoError(t, err)

	require.Len(t, snap.Schemas, 1)
	require.Equal(t, "sales", snap.Schemas[0].Name)
	require.Len(t, snap.Tables, 2)
	require.Equal(t, []string{"id"}, snap.Tables[0].PrimaryKeys)
	require.Len(t, snap.Tables[0].Columns, 2)
	require.Len(t, snap.ForeignKeys, 1)
	require.Equal(t, "customers", snap.ForeignKeys[0].TargetTable)
}

func TestPostgresConnectorCountNonNullBatch(t *testing.T) {
	var queries []string
	backend := &mockPGBackend{
		onQuery: func(sql string, _ []any) (pgRows, error) {
			queries = append(queries, sql)
			if len(queries) == 1 {
				cols := make([]string, DefaultCountBatchSize)
				vals := make([]any, DefaultCountBatchSize)
				for i := 0; i < DefaultCountBatchSize; i++ {
					cols[i] = fmt.Sprintf("c_%d", i)
					vals[i] = int64(i)
				}
				return newMockRowSet(cols, [][]any{vals}), nil
			}
			return newMockRowSet([]string{"c_0", "c_1"}, [][]any{{int64(10), int64(0)}}), nil
		},
	}

	cols := make([]string, DefaultCountBatchSize+2)
	for i := range cols {
		cols[i] = fmt.Sprintf("col_%d", i)
	}
	conn := newPostgresConnectorWithBackend(ConnectionConfig{}, backend)
	counts, err := conn.CountNonNullBatch(context.Background(), "public", "wide_tbl", cols)
	require.NoError(t, err)
	require.Len(t, queries, 2)
	require.Len(t, counts, DefaultCountBatchSize+2)
	require.Equal(t, int64(0), counts["col_0"])
	require.Equal(t, int64(10), counts[fmt.Sprintf("col_%d", DefaultCountBatchSize)])
	require.Equal(t, int64(0), counts[fmt.Sprintf("col_%d", DefaultCountBatchSize+1)])
}

func TestPostgresConnectorVerifyJoin(t *testing.T) {
	t.Run("direct join returns true when row matches", func(t *testing.T) {
		backend := &mockPGBackend{
			onQuery: func(_ string, _ []any) (pgRows, error) {
				return newMockRowSet([]string{"hit"}, [][]any{{1}}), nil
			},
		}
		conn := newPostgresConnectorWithBackend(ConnectionConfig{}, backend)
		ok, err := conn.VerifyJoin(context.Background(), "public", "orders", "cid", "public", "customers", "id")
		require.NoError(t, err)
		require.True(t, ok)
		require.Len(t, backend.queryCalls, 1)
	})

	t.Run("empty join returns false", func(t *testing.T) {
		backend := &mockPGBackend{
			onQuery: func(_ string, _ []any) (pgRows, error) {
				return newMockRowSet([]string{"hit"}, nil), nil
			},
		}
		conn := newPostgresConnectorWithBackend(ConnectionConfig{}, backend)
		ok, err := conn.VerifyJoin(context.Background(), "public", "orders", "cid", "public", "customers", "id")
		require.NoError(t, err)
		require.False(t, ok)
	})

	t.Run("retries with CAST AS TEXT on SQLSTATE 42883", func(t *testing.T) {
		attempt := 0
		backend := &mockPGBackend{
			onQuery: func(sql string, _ []any) (pgRows, error) {
				attempt++
				if attempt == 1 {
					return nil, &pgconn.PgError{Code: "42883", Message: "operator does not exist: integer = text"}
				}
				require.Contains(t, sql, "CAST(")
				require.Contains(t, sql, "AS TEXT)")
				return newMockRowSet([]string{"hit"}, [][]any{{1}}), nil
			},
		}
		conn := newPostgresConnectorWithBackend(ConnectionConfig{}, backend)
		ok, err := conn.VerifyJoin(context.Background(), "public", "orders", "cid", "public", "customers", "id")
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, 2, attempt)
	})
}

func TestPostgresConnectorProbeDistinctValues(t *testing.T) {
	backend := &mockPGBackend{
		onQuery: func(sql string, _ []any) (pgRows, error) {
			if strings.Contains(sql, "SELECT DISTINCT") {
				return newMockRowSet([]string{"val"}, [][]any{{"A"}, {"B"}}), nil
			}
			return newMockRowSet([]string{"val"}, [][]any{{"PAID"}, {"PENDING"}}), nil
		},
	}
	conn := newPostgresConnectorWithBackend(ConnectionConfig{}, backend)

	ascVals, err := conn.ProbeDistinctValues(context.Background(), "public", "orders", "code", 10, true)
	require.NoError(t, err)
	require.Equal(t, []any{"A", "B"}, ascVals)
	require.Contains(t, backend.queryCalls[0].sql, "ORDER BY \"code\" ASC")

	freqVals, err := conn.ProbeDistinctValues(context.Background(), "public", "orders", "status", 10, false)
	require.NoError(t, err)
	require.Equal(t, []any{"PAID", "PENDING"}, freqVals)
	require.Contains(t, backend.queryCalls[1].sql, "GROUP BY \"status\" ORDER BY COUNT(*) DESC")
}

func TestPostgresConnectorLiveOptional(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("WEKNORA_ONTOLOGY_TEST_PG_DSN"))
	if dsn == "" {
		t.Skip("set WEKNORA_ONTOLOGY_TEST_PG_DSN to run live PostgreSQL connector test")
	}
	parsed, err := pgconn.ParseConfig(dsn)
	require.NoError(t, err)
	conn, err := NewPostgresConnector(context.Background(), ConnectionConfig{
		Host:     parsed.Host,
		Port:     int(parsed.Port),
		Database: parsed.Database,
		Username: parsed.User,
		Password: parsed.Password,
	})
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	require.NoError(t, conn.Ping(context.Background()))
	schemas, err := conn.ListSchemas(context.Background())
	require.NoError(t, err)
	require.NotEmpty(t, schemas)
}

func mustPGNumeric(t *testing.T, s string) pgtype.Numeric {
	t.Helper()
	var n pgtype.Numeric
	require.NoError(t, n.Scan(s))
	return n
}

func TestPostgresConnectorExecuteReadOnly_NumericNormalization(t *testing.T) {
	posNum := mustPGNumeric(t, "800.00")
	negPtr := mustPGNumeric(t, "-12.34")
	highPrec := mustPGNumeric(t, "12345678901234567890123456.7890")
	nullNum := pgtype.Numeric{Valid: false}
	nanNum := pgtype.Numeric{Valid: true, NaN: true}
	infNum := pgtype.Numeric{Valid: true, InfinityModifier: pgtype.Infinity}
	negInfNum := pgtype.Numeric{Valid: true, InfinityModifier: pgtype.NegativeInfinity}
	var nilPtr *pgtype.Numeric

	backend := &mockPGBackend{
		onQuery: func(_ string, _ []any) (pgRows, error) {
			return newMockRowSet(
				[]string{"pos", "neg_ptr", "high_prec", "null_num", "nil_ptr", "nan_num", "inf_num", "neg_inf"},
				[][]any{{posNum, &negPtr, highPrec, nullNum, nilPtr, nanNum, infNum, negInfNum}},
			), nil
		},
	}

	conn := newPostgresConnectorWithBackend(ConnectionConfig{QueryTimeout: 5 * time.Second}, backend)
	res, err := conn.ExecuteReadOnly(context.Background(), "SELECT 1", 5*time.Second, 10)
	require.NoError(t, err)
	require.Len(t, res.Rows, 1)

	row := res.Rows[0]
	require.Equal(t, json.Number("800.00"), row["pos"])
	require.Equal(t, json.Number("-12.34"), row["neg_ptr"])
	require.Equal(t, json.Number("12345678901234567890123456.7890"), row["high_prec"])
	require.Nil(t, row["null_num"])
	require.Nil(t, row["nil_ptr"])
	require.Equal(t, "NaN", row["nan_num"])
	require.Equal(t, "Infinity", row["inf_num"])
	require.Equal(t, "-Infinity", row["neg_inf"])

	encoded, err := json.Marshal(res.Rows)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"pos":800.00`)
	require.Contains(t, string(encoded), `"high_prec":12345678901234567890123456.7890`)
}

func TestPostgresConnector_HostnameAllowlistPreservedBeforeDNS(t *testing.T) {
	origLookup := dbLookupIPAddr
	origDial := dbDialRaw
	origDBAllowlist, hadDBAllowlist := os.LookupEnv(EnvOntologyDBAllowlist)
	origSSRFWhitelist, hadSSRFWhitelist := os.LookupEnv("SSRF_WHITELIST")
	t.Cleanup(func() {
		dbLookupIPAddr = origLookup
		dbDialRaw = origDial
		if hadDBAllowlist {
			_ = os.Setenv(EnvOntologyDBAllowlist, origDBAllowlist)
		} else {
			_ = os.Unsetenv(EnvOntologyDBAllowlist)
		}
		if hadSSRFWhitelist {
			_ = os.Setenv("SSRF_WHITELIST", origSSRFWhitelist)
		} else {
			_ = os.Unsetenv("SSRF_WHITELIST")
		}
		utils.ResetSSRFWhitelistForTest()
	})

	_ = os.Unsetenv("SSRF_WHITELIST")
	utils.ResetSSRFWhitelistForTest()

	var lookedUpHosts []string
	var dialedAddrs []string
	dbLookupIPAddr = func(_ context.Context, host string) ([]net.IPAddr, error) {
		lookedUpHosts = append(lookedUpHosts, host)
		if host == "localhost" {
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
		}
		return nil, fmt.Errorf("unexpected lookup host %s", host)
	}
	dbDialRaw = func(_ context.Context, _ string, addr string, _ time.Duration) (net.Conn, error) {
		dialedAddrs = append(dialedAddrs, addr)
		c1, c2 := net.Pipe()
		// 立即关闭服务端端点，触发 PG 握手 EOF 而不真实启动 PG。
		_ = c2.Close()
		return c1, nil
	}

	// 1. 仅放行域名 localhost 时，pgx 不应提前将域名解析成 127.0.0.1，必须经白名单与固定 IP 拨号。
	_ = os.Setenv(EnvOntologyDBAllowlist, "localhost")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := NewPostgresConnector(ctx, ConnectionConfig{
		Host:           "localhost",
		Port:           5432,
		Database:       "analytics",
		Username:       "ro",
		SSLMode:        "disable",
		ConnectTimeout: 2 * time.Second,
	})
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	pingErr := conn.Ping(ctx)
	require.Error(t, pingErr)
	require.NotContains(t, pingErr.Error(), "database connection blocked", "allowlisted hostname must pass SSRF guard")
	require.Equal(t, []string{"localhost"}, lookedUpHosts)
	require.Equal(t, []string{"127.0.0.1:5432"}, dialedAddrs)

	// 2. 未放行 localhost 时，必须在 DNS 解析之前直接拦截，不触发 DNS 或 TCP 拨号。
	lookedUpHosts = nil
	dialedAddrs = nil
	_ = os.Unsetenv(EnvOntologyDBAllowlist)
	connBlocked, err := NewPostgresConnector(ctx, ConnectionConfig{
		Host:           "localhost",
		Port:           5432,
		Database:       "analytics",
		Username:       "ro",
		SSLMode:        "disable",
		ConnectTimeout: 2 * time.Second,
	})
	require.NoError(t, err)
	defer func() { _ = connBlocked.Close() }()

	blockedErr := connBlocked.Ping(ctx)
	require.Error(t, blockedErr)
	require.Contains(t, blockedErr.Error(), "database connection blocked")
	require.Empty(t, lookedUpHosts)
	require.Empty(t, dialedAddrs)
}

func TestPostgresConnector_DefaultPreferTLSFallbackUsesConfiguredHostAndPort(t *testing.T) {
	origLookup := dbLookupIPAddr
	origDial := dbDialRaw
	t.Cleanup(func() {
		dbLookupIPAddr = origLookup
		dbDialRaw = origDial
		utils.ResetSSRFWhitelistForTest()
	})

	t.Setenv("PGHOST", "wrong-env-host.invalid")
	t.Setenv("PGPORT", "19999")
	t.Setenv("SSRF_WHITELIST", "")
	t.Setenv(EnvOntologyDBAllowlist, "localhost")
	utils.ResetSSRFWhitelistForTest()

	// 1. 验证默认 sslmode=prefer、allow 与 verify-full 的池配置与 Fallbacks 不受 PGHOST/PGPORT 影响。
	preferPoolCfg, err := buildPostgresPoolConfig(ConnectionConfig{
		Host:           "localhost",
		Port:           55432,
		Database:       "analytics",
		Username:       "ro",
		ConnectTimeout: 2 * time.Second,
	})
	require.NoError(t, err)
	require.Equal(t, "localhost", preferPoolCfg.ConnConfig.Host)
	require.Equal(t, uint16(55432), preferPoolCfg.ConnConfig.Port)
	require.NotNil(t, preferPoolCfg.ConnConfig.TLSConfig)
	require.Len(t, preferPoolCfg.ConnConfig.Fallbacks, 1)
	require.Equal(t, "localhost", preferPoolCfg.ConnConfig.Fallbacks[0].Host)
	require.Equal(t, uint16(55432), preferPoolCfg.ConnConfig.Fallbacks[0].Port)
	require.Nil(t, preferPoolCfg.ConnConfig.Fallbacks[0].TLSConfig)

	allowPoolCfg, err := buildPostgresPoolConfig(ConnectionConfig{
		Host:           "localhost",
		Port:           55432,
		Database:       "analytics",
		Username:       "ro",
		SSLMode:        "allow",
		ConnectTimeout: 2 * time.Second,
	})
	require.NoError(t, err)
	require.Equal(t, "localhost", allowPoolCfg.ConnConfig.Host)
	require.Equal(t, uint16(55432), allowPoolCfg.ConnConfig.Port)
	require.Nil(t, allowPoolCfg.ConnConfig.TLSConfig)
	require.Len(t, allowPoolCfg.ConnConfig.Fallbacks, 1)
	require.Equal(t, "localhost", allowPoolCfg.ConnConfig.Fallbacks[0].Host)
	require.Equal(t, uint16(55432), allowPoolCfg.ConnConfig.Fallbacks[0].Port)
	require.NotNil(t, allowPoolCfg.ConnConfig.Fallbacks[0].TLSConfig)

	verifyFullPoolCfg, err := buildPostgresPoolConfig(ConnectionConfig{
		Host:           "db.example.com",
		Port:           55432,
		Database:       "analytics",
		Username:       "ro",
		SSLMode:        "verify-full",
		ConnectTimeout: 2 * time.Second,
	})
	require.NoError(t, err)
	require.NotNil(t, verifyFullPoolCfg.ConnConfig.TLSConfig)
	require.Equal(t, "db.example.com", verifyFullPoolCfg.ConnConfig.TLSConfig.ServerName)

	// 2. 通过 net.Pipe 模拟默认 sslmode=prefer 下服务端拒绝 TLS（回复 'N'），验证二次回退拨号仍指向 127.0.0.1:55432 而非 PGPORT。
	var lookupHosts []string
	var dialedAddrs []string
	sslRequestReceived := false
	serverDone := make(chan struct{})
	var dialCount int

	dbLookupIPAddr = func(_ context.Context, host string) ([]net.IPAddr, error) {
		lookupHosts = append(lookupHosts, host)
		if host == "localhost" {
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
		}
		return nil, fmt.Errorf("unexpected lookup host %s", host)
	}
	dbDialRaw = func(_ context.Context, _ string, addr string, _ time.Duration) (net.Conn, error) {
		dialedAddrs = append(dialedAddrs, addr)
		dialCount++
		if dialCount == 1 {
			c1, c2 := net.Pipe()
			go func() {
				defer close(serverDone)
				defer func() { _ = c2.Close() }()
				buf := make([]byte, 8)
				if _, readErr := io.ReadFull(c2, buf); readErr == nil {
					sslRequestReceived = true
					_, _ = c2.Write([]byte{'N'})
				}
			}()
			return c1, nil
		}
		return nil, errors.New("fallback-dial-observed")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := NewPostgresConnector(ctx, ConnectionConfig{
		Host:           "localhost",
		Port:           55432,
		Database:       "analytics",
		Username:       "ro",
		ConnectTimeout: 2 * time.Second,
	})
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	pingErr := conn.Ping(ctx)
	<-serverDone
	require.Error(t, pingErr)
	require.Contains(t, pingErr.Error(), "fallback-dial-observed")
	require.True(t, sslRequestReceived, "expected pgx to send SSLRequest on first dial")
	require.Equal(t, []string{"localhost", "localhost"}, lookupHosts)
	require.Equal(t, []string{"127.0.0.1:55432", "127.0.0.1:55432"}, dialedAddrs)
}

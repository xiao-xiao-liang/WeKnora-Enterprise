package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type pgRows interface {
	FieldDescriptions() []pgconn.FieldDescription
	Next() bool
	Values() ([]any, error)
	Err() error
	Close()
}

type pgTx interface {
	Query(ctx context.Context, sql string, args ...any) (pgRows, error)
	Exec(ctx context.Context, sql string, args ...any) error
	Rollback(ctx context.Context) error
}

type pgBackend interface {
	BeginReadOnly(ctx context.Context) (pgTx, error)
	Close()
}

type poolBackend struct {
	pool *pgxpool.Pool
}

func (b *poolBackend) BeginReadOnly(ctx context.Context) (pgTx, error) {
	tx, err := b.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	return &poolTx{tx: tx}, nil
}

func (b *poolBackend) Close() {
	if b.pool != nil {
		b.pool.Close()
	}
}

type poolTx struct {
	tx pgx.Tx
}

func (t *poolTx) Query(ctx context.Context, sql string, args ...any) (pgRows, error) {
	rows, err := t.tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (t *poolTx) Exec(ctx context.Context, sql string, args ...any) error {
	_, err := t.tx.Exec(ctx, sql, args...)
	return err
}

func (t *poolTx) Rollback(ctx context.Context) error {
	return t.tx.Rollback(ctx)
}

// PostgresConnector 实现针对外部 PostgreSQL 库的只读元数据抽取与安全查询执行。
type PostgresConnector struct {
	cfg     ConnectionConfig
	backend pgBackend
}

var allowedPGSSLModes = map[string]bool{
	"disable":     true,
	"allow":       true,
	"prefer":      true,
	"require":     true,
	"verify-ca":   true,
	"verify-full": true,
}

// NewPostgresConnector 校验连接参数并初始化带 SSRF 防护与连接池的 PostgreSQL 连接器。
func NewPostgresConnector(ctx context.Context, cfg ConnectionConfig) (*PostgresConnector, error) {
	poolCfg, err := buildPostgresPoolConfig(cfg)
	if err != nil {
		return nil, err
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("create PostgreSQL connection pool: %w", err)
	}
	return newPostgresConnectorWithBackend(cfg, &poolBackend{pool: pool}), nil
}

// buildPostgresPoolConfig 构建带 SSRF 拨号与域名透传的连接池配置，并确保 TLS 回退配置锁定当前主机与端口，
// 避免 pgxpool.ParseConfig 在未显式传入 host/port 时受宿主环境变量 PGHOST/PGPORT 影响。
func buildPostgresPoolConfig(cfg ConnectionConfig) (*pgxpool.Config, error) {
	if err := cfg.Validate(types.OntologyDialectPostgres); err != nil {
		return nil, err
	}
	if strings.Contains(cfg.Host, ",") {
		return nil, fmt.Errorf("invalid PostgreSQL host %q: multiple hosts are not supported", cfg.Host)
	}

	sslMode := strings.ToLower(strings.TrimSpace(cfg.SSLMode))
	if sslMode == "" {
		sslMode = "prefer"
	}
	if !allowedPGSSLModes[sslMode] {
		return nil, fmt.Errorf("unsupported PostgreSQL ssl_mode: %q", cfg.SSLMode)
	}

	// 显式传入 host/port/sslmode（不将用户名与密码拼入 DSN），防止 pgx Fallbacks 继承 PGHOST/PGPORT。
	connStr := fmt.Sprintf("host=%s port=%d sslmode=%s", quotePGConnValue(cfg.Host), cfg.Port, sslMode)
	poolCfg, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		return nil, fmt.Errorf("build PostgreSQL pool config: %w", err)
	}
	poolCfg.ConnConfig.Host = cfg.Host
	poolCfg.ConnConfig.Port = uint16(cfg.Port)
	poolCfg.ConnConfig.Database = cfg.Database
	poolCfg.ConnConfig.User = cfg.Username
	poolCfg.ConnConfig.Password = cfg.Password
	poolCfg.ConnConfig.ConnectTimeout = cfg.ConnectTimeout
	poolCfg.ConnConfig.DialFunc = newSafePGDialFunc(cfg.Host)
	// 透传原始主机名，避免 pgx 提前解析 DNS 后以纯 IP 拨号，导致按域名配置的白名单与 DNS-only 拦截失效。
	poolCfg.ConnConfig.LookupFunc = func(_ context.Context, host string) ([]string, error) {
		return []string{host}, nil
	}

	isLiteralIP := net.ParseIP(cfg.Host) != nil
	if poolCfg.ConnConfig.TLSConfig != nil && !isLiteralIP {
		poolCfg.ConnConfig.TLSConfig.ServerName = cfg.Host
	}
	for _, fb := range poolCfg.ConnConfig.Fallbacks {
		fb.Host = cfg.Host
		fb.Port = uint16(cfg.Port)
		if fb.TLSConfig != nil && !isLiteralIP {
			fb.TLSConfig.ServerName = cfg.Host
		}
	}

	poolCfg.MaxConns = 4
	poolCfg.MinConns = 0
	poolCfg.MaxConnIdleTime = 5 * time.Minute
	poolCfg.MaxConnLifetime = 30 * time.Minute
	return poolCfg, nil
}

func quotePGConnValue(v string) string {
	escaped := strings.ReplaceAll(v, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `'`, `\'`)
	return "'" + escaped + "'"
}

// newSafePGDialFunc 在 SafeDBDialContext 之上记录已通过域名校验并固定拨号的对端 IP，
// 以便 pgx CancelRequest 直接按 RemoteAddr IP 重连取消超时查询时保持域名白名单语义。
func newSafePGDialFunc(expectedHost string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	var pinnedIPs sync.Map
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err == nil {
			if ip := net.ParseIP(host); ip != nil {
				if _, ok := pinnedIPs.Load(ip.String()); ok && !restrictedNonDBPorts[port] && IsOntologyDBAllowlisted(expectedHost) {
					return dbDialRaw(ctx, network, net.JoinHostPort(ip.String(), port), utils.OutboundDialTimeout())
				}
			}
		}

		conn, dialErr := SafeDBDialContext(ctx, network, addr)
		if dialErr != nil {
			return nil, dialErr
		}
		if remote := conn.RemoteAddr(); remote != nil {
			if rHost, _, splitErr := net.SplitHostPort(remote.String()); splitErr == nil {
				if ip := net.ParseIP(rHost); ip != nil {
					pinnedIPs.Store(ip.String(), struct{}{})
				}
			}
		}
		return conn, nil
	}
}

func newPostgresConnectorWithBackend(cfg ConnectionConfig, backend pgBackend) *PostgresConnector {
	return &PostgresConnector{
		cfg:     cfg,
		backend: backend,
	}
}

// Dialect 返回数据库方言标识。
func (c *PostgresConnector) Dialect() string {
	return types.OntologyDialectPostgres
}

// Close 释放连接池资源。
func (c *PostgresConnector) Close() error {
	if c.backend != nil {
		c.backend.Close()
	}
	return nil
}

func quotePGIdent(name string) string {
	return pgx.Identifier{name}.Sanitize()
}

func quotePGTable(schema, table string) string {
	if strings.TrimSpace(schema) == "" {
		return pgx.Identifier{table}.Sanitize()
	}
	return pgx.Identifier{schema, table}.Sanitize()
}

// Ping 验证数据库连通性与目录元数据可读性。
func (c *PostgresConnector) Ping(ctx context.Context) error {
	_, err := c.ExecuteReadOnly(ctx, "SELECT schema_name FROM information_schema.schemata LIMIT 1", c.cfg.ConnectTimeout, 1)
	return err
}

// ListSchemas 列出用户可见的业务 Schema（排除 pg_catalog、information_schema 与 pg_* 系统空间）。
func (c *PostgresConnector) ListSchemas(ctx context.Context) ([]string, error) {
	query := `
SELECT nspname
FROM pg_namespace
WHERE nspname NOT IN ('pg_catalog', 'information_schema')
  AND nspname NOT LIKE 'pg\_%' ESCAPE '\'
ORDER BY nspname`
	res, err := c.ExecuteReadOnly(ctx, query, c.cfg.QueryTimeout, 1000)
	if err != nil {
		return nil, fmt.Errorf("list PostgreSQL schemas: %w", err)
	}
	schemas := make([]string, 0, len(res.Rows))
	for _, row := range res.Rows {
		if name, ok := row["nspname"].(string); ok && name != "" {
			schemas = append(schemas, name)
		}
	}
	return schemas, nil
}

// ExtractCatalog 从 PostgreSQL 系统目录抽取表、视图、字段、主键与声明外键。
func (c *PostgresConnector) ExtractCatalog(ctx context.Context, schemaWhitelist []string) (*CatalogSnapshot, error) {
	whitelist := NormalizeSchemaWhitelist(schemaWhitelist)
	snapshot := &CatalogSnapshot{}

	tx, err := c.backend.BeginReadOnly(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin read-only tx for catalog extraction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if err := applyPGStatementTimeout(ctx, tx, c.cfg.QueryTimeout); err != nil {
		return nil, err
	}

	type tableKey struct {
		schema string
		table  string
	}
	tableMap := make(map[tableKey]*TableInfo)
	tableOrder := make([]tableKey, 0)
	schemaSeen := make(map[string]struct{})

	// 1. 抽取可查询的普通表、分区父表、视图、物化视图与外部表
	tablesSQL := `
SELECT
    n.nspname AS table_schema,
    c.relname AS table_name,
    CASE c.relkind
        WHEN 'v' THEN 'VIEW'
        WHEN 'm' THEN 'MATERIALIZED VIEW'
        ELSE 'BASE TABLE'
    END AS table_type,
    GREATEST(c.reltuples::bigint, 0) AS row_count_est
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname NOT IN ('pg_catalog', 'information_schema')
  AND n.nspname NOT LIKE 'pg\_%' ESCAPE '\'
  AND c.relispartition = false
  AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
  AND has_table_privilege(c.oid, 'SELECT')
ORDER BY n.nspname, c.relname`

	tRows, err := tx.Query(ctx, tablesSQL)
	if err != nil {
		return nil, fmt.Errorf("extract PostgreSQL tables: %w", err)
	}
	for tRows.Next() {
		vals, scanErr := tRows.Values()
		if scanErr != nil {
			tRows.Close()
			return nil, fmt.Errorf("scan PostgreSQL table row: %w", scanErr)
		}
		if len(vals) < 4 {
			continue
		}
		schemaName := toString(vals[0])
		if whitelist != nil {
			if _, ok := whitelist[strings.ToLower(schemaName)]; !ok {
				continue
			}
		}
		tableName := toString(vals[1])
		key := tableKey{schema: schemaName, table: tableName}
		if _, exists := schemaSeen[schemaName]; !exists {
			schemaSeen[schemaName] = struct{}{}
			snapshot.Schemas = append(snapshot.Schemas, SchemaInfo{Name: schemaName})
		}
		info := &TableInfo{
			Schema:      schemaName,
			Name:        tableName,
			TableType:   toString(vals[2]),
			RowCountEst: toInt64(vals[3]),
		}
		tableMap[key] = info
		tableOrder = append(tableOrder, key)
	}
	if err := tRows.Err(); err != nil {
		tRows.Close()
		return nil, fmt.Errorf("iterate PostgreSQL tables: %w", err)
	}
	tRows.Close()

	// 2. 抽取字段元数据（使用 format_type 保留数组与枚举名，使用 row_number 规避已删列 attnum 空洞）
	colsSQL := `
SELECT
    n.nspname AS table_schema,
    c.relname AS table_name,
    a.attname AS column_name,
    format_type(a.atttypid, NULL) AS data_type,
    NOT a.attnotnull AS is_nullable,
    row_number() OVER (PARTITION BY c.oid ORDER BY a.attnum)::int AS ordinal_position
FROM pg_attribute a
JOIN pg_class c ON c.oid = a.attrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname NOT IN ('pg_catalog', 'information_schema')
  AND n.nspname NOT LIKE 'pg\_%' ESCAPE '\'
  AND c.relispartition = false
  AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
  AND has_table_privilege(c.oid, 'SELECT')
  AND a.attnum > 0
  AND NOT a.attisdropped
ORDER BY n.nspname, c.relname, a.attnum`

	cRows, err := tx.Query(ctx, colsSQL)
	if err != nil {
		return nil, fmt.Errorf("extract PostgreSQL columns: %w", err)
	}
	for cRows.Next() {
		vals, scanErr := cRows.Values()
		if scanErr != nil {
			cRows.Close()
			return nil, fmt.Errorf("scan PostgreSQL column row: %w", scanErr)
		}
		if len(vals) < 6 {
			continue
		}
		key := tableKey{schema: toString(vals[0]), table: toString(vals[1])}
		tbl, ok := tableMap[key]
		if !ok {
			continue
		}
		tbl.Columns = append(tbl.Columns, ColumnInfo{
			Schema:          key.schema,
			Table:           key.table,
			Name:            toString(vals[2]),
			DataType:        toString(vals[3]),
			IsNullable:      toBoolPtr(vals[4]),
			OrdinalPosition: int(toInt64(vals[5])),
		})
	}
	if err := cRows.Err(); err != nil {
		cRows.Close()
		return nil, fmt.Errorf("iterate PostgreSQL columns: %w", err)
	}
	cRows.Close()

	// 3. 抽取主键列（直接读取 pg_constraint，只读权限下也可正常读取）
	pksSQL := `
SELECT
    ns.nspname AS table_schema,
    rel.relname AS table_name,
    col.attname AS column_name,
    key.ordinal_position::int AS ordinal_position
FROM pg_constraint con
CROSS JOIN LATERAL unnest(con.conkey) WITH ORDINALITY AS key(attnum, ordinal_position)
JOIN pg_class rel ON rel.oid = con.conrelid
JOIN pg_namespace ns ON ns.oid = rel.relnamespace
JOIN pg_attribute col ON col.attrelid = con.conrelid AND col.attnum = key.attnum
WHERE con.contype = 'p'
  AND ns.nspname NOT IN ('pg_catalog', 'information_schema')
ORDER BY ns.nspname, rel.relname, key.ordinal_position`

	pkRows, err := tx.Query(ctx, pksSQL)
	if err != nil {
		return nil, fmt.Errorf("extract PostgreSQL primary keys: %w", err)
	}
	for pkRows.Next() {
		vals, scanErr := pkRows.Values()
		if scanErr != nil {
			pkRows.Close()
			return nil, fmt.Errorf("scan PostgreSQL primary key row: %w", scanErr)
		}
		if len(vals) < 3 {
			continue
		}
		key := tableKey{schema: toString(vals[0]), table: toString(vals[1])}
		if tbl, ok := tableMap[key]; ok {
			tbl.PrimaryKeys = append(tbl.PrimaryKeys, toString(vals[2]))
		}
	}
	if err := pkRows.Err(); err != nil {
		pkRows.Close()
		return nil, fmt.Errorf("iterate PostgreSQL primary keys: %w", err)
	}
	pkRows.Close()

	// 4. 抽取声明外键（成对 zip conkey/confkey，避免复合外键交叉笛卡尔积）
	fksSQL := `
SELECT
    src_ns.nspname AS table_schema,
    src.relname AS table_name,
    src_col.attname AS column_name,
    ref_ns.nspname AS referenced_schema,
    ref.relname AS referenced_table,
    ref_col.attname AS referenced_column
FROM pg_constraint con
CROSS JOIN LATERAL unnest(con.conkey, con.confkey) AS key(src_attnum, ref_attnum)
JOIN pg_class src ON src.oid = con.conrelid
JOIN pg_namespace src_ns ON src_ns.oid = src.relnamespace
JOIN pg_attribute src_col ON src_col.attrelid = con.conrelid AND src_col.attnum = key.src_attnum
JOIN pg_class ref ON ref.oid = con.confrelid
JOIN pg_namespace ref_ns ON ref_ns.oid = ref.relnamespace
JOIN pg_attribute ref_col ON ref_col.attrelid = con.confrelid AND ref_col.attnum = key.ref_attnum
WHERE con.contype = 'f'
  AND src_ns.nspname NOT IN ('pg_catalog', 'information_schema')
ORDER BY src_ns.nspname, src.relname, src_col.attname, ref_ns.nspname, ref.relname, ref_col.attname`

	fkRows, err := tx.Query(ctx, fksSQL)
	if err != nil {
		return nil, fmt.Errorf("extract PostgreSQL foreign keys: %w", err)
	}
	for fkRows.Next() {
		vals, scanErr := fkRows.Values()
		if scanErr != nil {
			fkRows.Close()
			return nil, fmt.Errorf("scan PostgreSQL foreign key row: %w", scanErr)
		}
		if len(vals) < 6 {
			continue
		}
		srcKey := tableKey{schema: toString(vals[0]), table: toString(vals[1])}
		tgtKey := tableKey{schema: toString(vals[3]), table: toString(vals[4])}
		if _, ok := tableMap[srcKey]; !ok {
			continue
		}
		if _, ok := tableMap[tgtKey]; !ok {
			continue
		}
		snapshot.ForeignKeys = append(snapshot.ForeignKeys, ForeignKeyInfo{
			SourceSchema: srcKey.schema,
			SourceTable:  srcKey.table,
			SourceColumn: toString(vals[2]),
			TargetSchema: tgtKey.schema,
			TargetTable:  tgtKey.table,
			TargetColumn: toString(vals[5]),
		})
	}
	if err := fkRows.Err(); err != nil {
		fkRows.Close()
		return nil, fmt.Errorf("iterate PostgreSQL foreign keys: %w", err)
	}
	fkRows.Close()

	snapshot.Tables = make([]TableInfo, 0, len(tableOrder))
	for _, key := range tableOrder {
		snapshot.Tables = append(snapshot.Tables, *tableMap[key])
	}
	return snapshot, nil
}

// SampleTable 只读抽样目标表的指定列数据。
func (c *PostgresConnector) SampleTable(ctx context.Context, schema, table string, columns []string, limit int) (*QueryResult, error) {
	if limit <= 0 {
		limit = DefaultSampleLimit
	}
	colClause := "*"
	if len(columns) > 0 {
		quotedCols := make([]string, 0, len(columns))
		for _, col := range columns {
			quotedCols = append(quotedCols, quotePGIdent(col))
		}
		colClause = strings.Join(quotedCols, ", ")
	}
	sql := fmt.Sprintf("SELECT %s FROM %s LIMIT $1", colClause, quotePGTable(schema, table))
	return c.execReadOnlyWithArgs(ctx, sql, c.cfg.QueryTimeout, limit, limit)
}

// ProbeDistinctValues 探测单列非空枚举值，orderAsc=true 按升序取唯一值，否则按频次降序取高频样本。
func (c *PostgresConnector) ProbeDistinctValues(ctx context.Context, schema, table, column string, limit int, orderAsc bool) ([]any, error) {
	if limit <= 0 {
		limit = DefaultMaxRows
	}
	qTable := quotePGTable(schema, table)
	qCol := quotePGIdent(column)
	var sql string
	if orderAsc {
		sql = fmt.Sprintf(
			"SELECT DISTINCT %s AS val FROM %s WHERE %s IS NOT NULL ORDER BY %s ASC LIMIT $1",
			qCol, qTable, qCol, qCol,
		)
	} else {
		sql = fmt.Sprintf(
			"SELECT %s AS val FROM %s WHERE %s IS NOT NULL GROUP BY %s ORDER BY COUNT(*) DESC, %s ASC LIMIT $1",
			qCol, qTable, qCol, qCol, qCol,
		)
	}
	res, err := c.execReadOnlyWithArgs(ctx, sql, c.cfg.QueryTimeout, limit, limit)
	if err != nil {
		return nil, err
	}
	values := make([]any, 0, len(res.Rows))
	for _, row := range res.Rows {
		values = append(values, row["val"])
	}
	return values, nil
}

// CountNonNullBatch 按批统计多个字段的非空行数，用于识别整表全空字段。
func (c *PostgresConnector) CountNonNullBatch(ctx context.Context, schema, table string, columns []string) (map[string]int64, error) {
	counts := make(map[string]int64, len(columns))
	if len(columns) == 0 {
		return counts, nil
	}
	qTable := quotePGTable(schema, table)
	for start := 0; start < len(columns); start += DefaultCountBatchSize {
		end := start + DefaultCountBatchSize
		if end > len(columns) {
			end = len(columns)
		}
		batch := columns[start:end]
		exprs := make([]string, 0, len(batch))
		for i, col := range batch {
			exprs = append(exprs, fmt.Sprintf("COUNT(%s) AS c_%d", quotePGIdent(col), i))
		}
		sql := fmt.Sprintf("SELECT %s FROM %s", strings.Join(exprs, ", "), qTable)
		res, err := c.execReadOnlyWithArgs(ctx, sql, c.cfg.QueryTimeout, 1)
		if err != nil {
			return nil, fmt.Errorf("count non-null batch for %s: %w", qTable, err)
		}
		if len(res.Rows) > 0 {
			row := res.Rows[0]
			for i, col := range batch {
				counts[col] = toInt64(row[fmt.Sprintf("c_%d", i)])
			}
		}
	}
	return counts, nil
}

// VerifyJoin 验证两列间是否存在实际可连接的数据交集；若类型不兼容（42883/42804）自动强转 TEXT 重试。
func (c *PostgresConnector) VerifyJoin(ctx context.Context, leftSchema, leftTable, leftCol, rightSchema, rightTable, rightCol string) (bool, error) {
	qLeftTbl := quotePGTable(leftSchema, leftTable)
	qRightTbl := quotePGTable(rightSchema, rightTable)
	qLeftCol := quotePGIdent(leftCol)
	qRightCol := quotePGIdent(rightCol)

	directSQL := fmt.Sprintf(
		"SELECT 1 AS hit FROM %s AS l JOIN %s AS r ON l.%s = r.%s LIMIT 1",
		qLeftTbl, qRightTbl, qLeftCol, qRightCol,
	)
	res, err := c.execReadOnlyWithArgs(ctx, directSQL, c.cfg.QueryTimeout, 1)
	if err == nil {
		return len(res.Rows) > 0, nil
	}
	if !isPGTypeMismatchError(err) {
		return false, err
	}

	castSQL := fmt.Sprintf(
		"SELECT 1 AS hit FROM %s AS l JOIN %s AS r ON CAST(l.%s AS TEXT) = CAST(r.%s AS TEXT) LIMIT 1",
		qLeftTbl, qRightTbl, qLeftCol, qRightCol,
	)
	res, err = c.execReadOnlyWithArgs(ctx, castSQL, c.cfg.QueryTimeout, 1)
	if err != nil {
		return false, err
	}
	return len(res.Rows) > 0, nil
}

// ExtractQueryHistory 从当前数据库的 pg_stat_statements 视图只读抽取高频 SELECT/WITH 查询。
// 使用独立的 DefaultQueryHistoryMaxSQLChars 截断上限，避免复用 500 字符单元格截断逻辑破坏长 SQL 的 AST 解析。
func (c *PostgresConnector) ExtractQueryHistory(ctx context.Context, limit int) ([]QueryHistoryEntry, error) {
	if c == nil || c.backend == nil {
		return nil, fmt.Errorf("PostgreSQL connection is not initialized")
	}
	effLimit := normalizeQueryHistoryLimit(limit)
	timeout := c.cfg.QueryTimeout
	if timeout <= 0 {
		timeout = DefaultQueryTimeout
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	tx, err := c.backend.BeginReadOnly(execCtx)
	if err != nil {
		return nil, fmt.Errorf("begin PostgreSQL read-only transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if err := applyPGStatementTimeout(execCtx, tx, timeout); err != nil {
		return nil, err
	}

	const query = `
SELECT query, calls
FROM pg_stat_statements
WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
  AND query IS NOT NULL
  AND btrim(query) <> ''
ORDER BY calls DESC
LIMIT $1`

	rows, err := tx.Query(execCtx, query, effLimit)
	if err != nil {
		return nil, mapPGQueryHistoryError(err)
	}
	defer rows.Close()

	entries := make([]QueryHistoryEntry, 0)
	for rows.Next() {
		vals, scanErr := rows.Values()
		if scanErr != nil {
			return nil, fmt.Errorf("scan PostgreSQL query history row: %w", scanErr)
		}
		if len(vals) < 2 {
			continue
		}
		sqlText := strings.TrimSpace(truncateRunes(toString(vals[0]), DefaultQueryHistoryMaxSQLChars))
		if !isReadOnlyHistorySQL(sqlText) {
			continue
		}
		entries = append(entries, QueryHistoryEntry{
			SQL:   sqlText,
			Count: clampHistoryCount(toInt64(vals[1])),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, mapPGQueryHistoryError(err)
	}
	return entries, nil
}

func mapPGQueryHistoryError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "42501":
			return fmt.Errorf("insufficient privilege to read pg_stat_statements: grant pg_read_all_stats or SELECT on pg_stat_statements (or use upload mode): %w", err)
		case "42P01", "55000":
			return fmt.Errorf("pg_stat_statements is not enabled or installed on the target PostgreSQL database (enable the extension or use upload mode): %w", err)
		}
	}
	return fmt.Errorf("extract PostgreSQL query history: %w", err)
}

func isPGTypeMismatchError(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		// 42883: undefined_function (operator does not exist), 42804: datatype_mismatch
		return pgErr.Code == "42883" || pgErr.Code == "42804"
	}
	return false
}

// ExecuteReadOnly 在只读事务与超时限制下执行单条 SQL，并强制限制返回行数与列名去重。
func (c *PostgresConnector) ExecuteReadOnly(ctx context.Context, query string, timeout time.Duration, maxRows int) (*QueryResult, error) {
	return c.execReadOnlyWithArgs(ctx, query, timeout, maxRows)
}

func (c *PostgresConnector) execReadOnlyWithArgs(ctx context.Context, query string, timeout time.Duration, maxRows int, args ...any) (*QueryResult, error) {
	if timeout <= 0 {
		timeout = c.cfg.QueryTimeout
		if timeout <= 0 {
			timeout = DefaultQueryTimeout
		}
	}
	if maxRows <= 0 {
		maxRows = DefaultMaxRows
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	tx, err := c.backend.BeginReadOnly(execCtx)
	if err != nil {
		return nil, fmt.Errorf("begin PostgreSQL read-only transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if err := applyPGStatementTimeout(execCtx, tx, timeout); err != nil {
		return nil, err
	}

	rows, err := tx.Query(execCtx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	fields := rows.FieldDescriptions()
	rawCols := make([]string, len(fields))
	for i, f := range fields {
		rawCols[i] = f.Name
	}
	columns := DeduplicateColumnNames(rawCols)

	resultRows := make([]map[string]any, 0)
	truncated := false
	for rows.Next() {
		if len(resultRows) >= maxRows {
			truncated = true
			break
		}
		vals, scanErr := rows.Values()
		if scanErr != nil {
			return nil, fmt.Errorf("scan PostgreSQL row: %w", scanErr)
		}
		rowMap := make(map[string]any, len(columns))
		for i, colName := range columns {
			if i < len(vals) {
				rowMap[colName] = normalizePGCellValue(vals[i], DefaultMaxCellChars)
			} else {
				rowMap[colName] = nil
			}
		}
		resultRows = append(resultRows, rowMap)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &QueryResult{
		Columns:   columns,
		Rows:      resultRows,
		RowCount:  len(resultRows),
		Truncated: truncated,
	}, nil
}

func applyPGStatementTimeout(ctx context.Context, tx pgTx, timeout time.Duration) error {
	ms := timeout.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	if err := tx.Exec(ctx, "SELECT set_config('statement_timeout', $1, true)", strconv.FormatInt(ms, 10)); err != nil {
		return fmt.Errorf("set PostgreSQL statement_timeout: %w", err)
	}
	return nil
}

func toString(v any) string {
	if v == nil {
		return ""
	}
	switch s := v.(type) {
	case string:
		return s
	case []byte:
		return string(s)
	default:
		return fmt.Sprint(s)
	}
}

func toInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int32:
		return int64(n)
	case int:
		return int64(n)
	case uint64:
		return int64(n)
	case float64:
		return int64(n)
	case float32:
		return int64(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i
		}
		if f, err := n.Float64(); err == nil {
			return int64(f)
		}
		return 0
	default:
		return 0
	}
}

// normalizePGCellValue 在 PostgreSQL 连接器输出边界统一转换单元格值，
// 将 pgtype.Numeric 规范化为保留小数精度的 json.Number（或非有限值的可读文本），避免下游图表与 JSON 序列化失效。
func normalizePGCellValue(val any, maxCellChars int) any {
	switch v := val.(type) {
	case pgtype.Numeric:
		return normalizePGNumeric(v, maxCellChars)
	case *pgtype.Numeric:
		if v == nil {
			return nil
		}
		return normalizePGNumeric(*v, maxCellChars)
	default:
		return NormalizeCellValue(val, maxCellChars)
	}
}

func normalizePGNumeric(n pgtype.Numeric, maxCellChars int) any {
	if !n.Valid {
		return nil
	}
	if n.NaN {
		return "NaN"
	}
	switch n.InfinityModifier {
	case pgtype.Infinity:
		return "Infinity"
	case pgtype.NegativeInfinity:
		return "-Infinity"
	}
	raw, err := n.Value()
	if err != nil || raw == nil {
		return nil
	}
	s := strings.TrimSpace(fmt.Sprint(raw))
	if isValidJSONNumber(s) {
		return json.Number(s)
	}
	return NormalizeCellValue(s, maxCellChars)
}

func isValidJSONNumber(s string) bool {
	if s == "" || (s[0] != '-' && (s[0] < '0' || s[0] > '9')) {
		return false
	}
	// JSON 数字不允许前导 '+'，且合法数字文本应满足 json.Valid 并可用于 json.Number。
	return json.Valid([]byte(s))
}

func toBoolPtr(v any) *bool {
	if v == nil {
		return nil
	}
	b, ok := v.(bool)
	if !ok {
		return nil
	}
	return &b
}

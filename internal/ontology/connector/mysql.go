package connector

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/go-sql-driver/mysql"
)

// OntologyMySQLSSRFNetwork 是为智能问数外部 MySQL 连接注册的专用拨号网络名，
// 底层统一路由到 SafeDBDialContext（支持 3306 端口与 WEKNORA_ONTOLOGY_DB_ALLOWLIST）。
const OntologyMySQLSSRFNetwork = "tcp-ontology-db-ssrf"

var (
	ontologyMySQLDialerOnce sync.Once
	_                       Connector = (*MySQLConnector)(nil)
)

func registerOntologyMySQLDialer() {
	ontologyMySQLDialerOnce.Do(func() {
		mysql.RegisterDialContext(OntologyMySQLSSRFNetwork, func(ctx context.Context, addr string) (net.Conn, error) {
			return SafeDBDialContext(ctx, "tcp", addr)
		})
	})
}

// MySQLConnector 实现针对外部 MySQL 库的只读元数据抽取与安全查询执行。
type MySQLConnector struct {
	cfg ConnectionConfig
	db  *sql.DB
}

// NewMySQLConnector 校验连接参数并初始化带 SSRF 防护与连接池的 MySQL 连接器。
func NewMySQLConnector(_ context.Context, cfg ConnectionConfig) (*MySQLConnector, error) {
	if err := cfg.Validate(types.OntologyDialectMySQL); err != nil {
		return nil, err
	}
	registerOntologyMySQLDialer()

	dsn, err := buildMySQLDSN(cfg)
	if err != nil {
		return nil, err
	}

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("open MySQL connection pool: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxIdleTime(5 * time.Minute)
	db.SetConnMaxLifetime(30 * time.Minute)

	return newMySQLConnectorWithDB(cfg, db), nil
}

func newMySQLConnectorWithDB(cfg ConnectionConfig, db *sql.DB) *MySQLConnector {
	if cfg.ConnectTimeout <= 0 {
		cfg.ConnectTimeout = DefaultConnectTimeout
	}
	if cfg.QueryTimeout <= 0 {
		cfg.QueryTimeout = DefaultQueryTimeout
	}
	return &MySQLConnector{
		cfg: cfg,
		db:  db,
	}
}

func buildMySQLDSN(cfg ConnectionConfig) (string, error) {
	if err := cfg.Validate(types.OntologyDialectMySQL); err != nil {
		return "", err
	}

	tlsMode, err := mapMySQLSSLMode(cfg.SSLMode)
	if err != nil {
		return "", err
	}

	mcfg := mysql.NewConfig()
	mcfg.User = cfg.Username
	mcfg.Passwd = cfg.Password
	mcfg.Net = OntologyMySQLSSRFNetwork
	mcfg.Addr = net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	mcfg.DBName = cfg.Database
	mcfg.ParseTime = true
	mcfg.MultiStatements = false
	mcfg.Timeout = cfg.ConnectTimeout
	mcfg.ReadTimeout = cfg.QueryTimeout
	mcfg.WriteTimeout = cfg.ConnectTimeout
	mcfg.TLSConfig = tlsMode

	return mcfg.FormatDSN(), nil
}

func mapMySQLSSLMode(sslMode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(sslMode)) {
	case "", "prefer", "preferred":
		return "preferred", nil
	case "disable", "false", "off":
		return "false", nil
	case "require", "skip-verify":
		return "skip-verify", nil
	case "verify-ca", "verify-full", "true":
		return "true", nil
	default:
		return "", fmt.Errorf("unsupported MySQL ssl_mode: %q", sslMode)
	}
}

// Dialect 返回数据库方言标识。
func (c *MySQLConnector) Dialect() string {
	return types.OntologyDialectMySQL
}

// Close 释放连接池资源。
func (c *MySQLConnector) Close() error {
	if c.db != nil {
		return c.db.Close()
	}
	return nil
}

func quoteMySQLIdent(name string) string {
	clean := strings.ReplaceAll(name, "\x00", "")
	escaped := strings.ReplaceAll(clean, "`", "``")
	return "`" + escaped + "`"
}

func quoteMySQLTable(schema, table string) string {
	if strings.TrimSpace(schema) == "" {
		return quoteMySQLIdent(table)
	}
	return quoteMySQLIdent(schema) + "." + quoteMySQLIdent(table)
}

func injectMySQLMaxExecutionTime(query string, timeout time.Duration) string {
	trimmed := strings.TrimLeftFunc(query, unicode.IsSpace)
	upper := strings.ToUpper(trimmed)
	if !strings.HasPrefix(upper, "SELECT") || len(trimmed) <= 6 {
		return query
	}
	nextCh := rune(trimmed[6])
	if !unicode.IsSpace(nextCh) && nextCh != '(' && nextCh != '/' {
		return query
	}
	if strings.Contains(upper, "MAX_EXECUTION_TIME") {
		return query
	}
	ms := timeout.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	prefixLen := len(query) - len(trimmed)
	return query[:prefixLen] + trimmed[:6] + fmt.Sprintf(" /*+ MAX_EXECUTION_TIME(%d) */", ms) + trimmed[6:]
}

// Ping 验证 MySQL 连通性与目录元数据可读性。
func (c *MySQLConnector) Ping(ctx context.Context) error {
	_, err := c.ExecuteReadOnly(ctx, "SELECT SCHEMA_NAME FROM information_schema.SCHEMATA LIMIT 1", c.cfg.ConnectTimeout, 1)
	return err
}

// ListSchemas 列出用户可见的业务库（排除 MySQL 内置系统库）。
func (c *MySQLConnector) ListSchemas(ctx context.Context) ([]string, error) {
	query := `
SELECT SCHEMA_NAME
FROM information_schema.SCHEMATA
WHERE SCHEMA_NAME NOT IN ('information_schema', 'mysql', 'performance_schema', 'sys')
ORDER BY SCHEMA_NAME`
	res, err := c.ExecuteReadOnly(ctx, query, c.cfg.QueryTimeout, 1000)
	if err != nil {
		return nil, fmt.Errorf("list MySQL schemas: %w", err)
	}
	schemas := make([]string, 0, len(res.Rows))
	for _, row := range res.Rows {
		if name := toString(row["SCHEMA_NAME"]); name != "" {
			schemas = append(schemas, name)
		}
	}
	return schemas, nil
}

// ExtractCatalog 从 MySQL information_schema 抽取表、视图、字段、主键与声明外键。
func (c *MySQLConnector) ExtractCatalog(ctx context.Context, schemaWhitelist []string) (*CatalogSnapshot, error) {
	if c.db == nil {
		return nil, fmt.Errorf("MySQL connection is not initialized")
	}
	whitelist := NormalizeSchemaWhitelist(schemaWhitelist)
	if whitelist == nil && strings.TrimSpace(c.cfg.Database) != "" {
		whitelist = NormalizeSchemaWhitelist([]string{c.cfg.Database})
	}

	timeout := c.cfg.QueryTimeout
	if timeout <= 0 {
		timeout = DefaultQueryTimeout
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	tx, err := c.db.BeginTx(execCtx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin MySQL read-only tx for catalog extraction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	type tableKey struct {
		schema string
		table  string
	}
	snapshot := &CatalogSnapshot{}
	tableMap := make(map[tableKey]*TableInfo)
	tableOrder := make([]tableKey, 0)
	schemaSeen := make(map[string]struct{})

	// 1. 抽取普通表与视图
	tablesSQL := `
SELECT
    TABLE_SCHEMA,
    TABLE_NAME,
    TABLE_TYPE,
    COALESCE(TABLE_ROWS, 0) AS row_count_est
FROM information_schema.TABLES
WHERE TABLE_SCHEMA NOT IN ('information_schema', 'mysql', 'performance_schema', 'sys')
  AND TABLE_TYPE IN ('BASE TABLE', 'VIEW')
ORDER BY TABLE_SCHEMA, TABLE_NAME`

	tRows, err := tx.QueryContext(execCtx, tablesSQL)
	if err != nil {
		return nil, fmt.Errorf("extract MySQL tables: %w", err)
	}
	for tRows.Next() {
		var schemaName, tableName, tableType string
		var rowCountEst sql.NullInt64
		if scanErr := tRows.Scan(&schemaName, &tableName, &tableType, &rowCountEst); scanErr != nil {
			_ = tRows.Close()
			return nil, fmt.Errorf("scan MySQL table row: %w", scanErr)
		}
		if whitelist != nil {
			if _, ok := whitelist[strings.ToLower(schemaName)]; !ok {
				continue
			}
		}
		key := tableKey{schema: schemaName, table: tableName}
		if _, exists := schemaSeen[schemaName]; !exists {
			schemaSeen[schemaName] = struct{}{}
			snapshot.Schemas = append(snapshot.Schemas, SchemaInfo{Name: schemaName})
		}
		var rowsEst int64
		if rowCountEst.Valid && rowCountEst.Int64 > 0 {
			rowsEst = rowCountEst.Int64
		}
		info := &TableInfo{
			Schema:      schemaName,
			Name:        tableName,
			TableType:   tableType,
			RowCountEst: rowsEst,
		}
		tableMap[key] = info
		tableOrder = append(tableOrder, key)
	}
	if err := tRows.Err(); err != nil {
		_ = tRows.Close()
		return nil, fmt.Errorf("iterate MySQL tables: %w", err)
	}
	_ = tRows.Close()

	// 2. 抽取字段元数据
	colsSQL := `
SELECT
    TABLE_SCHEMA,
    TABLE_NAME,
    COLUMN_NAME,
    COLUMN_TYPE,
    IS_NULLABLE,
    ORDINAL_POSITION
FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA NOT IN ('information_schema', 'mysql', 'performance_schema', 'sys')
ORDER BY TABLE_SCHEMA, TABLE_NAME, ORDINAL_POSITION`

	cRows, err := tx.QueryContext(execCtx, colsSQL)
	if err != nil {
		return nil, fmt.Errorf("extract MySQL columns: %w", err)
	}
	for cRows.Next() {
		var schemaName, tableName, colName, dataType, isNullableStr string
		var ordinalPos int
		if scanErr := cRows.Scan(&schemaName, &tableName, &colName, &dataType, &isNullableStr, &ordinalPos); scanErr != nil {
			_ = cRows.Close()
			return nil, fmt.Errorf("scan MySQL column row: %w", scanErr)
		}
		key := tableKey{schema: schemaName, table: tableName}
		tbl, ok := tableMap[key]
		if !ok {
			continue
		}
		tbl.Columns = append(tbl.Columns, ColumnInfo{
			Schema:          schemaName,
			Table:           tableName,
			Name:            colName,
			DataType:        dataType,
			IsNullable:      mysqlNullablePtr(isNullableStr),
			OrdinalPosition: ordinalPos,
		})
	}
	if err := cRows.Err(); err != nil {
		_ = cRows.Close()
		return nil, fmt.Errorf("iterate MySQL columns: %w", err)
	}
	_ = cRows.Close()

	// 3. 抽取主键列
	pksSQL := `
SELECT
    tc.TABLE_SCHEMA,
    tc.TABLE_NAME,
    kcu.COLUMN_NAME,
    kcu.ORDINAL_POSITION
FROM information_schema.TABLE_CONSTRAINTS tc
JOIN information_schema.KEY_COLUMN_USAGE kcu
  ON tc.CONSTRAINT_SCHEMA = kcu.CONSTRAINT_SCHEMA
 AND tc.TABLE_SCHEMA = kcu.TABLE_SCHEMA
 AND tc.TABLE_NAME = kcu.TABLE_NAME
 AND tc.CONSTRAINT_NAME = kcu.CONSTRAINT_NAME
WHERE tc.CONSTRAINT_TYPE = 'PRIMARY KEY'
  AND tc.TABLE_SCHEMA NOT IN ('information_schema', 'mysql', 'performance_schema', 'sys')
ORDER BY tc.TABLE_SCHEMA, tc.TABLE_NAME, kcu.ORDINAL_POSITION`

	pkRows, err := tx.QueryContext(execCtx, pksSQL)
	if err != nil {
		return nil, fmt.Errorf("extract MySQL primary keys: %w", err)
	}
	for pkRows.Next() {
		var schemaName, tableName, colName string
		var ordinalPos int
		if scanErr := pkRows.Scan(&schemaName, &tableName, &colName, &ordinalPos); scanErr != nil {
			_ = pkRows.Close()
			return nil, fmt.Errorf("scan MySQL primary key row: %w", scanErr)
		}
		key := tableKey{schema: schemaName, table: tableName}
		if tbl, ok := tableMap[key]; ok {
			tbl.PrimaryKeys = append(tbl.PrimaryKeys, colName)
		}
	}
	if err := pkRows.Err(); err != nil {
		_ = pkRows.Close()
		return nil, fmt.Errorf("iterate MySQL primary keys: %w", err)
	}
	_ = pkRows.Close()

	// 4. 抽取声明外键（过滤不在白名单内的跨库引用）
	fksSQL := `
SELECT
    kcu.TABLE_SCHEMA,
    kcu.TABLE_NAME,
    kcu.COLUMN_NAME,
    kcu.REFERENCED_TABLE_SCHEMA,
    kcu.REFERENCED_TABLE_NAME,
    kcu.REFERENCED_COLUMN_NAME
FROM information_schema.KEY_COLUMN_USAGE kcu
JOIN information_schema.TABLE_CONSTRAINTS tc
  ON tc.CONSTRAINT_SCHEMA = kcu.CONSTRAINT_SCHEMA
 AND tc.TABLE_SCHEMA = kcu.TABLE_SCHEMA
 AND tc.TABLE_NAME = kcu.TABLE_NAME
 AND tc.CONSTRAINT_NAME = kcu.CONSTRAINT_NAME
WHERE tc.CONSTRAINT_TYPE = 'FOREIGN KEY'
  AND kcu.REFERENCED_TABLE_NAME IS NOT NULL
  AND kcu.TABLE_SCHEMA NOT IN ('information_schema', 'mysql', 'performance_schema', 'sys')
ORDER BY kcu.TABLE_SCHEMA, kcu.TABLE_NAME, kcu.ORDINAL_POSITION, kcu.COLUMN_NAME`

	fkRows, err := tx.QueryContext(execCtx, fksSQL)
	if err != nil {
		return nil, fmt.Errorf("extract MySQL foreign keys: %w", err)
	}
	for fkRows.Next() {
		var srcSchema, srcTable, srcCol, tgtSchema, tgtTable, tgtCol string
		if scanErr := fkRows.Scan(&srcSchema, &srcTable, &srcCol, &tgtSchema, &tgtTable, &tgtCol); scanErr != nil {
			_ = fkRows.Close()
			return nil, fmt.Errorf("scan MySQL foreign key row: %w", scanErr)
		}
		srcKey := tableKey{schema: srcSchema, table: srcTable}
		tgtKey := tableKey{schema: tgtSchema, table: tgtTable}
		if _, ok := tableMap[srcKey]; !ok {
			continue
		}
		if _, ok := tableMap[tgtKey]; !ok {
			continue
		}
		snapshot.ForeignKeys = append(snapshot.ForeignKeys, ForeignKeyInfo{
			SourceSchema: srcSchema,
			SourceTable:  srcTable,
			SourceColumn: srcCol,
			TargetSchema: tgtSchema,
			TargetTable:  tgtTable,
			TargetColumn: tgtCol,
		})
	}
	if err := fkRows.Err(); err != nil {
		_ = fkRows.Close()
		return nil, fmt.Errorf("iterate MySQL foreign keys: %w", err)
	}
	_ = fkRows.Close()

	snapshot.Tables = make([]TableInfo, 0, len(tableOrder))
	for _, key := range tableOrder {
		snapshot.Tables = append(snapshot.Tables, *tableMap[key])
	}
	return snapshot, nil
}

// SampleTable 只读抽样目标表的指定列数据。
func (c *MySQLConnector) SampleTable(ctx context.Context, schema, table string, columns []string, limit int) (*QueryResult, error) {
	if limit <= 0 {
		limit = DefaultSampleLimit
	}
	colClause := "*"
	if len(columns) > 0 {
		quotedCols := make([]string, 0, len(columns))
		for _, col := range columns {
			quotedCols = append(quotedCols, quoteMySQLIdent(col))
		}
		colClause = strings.Join(quotedCols, ", ")
	}
	query := fmt.Sprintf("SELECT %s FROM %s LIMIT ?", colClause, quoteMySQLTable(schema, table))
	return c.execReadOnlyWithArgs(ctx, query, c.cfg.QueryTimeout, limit, limit)
}

// ProbeDistinctValues 探测单列非空枚举值，orderAsc=true 按升序取唯一值，否则按频次降序取高频样本。
func (c *MySQLConnector) ProbeDistinctValues(ctx context.Context, schema, table, column string, limit int, orderAsc bool) ([]any, error) {
	if limit <= 0 {
		limit = DefaultMaxRows
	}
	qTable := quoteMySQLTable(schema, table)
	qCol := quoteMySQLIdent(column)
	var query string
	if orderAsc {
		query = fmt.Sprintf(
			"SELECT DISTINCT %s AS val FROM %s WHERE %s IS NOT NULL ORDER BY %s ASC LIMIT ?",
			qCol, qTable, qCol, qCol,
		)
	} else {
		query = fmt.Sprintf(
			"SELECT %s AS val FROM %s WHERE %s IS NOT NULL GROUP BY %s ORDER BY COUNT(*) DESC, %s ASC LIMIT ?",
			qCol, qTable, qCol, qCol, qCol,
		)
	}
	res, err := c.execReadOnlyWithArgs(ctx, query, c.cfg.QueryTimeout, limit, limit)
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
func (c *MySQLConnector) CountNonNullBatch(ctx context.Context, schema, table string, columns []string) (map[string]int64, error) {
	counts := make(map[string]int64, len(columns))
	if len(columns) == 0 {
		return counts, nil
	}
	qTable := quoteMySQLTable(schema, table)
	for start := 0; start < len(columns); start += DefaultCountBatchSize {
		end := start + DefaultCountBatchSize
		if end > len(columns) {
			end = len(columns)
		}
		batch := columns[start:end]
		exprs := make([]string, 0, len(batch))
		for i, col := range batch {
			exprs = append(exprs, fmt.Sprintf("COUNT(%s) AS c_%d", quoteMySQLIdent(col), i))
		}
		query := fmt.Sprintf("SELECT %s FROM %s", strings.Join(exprs, ", "), qTable)
		res, err := c.execReadOnlyWithArgs(ctx, query, c.cfg.QueryTimeout, 1)
		if err != nil {
			return nil, fmt.Errorf("count non-null batch for %s: %w", qTable, err)
		}
		if len(res.Rows) > 0 {
			row := res.Rows[0]
			for i, col := range batch {
				counts[col] = mysqlToInt64(row[fmt.Sprintf("c_%d", i)])
			}
		}
	}
	return counts, nil
}

// VerifyJoin 验证两列间是否存在实际可连接的数据交集；若类型或排序规则不兼容自动强转 CHAR 重试。
func (c *MySQLConnector) VerifyJoin(ctx context.Context, leftSchema, leftTable, leftCol, rightSchema, rightTable, rightCol string) (bool, error) {
	qLeftTbl := quoteMySQLTable(leftSchema, leftTable)
	qRightTbl := quoteMySQLTable(rightSchema, rightTable)
	qLeftCol := quoteMySQLIdent(leftCol)
	qRightCol := quoteMySQLIdent(rightCol)

	directSQL := fmt.Sprintf(
		"SELECT 1 AS hit FROM %s AS l JOIN %s AS r ON l.%s = r.%s LIMIT 1",
		qLeftTbl, qRightTbl, qLeftCol, qRightCol,
	)
	res, err := c.execReadOnlyWithArgs(ctx, directSQL, c.cfg.QueryTimeout, 1)
	if err == nil {
		return len(res.Rows) > 0, nil
	}
	if !isMySQLTypeMismatchError(err) {
		return false, err
	}

	castSQL := fmt.Sprintf(
		"SELECT 1 AS hit FROM %s AS l JOIN %s AS r ON CAST(l.%s AS CHAR) = CAST(r.%s AS CHAR) LIMIT 1",
		qLeftTbl, qRightTbl, qLeftCol, qRightCol,
	)
	res, err = c.execReadOnlyWithArgs(ctx, castSQL, c.cfg.QueryTimeout, 1)
	if err != nil {
		return false, err
	}
	return len(res.Rows) > 0, nil
}

// ExtractQueryHistory 从当前数据库的 performance_schema.events_statements_summary_by_digest 只读抽取高频 SELECT/WITH 查询。
// 使用独立的 DefaultQueryHistoryMaxSQLChars 截断上限，避免复用 500 字符单元格截断逻辑破坏长 SQL 的 AST 解析。
func (c *MySQLConnector) ExtractQueryHistory(ctx context.Context, limit int) ([]QueryHistoryEntry, error) {
	if c == nil || c.db == nil {
		return nil, fmt.Errorf("MySQL connection is not initialized")
	}
	effLimit := normalizeQueryHistoryLimit(limit)
	timeout := c.cfg.QueryTimeout
	if timeout <= 0 {
		timeout = DefaultQueryTimeout
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	tx, err := c.db.BeginTx(execCtx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin MySQL read-only transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rawQuery := `
SELECT DIGEST_TEXT, COUNT_STAR
FROM performance_schema.events_statements_summary_by_digest
WHERE SCHEMA_NAME = DATABASE()
  AND DIGEST_TEXT IS NOT NULL
  AND DIGEST_TEXT <> ''
ORDER BY COUNT_STAR DESC
LIMIT ?`
	finalQuery := injectMySQLMaxExecutionTime(rawQuery, timeout)

	rows, err := tx.QueryContext(execCtx, finalQuery, effLimit)
	if err != nil {
		return nil, mapMySQLQueryHistoryError(err)
	}
	defer func() { _ = rows.Close() }()

	entries := make([]QueryHistoryEntry, 0)
	for rows.Next() {
		var rawSQL sql.NullString
		var countVal any
		if scanErr := rows.Scan(&rawSQL, &countVal); scanErr != nil {
			return nil, fmt.Errorf("scan MySQL query history row: %w", scanErr)
		}
		if !rawSQL.Valid {
			continue
		}
		sqlText := strings.TrimSpace(truncateRunes(rawSQL.String, DefaultQueryHistoryMaxSQLChars))
		if !isReadOnlyHistorySQL(sqlText) {
			continue
		}
		entries = append(entries, QueryHistoryEntry{
			SQL:   sqlText,
			Count: clampHistoryCount(mysqlToInt64(countVal)),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, mapMySQLQueryHistoryError(err)
	}
	return entries, nil
}

func mapMySQLQueryHistoryError(err error) error {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		switch mysqlErr.Number {
		case 1142, 1044:
			return fmt.Errorf("insufficient privilege to read performance_schema.events_statements_summary_by_digest: grant SELECT privilege (or use upload mode): %w", err)
		case 1146:
			return fmt.Errorf("performance_schema.events_statements_summary_by_digest is not available on the target MySQL database (enable performance_schema or use upload mode): %w", err)
		}
	}
	return fmt.Errorf("extract MySQL query history: %w", err)
}

func isMySQLTypeMismatchError(err error) bool {
	var mysqlErr *mysql.MySQLError
	if !errors.As(err, &mysqlErr) {
		return false
	}
	switch mysqlErr.Number {
	case 1267, // ER_CANT_AGGREGATE_2COLLATIONS
		1270, // ER_CANT_AGGREGATE_3COLLATIONS
		1271, // ER_CANT_AGGREGATE_NCOLLATIONS
		1292, // ER_TRUNCATED_WRONG_VALUE
		1366, // ER_TRUNCATED_WRONG_VALUE_FOR_FIELD
		1525: // ER_WRONG_VALUE
		return true
	default:
		return false
	}
}

// ExecuteReadOnly 在只读事务与超时限制下执行单条 SQL，并强制限制返回行数与列名去重。
func (c *MySQLConnector) ExecuteReadOnly(ctx context.Context, query string, timeout time.Duration, maxRows int) (*QueryResult, error) {
	return c.execReadOnlyWithArgs(ctx, query, timeout, maxRows)
}

func (c *MySQLConnector) execReadOnlyWithArgs(ctx context.Context, query string, timeout time.Duration, maxRows int, args ...any) (*QueryResult, error) {
	if c.db == nil {
		return nil, fmt.Errorf("MySQL connection is not initialized")
	}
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

	tx, err := c.db.BeginTx(execCtx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin MySQL read-only transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	finalQuery := injectMySQLMaxExecutionTime(query, timeout)
	rows, err := tx.QueryContext(execCtx, finalQuery, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	rawCols, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("read MySQL result columns: %w", err)
	}
	columns := DeduplicateColumnNames(rawCols)

	resultRows := make([]map[string]any, 0)
	truncated := false
	vals := make([]any, len(columns))
	ptrs := make([]any, len(columns))
	for i := range vals {
		ptrs[i] = &vals[i]
	}

	for rows.Next() {
		if len(resultRows) >= maxRows {
			truncated = true
			break
		}
		if scanErr := rows.Scan(ptrs...); scanErr != nil {
			return nil, fmt.Errorf("scan MySQL row: %w", scanErr)
		}
		rowMap := make(map[string]any, len(columns))
		for i, colName := range columns {
			rowMap[colName] = NormalizeCellValue(vals[i], DefaultMaxCellChars)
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

func mysqlNullablePtr(raw string) *bool {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "YES":
		b := true
		return &b
	case "NO":
		b := false
		return &b
	default:
		return nil
	}
}

func mysqlToInt64(v any) int64 {
	if v == nil {
		return 0
	}
	switch n := v.(type) {
	case int64:
		return n
	case int32:
		return int64(n)
	case int:
		return int64(n)
	case uint64:
		return int64(n)
	case uint32:
		return int64(n)
	case float64:
		return int64(n)
	case float32:
		return int64(n)
	case []byte:
		parsed, err := strconv.ParseInt(strings.TrimSpace(string(n)), 10, 64)
		if err == nil {
			return parsed
		}
		return 0
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		if err == nil {
			return parsed
		}
		return 0
	default:
		return 0
	}
}

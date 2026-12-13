package connector

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

// 连接与只读查询默认上限常量
const (
	DefaultMaxRows        = 100
	DefaultMaxCellChars   = 500
	DefaultQueryTimeout   = 30 * time.Second
	DefaultConnectTimeout = 10 * time.Second
	DefaultCountBatchSize = 500
	DefaultSampleLimit    = 1000

	TableTypeBaseTable        = "BASE TABLE"
	TableTypeView             = "VIEW"
	TableTypeMaterializedView = "MATERIALIZED VIEW"
)

// ConnectionConfig 描述连接外部业务数据库所需的解密后参数。
// 该结构仅在后端内存或加密信封内使用，严禁直接作为公开 API 响应返回。
type ConnectionConfig struct {
	Host           string            `json:"host"`
	Port           int               `json:"port"`
	Database       string            `json:"database"`
	Username       string            `json:"username"`
	Password       string            `json:"password,omitempty"`
	SSLMode        string            `json:"ssl_mode,omitempty"`
	Options        map[string]string `json:"options,omitempty"`
	ConnectTimeout time.Duration     `json:"connect_timeout,omitempty"`
	QueryTimeout   time.Duration     `json:"query_timeout,omitempty"`
}

func (c ConnectionConfig) redactedPassword() string {
	if c.Password != "" {
		return "[REDACTED]"
	}
	return ""
}

// String 实现 fmt.Stringer，确保任意日志或格式化打印均不会泄漏明文密码。
func (c ConnectionConfig) String() string {
	return fmt.Sprintf(
		"ConnectionConfig{Host:%q Port:%d Database:%q Username:%q Password:%q SSLMode:%q}",
		c.Host,
		c.Port,
		c.Database,
		c.Username,
		c.redactedPassword(),
		c.SSLMode,
	)
}

// GoString 实现 fmt.GoStringer，避免 %#v 打印出明文密码。
func (c ConnectionConfig) GoString() string {
	return fmt.Sprintf(
		"connector.ConnectionConfig{Host:%q, Port:%d, Database:%q, Username:%q, Password:%q, SSLMode:%q}",
		c.Host,
		c.Port,
		c.Database,
		c.Username,
		c.redactedPassword(),
		c.SSLMode,
	)
}

// Validate 校验并补全默认连接参数（例如默认端口与超时）。
func (c *ConnectionConfig) Validate(dialect string) error {
	if c == nil {
		return fmt.Errorf("connection config is required")
	}
	d := strings.ToLower(strings.TrimSpace(dialect))
	if !types.IsValidOntologyDialect(d) {
		return fmt.Errorf("unsupported database dialect: %q", dialect)
	}
	c.Host = strings.TrimSpace(c.Host)
	c.Database = strings.TrimSpace(c.Database)
	c.Username = strings.TrimSpace(c.Username)
	c.SSLMode = strings.TrimSpace(c.SSLMode)

	if c.Host == "" {
		return fmt.Errorf("database host is required")
	}
	if c.Port == 0 {
		switch d {
		case types.OntologyDialectPostgres:
			c.Port = 5432
		case types.OntologyDialectMySQL:
			c.Port = 3306
		}
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("invalid database port %d: must be between 1 and 65535", c.Port)
	}
	if c.Database == "" {
		return fmt.Errorf("database name is required")
	}
	if c.Username == "" {
		return fmt.Errorf("database username is required")
	}
	if c.ConnectTimeout <= 0 {
		c.ConnectTimeout = DefaultConnectTimeout
	}
	if c.QueryTimeout <= 0 {
		c.QueryTimeout = DefaultQueryTimeout
	}
	return nil
}

// SchemaInfo 表示源库中的一个 Schema 摘要。
type SchemaInfo struct {
	Name string `json:"name"`
}

// TableInfo 表示源库中的物理表或视图元数据。
type TableInfo struct {
	Schema      string       `json:"schema"`
	Name        string       `json:"name"`
	TableType   string       `json:"table_type"`
	PrimaryKeys []string     `json:"primary_keys,omitempty"`
	RowCountEst int64        `json:"row_count_est"`
	Columns     []ColumnInfo `json:"columns,omitempty"`
}

// ColumnInfo 表示物理表中的一个字段元数据。
type ColumnInfo struct {
	Schema          string `json:"schema"`
	Table           string `json:"table"`
	Name            string `json:"name"`
	DataType        string `json:"data_type"`
	IsNullable      *bool  `json:"is_nullable,omitempty"`
	OrdinalPosition int    `json:"ordinal_position"`
}

// ForeignKeyInfo 表示源库声明的外键关系。
type ForeignKeyInfo struct {
	SourceSchema string `json:"source_schema"`
	SourceTable  string `json:"source_table"`
	SourceColumn string `json:"source_column"`
	TargetSchema string `json:"target_schema"`
	TargetTable  string `json:"target_table"`
	TargetColumn string `json:"target_column"`
}

// CatalogSnapshot 表示一次元数据抽取得到的完整目录快照。
type CatalogSnapshot struct {
	Schemas     []SchemaInfo     `json:"schemas"`
	Tables      []TableInfo      `json:"tables"`
	ForeignKeys []ForeignKeyInfo `json:"foreign_keys"`
}

// QueryResult 表示一次只读 SQL 执行结果。
type QueryResult struct {
	Columns   []string         `json:"columns"`
	Rows      []map[string]any `json:"rows"`
	RowCount  int              `json:"row_count"`
	Truncated bool             `json:"truncated"`
}

// Connector 定义外部关系型数据库统一只读连接与画像接口。
type Connector interface {
	Dialect() string
	Close() error
	Ping(ctx context.Context) error
	ListSchemas(ctx context.Context) ([]string, error)
	ExtractCatalog(ctx context.Context, schemaWhitelist []string) (*CatalogSnapshot, error)
	SampleTable(ctx context.Context, schema, table string, columns []string, limit int) (*QueryResult, error)
	ProbeDistinctValues(ctx context.Context, schema, table, column string, limit int, orderAsc bool) ([]any, error)
	CountNonNullBatch(ctx context.Context, schema, table string, columns []string) (map[string]int64, error)
	VerifyJoin(ctx context.Context, leftSchema, leftTable, leftCol, rightSchema, rightTable, rightCol string) (bool, error)
	ExecuteReadOnly(ctx context.Context, query string, timeout time.Duration, maxRows int) (*QueryResult, error)
}

// DeduplicateColumnNames 对空列名与重复列名进行去重，防止结果集 JSON Map 键冲突覆盖。
func DeduplicateColumnNames(raw []string) []string {
	if len(raw) == 0 {
		return []string{}
	}
	used := make(map[string]struct{}, len(raw))
	out := make([]string, len(raw))
	for i, name := range raw {
		base := strings.TrimSpace(name)
		if base == "" {
			base = fmt.Sprintf("column_%d", i+1)
		}
		candidate := base
		if _, exists := used[candidate]; exists {
			suffix := 1
			for {
				tryName := fmt.Sprintf("%s_%d", base, suffix)
				if _, taken := used[tryName]; !taken {
					candidate = tryName
					break
				}
				suffix++
			}
		}
		used[candidate] = struct{}{}
		out[i] = candidate
	}
	return out
}

// NormalizeCellValue 规整单个单元格值，并对超长字符串按 rune 截断保护内存与上下文预算。
func NormalizeCellValue(val any, maxCellChars int) any {
	if val == nil {
		return nil
	}
	if maxCellChars <= 0 {
		maxCellChars = DefaultMaxCellChars
	}
	switch v := val.(type) {
	case []byte:
		return truncateRunes(string(v), maxCellChars)
	case string:
		return truncateRunes(v, maxCellChars)
	case time.Time:
		return v.UTC().Format(time.RFC3339)
	default:
		return v
	}
}

func truncateRunes(s string, maxChars int) string {
	if maxChars <= 0 || utf8.RuneCountInString(s) <= maxChars {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxChars]) + "..."
}

// NormalizeSchemaWhitelist 将用户配置的 Schema 白名单规整为小写查找集合。
func NormalizeSchemaWhitelist(schemas []string) map[string]struct{} {
	if len(schemas) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(schemas))
	for _, s := range schemas {
		trimmed := strings.ToLower(strings.TrimSpace(s))
		if trimmed != "" {
			out[trimmed] = struct{}{}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

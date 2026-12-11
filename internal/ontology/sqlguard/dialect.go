package sqlguard

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/Tencent/WeKnora/internal/types"
)

// Dialect 表示 SQL 护栏支持的数据库方言。
type Dialect string

const (
	DialectPostgres Dialect = types.OntologyDialectPostgres
	DialectMySQL    Dialect = types.OntologyDialectMySQL
)

var (
	// ErrUnsupportedDialect 表示传入了不受支持的 SQL 方言。
	ErrUnsupportedDialect = errors.New("unsupported sql dialect")
	// ErrEmptySQL 表示传入的 SQL 文本为空。
	ErrEmptySQL = errors.New("sql is empty")
	// ErrParserUnavailable 表示当前构建环境下对应解析器不可用（例如无 CGO 时的 pg_query）。
	ErrParserUnavailable = errors.New("sql parser unavailable")
)

// Parser 定义方言无关的 SQL AST 解析接口，将底层解析器实现与上层护栏解耦。
type Parser interface {
	Dialect() Dialect
	Parse(sql string) (*ParsedQuery, error)
}

// NewParser 根据方言构造对应的 AST 解析器实例。
func NewParser(d Dialect) (Parser, error) {
	normalized, err := NormalizeDialect(string(d))
	if err != nil {
		return nil, err
	}
	switch normalized {
	case DialectPostgres:
		return NewPostgresParser(), nil
	case DialectMySQL:
		return NewMySQLParser(), nil
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedDialect, d)
	}
}

// Parse 使用指定方言的解析器解析 SQL 并产出统一 Query IR。
func Parse(d Dialect, sql string) (*ParsedQuery, error) {
	p, err := NewParser(d)
	if err != nil {
		return nil, err
	}
	return p.Parse(sql)
}

// NormalizeDialect 将原始方言字符串规范化为标准 Dialect 枚举。
func NormalizeDialect(raw string) (Dialect, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "postgres", "postgresql", "pg":
		return DialectPostgres, nil
	case "mysql", "mariadb":
		return DialectMySQL, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrUnsupportedDialect, raw)
	}
}

// IsSupportedDialect 返回方言是否受当前 sqlguard 支持。
func IsSupportedDialect(d Dialect) bool {
	return d == DialectPostgres || d == DialectMySQL
}

// QuoteIdentifier 按目标方言对单个标识符进行安全转义包裹。
func QuoteIdentifier(d Dialect, ident string) string {
	switch d {
	case DialectMySQL:
		return "`" + strings.ReplaceAll(ident, "`", "``") + "`"
	default:
		return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
	}
}

// QuoteQualifiedTable 按目标方言对可选 Schema 与表名进行安全转义拼接。
func QuoteQualifiedTable(d Dialect, schema, table string) string {
	quotedTable := QuoteIdentifier(d, table)
	trimmedSchema := strings.TrimSpace(schema)
	if trimmedSchema == "" {
		return quotedTable
	}
	return QuoteIdentifier(d, trimmedSchema) + "." + quotedTable
}

// QuoteStringLiteral 返回单引号包裹并转义内部单引号的 SQL 字符串字面量。
func QuoteStringLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// NormalizeSQL 去除首尾空白与末尾多余分号，并将引号外的连续空白折叠为单个空格，
// 同时完整保留单引号、双引号和反引号字面量/标识符内部内容，用于护栏一次一SQL去重。
func NormalizeSQL(sql string) string {
	trimmed := strings.TrimSpace(sql)
	for {
		next := strings.TrimRightFunc(trimmed, func(r rune) bool {
			return r == ';' || unicode.IsSpace(r)
		})
		if next == trimmed {
			break
		}
		trimmed = next
	}
	if trimmed == "" {
		return ""
	}

	var b strings.Builder
	b.Grow(len(trimmed))

	var quoteChar rune
	escaped := false
	pendingSpace := false

	runes := []rune(trimmed)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if quoteChar != 0 {
			b.WriteRune(r)
			if escaped {
				escaped = false
				continue
			}
			if r == '\\' && (quoteChar == '\'' || quoteChar == '"') {
				escaped = true
				continue
			}
			if r == quoteChar {
				// 处理 SQL 标准双写引号转义（'' / "" / ``）
				if i+1 < len(runes) && runes[i+1] == quoteChar {
					b.WriteRune(runes[i+1])
					i++
					continue
				}
				quoteChar = 0
			}
			continue
		}

		if unicode.IsSpace(r) {
			if b.Len() > 0 {
				pendingSpace = true
			}
			continue
		}

		if pendingSpace {
			b.WriteByte(' ')
			pendingSpace = false
		}

		if r == '\'' || r == '"' || r == '`' {
			quoteChar = r
		}
		b.WriteRune(r)
	}

	return strings.TrimSpace(b.String())
}

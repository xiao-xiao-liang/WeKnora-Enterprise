package connector

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// NewConnector 根据数据库方言与解密后的连接配置创建对应的只读连接器实例。
func NewConnector(ctx context.Context, dialect string, cfg ConnectionConfig) (Connector, error) {
	normalizedDialect := strings.ToLower(strings.TrimSpace(dialect))
	if err := cfg.Validate(normalizedDialect); err != nil {
		return nil, err
	}

	switch normalizedDialect {
	case types.OntologyDialectPostgres:
		return NewPostgresConnector(ctx, cfg)
	case types.OntologyDialectMySQL:
		return NewMySQLConnector(ctx, cfg)
	default:
		return nil, fmt.Errorf("unsupported database dialect: %q", dialect)
	}
}

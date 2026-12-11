//go:build !cgo

package sqlguard

import (
	"fmt"

	pg_query "github.com/pganalyze/pg_query_go/v6"
)

func parsePGSQL(_ string) (*pg_query.ParseResult, error) {
	return nil, fmt.Errorf("%w: pg_query SQL parser requires cgo", ErrParserUnavailable)
}

func deparsePGNode(_ *pg_query.Node) string {
	return ""
}

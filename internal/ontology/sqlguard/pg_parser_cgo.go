//go:build cgo

package sqlguard

import (
	"strings"

	pg_query "github.com/pganalyze/pg_query_go/v6"
)

func parsePGSQL(sql string) (*pg_query.ParseResult, error) {
	return pg_query.Parse(sql)
}

func deparsePGNode(node *pg_query.Node) string {
	if node == nil {
		return ""
	}
	if rv := node.GetRangeVar(); rv != nil {
		var parts []string
		if rv.Catalogname != "" {
			parts = append(parts, QuoteIdentifier(DialectPostgres, rv.Catalogname))
		}
		if rv.Schemaname != "" {
			parts = append(parts, QuoteIdentifier(DialectPostgres, rv.Schemaname))
		}
		if rv.Relname != "" {
			parts = append(parts, QuoteIdentifier(DialectPostgres, rv.Relname))
		}
		return strings.Join(parts, ".")
	}
	if node.GetSelectStmt() != nil {
		out, err := pg_query.Deparse(&pg_query.ParseResult{
			Stmts: []*pg_query.RawStmt{{Stmt: node}},
		})
		if err != nil {
			return ""
		}
		return strings.TrimSpace(out)
	}

	target := node
	if node.GetResTarget() == nil {
		target = &pg_query.Node{
			Node: &pg_query.Node_ResTarget{
				ResTarget: &pg_query.ResTarget{Val: node},
			},
		}
	}
	out, err := pg_query.Deparse(&pg_query.ParseResult{
		Stmts: []*pg_query.RawStmt{
			{
				Stmt: &pg_query.Node{
					Node: &pg_query.Node_SelectStmt{
						SelectStmt: &pg_query.SelectStmt{
							TargetList: []*pg_query.Node{target},
						},
					},
				},
			},
		},
	})
	if err != nil {
		return ""
	}
	trimmed := strings.TrimSpace(out)
	if len(trimmed) >= 7 && strings.EqualFold(trimmed[:7], "SELECT ") {
		return strings.TrimSpace(trimmed[7:])
	}
	return trimmed
}

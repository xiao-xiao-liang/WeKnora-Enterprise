package sqlguard

import (
	"fmt"
	"strings"
)

const maxGuardProblems = 10

var (
	pgAllowedFunctions = map[string]struct{}{
		"pg_typeof":      {},
		"pg_column_size": {},
		"pg_size_pretty": {},
	}
	pgForbiddenFunctions = map[string]struct{}{
		"currval":    {},
		"lastval":    {},
		"nextval":    {},
		"setval":     {},
		"set_config": {},
	}
	pgForbiddenPrefixes = []string{
		"query_to_xml",
		"cursor_to_xml",
		"dblink",
		"lo_",
		"pg_",
	}
	mysqlForbiddenFunctions = map[string]struct{}{
		"load_file":         {},
		"sleep":             {},
		"benchmark":         {},
		"get_lock":          {},
		"release_lock":      {},
		"is_free_lock":      {},
		"release_all_locks": {},
		"is_used_lock":      {},
	}
)

// CheckResult 表示一次 SQL 护栏检查的结果，包含统一 IR 与问题列表。
type CheckResult struct {
	Query    *ParsedQuery
	Problems []string
}

// Valid 判断检查结果是否通过（存在有效 IR 且没有任何拦截问题）。
func (r *CheckResult) Valid() bool {
	return r != nil && len(r.Problems) == 0 && r.Query != nil
}

// CheckReadOnly 解析指定方言的 SQL 并执行只读安全校验，拒绝写操作、多语句、行锁及危险函数。
func CheckReadOnly(dialect Dialect, sql string) *CheckResult {
	if strings.TrimSpace(sql) == "" {
		return &CheckResult{Problems: []string{"SQL is empty."}}
	}

	query, err := Parse(dialect, sql)
	if err != nil {
		return &CheckResult{
			Problems: []string{fmt.Sprintf("SQL does not parse: %s", firstErrorLine(err.Error()))},
		}
	}

	return &CheckResult{
		Query:    query,
		Problems: CheckReadOnlyQuery(query),
	}
}

// CheckReadOnlyQuery 基于统一 Query IR 执行纯方言无关的只读安全检查。
func CheckReadOnlyQuery(query *ParsedQuery) []string {
	if query == nil {
		return []string{"SQL is empty."}
	}
	if query.StatementCount != 1 {
		return []string{"Send exactly one SQL statement."}
	}
	if !query.RootKind.IsReadRoot() {
		return []string{"Only read queries (SELECT or WITH ... SELECT) can run."}
	}

	var problems []string
	for _, node := range query.WriteOrLockNodes {
		label := strings.TrimSpace(node.Detail)
		if label == "" {
			label = strings.ToUpper(string(node.Kind))
		}
		problems = append(problems, fmt.Sprintf("Not allowed in a read query: %s", label))
	}

	for _, fc := range query.FuncCalls {
		name := strings.ToLower(strings.TrimSpace(fc.Name))
		if isForbiddenFunction(query.Dialect, name) {
			problems = append(problems, fmt.Sprintf("Not allowed in a read query: function %s()", name))
		}
	}

	return dedupAndCapProblems(problems, maxGuardProblems)
}

func isForbiddenFunction(dialect Dialect, lowerName string) bool {
	if lowerName == "" {
		return false
	}
	switch dialect {
	case DialectPostgres:
		if _, allowed := pgAllowedFunctions[lowerName]; allowed {
			return false
		}
		if _, blocked := pgForbiddenFunctions[lowerName]; blocked {
			return true
		}
		for _, prefix := range pgForbiddenPrefixes {
			if strings.HasPrefix(lowerName, prefix) {
				return true
			}
		}
		return false
	case DialectMySQL:
		_, blocked := mysqlForbiddenFunctions[lowerName]
		return blocked
	default:
		return false
	}
}

func firstErrorLine(msg string) string {
	trimmed := strings.TrimSpace(msg)
	if trimmed == "" {
		return "unknown parse error"
	}
	if idx := strings.IndexAny(trimmed, "\r\n"); idx >= 0 {
		return strings.TrimSpace(trimmed[:idx])
	}
	return trimmed
}

func dedupAndCapProblems(problems []string, limit int) []string {
	if len(problems) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(problems))
	out := make([]string, 0, len(problems))
	for _, p := range problems {
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

package sqlguard

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/connector"
)

const (
	maxEmptyResultFilters          = 4
	maxEmptyResultProbes           = 3 * maxEmptyResultFilters
	emptyResultSampleLimit         = 10
	emptyResultMaxValueChars       = 60
	defaultEmptyResultProbeTimeout = 5 * time.Second
)

// ReadOnlyExecutor 定义空结果自动滤值探针所需的只读查询执行能力。
// connector.Connector 天然满足该接口。
type ReadOnlyExecutor interface {
	Dialect() string
	ExecuteReadOnly(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error)
}

var _ ReadOnlyExecutor = (connector.Connector)(nil)

// LiteralFilter 表示一个可分析的单表字段与字面量比较谓词。
type LiteralFilter struct {
	Predicate Predicate
	Table     *TableRef
}

// EmptyResultTracker 维护单次请求内空结果探针的去重状态（同 SQL 最多探针 1 次）与暂存结果。
type EmptyResultTracker struct {
	probed map[string]struct{}
	held   map[string]*connector.QueryResult
}

// NewEmptyResultTracker 创建请求级空结果探针状态追踪器。
func NewEmptyResultTracker() *EmptyResultTracker {
	return &EmptyResultTracker{
		probed: make(map[string]struct{}),
		held:   make(map[string]*connector.QueryResult),
	}
}

// WasProbed 返回规范化 SQL 是否已经执行过一次空结果探针。
func (t *EmptyResultTracker) WasProbed(query *ParsedQuery) bool {
	if t == nil || query == nil {
		return false
	}
	canonical := query.CanonicalSQL()
	if canonical == "" {
		return false
	}
	_, ok := t.probed[canonical]
	return ok
}

// HeldResult 返回同一数据库与规范化 SQL 在上一次被探针拦截时暂存的原查询结果，供二次提交复用。
func (t *EmptyResultTracker) HeldResult(databaseKey string, query *ParsedQuery) *connector.QueryResult {
	if t == nil || query == nil {
		return nil
	}
	canonical := query.CanonicalSQL()
	if canonical == "" {
		return nil
	}
	return t.held[heldResultKey(databaseKey, canonical)]
}

func heldResultKey(databaseKey, canonicalSQL string) string {
	return databaseKey + "\x00" + canonicalSQL
}

// IsEmptyResult 判断一次查询执行结果是否为空（0 行）。
func IsEmptyResult(result *connector.QueryResult) bool {
	return result != nil && (result.RowCount == 0 || len(result.Rows) == 0)
}

// IsAggregateOverNothing 判断无 GROUP BY 的全聚合查询是否仅返回 1 行且全部为 NULL 或 bare COUNT 为 0。
func IsAggregateOverNothing(query *ParsedQuery, result *connector.QueryResult) bool {
	if query == nil || query.RootScope == nil || query.RootScope.IsSetOp {
		return false
	}
	scope := query.RootScope
	if len(scope.GroupBy) > 0 || len(scope.SelectItems) == 0 {
		return false
	}
	for _, item := range scope.SelectItems {
		if !item.IsAggregateOnly {
			return false
		}
	}
	if result == nil || len(result.Rows) != 1 || len(result.Columns) != len(scope.SelectItems) {
		return false
	}
	row := result.Rows[0]
	for i, item := range scope.SelectItems {
		val := row[result.Columns[i]]
		if val == nil {
			continue
		}
		if item.IsBareCount && isNumericZero(val) {
			continue
		}
		return false
	}
	return true
}

// EmptyResultOptions 配置空结果探针的可选安全选项。
type EmptyResultOptions struct {
	PIIPolicies PIIPolicyLookup
}

// ProbeAndCheck 在满足空结果或空聚合触发条件时，自动对 WHERE/HAVING 单表字面量谓词进行只读探针并返回纠偏证据；
// 若通过或不应拦截（例如全部单条件均有行、已探针过、无过滤子句或最后一次尝试），返回空字符串。
func (t *EmptyResultTracker) ProbeAndCheck(
	ctx context.Context,
	databaseKey string,
	query *ParsedQuery,
	result *connector.QueryResult,
	catalog Catalog,
	exec ReadOnlyExecutor,
	lastAttempt bool,
) string {
	return t.ProbeAndCheckWithOptions(ctx, databaseKey, query, result, catalog, exec, lastAttempt, EmptyResultOptions{})
}

// ProbeAndCheckWithOptions 在 ProbeAndCheck 基础上支持注入 PIIPolicies：
// 对涉及 mask 或 block 策略的过滤列直接跳过探针，杜绝探针反向泄露 PII 明文。
func (t *EmptyResultTracker) ProbeAndCheckWithOptions(
	ctx context.Context,
	databaseKey string,
	query *ParsedQuery,
	result *connector.QueryResult,
	catalog Catalog,
	exec ReadOnlyExecutor,
	lastAttempt bool,
	opts EmptyResultOptions,
) string {
	if t == nil || query == nil || result == nil || lastAttempt {
		return ""
	}

	var isAggregate bool
	switch {
	case IsEmptyResult(result) && query.HasAnyWhereOrHaving():
		isAggregate = false
	case query.HasAnyWhere() && IsAggregateOverNothing(query, result):
		isAggregate = true
	default:
		return ""
	}

	canonical := query.CanonicalSQL()
	if canonical == "" {
		return ""
	}
	if _, seen := t.probed[canonical]; seen {
		return ""
	}

	rejection := t.evaluateProbes(ctx, query, isAggregate, catalog, exec, opts)
	t.probed[canonical] = struct{}{}
	if rejection == "" {
		return ""
	}
	t.held[heldResultKey(databaseKey, canonical)] = result
	return rejection
}

func (t *EmptyResultTracker) evaluateProbes(
	ctx context.Context,
	query *ParsedQuery,
	isAggregate bool,
	catalog Catalog,
	exec ReadOnlyExecutor,
	opts EmptyResultOptions,
) string {
	var outcome, again string
	if isAggregate {
		outcome = "The query's aggregates returned only NULL or a zero count, as they do over 0 rows"
		again = "If that is the right answer, submit this version again."
	} else {
		outcome = "The query returned 0 rows"
		again = "If 0 rows is the right answer, submit this version again."
	}
	again = groupedScalarNote(query) + again

	filters := ExtractLiteralFilters(query, catalog)
	var probed []LiteralFilter
	var notChecked []string
	skippedPII := 0
	for _, f := range filters {
		if f.Table != nil && filterTouchesProtectedPII(f, opts.PIIPolicies) {
			skippedPII++
			continue
		}
		if f.Table != nil && len(probed) < maxEmptyResultFilters {
			probed = append(probed, f)
		} else if raw := strings.TrimSpace(f.Predicate.RawSQL); raw != "" {
			notChecked = append(notChecked, raw)
		}
	}

	if len(probed) == 0 {
		if isAggregate || (skippedPII > 0 && len(notChecked) == 0) {
			return ""
		}
		reason := "no filter compares a column with a value"
		if len(notChecked) > 0 {
			reason = "each filter reads a CTE, a subquery, an aggregate or more than one table: " + strings.Join(notChecked, "; ")
		}
		return formatUncheckedEmptyResult(outcome, reason, again)
	}

	if exec == nil {
		if isAggregate {
			return ""
		}
		return formatUncheckedEmptyResult(outcome, "no read-only probe executor is available", again)
	}

	dialect := query.Dialect
	if d, err := NormalizeDialect(exec.Dialect()); err == nil {
		dialect = d
	}

	budget := &probeBudget{
		exec:      exec,
		remaining: maxEmptyResultProbes,
		timeout:   defaultEmptyResultProbeTimeout,
	}

	lines := make([]string, 0, len(probed)+1)
	anyOK := false
	zeroMatchCount := 0
	var firstErr string

	for _, f := range probed {
		res := runFilterProbe(ctx, budget, dialect, f)
		lines = append(lines, res.line)
		if res.ok {
			anyOK = true
			if !res.matchedAlone {
				zeroMatchCount++
			}
		} else if firstErr == "" && res.errMsg != "" {
			firstErr = res.errMsg
		}
	}

	if !anyOK {
		if isAggregate {
			return ""
		}
		if firstErr == "" {
			firstErr = "no probe ran"
		}
		return formatUncheckedEmptyResult(outcome, "the probes failed: "+firstErr, again)
	}

	// 若所有可探针的单条件各自都命中过行，说明是组合条件或 Join 交集为空而非单条件字面量错误，直接放行。
	if zeroMatchCount == 0 {
		return ""
	}

	if len(notChecked) > 0 {
		lines = append(lines, "- Not checked: "+strings.Join(notChecked, "; "))
	}

	return fmt.Sprintf(
		"Not accepted yet. %s. A filter value that does not match how the data stores it also matches 0 rows, "+
			"so each filter was run alone against its table:\n%s\nFix the query if a filter is wrong. %s",
		outcome,
		strings.Join(lines, "\n"),
		again,
	)
}

func filterTouchesProtectedPII(f LiteralFilter, policies PIIPolicyLookup) bool {
	if policies == nil || f.Table == nil {
		return false
	}
	checkCol := func(col *ColumnRef) bool {
		if col == nil || strings.TrimSpace(col.Name) == "" {
			return false
		}
		info, ok := policies.Lookup(f.Table.Schema, f.Table.Name, col.Name)
		return ok && isProtectedPIIPolicy(info.Policy)
	}
	if checkCol(f.Predicate.LeftColumn) {
		return true
	}
	for i := range f.Predicate.SubjectColumns {
		if checkCol(&f.Predicate.SubjectColumns[i]) {
			return true
		}
	}
	return false
}

func formatUncheckedEmptyResult(outcome, reason, again string) string {
	return fmt.Sprintf(
		"Not accepted yet. %s, and its filter values could not be checked against the stored values (%s). "+
			"Check them with ontology_run_sql (SELECT DISTINCT <column> ...). %s",
		outcome, reason, again,
	)
}

func groupedScalarNote(query *ParsedQuery) string {
	if query == nil || query.RootScope == nil || query.RootScope.IsSetOp {
		return ""
	}
	scope := query.RootScope
	if len(scope.GroupBy) == 0 || len(scope.SelectItems) == 0 {
		return ""
	}
	for _, item := range scope.SelectItems {
		if !item.IsAggregateOnly {
			return ""
		}
	}
	keys := make([]string, 0, len(scope.GroupBy))
	for _, gb := range scope.GroupBy {
		if s := strings.TrimSpace(gb.ExprSQL); s != "" {
			keys = append(keys, s)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	return fmt.Sprintf(
		"It groups by %s but returns only aggregates, so it returns one row per group that qualifies, and none when no group does. "+
			"If the question asks for one number, compute it over the groups instead, for example SELECT COUNT(*) FROM (<this query>) AS g, which returns 0 here. ",
		strings.Join(keys, ", "),
	)
}

// ExtractLiteralFilters 从查询所有非集合运算作用域的 WHERE/HAVING 中提取与字面量比较的过滤条件。
func ExtractLiteralFilters(query *ParsedQuery, catalog Catalog) []LiteralFilter {
	if query == nil {
		return nil
	}
	globalDerived := query.AllDerivedNames()
	var filters []LiteralFilter
	seen := make(map[string]struct{})

	for scopeIdx, scope := range query.AllScopes() {
		if scope == nil || scope.IsSetOp {
			continue
		}
		collect := func(preds []Predicate) {
			for _, pred := range preds {
				if pred.Negated || !pred.Op.IsProbeable() || pred.RightHasSubquery || pred.RightColumn != nil {
					continue
				}
				if len(pred.Literals) == 0 || len(pred.SubjectColumns) == 0 {
					continue
				}
				sig := fmt.Sprintf("%d|%s|%s", scopeIdx, pred.Clause, pred.RawSQL)
				if _, dup := seen[sig]; dup {
					continue
				}
				seen[sig] = struct{}{}

				var table *TableRef
				if !pred.SubjectHasAggregate &&
					!pred.SubjectHasWindow &&
					!pred.SubjectHasSubquery &&
					!readsOutputAlias(scope, pred) {
					table = resolveSinglePhysicalTable(scope, pred, globalDerived, catalog)
				}
				filters = append(filters, LiteralFilter{
					Predicate: pred,
					Table:     table,
				})
			}
		}
		collect(scope.WherePredicates)
		collect(scope.HavingPredicates)
	}
	return filters
}

func readsOutputAlias(scope *SelectScope, pred Predicate) bool {
	if scope == nil {
		return false
	}
	outputs := make(map[string]struct{})
	for _, item := range scope.SelectItems {
		alias := strings.ToLower(strings.TrimSpace(item.Alias))
		if alias == "" {
			continue
		}
		if item.DirectColumn != nil && strings.EqualFold(item.DirectColumn.Name, item.Alias) {
			continue
		}
		outputs[alias] = struct{}{}
	}
	if len(outputs) == 0 {
		return false
	}
	for _, col := range pred.SubjectColumns {
		if strings.TrimSpace(col.Table) == "" {
			if _, ok := outputs[strings.ToLower(strings.TrimSpace(col.Name))]; ok {
				return true
			}
		}
	}
	return false
}

func resolveSinglePhysicalTable(
	scope *SelectScope,
	pred Predicate,
	globalDerived map[string]struct{},
	catalog Catalog,
) *TableRef {
	if scope == nil {
		return nil
	}
	sources := scope.AllSources()
	var physical []TableRef
	byName := make(map[string]TableRef)

	for _, src := range sources {
		if src.IsDerived || src.IsCTE {
			continue
		}
		lowerName := strings.ToLower(strings.TrimSpace(src.Name))
		if _, isDerived := globalDerived[lowerName]; isDerived && src.Schema == "" && src.Catalog == "" {
			continue
		}
		if !src.IsPhysical() {
			continue
		}
		physical = append(physical, src)
		byName[strings.ToLower(strings.TrimSpace(src.EffectiveName()))] = src
	}

	if len(physical) == 0 {
		return nil
	}

	var chosen *TableRef
	for _, col := range pred.SubjectColumns {
		var owner TableRef
		var ok bool
		if qual := strings.ToLower(strings.TrimSpace(col.Table)); qual != "" {
			owner, ok = byName[qual]
		} else if len(sources) == 1 && len(physical) == 1 {
			owner = physical[0]
			ok = true
		} else if catalog != nil {
			var matches []TableRef
			lowerCol := strings.ToLower(strings.TrimSpace(col.Name))
			for _, candidate := range physical {
				if cols, exists := catalog.TableColumns(candidate.Schema, candidate.Name); exists && containsFold(cols, lowerCol) {
					matches = append(matches, candidate)
				}
			}
			if len(matches) == 1 {
				owner = matches[0]
				ok = true
			}
		}
		if !ok {
			return nil
		}
		if chosen == nil {
			copied := owner
			chosen = &copied
		} else if !strings.EqualFold(chosen.Schema, owner.Schema) ||
			!strings.EqualFold(chosen.Name, owner.Name) ||
			!strings.EqualFold(chosen.Alias, owner.Alias) {
			return nil
		}
	}
	return chosen
}

type probeBudget struct {
	exec      ReadOnlyExecutor
	remaining int
	timeout   time.Duration
}

func (b *probeBudget) run(ctx context.Context, sql string, maxRows int) (*connector.QueryResult, error) {
	if b.remaining <= 0 {
		return nil, fmt.Errorf("probe call budget exhausted")
	}
	b.remaining--
	return b.exec.ExecuteReadOnly(ctx, sql, b.timeout, maxRows)
}

type filterProbeOutcome struct {
	ok           bool
	matchedAlone bool
	errMsg       string
	line         string
}

func runFilterProbe(ctx context.Context, budget *probeBudget, dialect Dialect, f LiteralFilter) filterProbeOutcome {
	shown := strings.TrimSpace(f.Predicate.RawSQL)
	fromExpr := probeFromClause(dialect, f.Table)

	aloneSQL := fmt.Sprintf("SELECT 1 FROM %s WHERE %s LIMIT 1", fromExpr, shown)
	aloneRes, err := budget.run(ctx, aloneSQL, 1)
	if err != nil {
		first := firstErrorLine(err.Error())
		return filterProbeOutcome{
			ok:     false,
			errMsg: first,
			line:   fmt.Sprintf("- %s: could not run it alone (%s).", shown, first),
		}
	}
	if aloneRes != nil && len(aloneRes.Rows) > 0 {
		return filterProbeOutcome{
			ok:           true,
			matchedAlone: true,
			line: fmt.Sprintf(
				"- %s: matches rows on its own, so the rows drop out where it meets the other filters or the joins.",
				shown,
			),
		}
	}

	head := fmt.Sprintf("- %s: matches no row of %s on its own.", shown, f.Table.Name)
	subjectSQL := strings.TrimSpace(f.Predicate.SubjectSQL)
	if subjectSQL == "" {
		return filterProbeOutcome{ok: true, line: head}
	}

	if f.Predicate.Op.IsEquality() && allPlainLiterals(f.Predicate.Literals) {
		if vals := probeValuesAsText(ctx, budget, dialect, fromExpr, subjectSQL, f.Predicate.Literals); len(vals) > 0 {
			return filterProbeOutcome{
				ok: true,
				line: fmt.Sprintf(
					"%s Stored values equal to it as text, ignoring case: %s.%s",
					head,
					renderProbeValues(vals),
					typeMismatchNote(f.Predicate.Literals, vals),
				),
			}
		}
	}

	if f.Predicate.Op.IsRange() {
		rangeSQL := fmt.Sprintf(
			"SELECT MIN(%s) AS low, MAX(%s) AS high FROM %s WHERE %s IS NOT NULL LIMIT 1",
			subjectSQL, subjectSQL, fromExpr, subjectSQL,
		)
		rangeRes, err := budget.run(ctx, rangeSQL, 1)
		if err != nil {
			return filterProbeOutcome{ok: true, line: head + " Its stored range could not be read."}
		}
		if rangeRes == nil || len(rangeRes.Rows) == 0 || len(rangeRes.Columns) < 2 {
			return filterProbeOutcome{ok: true, line: head + " It has no stored values."}
		}
		low := rangeRes.Rows[0][rangeRes.Columns[0]]
		high := rangeRes.Rows[0][rangeRes.Columns[1]]
		if low == nil {
			return filterProbeOutcome{ok: true, line: head + " It has no stored values."}
		}
		return filterProbeOutcome{
			ok: true,
			line: fmt.Sprintf(
				"%s Stored range: %s to %s.%s",
				head,
				formatProbeValue(low),
				formatProbeValue(high),
				typeMismatchNote(f.Predicate.Literals, []any{low, high}),
			),
		}
	}

	sampleRes, err := probeTopSamples(ctx, budget, fromExpr, subjectSQL)
	if err != nil {
		return filterProbeOutcome{ok: true, line: head + " Its stored values could not be read."}
	}
	vals := extractSingleColumnValues(sampleRes)
	if len(vals) == 0 {
		return filterProbeOutcome{ok: true, line: head + " It has no stored values."}
	}
	return filterProbeOutcome{
		ok: true,
		line: fmt.Sprintf(
			"%s Stored values: %s.%s",
			head,
			renderProbeValues(vals),
			typeMismatchNote(f.Predicate.Literals, vals),
		),
	}
}

func probeFromClause(dialect Dialect, tbl *TableRef) string {
	base := QuoteQualifiedTable(dialect, tbl.Schema, tbl.Name)
	if alias := strings.TrimSpace(tbl.Alias); alias != "" && !strings.EqualFold(alias, tbl.Name) {
		return base + " AS " + QuoteIdentifier(dialect, alias)
	}
	return base
}

func castAsTextExpr(dialect Dialect, subjectSQL string) string {
	if dialect == DialectMySQL {
		return fmt.Sprintf("LOWER(TRIM(CAST(%s AS CHAR)))", subjectSQL)
	}
	return fmt.Sprintf("LOWER(TRIM(CAST(%s AS TEXT)))", subjectSQL)
}

func probeValuesAsText(
	ctx context.Context,
	budget *probeBudget,
	dialect Dialect,
	fromExpr, subjectSQL string,
	literals []LiteralValue,
) []any {
	seen := make(map[string]struct{}, len(literals))
	quoted := make([]string, 0, len(literals))
	for _, lit := range literals {
		norm := strings.ToLower(strings.TrimSpace(lit.Value))
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		quoted = append(quoted, QuoteStringLiteral(norm))
	}
	if len(quoted) == 0 {
		return nil
	}

	sql := fmt.Sprintf(
		"SELECT DISTINCT %s AS value FROM %s WHERE %s IN (%s) LIMIT %d",
		subjectSQL,
		fromExpr,
		castAsTextExpr(dialect, subjectSQL),
		strings.Join(quoted, ", "),
		emptyResultSampleLimit+1,
	)
	res, err := budget.run(ctx, sql, emptyResultSampleLimit+1)
	if err != nil {
		return nil
	}
	return extractSingleColumnValues(res)
}

func probeTopSamples(ctx context.Context, budget *probeBudget, fromExpr, subjectSQL string) (*connector.QueryResult, error) {
	freqSQL := fmt.Sprintf(
		"SELECT %s AS value FROM %s WHERE %s IS NOT NULL GROUP BY %s ORDER BY COUNT(*) DESC LIMIT %d",
		subjectSQL, fromExpr, subjectSQL, subjectSQL, emptyResultSampleLimit+1,
	)
	res, err := budget.run(ctx, freqSQL, emptyResultSampleLimit+1)
	if err == nil {
		return res, nil
	}
	distinctSQL := fmt.Sprintf(
		"SELECT DISTINCT %s AS value FROM %s WHERE %s IS NOT NULL LIMIT %d",
		subjectSQL, fromExpr, subjectSQL, emptyResultSampleLimit+1,
	)
	return budget.run(ctx, distinctSQL, emptyResultSampleLimit+1)
}

func extractSingleColumnValues(res *connector.QueryResult) []any {
	if res == nil || len(res.Rows) == 0 || len(res.Columns) == 0 {
		return nil
	}
	col := res.Columns[0]
	vals := make([]any, 0, len(res.Rows))
	for _, row := range res.Rows {
		vals = append(vals, row[col])
	}
	return vals
}

func allPlainLiterals(literals []LiteralValue) bool {
	if len(literals) == 0 {
		return false
	}
	for _, l := range literals {
		if !l.IsPlain() {
			return false
		}
	}
	return true
}

func formatProbeValue(v any) string {
	var text string
	if v == nil {
		text = "NULL"
	} else if s, ok := v.(string); ok {
		text = "'" + strings.ReplaceAll(s, "'", "''") + "'"
	} else {
		text = fmt.Sprintf("%v", v)
	}
	runes := []rune(text)
	if len(runes) <= emptyResultMaxValueChars {
		return text
	}
	return string(runes[:emptyResultMaxValueChars-1]) + "…"
}

func renderProbeValues(vals []any) string {
	limit := len(vals)
	hasMore := limit > emptyResultSampleLimit
	if hasMore {
		limit = emptyResultSampleLimit
	}
	parts := make([]string, limit)
	for i := 0; i < limit; i++ {
		parts[i] = formatProbeValue(vals[i])
	}
	out := strings.Join(parts, ", ")
	if hasMore {
		out += ", …"
	}
	return out
}

func typeMismatchNote(literals []LiteralValue, values []any) string {
	if len(values) == 0 || len(literals) == 0 || !allPlainLiterals(literals) {
		return ""
	}
	allLitString := true
	anyLitString := false
	allLitNumber := true
	for _, lit := range literals {
		if lit.Kind == LiteralString {
			anyLitString = true
			allLitNumber = false
		} else if lit.Kind == LiteralNumber {
			allLitString = false
		} else {
			return ""
		}
	}

	var nonNil []any
	for _, v := range values {
		if v != nil {
			nonNil = append(nonNil, v)
		}
	}
	if len(nonNil) == 0 {
		return ""
	}

	allValNumeric := true
	allValString := true
	for _, v := range nonNil {
		if !isNumericValue(v) {
			allValNumeric = false
		}
		if _, isStr := v.(string); !isStr {
			allValString = false
		}
	}

	if allLitString && allValNumeric {
		return " They are stored as numbers: compare without quotes."
	}
	if !anyLitString && allLitNumber && allValString {
		return " They are stored as text: quote the value."
	}
	return ""
}

func isNumericValue(v any) bool {
	switch v.(type) {
	case int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64, json.Number:
		return true
	default:
		return false
	}
}

func isNumericZero(v any) bool {
	switch x := v.(type) {
	case int:
		return x == 0
	case int8:
		return x == 0
	case int16:
		return x == 0
	case int32:
		return x == 0
	case int64:
		return x == 0
	case uint:
		return x == 0
	case uint8:
		return x == 0
	case uint16:
		return x == 0
	case uint32:
		return x == 0
	case uint64:
		return x == 0
	case float32:
		return x == 0
	case float64:
		return x == 0
	case json.Number:
		f, err := x.Float64()
		return err == nil && f == 0
	default:
		return false
	}
}

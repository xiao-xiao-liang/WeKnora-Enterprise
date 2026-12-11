package sqlguard

import (
	"fmt"
	"sort"
	"strings"
)

const maxFanoutReported = 5

// ColumnKeyStats 描述单个列的数据画像唯一性统计（来自 ont_columns 画像）。
type ColumnKeyStats struct {
	IsUnique      bool
	DistinctRatio *float64
}

// KeyProfile 描述单张表在目录中的主键、唯一列与已证实存在重复值的列（列名均小写）。
type KeyProfile struct {
	PK      []string
	Unique  map[string]struct{}
	Repeats map[string]struct{}
}

// NewKeyProfile 根据表的主键与列画像构建 KeyProfile。
// 仅当目录实测 distinct_ratio < 1.0 且非单列主键时才计入 Repeats；无画像指标的列不做猜测。
func NewKeyProfile(pk []string, columns map[string]ColumnKeyStats) *KeyProfile {
	normPK := make([]string, 0, len(pk))
	for _, col := range pk {
		if lc := strings.ToLower(strings.TrimSpace(col)); lc != "" {
			normPK = append(normPK, lc)
		}
	}

	unique := make(map[string]struct{})
	if len(normPK) == 1 {
		unique[normPK[0]] = struct{}{}
	}

	repeats := make(map[string]struct{})
	for colName, stats := range columns {
		lc := strings.ToLower(strings.TrimSpace(colName))
		if lc == "" {
			continue
		}
		if stats.DistinctRatio != nil && *stats.DistinctRatio < 1.0 {
			repeats[lc] = struct{}{}
		} else if stats.IsUnique {
			unique[lc] = struct{}{}
		}
	}
	for u := range unique {
		delete(repeats, u)
	}

	return &KeyProfile{
		PK:      normPK,
		Unique:  unique,
		Repeats: repeats,
	}
}

// KeyProfileLookup 按 (schema, table) 查询表的 KeyProfile，未知时返回 nil。
type KeyProfileLookup func(schema, table string) *KeyProfile

// StaticKeyProfiles 提供基于内存映射的 KeyProfile 查询实现。
type StaticKeyProfiles struct {
	entries map[string]map[string]*KeyProfile
}

// NewStaticKeyProfiles 创建空的 StaticKeyProfiles 容器。
func NewStaticKeyProfiles() *StaticKeyProfiles {
	return &StaticKeyProfiles{
		entries: make(map[string]map[string]*KeyProfile),
	}
}

// Add 注册一张表的 KeyProfile。
func (s *StaticKeyProfiles) Add(schema, table string, profile *KeyProfile) *StaticKeyProfiles {
	if s == nil || profile == nil {
		return s
	}
	ls := strings.ToLower(strings.TrimSpace(schema))
	lt := strings.ToLower(strings.TrimSpace(table))
	if lt == "" {
		return s
	}
	if s.entries[ls] == nil {
		s.entries[ls] = make(map[string]*KeyProfile)
	}
	s.entries[ls][lt] = profile
	return s
}

// Lookup 按 schema 与 table 查找 KeyProfile；未限定 schema 且多 Schema 同名时返回 nil。
func (s *StaticKeyProfiles) Lookup(schema, table string) *KeyProfile {
	if s == nil {
		return nil
	}
	ls := strings.ToLower(strings.TrimSpace(schema))
	lt := strings.ToLower(strings.TrimSpace(table))
	if lt == "" {
		return nil
	}
	if ls != "" {
		if tbls := s.entries[ls]; tbls != nil {
			return tbls[lt]
		}
		return nil
	}

	var matched []*KeyProfile
	for _, tbls := range s.entries {
		if p, ok := tbls[lt]; ok && p != nil {
			matched = append(matched, p)
		}
	}
	if len(matched) != 1 {
		return nil
	}
	return matched[0]
}

// Fanout 表示检测到一个会被 1:N Join 重复放大的聚合表达式。
type Fanout struct {
	Aggregate   string
	Measured    []string
	Detail      string
	DetailAlias string
	Key         string
}

// Describe 生成可读的 Fanout 纠偏提示，建议模型改用 CTE/子查询预聚合或 COUNT(DISTINCT key)。
func (f Fanout) Describe() string {
	read := strings.Join(f.Measured, ", ")
	key := f.DetailAlias + "." + f.Key
	return fmt.Sprintf(
		"%s reads %s rows, but the join to %s on %s repeats each of them once per matching %s row "+
			"(%s has repeated values). Aggregate %s in a subquery or CTE grouped by %s before joining it, "+
			"or compute each measure in its own subquery at the grain it belongs to and join those results. "+
			"To count rows of one table, use COUNT(DISTINCT key).",
		f.Aggregate, read, f.Detail, key, f.Detail, key, f.Detail, f.Key,
	)
}

// CheckFanout 解析 SQL 并检测是否存在 Join 扇出膨胀问题。
func CheckFanout(dialect Dialect, sql string, catalog Catalog, profiles KeyProfileLookup) ([]Fanout, error) {
	query, err := Parse(dialect, sql)
	if err != nil {
		return nil, err
	}
	return CheckFanoutQuery(query, catalog, profiles), nil
}

// CheckFanoutQuery 基于统一 Query IR 逐作用域检测 Join 扇出膨胀。
func CheckFanoutQuery(query *ParsedQuery, catalog Catalog, profiles KeyProfileLookup) []Fanout {
	if query == nil || profiles == nil {
		return nil
	}

	cache := make(map[string]*KeyProfile)
	cachedLookup := func(schema, table string) *KeyProfile {
		key := strings.ToLower(strings.TrimSpace(schema)) + "\x00" + strings.ToLower(strings.TrimSpace(table))
		if p, ok := cache[key]; ok {
			return p
		}
		p := profiles(schema, table)
		cache[key] = p
		return p
	}

	var out []Fanout
	seen := make(map[string]struct{})
	for _, scope := range query.AllScopes() {
		if scope == nil || scope.IsSetOp {
			continue
		}
		for _, f := range checkScopeFanouts(scope, catalog, cachedLookup) {
			sig := f.Aggregate + "|" + strings.Join(f.Measured, ",") + "|" + f.Detail + "|" + f.DetailAlias + "|" + f.Key
			if _, ok := seen[sig]; ok {
				continue
			}
			seen[sig] = struct{}{}
			out = append(out, f)
		}
	}
	return out
}

type fanoutScopeChecker struct {
	scope     *SelectScope
	catalog   Catalog
	profiles  KeyProfileLookup
	sources   map[string]TableRef
	keys      map[string]map[string]string
	uncertain map[string]bool
	grouped   map[string]map[string]struct{}
	fixed     map[string]map[string]map[string]struct{}
}

func checkScopeFanouts(scope *SelectScope, catalog Catalog, profiles KeyProfileLookup) []Fanout {
	allSources := scope.AllSources()
	if len(allSources) < 2 {
		return nil
	}

	var measures []AggregateExpr
	for _, agg := range scope.Aggregates {
		if isFanoutMeasure(agg) {
			measures = append(measures, agg)
		}
	}
	if len(measures) == 0 {
		return nil
	}

	checker := &fanoutScopeChecker{
		scope:     scope,
		catalog:   catalog,
		profiles:  profiles,
		sources:   make(map[string]TableRef, len(allSources)),
		keys:      make(map[string]map[string]string, len(allSources)),
		uncertain: make(map[string]bool),
		grouped:   make(map[string]map[string]struct{}, len(allSources)),
		fixed:     make(map[string]map[string]map[string]struct{}, len(allSources)),
	}
	for _, src := range allSources {
		alias := strings.ToLower(strings.TrimSpace(src.EffectiveName()))
		if alias == "" {
			continue
		}
		checker.sources[alias] = src
		checker.keys[alias] = make(map[string]string)
		checker.grouped[alias] = make(map[string]struct{})
		checker.fixed[alias] = make(map[string]map[string]struct{})
	}
	if len(checker.sources) < 2 {
		return nil
	}

	checker.readJoins()
	checker.readGroupBy()

	sortedAliases := make([]string, 0, len(checker.sources))
	for alias := range checker.sources {
		sortedAliases = append(sortedAliases, alias)
	}
	sort.Strings(sortedAliases)

	var found []Fanout
	for _, agg := range measures {
		measured := checker.measuredSources(agg)
		if len(measured) == 0 {
			continue
		}

		filtered := make(map[string]map[string]map[string]struct{}, len(checker.sources))
		for alias := range checker.sources {
			filtered[alias] = make(map[string]map[string]struct{})
		}
		for _, pred := range agg.FilterPredicates {
			if pred.TopLevelConjunct && !pred.Negated {
				checker.readFixed(pred, filtered)
			}
		}

		measuredNames := make([]string, 0, len(measured))
		for alias := range measured {
			measuredNames = append(measuredNames, checker.sources[alias].Name)
		}
		sort.Strings(measuredNames)

		for _, alias := range sortedAliases {
			if _, isMeasured := measured[alias]; isMeasured {
				continue
			}
			src := checker.sources[alias]
			writtenKey := checker.repeatingKey(alias, src, filtered[alias])
			if writtenKey != "" {
				found = append(found, Fanout{
					Aggregate:   agg.RawSQL,
					Measured:    measuredNames,
					Detail:      src.Name,
					DetailAlias: src.EffectiveName(),
					Key:         writtenKey,
				})
			}
		}
	}

	return found
}

func isFanoutMeasure(agg AggregateExpr) bool {
	if agg.IsWindow || agg.Distinct || agg.IsStar {
		return false
	}
	switch strings.ToUpper(strings.TrimSpace(agg.FuncName)) {
	case "SUM", "AVG", "COUNT":
		return true
	default:
		return false
	}
}

func (c *fanoutScopeChecker) hasColumn(alias, lowerCol string) bool {
	src, ok := c.sources[alias]
	if !ok || !src.IsPhysical() || c.catalog == nil {
		return false
	}
	cols, exists := c.catalog.TableColumns(src.Schema, src.Name)
	if !exists {
		return false
	}
	return containsFold(cols, lowerCol)
}

func (c *fanoutScopeChecker) aliasOf(col *ColumnRef) string {
	if col == nil || col.IsStar || strings.TrimSpace(col.Name) == "" {
		return ""
	}
	if qual := strings.ToLower(strings.TrimSpace(col.Table)); qual != "" {
		if _, ok := c.sources[qual]; ok {
			return qual
		}
		return ""
	}
	lowerCol := strings.ToLower(strings.TrimSpace(col.Name))
	var owners []string
	for alias := range c.sources {
		if c.hasColumn(alias, lowerCol) {
			owners = append(owners, alias)
		}
	}
	if len(owners) == 1 {
		return owners[0]
	}
	return ""
}

func (c *fanoutScopeChecker) measuredSources(agg AggregateExpr) map[string]struct{} {
	if agg.HasOuterOrUnknownArg || len(agg.ArgColumns) == 0 {
		return nil
	}
	var targetCols []ColumnRef
	for _, col := range agg.ArgColumns {
		if !col.InBranchCondition {
			targetCols = append(targetCols, col)
		}
	}
	if len(targetCols) == 0 {
		targetCols = agg.ArgColumns
	}

	aliases := make(map[string]struct{})
	for i := range targetCols {
		col := targetCols[i]
		alias := c.aliasOf(&col)
		if alias == "" {
			return nil
		}
		aliases[alias] = struct{}{}
	}
	if len(aliases) == 0 {
		return nil
	}
	return aliases
}

func (c *fanoutScopeChecker) readJoins() {
	leftAliases := make([]string, 0, len(c.scope.FromTables)+len(c.scope.Joins))
	for _, ft := range c.scope.FromTables {
		if a := strings.ToLower(strings.TrimSpace(ft.EffectiveName())); a != "" {
			leftAliases = append(leftAliases, a)
		}
	}

	for _, j := range c.scope.Joins {
		rightAlias := strings.ToLower(strings.TrimSpace(j.Right.EffectiveName()))
		if rightAlias != "" {
			if j.JoinType == JoinNatural {
				c.uncertain[rightAlias] = true
			}
			for _, ucol := range j.UsingColumns {
				c.readUsing(leftAliases, rightAlias, ucol)
			}
			leftAliases = append(leftAliases, rightAlias)
		}
		for _, pred := range j.OnPredicates {
			if pred.TopLevelConjunct && !pred.Negated {
				c.readConjunct(pred)
			}
		}
	}

	for _, pred := range c.scope.WherePredicates {
		if pred.TopLevelConjunct && !pred.Negated {
			c.readConjunct(pred)
		}
	}
}

func (c *fanoutScopeChecker) readUsing(leftAliases []string, rightAlias, usingCol string) {
	lowerCol := strings.ToLower(strings.TrimSpace(usingCol))
	if lowerCol == "" {
		return
	}
	if _, ok := c.sources[rightAlias]; !ok {
		return
	}
	var owners []string
	for _, la := range leftAliases {
		if c.hasColumn(la, lowerCol) {
			owners = append(owners, la)
		}
	}
	if len(owners) != 1 {
		c.uncertain[rightAlias] = true
		return
	}
	if _, exists := c.keys[rightAlias][lowerCol]; !exists {
		c.keys[rightAlias][lowerCol] = usingCol
	}
	if _, exists := c.keys[owners[0]][lowerCol]; !exists {
		c.keys[owners[0]][lowerCol] = usingCol
	}
}

func (c *fanoutScopeChecker) readConjunct(pred Predicate) {
	if pred.Op == OpEq && pred.LeftColumn != nil && pred.RightColumn != nil && !pred.RightHasSubquery {
		a := c.aliasOf(pred.LeftColumn)
		b := c.aliasOf(pred.RightColumn)
		if a != "" && b != "" && a != b {
			la := strings.ToLower(strings.TrimSpace(pred.LeftColumn.Name))
			lb := strings.ToLower(strings.TrimSpace(pred.RightColumn.Name))
			if _, exists := c.keys[a][la]; !exists {
				c.keys[a][la] = pred.LeftColumn.Name
			}
			if _, exists := c.keys[b][lb]; !exists {
				c.keys[b][lb] = pred.RightColumn.Name
			}
			return
		}
	}
	c.readFixed(pred, c.fixed)
}

func (c *fanoutScopeChecker) readFixed(pred Predicate, target map[string]map[string]map[string]struct{}) {
	if pred.LeftColumn == nil {
		return
	}
	alias := c.aliasOf(pred.LeftColumn)
	if alias == "" {
		return
	}
	lowerCol := strings.ToLower(strings.TrimSpace(pred.LeftColumn.Name))
	if lowerCol == "" {
		return
	}

	switch {
	case pred.Op == OpEq && !pred.RightHasSubquery && pred.RightColumn == nil && len(pred.Literals) == 1:
		if pred.Literals[0].Kind != LiteralUnknown {
			target[alias][lowerCol] = make(map[string]struct{})
		}
	case pred.Op == OpIn && !pred.RightHasSubquery && len(pred.Literals) == 1:
		if pred.Literals[0].Kind != LiteralUnknown {
			target[alias][lowerCol] = make(map[string]struct{})
		}
	case pred.Op == OpEq && pred.RightHasSubquery && pred.RightScalarSubquery != nil:
		for _, inner := range pred.RightScalarSubquery.InnerSources {
			if strings.EqualFold(inner, alias) {
				return
			}
		}
		reads := make(map[string]struct{})
		for _, corr := range pred.RightScalarSubquery.CorrelatedColumns {
			if strings.EqualFold(corr.Table, alias) {
				if lc := strings.ToLower(strings.TrimSpace(corr.Name)); lc != "" {
					reads[lc] = struct{}{}
				}
			}
		}
		target[alias][lowerCol] = reads
	}
}

func (c *fanoutScopeChecker) readGroupBy() {
	outputs := make(map[string]*ColumnRef)
	for _, item := range c.scope.SelectItems {
		if item.Alias != "" && item.DirectColumn != nil {
			outputs[strings.ToLower(strings.TrimSpace(item.Alias))] = item.DirectColumn
		}
	}

	for _, gb := range c.scope.GroupBy {
		var col *ColumnRef
		switch {
		case gb.Position > 0 && gb.Position <= len(c.scope.SelectItems):
			col = c.scope.SelectItems[gb.Position-1].DirectColumn
		case gb.Column != nil:
			col = gb.Column
			if c.aliasOf(col) == "" && strings.TrimSpace(col.Table) == "" {
				if mapped, ok := outputs[strings.ToLower(strings.TrimSpace(col.Name))]; ok {
					col = mapped
				}
			}
		}
		if col == nil {
			continue
		}
		if alias := c.aliasOf(col); alias != "" {
			if lc := strings.ToLower(strings.TrimSpace(col.Name)); lc != "" {
				c.grouped[alias][lc] = struct{}{}
			}
		}
	}
}

func (c *fanoutScopeChecker) repeatingKey(alias string, src TableRef, filteredFixed map[string]map[string]struct{}) string {
	keys := c.keys[alias]
	if !src.IsPhysical() || c.uncertain[alias] || len(keys) != 1 {
		return ""
	}
	profile := c.profiles(src.Schema, src.Name)
	if profile == nil {
		return ""
	}

	var lowerKey, writtenKey string
	for k, w := range keys {
		lowerKey, writtenKey = k, w
	}

	if _, isUnique := profile.Unique[lowerKey]; isUnique {
		return ""
	}
	if _, repeats := profile.Repeats[lowerKey]; !repeats {
		return ""
	}

	grouped := c.grouped[alias]
	if setIntersects(grouped, profile.Unique) || (len(profile.PK) > 0 && sliceSubsetOfSet(profile.PK, grouped)) {
		return ""
	}

	pinned := make(map[string]struct{})
	pinned[lowerKey] = struct{}{}
	collectPinned := func(srcMap map[string]map[string]struct{}) {
		for col, reads := range srcMap {
			if isReadsBoundedByKey(reads, lowerKey) {
				pinned[col] = struct{}{}
			}
		}
	}
	collectPinned(c.fixed[alias])
	collectPinned(filteredFixed)

	// Join key 本身不作为 "单列唯一" 消除扇出，因此这里仅检查除 join key 之外的列是否命中 Unique，
	// 或者复合主键的所有列均已包含在 pinned（含 join key）之中。
	nonKeyPinned := make(map[string]struct{}, len(pinned))
	for col := range pinned {
		if col != lowerKey {
			nonKeyPinned[col] = struct{}{}
		}
	}
	if setIntersects(nonKeyPinned, profile.Unique) || (len(profile.PK) > 0 && sliceSubsetOfSet(profile.PK, pinned)) {
		return ""
	}
	return writtenKey
}

func isReadsBoundedByKey(reads map[string]struct{}, lowerKey string) bool {
	for r := range reads {
		if r != lowerKey {
			return false
		}
	}
	return true
}

func setIntersects(a, b map[string]struct{}) bool {
	for k := range a {
		if _, ok := b[k]; ok {
			return true
		}
	}
	return false
}

func sliceSubsetOfSet(items []string, set map[string]struct{}) bool {
	if len(items) == 0 {
		return false
	}
	for _, item := range items {
		if _, ok := set[item]; !ok {
			return false
		}
	}
	return true
}

// FanoutTracker 实现同一规范化 SQL 最多拦截 1 次、二次提交直接放行的状态约定。
type FanoutTracker struct {
	refused map[string]struct{}
}

// NewFanoutTracker 创建请求级 Fanout 拦截状态追踪器。
func NewFanoutTracker() *FanoutTracker {
	return &FanoutTracker{
		refused: make(map[string]struct{}),
	}
}

// CheckSubmit 判断是否应当拒绝本次提交；同一规范化 SQL 第二次提交或最后一次尝试时返回空字符串放行。
func (t *FanoutTracker) CheckSubmit(query *ParsedQuery, fanouts []Fanout, lastAttempt bool) string {
	if t == nil || query == nil || len(fanouts) == 0 || lastAttempt {
		return ""
	}
	canonical := query.CanonicalSQL()
	if canonical == "" {
		return ""
	}
	if _, seen := t.refused[canonical]; seen {
		return ""
	}
	t.refused[canonical] = struct{}{}

	return fmt.Sprintf(
		"Not accepted. A join repeats the rows an aggregate adds up:\n- %s\nIf the question does want one value per row of the joined table, submit this version again unchanged.",
		formatFanoutList(fanouts),
	)
}

// FormatFanoutHint 生成用于 run_sql 结果尾部的非阻塞提示信息，并按 rune 长度截断到 maxChars。
func FormatFanoutHint(fanouts []Fanout, maxChars int) string {
	if len(fanouts) == 0 || maxChars < 2 {
		return ""
	}
	hint := "\n\nNote: a join repeats the rows an aggregate adds up:\n- " + formatFanoutList(fanouts)
	runes := []rune(hint)
	if len(runes) <= maxChars {
		return hint
	}
	return string(runes[:maxChars-1]) + "…"
}

func formatFanoutList(fanouts []Fanout) string {
	limit := len(fanouts)
	if limit > maxFanoutReported {
		limit = maxFanoutReported
	}
	lines := make([]string, limit)
	for i := 0; i < limit; i++ {
		lines[i] = fanouts[i].Describe()
	}
	return strings.Join(lines, "\n- ")
}

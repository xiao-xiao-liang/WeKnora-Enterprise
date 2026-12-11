package sqlguard

import (
	"fmt"
	"sort"
	"strings"
)

// Catalog 为目录防幻觉校验提供只读表结构与列清单查询能力。
type Catalog interface {
	TableColumns(schema, table string) ([]string, bool)
	SchemasWithTable(table string) []string
	AllTables(schema string) []string
}

// StaticCatalog 是基于内存映射的 Catalog 标准实现，适用于单测与预加载目录元数据校验。
type StaticCatalog struct {
	schemas map[string]map[string]staticTableEntry
}

type staticTableEntry struct {
	schema  string
	table   string
	columns []string
}

// NewStaticCatalog 创建空的内存目录实例。
func NewStaticCatalog() *StaticCatalog {
	return &StaticCatalog{
		schemas: make(map[string]map[string]staticTableEntry),
	}
}

// AddTable 向目录注册一张物理表及其列名（保留原始大小写用于纠偏提示）。
func (c *StaticCatalog) AddTable(schema, table string, columns []string) *StaticCatalog {
	if c == nil {
		return nil
	}
	trimmedSchema := strings.TrimSpace(schema)
	trimmedTable := strings.TrimSpace(table)
	if trimmedTable == "" {
		return c
	}
	lowerSchema := strings.ToLower(trimmedSchema)
	lowerTable := strings.ToLower(trimmedTable)
	if c.schemas[lowerSchema] == nil {
		c.schemas[lowerSchema] = make(map[string]staticTableEntry)
	}
	copiedCols := make([]string, len(columns))
	copy(copiedCols, columns)
	c.schemas[lowerSchema][lowerTable] = staticTableEntry{
		schema:  trimmedSchema,
		table:   trimmedTable,
		columns: copiedCols,
	}
	return c
}

// TableColumns 返回指定 schema 与 table 的列名；当 schema 为空时合并所有同名表的去重列。
func (c *StaticCatalog) TableColumns(schema, table string) ([]string, bool) {
	if c == nil {
		return nil, false
	}
	lowerSchema := strings.ToLower(strings.TrimSpace(schema))
	lowerTable := strings.ToLower(strings.TrimSpace(table))
	if lowerTable == "" {
		return nil, false
	}
	if lowerSchema != "" {
		tbls := c.schemas[lowerSchema]
		if tbls == nil {
			return nil, false
		}
		entry, ok := tbls[lowerTable]
		if !ok {
			return nil, false
		}
		out := make([]string, len(entry.columns))
		copy(out, entry.columns)
		return out, true
	}

	schemaKeys := make([]string, 0, len(c.schemas))
	for k := range c.schemas {
		schemaKeys = append(schemaKeys, k)
	}
	sort.Strings(schemaKeys)

	var found bool
	seenCols := make(map[string]struct{})
	var merged []string
	for _, sk := range schemaKeys {
		entry, ok := c.schemas[sk][lowerTable]
		if !ok {
			continue
		}
		found = true
		for _, col := range entry.columns {
			lc := strings.ToLower(col)
			if _, dup := seenCols[lc]; dup {
				continue
			}
			seenCols[lc] = struct{}{}
			merged = append(merged, col)
		}
	}
	if !found {
		return nil, false
	}
	return merged, true
}

// SchemasWithTable 返回包含指定表名的非空 Schema 名称列表（按字典序排序）。
func (c *StaticCatalog) SchemasWithTable(table string) []string {
	if c == nil {
		return nil
	}
	lowerTable := strings.ToLower(strings.TrimSpace(table))
	if lowerTable == "" {
		return nil
	}
	var owners []string
	for _, tbls := range c.schemas {
		if entry, ok := tbls[lowerTable]; ok && entry.schema != "" {
			owners = append(owners, entry.schema)
		}
	}
	sort.Strings(owners)
	return owners
}

// AllTables 返回指定 Schema 下的全部表名；当 schema 为空时返回全目录去重表名。
func (c *StaticCatalog) AllTables(schema string) []string {
	if c == nil {
		return nil
	}
	lowerSchema := strings.ToLower(strings.TrimSpace(schema))
	if lowerSchema != "" {
		tbls := c.schemas[lowerSchema]
		if len(tbls) == 0 {
			return nil
		}
		out := make([]string, 0, len(tbls))
		for _, entry := range tbls {
			out = append(out, entry.table)
		}
		sort.Strings(out)
		return out
	}

	seen := make(map[string]struct{})
	var out []string
	for _, tbls := range c.schemas {
		for lt, entry := range tbls {
			if _, ok := seen[lt]; ok {
				continue
			}
			seen[lt] = struct{}{}
			out = append(out, entry.table)
		}
	}
	sort.Strings(out)
	return out
}

// SeenTableSet 记录本轮对话中已通过 ontology_retrieve 展示给模型的物理表集合。
type SeenTableSet struct {
	qualified   map[string]struct{}
	unqualified map[string]struct{}
}

// NewSeenTableSet 根据 "table" 或 "schema.table" 列表构建已见表集合。
func NewSeenTableSet(tables ...string) *SeenTableSet {
	set := &SeenTableSet{
		qualified:   make(map[string]struct{}),
		unqualified: make(map[string]struct{}),
	}
	for _, raw := range tables {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if dot := strings.LastIndex(trimmed, "."); dot >= 0 {
			set.Add(trimmed[:dot], trimmed[dot+1:])
		} else {
			set.Add("", trimmed)
		}
	}
	return set
}

// Add 向已见表集合添加一张物理表。
func (s *SeenTableSet) Add(schema, table string) *SeenTableSet {
	if s == nil {
		return nil
	}
	ls := strings.ToLower(strings.TrimSpace(schema))
	lt := strings.ToLower(strings.TrimSpace(table))
	if lt == "" {
		return s
	}
	if ls != "" {
		s.qualified[ls+"."+lt] = struct{}{}
	} else {
		s.unqualified[lt] = struct{}{}
	}
	return s
}

// WasShown 判断 SQL 引用的表是否在本轮检索中已展示；若多 Schema 同名且未限定 Schema 则返回 false。
func (s *SeenTableSet) WasShown(schema, table string, owners []string) bool {
	if s == nil {
		return true
	}
	ls := strings.ToLower(strings.TrimSpace(schema))
	lt := strings.ToLower(strings.TrimSpace(table))
	if lt == "" {
		return false
	}
	if ls != "" {
		if _, ok := s.qualified[ls+"."+lt]; ok {
			return true
		}
		if len(owners) <= 1 {
			if _, ok := s.unqualified[lt]; ok {
				return true
			}
		}
		return false
	}

	if len(owners) > 1 {
		return false
	}
	if len(owners) == 1 {
		if _, ok := s.qualified[strings.ToLower(owners[0])+"."+lt]; ok {
			return true
		}
		if _, ok := s.unqualified[lt]; ok {
			return true
		}
		return false
	}
	_, ok := s.unqualified[lt]
	return ok
}

// SuggestClosest 使用 Levenshtein 编辑距离从候选项中选出最接近 target 的最多 maxResults 个名称。
func SuggestClosest(target string, candidates []string, maxResults int) []string {
	if maxResults <= 0 {
		maxResults = 3
	}
	lowerTarget := strings.ToLower(strings.TrimSpace(target))
	if lowerTarget == "" || len(candidates) == 0 {
		return nil
	}
	tRunes := []rune(lowerTarget)

	type scoredCandidate struct {
		orig  string
		lower string
		dist  int
		sim   float64
	}

	seen := make(map[string]struct{}, len(candidates))
	scored := make([]scoredCandidate, 0, len(candidates))

	for _, cand := range candidates {
		trimmed := strings.TrimSpace(cand)
		if trimmed == "" {
			continue
		}
		lc := strings.ToLower(trimmed)
		if _, dup := seen[lc]; dup {
			continue
		}
		seen[lc] = struct{}{}

		cRunes := []rune(lc)
		maxLen := len(tRunes)
		if len(cRunes) > maxLen {
			maxLen = len(cRunes)
		}
		if maxLen == 0 {
			continue
		}

		dist := levenshteinDistance(tRunes, cRunes)
		sim := 1.0 - float64(dist)/float64(maxLen)

		accept := sim >= 0.50 ||
			(maxLen >= 4 && dist <= 2 && sim >= 0.40) ||
			(len(tRunes) >= 3 && (strings.Contains(lc, lowerTarget) || strings.Contains(lowerTarget, lc)) && sim >= 0.35)
		if !accept {
			continue
		}

		scored = append(scored, scoredCandidate{
			orig:  trimmed,
			lower: lc,
			dist:  dist,
			sim:   sim,
		})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].sim != scored[j].sim {
			return scored[i].sim > scored[j].sim
		}
		if scored[i].dist != scored[j].dist {
			return scored[i].dist < scored[j].dist
		}
		return scored[i].lower < scored[j].lower
	})

	if len(scored) > maxResults {
		scored = scored[:maxResults]
	}
	out := make([]string, len(scored))
	for i, s := range scored {
		out[i] = s.orig
	}
	return out
}

func formatDidYouMean(target string, candidates []string) string {
	closeMatches := SuggestClosest(target, candidates, 3)
	if len(closeMatches) == 0 {
		return ""
	}
	return fmt.Sprintf(" (did you mean: %s?)", strings.Join(closeMatches, ", "))
}

func levenshteinDistance(a, b []rune) int {
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := 0; j <= len(b); j++ {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			delCost := prev[j] + 1
			insCost := curr[j-1] + 1
			subCost := prev[j-1] + cost
			best := delCost
			if insCost < best {
				best = insCost
			}
			if subCost < best {
				best = subCost
			}
			curr[j] = best
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}

// CheckCatalog 先执行只读安全校验，再基于目录元数据与已见表集合校验表名/列名防幻觉。
func CheckCatalog(dialect Dialect, sql string, catalog Catalog, seenTables *SeenTableSet) *CheckResult {
	res := CheckReadOnly(dialect, sql)
	if !res.Valid() {
		return res
	}
	res.Problems = CheckCatalogQuery(res.Query, catalog, seenTables)
	return res
}

// CheckCatalogQuery 基于统一 Query IR 执行目录防幻觉、列名纠偏与已见表约束检查。
func CheckCatalogQuery(query *ParsedQuery, catalog Catalog, seenTables *SeenTableSet) []string {
	if query == nil || catalog == nil || query.RootScope == nil {
		return nil
	}
	globalDerived := query.AllDerivedNames()
	var problems []string
	checkCatalogScope(query.RootScope, nil, catalog, seenTables, globalDerived, &problems)
	return dedupAndCapProblems(problems, maxGuardProblems)
}

type catalogScopeEnv struct {
	parent              *catalogScopeEnv
	tables              map[string][]string
	derivedAliases      map[string]struct{}
	hasDerivedOrUnknown bool
}

func checkCatalogScope(
	scope *SelectScope,
	outer *catalogScopeEnv,
	catalog Catalog,
	seenTables *SeenTableSet,
	globalDerived map[string]struct{},
	problems *[]string,
) {
	if scope == nil {
		return
	}

	// CTE 拥有独立外部命名空间，不能引用外层 SELECT 的 FROM 别名。
	for _, cte := range scope.CTEs {
		checkCatalogScope(cte.Scope, nil, catalog, seenTables, globalDerived, problems)
	}

	if scope.IsSetOp {
		for _, branch := range scope.SetOpBranches {
			checkCatalogScope(branch, outer, catalog, seenTables, globalDerived, problems)
		}
		return
	}

	env := &catalogScopeEnv{
		parent:         outer,
		tables:         make(map[string][]string),
		derivedAliases: make(map[string]struct{}),
	}

	for _, src := range scope.AllSources() {
		if src.IsDerived {
			env.hasDerivedOrUnknown = true
			if alias := strings.ToLower(strings.TrimSpace(src.Alias)); alias != "" {
				env.derivedAliases[alias] = struct{}{}
			}
			checkCatalogScope(src.Subquery, nil, catalog, seenTables, globalDerived, problems)
			continue
		}

		lowerName := strings.ToLower(strings.TrimSpace(src.Name))
		lowerEffective := strings.ToLower(strings.TrimSpace(src.EffectiveName()))
		_, matchesDerivedName := globalDerived[lowerName]
		if src.IsCTE || (src.Schema == "" && src.Catalog == "" && matchesDerivedName) {
			env.hasDerivedOrUnknown = true
			if lowerEffective != "" {
				env.derivedAliases[lowerEffective] = struct{}{}
			}
			continue
		}

		if !src.IsPhysical() {
			continue
		}

		cols, exists := catalog.TableColumns(src.Schema, src.Name)
		if !exists {
			env.hasDerivedOrUnknown = true
			if lowerEffective != "" {
				env.tables[lowerEffective] = nil
			}
			if lowerName != "" {
				if _, taken := env.tables[lowerName]; !taken {
					env.tables[lowerName] = nil
				}
			}
			*problems = append(*problems, fmt.Sprintf(
				"Unknown table: %s%s",
				src.QualifiedName(),
				formatDidYouMean(src.Name, catalog.AllTables(src.Schema)),
			))
			continue
		}

		if lowerEffective != "" {
			env.tables[lowerEffective] = cols
		}
		if lowerName != "" {
			if _, taken := env.tables[lowerName]; !taken {
				env.tables[lowerName] = cols
			}
		}

		if seenTables != nil {
			owners := catalog.SchemasWithTable(src.Name)
			if !seenTables.WasShown(src.Schema, src.Name, owners) {
				if src.Schema == "" && len(owners) > 1 {
					sortedOwners := append([]string(nil), owners...)
					sort.Strings(sortedOwners)
					*problems = append(*problems, fmt.Sprintf(
						"Ambiguous table: %s exists in %s. Name its schema.",
						src.Name,
						strings.Join(sortedOwners, ", "),
					))
				} else {
					*problems = append(*problems, fmt.Sprintf(
						"Not in view: %s. Retrieve it before using it.",
						src.QualifiedName(),
					))
				}
			}
		}
	}

	// 检查 JOIN ... USING (col) 引用的连接列在右表是否存在。
	for _, j := range scope.Joins {
		if !j.Right.IsPhysical() || len(j.UsingColumns) == 0 {
			continue
		}
		lowerEffective := strings.ToLower(strings.TrimSpace(j.Right.EffectiveName()))
		cols, ok := env.tables[lowerEffective]
		if !ok || cols == nil {
			continue
		}
		for _, ucol := range j.UsingColumns {
			if !containsFold(cols, strings.ToLower(strings.TrimSpace(ucol))) {
				*problems = append(*problems, fmt.Sprintf(
					"Unknown column: %s.%s%s",
					j.Right.EffectiveName(),
					ucol,
					formatDidYouMean(ucol, cols),
				))
			}
		}
	}

	outputAliases := scope.OutputAliases()
	for _, col := range scope.Columns {
		if col.IsStar || strings.TrimSpace(col.Name) == "" || col.Name == "*" {
			continue
		}
		lowerCol := strings.ToLower(strings.TrimSpace(col.Name))
		lowerQual := strings.ToLower(strings.TrimSpace(col.Table))

		if lowerQual != "" {
			for cur := env; cur != nil; cur = cur.parent {
				if _, isDerivedAlias := cur.derivedAliases[lowerQual]; isDerivedAlias {
					break
				}
				if cols, found := cur.tables[lowerQual]; found {
					if cols != nil && !containsFold(cols, lowerCol) {
						*problems = append(*problems, fmt.Sprintf(
							"Unknown column: %s.%s%s",
							col.Table,
							col.Name,
							formatDidYouMean(col.Name, cols),
						))
					}
					break
				}
			}
			continue
		}

		if col.Clause == ClauseOrderBy || col.Clause == ClauseGroupBy || col.Clause == ClauseHaving || col.Clause == ClauseUnknown {
			if _, isOutAlias := outputAliases[lowerCol]; isOutAlias {
				continue
			}
		}

		visibleCols, skipUnqualified := collectVisiblePhysicalColumns(env)
		if skipUnqualified || len(visibleCols) == 0 {
			continue
		}
		if !containsFold(visibleCols, lowerCol) {
			*problems = append(*problems, fmt.Sprintf(
				"Unknown column: %s%s",
				col.Name,
				formatDidYouMean(col.Name, visibleCols),
			))
		}
	}

	for _, sub := range scope.Subqueries {
		checkCatalogScope(sub, env, catalog, seenTables, globalDerived, problems)
	}
}

func collectVisiblePhysicalColumns(env *catalogScopeEnv) (cols []string, skip bool) {
	seen := make(map[string]struct{})
	hasPhysical := false
	for cur := env; cur != nil; cur = cur.parent {
		if cur.hasDerivedOrUnknown {
			return nil, true
		}
		keys := make([]string, 0, len(cur.tables))
		for k := range cur.tables {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			tblCols := cur.tables[k]
			if tblCols == nil {
				return nil, true
			}
			hasPhysical = true
			for _, c := range tblCols {
				lc := strings.ToLower(c)
				if _, dup := seen[lc]; dup {
					continue
				}
				seen[lc] = struct{}{}
				cols = append(cols, c)
			}
		}
	}
	if !hasPhysical {
		return nil, true
	}
	return cols, false
}

func containsFold(items []string, lowerTarget string) bool {
	for _, item := range items {
		if strings.ToLower(strings.TrimSpace(item)) == lowerTarget {
			return true
		}
	}
	return false
}

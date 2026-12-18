package sqlguard

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/pii"
	"github.com/Tencent/WeKnora/internal/types"
)

// PIIPolicyInfo 描述单个物理列的 PII 类型与查询期策略。
type PIIPolicyInfo struct {
	PIIType string
	Policy  string
}

// PIIPolicyLookup 为查询期 PII 护栏提供列级敏感策略只读查询能力。
type PIIPolicyLookup interface {
	Lookup(schema, table, column string) (PIIPolicyInfo, bool)
}

// TablePIIPolicyLookup 为可选扩展接口，用于在目录列缺失或展开 SELECT * 时直接读取表级 PII 列清单。
type TablePIIPolicyLookup interface {
	TablePII(schema, table string) map[string]PIIPolicyInfo
}

// StaticPIIPolicies 是基于内存映射的 PIIPolicyLookup 标准实现。
type StaticPIIPolicies struct {
	byTable map[string]map[string]map[string]PIIPolicyInfo
}

// NewStaticPIIPolicies 创建空的内存 PII 策略表。
func NewStaticPIIPolicies() *StaticPIIPolicies {
	return &StaticPIIPolicies{
		byTable: make(map[string]map[string]map[string]PIIPolicyInfo),
	}
}

// Add 注册指定表列的 PII 类型与生效策略；空策略时按类型默认映射，mask/block 缺失类型时归入 custom。
func (s *StaticPIIPolicies) Add(schema, table, column, piiType, policy string) *StaticPIIPolicies {
	if s == nil {
		return nil
	}
	ls := strings.ToLower(strings.TrimSpace(schema))
	lt := strings.ToLower(strings.TrimSpace(table))
	lc := strings.ToLower(strings.TrimSpace(column))
	if lt == "" || lc == "" {
		return s
	}

	normType := strings.ToLower(strings.TrimSpace(piiType))
	normPolicy := strings.ToLower(strings.TrimSpace(policy))
	if normPolicy == "" && normType != "" {
		normPolicy = types.DefaultPIIPolicyForType(normType)
	}
	if normPolicy == "" {
		normPolicy = types.OntologyPIIPolicyAllow
	}
	if (normPolicy == types.OntologyPIIPolicyMask || normPolicy == types.OntologyPIIPolicyBlock) && normType == "" {
		normType = types.OntologyPIITypeCustom
	}

	if s.byTable[ls] == nil {
		s.byTable[ls] = make(map[string]map[string]PIIPolicyInfo)
	}
	if s.byTable[ls][lt] == nil {
		s.byTable[ls][lt] = make(map[string]PIIPolicyInfo)
	}
	s.byTable[ls][lt][lc] = PIIPolicyInfo{
		PIIType: normType,
		Policy:  normPolicy,
	}
	return s
}

// Lookup 查询指定 schema/table/column 的 PII 策略；当 schema 为空时合并所有同名表并取最严格策略。
func (s *StaticPIIPolicies) Lookup(schema, table, column string) (PIIPolicyInfo, bool) {
	if s == nil {
		return PIIPolicyInfo{}, false
	}
	ls := strings.ToLower(strings.TrimSpace(schema))
	lt := strings.ToLower(strings.TrimSpace(table))
	lc := strings.ToLower(strings.TrimSpace(column))
	if lt == "" || lc == "" {
		return PIIPolicyInfo{}, false
	}

	if ls != "" {
		tbl := s.byTable[ls][lt]
		if tbl == nil {
			return PIIPolicyInfo{}, false
		}
		info, ok := tbl[lc]
		return info, ok
	}

	schemaKeys := make([]string, 0, len(s.byTable))
	for k := range s.byTable {
		schemaKeys = append(schemaKeys, k)
	}
	sort.Strings(schemaKeys)

	var best PIIPolicyInfo
	var found bool
	for _, sk := range schemaKeys {
		tbl := s.byTable[sk][lt]
		if tbl == nil {
			continue
		}
		info, ok := tbl[lc]
		if !ok {
			continue
		}
		if !found || piiPolicyRank(info.Policy) > piiPolicyRank(best.Policy) {
			best = info
			found = true
		}
	}
	return best, found
}

// TablePII 返回指定表全部非 allow 策略的 PII 列映射（key 为小写列名）。
func (s *StaticPIIPolicies) TablePII(schema, table string) map[string]PIIPolicyInfo {
	if s == nil {
		return nil
	}
	ls := strings.ToLower(strings.TrimSpace(schema))
	lt := strings.ToLower(strings.TrimSpace(table))
	if lt == "" {
		return nil
	}

	out := make(map[string]PIIPolicyInfo)
	mergeTable := func(tbl map[string]PIIPolicyInfo) {
		for col, info := range tbl {
			if !isProtectedPIIPolicy(info.Policy) {
				continue
			}
			prev, exists := out[col]
			if !exists || piiPolicyRank(info.Policy) > piiPolicyRank(prev.Policy) {
				out[col] = info
			}
		}
	}

	if ls != "" {
		if tbl := s.byTable[ls][lt]; tbl != nil {
			mergeTable(tbl)
		}
		return out
	}

	schemaKeys := make([]string, 0, len(s.byTable))
	for k := range s.byTable {
		schemaKeys = append(schemaKeys, k)
	}
	sort.Strings(schemaKeys)
	for _, sk := range schemaKeys {
		if tbl := s.byTable[sk][lt]; tbl != nil {
			mergeTable(tbl)
		}
	}
	return out
}

// PIIResult 记录单条 SQL 的查询期 PII 阻断结果与输出列脱敏映射。
type PIIResult struct {
	Blocked         bool
	BlockedColumns  []string
	BlockReason     string
	MaskColumns     map[string]string
	MaskByIndex     map[int]string
	RootColumnCount int
}

type outputColLineage struct {
	name    string
	piiType string
	blocked bool
}

type piiSourceKind int

const (
	piiSourcePhysical piiSourceKind = iota
	piiSourceDerived
)

type piiSourceEntry struct {
	kind     piiSourceKind
	physical TableRef
	derived  []outputColLineage
}

type piiScopeEnv struct {
	parent          *piiScopeEnv
	ctes            map[string][]outputColLineage
	derivedSources  map[string][]outputColLineage
	physicalSources map[string]TableRef
	sourceOrder     []piiSourceEntry
}

// CheckPII 执行查询期 PII 阻断检查（block 列全子句拦截）并构建输出列脱敏血缘映射（mask 列）。
func CheckPII(parsed *ParsedQuery, catalog Catalog, policies PIIPolicyLookup) PIIResult {
	if parsed == nil || parsed.RootScope == nil || policies == nil {
		return PIIResult{}
	}

	blockedSet := make(map[string]struct{})
	rootCols := analyzePIIScope(parsed.RootScope, nil, catalog, policies, blockedSet)

	res := PIIResult{}
	if len(blockedSet) > 0 {
		blockedCols := make([]string, 0, len(blockedSet))
		for col := range blockedSet {
			blockedCols = append(blockedCols, col)
		}
		sort.Strings(blockedCols)
		res.Blocked = true
		res.BlockedColumns = blockedCols
		res.BlockReason = fmt.Sprintf(
			"%s: query references restricted PII columns (%s) with policy=block. Remove those columns from SELECT/WHERE/JOIN/GROUP BY/HAVING/ORDER BY or rewrite the query without accessing restricted fields (for example using COUNT(*) for row counts).",
			types.ErrOntologyPIIBlocked.Error(),
			strings.Join(blockedCols, ", "),
		)
		return res
	}

	if len(rootCols) == 0 {
		return res
	}

	rawNames := make([]string, len(rootCols))
	for i, c := range rootCols {
		rawNames[i] = c.name
	}
	dedupedNames := connector.DeduplicateColumnNames(rawNames)
	res.RootColumnCount = len(dedupedNames)

	maskColumns := make(map[string]string)
	maskByIndex := make(map[int]string)
	for i, c := range rootCols {
		if c.piiType == "" {
			continue
		}
		colName := dedupedNames[i]
		maskColumns[colName] = c.piiType
		maskByIndex[i] = c.piiType
	}
	if len(maskColumns) > 0 {
		res.MaskColumns = maskColumns
		res.MaskByIndex = maskByIndex
	}
	return res
}

func analyzePIIScope(
	scope *SelectScope,
	outer *piiScopeEnv,
	catalog Catalog,
	policies PIIPolicyLookup,
	blockedSet map[string]struct{},
) []outputColLineage {
	if scope == nil {
		return nil
	}

	env := &piiScopeEnv{
		parent:          outer,
		ctes:            make(map[string][]outputColLineage),
		derivedSources:  make(map[string][]outputColLineage),
		physicalSources: make(map[string]TableRef),
	}
	if outer != nil {
		for k, v := range outer.ctes {
			env.ctes[k] = v
		}
	}

	for _, cte := range scope.CTEs {
		lowerName := strings.ToLower(strings.TrimSpace(cte.Name))
		if cte.Recursive && lowerName != "" && cte.Scope != nil && cte.Scope.IsSetOp && len(cte.Scope.SetOpBranches) > 0 {
			// 递归 CTE 先解析非递归锚点分支，使递归项可以继承锚点输出列血缘与显式列重命名。
			anchorCols := applyColumnAliases(
				analyzePIIScope(cte.Scope.SetOpBranches[0], env, catalog, policies, blockedSet),
				cte.ColumnAliases,
			)
			env.ctes[lowerName] = anchorCols
			cteCols := applyColumnAliases(
				analyzePIISetOpScope(cte.Scope, env, catalog, policies, blockedSet, anchorCols),
				cte.ColumnAliases,
			)
			env.ctes[lowerName] = cteCols
			continue
		}
		cteCols := applyColumnAliases(
			analyzePIIScope(cte.Scope, env, catalog, policies, blockedSet),
			cte.ColumnAliases,
		)
		if lowerName != "" {
			env.ctes[lowerName] = cteCols
		}
	}

	if scope.IsSetOp {
		return analyzePIISetOpScope(scope, env, catalog, policies, blockedSet, nil)
	}

	for _, src := range scope.AllSources() {
		registerPIISource(src, env, catalog, policies, blockedSet)
	}

	// 1. 检查 JOIN ... USING (col) 引用
	for _, j := range scope.Joins {
		if len(j.UsingColumns) == 0 {
			continue
		}
		for _, ucol := range j.UsingColumns {
			// 检查右侧源
			checkSourceColumnBlocked(j.Right, ucol, env, policies, blockedSet)
			// 同时按未限定列检查左侧源（防止左侧为 block 而右侧未标记）
			lin := resolvePIIUnqualifiedColumn(ucol, env, catalog, policies)
			if lin.blocked {
				recordBlockedColumn(blockedSet, ucol)
			}
		}
	}

	// 2. 检查当前作用域所有非 * 列引用（覆盖 SELECT、WHERE、JOIN ON、GROUP BY、HAVING、ORDER BY、FILTER）
	outputAliases := scope.OutputAliases()
	for _, col := range scope.Columns {
		if col.IsStar || strings.TrimSpace(col.Name) == "" || col.Name == "*" {
			continue
		}
		if col.Table == "" && (col.Clause == ClauseOrderBy || col.Clause == ClauseGroupBy || col.Clause == ClauseHaving) {
			if _, isOutAlias := outputAliases[strings.ToLower(strings.TrimSpace(col.Name))]; isOutAlias {
				continue
			}
		}
		lin := resolvePIIColumnRef(col, env, catalog, policies)
		if lin.blocked {
			recordBlockedColumn(blockedSet, formatColumnRefLabel(col))
		}
	}

	// 3. 兜底检查 Aggregates.ArgColumns（防止仅在聚合结构保留的列漏检；COUNT(*) ArgColumns 为空故自动放行）
	for _, agg := range scope.Aggregates {
		for _, col := range agg.ArgColumns {
			if col.IsStar || strings.TrimSpace(col.Name) == "" || col.Name == "*" {
				continue
			}
			lin := resolvePIIColumnRef(col, env, catalog, policies)
			if lin.blocked {
				recordBlockedColumn(blockedSet, formatColumnRefLabel(col))
			}
		}
	}

	// 4. 递归检查嵌套子查询（WHERE / HAVING / IN / EXISTS 等），继承 outer=env 以捕获关联外层列
	for _, sub := range scope.Subqueries {
		_ = analyzePIIScope(sub, env, catalog, policies, blockedSet)
	}

	// 5. 构建 SELECT 输出列血缘，并在展开 SELECT * / t.* 时检出 block 列
	outCols := make([]outputColLineage, 0, len(scope.SelectItems))
	for idx, item := range scope.SelectItems {
		if item.IsStar {
			expanded := expandStarLineage(item.StarQualifier, env, catalog, policies)
			for _, c := range expanded {
				if c.blocked {
					label := c.name
					if qual := strings.TrimSpace(item.StarQualifier); qual != "" {
						label = qual + "." + c.name
					}
					recordBlockedColumn(blockedSet, label)
				}
				outCols = append(outCols, c)
			}
			continue
		}

		outName := deriveSelectItemOutputName(item, idx)

		var mergedSubType string
		for _, subScope := range item.ScalarSubqueries {
			subCols := analyzePIIScope(subScope, env, catalog, policies, blockedSet)
			if len(subCols) > 0 && subCols[0].piiType != "" {
				mergedSubType = mergeMaskPIIType(mergedSubType, subCols[0].piiType)
			}
		}

		if item.IsCountAggregate {
			// 纯 COUNT(...) 仅返回整数计数，豁免结果脱敏；若内部引用了 block 列，上面步骤 2/3 已阻断。
			outCols = append(outCols, outputColLineage{name: outName})
			continue
		}

		mergedType := mergedSubType
		for _, ref := range item.ReferencedColumns {
			if ref.IsStar || strings.TrimSpace(ref.Name) == "" {
				continue
			}
			lin := resolvePIIColumnRef(ref, env, catalog, policies)
			if lin.blocked {
				recordBlockedColumn(blockedSet, formatColumnRefLabel(ref))
			}
			if lin.piiType != "" {
				mergedType = mergeMaskPIIType(mergedType, lin.piiType)
			}
		}
		if len(item.ReferencedColumns) == 0 && item.DirectColumn != nil && !item.DirectColumn.IsStar {
			lin := resolvePIIColumnRef(*item.DirectColumn, env, catalog, policies)
			if lin.blocked {
				recordBlockedColumn(blockedSet, formatColumnRefLabel(*item.DirectColumn))
			}
			if lin.piiType != "" {
				mergedType = mergeMaskPIIType(mergedType, lin.piiType)
			}
		}

		outCols = append(outCols, outputColLineage{
			name:    outName,
			piiType: mergedType,
		})
	}
	return outCols
}

func analyzePIISetOpScope(
	scope *SelectScope,
	env *piiScopeEnv,
	catalog Catalog,
	policies PIIPolicyLookup,
	blockedSet map[string]struct{},
	precomputedFirst []outputColLineage,
) []outputColLineage {
	var merged []outputColLineage
	for i, branch := range scope.SetOpBranches {
		var cols []outputColLineage
		if i == 0 && precomputedFirst != nil {
			cols = precomputedFirst
		} else {
			cols = analyzePIIScope(branch, env, catalog, policies, blockedSet)
		}
		if i == 0 {
			merged = make([]outputColLineage, len(cols))
			copy(merged, cols)
			continue
		}
		for j := 0; j < len(merged) && j < len(cols); j++ {
			merged[j].piiType = mergeMaskPIIType(merged[j].piiType, cols[j].piiType)
			merged[j].blocked = merged[j].blocked || cols[j].blocked
		}
		if len(cols) > len(merged) {
			merged = append(merged, cols[len(merged):]...)
		}
	}
	return merged
}

func registerPIISource(
	src TableRef,
	env *piiScopeEnv,
	catalog Catalog,
	policies PIIPolicyLookup,
	blockedSet map[string]struct{},
) {
	if src.IsDerived {
		subCols := applyColumnAliases(
			analyzePIIScope(src.Subquery, env.parentOrCTEOnly(), catalog, policies, blockedSet),
			src.ColumnAliases,
		)
		lowerAlias := strings.ToLower(strings.TrimSpace(src.EffectiveName()))
		if lowerAlias != "" {
			env.derivedSources[lowerAlias] = subCols
		}
		env.sourceOrder = append(env.sourceOrder, piiSourceEntry{
			kind:    piiSourceDerived,
			derived: subCols,
		})
		return
	}

	lowerName := strings.ToLower(strings.TrimSpace(src.Name))
	lowerEffective := strings.ToLower(strings.TrimSpace(src.EffectiveName()))

	if src.IsCTE || (src.Schema == "" && src.Catalog == "") {
		if cteCols, ok := env.ctes[lowerName]; ok {
			aliasedCols := applyColumnAliases(cteCols, src.ColumnAliases)
			if lowerEffective != "" {
				env.derivedSources[lowerEffective] = aliasedCols
			}
			env.sourceOrder = append(env.sourceOrder, piiSourceEntry{
				kind:    piiSourceDerived,
				derived: aliasedCols,
			})
			return
		}
	}

	if !src.IsPhysical() {
		return
	}

	if len(src.ColumnAliases) > 0 {
		// 物理表在 FROM/JOIN 中指定显式列别名列表（如 FROM users AS u(c1, c2, c3)）时，按列位置映射血缘。
		aliasedCols := applyColumnAliases(expandPhysicalStar(src, catalog, policies), src.ColumnAliases)
		if lowerEffective != "" {
			env.derivedSources[lowerEffective] = aliasedCols
		}
		if lowerName != "" {
			if _, taken := env.derivedSources[lowerName]; !taken {
				env.derivedSources[lowerName] = aliasedCols
			}
		}
		env.sourceOrder = append(env.sourceOrder, piiSourceEntry{
			kind:    piiSourceDerived,
			derived: aliasedCols,
		})
		return
	}

	if lowerEffective != "" {
		env.physicalSources[lowerEffective] = src
	}
	if lowerName != "" {
		if _, taken := env.physicalSources[lowerName]; !taken {
			env.physicalSources[lowerName] = src
		}
	}
	env.sourceOrder = append(env.sourceOrder, piiSourceEntry{
		kind:     piiSourcePhysical,
		physical: src,
	})
}

func applyColumnAliases(cols []outputColLineage, aliases []string) []outputColLineage {
	if len(cols) == 0 {
		return nil
	}
	out := make([]outputColLineage, len(cols))
	copy(out, cols)
	for i := 0; i < len(aliases) && i < len(out); i++ {
		if alias := strings.TrimSpace(aliases[i]); alias != "" {
			out[i].name = alias
		}
	}
	return out
}

func (e *piiScopeEnv) parentOrCTEOnly() *piiScopeEnv {
	if e == nil || len(e.ctes) == 0 {
		return nil
	}
	return &piiScopeEnv{
		ctes: e.ctes,
	}
}

func checkSourceColumnBlocked(src TableRef, colName string, env *piiScopeEnv, policies PIIPolicyLookup, blockedSet map[string]struct{}) {
	lowerCol := strings.ToLower(strings.TrimSpace(colName))
	if lowerCol == "" {
		return
	}
	lowerEff := strings.ToLower(strings.TrimSpace(src.EffectiveName()))
	if derivedCols, ok := env.derivedSources[lowerEff]; ok {
		for _, c := range derivedCols {
			if strings.ToLower(strings.TrimSpace(c.name)) == lowerCol && c.blocked {
				recordBlockedColumn(blockedSet, formatQualifiedColumnLabel(src.EffectiveName(), colName))
			}
		}
		return
	}
	if src.IsPhysical() {
		if info, ok := policies.Lookup(src.Schema, src.Name, colName); ok && strings.EqualFold(info.Policy, types.OntologyPIIPolicyBlock) {
			recordBlockedColumn(blockedSet, formatQualifiedColumnLabel(src.EffectiveName(), colName))
		}
	}
}

func resolvePIIColumnRef(col ColumnRef, env *piiScopeEnv, catalog Catalog, policies PIIPolicyLookup) outputColLineage {
	lowerQual := strings.ToLower(strings.TrimSpace(col.Table))
	lowerCol := strings.ToLower(strings.TrimSpace(col.Name))
	if lowerCol == "" {
		return outputColLineage{}
	}

	if lowerQual != "" {
		for cur := env; cur != nil; cur = cur.parent {
			if derivedCols, isDerived := cur.derivedSources[lowerQual]; isDerived {
				var out outputColLineage
				for _, dc := range derivedCols {
					if strings.ToLower(strings.TrimSpace(dc.name)) == lowerCol {
						out.blocked = out.blocked || dc.blocked
						out.piiType = mergeMaskPIIType(out.piiType, dc.piiType)
					}
				}
				return out
			}
			if tref, isPhys := cur.physicalSources[lowerQual]; isPhys {
				return lookupPhysicalPII(tref.Schema, tref.Name, col.Name, policies)
			}
		}
		return outputColLineage{}
	}

	return resolvePIIUnqualifiedColumn(col.Name, env, catalog, policies)
}

func resolvePIIUnqualifiedColumn(colName string, env *piiScopeEnv, catalog Catalog, policies PIIPolicyLookup) outputColLineage {
	lowerCol := strings.ToLower(strings.TrimSpace(colName))
	if lowerCol == "" {
		return outputColLineage{}
	}

	for cur := env; cur != nil; cur = cur.parent {
		var result outputColLineage
		matchedAny := false

		for _, src := range cur.sourceOrder {
			switch src.kind {
			case piiSourceDerived:
				for _, dc := range src.derived {
					if strings.ToLower(strings.TrimSpace(dc.name)) == lowerCol {
						matchedAny = true
						result.blocked = result.blocked || dc.blocked
						result.piiType = mergeMaskPIIType(result.piiType, dc.piiType)
					}
				}
			case piiSourcePhysical:
				lin := lookupPhysicalPII(src.physical.Schema, src.physical.Name, colName, policies)
				if lin.blocked || lin.piiType != "" {
					matchedAny = true
					result.blocked = result.blocked || lin.blocked
					result.piiType = mergeMaskPIIType(result.piiType, lin.piiType)
					continue
				}
				if catalog != nil {
					if tblCols, ok := catalog.TableColumns(src.physical.Schema, src.physical.Name); ok && containsFold(tblCols, lowerCol) {
						matchedAny = true
					}
				}
			}
		}
		if matchedAny {
			return result
		}
	}
	return outputColLineage{}
}

func expandStarLineage(starQualifier string, env *piiScopeEnv, catalog Catalog, policies PIIPolicyLookup) []outputColLineage {
	qual := strings.ToLower(strings.TrimSpace(starQualifier))
	if qual != "" {
		if derivedCols, ok := env.derivedSources[qual]; ok {
			out := make([]outputColLineage, len(derivedCols))
			copy(out, derivedCols)
			return out
		}
		if tref, ok := env.physicalSources[qual]; ok {
			return expandPhysicalStar(tref, catalog, policies)
		}
		return nil
	}

	var out []outputColLineage
	for _, entry := range env.sourceOrder {
		switch entry.kind {
		case piiSourceDerived:
			out = append(out, entry.derived...)
		case piiSourcePhysical:
			out = append(out, expandPhysicalStar(entry.physical, catalog, policies)...)
		}
	}
	return out
}

func expandPhysicalStar(tref TableRef, catalog Catalog, policies PIIPolicyLookup) []outputColLineage {
	var cols []string
	var hasCatalog bool
	if catalog != nil {
		cols, hasCatalog = catalog.TableColumns(tref.Schema, tref.Name)
	}

	var out []outputColLineage
	seen := make(map[string]struct{}, len(cols))
	for _, colName := range cols {
		seen[strings.ToLower(strings.TrimSpace(colName))] = struct{}{}
		lin := lookupPhysicalPII(tref.Schema, tref.Name, colName, policies)
		lin.name = colName
		out = append(out, lin)
	}

	// 若目录未覆盖所有列或调用方未传入 catalog，补充扫描表级 PII 声明确保 SELECT * 不会漏拦。
	if tblLookup, ok := policies.(TablePIIPolicyLookup); ok {
		tablePII := tblLookup.TablePII(tref.Schema, tref.Name)
		if len(tablePII) > 0 {
			extraNames := make([]string, 0, len(tablePII))
			for colName := range tablePII {
				if _, dup := seen[colName]; !dup {
					extraNames = append(extraNames, colName)
				}
			}
			sort.Strings(extraNames)
			for _, colName := range extraNames {
				info := tablePII[colName]
				lin := policyInfoToLineage(info)
				if lin.blocked || !hasCatalog {
					lin.name = colName
					out = append(out, lin)
				}
			}
		}
	}
	return out
}

func lookupPhysicalPII(schema, table, column string, policies PIIPolicyLookup) outputColLineage {
	if policies == nil {
		return outputColLineage{}
	}
	info, ok := policies.Lookup(schema, table, column)
	if !ok {
		return outputColLineage{}
	}
	return policyInfoToLineage(info)
}

func policyInfoToLineage(info PIIPolicyInfo) outputColLineage {
	policy := strings.ToLower(strings.TrimSpace(info.Policy))
	piiType := strings.ToLower(strings.TrimSpace(info.PIIType))
	switch policy {
	case types.OntologyPIIPolicyBlock:
		return outputColLineage{blocked: true}
	case types.OntologyPIIPolicyMask:
		if piiType == "" || piiType == types.OntologyPIITypeNone {
			piiType = types.OntologyPIITypeCustom
		}
		return outputColLineage{piiType: piiType}
	default:
		return outputColLineage{}
	}
}

func mergeMaskPIIType(existing, incoming string) string {
	a := strings.ToLower(strings.TrimSpace(existing))
	b := strings.ToLower(strings.TrimSpace(incoming))
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	// 具体 PII 类型优先于兜底 custom（例如 CASE WHEN ... THEN phone ELSE '' END）
	if a == types.OntologyPIITypeCustom && b != types.OntologyPIITypeCustom {
		return b
	}
	return a
}

func deriveSelectItemOutputName(item SelectItem, idx int) string {
	if alias := strings.TrimSpace(item.Alias); alias != "" {
		return alias
	}
	if item.DirectColumn != nil && strings.TrimSpace(item.DirectColumn.Name) != "" {
		return strings.TrimSpace(item.DirectColumn.Name)
	}
	if def := strings.TrimSpace(item.DefaultColumnName); def != "" {
		return def
	}
	if expr := strings.TrimSpace(item.ExprSQL); expr != "" {
		return expr
	}
	return fmt.Sprintf("column_%d", idx+1)
}

func isProtectedPIIPolicy(policy string) bool {
	p := strings.ToLower(strings.TrimSpace(policy))
	return p == types.OntologyPIIPolicyMask || p == types.OntologyPIIPolicyBlock
}

func piiPolicyRank(policy string) int {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case types.OntologyPIIPolicyBlock:
		return 3
	case types.OntologyPIIPolicyMask:
		return 2
	case types.OntologyPIIPolicyAllow:
		return 1
	default:
		return 0
	}
}

func formatColumnRefLabel(col ColumnRef) string {
	return formatQualifiedColumnLabel(col.Table, col.Name)
}

func formatQualifiedColumnLabel(table, col string) string {
	t := strings.TrimSpace(table)
	c := strings.TrimSpace(col)
	if t != "" {
		return t + "." + c
	}
	return c
}

func recordBlockedColumn(set map[string]struct{}, label string) {
	trimmed := strings.TrimSpace(label)
	if trimmed != "" {
		set[trimmed] = struct{}{}
	}
}

// ApplyPIIMasking 基于列名->PII 类型映射对查询结果执行确定性脱敏，返回脱敏副本与实际被脱敏的列名列表；
// 严格不原地篡改入参 res 及其 Rows。
func ApplyPIIMasking(res *connector.QueryResult, maskMap map[string]string) (*connector.QueryResult, []string) {
	if res == nil {
		return nil, nil
	}

	colsCopy := make([]string, len(res.Columns))
	copy(colsCopy, res.Columns)

	out := &connector.QueryResult{
		Columns:   colsCopy,
		Rows:      make([]map[string]any, len(res.Rows)),
		RowCount:  res.RowCount,
		Truncated: res.Truncated,
	}

	colMaskTypes, lowerMaskTypes := resolveColumnMaskTypes(colsCopy, maskMap)
	for i, row := range res.Rows {
		if row == nil {
			continue
		}
		cloned := make(map[string]any, len(row))
		for k, v := range row {
			if piiType, shouldMask := colMaskTypes[k]; shouldMask {
				cloned[k] = pii.MaskValue(piiType, v)
				continue
			}
			if piiType, shouldMask := lowerMaskTypes[strings.ToLower(strings.TrimSpace(k))]; shouldMask {
				cloned[k] = pii.MaskValue(piiType, v)
				continue
			}
			cloned[k] = v
		}
		out.Rows[i] = cloned
	}

	maskedCols := collectMaskedColumnNames(colsCopy, colMaskTypes, lowerMaskTypes)
	return out, maskedCols
}

// ApplyPIIMaskingWithResult 结合 CheckPII 输出的列名映射与位置映射对结果执行脱敏，兼顾无别名表达式列。
func ApplyPIIMaskingWithResult(res *connector.QueryResult, piiRes PIIResult) (*connector.QueryResult, []string) {
	if res == nil {
		return nil, nil
	}
	effectiveMap := buildEffectiveMaskMap(res.Columns, piiRes)
	return ApplyPIIMasking(res, effectiveMap)
}

// MatchedMaskColumns 计算查询结果中命中的脱敏列名列表（不修改结果数据），供缓存命中时补充脱敏声明。
func MatchedMaskColumns(res *connector.QueryResult, piiRes PIIResult) []string {
	if res == nil {
		return nil
	}
	effectiveMap := buildEffectiveMaskMap(res.Columns, piiRes)
	colMaskTypes, lowerMaskTypes := resolveColumnMaskTypes(res.Columns, effectiveMap)
	return collectMaskedColumnNames(res.Columns, colMaskTypes, lowerMaskTypes)
}

func buildEffectiveMaskMap(columns []string, piiRes PIIResult) map[string]string {
	if len(piiRes.MaskColumns) == 0 && len(piiRes.MaskByIndex) == 0 {
		return nil
	}
	effective := make(map[string]string, len(piiRes.MaskColumns)+len(piiRes.MaskByIndex))
	for k, v := range piiRes.MaskColumns {
		effective[k] = v
	}
	if len(columns) == piiRes.RootColumnCount && len(piiRes.MaskByIndex) > 0 {
		for idx, piiType := range piiRes.MaskByIndex {
			if idx >= 0 && idx < len(columns) {
				col := columns[idx]
				if _, exists := effective[col]; !exists {
					effective[col] = piiType
				}
			}
		}
	}
	return effective
}

func resolveColumnMaskTypes(columns []string, maskMap map[string]string) (map[string]string, map[string]string) {
	if len(maskMap) == 0 {
		return nil, nil
	}
	lowerLookup := make(map[string]string, len(maskMap))
	for k, v := range maskMap {
		normType := normalizeMaskType(v)
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk != "" {
			if _, exists := lowerLookup[lk]; !exists {
				lowerLookup[lk] = normType
			}
		}
	}

	resolved := make(map[string]string)
	resolvedLower := make(map[string]string)
	for _, col := range columns {
		if rawType, ok := maskMap[col]; ok {
			norm := normalizeMaskType(rawType)
			resolved[col] = norm
			if lc := strings.ToLower(strings.TrimSpace(col)); lc != "" {
				if _, exists := resolvedLower[lc]; !exists {
					resolvedLower[lc] = norm
				}
			}
			continue
		}
		lc := strings.ToLower(strings.TrimSpace(col))
		if rawType, ok := lowerLookup[lc]; ok {
			resolved[col] = rawType
			if _, exists := resolvedLower[lc]; !exists {
				resolvedLower[lc] = rawType
			}
		}
	}
	// 当 res.Columns 为空但 maskMap 非空时，仍允许按 maskMap 的小写键匹配 row
	for lk, norm := range lowerLookup {
		if _, exists := resolvedLower[lk]; !exists && len(columns) == 0 {
			resolvedLower[lk] = norm
		}
	}
	return resolved, resolvedLower
}

func collectMaskedColumnNames(columns []string, colMaskTypes, lowerMaskTypes map[string]string) []string {
	if len(colMaskTypes) == 0 && len(lowerMaskTypes) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(columns))
	var out []string
	for _, col := range columns {
		_, exact := colMaskTypes[col]
		_, lower := lowerMaskTypes[strings.ToLower(strings.TrimSpace(col))]
		if !exact && !lower {
			continue
		}
		if _, dup := seen[col]; dup {
			continue
		}
		seen[col] = struct{}{}
		out = append(out, col)
	}
	return out
}

func normalizeMaskType(piiType string) string {
	t := strings.ToLower(strings.TrimSpace(piiType))
	if t == "" || t == types.OntologyPIITypeNone {
		return types.OntologyPIITypeCustom
	}
	return t
}

package compiler

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
)

const (
	// DefaultTermFamilyStrictJaccard 是同构分表/副本直接归族的列名 Jaccard 相似度阈值。
	DefaultTermFamilyStrictJaccard = 0.80
	// DefaultTermFamilyMirroredJaccard 是存在镜像外键结构时允许的最低列名 Jaccard 相似度阈值。
	DefaultTermFamilyMirroredJaccard = 0.50
)

var prefixSeedExcludeTokens = map[string]struct{}{
	"old": {}, "new": {}, "tmp": {}, "temp": {}, "bak": {}, "backup": {},
	"archive": {}, "archived": {}, "hist": {}, "history": {}, "legacy": {},
}

// TermFamilyInput 封装 Stage 3 同构表族识别所需的目录、外键与术语映射输入。
type TermFamilyInput struct {
	Schemas          []*types.OntologySchema
	Tables           []*types.OntologyTable
	Columns          []*types.OntologyColumn
	DeclaredFKs      []*types.OntologyForeignKey
	Terms            []*types.OntologyTerm
	TableTerms       []*types.OntologyTableTerm
	ExistingFamilies []*types.OntologyTermFamily
	Now              func() time.Time
}

// TermFamilyGroup 描述单个同构表族及其包含的物理表。
type TermFamilyGroup struct {
	Family   *types.OntologyTermFamily
	TableIDs []string
}

// TermFamilyResult 汇总纯规则识别得到的同构表族与表归属索引。
type TermFamilyResult struct {
	Families          []*types.OntologyTermFamily
	Groups            []TermFamilyGroup
	TableFamilyIndex  map[string]string
	SiblingTableNames map[string][]string
}

// DetectTermFamilies 使用纯确定性规则识别共享前缀或共享基名/分区后缀且列结构高度重合的同构表，
// 构建 ont_term_families 并生成表归属索引，防止语义外键跨分表/历史副本乱连。
func DetectTermFamilies(db *types.OntologyDatabase, input TermFamilyInput) *TermFamilyResult {
	res := &TermFamilyResult{
		Families:          []*types.OntologyTermFamily{},
		Groups:            []TermFamilyGroup{},
		TableFamilyIndex:  map[string]string{},
		SiblingTableNames: map[string][]string{},
	}
	if db == nil || strings.TrimSpace(db.ID) == "" {
		return res
	}

	nowFn := input.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn().UTC()

	schemaByID := make(map[string]*types.OntologySchema, len(input.Schemas))
	for _, s := range input.Schemas {
		if s != nil {
			schemaByID[s.ID] = s
		}
	}

	tableByID := make(map[string]*types.OntologyTable, len(input.Tables))
	for _, tbl := range input.Tables {
		if tbl != nil {
			tableByID[tbl.ID] = tbl
		}
	}

	colsByTable := make(map[string]map[string]struct{}, len(input.Tables))
	colByID := make(map[string]*types.OntologyColumn, len(input.Columns))
	for _, col := range input.Columns {
		if col == nil {
			continue
		}
		colByID[col.ID] = col
		set, ok := colsByTable[col.TableID]
		if !ok {
			set = map[string]struct{}{}
			colsByTable[col.TableID] = set
		}
		set[strings.ToLower(strings.TrimSpace(col.Name))] = struct{}{}
	}

	termByID := make(map[string]*types.OntologyTerm, len(input.Terms))
	for _, term := range input.Terms {
		if term != nil {
			termByID[term.ID] = term
		}
	}

	termIDsByTable := make(map[string][]string)
	tableIDsByTerm := make(map[string][]string)
	for _, link := range input.TableTerms {
		if link == nil || link.TableID == "" || link.TermID == "" {
			continue
		}
		if _, ok := termByID[link.TermID]; !ok && len(termByID) > 0 {
			continue
		}
		termIDsByTable[link.TableID] = append(termIDsByTable[link.TableID], link.TermID)
		tableIDsByTerm[link.TermID] = append(tableIDsByTerm[link.TermID], link.TableID)
	}

	// 构建表间无向声明外键邻接与有向键结构特征，用于镜像外键判定
	fkAdj := make(map[string]map[string]struct{})
	for _, fk := range input.DeclaredFKs {
		if fk == nil {
			continue
		}
		srcCol := colByID[fk.SourceColumnID]
		tgtCol := colByID[fk.TargetColumnID]
		if srcCol == nil || tgtCol == nil || srcCol.TableID == tgtCol.TableID {
			continue
		}
		if fkAdj[srcCol.TableID] == nil {
			fkAdj[srcCol.TableID] = map[string]struct{}{}
		}
		if fkAdj[tgtCol.TableID] == nil {
			fkAdj[tgtCol.TableID] = map[string]struct{}{}
		}
		fkAdj[srcCol.TableID][tgtCol.TableID] = struct{}{}
		fkAdj[tgtCol.TableID][srcCol.TableID] = struct{}{}
	}

	usedNames := map[string]struct{}{}
	uniqueName := func(base string) string {
		name := strings.TrimSpace(base)
		if name == "" {
			name = "term_family"
		}
		if _, exists := usedNames[name]; !exists {
			usedNames[name] = struct{}{}
			return name
		}
		for i := 2; ; i++ {
			candidate := fmt.Sprintf("%s_%d", name, i)
			if _, exists := usedNames[candidate]; !exists {
				usedNames[candidate] = struct{}{}
				return candidate
			}
		}
	}

	assignedTables := map[string]string{}
	claimedTermIDs := map[string]struct{}{}
	for _, fam := range input.ExistingFamilies {
		if fam == nil || !fam.Certified {
			continue
		}
		cp := *fam
		cp.TenantID = db.TenantID
		cp.DatabaseID = db.ID
		cp.Name = strings.TrimSpace(fam.Name)
		if fam.TermIDs != nil {
			cp.TermIDs = append(types.OntologyStringList{}, fam.TermIDs...)
		} else {
			cp.TermIDs = types.OntologyStringList{}
		}
		if cp.Name != "" {
			usedNames[cp.Name] = struct{}{}
		}
		seenTables := map[string]struct{}{}
		uniqueTables := make([]string, 0)
		for _, termID := range cp.TermIDs {
			trimmedTerm := strings.TrimSpace(termID)
			if trimmedTerm == "" {
				continue
			}
			claimedTermIDs[trimmedTerm] = struct{}{}
			for _, tid := range tableIDsByTerm[trimmedTerm] {
				if _, dup := seenTables[tid]; dup {
					continue
				}
				if _, already := assignedTables[tid]; already {
					continue
				}
				if _, ok := tableByID[tid]; !ok {
					continue
				}
				seenTables[tid] = struct{}{}
				uniqueTables = append(uniqueTables, tid)
			}
		}
		sort.Slice(uniqueTables, func(i, j int) bool {
			ti := tableByID[uniqueTables[i]]
			tj := tableByID[uniqueTables[j]]
			if ti.Name != tj.Name {
				return ti.Name < tj.Name
			}
			return ti.ID < tj.ID
		})
		res.Families = append(res.Families, &cp)
		res.Groups = append(res.Groups, TermFamilyGroup{
			Family:   &cp,
			TableIDs: uniqueTables,
		})
		for _, tid := range uniqueTables {
			assignedTables[tid] = cp.ID
			res.TableFamilyIndex[tid] = cp.ID
			siblings := make([]string, 0, max(0, len(uniqueTables)-1))
			for _, otherID := range uniqueTables {
				if otherID == tid {
					continue
				}
				if otherTbl := tableByID[otherID]; otherTbl != nil {
					siblings = append(siblings, otherTbl.Name)
				}
			}
			res.SiblingTableNames[tid] = siblings
		}
	}

	if len(input.Tables) < 2 {
		return res
	}

	addFamily := func(rawName, pattern string, tableIDs []string) {
		uniqueTables := make([]string, 0, len(tableIDs))
		seen := map[string]struct{}{}
		for _, tid := range tableIDs {
			if _, ok := seen[tid]; ok {
				continue
			}
			if _, already := assignedTables[tid]; already {
				continue
			}
			if _, ok := tableByID[tid]; !ok {
				continue
			}
			seen[tid] = struct{}{}
			uniqueTables = append(uniqueTables, tid)
		}
		if len(uniqueTables) < 2 {
			return
		}
		sort.Slice(uniqueTables, func(i, j int) bool {
			ti := tableByID[uniqueTables[i]]
			tj := tableByID[uniqueTables[j]]
			if ti.Name != tj.Name {
				return ti.Name < tj.Name
			}
			return ti.ID < tj.ID
		})

		termSet := map[string]struct{}{}
		for _, tid := range uniqueTables {
			for _, termID := range termIDsByTable[tid] {
				if _, claimed := claimedTermIDs[termID]; claimed {
					continue
				}
				termSet[termID] = struct{}{}
			}
		}
		termIDs := sortedMapKeys(termSet)
		if termIDs == nil {
			termIDs = []string{}
		}

		fam := &types.OntologyTermFamily{
			ID:         uuid.NewString(),
			TenantID:   db.TenantID,
			DatabaseID: db.ID,
			Name:       uniqueName(rawName),
			Pattern:    pattern,
			TermIDs:    types.OntologyStringList(termIDs),
			CreatedAt:  now,
			UpdatedAt:  now,
		}
		res.Families = append(res.Families, fam)
		res.Groups = append(res.Groups, TermFamilyGroup{
			Family:   fam,
			TableIDs: uniqueTables,
		})

		for _, tid := range uniqueTables {
			assignedTables[tid] = fam.ID
			res.TableFamilyIndex[tid] = fam.ID
			siblings := make([]string, 0, len(uniqueTables)-1)
			for _, otherID := range uniqueTables {
				if otherID == tid {
					continue
				}
				if otherTbl := tableByID[otherID]; otherTbl != nil {
					siblings = append(siblings, otherTbl.Name)
				}
			}
			res.SiblingTableNames[tid] = siblings
		}
	}

	// 规则 B：优先识别同 Schema 下共享基名/分区后缀的同构分表族（如 orders_2024 / orders_2025, sales_q1 / sales_q2）
	type suffixCandidate struct {
		table  *types.OntologyTable
		base   string
		suffix string
	}
	suffixBuckets := map[string][]suffixCandidate{}
	for _, tbl := range input.Tables {
		if tbl == nil {
			continue
		}
		if _, already := assignedTables[tbl.ID]; already {
			continue
		}
		base, suffix, ok := splitLastToken(tbl.Name)
		if !ok || !looksLikePartitionSuffix(suffix) {
			continue
		}
		key := tbl.SchemaID + "\x00" + base
		suffixBuckets[key] = append(suffixBuckets[key], suffixCandidate{
			table:  tbl,
			base:   base,
			suffix: suffix,
		})
	}
	suffixKeys := make([]string, 0, len(suffixBuckets))
	for k := range suffixBuckets {
		suffixKeys = append(suffixKeys, k)
	}
	sort.Strings(suffixKeys)

	for _, key := range suffixKeys {
		candidates := suffixBuckets[key]
		if len(candidates) < 2 {
			continue
		}
		components := clusterByJaccard(candidates, func(c suffixCandidate) string { return c.table.ID }, colsByTable, DefaultTermFamilyStrictJaccard)
		for _, comp := range components {
			if len(comp) < 2 {
				continue
			}
			base := candidates[comp[0]].base
			schemaName := ""
			if s := schemaByID[candidates[comp[0]].table.SchemaID]; s != nil {
				schemaName = s.Name
			}
			famName := base
			if len(schemaByID) > 1 && schemaName != "" {
				famName = schemaName + "." + base
			}
			tids := make([]string, 0, len(comp))
			for _, idx := range comp {
				tids = append(tids, candidates[idx].table.ID)
			}
			addFamily(famName, base+"_*", tids)
		}
	}

	// 规则 A：识别同 Schema 下共享后缀基名、前缀不同且列结构重合的同构族（如 old_orders / new_orders, v1_users / v2_users）
	type prefixCandidate struct {
		table  *types.OntologyTable
		prefix string
		rest   string
	}
	prefixBuckets := map[string][]prefixCandidate{}
	for _, tbl := range input.Tables {
		if tbl == nil {
			continue
		}
		if _, already := assignedTables[tbl.ID]; already {
			continue
		}
		prefix, rest, ok := splitFirstToken(tbl.Name)
		if !ok {
			continue
		}
		key := tbl.SchemaID + "\x00" + rest
		prefixBuckets[key] = append(prefixBuckets[key], prefixCandidate{
			table:  tbl,
			prefix: prefix,
			rest:   rest,
		})
	}
	prefixKeys := make([]string, 0, len(prefixBuckets))
	for k := range prefixBuckets {
		prefixKeys = append(prefixKeys, k)
	}
	sort.Strings(prefixKeys)

	for _, key := range prefixKeys {
		candidates := prefixBuckets[key]
		if len(candidates) < 2 {
			continue
		}
		n := len(candidates)
		adj := make([][]int, n)
		for i := 0; i < n; i++ {
			for j := i + 1; j < n; j++ {
				if candidates[i].prefix == candidates[j].prefix {
					continue
				}
				jacc := columnSetJaccard(colsByTable[candidates[i].table.ID], colsByTable[candidates[j].table.ID])
				hasMirroredFK := hasMirroredForeignKeyNeighbors(
					candidates[i].table.ID,
					candidates[j].table.ID,
					candidates[i].prefix,
					candidates[j].prefix,
					fkAdj,
					tableByID,
				)
				if jacc >= DefaultTermFamilyStrictJaccard || (hasMirroredFK && jacc >= DefaultTermFamilyMirroredJaccard) {
					adj[i] = append(adj[i], j)
					adj[j] = append(adj[j], i)
				}
			}
		}

		visited := make([]bool, n)
		for i := 0; i < n; i++ {
			if visited[i] || len(adj[i]) == 0 {
				continue
			}
			var comp []int
			queue := []int{i}
			visited[i] = true
			for len(queue) > 0 {
				cur := queue[0]
				queue = queue[1:]
				comp = append(comp, cur)
				for _, nxt := range adj[cur] {
					if !visited[nxt] {
						visited[nxt] = true
						queue = append(queue, nxt)
					}
				}
			}
			if len(comp) < 2 {
				continue
			}
			rest := candidates[comp[0]].rest
			schemaName := ""
			if s := schemaByID[candidates[comp[0]].table.SchemaID]; s != nil {
				schemaName = s.Name
			}
			famName := rest
			if len(schemaByID) > 1 && schemaName != "" {
				famName = schemaName + "." + rest
			}
			tids := make([]string, 0, len(comp))
			prefixes := make([]string, 0, len(comp))
			prefixSeen := map[string]struct{}{}
			for _, idx := range comp {
				tids = append(tids, candidates[idx].table.ID)
				p := candidates[idx].prefix
				if _, ok := prefixSeen[p]; !ok {
					prefixSeen[p] = struct{}{}
					prefixes = append(prefixes, p)
				}
			}
			sort.Strings(prefixes)
			// 如果存在非历史种子前缀，也可沿共享同前缀外键扩展或保持严格同构表集合
			_ = prefixSeedExcludeTokens
			addFamily(famName, fmt.Sprintf("*_%s", rest), tids)
		}
	}

	return res
}

// IsCrossFamilyForbidden 判断两张不同物理表是否属于同一个同构表族（禁止语义外键在分表/历史副本之间乱连）。
func IsCrossFamilyForbidden(srcTableID, tgtTableID string, familyIndex map[string]string) bool {
	if srcTableID == "" || tgtTableID == "" || srcTableID == tgtTableID || len(familyIndex) == 0 {
		return false
	}
	srcFam, okSrc := familyIndex[srcTableID]
	tgtFam, okTgt := familyIndex[tgtTableID]
	return okSrc && okTgt && srcFam != "" && srcFam == tgtFam
}

func splitFirstToken(name string) (prefix, rest string, ok bool) {
	lower := strings.ToLower(strings.TrimSpace(name))
	idx := strings.IndexAny(lower, "_-")
	if idx <= 0 || idx >= len(lower)-1 {
		return "", "", false
	}
	prefix = strings.TrimSpace(lower[:idx])
	rest = strings.TrimSpace(lower[idx+1:])
	if prefix == "" || rest == "" {
		return "", "", false
	}
	return prefix, rest, true
}

func splitLastToken(name string) (base, suffix string, ok bool) {
	lower := strings.ToLower(strings.TrimSpace(name))
	idx := strings.LastIndexAny(lower, "_-")
	if idx <= 0 || idx >= len(lower)-1 {
		return "", "", false
	}
	base = strings.TrimSpace(lower[:idx])
	suffix = strings.TrimSpace(lower[idx+1:])
	if base == "" || suffix == "" {
		return "", "", false
	}
	return base, suffix, true
}

// looksLikePartitionSuffix 识别常见分表/版本/时间切片后缀（如 2024, 202501, q1, p0, v2, bak, shard1 等）。
// 仅对符合切片/版本/环境模式的后缀归族，避免把正常业务命名（如 order_items 与 order_payments）误判为同一表族。
func looksLikePartitionSuffix(suffix string) bool {
	s := strings.ToLower(strings.TrimSpace(suffix))
	if s == "" {
		return false
	}
	if _, ok := prefixSeedExcludeTokens[s]; ok {
		return true
	}
	if strings.HasPrefix(s, "shard") || strings.HasPrefix(s, "part") || strings.HasPrefix(s, "copy") {
		return true
	}
	// 全数字后缀（如 _2024, _2025, _01, _202501）
	allDigits := true
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		return true
	}
	// 单前缀字母+数字（如 _q1, _v2, _p0, _m12, _h1）
	if len(s) >= 2 && s[0] >= 'a' && s[0] <= 'z' {
		restDigits := true
		for i := 1; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				restDigits = false
				break
			}
		}
		if restDigits {
			return true
		}
	}
	// 月份简写
	switch s {
	case "jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec":
		return true
	}
	return false
}

func columnSetJaccard(a, b map[string]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if _, ok := b[k]; ok {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func clusterByJaccard[T any](
	items []T,
	idFn func(T) string,
	colsByTable map[string]map[string]struct{},
	threshold float64,
) [][]int {
	n := len(items)
	adj := make([][]int, n)
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			if columnSetJaccard(colsByTable[idFn(items[i])], colsByTable[idFn(items[j])]) >= threshold {
				adj[i] = append(adj[i], j)
				adj[j] = append(adj[j], i)
			}
		}
	}
	visited := make([]bool, n)
	var components [][]int
	for i := 0; i < n; i++ {
		if visited[i] {
			continue
		}
		var comp []int
		queue := []int{i}
		visited[i] = true
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			comp = append(comp, cur)
			for _, nxt := range adj[cur] {
				if !visited[nxt] {
					visited[nxt] = true
					queue = append(queue, nxt)
				}
			}
		}
		sort.Ints(comp)
		components = append(components, comp)
	}
	return components
}

func hasMirroredForeignKeyNeighbors(
	tableAID, tableBID string,
	prefixA, prefixB string,
	fkAdj map[string]map[string]struct{},
	tableByID map[string]*types.OntologyTable,
) bool {
	neighborsA := fkAdj[tableAID]
	neighborsB := fkAdj[tableBID]
	if len(neighborsA) == 0 || len(neighborsB) == 0 {
		return false
	}
	restA := map[string]struct{}{}
	for nid := range neighborsA {
		if tbl := tableByID[nid]; tbl != nil {
			if p, r, ok := splitFirstToken(tbl.Name); ok && p == prefixA {
				restA[r] = struct{}{}
			}
		}
	}
	for nid := range neighborsB {
		if tbl := tableByID[nid]; tbl != nil {
			if p, r, ok := splitFirstToken(tbl.Name); ok && p == prefixB {
				if _, match := restA[r]; match {
					return true
				}
			}
		}
	}
	return false
}

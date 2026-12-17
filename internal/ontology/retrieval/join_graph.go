package retrieval

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

const (
	// DefaultMaxJoinHops 是跨表最短 Join 路径 BFS 的默认最大跳数上限。
	DefaultMaxJoinHops = 6
	// DefaultMaxJoinPairsPerCall 是单次检索最多渲染的跨表 Join 路径条数。
	DefaultMaxJoinPairsPerCall = 10
)

// JoinEdge 描述单条经过确认的同库表关联边（声明外键或实数确认的语义外键）。
type JoinEdge struct {
	DatabaseID     string `json:"database_id"`
	SourceTableID  string `json:"source_table_id"`
	SourceSchema   string `json:"source_schema,omitempty"`
	SourceTable    string `json:"source_table"`
	SourceColumnID string `json:"source_column_id"`
	SourceColumn   string `json:"source_column"`
	SourceDataType string `json:"source_data_type,omitempty"`
	TargetTableID  string `json:"target_table_id"`
	TargetSchema   string `json:"target_schema,omitempty"`
	TargetTable    string `json:"target_table"`
	TargetColumnID string `json:"target_column_id"`
	TargetColumn   string `json:"target_column"`
	TargetDataType string `json:"target_data_type,omitempty"`
	SourceType     string `json:"source_type"`
	IsDataBacked   bool   `json:"is_data_backed"`
	IsDefaultJoin  bool   `json:"is_default_join"`
	Certified      bool   `json:"certified"`
}

// JoinHop 表示 Join 路径中定向的一跳表连接。
type JoinHop struct {
	FromTableID   string `json:"from_table_id"`
	FromSchema    string `json:"from_schema,omitempty"`
	FromTable     string `json:"from_table"`
	FromColumnID  string `json:"from_column_id"`
	FromColumn    string `json:"from_column"`
	FromDataType  string `json:"from_data_type,omitempty"`
	ToTableID     string `json:"to_table_id"`
	ToSchema      string `json:"to_schema,omitempty"`
	ToTable       string `json:"to_table"`
	ToColumnID    string `json:"to_column_id"`
	ToColumn      string `json:"to_column"`
	ToDataType    string `json:"to_data_type,omitempty"`
	SourceType    string `json:"source_type"`
	IsDataBacked  bool   `json:"is_data_backed"`
	IsDefaultJoin bool   `json:"is_default_join"`
	Certified     bool   `json:"certified"`
}

// TablePair 表示规范化后的无序表 ID 对，用于跨轮去重已输出的 Join 路线。
type TablePair struct {
	First  string
	Second string
}

// NewTablePair 构造顺序无关的表对键。
func NewTablePair(a, b string) TablePair {
	if a <= b {
		return TablePair{First: a, Second: b}
	}
	return TablePair{First: b, Second: a}
}

// JoinRoute 描述两张表之间计算出的最短 Join 路线及可读渲染文本。
type JoinRoute struct {
	Pair      TablePair `json:"-"`
	FromTable string    `json:"from_table"`
	ToTable   string    `json:"to_table"`
	Hops      []JoinHop `json:"hops"`
	Line      string    `json:"line"`
}

// JoinGraph 维护单个业务数据库内用于 BFS 寻路的无向表连接图。
type JoinGraph struct {
	databaseID string
	tableNames map[string]string
	adjacency  map[string][]JoinHop
}

type columnJoinMeta struct {
	id       string
	tableID  string
	name     string
	dataType string
}

type tableJoinMeta struct {
	id         string
	schemaName string
	name       string
}

// BuildJoinGraph 基于内存目录元数据、声明外键与语义外键构建无向连接图。
// 人工拒绝（is_rejected = true）的边将被彻底屏蔽；非声明/非人工/未认证且未通过实数验证的语义外键会被剔除。
func BuildJoinGraph(
	databaseID string,
	tables []*types.OntologyTable,
	schemas map[string]string,
	columns []*types.OntologyColumn,
	declaredFKs []*types.OntologyForeignKey,
	semanticFKs []*types.OntologySemanticFK,
) *JoinGraph {
	graph := &JoinGraph{
		databaseID: strings.TrimSpace(databaseID),
		tableNames: make(map[string]string, len(tables)),
		adjacency:  make(map[string][]JoinHop, len(tables)),
	}

	tblMeta := make(map[string]tableJoinMeta, len(tables))
	for _, t := range tables {
		if t == nil || strings.TrimSpace(t.ID) == "" {
			continue
		}
		if graph.databaseID != "" && t.DatabaseID != "" && t.DatabaseID != graph.databaseID {
			continue
		}
		schemaName := strings.TrimSpace(schemas[t.SchemaID])
		tblMeta[t.ID] = tableJoinMeta{
			id:         t.ID,
			schemaName: schemaName,
			name:       t.Name,
		}
		graph.tableNames[t.ID] = qualifyTableName(schemaName, t.Name)
	}

	colMeta := make(map[string]columnJoinMeta, len(columns))
	for _, c := range columns {
		if c == nil || strings.TrimSpace(c.ID) == "" {
			continue
		}
		if _, ok := tblMeta[c.TableID]; !ok {
			continue
		}
		colMeta[c.ID] = columnJoinMeta{
			id:       c.ID,
			tableID:  c.TableID,
			name:     c.Name,
			dataType: c.DataType,
		}
	}

	type colPairKey struct {
		a string
		b string
	}
	makeColPairKey := func(c1, c2 string) colPairKey {
		if c1 <= c2 {
			return colPairKey{a: c1, b: c2}
		}
		return colPairKey{a: c2, b: c1}
	}

	rejectedPairs := make(map[colPairKey]struct{})
	for _, sfk := range semanticFKs {
		if sfk == nil || !sfk.IsRejected {
			continue
		}
		if graph.databaseID != "" && sfk.DatabaseID != "" && sfk.DatabaseID != graph.databaseID {
			continue
		}
		srcID := strings.TrimSpace(sfk.SourceColumnID)
		tgtID := strings.TrimSpace(sfk.TargetColumnID)
		if srcID == "" || tgtID == "" {
			continue
		}
		rejectedPairs[makeColPairKey(srcID, tgtID)] = struct{}{}
	}

	dedupEdges := make(map[colPairKey]JoinEdge)
	addCandidate := func(srcColID, tgtColID, srcType string, isDataBacked, isDefault, certified bool) {
		if _, rejected := rejectedPairs[makeColPairKey(srcColID, tgtColID)]; rejected {
			return
		}
		if srcType != types.OntologyFKSourceDeclared &&
			srcType != types.OntologyFKSourceManual &&
			!certified &&
			!isDataBacked {
			return
		}
		sc, ok1 := colMeta[srcColID]
		tc, ok2 := colMeta[tgtColID]
		if !ok1 || !ok2 || sc.tableID == tc.tableID {
			return
		}
		st := tblMeta[sc.tableID]
		tt := tblMeta[tc.tableID]
		edge := JoinEdge{
			DatabaseID:     graph.databaseID,
			SourceTableID:  st.id,
			SourceSchema:   st.schemaName,
			SourceTable:    st.name,
			SourceColumnID: sc.id,
			SourceColumn:   sc.name,
			SourceDataType: sc.dataType,
			TargetTableID:  tt.id,
			TargetSchema:   tt.schemaName,
			TargetTable:    tt.name,
			TargetColumnID: tc.id,
			TargetColumn:   tc.name,
			TargetDataType: tc.dataType,
			SourceType:     srcType,
			IsDataBacked:   isDataBacked,
			IsDefaultJoin:  isDefault,
			Certified:      certified,
		}
		key := makeColPairKey(sc.id, tc.id)
		if existing, exists := dedupEdges[key]; exists {
			if edgePriority(edge.SourceType, edge.IsDataBacked, edge.IsDefaultJoin, edge.Certified) <=
				edgePriority(existing.SourceType, existing.IsDataBacked, existing.IsDefaultJoin, existing.Certified) {
				return
			}
		}
		dedupEdges[key] = edge
	}

	for _, fk := range declaredFKs {
		if fk == nil {
			continue
		}
		if graph.databaseID != "" && fk.DatabaseID != "" && fk.DatabaseID != graph.databaseID {
			continue
		}
		addCandidate(fk.SourceColumnID, fk.TargetColumnID, types.OntologyFKSourceDeclared, true, false, false)
	}

	for _, sfk := range semanticFKs {
		if sfk == nil || sfk.IsRejected {
			continue
		}
		if graph.databaseID != "" && sfk.DatabaseID != "" && sfk.DatabaseID != graph.databaseID {
			continue
		}
		srcType := strings.TrimSpace(sfk.SourceType)
		if srcType == "" {
			srcType = types.OntologyFKSourceInferred
		}
		addCandidate(sfk.SourceColumnID, sfk.TargetColumnID, srcType, sfk.IsDataBacked, sfk.IsDefaultJoin, sfk.Certified)
	}

	for _, e := range dedupEdges {
		forward := JoinHop{
			FromTableID:   e.SourceTableID,
			FromSchema:    e.SourceSchema,
			FromTable:     e.SourceTable,
			FromColumnID:  e.SourceColumnID,
			FromColumn:    e.SourceColumn,
			FromDataType:  e.SourceDataType,
			ToTableID:     e.TargetTableID,
			ToSchema:      e.TargetSchema,
			ToTable:       e.TargetTable,
			ToColumnID:    e.TargetColumnID,
			ToColumn:      e.TargetColumn,
			ToDataType:    e.TargetDataType,
			SourceType:    e.SourceType,
			IsDataBacked:  e.IsDataBacked,
			IsDefaultJoin: e.IsDefaultJoin,
			Certified:     e.Certified,
		}
		reverse := JoinHop{
			FromTableID:   e.TargetTableID,
			FromSchema:    e.TargetSchema,
			FromTable:     e.TargetTable,
			FromColumnID:  e.TargetColumnID,
			FromColumn:    e.TargetColumn,
			FromDataType:  e.TargetDataType,
			ToTableID:     e.SourceTableID,
			ToSchema:      e.SourceSchema,
			ToTable:       e.SourceTable,
			ToColumnID:    e.SourceColumnID,
			ToColumn:      e.SourceColumn,
			ToDataType:    e.SourceDataType,
			SourceType:    e.SourceType,
			IsDataBacked:  e.IsDataBacked,
			IsDefaultJoin: e.IsDefaultJoin,
			Certified:     e.Certified,
		}
		graph.adjacency[e.SourceTableID] = append(graph.adjacency[e.SourceTableID], forward)
		graph.adjacency[e.TargetTableID] = append(graph.adjacency[e.TargetTableID], reverse)
	}

	// 按边优先级降序、目标表/列名升序固定邻接顺序，保证寻路确定性。
	for tid, hops := range graph.adjacency {
		sort.Slice(hops, func(i, j int) bool {
			pi := edgePriority(hops[i].SourceType, hops[i].IsDataBacked, hops[i].IsDefaultJoin, hops[i].Certified)
			pj := edgePriority(hops[j].SourceType, hops[j].IsDataBacked, hops[j].IsDefaultJoin, hops[j].Certified)
			if pi != pj {
				return pi > pj
			}
			qi := qualifyTableName(hops[i].ToSchema, hops[i].ToTable) + "." + hops[i].ToColumn
			qj := qualifyTableName(hops[j].ToSchema, hops[j].ToTable) + "." + hops[j].ToColumn
			if qi != qj {
				return qi < qj
			}
			return hops[i].FromColumn < hops[j].FromColumn
		})
		graph.adjacency[tid] = hops
	}

	return graph
}

// LoadJoinGraph 从 PostgreSQL 加载指定租户与数据库的 Join 图。
// 非 PostgreSQL（如 SQLite Lite 模式）安全返回 types.ErrOntologyUnavailable。
func LoadJoinGraph(ctx context.Context, db *gorm.DB, tenantID uint64, databaseID string) (*JoinGraph, error) {
	if db == nil || db.Dialector == nil || db.Dialector.Name() != "postgres" {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	if tenantID == 0 || dbID == "" {
		return &JoinGraph{databaseID: dbID}, nil
	}

	var schemas []*types.OntologySchema
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, dbID).
		Find(&schemas).Error; err != nil {
		return nil, fmt.Errorf("load join graph schemas: %w", err)
	}
	schemaMap := make(map[string]string, len(schemas))
	for _, s := range schemas {
		schemaMap[s.ID] = s.Name
	}

	var tables []*types.OntologyTable
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, dbID).
		Find(&tables).Error; err != nil {
		return nil, fmt.Errorf("load join graph tables: %w", err)
	}

	var columns []*types.OntologyColumn
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, dbID).
		Find(&columns).Error; err != nil {
		return nil, fmt.Errorf("load join graph columns: %w", err)
	}

	var declaredFKs []*types.OntologyForeignKey
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, dbID).
		Find(&declaredFKs).Error; err != nil {
		return nil, fmt.Errorf("load join graph declared foreign keys: %w", err)
	}

	var semanticFKs []*types.OntologySemanticFK
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, dbID).
		Find(&semanticFKs).Error; err != nil {
		return nil, fmt.Errorf("load join graph semantic foreign keys: %w", err)
	}

	return BuildJoinGraph(dbID, tables, schemaMap, columns, declaredFKs, semanticFKs), nil
}

// FindJoinPath 使用逐层 BFS 计算两张表之间的最短 Join 路径。
// 相同最短跳数下优先返回最弱边优先级更高的路线；超过 maxHops 上限返回 nil。
func (g *JoinGraph) FindJoinPath(fromTableID, toTableID string, maxHops int) []JoinHop {
	if g == nil || fromTableID == "" || toTableID == "" || fromTableID == toTableID {
		return nil
	}
	if _, ok := g.adjacency[fromTableID]; !ok {
		return nil
	}
	if _, ok := g.adjacency[toTableID]; !ok {
		return nil
	}
	if maxHops <= 0 {
		maxHops = DefaultMaxJoinHops
	}
	if maxHops > DefaultMaxJoinHops {
		maxHops = DefaultMaxJoinHops
	}

	type pathState struct {
		minRank int
		sumRank int
		hops    []JoinHop
	}

	best := map[string]pathState{
		fromTableID: {minRank: 100, sumRank: 0, hops: nil},
	}
	layer := []string{fromTableID}

	for depth := 0; depth < maxHops && len(layer) > 0; depth++ {
		nextLayerBest := make(map[string]pathState)
		for _, curr := range layer {
			currState := best[curr]
			for _, edge := range g.adjacency[curr] {
				if _, alreadyVisited := best[edge.ToTableID]; alreadyVisited {
					continue
				}
				rank := edgePriority(edge.SourceType, edge.IsDataBacked, edge.IsDefaultJoin, edge.Certified)
				candMin := currState.minRank
				if rank < candMin {
					candMin = rank
				}
				candSum := currState.sumRank + rank

				if prev, exists := nextLayerBest[edge.ToTableID]; exists {
					if candMin < prev.minRank || (candMin == prev.minRank && candSum <= prev.sumRank) {
						continue
					}
				}

				nextHops := make([]JoinHop, len(currState.hops)+1)
				copy(nextHops, currState.hops)
				nextHops[len(currState.hops)] = edge
				nextLayerBest[edge.ToTableID] = pathState{
					minRank: candMin,
					sumRank: candSum,
					hops:    nextHops,
				}
			}
		}

		if len(nextLayerBest) == 0 {
			break
		}
		if targetState, found := nextLayerBest[toTableID]; found {
			return targetState.hops
		}

		layer = make([]string, 0, len(nextLayerBest))
		for tid, st := range nextLayerBest {
			best[tid] = st
			layer = append(layer, tid)
		}
		sort.Strings(layer)
	}

	return nil
}

// FindRoutesForNewTables 为本次新引入的表计算到本轮已见表及其他新表的最短 Join 路线。
// 会跳过 alreadyJoined 中已渲染过的表对，并按 maxPairs（默认 10）控制返回数量。
func (g *JoinGraph) FindRoutesForNewTables(
	newTableIDs []string,
	seenTableIDs []string,
	alreadyJoined map[TablePair]bool,
	dialect string,
	maxHops int,
	maxPairs int,
) []JoinRoute {
	if g == nil || len(newTableIDs) == 0 {
		return nil
	}
	if maxPairs <= 0 {
		maxPairs = DefaultMaxJoinPairsPerCall
	}

	newUnique := compactUniqueStrings(newTableIDs)
	others := make([]string, 0, len(seenTableIDs)+len(newUnique))
	seenSet := make(map[string]struct{}, len(seenTableIDs)+len(newUnique))
	for _, id := range seenTableIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seenSet[id]; ok {
			continue
		}
		seenSet[id] = struct{}{}
		others = append(others, id)
	}
	for _, id := range newUnique {
		if _, ok := seenSet[id]; ok {
			continue
		}
		seenSet[id] = struct{}{}
		others = append(others, id)
	}

	type pairCand struct {
		pair   TablePair
		fromID string
		toID   string
	}
	var cands []pairCand
	queued := make(map[TablePair]struct{})

	for _, fromID := range newUnique {
		for _, toID := range others {
			if fromID == toID {
				continue
			}
			pair := NewTablePair(fromID, toID)
			if alreadyJoined != nil && alreadyJoined[pair] {
				continue
			}
			if _, ok := queued[pair]; ok {
				continue
			}
			queued[pair] = struct{}{}
			cands = append(cands, pairCand{
				pair:   pair,
				fromID: fromID,
				toID:   toID,
			})
		}
	}

	routes := make([]JoinRoute, 0, maxPairs)
	for _, c := range cands {
		if len(routes) >= maxPairs {
			break
		}
		hops := g.FindJoinPath(c.fromID, c.toID, maxHops)
		if len(hops) == 0 {
			continue
		}
		fromName := g.tableNames[c.fromID]
		if fromName == "" {
			fromName = qualifyTableName(hops[0].FromSchema, hops[0].FromTable)
		}
		toName := g.tableNames[c.toID]
		if toName == "" {
			last := hops[len(hops)-1]
			toName = qualifyTableName(last.ToSchema, last.ToTable)
		}
		routes = append(routes, JoinRoute{
			Pair:      c.pair,
			FromTable: fromName,
			ToTable:   toName,
			Hops:      hops,
			Line:      FormatJoinRoute(fromName, toName, hops, dialect),
		})
	}
	return routes
}

// FormatJoinRoute 格式化两表间的多跳 Join 路线说明。
func FormatJoinRoute(fromName, toName string, hops []JoinHop, dialect string) string {
	if len(hops) == 0 {
		return ""
	}
	parts := make([]string, 0, len(hops))
	for _, h := range hops {
		parts = append(parts, FormatJoinHop(h, dialect))
	}
	return fmt.Sprintf("JOIN %s ↔ %s: %s", fromName, toName, strings.Join(parts, " → "))
}

// FormatJoinHop 格式化单跳等值连接条件；若类型一侧为字符串一侧为非字符串，自动追加显式类型转换。
func FormatJoinHop(hop JoinHop, dialect string) string {
	leftTable := qualifyTableName(hop.FromSchema, hop.FromTable)
	rightTable := qualifyTableName(hop.ToSchema, hop.ToTable)
	leftCol := leftTable + "." + hop.FromColumn
	rightCol := rightTable + "." + hop.ToColumn

	leftExpr := formatJoinOperand(leftCol, hop.FromDataType, hop.ToDataType, dialect)
	rightExpr := formatJoinOperand(rightCol, hop.ToDataType, hop.FromDataType, dialect)
	if hop.SourceType != types.OntologyFKSourceDeclared &&
		hop.SourceType != types.OntologyFKSourceManual &&
		!hop.Certified &&
		!hop.IsDataBacked {
		return fmt.Sprintf("%s = %s /* unverified */", leftExpr, rightExpr)
	}
	return fmt.Sprintf("%s = %s", leftExpr, rightExpr)
}

func formatJoinOperand(colExpr, selfType, otherType, dialect string) string {
	if selfType == "" || otherType == "" {
		return colExpr
	}
	if !isStringColumnType(selfType) && isStringColumnType(otherType) {
		castType := "TEXT"
		if strings.EqualFold(strings.TrimSpace(dialect), types.OntologyDialectMySQL) {
			castType = "CHAR"
		}
		return fmt.Sprintf("CAST(%s AS %s)", colExpr, castType)
	}
	return colExpr
}

func isStringColumnType(dataType string) bool {
	dt := strings.ToLower(strings.TrimSpace(dataType))
	if idx := strings.Index(dt, "("); idx >= 0 {
		dt = strings.TrimSpace(dt[:idx])
	}
	switch dt {
	case "varchar", "character varying", "char", "character", "bpchar",
		"text", "tinytext", "mediumtext", "longtext", "citext",
		"string", "nvarchar", "nchar", "clob":
		return true
	default:
		return strings.Contains(dt, "char") || strings.Contains(dt, "text")
	}
}

func edgePriority(sourceType string, isDataBacked, isDefaultJoin, certified bool) int {
	base := 0
	switch {
	case sourceType == types.OntologyFKSourceManual || certified:
		base = 3
	case sourceType == types.OntologyFKSourceDeclared:
		base = 2
	case isDataBacked:
		base = 1
	}
	if isDefaultJoin {
		return base + 4
	}
	return base
}

func qualifyTableName(schema, table string) string {
	schema = strings.TrimSpace(schema)
	table = strings.TrimSpace(table)
	if schema == "" {
		return table
	}
	if table == "" {
		return schema
	}
	return schema + "." + table
}

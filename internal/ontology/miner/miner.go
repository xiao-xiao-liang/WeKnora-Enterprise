package miner

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/ontology/compiler"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/types"
)

// 上传解析与挖掘输出安全上限常量。
const (
	MaxUploadBytes             = 2 * 1024 * 1024
	MaxHistoryQueries          = 500
	DefaultMaxFKCandidates     = 50
	DefaultMaxMetricCandidates = 50
)

// JoinVerifyFunc 定义可选的源库实数 Join 交集验证回调（与 connector.Connector.VerifyJoin 对齐）。
type JoinVerifyFunc func(
	ctx context.Context,
	leftSchema, leftTable, leftCol, rightSchema, rightTable, rightCol string,
) (bool, error)

// MineInput 封装一次历史 SQL 挖掘所需的方言、历史查询、物理目录与现有语义模型快照。
type MineInput struct {
	Dialect               sqlguard.Dialect
	DatabaseName          string
	Entries               []connector.QueryHistoryEntry
	Schemas               []*types.OntologySchema
	Tables                []*types.OntologyTable
	Columns               []*types.OntologyColumn
	DeclaredFKs           []*types.OntologyForeignKey
	ExistingSemanticFKs   []*types.OntologySemanticFK
	Terms                 []*types.OntologyTerm
	TableTerms            []*types.OntologyTableTerm
	TermFamilies          []*types.OntologyTermFamily
	ExistingSQLAttributes []*types.OntologySQLAttribute
	ChatModelID           string
	FastChatModelID       string
}

// MineConfig 封装历史 SQL 挖掘的可选依赖与候选数量上限。
type MineConfig struct {
	JoinVerifier        JoinVerifyFunc
	ChatLoader          compiler.ChatModelLoader
	MaxFKCandidates     int
	MaxMetricCandidates int
}

// MinedFKCandidate 表示从历史 JOIN 条件中挖掘出的一条候选语义外键。
type MinedFKCandidate struct {
	Fingerprint       string `json:"fingerprint"`
	SourceColumnID    string `json:"source_column_id"`
	SourceSchema      string `json:"source_schema"`
	SourceTable       string `json:"source_table"`
	SourceColumn      string `json:"source_column"`
	TargetColumnID    string `json:"target_column_id"`
	TargetSchema      string `json:"target_schema"`
	TargetTable       string `json:"target_table"`
	TargetColumn      string `json:"target_column"`
	IsDataBacked      bool   `json:"is_data_backed"`
	Verified          bool   `json:"verified"`
	Frequency         int    `json:"frequency"`
	SampleSQLRedacted string `json:"sample_sql_redacted"`
}

// MinedMetricCandidate 表示从历史聚合/衍生表达式中挖掘并通过护栏校验的一条候选标准指标。
type MinedMetricCandidate struct {
	Fingerprint       string `json:"fingerprint"`
	TermID            string `json:"term_id"`
	TermName          string `json:"term_name"`
	AnchorSchema      string `json:"anchor_schema"`
	AnchorTable       string `json:"anchor_table"`
	Name              string `json:"name"`
	Description       string `json:"description"`
	SQLExpression     string `json:"sql_expression"`
	ObservedAlias     string `json:"observed_alias,omitempty"`
	Frequency         int    `json:"frequency"`
	SampleSQLRedacted string `json:"sample_sql_redacted"`
	GuardrailPassed   bool   `json:"guardrail_passed"`
}

// MineResult 汇总一次历史 SQL 挖掘的解析统计与候选列表。
type MineResult struct {
	TotalQueries     int                    `json:"total_queries"`
	ParsedQueries    int                    `json:"parsed_queries"`
	SkippedQueries   int                    `json:"skipped_queries"`
	FKCandidates     []MinedFKCandidate     `json:"fk_candidates"`
	MetricCandidates []MinedMetricCandidate `json:"metric_candidates"`
}

type parsedHistoryItem struct {
	query       *sqlguard.ParsedQuery
	count       int
	redactedSQL string
}

type catalogIndex struct {
	dialect      sqlguard.Dialect
	defaultDB    string
	schemaByID   map[string]string
	tableByID    map[string]*types.OntologyTable
	colByID      map[string]*types.OntologyColumn
	colsByTable  map[string]map[string]*types.OntologyColumn
	tablesByKey  map[string]*types.OntologyTable
	tablesByName map[string][]*types.OntologyTable
	staticCat    *sqlguard.StaticCatalog
	piiPolicies  *sqlguard.StaticPIIPolicies
	familiesByID map[string]map[string]struct{} // tableID -> set of familyID
	primaryTerm  map[string]*types.OntologyTerm // tableID -> primary Term
}

func buildCatalogIndex(input MineInput) *catalogIndex {
	idx := &catalogIndex{
		dialect:      input.Dialect,
		defaultDB:    strings.ToLower(strings.TrimSpace(input.DatabaseName)),
		schemaByID:   make(map[string]string, len(input.Schemas)),
		tableByID:    make(map[string]*types.OntologyTable, len(input.Tables)),
		colByID:      make(map[string]*types.OntologyColumn, len(input.Columns)),
		colsByTable:  make(map[string]map[string]*types.OntologyColumn, len(input.Tables)),
		tablesByKey:  make(map[string]*types.OntologyTable, len(input.Tables)),
		tablesByName: make(map[string][]*types.OntologyTable, len(input.Tables)),
		staticCat:    sqlguard.NewStaticCatalog(),
		piiPolicies:  sqlguard.NewStaticPIIPolicies(),
		familiesByID: make(map[string]map[string]struct{}),
		primaryTerm:  make(map[string]*types.OntologyTerm),
	}

	for _, sc := range input.Schemas {
		if sc != nil {
			idx.schemaByID[sc.ID] = sc.Name
		}
	}

	colNamesByTable := make(map[string][]string, len(input.Tables))
	for _, tbl := range input.Tables {
		if tbl == nil {
			continue
		}
		idx.tableByID[tbl.ID] = tbl
		schemaLower := strings.ToLower(strings.TrimSpace(idx.schemaByID[tbl.SchemaID]))
		nameLower := strings.ToLower(strings.TrimSpace(tbl.Name))
		if nameLower != "" {
			idx.tablesByKey[schemaLower+"."+nameLower] = tbl
			idx.tablesByName[nameLower] = append(idx.tablesByName[nameLower], tbl)
		}
		idx.colsByTable[tbl.ID] = make(map[string]*types.OntologyColumn)
	}

	for _, col := range input.Columns {
		if col == nil {
			continue
		}
		idx.colByID[col.ID] = col
		tbl := idx.tableByID[col.TableID]
		if tbl == nil {
			continue
		}
		colLower := strings.ToLower(strings.TrimSpace(col.Name))
		if colLower != "" {
			idx.colsByTable[tbl.ID][colLower] = col
			colNamesByTable[tbl.ID] = append(colNamesByTable[tbl.ID], col.Name)
		}
		if strings.TrimSpace(col.PIIType) != "" || strings.TrimSpace(col.PIIPolicy) != "" {
			idx.piiPolicies.Add(idx.schemaByID[tbl.SchemaID], tbl.Name, col.Name, col.PIIType, col.PIIPolicy)
		}
	}

	for _, tbl := range input.Tables {
		if tbl == nil {
			continue
		}
		idx.staticCat.AddTable(idx.schemaByID[tbl.SchemaID], tbl.Name, colNamesByTable[tbl.ID])
	}

	termByID := make(map[string]*types.OntologyTerm, len(input.Terms))
	for _, term := range input.Terms {
		if term != nil {
			termByID[term.ID] = term
		}
	}

	// 建立 table -> term 集合与主术语映射
	tableTermIDs := make(map[string][]string)
	for _, tt := range input.TableTerms {
		if tt == nil {
			continue
		}
		term := termByID[tt.TermID]
		if term == nil {
			continue
		}
		tableTermIDs[tt.TableID] = append(tableTermIDs[tt.TableID], term.ID)
		cur := idx.primaryTerm[tt.TableID]
		if cur == nil || termBetterThan(term, cur) {
			idx.primaryTerm[tt.TableID] = term
		}
	}

	// 通过 TermFamilies + TableTerms 反查 table -> familyIDs
	familiesByTerm := make(map[string][]string)
	for _, fam := range input.TermFamilies {
		if fam == nil {
			continue
		}
		for _, termID := range fam.TermIDs {
			familiesByTerm[termID] = append(familiesByTerm[termID], fam.ID)
		}
	}
	for tableID, termIDs := range tableTermIDs {
		for _, tid := range termIDs {
			for _, famID := range familiesByTerm[tid] {
				set := idx.familiesByID[tableID]
				if set == nil {
					set = make(map[string]struct{})
					idx.familiesByID[tableID] = set
				}
				set[famID] = struct{}{}
			}
		}
	}

	return idx
}

func termBetterThan(cand, cur *types.OntologyTerm) bool {
	if cand.Certified != cur.Certified {
		return cand.Certified
	}
	candFallback := cand.GenerationStatus == types.OntologyTermStatusFallback
	curFallback := cur.GenerationStatus == types.OntologyTermStatusFallback
	if candFallback != curFallback {
		return !candFallback
	}
	if cand.Name != cur.Name {
		return cand.Name < cur.Name
	}
	return cand.ID < cur.ID
}

func (idx *catalogIndex) resolveTable(ref sqlguard.TableRef) *types.OntologyTable {
	if !ref.IsPhysical() {
		return nil
	}
	nameLower := strings.ToLower(strings.TrimSpace(ref.Name))
	if nameLower == "" {
		return nil
	}
	schemaLower := strings.ToLower(strings.TrimSpace(ref.Schema))
	if schemaLower != "" {
		if tbl, ok := idx.tablesByKey[schemaLower+"."+nameLower]; ok {
			return tbl
		}
		return nil
	}
	if idx.defaultDB != "" {
		if tbl, ok := idx.tablesByKey[idx.defaultDB+"."+nameLower]; ok {
			return tbl
		}
	}
	matches := idx.tablesByName[nameLower]
	if len(matches) == 1 {
		return matches[0]
	}
	return nil
}

func (idx *catalogIndex) resolveColumn(tbl *types.OntologyTable, colName string) *types.OntologyColumn {
	if tbl == nil {
		return nil
	}
	cols := idx.colsByTable[tbl.ID]
	if cols == nil {
		return nil
	}
	return cols[strings.ToLower(strings.TrimSpace(colName))]
}

func (idx *catalogIndex) shareTermFamily(tableIDA, tableIDB string) bool {
	famA := idx.familiesByID[tableIDA]
	famB := idx.familiesByID[tableIDB]
	if len(famA) == 0 || len(famB) == 0 {
		return false
	}
	for id := range famA {
		if _, ok := famB[id]; ok {
			return true
		}
	}
	return false
}

func (idx *catalogIndex) isPrimaryKeyColumn(tbl *types.OntologyTable, colName string) bool {
	if tbl == nil {
		return false
	}
	target := strings.ToLower(strings.TrimSpace(colName))
	for _, pk := range tbl.PK {
		if strings.ToLower(strings.TrimSpace(pk)) == target {
			return true
		}
	}
	return false
}

// buildScopeSources 建立当前作用域内限定名/别名到物理目录表的映射（排除 CTE 与派生表）。
func (idx *catalogIndex) buildScopeSources(scope *sqlguard.SelectScope) (map[string]*types.OntologyTable, []*types.OntologyTable) {
	byAlias := make(map[string]*types.OntologyTable)
	ambiguous := make(map[string]bool)
	var physical []*types.OntologyTable
	seenTable := make(map[string]struct{})

	register := func(alias string, tbl *types.OntologyTable) {
		key := strings.ToLower(strings.TrimSpace(alias))
		if key == "" {
			return
		}
		if prev, exists := byAlias[key]; exists && prev != tbl {
			ambiguous[key] = true
			delete(byAlias, key)
			return
		}
		if !ambiguous[key] {
			byAlias[key] = tbl
		}
	}

	for _, src := range scope.AllSources() {
		tbl := idx.resolveTable(src)
		if tbl == nil {
			continue
		}
		if _, ok := seenTable[tbl.ID]; !ok {
			seenTable[tbl.ID] = struct{}{}
			physical = append(physical, tbl)
		}
		register(src.EffectiveName(), tbl)
		if strings.TrimSpace(src.Alias) == "" {
			register(src.Name, tbl)
			if strings.TrimSpace(src.Schema) != "" {
				register(src.Schema+"."+src.Name, tbl)
			}
		}
	}
	return byAlias, physical
}

func (idx *catalogIndex) resolveScopeColumn(
	ref sqlguard.ColumnRef,
	byAlias map[string]*types.OntologyTable,
	physical []*types.OntologyTable,
) (*types.OntologyTable, *types.OntologyColumn) {
	colName := strings.TrimSpace(ref.Name)
	if colName == "" || ref.IsStar {
		return nil, nil
	}
	tblQualifier := strings.ToLower(strings.TrimSpace(ref.Table))
	if tblQualifier != "" {
		tbl := byAlias[tblQualifier]
		if tbl == nil {
			return nil, nil
		}
		col := idx.resolveColumn(tbl, colName)
		if col == nil {
			return nil, nil
		}
		return tbl, col
	}

	var hitTable *types.OntologyTable
	var hitCol *types.OntologyColumn
	for _, tbl := range physical {
		col := idx.resolveColumn(tbl, colName)
		if col == nil {
			continue
		}
		if hitCol != nil {
			return nil, nil // 同名列出现在多张表时存在歧义，保守跳过
		}
		hitTable = tbl
		hitCol = col
	}
	return hitTable, hitCol
}

// Mine 执行历史 SQL 解析、字面量脱敏、候选语义外键挖掘与候选标准指标挖掘。
func Mine(ctx context.Context, input MineInput, cfg MineConfig) (*MineResult, error) {
	dialect, err := sqlguard.NormalizeDialect(string(input.Dialect))
	if err != nil {
		return nil, err
	}
	input.Dialect = dialect

	if len(input.Entries) > MaxHistoryQueries {
		return nil, fmt.Errorf("too many query history entries (%d); maximum is %d", len(input.Entries), MaxHistoryQueries)
	}

	result := &MineResult{
		TotalQueries:     len(input.Entries),
		FKCandidates:     []MinedFKCandidate{},
		MetricCandidates: []MinedMetricCandidate{},
	}
	if len(input.Entries) == 0 {
		return result, nil
	}

	parsed := make([]parsedHistoryItem, 0, len(input.Entries))
	for _, entry := range input.Entries {
		sqlText := strings.TrimSpace(entry.SQL)
		if sqlText == "" {
			result.SkippedQueries++
			continue
		}
		check := sqlguard.CheckReadOnly(dialect, sqlText)
		if !check.Valid() || check.Query == nil {
			result.SkippedQueries++
			continue
		}
		count := entry.Count
		if count <= 0 {
			count = 1
		}
		parsed = append(parsed, parsedHistoryItem{
			query:       check.Query,
			count:       count,
			redactedSQL: RedactSQL(dialect, sqlText),
		})
	}
	result.ParsedQueries = len(parsed)
	if len(parsed) == 0 {
		return result, nil
	}

	idx := buildCatalogIndex(input)

	maxFKs := cfg.MaxFKCandidates
	if maxFKs <= 0 {
		maxFKs = DefaultMaxFKCandidates
	}
	result.FKCandidates = mineJoinCandidates(ctx, parsed, idx, input.DeclaredFKs, input.ExistingSemanticFKs, maxFKs, cfg.JoinVerifier)

	maxMetrics := cfg.MaxMetricCandidates
	if maxMetrics <= 0 {
		maxMetrics = DefaultMaxMetricCandidates
	}
	result.MetricCandidates = mineMetricCandidates(ctx, parsed, idx, input.ExistingSQLAttributes, input.ChatModelID, input.FastChatModelID, maxMetrics, cfg.ChatLoader)

	return result, nil
}

// ParseUploadedQueryHistory 解析用户上传的历史查询文本（支持 json/csv/sql），
// 并强制校验体积 <= 2MiB 与有效 SQL 条数 <= 500 条。
func ParseUploadedQueryHistory(format string, raw []byte) ([]connector.QueryHistoryEntry, error) {
	trimmed := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(trimmed)) == 0 {
		return nil, errors.New("uploaded query history content is empty")
	}
	if len(raw) > MaxUploadBytes {
		return nil, fmt.Errorf("uploaded query history exceeds maximum size of %d bytes", MaxUploadBytes)
	}

	normFmt := strings.ToLower(strings.TrimSpace(format))
	if normFmt == "" {
		first := bytes.TrimSpace(trimmed)[0]
		if first == '[' || first == '{' {
			normFmt = "json"
		} else {
			normFmt = "sql"
		}
	}

	var entries []connector.QueryHistoryEntry
	var err error
	switch normFmt {
	case "json":
		entries, err = parseJSONQueryHistory(trimmed)
	case "csv":
		entries, err = parseCSVQueryHistory(trimmed)
	case "sql":
		entries = parseSQLScriptQueryHistory(string(trimmed))
	default:
		return nil, fmt.Errorf("unsupported query history format %q; expected json, csv or sql", format)
	}
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.New("no valid SQL statements found in uploaded query history")
	}
	if len(entries) > MaxHistoryQueries {
		return nil, fmt.Errorf("uploaded query history contains %d statements; maximum allowed is %d", len(entries), MaxHistoryQueries)
	}
	return entries, nil
}

func parseJSONQueryHistory(raw []byte) ([]connector.QueryHistoryEntry, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("empty JSON query history")
	}
	// 支持字符串数组 ["SELECT ...", ...]
	var strList []string
	if err := json.Unmarshal(trimmed, &strList); err == nil {
		out := make([]connector.QueryHistoryEntry, 0, len(strList))
		for _, s := range strList {
			if q := strings.TrimSpace(s); q != "" {
				out = append(out, connector.QueryHistoryEntry{SQL: q, Count: 1})
			}
		}
		return out, nil
	}

	// 支持对象数组 [{"sql": "...", "count": 3}, ...]（兼容 query / calls 字段别名）
	type objEntry struct {
		SQL   string `json:"sql"`
		Query string `json:"query"`
		Count int    `json:"count"`
		Calls int    `json:"calls"`
	}
	var objList []objEntry
	if err := json.Unmarshal(trimmed, &objList); err != nil {
		return nil, fmt.Errorf("invalid JSON query history (expected array of strings or {sql,count} objects): %w", err)
	}
	out := make([]connector.QueryHistoryEntry, 0, len(objList))
	for _, item := range objList {
		q := strings.TrimSpace(item.SQL)
		if q == "" {
			q = strings.TrimSpace(item.Query)
		}
		if q == "" {
			continue
		}
		cnt := item.Count
		if cnt <= 0 {
			cnt = item.Calls
		}
		if cnt <= 0 {
			cnt = 1
		}
		out = append(out, connector.QueryHistoryEntry{SQL: q, Count: cnt})
	}
	return out, nil
}

func parseCSVQueryHistory(raw []byte) ([]connector.QueryHistoryEntry, error) {
	reader := csv.NewReader(bytes.NewReader(raw))
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read CSV header: %w", err)
	}

	sqlIdx := -1
	countIdx := -1
	for i, col := range header {
		norm := strings.ToLower(strings.TrimSpace(col))
		switch norm {
		case "sql", "query":
			if sqlIdx < 0 {
				sqlIdx = i
			}
		case "count", "calls", "frequency":
			if countIdx < 0 {
				countIdx = i
			}
		}
	}
	if sqlIdx < 0 {
		return nil, errors.New("CSV query history must contain a 'sql' column")
	}

	var out []connector.QueryHistoryEntry
	for {
		rec, readErr := reader.Read()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, fmt.Errorf("read CSV row: %w", readErr)
		}
		if sqlIdx >= len(rec) {
			continue
		}
		q := strings.TrimSpace(rec[sqlIdx])
		if q == "" {
			continue
		}
		cnt := 1
		if countIdx >= 0 && countIdx < len(rec) {
			if parsed, convErr := strconv.Atoi(strings.TrimSpace(rec[countIdx])); convErr == nil && parsed > 0 {
				cnt = parsed
			}
		}
		out = append(out, connector.QueryHistoryEntry{SQL: q, Count: cnt})
	}
	return out, nil
}

// parseSQLScriptQueryHistory 使用引号与注释感知的分号切分器拆分多条 SQL 语句。
func parseSQLScriptQueryHistory(src string) []connector.QueryHistoryEntry {
	var out []connector.QueryHistoryEntry
	n := len(src)
	start := 0
	for i := 0; i < n; {
		ch := src[i]
		switch {
		case ch == '-' && i+1 < n && src[i+1] == '-':
			nl := strings.IndexByte(src[i+2:], '\n')
			if nl < 0 {
				i = n
			} else {
				i += 2 + nl + 1
			}
		case ch == '#':
			nl := strings.IndexByte(src[i+1:], '\n')
			if nl < 0 {
				i = n
			} else {
				i += 1 + nl + 1
			}
		case ch == '/' && i+1 < n && src[i+1] == '*':
			end, closed := findBlockCommentEnd(sqlguard.DialectPostgres, src, i)
			if !closed {
				i = n
			} else {
				i = end
			}
		case ch == '\'':
			i = skipQuoted(src, i, '\'', true)
		case ch == '"':
			i = skipQuoted(src, i, '"', true)
		case ch == '`':
			i = skipQuoted(src, i, '`', false)
		case ch == '$':
			if tagEnd := matchDollarQuoteTag(src, i); tagEnd > i {
				tag := src[i : tagEnd+1]
				if closeIdx := strings.Index(src[tagEnd+1:], tag); closeIdx >= 0 {
					i = tagEnd + 1 + closeIdx + len(tag)
					continue
				}
				i = n
				continue
			}
			i++
		case ch == ';':
			stmt := strings.TrimSpace(src[start:i])
			if stmt != "" && !isCommentOnly(stmt) {
				out = append(out, connector.QueryHistoryEntry{SQL: stmt, Count: 1})
			}
			i++
			start = i
		default:
			i++
		}
	}
	if start < n {
		stmt := strings.TrimSpace(src[start:])
		if stmt != "" && !isCommentOnly(stmt) {
			out = append(out, connector.QueryHistoryEntry{SQL: stmt, Count: 1})
		}
	}
	return out
}

func isCommentOnly(stmt string) bool {
	return strings.TrimSpace(RedactSQL(sqlguard.DialectPostgres, stmt)) == ""
}

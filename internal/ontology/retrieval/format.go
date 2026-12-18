package retrieval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

const (
	// PurposeSQL 表示用于构造可执行 SQL 的检索模式。
	PurposeSQL = "sql"
	// PurposeInformation 表示仅咨询术语/指标/目录定义的问答模式。
	PurposeInformation = "information"

	// DefaultMaxTablesPerRetrieve 是单次 SQL 检索最多引入的新表数量上限。
	DefaultMaxTablesPerRetrieve = 6
	// DefaultMaxColumnsPerTable 是宽表列裁剪阈值。
	DefaultMaxColumnsPerTable = 25
	// DefaultMaxSampleValues 是单列最多展示的枚举样本数量。
	DefaultMaxSampleValues = 5
	// DefaultMaxObservationChars 是单次检索输出给模型的硬性字符预算上限（按 Unicode rune 计数）。
	DefaultMaxObservationChars = 8000

	maxDescriptionChars     = 160
	maxInfoDescriptionChars = 200
	maxDefinitionSQLChars   = 500
	maxFullInfoTerms        = 2

	minSiblingSharedCols    = 3
	minSiblingJaccard       = 0.5
	minSiblingContainment   = 0.8
	maxSiblingWidthRatio    = 2.0
	maxSiblingsPerTable     = 3
	maxSiblingListedColumns = 6
)

// ColumnDetail 描述物理列的完整画像与外键引用上下文。
type ColumnDetail struct {
	ColumnID             string   `json:"column_id"`
	Name                 string   `json:"name"`
	DataType             string   `json:"data_type"`
	OrdinalPosition      int      `json:"ordinal_position"`
	SampleValues         []string `json:"sample_values,omitempty"`
	SampleValuesEmpty    bool     `json:"sample_values_empty,omitempty"`
	Format               string   `json:"format,omitempty"`
	IsUnique             *bool    `json:"is_unique,omitempty"`
	DistinctRatio        *float64 `json:"distinct_ratio,omitempty"`
	IsNotUseful          bool     `json:"is_not_useful,omitempty"`
	Description          string   `json:"description,omitempty"`
	DescriptionCertified bool     `json:"description_certified,omitempty"`
	PIIType              string   `json:"pii_type,omitempty"`
	PIIPolicy            string   `json:"pii_policy,omitempty"`
	References           []string `json:"references,omitempty"`
}

// TableDetail 描述物理表及其列列表、主键、统计估算与所属同构表族信息。
type TableDetail struct {
	DatabaseID           string         `json:"database_id"`
	DatabaseName         string         `json:"database_name,omitempty"`
	Dialect              string         `json:"dialect,omitempty"`
	SchemaName           string         `json:"schema_name,omitempty"`
	TableID              string         `json:"table_id"`
	TableName            string         `json:"table_name"`
	TableType            string         `json:"table_type,omitempty"`
	PK                   []string       `json:"pk,omitempty"`
	IsJunctionTable      bool           `json:"is_junction_table,omitempty"`
	RowCountEst          int64          `json:"row_count_est,omitempty"`
	Description          string         `json:"description,omitempty"`
	DescriptionCertified bool           `json:"description_certified,omitempty"`
	Columns              []ColumnDetail `json:"columns,omitempty"`
	TermFamilyName       string         `json:"term_family_name,omitempty"`
	FamilySiblingNames   []string       `json:"family_sibling_names,omitempty"`
}

// TermAttributeDetail 描述业务术语挂载的列属性物理映射。
type TermAttributeDetail struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	SchemaName  string `json:"schema_name,omitempty"`
	TableName   string `json:"table_name"`
	ColumnName  string `json:"column_name"`
	Certified   bool   `json:"certified,omitempty"`
}

// TermDetail 描述 purpose=information 所需的业务概念完整定义。
type TermDetail struct {
	DatabaseID    string                `json:"database_id"`
	TermID        string                `json:"term_id"`
	Name          string                `json:"name"`
	DisplayName   string                `json:"display_name,omitempty"`
	Description   string                `json:"description,omitempty"`
	Synonyms      []string              `json:"synonyms,omitempty"`
	Certified     bool                  `json:"certified,omitempty"`
	TableNames    []string              `json:"table_names,omitempty"`
	Attributes    []TermAttributeDetail `json:"attributes,omitempty"`
	SQLAttributes []SQLAttributeMatch   `json:"sql_attributes,omitempty"`
}

// TableOverview 用于空查询概览展示的物理表摘要。
type TableOverview struct {
	DatabaseID  string `json:"database_id"`
	SchemaName  string `json:"schema_name,omitempty"`
	TableID     string `json:"table_id"`
	TableName   string `json:"table_name"`
	Description string `json:"description,omitempty"`
}

// TermOverview 用于空查询概览展示的业务术语摘要。
type TermOverview struct {
	DatabaseID  string   `json:"database_id"`
	TermID      string   `json:"term_id"`
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name,omitempty"`
	Description string   `json:"description,omitempty"`
	Synonyms    []string `json:"synonyms,omitempty"`
}

// CatalogOverview 汇总数据库内全部表与核心业务术语概览。
type CatalogOverview struct {
	Tables []TableOverview `json:"tables"`
	Terms  []TermOverview  `json:"terms"`
}

// SiblingInfo 描述同构表族或列结构高度重合的兄弟表对比信息。
type SiblingInfo struct {
	Pair        TablePair `json:"-"`
	Table       TableDetail
	SharedCount int
	OnlyHere    []string
	OnlyThere   []string
	Jaccard     float64
	SameFamily  bool
	FamilyName  string
	WarningLine string
}

// SQLFormatInput 封装 SQL 检索上下文渲染所需的全部输入与预算参数。
type SQLFormatInput struct {
	Query             string
	SearchResult      *SearchResult
	TableDetails      map[string]TableDetail
	SeenTables        map[string]TableDetail
	SiblingCandidates []TableDetail
	JoinRoutes        []JoinRoute
	MaxTables         int
	MaxColumns        int
	MaxSampleValues   int
	MaxChars          int
}

// SQLFormatOutput 描述 SQL 模式渲染文本及本次新落地展示的表/连接对/术语状态。
type SQLFormatOutput struct {
	Text              string      `json:"text"`
	ShownFullTableIDs []string    `json:"shown_full_table_ids"`
	ShownTableNames   []string    `json:"shown_table_names"`
	EmittedJoinPairs  []TablePair `json:"-"`
	UsedTerms         []string    `json:"used_terms"`
}

// InformationFormatInput 封装信息咨询模式渲染输入。
type InformationFormatInput struct {
	Query        string
	Kinds        []string
	SearchResult *SearchResult
	TermDetails  map[string]TermDetail
	TableDetails map[string]TableDetail
	Overview     *CatalogOverview
	MaxChars     int
}

// InformationFormatOutput 描述信息咨询模式渲染文本与引用术语。
type InformationFormatOutput struct {
	Text      string   `json:"text"`
	UsedTerms []string `json:"used_terms"`
}

// ExpansionStore 抽象一跳图扩展与信息咨询渲染所需的元数据读取能力。
type ExpansionStore interface {
	IsAvailable() bool
	LoadTableDetails(ctx context.Context, tenantID uint64, databaseIDs []string, tableIDs []string) (map[string]TableDetail, error)
	LoadDatabaseJoinGraphs(ctx context.Context, tenantID uint64, databaseIDs []string) (map[string]*JoinGraph, error)
	LoadTermDetails(ctx context.Context, tenantID uint64, databaseIDs []string, termIDs []string) (map[string]TermDetail, error)
	LoadCatalogOverview(ctx context.Context, tenantID uint64, databaseIDs []string) (*CatalogOverview, error)
}

// RetrieveRequest 描述一次完整的在线检索（混合召回 + 图扩展 + 紧凑渲染）请求。
type RetrieveRequest struct {
	TenantID         uint64
	DatabaseIDs      []string
	Query            string
	Kinds            []string
	Purpose          string
	ExtraQuotedTexts []string
	SeenTables       map[string]TableDetail
	AlreadyJoined    map[TablePair]bool
	MaxTables        int
	MaxColumns       int
	MaxChars         int
	MaxJoinHops      int
	MaxJoinPairs     int
}

// RetrieveResult 汇总完整检索结果、可喂给模型的紧凑文本以及需写回会话状态的表/路线。
type RetrieveResult struct {
	Purpose           string                 `json:"purpose"`
	Text              string                 `json:"text"`
	SearchResult      *SearchResult          `json:"search_result,omitempty"`
	TableDetails      map[string]TableDetail `json:"table_details,omitempty"`
	ShownFullTableIDs []string               `json:"shown_full_table_ids,omitempty"`
	ShownTableNames   []string               `json:"shown_table_names,omitempty"`
	JoinRoutes        []JoinRoute            `json:"join_routes,omitempty"`
	EmittedJoinPairs  []TablePair            `json:"-"`
	UsedTerms         []string               `json:"used_terms,omitempty"`
}

// Retriever 协调 Searcher 与 ExpansionStore 完成 P4.1+P4.2 在线检索主流程。
type Retriever struct {
	searcher *Searcher
	store    ExpansionStore
}

// NewRetriever 创建整合双路检索与图扩展渲染的检索协调器。
func NewRetriever(searcher *Searcher, store ExpansionStore) *Retriever {
	return &Retriever{
		searcher: searcher,
		store:    store,
	}
}

// Retrieve 根据 purpose（sql / information）执行检索、一跳图扩展、最短 Join 寻路与紧凑渲染。
func (r *Retriever) Retrieve(ctx context.Context, req RetrieveRequest) (*RetrieveResult, error) {
	if r == nil || r.searcher == nil {
		return nil, types.ErrOntologyUnavailable
	}
	if r.store == nil || !r.store.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if req.TenantID == 0 {
		return nil, errors.New("ontology retrieve: tenant_id is required")
	}

	purpose := strings.ToLower(strings.TrimSpace(req.Purpose))
	if purpose == "" {
		purpose = PurposeSQL
	}
	if purpose != PurposeSQL && purpose != PurposeInformation {
		return nil, fmt.Errorf("ontology retrieve: unsupported purpose %q", req.Purpose)
	}

	query := strings.TrimSpace(req.Query)
	dbIDs := compactUniqueStrings(req.DatabaseIDs)
	if len(dbIDs) == 0 {
		return &RetrieveResult{
			Purpose: purpose,
			Text:    "No database selected.",
		}, nil
	}

	if purpose == PurposeInformation {
		if query == "" {
			overview, err := r.store.LoadCatalogOverview(ctx, req.TenantID, dbIDs)
			if err != nil {
				return nil, fmt.Errorf("load catalog overview: %w", err)
			}
			out := FormatInformationContext(InformationFormatInput{
				Query:    "",
				Kinds:    req.Kinds,
				Overview: overview,
				MaxChars: req.MaxChars,
			})
			return &RetrieveResult{
				Purpose:   PurposeInformation,
				Text:      out.Text,
				UsedTerms: out.UsedTerms,
			}, nil
		}

		searchRes, err := r.searcher.Search(ctx, SearchRequest{
			TenantID:         req.TenantID,
			DatabaseIDs:      dbIDs,
			Query:            query,
			Kinds:            req.Kinds,
			ExtraQuotedTexts: req.ExtraQuotedTexts,
		})
		if err != nil {
			return nil, err
		}

		termIDs := make([]string, 0, len(searchRes.Terms))
		for _, tm := range searchRes.Terms {
			termIDs = append(termIDs, tm.TermID)
		}
		tableIDs := make([]string, 0, len(searchRes.Tables))
		for _, tbl := range searchRes.Tables {
			tableIDs = append(tableIDs, tbl.TableID)
		}

		termDetails, err := r.store.LoadTermDetails(ctx, req.TenantID, dbIDs, termIDs)
		if err != nil {
			return nil, fmt.Errorf("load term details: %w", err)
		}
		tableDetails, err := r.store.LoadTableDetails(ctx, req.TenantID, dbIDs, tableIDs)
		if err != nil {
			return nil, fmt.Errorf("load table details: %w", err)
		}
		out := FormatInformationContext(InformationFormatInput{
			Query:        query,
			Kinds:        req.Kinds,
			SearchResult: searchRes,
			TermDetails:  termDetails,
			TableDetails: tableDetails,
			MaxChars:     req.MaxChars,
		})
		return &RetrieveResult{
			Purpose:      PurposeInformation,
			Text:         out.Text,
			SearchResult: searchRes,
			TableDetails: tableDetails,
			UsedTerms:    out.UsedTerms,
		}, nil
	}

	// purpose == "sql"
	if query == "" {
		return &RetrieveResult{
			Purpose: PurposeSQL,
			Text:    "Error: query is empty. Say what you are looking for.",
		}, nil
	}

	searchRes, err := r.searcher.Search(ctx, SearchRequest{
		TenantID:         req.TenantID,
		DatabaseIDs:      dbIDs,
		Query:            query,
		Kinds:            req.Kinds,
		ExtraQuotedTexts: req.ExtraQuotedTexts,
	})
	if err != nil {
		return nil, err
	}

	maxTables := req.MaxTables
	if maxTables <= 0 {
		maxTables = DefaultMaxTablesPerRetrieve
	}

	// 对未见表按命中先后截断至 maxTables 之前先拉取详情，避免无效宽查询。
	newTableIDs := make([]string, 0, maxTables)
	seenTables := req.SeenTables
	for _, tm := range searchRes.Tables {
		if seenTables != nil {
			if _, seen := seenTables[tm.TableID]; seen {
				continue
			}
		}
		newTableIDs = append(newTableIDs, tm.TableID)
	}
	loadIDs := newTableIDs
	if len(loadIDs) > maxTables {
		loadIDs = loadIDs[:maxTables]
	}

	tableDetails, err := r.store.LoadTableDetails(ctx, req.TenantID, dbIDs, loadIDs)
	if err != nil {
		return nil, fmt.Errorf("load table details: %w", err)
	}

	graphs, err := r.store.LoadDatabaseJoinGraphs(ctx, req.TenantID, dbIDs)
	if err != nil {
		return nil, fmt.Errorf("load database join graphs: %w", err)
	}

	// 按库分别计算新表到已见表及其他新表的最短 Join 路线（严禁跨库连线）
	var joinRoutes []JoinRoute
	newByDB := make(map[string][]string)
	for _, tid := range loadIDs {
		td, ok := tableDetails[tid]
		if !ok {
			continue
		}
		newByDB[td.DatabaseID] = append(newByDB[td.DatabaseID], tid)
	}
	seenByDB := make(map[string][]string)
	for tid, td := range seenTables {
		seenByDB[td.DatabaseID] = append(seenByDB[td.DatabaseID], tid)
	}
	for _, dbID := range dbIDs {
		newInDB := newByDB[dbID]
		if len(newInDB) == 0 {
			continue
		}
		g := graphs[dbID]
		if g == nil {
			continue
		}
		dialect := ""
		for _, tid := range newInDB {
			if td, ok := tableDetails[tid]; ok && td.Dialect != "" {
				dialect = td.Dialect
				break
			}
		}
		routes := g.FindRoutesForNewTables(
			newInDB,
			seenByDB[dbID],
			req.AlreadyJoined,
			dialect,
			req.MaxJoinHops,
			req.MaxJoinPairs,
		)
		joinRoutes = append(joinRoutes, routes...)
	}

	siblingCandidates := make([]TableDetail, 0, len(tableDetails)+len(seenTables))
	for _, td := range tableDetails {
		siblingCandidates = append(siblingCandidates, td)
	}
	for _, td := range seenTables {
		siblingCandidates = append(siblingCandidates, td)
	}

	out := FormatSQLContext(SQLFormatInput{
		Query:             query,
		SearchResult:      searchRes,
		TableDetails:      tableDetails,
		SeenTables:        seenTables,
		SiblingCandidates: siblingCandidates,
		JoinRoutes:        joinRoutes,
		MaxTables:         req.MaxTables,
		MaxColumns:        req.MaxColumns,
		MaxChars:          req.MaxChars,
	})

	return &RetrieveResult{
		Purpose:           PurposeSQL,
		Text:              out.Text,
		SearchResult:      searchRes,
		TableDetails:      tableDetails,
		ShownFullTableIDs: out.ShownFullTableIDs,
		ShownTableNames:   out.ShownTableNames,
		JoinRoutes:        joinRoutes,
		EmittedJoinPairs:  out.EmittedJoinPairs,
		UsedTerms:         out.UsedTerms,
	}, nil
}

// FindSiblingTables 识别同库内同构表族或列结构高度重合的兄弟表（最多 3 个）。
func FindSiblingTables(target TableDetail, candidates []TableDetail) []SiblingInfo {
	targetCols := activeColumnNameMap(target)
	familySiblings := make(map[string]struct{}, len(target.FamilySiblingNames))
	for _, name := range target.FamilySiblingNames {
		if trimmed := strings.ToLower(strings.TrimSpace(name)); trimmed != "" {
			familySiblings[trimmed] = struct{}{}
		}
	}

	var found []SiblingInfo
	for _, other := range candidates {
		if other.TableID == "" || other.TableID == target.TableID {
			continue
		}
		if target.DatabaseID != "" && other.DatabaseID != "" && other.DatabaseID != target.DatabaseID {
			continue
		}
		otherCols := activeColumnNameMap(other)

		shared := 0
		for k := range targetCols {
			if _, ok := otherCols[k]; ok {
				shared++
			}
		}
		unionCount := len(targetCols) + len(otherCols) - shared
		jaccard := 0.0
		if unionCount > 0 {
			jaccard = float64(shared) / float64(unionCount)
		}

		sameFamily := false
		if target.TermFamilyName != "" && other.TermFamilyName == target.TermFamilyName {
			sameFamily = true
		}
		otherQual := strings.ToLower(qualifyTableName(other.SchemaName, other.TableName))
		if _, ok := familySiblings[otherQual]; ok {
			sameFamily = true
		} else if _, ok := familySiblings[strings.ToLower(other.TableName)]; ok {
			sameFamily = true
		}

		if !sameFamily {
			if shared < minSiblingSharedCols {
				continue
			}
			narrow, wide := len(targetCols), len(otherCols)
			if narrow > wide {
				narrow, wide = wide, narrow
			}
			contained := narrow > 0 &&
				float64(shared)/float64(narrow) >= minSiblingContainment &&
				float64(wide) <= maxSiblingWidthRatio*float64(narrow)
			if jaccard < minSiblingJaccard && !contained {
				continue
			}
		}

		var onlyHere []string
		for _, c := range target.Columns {
			if c.IsNotUseful {
				continue
			}
			if _, ok := otherCols[strings.ToLower(c.Name)]; !ok {
				onlyHere = append(onlyHere, c.Name)
			}
		}
		var onlyThere []string
		for _, c := range other.Columns {
			if c.IsNotUseful {
				continue
			}
			if _, ok := targetCols[strings.ToLower(c.Name)]; !ok {
				onlyThere = append(onlyThere, c.Name)
			}
		}

		pair := NewTablePair(target.TableID, other.TableID)
		line := formatSiblingLine(target, other, shared, onlyHere, onlyThere, sameFamily, target.TermFamilyName)
		found = append(found, SiblingInfo{
			Pair:        pair,
			Table:       other,
			SharedCount: shared,
			OnlyHere:    onlyHere,
			OnlyThere:   onlyThere,
			Jaccard:     jaccard,
			SameFamily:  sameFamily,
			FamilyName:  target.TermFamilyName,
			WarningLine: line,
		})
	}

	sort.Slice(found, func(i, j int) bool {
		if found[i].SameFamily != found[j].SameFamily {
			return found[i].SameFamily
		}
		if found[i].Jaccard != found[j].Jaccard {
			return found[i].Jaccard > found[j].Jaccard
		}
		return qualifyTableName(found[i].Table.SchemaName, found[i].Table.TableName) <
			qualifyTableName(found[j].Table.SchemaName, found[j].Table.TableName)
	})
	if len(found) > maxSiblingsPerTable {
		found = found[:maxSiblingsPerTable]
	}
	return found
}

func activeColumnNameMap(tbl TableDetail) map[string]string {
	out := make(map[string]string, len(tbl.Columns))
	for _, c := range tbl.Columns {
		if c.IsNotUseful || strings.TrimSpace(c.Name) == "" {
			continue
		}
		out[strings.ToLower(c.Name)] = c.Name
	}
	return out
}

func formatSiblingLine(
	t1, t2 TableDetail,
	shared int,
	only1, only2 []string,
	sameFamily bool,
	familyName string,
) string {
	n1 := formatTableWithRows(t1)
	n2 := formatTableWithRows(t2)
	prefix := fmt.Sprintf("SIMILAR %s ~ %s", n1, n2)
	if sameFamily && familyName != "" {
		prefix += fmt.Sprintf(" (family: %s)", familyName)
	}
	return fmt.Sprintf("%s: %d shared columns; %s; %s",
		prefix,
		shared,
		formatOnlyColumns(qualifyTableName(t1.SchemaName, t1.TableName), only1),
		formatOnlyColumns(qualifyTableName(t2.SchemaName, t2.TableName), only2),
	)
}

func formatTableWithRows(t TableDetail) string {
	q := qualifyTableName(t.SchemaName, t.TableName)
	if t.RowCountEst > 0 {
		return fmt.Sprintf("%s (~%d rows)", q, t.RowCountEst)
	}
	return q
}

func formatOnlyColumns(tableName string, cols []string) string {
	if len(cols) == 0 {
		return tableName + " has no columns of its own"
	}
	shown := cols
	tail := ""
	if len(cols) > maxSiblingListedColumns {
		shown = cols[:maxSiblingListedColumns]
		tail = fmt.Sprintf(" and %d more", len(cols)-maxSiblingListedColumns)
	}
	return fmt.Sprintf("only %s has %s%s", tableName, strings.Join(shown, ", "), tail)
}

// FormatSQLContext 按 auto-ontology 紧凑渲染规则格式化 SQL 模式上下文，
// 执行列裁剪、is_not_useful 过滤、6 表上限及 8000 字符硬截断。
func FormatSQLContext(input SQLFormatInput) SQLFormatOutput {
	maxTables := input.MaxTables
	if maxTables <= 0 {
		maxTables = DefaultMaxTablesPerRetrieve
	}
	maxColumns := input.MaxColumns
	if maxColumns <= 0 {
		maxColumns = DefaultMaxColumnsPerTable
	}
	maxSamples := input.MaxSampleValues
	if maxSamples <= 0 {
		maxSamples = DefaultMaxSampleValues
	}
	maxChars := input.MaxChars
	if maxChars <= 0 {
		maxChars = DefaultMaxObservationChars
	}

	res := input.SearchResult
	if res == nil {
		res = &SearchResult{}
	}

	// 构建每张表的命中列及列属性补充说明
	matchedByTable := make(map[string]map[string]ColumnMatch)
	for _, tm := range res.Tables {
		colsMap := make(map[string]ColumnMatch, len(tm.MatchedColumns))
		for _, cm := range tm.MatchedColumns {
			colsMap[strings.ToLower(cm.ColumnName)] = cm
		}
		matchedByTable[tm.TableID] = colsMap
	}

	usedTerms := collectUsedTerms(res)

	var newTables []TableDetail
	var revisitedTables []TableDetail
	var pastLimitNames []string

	for _, tm := range res.Tables {
		if _, seen := input.SeenTables[tm.TableID]; seen {
			if len(tm.MatchedColumns) > 0 {
				td := input.SeenTables[tm.TableID]
				if td.TableID == "" {
					td = tableDetailFromMatch(tm)
				}
				revisitedTables = append(revisitedTables, td)
			}
			continue
		}

		td, ok := input.TableDetails[tm.TableID]
		if !ok {
			td = tableDetailFromMatch(tm)
		}
		td = filterUsefulColumns(td)

		if len(newTables) < maxTables {
			newTables = append(newTables, td)
		} else {
			pastLimitNames = append(pastLimitNames, qualifyTableName(td.SchemaName, td.TableName))
		}
	}

	// 准备 blocks，按重要性排序：认证指标 -> 新表 -> Join 路径 -> 同构兄弟表 -> 非认证指标 -> 已见表命中列
	var certifiedDefs []string
	var uncertifiedDefs []string
	defNames := make(map[string]string)
	for _, sa := range res.SQLAttributes {
		block := formatSQLDefinitionBlock(sa)
		defNames[block] = "ATTRIBUTE " + sa.Name
		if sa.Certified {
			certifiedDefs = append(certifiedDefs, block)
		} else {
			uncertifiedDefs = append(uncertifiedDefs, block)
		}
	}

	type blockEntry struct {
		text      string
		short     string
		name      string
		quiet     bool
		tableID   string
		tableName string
		joinPair  *TablePair
	}

	var entries []blockEntry
	for _, block := range certifiedDefs {
		entries = append(entries, blockEntry{text: block, name: defNames[block]})
	}

	newBlockIndex := make(map[string]string, len(newTables))
	for _, td := range newTables {
		matched := matchedByTable[td.TableID]
		full := renderFullTableBlock(td, matched, maxColumns, maxSamples)
		short := renderShortTableBlock(td, matched)
		qName := qualifyTableName(td.SchemaName, td.TableName)
		newBlockIndex[td.TableID] = full
		entries = append(entries, blockEntry{
			text:      full,
			short:     short,
			name:      qName,
			tableID:   td.TableID,
			tableName: qName,
		})
	}

	for _, route := range input.JoinRoutes {
		if strings.TrimSpace(route.Line) == "" {
			continue
		}
		pairCopy := route.Pair
		entries = append(entries, blockEntry{
			text:     route.Line,
			joinPair: &pairCopy,
		})
	}

	// 兄弟表提示（对新表与本次复访的已见表）
	emittedSibling := make(map[TablePair]struct{})
	if len(input.SiblingCandidates) > 0 {
		checkTables := append([]TableDetail(nil), newTables...)
		checkTables = append(checkTables, revisitedTables...)
		for _, tbl := range checkTables {
			for _, sib := range FindSiblingTables(tbl, input.SiblingCandidates) {
				if _, exists := emittedSibling[sib.Pair]; exists {
					continue
				}
				emittedSibling[sib.Pair] = struct{}{}
				entries = append(entries, blockEntry{text: sib.WarningLine})
			}
		}
	}

	for _, block := range uncertifiedDefs {
		entries = append(entries, blockEntry{text: block, name: defNames[block]})
	}

	for _, td := range revisitedTables {
		matched := matchedByTable[td.TableID]
		if len(matched) == 0 {
			continue
		}
		block := renderRevisitedTableBlock(td, matched, maxSamples)
		entries = append(entries, blockEntry{
			text:  block,
			quiet: true,
		})
	}

	if len(entries) == 0 && len(pastLimitNames) == 0 {
		return SQLFormatOutput{
			Text: fmt.Sprintf("No matches for %q. Try other words, an exact column or table name, or a broader query.", input.Query),
		}
	}

	// 按 8000 rune 上限打包：超限时先试 shortTableBlock，仍超限则移入 ALSO FOUND。
	type keptItem struct {
		entry blockEntry
		shown string
	}
	var kept []keptItem
	seenBlock := make(map[string]struct{})
	usedRunes := 0
	missed := append([]string(nil), pastLimitNames...)
	unnamedMissed := 0

	recordMiss := func(e blockEntry) {
		if e.quiet {
			return
		}
		if e.name != "" {
			missed = append(missed, e.name)
		} else {
			unnamedMissed++
		}
	}

	for _, e := range entries {
		if _, dup := seenBlock[e.text]; dup {
			continue
		}
		seenBlock[e.text] = struct{}{}

		shown := e.text
		sepCost := 0
		if len(kept) > 0 {
			sepCost = 2
		}
		if usedRunes+sepCost+utf8.RuneCountInString(shown) > maxChars {
			if e.short != "" && usedRunes+sepCost+utf8.RuneCountInString(e.short) <= maxChars {
				shown = e.short
			} else {
				recordMiss(e)
				continue
			}
		}
		kept = append(kept, keptItem{entry: e, shown: shown})
		usedRunes += sepCost + utf8.RuneCountInString(shown)
	}

	for len(kept) > 0 {
		note := buildMissedLine(missed, unnamedMissed)
		if note == "" {
			break
		}
		noteCost := 2 + utf8.RuneCountInString(note)
		if usedRunes+noteCost <= maxChars {
			break
		}
		last := kept[len(kept)-1]
		kept = kept[:len(kept)-1]
		sepCost := 0
		if len(kept) > 0 {
			sepCost = 2
		}
		usedRunes -= sepCost + utf8.RuneCountInString(last.shown)
		recordMiss(last.entry)
	}

	parts := make([]string, 0, len(kept)+1)
	var shownFullIDs []string
	var shownNames []string
	var emittedPairs []TablePair

	for _, item := range kept {
		parts = append(parts, item.shown)
		if item.entry.tableID != "" && item.shown == newBlockIndex[item.entry.tableID] {
			shownFullIDs = append(shownFullIDs, item.entry.tableID)
			shownNames = append(shownNames, item.entry.tableName)
		}
		if item.entry.joinPair != nil {
			emittedPairs = append(emittedPairs, *item.entry.joinPair)
		}
	}

	if note := truncateNoteByRunes(buildMissedLine(missed, unnamedMissed), maxChars); note != "" {
		if len(parts) > 0 {
			avail := maxChars - usedRunes - 2
			if avail > 0 {
				parts = append(parts, truncateNoteByRunes(note, avail))
			}
		} else {
			parts = append(parts, note)
		}
	}

	text := strings.Join(parts, "\n\n")
	if utf8.RuneCountInString(text) > maxChars {
		text = clipRunes(text, maxChars)
	}

	return SQLFormatOutput{
		Text:              text,
		ShownFullTableIDs: shownFullIDs,
		ShownTableNames:   shownNames,
		EmittedJoinPairs:  emittedPairs,
		UsedTerms:         usedTerms,
	}
}

func renderFullTableBlock(
	tbl TableDetail,
	matched map[string]ColumnMatch,
	maxColumns int,
	maxSamples int,
) string {
	header := "TABLE " + qualifyTableName(tbl.SchemaName, tbl.TableName)
	if tbl.Description != "" {
		header += " — " + formatDescribedText(tbl.Description, tbl.DescriptionCertified, maxDescriptionChars)
	}
	if tbl.IsJunctionTable {
		header += " [junction table]"
	}

	pkMark := singlePKMark(tbl.PK)
	chosen, hidden := selectShownColumns(tbl.Columns, tbl.PK, matched, maxColumns)
	lines := make([]string, 0, len(chosen)+2)
	lines = append(lines, header)
	for _, col := range chosen {
		cm, isMatched := matched[strings.ToLower(col.Name)]
		lines = append(lines, formatColumnLine(col, pkMark, isMatched, cm, maxSamples))
	}
	if hidden > 0 {
		lines = append(lines, fmt.Sprintf("  … %d more columns not shown; retrieve with a narrower query to see them", hidden))
	}
	return strings.Join(lines, "\n")
}

func renderShortTableBlock(tbl TableDetail, matched map[string]ColumnMatch) string {
	header := "TABLE " + qualifyTableName(tbl.SchemaName, tbl.TableName)
	if tbl.Description != "" {
		header += " — " + formatDescribedText(tbl.Description, tbl.DescriptionCertified, maxDescriptionChars)
	}
	header += " (shortened to fit)"

	pkSet := make(map[string]struct{}, len(tbl.PK))
	for _, k := range tbl.PK {
		pkSet[strings.ToLower(k)] = struct{}{}
	}
	pkMark := singlePKMark(tbl.PK)

	lines := []string{header}
	keptCount := 0
	for _, col := range tbl.Columns {
		lower := strings.ToLower(col.Name)
		_, isMatched := matched[lower]
		_, isPK := pkSet[lower]
		hasFK := len(col.References) > 0
		if !isMatched && !isPK && !hasFK {
			continue
		}
		keptCount++
		line := formatColumnHead(col, pkMark)
		if isMatched {
			line += " ← matches the query"
		}
		if hasFK {
			line += " — references " + strings.Join(col.References, ", ")
		}
		if col.SampleValuesEmpty && strings.TrimSpace(col.PIIPolicy) != types.OntologyPIIPolicyBlock {
			line += " — no values when profiled at compile time; prefer another column unless the question needs this one"
		}
		lines = append(lines, line)
	}
	if hidden := len(tbl.Columns) - keptCount; hidden > 0 {
		lines = append(lines, fmt.Sprintf("  … %d more columns not shown; retrieve %s to see all of them",
			hidden, qualifyTableName(tbl.SchemaName, tbl.TableName)))
	}
	return strings.Join(lines, "\n")
}

func renderRevisitedTableBlock(tbl TableDetail, matched map[string]ColumnMatch, maxSamples int) string {
	header := "TABLE " + qualifyTableName(tbl.SchemaName, tbl.TableName)
	if tbl.Description != "" {
		header += " — " + formatDescribedText(tbl.Description, tbl.DescriptionCertified, maxDescriptionChars)
	}
	header += " (shown earlier; matched columns only)"

	pkMark := singlePKMark(tbl.PK)
	lines := []string{header}
	for _, col := range tbl.Columns {
		if col.IsNotUseful {
			continue
		}
		cm, ok := matched[strings.ToLower(col.Name)]
		if !ok {
			continue
		}
		lines = append(lines, formatColumnLine(col, pkMark, true, cm, maxSamples))
	}
	return strings.Join(lines, "\n")
}

// selectShownColumns 按优先级挑选最多 maxColumns 列：
// 命中列(0) > 主键列(1) > 外键列(2) > 有描述列(3) > 其他列(4)，同级保持 OrdinalPosition 顺序。
func selectShownColumns(
	columns []ColumnDetail,
	pk []string,
	matched map[string]ColumnMatch,
	maxColumns int,
) ([]ColumnDetail, int) {
	if maxColumns <= 0 {
		maxColumns = DefaultMaxColumnsPerTable
	}
	if len(columns) <= maxColumns {
		return columns, 0
	}

	pkSet := make(map[string]struct{}, len(pk))
	for _, k := range pk {
		pkSet[strings.ToLower(strings.TrimSpace(k))] = struct{}{}
	}

	priorityOf := func(c ColumnDetail) int {
		lower := strings.ToLower(c.Name)
		if _, ok := matched[lower]; ok {
			return 0
		}
		if _, ok := pkSet[lower]; ok {
			return 1
		}
		if len(c.References) > 0 {
			return 2
		}
		if strings.TrimSpace(c.Description) != "" {
			return 3
		}
		return 4
	}

	type indexedCol struct {
		idx      int
		priority int
		col      ColumnDetail
	}
	ranked := make([]indexedCol, len(columns))
	for i, c := range columns {
		ranked[i] = indexedCol{
			idx:      i,
			priority: priorityOf(c),
			col:      c,
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].priority != ranked[j].priority {
			return ranked[i].priority < ranked[j].priority
		}
		if ranked[i].col.OrdinalPosition != ranked[j].col.OrdinalPosition {
			return ranked[i].col.OrdinalPosition < ranked[j].col.OrdinalPosition
		}
		return ranked[i].idx < ranked[j].idx
	})

	chosen := ranked[:maxColumns]
	sort.Slice(chosen, func(i, j int) bool {
		return chosen[i].idx < chosen[j].idx
	})
	out := make([]ColumnDetail, len(chosen))
	for i, item := range chosen {
		out[i] = item.col
	}
	return out, len(columns) - len(out)
}

func singlePKMark(pk []string) string {
	if len(pk) == 1 {
		return strings.ToLower(strings.TrimSpace(pk[0]))
	}
	return ""
}

func formatColumnHead(col ColumnDetail, singlePKLower string) string {
	head := "  " + col.Name
	if strings.TrimSpace(col.DataType) != "" {
		head += " " + strings.TrimSpace(col.DataType)
	}
	if singlePKLower != "" && strings.ToLower(col.Name) == singlePKLower {
		head += " PRIMARY KEY"
	}
	if piiTag := formatColumnPIITag(col.PIIType, col.PIIPolicy); piiTag != "" {
		head += " " + piiTag
	}
	return head
}

func formatColumnPIITag(piiType, piiPolicy string) string {
	kind := strings.ToLower(strings.TrimSpace(piiType))
	policy := strings.ToLower(strings.TrimSpace(piiPolicy))
	if policy == "" && kind != "" {
		policy = types.DefaultPIIPolicyForType(kind)
	}
	if policy != types.OntologyPIIPolicyMask && policy != types.OntologyPIIPolicyBlock {
		return ""
	}
	if kind == "" {
		kind = types.OntologyPIITypeCustom
	}
	return fmt.Sprintf("[PII:%s policy=%s]", kind, policy)
}

func formatColumnLine(
	col ColumnDetail,
	singlePKLower string,
	isMatched bool,
	matchedMeta ColumnMatch,
	maxSamples int,
) string {
	var b strings.Builder
	b.WriteString(formatColumnHead(col, singlePKLower))
	if isMatched {
		b.WriteString(" ← matches the query")
	}

	effPolicy := strings.ToLower(strings.TrimSpace(col.PIIPolicy))
	if effPolicy == "" && strings.TrimSpace(col.PIIType) != "" {
		effPolicy = types.DefaultPIIPolicyForType(strings.TrimSpace(col.PIIType))
	}

	var details []string
	if col.SampleValuesEmpty && effPolicy != types.OntologyPIIPolicyBlock {
		details = append(details, "no values when profiled at compile time; prefer another column unless the question needs this one")
	}

	desc := strings.TrimSpace(col.Description)
	descCert := col.DescriptionCertified
	if desc == "" && matchedMeta.AttributeDescription != "" {
		desc = strings.TrimSpace(matchedMeta.AttributeDescription)
		descCert = matchedMeta.Certified
	}
	if desc != "" {
		details = append(details, formatDescribedText(desc, descCert, maxDescriptionChars))
	}

	if effPolicy != types.OntologyPIIPolicyBlock && len(col.SampleValues) > 0 {
		samples := col.SampleValues
		if len(samples) > maxSamples {
			samples = samples[:maxSamples]
		}
		quoted := make([]string, len(samples))
		for i, v := range samples {
			quoted[i] = strconv.Quote(v)
		}
		details = append(details, "values: "+strings.Join(quoted, ", "))
	}

	if strings.TrimSpace(col.Format) != "" {
		details = append(details, "format: "+strings.TrimSpace(col.Format))
	}
	if len(col.References) > 0 {
		details = append(details, "references "+strings.Join(col.References, ", "))
	}
	if len(details) > 0 {
		b.WriteString(" — ")
		b.WriteString(strings.Join(details, "; "))
	}
	return b.String()
}

func formatSQLDefinitionBlock(sa SQLAttributeMatch) string {
	line := "ATTRIBUTE " + sa.Name
	if strings.TrimSpace(sa.TermName) != "" {
		line += fmt.Sprintf(" (of %s)", sa.TermName)
	}
	detail := formatDescribedText(sa.Description, sa.Certified, maxDescriptionChars)
	if detail != "" {
		line += " — " + detail
	}
	if strings.TrimSpace(sa.SQLExpression) != "" {
		line += "\n  SQL: " + clipText(sa.SQLExpression, maxDefinitionSQLChars)
	}
	return line
}

func filterUsefulColumns(td TableDetail) TableDetail {
	filtered := make([]ColumnDetail, 0, len(td.Columns))
	for _, c := range td.Columns {
		if !c.IsNotUseful {
			filtered = append(filtered, c)
		}
	}
	td.Columns = filtered
	return td
}

func tableDetailFromMatch(tm TableMatch) TableDetail {
	cols := make([]ColumnDetail, 0, len(tm.MatchedColumns))
	for _, cm := range tm.MatchedColumns {
		if cm.IsNotUseful {
			continue
		}
		cols = append(cols, ColumnDetail{
			ColumnID:             cm.ColumnID,
			Name:                 cm.ColumnName,
			DataType:             cm.DataType,
			Format:               cm.Format,
			IsNotUseful:          cm.IsNotUseful,
			Description:          firstNonEmpty(cm.Description, cm.AttributeDescription),
			DescriptionCertified: cm.DescriptionCertified || cm.Certified,
		})
	}
	return TableDetail{
		DatabaseID:           tm.DatabaseID,
		SchemaName:           tm.SchemaName,
		TableID:              tm.TableID,
		TableName:            tm.TableName,
		TableType:            tm.TableType,
		PK:                   append([]string(nil), tm.PK...),
		IsJunctionTable:      tm.IsJunctionTable,
		RowCountEst:          tm.RowCountEst,
		Description:          tm.Description,
		DescriptionCertified: tm.DescriptionCertified,
		Columns:              cols,
	}
}

func collectUsedTerms(res *SearchResult) []string {
	if res == nil {
		return nil
	}
	var out []string
	seen := make(map[string]struct{})
	add := func(name string) {
		n := strings.TrimSpace(name)
		if n == "" {
			return
		}
		if _, ok := seen[n]; ok {
			return
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	for _, tm := range res.Terms {
		add(tm.Name)
	}
	for _, sa := range res.SQLAttributes {
		add(sa.TermName)
	}
	return out
}

func buildMissedLine(missed []string, unnamed int) string {
	uniq := compactUniqueStrings(missed)
	if len(uniq) > 0 {
		line := "ALSO FOUND, not shown for space — retrieve one by name to see it: " + strings.Join(uniq, ", ")
		if unnamed > 0 {
			line += fmt.Sprintf("; and %d join or similar lines", unnamed)
		}
		return line
	}
	if unnamed > 0 {
		return fmt.Sprintf("… %d join or similar lines not shown; narrow the query to see them", unnamed)
	}
	return ""
}

func truncateNoteByRunes(note string, limit int) string {
	if note == "" || limit <= 0 {
		return ""
	}
	if utf8.RuneCountInString(note) <= limit {
		return note
	}
	if limit == 1 {
		return "…"
	}
	runes := []rune(note)
	kept := string(runes[:limit-1])
	if idx := strings.LastIndex(kept, ", "); idx > 0 {
		kept = kept[:idx]
	}
	return strings.TrimSpace(kept) + "…"
}

// FormatInformationContext 按 purpose="information" 渲染术语定义、同义词、物理表/列映射与指标公式；
// 空 query 时列出全部物理表与核心业务术语概览。
func FormatInformationContext(input InformationFormatInput) InformationFormatOutput {
	maxChars := input.MaxChars
	if maxChars <= 0 {
		maxChars = DefaultMaxObservationChars
	}
	query := strings.TrimSpace(input.Query)
	if query == "" {
		return formatInformationOverview(input.Overview, input.Kinds, maxChars)
	}

	res := input.SearchResult
	if res == nil {
		res = &SearchResult{}
	}

	type termIDKey struct {
		databaseID string
		termID     string
	}
	type termNameKey struct {
		databaseID string
		nameLower  string
	}

	var blocks []string
	fullTermIDs := make(map[termIDKey]struct{})
	fullTermNames := make(map[termNameKey]struct{})
	fullTermCount := 0
	var usedTerms []string
	seenTermName := make(map[string]struct{})
	addUsedTerm := func(name string) {
		if name == "" {
			return
		}
		if _, ok := seenTermName[name]; ok {
			return
		}
		seenTermName[name] = struct{}{}
		usedTerms = append(usedTerms, name)
	}

	isHitCoveredByFullTerm := func(h SearchHit) bool {
		if strings.TrimSpace(h.TermID) != "" {
			_, covered := fullTermIDs[termIDKey{databaseID: h.DatabaseID, termID: h.TermID}]
			return covered
		}
		if strings.TrimSpace(h.TermName) != "" {
			_, covered := fullTermNames[termNameKey{databaseID: h.DatabaseID, nameLower: strings.ToLower(h.TermName)}]
			return covered
		}
		return false
	}

	for _, tm := range res.Terms {
		detail, hasDetail := input.TermDetails[tm.TermID]
		if !hasDetail {
			detail = TermDetail{
				DatabaseID:  tm.DatabaseID,
				TermID:      tm.TermID,
				Name:        tm.Name,
				DisplayName: tm.DisplayName,
				Description: tm.Description,
				Synonyms:    tm.Synonyms,
				Certified:   tm.Certified,
			}
		} else {
			if strings.TrimSpace(detail.TermID) == "" {
				detail.TermID = tm.TermID
			}
			if strings.TrimSpace(detail.DatabaseID) == "" {
				detail.DatabaseID = tm.DatabaseID
			}
		}
		addUsedTerm(detail.Name)
		if fullTermCount < maxFullInfoTerms {
			fullTermCount++
			if detail.TermID != "" {
				fullTermIDs[termIDKey{databaseID: detail.DatabaseID, termID: detail.TermID}] = struct{}{}
			}
			if detail.Name != "" {
				fullTermNames[termNameKey{databaseID: detail.DatabaseID, nameLower: strings.ToLower(detail.Name)}] = struct{}{}
			}
			blocks = append(blocks, renderFullTermInfoBlock(detail))
		} else {
			blocks = append(blocks, renderTermInfoLine(detail))
		}
	}

	// 补充未被完整展开的列属性、指标公式与未覆盖物理表/列
	for _, h := range res.Hits {
		switch h.ObjectType {
		case types.OntologyObjectTypeColumnAttribute:
			if isHitCoveredByFullTerm(h) {
				continue
			}
			where := joinNonEmpty(".", h.SchemaName, h.TableName, h.ColumnName)
			if where == "" {
				where = h.ColumnName
			}
			line := "ATTRIBUTE " + h.Name
			if h.TermName != "" {
				line += fmt.Sprintf(" (of %s)", h.TermName)
			}
			line += " — column " + where
			if h.Description != "" {
				line += ": " + clipText(h.Description, maxInfoDescriptionChars)
			}
			blocks = append(blocks, line)

		case types.OntologyObjectTypeTable:
			if td, ok := input.TableDetails[h.ObjectID]; ok {
				blocks = append(blocks, renderOverviewTableLine(TableOverview{
					DatabaseID:  td.DatabaseID,
					SchemaName:  td.SchemaName,
					TableID:     td.TableID,
					TableName:   td.TableName,
					Description: td.Description,
				}))
			} else if h.TableName != "" {
				blocks = append(blocks, renderOverviewTableLine(TableOverview{
					SchemaName:  h.SchemaName,
					TableName:   h.TableName,
					Description: h.Description,
				}))
			}

		case types.OntologyObjectTypeColumn:
			where := joinNonEmpty(".", h.SchemaName, h.TableName, h.ColumnName)
			if where != "" {
				line := "COLUMN " + where
				if h.Description != "" {
					line += " — " + clipText(h.Description, maxInfoDescriptionChars)
				}
				blocks = append(blocks, line)
			}

		case types.OntologyObjectTypeSQLAttribute:
			if isHitCoveredByFullTerm(h) {
				continue
			}
			blocks = append(blocks, formatSQLDefinitionBlock(SQLAttributeMatch{
				AttributeID:   h.ObjectID,
				TermName:      h.TermName,
				Name:          h.Name,
				Description:   h.Description,
				SQLExpression: h.SQLExpression,
				Certified:     h.Certified,
			}))
		}
	}

	blocks = compactUniqueStrings(blocks)
	if len(blocks) == 0 {
		return InformationFormatOutput{
			Text: fmt.Sprintf("No matches for %q. Try other words, or an empty query to list every table (kinds=[\"term\"] for every term).", query),
		}
	}

	text := fitBlocksWithRunes(blocks, "matches", "narrow the query to see them", "\n\n", maxChars)
	return InformationFormatOutput{
		Text:      text,
		UsedTerms: usedTerms,
	}
}

func formatInformationOverview(overview *CatalogOverview, kinds []string, maxChars int) InformationFormatOutput {
	if overview == nil {
		return InformationFormatOutput{Text: "No tables or terms found."}
	}

	onlyTerms := false
	if len(kinds) > 0 {
		resolved := ResolveKinds(kinds)
		onlyTerms = len(resolved) == 1 && resolved[0] == types.OntologyObjectTypeTerm
	}

	var lines []string
	var usedTerms []string

	sortedTerms := append([]TermOverview(nil), overview.Terms...)
	sort.Slice(sortedTerms, func(i, j int) bool {
		return strings.ToLower(sortedTerms[i].Name) < strings.ToLower(sortedTerms[j].Name)
	})
	for _, t := range sortedTerms {
		usedTerms = append(usedTerms, t.Name)
	}

	if onlyTerms {
		for _, t := range sortedTerms {
			lines = append(lines, renderTermOverviewLine(t))
		}
		if len(lines) == 0 {
			return InformationFormatOutput{Text: "No terms found."}
		}
		return InformationFormatOutput{
			Text:      fitBlocksWithRunes(lines, "terms", "search with words to narrow them", "\n", maxChars),
			UsedTerms: usedTerms,
		}
	}

	sortedTables := append([]TableOverview(nil), overview.Tables...)
	sort.Slice(sortedTables, func(i, j int) bool {
		qi := strings.ToLower(qualifyTableName(sortedTables[i].SchemaName, sortedTables[i].TableName))
		qj := strings.ToLower(qualifyTableName(sortedTables[j].SchemaName, sortedTables[j].TableName))
		return qi < qj
	})
	for _, tbl := range sortedTables {
		lines = append(lines, renderOverviewTableLine(tbl))
	}
	for _, t := range sortedTerms {
		lines = append(lines, renderTermOverviewLine(t))
	}

	if len(lines) == 0 {
		return InformationFormatOutput{Text: "No tables or terms found."}
	}
	return InformationFormatOutput{
		Text:      fitBlocksWithRunes(lines, "entries", "search with words to narrow them", "\n", maxChars),
		UsedTerms: usedTerms,
	}
}

func renderFullTermInfoBlock(t TermDetail) string {
	lines := []string{renderTermInfoLine(t)}
	if len(t.TableNames) > 0 {
		sorted := compactUniqueStrings(t.TableNames)
		sort.Strings(sorted)
		lines = append(lines, "  Stored in: "+strings.Join(sorted, ", "))
	}
	if len(t.Attributes) > 0 {
		lines = append(lines, "  Attributes:")
		for _, a := range t.Attributes {
			where := qualifyTableName(a.SchemaName, a.TableName)
			if where != "" && a.ColumnName != "" {
				where += "." + a.ColumnName
			} else if a.ColumnName != "" {
				where = a.ColumnName
			}
			line := fmt.Sprintf("    %s (%s)", a.Name, where)
			if a.Description != "" {
				line += " — " + formatDescribedText(a.Description, a.Certified, maxInfoDescriptionChars)
			}
			lines = append(lines, line)
		}
	}
	if len(t.SQLAttributes) > 0 {
		lines = append(lines, "  Definitions:")
		for _, d := range t.SQLAttributes {
			line := "    " + d.Name
			if d.Description != "" {
				line += " — " + formatDescribedText(d.Description, d.Certified, maxInfoDescriptionChars)
			}
			lines = append(lines, line)
			if d.SQLExpression != "" {
				lines = append(lines, "      SQL: "+clipText(d.SQLExpression, maxDefinitionSQLChars))
			}
		}
	}
	return strings.Join(lines, "\n")
}

func renderTermInfoLine(t TermDetail) string {
	line := "TERM " + t.Name
	if t.DisplayName != "" && !strings.EqualFold(t.DisplayName, t.Name) {
		line += fmt.Sprintf(" [%s]", t.DisplayName)
	}
	if t.Description != "" {
		line += " — " + formatDescribedText(t.Description, t.Certified, maxInfoDescriptionChars)
	}
	if syns := compactUniqueStrings(t.Synonyms); len(syns) > 0 {
		line += fmt.Sprintf(" (also: %s)", strings.Join(syns, ", "))
	}
	return line
}

func renderTermOverviewLine(t TermOverview) string {
	return renderTermInfoLine(TermDetail{
		Name:        t.Name,
		DisplayName: t.DisplayName,
		Description: t.Description,
		Synonyms:    t.Synonyms,
	})
}

func renderOverviewTableLine(t TableOverview) string {
	line := "TABLE " + qualifyTableName(t.SchemaName, t.TableName)
	if t.Description != "" {
		line += " — " + clipText(t.Description, maxInfoDescriptionChars)
	}
	return line
}

func fitBlocksWithRunes(blocks []string, noun, hint, sep string, limit int) string {
	if len(blocks) == 0 || limit <= 0 {
		return ""
	}
	const reserveFooterRunes = 80
	budget := limit - reserveFooterRunes
	if budget < 1 {
		budget = limit
	}

	var shown []string
	used := 0
	sepRunes := utf8.RuneCountInString(sep)
	for _, block := range blocks {
		bRunes := utf8.RuneCountInString(block)
		cost := bRunes
		if len(shown) > 0 {
			cost += sepRunes
		}
		if used+cost > budget {
			break
		}
		shown = append(shown, block)
		used += cost
	}
	if len(shown) == 0 && len(blocks) > 0 {
		shown = append(shown, cutBlockAtLineByRunes(blocks[0], budget))
	}
	rest := len(blocks) - len(shown)
	if rest > 0 {
		shown = append(shown, fmt.Sprintf("… %d more %s not shown; %s.", rest, noun, hint))
	}
	out := strings.Join(shown, sep)
	if utf8.RuneCountInString(out) > limit {
		return clipRunes(out, limit)
	}
	return out
}

func cutBlockAtLineByRunes(block string, budget int) string {
	if budget <= 1 {
		return "…"
	}
	if utf8.RuneCountInString(block) <= budget {
		return block
	}
	kept := string([]rune(block)[:budget-1])
	if idx := strings.LastIndex(kept, "\n"); idx > 0 {
		kept = kept[:idx]
	}
	return strings.TrimRight(kept, " \t\r\n") + "…"
}

func formatDescribedText(text string, certified bool, limit int) string {
	clipped := clipText(text, limit)
	if clipped == "" {
		return ""
	}
	if certified {
		return "[certified] " + clipped
	}
	return clipped
}

func clipText(text string, limit int) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	if collapsed == "" || limit <= 0 {
		return collapsed
	}
	return clipRunes(collapsed, limit)
}

func clipRunes(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	if limit == 1 {
		return "…"
	}
	runes := []rune(text)
	return string(runes[:limit-1]) + "…"
}

func joinNonEmpty(sep string, parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return strings.Join(out, sep)
}

// ---------------------------------------------------------------------------
// PostgreSQL ExpansionStore 实现（含 SQLite / Lite 模式安全降级）
// ---------------------------------------------------------------------------

type pgExpansionStore struct {
	db *gorm.DB
}

// NewPostgresExpansionStore 创建基于 PostgreSQL 的图扩展与详情加载存储。
// 非 PostgreSQL（如 SQLite Lite 模式）环境安全降级并返回 types.ErrOntologyUnavailable。
func NewPostgresExpansionStore(db *gorm.DB) ExpansionStore {
	return &pgExpansionStore{db: db}
}

func (s *pgExpansionStore) IsAvailable() bool {
	return s != nil && s.db != nil && s.db.Dialector != nil && s.db.Dialector.Name() == "postgres"
}

func (s *pgExpansionStore) LoadTableDetails(
	ctx context.Context,
	tenantID uint64,
	databaseIDs []string,
	tableIDs []string,
) (map[string]TableDetail, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbIDs := compactUniqueStrings(databaseIDs)
	tIDs := compactUniqueStrings(tableIDs)
	out := make(map[string]TableDetail, len(tIDs))
	if tenantID == 0 || len(dbIDs) == 0 || len(tIDs) == 0 {
		return out, nil
	}

	var tblRows []struct {
		DatabaseID           string                   `gorm:"column:database_id"`
		DatabaseName         string                   `gorm:"column:database_name"`
		Dialect              string                   `gorm:"column:dialect"`
		SchemaName           string                   `gorm:"column:schema_name"`
		TableID              string                   `gorm:"column:id"`
		TableName            string                   `gorm:"column:name"`
		TableType            string                   `gorm:"column:table_type"`
		PK                   types.OntologyStringList `gorm:"column:pk"`
		IsJunctionTable      bool                     `gorm:"column:is_junction_table"`
		RowCountEst          int64                    `gorm:"column:row_count_est"`
		Description          string                   `gorm:"column:description"`
		DescriptionCertified bool                     `gorm:"column:description_certified"`
	}
	if err := s.db.WithContext(ctx).
		Table("ont_tables AS tbl").
		Select("tbl.database_id, COALESCE(db.name, '') AS database_name, COALESCE(db.dialect, '') AS dialect, COALESCE(sc.name, '') AS schema_name, tbl.id, tbl.name, tbl.table_type, tbl.pk, tbl.is_junction_table, tbl.row_count_est, tbl.description, tbl.description_certified").
		Joins("JOIN ont_databases AS db ON db.id = tbl.database_id AND db.tenant_id = tbl.tenant_id").
		Joins("LEFT JOIN ont_schemas AS sc ON sc.id = tbl.schema_id AND sc.tenant_id = tbl.tenant_id").
		Where("tbl.tenant_id = ? AND tbl.database_id IN ? AND tbl.id IN ?", tenantID, dbIDs, tIDs).
		Scan(&tblRows).Error; err != nil {
		return nil, fmt.Errorf("load ontology table details: %w", err)
	}
	if len(tblRows) == 0 {
		return out, nil
	}

	var colRows []types.OntologyColumn
	if err := s.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id IN ? AND table_id IN ?", tenantID, dbIDs, tIDs).
		Order("ordinal_position ASC, name ASC").
		Find(&colRows).Error; err != nil {
		return nil, fmt.Errorf("load ontology table columns: %w", err)
	}

	colIDs := make([]string, 0, len(colRows))
	for _, c := range colRows {
		colIDs = append(colIDs, c.ID)
	}

	refsByCol := make(map[string][]string)
	if len(colIDs) > 0 {
		var fkRefs []struct {
			SourceColID string `gorm:"column:source_column_id"`
			TargetLabel string `gorm:"column:target_label"`
		}
		if err := s.db.WithContext(ctx).
			Table("ont_semantic_fks AS sfk").
			Select("sfk.source_column_id, CASE WHEN COALESCE(sc.name, '') <> '' THEN sc.name || '.' || tbl.name || '.' || tc.name ELSE tbl.name || '.' || tc.name END AS target_label").
			Joins("JOIN ont_columns AS tc ON tc.id = sfk.target_column_id AND tc.tenant_id = sfk.tenant_id").
			Joins("JOIN ont_tables AS tbl ON tbl.id = tc.table_id AND tbl.tenant_id = sfk.tenant_id").
			Joins("LEFT JOIN ont_schemas AS sc ON sc.id = tbl.schema_id AND sc.tenant_id = sfk.tenant_id").
			Where("sfk.tenant_id = ? AND sfk.database_id IN ? AND sfk.source_column_id IN ? AND sfk.is_rejected = FALSE AND (sfk.source_type IN (?, ?) OR sfk.certified = TRUE OR sfk.is_data_backed = TRUE)",
				tenantID, dbIDs, colIDs, types.OntologyFKSourceDeclared, types.OntologyFKSourceManual).
			Scan(&fkRefs).Error; err != nil {
			return nil, fmt.Errorf("load column fk references: %w", err)
		}
		for _, r := range fkRefs {
			refsByCol[r.SourceColID] = append(refsByCol[r.SourceColID], r.TargetLabel)
		}
	}

	colsByTable := make(map[string][]ColumnDetail, len(tblRows))
	for _, c := range colRows {
		var samples []string
		var isEmpty bool
		if strings.TrimSpace(c.PIIPolicy) != types.OntologyPIIPolicyBlock {
			samples, isEmpty = parseSampleValuesJSON(c.SampleValues)
		}
		colsByTable[c.TableID] = append(colsByTable[c.TableID], ColumnDetail{
			ColumnID:             c.ID,
			Name:                 c.Name,
			DataType:             c.DataType,
			OrdinalPosition:      c.OrdinalPosition,
			SampleValues:         samples,
			SampleValuesEmpty:    isEmpty,
			Format:               c.Format,
			IsUnique:             c.IsUnique,
			DistinctRatio:        c.DistinctRatio,
			IsNotUseful:          c.IsNotUseful,
			Description:          c.Description,
			DescriptionCertified: c.DescriptionCertified,
			PIIType:              c.PIIType,
			PIIPolicy:            c.PIIPolicy,
			References:           compactUniqueStrings(refsByCol[c.ID]),
		})
	}

	familyNames, familySiblings, err := s.loadTableFamilyContext(ctx, tenantID, dbIDs, tIDs)
	if err != nil {
		return nil, err
	}

	for _, r := range tblRows {
		out[r.TableID] = TableDetail{
			DatabaseID:           r.DatabaseID,
			DatabaseName:         r.DatabaseName,
			Dialect:              r.Dialect,
			SchemaName:           r.SchemaName,
			TableID:              r.TableID,
			TableName:            r.TableName,
			TableType:            r.TableType,
			PK:                   []string(r.PK),
			IsJunctionTable:      r.IsJunctionTable,
			RowCountEst:          r.RowCountEst,
			Description:          r.Description,
			DescriptionCertified: r.DescriptionCertified,
			Columns:              colsByTable[r.TableID],
			TermFamilyName:       familyNames[r.TableID],
			FamilySiblingNames:   familySiblings[r.TableID],
		}
	}
	return out, nil
}

func (s *pgExpansionStore) loadTableFamilyContext(
	ctx context.Context,
	tenantID uint64,
	dbIDs []string,
	tableIDs []string,
) (map[string]string, map[string][]string, error) {
	familyNames := make(map[string]string)
	siblingNames := make(map[string][]string)

	var families []*types.OntologyTermFamily
	if err := s.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id IN ?", tenantID, dbIDs).
		Find(&families).Error; err != nil {
		return nil, nil, fmt.Errorf("load ontology term families: %w", err)
	}
	if len(families) == 0 {
		return familyNames, siblingNames, nil
	}

	var ttLinks []struct {
		TermID    string `gorm:"column:term_id"`
		TableID   string `gorm:"column:table_id"`
		TableName string `gorm:"column:table_name"`
	}
	if err := s.db.WithContext(ctx).
		Table("ont_table_terms AS tt").
		Select("tt.term_id, tt.table_id, CASE WHEN COALESCE(sc.name, '') <> '' THEN sc.name || '.' || tbl.name ELSE tbl.name END AS table_name").
		Joins("JOIN ont_tables AS tbl ON tbl.id = tt.table_id AND tbl.tenant_id = tt.tenant_id").
		Joins("LEFT JOIN ont_schemas AS sc ON sc.id = tbl.schema_id AND sc.tenant_id = tt.tenant_id").
		Where("tt.tenant_id = ? AND tbl.database_id IN ?", tenantID, dbIDs).
		Scan(&ttLinks).Error; err != nil {
		return nil, nil, fmt.Errorf("load term family table links: %w", err)
	}

	termToTableIDs := make(map[string][]string)
	tableNameByID := make(map[string]string)
	for _, lk := range ttLinks {
		termToTableIDs[lk.TermID] = append(termToTableIDs[lk.TermID], lk.TableID)
		tableNameByID[lk.TableID] = lk.TableName
	}
	targetSet := make(map[string]struct{}, len(tableIDs))
	for _, id := range tableIDs {
		targetSet[id] = struct{}{}
	}

	for _, fam := range families {
		var memberIDs []string
		for _, termID := range fam.TermIDs {
			memberIDs = append(memberIDs, termToTableIDs[termID]...)
		}
		memberIDs = compactUniqueStrings(memberIDs)
		if len(memberIDs) < 2 {
			continue
		}
		for _, mid := range memberIDs {
			if _, wanted := targetSet[mid]; !wanted {
				continue
			}
			familyNames[mid] = fam.Name
			for _, otherID := range memberIDs {
				if otherID == mid {
					continue
				}
				if name := tableNameByID[otherID]; name != "" {
					siblingNames[mid] = append(siblingNames[mid], name)
				}
			}
			siblingNames[mid] = compactUniqueStrings(siblingNames[mid])
		}
	}
	return familyNames, siblingNames, nil
}

func (s *pgExpansionStore) LoadDatabaseJoinGraphs(
	ctx context.Context,
	tenantID uint64,
	databaseIDs []string,
) (map[string]*JoinGraph, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbIDs := compactUniqueStrings(databaseIDs)
	out := make(map[string]*JoinGraph, len(dbIDs))
	if tenantID == 0 {
		return out, nil
	}
	for _, dbID := range dbIDs {
		g, err := LoadJoinGraph(ctx, s.db, tenantID, dbID)
		if err != nil {
			return nil, err
		}
		out[dbID] = g
	}
	return out, nil
}

func (s *pgExpansionStore) LoadTermDetails(
	ctx context.Context,
	tenantID uint64,
	databaseIDs []string,
	termIDs []string,
) (map[string]TermDetail, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbIDs := compactUniqueStrings(databaseIDs)
	tIDs := compactUniqueStrings(termIDs)
	out := make(map[string]TermDetail, len(tIDs))
	if tenantID == 0 || len(dbIDs) == 0 || len(tIDs) == 0 {
		return out, nil
	}

	var terms []types.OntologyTerm
	if err := s.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id IN ? AND id IN ?", tenantID, dbIDs, tIDs).
		Find(&terms).Error; err != nil {
		return nil, fmt.Errorf("load ontology term details: %w", err)
	}
	if len(terms) == 0 {
		return out, nil
	}

	var tableLinks []struct {
		TermID    string `gorm:"column:term_id"`
		TableName string `gorm:"column:table_name"`
	}
	if err := s.db.WithContext(ctx).
		Table("ont_table_terms AS tt").
		Select("tt.term_id, CASE WHEN COALESCE(sc.name, '') <> '' THEN sc.name || '.' || tbl.name ELSE tbl.name END AS table_name").
		Joins("JOIN ont_tables AS tbl ON tbl.id = tt.table_id AND tbl.tenant_id = tt.tenant_id").
		Joins("LEFT JOIN ont_schemas AS sc ON sc.id = tbl.schema_id AND sc.tenant_id = tt.tenant_id").
		Where("tt.tenant_id = ? AND tbl.database_id IN ? AND tt.term_id IN ?", tenantID, dbIDs, tIDs).
		Scan(&tableLinks).Error; err != nil {
		return nil, fmt.Errorf("load term table names: %w", err)
	}
	tblNamesByTerm := make(map[string][]string)
	for _, lk := range tableLinks {
		tblNamesByTerm[lk.TermID] = append(tblNamesByTerm[lk.TermID], lk.TableName)
	}

	var colAttrs []struct {
		TermID      string `gorm:"column:term_id"`
		Name        string `gorm:"column:name"`
		Description string `gorm:"column:description"`
		SchemaName  string `gorm:"column:schema_name"`
		TableName   string `gorm:"column:table_name"`
		ColumnName  string `gorm:"column:column_name"`
		Certified   bool   `gorm:"column:certified"`
	}
	if err := s.db.WithContext(ctx).
		Table("ont_column_attributes AS ca").
		Select("ca.term_id, ca.name, ca.description, COALESCE(sc.name, '') AS schema_name, tbl.name AS table_name, c.name AS column_name, ca.certified").
		Joins("JOIN ont_columns AS c ON c.id = ca.column_id AND c.tenant_id = ca.tenant_id").
		Joins("JOIN ont_tables AS tbl ON tbl.id = c.table_id AND tbl.tenant_id = ca.tenant_id").
		Joins("LEFT JOIN ont_schemas AS sc ON sc.id = tbl.schema_id AND sc.tenant_id = ca.tenant_id").
		Where("ca.tenant_id = ? AND ca.database_id IN ? AND ca.term_id IN ?", tenantID, dbIDs, tIDs).
		Order("ca.name ASC").
		Scan(&colAttrs).Error; err != nil {
		return nil, fmt.Errorf("load term column attributes: %w", err)
	}
	attrsByTerm := make(map[string][]TermAttributeDetail)
	for _, a := range colAttrs {
		attrsByTerm[a.TermID] = append(attrsByTerm[a.TermID], TermAttributeDetail{
			Name:        a.Name,
			Description: a.Description,
			SchemaName:  a.SchemaName,
			TableName:   a.TableName,
			ColumnName:  a.ColumnName,
			Certified:   a.Certified,
		})
	}

	var sqlAttrs []types.OntologySQLAttribute
	if err := s.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id IN ? AND term_id IN ?", tenantID, dbIDs, tIDs).
		Order("certified DESC, name ASC").
		Find(&sqlAttrs).Error; err != nil {
		return nil, fmt.Errorf("load term sql attributes: %w", err)
	}
	sqlByTerm := make(map[string][]SQLAttributeMatch)
	for _, sa := range sqlAttrs {
		sqlByTerm[sa.TermID] = append(sqlByTerm[sa.TermID], SQLAttributeMatch{
			AttributeID:   sa.ID,
			DatabaseID:    sa.DatabaseID,
			TermID:        sa.TermID,
			Name:          sa.Name,
			Description:   sa.Description,
			SQLExpression: sa.SQLExpression,
			Certified:     sa.Certified,
		})
	}

	for _, t := range terms {
		out[t.ID] = TermDetail{
			DatabaseID:    t.DatabaseID,
			TermID:        t.ID,
			Name:          t.Name,
			DisplayName:   t.DisplayName,
			Description:   t.Description,
			Synonyms:      []string(t.Synonyms),
			Certified:     t.Certified,
			TableNames:    compactUniqueStrings(tblNamesByTerm[t.ID]),
			Attributes:    attrsByTerm[t.ID],
			SQLAttributes: sqlByTerm[t.ID],
		}
	}
	return out, nil
}

func (s *pgExpansionStore) LoadCatalogOverview(
	ctx context.Context,
	tenantID uint64,
	databaseIDs []string,
) (*CatalogOverview, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbIDs := compactUniqueStrings(databaseIDs)
	overview := &CatalogOverview{}
	if tenantID == 0 || len(dbIDs) == 0 {
		return overview, nil
	}

	var tblRows []struct {
		DatabaseID  string `gorm:"column:database_id"`
		SchemaName  string `gorm:"column:schema_name"`
		TableID     string `gorm:"column:id"`
		TableName   string `gorm:"column:name"`
		Description string `gorm:"column:description"`
	}
	if err := s.db.WithContext(ctx).
		Table("ont_tables AS tbl").
		Select("tbl.database_id, COALESCE(sc.name, '') AS schema_name, tbl.id, tbl.name, tbl.description").
		Joins("LEFT JOIN ont_schemas AS sc ON sc.id = tbl.schema_id AND sc.tenant_id = tbl.tenant_id").
		Where("tbl.tenant_id = ? AND tbl.database_id IN ?", tenantID, dbIDs).
		Order("sc.name ASC, tbl.name ASC").
		Scan(&tblRows).Error; err != nil {
		return nil, fmt.Errorf("load catalog overview tables: %w", err)
	}
	overview.Tables = make([]TableOverview, 0, len(tblRows))
	for _, r := range tblRows {
		overview.Tables = append(overview.Tables, TableOverview{
			DatabaseID:  r.DatabaseID,
			SchemaName:  r.SchemaName,
			TableID:     r.TableID,
			TableName:   r.TableName,
			Description: r.Description,
		})
	}

	var terms []types.OntologyTerm
	if err := s.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id IN ?", tenantID, dbIDs).
		Order("name ASC").
		Find(&terms).Error; err != nil {
		return nil, fmt.Errorf("load catalog overview terms: %w", err)
	}
	overview.Terms = make([]TermOverview, 0, len(terms))
	for _, t := range terms {
		overview.Terms = append(overview.Terms, TermOverview{
			DatabaseID:  t.DatabaseID,
			TermID:      t.ID,
			Name:        t.Name,
			DisplayName: t.DisplayName,
			Description: t.Description,
			Synonyms:    []string(t.Synonyms),
		})
	}
	return overview, nil
}

func parseSampleValuesJSON(raw types.JSON) ([]string, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, false
	}
	var items []any
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, false
	}
	if len(items) == 0 {
		return nil, true
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if it == nil {
			continue
		}
		out = append(out, fmt.Sprint(it))
	}
	return out, len(out) == 0
}

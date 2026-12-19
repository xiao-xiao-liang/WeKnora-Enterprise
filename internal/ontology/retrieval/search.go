package retrieval

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// 检索范围与默认召回配额常量（对齐 auto-ontology text_to_sql/react/catalog.py）。
const (
	KindTerm       = "term"
	KindAttribute  = "attribute"
	KindDefinition = "definition"

	DefaultTermTopK            = 8
	DefaultColumnAttributeTopK = 15
	DefaultSQLAttributeTopK    = 3

	DefaultPhysicalTableSearchK  = 10
	DefaultPhysicalTableKeepK    = 3
	DefaultPhysicalColumnSearchK = 20
	DefaultPhysicalColumnKeepK   = 5

	DefaultNameSearchLimit = 10
	DefaultTermTableLimit  = 3
	minPieceRunes          = 2

	DefaultRerankTimeout      = 5 * time.Second
	rerankCandidateMultiplier = 2
	certifiedRerankBoost      = 0.15
)

// MatchSource 标识单条检索命中的召回路径。
type MatchSource string

const (
	MatchSourceSemanticVector   MatchSource = "semantic_vector"
	MatchSourcePhysicalFallback MatchSource = "physical_fallback"
	MatchSourceNameExact        MatchSource = "name_exact"
	MatchSourceNameSubstring    MatchSource = "name_substring"
)

// EmbeddingModelLoader 抽象向量模型加载能力，默认由 interfaces.ModelService 满足。
type EmbeddingModelLoader interface {
	GetEmbeddingModel(ctx context.Context, modelID string) (embedding.Embedder, error)
}

// RerankModelLoader 抽象重排模型加载能力，默认由 interfaces.ModelService 满足。
type RerankModelLoader interface {
	GetRerankModel(ctx context.Context, modelID string) (rerank.Reranker, error)
}

// RerankConfigStore 为可选扩展接口，允许检索器按库加载 rerank_model_id 配置。
type RerankConfigStore interface {
	ListDatabaseRerankModels(ctx context.Context, tenantID uint64, databaseIDs []string) (map[string]string, error)
}

// NameSearchQuery 描述按精确词或分词子串匹配物理/语义名称的查询参数。
type NameSearchQuery struct {
	TenantID           uint64
	DatabaseIDs        []string
	ObjectTypes        []string
	Tokens             []string
	IncludeDescription bool
	Limit              int
}

// NameHit 表示名称检索命中的原始记录。
type NameHit struct {
	DatabaseID  string
	ObjectType  string
	ObjectID    string
	Name        string
	DisplayName string
	Description string
	Exact       bool
}

// ContextResolveRequest 指定需要批量解析元数据与关联关系的命中对象 ID 集合。
type ContextResolveRequest struct {
	TableIDs           []string
	ColumnIDs          []string
	TermIDs            []string
	ColumnAttributeIDs []string
	SQLAttributeIDs    []string
}

// ResolvedTable 描述物理表及其所属 Schema 信息。
type ResolvedTable struct {
	DatabaseID           string
	SchemaID             string
	SchemaName           string
	TableID              string
	TableName            string
	TableType            string
	PK                   []string
	IsJunctionTable      bool
	RowCountEst          int64
	Description          string
	DescriptionCertified bool
}

// ResolvedColumn 描述物理列及其所属表/Schema 信息。
type ResolvedColumn struct {
	DatabaseID           string
	SchemaName           string
	TableID              string
	TableName            string
	ColumnID             string
	ColumnName           string
	DataType             string
	Description          string
	DescriptionCertified bool
	IsNotUseful          bool
	Format               string
}

// ResolvedTerm 描述业务术语及关联物理表列表。
type ResolvedTerm struct {
	DatabaseID       string
	TermID           string
	Name             string
	DisplayName      string
	Description      string
	Synonyms         []string
	GenerationStatus string
	Certified        bool
	TableIDs         []string
}

// ResolvedColumnAttribute 描述列属性语义及其映射的物理表/列与术语信息。
type ResolvedColumnAttribute struct {
	DatabaseID  string
	AttributeID string
	TermID      string
	TermName    string
	ColumnID    string
	TableID     string
	SchemaName  string
	TableName   string
	ColumnName  string
	Name        string
	Description string
	Certified   bool
}

// ResolvedSQLAttribute 描述可复用 SQL 指标及其所属术语信息。
type ResolvedSQLAttribute struct {
	DatabaseID    string
	AttributeID   string
	TermID        string
	TermName      string
	Name          string
	Description   string
	SQLExpression string
	Certified     bool
}

// ResolvedContexts 汇总一次混合检索涉及的所有物理与语义对象详情。
type ResolvedContexts struct {
	Tables           map[string]ResolvedTable
	Columns          map[string]ResolvedColumn
	Terms            map[string]ResolvedTerm
	ColumnAttributes map[string]ResolvedColumnAttribute
	SQLAttributes    map[string]ResolvedSQLAttribute
}

// SearchStore 抽象在线检索所需的 PostgreSQL 元数据查询与覆盖检查能力。
type SearchStore interface {
	IsAvailable() bool
	ListDatabaseEmbeddingModels(ctx context.Context, tenantID uint64, databaseIDs []string) (map[string]string, error)
	FetchSemanticCoverage(ctx context.Context, tenantID uint64, databaseIDs []string, tableIDs, columnIDs []string) (coveredTables map[string]struct{}, coveredColumns map[string]struct{}, err error)
	SearchByName(ctx context.Context, req NameSearchQuery) ([]NameHit, error)
	ResolveHitContexts(ctx context.Context, tenantID uint64, databaseIDs []string, req ContextResolveRequest) (*ResolvedContexts, error)
}

// SearchRequest 描述一次确定性的三路混合检索请求。
type SearchRequest struct {
	TenantID         uint64
	DatabaseIDs      []string
	Query            string
	Kinds            []string
	ExtraQuotedTexts []string
}

// SearchHit 表示合并去重后的单条对象命中记录及溯源得分。
type SearchHit struct {
	DatabaseID    string        `json:"database_id"`
	ObjectType    string        `json:"object_type"`
	ObjectID      string        `json:"object_id"`
	Name          string        `json:"name,omitempty"`
	DisplayName   string        `json:"display_name,omitempty"`
	Description   string        `json:"description,omitempty"`
	Content       string        `json:"content,omitempty"`
	Score         float64       `json:"score"`
	Sources       []MatchSource `json:"sources"`
	Certified     bool          `json:"certified,omitempty"`
	TableID       string        `json:"table_id,omitempty"`
	SchemaName    string        `json:"schema_name,omitempty"`
	TableName     string        `json:"table_name,omitempty"`
	ColumnID      string        `json:"column_id,omitempty"`
	ColumnName    string        `json:"column_name,omitempty"`
	TermID        string        `json:"term_id,omitempty"`
	TermName      string        `json:"term_name,omitempty"`
	SQLExpression string        `json:"sql_expression,omitempty"`
	Synonyms      []string      `json:"synonyms,omitempty"`
	TableIDs      []string      `json:"table_ids,omitempty"`
}

// ColumnMatch 描述挂在命中物理表下的单列命中详情。
type ColumnMatch struct {
	ColumnID             string        `json:"column_id"`
	ColumnName           string        `json:"column_name"`
	DataType             string        `json:"data_type,omitempty"`
	Description          string        `json:"description,omitempty"`
	DescriptionCertified bool          `json:"description_certified,omitempty"`
	IsNotUseful          bool          `json:"is_not_useful,omitempty"`
	Format               string        `json:"format,omitempty"`
	Score                float64       `json:"score"`
	Sources              []MatchSource `json:"sources"`
	AttributeID          string        `json:"attribute_id,omitempty"`
	AttributeName        string        `json:"attribute_name,omitempty"`
	AttributeDescription string        `json:"attribute_description,omitempty"`
	Certified            bool          `json:"certified,omitempty"`
}

// TermMatch 描述命中的业务概念术语及其关联物理表 ID。
type TermMatch struct {
	TermID           string        `json:"term_id"`
	DatabaseID       string        `json:"database_id"`
	Name             string        `json:"name"`
	DisplayName      string        `json:"display_name,omitempty"`
	Description      string        `json:"description,omitempty"`
	Synonyms         []string      `json:"synonyms,omitempty"`
	GenerationStatus string        `json:"generation_status,omitempty"`
	Certified        bool          `json:"certified,omitempty"`
	Score            float64       `json:"score"`
	Sources          []MatchSource `json:"sources"`
	TableIDs         []string      `json:"table_ids,omitempty"`
}

// TableMatch 描述按 (DatabaseID, TableID) 去重后的命中物理表及列/术语上下文。
type TableMatch struct {
	DatabaseID           string        `json:"database_id"`
	SchemaID             string        `json:"schema_id,omitempty"`
	SchemaName           string        `json:"schema_name,omitempty"`
	TableID              string        `json:"table_id"`
	TableName            string        `json:"table_name"`
	TableType            string        `json:"table_type,omitempty"`
	PK                   []string      `json:"pk,omitempty"`
	IsJunctionTable      bool          `json:"is_junction_table,omitempty"`
	RowCountEst          int64         `json:"row_count_est,omitempty"`
	Description          string        `json:"description,omitempty"`
	DescriptionCertified bool          `json:"description_certified,omitempty"`
	Score                float64       `json:"score"`
	Sources              []MatchSource `json:"sources"`
	MatchedTerms         []TermMatch   `json:"matched_terms,omitempty"`
	MatchedColumns       []ColumnMatch `json:"matched_columns,omitempty"`
}

// SQLAttributeMatch 描述命中的可复用 SQL 指标定义。
type SQLAttributeMatch struct {
	AttributeID   string        `json:"attribute_id"`
	DatabaseID    string        `json:"database_id"`
	TermID        string        `json:"term_id,omitempty"`
	TermName      string        `json:"term_name,omitempty"`
	Name          string        `json:"name"`
	Description   string        `json:"description,omitempty"`
	SQLExpression string        `json:"sql_expression"`
	Certified     bool          `json:"certified"`
	Score         float64       `json:"score"`
	Sources       []MatchSource `json:"sources"`
}

// SearchResult 汇总在线三路混合检索的去重结果。
type SearchResult struct {
	Query         string              `json:"query"`
	ObjectTypes   []string            `json:"object_types"`
	Hits          []SearchHit         `json:"hits"`
	Tables        []TableMatch        `json:"tables"`
	Terms         []TermMatch         `json:"terms"`
	SQLAttributes []SQLAttributeMatch `json:"sql_attributes"`
}

// SearcherDeps 汇总 Searcher 所需的存储与向量化依赖。
type SearcherDeps struct {
	Store           SearchStore
	VectorStore     vector.Store
	EmbeddingLoader EmbeddingModelLoader
	DefaultEmbedder embedding.Embedder
	RerankLoader    RerankModelLoader
	RerankTimeout   time.Duration
}

// Searcher 实现纯确定性的三路混合检索（语义向量 + 物理未覆盖兜底 + 名称精确/子串），
// 可选叠加按库配置的 Rerank 精排与软降级。检索过程绝不调用任何 LLM。
type Searcher struct {
	store           SearchStore
	vectorStore     vector.Store
	embeddingLoader EmbeddingModelLoader
	defaultEmbedder embedding.Embedder
	rerankLoader    RerankModelLoader
	rerankTimeout   time.Duration
}

// NewSearcher 创建在线本体混合检索器。
func NewSearcher(deps SearcherDeps) *Searcher {
	return &Searcher{
		store:           deps.Store,
		vectorStore:     deps.VectorStore,
		embeddingLoader: deps.EmbeddingLoader,
		defaultEmbedder: deps.DefaultEmbedder,
		rerankLoader:    deps.RerankLoader,
		rerankTimeout:   deps.RerankTimeout,
	}
}

var (
	quotedNameRegexp = regexp.MustCompile("`([^`]+)`|\"([^\"]+)\"")
	alnumWordRegexp  = regexp.MustCompile(`[a-z0-9]+`)
	asciiWordRegexp  = regexp.MustCompile(`^[a-z0-9]+$`)
)

// tokenSeparators 对齐 auto-ontology dal/search.py 的 _SEPARATORS（刻意保留 '_'），
// 并兼容常见中文标点，确保 'order_id' 不被拆成碎片而 'created-at' 可拆成独立词元。
var tokenSeparators = strings.NewReplacer(
	"-", " ",
	"\\", " ",
	"/", " ",
	"#", " ",
	"%", " ",
	"*", " ",
	",", " ",
	"\"", " ",
	"$", " ",
	"&", " ",
	"?", " ",
	"!", " ",
	"@", " ",
	"^", " ",
	"<", " ",
	">", " ",
	"|", " ",
	"+", " ",
	":", " ",
	";", " ",
	"~", " ",
	"(", " ",
	")", " ",
	"{", " ",
	"}", " ",
	"[", " ",
	"]", " ",
	"，", " ",
	"。", " ",
	"、", " ",
	"：", " ",
	"；", " ",
	"？", " ",
	"！", " ",
	"（", " ",
	"）", " ",
	"【", " ",
	"】", " ",
	"“", " ",
	"”", " ",
	"‘", " ",
	"’", " ",
)

var kindToObjectType = map[string]string{
	KindTerm:       types.OntologyObjectTypeTerm,
	KindAttribute:  types.OntologyObjectTypeColumnAttribute,
	KindDefinition: types.OntologyObjectTypeSQLAttribute,
}

var semanticToPhysicalType = map[string]string{
	types.OntologyObjectTypeTerm:            types.OntologyObjectTypeTable,
	types.OntologyObjectTypeColumnAttribute: types.OntologyObjectTypeColumn,
}

var semanticTopK = map[string]int{
	types.OntologyObjectTypeTerm:            DefaultTermTopK,
	types.OntologyObjectTypeColumnAttribute: DefaultColumnAttributeTopK,
	types.OntologyObjectTypeSQLAttribute:    DefaultSQLAttributeTopK,
}

var physicalSearchK = map[string]int{
	types.OntologyObjectTypeTable:  DefaultPhysicalTableSearchK,
	types.OntologyObjectTypeColumn: DefaultPhysicalColumnSearchK,
}

var physicalKeepK = map[string]int{
	types.OntologyObjectTypeTable:  DefaultPhysicalTableKeepK,
	types.OntologyObjectTypeColumn: DefaultPhysicalColumnKeepK,
}

// ResolveKinds 将调用方传入的 kinds（term/attribute/definition）映射为底层向量对象类型。
// 为空或全是非法值时默认返回全部三种语义类型。
func ResolveKinds(kinds []string) []string {
	all := []string{
		types.OntologyObjectTypeTerm,
		types.OntologyObjectTypeColumnAttribute,
		types.OntologyObjectTypeSQLAttribute,
	}
	if len(kinds) == 0 {
		return all
	}
	out := make([]string, 0, len(kinds))
	seen := make(map[string]struct{}, len(kinds))
	for _, k := range kinds {
		objType, ok := kindToObjectType[strings.ToLower(strings.TrimSpace(k))]
		if !ok {
			continue
		}
		if _, exists := seen[objType]; exists {
			continue
		}
		seen[objType] = struct{}{}
		out = append(out, objType)
	}
	if len(out) == 0 {
		return all
	}
	return out
}

// ExtractQuotedNames 提取文本中以反引号（`...`）或双引号（"..."）包裹的标识符，保序去重。
func ExtractQuotedNames(text string) []string {
	matches := quotedNameRegexp.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]string, 0, len(matches))
	seen := make(map[string]struct{}, len(matches))
	for _, m := range matches {
		name := m[1]
		if name == "" {
			name = m[2]
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}

// ExtractIdentifierWords 提取查询中引号外的标识符风格词元（含下划线/连字符/数字/内部大写），
// 或当查询仅为一个裸词且不含引号时直接保留该单词。
func ExtractIdentifierWords(query string) []string {
	quoted := ExtractQuotedNames(query)
	rest := quotedNameRegexp.ReplaceAllString(query, " ")
	rawWords := strings.Fields(rest)
	words := make([]string, 0, len(rawWords))
	seen := make(map[string]struct{}, len(rawWords))

	for _, raw := range rawWords {
		trimmed := strings.Trim(raw, "\"'`.,;:()[]?，。；：？！（）【】")
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		words = append(words, trimmed)
	}

	if len(words) == 1 && len(quoted) == 0 {
		return words
	}

	filtered := make([]string, 0, len(words))
	for _, w := range words {
		if looksLikeIdentifier(w) {
			filtered = append(filtered, w)
		}
	}
	return filtered
}

func looksLikeIdentifier(word string) bool {
	for i, r := range word {
		if r == '_' || r == '-' || unicode.IsDigit(r) {
			return true
		}
		if i > 0 && r >= 'A' && r <= 'Z' {
			return true
		}
	}
	return false
}

// SearchTokens 将查询文本按分隔符切分为小写搜索词元（刻意保留下划线 '_'）。
func SearchTokens(text string) []string {
	cleaned := strings.ToLower(tokenSeparators.Replace(text))
	return strings.Fields(cleaned)
}

// wordTokenLists 为单个标识符构造按优先级递降的检索词元序列，调用方命中即止。
func wordTokenLists(word string) [][]string {
	lower := strings.ToLower(strings.TrimSpace(word))
	if lower == "" {
		return nil
	}
	out := [][]string{{lower}}
	if idx := strings.LastIndex(lower, "."); idx >= 0 && idx+1 < len(lower) {
		tail := lower[idx+1:]
		if len([]rune(tail)) >= minPieceRunes && tail != lower {
			out = append(out, []string{tail})
		}
	}
	pieces := SearchTokens(word)
	if len(pieces) > 1 && minRuneLen(pieces) >= minPieceRunes {
		out = append(out, pieces)
	}
	return out
}

func minRuneLen(tokens []string) int {
	if len(tokens) == 0 {
		return 0
	}
	minLen := len([]rune(tokens[0]))
	for _, tok := range tokens[1:] {
		if n := len([]rune(tok)); n < minLen {
			minLen = n
		}
	}
	return minLen
}

// Search 执行纯确定性三路混合检索：
// 路径 A（语义向量召回）+ 路径 B（物理未覆盖兜底召回）+ 路径 C（名称精确/子串召回）。
func (s *Searcher) Search(ctx context.Context, req SearchRequest) (*SearchResult, error) {
	if s == nil || s.store == nil || !s.store.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if req.TenantID == 0 {
		return nil, errors.New("ontology retrieval search: tenant_id is required")
	}

	query := strings.TrimSpace(req.Query)
	requestedDBs := compactUniqueStrings(req.DatabaseIDs)
	objectTypes := ResolveKinds(req.Kinds)
	res := &SearchResult{
		Query:         query,
		ObjectTypes:   objectTypes,
		Hits:          []SearchHit{},
		Tables:        []TableMatch{},
		Terms:         []TermMatch{},
		SQLAttributes: []SQLAttributeMatch{},
	}
	if query == "" || len(requestedDBs) == 0 {
		return res, nil
	}

	dbModels, err := s.store.ListDatabaseEmbeddingModels(ctx, req.TenantID, requestedDBs)
	if err != nil {
		return nil, fmt.Errorf("list database embedding models: %w", err)
	}
	allowedDBs := make([]string, 0, len(requestedDBs))
	allowedSet := make(map[string]struct{}, len(dbModels))
	for _, dbID := range requestedDBs {
		if _, ok := dbModels[dbID]; ok {
			allowedDBs = append(allowedDBs, dbID)
			allowedSet[dbID] = struct{}{}
		}
	}
	if len(allowedDBs) == 0 {
		return res, nil
	}

	var rerankModels map[string]string
	if s.rerankLoader != nil {
		if cfgStore, ok := s.store.(RerankConfigStore); ok {
			loadedModels, rkErr := cfgStore.ListDatabaseRerankModels(ctx, req.TenantID, allowedDBs)
			if rkErr != nil {
				logger.Warnf(ctx, "[OntologyRetrieval] load database rerank models failed, continuing without rerank: %v", rkErr)
			} else {
				for dbID, mID := range loadedModels {
					if trimmed := strings.TrimSpace(mID); trimmed != "" {
						if rerankModels == nil {
							rerankModels = make(map[string]string)
						}
						rerankModels[dbID] = trimmed
					}
				}
			}
		}
	}

	// 按 embedding_model_id 分组计算查询向量，同模型多库共享单次 Embed 请求。
	vecGroups, err := s.embedByModelGroup(ctx, req.TenantID, allowedDBs, dbModels, query)
	if err != nil {
		return nil, err
	}

	var semanticHits []rawSearchHit
	var physicalHits []rawSearchHit
	if len(vecGroups) > 0 && s.vectorStore != nil && s.vectorStore.IsAvailable() {
		semanticHits, err = s.searchSemanticVectors(ctx, req.TenantID, allowedSet, vecGroups, objectTypes, rerankModels)
		if err != nil {
			return nil, err
		}
		physicalHits, err = s.searchUncoveredPhysicalVectors(ctx, req.TenantID, allowedDBs, allowedSet, vecGroups, objectTypes)
		if err != nil {
			return nil, err
		}
	}

	nameHits, err := s.searchNames(ctx, req.TenantID, allowedDBs, allowedSet, query, objectTypes, req.ExtraQuotedTexts)
	if err != nil {
		return nil, err
	}

	merged := mergeRawHits(allowedSet, semanticHits, physicalHits, nameHits)
	if len(merged) == 0 {
		return res, nil
	}

	contexts, err := s.resolveMergedContexts(ctx, req.TenantID, allowedDBs, merged)
	if err != nil {
		return nil, err
	}

	if len(rerankModels) > 0 {
		merged = s.applyRerankAndTruncate(ctx, req.TenantID, query, merged, contexts, rerankModels)
	}

	buildSearchResult(res, merged, contexts)
	return res, nil
}

type embedModelGroup struct {
	modelID     string
	databaseIDs []string
	queryVector []float32
}

type rawSearchHit struct {
	DatabaseID  string
	ObjectType  string
	ObjectID    string
	Name        string
	DisplayName string
	Description string
	Content     string
	Score       float64
	Sources     []MatchSource
}

func (s *Searcher) embedByModelGroup(
	ctx context.Context,
	tenantID uint64,
	allowedDBs []string,
	dbModels map[string]string,
	query string,
) ([]embedModelGroup, error) {
	if s.vectorStore == nil || !s.vectorStore.IsAvailable() {
		return nil, nil
	}
	groupedDBs := make(map[string][]string)
	modelOrder := make([]string, 0, len(allowedDBs))
	for _, dbID := range allowedDBs {
		modelID := strings.TrimSpace(dbModels[dbID])
		if _, exists := groupedDBs[modelID]; !exists {
			modelOrder = append(modelOrder, modelID)
		}
		groupedDBs[modelID] = append(groupedDBs[modelID], dbID)
	}

	modelCtx := ensureTenantContext(ctx, tenantID)
	groups := make([]embedModelGroup, 0, len(modelOrder))
	for _, modelID := range modelOrder {
		var embedder embedding.Embedder
		if modelID != "" && s.embeddingLoader != nil {
			loaded, err := s.embeddingLoader.GetEmbeddingModel(modelCtx, modelID)
			if err != nil {
				return nil, fmt.Errorf("load embedding model %q: %w", modelID, err)
			}
			embedder = loaded
		}
		if embedder == nil {
			embedder = s.defaultEmbedder
		}
		if embedder == nil {
			continue
		}
		vec, err := embedder.Embed(modelCtx, query)
		if err != nil {
			return nil, fmt.Errorf("embed retrieval query with model %q: %w", modelID, err)
		}
		if len(vec) == 0 {
			continue
		}
		groups = append(groups, embedModelGroup{
			modelID:     modelID,
			databaseIDs: groupedDBs[modelID],
			queryVector: vec,
		})
	}
	return groups, nil
}

// 路径 A：对 ont_embeddings 中的语义对象（term / column_attribute / sql_attribute）执行余弦检索。
// 当启用 Rerank 时按 2x 候选池召回，后续精排后再截断回目标 TopK。
func (s *Searcher) searchSemanticVectors(
	ctx context.Context,
	tenantID uint64,
	allowedSet map[string]struct{},
	groups []embedModelGroup,
	objectTypes []string,
	rerankModels map[string]string,
) ([]rawSearchHit, error) {
	var all []rawSearchHit
	for _, objType := range objectTypes {
		topK := semanticTopK[objType]
		if topK <= 0 {
			topK = 5
		}
		keepCap := topK
		if len(rerankModels) > 0 {
			keepCap = topK * rerankCandidateMultiplier
		}
		var perType []rawSearchHit
		for _, grp := range groups {
			searchK := topK
			if groupHasRerank(grp.databaseIDs, rerankModels) {
				searchK = topK * rerankCandidateMultiplier
			}
			hits, err := s.vectorStore.Search(ctx, grp.queryVector, vector.SearchFilter{
				TenantID:    tenantID,
				DatabaseIDs: grp.databaseIDs,
				ObjectType:  objType,
			}, searchK)
			if err != nil {
				return nil, fmt.Errorf("search semantic embeddings (%s): %w", objType, err)
			}
			for _, h := range hits {
				if !isAllowedHit(h.DatabaseID, h.ObjectID, allowedSet) {
					continue
				}
				perType = append(perType, rawSearchHit{
					DatabaseID: h.DatabaseID,
					ObjectType: h.ObjectType,
					ObjectID:   h.ObjectID,
					Content:    h.Content,
					Score:      h.Score,
					Sources:    []MatchSource{MatchSourceSemanticVector},
				})
			}
		}
		sortRawHitsByScore(perType)
		if len(perType) > keepCap {
			perType = perType[:keepCap]
		}
		all = append(all, perType...)
	}
	return all, nil
}

func groupHasRerank(databaseIDs []string, rerankModels map[string]string) bool {
	if len(rerankModels) == 0 {
		return false
	}
	for _, dbID := range databaseIDs {
		if rerankModels[dbID] != "" {
			return true
		}
	}
	return false
}

// 路径 B：检索物理 table / column 向量，剔除已被语义层覆盖的对象，保留外键列和无 Term 桥表。
func (s *Searcher) searchUncoveredPhysicalVectors(
	ctx context.Context,
	tenantID uint64,
	allowedDBs []string,
	allowedSet map[string]struct{},
	groups []embedModelGroup,
	objectTypes []string,
) ([]rawSearchHit, error) {
	physicalTypes := derivePhysicalTypes(objectTypes)
	if len(physicalTypes) == 0 {
		return nil, nil
	}

	candidatesByType := make(map[string][]rawSearchHit, len(physicalTypes))
	tableIDs := make([]string, 0)
	columnIDs := make([]string, 0)

	for _, physType := range physicalTypes {
		searchK := physicalSearchK[physType]
		var perType []rawSearchHit
		for _, grp := range groups {
			hits, err := s.vectorStore.Search(ctx, grp.queryVector, vector.SearchFilter{
				TenantID:    tenantID,
				DatabaseIDs: grp.databaseIDs,
				ObjectType:  physType,
			}, searchK)
			if err != nil {
				return nil, fmt.Errorf("search physical embeddings (%s): %w", physType, err)
			}
			for _, h := range hits {
				if !isAllowedHit(h.DatabaseID, h.ObjectID, allowedSet) {
					continue
				}
				perType = append(perType, rawSearchHit{
					DatabaseID: h.DatabaseID,
					ObjectType: h.ObjectType,
					ObjectID:   h.ObjectID,
					Content:    h.Content,
					Score:      h.Score,
					Sources:    []MatchSource{MatchSourcePhysicalFallback},
				})
				switch physType {
				case types.OntologyObjectTypeTable:
					tableIDs = append(tableIDs, h.ObjectID)
				case types.OntologyObjectTypeColumn:
					columnIDs = append(columnIDs, h.ObjectID)
				}
			}
		}
		sortRawHitsByScore(perType)
		candidatesByType[physType] = perType
	}

	tableIDs = compactUniqueStrings(tableIDs)
	columnIDs = compactUniqueStrings(columnIDs)
	if len(tableIDs) == 0 && len(columnIDs) == 0 {
		return nil, nil
	}

	coveredTables, coveredColumns, err := s.store.FetchSemanticCoverage(ctx, tenantID, allowedDBs, tableIDs, columnIDs)
	if err != nil {
		return nil, fmt.Errorf("fetch semantic coverage: %w", err)
	}

	var kept []rawSearchHit
	for _, physType := range physicalTypes {
		limit := physicalKeepK[physType]
		count := 0
		seenID := make(map[string]struct{}, limit)
		for _, cand := range candidatesByType[physType] {
			if _, dup := seenID[cand.ObjectID]; dup {
				continue
			}
			if physType == types.OntologyObjectTypeTable {
				if _, covered := coveredTables[cand.ObjectID]; covered {
					continue
				}
			} else if physType == types.OntologyObjectTypeColumn {
				if _, covered := coveredColumns[cand.ObjectID]; covered {
					continue
				}
			}
			seenID[cand.ObjectID] = struct{}{}
			kept = append(kept, cand)
			count++
			if count >= limit {
				break
			}
		}
	}
	return kept, nil
}

// 路径 C：对整句、反引号/双引号词、标识符风格词及附加证据引号词执行名称精确/子串检索。
func (s *Searcher) searchNames(
	ctx context.Context,
	tenantID uint64,
	allowedDBs []string,
	allowedSet map[string]struct{},
	query string,
	objectTypes []string,
	extraQuotedTexts []string,
) ([]rawSearchHit, error) {
	physicalTypes := derivePhysicalTypes(objectTypes)
	nameSearchTypes := mergeUniqueSlices(objectTypes, physicalTypes)
	extraQuotedTypes := []string{
		types.OntologyObjectTypeTerm,
		types.OntologyObjectTypeColumnAttribute,
		types.OntologyObjectTypeTable,
		types.OntologyObjectTypeColumn,
	}

	type namePlan struct {
		tokenLists         [][]string
		objectTypes        []string
		includeDescription bool
	}

	var plans []namePlan

	// 1. 整条查询词元匹配语义层名称与描述
	if fullTokens := SearchTokens(query); len(fullTokens) > 0 {
		plans = append(plans, namePlan{
			tokenLists:         [][]string{fullTokens},
			objectTypes:        objectTypes,
			includeDescription: true,
		})
	}

	// 2. 查询中以反引号/双引号标出的标识符（含 schema.col 末段回退）
	queryQuoted := ExtractQuotedNames(query)
	quotedLower := make([]string, 0, len(queryQuoted))
	seenQuoted := make(map[string]struct{}, len(queryQuoted))
	for _, q := range queryQuoted {
		lower := strings.ToLower(q)
		if lower == "" {
			continue
		}
		if _, exists := seenQuoted[lower]; exists {
			continue
		}
		seenQuoted[lower] = struct{}{}
		quotedLower = append(quotedLower, lower)

		tokenLists := [][]string{{lower}}
		if idx := strings.LastIndex(lower, "."); idx >= 0 && idx+1 < len(lower) {
			tail := lower[idx+1:]
			if len([]rune(tail)) >= minPieceRunes && tail != lower {
				tokenLists = append(tokenLists, []string{tail})
			}
		}
		plans = append(plans, namePlan{
			tokenLists:         tokenLists,
			objectTypes:        nameSearchTypes,
			includeDescription: false,
		})
	}

	// 3. 查询中引号外的标识符风格词（未被已引号词包含）
	for _, word := range ExtractIdentifierWords(query) {
		wLower := strings.ToLower(word)
		if isContainedInAny(wLower, quotedLower) {
			continue
		}
		if lists := wordTokenLists(word); len(lists) > 0 {
			plans = append(plans, namePlan{
				tokenLists:         lists,
				objectTypes:        nameSearchTypes,
				includeDescription: false,
			})
		}
	}

	// 4. 附加问题/上下文中的引号标识符（不重复检索）
	for _, extraText := range extraQuotedTexts {
		for _, q := range ExtractQuotedNames(extraText) {
			lower := strings.ToLower(q)
			if lower == "" {
				continue
			}
			if _, exists := seenQuoted[lower]; exists {
				continue
			}
			seenQuoted[lower] = struct{}{}
			plans = append(plans, namePlan{
				tokenLists:         [][]string{{lower}},
				objectTypes:        extraQuotedTypes,
				includeDescription: false,
			})
		}
	}

	var out []rawSearchHit
	for _, plan := range plans {
		if len(plan.objectTypes) == 0 {
			continue
		}
		for _, tokens := range plan.tokenLists {
			if len(tokens) == 0 {
				continue
			}
			found, err := s.store.SearchByName(ctx, NameSearchQuery{
				TenantID:           tenantID,
				DatabaseIDs:        allowedDBs,
				ObjectTypes:        plan.objectTypes,
				Tokens:             tokens,
				IncludeDescription: plan.includeDescription,
				Limit:              DefaultNameSearchLimit,
			})
			if err != nil {
				return nil, fmt.Errorf("search ontology names: %w", err)
			}
			if len(found) == 0 {
				continue
			}
			for _, h := range found {
				if !isAllowedHit(h.DatabaseID, h.ObjectID, allowedSet) {
					continue
				}
				src := MatchSourceNameSubstring
				score := 0.85
				if h.Exact {
					src = MatchSourceNameExact
					score = 1.0
				}
				out = append(out, rawSearchHit{
					DatabaseID:  h.DatabaseID,
					ObjectType:  h.ObjectType,
					ObjectID:    h.ObjectID,
					Name:        h.Name,
					DisplayName: h.DisplayName,
					Description: h.Description,
					Score:       score,
					Sources:     []MatchSource{src},
				})
			}
			break
		}
	}
	return out, nil
}

func mergeRawHits(allowedSet map[string]struct{}, groups ...[]rawSearchHit) []rawSearchHit {
	type hitKey struct {
		databaseID string
		objectType string
		objectID   string
	}
	merged := make([]rawSearchHit, 0)
	indexByKey := make(map[hitKey]int)

	for _, grp := range groups {
		for _, h := range grp {
			if !isAllowedHit(h.DatabaseID, h.ObjectID, allowedSet) {
				continue
			}
			key := hitKey{
				databaseID: h.DatabaseID,
				objectType: h.ObjectType,
				objectID:   h.ObjectID,
			}
			if idx, exists := indexByKey[key]; exists {
				existing := &merged[idx]
				if h.Score > existing.Score {
					existing.Score = h.Score
				}
				if existing.Name == "" {
					existing.Name = h.Name
				}
				if existing.DisplayName == "" {
					existing.DisplayName = h.DisplayName
				}
				if existing.Description == "" {
					existing.Description = h.Description
				}
				if existing.Content == "" {
					existing.Content = h.Content
				}
				existing.Sources = mergeMatchSources(existing.Sources, h.Sources)
				continue
			}
			hCopy := h
			hCopy.Sources = mergeMatchSources(nil, h.Sources)
			indexByKey[key] = len(merged)
			merged = append(merged, hCopy)
		}
	}
	return merged
}

func (s *Searcher) resolveMergedContexts(
	ctx context.Context,
	tenantID uint64,
	allowedDBs []string,
	merged []rawSearchHit,
) (*ResolvedContexts, error) {
	var req ContextResolveRequest
	for _, h := range merged {
		switch h.ObjectType {
		case types.OntologyObjectTypeTable:
			req.TableIDs = append(req.TableIDs, h.ObjectID)
		case types.OntologyObjectTypeColumn:
			req.ColumnIDs = append(req.ColumnIDs, h.ObjectID)
		case types.OntologyObjectTypeTerm:
			req.TermIDs = append(req.TermIDs, h.ObjectID)
		case types.OntologyObjectTypeColumnAttribute:
			req.ColumnAttributeIDs = append(req.ColumnAttributeIDs, h.ObjectID)
		case types.OntologyObjectTypeSQLAttribute:
			req.SQLAttributeIDs = append(req.SQLAttributeIDs, h.ObjectID)
		}
	}
	req.TableIDs = compactUniqueStrings(req.TableIDs)
	req.ColumnIDs = compactUniqueStrings(req.ColumnIDs)
	req.TermIDs = compactUniqueStrings(req.TermIDs)
	req.ColumnAttributeIDs = compactUniqueStrings(req.ColumnAttributeIDs)
	req.SQLAttributeIDs = compactUniqueStrings(req.SQLAttributeIDs)

	resolved, err := s.store.ResolveHitContexts(ctx, tenantID, allowedDBs, req)
	if err != nil {
		return nil, fmt.Errorf("resolve ontology hit contexts: %w", err)
	}
	if resolved == nil {
		return &ResolvedContexts{}, nil
	}
	return resolved, nil
}

func (s *Searcher) applyRerankAndTruncate(
	ctx context.Context,
	tenantID uint64,
	query string,
	merged []rawSearchHit,
	contexts *ResolvedContexts,
	rerankModels map[string]string,
) []rawSearchHit {
	if s.rerankLoader == nil || len(merged) == 0 || len(rerankModels) == 0 {
		return merged
	}
	timeout := s.rerankTimeout
	if timeout <= 0 {
		timeout = DefaultRerankTimeout
	}
	modelCtx := ensureTenantContext(ctx, tenantID)

	// 按 rerank_model_id 分组收集需要重排的语义对象候选下标
	indicesByModel := make(map[string][]int)
	modelOrder := make([]string, 0)
	for i, hit := range merged {
		if !isSemanticObjectType(hit.ObjectType) {
			continue
		}
		modelID := strings.TrimSpace(rerankModels[hit.DatabaseID])
		if modelID == "" {
			continue
		}
		if _, exists := indicesByModel[modelID]; !exists {
			modelOrder = append(modelOrder, modelID)
		}
		indicesByModel[modelID] = append(indicesByModel[modelID], i)
	}

	for _, modelID := range modelOrder {
		idxs := indicesByModel[modelID]
		if len(idxs) == 0 {
			continue
		}
		reranker, err := s.rerankLoader.GetRerankModel(modelCtx, modelID)
		if err != nil || reranker == nil {
			logger.Warnf(ctx, "[OntologyRetrieval] load rerank model %q failed, degrading softly: %v", modelID, err)
			continue
		}
		maxRunes := rerank.MaxPassageRunes(reranker, query)
		docs := make([]string, len(idxs))
		for pos, hitIdx := range idxs {
			docs[pos] = clipRetrievalRunes(buildRetrievalRerankDoc(merged[hitIdx], contexts), maxRunes)
		}

		rCtx, cancel := context.WithTimeout(ctx, timeout)
		ranked, rerankErr := reranker.Rerank(rCtx, query, docs)
		cancel()
		if rerankErr != nil {
			logger.Warnf(ctx, "[OntologyRetrieval] rerank failed with model %q, degrading softly: %v", modelID, rerankErr)
			continue
		}
		if len(ranked) == 0 {
			continue
		}

		bestByPos := make(map[int]float64, len(ranked))
		for _, r := range ranked {
			if r.Index < 0 || r.Index >= len(idxs) {
				continue
			}
			if prev, exists := bestByPos[r.Index]; !exists || r.RelevanceScore > prev {
				bestByPos[r.Index] = r.RelevanceScore
			}
		}
		for pos, score := range bestByPos {
			hit := &merged[idxs[pos]]
			boosted := score
			if isCertifiedHit(*hit, contexts) {
				boosted += certifiedRerankBoost
			}
			hit.Score = boosted
		}
	}

	// 各语义对象类型分别按重排得分（叠加 certified 加权）截断至目标 TopK，同时保留精确名称命中与物理兜底项。
	out := make([]rawSearchHit, 0, len(merged))
	semanticByType := make(map[string][]rawSearchHit, 3)
	for _, h := range merged {
		if isSemanticObjectType(h.ObjectType) {
			semanticByType[h.ObjectType] = append(semanticByType[h.ObjectType], h)
			continue
		}
		out = append(out, h)
	}

	for _, objType := range []string{
		types.OntologyObjectTypeTerm,
		types.OntologyObjectTypeColumnAttribute,
		types.OntologyObjectTypeSQLAttribute,
	} {
		list := semanticByType[objType]
		if len(list) == 0 {
			continue
		}
		sort.SliceStable(list, func(i, j int) bool {
			return list[i].Score > list[j].Score
		})
		limit := semanticTopK[objType]
		if limit <= 0 || len(list) <= limit {
			out = append(out, list...)
			continue
		}
		keptSemantic := 0
		for _, item := range list {
			if hasMatchSource(item.Sources, MatchSourceNameExact) {
				out = append(out, item)
				keptSemantic++
				continue
			}
			if keptSemantic < limit {
				out = append(out, item)
				keptSemantic++
			}
		}
	}

	sortRawHitsByScore(out)
	return out
}

func isSemanticObjectType(objType string) bool {
	return objType == types.OntologyObjectTypeTerm ||
		objType == types.OntologyObjectTypeColumnAttribute ||
		objType == types.OntologyObjectTypeSQLAttribute
}

func hasMatchSource(sources []MatchSource, target MatchSource) bool {
	for _, s := range sources {
		if s == target {
			return true
		}
	}
	return false
}

func isCertifiedHit(hit rawSearchHit, contexts *ResolvedContexts) bool {
	if contexts == nil {
		return false
	}
	switch hit.ObjectType {
	case types.OntologyObjectTypeTerm:
		return contexts.Terms[hit.ObjectID].Certified
	case types.OntologyObjectTypeColumnAttribute:
		return contexts.ColumnAttributes[hit.ObjectID].Certified
	case types.OntologyObjectTypeSQLAttribute:
		return contexts.SQLAttributes[hit.ObjectID].Certified
	default:
		return false
	}
}

func buildRetrievalRerankDoc(hit rawSearchHit, contexts *ResolvedContexts) string {
	var parts []string
	if contexts != nil {
		switch hit.ObjectType {
		case types.OntologyObjectTypeTerm:
			if term, ok := contexts.Terms[hit.ObjectID]; ok {
				parts = appendNonEmpty(parts, term.Name, term.DisplayName, term.Description)
				if len(term.Synonyms) > 0 {
					parts = append(parts, "synonyms: "+strings.Join(term.Synonyms, ", "))
				}
			}
		case types.OntologyObjectTypeColumnAttribute:
			if attr, ok := contexts.ColumnAttributes[hit.ObjectID]; ok {
				colRef := strings.Trim(attr.TableName+"."+attr.ColumnName, ".")
				parts = appendNonEmpty(parts, attr.Name, colRef, attr.Description, attr.TermName)
			}
		case types.OntologyObjectTypeSQLAttribute:
			if sa, ok := contexts.SQLAttributes[hit.ObjectID]; ok {
				parts = appendNonEmpty(parts, sa.Name, sa.TermName, sa.Description, sa.SQLExpression)
			}
		}
	}
	if len(parts) == 0 {
		parts = appendNonEmpty(parts, hit.Name, hit.DisplayName, hit.Description, hit.Content)
	}
	return strings.Join(parts, " | ")
}

func appendNonEmpty(dst []string, vals ...string) []string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			dst = append(dst, trimmed)
		}
	}
	return dst
}

func clipRetrievalRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

func buildSearchResult(res *SearchResult, merged []rawSearchHit, contexts *ResolvedContexts) {
	type tableKey struct {
		databaseID string
		tableID    string
	}
	tableIdx := make(map[tableKey]int)
	colIdxByTable := make(map[tableKey]map[string]int)
	termIdxByTable := make(map[tableKey]map[string]int)

	termGlobalIdx := make(map[string]int)
	sqlAttrIdx := make(map[string]int)

	ensureTable := func(dbID, tableID string, score float64, sources []MatchSource) int {
		key := tableKey{databaseID: dbID, tableID: tableID}
		if idx, exists := tableIdx[key]; exists {
			t := &res.Tables[idx]
			if score > t.Score {
				t.Score = score
			}
			t.Sources = mergeMatchSources(t.Sources, sources)
			return idx
		}
		meta, ok := contexts.Tables[tableID]
		tm := TableMatch{
			DatabaseID: dbID,
			TableID:    tableID,
			Score:      score,
			Sources:    mergeMatchSources(nil, sources),
		}
		if ok {
			tm.SchemaID = meta.SchemaID
			tm.SchemaName = meta.SchemaName
			tm.TableName = meta.TableName
			tm.TableType = meta.TableType
			tm.PK = append([]string(nil), meta.PK...)
			tm.IsJunctionTable = meta.IsJunctionTable
			tm.RowCountEst = meta.RowCountEst
			tm.Description = meta.Description
			tm.DescriptionCertified = meta.DescriptionCertified
		}
		idx := len(res.Tables)
		tableIdx[key] = idx
		colIdxByTable[key] = make(map[string]int)
		termIdxByTable[key] = make(map[string]int)
		res.Tables = append(res.Tables, tm)
		return idx
	}

	upsertTableColumn := func(tIdx int, key tableKey, col ColumnMatch) {
		tbl := &res.Tables[tIdx]
		if cIdx, exists := colIdxByTable[key][col.ColumnID]; exists {
			existing := &tbl.MatchedColumns[cIdx]
			if col.Score > existing.Score {
				existing.Score = col.Score
			}
			existing.Sources = mergeMatchSources(existing.Sources, col.Sources)
			if existing.AttributeID == "" && col.AttributeID != "" {
				existing.AttributeID = col.AttributeID
				existing.AttributeName = col.AttributeName
				existing.AttributeDescription = col.AttributeDescription
				existing.Certified = col.Certified
			}
			if existing.DataType == "" {
				existing.DataType = col.DataType
			}
			if existing.Description == "" {
				existing.Description = col.Description
				existing.DescriptionCertified = col.DescriptionCertified
			}
			if existing.Format == "" {
				existing.Format = col.Format
			}
			return
		}
		col.Sources = mergeMatchSources(nil, col.Sources)
		colIdxByTable[key][col.ColumnID] = len(tbl.MatchedColumns)
		tbl.MatchedColumns = append(tbl.MatchedColumns, col)
	}

	for _, raw := range merged {
		hit := SearchHit{
			DatabaseID:  raw.DatabaseID,
			ObjectType:  raw.ObjectType,
			ObjectID:    raw.ObjectID,
			Name:        raw.Name,
			DisplayName: raw.DisplayName,
			Description: raw.Description,
			Content:     raw.Content,
			Score:       raw.Score,
			Sources:     mergeMatchSources(nil, raw.Sources),
		}

		switch raw.ObjectType {
		case types.OntologyObjectTypeTable:
			if tbl, ok := contexts.Tables[raw.ObjectID]; ok {
				hit.Name = tbl.TableName
				hit.Description = tbl.Description
				hit.Certified = tbl.DescriptionCertified
				hit.TableID = tbl.TableID
				hit.SchemaName = tbl.SchemaName
				hit.TableName = tbl.TableName
			}
			ensureTable(raw.DatabaseID, raw.ObjectID, raw.Score, raw.Sources)

		case types.OntologyObjectTypeColumn:
			col, ok := contexts.Columns[raw.ObjectID]
			if ok {
				hit.Name = col.ColumnName
				hit.Description = col.Description
				hit.Certified = col.DescriptionCertified
				hit.TableID = col.TableID
				hit.SchemaName = col.SchemaName
				hit.TableName = col.TableName
				hit.ColumnID = col.ColumnID
				hit.ColumnName = col.ColumnName
				if col.TableID != "" {
					tIdx := ensureTable(raw.DatabaseID, col.TableID, raw.Score, raw.Sources)
					upsertTableColumn(tIdx, tableKey{databaseID: raw.DatabaseID, tableID: col.TableID}, ColumnMatch{
						ColumnID:             col.ColumnID,
						ColumnName:           col.ColumnName,
						DataType:             col.DataType,
						Description:          col.Description,
						DescriptionCertified: col.DescriptionCertified,
						IsNotUseful:          col.IsNotUseful,
						Format:               col.Format,
						Score:                raw.Score,
						Sources:              raw.Sources,
					})
				}
			}

		case types.OntologyObjectTypeTerm:
			term, ok := contexts.Terms[raw.ObjectID]
			if ok {
				hit.Name = term.Name
				hit.DisplayName = term.DisplayName
				hit.Description = term.Description
				hit.Certified = term.Certified
				hit.TermID = term.TermID
				hit.TermName = term.Name
				hit.Synonyms = append([]string(nil), term.Synonyms...)
				tableIDs := term.TableIDs
				if len(tableIDs) > DefaultTermTableLimit {
					tableIDs = tableIDs[:DefaultTermTableLimit]
				}
				hit.TableIDs = append([]string(nil), tableIDs...)

				tm := TermMatch{
					TermID:           term.TermID,
					DatabaseID:       raw.DatabaseID,
					Name:             term.Name,
					DisplayName:      term.DisplayName,
					Description:      term.Description,
					Synonyms:         append([]string(nil), term.Synonyms...),
					GenerationStatus: term.GenerationStatus,
					Certified:        term.Certified,
					Score:            raw.Score,
					Sources:          mergeMatchSources(nil, raw.Sources),
					TableIDs:         append([]string(nil), tableIDs...),
				}
				if idx, exists := termGlobalIdx[term.TermID]; exists {
					existing := &res.Terms[idx]
					if tm.Score > existing.Score {
						existing.Score = tm.Score
					}
					existing.Sources = mergeMatchSources(existing.Sources, tm.Sources)
				} else {
					termGlobalIdx[term.TermID] = len(res.Terms)
					res.Terms = append(res.Terms, tm)
				}

				for _, tid := range tableIDs {
					tIdx := ensureTable(raw.DatabaseID, tid, raw.Score, raw.Sources)
					key := tableKey{databaseID: raw.DatabaseID, tableID: tid}
					if _, exists := termIdxByTable[key][term.TermID]; !exists {
						termIdxByTable[key][term.TermID] = len(res.Tables[tIdx].MatchedTerms)
						res.Tables[tIdx].MatchedTerms = append(res.Tables[tIdx].MatchedTerms, tm)
					}
				}
			}

		case types.OntologyObjectTypeColumnAttribute:
			attr, ok := contexts.ColumnAttributes[raw.ObjectID]
			if ok {
				hit.Name = attr.Name
				hit.Description = attr.Description
				hit.Certified = attr.Certified
				hit.TableID = attr.TableID
				hit.SchemaName = attr.SchemaName
				hit.TableName = attr.TableName
				hit.ColumnID = attr.ColumnID
				hit.ColumnName = attr.ColumnName
				hit.TermID = attr.TermID
				hit.TermName = attr.TermName

				if attr.TableID != "" && attr.ColumnID != "" {
					tIdx := ensureTable(raw.DatabaseID, attr.TableID, raw.Score, raw.Sources)
					colMeta := contexts.Columns[attr.ColumnID]
					upsertTableColumn(tIdx, tableKey{databaseID: raw.DatabaseID, tableID: attr.TableID}, ColumnMatch{
						ColumnID:             attr.ColumnID,
						ColumnName:           firstNonEmpty(colMeta.ColumnName, attr.ColumnName),
						DataType:             colMeta.DataType,
						Description:          colMeta.Description,
						DescriptionCertified: colMeta.DescriptionCertified,
						IsNotUseful:          colMeta.IsNotUseful,
						Format:               colMeta.Format,
						Score:                raw.Score,
						Sources:              raw.Sources,
						AttributeID:          attr.AttributeID,
						AttributeName:        attr.Name,
						AttributeDescription: attr.Description,
						Certified:            attr.Certified,
					})
				}
			}

		case types.OntologyObjectTypeSQLAttribute:
			sqlAttr, ok := contexts.SQLAttributes[raw.ObjectID]
			if ok {
				hit.Name = sqlAttr.Name
				hit.Description = sqlAttr.Description
				hit.Certified = sqlAttr.Certified
				hit.TermID = sqlAttr.TermID
				hit.TermName = sqlAttr.TermName
				hit.SQLExpression = sqlAttr.SQLExpression

				sm := SQLAttributeMatch{
					AttributeID:   sqlAttr.AttributeID,
					DatabaseID:    raw.DatabaseID,
					TermID:        sqlAttr.TermID,
					TermName:      sqlAttr.TermName,
					Name:          sqlAttr.Name,
					Description:   sqlAttr.Description,
					SQLExpression: sqlAttr.SQLExpression,
					Certified:     sqlAttr.Certified,
					Score:         raw.Score,
					Sources:       mergeMatchSources(nil, raw.Sources),
				}
				if idx, exists := sqlAttrIdx[sqlAttr.AttributeID]; exists {
					existing := &res.SQLAttributes[idx]
					if sm.Score > existing.Score {
						existing.Score = sm.Score
					}
					existing.Sources = mergeMatchSources(existing.Sources, sm.Sources)
				} else {
					sqlAttrIdx[sqlAttr.AttributeID] = len(res.SQLAttributes)
					res.SQLAttributes = append(res.SQLAttributes, sm)
				}
			}
		}

		res.Hits = append(res.Hits, hit)
	}

	// 认证过的 SQL 指标排在最前，同级按相似度降序。
	sort.SliceStable(res.SQLAttributes, func(i, j int) bool {
		if res.SQLAttributes[i].Certified != res.SQLAttributes[j].Certified {
			return res.SQLAttributes[i].Certified
		}
		return res.SQLAttributes[i].Score > res.SQLAttributes[j].Score
	})
}

func derivePhysicalTypes(objectTypes []string) []string {
	out := make([]string, 0, len(semanticToPhysicalType))
	seen := make(map[string]struct{}, len(semanticToPhysicalType))
	for _, ot := range objectTypes {
		phys, ok := semanticToPhysicalType[ot]
		if !ok {
			continue
		}
		if _, exists := seen[phys]; exists {
			continue
		}
		seen[phys] = struct{}{}
		out = append(out, phys)
	}
	return out
}

func isAllowedHit(dbID, objectID string, allowedSet map[string]struct{}) bool {
	if strings.TrimSpace(objectID) == "" {
		return false
	}
	_, ok := allowedSet[strings.TrimSpace(dbID)]
	return ok
}

func isContainedInAny(word string, quoted []string) bool {
	for _, q := range quoted {
		if strings.Contains(q, word) {
			return true
		}
	}
	return false
}

func sortRawHitsByScore(hits []rawSearchHit) {
	sort.SliceStable(hits, func(i, j int) bool {
		return hits[i].Score > hits[j].Score
	})
}

func mergeMatchSources(base, extra []MatchSource) []MatchSource {
	seen := make(map[MatchSource]struct{}, len(base)+len(extra))
	out := make([]MatchSource, 0, len(base)+len(extra))
	for _, s := range base {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	for _, s := range extra {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func mergeUniqueSlices(a, b []string) []string {
	all := make([]string, 0, len(a)+len(b))
	all = append(all, a...)
	all = append(all, b...)
	return compactUniqueStrings(all)
}

func compactUniqueStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func ensureTenantContext(ctx context.Context, tenantID uint64) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Value(types.TenantIDContextKey).(uint64); ok {
		return ctx
	}
	return context.WithValue(ctx, types.TenantIDContextKey, tenantID)
}

// ---------------------------------------------------------------------------
// PostgreSQL SearchStore 实现（含 SQLite / Lite 模式安全降级）
// ---------------------------------------------------------------------------

type pgSearchStore struct {
	db *gorm.DB
}

// NewPostgresSearchStore 创建基于 PostgreSQL 的在线本体检索存储。
// 非 PostgreSQL 环境（如 SQLite Lite 模式）安全降级，所有方法返回 types.ErrOntologyUnavailable。
func NewPostgresSearchStore(db *gorm.DB) SearchStore {
	return &pgSearchStore{db: db}
}

func (s *pgSearchStore) IsAvailable() bool {
	return s != nil && s.db != nil && s.db.Dialector != nil && s.db.Dialector.Name() == "postgres"
}

func (s *pgSearchStore) ListDatabaseEmbeddingModels(
	ctx context.Context,
	tenantID uint64,
	databaseIDs []string,
) (map[string]string, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbIDs := compactUniqueStrings(databaseIDs)
	if tenantID == 0 || len(dbIDs) == 0 {
		return map[string]string{}, nil
	}
	var rows []struct {
		ID               string `gorm:"column:id"`
		EmbeddingModelID string `gorm:"column:embedding_model_id"`
	}
	if err := s.db.WithContext(ctx).
		Table("ont_databases").
		Select("id, embedding_model_id").
		Where("tenant_id = ? AND id IN ?", tenantID, dbIDs).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("query ontology database embedding models: %w", err)
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.ID] = strings.TrimSpace(r.EmbeddingModelID)
	}
	return out, nil
}

func (s *pgSearchStore) ListDatabaseRerankModels(
	ctx context.Context,
	tenantID uint64,
	databaseIDs []string,
) (map[string]string, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbIDs := compactUniqueStrings(databaseIDs)
	if tenantID == 0 || len(dbIDs) == 0 {
		return map[string]string{}, nil
	}
	var rows []struct {
		ID            string `gorm:"column:id"`
		RerankModelID string `gorm:"column:rerank_model_id"`
	}
	if err := s.db.WithContext(ctx).
		Table("ont_databases").
		Select("id, rerank_model_id").
		Where("tenant_id = ? AND id IN ?", tenantID, dbIDs).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("query ontology database rerank models: %w", err)
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.ID] = strings.TrimSpace(r.RerankModelID)
	}
	return out, nil
}

func (s *pgSearchStore) FetchSemanticCoverage(
	ctx context.Context,
	tenantID uint64,
	databaseIDs []string,
	tableIDs, columnIDs []string,
) (map[string]struct{}, map[string]struct{}, error) {
	if !s.IsAvailable() {
		return nil, nil, types.ErrOntologyUnavailable
	}
	coveredTables := make(map[string]struct{})
	coveredColumns := make(map[string]struct{})

	dbIDs := compactUniqueStrings(databaseIDs)
	tIDs := compactUniqueStrings(tableIDs)
	cIDs := compactUniqueStrings(columnIDs)
	if tenantID == 0 || len(dbIDs) == 0 {
		return coveredTables, coveredColumns, nil
	}

	if len(tIDs) > 0 {
		var tblRows []string
		if err := s.db.WithContext(ctx).
			Table("ont_table_terms AS tt").
			Select("DISTINCT tt.table_id").
			Joins("JOIN ont_terms AS t ON t.id = tt.term_id").
			Where("tt.tenant_id = ? AND t.tenant_id = ? AND t.database_id IN ? AND tt.table_id IN ?",
				tenantID, tenantID, dbIDs, tIDs).
			Pluck("tt.table_id", &tblRows).Error; err != nil {
			return nil, nil, fmt.Errorf("query covered ontology tables: %w", err)
		}
		for _, id := range tblRows {
			coveredTables[id] = struct{}{}
		}
	}

	if len(cIDs) > 0 {
		var colRows []string
		if err := s.db.WithContext(ctx).
			Table("ont_column_attributes").
			Select("DISTINCT column_id").
			Where("tenant_id = ? AND database_id IN ? AND column_id IN ?", tenantID, dbIDs, cIDs).
			Pluck("column_id", &colRows).Error; err != nil {
			return nil, nil, fmt.Errorf("query covered ontology columns: %w", err)
		}
		for _, id := range colRows {
			coveredColumns[id] = struct{}{}
		}
	}

	return coveredTables, coveredColumns, nil
}

func (s *pgSearchStore) SearchByName(ctx context.Context, req NameSearchQuery) ([]NameHit, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbIDs := compactUniqueStrings(req.DatabaseIDs)
	objTypes := compactUniqueStrings(req.ObjectTypes)
	tokens := compactUniqueStrings(req.Tokens)
	if req.TenantID == 0 || len(dbIDs) == 0 || len(objTypes) == 0 || len(tokens) == 0 {
		return []NameHit{}, nil
	}
	limit := req.Limit
	if limit <= 0 {
		limit = DefaultNameSearchLimit
	}

	exactProbe := strings.ToLower(strings.Join(tokens, " "))
	hits := make([]NameHit, 0, limit)

	for _, objType := range objTypes {
		perTypeHits, err := s.searchNameByObjectType(ctx, req.TenantID, dbIDs, objType, tokens, req.IncludeDescription, exactProbe, limit)
		if err != nil {
			return nil, err
		}
		hits = append(hits, perTypeHits...)
	}

	// 精确匹配与更短名称优先排序后统一截断
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Exact != hits[j].Exact {
			return hits[i].Exact
		}
		return len(hits[i].Name) < len(hits[j].Name)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func (s *pgSearchStore) searchNameByObjectType(
	ctx context.Context,
	tenantID uint64,
	dbIDs []string,
	objType string,
	tokens []string,
	includeDescription bool,
	exactProbe string,
	limit int,
) ([]NameHit, error) {
	var rows []struct {
		DatabaseID  string `gorm:"column:database_id"`
		ObjectID    string `gorm:"column:id"`
		Name        string `gorm:"column:name"`
		DisplayName string `gorm:"column:display_name"`
		Description string `gorm:"column:description"`
	}

	var q *gorm.DB
	switch objType {
	case types.OntologyObjectTypeTable:
		q = s.db.WithContext(ctx).Table("ont_tables").
			Select("database_id, id, name, '' AS display_name, description").
			Where("tenant_id = ? AND database_id IN ?", tenantID, dbIDs)
		q = applyFieldTokenFilter(q, "name", "description", "", tokens, includeDescription)

	case types.OntologyObjectTypeColumn:
		q = s.db.WithContext(ctx).Table("ont_columns").
			Select("database_id, id, name, '' AS display_name, description").
			Where("tenant_id = ? AND database_id IN ?", tenantID, dbIDs)
		q = applyFieldTokenFilter(q, "name", "description", "", tokens, includeDescription)

	case types.OntologyObjectTypeTerm:
		q = s.db.WithContext(ctx).Table("ont_terms").
			Select("database_id, id, name, display_name, description").
			Where("tenant_id = ? AND database_id IN ?", tenantID, dbIDs)
		q = applyTermTokenFilter(q, tokens, includeDescription)

	case types.OntologyObjectTypeColumnAttribute:
		q = s.db.WithContext(ctx).Table("ont_column_attributes").
			Select("database_id, id, name, '' AS display_name, description").
			Where("tenant_id = ? AND database_id IN ?", tenantID, dbIDs)
		q = applyFieldTokenFilter(q, "name", "description", "", tokens, includeDescription)

	case types.OntologyObjectTypeSQLAttribute:
		q = s.db.WithContext(ctx).Table("ont_sql_attributes").
			Select("database_id, id, name, '' AS display_name, description").
			Where("tenant_id = ? AND database_id IN ?", tenantID, dbIDs)
		q = applyFieldTokenFilter(q, "name", "description", "", tokens, includeDescription)

	default:
		return nil, nil
	}

	if err := q.Order("LENGTH(name) ASC, name ASC").Limit(limit).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("search ontology %s by name: %w", objType, err)
	}

	out := make([]NameHit, 0, len(rows))
	for _, r := range rows {
		exact := strings.EqualFold(r.Name, exactProbe) ||
			(r.DisplayName != "" && strings.EqualFold(r.DisplayName, exactProbe))
		out = append(out, NameHit{
			DatabaseID:  r.DatabaseID,
			ObjectType:  objType,
			ObjectID:    r.ObjectID,
			Name:        r.Name,
			DisplayName: r.DisplayName,
			Description: r.Description,
			Exact:       exact,
		})
	}
	return out, nil
}

// applyFieldTokenFilter 保证所有 token 必须同时出现在 name（或 displayName）或同时出现在 description，
// 禁止跨字段拼凑误命中。
func applyFieldTokenFilter(
	q *gorm.DB,
	nameCol, descCol, displayCol string,
	tokens []string,
	includeDescription bool,
) *gorm.DB {
	nameCond, nameArgs := buildAllTokensLikeExpr(nameCol, tokens)
	clauses := []string{nameCond}
	args := append([]any{}, nameArgs...)

	if displayCol != "" {
		dispCond, dispArgs := buildAllTokensLikeExpr(displayCol, tokens)
		clauses = append(clauses, dispCond)
		args = append(args, dispArgs...)
	}
	if includeDescription && descCol != "" {
		descCond, descArgs := buildAllTokensLikeExpr(descCol, tokens)
		clauses = append(clauses, descCond)
		args = append(args, descArgs...)
	}
	return q.Where("("+strings.Join(clauses, " OR ")+")", args...)
}

func applyTermTokenFilter(q *gorm.DB, tokens []string, includeDescription bool) *gorm.DB {
	nameCond, nameArgs := buildAllTokensLikeExpr("name", tokens)
	dispCond, dispArgs := buildAllTokensLikeExpr("display_name", tokens)

	clauses := []string{nameCond, dispCond}
	args := make([]any, 0, len(nameArgs)+len(dispArgs)+len(tokens)*2)
	args = append(args, nameArgs...)
	args = append(args, dispArgs...)

	if synCond, synArgs := buildSynonymWholeWordExpr(tokens); synCond != "" {
		clauses = append(clauses, synCond)
		args = append(args, synArgs...)
	}
	if includeDescription {
		descCond, descArgs := buildAllTokensLikeExpr("description", tokens)
		clauses = append(clauses, descCond)
		args = append(args, descArgs...)
	}
	return q.Where("("+strings.Join(clauses, " OR ")+")", args...)
}

func buildAllTokensLikeExpr(col string, tokens []string) (string, []any) {
	parts := make([]string, 0, len(tokens))
	args := make([]any, 0, len(tokens))
	for _, tok := range tokens {
		parts = append(parts, col+` ILIKE ? ESCAPE '\'`)
		args = append(args, likeContainsPattern(tok))
	}
	return "(" + strings.Join(parts, " AND ") + ")", args
}

// buildSynonymWholeWordExpr 对 Term.synonyms（JSONB 字符串数组）执行整词匹配，
// 避免仅输入前缀碎片误触发同义词噪音（对齐 auto-ontology dal/search.py）。
func buildSynonymWholeWordExpr(tokens []string) (string, []any) {
	var wordTokens []string
	var nonASCIITokens []string
	for _, tok := range tokens {
		lower := strings.ToLower(strings.TrimSpace(tok))
		if lower == "" {
			continue
		}
		if asciiWordRegexp.MatchString(lower) {
			wordTokens = append(wordTokens, lower)
			continue
		}
		if words := alnumWordRegexp.FindAllString(lower, -1); len(words) > 0 && isPureASCIIOrPunct(lower) {
			wordTokens = append(wordTokens, words...)
		} else {
			nonASCIITokens = append(nonASCIITokens, lower)
		}
	}

	if len(wordTokens) == 0 && len(nonASCIITokens) == 0 {
		return "", nil
	}

	conds := make([]string, 0, len(wordTokens)+len(nonASCIITokens))
	args := make([]any, 0, len(wordTokens)+len(nonASCIITokens))
	for _, tok := range wordTokens {
		conds = append(conds, "syn ~* ?")
		args = append(args, `(^|[^a-z0-9])`+regexp.QuoteMeta(tok)+`([^a-z0-9]|$)`)
	}
	for _, tok := range nonASCIITokens {
		conds = append(conds, `syn ILIKE ? ESCAPE '\'`)
		args = append(args, likeContainsPattern(tok))
	}
	expr := "EXISTS (SELECT 1 FROM jsonb_array_elements_text(synonyms) AS syn WHERE " + strings.Join(conds, " AND ") + ")"
	return expr, args
}

func isPureASCIIOrPunct(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}

func likeContainsPattern(token string) string {
	escaped := strings.ReplaceAll(token, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `%`, `\%`)
	escaped = strings.ReplaceAll(escaped, `_`, `\_`)
	return "%" + escaped + "%"
}

func (s *pgSearchStore) ResolveHitContexts(
	ctx context.Context,
	tenantID uint64,
	databaseIDs []string,
	req ContextResolveRequest,
) (*ResolvedContexts, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	out := &ResolvedContexts{
		Tables:           make(map[string]ResolvedTable),
		Columns:          make(map[string]ResolvedColumn),
		Terms:            make(map[string]ResolvedTerm),
		ColumnAttributes: make(map[string]ResolvedColumnAttribute),
		SQLAttributes:    make(map[string]ResolvedSQLAttribute),
	}
	dbIDs := compactUniqueStrings(databaseIDs)
	if tenantID == 0 || len(dbIDs) == 0 {
		return out, nil
	}

	extraTableIDs := make([]string, 0)
	extraColumnIDs := make([]string, 0)

	// 1. 解析 Term 及其代表表（ont_table_terms JOIN ont_tables）
	termIDs := compactUniqueStrings(req.TermIDs)
	if len(termIDs) > 0 {
		var terms []types.OntologyTerm
		if err := s.db.WithContext(ctx).
			Where("tenant_id = ? AND database_id IN ? AND id IN ?", tenantID, dbIDs, termIDs).
			Find(&terms).Error; err != nil {
			return nil, fmt.Errorf("resolve ontology terms: %w", err)
		}
		var links []struct {
			TermID  string `gorm:"column:term_id"`
			TableID string `gorm:"column:table_id"`
		}
		if err := s.db.WithContext(ctx).
			Table("ont_table_terms AS tt").
			Select("tt.term_id, tt.table_id").
			Joins("JOIN ont_tables AS tbl ON tbl.id = tt.table_id").
			Where("tt.tenant_id = ? AND tbl.tenant_id = ? AND tbl.database_id IN ? AND tt.term_id IN ?",
				tenantID, tenantID, dbIDs, termIDs).
			Order("tbl.name ASC").
			Scan(&links).Error; err != nil {
			return nil, fmt.Errorf("resolve ontology term table links: %w", err)
		}
		tablesByTerm := make(map[string][]string)
		for _, lk := range links {
			tablesByTerm[lk.TermID] = append(tablesByTerm[lk.TermID], lk.TableID)
			extraTableIDs = append(extraTableIDs, lk.TableID)
		}
		for _, t := range terms {
			out.Terms[t.ID] = ResolvedTerm{
				DatabaseID:       t.DatabaseID,
				TermID:           t.ID,
				Name:             t.Name,
				DisplayName:      t.DisplayName,
				Description:      t.Description,
				Synonyms:         []string(t.Synonyms),
				GenerationStatus: t.GenerationStatus,
				Certified:        t.Certified,
				TableIDs:         tablesByTerm[t.ID],
			}
		}
	}

	// 2. 解析 ColumnAttribute 及其所属列/表/Schema/Term
	attrIDs := compactUniqueStrings(req.ColumnAttributeIDs)
	if len(attrIDs) > 0 {
		var attrRows []struct {
			DatabaseID  string `gorm:"column:database_id"`
			AttributeID string `gorm:"column:id"`
			TermID      string `gorm:"column:term_id"`
			TermName    string `gorm:"column:term_name"`
			ColumnID    string `gorm:"column:column_id"`
			TableID     string `gorm:"column:table_id"`
			SchemaName  string `gorm:"column:schema_name"`
			TableName   string `gorm:"column:table_name"`
			ColumnName  string `gorm:"column:column_name"`
			Name        string `gorm:"column:name"`
			Description string `gorm:"column:description"`
			Certified   bool   `gorm:"column:certified"`
		}
		if err := s.db.WithContext(ctx).
			Table("ont_column_attributes AS ca").
			Select("ca.database_id, ca.id, ca.term_id, COALESCE(tm.name, '') AS term_name, ca.column_id, c.table_id, COALESCE(sc.name, '') AS schema_name, tbl.name AS table_name, c.name AS column_name, ca.name, ca.description, ca.certified").
			Joins("JOIN ont_columns AS c ON c.id = ca.column_id AND c.tenant_id = ca.tenant_id").
			Joins("JOIN ont_tables AS tbl ON tbl.id = c.table_id AND tbl.tenant_id = ca.tenant_id").
			Joins("LEFT JOIN ont_schemas AS sc ON sc.id = tbl.schema_id AND sc.tenant_id = ca.tenant_id").
			Joins("LEFT JOIN ont_terms AS tm ON tm.id = ca.term_id AND tm.tenant_id = ca.tenant_id").
			Where("ca.tenant_id = ? AND ca.database_id IN ? AND ca.id IN ?", tenantID, dbIDs, attrIDs).
			Scan(&attrRows).Error; err != nil {
			return nil, fmt.Errorf("resolve ontology column attributes: %w", err)
		}
		for _, r := range attrRows {
			out.ColumnAttributes[r.AttributeID] = ResolvedColumnAttribute{
				DatabaseID:  r.DatabaseID,
				AttributeID: r.AttributeID,
				TermID:      r.TermID,
				TermName:    r.TermName,
				ColumnID:    r.ColumnID,
				TableID:     r.TableID,
				SchemaName:  r.SchemaName,
				TableName:   r.TableName,
				ColumnName:  r.ColumnName,
				Name:        r.Name,
				Description: r.Description,
				Certified:   r.Certified,
			}
			extraTableIDs = append(extraTableIDs, r.TableID)
			extraColumnIDs = append(extraColumnIDs, r.ColumnID)
		}
	}

	// 3. 解析 SQLAttribute 及关联 Term 名称
	sqlAttrIDs := compactUniqueStrings(req.SQLAttributeIDs)
	if len(sqlAttrIDs) > 0 {
		var sqlRows []struct {
			DatabaseID    string `gorm:"column:database_id"`
			AttributeID   string `gorm:"column:id"`
			TermID        string `gorm:"column:term_id"`
			TermName      string `gorm:"column:term_name"`
			Name          string `gorm:"column:name"`
			Description   string `gorm:"column:description"`
			SQLExpression string `gorm:"column:sql_expression"`
			Certified     bool   `gorm:"column:certified"`
		}
		if err := s.db.WithContext(ctx).
			Table("ont_sql_attributes AS sa").
			Select("sa.database_id, sa.id, sa.term_id, COALESCE(tm.name, '') AS term_name, sa.name, sa.description, sa.sql_expression, sa.certified").
			Joins("LEFT JOIN ont_terms AS tm ON tm.id = sa.term_id AND tm.tenant_id = sa.tenant_id").
			Where("sa.tenant_id = ? AND sa.database_id IN ? AND sa.id IN ?", tenantID, dbIDs, sqlAttrIDs).
			Scan(&sqlRows).Error; err != nil {
			return nil, fmt.Errorf("resolve ontology sql attributes: %w", err)
		}
		for _, r := range sqlRows {
			out.SQLAttributes[r.AttributeID] = ResolvedSQLAttribute{
				DatabaseID:    r.DatabaseID,
				AttributeID:   r.AttributeID,
				TermID:        r.TermID,
				TermName:      r.TermName,
				Name:          r.Name,
				Description:   r.Description,
				SQLExpression: r.SQLExpression,
				Certified:     r.Certified,
			}
		}
	}

	// 4. 解析所有直接命中及关联到的物理列
	allColumnIDs := mergeUniqueSlices(req.ColumnIDs, extraColumnIDs)
	if len(allColumnIDs) > 0 {
		var colRows []struct {
			DatabaseID           string `gorm:"column:database_id"`
			SchemaName           string `gorm:"column:schema_name"`
			TableID              string `gorm:"column:table_id"`
			TableName            string `gorm:"column:table_name"`
			ColumnID             string `gorm:"column:id"`
			ColumnName           string `gorm:"column:name"`
			DataType             string `gorm:"column:data_type"`
			Description          string `gorm:"column:description"`
			DescriptionCertified bool   `gorm:"column:description_certified"`
			IsNotUseful          bool   `gorm:"column:is_not_useful"`
			Format               string `gorm:"column:format"`
		}
		if err := s.db.WithContext(ctx).
			Table("ont_columns AS c").
			Select("c.database_id, COALESCE(sc.name, '') AS schema_name, c.table_id, tbl.name AS table_name, c.id, c.name, c.data_type, c.description, c.description_certified, c.is_not_useful, c.format").
			Joins("JOIN ont_tables AS tbl ON tbl.id = c.table_id AND tbl.tenant_id = c.tenant_id").
			Joins("LEFT JOIN ont_schemas AS sc ON sc.id = tbl.schema_id AND sc.tenant_id = c.tenant_id").
			Where("c.tenant_id = ? AND c.database_id IN ? AND c.id IN ?", tenantID, dbIDs, allColumnIDs).
			Scan(&colRows).Error; err != nil {
			return nil, fmt.Errorf("resolve ontology columns: %w", err)
		}
		for _, r := range colRows {
			out.Columns[r.ColumnID] = ResolvedColumn{
				DatabaseID:           r.DatabaseID,
				SchemaName:           r.SchemaName,
				TableID:              r.TableID,
				TableName:            r.TableName,
				ColumnID:             r.ColumnID,
				ColumnName:           r.ColumnName,
				DataType:             r.DataType,
				Description:          r.Description,
				DescriptionCertified: r.DescriptionCertified,
				IsNotUseful:          r.IsNotUseful,
				Format:               r.Format,
			}
			extraTableIDs = append(extraTableIDs, r.TableID)
		}
	}

	// 5. 解析所有直接命中及关联到的物理表
	allTableIDs := mergeUniqueSlices(req.TableIDs, extraTableIDs)
	if len(allTableIDs) > 0 {
		var tblRows []struct {
			DatabaseID           string                   `gorm:"column:database_id"`
			SchemaID             string                   `gorm:"column:schema_id"`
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
			Select("tbl.database_id, tbl.schema_id, COALESCE(sc.name, '') AS schema_name, tbl.id, tbl.name, tbl.table_type, tbl.pk, tbl.is_junction_table, tbl.row_count_est, tbl.description, tbl.description_certified").
			Joins("LEFT JOIN ont_schemas AS sc ON sc.id = tbl.schema_id AND sc.tenant_id = tbl.tenant_id").
			Where("tbl.tenant_id = ? AND tbl.database_id IN ? AND tbl.id IN ?", tenantID, dbIDs, allTableIDs).
			Scan(&tblRows).Error; err != nil {
			return nil, fmt.Errorf("resolve ontology tables: %w", err)
		}
		for _, r := range tblRows {
			out.Tables[r.TableID] = ResolvedTable{
				DatabaseID:           r.DatabaseID,
				SchemaID:             r.SchemaID,
				SchemaName:           r.SchemaName,
				TableID:              r.TableID,
				TableName:            r.TableName,
				TableType:            r.TableType,
				PK:                   []string(r.PK),
				IsJunctionTable:      r.IsJunctionTable,
				RowCountEst:          r.RowCountEst,
				Description:          r.Description,
				DescriptionCertified: r.DescriptionCertified,
			}
		}
	}

	return out, nil
}

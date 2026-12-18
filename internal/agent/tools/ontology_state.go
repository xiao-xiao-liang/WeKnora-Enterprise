package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/retrieval"
	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	// DefaultOntologyMaxSQLRuns 是单轮 ReAct 对话允许执行的外部 SQL 次数上限。
	DefaultOntologyMaxSQLRuns = 10
	// DefaultOntologyMaxRunRows 是单次只读 SQL 返回的最大行数硬上限。
	DefaultOntologyMaxRunRows = connector.DefaultMaxRows
	// DefaultOntologyQueryTimeout 是单次只读 SQL 执行超时时间。
	DefaultOntologyQueryTimeout = connector.DefaultQueryTimeout
	// OntologyDisplayTypeQueryResult 标识前端 ResultCard 渲染的智能问数结构化负载类型。
	OntologyDisplayTypeQueryResult = "ontology_query_result"
)

// OntologyDatabaseMeta 描述当前会话允许访问的外部业务数据库基础元信息。
type OntologyDatabaseMeta struct {
	ID          string
	Name        string
	Dialect     string
	Description string
}

// OntologyRetriever 抽象在线混合检索与图扩展能力，默认由 *retrieval.Retriever 满足。
type OntologyRetriever interface {
	Retrieve(ctx context.Context, req retrieval.RetrieveRequest) (*retrieval.RetrieveResult, error)
}

var _ OntologyRetriever = (*retrieval.Retriever)(nil)

// OntologySQLExecutor 抽象外部业务库的只读连接开启与目录/画像加载能力。
type OntologySQLExecutor interface {
	OpenConnector(ctx context.Context, tenantID uint64, databaseID string) (connector.Connector, error)
	LoadCatalogAndProfiles(ctx context.Context, tenantID uint64, databaseID string) (sqlguard.Catalog, sqlguard.KeyProfileLookup, error)
}

// OntologyPIIPolicyLoader 为可选扩展接口，用于在同一次元数据加载中同时构建 PII 策略表。
type OntologyPIIPolicyLoader interface {
	LoadCatalogProfilesAndPII(ctx context.Context, tenantID uint64, databaseID string) (sqlguard.Catalog, sqlguard.KeyProfileLookup, sqlguard.PIIPolicyLookup, error)
}

var _ OntologyPIIPolicyLoader = (*serviceOntologySQLExecutor)(nil)

// serviceOntologySQLExecutor 基于 OntologyDatabaseService 与 OntologyCatalogRepository 提供默认实现。
type serviceOntologySQLExecutor struct {
	dbService   interfaces.OntologyDatabaseService
	catalogRepo interfaces.OntologyCatalogRepository
}

// NewServiceOntologySQLExecutor 创建面向真实业务库服务的只读执行与目录加载器。
func NewServiceOntologySQLExecutor(
	dbService interfaces.OntologyDatabaseService,
	catalogRepo interfaces.OntologyCatalogRepository,
) OntologySQLExecutor {
	return &serviceOntologySQLExecutor{
		dbService:   dbService,
		catalogRepo: catalogRepo,
	}
}

func (e *serviceOntologySQLExecutor) OpenConnector(ctx context.Context, tenantID uint64, databaseID string) (connector.Connector, error) {
	if e == nil || e.dbService == nil || !e.dbService.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	return e.dbService.OpenConnector(ctx, tenantID, databaseID)
}

func (e *serviceOntologySQLExecutor) LoadCatalogAndProfiles(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
) (sqlguard.Catalog, sqlguard.KeyProfileLookup, error) {
	cat, prof, _, err := e.LoadCatalogProfilesAndPII(ctx, tenantID, databaseID)
	return cat, prof, err
}

func (e *serviceOntologySQLExecutor) LoadCatalogProfilesAndPII(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
) (sqlguard.Catalog, sqlguard.KeyProfileLookup, sqlguard.PIIPolicyLookup, error) {
	if e == nil || e.catalogRepo == nil || !e.catalogRepo.IsAvailable() {
		return nil, nil, nil, types.ErrOntologyUnavailable
	}
	schemas, err := e.catalogRepo.ListSchemas(ctx, tenantID, databaseID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load ontology schemas: %w", err)
	}
	tables, err := e.catalogRepo.ListTables(ctx, tenantID, databaseID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load ontology tables: %w", err)
	}
	columns, err := e.catalogRepo.ListColumnsByDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load ontology columns: %w", err)
	}
	return BuildStaticCatalogAndProfiles(schemas, tables, columns),
		BuildStaticKeyProfiles(schemas, tables, columns).Lookup,
		BuildStaticPIIPolicies(schemas, tables, columns),
		nil
}

// BuildStaticCatalogAndProfiles 根据目录元信息构建用于 sqlguard 防幻觉校验的 StaticCatalog。
func BuildStaticCatalogAndProfiles(
	schemas []*types.OntologySchema,
	tables []*types.OntologyTable,
	columns []*types.OntologyColumn,
) *sqlguard.StaticCatalog {
	cat := sqlguard.NewStaticCatalog()
	schemaByID := make(map[string]string, len(schemas))
	for _, s := range schemas {
		if s != nil {
			schemaByID[s.ID] = s.Name
		}
	}
	colsByTable := make(map[string][]string, len(tables))
	for _, c := range columns {
		if c != nil {
			colsByTable[c.TableID] = append(colsByTable[c.TableID], c.Name)
		}
	}
	for _, t := range tables {
		if t == nil {
			continue
		}
		cat.AddTable(schemaByID[t.SchemaID], t.Name, colsByTable[t.ID])
	}
	return cat
}

// BuildStaticKeyProfiles 根据物理主键与列唯一率画像构建用于 Fanout 检测的 StaticKeyProfiles。
func BuildStaticKeyProfiles(
	schemas []*types.OntologySchema,
	tables []*types.OntologyTable,
	columns []*types.OntologyColumn,
) *sqlguard.StaticKeyProfiles {
	profiles := sqlguard.NewStaticKeyProfiles()
	schemaByID := make(map[string]string, len(schemas))
	for _, s := range schemas {
		if s != nil {
			schemaByID[s.ID] = s.Name
		}
	}
	colsByTable := make(map[string]map[string]sqlguard.ColumnKeyStats, len(tables))
	for _, c := range columns {
		if c == nil {
			continue
		}
		statsMap := colsByTable[c.TableID]
		if statsMap == nil {
			statsMap = make(map[string]sqlguard.ColumnKeyStats)
			colsByTable[c.TableID] = statsMap
		}
		isUnique := c.IsUnique != nil && *c.IsUnique
		statsMap[c.Name] = sqlguard.ColumnKeyStats{
			IsUnique:      isUnique,
			DistinctRatio: c.DistinctRatio,
		}
	}
	for _, t := range tables {
		if t == nil {
			continue
		}
		profiles.Add(schemaByID[t.SchemaID], t.Name, sqlguard.NewKeyProfile([]string(t.PK), colsByTable[t.ID]))
	}
	return profiles
}

// BuildStaticPIIPolicies 根据列 PII 元信息构建查询期 PII 护栏使用的 StaticPIIPolicies。
func BuildStaticPIIPolicies(
	schemas []*types.OntologySchema,
	tables []*types.OntologyTable,
	columns []*types.OntologyColumn,
) *sqlguard.StaticPIIPolicies {
	policies := sqlguard.NewStaticPIIPolicies()
	schemaByID := make(map[string]string, len(schemas))
	for _, s := range schemas {
		if s != nil {
			schemaByID[s.ID] = s.Name
		}
	}
	tableByID := make(map[string]*types.OntologyTable, len(tables))
	for _, t := range tables {
		if t != nil {
			tableByID[t.ID] = t
		}
	}
	for _, c := range columns {
		if c == nil {
			continue
		}
		if strings.TrimSpace(c.PIIType) == "" && strings.TrimSpace(c.PIIPolicy) == "" {
			continue
		}
		tbl := tableByID[c.TableID]
		if tbl == nil {
			continue
		}
		policies.Add(schemaByID[tbl.SchemaID], tbl.Name, c.Name, c.PIIType, c.PIIPolicy)
	}
	return policies
}

type cachedSQLRun struct {
	databaseID   string
	canonicalSQL string
	result       *connector.QueryResult
}

// OntologyTurnState 维护单次智能问数 ReAct 对话内共享、并发安全的请求级状态机：
// 包括可见表集合、已输出 Join 路径、SQL 执行预算、结果缓存、Fanout/空值探针二次放行状态与防重复调用记录。
type OntologyTurnState struct {
	mu           sync.Mutex
	TenantID     uint64
	Question     string
	DatabaseIDs  []string
	Databases    map[string]OntologyDatabaseMeta
	MaxSQLRuns   int
	MaxRunRows   int
	QueryTimeout time.Duration

	seenTablesByDB  map[string]map[string]retrieval.TableDetail
	seenTableNames  map[string][]string
	seenTableKeySet map[string]map[string]struct{}
	joinedPairs     map[string]map[retrieval.TablePair]bool
	quotedSearched  bool
	infoRetrieved   bool
	usedTerms       []string
	usedTermSet     map[string]struct{}

	sqlRuns        int
	fanoutTrackers map[string]*sqlguard.FanoutTracker
	emptyTrackers  map[string]*sqlguard.EmptyResultTracker
	lastRun        *cachedSQLRun
	catalogCache   map[string]cachedCatalogEntry
	completedCall  map[string]struct{}
}

type cachedCatalogEntry struct {
	catalog     sqlguard.Catalog
	profiles    sqlguard.KeyProfileLookup
	piiPolicies sqlguard.PIIPolicyLookup
}

// NewOntologyTurnState 创建请求级智能问数状态机。
func NewOntologyTurnState(
	tenantID uint64,
	question string,
	databases []OntologyDatabaseMeta,
) *OntologyTurnState {
	dbMap := make(map[string]OntologyDatabaseMeta, len(databases))
	dbIDs := make([]string, 0, len(databases))
	seen := make(map[string]struct{}, len(databases))
	for _, d := range databases {
		id := strings.TrimSpace(d.ID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		d.ID = id
		dbMap[id] = d
		dbIDs = append(dbIDs, id)
	}
	return &OntologyTurnState{
		TenantID:        tenantID,
		Question:        strings.TrimSpace(question),
		DatabaseIDs:     dbIDs,
		Databases:       dbMap,
		MaxSQLRuns:      DefaultOntologyMaxSQLRuns,
		MaxRunRows:      DefaultOntologyMaxRunRows,
		QueryTimeout:    DefaultOntologyQueryTimeout,
		seenTablesByDB:  make(map[string]map[string]retrieval.TableDetail),
		seenTableNames:  make(map[string][]string),
		seenTableKeySet: make(map[string]map[string]struct{}),
		joinedPairs:     make(map[string]map[retrieval.TablePair]bool),
		usedTermSet:     make(map[string]struct{}),
		fanoutTrackers:  make(map[string]*sqlguard.FanoutTracker),
		emptyTrackers:   make(map[string]*sqlguard.EmptyResultTracker),
		catalogCache:    make(map[string]cachedCatalogEntry),
		completedCall:   make(map[string]struct{}),
	}
}

// ResolveDatabaseID 校验并返回目标数据库元信息：
// 单库绑定且未指定 database_id 时自动缺省填充；多库绑定且未指定时报错引导模型指定。
func (s *OntologyTurnState) ResolveDatabaseID(requested string) (OntologyDatabaseMeta, error) {
	if s == nil {
		return OntologyDatabaseMeta{}, errors.New("ontology turn state is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.DatabaseIDs) == 0 {
		return OntologyDatabaseMeta{}, errors.New("no ontology database is bound to this conversation")
	}
	req := strings.TrimSpace(requested)
	if req == "" {
		if len(s.DatabaseIDs) == 1 {
			return s.Databases[s.DatabaseIDs[0]], nil
		}
		names := make([]string, 0, len(s.DatabaseIDs))
		for _, id := range s.DatabaseIDs {
			meta := s.Databases[id]
			if meta.Name != "" {
				names = append(names, fmt.Sprintf("%s (id=%s)", meta.Name, id))
			} else {
				names = append(names, id)
			}
		}
		return OntologyDatabaseMeta{}, fmt.Errorf(
			"multiple databases are bound (%s); specify database_id explicitly",
			strings.Join(names, ", "),
		)
	}
	if meta, ok := s.Databases[req]; ok {
		return meta, nil
	}
	// 兜底允许按不区分大小写的库名匹配（仅当唯一命中时）。
	var matched *OntologyDatabaseMeta
	for _, id := range s.DatabaseIDs {
		meta := s.Databases[id]
		if strings.EqualFold(strings.TrimSpace(meta.Name), req) {
			if matched != nil {
				matched = nil
				break
			}
			mCopy := meta
			matched = &mCopy
		}
	}
	if matched != nil {
		return *matched, nil
	}
	return OntologyDatabaseMeta{}, fmt.Errorf("database %q is not accessible in this conversation", req)
}

// ResolveRetrieveDatabaseIDs 解析检索作用域数据库 ID 列表。
// 当 database_id 为空时返回所有已绑定数据库；指定时验证归属权后仅查该库。
func (s *OntologyTurnState) ResolveRetrieveDatabaseIDs(requested string) ([]string, error) {
	if s == nil {
		return nil, errors.New("ontology turn state is nil")
	}
	if strings.TrimSpace(requested) == "" {
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.DatabaseIDs) == 0 {
			return nil, errors.New("no ontology database is bound to this conversation")
		}
		out := make([]string, len(s.DatabaseIDs))
		copy(out, s.DatabaseIDs)
		return out, nil
	}
	meta, err := s.ResolveDatabaseID(requested)
	if err != nil {
		return nil, err
	}
	return []string{meta.ID}, nil
}

// SnapshotRetrieveContext 返回当前已见表、已输出 Join 对及是否应附带初始问题引号文本的并发安全快照。
func (s *OntologyTurnState) SnapshotRetrieveContext(dbIDs []string) (
	seen map[string]retrieval.TableDetail,
	joined map[retrieval.TablePair]bool,
	extraQuoted []string,
) {
	s.mu.Lock()
	defer s.mu.Unlock()

	seen = make(map[string]retrieval.TableDetail)
	joined = make(map[retrieval.TablePair]bool)
	for _, dbID := range dbIDs {
		for tid, td := range s.seenTablesByDB[dbID] {
			seen[tid] = td
		}
		for pair, ok := range s.joinedPairs[dbID] {
			if ok {
				joined[pair] = true
			}
		}
	}
	if !s.quotedSearched && s.Question != "" {
		s.quotedSearched = true
		extraQuoted = []string{s.Question}
	}
	return seen, joined, extraQuoted
}

// RecordRetrieveResult 将一次 ontology_retrieve 的输出写回状态机（线程安全）。
func (s *OntologyTurnState) RecordRetrieveResult(purpose string, res *retrieval.RetrieveResult) {
	if s == nil || res == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.EqualFold(strings.TrimSpace(purpose), retrieval.PurposeInformation) {
		s.infoRetrieved = true
	}

	for _, term := range res.UsedTerms {
		s.addUsedTermLocked(term)
	}

	if res.SearchResult != nil {
		for _, tm := range res.SearchResult.Terms {
			s.addUsedTermLocked(tm.Name)
		}
	}

	for _, tid := range res.ShownFullTableIDs {
		td, ok := res.TableDetails[tid]
		if !ok {
			continue
		}
		if s.seenTablesByDB[td.DatabaseID] == nil {
			s.seenTablesByDB[td.DatabaseID] = make(map[string]retrieval.TableDetail)
		}
		s.seenTablesByDB[td.DatabaseID][td.TableID] = td
		s.addSeenTableNameLocked(td.DatabaseID, td.SchemaName, td.TableName)
	}

	// 将缩略渲染但已呈现在检索结果中的表，以及 Join 路径中提及的桥表也登记为可见表。
	for _, td := range res.TableDetails {
		if td.TableID == "" {
			continue
		}
		for _, shownName := range res.ShownTableNames {
			if strings.EqualFold(qualifyName(td.SchemaName, td.TableName), shownName) {
				s.addSeenTableNameLocked(td.DatabaseID, td.SchemaName, td.TableName)
				break
			}
		}
	}
	for _, route := range res.JoinRoutes {
		for _, hop := range route.Hops {
			dbID := s.findTableDatabaseIDLocked(res, hop.FromTableID, hop.ToTableID)
			if dbID == "" && len(s.DatabaseIDs) == 1 {
				dbID = s.DatabaseIDs[0]
			}
			if dbID != "" {
				s.addSeenTableNameLocked(dbID, hop.FromSchema, hop.FromTable)
				s.addSeenTableNameLocked(dbID, hop.ToSchema, hop.ToTable)
			}
		}
	}

	for _, pair := range res.EmittedJoinPairs {
		dbID := s.findTableDatabaseIDLocked(res, pair.First, pair.Second)
		if dbID == "" && len(s.DatabaseIDs) == 1 {
			dbID = s.DatabaseIDs[0]
		}
		if dbID == "" {
			continue
		}
		if s.joinedPairs[dbID] == nil {
			s.joinedPairs[dbID] = make(map[retrieval.TablePair]bool)
		}
		s.joinedPairs[dbID][pair] = true
	}
}

func (s *OntologyTurnState) addSeenTableNameLocked(dbID, schema, table string) {
	if strings.TrimSpace(dbID) == "" || strings.TrimSpace(table) == "" {
		return
	}
	qualified := qualifyName(schema, table)
	key := strings.ToLower(qualified)
	if s.seenTableKeySet[dbID] == nil {
		s.seenTableKeySet[dbID] = make(map[string]struct{})
	}
	if _, exists := s.seenTableKeySet[dbID][key]; exists {
		return
	}
	s.seenTableKeySet[dbID][key] = struct{}{}
	s.seenTableNames[dbID] = append(s.seenTableNames[dbID], qualified)
}

func (s *OntologyTurnState) addUsedTermLocked(name string) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return
	}
	if _, exists := s.usedTermSet[trimmed]; exists {
		return
	}
	s.usedTermSet[trimmed] = struct{}{}
	s.usedTerms = append(s.usedTerms, trimmed)
}

// SeenTableSetSnapshot 返回指定数据库的已见物理表集合副本；若为空返回非 nil 空集合以强制拦截未检索表。
func (s *OntologyTurnState) SeenTableSetSnapshot(databaseID string) *sqlguard.SeenTableSet {
	s.mu.Lock()
	defer s.mu.Unlock()

	names := s.seenTableNames[databaseID]
	if len(names) == 0 {
		return sqlguard.NewSeenTableSet()
	}
	return sqlguard.NewSeenTableSet(names...)
}

// InformationRetrieved 返回本轮是否已经执行过 purpose="information" 的检索。
func (s *OntologyTurnState) InformationRetrieved() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.infoRetrieved
}

// UsedTermsSnapshot 返回本轮累计引用的业务概念名称切片副本。
func (s *OntologyTurnState) UsedTermsSnapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.usedTerms))
	copy(out, s.usedTerms)
	return out
}

// SQLBudgetRemaining 返回当前剩余的 SQL 执行次数预算。
func (s *OntologyTurnState) SQLBudgetRemaining() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	limit := s.MaxSQLRuns
	if limit <= 0 {
		limit = DefaultOntologyMaxSQLRuns
	}
	rem := limit - s.sqlRuns
	if rem < 0 {
		return 0
	}
	return rem
}

// IsLastSQLAttempt 返回当前是否已达到或仅剩最后一次 SQL 执行预算（用于护栏最后一次机会放行）。
func (s *OntologyTurnState) IsLastSQLAttempt() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	limit := s.MaxSQLRuns
	if limit <= 0 {
		limit = DefaultOntologyMaxSQLRuns
	}
	return s.sqlRuns+1 >= limit
}

// ConsumeSQLBudget 扣减 1 次 SQL 执行预算；超出上限时返回明确错误。
func (s *OntologyTurnState) ConsumeSQLBudget() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	limit := s.MaxSQLRuns
	if limit <= 0 {
		limit = DefaultOntologyMaxSQLRuns
	}
	if s.sqlRuns >= limit {
		return fmt.Errorf("SQL execution budget exhausted (limit=%d); refine without running more SQL or submit your answer", limit)
	}
	s.sqlRuns++
	return nil
}

// GetLastRunResult 若同一数据库上次执行过相同的规范化 SQL，直接返回缓存结果避免重复打库。
func (s *OntologyTurnState) GetLastRunResult(databaseID, canonicalSQL string) (*connector.QueryResult, bool) {
	if s == nil || databaseID == "" || canonicalSQL == "" {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastRun == nil {
		return nil, false
	}
	if s.lastRun.databaseID == databaseID && s.lastRun.canonicalSQL == canonicalSQL && s.lastRun.result != nil {
		return s.lastRun.result, true
	}
	return nil, false
}

// SetLastRunResult 缓存最近一次成功的 SQL 执行结果。
func (s *OntologyTurnState) SetLastRunResult(databaseID, canonicalSQL string, res *connector.QueryResult) {
	if s == nil || databaseID == "" || canonicalSQL == "" || res == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastRun = &cachedSQLRun{
		databaseID:   databaseID,
		canonicalSQL: canonicalSQL,
		result:       res,
	}
}

// CheckFanoutSubmit 在提交阶段按 databaseID 检查 Join 扇出膨胀（同库同规范化 SQL 最多拒绝 1 次，二次提交放行）。
func (s *OntologyTurnState) CheckFanoutSubmit(
	databaseID string,
	query *sqlguard.ParsedQuery,
	catalog sqlguard.Catalog,
	profiles sqlguard.KeyProfileLookup,
) string {
	if s == nil || query == nil || profiles == nil {
		return ""
	}
	fanouts := sqlguard.CheckFanoutQuery(query, catalog, profiles)
	if len(fanouts) == 0 {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	limit := s.MaxSQLRuns
	if limit <= 0 {
		limit = DefaultOntologyMaxSQLRuns
	}
	lastAttempt := s.sqlRuns+1 >= limit
	tracker := s.fanoutTrackers[databaseID]
	if tracker == nil {
		tracker = sqlguard.NewFanoutTracker()
		s.fanoutTrackers[databaseID] = tracker
	}
	return tracker.CheckSubmit(query, fanouts, lastAttempt)
}

// HeldEmptyResult 读取同一库和规范化 SQL 在空结果探针拦截时暂存的原结果。
func (s *OntologyTurnState) HeldEmptyResult(databaseID string, query *sqlguard.ParsedQuery) *connector.QueryResult {
	if s == nil || query == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tracker := s.emptyTrackers[databaseID]
	if tracker == nil {
		return nil
	}
	return tracker.HeldResult(databaseID, query)
}

// ProbeEmptyResult 在提交阶段按 databaseID 对空结果或全 NULL/bare COUNT 0 聚合执行滤值探针。
func (s *OntologyTurnState) ProbeEmptyResult(
	ctx context.Context,
	databaseID string,
	query *sqlguard.ParsedQuery,
	result *connector.QueryResult,
	catalog sqlguard.Catalog,
	exec sqlguard.ReadOnlyExecutor,
) string {
	if s == nil || query == nil || result == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	limit := s.MaxSQLRuns
	if limit <= 0 {
		limit = DefaultOntologyMaxSQLRuns
	}
	lastAttempt := s.sqlRuns >= limit
	tracker := s.emptyTrackers[databaseID]
	if tracker == nil {
		tracker = sqlguard.NewEmptyResultTracker()
		s.emptyTrackers[databaseID] = tracker
	}
	piiPolicies := s.catalogCache[databaseID].piiPolicies
	return tracker.ProbeAndCheckWithOptions(
		ctx,
		databaseID,
		query,
		result,
		catalog,
		exec,
		lastAttempt,
		sqlguard.EmptyResultOptions{PIIPolicies: piiPolicies},
	)
}

// LoadOrGetCatalogAndProfiles 按数据库缓存已加载的防幻觉目录与 Fanout 画像，避免每次 SQL 调用重复查元数据库。
func (s *OntologyTurnState) LoadOrGetCatalogAndProfiles(
	ctx context.Context,
	exec OntologySQLExecutor,
	databaseID string,
) (sqlguard.Catalog, sqlguard.KeyProfileLookup, error) {
	cat, prof, _, err := s.LoadOrGetCatalogProfilesAndPII(ctx, exec, databaseID)
	return cat, prof, err
}

// LoadOrGetCatalogProfilesAndPII 按数据库缓存目录、Fanout 画像与 PII 策略，避免每次 SQL 调用重复查元数据库。
func (s *OntologyTurnState) LoadOrGetCatalogProfilesAndPII(
	ctx context.Context,
	exec OntologySQLExecutor,
	databaseID string,
) (sqlguard.Catalog, sqlguard.KeyProfileLookup, sqlguard.PIIPolicyLookup, error) {
	if exec == nil {
		return nil, nil, nil, errors.New("ontology SQL executor is not configured")
	}
	s.mu.Lock()
	if entry, ok := s.catalogCache[databaseID]; ok {
		s.mu.Unlock()
		return entry.catalog, entry.profiles, entry.piiPolicies, nil
	}
	tenantID := s.TenantID
	s.mu.Unlock()

	var (
		catalog     sqlguard.Catalog
		profiles    sqlguard.KeyProfileLookup
		piiPolicies sqlguard.PIIPolicyLookup
		err         error
	)
	if piiLoader, ok := exec.(OntologyPIIPolicyLoader); ok {
		catalog, profiles, piiPolicies, err = piiLoader.LoadCatalogProfilesAndPII(ctx, tenantID, databaseID)
	} else {
		catalog, profiles, err = exec.LoadCatalogAndProfiles(ctx, tenantID, databaseID)
	}
	if err != nil {
		return nil, nil, nil, err
	}

	s.mu.Lock()
	s.catalogCache[databaseID] = cachedCatalogEntry{
		catalog:     catalog,
		profiles:    profiles,
		piiPolicies: piiPolicies,
	}
	s.mu.Unlock()
	return catalog, profiles, piiPolicies, nil
}

// HasCompletedCall 检查是否存在完全相同的已完成工具调用（防模型陷入死循环重复调用）。
func (s *OntologyTurnState) HasCompletedCall(callKey string) bool {
	if s == nil || callKey == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, exists := s.completedCall[callKey]
	return exists
}

// MarkCallCompleted 登记一次已完成且未触发拦截重写的工具调用签名。
func (s *OntologyTurnState) MarkCallCompleted(callKey string) {
	if s == nil || callKey == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.completedCall[callKey] = struct{}{}
}

func (s *OntologyTurnState) findTableDatabaseIDLocked(res *retrieval.RetrieveResult, tableIDs ...string) string {
	for _, tid := range tableIDs {
		if tid == "" {
			continue
		}
		if res != nil {
			if td, ok := res.TableDetails[tid]; ok && td.DatabaseID != "" {
				return td.DatabaseID
			}
		}
		for dbID, tblMap := range s.seenTablesByDB {
			if _, ok := tblMap[tid]; ok {
				return dbID
			}
		}
	}
	return ""
}

func qualifyName(schema, table string) string {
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

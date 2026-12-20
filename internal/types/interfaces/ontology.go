package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

// OntologyDatabaseCreateInput 描述创建外部业务数据库连接时的输入参数。
type OntologyDatabaseCreateInput struct {
	Name             string   `json:"name"`
	Dialect          string   `json:"dialect"`
	Host             string   `json:"host"`
	Port             int      `json:"port"`
	DatabaseName     string   `json:"database_name"`
	Username         string   `json:"username"`
	Password         string   `json:"password"`
	SSLMode          string   `json:"ssl_mode"`
	SchemaWhitelist  []string `json:"schema_whitelist"`
	ChatModelID      string   `json:"chat_model_id"`
	FastChatModelID  string   `json:"fast_chat_model_id"`
	EmbeddingModelID string   `json:"embedding_model_id"`
	RerankModelID    string   `json:"rerank_model_id"`
	Description      string   `json:"description"`
	SyncEnabled      bool     `json:"sync_enabled"`
	SyncCron         string   `json:"sync_cron"`
	SyncTimezone     string   `json:"sync_timezone"`
	CreatedBy        string   `json:"created_by"`
}

// OntologyDatabaseUpdateInput 描述部分或全量更新外部业务数据库连接时的输入参数。
// Password 为 nil 或空字符串时保留既有加密凭据，不覆盖为空。
type OntologyDatabaseUpdateInput struct {
	Name             *string   `json:"name"`
	Dialect          *string   `json:"dialect"`
	Host             *string   `json:"host"`
	Port             *int      `json:"port"`
	DatabaseName     *string   `json:"database_name"`
	Username         *string   `json:"username"`
	Password         *string   `json:"password"`
	SSLMode          *string   `json:"ssl_mode"`
	SchemaWhitelist  *[]string `json:"schema_whitelist"`
	ChatModelID      *string   `json:"chat_model_id"`
	FastChatModelID  *string   `json:"fast_chat_model_id"`
	EmbeddingModelID *string   `json:"embedding_model_id"`
	RerankModelID    *string   `json:"rerank_model_id"`
	Description      *string   `json:"description"`
	SyncEnabled      *bool     `json:"sync_enabled"`
	SyncCron         *string   `json:"sync_cron"`
	SyncTimezone     *string   `json:"sync_timezone"`
}

// OntologyScheduleUpdateInput 描述独立更新数据源定时增量编译调度配置的入参。
type OntologyScheduleUpdateInput struct {
	SyncEnabled  bool   `json:"sync_enabled"`
	SyncCron     string `json:"sync_cron"`
	SyncTimezone string `json:"sync_timezone"`
}

// OntologyConnectionTestInput 描述未持久化连接配置的即时连通性测试请求。
type OntologyConnectionTestInput struct {
	Dialect      string `json:"dialect"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	DatabaseName string `json:"database_name"`
	Username     string `json:"username"`
	Password     string `json:"password"`
	SSLMode      string `json:"ssl_mode"`
}

// OntologyConnectionTestResult 表示外部数据库连接测试的结果与探测到的 Schema 列表。
type OntologyConnectionTestResult struct {
	OK        bool     `json:"ok"`
	LatencyMS int64    `json:"latency_ms"`
	Schemas   []string `json:"schemas,omitempty"`
	Message   string   `json:"message"`
}

// OntologyDatabaseDTO 是对外返回的脱敏数据库连接视图，永不包含密码或密文。
type OntologyDatabaseDTO struct {
	ID               string     `json:"id"`
	TenantID         uint64     `json:"tenant_id"`
	Name             string     `json:"name"`
	Dialect          string     `json:"dialect"`
	Host             string     `json:"host"`
	Port             int        `json:"port"`
	DatabaseName     string     `json:"database_name"`
	Username         string     `json:"username"`
	HasPassword      bool       `json:"has_password"`
	SSLMode          string     `json:"ssl_mode"`
	SchemaWhitelist  []string   `json:"schema_whitelist"`
	ChatModelID      string     `json:"chat_model_id"`
	FastChatModelID  string     `json:"fast_chat_model_id"`
	EmbeddingModelID string     `json:"embedding_model_id"`
	RerankModelID    string     `json:"rerank_model_id"`
	Description      string     `json:"description"`
	CompileStatus          string     `json:"compile_status"`
	LastCompiledAt         *time.Time `json:"last_compiled_at,omitempty"`
	SyncEnabled            bool       `json:"sync_enabled"`
	SyncCron               string     `json:"sync_cron"`
	SyncTimezone           string     `json:"sync_timezone"`
	NextSyncAt             *time.Time `json:"next_sync_at,omitempty"`
	LastScheduledCompileAt *time.Time `json:"last_scheduled_compile_at,omitempty"`
	LastScheduleError      string     `json:"last_schedule_error"`
	CreatedBy              string     `json:"created_by"`
	CreatedAt              time.Time  `json:"created_at"`
	UpdatedAt              time.Time  `json:"updated_at"`
}

// OntologyDatabaseRepository 定义外部业务数据库配置持久化接口。
type OntologyDatabaseRepository interface {
	IsAvailable() bool
	Create(ctx context.Context, db *types.OntologyDatabase) error
	GetByID(ctx context.Context, tenantID uint64, id string) (*types.OntologyDatabase, error)
	GetByName(ctx context.Context, tenantID uint64, name string) (*types.OntologyDatabase, error)
	List(ctx context.Context, tenantID uint64) ([]*types.OntologyDatabase, error)
	Update(ctx context.Context, db *types.OntologyDatabase) error
	UpdateCompileStatus(ctx context.Context, tenantID uint64, id, status string, lastCompiledAt *time.Time) error
	ListScheduledDatabases(ctx context.Context) ([]*types.OntologyDatabase, error)
	UpdateScheduleState(ctx context.Context, tenantID uint64, id string, nextSyncAt *time.Time, lastScheduledAt *time.Time, lastErr string) error
	Delete(ctx context.Context, tenantID uint64, id string) error
}

// OntologyMiningRepository 定义历史 SQL 挖掘运行记录与待审核候选持久化接口。
type OntologyMiningRepository interface {
	IsAvailable() bool
	CreateRun(ctx context.Context, run *types.OntologyQueryHistoryRun) error
	GetRunByID(ctx context.Context, tenantID uint64, databaseID, runID string) (*types.OntologyQueryHistoryRun, error)
	UpdateRun(ctx context.Context, run *types.OntologyQueryHistoryRun) error
	ListRuns(ctx context.Context, tenantID uint64, databaseID string, page, pageSize int) ([]*types.OntologyQueryHistoryRun, int, error)
	UpsertCandidate(ctx context.Context, candidate *types.OntologyMiningCandidate) error
	GetCandidateByID(ctx context.Context, tenantID uint64, databaseID, candidateID string) (*types.OntologyMiningCandidate, error)
	ListCandidates(ctx context.Context, tenantID uint64, databaseID, status, candidateType string, page, pageSize int) ([]*types.OntologyMiningCandidate, int, error)
	UpdateCandidateReview(ctx context.Context, tenantID uint64, databaseID, candidateID, status, reviewedBy, rejectReason, acceptedObjectID string, reviewedAt time.Time) (*types.OntologyMiningCandidate, error)
	AcceptCandidateAsSemanticFK(ctx context.Context, tenantID uint64, databaseID, candidateID, reviewedBy string, reviewedAt time.Time, fk *types.OntologySemanticFK, sourceTableID, targetTableID string) (*types.OntologyMiningCandidate, error)
	AcceptCandidateAsSQLAttribute(ctx context.Context, tenantID uint64, databaseID, candidateID, reviewedBy string, reviewedAt time.Time, attr *types.OntologySQLAttribute) (*types.OntologyMiningCandidate, error)
}

// OntologyCatalogRepository 定义物理目录（Schema/表/列/外键）与编译运行记录持久化接口。
type OntologyCatalogRepository interface {
	IsAvailable() bool

	ListSchemas(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologySchema, error)
	GetSchemaByID(ctx context.Context, tenantID uint64, databaseID, schemaID string) (*types.OntologySchema, error)
	UpsertSchema(ctx context.Context, schema *types.OntologySchema) error
	DeleteSchemasNotIn(ctx context.Context, tenantID uint64, databaseID string, keepIDs []string) error

	ListTables(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTable, error)
	GetTableByID(ctx context.Context, tenantID uint64, tableID string) (*types.OntologyTable, error)
	UpdateTableGovernance(ctx context.Context, tenantID uint64, databaseID, tableID string, description *string, descriptionCertified *bool, isJunctionTable *bool) (*types.OntologyTable, error)
	UpsertTable(ctx context.Context, table *types.OntologyTable) error
	DeleteTablesNotIn(ctx context.Context, tenantID uint64, databaseID string, keepIDs []string) error

	ListColumnsByTable(ctx context.Context, tenantID uint64, tableID string) ([]*types.OntologyColumn, error)
	ListColumnsByDatabase(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumn, error)
	GetColumnByID(ctx context.Context, tenantID uint64, databaseID, columnID string) (*types.OntologyColumn, error)
	UpdateColumnGovernance(ctx context.Context, tenantID uint64, databaseID, columnID string, patch *OntologyColumnGovernancePatch) (*types.OntologyColumn, error)
	UpsertColumn(ctx context.Context, col *types.OntologyColumn) error
	UpdateColumnProfile(ctx context.Context, col *types.OntologyColumn) error
	DeleteColumnsNotIn(ctx context.Context, tenantID uint64, tableID string, keepIDs []string) error

	ListForeignKeys(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyForeignKey, error)
	UpsertForeignKey(ctx context.Context, fk *types.OntologyForeignKey) error
	DeleteStaleForeignKeys(ctx context.Context, tenantID uint64, databaseID string, keepBefore time.Time) error

	TryStartCompilationRun(ctx context.Context, run *types.OntologyCompilationRun) error
	CreateCompilationRun(ctx context.Context, run *types.OntologyCompilationRun) error
	GetCompilationRunByID(ctx context.Context, tenantID uint64, runID string) (*types.OntologyCompilationRun, error)
	GetActiveCompilationRun(ctx context.Context, tenantID uint64, databaseID string) (*types.OntologyCompilationRun, error)
	UpdateCompilationRun(ctx context.Context, run *types.OntologyCompilationRun) error
	GetLatestCompilationRun(ctx context.Context, tenantID uint64, databaseID string) (*types.OntologyCompilationRun, error)
	ListCompilationRuns(ctx context.Context, tenantID uint64, databaseID string, limit int) ([]*types.OntologyCompilationRun, error)
}

// OntologyDatabaseService 定义外部业务数据库连接管理与连通性测试服务接口。
type OntologyDatabaseService interface {
	IsAvailable() bool
	CreateDatabase(ctx context.Context, tenantID uint64, input *OntologyDatabaseCreateInput) (*OntologyDatabaseDTO, error)
	GetDatabase(ctx context.Context, tenantID uint64, id string) (*OntologyDatabaseDTO, error)
	ListDatabases(ctx context.Context, tenantID uint64) ([]*OntologyDatabaseDTO, error)
	UpdateDatabase(ctx context.Context, tenantID uint64, id string, input *OntologyDatabaseUpdateInput) (*OntologyDatabaseDTO, error)
	UpdateDatabaseSchedule(ctx context.Context, tenantID uint64, id string, input *OntologyScheduleUpdateInput) (*OntologyDatabaseDTO, error)
	SetSyncScheduler(scheduler OntologySyncScheduler)
	DeleteDatabase(ctx context.Context, tenantID uint64, id string) error
	TestConnection(ctx context.Context, input *OntologyConnectionTestInput) (*OntologyConnectionTestResult, error)
	TestSavedConnection(ctx context.Context, tenantID uint64, id string) (*OntologyConnectionTestResult, error)
	ListRemoteSchemas(ctx context.Context, tenantID uint64, id string) ([]string, error)
	OpenConnector(ctx context.Context, tenantID uint64, id string) (connector.Connector, error)
}

// OntologySyncScheduler 定义基于 Cron 的外部业务数据源定时增量编译调度器接口。
type OntologySyncScheduler interface {
	IsAvailable() bool
	Start(ctx context.Context) error
	Stop()
	StopWithin(timeout time.Duration)
	UpsertSchedule(db *types.OntologyDatabase) error
	RemoveSchedule(databaseID string)
	EntryCount() int
}

// OntologyCompileStatusDTO 描述数据源当前的编译状态与近期编译运行记录。
type OntologyCompileStatusDTO struct {
	DatabaseID     string                          `json:"database_id"`
	CompileStatus  string                          `json:"compile_status"`
	LastCompiledAt *time.Time                      `json:"last_compiled_at,omitempty"`
	LatestRun      *types.OntologyCompilationRun   `json:"latest_run,omitempty"`
	RecentRuns     []*types.OntologyCompilationRun `json:"recent_runs"`
}

// OntologyCompileProgressReporter 用于编译管线在各阶段推进时上报阶段进度与统计摘要。
type OntologyCompileProgressReporter interface {
	UpdateStage(ctx context.Context, stage string, progress int, stats types.JSONMap) error
}

// OntologyCompileRequest 封装一次离线语义本体编译任务所需的上下文参数。
type OntologyCompileRequest struct {
	TenantID uint64
	Database *types.OntologyDatabase
	Run      *types.OntologyCompilationRun
	Mode     string
}

// OntologyCompilePipeline 定义离线语义本体编译的实际执行管线函数签名。
type OntologyCompilePipeline func(ctx context.Context, req OntologyCompileRequest, reporter OntologyCompileProgressReporter) (types.JSONMap, error)

// OntologySemanticRepository 定义 Stage 2/3 语义产物（术语、表族、列属性与语义外键）持久化与浏览接口。
type OntologySemanticRepository interface {
	IsAvailable() bool

	// Stage 2 Per-Table 语义产物操作（与 compiler.TableSemanticStore 对齐）
	HasNonFallbackTermForTable(ctx context.Context, tenantID uint64, tableID string) (bool, error)
	ResetTableUncertifiedSemantics(ctx context.Context, tenantID uint64, databaseID, tableID string) error
	SetTableJunctionFlag(ctx context.Context, tenantID uint64, tableID string, isJunction bool) error
	UpdateColumnSemantics(ctx context.Context, tenantID uint64, columnID, description string, isNotUseful bool) error
	UpsertTableTerm(ctx context.Context, tableID string, term *types.OntologyTerm) (*types.OntologyTerm, error)
	UpsertColumnAttribute(ctx context.Context, attr *types.OntologyColumnAttribute) error

	// Stage 3 Cross-Table 语义产物操作与浏览查询
	ListTerms(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTerm, error)
	GetTermByID(ctx context.Context, tenantID uint64, databaseID, termID string) (*types.OntologyTerm, error)
	UpdateTermGovernance(ctx context.Context, tenantID uint64, databaseID, termID string, displayName *string, description *string, synonyms *[]string, certified *bool) (*types.OntologyTerm, error)
	ListTableTerms(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTableTerm, error)
	ListColumnAttributes(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumnAttribute, error)
	GetColumnAttributeByID(ctx context.Context, tenantID uint64, databaseID, attrID string) (*types.OntologyColumnAttribute, error)
	UpdateColumnAttributeGovernance(ctx context.Context, tenantID uint64, databaseID, attrID string, name *string, description *string, certified *bool) (*types.OntologyColumnAttribute, error)
	UpdateColumnAttributeDescription(ctx context.Context, tenantID uint64, attrID, description string) error
	ListTermFamilies(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTermFamily, error)
	GetTermFamilyByID(ctx context.Context, tenantID uint64, databaseID, familyID string) (*types.OntologyTermFamily, error)
	CreateTermFamily(ctx context.Context, family *types.OntologyTermFamily) error
	UpdateTermFamily(ctx context.Context, tenantID uint64, databaseID, familyID string, name *string, pattern *string, termIDs *[]string, certified *bool) (*types.OntologyTermFamily, error)
	DeleteTermFamily(ctx context.Context, tenantID uint64, databaseID, familyID string) error
	ReplaceTermFamilies(ctx context.Context, tenantID uint64, databaseID string, families []*types.OntologyTermFamily) error
	ListSemanticFKs(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologySemanticFK, error)
	GetSemanticFKByID(ctx context.Context, tenantID uint64, databaseID, fkID string) (*types.OntologySemanticFK, error)
	CreateSemanticFK(ctx context.Context, fk *types.OntologySemanticFK) error
	UpdateSemanticFK(ctx context.Context, tenantID uint64, databaseID, fkID string, isDefaultJoin *bool, certified *bool, isRejected *bool) (*types.OntologySemanticFK, error)
	DeleteSemanticFK(ctx context.Context, tenantID uint64, databaseID, fkID string) (hardDeleted bool, updated *types.OntologySemanticFK, err error)
	ReplaceSemanticFKs(ctx context.Context, tenantID uint64, databaseID string, fks []*types.OntologySemanticFK) error
	ListSQLAttributes(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologySQLAttribute, error)
	GetSQLAttributeByID(ctx context.Context, tenantID uint64, databaseID, attrID string) (*types.OntologySQLAttribute, error)
	ListSQLAttributesFiltered(ctx context.Context, tenantID uint64, databaseID, termID, certifiedFilter, search string, page, pageSize int) ([]*types.OntologySQLAttribute, int, error)
	CreateSQLAttribute(ctx context.Context, attr *types.OntologySQLAttribute) error
	UpdateSQLAttribute(ctx context.Context, tenantID uint64, databaseID, attrID string, termID, name, description, sqlExpression *string, certified *bool) (*types.OntologySQLAttribute, error)
	DeleteSQLAttribute(ctx context.Context, tenantID uint64, databaseID, attrID string) error
}

// OntologyCatalogQuery 描述物理目录树浏览与过滤分页参数。
type OntologyCatalogQuery struct {
	Schema    string `form:"schema" json:"schema"`
	Search    string `form:"search" json:"search"`
	Certified string `form:"certified" json:"certified"`
	Page      int    `form:"page" json:"page"`
	PageSize  int    `form:"page_size" json:"page_size"`
}

// OntologyCatalogTableDTO 描述物理目录树中的单张表及其列和画像统计。
type OntologyCatalogTableDTO struct {
	ID                   string                  `json:"id"`
	SchemaID             string                  `json:"schema_id"`
	SchemaName           string                  `json:"schema_name"`
	Name                 string                  `json:"name"`
	TableType            string                  `json:"table_type"`
	PK                   []string                `json:"pk"`
	IsJunctionTable      bool                    `json:"is_junction_table"`
	RowCountEst          int64                   `json:"row_count_est"`
	Description          string                  `json:"description"`
	DescriptionCertified bool                    `json:"description_certified"`
	Columns              []*types.OntologyColumn `json:"columns"`
}

// OntologyCatalogSchemaDTO 描述物理目录树中的单个 Schema 及其下属表列表。
type OntologyCatalogSchemaDTO struct {
	ID          string                    `json:"id"`
	Name        string                    `json:"name"`
	Description string                    `json:"description"`
	TableCount  int                       `json:"table_count"`
	Tables      []OntologyCatalogTableDTO `json:"tables"`
}

// OntologyCatalogDTO 描述数据源的树状物理目录及分页元数据。
type OntologyCatalogDTO struct {
	DatabaseID   string                     `json:"database_id"`
	TotalSchemas int                        `json:"total_schemas"`
	TotalTables  int                        `json:"total_tables"`
	Page         int                        `json:"page"`
	PageSize     int                        `json:"page_size"`
	Schemas      []OntologyCatalogSchemaDTO `json:"schemas"`
}

// OntologyTermsQuery 描述语义本体浏览的搜索与分页参数。
type OntologyTermsQuery struct {
	Search    string `form:"search" json:"search"`
	Certified string `form:"certified" json:"certified"`
	Page      int    `form:"page" json:"page"`
	PageSize  int    `form:"page_size" json:"page_size"`
}

// OntologyTermTableRefDTO 描述绑定到术语的物理表简要引用。
type OntologyTermTableRefDTO struct {
	TableID         string `json:"table_id"`
	SchemaName      string `json:"schema_name"`
	TableName       string `json:"table_name"`
	IsJunctionTable bool   `json:"is_junction_table"`
}

// OntologyColumnAttributeDTO 描述术语下挂载的物理列属性及所属表列信息。
type OntologyColumnAttributeDTO struct {
	ID          string `json:"id"`
	TermID      string `json:"term_id"`
	ColumnID    string `json:"column_id"`
	TableID     string `json:"table_id"`
	SchemaName  string `json:"schema_name"`
	TableName   string `json:"table_name"`
	ColumnName  string `json:"column_name"`
	DataType    string `json:"data_type"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Certified   bool   `json:"certified"`
}

// OntologyTermDetailDTO 描述单个业务术语及其关联表和列属性列表。
type OntologyTermDetailDTO struct {
	ID               string                       `json:"id"`
	Name             string                       `json:"name"`
	DisplayName      string                       `json:"display_name"`
	Description      string                       `json:"description"`
	Synonyms         []string                     `json:"synonyms"`
	GenerationStatus string                       `json:"generation_status"`
	Certified        bool                         `json:"certified"`
	Tables           []OntologyTermTableRefDTO    `json:"tables"`
	Attributes       []OntologyColumnAttributeDTO `json:"attributes"`
	SQLAttributes    []OntologySQLAttributeDTO    `json:"sql_attributes"`
}

// OntologySemanticFKDTO 描述已确认的语义外键关系及源/目标表列名称。
type OntologySemanticFKDTO struct {
	ID             string `json:"id"`
	SourceColumnID string `json:"source_column_id"`
	SourceSchema   string `json:"source_schema"`
	SourceTable    string `json:"source_table"`
	SourceColumn   string `json:"source_column"`
	TargetColumnID string `json:"target_column_id"`
	TargetSchema   string `json:"target_schema"`
	TargetTable    string `json:"target_table"`
	TargetColumn   string `json:"target_column"`
	SourceType     string `json:"source_type"`
	IsDataBacked   bool   `json:"is_data_backed"`
	IsDefaultJoin  bool   `json:"is_default_join"`
	Certified      bool   `json:"certified"`
	IsRejected     bool   `json:"is_rejected"`
}

// OntologyTermsDTO 描述数据源编译产出的业务术语、同构表族与语义外键视图。
type OntologyTermsDTO struct {
	DatabaseID   string                      `json:"database_id"`
	TotalTerms   int                         `json:"total_terms"`
	Page         int                         `json:"page"`
	PageSize     int                         `json:"page_size"`
	Terms        []OntologyTermDetailDTO     `json:"terms"`
	TermFamilies []*types.OntologyTermFamily `json:"term_families"`
	SemanticFKs  []OntologySemanticFKDTO     `json:"semantic_fks"`
}

// OntologyCompileService 定义离线语义本体编译任务调度、防重入状态机、执行入口与结果浏览接口。
type OntologyCompileService interface {
	IsAvailable() bool
	TriggerCompile(ctx context.Context, tenantID uint64, databaseID, mode string) (*types.OntologyCompilationRun, error)
	GetCompileStatus(ctx context.Context, tenantID uint64, databaseID string) (*OntologyCompileStatusDTO, error)
	GetCatalog(ctx context.Context, tenantID uint64, databaseID string, query *OntologyCatalogQuery) (*OntologyCatalogDTO, error)
	GetTerms(ctx context.Context, tenantID uint64, databaseID string, query *OntologyTermsQuery) (*OntologyTermsDTO, error)
	Handle(ctx context.Context, t *asynq.Task) error
	SetPipeline(pipeline OntologyCompilePipeline)
	SetSemanticRepository(repo OntologySemanticRepository)
}

// OntologySyncResult 描述治理写操作后单对象即时重向量化的同步状态与软降级告警。
type OntologySyncResult struct {
	EmbeddingSynced  bool   `json:"embedding_synced"`
	EmbeddingWarning string `json:"embedding_warning,omitempty"`
}

// OntologyTableGovernanceInput 描述人工编辑或认证物理表语义的参数。
type OntologyTableGovernanceInput struct {
	Description          *string `json:"description"`
	DescriptionCertified *bool   `json:"description_certified"`
	IsJunctionTable      *bool   `json:"is_junction_table"`
}

// OntologyTableGovernanceResult 返回更新后的物理表及即时重向量化结果。
type OntologyTableGovernanceResult struct {
	Table            *types.OntologyTable `json:"table"`
	EmbeddingSynced  bool                 `json:"embedding_synced"`
	EmbeddingWarning string               `json:"embedding_warning,omitempty"`
}

// OntologyColumnGovernancePatch 描述仓储层更新物理列治理元数据与 PII 策略的可选字段集合。
type OntologyColumnGovernancePatch struct {
	Description          *string
	DescriptionCertified *bool
	IsNotUseful          *bool
	PIIType              *string
	PIIPolicy            *string
	PIICertified         *bool
	UpdateSampleValues   bool
	SampleValues         types.JSON
	ClearDistinctValues  bool
}

// OntologyColumnGovernanceInput 描述人工编辑或认证物理列语义及 PII 策略的参数。
type OntologyColumnGovernanceInput struct {
	Description          *string `json:"description"`
	DescriptionCertified *bool   `json:"description_certified"`
	IsNotUseful          *bool   `json:"is_not_useful"`
	PIIType              *string `json:"pii_type"`
	PIIPolicy            *string `json:"pii_policy"`
	PIICertified         *bool   `json:"pii_certified"`
}

// OntologyColumnGovernanceResult 返回更新后的物理列及即时重向量化结果。
type OntologyColumnGovernanceResult struct {
	Column           *types.OntologyColumn `json:"column"`
	EmbeddingSynced  bool                  `json:"embedding_synced"`
	EmbeddingWarning string                `json:"embedding_warning,omitempty"`
}

// OntologyTermGovernanceInput 描述人工编辑或认证业务术语与同义词的参数。
type OntologyTermGovernanceInput struct {
	DisplayName *string   `json:"display_name"`
	Description *string   `json:"description"`
	Synonyms    *[]string `json:"synonyms"`
	Certified   *bool     `json:"certified"`
}

// OntologyTermGovernanceResult 返回更新后的业务术语及即时重向量化结果。
type OntologyTermGovernanceResult struct {
	Term             *types.OntologyTerm `json:"term"`
	EmbeddingSynced  bool                `json:"embedding_synced"`
	EmbeddingWarning string              `json:"embedding_warning,omitempty"`
}

// OntologyColumnAttributeGovernanceInput 描述人工编辑或认证列属性语义的参数。
type OntologyColumnAttributeGovernanceInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Certified   *bool   `json:"certified"`
}

// OntologyColumnAttributeGovernanceResult 返回更新后的列属性及即时重向量化结果。
type OntologyColumnAttributeGovernanceResult struct {
	Attribute        *types.OntologyColumnAttribute `json:"attribute"`
	EmbeddingSynced  bool                           `json:"embedding_synced"`
	EmbeddingWarning string                         `json:"embedding_warning,omitempty"`
}

// OntologySemanticFKCreateInput 描述人工创建跨表语义外键的入参。
type OntologySemanticFKCreateInput struct {
	SourceColumnID string `json:"source_column_id"`
	TargetColumnID string `json:"target_column_id"`
	IsDefaultJoin  bool   `json:"is_default_join"`
	Certified      *bool  `json:"certified"`
	VerifyJoin     bool   `json:"verify_join"`
}

// OntologySemanticFKUpdateInput 描述更新语义外键（默认 Join / 认证 / 拒绝或恢复）的入参。
type OntologySemanticFKUpdateInput struct {
	IsDefaultJoin *bool `json:"is_default_join"`
	Certified     *bool `json:"certified"`
	IsRejected    *bool `json:"is_rejected"`
}

// OntologySemanticFKDeleteResult 描述删除语义外键的结果（人工边物理删除，声明/推断边软拒绝）。
type OntologySemanticFKDeleteResult struct {
	Deleted      bool                   `json:"deleted"`
	SoftRejected bool                   `json:"soft_rejected"`
	SemanticFK   *OntologySemanticFKDTO `json:"semantic_fk,omitempty"`
}

// OntologyTermFamilyCreateInput 描述人工创建同构表族的入参。
type OntologyTermFamilyCreateInput struct {
	Name      string   `json:"name"`
	Pattern   string   `json:"pattern"`
	TermIDs   []string `json:"term_ids"`
	Certified *bool    `json:"certified"`
}

// OntologyTermFamilyUpdateInput 描述更新同构表族的入参。
type OntologyTermFamilyUpdateInput struct {
	Name      *string   `json:"name"`
	Pattern   *string   `json:"pattern"`
	TermIDs   *[]string `json:"term_ids"`
	Certified *bool     `json:"certified"`
}

// OntologyGraphTermRef 描述关系图谱表节点挂载的业务术语摘要。
type OntologyGraphTermRef struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Certified   bool   `json:"certified"`
}

// OntologyGraphNodeDTO 描述实体关系图谱中的物理表节点。
type OntologyGraphNodeDTO struct {
	ID                   string                 `json:"id"`
	Schema               string                 `json:"schema"`
	Name                 string                 `json:"name"`
	TableType            string                 `json:"table_type"`
	IsJunctionTable      bool                   `json:"is_junction_table"`
	RowCountEst          int64                  `json:"row_count_est"`
	Description          string                 `json:"description"`
	DescriptionCertified bool                   `json:"description_certified"`
	ColumnCount          int                    `json:"column_count"`
	LinkedTerms          []OntologyGraphTermRef `json:"linked_terms"`
	FamilyIDs            []string               `json:"family_ids"`
}

// OntologyGraphEdgeDTO 描述实体关系图谱中的跨表语义外键边。
type OntologyGraphEdgeDTO struct {
	ID             string `json:"id"`
	SourceTableID  string `json:"source_table_id"`
	SourceColumnID string `json:"source_column_id"`
	SourceColumn   string `json:"source_column"`
	TargetTableID  string `json:"target_table_id"`
	TargetColumnID string `json:"target_column_id"`
	TargetColumn   string `json:"target_column"`
	SourceType     string `json:"source_type"`
	IsDataBacked   bool   `json:"is_data_backed"`
	IsDefaultJoin  bool   `json:"is_default_join"`
	Certified      bool   `json:"certified"`
	IsRejected     bool   `json:"is_rejected"`
}

// OntologyGraphStatsDTO 描述关系图谱与治理覆盖度的聚合统计指标。
type OntologyGraphStatsDTO struct {
	TotalTables        int `json:"total_tables"`
	CertifiedTables    int `json:"certified_tables"`
	TotalTerms         int `json:"total_terms"`
	CertifiedTerms     int `json:"certified_terms"`
	ManualFKs          int `json:"manual_fks"`
	RejectedFKs        int `json:"rejected_fks"`
	SQLAttributesCount int `json:"sql_attributes_count"`
	PIIColumnsCount    int `json:"pii_columns_count"`
}

// OntologyGraphDTO 描述数据源的实体关系图谱完整视图。
type OntologyGraphDTO struct {
	DatabaseID string                      `json:"database_id"`
	Nodes      []OntologyGraphNodeDTO      `json:"nodes"`
	Edges      []OntologyGraphEdgeDTO      `json:"edges"`
	Families   []*types.OntologyTermFamily `json:"families"`
	Stats      OntologyGraphStatsDTO       `json:"stats"`
}

// OntologyGovernanceService 定义人机协同语义治理、单对象重向量化与关系图谱服务接口。
type OntologyGovernanceService interface {
	IsAvailable() bool
	UpdateTable(ctx context.Context, tenantID uint64, databaseID, tableID string, input *OntologyTableGovernanceInput) (*OntologyTableGovernanceResult, error)
	UpdateColumn(ctx context.Context, tenantID uint64, databaseID, columnID string, input *OntologyColumnGovernanceInput) (*OntologyColumnGovernanceResult, error)
	UpdateTerm(ctx context.Context, tenantID uint64, databaseID, termID string, input *OntologyTermGovernanceInput) (*OntologyTermGovernanceResult, error)
	UpdateColumnAttribute(ctx context.Context, tenantID uint64, databaseID, attrID string, input *OntologyColumnAttributeGovernanceInput) (*OntologyColumnAttributeGovernanceResult, error)
	CreateManualSemanticFK(ctx context.Context, tenantID uint64, databaseID string, input *OntologySemanticFKCreateInput) (*OntologySemanticFKDTO, error)
	UpdateSemanticFK(ctx context.Context, tenantID uint64, databaseID, fkID string, input *OntologySemanticFKUpdateInput) (*OntologySemanticFKDTO, error)
	DeleteSemanticFK(ctx context.Context, tenantID uint64, databaseID, fkID string) (*OntologySemanticFKDeleteResult, error)
	CreateTermFamily(ctx context.Context, tenantID uint64, databaseID string, input *OntologyTermFamilyCreateInput) (*types.OntologyTermFamily, error)
	UpdateTermFamily(ctx context.Context, tenantID uint64, databaseID, familyID string, input *OntologyTermFamilyUpdateInput) (*types.OntologyTermFamily, error)
	DeleteTermFamily(ctx context.Context, tenantID uint64, databaseID, familyID string) error
	GetGraph(ctx context.Context, tenantID uint64, databaseID string) (*OntologyGraphDTO, error)
	ListSQLAttributes(ctx context.Context, tenantID uint64, databaseID string, query *OntologySQLAttributesQuery) (*OntologySQLAttributesDTO, error)
	CreateSQLAttribute(ctx context.Context, tenantID uint64, databaseID string, input *OntologySQLAttributeCreateInput) (*OntologySQLAttributeMutationResult, error)
	UpdateSQLAttribute(ctx context.Context, tenantID uint64, databaseID, attrID string, input *OntologySQLAttributeUpdateInput) (*OntologySQLAttributeMutationResult, error)
	DeleteSQLAttribute(ctx context.Context, tenantID uint64, databaseID, attrID string) (*OntologySyncResult, error)
	ValidateSQLAttribute(ctx context.Context, tenantID uint64, databaseID string, input *OntologySQLAttributeValidateInput) (*OntologySQLAttributeValidateResult, error)
	CheckAnswerable(ctx context.Context, tenantID uint64, input *OntologyMultiCheckAnswerableInput) (*OntologyCheckAnswerableResult, error)
}

// OntologySQLAttributeDTO 描述业务术语下沉淀的标准指标口径及其关联术语名称。
type OntologySQLAttributeDTO struct {
	ID            string    `json:"id"`
	TenantID      uint64    `json:"tenant_id,omitempty"`
	DatabaseID    string    `json:"database_id"`
	TermID        string    `json:"term_id"`
	TermName      string    `json:"term_name"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	SQLExpression string    `json:"sql_expression"`
	Certified     bool      `json:"certified"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// OntologySQLAttributeCreateInput 描述新建标准指标口径的入参。
type OntologySQLAttributeCreateInput struct {
	TermID        string `json:"term_id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	SQLExpression string `json:"sql_expression"`
	Certified     *bool  `json:"certified"`
}

// OntologySQLAttributeUpdateInput 描述更新或认证标准指标口径的入参。
type OntologySQLAttributeUpdateInput struct {
	TermID        *string `json:"term_id"`
	Name          *string `json:"name"`
	Description   *string `json:"description"`
	SQLExpression *string `json:"sql_expression"`
	Certified     *bool   `json:"certified"`
}

// OntologySQLAttributeMutationResult 返回新增或更新后的标准指标及即时重向量化结果。
type OntologySQLAttributeMutationResult struct {
	SQLAttribute     *OntologySQLAttributeDTO `json:"sql_attribute"`
	EmbeddingSynced  bool                     `json:"embedding_synced"`
	EmbeddingWarning string                   `json:"embedding_warning,omitempty"`
}

// OntologySQLAttributeValidateInput 描述标准指标静态校验与可选只读试跑的入参。
type OntologySQLAttributeValidateInput struct {
	TermID        string `json:"term_id"`
	SQLExpression string `json:"sql_expression"`
	DryRun        bool   `json:"dry_run"`
}

// OntologySQLAttributeValidateResult 返回标准指标护栏校验与只读试跑预览结果。
type OntologySQLAttributeValidateResult struct {
	Valid             bool             `json:"valid"`
	Mode              string           `json:"mode"`
	ReferencedTables  []string         `json:"referenced_tables"`
	ReferencedColumns []string         `json:"referenced_columns"`
	Errors            []string         `json:"errors"`
	PreviewColumns   []string         `json:"preview_columns,omitempty"`
	PreviewRows      []map[string]any `json:"preview_rows,omitempty"`
	Truncated        bool             `json:"truncated"`
	LatencyMs        int64            `json:"latency_ms"`
}

// OntologySQLAttributesQuery 描述标准指标列表筛选与分页查询参数。
type OntologySQLAttributesQuery struct {
	TermID    string `form:"term_id" json:"term_id"`
	Certified string `form:"certified" json:"certified"`
	Search    string `form:"search" json:"search"`
	Page      int    `form:"page" json:"page"`
	PageSize  int    `form:"page_size" json:"page_size"`
}

// OntologySQLAttributesDTO 描述分页返回的标准指标列表。
type OntologySQLAttributesDTO struct {
	DatabaseID string                    `json:"database_id"`
	Total      int                       `json:"total"`
	Page       int                       `json:"page"`
	PageSize   int                       `json:"page_size"`
	Items      []OntologySQLAttributeDTO `json:"items"`
}

// OntologyCheckAnswerableInput 描述单库可回答性预检请求载荷。
type OntologyCheckAnswerableInput struct {
	Question string `json:"question"`
	UseLLM   bool   `json:"use_llm"`
}

// OntologyMultiCheckAnswerableInput 描述多库联合可回答性预检请求载荷。
type OntologyMultiCheckAnswerableInput struct {
	DatabaseIDs []string `json:"database_ids"`
	Question    string   `json:"question"`
	UseLLM      bool     `json:"use_llm"`
}

// OntologyAnswerableTermDTO 描述预检命中的业务术语摘要。
type OntologyAnswerableTermDTO struct {
	DatabaseID  string  `json:"database_id"`
	TermID      string  `json:"term_id"`
	Name        string  `json:"name"`
	DisplayName string  `json:"display_name,omitempty"`
	Certified   bool    `json:"certified"`
	Score       float64 `json:"score"`
}

// OntologyAnswerableTableDTO 描述预检命中的物理表摘要。
type OntologyAnswerableTableDTO struct {
	DatabaseID string  `json:"database_id"`
	TableID    string  `json:"table_id"`
	SchemaName string  `json:"schema_name,omitempty"`
	TableName  string  `json:"table_name"`
	Score      float64 `json:"score"`
}

// OntologyAnswerableMetricDTO 描述预检命中的标准 SQL 指标摘要。
type OntologyAnswerableMetricDTO struct {
	DatabaseID  string  `json:"database_id"`
	AttributeID string  `json:"attribute_id"`
	Name        string  `json:"name"`
	TermName    string  `json:"term_name,omitempty"`
	Certified   bool    `json:"certified"`
	Score       float64 `json:"score"`
}

// OntologyAnswerableBlockedColumnDTO 描述预检命中的受 PII block 策略阻断的敏感列。
type OntologyAnswerableBlockedColumnDTO struct {
	DatabaseID string `json:"database_id"`
	SchemaName string `json:"schema_name,omitempty"`
	TableName  string `json:"table_name"`
	ColumnName string `json:"column_name"`
	PIIType    string `json:"pii_type,omitempty"`
	PIIPolicy  string `json:"pii_policy"`
}

// OntologyCheckAnswerableResult 描述轻量可回答性预检结果。
type OntologyCheckAnswerableResult struct {
	Status                string                               `json:"status"`
	Confidence            float64                              `json:"confidence"`
	Reason                string                               `json:"reason"`
	MissingConcepts       []string                             `json:"missing_concepts"`
	MatchedTerms          []OntologyAnswerableTermDTO          `json:"matched_terms"`
	MatchedTables         []OntologyAnswerableTableDTO         `json:"matched_tables"`
	MatchedSQLAttributes  []OntologyAnswerableMetricDTO        `json:"matched_sql_attributes"`
	JoinConnected         bool                                 `json:"join_connected"`
	JoinPaths             []string                             `json:"join_paths"`
	BlockedColumns        []OntologyAnswerableBlockedColumnDTO `json:"blocked_columns"`
	UncompiledDatabaseIDs []string                             `json:"uncompiled_database_ids"`
	LLMUsed               bool                                 `json:"llm_used"`
}

// OntologyMineHistoryInput 描述触发一次历史 SQL 挖掘任务的输入参数。
type OntologyMineHistoryInput struct {
	SourceType string `json:"source_type"`
	Format     string `json:"format,omitempty"`
	Content    string `json:"content,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	VerifyJoin *bool  `json:"verify_join,omitempty"`
	CreatedBy  string `json:"created_by,omitempty"`
}

// OntologyMiningRunsQuery 描述分页查询历史挖掘任务的参数。
type OntologyMiningRunsQuery struct {
	Page     int `form:"page" json:"page"`
	PageSize int `form:"page_size" json:"page_size"`
}

// OntologyMiningRunsDTO 描述分页返回的历史挖掘任务列表。
type OntologyMiningRunsDTO struct {
	DatabaseID string                           `json:"database_id"`
	Total      int                              `json:"total"`
	Page       int                              `json:"page"`
	PageSize   int                              `json:"page_size"`
	Items      []*types.OntologyQueryHistoryRun `json:"items"`
}

// OntologyMiningCandidatesQuery 描述筛选与分页查询挖掘候选的参数。
type OntologyMiningCandidatesQuery struct {
	Status        string `form:"status" json:"status"`
	CandidateType string `form:"candidate_type" json:"candidate_type"`
	Page          int    `form:"page" json:"page"`
	PageSize      int    `form:"page_size" json:"page_size"`
}

// OntologyMiningCandidatesDTO 描述分页返回的历史挖掘候选列表。
type OntologyMiningCandidatesDTO struct {
	DatabaseID string                           `json:"database_id"`
	Total      int                              `json:"total"`
	Page       int                              `json:"page"`
	PageSize   int                              `json:"page_size"`
	Items      []*types.OntologyMiningCandidate `json:"items"`
}

// OntologyMiningReviewInput 描述管理员审阅采纳或拒绝候选时的输入及可选覆写字段。
type OntologyMiningReviewInput struct {
	Action        string  `json:"action"`
	ReviewedBy    string  `json:"reviewed_by,omitempty"`
	RejectReason  string  `json:"reject_reason,omitempty"`
	Name          *string `json:"name,omitempty"`
	Description   *string `json:"description,omitempty"`
	SQLExpression *string `json:"sql_expression,omitempty"`
	IsDefaultJoin *bool   `json:"is_default_join,omitempty"`
	VerifyJoin    *bool   `json:"verify_join,omitempty"`
	Certified     *bool   `json:"certified,omitempty"`
}

// OntologyMiningReviewResult 描述一次候选审阅操作的结果与可选向量同步状态。
type OntologyMiningReviewResult struct {
	Candidate        *types.OntologyMiningCandidate `json:"candidate"`
	AcceptedObjectID string                         `json:"accepted_object_id,omitempty"`
	EmbeddingSynced  bool                           `json:"embedding_synced"`
	EmbeddingWarning string                         `json:"embedding_warning,omitempty"`
}

// OntologyMiningService 定义历史查询日志挖掘编排、任务执行与候选审阅采纳闭环服务接口。
type OntologyMiningService interface {
	IsAvailable() bool
	TriggerMining(ctx context.Context, tenantID uint64, databaseID string, input *OntologyMineHistoryInput) (*types.OntologyQueryHistoryRun, error)
	ExecuteMiningRun(ctx context.Context, tenantID uint64, databaseID, runID string, uploadedEntries []byte, limit int, verifyJoin bool) error
	Handle(ctx context.Context, task *asynq.Task) error
	ListRuns(ctx context.Context, tenantID uint64, databaseID string, query *OntologyMiningRunsQuery) (*OntologyMiningRunsDTO, error)
	ListCandidates(ctx context.Context, tenantID uint64, databaseID string, query *OntologyMiningCandidatesQuery) (*OntologyMiningCandidatesDTO, error)
	ReviewMiningCandidate(ctx context.Context, tenantID uint64, databaseID, candidateID string, input *OntologyMiningReviewInput) (*OntologyMiningReviewResult, error)
}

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
	EmbeddingModelID string   `json:"embedding_model_id"`
	Description      string   `json:"description"`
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
	EmbeddingModelID *string   `json:"embedding_model_id"`
	Description      *string   `json:"description"`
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
	EmbeddingModelID string     `json:"embedding_model_id"`
	Description      string     `json:"description"`
	CompileStatus    string     `json:"compile_status"`
	LastCompiledAt   *time.Time `json:"last_compiled_at,omitempty"`
	CreatedBy        string     `json:"created_by"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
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
	Delete(ctx context.Context, tenantID uint64, id string) error
}

// OntologyCatalogRepository 定义物理目录（Schema/表/列/外键）与编译运行记录持久化接口。
type OntologyCatalogRepository interface {
	IsAvailable() bool

	ListSchemas(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologySchema, error)
	UpsertSchema(ctx context.Context, schema *types.OntologySchema) error
	DeleteSchemasNotIn(ctx context.Context, tenantID uint64, databaseID string, keepIDs []string) error

	ListTables(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTable, error)
	GetTableByID(ctx context.Context, tenantID uint64, tableID string) (*types.OntologyTable, error)
	UpsertTable(ctx context.Context, table *types.OntologyTable) error
	DeleteTablesNotIn(ctx context.Context, tenantID uint64, databaseID string, keepIDs []string) error

	ListColumnsByTable(ctx context.Context, tenantID uint64, tableID string) ([]*types.OntologyColumn, error)
	ListColumnsByDatabase(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumn, error)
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
	DeleteDatabase(ctx context.Context, tenantID uint64, id string) error
	TestConnection(ctx context.Context, input *OntologyConnectionTestInput) (*OntologyConnectionTestResult, error)
	TestSavedConnection(ctx context.Context, tenantID uint64, id string) (*OntologyConnectionTestResult, error)
	ListRemoteSchemas(ctx context.Context, tenantID uint64, id string) ([]string, error)
	OpenConnector(ctx context.Context, tenantID uint64, id string) (connector.Connector, error)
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
	ListTableTerms(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTableTerm, error)
	ListColumnAttributes(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumnAttribute, error)
	UpdateColumnAttributeDescription(ctx context.Context, tenantID uint64, attrID, description string) error
	ListTermFamilies(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTermFamily, error)
	ReplaceTermFamilies(ctx context.Context, tenantID uint64, databaseID string, families []*types.OntologyTermFamily) error
	ListSemanticFKs(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologySemanticFK, error)
	ReplaceSemanticFKs(ctx context.Context, tenantID uint64, databaseID string, fks []*types.OntologySemanticFK) error
	ListSQLAttributes(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologySQLAttribute, error)
}

// OntologyCatalogQuery 描述物理目录树浏览与过滤分页参数。
type OntologyCatalogQuery struct {
	Schema   string `form:"schema" json:"schema"`
	Search   string `form:"search" json:"search"`
	Page     int    `form:"page" json:"page"`
	PageSize int    `form:"page_size" json:"page_size"`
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
	Search   string `form:"search" json:"search"`
	Page     int    `form:"page" json:"page"`
	PageSize int    `form:"page_size" json:"page_size"`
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

package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/types"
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
	DeleteColumnsNotIn(ctx context.Context, tenantID uint64, tableID string, keepIDs []string) error

	ListForeignKeys(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyForeignKey, error)
	UpsertForeignKey(ctx context.Context, fk *types.OntologyForeignKey) error
	DeleteStaleForeignKeys(ctx context.Context, tenantID uint64, databaseID string, keepBefore time.Time) error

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

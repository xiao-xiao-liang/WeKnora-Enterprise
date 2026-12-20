package types

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	// 确保精简容器与 Windows 等缺少系统 zoneinfo 的环境下可正确解析 IANA 时区。
	_ "time/tzdata"

	"github.com/robfig/cron/v3"
)

// 数据库方言常量
const (
	OntologyDialectPostgres   = "postgres"
	OntologyDialectMySQL      = "mysql"
	OntologyDialectDoris      = "doris"
	OntologyDialectDuckDB     = "duckdb"
	OntologyDialectClickHouse = "clickhouse"
	OntologyDialectMSSQL      = "mssql"
)

// 定时增量编译调度最小触发间隔，避免高频 Cron 风暴。
const OntologySyncMinInterval = 15 * time.Minute

// 本体编译状态常量
const (
	OntologyCompileStatusIdle      = "idle"
	OntologyCompileStatusPending   = "pending"
	OntologyCompileStatusRunning   = "running"
	OntologyCompileStatusSucceeded = "succeeded"
	OntologyCompileStatusFailed    = "failed"
	OntologyCompileStatusCanceled  = "canceled"
)

// 本体编译模式常量
const (
	OntologyCompileModeIncremental = "incremental"
	OntologyCompileModeFull        = "full"
)

// 本体编译阶段常量
const (
	OntologyCompileStageIngest     = "ingest"
	OntologyCompileStagePerTable   = "per_table"
	OntologyCompileStageCrossTable = "cross_table"
)

// 术语生成状态常量
const (
	OntologyTermStatusGenerated = "generated"
	OntologyTermStatusFallback  = "fallback"
)

// 语义外键来源类型常量
const (
	OntologyFKSourceDeclared = "declared"
	OntologyFKSourceInferred = "inferred"
	OntologyFKSourceManual   = "manual"
)

// 本体向量对象类型常量
const (
	OntologyObjectTypeTerm            = "term"
	OntologyObjectTypeColumnAttribute = "column_attribute"
	OntologyObjectTypeSQLAttribute    = "sql_attribute"
	OntologyObjectTypeTable           = "table"
	OntologyObjectTypeColumn          = "column"
)

// PII 敏感数据类型常量
const (
	OntologyPIITypeNone      = ""
	OntologyPIITypePhone     = "phone"
	OntologyPIITypeEmail     = "email"
	OntologyPIITypeIDCard    = "id_card"
	OntologyPIITypeBankCard  = "bank_card"
	OntologyPIITypeIPAddress = "ip_address"
	OntologyPIITypeSecret    = "secret"
	OntologyPIITypeCustom    = "custom"
)

// PII 敏感数据治理策略常量（空字符串等效于 allow）
const (
	OntologyPIIPolicyAllow = "allow"
	OntologyPIIPolicyMask  = "mask"
	OntologyPIIPolicyBlock = "block"
)

// 历史 SQL 挖掘任务来源常量
const (
	OntologyMiningSourceUpload  = "upload"
	OntologyMiningSourceDBStats = "db_stats"
)

// 历史 SQL 挖掘任务状态常量
const (
	OntologyMiningRunStatusPending   = "pending"
	OntologyMiningRunStatusRunning   = "running"
	OntologyMiningRunStatusSucceeded = "succeeded"
	OntologyMiningRunStatusFailed    = "failed"
)

// 历史 SQL 挖掘候选类型常量
const (
	OntologyMiningCandidateTypeSemanticFK   = "semantic_fk"
	OntologyMiningCandidateTypeSQLAttribute = "sql_attribute"
)

// 历史 SQL 挖掘候选审核状态常量
const (
	OntologyMiningCandidateStatusPending  = "pending"
	OntologyMiningCandidateStatusAccepted = "accepted"
	OntologyMiningCandidateStatusRejected = "rejected"
)

var ontologySyncCronParser = cron.NewParser(
	cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
)

// 智能问数模块哨兵错误
var (
	// ErrOntologyUnavailable 表示当前运行模式不支持语义本体（例如 SQLite Lite 模式）。
	ErrOntologyUnavailable = errors.New("ontology text-to-sql is unavailable in current deployment mode")
	// ErrOntologyDatabaseNotFound 表示目标数据源不存在或不属于当前租户。
	ErrOntologyDatabaseNotFound = errors.New("ontology database not found")
	// ErrOntologyDatabaseConflict 表示同租户下存在同名数据源。
	ErrOntologyDatabaseConflict = errors.New("ontology database with the same name already exists")
	// ErrOntologyCompileInProgress 表示该数据源已有正在排队或执行中的编译任务。
	ErrOntologyCompileInProgress = errors.New("ontology compilation is already in progress")
	// ErrOntologyEncryptionUnavailable 表示未配置系统 AES 密钥，拒绝明文落库数据库凭据。
	ErrOntologyEncryptionUnavailable = errors.New("system AES encryption key is not configured for database credentials")
	// ErrOntologyObjectNotFound 表示目标表、列、术语、外键、表族或指标不存在或不属于指定数据库/租户。
	ErrOntologyObjectNotFound = errors.New("ontology object not found")
	// ErrOntologySemanticFKConflict 表示同列对已存在语义外键。
	ErrOntologySemanticFKConflict = errors.New("ontology semantic foreign key already exists")
	// ErrOntologyTermFamilyConflict 表示同库下存在同名表族。
	ErrOntologyTermFamilyConflict = errors.New("ontology term family with the same name already exists")
	// ErrOntologySQLAttributeConflict 表示同术语下存在同名标准指标。
	ErrOntologySQLAttributeConflict = errors.New("ontology sql attribute with the same name already exists")
	// ErrOntologyInvalidSQLAttribute 表示标准指标 sql_expression 未通过只读或目录校验。
	ErrOntologyInvalidSQLAttribute = errors.New("invalid ontology sql attribute")
	// ErrOntologyPIIBlocked 表示查询引用了被 PII 策略禁止访问的列。
	ErrOntologyPIIBlocked = errors.New("ontology query blocked by PII policy")
	// ErrOntologyInvalidCron 表示定时增量编译 Cron 表达式、时区或最小间隔校验失败。
	ErrOntologyInvalidCron = errors.New("invalid ontology sync cron schedule")
	// ErrOntologyMiningRunNotFound 表示目标历史 SQL 挖掘任务不存在或不属于当前租户/数据源。
	ErrOntologyMiningRunNotFound = errors.New("ontology mining run not found")
	// ErrOntologyMiningCandidateNotFound 表示目标历史 SQL 挖掘候选不存在或不属于当前租户/数据源。
	ErrOntologyMiningCandidateNotFound = errors.New("ontology mining candidate not found")
	// ErrOntologyMiningCandidateAlreadyReviewed 表示目标历史 SQL 挖掘候选已被其他请求采纳或拒绝。
	ErrOntologyMiningCandidateAlreadyReviewed = errors.New("ontology mining candidate has already been reviewed")
	// ErrOntologyQueryHistoryUnsupported 表示当前数据库方言不支持从源库直接抽取查询历史日志。
	ErrOntologyQueryHistoryUnsupported = errors.New("query history extraction is not supported for this dialect")
)

// IsValidOntologyDialect 校验数据库方言是否受支持。
func IsValidOntologyDialect(dialect string) bool {
	switch strings.ToLower(strings.TrimSpace(dialect)) {
	case OntologyDialectPostgres, OntologyDialectMySQL:
		return true
	default:
		return false
	}
}

// IsValidOntologyCompileStatus 校验编译状态枚举值是否合法。
func IsValidOntologyCompileStatus(status string) bool {
	switch status {
	case OntologyCompileStatusIdle,
		OntologyCompileStatusPending,
		OntologyCompileStatusRunning,
		OntologyCompileStatusSucceeded,
		OntologyCompileStatusFailed,
		OntologyCompileStatusCanceled:
		return true
	default:
		return false
	}
}

// IsValidOntologyCompileMode 校验编译模式枚举值是否合法。
func IsValidOntologyCompileMode(mode string) bool {
	switch mode {
	case OntologyCompileModeIncremental, OntologyCompileModeFull:
		return true
	default:
		return false
	}
}

// IsValidOntologyCompileStage 校验编译阶段枚举值是否合法。
func IsValidOntologyCompileStage(stage string) bool {
	switch stage {
	case OntologyCompileStageIngest,
		OntologyCompileStagePerTable,
		OntologyCompileStageCrossTable:
		return true
	default:
		return false
	}
}

// IsValidOntologyObjectType 校验向量对象类型是否合法。
func IsValidOntologyObjectType(objType string) bool {
	switch objType {
	case OntologyObjectTypeTerm,
		OntologyObjectTypeColumnAttribute,
		OntologyObjectTypeSQLAttribute,
		OntologyObjectTypeTable,
		OntologyObjectTypeColumn:
		return true
	default:
		return false
	}
}

// IsValidOntologyFKSource 校验语义外键来源类型是否合法。
func IsValidOntologyFKSource(source string) bool {
	switch source {
	case OntologyFKSourceDeclared,
		OntologyFKSourceInferred,
		OntologyFKSourceManual:
		return true
	default:
		return false
	}
}

// IsValidOntologyPIIType 校验 PII 敏感数据类型枚举值是否合法。
func IsValidOntologyPIIType(piiType string) bool {
	switch piiType {
	case OntologyPIITypeNone,
		OntologyPIITypePhone,
		OntologyPIITypeEmail,
		OntologyPIITypeIDCard,
		OntologyPIITypeBankCard,
		OntologyPIITypeIPAddress,
		OntologyPIITypeSecret,
		OntologyPIITypeCustom:
		return true
	default:
		return false
	}
}

// IsValidOntologyPIIPolicy 校验 PII 治理策略枚举值是否合法（空字符串等效于 allow）。
func IsValidOntologyPIIPolicy(policy string) bool {
	switch policy {
	case "",
		OntologyPIIPolicyAllow,
		OntologyPIIPolicyMask,
		OntologyPIIPolicyBlock:
		return true
	default:
		return false
	}
}

// DefaultPIIPolicyForType 根据 PII 敏感类型返回默认治理策略。
func DefaultPIIPolicyForType(piiType string) string {
	switch piiType {
	case OntologyPIITypeSecret:
		return OntologyPIIPolicyBlock
	case OntologyPIITypePhone,
		OntologyPIITypeEmail,
		OntologyPIITypeIDCard,
		OntologyPIITypeBankCard,
		OntologyPIITypeIPAddress,
		OntologyPIITypeCustom:
		return OntologyPIIPolicyMask
	default:
		return OntologyPIIPolicyAllow
	}
}

// ValidateOntologySyncTimezone 校验定时增量编译时区为显式 IANA 时区。
// 禁止宿主相关的 "Local" 时区，避免多实例本地时区不一致导致去重失效。
func ValidateOntologySyncTimezone(timezone string) (string, *time.Location, error) {
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		tz = "UTC"
	}
	if strings.EqualFold(tz, "local") {
		return "", nil, fmt.Errorf("%w: timezone %q is not allowed; specify an explicit IANA timezone such as UTC or Asia/Shanghai", ErrOntologyInvalidCron, tz)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return "", nil, fmt.Errorf("%w: unknown timezone %q: %v", ErrOntologyInvalidCron, tz, err)
	}
	return tz, loc, nil
}

// ValidateOntologySyncCron 校验定时增量编译 Cron 表达式与 IANA 时区，并计算下次 UTC 执行时间。
// 支持标准 5 字段语法及 @hourly/@daily/@weekly 等描述符；禁止在表达式内嵌入 CRON_TZ=/TZ= 前缀，
// 禁止相对间隔 @every 与宿主相关 Local 时区，且相邻两次触发间隔必须不小于 OntologySyncMinInterval（15 分钟）。
func ValidateOntologySyncCron(expr, timezone string) (time.Time, error) {
	trimmedExpr := strings.TrimSpace(expr)
	if trimmedExpr == "" {
		return time.Time{}, fmt.Errorf("%w: cron expression is required", ErrOntologyInvalidCron)
	}
	upperExpr := strings.ToUpper(trimmedExpr)
	if strings.HasPrefix(upperExpr, "CRON_TZ=") || strings.HasPrefix(upperExpr, "TZ=") {
		return time.Time{}, fmt.Errorf("%w: specify timezone via sync_timezone instead of TZ prefix", ErrOntologyInvalidCron)
	}
	if strings.HasPrefix(upperExpr, "@EVERY") {
		return time.Time{}, fmt.Errorf("%w: relative @every expressions are not supported; use a fixed wall-clock cron expression or descriptor such as @hourly/@daily/@weekly", ErrOntologyInvalidCron)
	}

	_, loc, err := ValidateOntologySyncTimezone(timezone)
	if err != nil {
		return time.Time{}, err
	}

	sched, err := ontologySyncCronParser.Parse(trimmedExpr)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %v", ErrOntologyInvalidCron, err)
	}

	now := time.Now().In(loc)
	first := sched.Next(now)
	if first.IsZero() {
		return time.Time{}, fmt.Errorf("%w: expression %q produces no future runs", ErrOntologyInvalidCron, trimmedExpr)
	}

	prev := first
	for i := 1; i < 64; i++ {
		next := sched.Next(prev)
		if next.IsZero() {
			break
		}
		if gap := next.Sub(prev); gap < OntologySyncMinInterval {
			return time.Time{}, fmt.Errorf("%w: runs would be %s apart; minimum interval is %s", ErrOntologyInvalidCron, gap, OntologySyncMinInterval)
		}
		prev = next
	}

	return first.UTC(), nil
}

// IsValidOntologyMiningSourceType 校验历史 SQL 挖掘来源类型是否合法。
func IsValidOntologyMiningSourceType(sourceType string) bool {
	switch sourceType {
	case OntologyMiningSourceUpload, OntologyMiningSourceDBStats:
		return true
	default:
		return false
	}
}

// IsValidOntologyMiningRunStatus 校验历史 SQL 挖掘任务状态是否合法。
func IsValidOntologyMiningRunStatus(status string) bool {
	switch status {
	case OntologyMiningRunStatusPending,
		OntologyMiningRunStatusRunning,
		OntologyMiningRunStatusSucceeded,
		OntologyMiningRunStatusFailed:
		return true
	default:
		return false
	}
}

// IsValidOntologyMiningCandidateType 校验历史 SQL 挖掘候选类型是否合法。
func IsValidOntologyMiningCandidateType(candidateType string) bool {
	switch candidateType {
	case OntologyMiningCandidateTypeSemanticFK, OntologyMiningCandidateTypeSQLAttribute:
		return true
	default:
		return false
	}
}

// IsValidOntologyMiningCandidateStatus 校验历史 SQL 挖掘候选状态是否合法。
func IsValidOntologyMiningCandidateStatus(status string) bool {
	switch status {
	case OntologyMiningCandidateStatusPending,
		OntologyMiningCandidateStatusAccepted,
		OntologyMiningCandidateStatusRejected:
		return true
	default:
		return false
	}
}

// OntologyStringList 用于将字符串切片映射为 PostgreSQL JSONB 数组（空切片存为 [] 而非 NULL）。
type OntologyStringList []string

// Value 实现 driver.Valuer 接口，确保存储为 JSON 数组。
func (l OntologyStringList) Value() (driver.Value, error) {
	if len(l) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal([]string(l))
}

// Scan 实现 sql.Scanner 接口，从 JSONB/字符串反序列化字符串切片。
func (l *OntologyStringList) Scan(src any) error {
	if src == nil {
		*l = OntologyStringList{}
		return nil
	}
	var raw []byte
	switch v := src.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return errors.New("OntologyStringList.Scan: unsupported source type")
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		*l = OntologyStringList{}
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}
	if out == nil {
		out = []string{}
	}
	*l = OntologyStringList(out)
	return nil
}

// OntologyDatabase 表示租户配置的一个外部业务数据库连接。
type OntologyDatabase struct {
	ID                   string             `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID             uint64             `json:"tenant_id" gorm:"not null"`
	Name                 string             `json:"name" gorm:"type:varchar(255);not null"`
	Dialect              string             `json:"dialect" gorm:"type:varchar(32);not null"`
	ConnectionCiphertext string             `json:"-" gorm:"type:text;not null"`
	Host                 string             `json:"host" gorm:"type:varchar(255);not null;default:''"`
	Port                 int                `json:"port" gorm:"not null;default:0"`
	DatabaseName         string             `json:"database_name" gorm:"type:varchar(255);not null;default:''"`
	Username             string             `json:"username" gorm:"type:varchar(255);not null;default:''"`
	SSLMode              string             `json:"ssl_mode" gorm:"type:varchar(64);not null;default:''"`
	SchemaWhitelist      OntologyStringList `json:"schema_whitelist" gorm:"type:jsonb;not null;default:'[]'"`
	ChatModelID          string             `json:"chat_model_id" gorm:"type:varchar(36);not null;default:''"`
	FastChatModelID      string             `json:"fast_chat_model_id" gorm:"column:fast_chat_model_id;type:varchar(36);not null;default:''"`
	EmbeddingModelID     string             `json:"embedding_model_id" gorm:"type:varchar(36);not null;default:''"`
	RerankModelID        string             `json:"rerank_model_id" gorm:"column:rerank_model_id;type:varchar(36);not null;default:''"`
	Description          string             `json:"description" gorm:"type:text;not null;default:''"`
	CompileStatus          string             `json:"compile_status" gorm:"type:varchar(32);not null;default:'idle'"`
	LastCompiledAt         *time.Time         `json:"last_compiled_at,omitempty"`
	SyncEnabled            bool               `json:"sync_enabled" gorm:"column:sync_enabled;not null;default:false"`
	SyncCron               string             `json:"sync_cron" gorm:"column:sync_cron;type:varchar(128);not null;default:''"`
	SyncTimezone           string             `json:"sync_timezone" gorm:"column:sync_timezone;type:varchar(64);not null;default:'UTC'"`
	NextSyncAt             *time.Time         `json:"next_sync_at,omitempty" gorm:"column:next_sync_at"`
	LastScheduledCompileAt *time.Time         `json:"last_scheduled_compile_at,omitempty" gorm:"column:last_scheduled_compile_at"`
	LastScheduleError      string             `json:"last_schedule_error" gorm:"column:last_schedule_error;type:text;not null;default:''"`
	CreatedBy              string             `json:"created_by" gorm:"type:varchar(36);not null;default:''"`
	CreatedAt              time.Time          `json:"created_at"`
	UpdatedAt              time.Time          `json:"updated_at"`
}

// TableName 指定 OntologyDatabase 对应的表名。
func (OntologyDatabase) TableName() string { return "ont_databases" }

// OntologySchema 表示外部业务数据库下的物理 Schema。
type OntologySchema struct {
	ID          string    `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID    uint64    `json:"tenant_id" gorm:"not null"`
	DatabaseID  string    `json:"database_id" gorm:"type:varchar(36);not null"`
	Name        string    `json:"name" gorm:"type:varchar(255);not null"`
	Description string    `json:"description" gorm:"type:text;not null;default:''"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TableName 指定 OntologySchema 对应的表名。
func (OntologySchema) TableName() string { return "ont_schemas" }

// OntologyTable 表示外部业务数据库下的物理表或视图。
type OntologyTable struct {
	ID                   string             `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID             uint64             `json:"tenant_id" gorm:"not null"`
	DatabaseID           string             `json:"database_id" gorm:"type:varchar(36);not null"`
	SchemaID             string             `json:"schema_id" gorm:"type:varchar(36);not null"`
	Name                 string             `json:"name" gorm:"type:varchar(255);not null"`
	TableType            string             `json:"table_type" gorm:"type:varchar(64);not null;default:'BASE TABLE'"`
	PK                   OntologyStringList `json:"pk" gorm:"type:jsonb;not null;default:'[]'"`
	IsJunctionTable      bool               `json:"is_junction_table" gorm:"not null;default:false"`
	RowCountEst          int64              `json:"row_count_est" gorm:"not null;default:0"`
	Description          string             `json:"description" gorm:"type:text;not null;default:''"`
	DescriptionCertified bool               `json:"description_certified" gorm:"not null;default:false"`
	CreatedAt            time.Time          `json:"created_at"`
	UpdatedAt            time.Time          `json:"updated_at"`
}

// TableName 指定 OntologyTable 对应的表名。
func (OntologyTable) TableName() string { return "ont_tables" }

// OntologyColumn 表示物理表的字段定义及数据画像统计信息。
type OntologyColumn struct {
	ID                   string    `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID             uint64    `json:"tenant_id" gorm:"not null"`
	DatabaseID           string    `json:"database_id" gorm:"type:varchar(36);not null"`
	TableID              string    `json:"table_id" gorm:"type:varchar(36);not null"`
	Name                 string    `json:"name" gorm:"type:varchar(255);not null"`
	DataType             string    `json:"data_type" gorm:"type:varchar(128);not null;default:''"`
	IsNullable           *bool     `json:"is_nullable,omitempty"`
	OrdinalPosition      int       `json:"ordinal_position" gorm:"not null;default:0"`
	SampleValues         JSON      `json:"sample_values,omitempty" gorm:"type:jsonb"`
	DistinctValues       JSON      `json:"distinct_values,omitempty" gorm:"type:jsonb"`
	Format               string    `json:"format" gorm:"type:varchar(64);not null;default:''"`
	IsUnique             *bool     `json:"is_unique,omitempty"`
	DistinctRatio        *float64  `json:"distinct_ratio,omitempty"`
	IsNotUseful          bool      `json:"is_not_useful" gorm:"not null;default:false"`
	Description          string    `json:"description" gorm:"type:text;not null;default:''"`
	DescriptionCertified bool      `json:"description_certified" gorm:"not null;default:false"`
	PIIType              string    `json:"pii_type" gorm:"column:pii_type;type:varchar(32);not null;default:''"`
	PIIPolicy            string    `json:"pii_policy" gorm:"column:pii_policy;type:varchar(16);not null;default:''"`
	PIICertified         bool      `json:"pii_certified" gorm:"column:pii_certified;not null;default:false"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// TableName 指定 OntologyColumn 对应的表名。
func (OntologyColumn) TableName() string { return "ont_columns" }

// OntologyForeignKey 表示源数据库声明的物理外键约束。
type OntologyForeignKey struct {
	TenantID       uint64    `json:"tenant_id" gorm:"not null"`
	DatabaseID     string    `json:"database_id" gorm:"type:varchar(36);not null"`
	SourceColumnID string    `json:"source_column_id" gorm:"type:varchar(36);primaryKey"`
	TargetColumnID string    `json:"target_column_id" gorm:"type:varchar(36);primaryKey"`
	LastSeen       time.Time `json:"last_seen"`
}

// TableName 指定 OntologyForeignKey 对应的表名。
func (OntologyForeignKey) TableName() string { return "ont_foreign_keys" }

// OntologyTerm 表示语义本体中的业务概念术语。
type OntologyTerm struct {
	ID               string             `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID         uint64             `json:"tenant_id" gorm:"not null"`
	DatabaseID       string             `json:"database_id" gorm:"type:varchar(36);not null"`
	Name             string             `json:"name" gorm:"type:varchar(255);not null"`
	DisplayName      string             `json:"display_name" gorm:"type:varchar(255);not null;default:''"`
	Description      string             `json:"description" gorm:"type:text;not null;default:''"`
	Synonyms         OntologyStringList `json:"synonyms" gorm:"type:jsonb;not null;default:'[]'"`
	GenerationStatus string             `json:"generation_status" gorm:"type:varchar(32);not null;default:'generated'"`
	Certified        bool               `json:"certified" gorm:"not null;default:false"`
	CreatedAt        time.Time          `json:"created_at"`
	UpdatedAt        time.Time          `json:"updated_at"`
}

// TableName 指定 OntologyTerm 对应的表名。
func (OntologyTerm) TableName() string { return "ont_terms" }

// OntologyTableTerm 表示物理表与业务术语的多对多关联关系。
type OntologyTableTerm struct {
	TenantID uint64 `json:"tenant_id" gorm:"not null"`
	TableID  string `json:"table_id" gorm:"type:varchar(36);primaryKey"`
	TermID   string `json:"term_id" gorm:"type:varchar(36);primaryKey"`
}

// TableName 指定 OntologyTableTerm 对应的表名。
func (OntologyTableTerm) TableName() string { return "ont_table_terms" }

// OntologyTermFamily 表示共享结构模式的同构表族（如分表或历史副本）。
type OntologyTermFamily struct {
	ID         string             `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID   uint64             `json:"tenant_id" gorm:"not null"`
	DatabaseID string             `json:"database_id" gorm:"type:varchar(36);not null"`
	Name       string             `json:"name" gorm:"type:varchar(255);not null"`
	Pattern    string             `json:"pattern" gorm:"type:varchar(255);not null;default:''"`
	TermIDs    OntologyStringList `json:"term_ids" gorm:"type:jsonb;not null;default:'[]'"`
	Certified  bool               `json:"certified" gorm:"not null;default:false"`
	CreatedAt  time.Time          `json:"created_at"`
	UpdatedAt  time.Time          `json:"updated_at"`
}

// TableName 指定 OntologyTermFamily 对应的表名。
func (OntologyTermFamily) TableName() string { return "ont_term_families" }

// OntologyColumnAttribute 表示业务术语下挂载的物理列属性语义映射。
type OntologyColumnAttribute struct {
	ID          string    `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID    uint64    `json:"tenant_id" gorm:"not null"`
	DatabaseID  string    `json:"database_id" gorm:"type:varchar(36);not null"`
	TermID      string    `json:"term_id" gorm:"type:varchar(36);not null"`
	ColumnID    string    `json:"column_id" gorm:"type:varchar(36);not null"`
	Name        string    `json:"name" gorm:"type:varchar(255);not null"`
	Description string    `json:"description" gorm:"type:text;not null;default:''"`
	Certified   bool      `json:"certified" gorm:"not null;default:false"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TableName 指定 OntologyColumnAttribute 对应的表名。
func (OntologyColumnAttribute) TableName() string { return "ont_column_attributes" }

// OntologySemanticFK 表示用于表关联寻路的语义外键（含声明外键、人工外键与实数确认的推断外键）。
type OntologySemanticFK struct {
	ID             string    `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID       uint64    `json:"tenant_id" gorm:"not null"`
	DatabaseID     string    `json:"database_id" gorm:"type:varchar(36);not null"`
	SourceColumnID string    `json:"source_column_id" gorm:"type:varchar(36);not null"`
	TargetColumnID string    `json:"target_column_id" gorm:"type:varchar(36);not null"`
	SourceType     string    `json:"source_type" gorm:"type:varchar(32);not null;default:'declared'"`
	IsDataBacked   bool      `json:"is_data_backed" gorm:"not null;default:false"`
	IsDefaultJoin  bool      `json:"is_default_join" gorm:"not null;default:false"`
	Certified      bool      `json:"certified" gorm:"not null;default:false"`
	IsRejected     bool      `json:"is_rejected" gorm:"not null;default:false"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// TableName 指定 OntologySemanticFK 对应的表名。
func (OntologySemanticFK) TableName() string { return "ont_semantic_fks" }

// OntologySQLAttribute 表示业务术语下沉淀的可复用指标或计算口径 SQL。
type OntologySQLAttribute struct {
	ID            string    `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID      uint64    `json:"tenant_id" gorm:"not null"`
	DatabaseID    string    `json:"database_id" gorm:"type:varchar(36);not null"`
	TermID        string    `json:"term_id" gorm:"type:varchar(36);not null"`
	Name          string    `json:"name" gorm:"type:varchar(255);not null"`
	Description   string    `json:"description" gorm:"type:text;not null;default:''"`
	SQLExpression string    `json:"sql_expression" gorm:"type:text;not null"`
	Certified     bool      `json:"certified" gorm:"not null;default:false"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// TableName 指定 OntologySQLAttribute 对应的表名。
func (OntologySQLAttribute) TableName() string { return "ont_sql_attributes" }

// OntologyCompilationRun 表示一次离线语义本体编译任务的运行状态与统计摘要。
type OntologyCompilationRun struct {
	ID           string     `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID     uint64     `json:"tenant_id" gorm:"not null"`
	DatabaseID   string     `json:"database_id" gorm:"type:varchar(36);not null"`
	Mode         string     `json:"mode" gorm:"type:varchar(32);not null;default:'incremental'"`
	Status       string     `json:"status" gorm:"type:varchar(32);not null;default:'pending'"`
	Stage        string     `json:"stage" gorm:"type:varchar(32);not null;default:''"`
	Progress     int        `json:"progress" gorm:"not null;default:0"`
	ErrorMessage string     `json:"error_message" gorm:"type:text;not null;default:''"`
	Stats        JSONMap    `json:"stats,omitempty" gorm:"type:jsonb;not null;default:'{}'"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// TableName 指定 OntologyCompilationRun 对应的表名。
func (OntologyCompilationRun) TableName() string { return "ont_compilation_runs" }

// OntologyEmbedding 表示存储于 pgvector 的本体与目录对象向量记录。
type OntologyEmbedding struct {
	ID         string    `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID   uint64    `json:"tenant_id" gorm:"not null"`
	DatabaseID string    `json:"database_id" gorm:"type:varchar(36);not null"`
	ObjectType string    `json:"object_type" gorm:"type:varchar(32);not null"`
	ObjectID   string    `json:"object_id" gorm:"type:varchar(36);not null"`
	Content    string    `json:"content" gorm:"type:text;not null"`
	Dimension  int       `json:"dimension" gorm:"not null"`
	Embedding  string    `json:"-" gorm:"column:embedding;type:halfvec"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// TableName 指定 OntologyEmbedding 对应的表名。
func (OntologyEmbedding) TableName() string { return "ont_embeddings" }

// OntologyQueryHistoryRun 表示一次历史 SQL 挖掘任务的执行记录与汇总统计。
type OntologyQueryHistoryRun struct {
	ID               string     `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID         uint64     `json:"tenant_id" gorm:"not null"`
	DatabaseID       string     `json:"database_id" gorm:"type:varchar(36);not null"`
	SourceType       string     `json:"source_type" gorm:"column:source_type;type:varchar(32);not null;default:'upload'"`
	Status           string     `json:"status" gorm:"type:varchar(32);not null;default:'pending'"`
	TotalQueries     int        `json:"total_queries" gorm:"column:total_queries;not null;default:0"`
	ParsedQueries    int        `json:"parsed_queries" gorm:"column:parsed_queries;not null;default:0"`
	FKCandidates     int        `json:"fk_candidates" gorm:"column:fk_candidates;not null;default:0"`
	MetricCandidates int        `json:"metric_candidates" gorm:"column:metric_candidates;not null;default:0"`
	ErrorMessage     string     `json:"error_message" gorm:"column:error_message;type:text;not null;default:''"`
	Stats            JSONMap    `json:"stats,omitempty" gorm:"type:jsonb;not null;default:'{}'"`
	CreatedBy        string     `json:"created_by" gorm:"column:created_by;type:varchar(36);not null;default:''"`
	StartedAt        *time.Time `json:"started_at,omitempty" gorm:"column:started_at"`
	FinishedAt       *time.Time `json:"finished_at,omitempty" gorm:"column:finished_at"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// TableName 指定 OntologyQueryHistoryRun 对应的表名。
func (OntologyQueryHistoryRun) TableName() string { return "ont_query_history_runs" }

// OntologyMiningCandidate 表示从历史 SQL 中挖掘出、待管理员审阅采纳的语义外键或标准指标候选。
type OntologyMiningCandidate struct {
	ID                string     `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID          uint64     `json:"tenant_id" gorm:"not null"`
	DatabaseID        string     `json:"database_id" gorm:"type:varchar(36);not null"`
	RunID             string     `json:"run_id" gorm:"column:run_id;type:varchar(36);not null"`
	CandidateType     string     `json:"candidate_type" gorm:"column:candidate_type;type:varchar(32);not null"`
	Fingerprint       string     `json:"fingerprint" gorm:"type:varchar(64);not null"`
	Status            string     `json:"status" gorm:"type:varchar(32);not null;default:'pending'"`
	Payload           JSONMap    `json:"payload" gorm:"type:jsonb;not null;default:'{}'"`
	Frequency         int        `json:"frequency" gorm:"not null;default:1"`
	SampleSQLRedacted string     `json:"sample_sql_redacted" gorm:"column:sample_sql_redacted;type:text;not null;default:''"`
	ReviewedBy        string     `json:"reviewed_by" gorm:"column:reviewed_by;type:varchar(36);not null;default:''"`
	ReviewedAt        *time.Time `json:"reviewed_at,omitempty" gorm:"column:reviewed_at"`
	RejectReason      string     `json:"reject_reason" gorm:"column:reject_reason;type:text;not null;default:''"`
	AcceptedObjectID  string     `json:"accepted_object_id" gorm:"column:accepted_object_id;type:varchar(36);not null;default:''"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// TableName 指定 OntologyMiningCandidate 对应的表名。
func (OntologyMiningCandidate) TableName() string { return "ont_mining_candidates" }

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/google/uuid"
)

type connectorFactoryFunc func(ctx context.Context, dialect string, cfg connector.ConnectionConfig) (connector.Connector, error)

type sealedOntologyCredential struct {
	DatabaseID string `json:"database_id"`
	TenantID   uint64 `json:"tenant_id"`
	Password   string `json:"password"`
}

type ontologyDatabaseService struct {
	repo             interfaces.OntologyDatabaseRepository
	modelRepo        interfaces.ModelRepository
	connectorFactory connectorFactoryFunc

	schedulerMu sync.RWMutex
	scheduler   interfaces.OntologySyncScheduler
}

// NewOntologyDatabaseService 创建外部业务数据源管理服务实例。
func NewOntologyDatabaseService(
	repo interfaces.OntologyDatabaseRepository,
	modelRepo interfaces.ModelRepository,
) interfaces.OntologyDatabaseService {
	return newOntologyDatabaseServiceWithFactory(repo, modelRepo, connector.NewConnector)
}

func newOntologyDatabaseServiceWithFactory(
	repo interfaces.OntologyDatabaseRepository,
	modelRepo interfaces.ModelRepository,
	factory connectorFactoryFunc,
) interfaces.OntologyDatabaseService {
	if factory == nil {
		factory = connector.NewConnector
	}
	return &ontologyDatabaseService{
		repo:             repo,
		modelRepo:        modelRepo,
		connectorFactory: factory,
	}
}

func (s *ontologyDatabaseService) IsAvailable() bool {
	return s != nil && s.repo != nil && s.repo.IsAvailable()
}

func (s *ontologyDatabaseService) SetSyncScheduler(scheduler interfaces.OntologySyncScheduler) {
	s.schedulerMu.Lock()
	defer s.schedulerMu.Unlock()
	s.scheduler = scheduler
}

func (s *ontologyDatabaseService) getSyncScheduler() interfaces.OntologySyncScheduler {
	s.schedulerMu.RLock()
	defer s.schedulerMu.RUnlock()
	return s.scheduler
}

func (s *ontologyDatabaseService) CreateDatabase(
	ctx context.Context,
	tenantID uint64,
	input *interfaces.OntologyDatabaseCreateInput,
) (*interfaces.OntologyDatabaseDTO, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 {
		return nil, apperrors.NewUnauthorizedError("workspace context is required")
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("database configuration is required")
	}

	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("database connection name is required")
	}
	dialect := strings.ToLower(strings.TrimSpace(input.Dialect))
	if !types.IsValidOntologyDialect(dialect) {
		return nil, apperrors.NewBadRequestError(fmt.Sprintf("unsupported database dialect: %q", input.Dialect))
	}

	connCfg := connector.ConnectionConfig{
		Host:     input.Host,
		Port:     input.Port,
		Database: input.DatabaseName,
		Username: input.Username,
		Password: input.Password,
		SSLMode:  input.SSLMode,
	}
	if err := connCfg.Validate(dialect); err != nil {
		return nil, apperrors.NewBadRequestError(err.Error())
	}

	chatModelID := strings.TrimSpace(input.ChatModelID)
	fastChatModelID := strings.TrimSpace(input.FastChatModelID)
	embeddingModelID := strings.TrimSpace(input.EmbeddingModelID)
	rerankModelID := strings.TrimSpace(input.RerankModelID)
	if err := s.validateModels(ctx, tenantID, chatModelID, fastChatModelID, embeddingModelID, rerankModelID); err != nil {
		return nil, err
	}

	syncCron, syncTimezone, nextSyncAt, err := resolveOntologySyncSchedule(input.SyncEnabled, input.SyncCron, input.SyncTimezone)
	if err != nil {
		return nil, err
	}

	id := uuid.NewString()
	ciphertext, err := sealOntologyPassword(tenantID, id, input.Password)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	entity := &types.OntologyDatabase{
		ID:                   id,
		TenantID:             tenantID,
		Name:                 name,
		Dialect:              dialect,
		ConnectionCiphertext: ciphertext,
		Host:                 connCfg.Host,
		Port:                 connCfg.Port,
		DatabaseName:         connCfg.Database,
		Username:             connCfg.Username,
		SSLMode:              connCfg.SSLMode,
		SchemaWhitelist:      types.OntologyStringList(normalizeSchemaWhitelistInput(input.SchemaWhitelist)),
		ChatModelID:          chatModelID,
		FastChatModelID:      fastChatModelID,
		EmbeddingModelID:     embeddingModelID,
		RerankModelID:        rerankModelID,
		Description:          strings.TrimSpace(input.Description),
		CompileStatus:        types.OntologyCompileStatusIdle,
		SyncEnabled:          input.SyncEnabled,
		SyncCron:             syncCron,
		SyncTimezone:         syncTimezone,
		NextSyncAt:           nextSyncAt,
		CreatedBy:            strings.TrimSpace(input.CreatedBy),
		CreatedAt:            now,
		UpdatedAt:            now,
	}

	if err := s.repo.Create(ctx, entity); err != nil {
		return nil, err
	}
	if entity.SyncEnabled {
		if sched := s.getSyncScheduler(); sched != nil {
			if schedErr := sched.UpsertSchedule(entity); schedErr != nil {
				logger.Warnf(ctx, "[OntologyDatabase] failed to register schedule for new db=%s: %s",
					entity.ID, redactOntologySecrets(schedErr.Error()))
			}
		}
	}
	return toOntologyDatabaseDTO(entity), nil
}

func (s *ontologyDatabaseService) GetDatabase(ctx context.Context, tenantID uint64, id string) (*interfaces.OntologyDatabaseDTO, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 {
		return nil, apperrors.NewUnauthorizedError("workspace context is required")
	}
	entity, err := s.repo.GetByID(ctx, tenantID, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	return toOntologyDatabaseDTO(entity), nil
}

func (s *ontologyDatabaseService) ListDatabases(ctx context.Context, tenantID uint64) ([]*interfaces.OntologyDatabaseDTO, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 {
		return nil, apperrors.NewUnauthorizedError("workspace context is required")
	}
	entities, err := s.repo.List(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	dtos := make([]*interfaces.OntologyDatabaseDTO, 0, len(entities))
	for _, entity := range entities {
		dtos = append(dtos, toOntologyDatabaseDTO(entity))
	}
	return dtos, nil
}

func (s *ontologyDatabaseService) UpdateDatabase(
	ctx context.Context,
	tenantID uint64,
	id string,
	input *interfaces.OntologyDatabaseUpdateInput,
) (*interfaces.OntologyDatabaseDTO, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 {
		return nil, apperrors.NewUnauthorizedError("workspace context is required")
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("update payload is required")
	}

	existing, err := s.repo.GetByID(ctx, tenantID, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}

	updated := *existing
	if input.Name != nil {
		updated.Name = strings.TrimSpace(*input.Name)
		if updated.Name == "" {
			return nil, apperrors.NewBadRequestError("database connection name is required")
		}
	}
	if input.Dialect != nil {
		d := strings.ToLower(strings.TrimSpace(*input.Dialect))
		if !types.IsValidOntologyDialect(d) {
			return nil, apperrors.NewBadRequestError(fmt.Sprintf("unsupported database dialect: %q", *input.Dialect))
		}
		updated.Dialect = d
	}
	if input.Host != nil {
		updated.Host = *input.Host
	}
	if input.Port != nil {
		updated.Port = *input.Port
	}
	if input.DatabaseName != nil {
		updated.DatabaseName = *input.DatabaseName
	}
	if input.Username != nil {
		updated.Username = *input.Username
	}
	if input.SSLMode != nil {
		updated.SSLMode = *input.SSLMode
	}
	if input.SchemaWhitelist != nil {
		updated.SchemaWhitelist = types.OntologyStringList(normalizeSchemaWhitelistInput(*input.SchemaWhitelist))
	}
	if input.ChatModelID != nil {
		updated.ChatModelID = strings.TrimSpace(*input.ChatModelID)
	}
	if input.FastChatModelID != nil {
		updated.FastChatModelID = strings.TrimSpace(*input.FastChatModelID)
	}
	if input.EmbeddingModelID != nil {
		updated.EmbeddingModelID = strings.TrimSpace(*input.EmbeddingModelID)
	}
	if input.RerankModelID != nil {
		updated.RerankModelID = strings.TrimSpace(*input.RerankModelID)
	}
	if input.Description != nil {
		updated.Description = strings.TrimSpace(*input.Description)
	}
	scheduleChanged := false
	if input.SyncEnabled != nil {
		updated.SyncEnabled = *input.SyncEnabled
		scheduleChanged = true
	}
	if input.SyncCron != nil {
		updated.SyncCron = *input.SyncCron
		scheduleChanged = true
	}
	if input.SyncTimezone != nil {
		updated.SyncTimezone = *input.SyncTimezone
		scheduleChanged = true
	}
	if scheduleChanged {
		syncCron, syncTimezone, nextSyncAt, schedErr := resolveOntologySyncSchedule(updated.SyncEnabled, updated.SyncCron, updated.SyncTimezone)
		if schedErr != nil {
			return nil, schedErr
		}
		updated.SyncCron = syncCron
		updated.SyncTimezone = syncTimezone
		updated.NextSyncAt = nextSyncAt
		updated.LastScheduleError = ""
	}

	connCfg := connector.ConnectionConfig{
		Host:     updated.Host,
		Port:     updated.Port,
		Database: updated.DatabaseName,
		Username: updated.Username,
		SSLMode:  updated.SSLMode,
	}
	if err := connCfg.Validate(updated.Dialect); err != nil {
		return nil, apperrors.NewBadRequestError(err.Error())
	}
	updated.Host = connCfg.Host
	updated.Port = connCfg.Port
	updated.DatabaseName = connCfg.Database
	updated.Username = connCfg.Username
	updated.SSLMode = connCfg.SSLMode

	if err := s.validateModels(ctx, tenantID, updated.ChatModelID, updated.FastChatModelID, updated.EmbeddingModelID, updated.RerankModelID); err != nil {
		return nil, err
	}

	// 更新语义：仅当传入非空新密码时重新加密，空密码/nil 保留现有加密凭据不覆盖。
	if input.Password != nil && *input.Password != "" {
		ciphertext, sealErr := sealOntologyPassword(tenantID, updated.ID, *input.Password)
		if sealErr != nil {
			return nil, sealErr
		}
		updated.ConnectionCiphertext = ciphertext
	}

	updated.UpdatedAt = time.Now().UTC()
	if err := s.repo.Update(ctx, &updated); err != nil {
		return nil, err
	}
	if scheduleChanged {
		if sched := s.getSyncScheduler(); sched != nil {
			if schedErr := sched.UpsertSchedule(&updated); schedErr != nil {
				logger.Warnf(ctx, "[OntologyDatabase] failed to reload schedule for db=%s: %s",
					updated.ID, redactOntologySecrets(schedErr.Error()))
			}
		}
	}
	return toOntologyDatabaseDTO(&updated), nil
}

func (s *ontologyDatabaseService) UpdateDatabaseSchedule(
	ctx context.Context,
	tenantID uint64,
	id string,
	input *interfaces.OntologyScheduleUpdateInput,
) (*interfaces.OntologyDatabaseDTO, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 {
		return nil, apperrors.NewUnauthorizedError("workspace context is required")
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("schedule update payload is required")
	}

	existing, err := s.repo.GetByID(ctx, tenantID, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}

	syncCron, syncTimezone, nextSyncAt, err := resolveOntologySyncSchedule(input.SyncEnabled, input.SyncCron, input.SyncTimezone)
	if err != nil {
		return nil, err
	}

	updated := *existing
	updated.SyncEnabled = input.SyncEnabled
	updated.SyncCron = syncCron
	updated.SyncTimezone = syncTimezone
	updated.NextSyncAt = nextSyncAt
	updated.LastScheduleError = ""
	updated.UpdatedAt = time.Now().UTC()

	if err := s.repo.Update(ctx, &updated); err != nil {
		return nil, err
	}
	if sched := s.getSyncScheduler(); sched != nil {
		if schedErr := sched.UpsertSchedule(&updated); schedErr != nil {
			logger.Warnf(ctx, "[OntologyDatabase] failed to reload schedule for db=%s: %s",
				updated.ID, redactOntologySecrets(schedErr.Error()))
		}
	}
	return toOntologyDatabaseDTO(&updated), nil
}

func (s *ontologyDatabaseService) DeleteDatabase(ctx context.Context, tenantID uint64, id string) error {
	if !s.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 {
		return apperrors.NewUnauthorizedError("workspace context is required")
	}
	trimmedID := strings.TrimSpace(id)
	if err := s.repo.Delete(ctx, tenantID, trimmedID); err != nil {
		return err
	}
	if sched := s.getSyncScheduler(); sched != nil {
		sched.RemoveSchedule(trimmedID)
	}
	return nil
}

func (s *ontologyDatabaseService) TestConnection(
	ctx context.Context,
	input *interfaces.OntologyConnectionTestInput,
) (*interfaces.OntologyConnectionTestResult, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("connection test payload is required")
	}

	dialect := strings.ToLower(strings.TrimSpace(input.Dialect))
	connCfg := connector.ConnectionConfig{
		Host:     input.Host,
		Port:     input.Port,
		Database: input.DatabaseName,
		Username: input.Username,
		Password: input.Password,
		SSLMode:  input.SSLMode,
	}
	if err := connCfg.Validate(dialect); err != nil {
		return nil, apperrors.NewBadRequestError(err.Error())
	}
	return s.runConnectionTest(ctx, dialect, connCfg), nil
}

func (s *ontologyDatabaseService) TestSavedConnection(
	ctx context.Context,
	tenantID uint64,
	id string,
) (*interfaces.OntologyConnectionTestResult, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 {
		return nil, apperrors.NewUnauthorizedError("workspace context is required")
	}
	dialect, connCfg, err := s.loadDecryptedConfig(ctx, tenantID, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	return s.runConnectionTest(ctx, dialect, connCfg), nil
}

func (s *ontologyDatabaseService) ListRemoteSchemas(ctx context.Context, tenantID uint64, id string) ([]string, error) {
	conn, err := s.OpenConnector(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	return conn.ListSchemas(ctx)
}

func (s *ontologyDatabaseService) OpenConnector(ctx context.Context, tenantID uint64, id string) (connector.Connector, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 {
		return nil, apperrors.NewUnauthorizedError("workspace context is required")
	}
	dialect, connCfg, ciphertext, err := s.loadDecryptedConfigWithCipher(ctx, tenantID, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	conn, err := s.connectorFactory(ctx, dialect, connCfg)
	if err != nil {
		return nil, sanitizeOntologyError(err, connCfg.Password, ciphertext)
	}
	return newRedactingConnector(conn, connCfg.Password, ciphertext), nil
}

func (s *ontologyDatabaseService) loadDecryptedConfig(
	ctx context.Context,
	tenantID uint64,
	id string,
) (string, connector.ConnectionConfig, error) {
	dialect, connCfg, _, err := s.loadDecryptedConfigWithCipher(ctx, tenantID, id)
	return dialect, connCfg, err
}

func (s *ontologyDatabaseService) loadDecryptedConfigWithCipher(
	ctx context.Context,
	tenantID uint64,
	id string,
) (string, connector.ConnectionConfig, string, error) {
	entity, err := s.repo.GetByID(ctx, tenantID, id)
	if err != nil {
		return "", connector.ConnectionConfig{}, "", err
	}
	password, err := openOntologyPassword(entity)
	if err != nil {
		return "", connector.ConnectionConfig{}, "", err
	}
	connCfg := connector.ConnectionConfig{
		Host:     entity.Host,
		Port:     entity.Port,
		Database: entity.DatabaseName,
		Username: entity.Username,
		Password: password,
		SSLMode:  entity.SSLMode,
	}
	if err := connCfg.Validate(entity.Dialect); err != nil {
		return "", connector.ConnectionConfig{}, "", err
	}
	return entity.Dialect, connCfg, entity.ConnectionCiphertext, nil
}

func (s *ontologyDatabaseService) runConnectionTest(
	ctx context.Context,
	dialect string,
	connCfg connector.ConnectionConfig,
) *interfaces.OntologyConnectionTestResult {
	start := time.Now()
	conn, err := s.connectorFactory(ctx, dialect, connCfg)
	if err != nil {
		return &interfaces.OntologyConnectionTestResult{
			OK:        false,
			LatencyMS: time.Since(start).Milliseconds(),
			Message:   redactOntologySecrets(err.Error(), connCfg.Password),
		}
	}
	defer func() { _ = conn.Close() }()

	if err := conn.Ping(ctx); err != nil {
		return &interfaces.OntologyConnectionTestResult{
			OK:        false,
			LatencyMS: time.Since(start).Milliseconds(),
			Message:   redactOntologySecrets(err.Error(), connCfg.Password),
		}
	}
	schemas, err := conn.ListSchemas(ctx)
	if err != nil {
		return &interfaces.OntologyConnectionTestResult{
			OK:        false,
			LatencyMS: time.Since(start).Milliseconds(),
			Message:   redactOntologySecrets(err.Error(), connCfg.Password),
		}
	}
	return &interfaces.OntologyConnectionTestResult{
		OK:        true,
		LatencyMS: time.Since(start).Milliseconds(),
		Schemas:   schemas,
		Message:   "connection succeeded",
	}
}

func (s *ontologyDatabaseService) validateModels(
	ctx context.Context,
	tenantID uint64,
	chatModelID, fastChatModelID, embeddingModelID, rerankModelID string,
) error {
	if chatModelID == "" && fastChatModelID == "" && embeddingModelID == "" && rerankModelID == "" {
		return nil
	}
	if s.modelRepo == nil {
		return apperrors.NewBadRequestError("model repository is not configured")
	}
	if chatModelID != "" {
		model, err := s.modelRepo.GetByID(ctx, tenantID, chatModelID)
		if err != nil {
			return fmt.Errorf("validate chat model: %w", err)
		}
		if model == nil || model.TenantID != tenantID {
			return apperrors.NewBadRequestError("chat model not found in current workspace")
		}
		if model.Type != types.ModelTypeKnowledgeQA {
			return apperrors.NewBadRequestError("chat_model_id must reference a KnowledgeQA model")
		}
	}
	if fastChatModelID != "" {
		model, err := s.modelRepo.GetByID(ctx, tenantID, fastChatModelID)
		if err != nil {
			return fmt.Errorf("validate fast chat model: %w", err)
		}
		if model == nil || model.TenantID != tenantID {
			return apperrors.NewBadRequestError("fast chat model not found in current workspace")
		}
		if model.Type != types.ModelTypeKnowledgeQA {
			return apperrors.NewBadRequestError("fast_chat_model_id must reference a KnowledgeQA model")
		}
	}
	if embeddingModelID != "" {
		model, err := s.modelRepo.GetByID(ctx, tenantID, embeddingModelID)
		if err != nil {
			return fmt.Errorf("validate embedding model: %w", err)
		}
		if model == nil || model.TenantID != tenantID {
			return apperrors.NewBadRequestError("embedding model not found in current workspace")
		}
		if model.Type != types.ModelTypeEmbedding {
			return apperrors.NewBadRequestError("embedding_model_id must reference an Embedding model")
		}
	}
	if rerankModelID != "" {
		model, err := s.modelRepo.GetByID(ctx, tenantID, rerankModelID)
		if err != nil {
			return fmt.Errorf("validate rerank model: %w", err)
		}
		if model == nil || model.TenantID != tenantID {
			return apperrors.NewBadRequestError("rerank model not found in current workspace")
		}
		if model.Type != types.ModelTypeRerank {
			return apperrors.NewBadRequestError("rerank_model_id must reference a Rerank model")
		}
	}
	return nil
}

func sealOntologyPassword(tenantID uint64, dbID, password string) (string, error) {
	if password == "" {
		return "", nil
	}
	key := utils.GetAESKey()
	if key == nil {
		return "", types.ErrOntologyEncryptionUnavailable
	}
	payload, err := json.Marshal(sealedOntologyCredential{
		DatabaseID: dbID,
		TenantID:   tenantID,
		Password:   password,
	})
	if err != nil {
		return "", err
	}
	return utils.EncryptAESGCM(string(payload), key)
}

func openOntologyPassword(db *types.OntologyDatabase) (string, error) {
	if db == nil || db.ConnectionCiphertext == "" {
		return "", nil
	}
	if !strings.HasPrefix(db.ConnectionCiphertext, utils.EncPrefix) {
		return "", types.ErrOntologyEncryptionUnavailable
	}
	key := utils.GetAESKey()
	if key == nil {
		return "", types.ErrOntologyEncryptionUnavailable
	}
	raw, err := utils.DecryptAESGCM(db.ConnectionCiphertext, key)
	if err != nil {
		return "", sanitizeOntologyError(fmt.Errorf("decrypt ontology database credentials: %w", err), db.ConnectionCiphertext)
	}
	var sealed sealedOntologyCredential
	if err := json.Unmarshal([]byte(raw), &sealed); err != nil {
		return "", fmt.Errorf("decode ontology database credentials: %w", err)
	}
	if sealed.DatabaseID != db.ID || sealed.TenantID != db.TenantID {
		return "", types.ErrOntologyEncryptionUnavailable
	}
	return sealed.Password, nil
}

type redactingConnector struct {
	inner   connector.Connector
	secrets []string
}

func newRedactingConnector(inner connector.Connector, secrets ...string) connector.Connector {
	if inner == nil {
		return nil
	}
	filtered := make([]string, 0, len(secrets))
	for _, s := range secrets {
		if s != "" {
			filtered = append(filtered, s)
		}
	}
	return &redactingConnector{
		inner:   inner,
		secrets: filtered,
	}
}

func (c *redactingConnector) Dialect() string {
	return c.inner.Dialect()
}

func (c *redactingConnector) Close() error {
	return sanitizeOntologyError(c.inner.Close(), c.secrets...)
}

func (c *redactingConnector) Ping(ctx context.Context) error {
	return sanitizeOntologyError(c.inner.Ping(ctx), c.secrets...)
}

func (c *redactingConnector) ListSchemas(ctx context.Context) ([]string, error) {
	res, err := c.inner.ListSchemas(ctx)
	if err != nil {
		return nil, sanitizeOntologyError(err, c.secrets...)
	}
	return res, nil
}

func (c *redactingConnector) ExtractCatalog(ctx context.Context, schemaWhitelist []string) (*connector.CatalogSnapshot, error) {
	res, err := c.inner.ExtractCatalog(ctx, schemaWhitelist)
	if err != nil {
		return nil, sanitizeOntologyError(err, c.secrets...)
	}
	return res, nil
}

func (c *redactingConnector) SampleTable(ctx context.Context, schema, table string, columns []string, limit int) (*connector.QueryResult, error) {
	res, err := c.inner.SampleTable(ctx, schema, table, columns, limit)
	if err != nil {
		return nil, sanitizeOntologyError(err, c.secrets...)
	}
	return res, nil
}

func (c *redactingConnector) ProbeDistinctValues(ctx context.Context, schema, table, column string, limit int, orderAsc bool) ([]any, error) {
	res, err := c.inner.ProbeDistinctValues(ctx, schema, table, column, limit, orderAsc)
	if err != nil {
		return nil, sanitizeOntologyError(err, c.secrets...)
	}
	return res, nil
}

func (c *redactingConnector) CountNonNullBatch(ctx context.Context, schema, table string, columns []string) (map[string]int64, error) {
	res, err := c.inner.CountNonNullBatch(ctx, schema, table, columns)
	if err != nil {
		return nil, sanitizeOntologyError(err, c.secrets...)
	}
	return res, nil
}

func (c *redactingConnector) VerifyJoin(ctx context.Context, leftSchema, leftTable, leftCol, rightSchema, rightTable, rightCol string) (bool, error) {
	ok, err := c.inner.VerifyJoin(ctx, leftSchema, leftTable, leftCol, rightSchema, rightTable, rightCol)
	if err != nil {
		return false, sanitizeOntologyError(err, c.secrets...)
	}
	return ok, nil
}

func (c *redactingConnector) ExecuteReadOnly(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error) {
	res, err := c.inner.ExecuteReadOnly(ctx, query, timeout, maxRows)
	if err != nil {
		return nil, sanitizeOntologyError(err, c.secrets...)
	}
	return res, nil
}

// ExtractQueryHistory 转发可选的历史查询抽取接口并对连接凭据错误脱敏。
func (c *redactingConnector) ExtractQueryHistory(ctx context.Context, limit int) ([]connector.QueryHistoryEntry, error) {
	extractor, ok := c.inner.(connector.QueryHistoryExtractor)
	if !ok {
		return nil, types.ErrOntologyQueryHistoryUnsupported
	}
	entries, err := extractor.ExtractQueryHistory(ctx, limit)
	if err != nil {
		return nil, sanitizeOntologyError(err, c.secrets...)
	}
	return entries, nil
}

var ontologyEncTokenRE = regexp.MustCompile(regexp.QuoteMeta(utils.EncPrefix) + `[A-Za-z0-9_-]+`)

// redactOntologySecrets 脱敏错误信息或日志中的加密凭据片段与明文/URL/JSON 转义密码。
func redactOntologySecrets(msg string, secrets ...string) string {
	if msg == "" {
		return ""
	}
	out := ontologyEncTokenRE.ReplaceAllString(msg, "[REDACTED]")
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		out = strings.ReplaceAll(out, secret, "[REDACTED]")
		if q := url.QueryEscape(secret); q != "" && q != secret {
			out = strings.ReplaceAll(out, q, "[REDACTED]")
		}
		if p := url.PathEscape(secret); p != "" && p != secret {
			out = strings.ReplaceAll(out, p, "[REDACTED]")
		}
		if rawJSON, err := json.Marshal(secret); err == nil && len(rawJSON) >= 2 {
			escaped := string(rawJSON[1 : len(rawJSON)-1])
			if escaped != "" && escaped != secret {
				out = strings.ReplaceAll(out, escaped, "[REDACTED]")
			}
		}
	}
	return out
}

func sanitizeOntologyError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	orig := err.Error()
	clean := redactOntologySecrets(orig, secrets...)
	if clean == orig {
		return err
	}
	return errors.New(clean)
}

func normalizeSchemaWhitelistInput(schemas []string) []string {
	if len(schemas) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(schemas))
	out := make([]string, 0, len(schemas))
	for _, s := range schemas {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func resolveOntologySyncSchedule(enabled bool, cronExpr, timezone string) (string, string, *time.Time, error) {
	trimmedCron := strings.TrimSpace(cronExpr)
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		tz = "UTC"
	}
	if enabled {
		nextRun, err := types.ValidateOntologySyncCron(trimmedCron, tz)
		if err != nil {
			return "", "", nil, apperrors.NewBadRequestError(err.Error())
		}
		return trimmedCron, tz, &nextRun, nil
	}
	if trimmedCron != "" {
		if _, err := types.ValidateOntologySyncCron(trimmedCron, tz); err != nil {
			return "", "", nil, apperrors.NewBadRequestError(err.Error())
		}
	} else if _, _, err := types.ValidateOntologySyncTimezone(tz); err != nil {
		return "", "", nil, apperrors.NewBadRequestError(err.Error())
	}
	return trimmedCron, tz, nil, nil
}

func toOntologyDatabaseDTO(db *types.OntologyDatabase) *interfaces.OntologyDatabaseDTO {
	if db == nil {
		return nil
	}
	whitelist := make([]string, len(db.SchemaWhitelist))
	copy(whitelist, db.SchemaWhitelist)
	return &interfaces.OntologyDatabaseDTO{
		ID:                     db.ID,
		TenantID:               db.TenantID,
		Name:                   db.Name,
		Dialect:                db.Dialect,
		Host:                   db.Host,
		Port:                   db.Port,
		DatabaseName:           db.DatabaseName,
		Username:               db.Username,
		HasPassword:            db.ConnectionCiphertext != "",
		SSLMode:                db.SSLMode,
		SchemaWhitelist:        whitelist,
		ChatModelID:            db.ChatModelID,
		FastChatModelID:        db.FastChatModelID,
		EmbeddingModelID:       db.EmbeddingModelID,
		RerankModelID:          db.RerankModelID,
		Description:            db.Description,
		CompileStatus:          db.CompileStatus,
		LastCompiledAt:         db.LastCompiledAt,
		SyncEnabled:            db.SyncEnabled,
		SyncCron:               db.SyncCron,
		SyncTimezone:           db.SyncTimezone,
		NextSyncAt:             db.NextSyncAt,
		LastScheduledCompileAt: db.LastScheduledCompileAt,
		LastScheduleError:      db.LastScheduleError,
		CreatedBy:              db.CreatedBy,
		CreatedAt:              db.CreatedAt,
		UpdatedAt:              db.UpdatedAt,
	}
}

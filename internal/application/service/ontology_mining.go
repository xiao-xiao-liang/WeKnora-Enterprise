package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/miner"
	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

const (
	// ontologyMineHistoryTaskType 将在 P9.6 提升并统一至 types.TypeOntologyMineHistory。
	ontologyMineHistoryTaskType    = "ontology:mine_history"
	defaultOntologyMiningTimeout   = 15 * time.Minute
	maxOntologyMiningErrorLen      = 4096
	ontologyMiningStatusWriteDelay = 10 * time.Second
)

type sqlAttributeEmbeddingSyncer interface {
	SyncSQLAttributeEmbedding(ctx context.Context, tenantID uint64, databaseID string, term *types.OntologyTerm, attr *types.OntologySQLAttribute) (bool, string)
}

type sealedMiningUploadPayload struct {
	TenantID   uint64                        `json:"tenant_id"`
	DatabaseID string                        `json:"database_id"`
	RunID      string                        `json:"run_id"`
	Entries    []connector.QueryHistoryEntry `json:"entries"`
}

func sealUploadedMiningEntries(tenantID uint64, databaseID, runID string, entries []connector.QueryHistoryEntry) (string, error) {
	if len(entries) == 0 {
		return "", nil
	}
	key := utils.GetAESKey()
	if key == nil {
		return "", types.ErrOntologyEncryptionUnavailable
	}
	raw, err := json.Marshal(sealedMiningUploadPayload{
		TenantID:   tenantID,
		DatabaseID: databaseID,
		RunID:      runID,
		Entries:    entries,
	})
	if err != nil {
		return "", fmt.Errorf("encode uploaded mining entries: %w", err)
	}
	return utils.EncryptAESGCM(string(raw), key)
}

func openUploadedMiningEntries(tenantID uint64, databaseID, runID, ciphertext string) ([]connector.QueryHistoryEntry, error) {
	if strings.TrimSpace(ciphertext) == "" {
		return nil, nil
	}
	if !strings.HasPrefix(ciphertext, utils.EncPrefix) {
		return nil, types.ErrOntologyEncryptionUnavailable
	}
	key := utils.GetAESKey()
	if key == nil {
		return nil, types.ErrOntologyEncryptionUnavailable
	}
	raw, err := utils.DecryptAESGCM(ciphertext, key)
	if err != nil {
		return nil, sanitizeOntologyError(fmt.Errorf("decrypt uploaded mining entries: %w", err), ciphertext)
	}
	var sealed sealedMiningUploadPayload
	if err := json.Unmarshal([]byte(raw), &sealed); err != nil {
		return nil, fmt.Errorf("decode uploaded mining entries: %w", err)
	}
	if sealed.TenantID != tenantID || sealed.DatabaseID != databaseID || sealed.RunID != runID {
		return nil, errors.New("uploaded mining entries binding mismatch")
	}
	return sealed.Entries, nil
}

type ontologyMineHistoryPayload struct {
	types.TracingContext
	TenantID                  uint64 `json:"tenant_id"`
	DatabaseID                string `json:"database_id"`
	RunID                     string `json:"run_id"`
	UploadedEntriesCiphertext string `json:"uploaded_entries_ciphertext,omitempty"`
	Limit                     int    `json:"limit,omitempty"`
	VerifyJoin                bool   `json:"verify_join,omitempty"`
}

type ontologyMiningService struct {
	dbRepo       interfaces.OntologyDatabaseRepository
	dbSvc        interfaces.OntologyDatabaseService
	catalogRepo  interfaces.OntologyCatalogRepository
	semanticRepo interfaces.OntologySemanticRepository
	miningRepo   interfaces.OntologyMiningRepository
	govSvc       interfaces.OntologyGovernanceService
	modelSvc     interfaces.ModelService
	enqueuer     interfaces.TaskEnqueuer
	nowFn        func() time.Time
}

// NewOntologyMiningService 创建历史查询日志挖掘编排与候选审阅采纳闭环服务。
func NewOntologyMiningService(
	dbRepo interfaces.OntologyDatabaseRepository,
	dbSvc interfaces.OntologyDatabaseService,
	catalogRepo interfaces.OntologyCatalogRepository,
	semanticRepo interfaces.OntologySemanticRepository,
	miningRepo interfaces.OntologyMiningRepository,
	govSvc interfaces.OntologyGovernanceService,
	modelSvc interfaces.ModelService,
	enqueuer interfaces.TaskEnqueuer,
) interfaces.OntologyMiningService {
	return &ontologyMiningService{
		dbRepo:       dbRepo,
		dbSvc:        dbSvc,
		catalogRepo:  catalogRepo,
		semanticRepo: semanticRepo,
		miningRepo:   miningRepo,
		govSvc:       govSvc,
		modelSvc:     modelSvc,
		enqueuer:     enqueuer,
		nowFn:        func() time.Time { return time.Now().UTC() },
	}
}

func (s *ontologyMiningService) currentTime() time.Time {
	if s.nowFn != nil {
		return s.nowFn().UTC()
	}
	return time.Now().UTC()
}

func (s *ontologyMiningService) IsAvailable() bool {
	return s != nil &&
		s.dbRepo != nil && s.dbRepo.IsAvailable() &&
		s.catalogRepo != nil && s.catalogRepo.IsAvailable() &&
		s.semanticRepo != nil && s.semanticRepo.IsAvailable() &&
		s.miningRepo != nil && s.miningRepo.IsAvailable()
}

func supportsDBStatsQueryHistory(dialect string) bool {
	switch strings.ToLower(strings.TrimSpace(dialect)) {
	case types.OntologyDialectPostgres, types.OntologyDialectMySQL:
		return true
	default:
		return false
	}
}

func (s *ontologyMiningService) requireDatabase(ctx context.Context, tenantID uint64, databaseID string) (*types.OntologyDatabase, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 {
		return nil, apperrors.NewUnauthorizedError("workspace context is required")
	}
	dbID := strings.TrimSpace(databaseID)
	if dbID == "" {
		return nil, apperrors.NewBadRequestError("database_id is required")
	}
	return s.dbRepo.GetByID(ctx, tenantID, dbID)
}

func (s *ontologyMiningService) TriggerMining(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	input *interfaces.OntologyMineHistoryInput,
) (*types.OntologyQueryHistoryRun, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("mining input is required")
	}
	if s.enqueuer == nil {
		return nil, errors.New("task enqueuer is not configured")
	}

	sourceType := strings.ToLower(strings.TrimSpace(input.SourceType))
	if !types.IsValidOntologyMiningSourceType(sourceType) {
		return nil, apperrors.NewBadRequestError(fmt.Sprintf("unsupported mining source_type: %q", input.SourceType))
	}

	var uploadedEntries []connector.QueryHistoryEntry
	switch sourceType {
	case types.OntologyMiningSourceUpload:
		parsed, parseErr := miner.ParseUploadedQueryHistory(input.Format, []byte(input.Content))
		if parseErr != nil {
			return nil, apperrors.NewBadRequestError(parseErr.Error())
		}
		// 入队 Redis/Asynq 前校验系统 AES 密钥可用，避免无密钥时先落库再失败。
		if utils.GetAESKey() == nil {
			return nil, types.ErrOntologyEncryptionUnavailable
		}
		uploadedEntries = parsed
	case types.OntologyMiningSourceDBStats:
		if !supportsDBStatsQueryHistory(db.Dialect) {
			return nil, types.ErrOntologyQueryHistoryUnsupported
		}
	}

	limit := input.Limit
	if limit <= 0 || limit > connector.MaxQueryHistoryLimit {
		limit = connector.DefaultQueryHistoryLimit
	}
	verifyJoin := true
	if input.VerifyJoin != nil {
		verifyJoin = *input.VerifyJoin
	}

	now := s.currentTime()
	run := &types.OntologyQueryHistoryRun{
		ID:         uuid.NewString(),
		TenantID:   tenantID,
		DatabaseID: db.ID,
		SourceType: sourceType,
		Status:     types.OntologyMiningRunStatusPending,
		Stats:      types.JSONMap{},
		CreatedBy:  strings.TrimSpace(input.CreatedBy),
		CreatedAt:  now,
		UpdatedAt:  now,
	}

	// 使用 AES-256-GCM 加密上传 SQL 后再写入 Redis/Asynq 载荷：
	// 既保证队列中零明文敏感 SQL，又保留精确数值字面量（如 0.9 vs 0.8），避免指标语义被压缩失真。
	var uploadedCiphertext string
	if sourceType == types.OntologyMiningSourceUpload {
		sealed, sealErr := sealUploadedMiningEntries(tenantID, db.ID, run.ID, uploadedEntries)
		if sealErr != nil {
			return nil, sealErr
		}
		uploadedCiphertext = sealed
	}

	if err := s.miningRepo.CreateRun(ctx, run); err != nil {
		return nil, err
	}

	payload := ontologyMineHistoryPayload{
		TenantID:                  tenantID,
		DatabaseID:                db.ID,
		RunID:                     run.ID,
		UploadedEntriesCiphertext: uploadedCiphertext,
		Limit:                     limit,
		VerifyJoin:                verifyJoin,
	}
	langfuse.InjectTracing(ctx, &payload)
	body, err := json.Marshal(payload)
	if err != nil {
		s.failMiningRunBestEffort(ctx, run, err.Error())
		return nil, fmt.Errorf("marshal ontology mining payload: %w", err)
	}

	task := asynq.NewTask(ontologyMineHistoryTaskType, body)
	if _, err := s.enqueuer.Enqueue(
		task,
		asynq.Queue(types.QueueOntology),
		asynq.MaxRetry(0),
		asynq.Timeout(defaultOntologyMiningTimeout),
	); err != nil {
		s.failMiningRunBestEffort(ctx, run, err.Error())
		return nil, fmt.Errorf("enqueue ontology mining task: %w", err)
	}
	return run, nil
}

func (s *ontologyMiningService) Handle(ctx context.Context, t *asynq.Task) error {
	if t == nil {
		return fmt.Errorf("ontology mining task is nil: %w", asynq.SkipRetry)
	}
	if !s.IsAvailable() {
		logger.Warnf(ctx, "[OntologyMining] skipped task because ontology repository is unavailable")
		return fmt.Errorf("%w: %w", types.ErrOntologyUnavailable, asynq.SkipRetry)
	}

	var payload ontologyMineHistoryPayload
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		return fmt.Errorf("decode ontology mining payload: %w: %w", err, asynq.SkipRetry)
	}
	payload.DatabaseID = strings.TrimSpace(payload.DatabaseID)
	payload.RunID = strings.TrimSpace(payload.RunID)
	if payload.TenantID == 0 || payload.DatabaseID == "" || payload.RunID == "" {
		return fmt.Errorf("ontology mining payload missing tenant_id, database_id or run_id: %w", asynq.SkipRetry)
	}

	uploadedEntries, err := openUploadedMiningEntries(payload.TenantID, payload.DatabaseID, payload.RunID, payload.UploadedEntriesCiphertext)
	if err != nil {
		if run, getErr := s.miningRepo.GetRunByID(ctx, payload.TenantID, payload.DatabaseID, payload.RunID); getErr == nil {
			s.failMiningRunBestEffort(ctx, run, err.Error())
		}
		return fmt.Errorf("%w: %w", err, asynq.SkipRetry)
	}

	return s.executeMiningRunWithEntries(ctx, payload.TenantID, payload.DatabaseID, payload.RunID, uploadedEntries, payload.Limit, payload.VerifyJoin)
}

func (s *ontologyMiningService) ExecuteMiningRun(
	ctx context.Context,
	tenantID uint64,
	databaseID, runID string,
	uploadedEntries []byte,
	limit int,
	verifyJoin bool,
) error {
	if !s.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	var entries []connector.QueryHistoryEntry
	if len(uploadedEntries) > 0 {
		if err := json.Unmarshal(uploadedEntries, &entries); err != nil {
			return fmt.Errorf("decode uploaded entries: %w", err)
		}
	}
	return s.executeMiningRunWithEntries(ctx, tenantID, databaseID, runID, entries, limit, verifyJoin)
}

func (s *ontologyMiningService) executeMiningRunWithEntries(
	ctx context.Context,
	tenantID uint64,
	databaseID, runID string,
	uploadedEntries []connector.QueryHistoryEntry,
	limit int,
	verifyJoin bool,
) error {
	run, err := s.miningRepo.GetRunByID(ctx, tenantID, databaseID, runID)
	if err != nil {
		if errors.Is(err, types.ErrOntologyMiningRunNotFound) {
			return fmt.Errorf("%w: %w", err, asynq.SkipRetry)
		}
		return err
	}
	if run.Status == types.OntologyMiningRunStatusSucceeded || run.Status == types.OntologyMiningRunStatusFailed {
		return nil
	}

	db, err := s.dbRepo.GetByID(ctx, tenantID, databaseID)
	if err != nil {
		s.failMiningRunBestEffort(ctx, run, err.Error())
		if errors.Is(err, types.ErrOntologyDatabaseNotFound) {
			return nil
		}
		return err
	}

	startedAt := time.Now().UTC()
	run.Status = types.OntologyMiningRunStatusRunning
	run.StartedAt = &startedAt
	run.UpdatedAt = startedAt
	if run.Stats == nil {
		run.Stats = types.JSONMap{}
	}
	if err := s.miningRepo.UpdateRun(ctx, run); err != nil {
		return err
	}

	plainPassword, _ := openOntologyPassword(db)
	redactErr := func(e error) error {
		return sanitizeOntologyError(e, db.ConnectionCiphertext, plainPassword)
	}

	var entries []connector.QueryHistoryEntry
	var conn connector.Connector
	if run.SourceType == types.OntologyMiningSourceDBStats {
		if !supportsDBStatsQueryHistory(db.Dialect) {
			s.failMiningRunBestEffort(ctx, run, types.ErrOntologyQueryHistoryUnsupported.Error())
			return types.ErrOntologyQueryHistoryUnsupported
		}
		if s.dbSvc == nil {
			err := errors.New("ontology database service is not configured")
			s.failMiningRunBestEffort(ctx, run, err.Error())
			return err
		}
		opened, openErr := s.dbSvc.OpenConnector(ctx, tenantID, db.ID)
		if openErr != nil {
			safeErr := redactErr(openErr)
			s.failMiningRunBestEffort(ctx, run, safeErr.Error())
			return safeErr
		}
		conn = opened
		defer func() { _ = conn.Close() }()

		extractor, ok := conn.(connector.QueryHistoryExtractor)
		if !ok {
			s.failMiningRunBestEffort(ctx, run, types.ErrOntologyQueryHistoryUnsupported.Error())
			return types.ErrOntologyQueryHistoryUnsupported
		}
		extracted, extractErr := extractor.ExtractQueryHistory(ctx, limit)
		if extractErr != nil {
			safeErr := redactErr(extractErr)
			s.failMiningRunBestEffort(ctx, run, safeErr.Error())
			return safeErr
		}
		entries = extracted
	} else {
		entries = uploadedEntries
	}

	schemas, err := s.catalogRepo.ListSchemas(ctx, tenantID, db.ID)
	if err != nil {
		safeErr := redactErr(err)
		s.failMiningRunBestEffort(ctx, run, safeErr.Error())
		return safeErr
	}
	tables, err := s.catalogRepo.ListTables(ctx, tenantID, db.ID)
	if err != nil {
		safeErr := redactErr(err)
		s.failMiningRunBestEffort(ctx, run, safeErr.Error())
		return safeErr
	}
	columns, err := s.catalogRepo.ListColumnsByDatabase(ctx, tenantID, db.ID)
	if err != nil {
		safeErr := redactErr(err)
		s.failMiningRunBestEffort(ctx, run, safeErr.Error())
		return safeErr
	}
	declaredFKs, err := s.catalogRepo.ListForeignKeys(ctx, tenantID, db.ID)
	if err != nil {
		safeErr := redactErr(err)
		s.failMiningRunBestEffort(ctx, run, safeErr.Error())
		return safeErr
	}
	terms, err := s.semanticRepo.ListTerms(ctx, tenantID, db.ID)
	if err != nil {
		safeErr := redactErr(err)
		s.failMiningRunBestEffort(ctx, run, safeErr.Error())
		return safeErr
	}
	tableTerms, err := s.semanticRepo.ListTableTerms(ctx, tenantID, db.ID)
	if err != nil {
		safeErr := redactErr(err)
		s.failMiningRunBestEffort(ctx, run, safeErr.Error())
		return safeErr
	}
	families, err := s.semanticRepo.ListTermFamilies(ctx, tenantID, db.ID)
	if err != nil {
		safeErr := redactErr(err)
		s.failMiningRunBestEffort(ctx, run, safeErr.Error())
		return safeErr
	}
	semanticFKs, err := s.semanticRepo.ListSemanticFKs(ctx, tenantID, db.ID)
	if err != nil {
		safeErr := redactErr(err)
		s.failMiningRunBestEffort(ctx, run, safeErr.Error())
		return safeErr
	}
	sqlAttrs, err := s.semanticRepo.ListSQLAttributes(ctx, tenantID, db.ID)
	if err != nil {
		safeErr := redactErr(err)
		s.failMiningRunBestEffort(ctx, run, safeErr.Error())
		return safeErr
	}

	var verifier miner.JoinVerifyFunc
	if verifyJoin && s.dbSvc != nil {
		if conn == nil {
			if opened, openErr := s.dbSvc.OpenConnector(ctx, tenantID, db.ID); openErr == nil {
				conn = opened
				defer func() { _ = conn.Close() }()
			} else {
				logger.Warnf(ctx, "[OntologyMining] failed to open connector for JoinVerify on db=%s: %s", db.ID, redactErr(openErr).Error())
			}
		}
		if conn != nil {
			activeConn := conn
			verifier = func(vCtx context.Context, ls, lt, lc, rs, rt, rc string) (bool, error) {
				return activeConn.VerifyJoin(vCtx, ls, lt, lc, rs, rt, rc)
			}
		}
	}

	mineRes, err := miner.Mine(ctx, miner.MineInput{
		Dialect:               sqlguard.Dialect(db.Dialect),
		DatabaseName:          db.DatabaseName,
		Entries:               entries,
		Schemas:               schemas,
		Tables:                tables,
		Columns:               columns,
		DeclaredFKs:           declaredFKs,
		ExistingSemanticFKs:   semanticFKs,
		Terms:                 terms,
		TableTerms:            tableTerms,
		TermFamilies:          families,
		ExistingSQLAttributes: sqlAttrs,
		ChatModelID:           db.ChatModelID,
		FastChatModelID:       db.FastChatModelID,
	}, miner.MineConfig{
		JoinVerifier: verifier,
		ChatLoader:   s.modelSvc,
	})
	if err != nil {
		safeErr := redactErr(err)
		s.failMiningRunBestEffort(ctx, run, safeErr.Error())
		return safeErr
	}

	now := time.Now().UTC()
	for _, fk := range mineRes.FKCandidates {
		cand := &types.OntologyMiningCandidate{
			ID:            uuid.NewString(),
			TenantID:      tenantID,
			DatabaseID:    db.ID,
			RunID:         run.ID,
			CandidateType: types.OntologyMiningCandidateTypeSemanticFK,
			Fingerprint:   fk.Fingerprint,
			Status:        types.OntologyMiningCandidateStatusPending,
			Payload: types.JSONMap{
				"source_column_id": fk.SourceColumnID,
				"source_schema":    fk.SourceSchema,
				"source_table":     fk.SourceTable,
				"source_column":    fk.SourceColumn,
				"target_column_id": fk.TargetColumnID,
				"target_schema":    fk.TargetSchema,
				"target_table":     fk.TargetTable,
				"target_column":    fk.TargetColumn,
				"is_data_backed":   fk.IsDataBacked,
				"verified":         fk.Verified,
			},
			Frequency:         fk.Frequency,
			SampleSQLRedacted: fk.SampleSQLRedacted,
			CreatedAt:         now,
			UpdatedAt:         now,
		}
		if err := s.miningRepo.UpsertCandidate(ctx, cand); err != nil {
			safeErr := redactErr(err)
			s.failMiningRunBestEffort(ctx, run, safeErr.Error())
			return safeErr
		}
	}

	for _, metric := range mineRes.MetricCandidates {
		cand := &types.OntologyMiningCandidate{
			ID:            uuid.NewString(),
			TenantID:      tenantID,
			DatabaseID:    db.ID,
			RunID:         run.ID,
			CandidateType: types.OntologyMiningCandidateTypeSQLAttribute,
			Fingerprint:   metric.Fingerprint,
			Status:        types.OntologyMiningCandidateStatusPending,
			Payload: types.JSONMap{
				"term_id":          metric.TermID,
				"term_name":        metric.TermName,
				"anchor_schema":    metric.AnchorSchema,
				"anchor_table":     metric.AnchorTable,
				"name":             metric.Name,
				"description":      metric.Description,
				"sql_expression":   metric.SQLExpression,
				"observed_alias":   metric.ObservedAlias,
				"guardrail_passed": metric.GuardrailPassed,
			},
			Frequency:         metric.Frequency,
			SampleSQLRedacted: metric.SampleSQLRedacted,
			CreatedAt:         now,
			UpdatedAt:         now,
		}
		if err := s.miningRepo.UpsertCandidate(ctx, cand); err != nil {
			safeErr := redactErr(err)
			s.failMiningRunBestEffort(ctx, run, safeErr.Error())
			return safeErr
		}
	}

	finishedAt := time.Now().UTC()
	run.Status = types.OntologyMiningRunStatusSucceeded
	run.TotalQueries = mineRes.TotalQueries
	run.ParsedQueries = mineRes.ParsedQueries
	run.FKCandidates = len(mineRes.FKCandidates)
	run.MetricCandidates = len(mineRes.MetricCandidates)
	run.ErrorMessage = ""
	run.Stats = types.JSONMap{
		"skipped_queries": mineRes.SkippedQueries,
		"source_type":     run.SourceType,
	}
	run.FinishedAt = &finishedAt
	run.UpdatedAt = finishedAt
	return s.miningRepo.UpdateRun(ctx, run)
}

func (s *ontologyMiningService) ListRuns(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	query *interfaces.OntologyMiningRunsQuery,
) (*interfaces.OntologyMiningRunsDTO, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	page, pageSize := 1, 20
	if query != nil {
		if query.Page > 0 {
			page = query.Page
		}
		if query.PageSize > 0 {
			pageSize = query.PageSize
		}
	}
	if pageSize > 200 {
		pageSize = 200
	}
	items, total, err := s.miningRepo.ListRuns(ctx, tenantID, db.ID, page, pageSize)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []*types.OntologyQueryHistoryRun{}
	}
	return &interfaces.OntologyMiningRunsDTO{
		DatabaseID: db.ID,
		Total:      total,
		Page:       page,
		PageSize:   pageSize,
		Items:      items,
	}, nil
}

func (s *ontologyMiningService) ListCandidates(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	query *interfaces.OntologyMiningCandidatesQuery,
) (*interfaces.OntologyMiningCandidatesDTO, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	page, pageSize := 1, 20
	status, candType := "", ""
	if query != nil {
		if query.Page > 0 {
			page = query.Page
		}
		if query.PageSize > 0 {
			pageSize = query.PageSize
		}
		status = strings.TrimSpace(query.Status)
		candType = strings.TrimSpace(query.CandidateType)
	}
	if pageSize > 200 {
		pageSize = 200
	}
	items, total, err := s.miningRepo.ListCandidates(ctx, tenantID, db.ID, status, candType, page, pageSize)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []*types.OntologyMiningCandidate{}
	}
	return &interfaces.OntologyMiningCandidatesDTO{
		DatabaseID: db.ID,
		Total:      total,
		Page:       page,
		PageSize:   pageSize,
		Items:      items,
	}, nil
}

func (s *ontologyMiningService) ReviewMiningCandidate(
	ctx context.Context,
	tenantID uint64,
	databaseID, candidateID string,
	input *interfaces.OntologyMiningReviewInput,
) (*interfaces.OntologyMiningReviewResult, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("review payload is required")
	}
	action := strings.ToLower(strings.TrimSpace(input.Action))
	if action != "accept" && action != "reject" {
		return nil, apperrors.NewBadRequestError(fmt.Sprintf("unsupported review action %q; expected accept or reject", input.Action))
	}

	cand, err := s.miningRepo.GetCandidateByID(ctx, tenantID, db.ID, candidateID)
	if err != nil {
		return nil, err
	}
	if cand.Status != types.OntologyMiningCandidateStatusPending {
		return nil, types.ErrOntologyMiningCandidateAlreadyReviewed
	}

	now := s.currentTime()
	reviewedBy := strings.TrimSpace(input.ReviewedBy)
	if action == "reject" {
		updated, err := s.miningRepo.UpdateCandidateReview(
			ctx, tenantID, db.ID, cand.ID,
			types.OntologyMiningCandidateStatusRejected,
			reviewedBy, strings.TrimSpace(input.RejectReason), "", now,
		)
		if err != nil {
			return nil, err
		}
		return &interfaces.OntologyMiningReviewResult{Candidate: updated}, nil
	}

	if err := validateAcceptCandidatePayload(cand, input); err != nil {
		return nil, err
	}

	switch cand.CandidateType {
	case types.OntologyMiningCandidateTypeSemanticFK:
		srcColID := payloadString(cand.Payload, "source_column_id")
		tgtColID := payloadString(cand.Payload, "target_column_id")
		if srcColID == tgtColID {
			return nil, apperrors.NewBadRequestError("source_column_id and target_column_id must differ")
		}
		srcCol, err := s.catalogRepo.GetColumnByID(ctx, tenantID, db.ID, srcColID)
		if err != nil {
			return nil, err
		}
		tgtCol, err := s.catalogRepo.GetColumnByID(ctx, tenantID, db.ID, tgtColID)
		if err != nil {
			return nil, err
		}
		if srcCol.TableID == tgtCol.TableID {
			return nil, apperrors.NewBadRequestError("semantic foreign key must reference columns from different tables")
		}
		srcTbl, err := s.catalogRepo.GetTableByID(ctx, tenantID, srcCol.TableID)
		if err != nil {
			return nil, err
		}
		if srcTbl == nil || srcTbl.DatabaseID != db.ID {
			return nil, types.ErrOntologyObjectNotFound
		}
		tgtTbl, err := s.catalogRepo.GetTableByID(ctx, tenantID, tgtCol.TableID)
		if err != nil {
			return nil, err
		}
		if tgtTbl == nil || tgtTbl.DatabaseID != db.ID {
			return nil, types.ErrOntologyObjectNotFound
		}

		// 慢速外部数据库 VerifyJoin 严格在数据库事务之外执行，不提前篡改候选状态、不持有行锁。
		isDataBacked := false
		if input.VerifyJoin != nil && *input.VerifyJoin && s.dbSvc != nil {
			srcSchema := s.lookupSchemaName(ctx, tenantID, db.ID, srcTbl.SchemaID)
			tgtSchema := s.lookupSchemaName(ctx, tenantID, db.ID, tgtTbl.SchemaID)
			conn, openErr := s.dbSvc.OpenConnector(ctx, tenantID, db.ID)
			if openErr != nil {
				logger.Warnf(ctx, "[OntologyMining] open connector for accept fk verify failed: %s",
					redactOntologySecrets(openErr.Error(), db.ConnectionCiphertext))
			} else {
				matched, verifyErr := conn.VerifyJoin(ctx, srcSchema, srcTbl.Name, srcCol.Name, tgtSchema, tgtTbl.Name, tgtCol.Name)
				_ = conn.Close()
				if verifyErr != nil {
					logger.Warnf(ctx, "[OntologyMining] accept fk VerifyJoin failed: %s",
						redactOntologySecrets(verifyErr.Error(), db.ConnectionCiphertext))
				} else {
					isDataBacked = matched
				}
			}
		}

		certified := true
		if input.Certified != nil {
			certified = *input.Certified
		}
		isDefaultJoin := false
		if input.IsDefaultJoin != nil {
			isDefaultJoin = *input.IsDefaultJoin
		}
		fk := &types.OntologySemanticFK{
			ID:             uuid.NewString(),
			TenantID:       tenantID,
			DatabaseID:     db.ID,
			SourceColumnID: srcCol.ID,
			TargetColumnID: tgtCol.ID,
			SourceType:     types.OntologyFKSourceManual,
			IsDataBacked:   isDataBacked,
			IsDefaultJoin:  isDefaultJoin,
			Certified:      certified,
			IsRejected:     false,
			CreatedAt:      now,
			UpdatedAt:      now,
		}

		// 单个 PostgreSQL 事务内 FOR UPDATE 锁定候选、校验 pending、插入正式外键并原子更新为 accepted。
		updated, err := s.miningRepo.AcceptCandidateAsSemanticFK(
			ctx, tenantID, db.ID, cand.ID, reviewedBy, now, fk, srcCol.TableID, tgtCol.TableID,
		)
		if err != nil {
			return nil, err
		}
		return &interfaces.OntologyMiningReviewResult{
			Candidate:        updated,
			AcceptedObjectID: fk.ID,
		}, nil

	case types.OntologyMiningCandidateTypeSQLAttribute:
		if s.govSvc == nil {
			return nil, errors.New("ontology governance service is not configured")
		}
		termID := payloadString(cand.Payload, "term_id")
		name := payloadString(cand.Payload, "name")
		if input.Name != nil {
			name = strings.TrimSpace(*input.Name)
		}
		desc := payloadString(cand.Payload, "description")
		if input.Description != nil {
			desc = strings.TrimSpace(*input.Description)
		}
		expr := payloadString(cand.Payload, "sql_expression")
		if input.SQLExpression != nil {
			expr = strings.TrimSpace(*input.SQLExpression)
		}

		// 事务外完成术语归属与三层 sqlguard 静态校验，避免持有行锁或提前修改候选状态。
		term, err := s.semanticRepo.GetTermByID(ctx, tenantID, db.ID, termID)
		if err != nil {
			return nil, err
		}
		valRes, err := s.govSvc.ValidateSQLAttribute(ctx, tenantID, db.ID, &interfaces.OntologySQLAttributeValidateInput{
			TermID:        term.ID,
			SQLExpression: expr,
			DryRun:        false,
		})
		if err != nil {
			return nil, err
		}
		if valRes == nil || !valRes.Valid {
			var errs []string
			if valRes != nil {
				errs = valRes.Errors
			}
			return nil, fmt.Errorf("%w: %s", types.ErrOntologyInvalidSQLAttribute, strings.Join(errs, "; "))
		}

		certified := true
		if input.Certified != nil {
			certified = *input.Certified
		}
		attr := &types.OntologySQLAttribute{
			ID:            uuid.NewString(),
			TenantID:      tenantID,
			DatabaseID:    db.ID,
			TermID:        term.ID,
			Name:          name,
			Description:   desc,
			SQLExpression: expr,
			Certified:     certified,
			CreatedAt:     now,
			UpdatedAt:     now,
		}

		// 单个 PostgreSQL 事务内 FOR UPDATE 锁定候选、校验 pending、插入正式指标并原子更新为 accepted。
		updated, err := s.miningRepo.AcceptCandidateAsSQLAttribute(
			ctx, tenantID, db.ID, cand.ID, reviewedBy, now, attr,
		)
		if err != nil {
			return nil, err
		}

		// 事务提交后 best-effort 同步单对象向量，不影响已原子提交的采纳结果。
		embeddingSynced := false
		embeddingWarning := ""
		if syncer, ok := s.govSvc.(sqlAttributeEmbeddingSyncer); ok {
			embeddingSynced, embeddingWarning = syncer.SyncSQLAttributeEmbedding(ctx, tenantID, db.ID, term, attr)
		}
		return &interfaces.OntologyMiningReviewResult{
			Candidate:        updated,
			AcceptedObjectID: attr.ID,
			EmbeddingSynced:  embeddingSynced,
			EmbeddingWarning: embeddingWarning,
		}, nil

	default:
		return nil, apperrors.NewBadRequestError(fmt.Sprintf("unsupported candidate type: %q", cand.CandidateType))
	}
}

func (s *ontologyMiningService) lookupSchemaName(ctx context.Context, tenantID uint64, databaseID, schemaID string) string {
	if strings.TrimSpace(schemaID) == "" || s.catalogRepo == nil {
		return ""
	}
	sc, err := s.catalogRepo.GetSchemaByID(ctx, tenantID, databaseID, schemaID)
	if err != nil || sc == nil {
		return ""
	}
	return sc.Name
}

func (s *ontologyMiningService) failMiningRunBestEffort(ctx context.Context, run *types.OntologyQueryHistoryRun, errMsg string) {
	if run == nil || s.miningRepo == nil || !s.miningRepo.IsAvailable() {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ontologyMiningStatusWriteDelay)
	defer cancel()

	now := s.currentTime()
	run.Status = types.OntologyMiningRunStatusFailed
	run.ErrorMessage = truncateOntologyMiningError(redactOntologySecrets(errMsg))
	run.FinishedAt = &now
	run.UpdatedAt = now
	if err := s.miningRepo.UpdateRun(writeCtx, run); err != nil {
		logger.Warnf(writeCtx, "[OntologyMining] failed to mark mining run %s as failed: %s", run.ID, redactOntologySecrets(err.Error()))
	}
}

func validateAcceptCandidatePayload(cand *types.OntologyMiningCandidate, input *interfaces.OntologyMiningReviewInput) error {
	switch cand.CandidateType {
	case types.OntologyMiningCandidateTypeSemanticFK:
		if payloadString(cand.Payload, "source_column_id") == "" || payloadString(cand.Payload, "target_column_id") == "" {
			return apperrors.NewBadRequestError("semantic_fk candidate is missing source_column_id or target_column_id")
		}
		return nil
	case types.OntologyMiningCandidateTypeSQLAttribute:
		name := payloadString(cand.Payload, "name")
		if input != nil && input.Name != nil {
			name = strings.TrimSpace(*input.Name)
		}
		expr := payloadString(cand.Payload, "sql_expression")
		if input != nil && input.SQLExpression != nil {
			expr = strings.TrimSpace(*input.SQLExpression)
		}
		if payloadString(cand.Payload, "term_id") == "" || name == "" || expr == "" {
			return apperrors.NewBadRequestError("sql_attribute candidate is missing term_id, name or sql_expression")
		}
		return nil
	default:
		return apperrors.NewBadRequestError(fmt.Sprintf("unsupported candidate type: %q", cand.CandidateType))
	}
}

func truncateOntologyMiningError(msg string) string {
	trimmed := strings.TrimSpace(msg)
	if len(trimmed) <= maxOntologyMiningErrorLen {
		return trimmed
	}
	return trimmed[:maxOntologyMiningErrorLen] + "..."
}

func payloadString(payload types.JSONMap, key string) string {
	if payload == nil {
		return ""
	}
	raw, ok := payload[key]
	if !ok || raw == nil {
		return ""
	}
	s, _ := raw.(string)
	return strings.TrimSpace(s)
}

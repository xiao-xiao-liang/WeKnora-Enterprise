package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

const (
	defaultOntologyCompileTimeout     = 30 * time.Minute
	ontologyCompileStatusWriteTimeout = 10 * time.Second
	defaultRecentCompilationRunsLimit = 10
	maxOntologyCompileErrorLen        = 4096
)

// ErrOntologyCompilerNotConfigured 表示尚未装配实际的离线编译管线（Stage 1~3）。
var ErrOntologyCompilerNotConfigured = errors.New("ontology compiler pipeline is not configured")

var ontologyCompileStageOrder = map[string]int{
	types.OntologyCompileStageIngest:     1,
	types.OntologyCompileStagePerTable:   2,
	types.OntologyCompileStageCrossTable: 3,
}

type ontologyCompileService struct {
	dbRepo      interfaces.OntologyDatabaseRepository
	catalogRepo interfaces.OntologyCatalogRepository
	enqueuer    interfaces.TaskEnqueuer

	pipelineMu sync.RWMutex
	pipeline   interfaces.OntologyCompilePipeline
}

// NewOntologyCompileService 创建离线语义本体编译任务调度与生命周期管理服务。
func NewOntologyCompileService(
	dbRepo interfaces.OntologyDatabaseRepository,
	catalogRepo interfaces.OntologyCatalogRepository,
	enqueuer interfaces.TaskEnqueuer,
) interfaces.OntologyCompileService {
	return newOntologyCompileServiceWithPipeline(dbRepo, catalogRepo, enqueuer, nil)
}

func newOntologyCompileServiceWithPipeline(
	dbRepo interfaces.OntologyDatabaseRepository,
	catalogRepo interfaces.OntologyCatalogRepository,
	enqueuer interfaces.TaskEnqueuer,
	pipeline interfaces.OntologyCompilePipeline,
) interfaces.OntologyCompileService {
	return &ontologyCompileService{
		dbRepo:      dbRepo,
		catalogRepo: catalogRepo,
		enqueuer:    enqueuer,
		pipeline:    pipeline,
	}
}

func (s *ontologyCompileService) IsAvailable() bool {
	return s != nil &&
		s.dbRepo != nil && s.dbRepo.IsAvailable() &&
		s.catalogRepo != nil && s.catalogRepo.IsAvailable()
}

func (s *ontologyCompileService) SetPipeline(pipeline interfaces.OntologyCompilePipeline) {
	s.pipelineMu.Lock()
	defer s.pipelineMu.Unlock()
	s.pipeline = pipeline
}

func (s *ontologyCompileService) getPipeline() interfaces.OntologyCompilePipeline {
	s.pipelineMu.RLock()
	defer s.pipelineMu.RUnlock()
	return s.pipeline
}

func (s *ontologyCompileService) TriggerCompile(
	ctx context.Context,
	tenantID uint64,
	databaseID, mode string,
) (*types.OntologyCompilationRun, error) {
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

	normalizedMode := strings.ToLower(strings.TrimSpace(mode))
	if normalizedMode == "" {
		normalizedMode = types.OntologyCompileModeIncremental
	}
	if !types.IsValidOntologyCompileMode(normalizedMode) {
		return nil, apperrors.NewBadRequestError(fmt.Sprintf("unsupported ontology compile mode: %q", mode))
	}
	if s.enqueuer == nil {
		return nil, errors.New("task enqueuer is not configured")
	}

	now := time.Now().UTC()
	run := &types.OntologyCompilationRun{
		ID:         uuid.NewString(),
		TenantID:   tenantID,
		DatabaseID: dbID,
		Mode:       normalizedMode,
		Status:     types.OntologyCompileStatusPending,
		Stage:      "",
		Progress:   0,
		Stats:      types.JSONMap{},
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := s.catalogRepo.TryStartCompilationRun(ctx, run); err != nil {
		return nil, err
	}

	payload := types.OntologyCompilePayload{
		TenantID:   tenantID,
		DatabaseID: dbID,
		RunID:      run.ID,
		Mode:       normalizedMode,
	}
	langfuse.InjectTracing(ctx, &payload)
	body, err := json.Marshal(payload)
	if err != nil {
		s.rollbackEnqueueFailure(ctx, run, err.Error())
		return nil, fmt.Errorf("marshal ontology compile payload: %w", err)
	}

	task := asynq.NewTask(types.TypeOntologyCompile, body)
	if _, err := s.enqueuer.Enqueue(
		task,
		asynq.Queue(types.QueueOntology),
		asynq.MaxRetry(0),
		asynq.Timeout(defaultOntologyCompileTimeout),
	); err != nil {
		s.rollbackEnqueueFailure(ctx, run, err.Error())
		return nil, fmt.Errorf("enqueue ontology compile task: %w", err)
	}

	return cloneCompilationRun(run), nil
}

func (s *ontologyCompileService) GetCompileStatus(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
) (*interfaces.OntologyCompileStatusDTO, error) {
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

	db, err := s.dbRepo.GetByID(ctx, tenantID, dbID)
	if err != nil {
		return nil, err
	}
	runs, err := s.catalogRepo.ListCompilationRuns(ctx, tenantID, dbID, defaultRecentCompilationRunsLimit)
	if err != nil {
		return nil, err
	}
	if runs == nil {
		runs = []*types.OntologyCompilationRun{}
	}

	var latest *types.OntologyCompilationRun
	if len(runs) > 0 && runs[0] != nil {
		latest = cloneCompilationRun(runs[0])
	}
	return &interfaces.OntologyCompileStatusDTO{
		DatabaseID:     db.ID,
		CompileStatus:  db.CompileStatus,
		LastCompiledAt: db.LastCompiledAt,
		LatestRun:      latest,
		RecentRuns:     runs,
	}, nil
}

func (s *ontologyCompileService) Handle(ctx context.Context, t *asynq.Task) error {
	if t == nil {
		return fmt.Errorf("ontology compile task is nil: %w", asynq.SkipRetry)
	}
	if !s.IsAvailable() {
		logger.Warnf(ctx, "[OntologyCompile] skipped task because ontology repository is unavailable")
		return fmt.Errorf("%w: %w", types.ErrOntologyUnavailable, asynq.SkipRetry)
	}

	var payload types.OntologyCompilePayload
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		return fmt.Errorf("decode ontology compile payload: %w: %w", err, asynq.SkipRetry)
	}
	payload.DatabaseID = strings.TrimSpace(payload.DatabaseID)
	payload.RunID = strings.TrimSpace(payload.RunID)
	if payload.TenantID == 0 || payload.DatabaseID == "" || payload.RunID == "" {
		return fmt.Errorf("ontology compile payload missing tenant_id, database_id or run_id: %w", asynq.SkipRetry)
	}

	run, err := s.catalogRepo.GetCompilationRunByID(ctx, payload.TenantID, payload.RunID)
	if err != nil {
		return err
	}
	if run == nil || run.DatabaseID != payload.DatabaseID {
		return fmt.Errorf("ontology compilation run %q not found for database %q: %w", payload.RunID, payload.DatabaseID, asynq.SkipRetry)
	}
	if isTerminalOntologyCompileStatus(run.Status) {
		return nil
	}

	db, err := s.dbRepo.GetByID(ctx, payload.TenantID, payload.DatabaseID)
	if err != nil {
		if errors.Is(err, types.ErrOntologyDatabaseNotFound) {
			finished := time.Now().UTC()
			run.Status = types.OntologyCompileStatusCanceled
			run.ErrorMessage = "target database no longer exists"
			run.FinishedAt = &finished
			run.UpdatedAt = finished
			_ = s.catalogRepo.UpdateCompilationRun(ctx, run)
			return nil
		}
		return err
	}

	startedAt := time.Now().UTC()
	run.Status = types.OntologyCompileStatusRunning
	run.Stage = types.OntologyCompileStageIngest
	run.Progress = 0
	run.ErrorMessage = ""
	if run.Stats == nil {
		run.Stats = types.JSONMap{}
	}
	run.StartedAt = &startedAt
	run.FinishedAt = nil
	run.UpdatedAt = startedAt

	if err := s.catalogRepo.UpdateCompilationRun(ctx, run); err != nil {
		return err
	}
	if err := s.dbRepo.UpdateCompileStatus(ctx, payload.TenantID, payload.DatabaseID, types.OntologyCompileStatusRunning, nil); err != nil {
		s.finalizeFailure(ctx, run, err)
		return err
	}

	mode := run.Mode
	if strings.TrimSpace(mode) == "" {
		mode = payload.Mode
	}
	if !types.IsValidOntologyCompileMode(mode) {
		mode = types.OntologyCompileModeIncremental
	}

	reporter := &ontologyStageReporter{
		service: s,
		run:     run,
	}

	stats, execErr := s.executePipelineSafely(ctx, interfaces.OntologyCompileRequest{
		TenantID: payload.TenantID,
		Database: db,
		Run:      cloneCompilationRun(run),
		Mode:     mode,
	}, reporter)
	if execErr != nil {
		s.finalizeFailure(ctx, run, execErr)
		return execErr
	}

	finishedAt := time.Now().UTC()
	reporter.mu.Lock()
	if stats != nil {
		if run.Stats == nil {
			run.Stats = types.JSONMap{}
		}
		maps.Copy(run.Stats, stats)
	}
	if run.Stage == "" {
		run.Stage = types.OntologyCompileStageCrossTable
	}
	run.Status = types.OntologyCompileStatusSucceeded
	run.Progress = 100
	run.ErrorMessage = ""
	run.FinishedAt = &finishedAt
	run.UpdatedAt = finishedAt
	reporter.mu.Unlock()

	if err := s.catalogRepo.UpdateCompilationRun(ctx, run); err != nil {
		return err
	}
	if err := s.dbRepo.UpdateCompileStatus(ctx, payload.TenantID, payload.DatabaseID, types.OntologyCompileStatusSucceeded, &finishedAt); err != nil {
		return err
	}
	return nil
}

func (s *ontologyCompileService) executePipelineSafely(
	ctx context.Context,
	req interfaces.OntologyCompileRequest,
	reporter interfaces.OntologyCompileProgressReporter,
) (stats types.JSONMap, err error) {
	pipeline := s.getPipeline()
	if pipeline == nil {
		return nil, ErrOntologyCompilerNotConfigured
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("ontology compile pipeline panicked: %v", r)
			stats = nil
		}
	}()
	return pipeline(ctx, req, reporter)
}

func (s *ontologyCompileService) rollbackEnqueueFailure(ctx context.Context, run *types.OntologyCompilationRun, errMsg string) {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ontologyCompileStatusWriteTimeout)
	defer cancel()

	s.failRunBestEffort(writeCtx, run, errMsg)
	if err := s.dbRepo.UpdateCompileStatus(writeCtx, run.TenantID, run.DatabaseID, types.OntologyCompileStatusFailed, nil); err != nil {
		logger.Warnf(ctx, "[OntologyCompile] failed to roll back database %s compile status: %v", run.DatabaseID, err)
	}
}

func (s *ontologyCompileService) failRunBestEffort(ctx context.Context, run *types.OntologyCompilationRun, errMsg string) {
	finishedAt := time.Now().UTC()
	run.Status = types.OntologyCompileStatusFailed
	run.ErrorMessage = truncateOntologyCompileError(errMsg)
	run.FinishedAt = &finishedAt
	run.UpdatedAt = finishedAt
	if err := s.catalogRepo.UpdateCompilationRun(ctx, run); err != nil {
		logger.Warnf(ctx, "[OntologyCompile] failed to mark compilation run %s as failed: %v", run.ID, err)
	}
}

func (s *ontologyCompileService) finalizeFailure(ctx context.Context, run *types.OntologyCompilationRun, execErr error) {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ontologyCompileStatusWriteTimeout)
	defer cancel()

	s.failRunBestEffort(writeCtx, run, execErr.Error())
	if err := s.dbRepo.UpdateCompileStatus(writeCtx, run.TenantID, run.DatabaseID, types.OntologyCompileStatusFailed, nil); err != nil {
		logger.Warnf(ctx, "[OntologyCompile] failed to update database %s compile status to failed: %v", run.DatabaseID, err)
	}
}

type ontologyStageReporter struct {
	mu      sync.Mutex
	service *ontologyCompileService
	run     *types.OntologyCompilationRun
}

func (r *ontologyStageReporter) UpdateStage(
	ctx context.Context,
	stage string,
	progress int,
	stats types.JSONMap,
) error {
	normalizedStage := strings.TrimSpace(stage)
	if !types.IsValidOntologyCompileStage(normalizedStage) {
		return fmt.Errorf("invalid ontology compile stage: %q", stage)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	currentOrder := ontologyCompileStageOrder[r.run.Stage]
	nextOrder := ontologyCompileStageOrder[normalizedStage]
	if currentOrder > 0 && nextOrder < currentOrder {
		return fmt.Errorf("cannot transition ontology compile stage backwards from %q to %q", r.run.Stage, normalizedStage)
	}

	if progress < 0 {
		progress = 0
	} else if progress > 100 {
		progress = 100
	}

	if r.run.Stats == nil {
		r.run.Stats = types.JSONMap{}
	}
	if stats != nil {
		maps.Copy(r.run.Stats, stats)
	}

	r.run.Stage = normalizedStage
	r.run.Progress = progress
	r.run.UpdatedAt = time.Now().UTC()
	return r.service.catalogRepo.UpdateCompilationRun(ctx, r.run)
}

func isTerminalOntologyCompileStatus(status string) bool {
	switch status {
	case types.OntologyCompileStatusSucceeded,
		types.OntologyCompileStatusFailed,
		types.OntologyCompileStatusCanceled:
		return true
	default:
		return false
	}
}

func truncateOntologyCompileError(msg string) string {
	if len(msg) <= maxOntologyCompileErrorLen {
		return msg
	}
	cut := maxOntologyCompileErrorLen
	for cut > 0 && !utf8.RuneStart(msg[cut]) {
		cut--
	}
	return msg[:cut]
}

func cloneCompilationRun(run *types.OntologyCompilationRun) *types.OntologyCompilationRun {
	if run == nil {
		return nil
	}
	cloned := *run
	if run.Stats != nil {
		cloned.Stats = maps.Clone(run.Stats)
	}
	if run.StartedAt != nil {
		t := *run.StartedAt
		cloned.StartedAt = &t
	}
	if run.FinishedAt != nil {
		t := *run.FinishedAt
		cloned.FinishedAt = &t
	}
	return &cloned
}

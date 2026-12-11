package service

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type stubOntologyCatalogRepo struct {
	mu        sync.Mutex
	available bool
	dbRepo    *stubOntologyDBRepo
	runs      map[string]*types.OntologyCompilationRun
	order     []string
}

func newStubOntologyCatalogRepo(available bool, dbRepo *stubOntologyDBRepo) *stubOntologyCatalogRepo {
	return &stubOntologyCatalogRepo{
		available: available,
		dbRepo:    dbRepo,
		runs:      make(map[string]*types.OntologyCompilationRun),
	}
}

func (r *stubOntologyCatalogRepo) IsAvailable() bool { return r.available }

func (r *stubOntologyCatalogRepo) ListSchemas(context.Context, uint64, string) ([]*types.OntologySchema, error) {
	return nil, nil
}
func (r *stubOntologyCatalogRepo) UpsertSchema(context.Context, *types.OntologySchema) error {
	return nil
}
func (r *stubOntologyCatalogRepo) DeleteSchemasNotIn(context.Context, uint64, string, []string) error {
	return nil
}
func (r *stubOntologyCatalogRepo) ListTables(context.Context, uint64, string) ([]*types.OntologyTable, error) {
	return nil, nil
}
func (r *stubOntologyCatalogRepo) GetTableByID(context.Context, uint64, string) (*types.OntologyTable, error) {
	return nil, nil
}
func (r *stubOntologyCatalogRepo) UpsertTable(context.Context, *types.OntologyTable) error {
	return nil
}
func (r *stubOntologyCatalogRepo) DeleteTablesNotIn(context.Context, uint64, string, []string) error {
	return nil
}
func (r *stubOntologyCatalogRepo) ListColumnsByTable(context.Context, uint64, string) ([]*types.OntologyColumn, error) {
	return nil, nil
}
func (r *stubOntologyCatalogRepo) ListColumnsByDatabase(context.Context, uint64, string) ([]*types.OntologyColumn, error) {
	return nil, nil
}
func (r *stubOntologyCatalogRepo) UpsertColumn(context.Context, *types.OntologyColumn) error {
	return nil
}
func (r *stubOntologyCatalogRepo) UpdateColumnProfile(context.Context, *types.OntologyColumn) error {
	return nil
}
func (r *stubOntologyCatalogRepo) DeleteColumnsNotIn(context.Context, uint64, string, []string) error {
	return nil
}
func (r *stubOntologyCatalogRepo) ListForeignKeys(context.Context, uint64, string) ([]*types.OntologyForeignKey, error) {
	return nil, nil
}
func (r *stubOntologyCatalogRepo) UpsertForeignKey(context.Context, *types.OntologyForeignKey) error {
	return nil
}
func (r *stubOntologyCatalogRepo) DeleteStaleForeignKeys(context.Context, uint64, string, time.Time) error {
	return nil
}

func (r *stubOntologyCatalogRepo) TryStartCompilationRun(_ context.Context, run *types.OntologyCompilationRun) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	// Mirror Postgres SELECT ... FOR UPDATE on ont_databases followed by active run check,
	// run insert, and ont_databases.compile_status = pending within one atomic critical section.
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.dbRepo != nil {
		r.dbRepo.mu.Lock()
		defer r.dbRepo.mu.Unlock()

		db, ok := r.dbRepo.items[run.DatabaseID]
		if !ok || db.TenantID != run.TenantID {
			return types.ErrOntologyDatabaseNotFound
		}
		if db.CompileStatus == types.OntologyCompileStatusPending ||
			db.CompileStatus == types.OntologyCompileStatusRunning {
			return types.ErrOntologyCompileInProgress
		}
		for _, existing := range r.runs {
			if existing.TenantID == run.TenantID && existing.DatabaseID == run.DatabaseID &&
				(existing.Status == types.OntologyCompileStatusPending || existing.Status == types.OntologyCompileStatusRunning) {
				return types.ErrOntologyCompileInProgress
			}
		}
		r.runs[run.ID] = cloneCompilationRun(run)
		r.order = append(r.order, run.ID)
		db.CompileStatus = types.OntologyCompileStatusPending
		return nil
	}

	for _, existing := range r.runs {
		if existing.TenantID == run.TenantID && existing.DatabaseID == run.DatabaseID &&
			(existing.Status == types.OntologyCompileStatusPending || existing.Status == types.OntologyCompileStatusRunning) {
			return types.ErrOntologyCompileInProgress
		}
	}
	r.runs[run.ID] = cloneCompilationRun(run)
	r.order = append(r.order, run.ID)
	return nil
}

func (r *stubOntologyCatalogRepo) CreateCompilationRun(_ context.Context, run *types.OntologyCompilationRun) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs[run.ID] = cloneCompilationRun(run)
	r.order = append(r.order, run.ID)
	return nil
}

func (r *stubOntologyCatalogRepo) GetCompilationRunByID(_ context.Context, tenantID uint64, runID string) (*types.OntologyCompilationRun, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runs[runID]
	if !ok || run.TenantID != tenantID {
		return nil, nil
	}
	return cloneCompilationRun(run), nil
}

func (r *stubOntologyCatalogRepo) GetActiveCompilationRun(_ context.Context, tenantID uint64, databaseID string) (*types.OntologyCompilationRun, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.order) - 1; i >= 0; i-- {
		run := r.runs[r.order[i]]
		if run != nil && run.TenantID == tenantID && run.DatabaseID == databaseID &&
			(run.Status == types.OntologyCompileStatusPending || run.Status == types.OntologyCompileStatusRunning) {
			return cloneCompilationRun(run), nil
		}
	}
	return nil, nil
}

func (r *stubOntologyCatalogRepo) UpdateCompilationRun(_ context.Context, run *types.OntologyCompilationRun) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.runs[run.ID]
	if !ok || existing.TenantID != run.TenantID {
		return errors.New("run not found")
	}
	r.runs[run.ID] = cloneCompilationRun(run)
	return nil
}

func (r *stubOntologyCatalogRepo) GetLatestCompilationRun(ctx context.Context, tenantID uint64, databaseID string) (*types.OntologyCompilationRun, error) {
	runs, err := r.ListCompilationRuns(ctx, tenantID, databaseID, 1)
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	return runs[0], nil
}

func (r *stubOntologyCatalogRepo) ListCompilationRuns(_ context.Context, tenantID uint64, databaseID string, limit int) ([]*types.OntologyCompilationRun, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*types.OntologyCompilationRun, 0)
	for i := len(r.order) - 1; i >= 0; i-- {
		run := r.runs[r.order[i]]
		if run != nil && run.TenantID == tenantID && run.DatabaseID == databaseID {
			out = append(out, cloneCompilationRun(run))
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

type recordedOntologyTask struct {
	task *asynq.Task
	opts []asynq.Option
}

type stubOntologyTaskEnqueuer struct {
	mu      sync.Mutex
	tasks   []recordedOntologyTask
	err     error
	onQueue func(*asynq.Task)
}

func (e *stubOntologyTaskEnqueuer) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.err != nil {
		return nil, e.err
	}
	e.tasks = append(e.tasks, recordedOntologyTask{task: task, opts: opts})
	if e.onQueue != nil {
		e.onQueue(task)
	}
	return &asynq.TaskInfo{ID: "task-1", Queue: types.QueueOntology, Type: task.Type()}, nil
}

func seedOntologyDatabase(repo *stubOntologyDBRepo, tenantID uint64, dbID string) {
	err := repo.Create(context.Background(), &types.OntologyDatabase{
		ID:            dbID,
		TenantID:      tenantID,
		Name:          "orders-pg-" + dbID,
		Dialect:       types.OntologyDialectPostgres,
		Host:          "db.internal",
		Port:          5432,
		DatabaseName:  "orders",
		Username:      "ro",
		CompileStatus: types.OntologyCompileStatusIdle,
	})
	if err != nil {
		panic(err)
	}
}

func TestOntologyCompileService_LiteDegradation(t *testing.T) {
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(false)
	catalogRepo := newStubOntologyCatalogRepo(false, dbRepo)
	svc := NewOntologyCompileService(dbRepo, catalogRepo, &stubOntologyTaskEnqueuer{})

	require.False(t, svc.IsAvailable())

	_, err := svc.TriggerCompile(ctx, 1, "db-1", "")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	_, err = svc.GetCompileStatus(ctx, 1, "db-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	task := asynq.NewTask(types.TypeOntologyCompile, []byte(`{"tenant_id":1,"database_id":"db-1","run_id":"run-1"}`))
	err = svc.Handle(ctx, task)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	require.ErrorIs(t, err, asynq.SkipRetry)
}

func TestOntologyCompileService_TriggerAndAntiReentry(t *testing.T) {
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(true)
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	enqueuer := &stubOntologyTaskEnqueuer{}
	svc := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer)
	seedOntologyDatabase(dbRepo, 10, "db-1")

	// Cross-tenant access must return not found.
	_, err := svc.TriggerCompile(ctx, 99, "db-1", "")
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)

	// Invalid mode must be rejected.
	_, err = svc.TriggerCompile(ctx, 10, "db-1", "partial")
	require.Error(t, err)

	// Default mode is incremental and enqueues onto QueueOntology.
	run, err := svc.TriggerCompile(ctx, 10, "db-1", "")
	require.NoError(t, err)
	require.Equal(t, types.OntologyCompileModeIncremental, run.Mode)
	require.Equal(t, types.OntologyCompileStatusPending, run.Status)
	require.Len(t, enqueuer.tasks, 1)

	queued := enqueuer.tasks[0]
	require.Equal(t, types.TypeOntologyCompile, queued.task.Type())
	hasOntologyQueueOpt := false
	for _, opt := range queued.opts {
		if opt.Type() == asynq.QueueOpt && opt.Value() == types.QueueOntology {
			hasOntologyQueueOpt = true
		}
	}
	require.True(t, hasOntologyQueueOpt)

	var payload types.OntologyCompilePayload
	require.NoError(t, json.Unmarshal(queued.task.Payload(), &payload))
	require.Equal(t, uint64(10), payload.TenantID)
	require.Equal(t, "db-1", payload.DatabaseID)
	require.Equal(t, run.ID, payload.RunID)
	require.Equal(t, types.OntologyCompileModeIncremental, payload.Mode)

	// Duplicate trigger while pending must be rejected.
	_, err = svc.TriggerCompile(ctx, 10, "db-1", types.OntologyCompileModeFull)
	require.ErrorIs(t, err, types.ErrOntologyCompileInProgress)

	// Simulate running state: duplicate trigger still rejected.
	run.Status = types.OntologyCompileStatusRunning
	require.NoError(t, catalogRepo.UpdateCompilationRun(ctx, run))
	require.NoError(t, dbRepo.UpdateCompileStatus(ctx, 10, "db-1", types.OntologyCompileStatusRunning, nil))

	_, err = svc.TriggerCompile(ctx, 10, "db-1", types.OntologyCompileModeFull)
	require.ErrorIs(t, err, types.ErrOntologyCompileInProgress)

	// Concurrent triggers for another idle database admit exactly one run.
	seedOntologyDatabase(dbRepo, 10, "db-2")
	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, triggerErr := svc.TriggerCompile(ctx, 10, "db-2", types.OntologyCompileModeFull)
			errs <- triggerErr
		}()
	}
	wg.Wait()
	close(errs)

	successCount := 0
	conflictCount := 0
	for triggerErr := range errs {
		if triggerErr == nil {
			successCount++
		} else if errors.Is(triggerErr, types.ErrOntologyCompileInProgress) {
			conflictCount++
		} else {
			t.Fatalf("unexpected error: %v", triggerErr)
		}
	}
	require.Equal(t, 1, successCount)
	require.Equal(t, workers-1, conflictCount)
}

func TestOntologyCompileService_EnqueueFailureRollsBackStatus(t *testing.T) {
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(true)
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	enqueuer := &stubOntologyTaskEnqueuer{err: errors.New("redis down")}
	svc := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer)
	seedOntologyDatabase(dbRepo, 10, "db-1")

	_, err := svc.TriggerCompile(ctx, 10, "db-1", types.OntologyCompileModeFull)
	require.Error(t, err)
	require.Contains(t, err.Error(), "redis down")

	db, err := dbRepo.GetByID(ctx, 10, "db-1")
	require.NoError(t, err)
	require.Equal(t, types.OntologyCompileStatusFailed, db.CompileStatus)

	latest, err := catalogRepo.GetLatestCompilationRun(ctx, 10, "db-1")
	require.NoError(t, err)
	require.NotNil(t, latest)
	require.Equal(t, types.OntologyCompileStatusFailed, latest.Status)
	require.NotNil(t, latest.FinishedAt)
	require.Contains(t, latest.ErrorMessage, "redis down")

	// After rollback, a subsequent trigger is allowed.
	enqueuer.err = nil
	retryRun, err := svc.TriggerCompile(ctx, 10, "db-1", types.OntologyCompileModeFull)
	require.NoError(t, err)
	require.Equal(t, types.OntologyCompileStatusPending, retryRun.Status)
}

func TestOntologyCompileService_LifecycleStagesAndSuccess(t *testing.T) {
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(true)
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	enqueuer := &stubOntologyTaskEnqueuer{}
	svc := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer)
	seedOntologyDatabase(dbRepo, 10, "db-1")

	var observedStages []string
	svc.SetPipeline(func(ctx context.Context, req interfaces.OntologyCompileRequest, reporter interfaces.OntologyCompileProgressReporter) (types.JSONMap, error) {
		require.Equal(t, uint64(10), req.TenantID)
		require.Equal(t, "db-1", req.Database.ID)
		require.Equal(t, types.OntologyCompileModeFull, req.Mode)

		// Invalid stage and backwards transition must be rejected.
		require.Error(t, reporter.UpdateStage(ctx, "invalid-stage", 10, nil))

		require.NoError(t, reporter.UpdateStage(ctx, types.OntologyCompileStageIngest, 25, types.JSONMap{"tables": 4}))
		observedStages = append(observedStages, types.OntologyCompileStageIngest)

		require.NoError(t, reporter.UpdateStage(ctx, types.OntologyCompileStagePerTable, 65, types.JSONMap{"terms": 6}))
		observedStages = append(observedStages, types.OntologyCompileStagePerTable)

		require.Error(t, reporter.UpdateStage(ctx, types.OntologyCompileStageIngest, 10, nil))

		require.NoError(t, reporter.UpdateStage(ctx, types.OntologyCompileStageCrossTable, 90, types.JSONMap{"semantic_fks": 3}))
		observedStages = append(observedStages, types.OntologyCompileStageCrossTable)

		return types.JSONMap{"embeddings": 20}, nil
	})

	run, err := svc.TriggerCompile(ctx, 10, "db-1", types.OntologyCompileModeFull)
	require.NoError(t, err)
	require.Len(t, enqueuer.tasks, 1)

	require.NoError(t, svc.Handle(ctx, enqueuer.tasks[0].task))
	require.Equal(t, []string{
		types.OntologyCompileStageIngest,
		types.OntologyCompileStagePerTable,
		types.OntologyCompileStageCrossTable,
	}, observedStages)

	status, err := svc.GetCompileStatus(ctx, 10, "db-1")
	require.NoError(t, err)
	require.Equal(t, types.OntologyCompileStatusSucceeded, status.CompileStatus)
	require.NotNil(t, status.LastCompiledAt)
	require.NotNil(t, status.LatestRun)
	require.Equal(t, run.ID, status.LatestRun.ID)
	require.Equal(t, types.OntologyCompileStatusSucceeded, status.LatestRun.Status)
	require.Equal(t, types.OntologyCompileStageCrossTable, status.LatestRun.Stage)
	require.Equal(t, 100, status.LatestRun.Progress)
	require.NotNil(t, status.LatestRun.StartedAt)
	require.NotNil(t, status.LatestRun.FinishedAt)

	expectedStats := types.JSONMap{"tables": 4, "terms": 6, "semantic_fks": 3, "embeddings": 20}
	require.True(t, maps.Equal(expectedStats, status.LatestRun.Stats))
}

func TestOntologyCompileService_PipelineFailureAndPanicRecovery(t *testing.T) {
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(true)
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	enqueuer := &stubOntologyTaskEnqueuer{}
	svc := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer)
	seedOntologyDatabase(dbRepo, 10, "db-1")

	// 1. Default nil pipeline fails clearly with ErrOntologyCompilerNotConfigured.
	run1, err := svc.TriggerCompile(ctx, 10, "db-1", "")
	require.NoError(t, err)
	err = svc.Handle(ctx, enqueuer.tasks[0].task)
	require.ErrorIs(t, err, ErrOntologyCompilerNotConfigured)

	storedRun1, err := catalogRepo.GetCompilationRunByID(ctx, 10, run1.ID)
	require.NoError(t, err)
	require.Equal(t, types.OntologyCompileStatusFailed, storedRun1.Status)
	require.Contains(t, storedRun1.ErrorMessage, ErrOntologyCompilerNotConfigured.Error())
	require.NotNil(t, storedRun1.FinishedAt)

	// 2. Pipeline error transitions both run and database to failed, unlocking next trigger.
	svc.SetPipeline(func(ctx context.Context, req interfaces.OntologyCompileRequest, reporter interfaces.OntologyCompileProgressReporter) (types.JSONMap, error) {
		_ = reporter.UpdateStage(ctx, types.OntologyCompileStagePerTable, 40, nil)
		return nil, errors.New("source query timeout")
	})
	run2, err := svc.TriggerCompile(ctx, 10, "db-1", "")
	require.NoError(t, err)
	err = svc.Handle(ctx, enqueuer.tasks[1].task)
	require.ErrorContains(t, err, "source query timeout")

	storedRun2, err := catalogRepo.GetCompilationRunByID(ctx, 10, run2.ID)
	require.NoError(t, err)
	require.Equal(t, types.OntologyCompileStatusFailed, storedRun2.Status)
	require.Equal(t, types.OntologyCompileStagePerTable, storedRun2.Stage)
	require.Contains(t, storedRun2.ErrorMessage, "source query timeout")

	// 3. Pipeline panic is recovered and recorded as failed instead of stranding in running.
	svc.SetPipeline(func(context.Context, interfaces.OntologyCompileRequest, interfaces.OntologyCompileProgressReporter) (types.JSONMap, error) {
		panic("unexpected nil dereference")
	})
	run3, err := svc.TriggerCompile(ctx, 10, "db-1", "")
	require.NoError(t, err)
	err = svc.Handle(ctx, enqueuer.tasks[2].task)
	require.ErrorContains(t, err, "panicked")

	status, err := svc.GetCompileStatus(ctx, 10, "db-1")
	require.NoError(t, err)
	require.Equal(t, types.OntologyCompileStatusFailed, status.CompileStatus)
	require.Equal(t, run3.ID, status.LatestRun.ID)
	require.Equal(t, types.OntologyCompileStatusFailed, status.LatestRun.Status)
	require.Contains(t, status.LatestRun.ErrorMessage, "unexpected nil dereference")
	require.Len(t, status.RecentRuns, 3)
}

func TestOntologyCompileService_HandleIdempotencyAndInvalidPayload(t *testing.T) {
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(true)
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	enqueuer := &stubOntologyTaskEnqueuer{}
	svc := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer)
	seedOntologyDatabase(dbRepo, 10, "db-1")

	require.ErrorIs(t, svc.Handle(ctx, nil), asynq.SkipRetry)
	require.ErrorIs(t, svc.Handle(ctx, asynq.NewTask(types.TypeOntologyCompile, []byte("{bad-json"))), asynq.SkipRetry)
	require.ErrorIs(t, svc.Handle(ctx, asynq.NewTask(types.TypeOntologyCompile, []byte(`{"tenant_id":10}`))), asynq.SkipRetry)
	require.ErrorIs(t, svc.Handle(ctx, asynq.NewTask(types.TypeOntologyCompile, []byte(`{"tenant_id":10,"database_id":"db-1","run_id":"missing"}`))), asynq.SkipRetry)

	// Already terminal run is a no-op.
	called := false
	svc.SetPipeline(func(context.Context, interfaces.OntologyCompileRequest, interfaces.OntologyCompileProgressReporter) (types.JSONMap, error) {
		called = true
		return nil, nil
	})
	run, err := svc.TriggerCompile(ctx, 10, "db-1", "")
	require.NoError(t, err)
	run.Status = types.OntologyCompileStatusCanceled
	require.NoError(t, catalogRepo.UpdateCompilationRun(ctx, run))
	require.NoError(t, svc.Handle(ctx, enqueuer.tasks[0].task))
	require.False(t, called)

	// Deleted database marks pending run canceled and exits cleanly.
	require.NoError(t, dbRepo.UpdateCompileStatus(ctx, 10, "db-1", types.OntologyCompileStatusIdle, nil))
	run2, err := svc.TriggerCompile(ctx, 10, "db-1", "")
	require.NoError(t, err)
	require.NoError(t, dbRepo.Delete(ctx, 10, "db-1"))
	require.NoError(t, svc.Handle(ctx, enqueuer.tasks[1].task))
	require.False(t, called)

	storedRun2, err := catalogRepo.GetCompilationRunByID(ctx, 10, run2.ID)
	require.NoError(t, err)
	require.Equal(t, types.OntologyCompileStatusCanceled, storedRun2.Status)
}

func TestOntologyCompileService_CrossInstanceConcurrentTrigger(t *testing.T) {
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(true)
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	enqueuer := &stubOntologyTaskEnqueuer{}
	seedOntologyDatabase(dbRepo, 10, "db-shared")

	// Simulate 6 independent service instances sharing only the database and queue.
	const instances = 6
	services := make([]interfaces.OntologyCompileService, instances)
	for i := 0; i < instances; i++ {
		services[i] = NewOntologyCompileService(dbRepo, catalogRepo, enqueuer)
	}

	ready := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, instances)
	runIDs := make(chan string, instances)
	for i := 0; i < instances; i++ {
		wg.Add(1)
		go func(svc interfaces.OntologyCompileService) {
			defer wg.Done()
			<-ready
			run, err := svc.TriggerCompile(ctx, 10, "db-shared", types.OntologyCompileModeFull)
			if err == nil && run != nil {
				runIDs <- run.ID
			}
			errs <- err
		}(services[i])
	}
	close(ready)
	wg.Wait()
	close(errs)
	close(runIDs)

	successCount := 0
	conflictCount := 0
	for err := range errs {
		if err == nil {
			successCount++
		} else if errors.Is(err, types.ErrOntologyCompileInProgress) {
			conflictCount++
		} else {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	require.Equal(t, 1, successCount)
	require.Equal(t, instances-1, conflictCount)
	require.Len(t, runIDs, 1)

	runs, err := catalogRepo.ListCompilationRuns(ctx, 10, "db-shared", 10)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, <-runIDs, runs[0].ID)

	enqueuer.mu.Lock()
	queuedCount := len(enqueuer.tasks)
	enqueuer.mu.Unlock()
	require.Equal(t, 1, queuedCount)
}

package service

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type stubOntologyCatalogRepo struct {
	mu          sync.Mutex
	available   bool
	dbRepo      *stubOntologyDBRepo
	runs        map[string]*types.OntologyCompilationRun
	order       []string
	schemas     map[string]*types.OntologySchema
	tables      map[string]*types.OntologyTable
	columns     map[string]*types.OntologyColumn
	foreignKeys map[string]*types.OntologyForeignKey
}

func newStubOntologyCatalogRepo(available bool, dbRepo *stubOntologyDBRepo) *stubOntologyCatalogRepo {
	return &stubOntologyCatalogRepo{
		available:   available,
		dbRepo:      dbRepo,
		runs:        make(map[string]*types.OntologyCompilationRun),
		schemas:     make(map[string]*types.OntologySchema),
		tables:      make(map[string]*types.OntologyTable),
		columns:     make(map[string]*types.OntologyColumn),
		foreignKeys: make(map[string]*types.OntologyForeignKey),
	}
}

func (r *stubOntologyCatalogRepo) IsAvailable() bool { return r.available }

func (r *stubOntologyCatalogRepo) ListSchemas(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologySchema, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologySchema
	for _, s := range r.schemas {
		if s.TenantID == tenantID && s.DatabaseID == databaseID {
			cp := *s
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (r *stubOntologyCatalogRepo) UpsertSchema(_ context.Context, s *types.OntologySchema) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *s
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	for id, existing := range r.schemas {
		if existing.DatabaseID == s.DatabaseID && existing.Name == s.Name {
			cp.ID = id
			break
		}
	}
	s.ID = cp.ID
	r.schemas[cp.ID] = &cp
	return nil
}
func (r *stubOntologyCatalogRepo) DeleteSchemasNotIn(_ context.Context, tenantID uint64, databaseID string, keepIDs []string) error {
	keep := map[string]struct{}{}
	for _, id := range keepIDs {
		keep[id] = struct{}{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, s := range r.schemas {
		if s.TenantID == tenantID && s.DatabaseID == databaseID {
			if _, ok := keep[id]; !ok {
				delete(r.schemas, id)
			}
		}
	}
	return nil
}
func (r *stubOntologyCatalogRepo) GetSchemaByID(_ context.Context, tenantID uint64, databaseID, schemaID string) (*types.OntologySchema, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	sc := r.schemas[schemaID]
	if sc == nil || sc.TenantID != tenantID || sc.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *sc
	return &cp, nil
}
func (r *stubOntologyCatalogRepo) ListTables(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTable, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyTable
	for _, tbl := range r.tables {
		if tbl.TenantID == tenantID && tbl.DatabaseID == databaseID {
			cp := *tbl
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (r *stubOntologyCatalogRepo) GetTableByID(_ context.Context, tenantID uint64, id string) (*types.OntologyTable, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	tbl := r.tables[id]
	if tbl == nil || tbl.TenantID != tenantID {
		return nil, nil
	}
	cp := *tbl
	return &cp, nil
}
func (r *stubOntologyCatalogRepo) UpsertTable(_ context.Context, tbl *types.OntologyTable) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *tbl
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	for id, existing := range r.tables {
		if existing.SchemaID == tbl.SchemaID && existing.Name == tbl.Name {
			cp.ID = id
			if existing.DescriptionCertified {
				cp.Description = existing.Description
				cp.DescriptionCertified = true
			}
			break
		}
	}
	tbl.ID = cp.ID
	r.tables[cp.ID] = &cp
	return nil
}
func (r *stubOntologyCatalogRepo) DeleteTablesNotIn(_ context.Context, tenantID uint64, databaseID string, keepIDs []string) error {
	keep := map[string]struct{}{}
	for _, id := range keepIDs {
		keep[id] = struct{}{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, tbl := range r.tables {
		if tbl.TenantID == tenantID && tbl.DatabaseID == databaseID {
			if _, ok := keep[id]; !ok {
				delete(r.tables, id)
			}
		}
	}
	return nil
}
func (r *stubOntologyCatalogRepo) UpdateTableGovernance(
	_ context.Context,
	tenantID uint64,
	databaseID, tableID string,
	description *string,
	descriptionCertified *bool,
	isJunctionTable *bool,
) (*types.OntologyTable, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	tbl := r.tables[tableID]
	if tbl == nil || tbl.TenantID != tenantID || tbl.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if description != nil {
		tbl.Description = *description
	}
	if descriptionCertified != nil {
		tbl.DescriptionCertified = *descriptionCertified
	}
	if isJunctionTable != nil {
		tbl.IsJunctionTable = *isJunctionTable
	}
	cp := *tbl
	cp.PK = append(types.OntologyStringList{}, tbl.PK...)
	return &cp, nil
}
func (r *stubOntologyCatalogRepo) ListColumnsByTable(_ context.Context, tenantID uint64, tableID string) ([]*types.OntologyColumn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyColumn
	for _, col := range r.columns {
		if col.TenantID == tenantID && col.TableID == tableID {
			cp := *col
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (r *stubOntologyCatalogRepo) ListColumnsByDatabase(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumn, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyColumn
	for _, col := range r.columns {
		if col.TenantID == tenantID && col.DatabaseID == databaseID {
			cp := *col
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (r *stubOntologyCatalogRepo) UpsertColumn(_ context.Context, col *types.OntologyColumn) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *col
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	for id, existing := range r.columns {
		if existing.TableID == col.TableID && existing.Name == col.Name {
			cp.ID = id
			if existing.DescriptionCertified {
				cp.Description = existing.Description
				cp.DescriptionCertified = true
			}
			break
		}
	}
	col.ID = cp.ID
	r.columns[cp.ID] = &cp
	return nil
}
func (r *stubOntologyCatalogRepo) UpdateColumnProfile(_ context.Context, col *types.OntologyColumn) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.columns[col.ID]; ok {
		existing.SampleValues = col.SampleValues
		existing.DistinctValues = col.DistinctValues
		existing.Format = col.Format
		existing.IsUnique = col.IsUnique
		existing.DistinctRatio = col.DistinctRatio
		if !existing.PIICertified && !col.PIICertified {
			existing.PIIType = col.PIIType
			existing.PIIPolicy = col.PIIPolicy
		}
		existing.UpdatedAt = col.UpdatedAt
	}
	return nil
}
func (r *stubOntologyCatalogRepo) DeleteColumnsNotIn(_ context.Context, tenantID uint64, tableID string, keepIDs []string) error {
	keep := map[string]struct{}{}
	for _, id := range keepIDs {
		keep[id] = struct{}{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, col := range r.columns {
		if col.TenantID == tenantID && col.TableID == tableID {
			if _, ok := keep[id]; !ok {
				delete(r.columns, id)
			}
		}
	}
	return nil
}
func (r *stubOntologyCatalogRepo) GetColumnByID(_ context.Context, tenantID uint64, databaseID, columnID string) (*types.OntologyColumn, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	col := r.columns[columnID]
	if col == nil || col.TenantID != tenantID || col.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *col
	return &cp, nil
}
func (r *stubOntologyCatalogRepo) UpdateColumnGovernance(
	_ context.Context,
	tenantID uint64,
	databaseID, columnID string,
	patch *interfaces.OntologyColumnGovernancePatch,
) (*types.OntologyColumn, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	col := r.columns[columnID]
	if col == nil || col.TenantID != tenantID || col.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if patch != nil {
		if patch.Description != nil {
			col.Description = *patch.Description
		}
		if patch.DescriptionCertified != nil {
			col.DescriptionCertified = *patch.DescriptionCertified
		}
		if patch.IsNotUseful != nil {
			col.IsNotUseful = *patch.IsNotUseful
		}
		if patch.PIIType != nil {
			col.PIIType = *patch.PIIType
		}
		if patch.PIIPolicy != nil {
			col.PIIPolicy = *patch.PIIPolicy
		}
		if patch.PIICertified != nil {
			col.PIICertified = *patch.PIICertified
		}
		if patch.UpdateSampleValues {
			if len(patch.SampleValues) > 0 {
				col.SampleValues = patch.SampleValues
			} else {
				col.SampleValues = nil
			}
		}
		if patch.ClearDistinctValues {
			col.DistinctValues = nil
		}
	}
	cp := *col
	return &cp, nil
}
func (r *stubOntologyCatalogRepo) ListForeignKeys(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyForeignKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyForeignKey
	for _, fk := range r.foreignKeys {
		if fk.TenantID == tenantID && fk.DatabaseID == databaseID {
			cp := *fk
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (r *stubOntologyCatalogRepo) UpsertForeignKey(_ context.Context, fk *types.OntologyForeignKey) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *fk
	r.foreignKeys[fk.SourceColumnID+"\x00"+fk.TargetColumnID] = &cp
	return nil
}
func (r *stubOntologyCatalogRepo) DeleteStaleForeignKeys(_ context.Context, tenantID uint64, databaseID string, keepBefore time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, fk := range r.foreignKeys {
		if fk.TenantID == tenantID && fk.DatabaseID == databaseID && fk.LastSeen.Before(keepBefore) {
			delete(r.foreignKeys, key)
		}
	}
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

type stubServiceSemanticRepo struct {
	mu          sync.Mutex
	available   bool
	catalog     *stubOntologyCatalogRepo
	terms       map[string]*types.OntologyTerm
	tableTerms  []*types.OntologyTableTerm
	colAttrs    map[string]*types.OntologyColumnAttribute
	families    []*types.OntologyTermFamily
	semanticFKs []*types.OntologySemanticFK
	sqlAttrs    []*types.OntologySQLAttribute
}

func newStubServiceSemanticRepo(available bool, catalog *stubOntologyCatalogRepo) *stubServiceSemanticRepo {
	return &stubServiceSemanticRepo{
		available: available,
		catalog:   catalog,
		terms:     make(map[string]*types.OntologyTerm),
		colAttrs:  make(map[string]*types.OntologyColumnAttribute),
	}
}

func (r *stubServiceSemanticRepo) IsAvailable() bool { return r.available }

func (r *stubServiceSemanticRepo) HasNonFallbackTermForTable(_ context.Context, tenantID uint64, tableID string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, tt := range r.tableTerms {
		if tt.TenantID == tenantID && tt.TableID == tableID {
			if term := r.terms[tt.TermID]; term != nil && term.GenerationStatus != types.OntologyTermStatusFallback {
				return true, nil
			}
		}
	}
	return false, nil
}

func (r *stubServiceSemanticRepo) ResetTableUncertifiedSemantics(_ context.Context, tenantID uint64, databaseID, tableID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var remaining []*types.OntologyTableTerm
	keptTerms := map[string]struct{}{}
	for _, tt := range r.tableTerms {
		term := r.terms[tt.TermID]
		if tt.TenantID == tenantID && tt.TableID == tableID && (term == nil || !term.Certified) {
			continue
		}
		remaining = append(remaining, tt)
		keptTerms[tt.TermID] = struct{}{}
	}
	r.tableTerms = remaining
	for id, term := range r.terms {
		if term.TenantID == tenantID && term.DatabaseID == databaseID && !term.Certified {
			if _, ok := keptTerms[id]; !ok {
				delete(r.terms, id)
			}
		}
	}
	return nil
}

func (r *stubServiceSemanticRepo) SetTableJunctionFlag(_ context.Context, tenantID uint64, tableID string, isJunction bool) error {
	r.catalog.mu.Lock()
	defer r.catalog.mu.Unlock()
	if tbl := r.catalog.tables[tableID]; tbl != nil && tbl.TenantID == tenantID {
		if !tbl.DescriptionCertified {
			tbl.IsJunctionTable = isJunction
		}
	}
	return nil
}

func (r *stubServiceSemanticRepo) UpdateColumnSemantics(_ context.Context, tenantID uint64, columnID, description string, isNotUseful bool) error {
	r.catalog.mu.Lock()
	defer r.catalog.mu.Unlock()
	if col := r.catalog.columns[columnID]; col != nil && col.TenantID == tenantID {
		if !col.DescriptionCertified {
			col.Description = description
			col.IsNotUseful = isNotUseful
		}
	}
	return nil
}

func (r *stubServiceSemanticRepo) UpsertTableTerm(_ context.Context, tableID string, term *types.OntologyTerm) (*types.OntologyTerm, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.terms {
		if existing.TenantID == term.TenantID && existing.DatabaseID == term.DatabaseID && existing.Name == term.Name {
			if !existing.Certified {
				existing.DisplayName = term.DisplayName
				existing.Description = term.Description
				existing.Synonyms = append(types.OntologyStringList{}, term.Synonyms...)
				existing.GenerationStatus = term.GenerationStatus
			}
			r.linkTableTermLocked(term.TenantID, tableID, existing.ID)
			cp := *existing
			return &cp, nil
		}
	}
	cp := *term
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	r.terms[cp.ID] = &cp
	r.linkTableTermLocked(cp.TenantID, tableID, cp.ID)
	ret := cp
	return &ret, nil
}

func (r *stubServiceSemanticRepo) linkTableTermLocked(tenantID uint64, tableID, termID string) {
	for _, tt := range r.tableTerms {
		if tt.TableID == tableID && tt.TermID == termID {
			return
		}
	}
	r.tableTerms = append(r.tableTerms, &types.OntologyTableTerm{
		TenantID: tenantID,
		TableID:  tableID,
		TermID:   termID,
	})
}

func (r *stubServiceSemanticRepo) UpsertColumnAttribute(_ context.Context, attr *types.OntologyColumnAttribute) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *attr
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	for id, existing := range r.colAttrs {
		if existing.TermID == attr.TermID && existing.ColumnID == attr.ColumnID {
			if !existing.Certified {
				existing.Name = attr.Name
				if attr.Description != "" {
					existing.Description = attr.Description
				}
			}
			r.colAttrs[id] = existing
			return nil
		}
	}
	r.colAttrs[cp.ID] = &cp
	return nil
}

func (r *stubServiceSemanticRepo) ListTerms(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTerm, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyTerm
	for _, term := range r.terms {
		if term.TenantID == tenantID && term.DatabaseID == databaseID {
			cp := *term
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *stubServiceSemanticRepo) ListTableTerms(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTableTerm, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyTableTerm
	for _, tt := range r.tableTerms {
		if term := r.terms[tt.TermID]; term != nil && term.TenantID == tenantID && term.DatabaseID == databaseID {
			cp := *tt
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *stubServiceSemanticRepo) ListColumnAttributes(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumnAttribute, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyColumnAttribute
	for _, attr := range r.colAttrs {
		if attr.TenantID == tenantID && attr.DatabaseID == databaseID {
			cp := *attr
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *stubServiceSemanticRepo) UpdateColumnAttributeDescription(_ context.Context, tenantID uint64, attrID, description string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if attr := r.colAttrs[attrID]; attr != nil && attr.TenantID == tenantID && !attr.Certified {
		attr.Description = description
	}
	return nil
}

func (r *stubServiceSemanticRepo) ListTermFamilies(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTermFamily, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyTermFamily
	for _, f := range r.families {
		if f.TenantID == tenantID && f.DatabaseID == databaseID {
			cp := *f
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *stubServiceSemanticRepo) ReplaceTermFamilies(_ context.Context, tenantID uint64, databaseID string, families []*types.OntologyTermFamily) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var kept []*types.OntologyTermFamily
	for _, f := range r.families {
		if f.TenantID != tenantID || f.DatabaseID != databaseID {
			kept = append(kept, f)
		}
	}
	for _, f := range families {
		cp := *f
		cp.TenantID = tenantID
		cp.DatabaseID = databaseID
		kept = append(kept, &cp)
	}
	r.families = kept
	return nil
}

func (r *stubServiceSemanticRepo) ListSemanticFKs(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologySemanticFK, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologySemanticFK
	for _, fk := range r.semanticFKs {
		if fk.TenantID == tenantID && fk.DatabaseID == databaseID {
			cp := *fk
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *stubServiceSemanticRepo) ReplaceSemanticFKs(_ context.Context, tenantID uint64, databaseID string, fks []*types.OntologySemanticFK) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	undirectedKey := func(a, b string) string {
		if a <= b {
			return a + "\x00" + b
		}
		return b + "\x00" + a
	}
	colTable := func(colID string) string {
		if r.catalog == nil {
			return ""
		}
		r.catalog.mu.Lock()
		defer r.catalog.mu.Unlock()
		if col := r.catalog.columns[colID]; col != nil && col.TenantID == tenantID && col.DatabaseID == databaseID {
			return col.TableID
		}
		return ""
	}
	pairKey := func(src, tgt string) string {
		st, tt := colTable(src), colTable(tgt)
		if st == "" || tt == "" {
			return ""
		}
		if st <= tt {
			return st + "\x00" + tt
		}
		return tt + "\x00" + st
	}

	var kept []*types.OntologySemanticFK
	protectedByDir := make(map[string]*types.OntologySemanticFK)
	rejectedUndirected := make(map[string]struct{})
	protectedDefaultPairs := make(map[string]bool)
	for _, fk := range r.semanticFKs {
		if fk.TenantID != tenantID || fk.DatabaseID != databaseID {
			kept = append(kept, fk)
			continue
		}
		if fk.SourceType == types.OntologyFKSourceManual || fk.Certified || fk.IsRejected || fk.IsDefaultJoin {
			cp := *fk
			kept = append(kept, &cp)
			src := strings.TrimSpace(cp.SourceColumnID)
			tgt := strings.TrimSpace(cp.TargetColumnID)
			protectedByDir[src+"\x00"+tgt] = &cp
			if cp.IsRejected {
				rejectedUndirected[undirectedKey(src, tgt)] = struct{}{}
			}
			if cp.IsDefaultJoin && !cp.IsRejected {
				if pk := pairKey(src, tgt); pk != "" {
					protectedDefaultPairs[pk] = true
				}
			}
		}
	}

	seenDirected := make(map[string]struct{}, len(fks))
	for _, fk := range fks {
		if fk == nil {
			continue
		}
		src := strings.TrimSpace(fk.SourceColumnID)
		tgt := strings.TrimSpace(fk.TargetColumnID)
		if src == "" || tgt == "" {
			continue
		}
		srcType := strings.TrimSpace(fk.SourceType)
		if srcType == "" {
			srcType = types.OntologyFKSourceDeclared
		}
		dirKey := src + "\x00" + tgt
		pk := pairKey(src, tgt)
		if pf, ok := protectedByDir[dirKey]; ok {
			if !pf.IsRejected && !fk.IsRejected &&
				strings.TrimSpace(pf.ID) != "" &&
				strings.TrimSpace(fk.ID) == strings.TrimSpace(pf.ID) &&
				!pf.IsDefaultJoin && fk.IsDefaultJoin &&
				(pk == "" || !protectedDefaultPairs[pk]) {
				pf.IsDefaultJoin = true
				if pk != "" {
					protectedDefaultPairs[pk] = true
				}
			}
			continue
		}
		if srcType == types.OntologyFKSourceManual || fk.Certified || fk.IsRejected {
			continue
		}
		if _, ok := rejectedUndirected[undirectedKey(src, tgt)]; ok {
			continue
		}
		if _, ok := seenDirected[dirKey]; ok {
			continue
		}
		seenDirected[dirKey] = struct{}{}

		cp := *fk
		cp.TenantID = tenantID
		cp.DatabaseID = databaseID
		cp.SourceColumnID = src
		cp.TargetColumnID = tgt
		cp.SourceType = srcType
		cp.Certified = false
		cp.IsRejected = false
		if cp.IsDefaultJoin && pk != "" {
			if protectedDefaultPairs[pk] {
				cp.IsDefaultJoin = false
			} else {
				protectedDefaultPairs[pk] = true
			}
		}
		kept = append(kept, &cp)
	}
	r.semanticFKs = kept
	return nil
}

func (r *stubServiceSemanticRepo) ListSQLAttributes(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologySQLAttribute, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologySQLAttribute
	for _, sa := range r.sqlAttrs {
		if sa != nil && sa.TenantID == tenantID && sa.DatabaseID == databaseID {
			cp := *sa
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *stubServiceSemanticRepo) GetTermByID(_ context.Context, tenantID uint64, databaseID, termID string) (*types.OntologyTerm, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.terms[termID]
	if t == nil || t.TenantID != tenantID || t.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *t
	cp.Synonyms = append(types.OntologyStringList{}, t.Synonyms...)
	return &cp, nil
}

func (r *stubServiceSemanticRepo) UpdateTermGovernance(
	_ context.Context,
	tenantID uint64,
	databaseID, termID string,
	displayName *string,
	description *string,
	synonyms *[]string,
	certified *bool,
) (*types.OntologyTerm, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.terms[termID]
	if t == nil || t.TenantID != tenantID || t.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if displayName != nil {
		t.DisplayName = *displayName
	}
	if description != nil {
		t.Description = *description
	}
	if synonyms != nil {
		t.Synonyms = append(types.OntologyStringList{}, (*synonyms)...)
	}
	if certified != nil {
		t.Certified = *certified
	}
	cp := *t
	cp.Synonyms = append(types.OntologyStringList{}, t.Synonyms...)
	return &cp, nil
}

func (r *stubServiceSemanticRepo) GetColumnAttributeByID(_ context.Context, tenantID uint64, databaseID, attrID string) (*types.OntologyColumnAttribute, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.colAttrs[attrID]
	if a == nil || a.TenantID != tenantID || a.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *a
	return &cp, nil
}

func (r *stubServiceSemanticRepo) UpdateColumnAttributeGovernance(
	_ context.Context,
	tenantID uint64,
	databaseID, attrID string,
	name *string,
	description *string,
	certified *bool,
) (*types.OntologyColumnAttribute, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.colAttrs[attrID]
	if a == nil || a.TenantID != tenantID || a.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if name != nil {
		a.Name = *name
	}
	if description != nil {
		a.Description = *description
	}
	if certified != nil {
		a.Certified = *certified
	}
	cp := *a
	return &cp, nil
}

func (r *stubServiceSemanticRepo) GetTermFamilyByID(_ context.Context, tenantID uint64, databaseID, familyID string) (*types.OntologyTermFamily, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, f := range r.families {
		if f.TenantID == tenantID && f.DatabaseID == databaseID && f.ID == familyID {
			cp := *f
			cp.TermIDs = append(types.OntologyStringList{}, f.TermIDs...)
			return &cp, nil
		}
	}
	return nil, types.ErrOntologyObjectNotFound
}

func (r *stubServiceSemanticRepo) CreateTermFamily(_ context.Context, family *types.OntologyTermFamily) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, f := range r.families {
		if f.DatabaseID == family.DatabaseID && f.Name == family.Name {
			return types.ErrOntologyTermFamilyConflict
		}
	}
	cp := *family
	cp.TermIDs = append(types.OntologyStringList{}, family.TermIDs...)
	r.families = append(r.families, &cp)
	return nil
}

func (r *stubServiceSemanticRepo) UpdateTermFamily(
	_ context.Context,
	tenantID uint64,
	databaseID, familyID string,
	name *string,
	pattern *string,
	termIDs *[]string,
	certified *bool,
) (*types.OntologyTermFamily, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var target *types.OntologyTermFamily
	for _, f := range r.families {
		if f.TenantID == tenantID && f.DatabaseID == databaseID && f.ID == familyID {
			target = f
			break
		}
	}
	if target == nil {
		return nil, types.ErrOntologyObjectNotFound
	}
	if name != nil {
		for _, f := range r.families {
			if f.ID != familyID && f.DatabaseID == databaseID && f.Name == *name {
				return nil, types.ErrOntologyTermFamilyConflict
			}
		}
		target.Name = *name
	}
	if pattern != nil {
		target.Pattern = *pattern
	}
	if termIDs != nil {
		target.TermIDs = append(types.OntologyStringList{}, (*termIDs)...)
	}
	if certified != nil {
		target.Certified = *certified
	}
	cp := *target
	cp.TermIDs = append(types.OntologyStringList{}, target.TermIDs...)
	return &cp, nil
}

func (r *stubServiceSemanticRepo) DeleteTermFamily(_ context.Context, tenantID uint64, databaseID, familyID string) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, f := range r.families {
		if f.TenantID == tenantID && f.DatabaseID == databaseID && f.ID == familyID {
			r.families = append(r.families[:i], r.families[i+1:]...)
			return nil
		}
	}
	return types.ErrOntologyObjectNotFound
}

func (r *stubServiceSemanticRepo) GetSemanticFKByID(_ context.Context, tenantID uint64, databaseID, fkID string) (*types.OntologySemanticFK, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, fk := range r.semanticFKs {
		if fk.TenantID == tenantID && fk.DatabaseID == databaseID && fk.ID == fkID {
			cp := *fk
			return &cp, nil
		}
	}
	return nil, types.ErrOntologyObjectNotFound
}

func (r *stubServiceSemanticRepo) clearCompetingDefaultJoinsLocked(tenantID uint64, databaseID, excludeFKID, srcColID, tgtColID string) {
	if r.catalog == nil {
		return
	}
	colTable := func(colID string) string {
		r.catalog.mu.Lock()
		defer r.catalog.mu.Unlock()
		if col := r.catalog.columns[colID]; col != nil && col.TenantID == tenantID && col.DatabaseID == databaseID {
			return col.TableID
		}
		return ""
	}
	srcTbl := colTable(srcColID)
	tgtTbl := colTable(tgtColID)
	if srcTbl == "" || tgtTbl == "" {
		return
	}
	for _, existing := range r.semanticFKs {
		if existing == nil || existing.TenantID != tenantID || existing.DatabaseID != databaseID || existing.ID == excludeFKID || !existing.IsDefaultJoin {
			continue
		}
		eSrc := colTable(existing.SourceColumnID)
		eTgt := colTable(existing.TargetColumnID)
		if (eSrc == srcTbl && eTgt == tgtTbl) || (eSrc == tgtTbl && eTgt == srcTbl) {
			existing.IsDefaultJoin = false
		}
	}
}

func (r *stubServiceSemanticRepo) CreateSemanticFK(_ context.Context, fk *types.OntologySemanticFK) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.semanticFKs {
		if existing.SourceColumnID == fk.SourceColumnID && existing.TargetColumnID == fk.TargetColumnID {
			return types.ErrOntologySemanticFKConflict
		}
	}
	if fk.IsDefaultJoin {
		r.clearCompetingDefaultJoinsLocked(fk.TenantID, fk.DatabaseID, "", fk.SourceColumnID, fk.TargetColumnID)
	}
	cp := *fk
	r.semanticFKs = append(r.semanticFKs, &cp)
	return nil
}

func (r *stubServiceSemanticRepo) UpdateSemanticFK(
	_ context.Context,
	tenantID uint64,
	databaseID, fkID string,
	isDefaultJoin *bool,
	certified *bool,
	isRejected *bool,
) (*types.OntologySemanticFK, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, fk := range r.semanticFKs {
		if fk.TenantID == tenantID && fk.DatabaseID == databaseID && fk.ID == fkID {
			settingDefault := isDefaultJoin != nil && *isDefaultJoin && (isRejected == nil || !*isRejected)
			if settingDefault {
				if fk.IsRejected && isRejected == nil {
					return nil, errors.New("cannot set a rejected semantic foreign key as default join")
				}
				r.clearCompetingDefaultJoinsLocked(tenantID, databaseID, fk.ID, fk.SourceColumnID, fk.TargetColumnID)
			}
			if isDefaultJoin != nil {
				fk.IsDefaultJoin = *isDefaultJoin
			}
			if certified != nil {
				fk.Certified = *certified
			}
			if isRejected != nil {
				fk.IsRejected = *isRejected
				if *isRejected {
					fk.IsDefaultJoin = false
				}
			}
			cp := *fk
			return &cp, nil
		}
	}
	return nil, types.ErrOntologyObjectNotFound
}

func (r *stubServiceSemanticRepo) DeleteSemanticFK(_ context.Context, tenantID uint64, databaseID, fkID string) (bool, *types.OntologySemanticFK, error) {
	if !r.available {
		return false, nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, fk := range r.semanticFKs {
		if fk.TenantID == tenantID && fk.DatabaseID == databaseID && fk.ID == fkID {
			if fk.SourceType == types.OntologyFKSourceManual {
				r.semanticFKs = append(r.semanticFKs[:i], r.semanticFKs[i+1:]...)
				return true, nil, nil
			}
			fk.IsRejected = true
			fk.IsDefaultJoin = false
			cp := *fk
			return false, &cp, nil
		}
	}
	return false, nil, types.ErrOntologyObjectNotFound
}

func (r *stubServiceSemanticRepo) GetSQLAttributeByID(_ context.Context, tenantID uint64, databaseID, attrID string) (*types.OntologySQLAttribute, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, sa := range r.sqlAttrs {
		if sa != nil && sa.ID == attrID && sa.TenantID == tenantID && sa.DatabaseID == databaseID {
			cp := *sa
			return &cp, nil
		}
	}
	return nil, types.ErrOntologyObjectNotFound
}

func (r *stubServiceSemanticRepo) ListSQLAttributesFiltered(
	_ context.Context,
	tenantID uint64,
	databaseID, termID, certifiedFilter, search string,
	page, pageSize int,
) ([]*types.OntologySQLAttribute, int, error) {
	if !r.available {
		return nil, 0, types.ErrOntologyUnavailable
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	termID = strings.TrimSpace(termID)
	cert := strings.ToLower(strings.TrimSpace(certifiedFilter))
	q := strings.ToLower(strings.TrimSpace(search))

	var filtered []*types.OntologySQLAttribute
	for _, sa := range r.sqlAttrs {
		if sa == nil || sa.TenantID != tenantID || sa.DatabaseID != databaseID {
			continue
		}
		if termID != "" && sa.TermID != termID {
			continue
		}
		if cert == "certified" && !sa.Certified {
			continue
		}
		if cert == "draft" && sa.Certified {
			continue
		}
		if q != "" &&
			!strings.Contains(strings.ToLower(sa.Name), q) &&
			!strings.Contains(strings.ToLower(sa.Description), q) &&
			!strings.Contains(strings.ToLower(sa.SQLExpression), q) {
			continue
		}
		cp := *sa
		filtered = append(filtered, &cp)
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Certified != filtered[j].Certified {
			return filtered[i].Certified
		}
		if filtered[i].Name != filtered[j].Name {
			return filtered[i].Name < filtered[j].Name
		}
		return filtered[i].ID < filtered[j].ID
	})
	total := len(filtered)
	start := (page - 1) * pageSize
	if start >= total {
		return []*types.OntologySQLAttribute{}, total, nil
	}
	end := min(start+pageSize, total)
	return filtered[start:end], total, nil
}

func (r *stubServiceSemanticRepo) CreateSQLAttribute(_ context.Context, attr *types.OntologySQLAttribute) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.sqlAttrs {
		if existing != nil && existing.TermID == attr.TermID && existing.Name == attr.Name {
			return types.ErrOntologySQLAttributeConflict
		}
	}
	cp := *attr
	r.sqlAttrs = append(r.sqlAttrs, &cp)
	return nil
}

func (r *stubServiceSemanticRepo) UpdateSQLAttribute(
	_ context.Context,
	tenantID uint64,
	databaseID, attrID string,
	termID, name, description, sqlExpression *string,
	certified *bool,
) (*types.OntologySQLAttribute, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var target *types.OntologySQLAttribute
	for _, sa := range r.sqlAttrs {
		if sa != nil && sa.ID == attrID && sa.TenantID == tenantID && sa.DatabaseID == databaseID {
			target = sa
			break
		}
	}
	if target == nil {
		return nil, types.ErrOntologyObjectNotFound
	}
	effTermID := target.TermID
	if termID != nil {
		effTermID = *termID
	}
	effName := target.Name
	if name != nil {
		effName = *name
	}
	for _, sa := range r.sqlAttrs {
		if sa != nil && sa.ID != attrID && sa.TermID == effTermID && sa.Name == effName {
			return nil, types.ErrOntologySQLAttributeConflict
		}
	}
	target.TermID = effTermID
	target.Name = effName
	if description != nil {
		target.Description = *description
	}
	if sqlExpression != nil {
		target.SQLExpression = *sqlExpression
	}
	if certified != nil {
		target.Certified = *certified
	}
	cp := *target
	return &cp, nil
}

func (r *stubServiceSemanticRepo) DeleteSQLAttribute(_ context.Context, tenantID uint64, databaseID, attrID string) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, sa := range r.sqlAttrs {
		if sa != nil && sa.ID == attrID && sa.TenantID == tenantID && sa.DatabaseID == databaseID {
			r.sqlAttrs = append(r.sqlAttrs[:i], r.sqlAttrs[i+1:]...)
			return nil
		}
	}
	return types.ErrOntologyObjectNotFound
}

type stubServiceDBService struct {
	conn connector.Connector
}

func (s *stubServiceDBService) IsAvailable() bool { return true }
func (s *stubServiceDBService) CreateDatabase(context.Context, uint64, *interfaces.OntologyDatabaseCreateInput) (*interfaces.OntologyDatabaseDTO, error) {
	return nil, nil
}
func (s *stubServiceDBService) GetDatabase(context.Context, uint64, string) (*interfaces.OntologyDatabaseDTO, error) {
	return nil, nil
}
func (s *stubServiceDBService) ListDatabases(context.Context, uint64) ([]*interfaces.OntologyDatabaseDTO, error) {
	return nil, nil
}
func (s *stubServiceDBService) UpdateDatabase(context.Context, uint64, string, *interfaces.OntologyDatabaseUpdateInput) (*interfaces.OntologyDatabaseDTO, error) {
	return nil, nil
}
func (s *stubServiceDBService) UpdateDatabaseSchedule(context.Context, uint64, string, *interfaces.OntologyScheduleUpdateInput) (*interfaces.OntologyDatabaseDTO, error) {
	return nil, nil
}
func (s *stubServiceDBService) SetSyncScheduler(interfaces.OntologySyncScheduler) {}
func (s *stubServiceDBService) DeleteDatabase(context.Context, uint64, string) error {
	return nil
}
func (s *stubServiceDBService) TestConnection(context.Context, *interfaces.OntologyConnectionTestInput) (*interfaces.OntologyConnectionTestResult, error) {
	return nil, nil
}
func (s *stubServiceDBService) TestSavedConnection(context.Context, uint64, string) (*interfaces.OntologyConnectionTestResult, error) {
	return nil, nil
}
func (s *stubServiceDBService) ListRemoteSchemas(context.Context, uint64, string) ([]string, error) {
	return nil, nil
}
func (s *stubServiceDBService) OpenConnector(context.Context, uint64, string) (connector.Connector, error) {
	return s.conn, nil
}

type stubServiceConnector struct {
	catalog *stubOntologyCatalogRepo
}

func (c *stubServiceConnector) Dialect() string { return types.OntologyDialectPostgres }
func (c *stubServiceConnector) Close() error    { return nil }
func (c *stubServiceConnector) Ping(context.Context) error {
	return nil
}
func (c *stubServiceConnector) ListSchemas(context.Context) ([]string, error) {
	return []string{"public"}, nil
}
func (c *stubServiceConnector) ExtractCatalog(context.Context, []string) (*connector.CatalogSnapshot, error) {
	isNotNull := false
	return &connector.CatalogSnapshot{
		Schemas: []connector.SchemaInfo{{Name: "public"}},
		Tables: []connector.TableInfo{
			{
				Schema: "public", Name: "customers", TableType: connector.TableTypeBaseTable, PrimaryKeys: []string{"id"}, RowCountEst: 2,
				Columns: []connector.ColumnInfo{
					{Schema: "public", Table: "customers", Name: "id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 1},
					{Schema: "public", Table: "customers", Name: "name", DataType: "varchar(64)", IsNullable: &isNotNull, OrdinalPosition: 2},
				},
			},
			{
				Schema: "public", Name: "orders", TableType: connector.TableTypeBaseTable, PrimaryKeys: []string{"id"}, RowCountEst: 2,
				Columns: []connector.ColumnInfo{
					{Schema: "public", Table: "orders", Name: "id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 1},
					{Schema: "public", Table: "orders", Name: "customer_id", DataType: "bigint", IsNullable: &isNotNull, OrdinalPosition: 2},
				},
			},
		},
		ForeignKeys: []connector.ForeignKeyInfo{
			{SourceSchema: "public", SourceTable: "orders", SourceColumn: "customer_id", TargetSchema: "public", TargetTable: "customers", TargetColumn: "id"},
		},
	}, nil
}
func (c *stubServiceConnector) SampleTable(_ context.Context, _, table string, _ []string, _ int) (*connector.QueryResult, error) {
	if table == "customers" {
		return &connector.QueryResult{Columns: []string{"id", "name"}, RowCount: 2, Rows: []map[string]any{{"id": 1, "name": "Alice"}, {"id": 2, "name": "Bob"}}}, nil
	}
	return &connector.QueryResult{Columns: []string{"id", "customer_id"}, RowCount: 2, Rows: []map[string]any{{"id": 10, "customer_id": 1}, {"id": 11, "customer_id": 2}}}, nil
}
func (c *stubServiceConnector) ProbeDistinctValues(context.Context, string, string, string, int, bool) ([]any, error) {
	return []any{1, 2}, nil
}
func (c *stubServiceConnector) CountNonNullBatch(context.Context, string, string, []string) (map[string]int64, error) {
	return map[string]int64{}, nil
}
func (c *stubServiceConnector) VerifyJoin(context.Context, string, string, string, string, string, string) (bool, error) {
	return true, nil
}
func (c *stubServiceConnector) ExecuteReadOnly(context.Context, string, time.Duration, int) (*connector.QueryResult, error) {
	return &connector.QueryResult{}, nil
}

type stubServiceChatModel struct{}

func (m *stubServiceChatModel) Chat(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	sys := messages[0].Content
	user := messages[1].Content
	switch {
	case strings.Contains(sys, "fk_suggestions"):
		return &types.ChatResponse{Content: `{"fk_suggestions":[],"pk_column_names":["id"],"is_junction_table":false,"junction_table_rationale":"","not_useful_column_names":[]}`}, nil
	case strings.Contains(sys, "documenting columns"):
		return &types.ChatResponse{Content: `{"descriptions":[{"column_name":"id","description":"Primary key"},{"column_name":"name","description":"Customer name"}]}`}, nil
	case strings.Contains(sys, "propose business Terms"):
		if strings.Contains(user, "Table: customers") {
			return &types.ChatResponse{Content: `{"terms":[{"name":"Customer","display_name":"Customer","description":"Customers entity","synonyms":["client"],"attributes":[{"source_column":"id","display_name":"ID"},{"source_column":"name","display_name":"Name"}]}]}`}, nil
		}
		return &types.ChatResponse{Content: `{"terms":[{"name":"Order","display_name":"Order","description":"Sales orders","synonyms":["purchase"],"attributes":[{"source_column":"id","display_name":"ID"}]}]}`}, nil
	case strings.Contains(sys, "one-sentence business descriptions"):
		return &types.ChatResponse{Content: `{"descriptions":[]}`}, nil
	default:
		return &types.ChatResponse{Content: `{}`}, nil
	}
}
func (m *stubServiceChatModel) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not implemented")
}
func (m *stubServiceChatModel) GetModelName() string { return "stub-chat" }
func (m *stubServiceChatModel) GetModelID() string   { return "chat-1" }

type stubServiceEmbedder struct{}

func (e *stubServiceEmbedder) Embed(context.Context, string) ([]float32, error) {
	return []float32{0.1, 0.2}, nil
}
func (e *stubServiceEmbedder) BatchEmbed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{0.1, 0.2}
	}
	return out, nil
}
func (e *stubServiceEmbedder) GetModelName() string { return "stub-emb" }
func (e *stubServiceEmbedder) GetDimensions() int   { return 2 }
func (e *stubServiceEmbedder) GetModelID() string   { return "emb-1" }
func (e *stubServiceEmbedder) BatchEmbedWithPool(ctx context.Context, _ embedding.Embedder, texts []string) ([][]float32, error) {
	return e.BatchEmbed(ctx, texts)
}

type stubServiceModelSvc struct{ interfaces.ModelService }

func (s *stubServiceModelSvc) GetChatModel(context.Context, string) (chat.Chat, error) {
	return &stubServiceChatModel{}, nil
}
func (s *stubServiceModelSvc) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return &stubServiceEmbedder{}, nil
}
func (s *stubServiceModelSvc) GetRerankModel(context.Context, string) (rerank.Reranker, error) {
	return nil, nil
}
func (s *stubServiceModelSvc) GetVLMModel(context.Context, string) (vlm.VLM, error) {
	return nil, nil
}

type stubServiceVectorStore struct {
	mu      sync.Mutex
	records map[string]vector.Record
}

func (s *stubServiceVectorStore) IsAvailable() bool { return true }
func (s *stubServiceVectorStore) UpsertBatch(_ context.Context, records []vector.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.records == nil {
		s.records = make(map[string]vector.Record)
	}
	for _, r := range records {
		s.records[r.ObjectType+":"+r.ObjectID] = r
	}
	return nil
}
func (s *stubServiceVectorStore) DeleteByDatabase(context.Context, uint64, string, ...string) error {
	return nil
}
func (s *stubServiceVectorStore) DeleteByObjectTypeNotIn(context.Context, uint64, string, string, []string) error {
	return nil
}
func (s *stubServiceVectorStore) DeleteByObjectIDs(_ context.Context, tenantID uint64, databaseID, objectType string, objectIDs []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range objectIDs {
		delete(s.records, objectType+":"+id)
	}
	return nil
}
func (s *stubServiceVectorStore) Search(context.Context, []float32, vector.SearchFilter, int) ([]vector.SearchHit, error) {
	return nil, nil
}

func TestOntologyCompileService_EndToEndPipelineAndBrowseAPIs(t *testing.T) {
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(true)
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	semanticRepo := newStubServiceSemanticRepo(true, catalogRepo)
	vecStore := &stubServiceVectorStore{}
	enqueuer := &stubOntologyTaskEnqueuer{}

	svc := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer)
	svc.SetSemanticRepository(semanticRepo)

	dbEntity := &types.OntologyDatabase{
		ID:               "db-e2e",
		TenantID:         10,
		Name:             "sales-e2e",
		Dialect:          types.OntologyDialectPostgres,
		Host:             "db.internal",
		Port:             5432,
		DatabaseName:     "sales",
		Username:         "ro",
		ChatModelID:      "chat-1",
		EmbeddingModelID: "emb-1",
		CompileStatus:    types.OntologyCompileStatusIdle,
	}
	require.NoError(t, dbRepo.Create(ctx, dbEntity))

	pipeline := BuildOntologyCompilePipeline(
		&stubServiceDBService{conn: &stubServiceConnector{catalog: catalogRepo}},
		catalogRepo,
		semanticRepo,
		vecStore,
		&stubServiceModelSvc{},
	)
	svc.SetPipeline(pipeline)

	// 1. 触发全量编译并通过 Worker Handle 跑通 Stage 1 -> 2 -> 3
	run, err := svc.TriggerCompile(ctx, 10, "db-e2e", types.OntologyCompileModeFull)
	require.NoError(t, err)
	require.Len(t, enqueuer.tasks, 1)

	require.NoError(t, svc.Handle(ctx, enqueuer.tasks[0].task))

	status, err := svc.GetCompileStatus(ctx, 10, "db-e2e")
	require.NoError(t, err)
	require.Equal(t, types.OntologyCompileStatusSucceeded, status.CompileStatus)
	require.NotNil(t, status.LastCompiledAt)
	require.NotNil(t, status.LatestRun)
	require.Equal(t, run.ID, status.LatestRun.ID)
	require.Equal(t, types.OntologyCompileStatusSucceeded, status.LatestRun.Status)
	require.Equal(t, types.OntologyCompileStageCrossTable, status.LatestRun.Stage)
	require.Equal(t, 100, status.LatestRun.Progress)

	// 2. GetCatalog：树状返回、搜索过滤、分页与跨租户隔离
	cat, err := svc.GetCatalog(ctx, 10, "db-e2e", &interfaces.OntologyCatalogQuery{Schema: "public", Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Equal(t, 1, cat.TotalSchemas)
	require.Equal(t, 2, cat.TotalTables)
	require.Len(t, cat.Schemas, 1)
	require.Equal(t, "public", cat.Schemas[0].Name)
	require.Len(t, cat.Schemas[0].Tables, 2)

	catFiltered, err := svc.GetCatalog(ctx, 10, "db-e2e", &interfaces.OntologyCatalogQuery{Search: "customers"})
	require.NoError(t, err)
	require.Equal(t, 1, catFiltered.TotalTables)
	require.Equal(t, "customers", catFiltered.Schemas[0].Tables[0].Name)

	_, err = svc.GetCatalog(ctx, 99, "db-e2e", nil)
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)

	// 3. GetTerms：返回 Terms、关联表/属性与声明语义外键
	termsDTO, err := svc.GetTerms(ctx, 10, "db-e2e", &interfaces.OntologyTermsQuery{Search: "customer", Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Equal(t, 1, termsDTO.TotalTerms)
	require.Len(t, termsDTO.Terms, 1)
	require.Equal(t, "Customer", termsDTO.Terms[0].Name)
	require.Len(t, termsDTO.Terms[0].Tables, 1)
	require.Len(t, termsDTO.Terms[0].Attributes, 2)
	require.Len(t, termsDTO.SemanticFKs, 1)
	require.Equal(t, types.OntologyFKSourceDeclared, termsDTO.SemanticFKs[0].SourceType)
	require.Equal(t, "orders", termsDTO.SemanticFKs[0].SourceTable)
	require.Equal(t, "customers", termsDTO.SemanticFKs[0].TargetTable)

	// 4. Lite 模式 / semanticRepo 不可用安全降级
	svc.SetSemanticRepository(newStubServiceSemanticRepo(false, catalogRepo))
	_, err = svc.GetTerms(ctx, 10, "db-e2e", nil)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
}

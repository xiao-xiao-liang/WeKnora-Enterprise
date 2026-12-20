package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type schedStubCompileService struct {
	mu          sync.Mutex
	available   bool
	calls       []schedCompileCall
	returnErr   error
	returnRun   *types.OntologyCompilationRun
	triggerHook func(ctx context.Context, tenantID uint64, databaseID, mode string) (*types.OntologyCompilationRun, error)
}

type schedCompileCall struct {
	TenantID   uint64
	DatabaseID string
	Mode       string
	TaskID     string
}

func (s *schedStubCompileService) IsAvailable() bool { return s.available }

func (s *schedStubCompileService) TriggerCompile(ctx context.Context, tenantID uint64, databaseID, mode string) (*types.OntologyCompilationRun, error) {
	s.mu.Lock()
	s.calls = append(s.calls, schedCompileCall{
		TenantID:   tenantID,
		DatabaseID: databaseID,
		Mode:       mode,
		TaskID:     ontologyCompileTaskIDFromContext(ctx),
	})
	hook := s.triggerHook
	retErr := s.returnErr
	retRun := s.returnRun
	s.mu.Unlock()

	if hook != nil {
		return hook(ctx, tenantID, databaseID, mode)
	}
	if retErr != nil {
		return nil, retErr
	}
	if retRun != nil {
		return retRun, nil
	}
	return &types.OntologyCompilationRun{ID: "run-1", Status: types.OntologyCompileStatusPending, Mode: mode}, nil
}

func (s *schedStubCompileService) GetCompileStatus(context.Context, uint64, string) (*interfaces.OntologyCompileStatusDTO, error) {
	return nil, nil
}
func (s *schedStubCompileService) GetCatalog(context.Context, uint64, string, *interfaces.OntologyCatalogQuery) (*interfaces.OntologyCatalogDTO, error) {
	return nil, nil
}
func (s *schedStubCompileService) GetTerms(context.Context, uint64, string, *interfaces.OntologyTermsQuery) (*interfaces.OntologyTermsDTO, error) {
	return nil, nil
}
func (s *schedStubCompileService) Handle(context.Context, *asynq.Task) error { return nil }
func (s *schedStubCompileService) SetPipeline(interfaces.OntologyCompilePipeline) {
}
func (s *schedStubCompileService) SetSemanticRepository(interfaces.OntologySemanticRepository) {
}

func (s *schedStubCompileService) getCalls() []schedCompileCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]schedCompileCall, len(s.calls))
	copy(out, s.calls)
	return out
}

type schedStubTaskEnqueuer struct {
	mu      sync.Mutex
	tasks   []*asynq.Task
	opts    [][]asynq.Option
	enqueue error
}

func (e *schedStubTaskEnqueuer) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.tasks = append(e.tasks, task)
	e.opts = append(e.opts, append([]asynq.Option(nil), opts...))
	if e.enqueue != nil {
		return nil, e.enqueue
	}
	return &asynq.TaskInfo{ID: "info-1"}, nil
}

type schedStubCatalogRepo struct {
	mu                sync.Mutex
	runs              map[string]*types.OntologyCompilationRun
	tryErr            error
	updateRunErr      error
	updateRunFailLeft int
	updateRunCalls    int
	activeRun         *types.OntologyCompilationRun
	activeRunErr      error
	dbRepo            *stubOntologyDBRepo
}

func newSchedStubCatalogRepo(dbRepo *stubOntologyDBRepo) *schedStubCatalogRepo {
	return &schedStubCatalogRepo{
		runs:   make(map[string]*types.OntologyCompilationRun),
		dbRepo: dbRepo,
	}
}

func (r *schedStubCatalogRepo) IsAvailable() bool { return true }
func (r *schedStubCatalogRepo) ListSchemas(context.Context, uint64, string) ([]*types.OntologySchema, error) {
	return nil, nil
}
func (r *schedStubCatalogRepo) GetSchemaByID(context.Context, uint64, string, string) (*types.OntologySchema, error) {
	return nil, nil
}
func (r *schedStubCatalogRepo) UpsertSchema(context.Context, *types.OntologySchema) error { return nil }
func (r *schedStubCatalogRepo) DeleteSchemasNotIn(context.Context, uint64, string, []string) error {
	return nil
}
func (r *schedStubCatalogRepo) ListTables(context.Context, uint64, string) ([]*types.OntologyTable, error) {
	return nil, nil
}
func (r *schedStubCatalogRepo) GetTableByID(context.Context, uint64, string) (*types.OntologyTable, error) {
	return nil, nil
}
func (r *schedStubCatalogRepo) UpdateTableGovernance(context.Context, uint64, string, string, *string, *bool, *bool) (*types.OntologyTable, error) {
	return nil, nil
}
func (r *schedStubCatalogRepo) UpsertTable(context.Context, *types.OntologyTable) error { return nil }
func (r *schedStubCatalogRepo) DeleteTablesNotIn(context.Context, uint64, string, []string) error {
	return nil
}
func (r *schedStubCatalogRepo) ListColumnsByTable(context.Context, uint64, string) ([]*types.OntologyColumn, error) {
	return nil, nil
}
func (r *schedStubCatalogRepo) ListColumnsByDatabase(context.Context, uint64, string) ([]*types.OntologyColumn, error) {
	return nil, nil
}
func (r *schedStubCatalogRepo) GetColumnByID(context.Context, uint64, string, string) (*types.OntologyColumn, error) {
	return nil, nil
}
func (r *schedStubCatalogRepo) UpdateColumnGovernance(context.Context, uint64, string, string, *interfaces.OntologyColumnGovernancePatch) (*types.OntologyColumn, error) {
	return nil, nil
}
func (r *schedStubCatalogRepo) UpsertColumn(context.Context, *types.OntologyColumn) error { return nil }
func (r *schedStubCatalogRepo) UpdateColumnProfile(context.Context, *types.OntologyColumn) error {
	return nil
}
func (r *schedStubCatalogRepo) DeleteColumnsNotIn(context.Context, uint64, string, []string) error {
	return nil
}
func (r *schedStubCatalogRepo) ListForeignKeys(context.Context, uint64, string) ([]*types.OntologyForeignKey, error) {
	return nil, nil
}
func (r *schedStubCatalogRepo) UpsertForeignKey(context.Context, *types.OntologyForeignKey) error {
	return nil
}
func (r *schedStubCatalogRepo) DeleteStaleForeignKeys(context.Context, uint64, string, time.Time) error {
	return nil
}
func (r *schedStubCatalogRepo) TryStartCompilationRun(_ context.Context, run *types.OntologyCompilationRun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tryErr != nil {
		return r.tryErr
	}
	cp := *run
	r.runs[run.ID] = &cp
	if r.dbRepo != nil {
		r.dbRepo.mu.Lock()
		if db, ok := r.dbRepo.items[run.DatabaseID]; ok {
			db.CompileStatus = types.OntologyCompileStatusPending
		}
		r.dbRepo.mu.Unlock()
	}
	return nil
}
func (r *schedStubCatalogRepo) CreateCompilationRun(context.Context, *types.OntologyCompilationRun) error {
	return nil
}
func (r *schedStubCatalogRepo) GetCompilationRunByID(_ context.Context, tenantID uint64, runID string) (*types.OntologyCompilationRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runs[runID]
	if !ok || run == nil || run.TenantID != tenantID {
		return nil, nil
	}
	return cloneCompilationRun(run), nil
}
func (r *schedStubCatalogRepo) GetActiveCompilationRun(_ context.Context, tenantID uint64, databaseID string) (*types.OntologyCompilationRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.activeRunErr != nil {
		return nil, r.activeRunErr
	}
	if r.activeRun != nil {
		cp := *r.activeRun
		return &cp, nil
	}
	var latest *types.OntologyCompilationRun
	for _, run := range r.runs {
		if run == nil || run.TenantID != tenantID || run.DatabaseID != databaseID {
			continue
		}
		if run.Status != types.OntologyCompileStatusPending && run.Status != types.OntologyCompileStatusRunning {
			continue
		}
		if latest == nil || run.CreatedAt.After(latest.CreatedAt) {
			cp := *run
			latest = &cp
		}
	}
	return latest, nil
}
func (r *schedStubCatalogRepo) UpdateCompilationRun(_ context.Context, run *types.OntologyCompilationRun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updateRunCalls++
	if r.updateRunFailLeft > 0 {
		r.updateRunFailLeft--
		return errors.New("transient update run failure")
	}
	if r.updateRunErr != nil {
		return r.updateRunErr
	}
	cp := *run
	r.runs[run.ID] = &cp
	return nil
}
func (r *schedStubCatalogRepo) GetLatestCompilationRun(context.Context, uint64, string) (*types.OntologyCompilationRun, error) {
	return nil, nil
}
func (r *schedStubCatalogRepo) ListCompilationRuns(context.Context, uint64, string, int) ([]*types.OntologyCompilationRun, error) {
	return nil, nil
}

func TestOntologyScheduler_LiteNoOp(t *testing.T) {
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(false)
	compileSvc := &schedStubCompileService{available: false}
	sched := NewOntologySyncScheduler(dbRepo, compileSvc)

	require.False(t, sched.IsAvailable())
	require.NoError(t, sched.Start(ctx))
	require.NoError(t, sched.UpsertSchedule(&types.OntologyDatabase{
		ID: "db-1", TenantID: 1, SyncEnabled: true, SyncCron: "@hourly", SyncTimezone: "UTC",
	}))
	sched.RemoveSchedule("db-1")
	require.Zero(t, sched.EntryCount())
	sched.StopWithin(100 * time.Millisecond)
}

func TestOntologyScheduler_StartTimezonesAndHotReload(t *testing.T) {
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(true)
	compileSvc := &schedStubCompileService{available: true}

	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-utc", TenantID: 1, Name: "utc", SyncEnabled: true, SyncCron: "0 2 * * *", SyncTimezone: "UTC",
	}))
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-sh", TenantID: 1, Name: "sh", SyncEnabled: true, SyncCron: "@hourly", SyncTimezone: "Asia/Shanghai",
	}))
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-ny", TenantID: 2, Name: "ny", SyncEnabled: true, SyncCron: "*/30 * * * *", SyncTimezone: "America/New_York",
	}))
	// 非法配置（含相对 @every）应在 Start 阶段被记录并跳过，不阻塞其他正常库。
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-bad", TenantID: 2, Name: "bad", SyncEnabled: true, SyncCron: "*/5 * * * *", SyncTimezone: "UTC",
	}))
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-every", TenantID: 2, Name: "every", SyncEnabled: true, SyncCron: "@every 15m", SyncTimezone: "UTC",
	}))
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-local", TenantID: 2, Name: "local", SyncEnabled: true, SyncCron: "0 2 * * *", SyncTimezone: "Local",
	}))

	sched := NewOntologySyncScheduler(dbRepo, compileSvc)
	defer sched.StopWithin(time.Second)

	require.True(t, sched.IsAvailable())
	require.NoError(t, sched.Start(ctx))
	require.Equal(t, 3, sched.EntryCount())

	// 非法热更新（含 @every / Local）不得破坏已有运行条目。
	err := sched.UpsertSchedule(&types.OntologyDatabase{
		ID: "db-utc", TenantID: 1, SyncEnabled: true, SyncCron: "* * * * *", SyncTimezone: "UTC",
	})
	require.ErrorIs(t, err, types.ErrOntologyInvalidCron)
	require.Equal(t, 3, sched.EntryCount())

	err = sched.UpsertSchedule(&types.OntologyDatabase{
		ID: "db-utc", TenantID: 1, SyncEnabled: true, SyncCron: "@every 15m", SyncTimezone: "UTC",
	})
	require.ErrorIs(t, err, types.ErrOntologyInvalidCron)
	require.Equal(t, 3, sched.EntryCount())

	err = sched.UpsertSchedule(&types.OntologyDatabase{
		ID: "db-utc", TenantID: 1, SyncEnabled: true, SyncCron: "0 2 * * *", SyncTimezone: "Local",
	})
	require.ErrorIs(t, err, types.ErrOntologyInvalidCron)
	require.Equal(t, 3, sched.EntryCount())

	// 合法热替换保持总数不变。
	require.NoError(t, sched.UpsertSchedule(&types.OntologyDatabase{
		ID: "db-utc", TenantID: 1, SyncEnabled: true, SyncCron: "@daily", SyncTimezone: "Asia/Shanghai",
	}))
	require.Equal(t, 3, sched.EntryCount())

	// 关闭调度自动移除条目。
	require.NoError(t, sched.UpsertSchedule(&types.OntologyDatabase{
		ID: "db-utc", TenantID: 1, SyncEnabled: false, SyncCron: "@daily", SyncTimezone: "Asia/Shanghai",
	}))
	require.Equal(t, 2, sched.EntryCount())

	sched.RemoveSchedule("db-sh")
	require.Equal(t, 1, sched.EntryCount())
}

func TestOntologyScheduler_TriggerDedupErrorAndStateUpdates(t *testing.T) {
	ctx := context.Background()
	fixedNow := time.Date(2026, 12, 20, 13, 5, 42, 0, time.UTC)
	expectedTaskID := "ont-sync:db-1:202612201305"

	dbRepo := newStubOntologyDBRepo(true)
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID:                "db-1",
		TenantID:          10,
		Name:              "orders",
		SyncEnabled:       true,
		SyncCron:          "@hourly",
		SyncTimezone:      "UTC",
		LastScheduleError: "old error",
	}))

	compileSvc := &schedStubCompileService{available: true}
	sched := NewOntologySyncScheduler(dbRepo, compileSvc).(*ontologySyncScheduler)
	sched.nowFn = func() time.Time { return fixedNow }

	// 1. 成功触发：严格使用 incremental 模式、确定性 TaskID，回写时间并清空历史错误。
	initialSpec := buildOntologySyncCronSpec("@hourly", "UTC")
	sched.triggerScheduledCompile("db-1", 10, initialSpec)
	calls := compileSvc.getCalls()
	require.Len(t, calls, 1)
	require.Equal(t, types.OntologyCompileModeIncremental, calls[0].Mode)
	require.Equal(t, expectedTaskID, calls[0].TaskID)
	require.Equal(t, uint64(10), calls[0].TenantID)
	require.Equal(t, "db-1", calls[0].DatabaseID)

	stored, err := dbRepo.GetByID(ctx, 10, "db-1")
	require.NoError(t, err)
	require.NotNil(t, stored.LastScheduledCompileAt)
	require.Equal(t, fixedNow, *stored.LastScheduledCompileAt)
	require.NotNil(t, stored.NextSyncAt)
	require.Equal(t, "", stored.LastScheduleError)

	// 2. 并发去重跳过（ErrOntologyCompileInProgress / asynq.ErrTaskIDConflict）不写入 last_schedule_error。
	for _, dedupErr := range []error{types.ErrOntologyCompileInProgress, asynq.ErrTaskIDConflict} {
		compileSvc.returnErr = dedupErr
		sched.triggerScheduledCompile("db-1", 10, initialSpec)
		stored, err = dbRepo.GetByID(ctx, 10, "db-1")
		require.NoError(t, err)
		require.Equal(t, "", stored.LastScheduleError)
	}

	// 3. 普通错误脱敏写入 last_schedule_error 且不覆盖 last_scheduled_compile_at。
	compileSvc.returnErr = errors.New("connect failed token=enc:v1:secret123456")
	sched.triggerScheduledCompile("db-1", 10, initialSpec)
	stored, err = dbRepo.GetByID(ctx, 10, "db-1")
	require.NoError(t, err)
	require.Contains(t, stored.LastScheduleError, "[REDACTED]")
	require.NotContains(t, stored.LastScheduleError, "secret123456")
	require.Equal(t, fixedNow, *stored.LastScheduledCompileAt)

	// 4. 数据库已禁用或已删除时自动摘除调度条目。
	require.NoError(t, sched.UpsertSchedule(stored))
	require.Equal(t, 1, sched.EntryCount())
	dbRepo.items["db-1"].SyncEnabled = false
	sched.triggerScheduledCompile("db-1", 10, initialSpec)
	require.Zero(t, sched.EntryCount())

	dbRepo.items["db-1"].SyncEnabled = true
	require.NoError(t, sched.UpsertSchedule(dbRepo.items["db-1"]))
	require.Equal(t, 1, sched.EntryCount())
	require.NoError(t, dbRepo.Delete(ctx, 10, "db-1"))
	sched.triggerScheduledCompile("db-1", 10, initialSpec)
	require.Zero(t, sched.EntryCount())
}

func TestOntologyScheduler_MultiInstanceReconcileAndStaleTriggerGuard(t *testing.T) {
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(true)
	compileSvc := &schedStubCompileService{available: true}

	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-1", TenantID: 1, Name: "db1", SyncEnabled: true, SyncCron: "0 2 * * *", SyncTimezone: "UTC",
	}))

	sched := NewOntologySyncScheduler(dbRepo, compileSvc).(*ontologySyncScheduler)
	sched.reconcileInterval = 30 * time.Millisecond
	defer sched.StopWithin(time.Second)

	require.NoError(t, sched.Start(ctx))
	require.Equal(t, 1, sched.EntryCount()) // 内部对账任务不得计入 EntryCount
	require.Equal(t, "CRON_TZ=UTC 0 2 * * *", sched.specs["db-1"])

	// 模拟另一实例修改 db-1 配置并新增 db-2。
	dbRepo.mu.Lock()
	dbRepo.items["db-1"].SyncCron = "0 4 * * *"
	dbRepo.items["db-1"].SyncTimezone = "Asia/Shanghai"
	dbRepo.items["db-2"] = &types.OntologyDatabase{
		ID: "db-2", TenantID: 2, Name: "db2", SyncEnabled: true, SyncCron: "@hourly", SyncTimezone: "UTC",
	}
	dbRepo.mu.Unlock()

	// 陈旧条目触发回调：应拒绝按旧 spec 触发编译，并立即自愈更新本地条目为新 spec。
	sched.triggerScheduledCompile("db-1", 1, "CRON_TZ=UTC 0 2 * * *")
	require.Empty(t, compileSvc.getCalls())
	sched.mu.Lock()
	require.Equal(t, "CRON_TZ=Asia/Shanghai 0 4 * * *", sched.specs["db-1"])
	sched.mu.Unlock()

	// 周期对账应自动同步其他实例新增的 db-2。
	require.Eventually(t, func() bool {
		sched.mu.Lock()
		defer sched.mu.Unlock()
		return len(sched.entries) == 2 && sched.specs["db-2"] == "CRON_TZ=UTC @hourly"
	}, time.Second, 15*time.Millisecond)

	// 模拟另一实例禁用 db-1 并删除 db-2，对账后全部摘除。
	dbRepo.mu.Lock()
	dbRepo.items["db-1"].SyncEnabled = false
	delete(dbRepo.items, "db-2")
	dbRepo.mu.Unlock()

	require.NoError(t, sched.reconcileSchedules(ctx))
	require.Zero(t, sched.EntryCount())
}

type failingUpdateStatusDBRepo struct {
	*stubOntologyDBRepo
	updateStatusErr error
	statusCalls     int
}

func (r *failingUpdateStatusDBRepo) UpdateCompileStatus(ctx context.Context, tenantID uint64, id, status string, lastCompiledAt *time.Time) error {
	r.mu.Lock()
	r.statusCalls++
	err := r.updateStatusErr
	r.mu.Unlock()
	if err != nil {
		return err
	}
	return r.stubOntologyDBRepo.UpdateCompileStatus(ctx, tenantID, id, status, lastCompiledAt)
}

type failingListDBRepo struct {
	*stubOntologyDBRepo
	mu      sync.Mutex
	listErr error
}

func (r *failingListDBRepo) ListScheduledDatabases(ctx context.Context) ([]*types.OntologyDatabase, error) {
	r.mu.Lock()
	err := r.listErr
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return r.stubOntologyDBRepo.ListScheduledDatabases(ctx)
}

func TestOntologyScheduler_StartRecoversAfterInitialDBFailure(t *testing.T) {
	ctx := context.Background()
	baseRepo := newStubOntologyDBRepo(true)
	require.NoError(t, baseRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-1", TenantID: 1, Name: "db1", SyncEnabled: true, SyncCron: "@hourly", SyncTimezone: "UTC",
	}))
	dbRepo := &failingListDBRepo{
		stubOntologyDBRepo: baseRepo,
		listErr:            errors.New("postgres temporarily unavailable"),
	}
	compileSvc := &schedStubCompileService{available: true}

	sched := NewOntologySyncScheduler(dbRepo, compileSvc).(*ontologySyncScheduler)
	sched.reconcileInterval = 30 * time.Millisecond
	defer sched.StopWithin(time.Second)

	err := sched.Start(ctx)
	require.Error(t, err)
	require.Zero(t, sched.EntryCount())

	// 数据库恢复后，无需重启调度器，周期对账必须自动加载并注册任务。
	dbRepo.mu.Lock()
	dbRepo.listErr = nil
	dbRepo.mu.Unlock()

	require.Eventually(t, func() bool {
		return sched.EntryCount() == 1
	}, 2*time.Second, 20*time.Millisecond)
}

func TestOntologyScheduler_DedupRollbackConsistencyAndFailures(t *testing.T) {
	ctx := context.Background()
	lastCompiled := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	t.Run("transient cancel failure heals within synchronous retries", func(t *testing.T) {
		baseRepo := newStubOntologyDBRepo(true)
		dbRepo := &failingUpdateStatusDBRepo{stubOntologyDBRepo: baseRepo}
		require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
			ID: "db-1", TenantID: 42, Name: "analytics",
			CompileStatus: types.OntologyCompileStatusSucceeded, LastCompiledAt: &lastCompiled,
		}))
		catalogRepo := newSchedStubCatalogRepo(baseRepo)
		catalogRepo.updateRunFailLeft = 1
		enqueuer := &schedStubTaskEnqueuer{enqueue: asynq.ErrTaskIDConflict}
		compileSvc := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer).(*ontologyCompileService)
		compileSvc.dedupRollbackRetryDelay = time.Millisecond

		_, err := compileSvc.TriggerCompile(WithOntologyCompileTaskID(ctx, "ont-sync:db-1:202612201305"), 42, "db-1", types.OntologyCompileModeIncremental)
		require.ErrorIs(t, err, asynq.ErrTaskIDConflict)
		require.Equal(t, 2, catalogRepo.updateRunCalls)
		require.Equal(t, 1, dbRepo.statusCalls)

		db, getErr := dbRepo.GetByID(ctx, 42, "db-1")
		require.NoError(t, getErr)
		require.Equal(t, types.OntologyCompileStatusSucceeded, db.CompileStatus)
	})

	t.Run("cancel run failure keeps database pending and recovers after restart once stale", func(t *testing.T) {
		baseRepo := newStubOntologyDBRepo(true)
		dbRepo := &failingUpdateStatusDBRepo{stubOntologyDBRepo: baseRepo}
		require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
			ID: "db-1", TenantID: 42, Name: "analytics",
			SyncEnabled: true, SyncCron: "@hourly", SyncTimezone: "UTC",
			CompileStatus: types.OntologyCompileStatusSucceeded, LastCompiledAt: &lastCompiled,
		}))
		catalogRepo := newSchedStubCatalogRepo(baseRepo)
		catalogRepo.updateRunErr = errors.New("db write timeout")
		enqueuer := &schedStubTaskEnqueuer{enqueue: asynq.ErrTaskIDConflict}
		baseNow := time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC)

		compileSvc1 := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer).(*ontologyCompileService)
		compileSvc1.dedupRollbackRetryDelay = time.Millisecond
		compileSvc1.nowFn = func() time.Time { return baseNow }
		sched1 := NewOntologySyncScheduler(dbRepo, compileSvc1).(*ontologySyncScheduler)

		sched1.triggerScheduledCompile("db-1", 42, "CRON_TZ=UTC @hourly")

		// 取消 run 持续失败时不得恢复库状态，避免库状态与 pending run 分裂。
		require.Zero(t, dbRepo.statusCalls)
		db, err := dbRepo.GetByID(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusPending, db.CompileStatus)
		require.Contains(t, db.LastScheduleError, "rollback deduplicated")
		require.Contains(t, db.LastScheduleError, "db write timeout")

		// 模拟进程重启：丢弃 compileSvc1 / sched1，构造全新实例仅共享持久化仓储。
		catalogRepo.mu.Lock()
		catalogRepo.updateRunErr = nil
		catalogRepo.mu.Unlock()
		enqueuer.mu.Lock()
		enqueuer.enqueue = nil
		enqueuer.mu.Unlock()

		compileSvc2 := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer).(*ontologyCompileService)
		compileSvc2.nowFn = func() time.Time { return baseNow.Add(5 * time.Minute) }
		compileSvc2.SetTaskInspector(&stubOntologyTaskInspector{})
		sched2 := NewOntologySyncScheduler(dbRepo, compileSvc2).(*ontologySyncScheduler)

		// 1. 未超过 TTL（5m < 10m）不得误取消正常排队中的 pending run。
		require.NoError(t, sched2.reconcileSchedules(ctx))
		db, err = dbRepo.GetByID(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusPending, db.CompileStatus)

		// 2. 超过 TTL（11m > 10m）后，全新实例基于数据库状态自动恢复并允许后续编译入队。
		compileSvc2.nowFn = func() time.Time { return baseNow.Add(11 * time.Minute) }
		require.NoError(t, sched2.reconcileSchedules(ctx))

		db, err = dbRepo.GetByID(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusSucceeded, db.CompileStatus)
		require.Equal(t, 1, dbRepo.statusCalls)

		newRun, err := compileSvc2.TriggerCompile(ctx, 42, "db-1", types.OntologyCompileModeIncremental)
		require.NoError(t, err)
		require.NotNil(t, newRun)
	})

	t.Run("active sibling run prevents restoring database status", func(t *testing.T) {
		baseRepo := newStubOntologyDBRepo(true)
		dbRepo := &failingUpdateStatusDBRepo{stubOntologyDBRepo: baseRepo}
		require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
			ID: "db-1", TenantID: 42, Name: "analytics",
			CompileStatus: types.OntologyCompileStatusSucceeded, LastCompiledAt: &lastCompiled,
		}))
		catalogRepo := newSchedStubCatalogRepo(baseRepo)
		catalogRepo.activeRun = &types.OntologyCompilationRun{ID: "run-other", Status: types.OntologyCompileStatusRunning}
		enqueuer := &schedStubTaskEnqueuer{enqueue: asynq.ErrTaskIDConflict}
		compileSvc := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer)

		_, err := compileSvc.TriggerCompile(WithOntologyCompileTaskID(ctx, "ont-sync:db-1:202612201305"), 42, "db-1", types.OntologyCompileModeIncremental)
		require.ErrorIs(t, err, asynq.ErrTaskIDConflict)
		require.Zero(t, dbRepo.statusCalls)
	})

	t.Run("restore database status failure surfaces error and recovers immediately after restart", func(t *testing.T) {
		baseRepo := newStubOntologyDBRepo(true)
		dbRepo := &failingUpdateStatusDBRepo{
			stubOntologyDBRepo: baseRepo,
			updateStatusErr:    errors.New("restore status failed"),
		}
		require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
			ID: "db-1", TenantID: 42, Name: "analytics",
			SyncEnabled: true, SyncCron: "@hourly", SyncTimezone: "UTC",
			CompileStatus: types.OntologyCompileStatusSucceeded, LastCompiledAt: &lastCompiled,
		}))
		catalogRepo := newSchedStubCatalogRepo(baseRepo)
		enqueuer := &schedStubTaskEnqueuer{enqueue: asynq.ErrTaskIDConflict}
		baseNow := time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC)

		compileSvc1 := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer).(*ontologyCompileService)
		compileSvc1.dedupRollbackRetryDelay = time.Millisecond
		compileSvc1.nowFn = func() time.Time { return baseNow }
		sched1 := NewOntologySyncScheduler(dbRepo, compileSvc1).(*ontologySyncScheduler)

		sched1.triggerScheduledCompile("db-1", 42, "CRON_TZ=UTC @hourly")

		require.Equal(t, 1, catalogRepo.updateRunCalls)
		require.Equal(t, 3, dbRepo.statusCalls)
		db, err := dbRepo.GetByID(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Contains(t, db.LastScheduleError, "restore status failed")

		// 模拟进程重启并恢复 DB 写入：run 已是 canceled，全新实例无需等待 TTL 立即恢复孤儿 pending 库状态。
		dbRepo.mu.Lock()
		dbRepo.updateStatusErr = nil
		dbRepo.mu.Unlock()
		enqueuer.mu.Lock()
		enqueuer.enqueue = nil
		enqueuer.mu.Unlock()

		compileSvc2 := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer).(*ontologyCompileService)
		compileSvc2.nowFn = func() time.Time { return baseNow.Add(5 * time.Second) }

		newRun, err := compileSvc2.TriggerCompile(ctx, 42, "db-1", types.OntologyCompileModeIncremental)
		require.NoError(t, err)
		require.NotNil(t, newRun)
		require.Equal(t, 1, catalogRepo.updateRunCalls)
		require.Equal(t, 4, dbRepo.statusCalls)
	})
}

func TestOntologyScheduler_CompileServiceTaskIDConflictRollback(t *testing.T) {
	ctx := context.Background()
	lastCompiled := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	dbRepo := newStubOntologyDBRepo(true)
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID:             "db-1",
		TenantID:       42,
		Name:           "analytics",
		CompileStatus:  types.OntologyCompileStatusSucceeded,
		LastCompiledAt: &lastCompiled,
	}))
	catalogRepo := newSchedStubCatalogRepo(dbRepo)
	enqueuer := &schedStubTaskEnqueuer{enqueue: asynq.ErrTaskIDConflict}
	compileSvc := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer)

	taskID := "ont-sync:db-1:202612201305"
	_, err := compileSvc.TriggerCompile(WithOntologyCompileTaskID(ctx, taskID), 42, "db-1", types.OntologyCompileModeIncremental)
	require.ErrorIs(t, err, asynq.ErrTaskIDConflict)

	// 多余 run 标记为 canceled，数据库不得被误标为 failed，应恢复为 succeeded。
	catalogRepo.mu.Lock()
	require.Len(t, catalogRepo.runs, 1)
	for _, run := range catalogRepo.runs {
		require.Equal(t, types.OntologyCompileStatusCanceled, run.Status)
		require.Contains(t, run.ErrorMessage, "deduplicated")
	}
	catalogRepo.mu.Unlock()

	db, getErr := dbRepo.GetByID(ctx, 42, "db-1")
	require.NoError(t, getErr)
	require.Equal(t, types.OntologyCompileStatusSucceeded, db.CompileStatus)

	// 确认 asynq.TaskID 选项已透传给 enqueuer。
	require.Len(t, enqueuer.opts, 1)
	hasTaskID := false
	for _, opt := range enqueuer.opts[0] {
		if opt.Type() == asynq.TaskIDOpt && opt.Value() == taskID {
			hasTaskID = true
		}
	}
	require.True(t, hasTaskID, "expected asynq.TaskID(%q) option to be passed", taskID)
}

type stubOntologyTaskInspector struct {
	mu         sync.Mutex
	liveRuns   map[string]bool
	err        error
	calls      int
	lastRunID  string
	lastTaskID string
}

func (i *stubOntologyTaskInspector) HasLiveOntologyCompileTask(_ context.Context, runID, taskID string) (bool, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.calls++
	i.lastRunID = runID
	i.lastTaskID = taskID
	if i.err != nil {
		return false, i.err
	}
	return i.liveRuns[runID], nil
}

// atomicSchedStubCatalogRepo 模拟 PostgreSQL ont_databases FOR UPDATE 事务锁，
// 使 TryStart / Claim / Cancel / RestoreOrphaned 彼此严格互斥。
type atomicSchedStubCatalogRepo struct {
	*schedStubCatalogRepo
}

func newAtomicSchedStubCatalogRepo(dbRepo *stubOntologyDBRepo) *atomicSchedStubCatalogRepo {
	return &atomicSchedStubCatalogRepo{schedStubCatalogRepo: newSchedStubCatalogRepo(dbRepo)}
}

func (r *atomicSchedStubCatalogRepo) ClaimPendingCompilationRun(
	_ context.Context,
	tenantID uint64,
	databaseID, runID string,
	startedAt time.Time,
) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dbRepo.mu.Lock()
	defer r.dbRepo.mu.Unlock()

	db, ok := r.dbRepo.items[databaseID]
	if !ok || db.TenantID != tenantID {
		return false, types.ErrOntologyDatabaseNotFound
	}
	run := r.runs[runID]
	if run == nil || run.TenantID != tenantID || run.DatabaseID != databaseID ||
		run.Status != types.OntologyCompileStatusPending || run.StartedAt != nil {
		return false, nil
	}
	if startedAt.IsZero() {
		startedAt = time.Now().UTC()
	}
	run.Status = types.OntologyCompileStatusRunning
	run.Stage = types.OntologyCompileStageIngest
	run.Progress = 0
	run.ErrorMessage = ""
	run.StartedAt = &startedAt
	run.FinishedAt = nil
	run.UpdatedAt = startedAt
	db.CompileStatus = types.OntologyCompileStatusRunning
	db.UpdatedAt = startedAt
	return true, nil
}

func (r *atomicSchedStubCatalogRepo) CancelPendingCompilationRun(
	_ context.Context,
	tenantID uint64,
	databaseID, runID, reason string,
) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dbRepo.mu.Lock()
	defer r.dbRepo.mu.Unlock()

	db, ok := r.dbRepo.items[databaseID]
	if !ok || db.TenantID != tenantID {
		return false, types.ErrOntologyDatabaseNotFound
	}
	now := time.Now().UTC()
	canceled := false
	if run := r.runs[runID]; run != nil && run.TenantID == tenantID && run.DatabaseID == databaseID &&
		run.Status == types.OntologyCompileStatusPending && run.StartedAt == nil {
		run.Status = types.OntologyCompileStatusCanceled
		run.ErrorMessage = reason
		run.FinishedAt = &now
		run.UpdatedAt = now
		canceled = true
	}

	activeCount := 0
	for _, item := range r.runs {
		if item.TenantID == tenantID && item.DatabaseID == databaseID &&
			(item.Status == types.OntologyCompileStatusPending || item.Status == types.OntologyCompileStatusRunning) {
			activeCount++
		}
	}
	if activeCount == 0 && db.CompileStatus == types.OntologyCompileStatusPending {
		if db.LastCompiledAt != nil {
			db.CompileStatus = types.OntologyCompileStatusSucceeded
		} else {
			db.CompileStatus = types.OntologyCompileStatusIdle
		}
		db.UpdatedAt = now
	}
	return canceled, nil
}

func (r *atomicSchedStubCatalogRepo) RestoreOrphanedPendingDatabaseStatus(
	_ context.Context,
	tenantID uint64,
	databaseID string,
) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dbRepo.mu.Lock()
	defer r.dbRepo.mu.Unlock()

	db, ok := r.dbRepo.items[databaseID]
	if !ok || db.TenantID != tenantID || db.CompileStatus != types.OntologyCompileStatusPending {
		return false, nil
	}
	for _, item := range r.runs {
		if item.TenantID == tenantID && item.DatabaseID == databaseID &&
			(item.Status == types.OntologyCompileStatusPending || item.Status == types.OntologyCompileStatusRunning) {
			return false, nil
		}
	}
	if db.LastCompiledAt != nil {
		db.CompileStatus = types.OntologyCompileStatusSucceeded
	} else {
		db.CompileStatus = types.OntologyCompileStatusIdle
	}
	db.UpdatedAt = time.Now().UTC()
	return true, nil
}

func makeOntologyCompileTask(t *testing.T, tenantID uint64, dbID, runID string) *asynq.Task {
	t.Helper()
	body, err := json.Marshal(types.OntologyCompilePayload{
		TenantID:   tenantID,
		DatabaseID: dbID,
		RunID:      runID,
		Mode:       types.OntologyCompileModeIncremental,
	})
	require.NoError(t, err)
	return asynq.NewTask(types.TypeOntologyCompile, body)
}

func TestOntologyCompile_StalePendingRecoveryQueueLiveness(t *testing.T) {
	ctx := context.Background()
	baseNow := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	lastCompiled := baseNow.Add(-24 * time.Hour)

	setup := func(t *testing.T) (*stubOntologyDBRepo, *atomicSchedStubCatalogRepo, *schedStubTaskEnqueuer, *ontologyCompileService) {
		t.Helper()
		dbRepo := newStubOntologyDBRepo(true)
		require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
			ID: "db-1", TenantID: 42, Name: "analytics",
			CompileStatus: types.OntologyCompileStatusPending, LastCompiledAt: &lastCompiled,
		}))
		catalogRepo := newAtomicSchedStubCatalogRepo(dbRepo)
		catalogRepo.runs["run-1"] = &types.OntologyCompilationRun{
			ID: "run-1", TenantID: 42, DatabaseID: "db-1",
			Mode: types.OntologyCompileModeIncremental, Status: types.OntologyCompileStatusPending,
			CreatedAt: baseNow, UpdatedAt: baseNow,
		}
		enqueuer := &schedStubTaskEnqueuer{}
		svc := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer).(*ontologyCompileService)
		svc.nowFn = func() time.Time { return baseNow.Add(20 * time.Minute) }
		return dbRepo, catalogRepo, enqueuer, svc
	}

	t.Run("live queued task older than TTL is not canceled", func(t *testing.T) {
		dbRepo, catalogRepo, _, svc := setup(t)
		inspector := &stubOntologyTaskInspector{liveRuns: map[string]bool{"run-1": true}}
		svc.SetTaskInspector(inspector)

		svc.recoverStalePendingCompilation(ctx, 42, "db-1")

		require.Equal(t, 1, inspector.calls)
		run, err := catalogRepo.GetCompilationRunByID(ctx, 42, "run-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusPending, run.Status)
		db, err := dbRepo.GetByID(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusPending, db.CompileStatus)
	})

	t.Run("missing inspector or backend error defers recovery fail-closed", func(t *testing.T) {
		// 1. 未装配探针。
		dbRepo1, catalogRepo1, _, svc1 := setup(t)
		svc1.recoverStalePendingCompilation(ctx, 42, "db-1")

		run1, err := catalogRepo1.GetCompilationRunByID(ctx, 42, "run-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusPending, run1.Status)
		db1, err := dbRepo1.GetByID(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusPending, db1.CompileStatus)

		// 2. 探针返回后端错误。
		dbRepo2, catalogRepo2, _, svc2 := setup(t)
		inspector := &stubOntologyTaskInspector{err: errors.New("redis timeout")}
		svc2.SetTaskInspector(inspector)
		svc2.recoverStalePendingCompilation(ctx, 42, "db-1")

		require.Equal(t, 1, inspector.calls)
		run2, err := catalogRepo2.GetCompilationRunByID(ctx, 42, "run-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusPending, run2.Status)
		db2, err := dbRepo2.GetByID(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusPending, db2.CompileStatus)
	})

	t.Run("missing task older than TTL recovers and allows next trigger", func(t *testing.T) {
		dbRepo, catalogRepo, enqueuer, svc := setup(t)
		inspector := &stubOntologyTaskInspector{liveRuns: map[string]bool{}}
		svc.SetTaskInspector(inspector)

		svc.recoverStalePendingCompilation(ctx, 42, "db-1")

		require.Equal(t, 1, inspector.calls)
		run, err := catalogRepo.GetCompilationRunByID(ctx, 42, "run-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusCanceled, run.Status)
		db, err := dbRepo.GetByID(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusSucceeded, db.CompileStatus)

		newRun, err := svc.TriggerCompile(ctx, 42, "db-1", types.OntologyCompileModeIncremental)
		require.NoError(t, err)
		require.NotNil(t, newRun)
		require.Len(t, enqueuer.tasks, 1)
	})

	t.Run("persists task_id internally for direct lookup and strips it from public DTOs", func(t *testing.T) {
		dbRepo := newStubOntologyDBRepo(true)
		require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
			ID: "db-1", TenantID: 42, Name: "analytics",
			CompileStatus: types.OntologyCompileStatusSucceeded, LastCompiledAt: &lastCompiled,
		}))
		catalogRepo := newAtomicSchedStubCatalogRepo(dbRepo)
		enqueuer := &schedStubTaskEnqueuer{}
		svc := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer).(*ontologyCompileService)
		svc.nowFn = func() time.Time { return baseNow }
		inspector := &stubOntologyTaskInspector{liveRuns: map[string]bool{}}
		svc.SetTaskInspector(inspector)

		// 1. 手动触发生成确定性 ont-run:<runID> 并写入内部 Stats，但返回值不得暴露。
		manualRun, err := svc.TriggerCompile(ctx, 42, "db-1", types.OntologyCompileModeIncremental)
		require.NoError(t, err)
		require.NotContains(t, manualRun.Stats, ontologyCompileStatsTaskIDKey)

		expectedManualTaskID := "ont-run:" + manualRun.ID
		storedManual, err := catalogRepo.GetCompilationRunByID(ctx, 42, manualRun.ID)
		require.NoError(t, err)
		require.Equal(t, expectedManualTaskID, extractOntologyCompileTaskID(storedManual))

		// 确认入队选项携带相同 TaskID。
		require.Len(t, enqueuer.opts, 1)
		var enqueuedTaskID string
		for _, opt := range enqueuer.opts[0] {
			if opt.Type() == asynq.TaskIDOpt {
				enqueuedTaskID, _ = opt.Value().(string)
			}
		}
		require.Equal(t, expectedManualTaskID, enqueuedTaskID)

		// 超过 TTL 恢复时将精确 taskID 传给探针（O(1) 直查）。
		inspector.liveRuns[manualRun.ID] = true
		svc.nowFn = func() time.Time { return baseNow.Add(20 * time.Minute) }
		svc.recoverStalePendingCompilation(ctx, 42, "db-1")
		require.Equal(t, manualRun.ID, inspector.lastRunID)
		require.Equal(t, expectedManualTaskID, inspector.lastTaskID)

		// 2. 定时触发沿用 context 指定的 ont-sync:... TaskID。
		inspector.liveRuns[manualRun.ID] = false
		svc.recoverStalePendingCompilation(ctx, 42, "db-1")
		schedTaskID := "ont-sync:db-1:202612201520"
		schedRun, err := svc.TriggerCompile(WithOntologyCompileTaskID(ctx, schedTaskID), 42, "db-1", types.OntologyCompileModeIncremental)
		require.NoError(t, err)
		require.NotContains(t, schedRun.Stats, ontologyCompileStatsTaskIDKey)

		inspector.liveRuns[schedRun.ID] = true
		svc.nowFn = func() time.Time { return baseNow.Add(40 * time.Minute) }
		svc.recoverStalePendingCompilation(ctx, 42, "db-1")
		require.Equal(t, schedRun.ID, inspector.lastRunID)
		require.Equal(t, schedTaskID, inspector.lastTaskID)

		// 确认 GetCompileStatus 也不暴露内部 _asynq_task_id。
		statusDTO, err := svc.GetCompileStatus(ctx, 42, "db-1")
		require.NoError(t, err)
		if statusDTO.LatestRun != nil {
			require.NotContains(t, statusDTO.LatestRun.Stats, ontologyCompileStatsTaskIDKey)
		}

		// 3. 历史无 task_id 记录恢复时传空串以触发原子快照路径。
		delete(catalogRepo.runs, schedRun.ID)
		catalogRepo.runs["legacy-run"] = &types.OntologyCompilationRun{
			ID: "legacy-run", TenantID: 42, DatabaseID: "db-1",
			Mode: types.OntologyCompileModeIncremental, Status: types.OntologyCompileStatusPending,
			CreatedAt: baseNow, UpdatedAt: baseNow,
		}
		svc.recoverStalePendingCompilation(ctx, 42, "db-1")
		require.Equal(t, "legacy-run", inspector.lastRunID)
		require.Equal(t, "", inspector.lastTaskID)
	})
}

func TestOntologyCompile_WorkerVsRecoveryRace(t *testing.T) {
	ctx := context.Background()
	baseNow := time.Date(2026, 12, 20, 16, 0, 0, 0, time.UTC)
	lastCompiled := baseNow.Add(-24 * time.Hour)

	setup := func(t *testing.T) (*stubOntologyDBRepo, *atomicSchedStubCatalogRepo, *ontologyCompileService, *asynq.Task) {
		t.Helper()
		dbRepo := newStubOntologyDBRepo(true)
		require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
			ID: "db-1", TenantID: 42, Name: "analytics",
			CompileStatus: types.OntologyCompileStatusPending, LastCompiledAt: &lastCompiled,
		}))
		catalogRepo := newAtomicSchedStubCatalogRepo(dbRepo)
		catalogRepo.runs["run-1"] = &types.OntologyCompilationRun{
			ID: "run-1", TenantID: 42, DatabaseID: "db-1",
			Mode: types.OntologyCompileModeIncremental, Status: types.OntologyCompileStatusPending,
			CreatedAt: baseNow, UpdatedAt: baseNow,
		}
		svc := NewOntologyCompileService(dbRepo, catalogRepo, &schedStubTaskEnqueuer{}).(*ontologyCompileService)
		svc.nowFn = func() time.Time { return baseNow.Add(20 * time.Minute) }
		svc.SetTaskInspector(&stubOntologyTaskInspector{liveRuns: map[string]bool{}})
		return dbRepo, catalogRepo, svc, makeOntologyCompileTask(t, 42, "db-1", "run-1")
	}

	t.Run("recovery cancels first and late worker does not resurrect run", func(t *testing.T) {
		dbRepo, catalogRepo, svc, task := setup(t)
		var pipelineCalls atomic.Int32
		svc.SetPipeline(func(context.Context, interfaces.OntologyCompileRequest, interfaces.OntologyCompileProgressReporter) (types.JSONMap, error) {
			pipelineCalls.Add(1)
			return types.JSONMap{"ok": true}, nil
		})

		svc.recoverStalePendingCompilation(ctx, 42, "db-1")
		require.NoError(t, svc.Handle(ctx, task))

		require.Equal(t, int32(0), pipelineCalls.Load())
		run, err := catalogRepo.GetCompilationRunByID(ctx, 42, "run-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusCanceled, run.Status)
		db, err := dbRepo.GetByID(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusSucceeded, db.CompileStatus)
	})

	t.Run("worker claims first and recovery does not cancel running execution", func(t *testing.T) {
		dbRepo, catalogRepo, svc, task := setup(t)
		entered := make(chan struct{})
		release := make(chan struct{})
		var pipelineCalls atomic.Int32
		svc.SetPipeline(func(context.Context, interfaces.OntologyCompileRequest, interfaces.OntologyCompileProgressReporter) (types.JSONMap, error) {
			pipelineCalls.Add(1)
			close(entered)
			<-release
			return types.JSONMap{"ok": true}, nil
		})

		workerDone := make(chan error, 1)
		go func() {
			workerDone <- svc.Handle(ctx, task)
		}()

		<-entered
		svc.recoverStalePendingCompilation(ctx, 42, "db-1")
		canceled, err := catalogRepo.CancelPendingCompilationRun(ctx, 42, "db-1", "run-1", "late cancel")
		require.NoError(t, err)
		require.False(t, canceled)

		runDuring, err := catalogRepo.GetCompilationRunByID(ctx, 42, "run-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusRunning, runDuring.Status)
		dbDuring, err := dbRepo.GetByID(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusRunning, dbDuring.CompileStatus)

		close(release)
		require.NoError(t, <-workerDone)
		require.Equal(t, int32(1), pipelineCalls.Load())

		runAfter, err := catalogRepo.GetCompilationRunByID(ctx, 42, "run-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusSucceeded, runAfter.Status)
		dbAfter, err := dbRepo.GetByID(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyCompileStatusSucceeded, dbAfter.CompileStatus)
	})

	t.Run("concurrent worker and recovery satisfy strict mutual exclusion", func(t *testing.T) {
		for round := 0; round < 30; round++ {
			dbRepo, catalogRepo, svc, task := setup(t)
			var pipelineCalls atomic.Int32
			svc.SetPipeline(func(context.Context, interfaces.OntologyCompileRequest, interfaces.OntologyCompileProgressReporter) (types.JSONMap, error) {
				pipelineCalls.Add(1)
				return types.JSONMap{"round": round}, nil
			})

			start := make(chan struct{})
			var wg sync.WaitGroup
			var handleErr error
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				handleErr = svc.Handle(ctx, task)
			}()
			go func() {
				defer wg.Done()
				<-start
				svc.recoverStalePendingCompilation(ctx, 42, "db-1")
			}()
			close(start)
			wg.Wait()

			require.NoError(t, handleErr)
			calls := pipelineCalls.Load()
			run, err := catalogRepo.GetCompilationRunByID(ctx, 42, "run-1")
			require.NoError(t, err)
			db, err := dbRepo.GetByID(ctx, 42, "db-1")
			require.NoError(t, err)

			switch calls {
			case 0:
				require.Equal(t, types.OntologyCompileStatusCanceled, run.Status)
				require.Equal(t, types.OntologyCompileStatusSucceeded, db.CompileStatus)
			case 1:
				require.Equal(t, types.OntologyCompileStatusSucceeded, run.Status)
				require.Equal(t, types.OntologyCompileStatusSucceeded, db.CompileStatus)
			default:
				t.Fatalf("round %d: pipeline executed %d times", round, calls)
			}
		}
	})
}

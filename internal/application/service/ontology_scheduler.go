package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/runtime"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/robfig/cron/v3"
)

const defaultOntologyScheduleReconcileInterval = time.Minute

var ontologySchedulerCronParser = cron.NewParser(
	cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
)

type ontologySyncScheduler struct {
	cron              *cron.Cron
	dbRepo            interfaces.OntologyDatabaseRepository
	compileSvc        interfaces.OntologyCompileService
	nowFn             func() time.Time
	reconcileInterval time.Duration

	mu               sync.Mutex
	entries          map[string]cron.EntryID
	specs            map[string]string
	reconcileEntryID cron.EntryID
	started          bool
}

// buildOntologySyncCronSpec 将用户 Cron 表达式与时区规范化为稳定的 CRON_TZ 规格串，用于跨实例比对与触发期一致性校验。
func buildOntologySyncCronSpec(cronExpr, timezone string) string {
	normalizedExpr := strings.Join(strings.Fields(cronExpr), " ")
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		tz = "UTC"
	}
	return fmt.Sprintf("CRON_TZ=%s %s", tz, normalizedExpr)
}

// NewOntologySyncScheduler 创建基于 Cron 的外部业务数据源定时增量编译调度器。
// 多实例同步通过周期对账 reconcileSchedules 与触发期 spec 一致性校验保证；
// 并发去重由固定墙钟 Cron、确定性 asynq.TaskID（ont-sync:<db_id>:<YYYYMMDDHHMM>）与数据库行锁 TryStartCompilationRun 共同保证。
// 在非 PostgreSQL（Lite）环境下安全降级为 no-op。
func NewOntologySyncScheduler(
	dbRepo interfaces.OntologyDatabaseRepository,
	compileSvc interfaces.OntologyCompileService,
) interfaces.OntologySyncScheduler {
	return &ontologySyncScheduler{
		cron: cron.New(
			cron.WithParser(ontologySchedulerCronParser),
			cron.WithLocation(time.UTC),
			cron.WithChain(cron.Recover(cron.DefaultLogger)),
		),
		dbRepo:            dbRepo,
		compileSvc:        compileSvc,
		nowFn:             func() time.Time { return time.Now().UTC() },
		reconcileInterval: defaultOntologyScheduleReconcileInterval,
		entries:           make(map[string]cron.EntryID),
		specs:             make(map[string]string),
	}
}

func (s *ontologySyncScheduler) IsAvailable() bool {
	return s != nil &&
		s.dbRepo != nil && s.dbRepo.IsAvailable() &&
		s.compileSvc != nil && s.compileSvc.IsAvailable()
}

// Start 从数据库加载全部已启用定时同步的数据源，注册周期对账任务以同步其他实例的调度变更，并启动 Cron 调度器。
// Lite 模式下安全 no-op 返回 nil。
func (s *ontologySyncScheduler) Start(ctx context.Context) error {
	if !s.IsAvailable() {
		return nil
	}
	// 首次对账失败时不提前退出，必须继续注册周期对账并启动调度器，以便数据库恢复后自动重试生效。
	initialErr := s.reconcileSchedules(ctx)

	s.mu.Lock()
	if s.reconcileEntryID == 0 {
		interval := s.reconcileInterval
		if interval <= 0 {
			interval = defaultOntologyScheduleReconcileInterval
		}
		reconcileJob := cron.NewChain(
			cron.SkipIfStillRunning(cron.DefaultLogger),
			cron.Recover(cron.DefaultLogger),
		).Then(cron.FuncJob(func() {
			rCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := s.reconcileSchedules(rCtx); err != nil {
				logger.Warnf(rCtx, "[OntologySyncScheduler] periodic schedule reconcile failed: %s",
					redactOntologySecrets(err.Error()))
			}
		}))
		s.reconcileEntryID = s.cron.Schedule(cron.Every(interval), reconcileJob)
	}
	alreadyStarted := s.started
	s.started = true
	entryCount := len(s.entries)
	s.mu.Unlock()

	if !alreadyStarted {
		s.cron.Start()
	}
	logger.Infof(ctx, "[OntologySyncScheduler] started with %d cron entries", entryCount)
	return initialErr
}

// reconcileSchedules 将本地 Cron 注册表与数据库中的已启用调度配置对账收敛，
// 确保其他实例新增、修改、禁用或删除的调度无需重启即可同步生效，并驱动数据库级过期 pending 自愈。
func (s *ontologySyncScheduler) reconcileSchedules(ctx context.Context) error {
	if !s.IsAvailable() {
		return nil
	}
	databases, err := s.dbRepo.ListScheduledDatabases(ctx)
	if err != nil {
		return fmt.Errorf("load scheduled ontology databases: %w", err)
	}

	if recoverer, ok := s.compileSvc.(interface {
		recoverStalePendingCompilation(context.Context, uint64, string)
	}); ok {
		for _, db := range databases {
			if db != nil && db.TenantID > 0 && strings.TrimSpace(db.ID) != "" {
				recoverer.recoverStalePendingCompilation(ctx, db.TenantID, db.ID)
			}
		}
	}

	desired := make(map[string]*types.OntologyDatabase, len(databases))
	for _, db := range databases {
		if db == nil {
			continue
		}
		dbID := strings.TrimSpace(db.ID)
		if dbID == "" || !db.SyncEnabled || strings.TrimSpace(db.SyncCron) == "" {
			continue
		}
		desired[dbID] = db
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// 移除远端已删除或已禁用的本地条目。
	for dbID, entryID := range s.entries {
		if _, ok := desired[dbID]; !ok {
			s.cron.Remove(entryID)
			delete(s.entries, dbID)
			delete(s.specs, dbID)
		}
	}

	// 注册新增条目或热替换 spec 已变更的条目。
	for dbID, db := range desired {
		nextSpec := buildOntologySyncCronSpec(db.SyncCron, db.SyncTimezone)
		if curSpec, exists := s.specs[dbID]; exists && curSpec == nextSpec {
			continue
		}
		if _, err := types.ValidateOntologySyncCron(db.SyncCron, db.SyncTimezone); err != nil {
			logger.Warnf(ctx, "[OntologySyncScheduler] skipped invalid schedule for db=%s cron=%q tz=%q: %v",
				dbID, db.SyncCron, db.SyncTimezone, err)
			// 远端配置已损坏时移除旧条目，避免继续按过时配置触发。
			if existingID, ok := s.entries[dbID]; ok {
				s.cron.Remove(existingID)
				delete(s.entries, dbID)
				delete(s.specs, dbID)
			}
			continue
		}
		if existingID, ok := s.entries[dbID]; ok {
			s.cron.Remove(existingID)
			delete(s.entries, dbID)
			delete(s.specs, dbID)
		}
		if err := s.addEntryLocked(db); err != nil {
			logger.Warnf(ctx, "[OntologySyncScheduler] failed to register schedule for db=%s cron=%q tz=%q: %v",
				dbID, db.SyncCron, db.SyncTimezone, err)
		}
	}
	return nil
}

// Stop 优雅停止调度器并等待在途回调退出。
func (s *ontologySyncScheduler) Stop() {
	s.StopWithin(0)
}

// StopWithin 在指定超时内等待调度器在途回调退出；timeout <= 0 时无限等待。
func (s *ontologySyncScheduler) StopWithin(timeout time.Duration) {
	if s == nil || s.cron == nil {
		return
	}
	if runtime.WaitFor(s.cron.Stop().Done(), timeout) {
		return
	}
	logger.Warnf(context.Background(),
		"[OntologySyncScheduler] in-flight schedule trigger still running after %s; continuing shutdown", timeout)
}

// UpsertSchedule 线程安全地注册或热更新指定数据源的定时增量编译任务。
// 若配置启用且校验失败，会保留既有运行中的调度条目不被破坏。
func (s *ontologySyncScheduler) UpsertSchedule(db *types.OntologyDatabase) error {
	if !s.IsAvailable() || db == nil {
		return nil
	}
	dbID := strings.TrimSpace(db.ID)
	if dbID == "" {
		return nil
	}
	cronExpr := strings.TrimSpace(db.SyncCron)
	tz := strings.TrimSpace(db.SyncTimezone)
	if tz == "" {
		tz = "UTC"
	}

	if !db.SyncEnabled || cronExpr == "" {
		s.RemoveSchedule(dbID)
		return nil
	}

	// 先完成校验，避免用非法新配置覆盖掉原有正常运行的条目。
	if _, err := types.ValidateOntologySyncCron(cronExpr, tz); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if existingID, ok := s.entries[dbID]; ok {
		s.cron.Remove(existingID)
		delete(s.entries, dbID)
		delete(s.specs, dbID)
	}
	return s.addEntryLocked(db)
}

// RemoveSchedule 线程安全地移除指定数据源的定时调度条目。
func (s *ontologySyncScheduler) RemoveSchedule(databaseID string) {
	if s == nil || s.cron == nil {
		return
	}
	dbID := strings.TrimSpace(databaseID)
	if dbID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existingID, ok := s.entries[dbID]; ok {
		s.cron.Remove(existingID)
		delete(s.entries, dbID)
		delete(s.specs, dbID)
	}
}

// EntryCount 返回当前已注册的业务数据源 Cron 条目数（不含内部周期对账任务）。
func (s *ontologySyncScheduler) EntryCount() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

func (s *ontologySyncScheduler) addEntryLocked(db *types.OntologyDatabase) error {
	dbID := strings.TrimSpace(db.ID)
	tenantID := db.TenantID
	if _, err := types.ValidateOntologySyncCron(db.SyncCron, db.SyncTimezone); err != nil {
		return err
	}

	spec := buildOntologySyncCronSpec(db.SyncCron, db.SyncTimezone)
	entryID, err := s.cron.AddFunc(spec, func() {
		s.triggerScheduledCompile(dbID, tenantID, spec)
	})
	if err != nil {
		return fmt.Errorf("register ontology sync cron %q for db=%s: %w", spec, dbID, err)
	}
	s.entries[dbID] = entryID
	s.specs[dbID] = spec
	return nil
}

func (s *ontologySyncScheduler) currentTime() time.Time {
	if s.nowFn != nil {
		return s.nowFn().UTC()
	}
	return time.Now().UTC()
}

// triggerScheduledCompile 执行单次定时增量编译投递：
// 1. 校验最新 DB 配置与 expectedSpec 一致，拦截其他实例改写 Cron 后旧条目在旧时刻的误触发并自愈本地条目；
// 2. 严格触发 incremental 模式，使用分钟级确定性 TaskID 与 DB 行锁双层去重。
func (s *ontologySyncScheduler) triggerScheduledCompile(databaseID string, tenantID uint64, expectedSpec string) {
	if !s.IsAvailable() {
		return
	}
	ctx := context.Background()
	db, err := s.dbRepo.GetByID(ctx, tenantID, databaseID)
	if err != nil {
		if errors.Is(err, types.ErrOntologyDatabaseNotFound) {
			logger.Infof(ctx, "[OntologySyncScheduler] database %s removed, dropping schedule entry", databaseID)
			s.RemoveSchedule(databaseID)
			return
		}
		logger.Warnf(ctx, "[OntologySyncScheduler] failed to load database %s before trigger: %s",
			databaseID, redactOntologySecrets(err.Error()))
		return
	}
	if db == nil || !db.SyncEnabled || strings.TrimSpace(db.SyncCron) == "" {
		logger.Infof(ctx, "[OntologySyncScheduler] schedule disabled for db=%s, dropping entry", databaseID)
		s.RemoveSchedule(databaseID)
		return
	}

	actualSpec := buildOntologySyncCronSpec(db.SyncCron, db.SyncTimezone)
	if expectedSpec != "" && actualSpec != expectedSpec {
		logger.Infof(ctx, "[OntologySyncScheduler] stale schedule detected for db=%s expected=%q actual=%q; resyncing without trigger",
			db.ID, expectedSpec, actualSpec)
		if syncErr := s.UpsertSchedule(db); syncErr != nil {
			logger.Warnf(ctx, "[OntologySyncScheduler] failed to resync stale schedule for db=%s: %v", db.ID, syncErr)
			s.RemoveSchedule(db.ID)
		}
		return
	}

	now := s.currentTime()
	var nextSyncPtr *time.Time
	if nextRun, validErr := types.ValidateOntologySyncCron(db.SyncCron, db.SyncTimezone); validErr == nil {
		nextSyncPtr = &nextRun
	}

	// 第 1 层去重：确定性分钟级 TaskID；第 2 层去重：TriggerCompile 内部数据库行锁原子 TryStartCompilationRun。
	taskID := fmt.Sprintf("ont-sync:%s:%s", db.ID, now.Truncate(time.Minute).Format("200601021504"))
	triggerCtx := WithOntologyCompileTaskID(ctx, taskID)

	_, err = s.compileSvc.TriggerCompile(triggerCtx, db.TenantID, db.ID, types.OntologyCompileModeIncremental)
	if err != nil {
		if errors.Is(err, types.ErrOntologyCompileInProgress) || errors.Is(err, asynq.ErrTaskIDConflict) {
			logger.Infof(ctx, "[OntologySyncScheduler] skipped duplicate/active incremental compile for db=%s taskID=%s",
				db.ID, taskID)
			return
		}
		errMsg := truncateOntologyCompileError(redactOntologySecrets(err.Error()))
		logger.Warnf(ctx, "[OntologySyncScheduler] failed to trigger incremental compile for db=%s: %s",
			db.ID, errMsg)
		if stateErr := s.dbRepo.UpdateScheduleState(ctx, db.TenantID, db.ID, nextSyncPtr, nil, errMsg); stateErr != nil {
			logger.Warnf(ctx, "[OntologySyncScheduler] failed to record schedule error for db=%s: %s",
				db.ID, redactOntologySecrets(stateErr.Error()))
		}
		return
	}

	if stateErr := s.dbRepo.UpdateScheduleState(ctx, db.TenantID, db.ID, nextSyncPtr, &now, ""); stateErr != nil {
		logger.Warnf(ctx, "[OntologySyncScheduler] failed to update schedule state for db=%s: %s",
			db.ID, redactOntologySecrets(stateErr.Error()))
	}
	logger.Infof(ctx, "[OntologySyncScheduler] enqueued incremental compile for db=%s taskID=%s", db.ID, taskID)
}

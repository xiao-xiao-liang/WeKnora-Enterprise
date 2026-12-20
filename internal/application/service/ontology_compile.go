package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology/compiler"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

const (
	defaultOntologyCompileTimeout     = 30 * time.Minute
	ontologyCompileStatusWriteTimeout = 10 * time.Second
	defaultDedupRollbackAttempts      = 3
	defaultDedupRollbackRetryDelay    = 100 * time.Millisecond
	defaultStalePendingCompileTTL     = 10 * time.Minute
	defaultRecentCompilationRunsLimit = 10
	defaultOntologyBrowsePageSize     = 50
	maxOntologyBrowsePageSize         = 200
	maxOntologyCompileErrorLen        = 4096
	ontologyCompileStatsTaskIDKey     = "_asynq_task_id"
)

func extractOntologyCompileTaskID(run *types.OntologyCompilationRun) string {
	if run == nil || run.Stats == nil {
		return ""
	}
	raw, ok := run.Stats[ontologyCompileStatsTaskIDKey].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(raw)
}

func stripInternalCompilationRunStats(run *types.OntologyCompilationRun) *types.OntologyCompilationRun {
	if run == nil {
		return nil
	}
	cp := cloneCompilationRun(run)
	delete(cp.Stats, ontologyCompileStatsTaskIDKey)
	return cp
}

// ErrOntologyCompilerNotConfigured 表示尚未装配实际的离线编译管线（Stage 1~3）。
var ErrOntologyCompilerNotConfigured = errors.New("ontology compiler pipeline is not configured")

type ontologyCompileTaskIDKey struct{}

// WithOntologyCompileTaskID 在 context 中附带确定性 Asynq TaskID，用于定时调度多实例去重。
func WithOntologyCompileTaskID(ctx context.Context, taskID string) context.Context {
	trimmed := strings.TrimSpace(taskID)
	if trimmed == "" {
		return ctx
	}
	return context.WithValue(ctx, ontologyCompileTaskIDKey{}, trimmed)
}

func ontologyCompileTaskIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	val, _ := ctx.Value(ontologyCompileTaskIDKey{}).(string)
	return strings.TrimSpace(val)
}

var ontologyCompileStageOrder = map[string]int{
	types.OntologyCompileStageIngest:     1,
	types.OntologyCompileStagePerTable:   2,
	types.OntologyCompileStageCrossTable: 3,
}

type atomicPendingRunCanceler interface {
	CancelPendingCompilationRun(ctx context.Context, tenantID uint64, databaseID, runID, reason string) (bool, error)
}

type atomicPendingRunClaimer interface {
	ClaimPendingCompilationRun(ctx context.Context, tenantID uint64, databaseID, runID string, startedAt time.Time) (bool, error)
}

type atomicOrphanedPendingRestorer interface {
	RestoreOrphanedPendingDatabaseStatus(ctx context.Context, tenantID uint64, databaseID string) (bool, error)
}

type dedupRollbackAttemptState struct {
	run         *types.OntologyCompilationRun
	runCanceled bool
}

type ontologyCompileService struct {
	dbRepo      interfaces.OntologyDatabaseRepository
	catalogRepo interfaces.OntologyCatalogRepository
	enqueuer    interfaces.TaskEnqueuer

	semanticMu   sync.RWMutex
	semanticRepo interfaces.OntologySemanticRepository

	pipelineMu sync.RWMutex
	pipeline   interfaces.OntologyCompilePipeline

	taskInspectorMu sync.RWMutex
	taskInspector   interfaces.OntologyCompileTaskInspector

	dedupRollbackAttempts   int
	dedupRollbackRetryDelay time.Duration
	stalePendingTTL         time.Duration
	nowFn                   func() time.Time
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
		dbRepo:                  dbRepo,
		catalogRepo:             catalogRepo,
		enqueuer:                enqueuer,
		pipeline:                pipeline,
		dedupRollbackAttempts:   defaultDedupRollbackAttempts,
		dedupRollbackRetryDelay: defaultDedupRollbackRetryDelay,
		stalePendingTTL:         defaultStalePendingCompileTTL,
		nowFn:                   func() time.Time { return time.Now().UTC() },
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

func (s *ontologyCompileService) SetSemanticRepository(repo interfaces.OntologySemanticRepository) {
	s.semanticMu.Lock()
	defer s.semanticMu.Unlock()
	s.semanticRepo = repo
}

func (s *ontologyCompileService) getSemanticRepository() interfaces.OntologySemanticRepository {
	s.semanticMu.RLock()
	defer s.semanticMu.RUnlock()
	return s.semanticRepo
}

// SetTaskInspector 注入队列存活探针，用于在恢复过期 pending 编译记录前确认队列中已无存活任务。
func (s *ontologyCompileService) SetTaskInspector(inspector interfaces.OntologyCompileTaskInspector) {
	s.taskInspectorMu.Lock()
	defer s.taskInspectorMu.Unlock()
	s.taskInspector = inspector
}

func (s *ontologyCompileService) getTaskInspector() interfaces.OntologyCompileTaskInspector {
	s.taskInspectorMu.RLock()
	defer s.taskInspectorMu.RUnlock()
	return s.taskInspector
}

// BuildOntologyCompilePipeline 装配连接器与三阶段编译管线（Stage 1~3），供服务 DI 与异步任务执行器调用。
func BuildOntologyCompilePipeline(
	dbSvc interfaces.OntologyDatabaseService,
	catalogRepo interfaces.OntologyCatalogRepository,
	semanticRepo interfaces.OntologySemanticRepository,
	vecStore vector.Store,
	modelSvc interfaces.ModelService,
) interfaces.OntologyCompilePipeline {
	return func(
		ctx context.Context,
		req interfaces.OntologyCompileRequest,
		reporter interfaces.OntologyCompileProgressReporter,
	) (types.JSONMap, error) {
		if dbSvc == nil || !dbSvc.IsAvailable() || catalogRepo == nil || !catalogRepo.IsAvailable() ||
			semanticRepo == nil || !semanticRepo.IsAvailable() {
			return nil, types.ErrOntologyUnavailable
		}
		if req.Database == nil || strings.TrimSpace(req.Database.ID) == "" {
			return nil, types.ErrOntologyDatabaseNotFound
		}
		conn, err := dbSvc.OpenConnector(ctx, req.TenantID, req.Database.ID)
		if err != nil {
			return nil, err
		}
		defer func() {
			_ = conn.Close()
		}()

		return compiler.CompileDatabase(ctx, conn, req.Database, req.Mode, reporter, compiler.CompileDeps{
			CatalogRepo:     catalogRepo,
			SemanticRepo:    semanticRepo,
			VectorStore:     vecStore,
			ChatLoader:      modelSvc,
			EmbeddingLoader: modelSvc,
			RerankLoader:    modelSvc,
		})
	}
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

	// 尝试编译前从数据库自愈遗留的过期 pending run 或孤儿 pending 库状态（跨进程重启安全，无内存队列）。
	s.recoverStalePendingCompilation(ctx, tenantID, dbID)

	now := s.currentTime()
	runID := uuid.NewString()
	taskID := ontologyCompileTaskIDFromContext(ctx)
	if taskID == "" {
		taskID = "ont-run:" + runID
	}
	run := &types.OntologyCompilationRun{
		ID:         runID,
		TenantID:   tenantID,
		DatabaseID: dbID,
		Mode:       normalizedMode,
		Status:     types.OntologyCompileStatusPending,
		Stage:      "",
		Progress:   0,
		Stats: types.JSONMap{
			ontologyCompileStatsTaskIDKey: taskID,
		},
		CreatedAt: now,
		UpdatedAt: now,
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
	enqueueOpts := []asynq.Option{
		asynq.Queue(types.QueueOntology),
		asynq.MaxRetry(0),
		asynq.Timeout(defaultOntologyCompileTimeout),
		asynq.TaskID(taskID),
	}
	if _, err := s.enqueuer.Enqueue(task, enqueueOpts...); err != nil {
		if errors.Is(err, asynq.ErrTaskIDConflict) {
			if rbErr := s.rollbackDedupEnqueueConflict(ctx, run); rbErr != nil {
				// 回滚失败时故意不包装 asynq.ErrTaskIDConflict，确保调度器记录 last_schedule_error 暴露状态风险。
				return nil, fmt.Errorf("rollback deduplicated ontology compile run %s failed (original conflict: %v): %w", run.ID, err, rbErr)
			}
			return nil, fmt.Errorf("enqueue ontology compile task: %w", err)
		}
		s.rollbackEnqueueFailure(ctx, run, err.Error())
		return nil, fmt.Errorf("enqueue ontology compile task: %w", err)
	}

	return stripInternalCompilationRunStats(run), nil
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
	} else {
		sanitized := make([]*types.OntologyCompilationRun, 0, len(runs))
		for _, item := range runs {
			sanitized = append(sanitized, stripInternalCompilationRunStats(item))
		}
		runs = sanitized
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

func (s *ontologyCompileService) GetCatalog(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	query *interfaces.OntologyCatalogQuery,
) (*interfaces.OntologyCatalogDTO, error) {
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

	schemas, err := s.catalogRepo.ListSchemas(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	tables, err := s.catalogRepo.ListTables(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	cols, err := s.catalogRepo.ListColumnsByDatabase(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}

	schemaFilter := ""
	searchFilter := ""
	certifiedFilter := ""
	page, pageSize := 1, defaultOntologyBrowsePageSize
	if query != nil {
		schemaFilter = strings.ToLower(strings.TrimSpace(query.Schema))
		searchFilter = strings.ToLower(strings.TrimSpace(query.Search))
		var filterErr error
		certifiedFilter, filterErr = normalizeOntologyCertifiedFilter(query.Certified)
		if filterErr != nil {
			return nil, filterErr
		}
		page, pageSize = normalizeOntologyBrowsePage(query.Page, query.PageSize)
	}

	schemaByID := make(map[string]*types.OntologySchema, len(schemas))
	for _, sc := range schemas {
		if sc != nil {
			schemaByID[sc.ID] = sc
		}
	}

	colsByTable := make(map[string][]*types.OntologyColumn, len(tables))
	for _, col := range cols {
		if col == nil {
			continue
		}
		colsByTable[col.TableID] = append(colsByTable[col.TableID], col)
	}

	filteredTables := make([]*types.OntologyTable, 0, len(tables))
	matchingSchemaSet := make(map[string]struct{})
	for _, tbl := range tables {
		if tbl == nil {
			continue
		}
		sc := schemaByID[tbl.SchemaID]
		schemaName := ""
		if sc != nil {
			schemaName = sc.Name
		}
		if schemaFilter != "" && strings.ToLower(strings.TrimSpace(schemaName)) != schemaFilter {
			continue
		}
		if certifiedFilter == "certified" && !tbl.DescriptionCertified {
			continue
		}
		if certifiedFilter == "draft" && tbl.DescriptionCertified {
			continue
		}
		if searchFilter != "" && !tableMatchesSearch(schemaName, tbl, colsByTable[tbl.ID], searchFilter) {
			continue
		}
		filteredTables = append(filteredTables, tbl)
		if tbl.SchemaID != "" {
			matchingSchemaSet[tbl.SchemaID] = struct{}{}
		}
	}

	sort.Slice(filteredTables, func(i, j int) bool {
		si := ""
		if sObj := schemaByID[filteredTables[i].SchemaID]; sObj != nil {
			si = sObj.Name
		}
		sj := ""
		if sObj := schemaByID[filteredTables[j].SchemaID]; sObj != nil {
			sj = sObj.Name
		}
		if si != sj {
			return si < sj
		}
		return filteredTables[i].Name < filteredTables[j].Name
	})

	totalTables := len(filteredTables)
	pagedTables := sliceOntologyPage(filteredTables, page, pageSize)

	tablesBySchemaID := make(map[string][]interfaces.OntologyCatalogTableDTO)
	for _, tbl := range pagedTables {
		sc := schemaByID[tbl.SchemaID]
		schemaName := ""
		if sc != nil {
			schemaName = sc.Name
		}
		tCols := colsByTable[tbl.ID]
		if tCols == nil {
			tCols = []*types.OntologyColumn{}
		}
		pks := append([]string(nil), tbl.PK...)
		if pks == nil {
			pks = []string{}
		}
		tablesBySchemaID[tbl.SchemaID] = append(tablesBySchemaID[tbl.SchemaID], interfaces.OntologyCatalogTableDTO{
			ID:                   tbl.ID,
			SchemaID:             tbl.SchemaID,
			SchemaName:           schemaName,
			Name:                 tbl.Name,
			TableType:            tbl.TableType,
			PK:                   pks,
			IsJunctionTable:      tbl.IsJunctionTable,
			RowCountEst:          tbl.RowCountEst,
			Description:          tbl.Description,
			DescriptionCertified: tbl.DescriptionCertified,
			Columns:              tCols,
		})
	}

	totalSchemas := 0
	schemaDTOs := make([]interfaces.OntologyCatalogSchemaDTO, 0, len(schemas))
	for _, sc := range schemas {
		if sc == nil {
			continue
		}
		if schemaFilter != "" && strings.ToLower(strings.TrimSpace(sc.Name)) != schemaFilter {
			continue
		}
		if certifiedFilter != "" {
			if _, ok := matchingSchemaSet[sc.ID]; !ok {
				continue
			}
		} else if searchFilter != "" {
			if _, ok := matchingSchemaSet[sc.ID]; !ok && !strings.Contains(strings.ToLower(sc.Name), searchFilter) {
				continue
			}
		}
		totalSchemas++
		tblDTOs := tablesBySchemaID[sc.ID]
		if len(tblDTOs) == 0 {
			if searchFilter != "" || certifiedFilter != "" || len(filteredTables) > 0 {
				continue
			}
			tblDTOs = []interfaces.OntologyCatalogTableDTO{}
		}
		schemaDTOs = append(schemaDTOs, interfaces.OntologyCatalogSchemaDTO{
			ID:          sc.ID,
			Name:        sc.Name,
			Description: sc.Description,
			TableCount:  len(tblDTOs),
			Tables:      tblDTOs,
		})
	}

	return &interfaces.OntologyCatalogDTO{
		DatabaseID:   db.ID,
		TotalSchemas: totalSchemas,
		TotalTables:  totalTables,
		Page:         page,
		PageSize:     pageSize,
		Schemas:      schemaDTOs,
	}, nil
}

func (s *ontologyCompileService) GetTerms(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	query *interfaces.OntologyTermsQuery,
) (*interfaces.OntologyTermsDTO, error) {
	semRepo := s.getSemanticRepository()
	if !s.IsAvailable() || semRepo == nil || !semRepo.IsAvailable() {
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

	schemas, err := s.catalogRepo.ListSchemas(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	tables, err := s.catalogRepo.ListTables(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	cols, err := s.catalogRepo.ListColumnsByDatabase(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	terms, err := semRepo.ListTerms(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	tableTerms, err := semRepo.ListTableTerms(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	colAttrs, err := semRepo.ListColumnAttributes(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	families, err := semRepo.ListTermFamilies(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	semanticFKs, err := semRepo.ListSemanticFKs(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	sqlAttrs, err := semRepo.ListSQLAttributes(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}

	schemaByID := make(map[string]*types.OntologySchema, len(schemas))
	for _, sc := range schemas {
		if sc != nil {
			schemaByID[sc.ID] = sc
		}
	}
	tableByID := make(map[string]*types.OntologyTable, len(tables))
	for _, tbl := range tables {
		if tbl != nil {
			tableByID[tbl.ID] = tbl
		}
	}
	colByID := make(map[string]*types.OntologyColumn, len(cols))
	for _, col := range cols {
		if col != nil {
			colByID[col.ID] = col
		}
	}

	tablesByTerm := make(map[string][]interfaces.OntologyTermTableRefDTO)
	for _, tt := range tableTerms {
		if tt == nil {
			continue
		}
		tbl := tableByID[tt.TableID]
		if tbl == nil {
			continue
		}
		schemaName := ""
		if sc := schemaByID[tbl.SchemaID]; sc != nil {
			schemaName = sc.Name
		}
		tablesByTerm[tt.TermID] = append(tablesByTerm[tt.TermID], interfaces.OntologyTermTableRefDTO{
			TableID:         tbl.ID,
			SchemaName:      schemaName,
			TableName:       tbl.Name,
			IsJunctionTable: tbl.IsJunctionTable,
		})
	}

	attrsByTerm := make(map[string][]interfaces.OntologyColumnAttributeDTO)
	for _, attr := range colAttrs {
		if attr == nil {
			continue
		}
		col := colByID[attr.ColumnID]
		tableID, schemaName, tableName, colName, dataType := "", "", "", "", ""
		if col != nil {
			colName = col.Name
			dataType = col.DataType
			tableID = col.TableID
			if tbl := tableByID[col.TableID]; tbl != nil {
				tableName = tbl.Name
				if sc := schemaByID[tbl.SchemaID]; sc != nil {
					schemaName = sc.Name
				}
			}
		}
		attrsByTerm[attr.TermID] = append(attrsByTerm[attr.TermID], interfaces.OntologyColumnAttributeDTO{
			ID:          attr.ID,
			TermID:      attr.TermID,
			ColumnID:    attr.ColumnID,
			TableID:     tableID,
			SchemaName:  schemaName,
			TableName:   tableName,
			ColumnName:  colName,
			DataType:    dataType,
			Name:        attr.Name,
			Description: attr.Description,
			Certified:   attr.Certified,
		})
	}

	termNameByID := make(map[string]string, len(terms))
	for _, term := range terms {
		if term != nil {
			termNameByID[term.ID] = term.Name
		}
	}
	sqlAttrsByTerm := make(map[string][]interfaces.OntologySQLAttributeDTO)
	for _, sa := range sqlAttrs {
		if sa == nil {
			continue
		}
		sqlAttrsByTerm[sa.TermID] = append(sqlAttrsByTerm[sa.TermID], toSQLAttributeDTO(sa, termNameByID[sa.TermID]))
	}

	searchFilter := ""
	certifiedFilter := ""
	page, pageSize := 1, defaultOntologyBrowsePageSize
	if query != nil {
		searchFilter = strings.ToLower(strings.TrimSpace(query.Search))
		var filterErr error
		certifiedFilter, filterErr = normalizeOntologyCertifiedFilter(query.Certified)
		if filterErr != nil {
			return nil, filterErr
		}
		page, pageSize = normalizeOntologyBrowsePage(query.Page, query.PageSize)
	}

	filteredTerms := make([]*types.OntologyTerm, 0, len(terms))
	for _, term := range terms {
		if term == nil {
			continue
		}
		if certifiedFilter == "certified" && !term.Certified {
			continue
		}
		if certifiedFilter == "draft" && term.Certified {
			continue
		}
		if searchFilter != "" && !termMatchesSearch(term, attrsByTerm[term.ID], sqlAttrsByTerm[term.ID], searchFilter) {
			continue
		}
		filteredTerms = append(filteredTerms, term)
	}

	totalTerms := len(filteredTerms)
	pagedTerms := sliceOntologyPage(filteredTerms, page, pageSize)

	termDTOs := make([]interfaces.OntologyTermDetailDTO, 0, len(pagedTerms))
	for _, term := range pagedTerms {
		syns := append([]string(nil), term.Synonyms...)
		if syns == nil {
			syns = []string{}
		}
		tRefs := tablesByTerm[term.ID]
		if tRefs == nil {
			tRefs = []interfaces.OntologyTermTableRefDTO{}
		}
		tAttrs := attrsByTerm[term.ID]
		if tAttrs == nil {
			tAttrs = []interfaces.OntologyColumnAttributeDTO{}
		}
		tSQLAttrs := sqlAttrsByTerm[term.ID]
		if tSQLAttrs == nil {
			tSQLAttrs = []interfaces.OntologySQLAttributeDTO{}
		}
		termDTOs = append(termDTOs, interfaces.OntologyTermDetailDTO{
			ID:               term.ID,
			Name:             term.Name,
			DisplayName:      term.DisplayName,
			Description:      term.Description,
			Synonyms:         syns,
			GenerationStatus: term.GenerationStatus,
			Certified:        term.Certified,
			Tables:           tRefs,
			Attributes:       tAttrs,
			SQLAttributes:    tSQLAttrs,
		})
	}

	if families == nil {
		families = []*types.OntologyTermFamily{}
	}

	resolveColTuple := func(colID string) (schemaName, tableName, colName string) {
		col := colByID[colID]
		if col == nil {
			return "", "", ""
		}
		colName = col.Name
		if tbl := tableByID[col.TableID]; tbl != nil {
			tableName = tbl.Name
			if sc := schemaByID[tbl.SchemaID]; sc != nil {
				schemaName = sc.Name
			}
		}
		return schemaName, tableName, colName
	}

	fkDTOs := make([]interfaces.OntologySemanticFKDTO, 0, len(semanticFKs))
	for _, fk := range semanticFKs {
		if fk == nil {
			continue
		}
		srcSchema, srcTable, srcCol := resolveColTuple(fk.SourceColumnID)
		tgtSchema, tgtTable, tgtCol := resolveColTuple(fk.TargetColumnID)
		fkDTOs = append(fkDTOs, interfaces.OntologySemanticFKDTO{
			ID:             fk.ID,
			SourceColumnID: fk.SourceColumnID,
			SourceSchema:   srcSchema,
			SourceTable:    srcTable,
			SourceColumn:   srcCol,
			TargetColumnID: fk.TargetColumnID,
			TargetSchema:   tgtSchema,
			TargetTable:    tgtTable,
			TargetColumn:   tgtCol,
			SourceType:     fk.SourceType,
			IsDataBacked:   fk.IsDataBacked,
			IsDefaultJoin:  fk.IsDefaultJoin,
			Certified:      fk.Certified,
			IsRejected:     fk.IsRejected,
		})
	}

	return &interfaces.OntologyTermsDTO{
		DatabaseID:   db.ID,
		TotalTerms:   totalTerms,
		Page:         page,
		PageSize:     pageSize,
		Terms:        termDTOs,
		TermFamilies: families,
		SemanticFKs:  fkDTOs,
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
	if run.Status != types.OntologyCompileStatusPending {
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
	claimed, err := s.claimPendingCompilationRun(ctx, payload.TenantID, payload.DatabaseID, run, startedAt)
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
	if !claimed {
		logger.Infof(ctx, "[OntologyCompile] skipped run=%s for db=%s because it is no longer pending", run.ID, payload.DatabaseID)
		return nil
	}
	delete(run.Stats, ontologyCompileStatsTaskIDKey)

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
		plainPassword, _ := openOntologyPassword(db)
		safeErr := sanitizeOntologyError(execErr, db.ConnectionCiphertext, plainPassword)
		s.finalizeFailure(ctx, run, safeErr)
		return safeErr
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

func (s *ontologyCompileService) currentTime() time.Time {
	if s.nowFn != nil {
		return s.nowFn().UTC()
	}
	return time.Now().UTC()
}

// rollbackDedupEnqueueConflict 处理多实例同分钟投递导致的 asynq.ErrTaskIDConflict：
// 1. 优先调用数据库单事务原子 CancelPendingCompilationRun（同步重试默认 3 次），杜绝部分成功分裂；
// 2. 不支持原子取消的仓储回退为幂等两步取消+恢复（取消失败绝不恢复库状态）；
// 3. 全部重试失败仍返回错误触发告警，后续由数据库级 recoverStalePendingCompilation 在本进程或重启后自愈。
func (s *ontologyCompileService) rollbackDedupEnqueueConflict(ctx context.Context, run *types.OntologyCompilationRun) error {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ontologyCompileStatusWriteTimeout)
	defer cancel()

	finishedAt := s.currentTime()
	run.Status = types.OntologyCompileStatusCanceled
	run.ErrorMessage = "deduplicated: task already enqueued by another instance"
	run.FinishedAt = &finishedAt
	run.UpdatedAt = finishedAt

	entry := &dedupRollbackAttemptState{run: cloneCompilationRun(run)}
	attempts := s.dedupRollbackAttempts
	if attempts <= 0 {
		attempts = 1
	}
	delay := s.dedupRollbackRetryDelay

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 && delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-writeCtx.Done():
				timer.Stop()
				if lastErr == nil {
					lastErr = writeCtx.Err()
				}
				return lastErr
			case <-timer.C:
			}
		}
		if err := s.rollbackDedupEnqueueConflictOnce(writeCtx, entry); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	return lastErr
}

func (s *ontologyCompileService) rollbackDedupEnqueueConflictOnce(ctx context.Context, entry *dedupRollbackAttemptState) error {
	if entry == nil || entry.run == nil {
		return nil
	}
	run := entry.run
	if canceler, ok := s.catalogRepo.(atomicPendingRunCanceler); ok {
		if _, err := canceler.CancelPendingCompilationRun(ctx, run.TenantID, run.DatabaseID, run.ID, run.ErrorMessage); err != nil {
			logger.Warnf(ctx, "[OntologyCompile] atomic cancel of deduplicated run %s failed: %s", run.ID, redactOntologySecrets(err.Error()))
			return fmt.Errorf("cancel deduplicated run: %w", err)
		}
		entry.runCanceled = true
		return nil
	}

	if !entry.runCanceled {
		if err := s.catalogRepo.UpdateCompilationRun(ctx, run); err != nil {
			logger.Warnf(ctx, "[OntologyCompile] failed to mark deduplicated run %s as canceled: %s", run.ID, redactOntologySecrets(err.Error()))
			return fmt.Errorf("cancel deduplicated run: %w", err)
		}
		entry.runCanceled = true
	}

	activeRun, err := s.catalogRepo.GetActiveCompilationRun(ctx, run.TenantID, run.DatabaseID)
	if err != nil {
		logger.Warnf(ctx, "[OntologyCompile] failed to check active compilation runs for db=%s after deduplication: %s", run.DatabaseID, redactOntologySecrets(err.Error()))
		return fmt.Errorf("check active compilation runs: %w", err)
	}
	if activeRun != nil {
		return nil
	}

	db, err := s.dbRepo.GetByID(ctx, run.TenantID, run.DatabaseID)
	if err != nil {
		logger.Warnf(ctx, "[OntologyCompile] failed to load database %s after task deduplication: %s", run.DatabaseID, redactOntologySecrets(err.Error()))
		return fmt.Errorf("reload database status: %w", err)
	}
	if db == nil || db.CompileStatus != types.OntologyCompileStatusPending {
		return nil
	}
	restoreStatus := types.OntologyCompileStatusIdle
	if db.LastCompiledAt != nil {
		restoreStatus = types.OntologyCompileStatusSucceeded
	}
	if err := s.dbRepo.UpdateCompileStatus(ctx, run.TenantID, run.DatabaseID, restoreStatus, nil); err != nil {
		logger.Warnf(ctx, "[OntologyCompile] failed to restore database %s compile status after deduplication: %s", run.DatabaseID, redactOntologySecrets(err.Error()))
		return fmt.Errorf("restore database status: %w", err)
	}
	return nil
}

// claimPendingCompilationRun 原子认领未启动的 pending 编译记录并转换为 running。
// 优先通过数据库行锁事务与恢复取消互斥，避免 Worker 复活已被取消的运行记录。
func (s *ontologyCompileService) claimPendingCompilationRun(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	run *types.OntologyCompilationRun,
	startedAt time.Time,
) (bool, error) {
	if claimer, ok := s.catalogRepo.(atomicPendingRunClaimer); ok {
		claimed, err := claimer.ClaimPendingCompilationRun(ctx, tenantID, databaseID, run.ID, startedAt)
		if err != nil || !claimed {
			return false, err
		}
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
		return true, nil
	}

	latest, err := s.catalogRepo.GetCompilationRunByID(ctx, tenantID, run.ID)
	if err != nil {
		return false, err
	}
	if latest == nil || latest.DatabaseID != databaseID || latest.Status != types.OntologyCompileStatusPending || latest.StartedAt != nil {
		return false, nil
	}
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
		return false, err
	}
	if err := s.dbRepo.UpdateCompileStatus(ctx, tenantID, databaseID, types.OntologyCompileStatusRunning, nil); err != nil {
		s.finalizeFailure(ctx, run, err)
		return false, err
	}
	return true, nil
}

// recoverStalePendingCompilation 基于数据库持久化状态与队列存活探针安全恢复遗留 pending 编译：
// 1. 若数据库已无任何活跃 run（pending/running），无需等待 TTL、无需队列检测，立即恢复孤儿 pending 库状态；
// 2. 若存在过期未启动的 pending run（started_at IS NULL && updated_at <= staleBefore），
//    必须先经 OntologyCompileTaskInspector 确认队列中已无对应存活任务（fail-closed：探针缺失或报错一律延后）；
// 3. 确认队列无存活任务后，定向调用原子 CancelPendingCompilationRun 与 Worker 认领互斥取消。
func (s *ontologyCompileService) recoverStalePendingCompilation(ctx context.Context, tenantID uint64, databaseID string) {
	if !s.IsAvailable() || tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return
	}
	ttl := s.stalePendingTTL
	if ttl <= 0 {
		ttl = defaultStalePendingCompileTTL
	}
	now := s.currentTime()
	staleBefore := now.Add(-ttl)

	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ontologyCompileStatusWriteTimeout)
	defer cancel()

	activeRun, err := s.catalogRepo.GetActiveCompilationRun(writeCtx, tenantID, databaseID)
	if err != nil {
		logger.Warnf(writeCtx, "[OntologyCompile] failed to query active run during stale recovery for db=%s: %s", databaseID, redactOntologySecrets(err.Error()))
		return
	}

	// 分支 A：已无任何活跃 run，仅恢复孤儿 pending 库状态。
	if activeRun == nil {
		if restorer, ok := s.catalogRepo.(atomicOrphanedPendingRestorer); ok {
			restored, err := restorer.RestoreOrphanedPendingDatabaseStatus(writeCtx, tenantID, databaseID)
			if err != nil {
				logger.Warnf(writeCtx, "[OntologyCompile] orphaned pending recovery failed for db=%s: %s", databaseID, redactOntologySecrets(err.Error()))
				return
			}
			if restored {
				logger.Infof(writeCtx, "[OntologyCompile] recovered orphaned pending database status for db=%s", databaseID)
			}
			return
		}
		db, err := s.dbRepo.GetByID(writeCtx, tenantID, databaseID)
		if err != nil || db == nil || db.CompileStatus != types.OntologyCompileStatusPending {
			return
		}
		restoreStatus := types.OntologyCompileStatusIdle
		if db.LastCompiledAt != nil {
			restoreStatus = types.OntologyCompileStatusSucceeded
		}
		if err := s.dbRepo.UpdateCompileStatus(writeCtx, tenantID, databaseID, restoreStatus, nil); err != nil {
			logger.Warnf(writeCtx, "[OntologyCompile] failed to restore orphaned pending status for db=%s: %s", databaseID, redactOntologySecrets(err.Error()))
			return
		}
		logger.Infof(writeCtx, "[OntologyCompile] recovered orphaned pending database status for db=%s -> %s", databaseID, restoreStatus)
		return
	}

	// 分支 B：存在活跃 run，仅处理超过 TTL 且尚未启动的 pending run。
	if activeRun.Status != types.OntologyCompileStatusPending || activeRun.StartedAt != nil || activeRun.UpdatedAt.IsZero() || activeRun.UpdatedAt.After(staleBefore) {
		return
	}

	// 队列存活判定（fail-closed）：探针不可用、后端错误或任务仍在队列中时，一律跳过不取消。
	inspector := s.getTaskInspector()
	if inspector == nil {
		logger.Debugf(writeCtx, "[OntologyCompile] skip stale pending recovery for db=%s run=%s: task inspector unavailable", databaseID, activeRun.ID)
		return
	}
	taskID := extractOntologyCompileTaskID(activeRun)
	live, err := inspector.HasLiveOntologyCompileTask(writeCtx, activeRun.ID, taskID)
	if err != nil {
		logger.Warnf(writeCtx, "[OntologyCompile] queue liveness probe failed for db=%s run=%s, deferring recovery: %s", databaseID, activeRun.ID, redactOntologySecrets(err.Error()))
		return
	}
	if live {
		logger.Debugf(writeCtx, "[OntologyCompile] keep stale-looking pending run=%s for db=%s because task is still live in queue", activeRun.ID, databaseID)
		return
	}

	if canceler, ok := s.catalogRepo.(atomicPendingRunCanceler); ok {
		canceled, err := canceler.CancelPendingCompilationRun(writeCtx, tenantID, databaseID, activeRun.ID, "recovered stale pending compilation run")
		if err != nil {
			logger.Warnf(writeCtx, "[OntologyCompile] atomic stale pending cancel failed for db=%s run=%s: %s", databaseID, activeRun.ID, redactOntologySecrets(err.Error()))
			return
		}
		if canceled {
			logger.Infof(writeCtx, "[OntologyCompile] recovered stale pending compilation run=%s for db=%s", activeRun.ID, databaseID)
		}
		return
	}

	latest, err := s.catalogRepo.GetCompilationRunByID(writeCtx, tenantID, activeRun.ID)
	if err != nil || latest == nil || latest.DatabaseID != databaseID || latest.Status != types.OntologyCompileStatusPending || latest.StartedAt != nil {
		return
	}
	latest.Status = types.OntologyCompileStatusCanceled
	latest.ErrorMessage = "recovered stale pending compilation run"
	latest.FinishedAt = &now
	latest.UpdatedAt = now
	if err := s.catalogRepo.UpdateCompilationRun(writeCtx, latest); err != nil {
		logger.Warnf(writeCtx, "[OntologyCompile] failed to cancel stale pending run %s for db=%s: %s", latest.ID, databaseID, redactOntologySecrets(err.Error()))
		return
	}
	activeAfter, err := s.catalogRepo.GetActiveCompilationRun(writeCtx, tenantID, databaseID)
	if err != nil || activeAfter != nil {
		return
	}
	db, err := s.dbRepo.GetByID(writeCtx, tenantID, databaseID)
	if err != nil || db == nil || db.CompileStatus != types.OntologyCompileStatusPending {
		return
	}
	restoreStatus := types.OntologyCompileStatusIdle
	if db.LastCompiledAt != nil {
		restoreStatus = types.OntologyCompileStatusSucceeded
	}
	if err := s.dbRepo.UpdateCompileStatus(writeCtx, tenantID, databaseID, restoreStatus, nil); err != nil {
		logger.Warnf(writeCtx, "[OntologyCompile] failed to restore orphaned pending status for db=%s: %s", databaseID, redactOntologySecrets(err.Error()))
		return
	}
	logger.Infof(writeCtx, "[OntologyCompile] recovered stale pending compilation run=%s for db=%s -> %s", latest.ID, databaseID, restoreStatus)
}

func (s *ontologyCompileService) failRunBestEffort(ctx context.Context, run *types.OntologyCompilationRun, errMsg string) {
	finishedAt := time.Now().UTC()
	run.Status = types.OntologyCompileStatusFailed
	run.ErrorMessage = truncateOntologyCompileError(redactOntologySecrets(errMsg))
	run.FinishedAt = &finishedAt
	run.UpdatedAt = finishedAt
	if err := s.catalogRepo.UpdateCompilationRun(ctx, run); err != nil {
		logger.Warnf(ctx, "[OntologyCompile] failed to mark compilation run %s as failed: %s", run.ID, redactOntologySecrets(err.Error()))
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

func normalizeOntologyBrowsePage(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = defaultOntologyBrowsePageSize
	}
	if pageSize > maxOntologyBrowsePageSize {
		pageSize = maxOntologyBrowsePageSize
	}
	return page, pageSize
}

func sliceOntologyPage[T any](items []T, page, pageSize int) []T {
	start := (page - 1) * pageSize
	if start >= len(items) || start < 0 {
		return []T{}
	}
	end := min(start+pageSize, len(items))
	return items[start:end]
}

func tableMatchesSearch(schemaName string, tbl *types.OntologyTable, cols []*types.OntologyColumn, queryLower string) bool {
	if strings.Contains(strings.ToLower(schemaName), queryLower) ||
		strings.Contains(strings.ToLower(tbl.Name), queryLower) ||
		strings.Contains(strings.ToLower(tbl.Description), queryLower) {
		return true
	}
	for _, col := range cols {
		if col == nil {
			continue
		}
		if strings.Contains(strings.ToLower(col.Name), queryLower) ||
			strings.Contains(strings.ToLower(col.Description), queryLower) {
			return true
		}
	}
	return false
}

func termMatchesSearch(term *types.OntologyTerm, attrs []interfaces.OntologyColumnAttributeDTO, sqlAttrs []interfaces.OntologySQLAttributeDTO, queryLower string) bool {
	if strings.Contains(strings.ToLower(term.Name), queryLower) ||
		strings.Contains(strings.ToLower(term.DisplayName), queryLower) ||
		strings.Contains(strings.ToLower(term.Description), queryLower) {
		return true
	}
	for _, syn := range term.Synonyms {
		if strings.Contains(strings.ToLower(syn), queryLower) {
			return true
		}
	}
	for _, attr := range attrs {
		if strings.Contains(strings.ToLower(attr.Name), queryLower) ||
			strings.Contains(strings.ToLower(attr.ColumnName), queryLower) ||
			strings.Contains(strings.ToLower(attr.TableName), queryLower) ||
			strings.Contains(strings.ToLower(attr.Description), queryLower) {
			return true
		}
	}
	for _, sa := range sqlAttrs {
		if strings.Contains(strings.ToLower(sa.Name), queryLower) ||
			strings.Contains(strings.ToLower(sa.Description), queryLower) ||
			strings.Contains(strings.ToLower(sa.SQLExpression), queryLower) {
			return true
		}
	}
	return false
}

func normalizeOntologyCertifiedFilter(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	switch trimmed {
	case "", "all":
		return "", nil
	case "certified", "draft":
		return trimmed, nil
	default:
		return "", apperrors.NewBadRequestError("certified filter must be one of: all, certified, draft")
	}
}

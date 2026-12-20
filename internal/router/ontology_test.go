package router

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type routerStubOntologyService struct{}

func (s *routerStubOntologyService) IsAvailable() bool { return true }
func (s *routerStubOntologyService) CreateDatabase(context.Context, uint64, *interfaces.OntologyDatabaseCreateInput) (*interfaces.OntologyDatabaseDTO, error) {
	return &interfaces.OntologyDatabaseDTO{ID: "db-1"}, nil
}
func (s *routerStubOntologyService) GetDatabase(context.Context, uint64, string) (*interfaces.OntologyDatabaseDTO, error) {
	return &interfaces.OntologyDatabaseDTO{ID: "db-1"}, nil
}
func (s *routerStubOntologyService) ListDatabases(context.Context, uint64) ([]*interfaces.OntologyDatabaseDTO, error) {
	return []*interfaces.OntologyDatabaseDTO{}, nil
}
func (s *routerStubOntologyService) UpdateDatabase(context.Context, uint64, string, *interfaces.OntologyDatabaseUpdateInput) (*interfaces.OntologyDatabaseDTO, error) {
	return &interfaces.OntologyDatabaseDTO{ID: "db-1"}, nil
}
func (s *routerStubOntologyService) UpdateDatabaseSchedule(context.Context, uint64, string, *interfaces.OntologyScheduleUpdateInput) (*interfaces.OntologyDatabaseDTO, error) {
	return &interfaces.OntologyDatabaseDTO{ID: "db-1"}, nil
}
func (s *routerStubOntologyService) SetSyncScheduler(interfaces.OntologySyncScheduler) {}
func (s *routerStubOntologyService) DeleteDatabase(context.Context, uint64, string) error {
	return nil
}
func (s *routerStubOntologyService) TestConnection(context.Context, *interfaces.OntologyConnectionTestInput) (*interfaces.OntologyConnectionTestResult, error) {
	return &interfaces.OntologyConnectionTestResult{OK: true}, nil
}
func (s *routerStubOntologyService) TestSavedConnection(context.Context, uint64, string) (*interfaces.OntologyConnectionTestResult, error) {
	return &interfaces.OntologyConnectionTestResult{OK: true}, nil
}
func (s *routerStubOntologyService) ListRemoteSchemas(context.Context, uint64, string) ([]string, error) {
	return []string{"public"}, nil
}
func (s *routerStubOntologyService) OpenConnector(context.Context, uint64, string) (connector.Connector, error) {
	return nil, nil
}

type routerStubOntologyCompileService struct{}

func (s *routerStubOntologyCompileService) IsAvailable() bool { return true }
func (s *routerStubOntologyCompileService) TriggerCompile(context.Context, uint64, string, string) (*types.OntologyCompilationRun, error) {
	return &types.OntologyCompilationRun{ID: "run-1", Status: types.OntologyCompileStatusPending}, nil
}
func (s *routerStubOntologyCompileService) GetCompileStatus(context.Context, uint64, string) (*interfaces.OntologyCompileStatusDTO, error) {
	return &interfaces.OntologyCompileStatusDTO{DatabaseID: "db-1", CompileStatus: types.OntologyCompileStatusIdle}, nil
}
func (s *routerStubOntologyCompileService) GetCatalog(context.Context, uint64, string, *interfaces.OntologyCatalogQuery) (*interfaces.OntologyCatalogDTO, error) {
	return &interfaces.OntologyCatalogDTO{DatabaseID: "db-1"}, nil
}
func (s *routerStubOntologyCompileService) GetTerms(context.Context, uint64, string, *interfaces.OntologyTermsQuery) (*interfaces.OntologyTermsDTO, error) {
	return &interfaces.OntologyTermsDTO{DatabaseID: "db-1"}, nil
}
func (s *routerStubOntologyCompileService) Handle(context.Context, *asynq.Task) error { return nil }
func (s *routerStubOntologyCompileService) SetPipeline(interfaces.OntologyCompilePipeline) {
}
func (s *routerStubOntologyCompileService) SetSemanticRepository(interfaces.OntologySemanticRepository) {
}

type routerStubOntologyGovernanceService struct{}

func (s *routerStubOntologyGovernanceService) IsAvailable() bool { return true }
func (s *routerStubOntologyGovernanceService) UpdateTable(context.Context, uint64, string, string, *interfaces.OntologyTableGovernanceInput) (*interfaces.OntologyTableGovernanceResult, error) {
	return &interfaces.OntologyTableGovernanceResult{EmbeddingSynced: true}, nil
}
func (s *routerStubOntologyGovernanceService) UpdateColumn(context.Context, uint64, string, string, *interfaces.OntologyColumnGovernanceInput) (*interfaces.OntologyColumnGovernanceResult, error) {
	return &interfaces.OntologyColumnGovernanceResult{EmbeddingSynced: true}, nil
}
func (s *routerStubOntologyGovernanceService) UpdateTerm(context.Context, uint64, string, string, *interfaces.OntologyTermGovernanceInput) (*interfaces.OntologyTermGovernanceResult, error) {
	return &interfaces.OntologyTermGovernanceResult{EmbeddingSynced: true}, nil
}
func (s *routerStubOntologyGovernanceService) UpdateColumnAttribute(context.Context, uint64, string, string, *interfaces.OntologyColumnAttributeGovernanceInput) (*interfaces.OntologyColumnAttributeGovernanceResult, error) {
	return &interfaces.OntologyColumnAttributeGovernanceResult{EmbeddingSynced: true}, nil
}
func (s *routerStubOntologyGovernanceService) CreateManualSemanticFK(context.Context, uint64, string, *interfaces.OntologySemanticFKCreateInput) (*interfaces.OntologySemanticFKDTO, error) {
	return &interfaces.OntologySemanticFKDTO{ID: "fk-1"}, nil
}
func (s *routerStubOntologyGovernanceService) UpdateSemanticFK(context.Context, uint64, string, string, *interfaces.OntologySemanticFKUpdateInput) (*interfaces.OntologySemanticFKDTO, error) {
	return &interfaces.OntologySemanticFKDTO{ID: "fk-1"}, nil
}
func (s *routerStubOntologyGovernanceService) DeleteSemanticFK(context.Context, uint64, string, string) (*interfaces.OntologySemanticFKDeleteResult, error) {
	return &interfaces.OntologySemanticFKDeleteResult{Deleted: true}, nil
}
func (s *routerStubOntologyGovernanceService) CreateTermFamily(context.Context, uint64, string, *interfaces.OntologyTermFamilyCreateInput) (*types.OntologyTermFamily, error) {
	return &types.OntologyTermFamily{ID: "fam-1"}, nil
}
func (s *routerStubOntologyGovernanceService) UpdateTermFamily(context.Context, uint64, string, string, *interfaces.OntologyTermFamilyUpdateInput) (*types.OntologyTermFamily, error) {
	return &types.OntologyTermFamily{ID: "fam-1"}, nil
}
func (s *routerStubOntologyGovernanceService) DeleteTermFamily(context.Context, uint64, string, string) error {
	return nil
}
func (s *routerStubOntologyGovernanceService) GetGraph(context.Context, uint64, string) (*interfaces.OntologyGraphDTO, error) {
	return &interfaces.OntologyGraphDTO{DatabaseID: "db-1"}, nil
}
func (s *routerStubOntologyGovernanceService) ListSQLAttributes(context.Context, uint64, string, *interfaces.OntologySQLAttributesQuery) (*interfaces.OntologySQLAttributesDTO, error) {
	return &interfaces.OntologySQLAttributesDTO{DatabaseID: "db-1"}, nil
}
func (s *routerStubOntologyGovernanceService) CreateSQLAttribute(context.Context, uint64, string, *interfaces.OntologySQLAttributeCreateInput) (*interfaces.OntologySQLAttributeMutationResult, error) {
	return &interfaces.OntologySQLAttributeMutationResult{EmbeddingSynced: true}, nil
}
func (s *routerStubOntologyGovernanceService) UpdateSQLAttribute(context.Context, uint64, string, string, *interfaces.OntologySQLAttributeUpdateInput) (*interfaces.OntologySQLAttributeMutationResult, error) {
	return &interfaces.OntologySQLAttributeMutationResult{EmbeddingSynced: true}, nil
}
func (s *routerStubOntologyGovernanceService) DeleteSQLAttribute(context.Context, uint64, string, string) (*interfaces.OntologySyncResult, error) {
	return &interfaces.OntologySyncResult{EmbeddingSynced: true}, nil
}
func (s *routerStubOntologyGovernanceService) ValidateSQLAttribute(context.Context, uint64, string, *interfaces.OntologySQLAttributeValidateInput) (*interfaces.OntologySQLAttributeValidateResult, error) {
	return &interfaces.OntologySQLAttributeValidateResult{Valid: true, Mode: "query"}, nil
}
func (s *routerStubOntologyGovernanceService) CheckAnswerable(context.Context, uint64, *interfaces.OntologyMultiCheckAnswerableInput) (*interfaces.OntologyCheckAnswerableResult, error) {
	return &interfaces.OntologyCheckAnswerableResult{Status: "answerable", Confidence: 0.9, JoinConnected: true}, nil
}

func TestRegisterOntologyRoutes_APIKeyAndRBAC(t *testing.T) {
	gin.SetMode(gin.TestMode)
	enableRBAC := true
	cfg := &config.Config{
		Tenant: &config.TenantConfig{
			EnableRBAC: &enableRBAC,
		},
	}

	var callerRole types.TenantRole
	engine := gin.New()
	engine.Use(middleware.ErrorHandler())
	engine.Use(func(c *gin.Context) {
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 100,
			UserID:   "user-1",
			Role:     callerRole,
		})
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), uint64(100))
		c.Next()
	})

	g := &rbacGuards{
		cfg:              cfg,
		apiKeyAuthorizer: middleware.NewAPIKeyRouteAuthorizer(),
	}
	v1 := engine.Group("/api/v1")
	RegisterOntologyRoutes(v1, handler.NewOntologyHandler(&routerStubOntologyService{}, &routerStubOntologyCompileService{}, &routerStubOntologyGovernanceService{}), g)

	// 所有声明的 API-Key 策略必须精准对应到真实路由
	g.assertAPIKeyPoliciesMatchRoutes(engine)

	expectedRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/ontology/databases"},
		{http.MethodPost, "/api/v1/ontology/databases"},
		{http.MethodPost, "/api/v1/ontology/databases/test"},
		{http.MethodGet, "/api/v1/ontology/databases/:id"},
		{http.MethodPut, "/api/v1/ontology/databases/:id"},
		{http.MethodDelete, "/api/v1/ontology/databases/:id"},
		{http.MethodPost, "/api/v1/ontology/databases/:id/test"},
		{http.MethodGet, "/api/v1/ontology/databases/:id/schemas"},
		{http.MethodPost, "/api/v1/ontology/databases/:id/compile"},
		{http.MethodGet, "/api/v1/ontology/databases/:id/compile/status"},
		{http.MethodGet, "/api/v1/ontology/databases/:id/catalog"},
		{http.MethodGet, "/api/v1/ontology/databases/:id/terms"},
		{http.MethodGet, "/api/v1/ontology/databases/:id/graph"},
		{http.MethodPost, "/api/v1/ontology/databases/:id/check-answerable"},
		{http.MethodPost, "/api/v1/ontology/check-answerable"},
		{http.MethodPut, "/api/v1/ontology/databases/:id/tables/:table_id"},
		{http.MethodPut, "/api/v1/ontology/databases/:id/columns/:column_id"},
		{http.MethodPut, "/api/v1/ontology/databases/:id/terms/:term_id"},
		{http.MethodPut, "/api/v1/ontology/databases/:id/column-attributes/:attr_id"},
		{http.MethodPost, "/api/v1/ontology/databases/:id/semantic-fks"},
		{http.MethodPut, "/api/v1/ontology/databases/:id/semantic-fks/:fk_id"},
		{http.MethodDelete, "/api/v1/ontology/databases/:id/semantic-fks/:fk_id"},
		{http.MethodPost, "/api/v1/ontology/databases/:id/term-families"},
		{http.MethodPut, "/api/v1/ontology/databases/:id/term-families/:family_id"},
		{http.MethodDelete, "/api/v1/ontology/databases/:id/term-families/:family_id"},
		{http.MethodGet, "/api/v1/ontology/databases/:id/sql-attributes"},
		{http.MethodPost, "/api/v1/ontology/databases/:id/sql-attributes"},
		{http.MethodPost, "/api/v1/ontology/databases/:id/sql-attributes/validate"},
		{http.MethodPut, "/api/v1/ontology/databases/:id/sql-attributes/:attr_id"},
		{http.MethodDelete, "/api/v1/ontology/databases/:id/sql-attributes/:attr_id"},
	}
	for _, rt := range expectedRoutes {
		policy, ok := g.apiKeyAuthorizer.Lookup(rt.method, rt.path)
		require.True(t, ok, "missing API key policy for %s %s", rt.method, rt.path)
		require.True(t, policy.RequireFullAccess, "expected full-access API key policy for %s %s", rt.method, rt.path)
	}

	// Viewer 仅允许读取列表、详情、目录、术语、图谱与标准指标列表，所有写操作与只读试跑均拦截为 403
	callerRole = types.TenantRoleViewer
	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodGet, "/api/v1/ontology/databases", "", http.StatusOK},
		{http.MethodGet, "/api/v1/ontology/databases/db-1", "", http.StatusOK},
		{http.MethodGet, "/api/v1/ontology/databases/db-1/compile/status", "", http.StatusOK},
		{http.MethodGet, "/api/v1/ontology/databases/db-1/catalog", "", http.StatusOK},
		{http.MethodGet, "/api/v1/ontology/databases/db-1/terms", "", http.StatusOK},
		{http.MethodGet, "/api/v1/ontology/databases/db-1/graph", "", http.StatusOK},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/check-answerable", `{"question":"orders"}`, http.StatusOK},
		{http.MethodPost, "/api/v1/ontology/check-answerable", `{"database_ids":["db-1"],"question":"orders"}`, http.StatusOK},
		{http.MethodGet, "/api/v1/ontology/databases/db-1/sql-attributes", "", http.StatusOK},
		{http.MethodPost, "/api/v1/ontology/databases", `{"name":"x"}`, http.StatusForbidden},
		{http.MethodPost, "/api/v1/ontology/databases/test", `{"dialect":"postgres"}`, http.StatusForbidden},
		{http.MethodPut, "/api/v1/ontology/databases/db-1", `{"description":"x"}`, http.StatusForbidden},
		{http.MethodDelete, "/api/v1/ontology/databases/db-1", "", http.StatusForbidden},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/test", "", http.StatusForbidden},
		{http.MethodGet, "/api/v1/ontology/databases/db-1/schemas", "", http.StatusForbidden},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/compile", `{"mode":"incremental"}`, http.StatusForbidden},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/tables/t1", `{"description":"x"}`, http.StatusForbidden},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/columns/c1", `{"description":"x"}`, http.StatusForbidden},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/terms/tm1", `{"display_name":"x"}`, http.StatusForbidden},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/column-attributes/ca1", `{"name":"x"}`, http.StatusForbidden},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/semantic-fks", `{"source_column_id":"c1","target_column_id":"c2"}`, http.StatusForbidden},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/semantic-fks/fk1", `{"is_default_join":true}`, http.StatusForbidden},
		{http.MethodDelete, "/api/v1/ontology/databases/db-1/semantic-fks/fk1", "", http.StatusForbidden},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/term-families", `{"name":"f"}`, http.StatusForbidden},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/term-families/fm1", `{"name":"f"}`, http.StatusForbidden},
		{http.MethodDelete, "/api/v1/ontology/databases/db-1/term-families/fm1", "", http.StatusForbidden},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/sql-attributes", `{"term_id":"tm1","name":"m","sql_expression":"COUNT(*)"}`, http.StatusForbidden},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/sql-attributes/sa1", `{"name":"m"}`, http.StatusForbidden},
		{http.MethodDelete, "/api/v1/ontology/databases/db-1/sql-attributes/sa1", "", http.StatusForbidden},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/sql-attributes/validate", `{"sql_expression":"SELECT 1"}`, http.StatusForbidden},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		require.Equal(t, tc.want, w.Code, "viewer %s %s -> %s", tc.method, tc.path, w.Body.String())
		if tc.want == http.StatusForbidden {
			var body map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			require.Len(t, body, 1)
			errMsg, ok := body["error"].(string)
			require.True(t, ok)
			require.NotEmpty(t, errMsg)
		}
	}

	// Admin 可执行写操作、远端探测与触发编译
	callerRole = types.TenantRoleAdmin
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases", bytes.NewBufferString(`{"name":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code)

	req = httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases/db-1/compile", bytes.NewBufferString(`{"mode":"full"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	require.Equal(t, http.StatusAccepted, w.Code)

	req = httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases/db-1/sql-attributes/validate", bytes.NewBufferString(`{"sql_expression":"SELECT 1"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	req = httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases/db-1/sql-attributes", bytes.NewBufferString(`{"term_id":"t1","name":"m","sql_expression":"COUNT(*)"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code)
}

type noopRouterTaskHandler struct{}

func (noopRouterTaskHandler) Handle(context.Context, *asynq.Task) error { return nil }

type noopRouterMemoryService struct{ interfaces.MemoryService }

func (noopRouterMemoryService) Handle(context.Context, *asynq.Task) error { return nil }

type noopRouterKnowledgeService struct{ interfaces.KnowledgeService }

func (noopRouterKnowledgeService) GetRepository() interfaces.KnowledgeRepository { return nil }
func (noopRouterKnowledgeService) ProcessDocument(context.Context, *asynq.Task) error {
	return nil
}
func (noopRouterKnowledgeService) ProcessManualUpdate(context.Context, *asynq.Task) error {
	return nil
}
func (noopRouterKnowledgeService) ProcessFAQImport(context.Context, *asynq.Task) error {
	return nil
}
func (noopRouterKnowledgeService) ProcessQuestionGeneration(context.Context, *asynq.Task) error {
	return nil
}
func (noopRouterKnowledgeService) ProcessSummaryGeneration(context.Context, *asynq.Task) error {
	return nil
}
func (noopRouterKnowledgeService) ProcessKBClone(context.Context, *asynq.Task) error {
	return nil
}
func (noopRouterKnowledgeService) ProcessKnowledgeMove(context.Context, *asynq.Task) error {
	return nil
}
func (noopRouterKnowledgeService) ProcessKnowledgeListDelete(context.Context, *asynq.Task) error {
	return nil
}
func (noopRouterKnowledgeService) ProcessKnowledgeListReparse(context.Context, *asynq.Task) error {
	return nil
}

type noopRouterKBService struct {
	interfaces.KnowledgeBaseService
}

func (noopRouterKBService) ProcessKBDelete(context.Context, *asynq.Task) error { return nil }

type noopRouterTagService struct{ interfaces.KnowledgeTagService }

func (noopRouterTagService) ProcessIndexDelete(context.Context, *asynq.Task) error { return nil }

type noopRouterDataSourceService struct{ interfaces.DataSourceService }

func (noopRouterDataSourceService) ProcessSync(context.Context, *asynq.Task) error { return nil }

type noopRouterTempDocService struct {
	interfaces.TemporaryDocumentService
}

func (noopRouterTempDocService) Process(context.Context, *asynq.Task) error { return nil }

func TestRegisterSyncHandlers_OntologyLiteModeSafe(t *testing.T) {
	sqliteDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := sqliteDB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	exec := NewSyncTaskExecutor()
	liteCompileSvc := service.NewOntologyCompileService(
		repository.NewOntologyDatabaseRepository(sqliteDB),
		repository.NewOntologyCatalogRepository(sqliteDB),
		exec,
	)

	// Nil OntologyCompileService and Lite-mode OntologyCompileService must both register without panicking.
	for _, compileSvc := range []interfaces.OntologyCompileService{nil, liteCompileSvc} {
		syncExec := NewSyncTaskExecutor()
		RegisterSyncHandlers(SyncTaskParams{
			Executor:               syncExec,
			KnowledgeService:       noopRouterKnowledgeService{},
			KnowledgeBaseService:   noopRouterKBService{},
			TagService:             noopRouterTagService{},
			DataSourceService:      noopRouterDataSourceService{},
			ChunkExtractor:         noopRouterTaskHandler{},
			DataTableSummary:       noopRouterTaskHandler{},
			ImageMultimodal:        noopRouterTaskHandler{},
			KnowledgePostProcess:   noopRouterTaskHandler{},
			KnowledgeAutoTag:       noopRouterTaskHandler{},
			KnowledgeBaseProfile:   noopRouterTaskHandler{},
			WikiIngest:             noopRouterTaskHandler{},
			TemporaryDocument:      noopRouterTempDocService{},
			MemoryService:          noopRouterMemoryService{},
			OntologyCompileService: compileSvc,
		})
	}

	// Enqueueing an ontology compile task in Lite mode completes cleanly via SkipRetry without crashing.
	done := make(chan error, 1)
	exec.SetFinalFailureHook(func(_ context.Context, _ *asynq.Task, taskErr error) {
		done <- taskErr
	})
	RegisterSyncHandlers(SyncTaskParams{
		Executor:               exec,
		KnowledgeService:       noopRouterKnowledgeService{},
		KnowledgeBaseService:   noopRouterKBService{},
		TagService:             noopRouterTagService{},
		DataSourceService:      noopRouterDataSourceService{},
		ChunkExtractor:         noopRouterTaskHandler{},
		DataTableSummary:       noopRouterTaskHandler{},
		ImageMultimodal:        noopRouterTaskHandler{},
		KnowledgePostProcess:   noopRouterTaskHandler{},
		KnowledgeAutoTag:       noopRouterTaskHandler{},
		KnowledgeBaseProfile:   noopRouterTaskHandler{},
		WikiIngest:             noopRouterTaskHandler{},
		TemporaryDocument:      noopRouterTempDocService{},
		MemoryService:          noopRouterMemoryService{},
		OntologyCompileService: liteCompileSvc,
	})
	_, err = exec.Enqueue(
		asynq.NewTask(types.TypeOntologyCompile, []byte(`{"tenant_id":1,"database_id":"db-1","run_id":"run-1"}`)),
		asynq.Queue(types.QueueOntology),
	)
	require.NoError(t, err)
	require.ErrorIs(t, <-done, types.ErrOntologyUnavailable)
}

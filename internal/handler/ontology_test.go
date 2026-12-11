package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type stubOntologyCompileService struct {
	available        bool
	triggerFn        func(ctx context.Context, tenantID uint64, databaseID, mode string) (*types.OntologyCompilationRun, error)
	getStatusFn      func(ctx context.Context, tenantID uint64, databaseID string) (*interfaces.OntologyCompileStatusDTO, error)
	getCatalogFn     func(ctx context.Context, tenantID uint64, databaseID string, query *interfaces.OntologyCatalogQuery) (*interfaces.OntologyCatalogDTO, error)
	getTermsFn       func(ctx context.Context, tenantID uint64, databaseID string, query *interfaces.OntologyTermsQuery) (*interfaces.OntologyTermsDTO, error)
}

func (s *stubOntologyCompileService) IsAvailable() bool { return s.available }
func (s *stubOntologyCompileService) TriggerCompile(ctx context.Context, tenantID uint64, databaseID, mode string) (*types.OntologyCompilationRun, error) {
	return s.triggerFn(ctx, tenantID, databaseID, mode)
}
func (s *stubOntologyCompileService) GetCompileStatus(ctx context.Context, tenantID uint64, databaseID string) (*interfaces.OntologyCompileStatusDTO, error) {
	return s.getStatusFn(ctx, tenantID, databaseID)
}
func (s *stubOntologyCompileService) GetCatalog(ctx context.Context, tenantID uint64, databaseID string, query *interfaces.OntologyCatalogQuery) (*interfaces.OntologyCatalogDTO, error) {
	return s.getCatalogFn(ctx, tenantID, databaseID, query)
}
func (s *stubOntologyCompileService) GetTerms(ctx context.Context, tenantID uint64, databaseID string, query *interfaces.OntologyTermsQuery) (*interfaces.OntologyTermsDTO, error) {
	return s.getTermsFn(ctx, tenantID, databaseID, query)
}
func (s *stubOntologyCompileService) Handle(context.Context, *asynq.Task) error { return nil }
func (s *stubOntologyCompileService) SetPipeline(interfaces.OntologyCompilePipeline) {}
func (s *stubOntologyCompileService) SetSemanticRepository(interfaces.OntologySemanticRepository) {
}

type stubOntologyDBService struct {
	available        bool
	createFn         func(ctx context.Context, tenantID uint64, input *interfaces.OntologyDatabaseCreateInput) (*interfaces.OntologyDatabaseDTO, error)
	getFn            func(ctx context.Context, tenantID uint64, id string) (*interfaces.OntologyDatabaseDTO, error)
	listFn           func(ctx context.Context, tenantID uint64) ([]*interfaces.OntologyDatabaseDTO, error)
	updateFn         func(ctx context.Context, tenantID uint64, id string, input *interfaces.OntologyDatabaseUpdateInput) (*interfaces.OntologyDatabaseDTO, error)
	deleteFn         func(ctx context.Context, tenantID uint64, id string) error
	testConnFn       func(ctx context.Context, input *interfaces.OntologyConnectionTestInput) (*interfaces.OntologyConnectionTestResult, error)
	testSavedConnFn  func(ctx context.Context, tenantID uint64, id string) (*interfaces.OntologyConnectionTestResult, error)
	listSchemasFn    func(ctx context.Context, tenantID uint64, id string) ([]string, error)
}

func (s *stubOntologyDBService) IsAvailable() bool { return s.available }

func (s *stubOntologyDBService) CreateDatabase(ctx context.Context, tenantID uint64, input *interfaces.OntologyDatabaseCreateInput) (*interfaces.OntologyDatabaseDTO, error) {
	return s.createFn(ctx, tenantID, input)
}

func (s *stubOntologyDBService) GetDatabase(ctx context.Context, tenantID uint64, id string) (*interfaces.OntologyDatabaseDTO, error) {
	return s.getFn(ctx, tenantID, id)
}

func (s *stubOntologyDBService) ListDatabases(ctx context.Context, tenantID uint64) ([]*interfaces.OntologyDatabaseDTO, error) {
	return s.listFn(ctx, tenantID)
}

func (s *stubOntologyDBService) UpdateDatabase(ctx context.Context, tenantID uint64, id string, input *interfaces.OntologyDatabaseUpdateInput) (*interfaces.OntologyDatabaseDTO, error) {
	return s.updateFn(ctx, tenantID, id, input)
}

func (s *stubOntologyDBService) DeleteDatabase(ctx context.Context, tenantID uint64, id string) error {
	return s.deleteFn(ctx, tenantID, id)
}

func (s *stubOntologyDBService) TestConnection(ctx context.Context, input *interfaces.OntologyConnectionTestInput) (*interfaces.OntologyConnectionTestResult, error) {
	return s.testConnFn(ctx, input)
}

func (s *stubOntologyDBService) TestSavedConnection(ctx context.Context, tenantID uint64, id string) (*interfaces.OntologyConnectionTestResult, error) {
	return s.testSavedConnFn(ctx, tenantID, id)
}

func (s *stubOntologyDBService) ListRemoteSchemas(ctx context.Context, tenantID uint64, id string) ([]string, error) {
	return s.listSchemasFn(ctx, tenantID, id)
}

func (s *stubOntologyDBService) OpenConnector(context.Context, uint64, string) (connector.Connector, error) {
	return nil, nil
}

func newOntologyTestRouter(h *OntologyHandler, tenantID uint64, userID string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	if tenantID != 0 {
		r.Use(func(c *gin.Context) {
			ctx := types.WithCaller(c.Request.Context(), types.Caller{
				TenantID: tenantID,
				UserID:   userID,
				Role:     types.TenantRoleAdmin,
			})
			c.Request = c.Request.WithContext(ctx)
			c.Set(types.TenantIDContextKey.String(), tenantID)
			c.Next()
		})
	}
	v1 := r.Group("/api/v1/ontology/databases")
	v1.GET("", h.ListDatabases)
	v1.POST("", h.CreateDatabase)
	v1.POST("/test", h.TestConnection)
	v1.GET("/:id", h.GetDatabase)
	v1.PUT("/:id", h.UpdateDatabase)
	v1.DELETE("/:id", h.DeleteDatabase)
	v1.POST("/:id/test", h.TestSavedConnection)
	v1.GET("/:id/schemas", h.ListRemoteSchemas)
	v1.POST("/:id/compile", h.TriggerCompile)
	v1.GET("/:id/compile/status", h.GetCompileStatus)
	v1.GET("/:id/catalog", h.GetCatalog)
	v1.GET("/:id/terms", h.GetTerms)
	return r
}

func TestOntologyHandler_EndpointsAndErrorMapping(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	sampleDTO := &interfaces.OntologyDatabaseDTO{
		ID:            "db-1",
		TenantID:      100,
		Name:          "prod-pg",
		Dialect:       "postgres",
		Host:          "db.example.com",
		Port:          5432,
		DatabaseName:  "analytics",
		Username:      "ro",
		HasPassword:   true,
		CompileStatus: types.OntologyCompileStatusIdle,
		CreatedBy:     "user-1",
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	var capturedCreatedBy string
	svc := &stubOntologyDBService{
		available: true,
		listFn: func(_ context.Context, tenantID uint64) ([]*interfaces.OntologyDatabaseDTO, error) {
			require.Equal(t, uint64(100), tenantID)
			return []*interfaces.OntologyDatabaseDTO{sampleDTO}, nil
		},
		createFn: func(_ context.Context, tenantID uint64, input *interfaces.OntologyDatabaseCreateInput) (*interfaces.OntologyDatabaseDTO, error) {
			require.Equal(t, uint64(100), tenantID)
			capturedCreatedBy = input.CreatedBy
			if input.Name == "dup" {
				return nil, types.ErrOntologyDatabaseConflict
			}
			return sampleDTO, nil
		},
		getFn: func(_ context.Context, tenantID uint64, id string) (*interfaces.OntologyDatabaseDTO, error) {
			if id == "missing" {
				return nil, types.ErrOntologyDatabaseNotFound
			}
			return sampleDTO, nil
		},
		updateFn: func(_ context.Context, tenantID uint64, id string, input *interfaces.OntologyDatabaseUpdateInput) (*interfaces.OntologyDatabaseDTO, error) {
			return sampleDTO, nil
		},
		deleteFn: func(_ context.Context, tenantID uint64, id string) error {
			if id == "missing" {
				return types.ErrOntologyDatabaseNotFound
			}
			return nil
		},
		testConnFn: func(_ context.Context, input *interfaces.OntologyConnectionTestInput) (*interfaces.OntologyConnectionTestResult, error) {
			return &interfaces.OntologyConnectionTestResult{OK: true, LatencyMS: 12, Schemas: []string{"public"}}, nil
		},
		testSavedConnFn: func(_ context.Context, tenantID uint64, id string) (*interfaces.OntologyConnectionTestResult, error) {
			if id == "nokey" {
				return nil, types.ErrOntologyEncryptionUnavailable
			}
			return &interfaces.OntologyConnectionTestResult{OK: true, LatencyMS: 8, Schemas: []string{"public"}}, nil
		},
		listSchemasFn: func(_ context.Context, tenantID uint64, id string) ([]string, error) {
			return []string{"public", "sales"}, nil
		},
	}

	compileSvc := &stubOntologyCompileService{
		available: true,
		triggerFn: func(_ context.Context, tenantID uint64, databaseID, mode string) (*types.OntologyCompilationRun, error) {
			if databaseID == "busy" {
				return nil, types.ErrOntologyCompileInProgress
			}
			if mode == "" {
				mode = types.OntologyCompileModeIncremental
			}
			return &types.OntologyCompilationRun{
				ID:         "run-1",
				TenantID:   tenantID,
				DatabaseID: databaseID,
				Mode:       mode,
				Status:     types.OntologyCompileStatusPending,
			}, nil
		},
		getStatusFn: func(_ context.Context, _ uint64, databaseID string) (*interfaces.OntologyCompileStatusDTO, error) {
			return &interfaces.OntologyCompileStatusDTO{
				DatabaseID:    databaseID,
				CompileStatus: types.OntologyCompileStatusRunning,
				RecentRuns:    []*types.OntologyCompilationRun{},
			}, nil
		},
		getCatalogFn: func(_ context.Context, _ uint64, databaseID string, q *interfaces.OntologyCatalogQuery) (*interfaces.OntologyCatalogDTO, error) {
			return &interfaces.OntologyCatalogDTO{
				DatabaseID:   databaseID,
				TotalSchemas: 1,
				TotalTables:  1,
				Page:         q.Page,
				PageSize:     q.PageSize,
				Schemas:      []interfaces.OntologyCatalogSchemaDTO{{ID: "s-1", Name: q.Schema}},
			}, nil
		},
		getTermsFn: func(_ context.Context, _ uint64, databaseID string, q *interfaces.OntologyTermsQuery) (*interfaces.OntologyTermsDTO, error) {
			return &interfaces.OntologyTermsDTO{
				DatabaseID: databaseID,
				TotalTerms: 1,
				Page:       q.Page,
				PageSize:   q.PageSize,
				Terms:      []interfaces.OntologyTermDetailDTO{{ID: "t-1", Name: "Customer"}},
			}, nil
		},
	}

	h := NewOntologyHandler(svc, compileSvc)
	r := newOntologyTestRouter(h, 100, "user-1")

	t.Run("create, list, get, update, test, schemas, delete succeed", func(t *testing.T) {
		body := `{"name":"prod-pg","dialect":"postgres","host":"db.example.com","database_name":"analytics","username":"ro","password":"secret"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusCreated, w.Code)
		require.Equal(t, "user-1", capturedCreatedBy)
		require.NotContains(t, w.Body.String(), `"secret"`)

		for _, tc := range []struct {
			method string
			path   string
			body   string
		}{
			{http.MethodGet, "/api/v1/ontology/databases", ""},
			{http.MethodGet, "/api/v1/ontology/databases/db-1", ""},
			{http.MethodPut, "/api/v1/ontology/databases/db-1", `{"description":"updated"}`},
			{http.MethodPost, "/api/v1/ontology/databases/test", `{"dialect":"postgres","host":"db.example.com","database_name":"analytics","username":"ro"}`},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/test", ""},
			{http.MethodGet, "/api/v1/ontology/databases/db-1/schemas", ""},
			{http.MethodDelete, "/api/v1/ontology/databases/db-1", ""},
		} {
			var reqBody *bytes.Buffer
			if tc.body != "" {
				reqBody = bytes.NewBufferString(tc.body)
			} else {
				reqBody = &bytes.Buffer{}
			}
			req := httptest.NewRequest(tc.method, tc.path, reqBody)
			if tc.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code, "%s %s -> %s", tc.method, tc.path, w.Body.String())
		}

		// 验证 schemas 响应结构
		req = httptest.NewRequest(http.MethodGet, "/api/v1/ontology/databases/db-1/schemas", nil)
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var env struct {
			Success bool                   `json:"success"`
			Data    ontologySchemasPayload `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
		require.True(t, env.Success)
		require.Equal(t, []string{"public", "sales"}, env.Data.Schemas)
	})

	t.Run("maps domain errors to HTTP status codes", func(t *testing.T) {
		// 400 invalid JSON
		req := httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases", bytes.NewBufferString("{bad"))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)

		// 409 conflict
		req = httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases", bytes.NewBufferString(`{"name":"dup"}`))
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusConflict, w.Code)

		// 404 not found
		req = httptest.NewRequest(http.MethodGet, "/api/v1/ontology/databases/missing", nil)
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusNotFound, w.Code)

		// 503 missing AES key
		req = httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases/nokey/test", nil)
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusServiceUnavailable, w.Code)

		// 400 AppError passthrough
		svc.createFn = func(context.Context, uint64, *interfaces.OntologyDatabaseCreateInput) (*interfaces.OntologyDatabaseDTO, error) {
			return nil, apperrors.NewBadRequestError("invalid model")
		}
		req = httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases", bytes.NewBufferString(`{"name":"x"}`))
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("unauthorized when tenant context missing", func(t *testing.T) {
		unauthRouter := newOntologyTestRouter(h, 0, "")
		req := httptest.NewRequest(http.MethodGet, "/api/v1/ontology/databases", nil)
		w := httptest.NewRecorder()
		unauthRouter.ServeHTTP(w, req)
		require.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("compile trigger, status, catalog and terms endpoints", func(t *testing.T) {
		// 空请求体触发编译，默认 incremental 并返回 202 Accepted
		req := httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases/db-1/compile", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusAccepted, w.Code)
		require.Contains(t, w.Body.String(), `"incremental"`)

		// 显式 full 模式
		req = httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases/db-1/compile", bytes.NewBufferString(`{"mode":"full"}`))
		req.Header.Set("Content-Type", "application/json")
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusAccepted, w.Code)
		require.Contains(t, w.Body.String(), `"full"`)

		// 非法 JSON 返回 400
		req = httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases/db-1/compile", bytes.NewBufferString("{bad"))
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)

		// 进行中冲突返回 409
		req = httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases/busy/compile", nil)
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusConflict, w.Code)

		// 状态查询、目录浏览、术语浏览均返回 200
		for _, tc := range []struct {
			path string
			want string
		}{
			{"/api/v1/ontology/databases/db-1/compile/status", `"running"`},
			{"/api/v1/ontology/databases/db-1/catalog?schema=public&search=orders&page=2&page_size=20", `"public"`},
			{"/api/v1/ontology/databases/db-1/terms?search=Customer&page=1&page_size=10", `"Customer"`},
		} {
			req = httptest.NewRequest(http.MethodGet, tc.path, nil)
			w = httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code, "%s -> %s", tc.path, w.Body.String())
			require.Contains(t, w.Body.String(), tc.want)
		}
	})

	t.Run("returns 503 when ontology service is unavailable in Lite mode", func(t *testing.T) {
		liteRouter := newOntologyTestRouter(
			NewOntologyHandler(&stubOntologyDBService{available: false}, &stubOntologyCompileService{available: false}),
			100,
			"u1",
		)
		for _, tc := range []struct {
			method string
			path   string
		}{
			{http.MethodGet, "/api/v1/ontology/databases"},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/compile"},
			{http.MethodGet, "/api/v1/ontology/databases/db-1/compile/status"},
			{http.MethodGet, "/api/v1/ontology/databases/db-1/catalog"},
			{http.MethodGet, "/api/v1/ontology/databases/db-1/terms"},
		} {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			w := httptest.NewRecorder()
			liteRouter.ServeHTTP(w, req)
			require.Equal(t, http.StatusServiceUnavailable, w.Code, "%s %s", tc.method, tc.path)
		}
	})
}

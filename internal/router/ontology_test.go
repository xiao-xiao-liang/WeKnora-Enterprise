package router

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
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
	RegisterOntologyRoutes(v1, handler.NewOntologyHandler(&routerStubOntologyService{}), g)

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
	}
	for _, rt := range expectedRoutes {
		policy, ok := g.apiKeyAuthorizer.Lookup(rt.method, rt.path)
		require.True(t, ok, "missing API key policy for %s %s", rt.method, rt.path)
		require.True(t, policy.RequireFullAccess, "expected full-access API key policy for %s %s", rt.method, rt.path)
	}

	// Viewer 仅允许读取列表和详情，写操作与远端连接测试均拦截为 403
	callerRole = types.TenantRoleViewer
	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodGet, "/api/v1/ontology/databases", "", http.StatusOK},
		{http.MethodGet, "/api/v1/ontology/databases/db-1", "", http.StatusOK},
		{http.MethodPost, "/api/v1/ontology/databases", `{"name":"x"}`, http.StatusForbidden},
		{http.MethodPost, "/api/v1/ontology/databases/test", `{"dialect":"postgres"}`, http.StatusForbidden},
		{http.MethodPut, "/api/v1/ontology/databases/db-1", `{"description":"x"}`, http.StatusForbidden},
		{http.MethodDelete, "/api/v1/ontology/databases/db-1", "", http.StatusForbidden},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/test", "", http.StatusForbidden},
		{http.MethodGet, "/api/v1/ontology/databases/db-1/schemas", "", http.StatusForbidden},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		require.Equal(t, tc.want, w.Code, "viewer %s %s -> %s", tc.method, tc.path, w.Body.String())
	}

	// Admin 可执行写操作与远端探测
	callerRole = types.TenantRoleAdmin
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases", bytes.NewBufferString(`{"name":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code)
}

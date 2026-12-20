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
	available    bool
	triggerFn    func(ctx context.Context, tenantID uint64, databaseID, mode string) (*types.OntologyCompilationRun, error)
	getStatusFn  func(ctx context.Context, tenantID uint64, databaseID string) (*interfaces.OntologyCompileStatusDTO, error)
	getCatalogFn func(ctx context.Context, tenantID uint64, databaseID string, query *interfaces.OntologyCatalogQuery) (*interfaces.OntologyCatalogDTO, error)
	getTermsFn   func(ctx context.Context, tenantID uint64, databaseID string, query *interfaces.OntologyTermsQuery) (*interfaces.OntologyTermsDTO, error)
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
func (s *stubOntologyCompileService) Handle(context.Context, *asynq.Task) error      { return nil }
func (s *stubOntologyCompileService) SetPipeline(interfaces.OntologyCompilePipeline) {}
func (s *stubOntologyCompileService) SetSemanticRepository(interfaces.OntologySemanticRepository) {
}

type stubOntologyDBService struct {
	available       bool
	createFn        func(ctx context.Context, tenantID uint64, input *interfaces.OntologyDatabaseCreateInput) (*interfaces.OntologyDatabaseDTO, error)
	getFn           func(ctx context.Context, tenantID uint64, id string) (*interfaces.OntologyDatabaseDTO, error)
	listFn          func(ctx context.Context, tenantID uint64) ([]*interfaces.OntologyDatabaseDTO, error)
	updateFn        func(ctx context.Context, tenantID uint64, id string, input *interfaces.OntologyDatabaseUpdateInput) (*interfaces.OntologyDatabaseDTO, error)
	deleteFn        func(ctx context.Context, tenantID uint64, id string) error
	testConnFn      func(ctx context.Context, input *interfaces.OntologyConnectionTestInput) (*interfaces.OntologyConnectionTestResult, error)
	testSavedConnFn func(ctx context.Context, tenantID uint64, id string) (*interfaces.OntologyConnectionTestResult, error)
	listSchemasFn   func(ctx context.Context, tenantID uint64, id string) ([]string, error)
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

func (s *stubOntologyDBService) UpdateDatabaseSchedule(context.Context, uint64, string, *interfaces.OntologyScheduleUpdateInput) (*interfaces.OntologyDatabaseDTO, error) {
	return nil, nil
}

func (s *stubOntologyDBService) SetSyncScheduler(interfaces.OntologySyncScheduler) {}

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

type stubOntologyGovernanceService struct {
	available   bool
	updateTblFn func(ctx context.Context, tenantID uint64, dbID, tableID string, input *interfaces.OntologyTableGovernanceInput) (*interfaces.OntologyTableGovernanceResult, error)
	updateColFn func(ctx context.Context, tenantID uint64, dbID, colID string, input *interfaces.OntologyColumnGovernanceInput) (*interfaces.OntologyColumnGovernanceResult, error)
	updateTrmFn func(ctx context.Context, tenantID uint64, dbID, termID string, input *interfaces.OntologyTermGovernanceInput) (*interfaces.OntologyTermGovernanceResult, error)
	updateCAtFn func(ctx context.Context, tenantID uint64, dbID, attrID string, input *interfaces.OntologyColumnAttributeGovernanceInput) (*interfaces.OntologyColumnAttributeGovernanceResult, error)
	createFKFn  func(ctx context.Context, tenantID uint64, dbID string, input *interfaces.OntologySemanticFKCreateInput) (*interfaces.OntologySemanticFKDTO, error)
	updateFKFn  func(ctx context.Context, tenantID uint64, dbID, fkID string, input *interfaces.OntologySemanticFKUpdateInput) (*interfaces.OntologySemanticFKDTO, error)
	deleteFKFn  func(ctx context.Context, tenantID uint64, dbID, fkID string) (*interfaces.OntologySemanticFKDeleteResult, error)
	createFamFn func(ctx context.Context, tenantID uint64, dbID string, input *interfaces.OntologyTermFamilyCreateInput) (*types.OntologyTermFamily, error)
	updateFamFn func(ctx context.Context, tenantID uint64, dbID, famID string, input *interfaces.OntologyTermFamilyUpdateInput) (*types.OntologyTermFamily, error)
	deleteFamFn func(ctx context.Context, tenantID uint64, dbID, famID string) error
	getGraphFn  func(ctx context.Context, tenantID uint64, dbID string) (*interfaces.OntologyGraphDTO, error)
	listSAFn    func(ctx context.Context, tenantID uint64, dbID string, q *interfaces.OntologySQLAttributesQuery) (*interfaces.OntologySQLAttributesDTO, error)
	createSAFn  func(ctx context.Context, tenantID uint64, dbID string, input *interfaces.OntologySQLAttributeCreateInput) (*interfaces.OntologySQLAttributeMutationResult, error)
	updateSAFn  func(ctx context.Context, tenantID uint64, dbID, attrID string, input *interfaces.OntologySQLAttributeUpdateInput) (*interfaces.OntologySQLAttributeMutationResult, error)
	deleteSAFn  func(ctx context.Context, tenantID uint64, dbID, attrID string) (*interfaces.OntologySyncResult, error)
	valSAFn     func(ctx context.Context, tenantID uint64, dbID string, input *interfaces.OntologySQLAttributeValidateInput) (*interfaces.OntologySQLAttributeValidateResult, error)
	checkAnsFn  func(ctx context.Context, tenantID uint64, input *interfaces.OntologyMultiCheckAnswerableInput) (*interfaces.OntologyCheckAnswerableResult, error)
}

func (s *stubOntologyGovernanceService) IsAvailable() bool { return s.available }
func (s *stubOntologyGovernanceService) UpdateTable(ctx context.Context, tenantID uint64, dbID, tableID string, input *interfaces.OntologyTableGovernanceInput) (*interfaces.OntologyTableGovernanceResult, error) {
	if s.updateTblFn != nil {
		return s.updateTblFn(ctx, tenantID, dbID, tableID, input)
	}
	return &interfaces.OntologyTableGovernanceResult{Table: &types.OntologyTable{ID: tableID}, EmbeddingSynced: true}, nil
}
func (s *stubOntologyGovernanceService) UpdateColumn(ctx context.Context, tenantID uint64, dbID, colID string, input *interfaces.OntologyColumnGovernanceInput) (*interfaces.OntologyColumnGovernanceResult, error) {
	if s.updateColFn != nil {
		return s.updateColFn(ctx, tenantID, dbID, colID, input)
	}
	return &interfaces.OntologyColumnGovernanceResult{Column: &types.OntologyColumn{ID: colID}, EmbeddingSynced: true}, nil
}
func (s *stubOntologyGovernanceService) UpdateTerm(ctx context.Context, tenantID uint64, dbID, termID string, input *interfaces.OntologyTermGovernanceInput) (*interfaces.OntologyTermGovernanceResult, error) {
	if s.updateTrmFn != nil {
		return s.updateTrmFn(ctx, tenantID, dbID, termID, input)
	}
	return &interfaces.OntologyTermGovernanceResult{Term: &types.OntologyTerm{ID: termID}, EmbeddingSynced: true}, nil
}
func (s *stubOntologyGovernanceService) UpdateColumnAttribute(ctx context.Context, tenantID uint64, dbID, attrID string, input *interfaces.OntologyColumnAttributeGovernanceInput) (*interfaces.OntologyColumnAttributeGovernanceResult, error) {
	if s.updateCAtFn != nil {
		return s.updateCAtFn(ctx, tenantID, dbID, attrID, input)
	}
	return &interfaces.OntologyColumnAttributeGovernanceResult{Attribute: &types.OntologyColumnAttribute{ID: attrID}, EmbeddingSynced: true}, nil
}
func (s *stubOntologyGovernanceService) CreateManualSemanticFK(ctx context.Context, tenantID uint64, dbID string, input *interfaces.OntologySemanticFKCreateInput) (*interfaces.OntologySemanticFKDTO, error) {
	if s.createFKFn != nil {
		return s.createFKFn(ctx, tenantID, dbID, input)
	}
	return &interfaces.OntologySemanticFKDTO{ID: "fk-1"}, nil
}
func (s *stubOntologyGovernanceService) UpdateSemanticFK(ctx context.Context, tenantID uint64, dbID, fkID string, input *interfaces.OntologySemanticFKUpdateInput) (*interfaces.OntologySemanticFKDTO, error) {
	if s.updateFKFn != nil {
		return s.updateFKFn(ctx, tenantID, dbID, fkID, input)
	}
	return &interfaces.OntologySemanticFKDTO{ID: fkID}, nil
}
func (s *stubOntologyGovernanceService) DeleteSemanticFK(ctx context.Context, tenantID uint64, dbID, fkID string) (*interfaces.OntologySemanticFKDeleteResult, error) {
	if s.deleteFKFn != nil {
		return s.deleteFKFn(ctx, tenantID, dbID, fkID)
	}
	return &interfaces.OntologySemanticFKDeleteResult{Deleted: true}, nil
}
func (s *stubOntologyGovernanceService) CreateTermFamily(ctx context.Context, tenantID uint64, dbID string, input *interfaces.OntologyTermFamilyCreateInput) (*types.OntologyTermFamily, error) {
	if s.createFamFn != nil {
		return s.createFamFn(ctx, tenantID, dbID, input)
	}
	return &types.OntologyTermFamily{ID: "fam-1"}, nil
}
func (s *stubOntologyGovernanceService) UpdateTermFamily(ctx context.Context, tenantID uint64, dbID, famID string, input *interfaces.OntologyTermFamilyUpdateInput) (*types.OntologyTermFamily, error) {
	if s.updateFamFn != nil {
		return s.updateFamFn(ctx, tenantID, dbID, famID, input)
	}
	return &types.OntologyTermFamily{ID: famID}, nil
}
func (s *stubOntologyGovernanceService) DeleteTermFamily(ctx context.Context, tenantID uint64, dbID, famID string) error {
	if s.deleteFamFn != nil {
		return s.deleteFamFn(ctx, tenantID, dbID, famID)
	}
	return nil
}
func (s *stubOntologyGovernanceService) GetGraph(ctx context.Context, tenantID uint64, dbID string) (*interfaces.OntologyGraphDTO, error) {
	if s.getGraphFn != nil {
		return s.getGraphFn(ctx, tenantID, dbID)
	}
	return &interfaces.OntologyGraphDTO{DatabaseID: dbID}, nil
}
func (s *stubOntologyGovernanceService) ListSQLAttributes(ctx context.Context, tenantID uint64, dbID string, q *interfaces.OntologySQLAttributesQuery) (*interfaces.OntologySQLAttributesDTO, error) {
	if s.listSAFn != nil {
		return s.listSAFn(ctx, tenantID, dbID, q)
	}
	return &interfaces.OntologySQLAttributesDTO{DatabaseID: dbID}, nil
}
func (s *stubOntologyGovernanceService) CreateSQLAttribute(ctx context.Context, tenantID uint64, dbID string, input *interfaces.OntologySQLAttributeCreateInput) (*interfaces.OntologySQLAttributeMutationResult, error) {
	if s.createSAFn != nil {
		return s.createSAFn(ctx, tenantID, dbID, input)
	}
	return &interfaces.OntologySQLAttributeMutationResult{SQLAttribute: &interfaces.OntologySQLAttributeDTO{ID: "sa-1"}, EmbeddingSynced: true}, nil
}
func (s *stubOntologyGovernanceService) UpdateSQLAttribute(ctx context.Context, tenantID uint64, dbID, attrID string, input *interfaces.OntologySQLAttributeUpdateInput) (*interfaces.OntologySQLAttributeMutationResult, error) {
	if s.updateSAFn != nil {
		return s.updateSAFn(ctx, tenantID, dbID, attrID, input)
	}
	return &interfaces.OntologySQLAttributeMutationResult{SQLAttribute: &interfaces.OntologySQLAttributeDTO{ID: attrID}, EmbeddingSynced: true}, nil
}
func (s *stubOntologyGovernanceService) DeleteSQLAttribute(ctx context.Context, tenantID uint64, dbID, attrID string) (*interfaces.OntologySyncResult, error) {
	if s.deleteSAFn != nil {
		return s.deleteSAFn(ctx, tenantID, dbID, attrID)
	}
	return &interfaces.OntologySyncResult{EmbeddingSynced: true}, nil
}
func (s *stubOntologyGovernanceService) ValidateSQLAttribute(ctx context.Context, tenantID uint64, dbID string, input *interfaces.OntologySQLAttributeValidateInput) (*interfaces.OntologySQLAttributeValidateResult, error) {
	if s.valSAFn != nil {
		return s.valSAFn(ctx, tenantID, dbID, input)
	}
	return &interfaces.OntologySQLAttributeValidateResult{Valid: true, Mode: "query"}, nil
}
func (s *stubOntologyGovernanceService) CheckAnswerable(ctx context.Context, tenantID uint64, input *interfaces.OntologyMultiCheckAnswerableInput) (*interfaces.OntologyCheckAnswerableResult, error) {
	if s.checkAnsFn != nil {
		return s.checkAnsFn(ctx, tenantID, input)
	}
	return &interfaces.OntologyCheckAnswerableResult{Status: "answerable", Confidence: 0.9, JoinConnected: true}, nil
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
	r.POST("/api/v1/ontology/check-answerable", h.CheckAnswerableMulti)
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
	v1.GET("/:id/graph", h.GetGraph)
	v1.POST("/:id/check-answerable", h.CheckAnswerable)
	v1.PUT("/:id/tables/:table_id", h.UpdateTable)
	v1.PUT("/:id/columns/:column_id", h.UpdateColumn)
	v1.PUT("/:id/terms/:term_id", h.UpdateTerm)
	v1.PUT("/:id/column-attributes/:attr_id", h.UpdateColumnAttribute)
	v1.POST("/:id/semantic-fks", h.CreateManualSemanticFK)
	v1.PUT("/:id/semantic-fks/:fk_id", h.UpdateSemanticFK)
	v1.DELETE("/:id/semantic-fks/:fk_id", h.DeleteSemanticFK)
	v1.POST("/:id/term-families", h.CreateTermFamily)
	v1.PUT("/:id/term-families/:family_id", h.UpdateTermFamily)
	v1.DELETE("/:id/term-families/:family_id", h.DeleteTermFamily)
	v1.GET("/:id/sql-attributes", h.ListSQLAttributes)
	v1.POST("/:id/sql-attributes", h.CreateSQLAttribute)
	v1.POST("/:id/sql-attributes/validate", h.ValidateSQLAttribute)
	v1.PUT("/:id/sql-attributes/:attr_id", h.UpdateSQLAttribute)
	v1.DELETE("/:id/sql-attributes/:attr_id", h.DeleteSQLAttribute)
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

	govSvc := &stubOntologyGovernanceService{
		available: true,
		updateTblFn: func(_ context.Context, _ uint64, _ string, tableID string, _ *interfaces.OntologyTableGovernanceInput) (*interfaces.OntologyTableGovernanceResult, error) {
			if tableID == "missing" {
				return nil, types.ErrOntologyObjectNotFound
			}
			return &interfaces.OntologyTableGovernanceResult{
				Table:           &types.OntologyTable{ID: tableID, DescriptionCertified: true},
				EmbeddingSynced: true,
			}, nil
		},
		createFKFn: func(_ context.Context, _ uint64, _ string, input *interfaces.OntologySemanticFKCreateInput) (*interfaces.OntologySemanticFKDTO, error) {
			if input.SourceColumnID == "dup" {
				return nil, types.ErrOntologySemanticFKConflict
			}
			return &interfaces.OntologySemanticFKDTO{ID: "fk-1", SourceType: types.OntologyFKSourceManual}, nil
		},
		createFamFn: func(_ context.Context, _ uint64, _ string, input *interfaces.OntologyTermFamilyCreateInput) (*types.OntologyTermFamily, error) {
			if input.Name == "dup" {
				return nil, types.ErrOntologyTermFamilyConflict
			}
			return &types.OntologyTermFamily{ID: "fam-1", Name: input.Name}, nil
		},
		createSAFn: func(_ context.Context, _ uint64, _ string, input *interfaces.OntologySQLAttributeCreateInput) (*interfaces.OntologySQLAttributeMutationResult, error) {
			if input.SQLExpression == "DROP TABLE orders" {
				return nil, types.ErrOntologyInvalidSQLAttribute
			}
			if input.Name == "dup" {
				return nil, types.ErrOntologySQLAttributeConflict
			}
			return &interfaces.OntologySQLAttributeMutationResult{
				SQLAttribute:    &interfaces.OntologySQLAttributeDTO{ID: "sa-1", Name: input.Name},
				EmbeddingSynced: true,
			}, nil
		},
		listSAFn: func(_ context.Context, _ uint64, dbID string, q *interfaces.OntologySQLAttributesQuery) (*interfaces.OntologySQLAttributesDTO, error) {
			return &interfaces.OntologySQLAttributesDTO{
				DatabaseID: dbID,
				Total:      1,
				Page:       q.Page,
				PageSize:   q.PageSize,
				Items:      []interfaces.OntologySQLAttributeDTO{{ID: "sa-1", TermID: q.TermID, Name: "net_gmv"}},
			}, nil
		},
		valSAFn: func(_ context.Context, _ uint64, _ string, _ *interfaces.OntologySQLAttributeValidateInput) (*interfaces.OntologySQLAttributeValidateResult, error) {
			return &interfaces.OntologySQLAttributeValidateResult{
				Valid:             true,
				Mode:              "expression",
				ReferencedTables:  []string{"public.orders"},
				ReferencedColumns: []string{"public.orders.amount"},
			}, nil
		},
		getGraphFn: func(_ context.Context, _ uint64, dbID string) (*interfaces.OntologyGraphDTO, error) {
			return &interfaces.OntologyGraphDTO{
				DatabaseID: dbID,
				Stats:      interfaces.OntologyGraphStatsDTO{TotalTables: 2, CertifiedTables: 1},
			}, nil
		},
	}

	h := NewOntologyHandler(svc, compileSvc, govSvc)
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
			Data    OntologySchemasPayload `json:"data"`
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

	t.Run("governance, SQL attributes, and graph endpoints + error mapping", func(t *testing.T) {
		for _, tc := range []struct {
			method string
			path   string
			body   string
			want   int
			substr string
		}{
			{http.MethodPut, "/api/v1/ontology/databases/db-1/tables/tbl-1", `{"description":"ok","description_certified":true}`, http.StatusOK, `"tbl-1"`},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/tables/missing", `{"description":"x"}`, http.StatusNotFound, `"error"`},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/columns/col-1", `{"is_not_useful":true}`, http.StatusOK, `"col-1"`},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/terms/term-1", `{"certified":true}`, http.StatusOK, `"term-1"`},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/column-attributes/ca-1", `{"name":"Amount"}`, http.StatusOK, `"ca-1"`},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/semantic-fks", `{"source_column_id":"c1","target_column_id":"c2"}`, http.StatusCreated, `"manual"`},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/semantic-fks", `{"source_column_id":"dup","target_column_id":"c2"}`, http.StatusConflict, `"error"`},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/semantic-fks/fk-1", `{"is_default_join":true}`, http.StatusOK, `"fk-1"`},
			{http.MethodDelete, "/api/v1/ontology/databases/db-1/semantic-fks/fk-1", "", http.StatusOK, `"deleted"`},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/term-families", `{"name":"orders"}`, http.StatusCreated, `"fam-1"`},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/term-families", `{"name":"dup"}`, http.StatusConflict, `"error"`},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/term-families/fam-1", `{"name":"orders_all"}`, http.StatusOK, `"fam-1"`},
			{http.MethodDelete, "/api/v1/ontology/databases/db-1/term-families/fam-1", "", http.StatusOK, `"term family deleted"`},
			{http.MethodGet, "/api/v1/ontology/databases/db-1/sql-attributes?term_id=term-1&certified=certified&page=1&page_size=20", "", http.StatusOK, `"net_gmv"`},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/sql-attributes", `{"term_id":"term-1","name":"net_gmv","sql_expression":"SUM(amount)"}`, http.StatusCreated, `"sa-1"`},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/sql-attributes", `{"term_id":"term-1","name":"bad","sql_expression":"DROP TABLE orders"}`, http.StatusBadRequest, `"error"`},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/sql-attributes", `{"term_id":"term-1","name":"dup","sql_expression":"COUNT(*)"}`, http.StatusConflict, `"error"`},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/sql-attributes/sa-1", `{"certified":true}`, http.StatusOK, `"sa-1"`},
			{http.MethodDelete, "/api/v1/ontology/databases/db-1/sql-attributes/sa-1", "", http.StatusOK, `"embedding_synced"`},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/sql-attributes/validate", `{"term_id":"term-1","sql_expression":"SUM(amount)"}`, http.StatusOK, `"referenced_columns"`},
			{http.MethodGet, "/api/v1/ontology/databases/db-1/graph", "", http.StatusOK, `"total_tables"`},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/tables/tbl-1", `{bad`, http.StatusBadRequest, `"error"`},
		} {
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
			if tc.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, tc.want, w.Code, "%s %s -> %s", tc.method, tc.path, w.Body.String())
			require.Contains(t, w.Body.String(), tc.substr, "%s %s", tc.method, tc.path)
		}
	})

	t.Run("returns 503 when ontology service is unavailable in Lite mode", func(t *testing.T) {
		liteRouter := newOntologyTestRouter(
			NewOntologyHandler(
				&stubOntologyDBService{available: false},
				&stubOntologyCompileService{available: false},
				&stubOntologyGovernanceService{available: false},
			),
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
			{http.MethodGet, "/api/v1/ontology/databases/db-1/graph"},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/tables/tbl-1"},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/columns/col-1"},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/terms/term-1"},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/column-attributes/ca-1"},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/semantic-fks"},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/semantic-fks/fk-1"},
			{http.MethodDelete, "/api/v1/ontology/databases/db-1/semantic-fks/fk-1"},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/term-families"},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/term-families/fam-1"},
			{http.MethodDelete, "/api/v1/ontology/databases/db-1/term-families/fam-1"},
			{http.MethodGet, "/api/v1/ontology/databases/db-1/sql-attributes"},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/sql-attributes"},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/sql-attributes/validate"},
			{http.MethodPut, "/api/v1/ontology/databases/db-1/sql-attributes/sa-1"},
			{http.MethodDelete, "/api/v1/ontology/databases/db-1/sql-attributes/sa-1"},
			{http.MethodPost, "/api/v1/ontology/databases/db-1/check-answerable"},
			{http.MethodPost, "/api/v1/ontology/check-answerable"},
		} {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			w := httptest.NewRecorder()
			liteRouter.ServeHTTP(w, req)
			require.Equal(t, http.StatusServiceUnavailable, w.Code, "%s %s", tc.method, tc.path)
		}
	})
}

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type handlerLockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *handlerLockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *handlerLockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func setHandlerTestAESKey(t *testing.T, val string) {
	t.Helper()
	orig, had := os.LookupEnv("SYSTEM_AES_KEY")
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("SYSTEM_AES_KEY", orig)
		} else {
			_ = os.Unsetenv("SYSTEM_AES_KEY")
		}
	})
	if val == "" {
		_ = os.Unsetenv("SYSTEM_AES_KEY")
	} else {
		_ = os.Setenv("SYSTEM_AES_KEY", val)
	}
}

type handlerTestOntologyDBRepo struct {
	mu    sync.Mutex
	items map[string]*types.OntologyDatabase
}

func newHandlerTestOntologyDBRepo() *handlerTestOntologyDBRepo {
	return &handlerTestOntologyDBRepo{
		items: make(map[string]*types.OntologyDatabase),
	}
}

func (r *handlerTestOntologyDBRepo) IsAvailable() bool { return true }

func (r *handlerTestOntologyDBRepo) Create(_ context.Context, db *types.OntologyDatabase) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.items {
		if existing.TenantID == db.TenantID && existing.Name == db.Name {
			return types.ErrOntologyDatabaseConflict
		}
	}
	cp := *db
	r.items[db.ID] = &cp
	return nil
}

func (r *handlerTestOntologyDBRepo) GetByID(_ context.Context, tenantID uint64, id string) (*types.OntologyDatabase, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.items[id]
	if !ok || item.TenantID != tenantID {
		return nil, types.ErrOntologyDatabaseNotFound
	}
	cp := *item
	return &cp, nil
}

func (r *handlerTestOntologyDBRepo) GetByName(_ context.Context, tenantID uint64, name string) (*types.OntologyDatabase, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, item := range r.items {
		if item.TenantID == tenantID && item.Name == name {
			cp := *item
			return &cp, nil
		}
	}
	return nil, types.ErrOntologyDatabaseNotFound
}

func (r *handlerTestOntologyDBRepo) List(_ context.Context, tenantID uint64) ([]*types.OntologyDatabase, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*types.OntologyDatabase, 0)
	for _, item := range r.items {
		if item.TenantID == tenantID {
			cp := *item
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *handlerTestOntologyDBRepo) Update(_ context.Context, db *types.OntologyDatabase) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.items[db.ID]
	if !ok || existing.TenantID != db.TenantID {
		return types.ErrOntologyDatabaseNotFound
	}
	for id, other := range r.items {
		if id != db.ID && other.TenantID == db.TenantID && other.Name == db.Name {
			return types.ErrOntologyDatabaseConflict
		}
	}
	cp := *db
	r.items[db.ID] = &cp
	return nil
}

func (r *handlerTestOntologyDBRepo) UpdateCompileStatus(_ context.Context, tenantID uint64, id, status string, lastCompiledAt *time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.items[id]
	if !ok || existing.TenantID != tenantID {
		return types.ErrOntologyDatabaseNotFound
	}
	existing.CompileStatus = status
	existing.LastCompiledAt = lastCompiledAt
	return nil
}

func (r *handlerTestOntologyDBRepo) ListScheduledDatabases(_ context.Context) ([]*types.OntologyDatabase, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*types.OntologyDatabase, 0)
	for _, item := range r.items {
		if item.SyncEnabled && item.SyncCron != "" {
			cp := *item
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *handlerTestOntologyDBRepo) UpdateScheduleState(_ context.Context, tenantID uint64, id string, nextSyncAt *time.Time, lastScheduledAt *time.Time, lastErr string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.items[id]
	if !ok || existing.TenantID != tenantID {
		return types.ErrOntologyDatabaseNotFound
	}
	existing.LastScheduleError = lastErr
	existing.NextSyncAt = nextSyncAt
	if lastScheduledAt != nil {
		existing.LastScheduledCompileAt = lastScheduledAt
	}
	return nil
}

func (r *handlerTestOntologyDBRepo) Delete(_ context.Context, tenantID uint64, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.items[id]
	if !ok || existing.TenantID != tenantID {
		return types.ErrOntologyDatabaseNotFound
	}
	delete(r.items, id)
	return nil
}

type handlerTestOntologyCatalogRepo struct {
	mu          sync.Mutex
	dbRepo      *handlerTestOntologyDBRepo
	schemas     []*types.OntologySchema
	tables      []*types.OntologyTable
	columns     []*types.OntologyColumn
	foreignKeys []*types.OntologyForeignKey
	runs        []*types.OntologyCompilationRun
}

func (r *handlerTestOntologyCatalogRepo) IsAvailable() bool { return true }

func (r *handlerTestOntologyCatalogRepo) ListSchemas(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologySchema, error) {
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
func (r *handlerTestOntologyCatalogRepo) UpsertSchema(_ context.Context, s *types.OntologySchema) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *s
	r.schemas = append(r.schemas, &cp)
	return nil
}
func (r *handlerTestOntologyCatalogRepo) DeleteSchemasNotIn(context.Context, uint64, string, []string) error {
	return nil
}
func (r *handlerTestOntologyCatalogRepo) GetSchemaByID(_ context.Context, tenantID uint64, databaseID, schemaID string) (*types.OntologySchema, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.schemas {
		if s.TenantID == tenantID && s.DatabaseID == databaseID && s.ID == schemaID {
			cp := *s
			return &cp, nil
		}
	}
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologyCatalogRepo) ListTables(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTable, error) {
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
func (r *handlerTestOntologyCatalogRepo) GetTableByID(_ context.Context, tenantID uint64, tableID string) (*types.OntologyTable, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, tbl := range r.tables {
		if tbl.TenantID == tenantID && tbl.ID == tableID {
			cp := *tbl
			return &cp, nil
		}
	}
	return nil, nil
}
func (r *handlerTestOntologyCatalogRepo) UpsertTable(_ context.Context, tbl *types.OntologyTable) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *tbl
	r.tables = append(r.tables, &cp)
	return nil
}
func (r *handlerTestOntologyCatalogRepo) DeleteTablesNotIn(context.Context, uint64, string, []string) error {
	return nil
}
func (r *handlerTestOntologyCatalogRepo) UpdateTableGovernance(context.Context, uint64, string, string, *string, *bool, *bool) (*types.OntologyTable, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologyCatalogRepo) ListColumnsByTable(_ context.Context, tenantID uint64, tableID string) ([]*types.OntologyColumn, error) {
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
func (r *handlerTestOntologyCatalogRepo) ListColumnsByDatabase(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumn, error) {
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
func (r *handlerTestOntologyCatalogRepo) UpsertColumn(_ context.Context, col *types.OntologyColumn) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *col
	r.columns = append(r.columns, &cp)
	return nil
}
func (r *handlerTestOntologyCatalogRepo) UpdateColumnProfile(context.Context, *types.OntologyColumn) error {
	return nil
}
func (r *handlerTestOntologyCatalogRepo) DeleteColumnsNotIn(context.Context, uint64, string, []string) error {
	return nil
}
func (r *handlerTestOntologyCatalogRepo) GetColumnByID(_ context.Context, tenantID uint64, databaseID, columnID string) (*types.OntologyColumn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.columns {
		if c.TenantID == tenantID && c.DatabaseID == databaseID && c.ID == columnID {
			cp := *c
			return &cp, nil
		}
	}
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologyCatalogRepo) UpdateColumnGovernance(context.Context, uint64, string, string, *interfaces.OntologyColumnGovernancePatch) (*types.OntologyColumn, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologyCatalogRepo) ListForeignKeys(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyForeignKey, error) {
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
func (r *handlerTestOntologyCatalogRepo) UpsertForeignKey(context.Context, *types.OntologyForeignKey) error {
	return nil
}
func (r *handlerTestOntologyCatalogRepo) DeleteStaleForeignKeys(context.Context, uint64, string, time.Time) error {
	return nil
}
func (r *handlerTestOntologyCatalogRepo) TryStartCompilationRun(_ context.Context, run *types.OntologyCompilationRun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dbRepo != nil {
		if _, err := r.dbRepo.GetByID(context.Background(), run.TenantID, run.DatabaseID); err != nil {
			return err
		}
	}
	for _, existing := range r.runs {
		if existing.TenantID == run.TenantID && existing.DatabaseID == run.DatabaseID &&
			(existing.Status == types.OntologyCompileStatusPending || existing.Status == types.OntologyCompileStatusRunning) {
			return types.ErrOntologyCompileInProgress
		}
	}
	cp := *run
	r.runs = append(r.runs, &cp)
	return nil
}
func (r *handlerTestOntologyCatalogRepo) CreateCompilationRun(_ context.Context, run *types.OntologyCompilationRun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *run
	r.runs = append(r.runs, &cp)
	return nil
}
func (r *handlerTestOntologyCatalogRepo) GetCompilationRunByID(_ context.Context, tenantID uint64, runID string) (*types.OntologyCompilationRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, run := range r.runs {
		if run.TenantID == tenantID && run.ID == runID {
			cp := *run
			return &cp, nil
		}
	}
	return nil, nil
}
func (r *handlerTestOntologyCatalogRepo) GetActiveCompilationRun(_ context.Context, tenantID uint64, databaseID string) (*types.OntologyCompilationRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, run := range r.runs {
		if run.TenantID == tenantID && run.DatabaseID == databaseID &&
			(run.Status == types.OntologyCompileStatusPending || run.Status == types.OntologyCompileStatusRunning) {
			cp := *run
			return &cp, nil
		}
	}
	return nil, nil
}
func (r *handlerTestOntologyCatalogRepo) UpdateCompilationRun(_ context.Context, run *types.OntologyCompilationRun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, existing := range r.runs {
		if existing.ID == run.ID && existing.TenantID == run.TenantID {
			cp := *run
			r.runs[i] = &cp
			return nil
		}
	}
	return nil
}
func (r *handlerTestOntologyCatalogRepo) GetLatestCompilationRun(ctx context.Context, tenantID uint64, databaseID string) (*types.OntologyCompilationRun, error) {
	runs, err := r.ListCompilationRuns(ctx, tenantID, databaseID, 1)
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	return runs[0], nil
}
func (r *handlerTestOntologyCatalogRepo) ListCompilationRuns(_ context.Context, tenantID uint64, databaseID string, limit int) ([]*types.OntologyCompilationRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyCompilationRun
	for i := len(r.runs) - 1; i >= 0; i-- {
		run := r.runs[i]
		if run.TenantID == tenantID && run.DatabaseID == databaseID {
			cp := *run
			out = append(out, &cp)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

type handlerTestOntologySemanticRepo struct {
	mu          sync.Mutex
	terms       []*types.OntologyTerm
	tableTerms  []*types.OntologyTableTerm
	colAttrs    []*types.OntologyColumnAttribute
	families    []*types.OntologyTermFamily
	semanticFKs []*types.OntologySemanticFK
}

func (r *handlerTestOntologySemanticRepo) IsAvailable() bool { return true }
func (r *handlerTestOntologySemanticRepo) HasNonFallbackTermForTable(context.Context, uint64, string) (bool, error) {
	return false, nil
}
func (r *handlerTestOntologySemanticRepo) ResetTableUncertifiedSemantics(context.Context, uint64, string, string) error {
	return nil
}
func (r *handlerTestOntologySemanticRepo) SetTableJunctionFlag(context.Context, uint64, string, bool) error {
	return nil
}
func (r *handlerTestOntologySemanticRepo) UpdateColumnSemantics(context.Context, uint64, string, string, bool) error {
	return nil
}
func (r *handlerTestOntologySemanticRepo) UpsertTableTerm(_ context.Context, _ string, term *types.OntologyTerm) (*types.OntologyTerm, error) {
	return term, nil
}
func (r *handlerTestOntologySemanticRepo) UpsertColumnAttribute(context.Context, *types.OntologyColumnAttribute) error {
	return nil
}
func (r *handlerTestOntologySemanticRepo) ListTerms(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTerm, error) {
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
func (r *handlerTestOntologySemanticRepo) ListTableTerms(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTableTerm, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyTableTerm
	for _, tt := range r.tableTerms {
		if tt.TenantID == tenantID {
			cp := *tt
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (r *handlerTestOntologySemanticRepo) ListColumnAttributes(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumnAttribute, error) {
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
func (r *handlerTestOntologySemanticRepo) UpdateColumnAttributeDescription(context.Context, uint64, string, string) error {
	return nil
}
func (r *handlerTestOntologySemanticRepo) ListTermFamilies(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTermFamily, error) {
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
func (r *handlerTestOntologySemanticRepo) ReplaceTermFamilies(context.Context, uint64, string, []*types.OntologyTermFamily) error {
	return nil
}
func (r *handlerTestOntologySemanticRepo) ListSemanticFKs(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologySemanticFK, error) {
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
func (r *handlerTestOntologySemanticRepo) ReplaceSemanticFKs(context.Context, uint64, string, []*types.OntologySemanticFK) error {
	return nil
}
func (r *handlerTestOntologySemanticRepo) ListSQLAttributes(context.Context, uint64, string) ([]*types.OntologySQLAttribute, error) {
	return nil, nil
}
func (r *handlerTestOntologySemanticRepo) GetTermByID(context.Context, uint64, string, string) (*types.OntologyTerm, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologySemanticRepo) UpdateTermGovernance(context.Context, uint64, string, string, *string, *string, *[]string, *bool) (*types.OntologyTerm, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologySemanticRepo) GetColumnAttributeByID(context.Context, uint64, string, string) (*types.OntologyColumnAttribute, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologySemanticRepo) UpdateColumnAttributeGovernance(context.Context, uint64, string, string, *string, *string, *bool) (*types.OntologyColumnAttribute, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologySemanticRepo) GetTermFamilyByID(context.Context, uint64, string, string) (*types.OntologyTermFamily, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologySemanticRepo) CreateTermFamily(context.Context, *types.OntologyTermFamily) error {
	return nil
}
func (r *handlerTestOntologySemanticRepo) UpdateTermFamily(context.Context, uint64, string, string, *string, *string, *[]string, *bool) (*types.OntologyTermFamily, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologySemanticRepo) DeleteTermFamily(context.Context, uint64, string, string) error {
	return types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologySemanticRepo) GetSemanticFKByID(context.Context, uint64, string, string) (*types.OntologySemanticFK, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologySemanticRepo) CreateSemanticFK(context.Context, *types.OntologySemanticFK) error {
	return nil
}
func (r *handlerTestOntologySemanticRepo) UpdateSemanticFK(context.Context, uint64, string, string, *bool, *bool, *bool) (*types.OntologySemanticFK, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologySemanticRepo) DeleteSemanticFK(context.Context, uint64, string, string) (bool, *types.OntologySemanticFK, error) {
	return false, nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologySemanticRepo) GetSQLAttributeByID(context.Context, uint64, string, string) (*types.OntologySQLAttribute, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologySemanticRepo) ListSQLAttributesFiltered(context.Context, uint64, string, string, string, string, int, int) ([]*types.OntologySQLAttribute, int, error) {
	return nil, 0, nil
}
func (r *handlerTestOntologySemanticRepo) CreateSQLAttribute(context.Context, *types.OntologySQLAttribute) error {
	return nil
}
func (r *handlerTestOntologySemanticRepo) UpdateSQLAttribute(context.Context, uint64, string, string, *string, *string, *string, *string, *bool) (*types.OntologySQLAttribute, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *handlerTestOntologySemanticRepo) DeleteSQLAttribute(context.Context, uint64, string, string) error {
	return types.ErrOntologyObjectNotFound
}

type handlerTestTaskEnqueuer struct {
	mu    sync.Mutex
	tasks []*asynq.Task
}

func (e *handlerTestTaskEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.tasks = append(e.tasks, task)
	return &asynq.TaskInfo{ID: "task-1", Queue: types.QueueOntology, Type: task.Type()}, nil
}

func newHeaderTenantOntologyRouter(h *OntologyHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.RequestID())
	r.Use(middleware.Logger())
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		rawTenant := strings.TrimSpace(c.GetHeader("X-Test-Tenant-ID"))
		if rawTenant != "" {
			tid, err := strconv.ParseUint(rawTenant, 10, 64)
			if err == nil && tid > 0 {
				ctx := types.WithCaller(c.Request.Context(), types.Caller{
					TenantID: tid,
					UserID:   "user-" + rawTenant,
					Role:     types.TenantRoleAdmin,
				})
				c.Request = c.Request.WithContext(ctx)
				c.Set(types.TenantIDContextKey.String(), tid)
			}
		}
		c.Next()
	})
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

func TestOntologySecurity_CrossTenantHTTPIsolation(t *testing.T) {
	setHandlerTestAESKey(t, "0123456789abcdef0123456789abcdef")

	dbRepo := newHandlerTestOntologyDBRepo()
	catalogRepo := &handlerTestOntologyCatalogRepo{dbRepo: dbRepo}
	semanticRepo := &handlerTestOntologySemanticRepo{}
	enqueuer := &handlerTestTaskEnqueuer{}

	dbSvc := service.NewOntologyDatabaseService(dbRepo, nil)
	compileSvc := service.NewOntologyCompileService(dbRepo, catalogRepo, enqueuer)
	compileSvc.SetSemanticRepository(semanticRepo)
	govSvc := service.NewOntologyGovernanceService(dbRepo, catalogRepo, semanticRepo, dbSvc, nil, nil)
	r := newHeaderTenantOntologyRouter(NewOntologyHandler(dbSvc, compileSvc, govSvc))

	// 租户 B (202) 创建业务数据库并植入编译产物
	createReq := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/ontology/databases",
		bytes.NewBufferString(`{"name":"tenant-b-secret-db","dialect":"postgres","host":"db-b.example.com","database_name":"finance","username":"ro","password":"TenantB-HTTP-Secret#42"}`),
	)
	createReq.Header.Set("Content-Type", "application/json")
	createReq.Header.Set("X-Test-Tenant-ID", "202")
	createW := httptest.NewRecorder()
	r.ServeHTTP(createW, createReq)
	require.Equal(t, http.StatusCreated, createW.Code, createW.Body.String())

	var createdEnv struct {
		Data interfaces.OntologyDatabaseDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createW.Body.Bytes(), &createdEnv))
	dbB := createdEnv.Data
	require.NotEmpty(t, dbB.ID)

	catalogRepo.schemas = append(catalogRepo.schemas, &types.OntologySchema{
		ID: "sch-b", TenantID: 202, DatabaseID: dbB.ID, Name: "public",
	})
	catalogRepo.tables = append(catalogRepo.tables, &types.OntologyTable{
		ID: "tbl-b", TenantID: 202, DatabaseID: dbB.ID, SchemaID: "sch-b", Name: "ledger",
	})
	semanticRepo.terms = append(semanticRepo.terms, &types.OntologyTerm{
		ID: "term-b", TenantID: 202, DatabaseID: dbB.ID, Name: "Ledger", DisplayName: "总账",
	})
	catalogRepo.runs = append(catalogRepo.runs, &types.OntologyCompilationRun{
		ID: "run-b", TenantID: 202, DatabaseID: dbB.ID, Mode: types.OntologyCompileModeFull, Status: types.OntologyCompileStatusSucceeded,
	})

	// 租户 A (101) 列举库列表不得包含租户 B 的库
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/ontology/databases", nil)
	listReq.Header.Set("X-Test-Tenant-ID", "101")
	listW := httptest.NewRecorder()
	r.ServeHTTP(listW, listReq)
	require.Equal(t, http.StatusOK, listW.Code)
	require.NotContains(t, listW.Body.String(), dbB.ID)
	require.NotContains(t, listW.Body.String(), "tenant-b-secret-db")

	// 租户 A (101) 访问租户 B 的任意单库接口均必须返回 404
	crossTenantRequests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/ontology/databases/" + dbB.ID, ""},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbB.ID, `{"description":"tampered"}`},
		{http.MethodDelete, "/api/v1/ontology/databases/" + dbB.ID, ""},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbB.ID + "/test", ""},
		{http.MethodGet, "/api/v1/ontology/databases/" + dbB.ID + "/schemas", ""},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbB.ID + "/compile", `{"mode":"full"}`},
		{http.MethodGet, "/api/v1/ontology/databases/" + dbB.ID + "/compile/status", ""},
		{http.MethodGet, "/api/v1/ontology/databases/" + dbB.ID + "/catalog", ""},
		{http.MethodGet, "/api/v1/ontology/databases/" + dbB.ID + "/terms", ""},
	}
	for _, tc := range crossTenantRequests {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("X-Test-Tenant-ID", "101")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusNotFound, w.Code, "tenant 101 %s %s -> %s", tc.method, tc.path, w.Body.String())
	}
	require.Empty(t, enqueuer.tasks, "cross-tenant compile trigger must not enqueue any task")

	// 确认租户 B 数据完好无损且本租户访问正常返回 200
	storedB, err := dbRepo.GetByID(context.Background(), 202, dbB.ID)
	require.NoError(t, err)
	require.Empty(t, storedB.Description)

	for _, path := range []string{
		"/api/v1/ontology/databases/" + dbB.ID,
		"/api/v1/ontology/databases/" + dbB.ID + "/compile/status",
		"/api/v1/ontology/databases/" + dbB.ID + "/catalog",
		"/api/v1/ontology/databases/" + dbB.ID + "/terms",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("X-Test-Tenant-ID", "202")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, "tenant 202 GET %s -> %s", path, w.Body.String())
	}
}

func TestOntologySecurity_CredentialRedactionInHTTPAndLogs(t *testing.T) {
	setHandlerTestAESKey(t, "0123456789abcdef0123456789abcdef")

	var logBuf handlerLockedBuffer
	logger.SetOutput(&logBuf)
	t.Cleanup(func() {
		logger.SetOutput(os.Stdout)
	})

	secret1 := `TopS3cr3t"TailPartA!@2026`
	secret2 := `Rotated"TailPartB#2026`
	testSecret := `Unsaved"TailPartC$2026`
	dbRepo := newHandlerTestOntologyDBRepo()
	catalogRepo := &handlerTestOntologyCatalogRepo{dbRepo: dbRepo}
	enqueuer := &handlerTestTaskEnqueuer{}

	dbSvc := service.NewOntologyDatabaseService(dbRepo, nil)
	compileSvc := service.NewOntologyCompileService(dbRepo, catalogRepo, enqueuer)
	r := newHeaderTenantOntologyRouter(NewOntologyHandler(dbSvc, compileSvc, nil))

	// 1. 创建数据库连接（携带含 JSON 转义引号 \" 的密码，经过生产 middleware.Logger）
	createBody, err := json.Marshal(map[string]any{
		"name":          "cred-check",
		"dialect":       types.OntologyDialectPostgres,
		"host":          "db.example.com",
		"database_name": "analytics",
		"username":      "ro",
		"password":      secret1,
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases", bytes.NewReader(createBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Tenant-ID", "101")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code)

	var env struct {
		Data interfaces.OntologyDatabaseDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	dbID := env.Data.ID
	stored, err := dbRepo.GetByID(context.Background(), 101, dbID)
	require.NoError(t, err)
	cipher1 := stored.ConnectionCiphertext
	require.True(t, strings.HasPrefix(cipher1, utils.EncPrefix))
	require.NotContains(t, cipher1, secret1)

	assertBodyClean := func(label, body string) {
		t.Helper()
		for _, fragment := range []string{
			secret1, url.QueryEscape(secret1), url.PathEscape(secret1), "TailPartA", "TopS3cr3t",
			secret2, url.QueryEscape(secret2), url.PathEscape(secret2), "TailPartB",
			testSecret, url.QueryEscape(testSecret), url.PathEscape(testSecret), "TailPartC",
			cipher1, utils.EncPrefix, "connection_ciphertext",
		} {
			require.NotContains(t, body, fragment, "%s exposed sensitive fragment %q", label, fragment)
		}
	}
	assertBodyClean("POST /databases", w.Body.String())

	// 2. GET 列表与详情
	for _, path := range []string{"/api/v1/ontology/databases", "/api/v1/ontology/databases/" + dbID} {
		getReq := httptest.NewRequest(http.MethodGet, path, nil)
		getReq.Header.Set("X-Test-Tenant-ID", "101")
		getW := httptest.NewRecorder()
		r.ServeHTTP(getW, getReq)
		require.Equal(t, http.StatusOK, getW.Code)
		assertBodyClean("GET "+path, getW.Body.String())
	}

	// 3. 空密码更新保留原密文，轮换密码（含引号）更新生成新密文，响应均脱敏
	rotateBody, err := json.Marshal(map[string]any{"password": secret2})
	require.NoError(t, err)
	for _, body := range [][]byte{[]byte(`{"password":"","description":"keep"}`), rotateBody} {
		putReq := httptest.NewRequest(http.MethodPut, "/api/v1/ontology/databases/"+dbID, bytes.NewReader(body))
		putReq.Header.Set("Content-Type", "application/json")
		putReq.Header.Set("X-Test-Tenant-ID", "101")
		putW := httptest.NewRecorder()
		r.ServeHTTP(putW, putReq)
		require.Equal(t, http.StatusOK, putW.Code)
		assertBodyClean("PUT /databases/:id", putW.Body.String())
	}
	storedAfterRotate, err := dbRepo.GetByID(context.Background(), 101, dbID)
	require.NoError(t, err)
	cipher2 := storedAfterRotate.ConnectionCiphertext
	require.NotEqual(t, cipher1, cipher2)

	// 3b. 未保存连接测试端点同样走生产 middleware.Logger 并跳过请求体日志
	testBody, err := json.Marshal(map[string]any{
		"dialect":       types.OntologyDialectPostgres,
		"host":          "127.0.0.1",
		"database_name": "analytics",
		"username":      "ro",
		"password":      testSecret,
	})
	require.NoError(t, err)
	testReq := httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases/test", bytes.NewReader(testBody))
	testReq.Header.Set("Content-Type", "application/json")
	testReq.Header.Set("X-Test-Tenant-ID", "101")
	testW := httptest.NewRecorder()
	r.ServeHTTP(testW, testReq)
	require.Equal(t, http.StatusOK, testW.Code)
	assertBodyClean("POST /databases/test", testW.Body.String())

	// 4. 失败编译任务同时包含明文密码、URL 编码密码与密文，GET /compile/status 必须全部脱敏
	run := &types.OntologyCompilationRun{
		ID:         "run-leak-check",
		TenantID:   101,
		DatabaseID: dbID,
		Mode:       types.OntologyCompileModeFull,
		Status:     types.OntologyCompileStatusPending,
	}
	require.NoError(t, catalogRepo.CreateCompilationRun(context.Background(), run))
	compileSvc.SetPipeline(func(context.Context, interfaces.OntologyCompileRequest, interfaces.OntologyCompileProgressReporter) (types.JSONMap, error) {
		return nil, &os.PathError{
			Op:   "open",
			Path: cipher2 + " plain=" + secret2 + " url=" + url.QueryEscape(secret2),
			Err:  os.ErrPermission,
		}
	})
	payload, err := json.Marshal(types.OntologyCompilePayload{
		TenantID: 101, DatabaseID: dbID, RunID: run.ID, Mode: types.OntologyCompileModeFull,
	})
	require.NoError(t, err)
	_ = compileSvc.Handle(context.Background(), asynq.NewTask(types.TypeOntologyCompile, payload))

	statusReq := httptest.NewRequest(http.MethodGet, "/api/v1/ontology/databases/"+dbID+"/compile/status", nil)
	statusReq.Header.Set("X-Test-Tenant-ID", "101")
	statusW := httptest.NewRecorder()
	r.ServeHTTP(statusW, statusReq)
	require.Equal(t, http.StatusOK, statusW.Code)
	require.NotContains(t, statusW.Body.String(), cipher2)
	require.Contains(t, statusW.Body.String(), "[REDACTED]")
	assertBodyClean("GET /compile/status", statusW.Body.String())

	logs := logBuf.String()
	require.NotContains(t, logs, cipher2)
	assertBodyClean("LoggerOutput", logs)
	require.Contains(t, logs, "/api/v1/ontology/databases")
	require.NotContains(t, logs, "request_body", "credential route must skip request body logging")
	require.NotContains(t, logs, "response_body", "credential route must skip response body logging")
}

func TestOntologySecurity_SSRFStrictModeHTTPTestEndpoint(t *testing.T) {
	origDBAllowlist, hadDBAllowlist := os.LookupEnv("WEKNORA_ONTOLOGY_DB_ALLOWLIST")
	origSSRFWhitelist, hadSSRFWhitelist := os.LookupEnv("SSRF_WHITELIST")
	t.Cleanup(func() {
		if hadDBAllowlist {
			_ = os.Setenv("WEKNORA_ONTOLOGY_DB_ALLOWLIST", origDBAllowlist)
		} else {
			_ = os.Unsetenv("WEKNORA_ONTOLOGY_DB_ALLOWLIST")
		}
		if hadSSRFWhitelist {
			_ = os.Setenv("SSRF_WHITELIST", origSSRFWhitelist)
		} else {
			_ = os.Unsetenv("SSRF_WHITELIST")
		}
		utils.ResetSSRFWhitelistForTest()
	})
	_ = os.Unsetenv("WEKNORA_ONTOLOGY_DB_ALLOWLIST")
	_ = os.Unsetenv("SSRF_WHITELIST")
	utils.ResetSSRFWhitelistForTest()

	var logBuf handlerLockedBuffer
	logger.SetOutput(&logBuf)
	t.Cleanup(func() {
		logger.SetOutput(os.Stdout)
	})

	dbRepo := newHandlerTestOntologyDBRepo()
	catalogRepo := &handlerTestOntologyCatalogRepo{dbRepo: dbRepo}
	dbSvc := service.NewOntologyDatabaseService(dbRepo, nil)
	compileSvc := service.NewOntologyCompileService(dbRepo, catalogRepo, &handlerTestTaskEnqueuer{})
	r := newHeaderTenantOntologyRouter(NewOntologyHandler(dbSvc, compileSvc, nil))

	secret := "SSRF-Secret-999"
	hosts := []string{"127.0.0.1", "169.254.169.254", "10.0.0.1", "localhost", "::1"}
	for _, dialect := range []string{types.OntologyDialectPostgres, types.OntologyDialectMySQL} {
		for _, host := range hosts {
			body, err := json.Marshal(map[string]any{
				"dialect":       dialect,
				"host":          host,
				"database_name": "analytics",
				"username":      "ro",
				"password":      secret,
			})
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases/test", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-Tenant-ID", "101")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code, "%s %s -> %s", dialect, host, w.Body.String())
			require.NotContains(t, w.Body.String(), secret)

			var resp struct {
				Success bool                                    `json:"success"`
				Data    interfaces.OntologyConnectionTestResult `json:"data"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			require.True(t, resp.Success)
			require.False(t, resp.Data.OK, "expected %s %s to be blocked", dialect, host)
			msgLower := strings.ToLower(resp.Data.Message)
			require.True(
				t,
				strings.Contains(msgLower, "blocked") || strings.Contains(msgLower, "restricted"),
				"unexpected message for %s %s: %s",
				dialect,
				host,
				resp.Data.Message,
			)
		}
	}

	require.NotContains(t, logBuf.String(), secret)
}

func TestOntologySecurity_LiteModeEndpointsAndSystemCapabilities(t *testing.T) {
	sqliteDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := sqliteDB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	dbRepo := repository.NewOntologyDatabaseRepository(sqliteDB)
	catalogRepo := repository.NewOntologyCatalogRepository(sqliteDB)
	semanticRepo := repository.NewOntologySemanticRepository(sqliteDB)
	dbSvc := service.NewOntologyDatabaseService(dbRepo, nil)
	compileSvc := service.NewOntologyCompileService(dbRepo, catalogRepo, &handlerTestTaskEnqueuer{})
	compileSvc.SetSemanticRepository(semanticRepo)
	govSvc := service.NewOntologyGovernanceService(dbRepo, catalogRepo, semanticRepo, dbSvc, nil, nil)

	h := NewOntologyHandler(dbSvc, compileSvc, govSvc)
	require.False(t, h.IsAvailable())

	r := newHeaderTenantOntologyRouter(h)
	allEndpoints := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/ontology/databases", ""},
		{http.MethodPost, "/api/v1/ontology/databases", `{"name":"x"}`},
		{http.MethodPost, "/api/v1/ontology/databases/test", `{"dialect":"postgres"}`},
		{http.MethodGet, "/api/v1/ontology/databases/db-1", ""},
		{http.MethodPut, "/api/v1/ontology/databases/db-1", `{"description":"x"}`},
		{http.MethodDelete, "/api/v1/ontology/databases/db-1", ""},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/test", ""},
		{http.MethodGet, "/api/v1/ontology/databases/db-1/schemas", ""},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/compile", `{"mode":"incremental"}`},
		{http.MethodGet, "/api/v1/ontology/databases/db-1/compile/status", ""},
		{http.MethodGet, "/api/v1/ontology/databases/db-1/catalog", ""},
		{http.MethodGet, "/api/v1/ontology/databases/db-1/terms", ""},
		{http.MethodGet, "/api/v1/ontology/databases/db-1/graph", ""},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/tables/t1", `{"description":"x"}`},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/columns/c1", `{"description":"x"}`},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/terms/tm1", `{"display_name":"x"}`},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/column-attributes/ca1", `{"name":"x"}`},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/semantic-fks", `{"source_column_id":"c1","target_column_id":"c2"}`},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/semantic-fks/fk1", `{"is_default_join":true}`},
		{http.MethodDelete, "/api/v1/ontology/databases/db-1/semantic-fks/fk1", ""},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/term-families", `{"name":"f"}`},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/term-families/fm1", `{"name":"f"}`},
		{http.MethodDelete, "/api/v1/ontology/databases/db-1/term-families/fm1", ""},
		{http.MethodGet, "/api/v1/ontology/databases/db-1/sql-attributes", ""},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/sql-attributes", `{"term_id":"tm1","name":"m","sql_expression":"COUNT(*)"}`},
		{http.MethodPost, "/api/v1/ontology/databases/db-1/sql-attributes/validate", `{"sql_expression":"SELECT 1"}`},
		{http.MethodPut, "/api/v1/ontology/databases/db-1/sql-attributes/sa1", `{"name":"m"}`},
		{http.MethodDelete, "/api/v1/ontology/databases/db-1/sql-attributes/sa1", ""},
	}
	for _, tc := range allEndpoints {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("X-Test-Tenant-ID", "101")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusServiceUnavailable, w.Code, "Lite mode %s %s -> %s", tc.method, tc.path, w.Body.String())
	}

	// 验证 /system/capabilities 在 Lite 模式下明确关闭 ontology 入口
	sysHandler := &SystemHandler{}
	sysHandler.BindDeploymentCapabilities(BuildDeploymentCapabilities("lite", DeploymentFeatureAvailability{
		Ontology: h.IsAvailable(),
		Agents:   true,
	}))
	capEngine := gin.New()
	capEngine.GET("/api/v1/system/capabilities", sysHandler.GetDeploymentCapabilities)

	capReq := httptest.NewRequest(http.MethodGet, "/api/v1/system/capabilities", nil)
	capW := httptest.NewRecorder()
	capEngine.ServeHTTP(capW, capReq)
	require.Equal(t, http.StatusOK, capW.Code)

	var capResp struct {
		Code int                        `json:"code"`
		Data DeploymentCapabilitiesData `json:"data"`
	}
	require.NoError(t, json.Unmarshal(capW.Body.Bytes(), &capResp))
	require.Equal(t, "lite", capResp.Data.Edition)
	require.False(t, capResp.Data.Capabilities["ontology"].Supported)
	require.Equal(t, "not_supported_in_lite", capResp.Data.Capabilities["ontology"].Reason)
	require.True(t, capResp.Data.Capabilities["agents"].Supported)
}

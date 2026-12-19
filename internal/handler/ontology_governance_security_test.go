package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// govSecCatalogRepo 为安全回归测试提供严格校验 tenant_id + database_id 的物理目录仓储实现。
type govSecCatalogRepo struct {
	mu      sync.Mutex
	schemas map[string]*types.OntologySchema
	tables  map[string]*types.OntologyTable
	columns map[string]*types.OntologyColumn
	fks     []*types.OntologyForeignKey
	runs    []*types.OntologyCompilationRun
}

func newGovSecCatalogRepo() *govSecCatalogRepo {
	return &govSecCatalogRepo{
		schemas: make(map[string]*types.OntologySchema),
		tables:  make(map[string]*types.OntologyTable),
		columns: make(map[string]*types.OntologyColumn),
	}
}

func (r *govSecCatalogRepo) IsAvailable() bool { return true }

func (r *govSecCatalogRepo) ListSchemas(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologySchema, error) {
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
func (r *govSecCatalogRepo) GetSchemaByID(_ context.Context, tenantID uint64, databaseID, schemaID string) (*types.OntologySchema, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.schemas[schemaID]
	if !ok || s.TenantID != tenantID || s.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *s
	return &cp, nil
}
func (r *govSecCatalogRepo) UpsertSchema(_ context.Context, s *types.OntologySchema) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *s
	r.schemas[cp.ID] = &cp
	return nil
}
func (r *govSecCatalogRepo) DeleteSchemasNotIn(context.Context, uint64, string, []string) error {
	return nil
}
func (r *govSecCatalogRepo) ListTables(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTable, error) {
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
func (r *govSecCatalogRepo) GetTableByID(_ context.Context, tenantID uint64, tableID string) (*types.OntologyTable, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	tbl, ok := r.tables[tableID]
	if !ok || tbl.TenantID != tenantID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *tbl
	return &cp, nil
}
func (r *govSecCatalogRepo) UpdateTableGovernance(
	_ context.Context,
	tenantID uint64,
	databaseID, tableID string,
	description *string,
	descriptionCertified *bool,
	isJunctionTable *bool,
) (*types.OntologyTable, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	tbl, ok := r.tables[tableID]
	if !ok || tbl.TenantID != tenantID || tbl.DatabaseID != databaseID {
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
	return &cp, nil
}
func (r *govSecCatalogRepo) UpsertTable(_ context.Context, tbl *types.OntologyTable) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *tbl
	r.tables[cp.ID] = &cp
	return nil
}
func (r *govSecCatalogRepo) DeleteTablesNotIn(context.Context, uint64, string, []string) error {
	return nil
}
func (r *govSecCatalogRepo) ListColumnsByTable(_ context.Context, tenantID uint64, tableID string) ([]*types.OntologyColumn, error) {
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
func (r *govSecCatalogRepo) ListColumnsByDatabase(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumn, error) {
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
func (r *govSecCatalogRepo) GetColumnByID(_ context.Context, tenantID uint64, databaseID, columnID string) (*types.OntologyColumn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	col, ok := r.columns[columnID]
	if !ok || col.TenantID != tenantID || col.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *col
	return &cp, nil
}
func (r *govSecCatalogRepo) UpdateColumnGovernance(
	_ context.Context,
	tenantID uint64,
	databaseID, columnID string,
	patch *interfaces.OntologyColumnGovernancePatch,
) (*types.OntologyColumn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	col, ok := r.columns[columnID]
	if !ok || col.TenantID != tenantID || col.DatabaseID != databaseID {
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
func (r *govSecCatalogRepo) UpsertColumn(_ context.Context, col *types.OntologyColumn) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *col
	r.columns[cp.ID] = &cp
	return nil
}
func (r *govSecCatalogRepo) UpdateColumnProfile(context.Context, *types.OntologyColumn) error {
	return nil
}
func (r *govSecCatalogRepo) DeleteColumnsNotIn(context.Context, uint64, string, []string) error {
	return nil
}
func (r *govSecCatalogRepo) ListForeignKeys(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyForeignKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyForeignKey
	for _, fk := range r.fks {
		if fk.TenantID == tenantID && fk.DatabaseID == databaseID {
			cp := *fk
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (r *govSecCatalogRepo) UpsertForeignKey(context.Context, *types.OntologyForeignKey) error {
	return nil
}
func (r *govSecCatalogRepo) DeleteStaleForeignKeys(context.Context, uint64, string, time.Time) error {
	return nil
}
func (r *govSecCatalogRepo) TryStartCompilationRun(context.Context, *types.OntologyCompilationRun) error {
	return nil
}
func (r *govSecCatalogRepo) CreateCompilationRun(context.Context, *types.OntologyCompilationRun) error {
	return nil
}
func (r *govSecCatalogRepo) GetCompilationRunByID(context.Context, uint64, string) (*types.OntologyCompilationRun, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *govSecCatalogRepo) GetActiveCompilationRun(context.Context, uint64, string) (*types.OntologyCompilationRun, error) {
	return nil, nil
}
func (r *govSecCatalogRepo) UpdateCompilationRun(context.Context, *types.OntologyCompilationRun) error {
	return nil
}
func (r *govSecCatalogRepo) GetLatestCompilationRun(context.Context, uint64, string) (*types.OntologyCompilationRun, error) {
	return nil, nil
}
func (r *govSecCatalogRepo) ListCompilationRuns(context.Context, uint64, string, int) ([]*types.OntologyCompilationRun, error) {
	return nil, nil
}

// govSecSemanticRepo 为安全回归测试提供严格校验 tenant_id + database_id 的语义治理与标准指标仓储实现。
type govSecSemanticRepo struct {
	mu          sync.Mutex
	terms       map[string]*types.OntologyTerm
	tableTerms  []*types.OntologyTableTerm
	colAttrs    map[string]*types.OntologyColumnAttribute
	families    map[string]*types.OntologyTermFamily
	semanticFKs map[string]*types.OntologySemanticFK
	sqlAttrs    map[string]*types.OntologySQLAttribute
}

func newGovSecSemanticRepo() *govSecSemanticRepo {
	return &govSecSemanticRepo{
		terms:       make(map[string]*types.OntologyTerm),
		colAttrs:    make(map[string]*types.OntologyColumnAttribute),
		families:    make(map[string]*types.OntologyTermFamily),
		semanticFKs: make(map[string]*types.OntologySemanticFK),
		sqlAttrs:    make(map[string]*types.OntologySQLAttribute),
	}
}

func (r *govSecSemanticRepo) IsAvailable() bool { return true }
func (r *govSecSemanticRepo) HasNonFallbackTermForTable(context.Context, uint64, string) (bool, error) {
	return false, nil
}
func (r *govSecSemanticRepo) ResetTableUncertifiedSemantics(context.Context, uint64, string, string) error {
	return nil
}
func (r *govSecSemanticRepo) SetTableJunctionFlag(context.Context, uint64, string, bool) error {
	return nil
}
func (r *govSecSemanticRepo) UpdateColumnSemantics(context.Context, uint64, string, string, bool) error {
	return nil
}
func (r *govSecSemanticRepo) UpsertTableTerm(_ context.Context, _ string, term *types.OntologyTerm) (*types.OntologyTerm, error) {
	return term, nil
}
func (r *govSecSemanticRepo) UpsertColumnAttribute(context.Context, *types.OntologyColumnAttribute) error {
	return nil
}
func (r *govSecSemanticRepo) ListTerms(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTerm, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyTerm
	for _, tm := range r.terms {
		if tm.TenantID == tenantID && tm.DatabaseID == databaseID {
			cp := *tm
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (r *govSecSemanticRepo) GetTermByID(_ context.Context, tenantID uint64, databaseID, termID string) (*types.OntologyTerm, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	tm, ok := r.terms[termID]
	if !ok || tm.TenantID != tenantID || tm.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *tm
	return &cp, nil
}
func (r *govSecSemanticRepo) UpdateTermGovernance(
	_ context.Context,
	tenantID uint64,
	databaseID, termID string,
	displayName *string,
	description *string,
	synonyms *[]string,
	certified *bool,
) (*types.OntologyTerm, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	tm, ok := r.terms[termID]
	if !ok || tm.TenantID != tenantID || tm.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if displayName != nil {
		tm.DisplayName = *displayName
	}
	if description != nil {
		tm.Description = *description
	}
	if synonyms != nil {
		tm.Synonyms = append(types.OntologyStringList{}, (*synonyms)...)
	}
	if certified != nil {
		tm.Certified = *certified
	}
	cp := *tm
	return &cp, nil
}
func (r *govSecSemanticRepo) ListTableTerms(_ context.Context, tenantID uint64, _ string) ([]*types.OntologyTableTerm, error) {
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
func (r *govSecSemanticRepo) ListColumnAttributes(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumnAttribute, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyColumnAttribute
	for _, a := range r.colAttrs {
		if a.TenantID == tenantID && a.DatabaseID == databaseID {
			cp := *a
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (r *govSecSemanticRepo) GetColumnAttributeByID(_ context.Context, tenantID uint64, databaseID, attrID string) (*types.OntologyColumnAttribute, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.colAttrs[attrID]
	if !ok || a.TenantID != tenantID || a.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *a
	return &cp, nil
}
func (r *govSecSemanticRepo) UpdateColumnAttributeGovernance(
	_ context.Context,
	tenantID uint64,
	databaseID, attrID string,
	name *string,
	description *string,
	certified *bool,
) (*types.OntologyColumnAttribute, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.colAttrs[attrID]
	if !ok || a.TenantID != tenantID || a.DatabaseID != databaseID {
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
func (r *govSecSemanticRepo) UpdateColumnAttributeDescription(context.Context, uint64, string, string) error {
	return nil
}
func (r *govSecSemanticRepo) ListTermFamilies(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTermFamily, error) {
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
func (r *govSecSemanticRepo) GetTermFamilyByID(_ context.Context, tenantID uint64, databaseID, familyID string) (*types.OntologyTermFamily, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.families[familyID]
	if !ok || f.TenantID != tenantID || f.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *f
	return &cp, nil
}
func (r *govSecSemanticRepo) CreateTermFamily(_ context.Context, fam *types.OntologyTermFamily) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *fam
	r.families[cp.ID] = &cp
	return nil
}
func (r *govSecSemanticRepo) UpdateTermFamily(
	_ context.Context,
	tenantID uint64,
	databaseID, familyID string,
	name *string,
	pattern *string,
	termIDs *[]string,
	certified *bool,
) (*types.OntologyTermFamily, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.families[familyID]
	if !ok || f.TenantID != tenantID || f.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if name != nil {
		f.Name = *name
	}
	if pattern != nil {
		f.Pattern = *pattern
	}
	if termIDs != nil {
		f.TermIDs = append(types.OntologyStringList{}, (*termIDs)...)
	}
	if certified != nil {
		f.Certified = *certified
	}
	cp := *f
	return &cp, nil
}
func (r *govSecSemanticRepo) DeleteTermFamily(_ context.Context, tenantID uint64, databaseID, familyID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.families[familyID]
	if !ok || f.TenantID != tenantID || f.DatabaseID != databaseID {
		return types.ErrOntologyObjectNotFound
	}
	delete(r.families, familyID)
	return nil
}
func (r *govSecSemanticRepo) ReplaceTermFamilies(context.Context, uint64, string, []*types.OntologyTermFamily) error {
	return nil
}
func (r *govSecSemanticRepo) ListSemanticFKs(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologySemanticFK, error) {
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
func (r *govSecSemanticRepo) GetSemanticFKByID(_ context.Context, tenantID uint64, databaseID, fkID string) (*types.OntologySemanticFK, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fk, ok := r.semanticFKs[fkID]
	if !ok || fk.TenantID != tenantID || fk.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *fk
	return &cp, nil
}
func (r *govSecSemanticRepo) CreateSemanticFK(_ context.Context, fk *types.OntologySemanticFK) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *fk
	r.semanticFKs[cp.ID] = &cp
	return nil
}
func (r *govSecSemanticRepo) UpdateSemanticFK(
	_ context.Context,
	tenantID uint64,
	databaseID, fkID string,
	isDefaultJoin *bool,
	certified *bool,
	isRejected *bool,
) (*types.OntologySemanticFK, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fk, ok := r.semanticFKs[fkID]
	if !ok || fk.TenantID != tenantID || fk.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if isDefaultJoin != nil {
		fk.IsDefaultJoin = *isDefaultJoin
	}
	if certified != nil {
		fk.Certified = *certified
	}
	if isRejected != nil {
		fk.IsRejected = *isRejected
	}
	cp := *fk
	return &cp, nil
}
func (r *govSecSemanticRepo) DeleteSemanticFK(_ context.Context, tenantID uint64, databaseID, fkID string) (bool, *types.OntologySemanticFK, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fk, ok := r.semanticFKs[fkID]
	if !ok || fk.TenantID != tenantID || fk.DatabaseID != databaseID {
		return false, nil, types.ErrOntologyObjectNotFound
	}
	if fk.SourceType == types.OntologyFKSourceManual {
		delete(r.semanticFKs, fkID)
		return true, nil, nil
	}
	fk.IsRejected = true
	fk.IsDefaultJoin = false
	cp := *fk
	return false, &cp, nil
}
func (r *govSecSemanticRepo) ReplaceSemanticFKs(context.Context, uint64, string, []*types.OntologySemanticFK) error {
	return nil
}
func (r *govSecSemanticRepo) ListSQLAttributes(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologySQLAttribute, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologySQLAttribute
	for _, sa := range r.sqlAttrs {
		if sa.TenantID == tenantID && sa.DatabaseID == databaseID {
			cp := *sa
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (r *govSecSemanticRepo) GetSQLAttributeByID(_ context.Context, tenantID uint64, databaseID, attrID string) (*types.OntologySQLAttribute, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sa, ok := r.sqlAttrs[attrID]
	if !ok || sa.TenantID != tenantID || sa.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *sa
	return &cp, nil
}
func (r *govSecSemanticRepo) ListSQLAttributesFiltered(
	ctx context.Context,
	tenantID uint64,
	databaseID, termID, certifiedFilter, search string,
	page, pageSize int,
) ([]*types.OntologySQLAttribute, int, error) {
	all, _ := r.ListSQLAttributes(ctx, tenantID, databaseID)
	var out []*types.OntologySQLAttribute
	for _, sa := range all {
		if termID != "" && sa.TermID != termID {
			continue
		}
		if certifiedFilter == "certified" && !sa.Certified {
			continue
		}
		if certifiedFilter == "draft" && sa.Certified {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(sa.Name), strings.ToLower(search)) {
			continue
		}
		out = append(out, sa)
	}
	return out, len(out), nil
}
func (r *govSecSemanticRepo) CreateSQLAttribute(_ context.Context, sa *types.OntologySQLAttribute) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *sa
	r.sqlAttrs[cp.ID] = &cp
	return nil
}
func (r *govSecSemanticRepo) UpdateSQLAttribute(
	_ context.Context,
	tenantID uint64,
	databaseID, attrID string,
	termID, name, description, sqlExpression *string,
	certified *bool,
) (*types.OntologySQLAttribute, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sa, ok := r.sqlAttrs[attrID]
	if !ok || sa.TenantID != tenantID || sa.DatabaseID != databaseID {
		return nil, types.ErrOntologyObjectNotFound
	}
	if termID != nil {
		sa.TermID = *termID
	}
	if name != nil {
		sa.Name = *name
	}
	if description != nil {
		sa.Description = *description
	}
	if sqlExpression != nil {
		sa.SQLExpression = *sqlExpression
	}
	if certified != nil {
		sa.Certified = *certified
	}
	cp := *sa
	return &cp, nil
}
func (r *govSecSemanticRepo) DeleteSQLAttribute(_ context.Context, tenantID uint64, databaseID, attrID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	sa, ok := r.sqlAttrs[attrID]
	if !ok || sa.TenantID != tenantID || sa.DatabaseID != databaseID {
		return types.ErrOntologyObjectNotFound
	}
	delete(r.sqlAttrs, attrID)
	return nil
}

type govSecFixture struct {
	router       *gin.Engine
	dbRepo       *handlerTestOntologyDBRepo
	catalogRepo  *govSecCatalogRepo
	semanticRepo *govSecSemanticRepo
	dbA          *types.OntologyDatabase
	dbB          *types.OntologyDatabase
	dbTenantB    *types.OntologyDatabase
}

func setupGovSecurityFixture(t *testing.T) *govSecFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	setHandlerTestAESKey(t, "0123456789abcdef0123456789abcdef")

	dbRepo := newHandlerTestOntologyDBRepo()
	catalogRepo := newGovSecCatalogRepo()
	semanticRepo := newGovSecSemanticRepo()
	enqueuer := &handlerTestTaskEnqueuer{}

	dbSvc := service.NewOntologyDatabaseService(dbRepo, nil)
	compileSvc := service.NewOntologyCompileService(dbRepo, catalogRepo, enqueuer)
	compileSvc.SetSemanticRepository(semanticRepo)
	govSvc := service.NewOntologyGovernanceService(dbRepo, catalogRepo, semanticRepo, dbSvc, nil, nil)
	h := NewOntologyHandler(dbSvc, compileSvc, govSvc)

	enableRBAC := true
	cfg := &config.Config{
		Tenant: &config.TenantConfig{EnableRBAC: &enableRBAC},
	}

	r := gin.New()
	r.Use(middleware.RequestID())
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		tid := uint64(101)
		if raw := strings.TrimSpace(c.GetHeader("X-Test-Tenant-ID")); raw != "" {
			if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil && parsed > 0 {
				tid = parsed
			}
		}
		role := types.TenantRoleAdmin
		if rawRole := strings.TrimSpace(c.GetHeader("X-Test-Role")); rawRole != "" {
			role = types.TenantRole(rawRole)
		}
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: tid,
			UserID:   fmt.Sprintf("user-%d", tid),
			Role:     role,
		})
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), tid)
		c.Next()
	})

	viewerGuard := middleware.RequireRole(types.TenantRoleViewer, cfg)
	adminGuard := middleware.RequireRole(types.TenantRoleAdmin, cfg)
	v1 := r.Group("/api/v1/ontology/databases")
	{
		v1.GET("/:id/graph", viewerGuard, h.GetGraph)
		v1.PUT("/:id/tables/:table_id", adminGuard, h.UpdateTable)
		v1.PUT("/:id/columns/:column_id", adminGuard, h.UpdateColumn)
		v1.PUT("/:id/terms/:term_id", adminGuard, h.UpdateTerm)
		v1.PUT("/:id/column-attributes/:attr_id", adminGuard, h.UpdateColumnAttribute)
		v1.POST("/:id/semantic-fks", adminGuard, h.CreateManualSemanticFK)
		v1.PUT("/:id/semantic-fks/:fk_id", adminGuard, h.UpdateSemanticFK)
		v1.DELETE("/:id/semantic-fks/:fk_id", adminGuard, h.DeleteSemanticFK)
		v1.POST("/:id/term-families", adminGuard, h.CreateTermFamily)
		v1.PUT("/:id/term-families/:family_id", adminGuard, h.UpdateTermFamily)
		v1.DELETE("/:id/term-families/:family_id", adminGuard, h.DeleteTermFamily)
		v1.GET("/:id/sql-attributes", viewerGuard, h.ListSQLAttributes)
		v1.POST("/:id/sql-attributes", adminGuard, h.CreateSQLAttribute)
		v1.POST("/:id/sql-attributes/validate", adminGuard, h.ValidateSQLAttribute)
		v1.PUT("/:id/sql-attributes/:attr_id", adminGuard, h.UpdateSQLAttribute)
		v1.DELETE("/:id/sql-attributes/:attr_id", adminGuard, h.DeleteSQLAttribute)
	}

	seedDBGraphObjects := func(tenantID uint64, dbID, prefix string) *types.OntologyDatabase {
		db := &types.OntologyDatabase{
			ID: dbID, TenantID: tenantID, Name: "db-" + prefix, Dialect: types.OntologyDialectPostgres,
			Host: "db.internal", Port: 5432, DatabaseName: prefix, Username: "ro",
		}
		require.NoError(t, dbRepo.Create(context.Background(), db))

		schemaID := "sch-" + prefix
		tblOrdersID := "tbl-" + prefix + "-orders"
		tblCustID := "tbl-" + prefix + "-customers"
		colOrdID := "col-" + prefix + "-ord-id"
		colOrdCustID := "col-" + prefix + "-ord-cust"
		colOrdAmtID := "col-" + prefix + "-ord-amt"
		colCustID := "col-" + prefix + "-cust-id"
		termID := "term-" + prefix + "-order"
		colAttrID := "ca-" + prefix + "-amt"
		fkID := "fk-" + prefix + "-ord-cust"
		famID := "fam-" + prefix + "-orders"
		saID := "sa-" + prefix + "-gmv"

		catalogRepo.schemas[schemaID] = &types.OntologySchema{ID: schemaID, TenantID: tenantID, DatabaseID: dbID, Name: "public"}
		catalogRepo.tables[tblOrdersID] = &types.OntologyTable{ID: tblOrdersID, TenantID: tenantID, DatabaseID: dbID, SchemaID: schemaID, Name: "orders", Description: "orig-" + prefix}
		catalogRepo.tables[tblCustID] = &types.OntologyTable{ID: tblCustID, TenantID: tenantID, DatabaseID: dbID, SchemaID: schemaID, Name: "customers"}
		catalogRepo.columns[colOrdID] = &types.OntologyColumn{ID: colOrdID, TenantID: tenantID, DatabaseID: dbID, TableID: tblOrdersID, Name: "id", DataType: "bigint", OrdinalPosition: 1}
		catalogRepo.columns[colOrdCustID] = &types.OntologyColumn{ID: colOrdCustID, TenantID: tenantID, DatabaseID: dbID, TableID: tblOrdersID, Name: "customer_id", DataType: "bigint", OrdinalPosition: 2}
		catalogRepo.columns[colOrdAmtID] = &types.OntologyColumn{ID: colOrdAmtID, TenantID: tenantID, DatabaseID: dbID, TableID: tblOrdersID, Name: "amount", DataType: "numeric", OrdinalPosition: 3}
		catalogRepo.columns[colCustID] = &types.OntologyColumn{ID: colCustID, TenantID: tenantID, DatabaseID: dbID, TableID: tblCustID, Name: "id", DataType: "bigint", OrdinalPosition: 1}

		semanticRepo.terms[termID] = &types.OntologyTerm{ID: termID, TenantID: tenantID, DatabaseID: dbID, Name: "Order", DisplayName: "订单-" + prefix}
		semanticRepo.tableTerms = append(semanticRepo.tableTerms, &types.OntologyTableTerm{TenantID: tenantID, TableID: tblOrdersID, TermID: termID})
		semanticRepo.colAttrs[colAttrID] = &types.OntologyColumnAttribute{ID: colAttrID, TenantID: tenantID, DatabaseID: dbID, TermID: termID, ColumnID: colOrdAmtID, Name: "OrderAmount"}
		semanticRepo.semanticFKs[fkID] = &types.OntologySemanticFK{
			ID: fkID, TenantID: tenantID, DatabaseID: dbID, SourceColumnID: colOrdCustID, TargetColumnID: colCustID, SourceType: types.OntologyFKSourceInferred,
		}
		semanticRepo.families[famID] = &types.OntologyTermFamily{
			ID: famID, TenantID: tenantID, DatabaseID: dbID, Name: "fam-" + prefix, TermIDs: types.OntologyStringList{termID},
		}
		semanticRepo.sqlAttrs[saID] = &types.OntologySQLAttribute{
			ID: saID, TenantID: tenantID, DatabaseID: dbID, TermID: termID, Name: "GMV-" + prefix, SQLExpression: "SUM(orders.amount)",
		}
		return db
	}

	// 同租户 202 下创建库 A 与库 B，另有租户 303 的库 T3。
	dbA := seedDBGraphObjects(202, "db-202-a", "a")
	dbB := seedDBGraphObjects(202, "db-202-b", "b")
	dbT3 := seedDBGraphObjects(303, "db-303-c", "c")

	return &govSecFixture{
		router:       r,
		dbRepo:       dbRepo,
		catalogRepo:  catalogRepo,
		semanticRepo: semanticRepo,
		dbA:          dbA,
		dbB:          dbB,
		dbTenantB:    dbT3,
	}
}

func doGovSecReq(r *gin.Engine, method, path, body string, tenantID uint64, role types.TenantRole) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Test-Tenant-ID", strconv.FormatUint(tenantID, 10))
	req.Header.Set("X-Test-Role", string(role))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestOntologyGovernanceSecurity_CrossTenantIsolation(t *testing.T) {
	fx := setupGovSecurityFixture(t)
	dbT3 := fx.dbTenantB.ID

	requests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/ontology/databases/" + dbT3 + "/graph", ""},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbT3 + "/tables/tbl-c-orders", `{"description":"tampered"}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbT3 + "/columns/col-c-ord-amt", `{"description":"tampered"}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbT3 + "/terms/term-c-order", `{"display_name":"tampered"}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbT3 + "/column-attributes/ca-c-amt", `{"name":"tampered"}`},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbT3 + "/semantic-fks", `{"source_column_id":"col-c-ord-cust","target_column_id":"col-c-cust-id"}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbT3 + "/semantic-fks/fk-c-ord-cust", `{"certified":true}`},
		{http.MethodDelete, "/api/v1/ontology/databases/" + dbT3 + "/semantic-fks/fk-c-ord-cust", ""},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbT3 + "/term-families", `{"name":"hack","term_ids":["term-c-order"]}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbT3 + "/term-families/fam-c-orders", `{"name":"hack"}`},
		{http.MethodDelete, "/api/v1/ontology/databases/" + dbT3 + "/term-families/fam-c-orders", ""},
		{http.MethodGet, "/api/v1/ontology/databases/" + dbT3 + "/sql-attributes", ""},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbT3 + "/sql-attributes", `{"term_id":"term-c-order","name":"Hack","sql_expression":"SUM(orders.amount)"}`},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbT3 + "/sql-attributes/validate", `{"term_id":"term-c-order","sql_expression":"SELECT 1","dry_run":false}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbT3 + "/sql-attributes/sa-c-gmv", `{"name":"Hack"}`},
		{http.MethodDelete, "/api/v1/ontology/databases/" + dbT3 + "/sql-attributes/sa-c-gmv", ""},
	}

	for _, tc := range requests {
		w := doGovSecReq(fx.router, tc.method, tc.path, tc.body, 202, types.TenantRoleAdmin)
		require.Equal(t, http.StatusNotFound, w.Code, "tenant 202 %s %s -> %s", tc.method, tc.path, w.Body.String())
	}

	// 租户 303 对象完好无损。
	tblC, err := fx.catalogRepo.GetTableByID(context.Background(), 303, "tbl-c-orders")
	require.NoError(t, err)
	require.Equal(t, "orig-c", tblC.Description)
	saC, err := fx.semanticRepo.GetSQLAttributeByID(context.Background(), 303, dbT3, "sa-c-gmv")
	require.NoError(t, err)
	require.Equal(t, "GMV-c", saC.Name)
}

func TestOntologyGovernanceSecurity_CrossDatabaseIDOR(t *testing.T) {
	fx := setupGovSecurityFixture(t)
	dbA := fx.dbA.ID

	// 在同租户 202 下用 dbA 的 :id 操作或引用 dbB 的对象，必须全部返回 404 防跨库 IDOR。
	idorRequests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/tables/tbl-b-orders", `{"description":"idor"}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/columns/col-b-ord-amt", `{"description":"idor"}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/terms/term-b-order", `{"display_name":"idor"}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/column-attributes/ca-b-amt", `{"name":"idor"}`},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbA + "/semantic-fks", `{"source_column_id":"col-a-ord-cust","target_column_id":"col-b-cust-id"}`},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbA + "/semantic-fks", `{"source_column_id":"col-b-ord-cust","target_column_id":"col-b-cust-id"}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/semantic-fks/fk-b-ord-cust", `{"certified":true}`},
		{http.MethodDelete, "/api/v1/ontology/databases/" + dbA + "/semantic-fks/fk-b-ord-cust", ""},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbA + "/term-families", `{"name":"idor-fam","term_ids":["term-b-order"]}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/term-families/fam-b-orders", `{"name":"idor"}`},
		{http.MethodDelete, "/api/v1/ontology/databases/" + dbA + "/term-families/fam-b-orders", ""},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbA + "/sql-attributes", `{"term_id":"term-b-order","name":"IDOR","sql_expression":"SUM(orders.amount)"}`},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbA + "/sql-attributes/validate", `{"term_id":"term-b-order","sql_expression":"SUM(orders.amount)","dry_run":false}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/sql-attributes/sa-b-gmv", `{"name":"IDOR"}`},
		{http.MethodDelete, "/api/v1/ontology/databases/" + dbA + "/sql-attributes/sa-b-gmv", ""},
	}

	for _, tc := range idorRequests {
		w := doGovSecReq(fx.router, tc.method, tc.path, tc.body, 202, types.TenantRoleAdmin)
		require.Equal(t, http.StatusNotFound, w.Code, "IDOR %s %s %s -> %s", tc.method, tc.path, tc.body, w.Body.String())
	}

	// dbB 数据保持原样未被篡改。
	tblB, err := fx.catalogRepo.GetTableByID(context.Background(), 202, "tbl-b-orders")
	require.NoError(t, err)
	require.Equal(t, "orig-b", tblB.Description)
	saB, err := fx.semanticRepo.GetSQLAttributeByID(context.Background(), 202, fx.dbB.ID, "sa-b-gmv")
	require.NoError(t, err)
	require.Equal(t, "GMV-b", saB.Name)
}

func TestOntologyGovernanceSecurity_ViewerRBAC(t *testing.T) {
	fx := setupGovSecurityFixture(t)
	dbA := fx.dbA.ID

	// Viewer 允许访问只读接口。
	for _, path := range []string{
		"/api/v1/ontology/databases/" + dbA + "/graph",
		"/api/v1/ontology/databases/" + dbA + "/sql-attributes",
	} {
		w := doGovSecReq(fx.router, http.MethodGet, path, "", 202, types.TenantRoleViewer)
		require.Equal(t, http.StatusOK, w.Code, "viewer GET %s -> %s", path, w.Body.String())
	}

	// Viewer 调用全部治理写接口与 sql-attributes/validate 必须拦截为 403。
	forbidden := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/tables/tbl-a-orders", `{"description":"v"}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/columns/col-a-ord-amt", `{"description":"v"}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/terms/term-a-order", `{"display_name":"v"}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/column-attributes/ca-a-amt", `{"name":"v"}`},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbA + "/semantic-fks", `{"source_column_id":"col-a-ord-cust","target_column_id":"col-a-cust-id"}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/semantic-fks/fk-a-ord-cust", `{"certified":true}`},
		{http.MethodDelete, "/api/v1/ontology/databases/" + dbA + "/semantic-fks/fk-a-ord-cust", ""},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbA + "/term-families", `{"name":"vfam","term_ids":["term-a-order"]}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/term-families/fam-a-orders", `{"name":"vfam"}`},
		{http.MethodDelete, "/api/v1/ontology/databases/" + dbA + "/term-families/fam-a-orders", ""},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbA + "/sql-attributes", `{"term_id":"term-a-order","name":"vsa","sql_expression":"SUM(orders.amount)"}`},
		{http.MethodPost, "/api/v1/ontology/databases/" + dbA + "/sql-attributes/validate", `{"term_id":"term-a-order","sql_expression":"SELECT 1","dry_run":false}`},
		{http.MethodPut, "/api/v1/ontology/databases/" + dbA + "/sql-attributes/sa-a-gmv", `{"name":"vsa"}`},
		{http.MethodDelete, "/api/v1/ontology/databases/" + dbA + "/sql-attributes/sa-a-gmv", ""},
	}

	for _, tc := range forbidden {
		w := doGovSecReq(fx.router, tc.method, tc.path, tc.body, 202, types.TenantRoleViewer)
		require.Equal(t, http.StatusForbidden, w.Code, "viewer %s %s -> %s", tc.method, tc.path, w.Body.String())
	}
}

func TestOntologyGovernanceSecurity_SQLAttributeValidateGuardrails(t *testing.T) {
	fx := setupGovSecurityFixture(t)
	dbA := fx.dbA.ID

	validateSQL := func(sqlExpr string) interfaces.OntologySQLAttributeValidateResult {
		payload, err := json.Marshal(interfaces.OntologySQLAttributeValidateInput{
			TermID:        "term-a-order",
			SQLExpression: sqlExpr,
			DryRun:        false,
		})
		require.NoError(t, err)
		w := doGovSecReq(
			fx.router,
			http.MethodPost,
			"/api/v1/ontology/databases/"+dbA+"/sql-attributes/validate",
			string(payload),
			202,
			types.TenantRoleAdmin,
		)
		require.Equal(t, http.StatusOK, w.Code, "validate body=%s", w.Body.String())
		var env struct {
			Success bool                                          `json:"success"`
			Data    interfaces.OntologySQLAttributeValidateResult `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
		return env.Data
	}

	badPayloads := []struct {
		name string
		sql  string
	}{
		{"delete_stmt", "DELETE FROM public.orders"},
		{"drop_stmt", "DROP TABLE public.orders"},
		{"multi_stmt", "SELECT SUM(amount) FROM public.orders; DROP TABLE public.orders"},
		{"dangerous_func", "SELECT pg_read_file('/etc/passwd') FROM public.orders"},
		{"hallucinated_column", "SELECT SUM(orders.non_existent_col) FROM public.orders"},
	}
	for _, tc := range badPayloads {
		t.Run(tc.name, func(t *testing.T) {
			res := validateSQL(tc.sql)
			require.False(t, res.Valid, "expected sqlguard to reject %s (%s)", tc.name, tc.sql)
			require.NotEmpty(t, res.Errors)
		})
	}

	good := validateSQL("SELECT SUM(orders.amount) AS gmv FROM public.orders")
	require.True(t, good.Valid, "expected valid SQL, errors=%v", good.Errors)
	require.Contains(t, good.ReferencedTables, "public.orders")
	require.Contains(t, good.ReferencedColumns, "public.orders.amount")
}

func TestOntologyGovernanceSecurity_CheckAnswerableCrossTenantAndLite(t *testing.T) {
	ctx := context.Background()
	dbRepo := newHandlerTestOntologyDBRepo()
	catalogRepo := newGovSecCatalogRepo()
	semanticRepo := newGovSecSemanticRepo()
	dbSvc := service.NewOntologyDatabaseService(dbRepo, nil)
	govSvc := service.NewOntologyGovernanceService(dbRepo, catalogRepo, semanticRepo, dbSvc, nil, nil)
	h := NewOntologyHandler(dbSvc, nil, govSvc)

	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{ID: "db-t10", TenantID: 10, Name: "t10_sales", Dialect: types.OntologyDialectPostgres}))
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{ID: "db-t20", TenantID: 20, Name: "t20_secret", Dialect: types.OntologyDialectPostgres}))

	r := newOntologyTestRouter(h, 10, "user-10")

	// 1. 单库跨租户探测返回 404
	reqSingle := httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases/db-t20/check-answerable", bytes.NewBufferString(`{"question":"orders"}`))
	reqSingle.Header.Set("Content-Type", "application/json")
	wSingle := httptest.NewRecorder()
	r.ServeHTTP(wSingle, reqSingle)
	require.Equal(t, http.StatusNotFound, wSingle.Code)

	// 2. 多库混入跨租户库 ID 必须整批拒绝并返回 404
	reqMulti := httptest.NewRequest(http.MethodPost, "/api/v1/ontology/check-answerable", bytes.NewBufferString(`{"database_ids":["db-t10","db-t20"],"question":"orders"}`))
	reqMulti.Header.Set("Content-Type", "application/json")
	wMulti := httptest.NewRecorder()
	r.ServeHTTP(wMulti, reqMulti)
	require.Equal(t, http.StatusNotFound, wMulti.Code)

	// 3. 合法本租户未编译库返回 200 且 status=unanswerable
	reqOK := httptest.NewRequest(http.MethodPost, "/api/v1/ontology/databases/db-t10/check-answerable", bytes.NewBufferString(`{"question":"orders"}`))
	reqOK.Header.Set("Content-Type", "application/json")
	wOK := httptest.NewRecorder()
	r.ServeHTTP(wOK, reqOK)
	require.Equal(t, http.StatusOK, wOK.Code)
	var body struct {
		Success bool                                      `json:"success"`
		Data    interfaces.OntologyCheckAnswerableResult  `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wOK.Body.Bytes(), &body))
	require.True(t, body.Success)
	require.Equal(t, "unanswerable", body.Data.Status)
	require.Equal(t, []string{"db-t10"}, body.Data.UncompiledDatabaseIDs)
}

type secModelRepoStub struct {
	models map[string]*types.Model
}

func (r *secModelRepoStub) Create(context.Context, *types.Model) error { return nil }
func (r *secModelRepoStub) GetByID(_ context.Context, tenantID uint64, id string) (*types.Model, error) {
	m, ok := r.models[id]
	if !ok {
		return nil, types.ErrOntologyObjectNotFound
	}
	// 故意模拟真实 modelRepository 行为：允许返回其他租户的 is_builtin=true 模型，
	// 以验证服务层仍严格执行 model.TenantID == tenantID 检查。
	if m.TenantID != tenantID && !m.IsBuiltin {
		return nil, types.ErrOntologyObjectNotFound
	}
	cp := *m
	return &cp, nil
}
func (r *secModelRepoStub) List(context.Context, uint64, types.ModelType, types.ModelSource) ([]*types.Model, error) {
	return nil, nil
}
func (r *secModelRepoStub) Update(context.Context, *types.Model) error                 { return nil }
func (r *secModelRepoStub) Delete(context.Context, uint64, string) error               { return nil }
func (r *secModelRepoStub) ClearDefaultByType(context.Context, uint, types.ModelType, string) error {
	return nil
}

func TestOntologyGovernanceSecurity_CrossTenantModelBindingRejected(t *testing.T) {
	setHandlerTestAESKey(t, "0123456789abcdef0123456789abcdef")
	dbRepo := newHandlerTestOntologyDBRepo()
	modelRepo := &secModelRepoStub{
		models: map[string]*types.Model{
			"chat-t10":          {ID: "chat-t10", TenantID: 10, Type: types.ModelTypeKnowledgeQA},
			"fast-t10":          {ID: "fast-t10", TenantID: 10, Type: types.ModelTypeKnowledgeQA},
			"emb-t10":           {ID: "emb-t10", TenantID: 10, Type: types.ModelTypeEmbedding},
			"rk-t10":            {ID: "rk-t10", TenantID: 10, Type: types.ModelTypeRerank},
			"fast-t20":          {ID: "fast-t20", TenantID: 20, Type: types.ModelTypeKnowledgeQA},
			"fast-t20-builtin":  {ID: "fast-t20-builtin", TenantID: 20, Type: types.ModelTypeKnowledgeQA, IsBuiltin: true},
			"rk-t20":            {ID: "rk-t20", TenantID: 20, Type: types.ModelTypeRerank},
			"rk-t20-builtin":    {ID: "rk-t20-builtin", TenantID: 20, Type: types.ModelTypeRerank, IsBuiltin: true},
		},
	}
	dbSvc := service.NewOntologyDatabaseService(dbRepo, modelRepo)
	h := NewOntologyHandler(dbSvc, nil, nil)
	r := newOntologyTestRouter(h, 10, "admin-10")

	postJSON := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. 拒绝跨租户模型（含跨租户 is_builtin=true 模型）与模型类型不匹配
	badCreatePayloads := []string{
		`{"name":"d1","dialect":"postgres","host":"db","port":5432,"database_name":"a","username":"ro","password":"pw","fast_chat_model_id":"fast-t20"}`,
		`{"name":"d2","dialect":"postgres","host":"db","port":5432,"database_name":"a","username":"ro","password":"pw","fast_chat_model_id":"fast-t20-builtin"}`,
		`{"name":"d3","dialect":"postgres","host":"db","port":5432,"database_name":"a","username":"ro","password":"pw","rerank_model_id":"rk-t20"}`,
		`{"name":"d4","dialect":"postgres","host":"db","port":5432,"database_name":"a","username":"ro","password":"pw","rerank_model_id":"rk-t20-builtin"}`,
		`{"name":"d5","dialect":"postgres","host":"db","port":5432,"database_name":"a","username":"ro","password":"pw","fast_chat_model_id":"rk-t10"}`,
		`{"name":"d6","dialect":"postgres","host":"db","port":5432,"database_name":"a","username":"ro","password":"pw","rerank_model_id":"chat-t10"}`,
	}
	for _, payload := range badCreatePayloads {
		w := postJSON(http.MethodPost, "/api/v1/ontology/databases", payload)
		require.GreaterOrEqual(t, w.Code, 400, "expected rejection for payload: %s", payload)
		require.Less(t, w.Code, 500, "expected 4xx for payload: %s", payload)
	}

	// 2. 允许绑定同租户合法模型
	wCreate := postJSON(http.MethodPost, "/api/v1/ontology/databases",
		`{"name":"ok-db","dialect":"postgres","host":"db","port":5432,"database_name":"a","username":"ro","password":"pw","chat_model_id":"chat-t10","fast_chat_model_id":"fast-t10","embedding_model_id":"emb-t10","rerank_model_id":"rk-t10"}`)
	require.Equal(t, http.StatusCreated, wCreate.Code, wCreate.Body.String())
	var createResp struct {
		Data interfaces.OntologyDatabaseDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wCreate.Body.Bytes(), &createResp))
	require.Equal(t, "fast-t10", createResp.Data.FastChatModelID)
	require.Equal(t, "rk-t10", createResp.Data.RerankModelID)

	// 3. 更新时拒绝跨租户模型，并允许传空字符串清空绑定
	wBadUpd := postJSON(http.MethodPut, "/api/v1/ontology/databases/"+createResp.Data.ID,
		`{"fast_chat_model_id":"fast-t20-builtin"}`)
	require.GreaterOrEqual(t, wBadUpd.Code, 400)
	require.Less(t, wBadUpd.Code, 500)

	wClear := postJSON(http.MethodPut, "/api/v1/ontology/databases/"+createResp.Data.ID,
		`{"fast_chat_model_id":"","rerank_model_id":""}`)
	require.Equal(t, http.StatusOK, wClear.Code, wClear.Body.String())
	var clearResp struct {
		Data interfaces.OntologyDatabaseDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wClear.Body.Bytes(), &clearResp))
	require.Equal(t, "", clearResp.Data.FastChatModelID)
	require.Equal(t, "", clearResp.Data.RerankModelID)
}

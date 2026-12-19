package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type stubGovFailingModelSvc struct {
	interfaces.ModelService
	err error
}

func (s *stubGovFailingModelSvc) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return nil, s.err
}

type stubGovPartialEmptyEmbedder struct {
	stubServiceEmbedder
}

func (e *stubGovPartialEmptyEmbedder) BatchEmbed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		if i == 1 {
			out[i] = nil
			continue
		}
		out[i] = []float32{0.1, 0.2}
	}
	return out, nil
}

type stubGovPartialModelSvc struct {
	interfaces.ModelService
}

func (s *stubGovPartialModelSvc) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return &stubGovPartialEmptyEmbedder{}, nil
}

type stubGovVerifyConnector struct {
	*stubServiceConnector
	verifyFn func(ls, lt, lc, rs, rt, rc string) (bool, error)
}

func (c *stubGovVerifyConnector) VerifyJoin(_ context.Context, ls, lt, lc, rs, rt, rc string) (bool, error) {
	if c.verifyFn != nil {
		return c.verifyFn(ls, lt, lc, rs, rt, rc)
	}
	return false, nil
}

func setupGovernanceTestEnv(t *testing.T) (
	*stubOntologyDBRepo,
	*stubOntologyCatalogRepo,
	*stubServiceSemanticRepo,
	*stubServiceVectorStore,
	*stubGovVerifyConnector,
	interfaces.OntologyGovernanceService,
	interfaces.OntologyCompileService,
) {
	t.Helper()
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(true)
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	semanticRepo := newStubServiceSemanticRepo(true, catalogRepo)
	vecStore := &stubServiceVectorStore{}
	conn := &stubGovVerifyConnector{stubServiceConnector: &stubServiceConnector{catalog: catalogRepo}}
	dbSvc := &stubServiceDBService{conn: conn}
	modelSvc := &stubServiceModelSvc{}

	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID:                   "db-1",
		TenantID:             10,
		Name:                 "sales_db",
		Dialect:              types.OntologyDialectPostgres,
		ConnectionCiphertext: "enc:super-secret-cipher-xyz",
		EmbeddingModelID:     "emb-1",
		CompileStatus:        types.OntologyCompileStatusSucceeded,
	}))
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID:               "db-other",
		TenantID:         10,
		Name:             "other_db",
		Dialect:          types.OntologyDialectPostgres,
		EmbeddingModelID: "emb-1",
	}))
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID:               "db-t20",
		TenantID:         20,
		Name:             "tenant20_db",
		Dialect:          types.OntologyDialectPostgres,
		EmbeddingModelID: "emb-1",
	}))

	require.NoError(t, catalogRepo.UpsertSchema(ctx, &types.OntologySchema{
		ID: "sch-1", TenantID: 10, DatabaseID: "db-1", Name: "public",
	}))
	require.NoError(t, catalogRepo.UpsertSchema(ctx, &types.OntologySchema{
		ID: "sch-2", TenantID: 10, DatabaseID: "db-1", Name: "empty_sch",
	}))
	require.NoError(t, catalogRepo.UpsertTable(ctx, &types.OntologyTable{
		ID: "tbl-orders", TenantID: 10, DatabaseID: "db-1", SchemaID: "sch-1",
		Name: "orders", TableType: "BASE TABLE", PK: types.OntologyStringList{"id"},
		Description: "draft orders", DescriptionCertified: false,
	}))
	require.NoError(t, catalogRepo.UpsertTable(ctx, &types.OntologyTable{
		ID: "tbl-users", TenantID: 10, DatabaseID: "db-1", SchemaID: "sch-1",
		Name: "users", TableType: "BASE TABLE", PK: types.OntologyStringList{"id"},
		Description: "certified users", DescriptionCertified: true,
	}))
	require.NoError(t, catalogRepo.UpsertTable(ctx, &types.OntologyTable{
		ID: "tbl-other", TenantID: 10, DatabaseID: "db-other", SchemaID: "sch-other",
		Name: "other_tbl", TableType: "BASE TABLE",
	}))

	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-ord-id", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders",
		Name: "id", DataType: "bigint", OrdinalPosition: 1, Description: "order pk",
	}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-ord-uid", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders",
		Name: "user_id", DataType: "bigint", OrdinalPosition: 2, Description: "buyer id",
	}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-ord-trace", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders",
		Name: "trace_blob", DataType: "text", OrdinalPosition: 3, Description: "trace",
	}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-usr-id", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-users",
		Name: "id", DataType: "bigint", OrdinalPosition: 1, Description: "user pk",
	}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-other", TenantID: 10, DatabaseID: "db-other", TableID: "tbl-other",
		Name: "id", DataType: "bigint", OrdinalPosition: 1,
	}))

	_, err := semanticRepo.UpsertTableTerm(ctx, "tbl-orders", &types.OntologyTerm{
		ID: "term-ord", TenantID: 10, DatabaseID: "db-1", Name: "Order",
		DisplayName: "Order", Description: "Draft order term", Certified: false,
	})
	require.NoError(t, err)
	_, err = semanticRepo.UpsertTableTerm(ctx, "tbl-users", &types.OntologyTerm{
		ID: "term-usr", TenantID: 10, DatabaseID: "db-1", Name: "User",
		DisplayName: "User", Description: "Certified user term", Certified: true,
	})
	require.NoError(t, err)
	_, err = semanticRepo.UpsertTableTerm(ctx, "tbl-other", &types.OntologyTerm{
		ID: "term-other", TenantID: 10, DatabaseID: "db-other", Name: "OtherTerm",
	})
	require.NoError(t, err)

	require.NoError(t, semanticRepo.UpsertColumnAttribute(ctx, &types.OntologyColumnAttribute{
		ID: "attr-uid", TenantID: 10, DatabaseID: "db-1", TermID: "term-ord", ColumnID: "col-ord-uid",
		Name: "Buyer ID", Description: "User who placed the order",
	}))
	require.NoError(t, semanticRepo.UpsertColumnAttribute(ctx, &types.OntologyColumnAttribute{
		ID: "attr-trace", TenantID: 10, DatabaseID: "db-1", TermID: "term-ord", ColumnID: "col-ord-trace",
		Name: "Trace", Description: "Trace token",
	}))

	semanticRepo.sqlAttrs = []*types.OntologySQLAttribute{
		{
			ID: "sa-1", TenantID: 10, DatabaseID: "db-1", TermID: "term-ord",
			Name: "order_count", SQLExpression: "COUNT(*)", Certified: true,
		},
	}

	govSvc := NewOntologyGovernanceService(dbRepo, catalogRepo, semanticRepo, dbSvc, vecStore, modelSvc)
	compileSvc := NewOntologyCompileService(dbRepo, catalogRepo, &stubOntologyTaskEnqueuer{})
	compileSvc.SetSemanticRepository(semanticRepo)
	return dbRepo, catalogRepo, semanticRepo, vecStore, conn, govSvc, compileSvc
}

func TestOntologyGovernanceService_LiteAndTenantIsolation(t *testing.T) {
	ctx := context.Background()
	liteDB := newStubOntologyDBRepo(false)
	liteCat := newStubOntologyCatalogRepo(false, liteDB)
	liteSem := newStubServiceSemanticRepo(false, liteCat)
	liteSvc := NewOntologyGovernanceService(liteDB, liteCat, liteSem, nil, nil, nil)
	require.False(t, liteSvc.IsAvailable())

	_, err := liteSvc.UpdateTable(ctx, 10, "db-1", "tbl-1", &interfaces.OntologyTableGovernanceInput{})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = liteSvc.GetGraph(ctx, 10, "db-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	_, _, _, _, _, govSvc, _ := setupGovernanceTestEnv(t)

	// Cross-tenant access to db-1 -> ErrOntologyDatabaseNotFound
	_, err = govSvc.UpdateTable(ctx, 20, "db-1", "tbl-orders", &interfaces.OntologyTableGovernanceInput{})
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
	_, err = govSvc.GetGraph(ctx, 20, "db-1")
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)

	// Cross-DB IDOR: tenant 10 using db-1 tries to edit tbl-other / col-other / term-other -> ErrOntologyObjectNotFound
	cert := true
	_, err = govSvc.UpdateTable(ctx, 10, "db-1", "tbl-other", &interfaces.OntologyTableGovernanceInput{DescriptionCertified: &cert})
	require.ErrorIs(t, err, types.ErrOntologyObjectNotFound)
	_, err = govSvc.UpdateColumn(ctx, 10, "db-1", "col-other", &interfaces.OntologyColumnGovernanceInput{DescriptionCertified: &cert})
	require.ErrorIs(t, err, types.ErrOntologyObjectNotFound)
	_, err = govSvc.UpdateTerm(ctx, 10, "db-1", "term-other", &interfaces.OntologyTermGovernanceInput{Certified: &cert})
	require.ErrorIs(t, err, types.ErrOntologyObjectNotFound)

	// Cross-DB TermFamily referencing term from db-other -> ErrOntologyObjectNotFound
	_, err = govSvc.CreateTermFamily(ctx, 10, "db-1", &interfaces.OntologyTermFamilyCreateInput{
		Name:    "cross_db_fam",
		TermIDs: []string{"term-other"},
	})
	require.ErrorIs(t, err, types.ErrOntologyObjectNotFound)

	// Cross-DB SemanticFK referencing col-other -> ErrOntologyObjectNotFound
	_, err = govSvc.CreateManualSemanticFK(ctx, 10, "db-1", &interfaces.OntologySemanticFKCreateInput{
		SourceColumnID: "col-ord-uid",
		TargetColumnID: "col-other",
	})
	require.ErrorIs(t, err, types.ErrOntologyObjectNotFound)
}

func TestOntologyGovernanceService_ReembedAndSoftDegradation(t *testing.T) {
	ctx := context.Background()
	dbRepo, catalogRepo, semanticRepo, vecStore, _, govSvc, _ := setupGovernanceTestEnv(t)

	// 1. UpdateTable re-embeds table record.
	desc := "Certified customer orders"
	cert := true
	junc := false
	tblRes, err := govSvc.UpdateTable(ctx, 10, "db-1", "tbl-orders", &interfaces.OntologyTableGovernanceInput{
		Description:          &desc,
		DescriptionCertified: &cert,
		IsJunctionTable:      &junc,
	})
	require.NoError(t, err)
	require.True(t, tblRes.EmbeddingSynced)
	require.Empty(t, tblRes.EmbeddingWarning)
	require.True(t, tblRes.Table.DescriptionCertified)
	require.Contains(t, vecStore.records, types.OntologyObjectTypeTable+":tbl-orders")
	require.Contains(t, vecStore.records[types.OntologyObjectTypeTable+":tbl-orders"].Content, "Certified customer orders")

	// 2. UpdateColumn refreshes both column and table vectors, and deletes column_attribute vectors when is_not_useful=true.
	require.NoError(t, vecStore.UpsertBatch(ctx, []vector.Record{{
		TenantID: 10, DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumnAttribute,
		ObjectID: "attr-trace", Content: "trace", Embedding: []float32{0.1, 0.2},
	}}))
	colDesc := "Internal trace payload"
	notUseful := true
	colRes, err := govSvc.UpdateColumn(ctx, 10, "db-1", "col-ord-trace", &interfaces.OntologyColumnGovernanceInput{
		Description:          &colDesc,
		DescriptionCertified: &cert,
		IsNotUseful:          &notUseful,
	})
	require.NoError(t, err)
	require.True(t, colRes.EmbeddingSynced)
	require.True(t, colRes.Column.IsNotUseful)
	require.Contains(t, vecStore.records, types.OntologyObjectTypeColumn+":col-ord-trace")
	require.NotContains(t, vecStore.records, types.OntologyObjectTypeColumnAttribute+":attr-trace")

	// 2.1 Flipping is_not_useful back to false restores column_attribute vector with updated column description fallback.
	emptyAttrDesc := ""
	_, err = govSvc.UpdateColumnAttribute(ctx, 10, "db-1", "attr-trace", &interfaces.OntologyColumnAttributeGovernanceInput{
		Description: &emptyAttrDesc,
	})
	require.NoError(t, err)
	usefulAgain := false
	restoredColDesc := "Restored trace column description"
	colRes, err = govSvc.UpdateColumn(ctx, 10, "db-1", "col-ord-trace", &interfaces.OntologyColumnGovernanceInput{
		Description: &restoredColDesc,
		IsNotUseful: &usefulAgain,
	})
	require.NoError(t, err)
	require.True(t, colRes.EmbeddingSynced)
	require.False(t, colRes.Column.IsNotUseful)
	require.Contains(t, vecStore.records, types.OntologyObjectTypeColumnAttribute+":attr-trace")
	require.Contains(t, vecStore.records[types.OntologyObjectTypeColumnAttribute+":attr-trace"].Content, restoredColDesc)

	// 3. UpdateTerm deduplicates synonyms and re-embeds term.
	disp := "Customer Order"
	termDesc := "Certified order concept"
	syns := []string{" SalesOrder ", "Purchase", "SalesOrder", ""}
	termRes, err := govSvc.UpdateTerm(ctx, 10, "db-1", "term-ord", &interfaces.OntologyTermGovernanceInput{
		DisplayName: &disp,
		Description: &termDesc,
		Synonyms:    &syns,
		Certified:   &cert,
	})
	require.NoError(t, err)
	require.True(t, termRes.EmbeddingSynced)
	require.Equal(t, types.OntologyStringList{"SalesOrder", "Purchase"}, termRes.Term.Synonyms)
	require.Contains(t, vecStore.records, types.OntologyObjectTypeTerm+":term-ord")
	require.Contains(t, vecStore.records[types.OntologyObjectTypeTerm+":term-ord"].Content, "synonyms: SalesOrder, Purchase")

	// 4. UpdateColumnAttribute re-embeds column_attribute.
	attrName := "Customer ID"
	attrDesc := "Foreign key to buyer"
	attrRes, err := govSvc.UpdateColumnAttribute(ctx, 10, "db-1", "attr-uid", &interfaces.OntologyColumnAttributeGovernanceInput{
		Name:        &attrName,
		Description: &attrDesc,
		Certified:   &cert,
	})
	require.NoError(t, err)
	require.True(t, attrRes.EmbeddingSynced)
	require.Contains(t, vecStore.records, types.OntologyObjectTypeColumnAttribute+":attr-uid")

	// 5. Soft degradation when embedding model fails: DB update succeeds, EmbeddingSynced=false, secrets redacted.
	failingSvc := NewOntologyGovernanceService(
		dbRepo, catalogRepo, semanticRepo, nil, vecStore,
		&stubGovFailingModelSvc{err: errors.New("upstream failed with enc:super-secret-cipher-xyz")},
	)
	newDesc := "Updated despite embedding outage"
	degradedRes, err := failingSvc.UpdateTable(ctx, 10, "db-1", "tbl-orders", &interfaces.OntologyTableGovernanceInput{
		Description: &newDesc,
	})
	require.NoError(t, err)
	require.Equal(t, newDesc, degradedRes.Table.Description)
	require.False(t, degradedRes.EmbeddingSynced)
	require.NotEmpty(t, degradedRes.EmbeddingWarning)
	require.NotContains(t, degradedRes.EmbeddingWarning, "enc:super-secret-cipher-xyz")
	require.Contains(t, degradedRes.EmbeddingWarning, "[REDACTED]")

	// 6. Partial empty vectors: non-empty items are upserted best-effort, but EmbeddingSynced=false with warning.
	partialStore := &stubServiceVectorStore{}
	partialSvc := NewOntologyGovernanceService(
		dbRepo, catalogRepo, semanticRepo, nil, partialStore, &stubGovPartialModelSvc{},
	)
	partialDesc := "Updated with partial vector drop"
	partialRes, err := partialSvc.UpdateColumn(ctx, 10, "db-1", "col-ord-uid", &interfaces.OntologyColumnGovernanceInput{
		Description: &partialDesc,
	})
	require.NoError(t, err)
	require.Equal(t, partialDesc, partialRes.Column.Description)
	require.False(t, partialRes.EmbeddingSynced)
	require.Contains(t, partialRes.EmbeddingWarning, "empty vector")
	require.Contains(t, partialRes.EmbeddingWarning, "partially re-indexed")
	require.Contains(t, partialStore.records, types.OntologyObjectTypeTable+":tbl-orders")
	require.NotContains(t, partialStore.records, types.OntologyObjectTypeColumn+":col-ord-uid")
}

func TestOntologyGovernanceService_SemanticFKsFamiliesGraphAndBrowseFilters(t *testing.T) {
	ctx := context.Background()
	_, _, semanticRepo, _, conn, govSvc, compileSvc := setupGovernanceTestEnv(t)

	// Same-column and same-table validation on CreateManualSemanticFK
	_, err := govSvc.CreateManualSemanticFK(ctx, 10, "db-1", &interfaces.OntologySemanticFKCreateInput{
		SourceColumnID: "col-ord-uid",
		TargetColumnID: "col-ord-uid",
	})
	require.Error(t, err)
	_, err = govSvc.CreateManualSemanticFK(ctx, 10, "db-1", &interfaces.OntologySemanticFKCreateInput{
		SourceColumnID: "col-ord-uid",
		TargetColumnID: "col-ord-id",
	})
	require.Error(t, err)

	// Create inferred FK first as default join, then manual FK with verify_join=true and is_default_join=true.
	require.NoError(t, semanticRepo.CreateSemanticFK(ctx, &types.OntologySemanticFK{
		ID: "fk-inferred", TenantID: 10, DatabaseID: "db-1",
		SourceColumnID: "col-ord-id", TargetColumnID: "col-usr-id",
		SourceType: types.OntologyFKSourceInferred, IsDataBacked: true, IsDefaultJoin: true,
	}))
	conn.verifyFn = func(ls, lt, lc, rs, rt, rc string) (bool, error) {
		return lt == "orders" && lc == "user_id" && rt == "users" && rc == "id", nil
	}
	createdFK, err := govSvc.CreateManualSemanticFK(ctx, 10, "db-1", &interfaces.OntologySemanticFKCreateInput{
		SourceColumnID: "col-ord-uid",
		TargetColumnID: "col-usr-id",
		IsDefaultJoin:  true,
		VerifyJoin:     true,
	})
	require.NoError(t, err)
	require.Equal(t, types.OntologyFKSourceManual, createdFK.SourceType)
	require.True(t, createdFK.IsDataBacked)
	require.True(t, createdFK.IsDefaultJoin)
	require.True(t, createdFK.Certified)

	// Competing default join on same table pair must have been cleared.
	infFK, err := semanticRepo.GetSemanticFKByID(ctx, 10, "db-1", "fk-inferred")
	require.NoError(t, err)
	require.False(t, infFK.IsDefaultJoin)

	// Soft-reject inferred FK via DeleteSemanticFK, then restore via UpdateSemanticFK.
	delRes, err := govSvc.DeleteSemanticFK(ctx, 10, "db-1", "fk-inferred")
	require.NoError(t, err)
	require.False(t, delRes.Deleted)
	require.True(t, delRes.SoftRejected)
	require.NotNil(t, delRes.SemanticFK)
	require.True(t, delRes.SemanticFK.IsRejected)

	fFalse := false
	restoredFK, err := govSvc.UpdateSemanticFK(ctx, 10, "db-1", "fk-inferred", &interfaces.OntologySemanticFKUpdateInput{
		IsRejected: &fFalse,
	})
	require.NoError(t, err)
	require.False(t, restoredFK.IsRejected)

	// Re-reject fk-inferred so graph stats reflect 1 rejected FK, and keep manual FK.
	_, err = govSvc.DeleteSemanticFK(ctx, 10, "db-1", "fk-inferred")
	require.NoError(t, err)

	// Rejecting a FK must forbid setting it as default_join without un-rejecting.
	tTrue := true
	_, err = govSvc.UpdateSemanticFK(ctx, 10, "db-1", "fk-inferred", &interfaces.OntologySemanticFKUpdateInput{
		IsDefaultJoin: &tTrue,
	})
	require.Error(t, err)
	rejectedCheck, err := semanticRepo.GetSemanticFKByID(ctx, 10, "db-1", "fk-inferred")
	require.NoError(t, err)
	require.False(t, rejectedCheck.IsDefaultJoin)

	// TermFamily CRUD
	fam, err := govSvc.CreateTermFamily(ctx, 10, "db-1", &interfaces.OntologyTermFamilyCreateInput{
		Name:    "orders_family",
		Pattern: "orders_*",
		TermIDs: []string{"term-ord", "term-ord"},
	})
	require.NoError(t, err)
	require.True(t, fam.Certified)
	require.Equal(t, types.OntologyStringList{"term-ord"}, fam.TermIDs)

	newFamName := "orders_and_users"
	updatedTerms := []string{"term-ord", "term-usr"}
	fam, err = govSvc.UpdateTermFamily(ctx, 10, "db-1", fam.ID, &interfaces.OntologyTermFamilyUpdateInput{
		Name:    &newFamName,
		TermIDs: &updatedTerms,
	})
	require.NoError(t, err)
	require.Equal(t, "orders_and_users", fam.Name)
	require.Equal(t, types.OntologyStringList{"term-ord", "term-usr"}, fam.TermIDs)

	// Graph aggregation
	graph, err := govSvc.GetGraph(ctx, 10, "db-1")
	require.NoError(t, err)
	require.Equal(t, "db-1", graph.DatabaseID)
	require.Len(t, graph.Nodes, 2)
	require.Len(t, graph.Edges, 2)
	require.Len(t, graph.Families, 1)
	require.Equal(t, 2, graph.Stats.TotalTables)
	require.Equal(t, 1, graph.Stats.CertifiedTables)
	require.Equal(t, 2, graph.Stats.TotalTerms)
	require.Equal(t, 1, graph.Stats.CertifiedTerms)
	require.Equal(t, 1, graph.Stats.ManualFKs)
	require.Equal(t, 1, graph.Stats.RejectedFKs)
	require.Equal(t, 1, graph.Stats.SQLAttributesCount)

	// Hard-delete manual FK and delete TermFamily
	hardDelRes, err := govSvc.DeleteSemanticFK(ctx, 10, "db-1", createdFK.ID)
	require.NoError(t, err)
	require.True(t, hardDelRes.Deleted)
	require.False(t, hardDelRes.SoftRejected)
	require.NoError(t, govSvc.DeleteTermFamily(ctx, 10, "db-1", fam.ID))

	// GetCatalog & GetTerms Certified filter
	catCert, err := compileSvc.GetCatalog(ctx, 10, "db-1", &interfaces.OntologyCatalogQuery{Certified: "certified"})
	require.NoError(t, err)
	require.Equal(t, 1, catCert.TotalTables)
	require.Len(t, catCert.Schemas, 1)
	require.Equal(t, "users", catCert.Schemas[0].Tables[0].Name)

	catDraft, err := compileSvc.GetCatalog(ctx, 10, "db-1", &interfaces.OntologyCatalogQuery{Certified: "draft"})
	require.NoError(t, err)
	require.Equal(t, 1, catDraft.TotalTables)
	require.Equal(t, "orders", catDraft.Schemas[0].Tables[0].Name)

	_, err = compileSvc.GetCatalog(ctx, 10, "db-1", &interfaces.OntologyCatalogQuery{Certified: "bad"})
	require.Error(t, err)

	catCertPublic, err := compileSvc.GetCatalog(ctx, 10, "db-1", &interfaces.OntologyCatalogQuery{
		Certified: "certified",
		Search:    "public",
	})
	require.NoError(t, err)
	require.Equal(t, 1, catCertPublic.TotalSchemas)
	require.Equal(t, 1, catCertPublic.TotalTables)
	require.Equal(t, "users", catCertPublic.Schemas[0].Tables[0].Name)

	catCertNone, err := compileSvc.GetCatalog(ctx, 10, "db-1", &interfaces.OntologyCatalogQuery{
		Certified: "certified",
		Search:    "nonexistent",
	})
	require.NoError(t, err)
	require.Equal(t, 0, catCertNone.TotalSchemas)
	require.Equal(t, 0, catCertNone.TotalTables)

	termsCert, err := compileSvc.GetTerms(ctx, 10, "db-1", &interfaces.OntologyTermsQuery{Certified: "certified"})
	require.NoError(t, err)
	require.Equal(t, 1, termsCert.TotalTerms)
	require.Equal(t, "User", termsCert.Terms[0].Name)

	termsDraft, err := compileSvc.GetTerms(ctx, 10, "db-1", &interfaces.OntologyTermsQuery{Certified: "draft"})
	require.NoError(t, err)
	require.Equal(t, 1, termsDraft.TotalTerms)
	require.Equal(t, "Order", termsDraft.Terms[0].Name)

	_, err = compileSvc.GetTerms(ctx, 10, "db-1", &interfaces.OntologyTermsQuery{Certified: "invalid"})
	require.Error(t, err)
}

func TestOntologyGovernanceService_PIIGovernanceScrubAndGraphStats(t *testing.T) {
	ctx := context.Background()
	_, catalogRepo, _, vecStore, _, govSvc, _ := setupGovernanceTestEnv(t)

	// Seed plaintext samples & distinct values on an existing column.
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID:             "col-usr-phone",
		TenantID:       10,
		DatabaseID:     "db-1",
		TableID:        "tbl-users",
		Name:           "phone",
		DataType:       "varchar(20)",
		SampleValues:   types.JSON(`["13812345678","13987654321"]`),
		DistinctValues: types.JSON(`["13812345678","13987654321"]`),
	}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID:             "col-usr-secret",
		TenantID:       10,
		DatabaseID:     "db-1",
		TableID:        "tbl-users",
		Name:           "api_secret",
		DataType:       "varchar(128)",
		SampleValues:   types.JSON(`["sk-plaintext-1","sk-plaintext-2"]`),
		DistinctValues: types.JSON(`["sk-plaintext-1","sk-plaintext-2"]`),
	}))

	// 1. Reject invalid pii_type / pii_policy.
	badType := "passport"
	_, err := govSvc.UpdateColumn(ctx, 10, "db-1", "col-usr-phone", &interfaces.OntologyColumnGovernanceInput{
		PIIType: &badType,
	})
	require.Error(t, err)

	badPolicy := "encrypt"
	_, err = govSvc.UpdateColumn(ctx, 10, "db-1", "col-usr-phone", &interfaces.OntologyColumnGovernanceInput{
		PIIPolicy: &badPolicy,
	})
	require.Error(t, err)

	// 2. Upgrade phone column to mask + pii_certified=true => masks samples, clears distinct_values, re-embeds cleanly.
	phoneType := types.OntologyPIITypePhone
	maskPolicy := types.OntologyPIIPolicyMask
	certTrue := true
	maskRes, err := govSvc.UpdateColumn(ctx, 10, "db-1", "col-usr-phone", &interfaces.OntologyColumnGovernanceInput{
		PIIType:      &phoneType,
		PIIPolicy:    &maskPolicy,
		PIICertified: &certTrue,
	})
	require.NoError(t, err)
	require.Equal(t, types.OntologyPIITypePhone, maskRes.Column.PIIType)
	require.Equal(t, types.OntologyPIIPolicyMask, maskRes.Column.PIIPolicy)
	require.True(t, maskRes.Column.PIICertified)
	require.Nil(t, maskRes.Column.DistinctValues)
	require.Contains(t, string(maskRes.Column.SampleValues), "138****5678")
	require.NotContains(t, string(maskRes.Column.SampleValues), "13812345678")
	colVec := vecStore.records[types.OntologyObjectTypeColumn+":col-usr-phone"]
	require.Contains(t, colVec.Content, "138****5678")
	require.NotContains(t, colVec.Content, "13812345678")

	// 3. Upgrade secret column to block => clears both sample_values & distinct_values, re-embeds without samples.
	secretType := types.OntologyPIITypeSecret
	blockRes, err := govSvc.UpdateColumn(ctx, 10, "db-1", "col-usr-secret", &interfaces.OntologyColumnGovernanceInput{
		PIIType:      &secretType,
		PIICertified: &certTrue,
	})
	require.NoError(t, err)
	require.Equal(t, types.OntologyPIITypeSecret, blockRes.Column.PIIType)
	require.Equal(t, types.OntologyPIIPolicyBlock, blockRes.Column.PIIPolicy)
	require.Nil(t, blockRes.Column.SampleValues)
	require.Nil(t, blockRes.Column.DistinctValues)
	secretVec := vecStore.records[types.OntologyObjectTypeColumn+":col-usr-secret"]
	require.NotContains(t, secretVec.Content, "sk-plaintext-1")

	// 4. Graph stats reports pii_columns_count == 2; setting one column to allow reduces count to 1.
	graph, err := govSvc.GetGraph(ctx, 10, "db-1")
	require.NoError(t, err)
	require.Equal(t, 2, graph.Stats.PIIColumnsCount)

	allowPolicy := types.OntologyPIIPolicyAllow
	allowRes, err := govSvc.UpdateColumn(ctx, 10, "db-1", "col-usr-phone", &interfaces.OntologyColumnGovernanceInput{
		PIIPolicy: &allowPolicy,
	})
	require.NoError(t, err)
	require.Equal(t, types.OntologyPIIPolicyAllow, allowRes.Column.PIIPolicy)

	graphAfter, err := govSvc.GetGraph(ctx, 10, "db-1")
	require.NoError(t, err)
	require.Equal(t, 1, graphAfter.Stats.PIIColumnsCount)

	// 5. Explicit empty pii_type="" combined with pii_policy="mask" must normalize to custom and mask plaintext samples.
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID:             "col-usr-contact-mask",
		TenantID:       10,
		DatabaseID:     "db-1",
		TableID:        "tbl-users",
		Name:           "contact_val",
		DataType:       "varchar(32)",
		SampleValues:   types.JSON(`["13812345678"]`),
		DistinctValues: types.JSON(`["13812345678"]`),
	}))
	emptyType := ""
	customMaskRes, err := govSvc.UpdateColumn(ctx, 10, "db-1", "col-usr-contact-mask", &interfaces.OntologyColumnGovernanceInput{
		PIIType:   &emptyType,
		PIIPolicy: &maskPolicy,
	})
	require.NoError(t, err)
	require.Equal(t, types.OntologyPIITypeCustom, customMaskRes.Column.PIIType)
	require.Equal(t, types.OntologyPIIPolicyMask, customMaskRes.Column.PIIPolicy)
	require.Nil(t, customMaskRes.Column.DistinctValues)
	require.NotContains(t, string(customMaskRes.Column.SampleValues), "13812345678")
	require.Contains(t, string(customMaskRes.Column.SampleValues), "1*********8")
	customVec := vecStore.records[types.OntologyObjectTypeColumn+":col-usr-contact-mask"]
	require.NotContains(t, customVec.Content, "13812345678")
}

func TestOntologyGovernanceService_CheckAnswerable(t *testing.T) {
	ctx := context.Background()
	_, catalogRepo, semanticRepo, _, _, govSvc, _ := setupGovernanceTestEnv(t)

	// 1. Lite 模式安全返回 ErrOntologyUnavailable
	liteDB := newStubOntologyDBRepo(false)
	liteCat := newStubOntologyCatalogRepo(false, liteDB)
	liteSem := newStubServiceSemanticRepo(false, liteCat)
	liteSvc := NewOntologyGovernanceService(liteDB, liteCat, liteSem, nil, nil, nil)
	_, err := liteSvc.CheckAnswerable(ctx, 10, &interfaces.OntologyMultiCheckAnswerableInput{
		DatabaseIDs: []string{"db-1"},
		Question:    "orders",
	})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	// 2. 跨租户或不存在库 ID 拒绝返回 ErrOntologyDatabaseNotFound
	_, err = govSvc.CheckAnswerable(ctx, 10, &interfaces.OntologyMultiCheckAnswerableInput{
		DatabaseIDs: []string{"db-1", "db-t20"},
		Question:    "orders",
	})
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)

	// 3. 命中已编译表与术语且无阻断列 -> answerable / partial
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-secret-token", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders",
		Name: "secret_token", DataType: "text", PIIType: types.OntologyPIITypeSecret, PIIPolicy: types.OntologyPIIPolicyBlock,
	}))
	okRes, err := govSvc.CheckAnswerable(ctx, 10, &interfaces.OntologyMultiCheckAnswerableInput{
		DatabaseIDs: []string{"db-1"},
		Question:    "orders",
	})
	require.NoError(t, err)
	require.NotEqual(t, "unanswerable", okRes.Status)
	require.NotEmpty(t, okRes.MatchedTables)

	// 4. 核心命中列被 block -> unanswerable
	blockedRes, err := govSvc.CheckAnswerable(ctx, 10, &interfaces.OntologyMultiCheckAnswerableInput{
		DatabaseIDs: []string{"db-1"},
		Question:    "`secret_token`",
	})
	require.NoError(t, err)
	require.Equal(t, "unanswerable", blockedRes.Status)
	require.NotEmpty(t, blockedRes.BlockedColumns)

	_ = semanticRepo
}

type countingAnswerableModelSvc struct {
	interfaces.ModelService
	embedModelCalls  int
	embedCalls       int
	rerankModelCalls int
	rerankCalls      int
	chatModelCalls   int
	chatCalls        int
	embedErr         error
	chatResp         string
}

func (s *countingAnswerableModelSvc) reset() {
	s.embedModelCalls = 0
	s.embedCalls = 0
	s.rerankModelCalls = 0
	s.rerankCalls = 0
	s.chatModelCalls = 0
	s.chatCalls = 0
}

func (s *countingAnswerableModelSvc) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	s.embedModelCalls++
	return &countingAnswerableEmbedder{parent: s}, nil
}

func (s *countingAnswerableModelSvc) GetRerankModel(context.Context, string) (rerank.Reranker, error) {
	s.rerankModelCalls++
	return &countingAnswerableReranker{parent: s}, nil
}

func (s *countingAnswerableModelSvc) GetChatModel(context.Context, string) (chat.Chat, error) {
	s.chatModelCalls++
	return &countingAnswerableChatModel{parent: s}, nil
}

type countingAnswerableEmbedder struct {
	stubServiceEmbedder
	parent *countingAnswerableModelSvc
}

func (e *countingAnswerableEmbedder) Embed(context.Context, string) ([]float32, error) {
	e.parent.embedCalls++
	if e.parent.embedErr != nil {
		return nil, e.parent.embedErr
	}
	return []float32{0.1, 0.2}, nil
}

type countingAnswerableReranker struct {
	parent *countingAnswerableModelSvc
}

func (r *countingAnswerableReranker) Rerank(context.Context, string, []string) ([]rerank.RankResult, error) {
	r.parent.rerankCalls++
	return nil, nil
}
func (r *countingAnswerableReranker) GetModelName() string { return "counting-rerank" }
func (r *countingAnswerableReranker) GetModelID() string   { return "rk-1" }

type countingAnswerableChatModel struct {
	stubServiceChatModel
	parent *countingAnswerableModelSvc
}

func (m *countingAnswerableChatModel) Chat(context.Context, []chat.Message, *chat.ChatOptions) (*types.ChatResponse, error) {
	m.parent.chatCalls++
	return &types.ChatResponse{Content: m.parent.chatResp}, nil
}

func TestOntologyGovernanceService_CheckAnswerableModelCallCounts(t *testing.T) {
	ctx := context.Background()
	dbRepo, catalogRepo, semanticRepo, vecStore, _, _, _ := setupGovernanceTestEnv(t)

	// 为测试库配齐全部 4 类模型 ID，验证预检在不同 use_llm 模式下的实际调用次数。
	db, err := dbRepo.GetByID(ctx, 10, "db-1")
	require.NoError(t, err)
	db.EmbeddingModelID = "emb-1"
	db.RerankModelID = "rk-1"
	db.ChatModelID = "chat-main"
	db.FastChatModelID = "chat-fast"
	require.NoError(t, dbRepo.Update(ctx, db))

	modelSvc := &countingAnswerableModelSvc{
		chatResp: `{"reason":"已匹配到 orders 表与相关元数据","missing_concepts":[]}`,
	}
	govSvc := NewOntologyGovernanceService(dbRepo, catalogRepo, semanticRepo, nil, vecStore, modelSvc)

	// 1. 默认 use_llm=false：纯内部元数据检索，零嵌入、零精排、零对话模型调用。
	modelSvc.reset()
	resDefault, err := govSvc.CheckAnswerable(ctx, 10, &interfaces.OntologyMultiCheckAnswerableInput{
		DatabaseIDs: []string{"db-1"},
		Question:    "orders",
		UseLLM:      false,
	})
	require.NoError(t, err)
	require.NotEqual(t, "unanswerable", resDefault.Status)
	require.NotEmpty(t, resDefault.MatchedTables)
	require.False(t, resDefault.LLMUsed)
	require.Zero(t, modelSvc.embedModelCalls)
	require.Zero(t, modelSvc.embedCalls)
	require.Zero(t, modelSvc.rerankModelCalls)
	require.Zero(t, modelSvc.rerankCalls)
	require.Zero(t, modelSvc.chatModelCalls)
	require.Zero(t, modelSvc.chatCalls)

	// 2. 显式 use_llm=true：启用嵌入（有界超时软降级）与单次对话解释，但仍严禁调用 Rerank。
	modelSvc.reset()
	resLLM, err := govSvc.CheckAnswerable(ctx, 10, &interfaces.OntologyMultiCheckAnswerableInput{
		DatabaseIDs: []string{"db-1"},
		Question:    "orders",
		UseLLM:      true,
	})
	require.NoError(t, err)
	require.NotEqual(t, "unanswerable", resLLM.Status)
	require.True(t, resLLM.LLMUsed)
	require.Equal(t, "已匹配到 orders 表与相关元数据", resLLM.Reason)
	require.Equal(t, 1, modelSvc.embedModelCalls)
	require.Equal(t, 1, modelSvc.embedCalls)
	require.Zero(t, modelSvc.rerankModelCalls)
	require.Zero(t, modelSvc.rerankCalls)
	require.Equal(t, 1, modelSvc.chatModelCalls)
	require.Equal(t, 1, modelSvc.chatCalls)

	// 3. 显式 use_llm=true 且嵌入报错：软降级回退至内部元数据检索，不中断预检，且仍零 Rerank。
	modelSvc.reset()
	modelSvc.embedErr = errors.New("embed timeout")
	resDegraded, err := govSvc.CheckAnswerable(ctx, 10, &interfaces.OntologyMultiCheckAnswerableInput{
		DatabaseIDs: []string{"db-1"},
		Question:    "orders",
		UseLLM:      true,
	})
	require.NoError(t, err)
	require.NotEqual(t, "unanswerable", resDegraded.Status)
	require.NotEmpty(t, resDegraded.MatchedTables)
	require.Equal(t, 1, modelSvc.embedCalls)
	require.Zero(t, modelSvc.rerankModelCalls)
	require.Zero(t, modelSvc.rerankCalls)
}

var _ connector.Connector = (*stubGovVerifyConnector)(nil)

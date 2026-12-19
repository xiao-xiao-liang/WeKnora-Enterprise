package compiler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type stubVerifyJoinConnector struct {
	stubIngestConnector
	mu          sync.Mutex
	verifyCalls []string
	verifyFn    func(leftSchema, leftTable, leftCol, rightSchema, rightTable, rightCol string) (bool, error)
}

func (c *stubVerifyJoinConnector) VerifyJoin(
	_ context.Context,
	leftSchema, leftTable, leftCol, rightSchema, rightTable, rightCol string,
) (bool, error) {
	key := fmt.Sprintf("%s.%s.%s->%s.%s.%s", leftSchema, leftTable, leftCol, rightSchema, rightTable, rightCol)
	c.mu.Lock()
	c.verifyCalls = append(c.verifyCalls, key)
	c.mu.Unlock()
	if c.verifyFn != nil {
		return c.verifyFn(leftSchema, leftTable, leftCol, rightSchema, rightTable, rightCol)
	}
	return false, nil
}

type stubSearchVectorStore struct {
	*stubIngestVectorStore
	searchFn func(ctx context.Context, queryVector []float32, filter vector.SearchFilter, topK int) ([]vector.SearchHit, error)
}

func (s *stubSearchVectorStore) Search(
	ctx context.Context,
	queryVector []float32,
	filter vector.SearchFilter,
	topK int,
) ([]vector.SearchHit, error) {
	if s.searchFn != nil {
		return s.searchFn(ctx, queryVector, filter, topK)
	}
	return nil, nil
}

func TestHasDistinctValueOverlap(t *testing.T) {
	overlap, disjoint := HasDistinctValueOverlap(types.JSON(`[1, 2, 3]`), types.JSON(`["2.0", "5"]`))
	require.True(t, overlap)
	require.False(t, disjoint)

	overlap, disjoint = HasDistinctValueOverlap(types.JSON(`["a", "b"]`), types.JSON(`["c", "d"]`))
	require.False(t, overlap)
	require.True(t, disjoint)

	overlap, disjoint = HasDistinctValueOverlap(types.JSON(`[]`), types.JSON(`[1, 2]`))
	require.False(t, overlap)
	require.False(t, disjoint)
}

func TestResolveSemanticFKs_DataBackedVerifyJoinAndDefaultJoin(t *testing.T) {
	ctx := context.Background()
	db := &types.OntologyDatabase{
		ID:               "db-sfk",
		TenantID:         99,
		ChatModelID:      "chat-1",
		EmbeddingModelID: "emb-1",
	}
	schema := &types.OntologySchema{ID: "sch-1", TenantID: 99, DatabaseID: "db-sfk", Name: "public"}
	tables := []*types.OntologyTable{
		{ID: "t-orders", TenantID: 99, DatabaseID: "db-sfk", SchemaID: "sch-1", Name: "orders", PK: types.OntologyStringList{"id"}},
		{ID: "t-orders-old", TenantID: 99, DatabaseID: "db-sfk", SchemaID: "sch-1", Name: "orders_2023", PK: types.OntologyStringList{"id"}},
		{ID: "t-customers", TenantID: 99, DatabaseID: "db-sfk", SchemaID: "sch-1", Name: "customers", PK: types.OntologyStringList{"id"}},
		{ID: "t-merchants", TenantID: 99, DatabaseID: "db-sfk", SchemaID: "sch-1", Name: "merchants", PK: types.OntologyStringList{"id"}},
		{ID: "t-regions", TenantID: 99, DatabaseID: "db-sfk", SchemaID: "sch-1", Name: "regions", PK: types.OntologyStringList{"code"}},
	}

	boolTrue := true
	columns := []*types.OntologyColumn{
		{ID: "c-ord-id", TenantID: 99, DatabaseID: "db-sfk", TableID: "t-orders", Name: "id", DataType: "bigint", IsUnique: &boolTrue},
		{ID: "c-ord-cust", TenantID: 99, DatabaseID: "db-sfk", TableID: "t-orders", Name: "customer_id", DataType: "bigint", DistinctValues: types.JSON(`[1, 2, 3]`)},
		{ID: "c-ord-merch", TenantID: 99, DatabaseID: "db-sfk", TableID: "t-orders", Name: "merchant_id", DataType: "varchar(32)", DistinctValues: types.JSON(`["m-1", "m-2"]`)},
		{ID: "c-ord-backup-merch", TenantID: 99, DatabaseID: "db-sfk", TableID: "t-orders", Name: "backup_merchant_id", DataType: "varchar(32)", DistinctValues: types.JSON(`["m-1", "m-9"]`)},
		{ID: "c-ord-disjoint", TenantID: 99, DatabaseID: "db-sfk", TableID: "t-orders", Name: "legacy_code", DataType: "varchar(32)", DistinctValues: types.JSON(`["X1", "X2"]`)},
		{ID: "c-ord-nomatch", TenantID: 99, DatabaseID: "db-sfk", TableID: "t-orders", Name: "ghost_region", DataType: "varchar(32)"},
		{ID: "c-ord23-id", TenantID: 99, DatabaseID: "db-sfk", TableID: "t-orders-old", Name: "id", DataType: "bigint"},
		{ID: "c-cust-id", TenantID: 99, DatabaseID: "db-sfk", TableID: "t-customers", Name: "id", DataType: "bigint", IsUnique: &boolTrue, DistinctValues: types.JSON(`[1, 2, 3]`)},
		{ID: "c-merch-id", TenantID: 99, DatabaseID: "db-sfk", TableID: "t-merchants", Name: "id", DataType: "varchar(32)", IsUnique: &boolTrue, DistinctValues: types.JSON(`["m-1", "m-2"]`)},
		{ID: "c-reg-code", TenantID: 99, DatabaseID: "db-sfk", TableID: "t-regions", Name: "code", DataType: "varchar(32)", IsUnique: &boolTrue, DistinctValues: types.JSON(`["US", "CN"]`)},
	}

	declaredFKs := []*types.OntologyForeignKey{
		{TenantID: 99, DatabaseID: "db-sfk", SourceColumnID: "c-ord-cust", TargetColumnID: "c-cust-id"},
	}

	attrs := []*types.OntologyColumnAttribute{
		{ID: "a-merch-id", TenantID: 99, DatabaseID: "db-sfk", TermID: "term-m", ColumnID: "c-merch-id", Name: "Merchant ID"},
		{ID: "a-reg-code", TenantID: 99, DatabaseID: "db-sfk", TermID: "term-r", ColumnID: "c-reg-code", Name: "Region Code"},
	}

	conn := &stubVerifyJoinConnector{
		verifyFn: func(ls, lt, lc, rs, rt, rc string) (bool, error) {
			if lt == "orders" && (lc == "merchant_id" || lc == "backup_merchant_id") && rt == "merchants" && rc == "id" {
				return true, nil
			}
			if lt == "orders" && lc == "ghost_region" && rt == "regions" && rc == "code" {
				// 真实库 JOIN 返回 0 行匹配：不得存库
				return false, nil
			}
			return false, errors.New("unexpected verify join")
		},
	}

	vecStore := &stubSearchVectorStore{
		stubIngestVectorStore: newStubIngestVectorStore(true),
		searchFn: func(_ context.Context, _ []float32, _ vector.SearchFilter, _ int) ([]vector.SearchHit, error) {
			// 把同族旧表列 c-ord23-id 也混在向量结果里，验证同族拦截
			return []vector.SearchHit{
				{ObjectType: types.OntologyObjectTypeColumn, ObjectID: "c-ord23-id", Score: 0.99},
				{ObjectType: types.OntologyObjectTypeColumnAttribute, ObjectID: "a-merch-id", Score: 0.95},
				{ObjectType: types.OntologyObjectTypeColumnAttribute, ObjectID: "a-reg-code", Score: 0.90},
			}, nil
		},
	}

	var seenPromptHadOrders2023 bool
	var mu sync.Mutex
	chatModel := &stubSemanticChatModel{
		fn: func(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
			sys := messages[0].Content
			user := messages[1].Content
			mu.Lock()
			if strings.Contains(user, "orders_2023") {
				seenPromptHadOrders2023 = true
			}
			mu.Unlock()

			if strings.Contains(sys, "default join path") {
				// 选择 orders.merchant_id -> merchants.id 的那条作为默认 Join
				for _, line := range strings.Split(user, "\n") {
					if strings.Contains(line, "orders.merchant_id ->") {
						start := strings.Index(line, `fk_id="`)
						if start >= 0 {
							rest := line[start+len(`fk_id="`):]
							end := strings.Index(rest, `"`)
							if end > 0 {
								return &types.ChatResponse{Content: fmt.Sprintf(`{"default_fk_id":%q,"rationale":"primary merchant"}`, rest[:end])}, nil
							}
						}
					}
				}
			}

			switch {
			case strings.Contains(user, "Source Column: merchant_id"):
				return &types.ChatResponse{Content: `{"target_column_id":"c-merch-id","rationale":"merchant identifier"}`}, nil
			case strings.Contains(user, "Source Column: backup_merchant_id"):
				return &types.ChatResponse{Content: `{"target_column_id":"c-merch-id","rationale":"secondary merchant identifier"}`}, nil
			case strings.Contains(user, "Source Column: legacy_code"):
				return &types.ChatResponse{Content: `{"target_column_id":"c-reg-code","rationale":"disjoint region"}`}, nil
			case strings.Contains(user, "Source Column: ghost_region"):
				return &types.ChatResponse{Content: `{"target_column_id":"c-reg-code","rationale":"region code"}`}, nil
			default:
				return &types.ChatResponse{Content: `{"target_column_id":null,"rationale":"no match"}`}, nil
			}
		},
	}

	res, err := ResolveSemanticFKs(ctx, conn, db, SemanticFKInput{
		Schemas:     []*types.OntologySchema{schema},
		Tables:      tables,
		Columns:     columns,
		DeclaredFKs: declaredFKs,
		TableSemantics: []TableSemanticResult{
			{
				TableID:   "t-orders",
				TableName: "orders",
				FKSuggestions: []FKSuggestion{
					{ColumnName: "merchant_id", Rationale: "refs merchants"},
					{ColumnName: "backup_merchant_id", Rationale: "refs merchants"},
					{ColumnName: "legacy_code", Rationale: "refs regions"},
					{ColumnName: "ghost_region", Rationale: "refs regions"},
				},
			},
		},
		ColumnAttributes: attrs,
		TableFamilyIndex: map[string]string{
			"t-orders":     "fam-orders",
			"t-orders-old": "fam-orders",
		},
	}, SemanticFKConfig{
		VectorStore:     vecStore,
		ChatLoader:      &stubChatModelLoader{chatModel: chatModel},
		EmbeddingLoader: &stubEmbeddingModelLoader{embedder: &stubIngestEmbedder{}},
	})
	require.NoError(t, err)
	require.False(t, seenPromptHadOrders2023, "cross-family sibling column must be filtered before prompting LLM")
	require.Equal(t, 1, res.DeclaredCount)
	require.Equal(t, 2, res.InferredCount)
	require.Equal(t, 1, res.RejectedDisjoint)
	require.Equal(t, 1, res.RejectedJoinCheck)
	require.Len(t, res.SemanticFKs, 3)

	// 验证 legacy_code 因 distinct_values 不相交被提前剪枝，没有调用 VerifyJoin。
	for _, vc := range conn.verifyCalls {
		require.NotContains(t, vc, "legacy_code")
	}
	require.Len(t, conn.verifyCalls, 3)

	defaultCount := 0
	var merchDefaultSrc string
	for _, fk := range res.SemanticFKs {
		require.True(t, fk.IsDataBacked)
		if fk.IsDefaultJoin {
			defaultCount++
		}
		if fk.TargetColumnID == "c-merch-id" && fk.IsDefaultJoin {
			merchDefaultSrc = fk.SourceColumnID
		}
	}
	require.Equal(t, 2, defaultCount)
	require.Equal(t, "c-ord-merch", merchDefaultSrc)
}

func TestDescribeAndEmbedColumnAttributes_RespectsCertifiedAndPrunesVectors(t *testing.T) {
	ctx := context.Background()
	db := &types.OntologyDatabase{
		ID:               "db-attr",
		TenantID:         55,
		ChatModelID:      "chat-1",
		EmbeddingModelID: "emb-1",
	}
	schema := &types.OntologySchema{ID: "sch-1", TenantID: 55, DatabaseID: "db-attr", Name: "public"}
	tbl := &types.OntologyTable{ID: "t-1", TenantID: 55, DatabaseID: "db-attr", SchemaID: "sch-1", Name: "orders"}
	cols := []*types.OntologyColumn{
		{ID: "c-1", TenantID: 55, DatabaseID: "db-attr", TableID: "t-1", Name: "amount", DataType: "numeric"},
		{ID: "c-2", TenantID: 55, DatabaseID: "db-attr", TableID: "t-1", Name: "status", DataType: "varchar(20)", SampleValues: types.JSON(`["paid","pending"]`)},
	}
	terms := []*types.OntologyTerm{
		{ID: "term-1", TenantID: 55, DatabaseID: "db-attr", Name: "Order", DisplayName: "Order", Description: "Customer purchase order"},
	}
	attrs := []*types.OntologyColumnAttribute{
		{ID: "a-1", TenantID: 55, DatabaseID: "db-attr", TermID: "term-1", ColumnID: "c-1", Name: "Order Amount", Description: "Manually certified amount description", Certified: true},
		{ID: "a-2", TenantID: 55, DatabaseID: "db-attr", TermID: "term-1", ColumnID: "c-2", Name: "Order Status", Description: "", Certified: false},
	}

	semRepo := newStubFullSemanticRepo()
	chatModel := &stubSemanticChatModel{
		fn: func(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
			require.NotContains(t, messages[1].Content, `"a-1"`)
			require.Contains(t, messages[1].Content, `"a-2"`)
			return &types.ChatResponse{
				Content: `{"descriptions":[{"attribute_id":"a-2","description":"Current payment fulfillment status of the customer order."}]}`,
			}, nil
		},
	}
	vecStore := newStubIngestVectorStore(true)
	require.NoError(t, vecStore.UpsertBatch(ctx, []vector.Record{
		{TenantID: 55, DatabaseID: "db-attr", ObjectType: types.OntologyObjectTypeTerm, ObjectID: "term-stale", Content: "stale", Embedding: []float32{0.1, 0.2}},
		{TenantID: 55, DatabaseID: "db-attr", ObjectType: types.OntologyObjectTypeColumnAttribute, ObjectID: "attr-stale", Content: "stale attr", Embedding: []float32{0.1, 0.2}},
	}))

	res, err := DescribeAndEmbedColumnAttributes(ctx, db, AttributeEnrichInput{
		Mode:             types.OntologyCompileModeFull,
		Schemas:          []*types.OntologySchema{schema},
		Tables:           []*types.OntologyTable{tbl},
		Columns:          cols,
		Terms:            terms,
		ColumnAttributes: attrs,
	}, AttributeEnrichConfig{
		SemanticRepo:    semRepo,
		VectorStore:     vecStore,
		ChatLoader:      &stubChatModelLoader{chatModel: chatModel},
		EmbeddingLoader: &stubEmbeddingModelLoader{embedder: &stubIngestEmbedder{}},
	})
	require.NoError(t, err)
	require.Equal(t, 1, res.DescriptionsUpdated)
	require.Equal(t, 1, res.TermEmbeddings)
	require.Equal(t, 2, res.AttributeEmbeddings)
	require.Equal(t, "Manually certified amount description", attrs[0].Description)
	require.Equal(t, "Current payment fulfillment status of the customer order.", attrs[1].Description)
	require.NotContains(t, vecStore.records, "db-attr\x00"+types.OntologyObjectTypeTerm+"\x00term-stale")
	require.NotContains(t, vecStore.records, "db-attr\x00"+types.OntologyObjectTypeColumnAttribute+"\x00attr-stale")
	require.Contains(t, vecStore.records, "db-attr\x00"+types.OntologyObjectTypeTerm+"\x00term-1")
	require.Contains(t, vecStore.records, "db-attr\x00"+types.OntologyObjectTypeColumnAttribute+"\x00a-1")
	require.Contains(t, vecStore.records, "db-attr\x00"+types.OntologyObjectTypeColumnAttribute+"\x00a-2")
}

type stubFullSemanticRepo struct {
	*stubTableSemanticStore
	terms        map[string]*types.OntologyTerm
	tableTerms   []*types.OntologyTableTerm
	colAttrsList map[string]*types.OntologyColumnAttribute
	families     []*types.OntologyTermFamily
	semanticFKs  []*types.OntologySemanticFK
	sqlAttrs     []*types.OntologySQLAttribute
}

func newStubFullSemanticRepo() *stubFullSemanticRepo {
	return &stubFullSemanticRepo{
		stubTableSemanticStore: newStubTableSemanticStore(),
		terms:                  make(map[string]*types.OntologyTerm),
		colAttrsList:           make(map[string]*types.OntologyColumnAttribute),
	}
}

func (r *stubFullSemanticRepo) IsAvailable() bool { return true }

func (r *stubFullSemanticRepo) UpsertTableTerm(ctx context.Context, tableID string, term *types.OntologyTerm) (*types.OntologyTerm, error) {
	persisted, err := r.stubTableSemanticStore.UpsertTableTerm(ctx, tableID, term)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *persisted
	r.terms[cp.ID] = &cp
	exists := false
	for _, tt := range r.tableTerms {
		if tt.TableID == tableID && tt.TermID == cp.ID {
			exists = true
			break
		}
	}
	if !exists {
		r.tableTerms = append(r.tableTerms, &types.OntologyTableTerm{
			TenantID: cp.TenantID,
			TableID:  tableID,
			TermID:   cp.ID,
		})
	}
	return persisted, nil
}

func (r *stubFullSemanticRepo) UpsertColumnAttribute(ctx context.Context, attr *types.OntologyColumnAttribute) error {
	if err := r.stubTableSemanticStore.UpsertColumnAttribute(ctx, attr); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *attr
	r.colAttrsList[cp.ID] = &cp
	return nil
}

func (r *stubFullSemanticRepo) ResetTableUncertifiedSemantics(_ context.Context, _ uint64, databaseID, tableID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resetCalledFor = append(r.resetCalledFor, tableID)

	protectedTerms := map[string]struct{}{}
	for _, term := range r.terms {
		if term != nil && term.Certified {
			protectedTerms[term.ID] = struct{}{}
		}
	}
	for _, sa := range r.sqlAttrs {
		if sa != nil && sa.TermID != "" {
			protectedTerms[sa.TermID] = struct{}{}
		}
	}
	for _, attr := range r.colAttrsList {
		if attr != nil && attr.Certified && attr.TermID != "" {
			protectedTerms[attr.TermID] = struct{}{}
		}
	}

	var keptStubTerms []*types.OntologyTerm
	for _, term := range r.stubTableSemanticStore.tableTerms[tableID] {
		if _, protected := protectedTerms[term.ID]; protected {
			keptStubTerms = append(keptStubTerms, term)
			continue
		}
		delete(r.stubTableSemanticStore.termsByDBName, databaseID+"\x00"+term.Name)
	}
	r.stubTableSemanticStore.tableTerms[tableID] = keptStubTerms

	for key, attr := range r.stubTableSemanticStore.colAttrs {
		if !attr.Certified {
			delete(r.stubTableSemanticStore.colAttrs, key)
		}
	}

	var nextLinks []*types.OntologyTableTerm
	stillLinkedTerms := map[string]struct{}{}
	for _, link := range r.tableTerms {
		if link.TableID == tableID {
			if _, protected := protectedTerms[link.TermID]; !protected {
				continue
			}
		}
		nextLinks = append(nextLinks, link)
		stillLinkedTerms[link.TermID] = struct{}{}
	}
	r.tableTerms = nextLinks

	for tid := range r.terms {
		if _, protected := protectedTerms[tid]; protected {
			continue
		}
		if _, linked := stillLinkedTerms[tid]; !linked {
			delete(r.terms, tid)
		}
	}
	for aid, attr := range r.colAttrsList {
		if _, exists := r.terms[attr.TermID]; !exists && !attr.Certified {
			delete(r.colAttrsList, aid)
		}
	}
	return nil
}

func (r *stubFullSemanticRepo) ListTerms(_ context.Context, _ uint64, _ string) ([]*types.OntologyTerm, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*types.OntologyTerm, 0, len(r.terms))
	for _, term := range r.terms {
		cp := *term
		out = append(out, &cp)
	}
	return out, nil
}

func (r *stubFullSemanticRepo) ListTableTerms(_ context.Context, _ uint64, _ string) ([]*types.OntologyTableTerm, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*types.OntologyTableTerm, 0, len(r.tableTerms))
	for _, link := range r.tableTerms {
		cp := *link
		out = append(out, &cp)
	}
	return out, nil
}

func (r *stubFullSemanticRepo) ListColumnAttributes(_ context.Context, _ uint64, _ string) ([]*types.OntologyColumnAttribute, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*types.OntologyColumnAttribute, 0, len(r.colAttrsList))
	for _, attr := range r.colAttrsList {
		cp := *attr
		out = append(out, &cp)
	}
	return out, nil
}

func (r *stubFullSemanticRepo) UpdateColumnAttributeDescription(_ context.Context, _ uint64, attrID, description string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if attr, ok := r.colAttrsList[attrID]; ok && !attr.Certified {
		attr.Description = description
	}
	return nil
}

func (r *stubFullSemanticRepo) ListTermFamilies(_ context.Context, _ uint64, _ string) ([]*types.OntologyTermFamily, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*types.OntologyTermFamily, 0, len(r.families))
	for _, f := range r.families {
		cp := *f
		out = append(out, &cp)
	}
	return out, nil
}

func (r *stubFullSemanticRepo) ReplaceTermFamilies(_ context.Context, _ uint64, _ string, families []*types.OntologyTermFamily) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := make([]*types.OntologyTermFamily, 0, len(families))
	certNames := make(map[string]struct{})
	for _, f := range r.families {
		if f != nil && f.Certified {
			cp := *f
			kept = append(kept, &cp)
			certNames[f.Name] = struct{}{}
		}
	}
	for _, f := range families {
		if f == nil || f.Certified {
			continue
		}
		if _, conflict := certNames[f.Name]; conflict {
			continue
		}
		cp := *f
		kept = append(kept, &cp)
	}
	r.families = kept
	return nil
}

func (r *stubFullSemanticRepo) ListSemanticFKs(_ context.Context, _ uint64, _ string) ([]*types.OntologySemanticFK, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*types.OntologySemanticFK, 0, len(r.semanticFKs))
	for _, fk := range r.semanticFKs {
		cp := *fk
		out = append(out, &cp)
	}
	return out, nil
}

func (r *stubFullSemanticRepo) ReplaceSemanticFKs(_ context.Context, _ uint64, _ string, fks []*types.OntologySemanticFK) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := make([]*types.OntologySemanticFK, 0, len(fks))
	protected := make(map[string]*types.OntologySemanticFK)
	for _, fk := range r.semanticFKs {
		if fk != nil && (fk.SourceType == types.OntologyFKSourceManual || fk.Certified || fk.IsRejected) {
			cp := *fk
			kept = append(kept, &cp)
			protected[fk.SourceColumnID+"\x00"+fk.TargetColumnID] = &cp
		}
	}
	for _, fk := range fks {
		if fk == nil {
			continue
		}
		dirKey := fk.SourceColumnID + "\x00" + fk.TargetColumnID
		if pf, exists := protected[dirKey]; exists {
			if !pf.IsRejected && !fk.IsRejected && pf.ID != "" && fk.ID == pf.ID {
				pf.IsDefaultJoin = fk.IsDefaultJoin
			}
			continue
		}
		if fk.SourceType == types.OntologyFKSourceManual || fk.Certified || fk.IsRejected {
			continue
		}
		cp := *fk
		kept = append(kept, &cp)
	}
	r.semanticFKs = kept
	return nil
}

func (r *stubFullSemanticRepo) ListSQLAttributes(_ context.Context, tenantID uint64, databaseID string) ([]*types.OntologySQLAttribute, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*types.OntologySQLAttribute, 0, len(r.sqlAttrs))
	for _, sa := range r.sqlAttrs {
		if sa != nil && (tenantID == 0 || sa.TenantID == tenantID) && (databaseID == "" || sa.DatabaseID == databaseID) {
			cp := *sa
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *stubFullSemanticRepo) GetTermByID(context.Context, uint64, string, string) (*types.OntologyTerm, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *stubFullSemanticRepo) UpdateTermGovernance(context.Context, uint64, string, string, *string, *string, *[]string, *bool) (*types.OntologyTerm, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *stubFullSemanticRepo) GetColumnAttributeByID(context.Context, uint64, string, string) (*types.OntologyColumnAttribute, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *stubFullSemanticRepo) UpdateColumnAttributeGovernance(context.Context, uint64, string, string, *string, *string, *bool) (*types.OntologyColumnAttribute, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *stubFullSemanticRepo) GetTermFamilyByID(context.Context, uint64, string, string) (*types.OntologyTermFamily, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *stubFullSemanticRepo) CreateTermFamily(context.Context, *types.OntologyTermFamily) error {
	return nil
}
func (r *stubFullSemanticRepo) UpdateTermFamily(context.Context, uint64, string, string, *string, *string, *[]string, *bool) (*types.OntologyTermFamily, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *stubFullSemanticRepo) DeleteTermFamily(context.Context, uint64, string, string) error {
	return types.ErrOntologyObjectNotFound
}
func (r *stubFullSemanticRepo) GetSemanticFKByID(context.Context, uint64, string, string) (*types.OntologySemanticFK, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *stubFullSemanticRepo) CreateSemanticFK(context.Context, *types.OntologySemanticFK) error {
	return nil
}
func (r *stubFullSemanticRepo) UpdateSemanticFK(context.Context, uint64, string, string, *bool, *bool, *bool) (*types.OntologySemanticFK, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *stubFullSemanticRepo) DeleteSemanticFK(context.Context, uint64, string, string) (bool, *types.OntologySemanticFK, error) {
	return false, nil, types.ErrOntologyObjectNotFound
}
func (r *stubFullSemanticRepo) GetSQLAttributeByID(context.Context, uint64, string, string) (*types.OntologySQLAttribute, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *stubFullSemanticRepo) ListSQLAttributesFiltered(context.Context, uint64, string, string, string, string, int, int) ([]*types.OntologySQLAttribute, int, error) {
	return nil, 0, nil
}
func (r *stubFullSemanticRepo) CreateSQLAttribute(context.Context, *types.OntologySQLAttribute) error {
	return nil
}
func (r *stubFullSemanticRepo) UpdateSQLAttribute(context.Context, uint64, string, string, *string, *string, *string, *string, *bool) (*types.OntologySQLAttribute, error) {
	return nil, types.ErrOntologyObjectNotFound
}
func (r *stubFullSemanticRepo) DeleteSQLAttribute(context.Context, uint64, string, string) error {
	return types.ErrOntologyObjectNotFound
}

var _ json.Marshaler = (*types.JSON)(nil)

func TestResolveSemanticFKs_IncrementalPreservesSkippedTableInferredFKs(t *testing.T) {
	ctx := context.Background()
	db := &types.OntologyDatabase{
		ID:          "db-inc",
		TenantID:    88,
		ChatModelID: "chat-1",
	}
	schema := &types.OntologySchema{ID: "sch-1", TenantID: 88, DatabaseID: "db-inc", Name: "public"}
	tables := []*types.OntologyTable{
		{ID: "t-orders", TenantID: 88, DatabaseID: "db-inc", SchemaID: "sch-1", Name: "orders", PK: types.OntologyStringList{"id"}},
		{ID: "t-orders-old", TenantID: 88, DatabaseID: "db-inc", SchemaID: "sch-1", Name: "orders_2023", PK: types.OntologyStringList{"id"}},
		{ID: "t-customers", TenantID: 88, DatabaseID: "db-inc", SchemaID: "sch-1", Name: "customers", PK: types.OntologyStringList{"id"}},
		{ID: "t-invoices", TenantID: 88, DatabaseID: "db-inc", SchemaID: "sch-1", Name: "invoices", PK: types.OntologyStringList{"id"}},
	}
	boolTrue := true
	columns := []*types.OntologyColumn{
		{ID: "c-ord-id", TenantID: 88, DatabaseID: "db-inc", TableID: "t-orders", Name: "id", DataType: "bigint", IsUnique: &boolTrue},
		{ID: "c-ord-cust", TenantID: 88, DatabaseID: "db-inc", TableID: "t-orders", Name: "customer_id", DataType: "bigint"},
		{ID: "c-ord-stale-fam", TenantID: 88, DatabaseID: "db-inc", TableID: "t-orders", Name: "prev_order_id", DataType: "bigint"},
		{ID: "c-ord23-id", TenantID: 88, DatabaseID: "db-inc", TableID: "t-orders-old", Name: "id", DataType: "bigint", IsUnique: &boolTrue},
		{ID: "c-cust-id", TenantID: 88, DatabaseID: "db-inc", TableID: "t-customers", Name: "id", DataType: "bigint", IsUnique: &boolTrue},
		{ID: "c-inv-id", TenantID: 88, DatabaseID: "db-inc", TableID: "t-invoices", Name: "id", DataType: "bigint", IsUnique: &boolTrue},
		{ID: "c-inv-cust", TenantID: 88, DatabaseID: "db-inc", TableID: "t-invoices", Name: "customer_id", DataType: "bigint"},
		{ID: "c-inv-old-col", TenantID: 88, DatabaseID: "db-inc", TableID: "t-invoices", Name: "legacy_ref", DataType: "bigint"},
	}

	existingFKs := []*types.OntologySemanticFK{
		// 1) 跳过表 orders 的有效推断外键：增量模式下必须保留，且沿用原有 ID 与 IsDefaultJoin=true。
		{
			ID:             "sfk-preserve-ord-cust",
			TenantID:       88,
			DatabaseID:     "db-inc",
			SourceColumnID: "c-ord-cust",
			TargetColumnID: "c-cust-id",
			SourceType:     types.OntologyFKSourceInferred,
			IsDataBacked:   true,
			IsDefaultJoin:  true,
		},
		// 2) 目标列已不存在于最新目录的旧推断外键：应淘汰。
		{
			ID:             "sfk-drop-deleted-target",
			TenantID:       88,
			DatabaseID:     "db-inc",
			SourceColumnID: "c-ord-cust",
			TargetColumnID: "c-deleted-target",
			SourceType:     types.OntologyFKSourceInferred,
			IsDataBacked:   true,
		},
		// 3) 跨同构表族的旧推断外键：应淘汰。
		{
			ID:             "sfk-drop-cross-family",
			TenantID:       88,
			DatabaseID:     "db-inc",
			SourceColumnID: "c-ord-stale-fam",
			TargetColumnID: "c-ord23-id",
			SourceType:     types.OntologyFKSourceInferred,
			IsDataBacked:   true,
		},
		// 4) 未被跳过的表 invoices 的旧推断外键：应丢弃并由本轮重新解析。
		{
			ID:             "sfk-drop-recompiled-table",
			TenantID:       88,
			DatabaseID:     "db-inc",
			SourceColumnID: "c-inv-old-col",
			TargetColumnID: "c-cust-id",
			SourceType:     types.OntologyFKSourceInferred,
			IsDataBacked:   true,
		},
	}

	conn := &stubVerifyJoinConnector{
		verifyFn: func(_, lt, lc, _, rt, rc string) (bool, error) {
			return lt == "invoices" && lc == "customer_id" && rt == "customers" && rc == "id", nil
		},
	}
	chatModel := &stubSemanticChatModel{
		fn: func(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
			if strings.Contains(messages[1].Content, "Source Column: customer_id") {
				return &types.ChatResponse{Content: `{"target_column_id":"c-cust-id","rationale":"customer FK"}`}, nil
			}
			return &types.ChatResponse{Content: `{"target_column_id":null,"rationale":"none"}`}, nil
		},
	}

	baseInput := SemanticFKInput{
		Mode:                types.OntologyCompileModeIncremental,
		Schemas:             []*types.OntologySchema{schema},
		Tables:              tables,
		Columns:             columns,
		ExistingSemanticFKs: existingFKs,
		TableSemantics: []TableSemanticResult{
			{TableID: "t-orders", TableName: "orders", Skipped: true},
			{TableID: "t-orders-old", TableName: "orders_2023", Skipped: true},
			{TableID: "t-customers", TableName: "customers", Skipped: true},
			{
				TableID:   "t-invoices",
				TableName: "invoices",
				Skipped:   false,
				FKSuggestions: []FKSuggestion{
					{ColumnName: "customer_id", Rationale: "refs customers"},
				},
			},
		},
		TableFamilyIndex: map[string]string{
			"t-orders":     "fam-orders",
			"t-orders-old": "fam-orders",
		},
	}

	incRes, err := ResolveSemanticFKs(ctx, conn, db, baseInput, SemanticFKConfig{
		ChatLoader: &stubChatModelLoader{chatModel: chatModel},
	})
	require.NoError(t, err)
	require.Equal(t, 1, incRes.PreservedInferredCount)
	require.Equal(t, 2, incRes.InferredCount)
	require.Len(t, incRes.SemanticFKs, 2)

	byEdge := map[string]*types.OntologySemanticFK{}
	for _, fk := range incRes.SemanticFKs {
		byEdge[fk.SourceColumnID+"->"+fk.TargetColumnID] = fk
	}
	preserved := byEdge["c-ord-cust->c-cust-id"]
	require.NotNil(t, preserved)
	require.Equal(t, "sfk-preserve-ord-cust", preserved.ID)
	require.True(t, preserved.IsDefaultJoin)
	require.True(t, preserved.IsDataBacked)

	newlyInferred := byEdge["c-inv-cust->c-cust-id"]
	require.NotNil(t, newlyInferred)
	require.Equal(t, types.OntologyFKSourceInferred, newlyInferred.SourceType)
	require.True(t, newlyInferred.IsDefaultJoin)

	// 全量模式不会保留未重新验证的既有推断外键
	fullInput := baseInput
	fullInput.Mode = types.OntologyCompileModeFull
	fullRes, err := ResolveSemanticFKs(ctx, conn, db, fullInput, SemanticFKConfig{
		ChatLoader: &stubChatModelLoader{chatModel: chatModel},
	})
	require.NoError(t, err)
	require.Equal(t, 0, fullRes.PreservedInferredCount)
	require.Len(t, fullRes.SemanticFKs, 1)
	require.Equal(t, "c-inv-cust", fullRes.SemanticFKs[0].SourceColumnID)
}

func TestResolveSemanticFKs_GovernanceProtectionAndDefaultJoin(t *testing.T) {
	ctx := context.Background()
	db := &types.OntologyDatabase{
		ID:          "db-gov",
		TenantID:    77,
		ChatModelID: "chat-1",
	}
	schema := &types.OntologySchema{ID: "sch-1", TenantID: 77, DatabaseID: "db-gov", Name: "public"}
	tables := []*types.OntologyTable{
		{ID: "t-orders", TenantID: 77, DatabaseID: "db-gov", SchemaID: "sch-1", Name: "orders", PK: types.OntologyStringList{"id"}},
		{ID: "t-users", TenantID: 77, DatabaseID: "db-gov", SchemaID: "sch-1", Name: "users", PK: types.OntologyStringList{"id"}},
	}
	boolTrue := true
	columns := []*types.OntologyColumn{
		{ID: "c-ord-user", TenantID: 77, DatabaseID: "db-gov", TableID: "t-orders", Name: "user_id", DataType: "bigint"},
		{ID: "c-ord-owner", TenantID: 77, DatabaseID: "db-gov", TableID: "t-orders", Name: "owner_id", DataType: "bigint"},
		{ID: "c-ord-rej", TenantID: 77, DatabaseID: "db-gov", TableID: "t-orders", Name: "bad_ref_id", DataType: "bigint"},
		{ID: "c-ord-decl-rej", TenantID: 77, DatabaseID: "db-gov", TableID: "t-orders", Name: "legacy_user_id", DataType: "bigint"},
		{ID: "c-usr-id", TenantID: 77, DatabaseID: "db-gov", TableID: "t-users", Name: "id", DataType: "bigint", IsUnique: &boolTrue},
	}

	conn := &stubVerifyJoinConnector{
		verifyFn: func(_, _, lc, _, _, rc string) (bool, error) {
			return lc == "bad_ref_id" && rc == "id", nil
		},
	}
	chatModel := &stubSemanticChatModel{
		fn: func(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
			if strings.Contains(messages[0].Content, "select the target column") {
				return &types.ChatResponse{Content: `{"target_column_id":"c-usr-id","rationale":"would resurrect"}`}, nil
			}
			return &types.ChatResponse{Content: `{"default_fk_id":"sfk-decl","rationale":"prefer declared"}`}, nil
		},
	}

	res, err := ResolveSemanticFKs(ctx, conn, db, SemanticFKInput{
		Mode:    types.OntologyCompileModeFull,
		Schemas: []*types.OntologySchema{schema},
		Tables:  tables,
		Columns: columns,
		DeclaredFKs: []*types.OntologyForeignKey{
			{TenantID: 77, DatabaseID: "db-gov", SourceColumnID: "c-ord-user", TargetColumnID: "c-usr-id"},
			// This physical FK was rejected by a user, so it must stay blocked.
			{TenantID: 77, DatabaseID: "db-gov", SourceColumnID: "c-ord-decl-rej", TargetColumnID: "c-usr-id"},
		},
		ExistingSemanticFKs: []*types.OntologySemanticFK{
			{
				ID:             "sfk-manual-default",
				TenantID:       77,
				DatabaseID:     "db-gov",
				SourceColumnID: "c-ord-owner",
				TargetColumnID: "c-usr-id",
				SourceType:     types.OntologyFKSourceManual,
				IsDataBacked:   false,
				IsDefaultJoin:  true,
				Certified:      true,
			},
			// Rejected in reverse direction (c-usr-id -> c-ord-rej) to test symmetric blocking.
			{
				ID:             "sfk-rejected-inferred",
				TenantID:       77,
				DatabaseID:     "db-gov",
				SourceColumnID: "c-usr-id",
				TargetColumnID: "c-ord-rej",
				SourceType:     types.OntologyFKSourceInferred,
				IsRejected:     true,
			},
			{
				ID:             "sfk-rejected-declared",
				TenantID:       77,
				DatabaseID:     "db-gov",
				SourceColumnID: "c-ord-decl-rej",
				TargetColumnID: "c-usr-id",
				SourceType:     types.OntologyFKSourceDeclared,
				IsRejected:     true,
			},
		},
		TableSemantics: []TableSemanticResult{
			{
				TableID: "t-orders",
				FKSuggestions: []FKSuggestion{
					{ColumnName: "bad_ref_id", Rationale: "blocked"},
				},
			},
		},
	}, SemanticFKConfig{
		ChatLoader: &stubChatModelLoader{chatModel: chatModel},
	})
	require.NoError(t, err)
	require.Empty(t, conn.verifyCalls, "rejected column pair must be filtered before VerifyJoin")
	require.Len(t, res.SemanticFKs, 2)

	byEdge := map[string]*types.OntologySemanticFK{}
	for _, fk := range res.SemanticFKs {
		byEdge[fk.SourceColumnID+"->"+fk.TargetColumnID] = fk
	}
	require.Contains(t, byEdge, "c-ord-owner->c-usr-id")
	require.Contains(t, byEdge, "c-ord-user->c-usr-id")
	require.NotContains(t, byEdge, "c-ord-rej->c-usr-id")
	require.NotContains(t, byEdge, "c-ord-decl-rej->c-usr-id")
	require.True(t, byEdge["c-ord-owner->c-usr-id"].IsDefaultJoin, "certified manual default join must beat declared FK")
	require.False(t, byEdge["c-ord-user->c-usr-id"].IsDefaultJoin)
}

func TestDescribeAndEmbedColumnAttributes_SyncsAndPrunesSQLAttributes(t *testing.T) {
	ctx := context.Background()
	db := &types.OntologyDatabase{
		ID:               "db-sqlattr",
		TenantID:         56,
		EmbeddingModelID: "emb-1",
	}
	terms := []*types.OntologyTerm{
		{ID: "term-1", TenantID: 56, DatabaseID: "db-sqlattr", Name: "Order", DisplayName: "Order"},
	}
	sqlAttrs := []*types.OntologySQLAttribute{
		{
			ID:            "sa-1",
			TenantID:      56,
			DatabaseID:    "db-sqlattr",
			TermID:        "term-1",
			Name:          "net_gmv",
			Description:   "Net paid GMV",
			SQLExpression: "SUM(amount - discount)",
			Certified:     true,
		},
	}

	vecStore := newStubIngestVectorStore(true)
	require.NoError(t, vecStore.UpsertBatch(ctx, []vector.Record{
		{TenantID: 56, DatabaseID: "db-sqlattr", ObjectType: types.OntologyObjectTypeSQLAttribute, ObjectID: "sa-stale", Content: "stale", Embedding: []float32{0.1, 0.2}},
	}))

	res, err := DescribeAndEmbedColumnAttributes(ctx, db, AttributeEnrichInput{
		Mode:          types.OntologyCompileModeFull,
		Terms:         terms,
		SQLAttributes: sqlAttrs,
	}, AttributeEnrichConfig{
		VectorStore:     vecStore,
		EmbeddingLoader: &stubEmbeddingModelLoader{embedder: &stubIngestEmbedder{}},
	})
	require.NoError(t, err)
	require.Equal(t, 1, res.SQLAttributeEmbeddings)
	require.NotContains(t, vecStore.records, "db-sqlattr\x00"+types.OntologyObjectTypeSQLAttribute+"\x00sa-stale")
	rec, ok := vecStore.records["db-sqlattr\x00"+types.OntologyObjectTypeSQLAttribute+"\x00sa-1"]
	require.True(t, ok)
	require.Contains(t, rec.Content, "sql_attribute: net_gmv")
	require.Contains(t, rec.Content, "term: Order")
	require.Contains(t, rec.Content, "SUM(amount - discount)")
}

type stubFKTestReranker struct {
	modelID string
	fn      func(ctx context.Context, query string, documents []string) ([]rerank.RankResult, error)
}

func (r *stubFKTestReranker) Rerank(ctx context.Context, query string, documents []string) ([]rerank.RankResult, error) {
	return r.fn(ctx, query, documents)
}
func (r *stubFKTestReranker) GetModelName() string { return "stub-rerank" }
func (r *stubFKTestReranker) GetModelID() string   { return r.modelID }

type stubFKRerankLoader struct {
	reranker rerank.Reranker
	err      error
}

func (l *stubFKRerankLoader) GetRerankModel(context.Context, string) (rerank.Reranker, error) {
	if l.err != nil {
		return nil, l.err
	}
	return l.reranker, nil
}

func TestResolveSemanticFKs_RerankAndSoftDegradation(t *testing.T) {
	ctx := context.Background()
	schema := &types.OntologySchema{ID: "sch-1", TenantID: 77, DatabaseID: "db-rk", Name: "public"}
	tables := []*types.OntologyTable{
		{ID: "t-orders", TenantID: 77, DatabaseID: "db-rk", SchemaID: "sch-1", Name: "orders", PK: types.OntologyStringList{"id"}},
		{ID: "t-decoy", TenantID: 77, DatabaseID: "db-rk", SchemaID: "sch-1", Name: "legacy_logs", PK: types.OntologyStringList{"id"}},
		{ID: "t-accounts", TenantID: 77, DatabaseID: "db-rk", SchemaID: "sch-1", Name: "accounts", PK: types.OntologyStringList{"id"}},
	}
	boolTrue := true
	columns := []*types.OntologyColumn{
		{ID: "c-o-id", TenantID: 77, DatabaseID: "db-rk", TableID: "t-orders", Name: "id", DataType: "bigint", IsUnique: &boolTrue},
		{ID: "c-o-acct", TenantID: 77, DatabaseID: "db-rk", TableID: "t-orders", Name: "buyer_ref", DataType: "varchar(32)"},
		{ID: "c-decoy-id", TenantID: 77, DatabaseID: "db-rk", TableID: "t-decoy", Name: "id", DataType: "varchar(32)", IsUnique: &boolTrue},
		{ID: "c-acct-id", TenantID: 77, DatabaseID: "db-rk", TableID: "t-accounts", Name: "id", DataType: "varchar(32)", IsUnique: &boolTrue, Description: "Account identifier"},
	}

	vecStore := &stubSearchVectorStore{
		stubIngestVectorStore: newStubIngestVectorStore(true),
		searchFn: func(_ context.Context, _ []float32, _ vector.SearchFilter, topK int) ([]vector.SearchHit, error) {
			// Verify 2x candidate expansion when reranker is enabled (SearchTopK=1 -> topK=2).
			hits := []vector.SearchHit{
				{ObjectType: types.OntologyObjectTypeColumn, ObjectID: "c-decoy-id", Score: 0.95},
				{ObjectType: types.OntologyObjectTypeColumn, ObjectID: "c-acct-id", Score: 0.60},
			}
			if topK < len(hits) {
				return hits[:topK], nil
			}
			return hits, nil
		},
	}

	conn := &stubVerifyJoinConnector{
		verifyFn: func(_, lt, lc, _, rt, rc string) (bool, error) {
			return lt == "orders" && lc == "buyer_ref" && rt == "accounts" && rc == "id", nil
		},
	}

	// LLM intentionally picks the top candidate presented to it, proving rerank ordering matters when SearchTopK=1.
	pickFirstLLM := &stubSemanticChatModel{fn: func(_ context.Context, msgs []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
		prompt := msgs[len(msgs)-1].Content
		if strings.Contains(prompt, `target_column_id="c-acct-id"`) {
			return &types.ChatResponse{Content: `{"target_column_id":"c-acct-id","rationale":"accounts"}`}, nil
		}
		return &types.ChatResponse{Content: `{"target_column_id":"c-decoy-id","rationale":"decoy"}`}, nil
	}}

	input := SemanticFKInput{
		Mode:      types.OntologyCompileModeFull,
		Schemas:   []*types.OntologySchema{schema},
		Tables:    tables,
		Columns:   columns,
		TableSemantics: []TableSemanticResult{
			{TableID: "t-orders", TableName: "orders", FKSuggestions: []FKSuggestion{{ColumnName: "buyer_ref", Rationale: "points to account"}}},
		},
	}

	t.Run("rerank_promotes_lower_vector_candidate", func(t *testing.T) {
		db := &types.OntologyDatabase{
			ID:               "db-rk",
			TenantID:         77,
			ChatModelID:      "chat-1",
			EmbeddingModelID: "emb-1",
			RerankModelID:    "rk-1",
		}
		rk := &stubFKTestReranker{
			modelID: "rk-1",
			fn: func(_ context.Context, _ string, docs []string) ([]rerank.RankResult, error) {
				require.Len(t, docs, 2)
				results := make([]rerank.RankResult, len(docs))
				for i, d := range docs {
					score := 0.1
					if strings.Contains(d, "accounts.id") {
						score = 0.99
					}
					results[i] = rerank.RankResult{Index: i, RelevanceScore: score}
				}
				return results, nil
			},
		}
		res, err := ResolveSemanticFKs(ctx, conn, db, input, SemanticFKConfig{
			VectorStore:     vecStore,
			ChatLoader:      &stubChatModelLoader{chatModel: pickFirstLLM},
			EmbeddingLoader: &stubEmbeddingModelLoader{embedder: &stubIngestEmbedder{}},
			RerankLoader:    &stubFKRerankLoader{reranker: rk},
			SearchTopK:      1,
		})
		require.NoError(t, err)
		require.True(t, res.RerankApplied)
		require.Len(t, res.SemanticFKs, 1)
		require.Equal(t, "c-acct-id", res.SemanticFKs[0].TargetColumnID)
	})

	t.Run("rerank_timeout_soft_degrades_to_vector_order", func(t *testing.T) {
		db := &types.OntologyDatabase{
			ID:               "db-rk",
			TenantID:         77,
			ChatModelID:      "chat-1",
			EmbeddingModelID: "emb-1",
			RerankModelID:    "rk-slow",
		}
		slowRK := &stubFKTestReranker{
			modelID: "rk-slow",
			fn: func(ctx context.Context, _ string, _ []string) ([]rerank.RankResult, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}
		res, err := ResolveSemanticFKs(ctx, conn, db, input, SemanticFKConfig{
			VectorStore:     vecStore,
			ChatLoader:      &stubChatModelLoader{chatModel: pickFirstLLM},
			EmbeddingLoader: &stubEmbeddingModelLoader{embedder: &stubIngestEmbedder{}},
			RerankLoader:    &stubFKRerankLoader{reranker: slowRK},
			RerankTimeout:   20 * time.Millisecond,
			SearchTopK:      1,
		})
		require.NoError(t, err)
		require.False(t, res.RerankApplied)
		// Soft degraded to vector order (decoy is top-1 -> VerifyJoin returns false -> 0 FKs, no error).
		require.Empty(t, res.SemanticFKs)
	})
}

func TestDescribeAndEmbedColumnAttributes_UsesFastChatModelWithFallback(t *testing.T) {
	ctx := context.Background()
	schema := &types.OntologySchema{ID: "sch-1", TenantID: 78, DatabaseID: "db-attr", Name: "public"}
	tbl := &types.OntologyTable{ID: "t-1", TenantID: 78, DatabaseID: "db-attr", SchemaID: "sch-1", Name: "orders"}
	col := &types.OntologyColumn{ID: "c-1", TenantID: 78, DatabaseID: "db-attr", TableID: "t-1", Name: "total_amount", DataType: "numeric"}
	term := &types.OntologyTerm{ID: "term-1", TenantID: 78, DatabaseID: "db-attr", Name: "Order"}
	attr := &types.OntologyColumnAttribute{ID: "attr-1", TenantID: 78, DatabaseID: "db-attr", TermID: "term-1", ColumnID: "c-1", Name: "TotalAmount"}

	var primaryCalls, fastCalls int
	primaryLLM := &stubSemanticChatModel{fn: func(_ context.Context, _ []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
		primaryCalls++
		return &types.ChatResponse{Content: `{"descriptions":[{"attribute_id":"attr-1","description":"Primary desc"}]}`}, nil
	}}
	fastLLM := &stubSemanticChatModel{fn: func(_ context.Context, _ []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
		fastCalls++
		return &types.ChatResponse{Content: `{"descriptions":[{"attribute_id":"attr-1","description":"Fast desc"}]}`}, nil
	}}

	res, err := DescribeAndEmbedColumnAttributes(ctx, &types.OntologyDatabase{
		ID:              "db-attr",
		TenantID:        78,
		ChatModelID:     "chat-main",
		FastChatModelID: "chat-fast",
	}, AttributeEnrichInput{
		Mode:             types.OntologyCompileModeFull,
		Schemas:          []*types.OntologySchema{schema},
		Tables:           []*types.OntologyTable{tbl},
		Columns:          []*types.OntologyColumn{col},
		Terms:            []*types.OntologyTerm{term},
		ColumnAttributes: []*types.OntologyColumnAttribute{attr},
	}, AttributeEnrichConfig{
		ChatLoader: &multiChatModelLoader{
			models: map[string]chat.Chat{"chat-main": primaryLLM, "chat-fast": fastLLM},
		},
	})
	require.NoError(t, err)
	require.True(t, res.FastChatModelUsed)
	require.Equal(t, 1, fastCalls)
	require.Equal(t, 0, primaryCalls)
	require.Equal(t, "Fast desc", attr.Description)
}

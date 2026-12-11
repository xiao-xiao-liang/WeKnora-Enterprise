package compiler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/chat"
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

func (r *stubFullSemanticRepo) ResetTableUncertifiedSemantics(ctx context.Context, tenantID uint64, databaseID, tableID string) error {
	if err := r.stubTableSemanticStore.ResetTableUncertifiedSemantics(ctx, tenantID, databaseID, tableID); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	keptTerms := map[string]struct{}{}
	for _, tList := range r.tableTerms {
		if tList.TableID != tableID {
			keptTerms[tList.TermID] = struct{}{}
		}
	}
	var nextLinks []*types.OntologyTableTerm
	for _, link := range r.tableTerms {
		term := r.terms[link.TermID]
		if link.TableID == tableID && term != nil && !term.Certified {
			continue
		}
		nextLinks = append(nextLinks, link)
	}
	r.tableTerms = nextLinks
	for tid, term := range r.terms {
		if !term.Certified {
			if _, ok := keptTerms[tid]; !ok {
				delete(r.terms, tid)
			}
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
	r.families = make([]*types.OntologyTermFamily, 0, len(families))
	for _, f := range families {
		cp := *f
		r.families = append(r.families, &cp)
	}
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
	r.semanticFKs = make([]*types.OntologySemanticFK, 0, len(fks))
	for _, fk := range fks {
		cp := *fk
		r.semanticFKs = append(r.semanticFKs, &cp)
	}
	return nil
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

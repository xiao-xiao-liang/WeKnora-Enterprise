package compiler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type stubSemanticChatModel struct {
	fn func(ctx context.Context, messages []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error)
}

func (m *stubSemanticChatModel) Chat(ctx context.Context, messages []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error) {
	return m.fn(ctx, messages, opts)
}
func (m *stubSemanticChatModel) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not implemented")
}
func (m *stubSemanticChatModel) GetModelName() string { return "stub-chat" }
func (m *stubSemanticChatModel) GetModelID() string   { return "chat-1" }

type stubChatModelLoader struct {
	chatModel   chat.Chat
	err         error
	seenModelID string
	seenTenant  uint64
}

func (l *stubChatModelLoader) GetChatModel(ctx context.Context, modelID string) (chat.Chat, error) {
	l.seenModelID = modelID
	if tid, ok := ctx.Value(types.TenantIDContextKey).(uint64); ok {
		l.seenTenant = tid
	}
	if l.err != nil {
		return nil, l.err
	}
	return l.chatModel, nil
}

type stubTableSemanticStore struct {
	mu               sync.Mutex
	tableTerms       map[string][]*types.OntologyTerm
	termsByDBName    map[string]*types.OntologyTerm
	colAttrs         map[string]*types.OntologyColumnAttribute
	junctionFlags    map[string]bool
	columnDescs      map[string]string
	columnNotUseful  map[string]bool
	resetCalledFor   []string
	certifiedCols    map[string]bool
}

func newStubTableSemanticStore() *stubTableSemanticStore {
	return &stubTableSemanticStore{
		tableTerms:      make(map[string][]*types.OntologyTerm),
		termsByDBName:   make(map[string]*types.OntologyTerm),
		colAttrs:        make(map[string]*types.OntologyColumnAttribute),
		junctionFlags:   make(map[string]bool),
		columnDescs:     make(map[string]string),
		columnNotUseful: make(map[string]bool),
		certifiedCols:   make(map[string]bool),
	}
}

func (s *stubTableSemanticStore) HasNonFallbackTermForTable(_ context.Context, _ uint64, tableID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, term := range s.tableTerms[tableID] {
		if term.GenerationStatus != types.OntologyTermStatusFallback {
			return true, nil
		}
	}
	return false, nil
}

func (s *stubTableSemanticStore) ResetTableUncertifiedSemantics(_ context.Context, _ uint64, databaseID, tableID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetCalledFor = append(s.resetCalledFor, tableID)

	var kept []*types.OntologyTerm
	for _, term := range s.tableTerms[tableID] {
		if term.Certified {
			kept = append(kept, term)
			continue
		}
		delete(s.termsByDBName, databaseID+"\x00"+term.Name)
		for key, attr := range s.colAttrs {
			if attr.TermID == term.ID && !attr.Certified {
				delete(s.colAttrs, key)
			}
		}
	}
	s.tableTerms[tableID] = kept
	return nil
}

func (s *stubTableSemanticStore) SetTableJunctionFlag(_ context.Context, _ uint64, tableID string, isJunction bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.junctionFlags[tableID] = isJunction
	return nil
}

func (s *stubTableSemanticStore) UpdateColumnSemantics(_ context.Context, _ uint64, columnID, description string, isNotUseful bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if description != "" && !s.certifiedCols[columnID] {
		s.columnDescs[columnID] = description
	}
	s.columnNotUseful[columnID] = isNotUseful
	return nil
}

func (s *stubTableSemanticStore) UpsertTableTerm(_ context.Context, tableID string, term *types.OntologyTerm) (*types.OntologyTerm, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := term.DatabaseID + "\x00" + term.Name
	if existing, ok := s.termsByDBName[key]; ok {
		existing.DisplayName = term.DisplayName
		existing.Description = term.Description
		existing.Synonyms = append(types.OntologyStringList{}, term.Synonyms...)
		existing.GenerationStatus = term.GenerationStatus
		s.linkTableTermLocked(tableID, existing)
		cp := *existing
		return &cp, nil
	}
	cp := *term
	s.termsByDBName[key] = &cp
	s.linkTableTermLocked(tableID, &cp)
	ret := cp
	return &ret, nil
}

func (s *stubTableSemanticStore) linkTableTermLocked(tableID string, term *types.OntologyTerm) {
	for _, t := range s.tableTerms[tableID] {
		if t.ID == term.ID {
			return
		}
	}
	s.tableTerms[tableID] = append(s.tableTerms[tableID], term)
}

func (s *stubTableSemanticStore) UpsertColumnAttribute(_ context.Context, attr *types.OntologyColumnAttribute) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := attr.TermID + "\x00" + attr.ColumnID
	cp := *attr
	s.colAttrs[key] = &cp
	return nil
}

func TestTableSemantic_JSONHelperToleranceAndRetry(t *testing.T) {
	raw := "<think>reasoning about json...</think>\nHere is your result:\n```json\n{\n  \"fk_suggestions\": [\n    {\"column_name\": \"user_id\", \"rationale\": \"refs users\",},\n  ],\n  \"is_junction_table\": false,\n}\n```\nDone."
	parsed, err := ParseJSON[llmFKAndPKPayload](raw)
	require.NoError(t, err)
	require.Len(t, parsed.FKSuggestions, 1)
	require.Equal(t, "user_id", parsed.FKSuggestions[0].ColumnName)
	require.False(t, parsed.IsJunctionTable)

	// Retry recovers after malformed response on attempt 0.
	attempts := 0
	llm := &stubSemanticChatModel{
		fn: func(_ context.Context, msgs []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
			attempts++
			if attempts == 1 {
				return &types.ChatResponse{Content: "{not-valid-json"}, nil
			}
			require.Len(t, msgs, 3)
			require.Equal(t, "assistant", msgs[1].Role)
			require.Equal(t, "user", msgs[2].Role)
			return &types.ChatResponse{Content: `{"descriptions": [{"column_name": "status", "description": "Order status"}]}`}, nil
		},
	}

	res, err := InvokeJSONWithRetry[llmColumnDescriptionsPayload](
		context.Background(),
		llm,
		nil,
		[]chat.Message{{Role: "user", Content: "describe"}},
		2,
	)
	require.NoError(t, err)
	require.Equal(t, 2, attempts)
	require.Len(t, res.Descriptions, 1)
	require.Equal(t, "Order status", res.Descriptions[0].Description)
}

func TestTableSemantic_EndToEndExtractionAndEmbedding(t *testing.T) {
	ctx := context.Background()
	store := newStubTableSemanticStore()
	store.certifiedCols["col-certified"] = true
	vecStore := newStubIngestVectorStore(true)
	embedder := &stubIngestEmbedder{}
	embLoader := &stubEmbeddingModelLoader{embedder: embedder}

	isUniqueTrue := true
	isUniqueFalse := false
	var seenDescPrompt string

	llm := &stubSemanticChatModel{
		fn: func(_ context.Context, msgs []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error) {
			require.True(t, opts.Isolated)
			sys := msgs[0].Content
			user := msgs[len(msgs)-1].Content
			switch {
			case strings.Contains(sys, "fk_suggestions"):
				return &types.ChatResponse{
					Content: `{
						"fk_suggestions": [{"column_name": "customer_id", "rationale": "references customers.id"}],
						"pk_column_names": ["id", "customer_id"],
						"is_junction_table": true,
						"junction_table_rationale": "links customers and merchants",
						"not_useful_column_names": ["id", "legacy_padding"]
					}`,
				}, nil
			case strings.Contains(sys, "documenting columns"):
				seenDescPrompt = user
				return &types.ChatResponse{
					Content: "```json\n{\"descriptions\": [{\"column_name\": \"amount\", \"description\": \"Total order amount in USD.\"}, {\"column_name\": \"created_at\", \"description\": \"Order creation timestamp.\"}]}\n```",
				}, nil
			case strings.Contains(sys, "propose business Terms"):
				return &types.ChatResponse{
					Content: `{
						"terms": [
							{
								"name": "Purchase Order",
								"display_name": "Purchase Order",
								"description": "Customer purchase transaction record.",
								"synonyms": ["PO", "Order"],
								"attributes": [
									{"source_column": "amount", "display_name": "Order Amount"},
									{"source_column": "certified_note", "display_name": "Certified Note"}
								]
							}
						]
					}`,
				}, nil
			default:
				return nil, fmt.Errorf("unexpected prompt: %s", sys)
			}
		},
	}

	tbl := &types.OntologyTable{
		ID:          "tbl-orders",
		TenantID:    42,
		DatabaseID:  "db-1",
		SchemaID:    "sch-1",
		Name:        "purchase_orders",
		PK:          types.OntologyStringList{"id"},
		Description: "Customer purchase orders (PO)",
	}
	cols := []*types.OntologyColumn{
		{ID: "col-id", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-orders", Name: "id", DataType: "bigint", IsUnique: &isUniqueTrue},
		{ID: "col-cust", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-orders", Name: "customer_id", DataType: "bigint", IsUnique: &isUniqueFalse},
		{ID: "col-merch", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-orders", Name: "merchant_uuid", DataType: "uuid", IsUnique: &isUniqueFalse},
		{ID: "col-amt", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-orders", Name: "amount", DataType: "numeric", SampleValues: types.JSON(`[19.99, 45.00]`)},
		{ID: "col-date", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-orders", Name: "created_at", DataType: "timestamp", Format: "YYYY-MM-DD HH:MM:SS", SampleValues: types.JSON(`["2024-01-01"]`)},
		{ID: "col-certified", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-orders", Name: "certified_note", DataType: "text", Description: "Curated official note", DescriptionCertified: true},
		{ID: "col-junk", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-orders", Name: "legacy_padding", DataType: "text", Description: "No meaning, ignore this column"},
	}

	chatLoader := &stubChatModelLoader{chatModel: llm}
	db := &types.OntologyDatabase{
		ID:               "db-1",
		TenantID:         42,
		Name:             "sales_pg",
		ChatModelID:      "chat-1",
		EmbeddingModelID: "emb-1",
	}

	res, err := CompileTablesSemantics(ctx, db, []TableInput{{
		SchemaName: "public",
		Table:      tbl,
		Columns:    cols,
	}}, TableSemanticConfig{
		SemanticStore:   store,
		VectorStore:     vecStore,
		ChatLoader:      chatLoader,
		EmbeddingLoader: embLoader,
		Mode:            types.OntologyCompileModeIncremental,
	})
	require.NoError(t, err)
	require.Equal(t, uint64(42), chatLoader.seenTenant)
	require.Equal(t, uint64(42), embLoader.seenTenant)
	require.Equal(t, 1, res.ProcessedCount)
	require.Equal(t, 0, res.SkippedCount)
	require.Equal(t, 0, res.FallbackCount)
	require.Equal(t, 1, res.TermsWritten)
	require.Equal(t, 1, res.EmbeddingsWritten)

	tblRes := res.Tables[0]
	require.True(t, tblRes.IsJunctionTable)
	require.True(t, store.junctionFlags["tbl-orders"])

	// Declared PK "id" must NOT be marked not_useful; "legacy_padding" MUST be marked not_useful.
	require.False(t, store.columnNotUseful["col-id"])
	require.True(t, store.columnNotUseful["col-junk"])
	require.Equal(t, []string{"legacy_padding"}, tblRes.NotUsefulColumns)

	// Non-unique UUID merchant_uuid must be auto-suggested alongside customer_id.
	require.Len(t, tblRes.FKSuggestions, 2)
	var fkNames []string
	for _, s := range tblRes.FKSuggestions {
		fkNames = append(fkNames, s.ColumnName)
	}
	require.ElementsMatch(t, []string{"customer_id", "merchant_uuid"}, fkNames)

	// Non-unique customer_id must not be accepted in inferred PKs.
	require.NotContains(t, tblRes.InferredPKColumns, "customer_id")

	// Certified description must NOT be sent for regeneration or overwritten; date column must not leak samples into prompt.
	require.NotContains(t, seenDescPrompt, "certified_note")
	require.NotContains(t, seenDescPrompt, "2024-01-01")
	require.Equal(t, "Total order amount in USD.", store.columnDescs["col-amt"])
	require.Equal(t, "Order creation timestamp.", store.columnDescs["col-date"])
	require.Empty(t, store.columnDescs["col-certified"])

	// Verify Term and ColumnAttributes (including unassigned non-FK/non-bad columns like id & created_at).
	term := tblRes.Terms[0]
	require.Equal(t, "Purchase Order", term.Name)
	require.Equal(t, types.OntologyTermStatusGenerated, term.GenerationStatus)
	require.Equal(t, types.OntologyStringList{"PO", "Order"}, term.Synonyms)

	// Term vector written to ont_embeddings.
	vecRec, ok := vecStore.records["db-1\x00term\x00"+term.ID]
	require.True(t, ok)
	require.Contains(t, vecRec.Content, "term_name: Purchase Order")
	require.Contains(t, vecRec.Content, "synonyms: PO, Order")
}

func TestTableSemantic_ConcurrencyLimits(t *testing.T) {
	ctx := context.Background()

	makeInputs := func(prefix string, count int) []TableInput {
		inputs := make([]TableInput, count)
		for i := 0; i < count; i++ {
			tID := fmt.Sprintf("%s-t-%d", prefix, i)
			inputs[i] = TableInput{
				SchemaName: "public",
				Table:      &types.OntologyTable{ID: tID, TenantID: 1, DatabaseID: prefix, Name: fmt.Sprintf("%s_tbl_%d", prefix, i)},
				Columns:    []*types.OntologyColumn{{ID: fmt.Sprintf("%s-c-%d", prefix, i), TenantID: 1, DatabaseID: prefix, TableID: tID, Name: "val", DataType: "text"}},
			}
		}
		return inputs
	}

	makeCountingLLM := func(delay time.Duration, activeLLM, peakLLM *atomic.Int32, activeTablesMu *sync.Mutex, activeTables map[string]struct{}, peakTables *int) *stubSemanticChatModel {
		return &stubSemanticChatModel{
			fn: func(_ context.Context, msgs []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
				cur := activeLLM.Add(1)
				for {
					prev := peakLLM.Load()
					if cur <= prev || peakLLM.CompareAndSwap(prev, cur) {
						break
					}
				}

				user := msgs[len(msgs)-1].Content
				tableKey := ""
				for _, line := range strings.Split(user, "\n") {
					if strings.HasPrefix(line, "Table: ") {
						tableKey = strings.TrimPrefix(strings.TrimPrefix(line, "Table: "), "public.")
						if activeTablesMu != nil {
							activeTablesMu.Lock()
							activeTables[tableKey] = struct{}{}
							if len(activeTables) > *peakTables {
								*peakTables = len(activeTables)
							}
							activeTablesMu.Unlock()
						}
						break
					}
				}

				time.Sleep(delay)
				activeLLM.Add(-1)

				sys := msgs[0].Content
				if strings.Contains(sys, "fk_suggestions") {
					return &types.ChatResponse{Content: `{"fk_suggestions":[],"pk_column_names":[],"is_junction_table":false,"not_useful_column_names":[]}`}, nil
				}
				if strings.Contains(sys, "documenting columns") {
					return &types.ChatResponse{Content: `{"descriptions":[]}`}, nil
				}
				if activeTablesMu != nil && tableKey != "" {
					activeTablesMu.Lock()
					delete(activeTables, tableKey)
					activeTablesMu.Unlock()
				}
				return &types.ChatResponse{Content: `{"terms":[{"name":"Entity","display_name":"Entity","description":"Entity row","synonyms":[],"attributes":[]}]}`}, nil
			},
		}
	}

	t.Run("caps excessive table and LLM concurrency configs", func(t *testing.T) {
		store := newStubTableSemanticStore()
		var activeLLM, peakLLM atomic.Int32
		var activeTablesMu sync.Mutex
		activeTables := make(map[string]struct{})
		peakTables := 0

		llm := makeCountingLLM(10*time.Millisecond, &activeLLM, &peakLLM, &activeTablesMu, activeTables, &peakTables)
		db := &types.OntologyDatabase{ID: "db-cap", TenantID: 1, Name: "db", ChatModelID: "chat-1"}
		res, err := CompileTablesSemantics(ctx, db, makeInputs("cap", 12), TableSemanticConfig{
			SemanticStore:     store,
			ChatLoader:        &stubChatModelLoader{chatModel: llm},
			TableConcurrency:  20,
			MaxLLMConcurrency: 50,
		})
		require.NoError(t, err)
		require.Equal(t, 12, res.ProcessedCount)
		require.LessOrEqual(t, peakTables, DefaultTableConcurrency)
		require.LessOrEqual(t, peakLLM.Load(), int32(DefaultMaxLLMConcurrency))
	})

	t.Run("honors stricter custom MaxLLMConcurrency", func(t *testing.T) {
		store := newStubTableSemanticStore()
		var activeLLM, peakLLM atomic.Int32
		var activeTablesMu sync.Mutex
		activeTables := make(map[string]struct{})
		peakTables := 0

		llm := makeCountingLLM(10*time.Millisecond, &activeLLM, &peakLLM, &activeTablesMu, activeTables, &peakTables)
		db := &types.OntologyDatabase{ID: "db-strict", TenantID: 1, Name: "db", ChatModelID: "chat-1"}
		res, err := CompileTablesSemantics(ctx, db, makeInputs("strict", 9), TableSemanticConfig{
			SemanticStore:     store,
			ChatLoader:        &stubChatModelLoader{chatModel: llm},
			TableConcurrency:  3,
			MaxLLMConcurrency: 2,
		})
		require.NoError(t, err)
		require.Equal(t, 9, res.ProcessedCount)
		require.LessOrEqual(t, peakLLM.Load(), int32(2))
		require.LessOrEqual(t, peakTables, DefaultTableConcurrency)
	})

	t.Run("shares global LLM semaphore across parallel CompileTablesSemantics calls", func(t *testing.T) {
		const parallelRuns = 4
		const tablesPerRun = 4

		var activeGlobalLLM, peakGlobalLLM atomic.Int32
		llm := makeCountingLLM(25*time.Millisecond, &activeGlobalLLM, &peakGlobalLLM, nil, nil, nil)

		ready := make(chan struct{})
		var wg sync.WaitGroup
		errs := make(chan error, parallelRuns)
		processed := make(chan int, parallelRuns)

		for r := 0; r < parallelRuns; r++ {
			wg.Add(1)
			go func(runIdx int) {
				defer wg.Done()
				dbID := fmt.Sprintf("db-par-%d", runIdx)
				db := &types.OntologyDatabase{ID: dbID, TenantID: 1, Name: dbID, ChatModelID: "chat-1"}
				store := newStubTableSemanticStore()

				<-ready
				res, err := CompileTablesSemantics(ctx, db, makeInputs(dbID, tablesPerRun), TableSemanticConfig{
					SemanticStore:     store,
					ChatLoader:        &stubChatModelLoader{chatModel: llm},
					TableConcurrency:  10,
					MaxLLMConcurrency: 20,
				})
				errs <- err
				if res != nil {
					processed <- res.ProcessedCount
				}
			}(r)
		}

		close(ready)
		wg.Wait()
		close(errs)
		close(processed)

		for err := range errs {
			require.NoError(t, err)
		}
		totalProcessed := 0
		for count := range processed {
			totalProcessed += count
		}
		require.Equal(t, parallelRuns*tablesPerRun, totalProcessed)
		require.LessOrEqual(t, peakGlobalLLM.Load(), int32(DefaultMaxLLMConcurrency))
	})
}

func TestTableSemantic_IncrementalSkipAndFullReset(t *testing.T) {
	ctx := context.Background()
	store := newStubTableSemanticStore()

	// Seed table-skip with a non-fallback generated Term, and table-fallback with a fallback Term.
	store.tableTerms["tbl-skip"] = []*types.OntologyTerm{{
		ID:               "term-existing",
		TenantID:         1,
		DatabaseID:       "db-1",
		Name:             "Existing Concept",
		GenerationStatus: types.OntologyTermStatusGenerated,
	}}
	store.tableTerms["tbl-fallback"] = []*types.OntologyTerm{{
		ID:               "term-fb",
		TenantID:         1,
		DatabaseID:       "db-1",
		Name:             "Tbl Fallback",
		GenerationStatus: types.OntologyTermStatusFallback,
	}}

	var llmCalls atomic.Int32
	llm := &stubSemanticChatModel{
		fn: func(_ context.Context, msgs []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
			llmCalls.Add(1)
			sys := msgs[0].Content
			if strings.Contains(sys, "fk_suggestions") {
				return &types.ChatResponse{Content: `{"fk_suggestions":[],"pk_column_names":[],"is_junction_table":false,"not_useful_column_names":[]}`}, nil
			}
			if strings.Contains(sys, "documenting columns") {
				return &types.ChatResponse{Content: `{"descriptions":[{"column_name":"code","description":"Business code"}]}`}, nil
			}
			return &types.ChatResponse{Content: `{"terms":[{"name":"Compiled Concept","display_name":"Compiled Concept","description":"Generated concept","synonyms":[],"attributes":[{"source_column":"code","display_name":"Code"}]}]}`}, nil
		},
	}

	db := &types.OntologyDatabase{ID: "db-1", TenantID: 1, Name: "db", ChatModelID: "chat-1"}
	inputs := []TableInput{
		{
			SchemaName: "public",
			Table:      &types.OntologyTable{ID: "tbl-skip", TenantID: 1, DatabaseID: "db-1", Name: "tbl_skip"},
			Columns:    []*types.OntologyColumn{{ID: "c-skip", TenantID: 1, DatabaseID: "db-1", TableID: "tbl-skip", Name: "code", DataType: "text"}},
		},
		{
			SchemaName: "public",
			Table:      &types.OntologyTable{ID: "tbl-fallback", TenantID: 1, DatabaseID: "db-1", Name: "tbl_fallback"},
			Columns:    []*types.OntologyColumn{{ID: "c-fb", TenantID: 1, DatabaseID: "db-1", TableID: "tbl-fallback", Name: "code", DataType: "text"}},
		},
	}

	// Incremental: tbl-skip skipped (0 LLM calls), tbl-fallback recompiled.
	resInc, err := CompileTablesSemantics(ctx, db, inputs, TableSemanticConfig{
		SemanticStore: store,
		ChatLoader:    &stubChatModelLoader{chatModel: llm},
		Mode:          types.OntologyCompileModeIncremental,
	})
	require.NoError(t, err)
	require.Equal(t, 1, resInc.SkippedCount)
	require.Equal(t, 1, resInc.ProcessedCount)
	require.Empty(t, store.resetCalledFor)
	require.Equal(t, int32(3), llmCalls.Load())

	// Full: both tables reset and compiled.
	llmCalls.Store(0)
	resFull, err := CompileTablesSemantics(ctx, db, inputs, TableSemanticConfig{
		SemanticStore: store,
		ChatLoader:    &stubChatModelLoader{chatModel: llm},
		Mode:          types.OntologyCompileModeFull,
	})
	require.NoError(t, err)
	require.Equal(t, 0, resFull.SkippedCount)
	require.Equal(t, 2, resFull.ProcessedCount)
	require.ElementsMatch(t, []string{"tbl-skip", "tbl-fallback"}, store.resetCalledFor)
	require.Equal(t, int32(6), llmCalls.Load())
}

func TestTableSemantic_FallbackOnLLMFailureDoesNotAbortBatch(t *testing.T) {
	ctx := context.Background()
	store := newStubTableSemanticStore()
	vecStore := newStubIngestVectorStore(true)
	embLoader := &stubEmbeddingModelLoader{embedder: &stubIngestEmbedder{}}

	llm := &stubSemanticChatModel{
		fn: func(_ context.Context, msgs []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
			user := msgs[len(msgs)-1].Content
			if strings.Contains(user, "broken_table") {
				return nil, errors.New("upstream 503 service unavailable")
			}
			sys := msgs[0].Content
			if strings.Contains(sys, "fk_suggestions") {
				return &types.ChatResponse{Content: `{"fk_suggestions":[],"pk_column_names":[],"is_junction_table":false,"not_useful_column_names":[]}`}, nil
			}
			if strings.Contains(sys, "documenting columns") {
				return &types.ChatResponse{Content: `{"descriptions":[{"column_name":"title","description":"Item title"}]}`}, nil
			}
			return &types.ChatResponse{Content: `{"terms":[{"name":"Catalog Item","display_name":"Catalog Item","description":"Sellable item","synonyms":[],"attributes":[{"source_column":"title","display_name":"Item Title"}]}]}`}, nil
		},
	}

	db := &types.OntologyDatabase{
		ID:               "db-1",
		TenantID:         10,
		Name:             "shop",
		ChatModelID:      "chat-1",
		EmbeddingModelID: "emb-1",
	}
	inputs := []TableInput{
		{
			SchemaName: "public",
			Table:      &types.OntologyTable{ID: "tbl-broken", TenantID: 10, DatabaseID: "db-1", Name: "broken_table"},
			Columns:    []*types.OntologyColumn{{ID: "c1", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-broken", Name: "col_a", DataType: "text"}},
		},
		{
			SchemaName: "public",
			Table:      &types.OntologyTable{ID: "tbl-ok", TenantID: 10, DatabaseID: "db-1", Name: "catalog_items"},
			Columns:    []*types.OntologyColumn{{ID: "c2", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-ok", Name: "title", DataType: "text"}},
		},
	}

	res, err := CompileTablesSemantics(ctx, db, inputs, TableSemanticConfig{
		SemanticStore:   store,
		VectorStore:     vecStore,
		ChatLoader:      &stubChatModelLoader{chatModel: llm},
		EmbeddingLoader: embLoader,
	})
	require.NoError(t, err)
	require.Equal(t, 2, res.ProcessedCount)
	require.Equal(t, 1, res.FallbackCount)
	require.Equal(t, 2, res.TermsWritten)

	brokenTerms := store.tableTerms["tbl-broken"]
	require.Len(t, brokenTerms, 1)
	require.Equal(t, "Broken Table", brokenTerms[0].Name)
	require.Equal(t, types.OntologyTermStatusFallback, brokenTerms[0].GenerationStatus)

	okTerms := store.tableTerms["tbl-ok"]
	require.Len(t, okTerms, 1)
	require.Equal(t, "Catalog Item", okTerms[0].Name)
	require.Equal(t, types.OntologyTermStatusGenerated, okTerms[0].GenerationStatus)
}

func TestTableSemantic_FullCompilePreservesCertifiedJunctionAndNotUseful(t *testing.T) {
	ctx := context.Background()
	store := newStubTableSemanticStore()
	vecStore := newStubIngestVectorStore(true)
	embLoader := &stubEmbeddingModelLoader{embedder: &stubIngestEmbedder{}}

	llm := &stubSemanticChatModel{
		fn: func(_ context.Context, msgs []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
			sys := msgs[0].Content
			switch {
			case strings.Contains(sys, "fk_suggestions"):
				// LLM wrongly flips junction flag to false, marks certified_keep as not_useful,
				// omits certified_hide from not_useful, and marks draft_junk as not_useful.
				return &types.ChatResponse{
					Content: `{"fk_suggestions":[],"pk_column_names":["id"],"is_junction_table":false,"junction_table_rationale":"not junction","not_useful_column_names":["certified_keep","draft_junk"]}`,
				}, nil
			case strings.Contains(sys, "documenting columns"):
				return &types.ChatResponse{
					Content: `{"descriptions":[{"column_name":"id","description":"Row ID"}]}`,
				}, nil
			case strings.Contains(sys, "propose business Terms"):
				return &types.ChatResponse{
					Content: `{"terms":[{"name":"Order Bridge","display_name":"Order Bridge","description":"Certified bridge","synonyms":[],"attributes":[{"source_column":"id","display_name":"ID"},{"source_column":"certified_keep","display_name":"Certified Keep"}]}]}`,
				}, nil
			default:
				return &types.ChatResponse{Content: `{}`}, nil
			}
		},
	}

	tbl := &types.OntologyTable{
		ID:                   "tbl-cert",
		TenantID:             42,
		DatabaseID:           "db-1",
		SchemaID:             "sch-1",
		Name:                 "order_tag_map",
		PK:                   types.OntologyStringList{"id"},
		IsJunctionTable:      true,
		Description:          "Curated junction table",
		DescriptionCertified: true,
	}
	cols := []*types.OntologyColumn{
		{ID: "col-id", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-cert", Name: "id", DataType: "bigint"},
		{ID: "col-cert-keep", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-cert", Name: "certified_keep", DataType: "text", Description: "Curated useful col", DescriptionCertified: true, IsNotUseful: false},
		{ID: "col-cert-hide", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-cert", Name: "certified_hide", DataType: "text", Description: "Curated noise col", DescriptionCertified: true, IsNotUseful: true},
		{ID: "col-draft-junk", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-cert", Name: "draft_junk", DataType: "text", Description: "legacy blob", DescriptionCertified: false, IsNotUseful: false},
	}

	db := &types.OntologyDatabase{
		ID:               "db-1",
		TenantID:         42,
		Name:             "sales_pg",
		ChatModelID:      "chat-1",
		EmbeddingModelID: "emb-1",
	}

	res, err := CompileTablesSemantics(ctx, db, []TableInput{{
		SchemaName: "public",
		Table:      tbl,
		Columns:    cols,
	}}, TableSemanticConfig{
		SemanticStore:   store,
		VectorStore:     vecStore,
		ChatLoader:      &stubChatModelLoader{chatModel: llm},
		EmbeddingLoader: embLoader,
		Mode:            types.OntologyCompileModeFull,
	})
	require.NoError(t, err)
	require.Len(t, res.Tables, 1)

	tblRes := res.Tables[0]
	require.True(t, tblRes.IsJunctionTable)
	_, junctionOverwritten := store.junctionFlags["tbl-cert"]
	require.False(t, junctionOverwritten, "certified table junction flag must not be overwritten")

	require.Equal(t, []string{"certified_hide", "draft_junk"}, tblRes.NotUsefulColumns)

	_, touchedCertKeep := store.columnNotUseful["col-cert-keep"]
	_, touchedCertHide := store.columnNotUseful["col-cert-hide"]
	require.False(t, touchedCertKeep, "certified useful column must not be overwritten")
	require.False(t, touchedCertHide, "certified not_useful column must not be overwritten")
	require.True(t, store.columnNotUseful["col-draft-junk"])

	var attrColIDs []string
	for _, a := range tblRes.ColumnAttributes {
		attrColIDs = append(attrColIDs, a.ColumnID)
	}
	require.Contains(t, attrColIDs, "col-cert-keep")
	require.NotContains(t, attrColIDs, "col-cert-hide")
	require.NotContains(t, attrColIDs, "col-draft-junk")
}

type multiChatModelLoader struct {
	mu     sync.Mutex
	models map[string]chat.Chat
	errs   map[string]error
	calls  []string
}

func (l *multiChatModelLoader) GetChatModel(_ context.Context, modelID string) (chat.Chat, error) {
	l.mu.Lock()
	l.calls = append(l.calls, modelID)
	l.mu.Unlock()
	if err := l.errs[modelID]; err != nil {
		return nil, err
	}
	if m, ok := l.models[modelID]; ok {
		return m, nil
	}
	return nil, fmt.Errorf("model %q not found", modelID)
}

func TestCompileTablesSemantics_FastChatModelRoutingAndFallback(t *testing.T) {
	ctx := context.Background()

	var primaryStages []string
	var fastStages []string
	var mu sync.Mutex

	recordCall := func(target *[]string, msgs []chat.Message) (*types.ChatResponse, error) {
		sys := ""
		if len(msgs) > 0 {
			sys = msgs[0].Content
		}
		mu.Lock()
		switch {
		case strings.Contains(sys, "fk_suggestions"):
			*target = append(*target, "fk_grain")
			mu.Unlock()
			return &types.ChatResponse{Content: `{"fk_suggestions":[],"pk_column_names":["id"],"is_junction_table":false,"not_useful_column_names":[]}`}, nil
		case strings.Contains(sys, "documenting columns"):
			*target = append(*target, "col_desc")
			mu.Unlock()
			return &types.ChatResponse{Content: `{"descriptions":[{"column_name":"status","description":"Order status"}]}`}, nil
		default:
			*target = append(*target, "term")
			mu.Unlock()
			return &types.ChatResponse{Content: `{"terms":[{"name":"Order","display_name":"Order","description":"Sales order","synonyms":[],"attributes":[{"source_column":"id","display_name":"ID"},{"source_column":"status","display_name":"Status"}]}]}`}, nil
		}
	}

	primaryLLM := &stubSemanticChatModel{fn: func(_ context.Context, msgs []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
		return recordCall(&primaryStages, msgs)
	}}
	fastLLM := &stubSemanticChatModel{fn: func(_ context.Context, msgs []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
		return recordCall(&fastStages, msgs)
	}}

	tbl := &types.OntologyTable{ID: "tbl-o", TenantID: 7, DatabaseID: "db-tier", Name: "orders", PK: types.OntologyStringList{"id"}}
	cols := []*types.OntologyColumn{
		{ID: "col-id", TenantID: 7, DatabaseID: "db-tier", TableID: "tbl-o", Name: "id", DataType: "bigint", Description: "Order ID"},
		{ID: "col-st", TenantID: 7, DatabaseID: "db-tier", TableID: "tbl-o", Name: "status", DataType: "text", Description: ""},
	}

	t.Run("routes_column_desc_to_fast_model_and_complex_tasks_to_primary", func(t *testing.T) {
		primaryStages = nil
		fastStages = nil
		store := newStubTableSemanticStore()
		loader := &multiChatModelLoader{
			models: map[string]chat.Chat{"chat-main": primaryLLM, "chat-fast": fastLLM},
		}
		db := &types.OntologyDatabase{
			ID:              "db-tier",
			TenantID:        7,
			Name:            "sales",
			ChatModelID:     "chat-main",
			FastChatModelID: "chat-fast",
		}
		res, err := CompileTablesSemantics(ctx, db, []TableInput{{SchemaName: "public", Table: tbl, Columns: cols}}, TableSemanticConfig{
			SemanticStore: store,
			ChatLoader:    loader,
			Mode:          types.OntologyCompileModeFull,
		})
		require.NoError(t, err)
		require.True(t, res.FastChatModelUsed)
		require.Equal(t, []string{"col_desc"}, fastStages)
		require.ElementsMatch(t, []string{"fk_grain", "term"}, primaryStages)
	})

	t.Run("fast_model_load_failure_silently_falls_back_to_primary", func(t *testing.T) {
		primaryStages = nil
		fastStages = nil
		store := newStubTableSemanticStore()
		loader := &multiChatModelLoader{
			models: map[string]chat.Chat{"chat-main": primaryLLM},
			errs:   map[string]error{"chat-fast-bad": errors.New("quota exhausted")},
		}
		db := &types.OntologyDatabase{
			ID:              "db-tier",
			TenantID:        7,
			Name:            "sales",
			ChatModelID:     "chat-main",
			FastChatModelID: "chat-fast-bad",
		}
		res, err := CompileTablesSemantics(ctx, db, []TableInput{{SchemaName: "public", Table: tbl, Columns: cols}}, TableSemanticConfig{
			SemanticStore: store,
			ChatLoader:    loader,
			Mode:          types.OntologyCompileModeFull,
		})
		require.NoError(t, err)
		require.False(t, res.FastChatModelUsed)
		require.Empty(t, fastStages)
		require.ElementsMatch(t, []string{"fk_grain", "col_desc", "term"}, primaryStages)
	})
}

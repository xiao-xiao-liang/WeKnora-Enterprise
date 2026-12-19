package retrieval

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type stubAnswerabilityStore struct {
	metas map[string]*AnswerableDatabaseMetadata
	err   error
}

func (s *stubAnswerabilityStore) LoadAnswerabilityMetadata(_ context.Context, _ uint64, _ []string) (map[string]*AnswerableDatabaseMetadata, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.metas, nil
}

type stubAnswerableChatModel struct {
	resp string
	err  error
}

func (m *stubAnswerableChatModel) Chat(_ context.Context, _ []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &types.ChatResponse{Content: m.resp}, nil
}
func (m *stubAnswerableChatModel) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not implemented")
}
func (m *stubAnswerableChatModel) GetModelName() string { return "stub-answerable-chat" }
func (m *stubAnswerableChatModel) GetModelID() string   { return "chat-fast" }

type stubAnswerableChatLoader struct {
	model chat.Chat
	err   error
}

func (l *stubAnswerableChatLoader) GetChatModel(context.Context, string) (chat.Chat, error) {
	if l.err != nil {
		return nil, l.err
	}
	return l.model, nil
}

func buildAnswerableFixture() (*stubAnswerabilityStore, *stubSearchStore) {
	db := &types.OntologyDatabase{
		ID:              "db-1",
		TenantID:        10,
		Name:            "sales",
		Dialect:         types.OntologyDialectPostgres,
		ChatModelID:     "chat-main",
		FastChatModelID: "chat-fast",
	}
	schema := &types.OntologySchema{ID: "sc-1", TenantID: 10, DatabaseID: "db-1", Name: "public"}
	tOrders := &types.OntologyTable{ID: "t-orders", TenantID: 10, DatabaseID: "db-1", SchemaID: "sc-1", Name: "orders", PK: types.OntologyStringList{"id"}}
	tUsers := &types.OntologyTable{ID: "t-users", TenantID: 10, DatabaseID: "db-1", SchemaID: "sc-1", Name: "users", PK: types.OntologyStringList{"id"}}
	tLogs := &types.OntologyTable{ID: "t-logs", TenantID: 10, DatabaseID: "db-1", SchemaID: "sc-1", Name: "audit_logs", PK: types.OntologyStringList{"id"}}

	cOrdID := &types.OntologyColumn{ID: "c-ord-id", TenantID: 10, DatabaseID: "db-1", TableID: "t-orders", Name: "id", DataType: "bigint"}
	cOrdUser := &types.OntologyColumn{ID: "c-ord-user", TenantID: 10, DatabaseID: "db-1", TableID: "t-orders", Name: "user_id", DataType: "bigint"}
	cOrdAmt := &types.OntologyColumn{ID: "c-ord-amt", TenantID: 10, DatabaseID: "db-1", TableID: "t-orders", Name: "amount", DataType: "numeric"}
	cUserID := &types.OntologyColumn{ID: "c-user-id", TenantID: 10, DatabaseID: "db-1", TableID: "t-users", Name: "id", DataType: "bigint"}
	cUserSecret := &types.OntologyColumn{ID: "c-user-secret", TenantID: 10, DatabaseID: "db-1", TableID: "t-users", Name: "api_secret", DataType: "text", PIIType: types.OntologyPIITypeSecret, PIIPolicy: types.OntologyPIIPolicyBlock}
	cLogID := &types.OntologyColumn{ID: "c-log-id", TenantID: 10, DatabaseID: "db-1", TableID: "t-logs", Name: "id", DataType: "bigint"}

	fk := &types.OntologyForeignKey{TenantID: 10, DatabaseID: "db-1", SourceColumnID: "c-ord-user", TargetColumnID: "c-user-id"}

	ansStore := &stubAnswerabilityStore{
		metas: map[string]*AnswerableDatabaseMetadata{
			"db-1": {
				Database:      db,
				Schemas:       []*types.OntologySchema{schema},
				Tables:        []*types.OntologyTable{tOrders, tUsers, tLogs},
				Columns:       []*types.OntologyColumn{cOrdID, cOrdUser, cOrdAmt, cUserID, cUserSecret, cLogID},
				DeclaredFKs:   []*types.OntologyForeignKey{fk},
				TermsCount:    2,
				SQLAttrsCount: 1,
			},
		},
	}

	searchStore := &stubSearchStore{
		available: true,
		dbModels:  map[string]string{"db-1": ""},
	}
	return ansStore, searchStore
}

func TestCheckAnswerable_AllScenarios(t *testing.T) {
	ctx := context.Background()

	t.Run("uncompiled_database", func(t *testing.T) {
		ansStore := &stubAnswerabilityStore{
			metas: map[string]*AnswerableDatabaseMetadata{
				"db-empty": {
					Database: &types.OntologyDatabase{ID: "db-empty", TenantID: 10},
				},
			},
		}
		checker := NewAnswerabilityChecker(AnswerabilityCheckerDeps{
			Searcher: NewSearcher(SearcherDeps{Store: &stubSearchStore{available: true, dbModels: map[string]string{"db-empty": ""}}}),
			Store:    ansStore,
		})
		res, err := checker.CheckAnswerable(ctx, CheckAnswerableRequest{
			TenantID:    10,
			DatabaseIDs: []string{"db-empty"},
			Question:    "本月订单总额",
		})
		require.NoError(t, err)
		require.Equal(t, AnswerabilityStatusUnanswerable, res.Status)
		require.Equal(t, []string{"db-empty"}, res.UncompiledDatabaseIDs)
		require.Contains(t, res.Reason, "尚未完成有效编译")
	})

	t.Run("missing_or_cross_tenant_database_returns_not_found", func(t *testing.T) {
		ansStore, searchStore := buildAnswerableFixture()
		checker := NewAnswerabilityChecker(AnswerabilityCheckerDeps{
			Searcher: NewSearcher(SearcherDeps{Store: searchStore}),
			Store:    ansStore,
		})
		_, err := checker.CheckAnswerable(ctx, CheckAnswerableRequest{
			TenantID:    99,
			DatabaseIDs: []string{"db-1"},
			Question:    "orders",
		})
		require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
	})

	t.Run("zero_hits_unanswerable", func(t *testing.T) {
		ansStore, searchStore := buildAnswerableFixture()
		checker := NewAnswerabilityChecker(AnswerabilityCheckerDeps{
			Searcher: NewSearcher(SearcherDeps{Store: searchStore}),
			Store:    ansStore,
		})
		res, err := checker.CheckAnswerable(ctx, CheckAnswerableRequest{
			TenantID:    10,
			DatabaseIDs: []string{"db-1"},
			Question:    "员工考勤打卡异常",
		})
		require.NoError(t, err)
		require.Equal(t, AnswerabilityStatusUnanswerable, res.Status)
		require.Equal(t, float64(0), res.Confidence)
	})

	t.Run("answerable_with_connected_join_and_certified_metric", func(t *testing.T) {
		ansStore, searchStore := buildAnswerableFixture()
		searchStore.searchByNameFn = func(_ context.Context, req NameSearchQuery) ([]NameHit, error) {
			if req.IncludeDescription {
				return []NameHit{
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTerm, ObjectID: "term-ord", Name: "orders", Exact: true},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTerm, ObjectID: "term-usr", Name: "users", Exact: false},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeSQLAttribute, ObjectID: "sa-gmv", Name: "net_gmv", Exact: true},
				}, nil
			}
			return nil, nil
		}
		searchStore.contexts = &ResolvedContexts{
			Tables: map[string]ResolvedTable{
				"t-orders": {DatabaseID: "db-1", SchemaName: "public", TableID: "t-orders", TableName: "orders", DescriptionCertified: true},
				"t-users":  {DatabaseID: "db-1", SchemaName: "public", TableID: "t-users", TableName: "users", DescriptionCertified: true},
			},
			Terms: map[string]ResolvedTerm{
				"term-ord": {DatabaseID: "db-1", TermID: "term-ord", Name: "Order", Certified: true, TableIDs: []string{"t-orders"}},
				"term-usr": {DatabaseID: "db-1", TermID: "term-usr", Name: "User", Certified: true, TableIDs: []string{"t-users"}},
			},
			SQLAttributes: map[string]ResolvedSQLAttribute{
				"sa-gmv": {DatabaseID: "db-1", AttributeID: "sa-gmv", TermName: "Order", Name: "net_gmv", Certified: true},
			},
		}

		checker := NewAnswerabilityChecker(AnswerabilityCheckerDeps{
			Searcher: NewSearcher(SearcherDeps{Store: searchStore}),
			Store:    ansStore,
		})
		res, err := checker.CheckAnswerable(ctx, CheckAnswerableRequest{
			TenantID:    10,
			DatabaseIDs: []string{"db-1"},
			Question:    "orders users net_gmv",
		})
		require.NoError(t, err)
		require.Equal(t, AnswerabilityStatusAnswerable, res.Status)
		require.True(t, res.JoinConnected)
		require.NotEmpty(t, res.JoinPaths)
		require.GreaterOrEqual(t, res.Confidence, 0.60)
	})

	t.Run("disconnected_tables_downgrade_to_partial", func(t *testing.T) {
		ansStore, searchStore := buildAnswerableFixture()
		searchStore.searchByNameFn = func(_ context.Context, req NameSearchQuery) ([]NameHit, error) {
			if req.IncludeDescription {
				return []NameHit{
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTerm, ObjectID: "term-ord", Name: "orders", Exact: true},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTerm, ObjectID: "term-log", Name: "audit_logs", Exact: true},
				}, nil
			}
			return nil, nil
		}
		searchStore.contexts = &ResolvedContexts{
			Tables: map[string]ResolvedTable{
				"t-orders": {DatabaseID: "db-1", SchemaName: "public", TableID: "t-orders", TableName: "orders"},
				"t-logs":   {DatabaseID: "db-1", SchemaName: "public", TableID: "t-logs", TableName: "audit_logs"},
			},
			Terms: map[string]ResolvedTerm{
				"term-ord": {DatabaseID: "db-1", TermID: "term-ord", Name: "Order", TableIDs: []string{"t-orders"}},
				"term-log": {DatabaseID: "db-1", TermID: "term-log", Name: "AuditLog", TableIDs: []string{"t-logs"}},
			},
		}

		checker := NewAnswerabilityChecker(AnswerabilityCheckerDeps{
			Searcher: NewSearcher(SearcherDeps{Store: searchStore}),
			Store:    ansStore,
		})
		res, err := checker.CheckAnswerable(ctx, CheckAnswerableRequest{
			TenantID:    10,
			DatabaseIDs: []string{"db-1"},
			Question:    "orders audit_logs",
		})
		require.NoError(t, err)
		require.Equal(t, AnswerabilityStatusPartial, res.Status)
		require.False(t, res.JoinConnected)
	})

	t.Run("blocked_core_pii_column_returns_unanswerable", func(t *testing.T) {
		ansStore, searchStore := buildAnswerableFixture()
		searchStore.searchByNameFn = func(_ context.Context, req NameSearchQuery) ([]NameHit, error) {
			return []NameHit{
				{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumn, ObjectID: "c-user-secret", Name: "api_secret", Exact: true},
			}, nil
		}
		searchStore.contexts = &ResolvedContexts{
			Tables: map[string]ResolvedTable{
				"t-users": {DatabaseID: "db-1", SchemaName: "public", TableID: "t-users", TableName: "users"},
			},
			Columns: map[string]ResolvedColumn{
				"c-user-secret": {DatabaseID: "db-1", SchemaName: "public", TableID: "t-users", TableName: "users", ColumnID: "c-user-secret", ColumnName: "api_secret"},
			},
		}

		checker := NewAnswerabilityChecker(AnswerabilityCheckerDeps{
			Searcher: NewSearcher(SearcherDeps{Store: searchStore}),
			Store:    ansStore,
		})
		res, err := checker.CheckAnswerable(ctx, CheckAnswerableRequest{
			TenantID:    10,
			DatabaseIDs: []string{"db-1"},
			Question:    "导出用户的 `api_secret`",
		})
		require.NoError(t, err)
		require.Equal(t, AnswerabilityStatusUnanswerable, res.Status)
		require.Len(t, res.BlockedColumns, 1)
		require.Equal(t, "api_secret", res.BlockedColumns[0].ColumnName)
		require.Contains(t, res.Reason, "pii_policy=block")
	})

	t.Run("blocked_core_pii_column_zero_search_hits_still_reports_policy", func(t *testing.T) {
		ansStore, searchStore := buildAnswerableFixture()
		checker := NewAnswerabilityChecker(AnswerabilityCheckerDeps{
			Searcher: NewSearcher(SearcherDeps{Store: searchStore}),
			Store:    ansStore,
		})
		res, err := checker.CheckAnswerable(ctx, CheckAnswerableRequest{
			TenantID:    10,
			DatabaseIDs: []string{"db-1"},
			Question:    "查询用户 api_secret 信息",
		})
		require.NoError(t, err)
		require.Equal(t, AnswerabilityStatusUnanswerable, res.Status)
		require.Equal(t, 0.1, res.Confidence)
		require.False(t, res.JoinConnected)
		require.Len(t, res.BlockedColumns, 1)
		require.Equal(t, "api_secret", res.BlockedColumns[0].ColumnName)
		require.Contains(t, res.Reason, "pii_policy=block")
	})

	t.Run("use_llm_success_and_soft_degradation", func(t *testing.T) {
		ansStore, searchStore := buildAnswerableFixture()
		checkerOK := NewAnswerabilityChecker(AnswerabilityCheckerDeps{
			Searcher:   NewSearcher(SearcherDeps{Store: searchStore}),
			Store:      ansStore,
			ChatLoader: &stubAnswerableChatLoader{model: &stubAnswerableChatModel{resp: `{"reason":"当前数据源缺少考勤记录表","missing_concepts":["考勤"]}`}},
			LLMTimeout: 2 * time.Second,
		})
		resOK, err := checkerOK.CheckAnswerable(ctx, CheckAnswerableRequest{
			TenantID:    10,
			DatabaseIDs: []string{"db-1"},
			Question:    "员工考勤",
			UseLLM:      true,
		})
		require.NoError(t, err)
		require.True(t, resOK.LLMUsed)
		require.Equal(t, "当前数据源缺少考勤记录表", resOK.Reason)
		require.Equal(t, []string{"考勤"}, resOK.MissingConcepts)

		checkerFail := NewAnswerabilityChecker(AnswerabilityCheckerDeps{
			Searcher:   NewSearcher(SearcherDeps{Store: searchStore}),
			Store:      ansStore,
			ChatLoader: &stubAnswerableChatLoader{model: &stubAnswerableChatModel{err: errors.New("llm timeout")}},
		})
		resFail, err := checkerFail.CheckAnswerable(ctx, CheckAnswerableRequest{
			TenantID:    10,
			DatabaseIDs: []string{"db-1"},
			Question:    "员工考勤",
			UseLLM:      true,
		})
		require.NoError(t, err)
		require.False(t, resFail.LLMUsed)
		require.NotEmpty(t, resFail.Reason)
	})
}

package retrieval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type stubEmbedder struct {
	modelID string
	dim     int
	vec     []float32
	calls   []string
	seenTID []uint64
	err     error
}

func (e *stubEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	e.calls = append(e.calls, text)
	if tid, ok := ctx.Value(types.TenantIDContextKey).(uint64); ok {
		e.seenTID = append(e.seenTID, tid)
	}
	if e.err != nil {
		return nil, e.err
	}
	return e.vec, nil
}

func (e *stubEmbedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = e.vec
	}
	return out, nil
}

func (e *stubEmbedder) GetModelName() string { return e.modelID }
func (e *stubEmbedder) GetDimensions() int   { return e.dim }
func (e *stubEmbedder) GetModelID() string   { return e.modelID }
func (e *stubEmbedder) BatchEmbedWithPool(ctx context.Context, model embedding.Embedder, texts []string) ([][]float32, error) {
	return e.BatchEmbed(ctx, texts)
}

type stubEmbeddingLoader struct {
	models map[string]embedding.Embedder
	calls  []string
	err    error
}

func (l *stubEmbeddingLoader) GetEmbeddingModel(ctx context.Context, modelID string) (embedding.Embedder, error) {
	l.calls = append(l.calls, modelID)
	if l.err != nil {
		return nil, l.err
	}
	if m, ok := l.models[modelID]; ok {
		return m, nil
	}
	return nil, errors.New("embedding model not found: " + modelID)
}

type stubVectorStore struct {
	available bool
	searchFn  func(ctx context.Context, queryVector []float32, filter vector.SearchFilter, topK int) ([]vector.SearchHit, error)
	calls     []vector.SearchFilter
}

func (s *stubVectorStore) IsAvailable() bool { return s.available }
func (s *stubVectorStore) UpsertBatch(ctx context.Context, records []vector.Record) error {
	return nil
}
func (s *stubVectorStore) DeleteByDatabase(ctx context.Context, tenantID uint64, databaseID string, objectTypes ...string) error {
	return nil
}
func (s *stubVectorStore) DeleteByObjectTypeNotIn(ctx context.Context, tenantID uint64, databaseID, objectType string, keepObjectIDs []string) error {
	return nil
}
func (s *stubVectorStore) DeleteByObjectIDs(ctx context.Context, tenantID uint64, databaseID, objectType string, objectIDs []string) error {
	return nil
}
func (s *stubVectorStore) Search(ctx context.Context, queryVector []float32, filter vector.SearchFilter, topK int) ([]vector.SearchHit, error) {
	s.calls = append(s.calls, filter)
	if s.searchFn != nil {
		return s.searchFn(ctx, queryVector, filter, topK)
	}
	return nil, nil
}

type stubSearchStore struct {
	available        bool
	dbModels         map[string]string
	rerankModels     map[string]string
	coveredTables    map[string]struct{}
	coveredColumns   map[string]struct{}
	searchByNameFn   func(ctx context.Context, req NameSearchQuery) ([]NameHit, error)
	contexts         *ResolvedContexts
	nameQueries      []NameSearchQuery
	coverageCalls    int
	lastCovTablesIn  []string
	lastCovColumnsIn []string
}

func (s *stubSearchStore) IsAvailable() bool { return s.available }

func (s *stubSearchStore) ListDatabaseEmbeddingModels(ctx context.Context, tenantID uint64, databaseIDs []string) (map[string]string, error) {
	out := make(map[string]string)
	for _, id := range databaseIDs {
		if m, ok := s.dbModels[id]; ok {
			out[id] = m
		}
	}
	return out, nil
}

func (s *stubSearchStore) ListDatabaseRerankModels(ctx context.Context, tenantID uint64, databaseIDs []string) (map[string]string, error) {
	out := make(map[string]string)
	for _, id := range databaseIDs {
		if m, ok := s.rerankModels[id]; ok {
			out[id] = m
		}
	}
	return out, nil
}

func (s *stubSearchStore) FetchSemanticCoverage(ctx context.Context, tenantID uint64, databaseIDs []string, tableIDs, columnIDs []string) (map[string]struct{}, map[string]struct{}, error) {
	s.coverageCalls++
	s.lastCovTablesIn = append([]string(nil), tableIDs...)
	s.lastCovColumnsIn = append([]string(nil), columnIDs...)
	return s.coveredTables, s.coveredColumns, nil
}

func (s *stubSearchStore) SearchByName(ctx context.Context, req NameSearchQuery) ([]NameHit, error) {
	s.nameQueries = append(s.nameQueries, req)
	if s.searchByNameFn != nil {
		return s.searchByNameFn(ctx, req)
	}
	return nil, nil
}

func (s *stubSearchStore) ResolveHitContexts(ctx context.Context, tenantID uint64, databaseIDs []string, req ContextResolveRequest) (*ResolvedContexts, error) {
	if s.contexts == nil {
		return &ResolvedContexts{}, nil
	}
	return s.contexts, nil
}

func TestSearch_ResolveKindsAndQueryParsing(t *testing.T) {
	require.Equal(t, []string{
		types.OntologyObjectTypeTerm,
		types.OntologyObjectTypeColumnAttribute,
		types.OntologyObjectTypeSQLAttribute,
	}, ResolveKinds(nil))

	require.Equal(t, []string{
		types.OntologyObjectTypeTerm,
		types.OntologyObjectTypeSQLAttribute,
	}, ResolveKinds([]string{"TERM", "unknown", "definition", "term"}))

	require.Equal(t, []string{
		types.OntologyObjectTypeTerm,
		types.OntologyObjectTypeColumnAttribute,
		types.OntologyObjectTypeSQLAttribute,
	}, ResolveKinds([]string{"invalid"}))

	quoted := ExtractQuotedNames("Show `CDSCode` and \"T-BIL\" and `CDSCode` by `orders.user_id`")
	require.Equal(t, []string{"CDSCode", "T-BIL", "orders.user_id"}, quoted)

	// 单个裸词且无引号时保留单词本身
	require.Equal(t, []string{"custref"}, ExtractIdentifierWords("custref"))
	require.Equal(t, []string{"订单"}, ExtractIdentifierWords("订单"))

	// 多词句只保留标识符风格的词，排除普通英文词汇
	require.Equal(t, []string{"order_id", "userId", "T-BIL", "v2"},
		ExtractIdentifierWords("show total revenue for order_id and userId with T-BIL v2"))

	// 有引号名时单个额外普通词不作为标识符词检索
	require.Empty(t, ExtractIdentifierWords("show `CDSCode`"))

	// SearchTokens 保留下划线而拆分连字符/标点
	require.Equal(t, []string{"total_amount", "created", "at", "订单金额"},
		SearchTokens("total_amount created-at，订单金额？"))

	// wordTokenLists：支持点号末段回退与短片段保护
	require.Equal(t, [][]string{{"orders.cdscode"}, {"cdscode"}}, wordTokenLists("orders.CDSCode"))
	require.Equal(t, [][]string{{"created-at"}, {"created", "at"}}, wordTokenLists("created-at"))
	require.Equal(t, [][]string{{"a-bc"}}, wordTokenLists("a-bc"))
}

func TestSearch_ChineseAndEnglishSemanticHybrid(t *testing.T) {
	ctx := context.Background()
	embedder := &stubEmbedder{modelID: "emb-1", dim: 3, vec: []float32{0.1, 0.2, 0.3}}
	loader := &stubEmbeddingLoader{models: map[string]embedding.Embedder{"emb-1": embedder}}

	vecStore := &stubVectorStore{
		available: true,
		searchFn: func(ctx context.Context, queryVector []float32, filter vector.SearchFilter, topK int) ([]vector.SearchHit, error) {
			switch filter.ObjectType {
			case types.OntologyObjectTypeTerm:
				require.Equal(t, DefaultTermTopK, topK)
				return []vector.SearchHit{
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTerm, ObjectID: "term-order", Score: 0.91},
				}, nil
			case types.OntologyObjectTypeColumnAttribute:
				require.Equal(t, DefaultColumnAttributeTopK, topK)
				return []vector.SearchHit{
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumnAttribute, ObjectID: "attr-gmv", Score: 0.94},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumnAttribute, ObjectID: "attr-status", Score: 0.88},
				}, nil
			case types.OntologyObjectTypeSQLAttribute:
				require.Equal(t, DefaultSQLAttributeTopK, topK)
				return []vector.SearchHit{
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeSQLAttribute, ObjectID: "sql-uncert", Score: 0.95},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeSQLAttribute, ObjectID: "sql-cert", Score: 0.80},
				}, nil
			default:
				return nil, nil
			}
		},
	}

	store := &stubSearchStore{
		available: true,
		dbModels:  map[string]string{"db-1": "emb-1"},
		searchByNameFn: func(ctx context.Context, req NameSearchQuery) ([]NameHit, error) {
			// 让 attr-gmv 同时通过名称路径命中，验证去重与来源合并
			if len(req.Tokens) > 0 && req.IncludeDescription {
				return []NameHit{
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumnAttribute, ObjectID: "attr-gmv", Name: "total_amount", Exact: false},
				}, nil
			}
			return nil, nil
		},
		contexts: &ResolvedContexts{
			Tables: map[string]ResolvedTable{
				"tbl-orders": {
					DatabaseID: "db-1", SchemaID: "sc-1", SchemaName: "public",
					TableID: "tbl-orders", TableName: "orders", PK: []string{"id"},
					Description: "订单主表", DescriptionCertified: true,
				},
			},
			Columns: map[string]ResolvedColumn{
				"col-amount": {DatabaseID: "db-1", SchemaName: "public", TableID: "tbl-orders", TableName: "orders", ColumnID: "col-amount", ColumnName: "total_amount", DataType: "numeric"},
				"col-status": {DatabaseID: "db-1", SchemaName: "public", TableID: "tbl-orders", TableName: "orders", ColumnID: "col-status", ColumnName: "status", DataType: "varchar"},
			},
			Terms: map[string]ResolvedTerm{
				"term-order": {
					DatabaseID: "db-1", TermID: "term-order", Name: "Order", DisplayName: "订单",
					Description: "客户下单记录", Synonyms: []string{"订单", "SalesOrder"}, Certified: true,
					TableIDs: []string{"tbl-orders"},
				},
			},
			ColumnAttributes: map[string]ResolvedColumnAttribute{
				"attr-gmv": {
					DatabaseID: "db-1", AttributeID: "attr-gmv", TermID: "term-order", TermName: "Order",
					ColumnID: "col-amount", TableID: "tbl-orders", SchemaName: "public", TableName: "orders", ColumnName: "total_amount",
					Name: "订单成交额", Description: "订单总金额", Certified: true,
				},
				"attr-status": {
					DatabaseID: "db-1", AttributeID: "attr-status", TermID: "term-order", TermName: "Order",
					ColumnID: "col-status", TableID: "tbl-orders", SchemaName: "public", TableName: "orders", ColumnName: "status",
					Name: "订单状态", Description: "履约状态",
				},
			},
			SQLAttributes: map[string]ResolvedSQLAttribute{
				"sql-uncert": {DatabaseID: "db-1", AttributeID: "sql-uncert", TermID: "term-order", TermName: "Order", Name: "Draft GMV", SQLExpression: "SUM(total_amount)", Certified: false},
				"sql-cert":   {DatabaseID: "db-1", AttributeID: "sql-cert", TermID: "term-order", TermName: "Order", Name: "Net GMV", SQLExpression: "SUM(CASE WHEN status='paid' THEN total_amount ELSE 0 END)", Certified: true},
			},
		},
	}

	searcher := NewSearcher(SearcherDeps{
		Store:           store,
		VectorStore:     vecStore,
		EmbeddingLoader: loader,
	})

	res, err := searcher.Search(ctx, SearchRequest{
		TenantID:    42,
		DatabaseIDs: []string{"db-1"},
		Query:       "各区域 订单成交额 Net GMV 统计",
	})
	require.NoError(t, err)
	require.Equal(t, []uint64{42}, embedder.seenTID)
	require.Len(t, embedder.calls, 1)

	// 验证去重：tbl-orders 仅出现 1 次，且同时挂载 MatchedTerms 与 2 个 MatchedColumns
	require.Len(t, res.Tables, 1)
	require.Equal(t, "orders", res.Tables[0].TableName)
	require.Len(t, res.Tables[0].MatchedTerms, 1)
	require.Len(t, res.Tables[0].MatchedColumns, 2)

	// 验证 attr-gmv 来源合并（语义向量 + 名称子串）并保留更高分 0.94
	var gmvHit *SearchHit
	for i := range res.Hits {
		if res.Hits[i].ObjectID == "attr-gmv" {
			gmvHit = &res.Hits[i]
			break
		}
	}
	require.NotNil(t, gmvHit)
	require.InDelta(t, 0.94, gmvHit.Score, 1e-6)
	require.Equal(t, []MatchSource{MatchSourceSemanticVector, MatchSourceNameSubstring}, gmvHit.Sources)

	// 验证已认证的 sql_attribute 排在最前
	require.Len(t, res.SQLAttributes, 2)
	require.Equal(t, "sql-cert", res.SQLAttributes[0].AttributeID)
	require.True(t, res.SQLAttributes[0].Certified)
}

func TestSearch_QuotedCodeFieldExactMatch(t *testing.T) {
	ctx := context.Background()
	store := &stubSearchStore{
		available: true,
		dbModels:  map[string]string{"db-1": ""},
		searchByNameFn: func(ctx context.Context, req NameSearchQuery) ([]NameHit, error) {
			if len(req.Tokens) == 1 && req.Tokens[0] == "cdscode" && !req.IncludeDescription {
				return []NameHit{
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumn, ObjectID: "col-cds", Name: "CDSCode", Exact: true},
				}, nil
			}
			if len(req.Tokens) == 1 && req.Tokens[0] == "t-bil" && !req.IncludeDescription {
				return []NameHit{
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumn, ObjectID: "col-tbil", Name: "T-BIL", Exact: true},
				}, nil
			}
			return nil, nil
		},
		contexts: &ResolvedContexts{
			Tables: map[string]ResolvedTable{
				"tbl-schools": {DatabaseID: "db-1", SchemaName: "public", TableID: "tbl-schools", TableName: "schools"},
			},
			Columns: map[string]ResolvedColumn{
				"col-cds":  {DatabaseID: "db-1", SchemaName: "public", TableID: "tbl-schools", TableName: "schools", ColumnID: "col-cds", ColumnName: "CDSCode", DataType: "text"},
				"col-tbil": {DatabaseID: "db-1", SchemaName: "public", TableID: "tbl-schools", TableName: "schools", ColumnID: "col-tbil", ColumnName: "T-BIL", DataType: "text"},
			},
		},
	}

	// 即使向量库未启用，路径 C 仍精确命中反引号代码字段与额外问题中的双引号字段
	searcher := NewSearcher(SearcherDeps{Store: store})
	res, err := searcher.Search(ctx, SearchRequest{
		TenantID:         1,
		DatabaseIDs:      []string{"db-1"},
		Query:            "Find schools with `CDSCode`",
		ExtraQuotedTexts: []string{`evidence references "T-BIL"`},
	})
	require.NoError(t, err)
	require.Len(t, res.Tables, 1)
	require.Len(t, res.Tables[0].MatchedColumns, 2)
	require.Equal(t, "CDSCode", res.Tables[0].MatchedColumns[0].ColumnName)
	require.Equal(t, []MatchSource{MatchSourceNameExact}, res.Tables[0].MatchedColumns[0].Sources)
	require.Equal(t, "T-BIL", res.Tables[0].MatchedColumns[1].ColumnName)
	require.Equal(t, []MatchSource{MatchSourceNameExact}, res.Tables[0].MatchedColumns[1].Sources)
}

func TestSearch_UncoveredPhysicalFallback(t *testing.T) {
	ctx := context.Background()
	embedder := &stubEmbedder{modelID: "emb-1", dim: 3, vec: []float32{0.5, 0.5, 0.5}}

	vecStore := &stubVectorStore{
		available: true,
		searchFn: func(ctx context.Context, queryVector []float32, filter vector.SearchFilter, topK int) ([]vector.SearchHit, error) {
			switch filter.ObjectType {
			case types.OntologyObjectTypeTable:
				require.Equal(t, DefaultPhysicalTableSearchK, topK)
				return []vector.SearchHit{
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTable, ObjectID: "tbl-covered", Score: 0.99},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTable, ObjectID: "tbl-link-1", Score: 0.90},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTable, ObjectID: "tbl-link-2", Score: 0.85},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTable, ObjectID: "tbl-link-3", Score: 0.80},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTable, ObjectID: "tbl-link-4", Score: 0.75},
				}, nil
			case types.OntologyObjectTypeColumn:
				require.Equal(t, DefaultPhysicalColumnSearchK, topK)
				return []vector.SearchHit{
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumn, ObjectID: "col-covered", Score: 0.98},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumn, ObjectID: "col-fk-1", Score: 0.91},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumn, ObjectID: "col-fk-2", Score: 0.89},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumn, ObjectID: "col-fk-3", Score: 0.87},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumn, ObjectID: "col-fk-4", Score: 0.84},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumn, ObjectID: "col-fk-5", Score: 0.82},
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeColumn, ObjectID: "col-fk-6", Score: 0.79},
				}, nil
			default:
				return nil, nil
			}
		},
	}

	store := &stubSearchStore{
		available: true,
		dbModels:  map[string]string{"db-1": "emb-1"},
		coveredTables: map[string]struct{}{
			"tbl-covered": {},
		},
		coveredColumns: map[string]struct{}{
			"col-covered": {},
		},
		contexts: &ResolvedContexts{
			Tables: map[string]ResolvedTable{
				"tbl-link-1": {DatabaseID: "db-1", TableID: "tbl-link-1", TableName: "order_items_link", IsJunctionTable: true},
				"tbl-link-2": {DatabaseID: "db-1", TableID: "tbl-link-2", TableName: "user_roles_link", IsJunctionTable: true},
				"tbl-link-3": {DatabaseID: "db-1", TableID: "tbl-link-3", TableName: "tag_links", IsJunctionTable: true},
			},
			Columns: map[string]ResolvedColumn{
				"col-fk-1": {DatabaseID: "db-1", TableID: "tbl-link-1", TableName: "order_items_link", ColumnID: "col-fk-1", ColumnName: "order_id"},
				"col-fk-2": {DatabaseID: "db-1", TableID: "tbl-link-1", TableName: "order_items_link", ColumnID: "col-fk-2", ColumnName: "item_id"},
				"col-fk-3": {DatabaseID: "db-1", TableID: "tbl-link-2", TableName: "user_roles_link", ColumnID: "col-fk-3", ColumnName: "user_id"},
				"col-fk-4": {DatabaseID: "db-1", TableID: "tbl-link-2", TableName: "user_roles_link", ColumnID: "col-fk-4", ColumnName: "role_id"},
				"col-fk-5": {DatabaseID: "db-1", TableID: "tbl-link-3", TableName: "tag_links", ColumnID: "col-fk-5", ColumnName: "tag_id"},
			},
		},
	}

	searcher := NewSearcher(SearcherDeps{
		Store:           store,
		VectorStore:     vecStore,
		DefaultEmbedder: embedder,
	})

	res, err := searcher.Search(ctx, SearchRequest{
		TenantID:    7,
		DatabaseIDs: []string{"db-1"},
		Query:       "关联桥表和外键",
	})
	require.NoError(t, err)
	require.Equal(t, 1, store.coverageCalls)

	var keptTables, keptCols []string
	for _, h := range res.Hits {
		require.Equal(t, []MatchSource{MatchSourcePhysicalFallback}, h.Sources)
		if h.ObjectType == types.OntologyObjectTypeTable {
			keptTables = append(keptTables, h.ObjectID)
		}
		if h.ObjectType == types.OntologyObjectTypeColumn {
			keptCols = append(keptCols, h.ObjectID)
		}
	}
	require.Equal(t, []string{"tbl-link-1", "tbl-link-2", "tbl-link-3"}, keptTables)
	require.Equal(t, []string{"col-fk-1", "col-fk-2", "col-fk-3", "col-fk-4", "col-fk-5"}, keptCols)

	// 当仅请求 definition 时，不触发物理表/列兜底向量检索
	vecStore.calls = nil
	_, err = searcher.Search(ctx, SearchRequest{
		TenantID:    7,
		DatabaseIDs: []string{"db-1"},
		Query:       "GMV",
		Kinds:       []string{KindDefinition},
	})
	require.NoError(t, err)
	require.Len(t, vecStore.calls, 1)
	require.Equal(t, types.OntologyObjectTypeSQLAttribute, vecStore.calls[0].ObjectType)
}

func TestSearch_MultiDatabaseScopeIsolationAndModelGrouping(t *testing.T) {
	ctx := context.Background()
	embA := &stubEmbedder{modelID: "emb-a", dim: 2, vec: []float32{1, 0}}
	embB := &stubEmbedder{modelID: "emb-b", dim: 2, vec: []float32{0, 1}}
	loader := &stubEmbeddingLoader{
		models: map[string]embedding.Embedder{
			"emb-a": embA,
			"emb-b": embB,
		},
	}

	vecStore := &stubVectorStore{
		available: true,
		searchFn: func(ctx context.Context, queryVector []float32, filter vector.SearchFilter, topK int) ([]vector.SearchHit, error) {
			if filter.ObjectType != types.OntologyObjectTypeTerm {
				return nil, nil
			}
			// 模拟向量层错误返回了越权库 db-foreign 的记录，验证 Searcher 的二次防御过滤
			if len(filter.DatabaseIDs) == 2 {
				return []vector.SearchHit{
					{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTerm, ObjectID: "term-1", Score: 0.72},
					{DatabaseID: "db-foreign", ObjectType: types.OntologyObjectTypeTerm, ObjectID: "term-leak", Score: 0.99},
				}, nil
			}
			return []vector.SearchHit{
				{DatabaseID: "db-3", ObjectType: types.OntologyObjectTypeTerm, ObjectID: "term-3", Score: 0.93},
			}, nil
		},
	}

	store := &stubSearchStore{
		available: true,
		// db-foreign 不在本租户/请求允许范围内，不返回在 dbModels 中
		dbModels: map[string]string{
			"db-1": "emb-a",
			"db-2": "emb-a",
			"db-3": "emb-b",
		},
		contexts: &ResolvedContexts{
			Tables: map[string]ResolvedTable{
				"tbl-1": {DatabaseID: "db-1", TableID: "tbl-1", TableName: "orders"},
				"tbl-3": {DatabaseID: "db-3", TableID: "tbl-3", TableName: "invoices"},
			},
			Terms: map[string]ResolvedTerm{
				"term-1": {DatabaseID: "db-1", TermID: "term-1", Name: "Order", TableIDs: []string{"tbl-1"}},
				"term-3": {DatabaseID: "db-3", TermID: "term-3", Name: "Invoice", TableIDs: []string{"tbl-3"}},
			},
		},
	}

	searcher := NewSearcher(SearcherDeps{
		Store:           store,
		VectorStore:     vecStore,
		EmbeddingLoader: loader,
	})

	res, err := searcher.Search(ctx, SearchRequest{
		TenantID:    99,
		DatabaseIDs: []string{"db-1", "db-2", "db-3", "db-foreign"},
		Query:       "invoice order",
		Kinds:       []string{KindTerm},
	})
	require.NoError(t, err)

	// db-1 与 db-2 共享 emb-a，应合并为一次 Embed 调用；emb-b 单独一次
	require.Len(t, embA.calls, 1)
	require.Len(t, embB.calls, 1)

	// db-foreign 的越权结果已被彻底过滤
	require.Len(t, res.Terms, 2)
	require.Equal(t, "term-3", res.Terms[0].TermID)
	require.Equal(t, "term-1", res.Terms[1].TermID)
	for _, h := range res.Hits {
		require.NotEqual(t, "db-foreign", h.DatabaseID)
	}
}

func newRetrievalPostgresMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{
		SkipDefaultTransaction: true,
	})
	require.NoError(t, err)
	return db, mock
}

func TestSearch_PostgresStoreSQLAndLiteDegradation(t *testing.T) {
	ctx := context.Background()

	// 1. Lite / SQLite / nil 优雅降级
	sqliteDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := sqliteDB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	for _, db := range []*gorm.DB{nil, sqliteDB} {
		st := NewPostgresSearchStore(db)
		require.False(t, st.IsAvailable())
		_, err := st.ListDatabaseEmbeddingModels(ctx, 1, []string{"db-1"})
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)
		_, err = st.(RerankConfigStore).ListDatabaseRerankModels(ctx, 1, []string{"db-1"})
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)
		_, _, err = st.FetchSemanticCoverage(ctx, 1, []string{"db-1"}, []string{"t1"}, []string{"c1"})
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)
		_, err = st.SearchByName(ctx, NameSearchQuery{TenantID: 1, DatabaseIDs: []string{"db-1"}, ObjectTypes: []string{types.OntologyObjectTypeTable}, Tokens: []string{"orders"}})
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)
		_, err = st.ResolveHitContexts(ctx, 1, []string{"db-1"}, ContextResolveRequest{TableIDs: []string{"t1"}})
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)

		searcher := NewSearcher(SearcherDeps{Store: st})
		_, err = searcher.Search(ctx, SearchRequest{TenantID: 1, DatabaseIDs: []string{"db-1"}, Query: "orders"})
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	}

	// 2. PostgreSQL SQL 契约验证
	pgDB, mock := newRetrievalPostgresMockDB(t)
	st := NewPostgresSearchStore(pgDB)
	require.True(t, st.IsAvailable())

	// 2a. ListDatabaseEmbeddingModels 强制 tenant_id 与 id IN (...)
	mock.ExpectQuery(`SELECT id, embedding_model_id FROM "ont_databases" WHERE tenant_id = \$1 AND id IN \(\$2,\$3\)`).
		WithArgs(uint64(10), "db-1", "db-2").
		WillReturnRows(sqlmock.NewRows([]string{"id", "embedding_model_id"}).
			AddRow("db-1", "emb-1").
			AddRow("db-2", "emb-2"))
	models, err := st.ListDatabaseEmbeddingModels(ctx, 10, []string{"db-1", "db-2"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"db-1": "emb-1", "db-2": "emb-2"}, models)

	// 2a-2. ListDatabaseRerankModels 强制 tenant_id 与 id IN (...)
	mock.ExpectQuery(`SELECT id, rerank_model_id FROM "ont_databases" WHERE tenant_id = \$1 AND id IN \(\$2,\$3\)`).
		WithArgs(uint64(10), "db-1", "db-2").
		WillReturnRows(sqlmock.NewRows([]string{"id", "rerank_model_id"}).
			AddRow("db-1", "rk-1").
			AddRow("db-2", ""))
	rkModels, err := st.(RerankConfigStore).ListDatabaseRerankModels(ctx, 10, []string{"db-1", "db-2"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"db-1": "rk-1", "db-2": ""}, rkModels)

	// 2b. FetchSemanticCoverage 表覆盖必须通过 ont_table_terms JOIN ont_terms 校验 database_id
	mock.ExpectQuery(`SELECT DISTINCT tt\.table_id FROM ont_table_terms AS tt JOIN ont_terms AS t ON t\.id = tt\.term_id WHERE tt\.tenant_id = \$1 AND t\.tenant_id = \$2 AND t\.database_id IN \(\$3\) AND tt\.table_id IN \(\$4,\$5\)`).
		WithArgs(uint64(10), uint64(10), "db-1", "t1", "t2").
		WillReturnRows(sqlmock.NewRows([]string{"table_id"}).AddRow("t1"))
	mock.ExpectQuery(`SELECT DISTINCT column_id FROM "ont_column_attributes" WHERE tenant_id = \$1 AND database_id IN \(\$2\) AND column_id IN \(\$3,\$4\)`).
		WithArgs(uint64(10), "db-1", "c1", "c2").
		WillReturnRows(sqlmock.NewRows([]string{"column_id"}).AddRow("c1"))
	covTbls, covCols, err := st.FetchSemanticCoverage(ctx, 10, []string{"db-1"}, []string{"t1", "t2"}, []string{"c1", "c2"})
	require.NoError(t, err)
	require.Contains(t, covTbls, "t1")
	require.NotContains(t, covTbls, "t2")
	require.Contains(t, covCols, "c1")
	require.NotContains(t, covCols, "c2")

	// 2c. SearchByName 转义 '_' 与 '%' 并强制 tenant_id + database_id + ESCAPE '\'
	mock.ExpectQuery(`SELECT database_id, id, name, '' AS display_name, description FROM "ont_columns" WHERE \(tenant_id = \$1 AND database_id IN \(\$2\)\) AND \(\(name ILIKE \$3 ESCAPE '\\'\)\) ORDER BY LENGTH\(name\) ASC, name ASC LIMIT \$4`).
		WithArgs(uint64(10), "db-1", `%order\_id\%%`, 10).
		WillReturnRows(sqlmock.NewRows([]string{"database_id", "id", "name", "display_name", "description"}).
			AddRow("db-1", "col-1", "order_id%", "", "primary order key"))
	nameHits, err := st.SearchByName(ctx, NameSearchQuery{
		TenantID:    10,
		DatabaseIDs: []string{"db-1"},
		ObjectTypes: []string{types.OntologyObjectTypeColumn},
		Tokens:      []string{"order_id%"},
		Limit:       10,
	})
	require.NoError(t, err)
	require.Len(t, nameHits, 1)
	require.True(t, nameHits[0].Exact)

	// 2d. Term 名称搜索支持整词 synonyms 匹配
	mock.ExpectQuery(`SELECT database_id, id, name, display_name, description FROM "ont_terms" WHERE \(tenant_id = \$1 AND database_id IN \(\$2\)\) AND \(\(\(name ILIKE \$3 ESCAPE '\\'\) OR \(display_name ILIKE \$4 ESCAPE '\\'\) OR EXISTS \(SELECT 1 FROM jsonb_array_elements_text\(synonyms\) AS syn WHERE syn ~\* \$5\)\)\) ORDER BY LENGTH\(name\) ASC, name ASC LIMIT \$6`).
		WithArgs(uint64(10), "db-1", `%unit%`, `%unit%`, `(^|[^a-z0-9])unit([^a-z0-9]|$)`, 5).
		WillReturnRows(sqlmock.NewRows([]string{"database_id", "id", "name", "display_name", "description"}).
			AddRow("db-1", "term-bu", "Department", "部门", "Business Unit"))
	termHits, err := st.SearchByName(ctx, NameSearchQuery{
		TenantID:    10,
		DatabaseIDs: []string{"db-1"},
		ObjectTypes: []string{types.OntologyObjectTypeTerm},
		Tokens:      []string{"unit"},
		Limit:       5,
	})
	require.NoError(t, err)
	require.Len(t, termHits, 1)
	require.False(t, termHits[0].Exact)

	// 2e. ResolveHitContexts 批量查询与 JSONB pk 反序列化
	pkJSON, err := json.Marshal([]string{"id"})
	require.NoError(t, err)
	mock.ExpectQuery(`SELECT tbl\.database_id, tbl\.schema_id, COALESCE\(sc\.name, ''\) AS schema_name, tbl\.id, tbl\.name, tbl\.table_type, tbl\.pk, tbl\.is_junction_table, tbl\.row_count_est, tbl\.description, tbl\.description_certified FROM ont_tables AS tbl LEFT JOIN ont_schemas AS sc ON sc\.id = tbl\.schema_id AND sc\.tenant_id = tbl\.tenant_id WHERE tbl\.tenant_id = \$1 AND tbl\.database_id IN \(\$2\) AND tbl\.id IN \(\$3\)`).
		WithArgs(uint64(10), "db-1", "tbl-1").
		WillReturnRows(sqlmock.NewRows([]string{
			"database_id", "schema_id", "schema_name", "id", "name", "table_type",
			"pk", "is_junction_table", "row_count_est", "description", "description_certified",
		}).AddRow("db-1", "sc-1", "public", "tbl-1", "orders", "BASE TABLE", pkJSON, false, int64(100), "orders table", true))

	resolved, err := st.ResolveHitContexts(ctx, 10, []string{"db-1"}, ContextResolveRequest{TableIDs: []string{"tbl-1"}})
	require.NoError(t, err)
	require.Contains(t, resolved.Tables, "tbl-1")
	require.Equal(t, []string{"id"}, resolved.Tables["tbl-1"].PK)
	require.True(t, resolved.Tables["tbl-1"].DescriptionCertified)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSearch_ErrorAndEdgeCases(t *testing.T) {
	ctx := context.Background()
	store := &stubSearchStore{available: true}
	searcher := NewSearcher(SearcherDeps{Store: store})

	_, err := searcher.Search(ctx, SearchRequest{TenantID: 0, DatabaseIDs: []string{"db-1"}, Query: "orders"})
	require.Error(t, err)

	res, err := searcher.Search(ctx, SearchRequest{TenantID: 1, DatabaseIDs: []string{"db-1"}, Query: "   "})
	require.NoError(t, err)
	require.Empty(t, res.Hits)
	require.Empty(t, res.Tables)

	res, err = searcher.Search(ctx, SearchRequest{TenantID: 1, DatabaseIDs: nil, Query: "orders"})
	require.NoError(t, err)
	require.Empty(t, res.Hits)

	// 非纯 ASCII 子串 token 检测（如中文关键词）
	expr, args := buildSynonymWholeWordExpr([]string{"订单"})
	require.True(t, strings.Contains(expr, `syn ILIKE ? ESCAPE '\'`))
	require.Equal(t, []any{"%订单%"}, args)
}

type stubRetrievalReranker struct {
	modelID string
	calls   int
	fn      func(ctx context.Context, query string, documents []string) ([]rerank.RankResult, error)
}

func (r *stubRetrievalReranker) Rerank(ctx context.Context, query string, documents []string) ([]rerank.RankResult, error) {
	r.calls++
	return r.fn(ctx, query, documents)
}
func (r *stubRetrievalReranker) GetModelName() string { return "stub-rerank" }
func (r *stubRetrievalReranker) GetModelID() string   { return r.modelID }

type stubRetrievalRerankLoader struct {
	reranker rerank.Reranker
	calls    int
	err      error
}

func (l *stubRetrievalRerankLoader) GetRerankModel(context.Context, string) (rerank.Reranker, error) {
	l.calls++
	if l.err != nil {
		return nil, l.err
	}
	return l.reranker, nil
}

func TestSearch_Rerank2xPoolCertifiedBoostAndSoftDegradation(t *testing.T) {
	ctx := context.Background()

	// Construct 10 Term candidates (2x pool of DefaultTermTopK=8 -> vector store has 10, returns topK requested).
	allHits := make([]vector.SearchHit, 0, 10)
	termsCtx := make(map[string]ResolvedTerm, 10)
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("term-%d", i)
		allHits = append(allHits, vector.SearchHit{
			DatabaseID: "db-1",
			ObjectType: types.OntologyObjectTypeTerm,
			ObjectID:   id,
			Score:      0.95 - float64(i)*0.05, // term-8 (0.55) and term-9 (0.50) sit outside 1x Top-8
		})
		termsCtx[id] = ResolvedTerm{
			DatabaseID:  "db-1",
			TermID:      id,
			Name:        fmt.Sprintf("Concept_%d", i),
			DisplayName: fmt.Sprintf("Concept %d", i),
			Description: fmt.Sprintf("Business concept %d", i),
			Certified:   i == 8, // term-8 is certified
			TableIDs:    []string{"tbl-1"},
		}
	}

	var seenSearchK []int
	vecStore := &stubVectorStore{
		available: true,
		searchFn: func(_ context.Context, _ []float32, filter vector.SearchFilter, topK int) ([]vector.SearchHit, error) {
			if filter.ObjectType == types.OntologyObjectTypeTerm {
				seenSearchK = append(seenSearchK, topK)
				if topK >= len(allHits) {
					return append([]vector.SearchHit(nil), allHits...), nil
				}
				return append([]vector.SearchHit(nil), allHits[:topK]...), nil
			}
			return nil, nil
		},
	}

	baseStore := func(rkModel string) *stubSearchStore {
		return &stubSearchStore{
			available:    true,
			dbModels:     map[string]string{"db-1": "emb-1"},
			rerankModels: map[string]string{"db-1": rkModel},
			contexts: &ResolvedContexts{
				Tables: map[string]ResolvedTable{"tbl-1": {DatabaseID: "db-1", SchemaName: "public", TableID: "tbl-1", TableName: "orders"}},
				Terms:  termsCtx,
			},
		}
	}

	embedLoader := &stubEmbeddingLoader{models: map[string]embedding.Embedder{
		"emb-1": &stubEmbedder{modelID: "emb-1", dim: 3, vec: []float32{1, 0, 0}},
	}}

	t.Run("no_rerank_model_uses_1x_topK_zero_overhead", func(t *testing.T) {
		seenSearchK = nil
		rkLoader := &stubRetrievalRerankLoader{}
		searcher := NewSearcher(SearcherDeps{
			Store:           baseStore(""),
			VectorStore:     vecStore,
			EmbeddingLoader: embedLoader,
			RerankLoader:    rkLoader,
		})
		res, err := searcher.Search(ctx, SearchRequest{TenantID: 1, DatabaseIDs: []string{"db-1"}, Query: "orders metric", Kinds: []string{KindTerm}})
		require.NoError(t, err)
		require.Equal(t, 0, rkLoader.calls)
		require.Equal(t, []int{DefaultTermTopK}, seenSearchK)
		require.Len(t, res.Terms, DefaultTermTopK)
		require.Equal(t, "term-0", res.Terms[0].TermID)
	})

	t.Run("rerank_enabled_expands_2x_promotes_certified_and_truncates_to_topK", func(t *testing.T) {
		seenSearchK = nil
		rk := &stubRetrievalReranker{
			modelID: "rk-1",
			fn: func(_ context.Context, _ string, docs []string) ([]rerank.RankResult, error) {
				require.Len(t, docs, 10)
				results := make([]rerank.RankResult, len(docs))
				for i, d := range docs {
					switch {
					case strings.Contains(d, "Concept_8"):
						results[i] = rerank.RankResult{Index: i, RelevanceScore: 0.90} // +0.15 certified -> 1.05
					case strings.Contains(d, "Concept_9"):
						results[i] = rerank.RankResult{Index: i, RelevanceScore: 0.92} // uncertified -> 0.92
					default:
						results[i] = rerank.RankResult{Index: i, RelevanceScore: 0.20 + float64(i)*0.01}
					}
				}
				return results, nil
			},
		}
		searcher := NewSearcher(SearcherDeps{
			Store:           baseStore("rk-1"),
			VectorStore:     vecStore,
			EmbeddingLoader: embedLoader,
			RerankLoader:    &stubRetrievalRerankLoader{reranker: rk},
		})
		res, err := searcher.Search(ctx, SearchRequest{TenantID: 1, DatabaseIDs: []string{"db-1"}, Query: "orders metric", Kinds: []string{KindTerm}})
		require.NoError(t, err)
		require.Equal(t, 1, rk.calls)
		require.Equal(t, []int{DefaultTermTopK * 2}, seenSearchK)
		require.Len(t, res.Terms, DefaultTermTopK)
		require.Equal(t, "term-8", res.Terms[0].TermID)
		require.Equal(t, "term-9", res.Terms[1].TermID)
		require.InDelta(t, 1.05, res.Terms[0].Score, 1e-6)
	})

	t.Run("rerank_error_or_timeout_soft_degrades_to_vector_ranking", func(t *testing.T) {
		slowRK := &stubRetrievalReranker{
			modelID: "rk-timeout",
			fn: func(ctx context.Context, _ string, _ []string) ([]rerank.RankResult, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}
		searcher := NewSearcher(SearcherDeps{
			Store:           baseStore("rk-timeout"),
			VectorStore:     vecStore,
			EmbeddingLoader: embedLoader,
			RerankLoader:    &stubRetrievalRerankLoader{reranker: slowRK},
			RerankTimeout:   15 * time.Millisecond,
		})
		res, err := searcher.Search(ctx, SearchRequest{TenantID: 1, DatabaseIDs: []string{"db-1"}, Query: "orders metric", Kinds: []string{KindTerm}})
		require.NoError(t, err)
		require.Len(t, res.Terms, DefaultTermTopK)
		require.Equal(t, "term-0", res.Terms[0].TermID)
	})
}

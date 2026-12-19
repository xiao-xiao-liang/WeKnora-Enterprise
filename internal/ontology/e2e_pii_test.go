package ontology_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/ontology/compiler"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/retrieval"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type failingRerankLoader struct{}

func (failingRerankLoader) GetRerankModel(context.Context, string) (rerank.Reranker, error) {
	return nil, errors.New("rerank service unavailable")
}

type sqlitePIIConnector struct {
	*sqliteE2EConnector
}

func (c *sqlitePIIConnector) ExtractCatalog(_ context.Context, _ []string) (*connector.CatalogSnapshot, error) {
	notNull := false
	col := func(table, name, dt string, pos int) connector.ColumnInfo {
		return connector.ColumnInfo{
			Schema:          c.schema,
			Table:           table,
			Name:            name,
			DataType:        dt,
			IsNullable:      &notNull,
			OrdinalPosition: pos,
		}
	}
	return &connector.CatalogSnapshot{
		Schemas: []connector.SchemaInfo{{Name: c.schema}},
		Tables: []connector.TableInfo{
			{
				Schema:      c.schema,
				Name:        "customers",
				TableType:   "BASE TABLE",
				PrimaryKeys: []string{"customer_id"},
				RowCountEst: 2,
				Columns: []connector.ColumnInfo{
					col("customers", "customer_id", "integer", 1),
					col("customers", "customer_name", "character varying", 2),
					col("customers", "phone", "character varying", 3),
					col("customers", "email", "character varying", 4),
					col("customers", "api_secret", "character varying", 5),
				},
			},
			{
				Schema:      c.schema,
				Name:        "orders",
				TableType:   "BASE TABLE",
				PrimaryKeys: []string{"order_id"},
				RowCountEst: 2,
				Columns: []connector.ColumnInfo{
					col("orders", "order_id", "integer", 1),
					col("orders", "customer_id", "integer", 2),
					col("orders", "order_amount", "numeric", 3),
				},
			},
		},
		ForeignKeys: []connector.ForeignKeyInfo{
			{
				SourceSchema: c.schema,
				SourceTable:  "orders",
				SourceColumn: "customer_id",
				TargetSchema: c.schema,
				TargetTable:  "customers",
				TargetColumn: "customer_id",
			},
		},
	}, nil
}

func newSQLitePIIConnector(t *testing.T, dialect, schema string) *sqlitePIIConnector {
	t.Helper()

	db, err := sql.Open("sqlite3", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	_, err = db.Exec(fmt.Sprintf("ATTACH DATABASE ':memory:' AS %s", quoteIdent(dialect, schema)))
	require.NoError(t, err)

	qCustomers := quoteQualified(dialect, schema, "customers")
	qOrders := quoteQualified(dialect, schema, "orders")
	stmts := []string{
		fmt.Sprintf("CREATE TABLE %s (customer_id INT PRIMARY KEY, customer_name VARCHAR(64) NOT NULL, phone VARCHAR(32) NOT NULL, email VARCHAR(128) NOT NULL, api_secret VARCHAR(128) NOT NULL)", qCustomers),
		fmt.Sprintf("CREATE TABLE %s (order_id INT PRIMARY KEY, customer_id INT NOT NULL REFERENCES customers(customer_id), order_amount DECIMAL(10,2) NOT NULL)", qOrders),
		fmt.Sprintf("INSERT INTO %s VALUES (1, 'Alice', '13812345678', 'alice@example.com', 'sk-live-secret-001')", qCustomers),
		fmt.Sprintf("INSERT INTO %s VALUES (2, 'Bob', '13987654321', 'bob@example.com', 'sk-live-secret-002')", qCustomers),
		fmt.Sprintf("INSERT INTO %s VALUES (101, 1, 250.00)", qOrders),
		fmt.Sprintf("INSERT INTO %s VALUES (102, 2, 180.50)", qOrders),
	}
	for _, stmt := range stmts {
		_, err = db.Exec(stmt)
		require.NoError(t, err, "seed sqlite pii fixture: %s", stmt)
	}
	return &sqlitePIIConnector{sqliteE2EConnector: &sqliteE2EConnector{dialect: dialect, schema: schema, db: db}}
}

// TestOntologyE2E_PIIGovernanceRerankAndAnswerability 端到端验证 Phase 8 核心闭环：
// 1. 全量编译（含 Rerank 异常软降级）自动识别 block/mask PII 列并清洗样本与向量；
// 2. 查询期 block 列（含 SELECT *）硬拦截、mask 列确定性脱敏、COUNT 不误脱敏、空结果探针跳过 PII 列；
// 3. 人工覆写 pii_certified=true 在后续全量重编后完整保留；
// 4. 检索期 Rerank 故障软降级；
// 5. 可回答性预检对 block 敏感列返回 unanswerable，对跨租户库 ID 返回 ErrOntologyDatabaseNotFound。
func TestOntologyE2E_PIIGovernanceRerankAndAnswerability(t *testing.T) {
	const (
		dialect    = types.OntologyDialectPostgres
		schemaName = "public"
		tenantID   = uint64(9008)
	)
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenantID)
	conn := newSQLitePIIConnector(t, dialect, schemaName)

	db := &types.OntologyDatabase{
		ID:               "db-pii-e2e",
		TenantID:         tenantID,
		Name:             "PII E2E Store",
		Dialect:          dialect,
		DatabaseName:     schemaName,
		SchemaWhitelist:  types.OntologyStringList{schemaName},
		ChatModelID:      "chat-main",
		FastChatModelID:  "chat-fast",
		EmbeddingModelID: "emb-e2e",
		RerankModelID:    "rk-broken",
	}

	env := newMemOntologyEnv()
	env.registerDatabase(db)
	embedder := &hashEmbedder{modelID: "emb-e2e", dims: 64}
	compilerChat := &scriptedCompilerChat{env: env, schemaName: schemaName}
	reporter := &recordingProgressReporter{}

	// 1. 全量编译（RerankLoader 故障必须软降级，不得阻断编译）
	_, err := compiler.CompileDatabase(ctx, conn, db, types.OntologyCompileModeFull, reporter, compiler.CompileDeps{
		CatalogRepo:       env,
		SemanticRepo:      env,
		VectorStore:       env,
		ChatLoader:        staticChatLoader{model: compilerChat},
		EmbeddingLoader:   staticEmbeddingLoader{embedder: embedder},
		RerankLoader:      failingRerankLoader{},
		TableConcurrency:  2,
		MaxLLMConcurrency: 2,
	})
	require.NoError(t, err)

	findCol := func(colName string) *types.OntologyColumn {
		cols, err := env.ListColumnsByDatabase(ctx, tenantID, db.ID)
		require.NoError(t, err)
		for _, c := range cols {
			if c.Name == colName {
				return c
			}
		}
		t.Fatalf("column %s not found", colName)
		return nil
	}

	secretCol := findCol("api_secret")
	phoneCol := findCol("phone")
	emailCol := findCol("email")
	require.Equal(t, types.OntologyPIITypeSecret, secretCol.PIIType)
	require.Equal(t, types.OntologyPIIPolicyBlock, secretCol.PIIPolicy)
	require.Empty(t, string(secretCol.SampleValues))
	require.Empty(t, string(secretCol.DistinctValues))

	require.Equal(t, types.OntologyPIITypePhone, phoneCol.PIIType)
	require.Equal(t, types.OntologyPIIPolicyMask, phoneCol.PIIPolicy)
	require.NotContains(t, string(phoneCol.SampleValues), "13812345678")
	require.NotContains(t, string(phoneCol.SampleValues), "13987654321")
	require.Empty(t, string(phoneCol.DistinctValues))

	require.Equal(t, types.OntologyPIITypeEmail, emailCol.PIIType)
	require.Equal(t, types.OntologyPIIPolicyMask, emailCol.PIIPolicy)
	require.NotContains(t, string(emailCol.SampleValues), "alice@example.com")
	require.Empty(t, string(emailCol.DistinctValues))

	// 2. 查询期阻断、血缘脱敏、COUNT 豁免与空结果探针保护
	state := tools.NewOntologyTurnState(tenantID, "customers phone email orders", []tools.OntologyDatabaseMeta{
		{ID: db.ID, Name: db.Name, Dialect: db.Dialect},
	})
	tables, err := env.ListTables(ctx, tenantID, db.ID)
	require.NoError(t, err)
	schemas, err := env.ListSchemas(ctx, tenantID, db.ID)
	require.NoError(t, err)
	schemaNameByID := make(map[string]string, len(schemas))
	for _, s := range schemas {
		schemaNameByID[s.ID] = s.Name
	}
	tableDetails := make(map[string]retrieval.TableDetail, len(tables))
	for _, tbl := range tables {
		tCols, cErr := env.ListColumnsByTable(ctx, tenantID, tbl.ID)
		require.NoError(t, cErr)
		colsMeta := make([]retrieval.ColumnDetail, 0, len(tCols))
		for _, c := range tCols {
			colsMeta = append(colsMeta, retrieval.ColumnDetail{
				ColumnID:    c.ID,
				Name:        c.Name,
				DataType:    c.DataType,
				Description: c.Description,
				PIIType:     c.PIIType,
				PIIPolicy:   c.PIIPolicy,
			})
		}
		tableDetails[tbl.ID] = retrieval.TableDetail{
			DatabaseID: db.ID,
			SchemaName: schemaNameByID[tbl.SchemaID],
			TableID:    tbl.ID,
			TableName:  tbl.Name,
			Columns:    colsMeta,
		}
	}
	state.RecordRetrieveResult(retrieval.PurposeSQL, &retrieval.RetrieveResult{
		ShownTableNames: []string{"public.customers", "public.orders"},
		TableDetails:    tableDetails,
	})

	executor := tools.NewServiceOntologySQLExecutor(&govE2EDBServiceStub{conn: conn}, env)
	runTool := tools.NewOntologyRunSQLTool(state, executor)
	submitTool := tools.NewOntologySubmitTool(state, executor, nil)

	// 2a. block 列（直接引用与 SELECT *）被拦截
	for _, badSQL := range []string{
		`SELECT api_secret FROM public.customers`,
		`SELECT * FROM public.customers`,
	} {
		rawArgs, _ := json.Marshal(map[string]any{"database_id": db.ID, "sql": badSQL})
		res, execErr := runTool.Execute(ctx, rawArgs)
		require.NoError(t, execErr)
		require.False(t, res.Success, "expected block for %s", badSQL)
		require.Contains(t, res.Error, "PII")
	}

	// 2b. mask 列返回确定性脱敏结果，零明文泄露
	maskArgs, _ := json.Marshal(map[string]any{
		"database_id": db.ID,
		"sql":         `SELECT customer_name, phone, email FROM public.customers ORDER BY customer_id`,
	})
	maskRes, err := runTool.Execute(ctx, maskArgs)
	require.NoError(t, err)
	require.True(t, maskRes.Success, maskRes.Error)
	require.NotContains(t, maskRes.Output, "13812345678")
	require.NotContains(t, maskRes.Output, "alice@example.com")
	require.Contains(t, maskRes.Output, "138****5678")

	// 2c. COUNT(phone) 保持数值结果不被误掩码
	countArgs, _ := json.Marshal(map[string]any{
		"database_id": db.ID,
		"sql":         `SELECT COUNT(phone) AS cnt FROM public.customers`,
		"response":    "客户手机号记录数",
	})
	countRes, err := submitTool.Execute(ctx, countArgs)
	require.NoError(t, err)
	require.True(t, countRes.Success, countRes.Error)
	countRows := countRes.Data["rows"].([]map[string]any)
	require.EqualValues(t, 2, countRows[0]["cnt"])

	// 2d. 空结果滤值探针跳过 PII 列，不将明文手机号泄露进错误提示
	emptyArgs, _ := json.Marshal(map[string]any{
		"database_id": db.ID,
		"sql":         `SELECT customer_name FROM public.customers WHERE phone = '00000000000'`,
		"response":    "查询指定手机号客户",
	})
	emptyRes, err := submitTool.Execute(ctx, emptyArgs)
	require.NoError(t, err)
	require.NotContains(t, emptyRes.Output, "13812345678")
	require.NotContains(t, emptyRes.Error, "13812345678")

	// 3. 人工覆写 email 为 allow + pii_certified=true 后全量重编必须完整保留
	govSvc := service.NewOntologyGovernanceService(
		&govE2EDBRepoStub{env: env},
		env,
		env,
		&govE2EDBServiceStub{conn: conn},
		env,
		&govE2EModelServiceStub{embedder: embedder},
	)
	allowPolicy := types.OntologyPIIPolicyAllow
	emptyType := types.OntologyPIITypeNone
	certifiedTrue := true
	_, err = govSvc.UpdateColumn(ctx, tenantID, db.ID, emailCol.ID, &interfaces.OntologyColumnGovernanceInput{
		PIIType:      &emptyType,
		PIIPolicy:    &allowPolicy,
		PIICertified: &certifiedTrue,
	})
	require.NoError(t, err)

	_, err = compiler.CompileDatabase(ctx, conn, db, types.OntologyCompileModeFull, reporter, compiler.CompileDeps{
		CatalogRepo:       env,
		SemanticRepo:      env,
		VectorStore:       env,
		ChatLoader:        staticChatLoader{model: compilerChat},
		EmbeddingLoader:   staticEmbeddingLoader{embedder: embedder},
		RerankLoader:      failingRerankLoader{},
		TableConcurrency:  2,
		MaxLLMConcurrency: 2,
	})
	require.NoError(t, err)
	emailAfter := findCol("email")
	require.True(t, emailAfter.PIICertified)
	require.Equal(t, types.OntologyPIIPolicyAllow, emailAfter.PIIPolicy)
	require.Equal(t, types.OntologyPIITypeNone, emailAfter.PIIType)

	// 4. 检索期 Rerank 故障软降级
	searcher := retrieval.NewSearcher(retrieval.SearcherDeps{
		Store:           &e2eSearchStoreStub{env: env, db: db},
		VectorStore:     env,
		EmbeddingLoader: staticEmbeddingLoader{embedder: embedder},
		RerankLoader:    failingRerankLoader{},
	})
	sRes, err := searcher.Search(ctx, retrieval.SearchRequest{
		TenantID:    tenantID,
		DatabaseIDs: []string{db.ID},
		Query:       "orders",
	})
	require.NoError(t, err)
	require.NotNil(t, sRes)

	// 5. 可回答性预检（block 列提示 + 跨租户拒绝）
	ansBlocked, err := govSvc.CheckAnswerable(ctx, tenantID, &interfaces.OntologyMultiCheckAnswerableInput{
		DatabaseIDs: []string{db.ID},
		Question:    "查询 api_secret",
	})
	require.NoError(t, err)
	require.Equal(t, retrieval.AnswerabilityStatusUnanswerable, ansBlocked.Status)
	require.NotEmpty(t, ansBlocked.BlockedColumns)

	_, err = govSvc.CheckAnswerable(ctx, tenantID+1, &interfaces.OntologyMultiCheckAnswerableInput{
		DatabaseIDs: []string{db.ID},
		Question:    "orders",
	})
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
}

type e2eSearchStoreStub struct {
	env *memOntologyEnv
	db  *types.OntologyDatabase
}

func (s *e2eSearchStoreStub) IsAvailable() bool { return true }
func (s *e2eSearchStoreStub) ListDatabaseEmbeddingModels(_ context.Context, tenantID uint64, ids []string) (map[string]string, error) {
	out := make(map[string]string)
	for _, id := range ids {
		if s.db.ID == id && s.db.TenantID == tenantID {
			out[id] = s.db.EmbeddingModelID
		}
	}
	return out, nil
}
func (s *e2eSearchStoreStub) ListDatabaseRerankModels(_ context.Context, tenantID uint64, ids []string) (map[string]string, error) {
	out := make(map[string]string)
	for _, id := range ids {
		if s.db.ID == id && s.db.TenantID == tenantID {
			out[id] = s.db.RerankModelID
		}
	}
	return out, nil
}
func (s *e2eSearchStoreStub) FetchSemanticCoverage(context.Context, uint64, []string, []string, []string) (map[string]struct{}, map[string]struct{}, error) {
	return map[string]struct{}{}, map[string]struct{}{}, nil
}
func (s *e2eSearchStoreStub) SearchByName(context.Context, retrieval.NameSearchQuery) ([]retrieval.NameHit, error) {
	return nil, nil
}
func (s *e2eSearchStoreStub) ResolveHitContexts(context.Context, uint64, []string, retrieval.ContextResolveRequest) (*retrieval.ResolvedContexts, error) {
	return &retrieval.ResolvedContexts{}, nil
}

package ontology_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/ontology/compiler"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/retrieval"
	"github.com/Tencent/WeKnora/internal/ontology/viz"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type govE2EDBRepoStub struct {
	env *memOntologyEnv
}

func (r *govE2EDBRepoStub) IsAvailable() bool { return true }
func (r *govE2EDBRepoStub) Create(context.Context, *types.OntologyDatabase) error {
	return nil
}
func (r *govE2EDBRepoStub) GetByID(_ context.Context, tenantID uint64, id string) (*types.OntologyDatabase, error) {
	r.env.mu.RLock()
	defer r.env.mu.RUnlock()
	db, ok := r.env.databases[id]
	if !ok || db.TenantID != tenantID {
		return nil, types.ErrOntologyDatabaseNotFound
	}
	cp := *db
	return &cp, nil
}
func (r *govE2EDBRepoStub) GetByName(context.Context, uint64, string) (*types.OntologyDatabase, error) {
	return nil, types.ErrOntologyDatabaseNotFound
}
func (r *govE2EDBRepoStub) List(context.Context, uint64) ([]*types.OntologyDatabase, error) {
	return nil, nil
}
func (r *govE2EDBRepoStub) Update(context.Context, *types.OntologyDatabase) error { return nil }
func (r *govE2EDBRepoStub) UpdateCompileStatus(context.Context, uint64, string, string, *time.Time) error {
	return nil
}
func (r *govE2EDBRepoStub) ListScheduledDatabases(context.Context) ([]*types.OntologyDatabase, error) {
	return nil, nil
}
func (r *govE2EDBRepoStub) UpdateScheduleState(context.Context, uint64, string, *time.Time, *time.Time, string) error {
	return nil
}
func (r *govE2EDBRepoStub) Delete(context.Context, uint64, string) error { return nil }

type govE2EDBServiceStub struct {
	interfaces.OntologyDatabaseService
	conn connector.Connector
}

func (s *govE2EDBServiceStub) IsAvailable() bool { return true }

func (s *govE2EDBServiceStub) OpenConnector(context.Context, uint64, string) (connector.Connector, error) {
	return s.conn, nil
}

type govE2EModelServiceStub struct {
	interfaces.ModelService
	embedder embedding.Embedder
}

func (s *govE2EModelServiceStub) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return s.embedder, nil
}

// TestOntologyE2E_GovernanceWorkflowAndRecompileSurvival 端到端验证：
// 1. 离线全量编译 -> 人工编辑认证表/列/术语 + 人工新增语义外键 + 软拒绝推断边 + 校验试跑并新增标准 SQL 指标；
// 2. 无需重编立即在混合检索、BFS Join 寻路与 ReAct 智能体问数链路生效；
// 3. 后续依次触发增量编译与全量重编后，全部已认证语义、人工/拒绝外键与标准指标及其向量索引 100% 保留。
func TestOntologyE2E_GovernanceWorkflowAndRecompileSurvival(t *testing.T) {
	const (
		dialect    = types.OntologyDialectPostgres
		schemaName = "public"
		tenantID   = uint64(9002)
	)

	conn := newSQLiteE2EConnector(t, dialect, schemaName)
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenantID)

	db := &types.OntologyDatabase{
		ID:               "db-gov-e2e",
		TenantID:         tenantID,
		Name:             "Governance E2E Store",
		Dialect:          dialect,
		DatabaseName:     schemaName,
		SchemaWhitelist:  types.OntologyStringList{schemaName},
		ChatModelID:      "chat-e2e",
		EmbeddingModelID: "emb-e2e",
		Description:      "人工治理与重编保真端到端测试库",
	}

	env := newMemOntologyEnv()
	env.registerDatabase(db)
	embedder := &hashEmbedder{modelID: "emb-e2e", dims: 64}
	compilerChat := &scriptedCompilerChat{env: env, schemaName: schemaName}
	reporter := &recordingProgressReporter{}

	// Stage 1~3 初次全量编译。
	_, err := compiler.CompileDatabase(ctx, conn, db, types.OntologyCompileModeFull, reporter, compiler.CompileDeps{
		CatalogRepo:       env,
		SemanticRepo:      env,
		VectorStore:       env,
		ChatLoader:        staticChatLoader{model: compilerChat},
		EmbeddingLoader:   staticEmbeddingLoader{embedder: embedder},
		TableConcurrency:  2,
		MaxLLMConcurrency: 2,
	})
	require.NoError(t, err)

	govSvc := service.NewOntologyGovernanceService(
		&govE2EDBRepoStub{env: env},
		env,
		env,
		&govE2EDBServiceStub{conn: conn},
		env,
		&govE2EModelServiceStub{embedder: embedder},
	)
	require.True(t, govSvc.IsAvailable())

	tables, err := env.ListTables(ctx, tenantID, db.ID)
	require.NoError(t, err)
	cols, err := env.ListColumnsByDatabase(ctx, tenantID, db.ID)
	require.NoError(t, err)
	terms, err := env.ListTerms(ctx, tenantID, db.ID)
	require.NoError(t, err)
	sfks, err := env.ListSemanticFKs(ctx, tenantID, db.ID)
	require.NoError(t, err)

	findTable := func(name string) *types.OntologyTable {
		for _, tbl := range tables {
			if tbl.Name == name {
				return tbl
			}
		}
		t.Fatalf("table %s not found", name)
		return nil
	}
	findCol := func(tableID, colName string) *types.OntologyColumn {
		for _, c := range cols {
			if c.TableID == tableID && c.Name == colName {
				return c
			}
		}
		t.Fatalf("column %s not found in table %s", colName, tableID)
		return nil
	}

	ordersTbl := findTable("orders")
	customersTbl := findTable("customers")
	regionsTbl := findTable("regions")
	orderAmountCol := findCol(ordersTbl.ID, "order_amount")
	custRegionCol := findCol(customersTbl.ID, "region_id")
	regionPKCol := findCol(regionsTbl.ID, "region_id")
	orderCustCol := findCol(ordersTbl.ID, "customer_id")
	custPKCol := findCol(customersTbl.ID, "customer_id")

	var orderTerm *types.OntologyTerm
	for _, tm := range terms {
		if strings.EqualFold(tm.Name, "Order") {
			orderTerm = tm
			break
		}
	}
	require.NotNil(t, orderTerm, "compiled Order term must exist")

	// 1. 编辑并认证物理表（含关闭桥表标记，验证重编保真）。
	certTrue := true
	junctionFalse := false
	customTableDesc := "CERTIFIED_ORDERS_HEADER: 核心线上订单主表（含渠道核对口径）"
	tblRes, err := govSvc.UpdateTable(ctx, tenantID, db.ID, ordersTbl.ID, &interfaces.OntologyTableGovernanceInput{
		Description:          &customTableDesc,
		DescriptionCertified: &certTrue,
		IsJunctionTable:      &junctionFalse,
	})
	require.NoError(t, err)
	require.True(t, tblRes.EmbeddingSynced)
	require.True(t, tblRes.Table.DescriptionCertified)

	// 2. 编辑并认证物理列。
	notUsefulFalse := false
	customColDesc := "CERTIFIED_PAY_AMT: 实付订单总金额（元）"
	colRes, err := govSvc.UpdateColumn(ctx, tenantID, db.ID, orderAmountCol.ID, &interfaces.OntologyColumnGovernanceInput{
		Description:          &customColDesc,
		DescriptionCertified: &certTrue,
		IsNotUseful:          &notUsefulFalse,
	})
	require.NoError(t, err)
	require.True(t, colRes.EmbeddingSynced)
	require.True(t, colRes.Column.DescriptionCertified)

	// 3. 编辑并认证业务术语及专属同义词（验证立即重向量化生效于混合检索）。
	customDisplayName := "主订单（人工认证）"
	customTermDesc := "CERTIFIED_ORDER_TERM: 平台已审核认定的交易订单实体"
	customSynonyms := []string{"订单主表", "XGovMagicAlias99"}
	termRes, err := govSvc.UpdateTerm(ctx, tenantID, db.ID, orderTerm.ID, &interfaces.OntologyTermGovernanceInput{
		DisplayName: &customDisplayName,
		Description: &customTermDesc,
		Synonyms:    &customSynonyms,
		Certified:   &certTrue,
	})
	require.NoError(t, err)
	require.True(t, termRes.EmbeddingSynced)
	require.True(t, termRes.Term.Certified)

	// 4. 软拒绝推断外键 customers.region_id -> regions.region_id；再创建人工认证默认 Join：orders.customer_id -> regions.region_id。
	var inferredRegionFK *types.OntologySemanticFK
	for _, fk := range sfks {
		if fk.SourceColumnID == custRegionCol.ID && fk.TargetColumnID == regionPKCol.ID {
			inferredRegionFK = fk
			break
		}
	}
	require.NotNil(t, inferredRegionFK, "inferred customers.region_id -> regions.region_id FK must exist")
	delFKRes, err := govSvc.DeleteSemanticFK(ctx, tenantID, db.ID, inferredRegionFK.ID)
	require.NoError(t, err)
	require.True(t, delFKRes.SoftRejected)
	require.NotNil(t, delFKRes.SemanticFK)
	require.True(t, delFKRes.SemanticFK.IsRejected)

	manualFKDTO, err := govSvc.CreateManualSemanticFK(ctx, tenantID, db.ID, &interfaces.OntologySemanticFKCreateInput{
		SourceColumnID: orderCustCol.ID,
		TargetColumnID: regionPKCol.ID,
		IsDefaultJoin:  true,
		Certified:      &certTrue,
		VerifyJoin:     true,
	})
	if err != nil {
		// 若同列对已存在则退回创建 orders.customer_id -> customers.customer_id。
		manualFKDTO, err = govSvc.CreateManualSemanticFK(ctx, tenantID, db.ID, &interfaces.OntologySemanticFKCreateInput{
			SourceColumnID: orderCustCol.ID,
			TargetColumnID: custPKCol.ID,
			IsDefaultJoin:  true,
			Certified:      &certTrue,
			VerifyJoin:     true,
		})
	}
	require.NoError(t, err)
	require.Equal(t, types.OntologyFKSourceManual, manualFKDTO.SourceType)
	require.True(t, manualFKDTO.Certified)
	require.True(t, manualFKDTO.IsDefaultJoin)
	manualEdgeID := manualFKDTO.ID

	// 5. 标准 SQL 指标静态校验 + 只读试跑 + 创建与认证。
	metricSQL := "SELECT SUM(order_amount) AS certified_paid_gmv FROM public.orders WHERE status = 'PAID'"
	valRes, err := govSvc.ValidateSQLAttribute(ctx, tenantID, db.ID, &interfaces.OntologySQLAttributeValidateInput{
		TermID:        orderTerm.ID,
		SQLExpression: metricSQL,
		DryRun:        true,
	})
	require.NoError(t, err)
	require.True(t, valRes.Valid, "validate errors: %v", valRes.Errors)
	require.Equal(t, "query", valRes.Mode)
	require.Contains(t, valRes.ReferencedTables, "public.orders")
	require.NotEmpty(t, valRes.PreviewRows)

	saRes, err := govSvc.CreateSQLAttribute(ctx, tenantID, db.ID, &interfaces.OntologySQLAttributeCreateInput{
		TermID:        orderTerm.ID,
		Name:          "CertifiedPaidGMV",
		Description:   "已支付订单官方标准 GMV 口径（SUM(order_amount) WHERE status = 'PAID'）",
		SQLExpression: metricSQL,
		Certified:     &certTrue,
	})
	require.NoError(t, err)
	require.True(t, saRes.EmbeddingSynced)
	require.True(t, saRes.SQLAttribute.Certified)
	createdSAID := saRes.SQLAttribute.ID

	// 验证检索、BFS Join 寻路与 ReAct 问数闭环。
	verifyLiveRetrievalAndReAct := func(phaseLabel string) {
		t.Helper()

		searcher := retrieval.NewSearcher(retrieval.SearcherDeps{
			Store:           env,
			VectorStore:     env,
			EmbeddingLoader: staticEmbeddingLoader{embedder: embedder},
			DefaultEmbedder: embedder,
		})
		retriever := retrieval.NewRetriever(searcher, env)
		sqlExec := &memSQLExecutor{env: env, conn: conn}
		vizPlanner := viz.NewLLMPlanner(&scriptedVizChat{}, 5*time.Second)

		// 1) 混合检索必须命中人工修改后的同义词与标准 SQL 指标口径文本。
		res, retErr := retriever.Retrieve(ctx, retrieval.RetrieveRequest{
			TenantID:    tenantID,
			DatabaseIDs: []string{db.ID},
			Query:       "XGovMagicAlias99 CertifiedPaidGMV",
			Purpose:     retrieval.PurposeSQL,
		})
		require.NoError(t, retErr, phaseLabel)
		require.NotNil(t, res, phaseLabel)
		require.Contains(t, res.Text, customTableDesc, phaseLabel)
		require.Contains(t, res.Text, customColDesc, phaseLabel)
		require.Contains(t, res.Text, "CertifiedPaidGMV", phaseLabel)

		// 2) BFS Join 图必须屏蔽被软拒绝的 customers -> regions（不得存在直连），且经由 manual 边连通 orders -> regions。
		latestSchemas, listErr := env.ListSchemas(ctx, tenantID, db.ID)
		require.NoError(t, listErr)
		schemaNames := make(map[string]string, len(latestSchemas))
		for _, sc := range latestSchemas {
			schemaNames[sc.ID] = sc.Name
		}
		latestTables, listErr := env.ListTables(ctx, tenantID, db.ID)
		require.NoError(t, listErr)
		latestCols, listErr := env.ListColumnsByDatabase(ctx, tenantID, db.ID)
		require.NoError(t, listErr)
		declaredFKs, listErr := env.ListForeignKeys(ctx, tenantID, db.ID)
		require.NoError(t, listErr)
		latestFKs, listErr := env.ListSemanticFKs(ctx, tenantID, db.ID)
		require.NoError(t, listErr)

		graph := retrieval.BuildJoinGraph(db.ID, latestTables, schemaNames, latestCols, declaredFKs, latestFKs)
		custToRegions := graph.FindJoinPath(customersTbl.ID, regionsTbl.ID, 6)
		if len(custToRegions) == 1 && custToRegions[0].FromTableID == customersTbl.ID && custToRegions[0].ToTableID == regionsTbl.ID {
			t.Fatalf("%s: direct rejected FK edge customers->regions leaked into BFS join graph", phaseLabel)
		}
		ordersToRegions := graph.FindJoinPath(ordersTbl.ID, regionsTbl.ID, 6)
		require.Len(t, ordersToRegions, 1, "%s: expected 1-hop manual FK path orders->regions", phaseLabel)
		require.Equal(t, types.OntologyFKSourceManual, ordersToRegions[0].SourceType, phaseLabel)

		// 3) ReAct AgentEngine 工具闭环执行标准指标查询并正确产出结果。
		turnState := tools.NewOntologyTurnState(tenantID, "按 CertifiedPaidGMV 统计已支付订单金额", []tools.OntologyDatabaseMeta{{
			ID:          db.ID,
			Name:        db.Name,
			Dialect:     dialect,
			Description: db.Description,
		}})
		reg := tools.NewToolRegistry()
		reg.RegisterTool(tools.NewOntologyRetrieveTool(turnState, retriever))
		reg.RegisterTool(tools.NewOntologyRunSQLTool(turnState, sqlExec))
		reg.RegisterTool(tools.NewOntologySubmitTool(turnState, sqlExec, vizPlanner))

		eb := event.NewEventBus()
		var recorded []event.AgentToolResultData
		eb.On(event.EventAgentToolResult, func(_ context.Context, evt event.Event) error {
			if data, ok := evt.Data.(event.AgentToolResultData); ok {
				recorded = append(recorded, data)
			}
			return nil
		})

		round := 0
		engine := agent.NewAgentEngine(
			&types.AgentConfig{MaxIterations: 8, MaxContextTokens: 128000, Temperature: 0},
			&scriptedAgentChat{handler: func(_ context.Context, msgs []chat.Message) types.StreamResponse {
				round++
				switch round {
				case 1:
					return singleToolCallResponse("call-g-1", tools.ToolOntologyRetrieve, mustJSON(map[string]any{
						"query":   "XGovMagicAlias99 CertifiedPaidGMV",
						"purpose": "sql",
					}))
				case 2:
					ctxMsg := lastToolMessageContent(msgs)
					require.Contains(t, ctxMsg, "CertifiedPaidGMV", phaseLabel)
					return singleToolCallResponse("call-g-2", tools.ToolOntologyRunSQL, mustJSON(map[string]any{
						"database_id": db.ID,
						"sql":         metricSQL,
					}))
				case 3:
					return singleToolCallResponse("call-g-3", tools.ToolOntologySubmit, mustJSON(map[string]any{
						"database_id": db.ID,
						"sql":         metricSQL,
						"response":    "已按认证标准指标 CertifiedPaidGMV 完成核算：1200。",
					}))
				default:
					return finalTextResponse("CertifiedPaidGMV = 1200")
				}
			}},
			reg,
			eb,
			nil,
			nil,
			"sess-gov-e2e-"+phaseLabel,
			"You are a WeKnora data analyst assistant.",
		)
		require.NotNil(t, engine)
		engine.SetOntologyDatabases([]*agent.OntologyDatabaseInfo{{
			ID: db.ID, Name: db.Name, Dialect: dialect, Description: db.Description,
		}})

		execState, execErr := engine.Execute(ctx, "sess-gov-e2e-"+phaseLabel, "msg-"+phaseLabel, "按 CertifiedPaidGMV 统计已支付订单金额", nil)
		require.NoError(t, execErr, phaseLabel)
		require.True(t, execState.IsComplete, phaseLabel)

		submitEvt := findLastToolResult(recorded, tools.ToolOntologySubmit)
		require.True(t, submitEvt.Success, phaseLabel)
		rows := extractResultRows(t, submitEvt.Data["rows"])
		require.Len(t, rows, 1, phaseLabel)
		require.InDelta(t, 1200.0, toFloat64(t, rows[0]["certified_paid_gmv"]), 0.01, phaseLabel)
	}

	// Step A：治理后无需重编立即验证生效。
	verifyLiveRetrievalAndReAct("BeforeRecompile")

	// Step B：依次执行增量编译与全量重编，验证防覆盖保真与 Stage 3 指标向量同步。
	for _, mode := range []string{types.OntologyCompileModeIncremental, types.OntologyCompileModeFull} {
		_, compErr := compiler.CompileDatabase(ctx, conn, db, mode, reporter, compiler.CompileDeps{
			CatalogRepo:       env,
			SemanticRepo:      env,
			VectorStore:       env,
			ChatLoader:        staticChatLoader{model: compilerChat},
			EmbeddingLoader:   staticEmbeddingLoader{embedder: embedder},
			TableConcurrency:  2,
			MaxLLMConcurrency: 2,
		})
		require.NoError(t, compErr, "compile mode=%s", mode)

		persistedTbl, getErr := env.GetTableByID(ctx, tenantID, ordersTbl.ID)
		require.NoError(t, getErr)
		require.Equal(t, customTableDesc, persistedTbl.Description)
		require.True(t, persistedTbl.DescriptionCertified)

		persistedCol, getErr := env.GetColumnByID(ctx, tenantID, db.ID, orderAmountCol.ID)
		require.NoError(t, getErr)
		require.Equal(t, customColDesc, persistedCol.Description)
		require.True(t, persistedCol.DescriptionCertified)

		persistedTerm, getErr := env.GetTermByID(ctx, tenantID, db.ID, orderTerm.ID)
		require.NoError(t, getErr)
		require.True(t, persistedTerm.Certified)
		require.Contains(t, []string(persistedTerm.Synonyms), "XGovMagicAlias99")

		persistedManualFK, getErr := env.GetSemanticFKByID(ctx, tenantID, db.ID, manualEdgeID)
		require.NoError(t, getErr)
		require.Equal(t, types.OntologyFKSourceManual, persistedManualFK.SourceType)
		require.True(t, persistedManualFK.Certified)

		persistedRejectedFK, getErr := env.GetSemanticFKByID(ctx, tenantID, db.ID, inferredRegionFK.ID)
		require.NoError(t, getErr)
		require.True(t, persistedRejectedFK.IsRejected)

		persistedSA, getErr := env.GetSQLAttributeByID(ctx, tenantID, db.ID, createdSAID)
		require.NoError(t, getErr)
		require.Equal(t, "CertifiedPaidGMV", persistedSA.Name)
		require.True(t, persistedSA.Certified)

		// Stage 3 尾部应保留并同步标准指标向量记录。
		saVecKey := fmt.Sprintf("%s\x00%s\x00%s", db.ID, types.OntologyObjectTypeSQLAttribute, createdSAID)
		env.mu.RLock()
		_, hasSAVec := env.embeddings[saVecKey]
		env.mu.RUnlock()
		require.True(t, hasSAVec, "SQL attribute vector must remain synced after %s compile", mode)

		verifyLiveRetrievalAndReAct("After_" + mode)
	}
}

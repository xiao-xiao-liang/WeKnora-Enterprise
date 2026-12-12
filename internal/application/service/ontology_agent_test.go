package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/retrieval"
	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeOntologyDatabaseService struct {
	interfaces.OntologyDatabaseService
	available bool
	dbs       map[uint64]map[string]*interfaces.OntologyDatabaseDTO
}

func (f *fakeOntologyDatabaseService) IsAvailable() bool {
	return f != nil && f.available
}

func (f *fakeOntologyDatabaseService) GetDatabase(_ context.Context, tenantID uint64, id string) (*interfaces.OntologyDatabaseDTO, error) {
	if !f.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if byTenant, ok := f.dbs[tenantID]; ok {
		if dto, exists := byTenant[id]; exists && dto != nil {
			copyDTO := *dto
			return &copyDTO, nil
		}
	}
	return nil, types.ErrOntologyDatabaseNotFound
}

type fakeOntologyRetriever struct{}

func (fakeOntologyRetriever) Retrieve(context.Context, retrieval.RetrieveRequest) (*retrieval.RetrieveResult, error) {
	return &retrieval.RetrieveResult{}, nil
}

type fakeOntologySQLExecutor struct{}

func (fakeOntologySQLExecutor) OpenConnector(context.Context, uint64, string) (connector.Connector, error) {
	return nil, errors.New("not implemented in unit test")
}

func (fakeOntologySQLExecutor) LoadCatalogAndProfiles(context.Context, uint64, string) (sqlguard.Catalog, sqlguard.KeyProfileLookup, error) {
	return sqlguard.NewStaticCatalog(), nil, nil
}

type fakeHybridKBService struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (f *fakeHybridKBService) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if kb, ok := f.kbs[id]; ok {
		return kb, nil
	}
	return nil, errors.New("kb not found")
}

func (f *fakeHybridKBService) GetKnowledgeBaseByIDOnly(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	return f.GetKnowledgeBaseByID(ctx, id)
}

func TestBuiltinDataOntologyAgentConfig(t *testing.T) {
	require.NoError(t, types.LoadBuiltinAgentsConfig(filepath.Join("..", "..", "..", "config")))

	assert.Contains(t, types.GetBuiltinAgentIDs(), types.BuiltinDataOntologyID)

	defaultAgent := types.GetBuiltinAgentWithContext(context.Background(), types.BuiltinDataOntologyID, 7)
	require.NotNil(t, defaultAgent)
	assert.True(t, defaultAgent.IsBuiltin)
	assert.Equal(t, types.AgentModeSmartReasoning, defaultAgent.Config.AgentMode)
	assert.Equal(t, "none", defaultAgent.Config.KBSelectionMode)
	assert.Contains(t, defaultAgent.Config.AllowedTools, tools.ToolOntologyRetrieve)
	assert.Contains(t, defaultAgent.Config.AllowedTools, tools.ToolOntologyRunSQL)
	assert.Contains(t, defaultAgent.Config.AllowedTools, tools.ToolOntologySubmit)
	assert.Contains(t, defaultAgent.Config.AllowedTools, tools.ToolAskUser)
	assert.Contains(t, defaultAgent.Config.AllowedTools, tools.ToolThinking)
	assert.False(t, agentRequiresRerankModel(defaultAgent), "智能问数默认不绑定知识库，不应强制要求配置 rerank 模型")

	zhCtx := context.WithValue(context.Background(), types.LanguageContextKey, "zh-CN")
	zhAgent := types.GetBuiltinAgentWithContext(zhCtx, types.BuiltinDataOntologyID, 7)
	require.NotNil(t, zhAgent)
	assert.Equal(t, "智能问数", zhAgent.Name)
}

func TestSessionBuildAgentConfig_OntologyTenantAuthorization(t *testing.T) {
	dbSvc := &fakeOntologyDatabaseService{
		available: true,
		dbs: map[uint64]map[string]*interfaces.OntologyDatabaseDTO{
			10: {
				"db-own": {
					ID:            "db-own",
					TenantID:      10,
					Name:          "订单库",
					Dialect:       "postgres",
					Description:   "电商订单事实表",
					CompileStatus: "ready",
				},
			},
			20: {
				"db-other": {
					ID:            "db-other",
					TenantID:      20,
					Name:          "其他租户库",
					Dialect:       "mysql",
					CompileStatus: "ready",
				},
			},
		},
	}

	svc := &sessionService{
		cfg:               &config.Config{Agent: &config.AgentConfig{}},
		ontologyDBService: dbSvc,
	}

	t.Run("authorized request database_ids resolve summaries", func(t *testing.T) {
		req := &types.QARequest{
			Session:             &types.Session{ID: "sess-1", TenantID: 10},
			Query:               "统计本月销售额",
			OntologyDatabaseIDs: []string{" db-own ", "", "db-own"},
			CustomAgent: &types.CustomAgent{
				ID:       types.BuiltinDataOntologyID,
				TenantID: 10,
				Config: types.CustomAgentConfig{
					KBSelectionMode:     "none",
					WebSearchProviderID: "ws-default",
				},
			},
		}
		cfg, err := svc.buildAgentConfig(context.Background(), req, &types.Tenant{ID: 10}, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{"db-own"}, cfg.OntologyDatabaseIDs)
		require.Len(t, cfg.OntologyDatabases, 1)
		assert.Equal(t, "订单库", cfg.OntologyDatabases[0].Name)
		assert.Equal(t, "postgres", cfg.OntologyDatabases[0].Dialect)
		assert.Equal(t, "统计本月销售额", cfg.OntologyQuestion)
	})

	t.Run("agent default ontology_database_ids apply when request omits them", func(t *testing.T) {
		req := &types.QARequest{
			Session: &types.Session{ID: "sess-1", TenantID: 10},
			Query:   "各渠道订单量",
			CustomAgent: &types.CustomAgent{
				ID:       "custom-agent-1",
				TenantID: 10,
				Config: types.CustomAgentConfig{
					KBSelectionMode:     "none",
					WebSearchProviderID: "ws-default",
					OntologyDatabaseIDs: []string{"db-own", "  "},
				},
			},
		}
		cfg, err := svc.buildAgentConfig(context.Background(), req, &types.Tenant{ID: 10}, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{"db-own"}, cfg.OntologyDatabaseIDs)
		require.Len(t, cfg.OntologyDatabases, 1)
	})

	t.Run("cross-tenant or nonexistent database_id is rejected immediately", func(t *testing.T) {
		req := &types.QARequest{
			Session:             &types.Session{ID: "sess-1", TenantID: 10},
			Query:               "查询其他租户库",
			OntologyDatabaseIDs: []string{"db-own", "db-other"},
			CustomAgent: &types.CustomAgent{
				ID:       types.BuiltinDataOntologyID,
				TenantID: 10,
				Config: types.CustomAgentConfig{
					KBSelectionMode:     "none",
					WebSearchProviderID: "ws-default",
				},
			},
		}
		_, err := svc.buildAgentConfig(context.Background(), req, &types.Tenant{ID: 10}, 10)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "db-other")
	})

	t.Run("shared agent blocks explicit database_ids and withholds owner ontology databases", func(t *testing.T) {
		sharedAgent := &types.CustomAgent{
			ID:       "shared-agent",
			TenantID: 10,
			Config: types.CustomAgentConfig{
				KBSelectionMode:     "none",
				WebSearchProviderID: "ws-default",
				OntologyDatabaseIDs: []string{"db-own"},
			},
		}

		// 1. 显式传入任意库（即便在所有者配置中）直接拒绝。
		_, err := svc.buildAgentConfig(context.Background(), &types.QARequest{
			Session:             &types.Session{ID: "sess-1", TenantID: 99},
			SharedAgentReadOnly: true,
			Query:               "越权查询",
			OntologyDatabaseIDs: []string{"db-own"},
			CustomAgent:         sharedAgent,
		}, &types.Tenant{ID: 10}, 10)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrAgentOntologyScopeNotShareable)

		// 2. 接收方未传库且所有者事后在 Agent 上绑定了库：运行期不继承，保持隔离。
		cfg, err := svc.buildAgentConfig(context.Background(), &types.QARequest{
			Session:             &types.Session{ID: "sess-1", TenantID: 99},
			SharedAgentReadOnly: true,
			Query:               "普通问答",
			CustomAgent:         sharedAgent,
		}, &types.Tenant{ID: 10}, 10)
		require.NoError(t, err)
		assert.Empty(t, cfg.OntologyDatabaseIDs)
		assert.Empty(t, cfg.OntologyDatabases)
	})

	t.Run("lite unavailable mode returns ErrOntologyUnavailable cleanly", func(t *testing.T) {
		liteSvc := &sessionService{
			cfg:               &config.Config{Agent: &config.AgentConfig{}},
			ontologyDBService: &fakeOntologyDatabaseService{available: false},
		}
		req := &types.QARequest{
			Session:             &types.Session{ID: "sess-1", TenantID: 10},
			Query:               "Lite 模式绑定数据库",
			OntologyDatabaseIDs: []string{"db-own"},
			CustomAgent: &types.CustomAgent{
				ID:       types.BuiltinDataOntologyID,
				TenantID: 10,
				Config: types.CustomAgentConfig{
					KBSelectionMode:     "none",
					WebSearchProviderID: "ws-default",
				},
			},
		}
		_, err := liteSvc.buildAgentConfig(context.Background(), req, &types.Tenant{ID: 10}, 10)
		require.Error(t, err)
		assert.ErrorIs(t, err, types.ErrOntologyUnavailable)
	})
}

func TestAgentService_RegisterOntologyToolsAndHybridCoexistence(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))

	t.Run("mounts ontology tools and injects database context into user prompt", func(t *testing.T) {
		chatModel := &fakeAgentChatModel{}
		svc := &agentService{
			ontologyRetrieverFactory: func() tools.OntologyRetriever { return fakeOntologyRetriever{} },
			ontologyExecutorFactory:  func() tools.OntologySQLExecutor { return fakeOntologySQLExecutor{} },
		}
		cfg := &types.AgentConfig{
			MaxIterations: 5,
			AllowedTools: []string{
				tools.ToolOntologyRetrieve,
				tools.ToolOntologyRunSQL,
				tools.ToolOntologySubmit,
				tools.ToolThinking,
			},
			OntologyTenantID:    7,
			OntologyQuestion:    "本月订单总额是多少",
			OntologyDatabaseIDs: []string{"db-1"},
			OntologyDatabases: []*types.OntologyDatabaseSummary{
				{ID: "db-1", Name: "电商主库", Dialect: "postgres", Description: "交易与订单库", CompileStatus: "ready"},
			},
		}

		engine, err := svc.CreateAgentEngine(ctx, cfg, chatModel, nil, nil, "sess-1", "msg-1")
		require.NoError(t, err)
		_, err = engine.Execute(ctx, "sess-1", "msg-1", "本月订单总额是多少", nil)
		require.NoError(t, err)

		assert.True(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologyRetrieve))
		assert.True(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologyRunSQL))
		assert.True(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologySubmit))
		assert.True(t, toolOffered(chatModel.lastToolNames, tools.ToolThinking))
		assert.Contains(t, chatModel.lastSystemPrompt, "ontology_retrieve")
	})

	t.Run("hybrid QA mounts both search_knowledge and ontology tools simultaneously", func(t *testing.T) {
		chatModel := &fakeAgentChatModel{}
		svc := &agentService{
			knowledgeBaseService: &fakeHybridKBService{
				kbs: map[string]*types.KnowledgeBase{
					"kb-1": {
						ID:               "kb-1",
						TenantID:         7,
						Name:             "指标口径文档",
						Type:             types.KnowledgeBaseTypeDocument,
						EmbeddingModelID: "emb-1",
						IndexingStrategy: types.IndexingStrategy{VectorEnabled: true},
					},
				},
			},
			knowledgeService:         &fakeAgentKnowledgeService{},
			ontologyRetrieverFactory: func() tools.OntologyRetriever { return fakeOntologyRetriever{} },
			ontologyExecutorFactory:  func() tools.OntologySQLExecutor { return fakeOntologySQLExecutor{} },
		}
		cfg := &types.AgentConfig{
			MaxIterations:  5,
			KnowledgeBases: []string{"kb-1"},
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 7},
			},
			AllowedTools: []string{
				tools.ToolSearchKnowledge,
				tools.ToolOntologyRetrieve,
				tools.ToolOntologyRunSQL,
				tools.ToolOntologySubmit,
			},
			OntologyTenantID:    7,
			OntologyDatabaseIDs: []string{"db-1"},
			OntologyDatabases: []*types.OntologyDatabaseSummary{
				{ID: "db-1", Name: "财务库", Dialect: "mysql"},
			},
		}

		engine, err := svc.CreateAgentEngine(ctx, cfg, chatModel, nil, nil, "sess-hybrid", "msg-1")
		require.NoError(t, err)
		_, err = engine.Execute(ctx, "sess-hybrid", "msg-1", "结合文档口径统计本月营收", nil)
		require.NoError(t, err)

		assert.True(t, toolOffered(chatModel.lastToolNames, tools.ToolSearchKnowledge))
		assert.True(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologyRetrieve))
		assert.True(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologyRunSQL))
		assert.True(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologySubmit))
	})

	t.Run("filters ontology tools cleanly in lite/unbound mode without panicking", func(t *testing.T) {
		chatModel := &fakeAgentChatModel{}
		svc := &agentService{
			ontologyDBService: &fakeOntologyDatabaseService{available: false},
		}
		cfg := &types.AgentConfig{
			MaxIterations: 5,
			AllowedTools: []string{
				tools.ToolThinking,
				tools.ToolOntologyRetrieve,
				tools.ToolOntologyRunSQL,
				tools.ToolOntologySubmit,
			},
			OntologyDatabaseIDs: []string{"db-1"},
		}

		engine, err := svc.CreateAgentEngine(ctx, cfg, chatModel, nil, nil, "sess-lite", "msg-1")
		require.NoError(t, err)
		_, err = engine.Execute(ctx, "sess-lite", "msg-1", "你好", nil)
		require.NoError(t, err)

		assert.True(t, toolOffered(chatModel.lastToolNames, tools.ToolThinking))
		assert.False(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologyRetrieve))
		assert.False(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologyRunSQL))
		assert.False(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologySubmit))
	})

	t.Run("withholds ontology tools and runtime context for SharedAgentReadOnly", func(t *testing.T) {
		chatModel := &fakeAgentChatModel{}
		svc := &agentService{
			ontologyRetrieverFactory: func() tools.OntologyRetriever { return fakeOntologyRetriever{} },
			ontologyExecutorFactory:  func() tools.OntologySQLExecutor { return fakeOntologySQLExecutor{} },
		}
		cfg := &types.AgentConfig{
			MaxIterations:       5,
			SharedAgentReadOnly: true,
			AllowedTools: []string{
				tools.ToolThinking,
				tools.ToolOntologyRetrieve,
				tools.ToolOntologyRunSQL,
				tools.ToolOntologySubmit,
			},
			OntologyDatabaseIDs: []string{"db-1"},
			OntologyDatabases: []*types.OntologyDatabaseSummary{
				{ID: "db-1", Name: "电商主库", Dialect: "postgres"},
			},
		}

		engine, err := svc.CreateAgentEngine(ctx, cfg, chatModel, nil, nil, "sess-shared", "msg-1")
		require.NoError(t, err)
		_, err = engine.Execute(ctx, "sess-shared", "msg-1", "查询订单", nil)
		require.NoError(t, err)

		assert.True(t, toolOffered(chatModel.lastToolNames, tools.ToolThinking))
		assert.False(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologyRetrieve))
		assert.False(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologyRunSQL))
		assert.False(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologySubmit))
		assert.NotContains(t, engine.(*agent.AgentEngine).RenderUserTurnContent("sess-shared", "查询订单"), "bound_ontology_databases")
	})
}

type fakeOntologyShareAgentRepo struct {
	interfaces.CustomAgentRepository
	agent *types.CustomAgent
}

func (r *fakeOntologyShareAgentRepo) GetAgentByID(_ context.Context, id string, tenantID uint64) (*types.CustomAgent, error) {
	if r.agent != nil && r.agent.ID == id && r.agent.TenantID == tenantID {
		return r.agent, nil
	}
	return nil, errors.New("not found")
}

type fakeOntologyShareKBRepo struct {
	interfaces.KnowledgeBaseRepository
}

func (fakeOntologyShareKBRepo) GetKnowledgeBaseByIDs(context.Context, []string) ([]*types.KnowledgeBase, error) {
	return nil, nil
}

func TestSharedAgent_OntologyScopeChecks(t *testing.T) {
	adminCtx := context.WithValue(context.Background(), types.TenantRoleContextKey, types.TenantRoleAdmin)
	adminCtx = context.WithValue(adminCtx, types.UserIDContextKey, "admin-1")

	t.Run("receiverAgentView strips OntologyDatabaseIDs", func(t *testing.T) {
		src := &types.CustomAgent{
			ID:       "agent-1",
			TenantID: 10,
			Config: types.CustomAgentConfig{
				OntologyDatabaseIDs: []string{"db-1", "db-2"},
			},
		}
		view := receiverAgentView(src)
		require.NotNil(t, view)
		assert.Nil(t, view.Config.OntologyDatabaseIDs)
		assert.Equal(t, []string{"db-1", "db-2"}, src.Config.OntologyDatabaseIDs)
	})

	t.Run("ShareAgent rejects agent with bound ontology_database_ids", func(t *testing.T) {
		shareSvc := NewAgentShareService(
			&scopeTestAgentShareRepo{},
			nil,
			nil,
			&fakeOntologyShareAgentRepo{
				agent: &types.CustomAgent{
					ID:       "agent-ont",
					TenantID: 10,
					Config: types.CustomAgentConfig{
						ModelID:             "chat-1",
						KBSelectionMode:     "none",
						OntologyDatabaseIDs: []string{"db-1"},
					},
				},
			},
			nil,
			nil,
			fakeOntologyShareKBRepo{},
		)
		_, err := shareSvc.ShareAgent(adminCtx, "agent-ont", "org-1", "admin-1", 10, types.OrgRoleViewer)
		require.ErrorIs(t, err, ErrAgentOntologyScopeNotShareable)
	})

	t.Run("checkSharedAgentOntologyScope blocks adding databases after sharing even for admin", func(t *testing.T) {
		before := &types.CustomAgent{
			ID:       "agent-shared",
			TenantID: 10,
			Config: types.CustomAgentConfig{
				KBSelectionMode:     "none",
				OntologyDatabaseIDs: []string{"db-existing"},
			},
		}
		addedCfg := types.CustomAgentConfig{
			KBSelectionMode:     "none",
			OntologyDatabaseIDs: []string{"db-existing", "db-new"},
		}
		sameCfg := types.CustomAgentConfig{
			KBSelectionMode:     "none",
			OntologyDatabaseIDs: []string{" db-existing "},
		}
		removedCfg := types.CustomAgentConfig{
			KBSelectionMode:     "none",
			OntologyDatabaseIDs: nil,
		}

		unsharedSvc := &customAgentService{
			agentShareRepo: &scopeTestAgentShareRepo{},
		}
		require.NoError(t, unsharedSvc.checkSharedAgentOntologyScope(adminCtx, before, addedCfg))

		sharedSvc := &customAgentService{
			agentShareRepo: &scopeTestAgentShareRepo{
				shares: []*types.AgentShare{{AgentID: "agent-shared", SourceTenantID: 10}},
			},
		}
		require.ErrorIs(t, sharedSvc.checkSharedAgentOntologyScope(adminCtx, before, addedCfg), ErrAgentOntologyScopeNotShareable)
		require.NoError(t, sharedSvc.checkSharedAgentOntologyScope(adminCtx, before, sameCfg))
		require.NoError(t, sharedSvc.checkSharedAgentOntologyScope(adminCtx, before, removedCfg))
	})
}

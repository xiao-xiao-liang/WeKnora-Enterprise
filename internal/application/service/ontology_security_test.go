package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestOntologySecurity_CrossTenantCompileAndChatBinding(t *testing.T) {
	ctx := context.Background()
	setTestAESKey(t, "0123456789abcdef0123456789abcdef")

	dbRepo := newStubOntologyDBRepo(true)
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	semanticRepo := newStubServiceSemanticRepo(true, catalogRepo)
	enqueuer := &stubOntologyTaskEnqueuer{}

	dbSvc := newOntologyDatabaseServiceWithFactory(dbRepo, nil, func(_ context.Context, dialect string, _ connector.ConnectionConfig) (connector.Connector, error) {
		return &stubOntologyConnector{dialect: dialect, schemas: []string{"public"}}, nil
	})
	compileSvc := NewOntologyCompileService(dbRepo, catalogRepo, enqueuer)
	compileSvc.SetSemanticRepository(semanticRepo)

	dbA, err := dbSvc.CreateDatabase(ctx, 10, &interfaces.OntologyDatabaseCreateInput{
		Name:         "tenant-a-db",
		Dialect:      types.OntologyDialectPostgres,
		Host:         "db-a.example.com",
		DatabaseName: "sales_a",
		Username:     "ro_a",
		Password:     "TenantA#Pass!88",
	})
	require.NoError(t, err)

	dbB, err := dbSvc.CreateDatabase(ctx, 20, &interfaces.OntologyDatabaseCreateInput{
		Name:         "tenant-b-db",
		Dialect:      types.OntologyDialectPostgres,
		Host:         "db-b.example.com",
		DatabaseName: "sales_b",
		Username:     "ro_b",
		Password:     "TenantB#Pass!99",
	})
	require.NoError(t, err)

	// 1. 租户 A 对租户 B 数据库的 CRUD / 探测 / 物理连接全部返回 ErrOntologyDatabaseNotFound
	_, err = dbSvc.GetDatabase(ctx, 10, dbB.ID)
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
	_, err = dbSvc.UpdateDatabase(ctx, 10, dbB.ID, &interfaces.OntologyDatabaseUpdateInput{})
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
	require.ErrorIs(t, dbSvc.DeleteDatabase(ctx, 10, dbB.ID), types.ErrOntologyDatabaseNotFound)
	_, err = dbSvc.TestSavedConnection(ctx, 10, dbB.ID)
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
	_, err = dbSvc.ListRemoteSchemas(ctx, 10, dbB.ID)
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
	_, err = dbSvc.OpenConnector(ctx, 10, dbB.ID)
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)

	// 2. 租户 A 对租户 B 数据库的编译触发、状态、目录与术语浏览全部拦截且不入队
	_, err = compileSvc.TriggerCompile(ctx, 10, dbB.ID, types.OntologyCompileModeFull)
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
	require.Empty(t, enqueuer.tasks)
	_, err = compileSvc.GetCompileStatus(ctx, 10, dbB.ID)
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
	_, err = compileSvc.GetCatalog(ctx, 10, dbB.ID, nil)
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
	_, err = compileSvc.GetTerms(ctx, 10, dbB.ID, nil)
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)

	// 3. 伪造 Asynq 编译任务（用租户 A 身份试图消费租户 B 的 run）必须拒绝且不执行管线
	pipelineCalled := false
	compileSvc.SetPipeline(func(context.Context, interfaces.OntologyCompileRequest, interfaces.OntologyCompileProgressReporter) (types.JSONMap, error) {
		pipelineCalled = true
		return types.JSONMap{}, nil
	})
	runB, err := compileSvc.TriggerCompile(ctx, 20, dbB.ID, types.OntologyCompileModeIncremental)
	require.NoError(t, err)
	forgedPayload, err := json.Marshal(types.OntologyCompilePayload{
		TenantID:   10,
		DatabaseID: dbB.ID,
		RunID:      runB.ID,
		Mode:       types.OntologyCompileModeFull,
	})
	require.NoError(t, err)
	err = compileSvc.Handle(ctx, asynq.NewTask(types.TypeOntologyCompile, forgedPayload))
	require.Error(t, err)
	require.ErrorIs(t, err, asynq.SkipRetry)
	require.False(t, pipelineCalled)

	// 4. 密文跨行重放防线：将租户 B 的密文复制到租户 A 的数据库行上，OpenConnector 必须拒绝解封
	origCipherA := dbRepo.items[dbA.ID].ConnectionCiphertext
	dbRepo.items[dbA.ID].ConnectionCiphertext = dbRepo.items[dbB.ID].ConnectionCiphertext
	_, err = dbSvc.OpenConnector(ctx, 10, dbA.ID)
	require.ErrorIs(t, err, types.ErrOntologyEncryptionUnavailable)
	dbRepo.items[dbA.ID].ConnectionCiphertext = origCipherA

	// 5. Agent 配置与对话请求绑定越权校验
	customAgentSvc := &customAgentService{ontologyDBService: dbSvc}
	require.Error(t, customAgentSvc.validateOntologyDatabaseIDs(ctx, 10, []string{dbB.ID}))
	require.Error(t, customAgentSvc.validateOntologyDatabaseIDs(ctx, 10, []string{dbA.ID, dbB.ID}))
	require.NoError(t, customAgentSvc.validateOntologyDatabaseIDs(ctx, 10, []string{dbA.ID}))

	sessSvc := &sessionService{
		cfg:               &config.Config{Agent: &config.AgentConfig{}},
		ontologyDBService: dbSvc,
	}
	baseAgent := &types.CustomAgent{
		ID:       types.BuiltinDataOntologyID,
		TenantID: 10,
		Config: types.CustomAgentConfig{
			KBSelectionMode:     "none",
			WebSearchProviderID: "ws-default",
		},
	}
	_, err = sessSvc.buildAgentConfig(ctx, &types.QARequest{
		Session:             &types.Session{ID: "sess-1", TenantID: 10},
		Query:               "越权绑定单库",
		OntologyDatabaseIDs: []string{dbB.ID},
		CustomAgent:         baseAgent,
	}, &types.Tenant{ID: 10}, 10)
	require.Error(t, err)
	require.Contains(t, err.Error(), dbB.ID)

	_, err = sessSvc.buildAgentConfig(ctx, &types.QARequest{
		Session:             &types.Session{ID: "sess-2", TenantID: 10},
		Query:               "越权混绑多库",
		OntologyDatabaseIDs: []string{dbA.ID, dbB.ID},
		CustomAgent:         baseAgent,
	}, &types.Tenant{ID: 10}, 10)
	require.Error(t, err)
	require.Contains(t, err.Error(), dbB.ID)

	// 6. 跨租户共享 Agent：禁止显式传入业务库且不继承所有者预设绑定
	sharedOwnerAgent := &types.CustomAgent{
		ID:       "shared-owner-agent",
		TenantID: 20,
		Config: types.CustomAgentConfig{
			KBSelectionMode:     "none",
			WebSearchProviderID: "ws-default",
			OntologyDatabaseIDs: []string{dbB.ID},
		},
	}
	_, err = sessSvc.buildAgentConfig(ctx, &types.QARequest{
		Session:             &types.Session{ID: "sess-shared-1", TenantID: 10},
		SharedAgentReadOnly: true,
		Query:               "尝试越权绑定",
		OntologyDatabaseIDs: []string{dbA.ID},
		CustomAgent:         sharedOwnerAgent,
	}, &types.Tenant{ID: 20}, 20)
	require.ErrorIs(t, err, ErrAgentOntologyScopeNotShareable)

	sharedCfg, err := sessSvc.buildAgentConfig(ctx, &types.QARequest{
		Session:             &types.Session{ID: "sess-shared-2", TenantID: 10},
		SharedAgentReadOnly: true,
		Query:               "普通问答",
		CustomAgent:         sharedOwnerAgent,
	}, &types.Tenant{ID: 20}, 20)
	require.NoError(t, err)
	require.Empty(t, sharedCfg.OntologyDatabaseIDs)
	require.Empty(t, sharedCfg.OntologyDatabases)
}

func TestOntologySecurity_SecretRedactionInErrorsAndCompileLogs(t *testing.T) {
	ctx := context.Background()
	setTestAESKey(t, "0123456789abcdef0123456789abcdef")

	var logBuf lockedBuffer
	logger.SetOutput(&logBuf)
	t.Cleanup(func() {
		logger.SetOutput(os.Stdout)
	})

	secret := "S3cr3t!Pass@2026/+"
	queryEscaped := url.QueryEscape(secret)
	pathEscaped := url.PathEscape(secret)
	fakeEnc := utils.EncPrefix + "LeakedToken_123"

	repo := newStubOntologyDBRepo(true)
	catalogRepo := newStubOntologyCatalogRepo(true, repo)
	enqueuer := &stubOntologyTaskEnqueuer{}

	svc := newOntologyDatabaseServiceWithFactory(repo, nil, func(_ context.Context, _ string, cfg connector.ConnectionConfig) (connector.Connector, error) {
		return nil, fmt.Errorf(
			"dial failed for user=%s pass=%s query=%s path=%s token=%s cfg=%s",
			cfg.Username,
			cfg.Password,
			url.QueryEscape(cfg.Password),
			url.PathEscape(cfg.Password),
			fakeEnc,
			cfg,
		)
	})

	created, err := svc.CreateDatabase(ctx, 10, &interfaces.OntologyDatabaseCreateInput{
		Name:         "redact-pg",
		Dialect:      types.OntologyDialectPostgres,
		Host:         "db.example.com",
		DatabaseName: "analytics",
		Username:     "ro",
		Password:     secret,
	})
	require.NoError(t, err)
	storedCipher := repo.items[created.ID].ConnectionCiphertext
	require.True(t, strings.HasPrefix(storedCipher, utils.EncPrefix))

	assertNoSecretLeak := func(label, text string) {
		t.Helper()
		require.NotContains(t, text, secret, "%s leaked plaintext password", label)
		require.NotContains(t, text, queryEscaped, "%s leaked query-escaped password", label)
		require.NotContains(t, text, pathEscaped, "%s leaked path-escaped password", label)
		require.NotContains(t, text, storedCipher, "%s leaked stored ciphertext", label)
		require.NotContains(t, text, fakeEnc, "%s leaked enc:v1 token", label)
		require.NotContains(t, text, utils.EncPrefix, "%s leaked enc:v1 prefix", label)
	}

	// 1. 未保存直测 TestConnection 脱敏
	res, err := svc.TestConnection(ctx, &interfaces.OntologyConnectionTestInput{
		Dialect:      types.OntologyDialectPostgres,
		Host:         "db.example.com",
		DatabaseName: "analytics",
		Username:     "ro",
		Password:     secret,
	})
	require.NoError(t, err)
	require.False(t, res.OK)
	require.Contains(t, res.Message, "[REDACTED]")
	assertNoSecretLeak("TestConnection.Message", res.Message)

	// 2. 已保存测试 TestSavedConnection 脱敏
	savedRes, err := svc.TestSavedConnection(ctx, 10, created.ID)
	require.NoError(t, err)
	require.False(t, savedRes.OK)
	require.Contains(t, savedRes.Message, "[REDACTED]")
	assertNoSecretLeak("TestSavedConnection.Message", savedRes.Message)

	// 3. ListRemoteSchemas 与 OpenConnector 返回 error 脱敏
	_, err = svc.ListRemoteSchemas(ctx, 10, created.ID)
	require.Error(t, err)
	require.Contains(t, err.Error(), "[REDACTED]")
	assertNoSecretLeak("ListRemoteSchemas.Error", err.Error())

	_, err = svc.OpenConnector(ctx, 10, created.ID)
	require.Error(t, err)
	require.Contains(t, err.Error(), "[REDACTED]")
	assertNoSecretLeak("OpenConnector.Error", err.Error())

	// 4. 编译失败路径（含明文密码、URL 编码密码与密文）对错误与 ont_compilation_runs.error_message 及日志脱敏
	compileSvc := NewOntologyCompileService(repo, catalogRepo, enqueuer)
	compileSvc.SetPipeline(func(context.Context, interfaces.OntologyCompileRequest, interfaces.OntologyCompileProgressReporter) (types.JSONMap, error) {
		return nil, fmt.Errorf(
			"connect failed plain=%s query=%s path=%s cipher=%s extra=%s",
			secret,
			queryEscaped,
			pathEscaped,
			storedCipher,
			fakeEnc,
		)
	})
	run, err := compileSvc.TriggerCompile(ctx, 10, created.ID, types.OntologyCompileModeFull)
	require.NoError(t, err)

	payload, err := json.Marshal(types.OntologyCompilePayload{
		TenantID:   10,
		DatabaseID: created.ID,
		RunID:      run.ID,
		Mode:       types.OntologyCompileModeFull,
	})
	require.NoError(t, err)

	handleErr := compileSvc.Handle(ctx, asynq.NewTask(types.TypeOntologyCompile, payload))
	require.Error(t, handleErr)
	require.Contains(t, handleErr.Error(), "[REDACTED]")
	assertNoSecretLeak("CompileHandle.Error", handleErr.Error())

	status, err := compileSvc.GetCompileStatus(ctx, 10, created.ID)
	require.NoError(t, err)
	require.NotNil(t, status.LatestRun)
	require.Contains(t, status.LatestRun.ErrorMessage, "[REDACTED]")
	assertNoSecretLeak("CompilationRun.ErrorMessage", status.LatestRun.ErrorMessage)

	assertNoSecretLeak("LoggerOutput", logBuf.String())
}

type failingEveryOpConnector struct {
	dialect      string
	leakErr      error
	catalog      *connector.CatalogSnapshot
	catalogErr   error
	sampleRes    *connector.QueryResult
	sampleErr    error
	distinctVals []any
	distinctErr  error
	nonNullMap   map[string]int64
	nonNullErr   error
}

func (c *failingEveryOpConnector) Dialect() string { return c.dialect }
func (c *failingEveryOpConnector) Close() error    { return c.leakErr }
func (c *failingEveryOpConnector) Ping(context.Context) error {
	return c.leakErr
}
func (c *failingEveryOpConnector) ListSchemas(context.Context) ([]string, error) {
	return nil, c.leakErr
}
func (c *failingEveryOpConnector) ExtractCatalog(context.Context, []string) (*connector.CatalogSnapshot, error) {
	if c.catalogErr != nil {
		return nil, c.catalogErr
	}
	if c.catalog != nil {
		return c.catalog, nil
	}
	return nil, c.leakErr
}
func (c *failingEveryOpConnector) SampleTable(context.Context, string, string, []string, int) (*connector.QueryResult, error) {
	if c.sampleErr != nil {
		return nil, c.sampleErr
	}
	if c.sampleRes != nil {
		return c.sampleRes, nil
	}
	return nil, c.leakErr
}
func (c *failingEveryOpConnector) ProbeDistinctValues(context.Context, string, string, string, int, bool) ([]any, error) {
	if c.distinctErr != nil {
		return nil, c.distinctErr
	}
	if c.distinctVals != nil {
		return c.distinctVals, nil
	}
	return nil, c.leakErr
}
func (c *failingEveryOpConnector) CountNonNullBatch(context.Context, string, string, []string) (map[string]int64, error) {
	if c.nonNullErr != nil {
		return nil, c.nonNullErr
	}
	if c.nonNullMap != nil {
		return c.nonNullMap, nil
	}
	return nil, c.leakErr
}
func (c *failingEveryOpConnector) VerifyJoin(context.Context, string, string, string, string, string, string) (bool, error) {
	return false, c.leakErr
}
func (c *failingEveryOpConnector) ExecuteReadOnly(context.Context, string, time.Duration, int) (*connector.QueryResult, error) {
	return nil, c.leakErr
}

func TestOntologySecurity_PostOpenConnectorAndCompilerRedaction(t *testing.T) {
	ctx := context.Background()
	setTestAESKey(t, "0123456789abcdef0123456789abcdef")

	var logBuf lockedBuffer
	logger.SetOutput(&logBuf)
	t.Cleanup(func() {
		logger.SetOutput(os.Stdout)
	})

	secret := `PostOpen"Pass/Secret+2026`
	queryEscaped := url.QueryEscape(secret)
	pathEscaped := url.PathEscape(secret)
	fakeEnc := utils.EncPrefix + "PostOpenCipher_987"

	repo := newStubOntologyDBRepo(true)
	catalogRepo := newStubOntologyCatalogRepo(true, repo)
	semanticRepo := newStubServiceSemanticRepo(true, catalogRepo)
	enqueuer := &stubOntologyTaskEnqueuer{}

	var activeConn connector.Connector
	dbSvc := newOntologyDatabaseServiceWithFactory(repo, nil, func(_ context.Context, _ string, _ connector.ConnectionConfig) (connector.Connector, error) {
		return activeConn, nil
	})

	created, err := dbSvc.CreateDatabase(ctx, 10, &interfaces.OntologyDatabaseCreateInput{
		Name:         "post-open-pg",
		Dialect:      types.OntologyDialectPostgres,
		Host:         "db.example.com",
		DatabaseName: "analytics",
		Username:     "ro",
		Password:     secret,
	})
	require.NoError(t, err)
	storedCipher := repo.items[created.ID].ConnectionCiphertext
	leakMsg := fmt.Sprintf(
		"pgx auth error plain=%s q=%s p=%s cipher=%s token=%s",
		secret, queryEscaped, pathEscaped, storedCipher, fakeEnc,
	)

	assertNoSecretLeak := func(label, text string) {
		t.Helper()
		for _, fragment := range []string{
			secret, queryEscaped, pathEscaped, storedCipher, fakeEnc, utils.EncPrefix, "PostOpen",
		} {
			require.NotContains(t, text, fragment, "%s leaked sensitive fragment %q", label, fragment)
		}
	}

	// 1. 全方法连接器脱敏：OpenConnector 返回包装器，覆盖所有 9 个可能报错方法
	activeConn = &failingEveryOpConnector{
		dialect: types.OntologyDialectPostgres,
		leakErr: errors.New(leakMsg),
	}
	wrappedConn, err := dbSvc.OpenConnector(ctx, 10, created.ID)
	require.NoError(t, err)

	methodErrors := map[string]error{
		"Ping":  wrappedConn.Ping(ctx),
		"Close": wrappedConn.Close(),
	}
	_, methodErrors["ListSchemas"] = wrappedConn.ListSchemas(ctx)
	_, methodErrors["ExtractCatalog"] = wrappedConn.ExtractCatalog(ctx, nil)
	_, methodErrors["SampleTable"] = wrappedConn.SampleTable(ctx, "public", "orders", []string{"id"}, 10)
	_, methodErrors["ProbeDistinctValues"] = wrappedConn.ProbeDistinctValues(ctx, "public", "orders", "id", 10, true)
	_, methodErrors["CountNonNullBatch"] = wrappedConn.CountNonNullBatch(ctx, "public", "orders", []string{"empty_note"})
	_, methodErrors["VerifyJoin"] = wrappedConn.VerifyJoin(ctx, "public", "orders", "id", "public", "items", "order_id")
	_, methodErrors["ExecuteReadOnly"] = wrappedConn.ExecuteReadOnly(ctx, "SELECT 1", time.Second, 10)
	for op, opErr := range methodErrors {
		require.Error(t, opErr, "%s must return error", op)
		require.Contains(t, opErr.Error(), "[REDACTED]", "%s must mark redaction", op)
		assertNoSecretLeak("Connector."+op, opErr.Error())
	}

	// 2. 真实 BuildOntologyCompilePipeline：Stage 1 ExtractCatalog 失败写入 compile status 与日志必须脱敏
	compileSvc := NewOntologyCompileService(repo, catalogRepo, enqueuer)
	compileSvc.SetSemanticRepository(semanticRepo)
	compileSvc.SetPipeline(BuildOntologyCompilePipeline(dbSvc, catalogRepo, semanticRepo, nil, nil))

	runStage1, err := compileSvc.TriggerCompile(ctx, 10, created.ID, types.OntologyCompileModeFull)
	require.NoError(t, err)
	p1, err := json.Marshal(types.OntologyCompilePayload{
		TenantID: 10, DatabaseID: created.ID, RunID: runStage1.ID, Mode: types.OntologyCompileModeFull,
	})
	require.NoError(t, err)
	errStage1 := compileSvc.Handle(ctx, asynq.NewTask(types.TypeOntologyCompile, p1))
	require.Error(t, errStage1)
	require.Contains(t, errStage1.Error(), "[REDACTED]")
	assertNoSecretLeak("Stage1.Handle.Error", errStage1.Error())

	statusStage1, err := compileSvc.GetCompileStatus(ctx, 10, created.ID)
	require.NoError(t, err)
	require.NotNil(t, statusStage1.LatestRun)
	require.Contains(t, statusStage1.LatestRun.ErrorMessage, "[REDACTED]")
	assertNoSecretLeak("Stage1.Status.ErrorMessage", statusStage1.LatestRun.ErrorMessage)

	// 3. 真实 BuildOntologyCompilePipeline：Stage 2 ProfileTable 触发 CountNonNullBatch 与 ProbeDistinctValues 告警日志，均必须脱敏
	activeConn = &failingEveryOpConnector{
		dialect: types.OntologyDialectPostgres,
		leakErr: errors.New(leakMsg),
		catalog: &connector.CatalogSnapshot{
			Schemas: []connector.SchemaInfo{{Name: "public"}},
			Tables: []connector.TableInfo{{
				Schema:      "public",
				Name:        "orders",
				TableType:   connector.TableTypeBaseTable,
				PrimaryKeys: []string{"id"},
				RowCountEst: 100,
				Columns: []connector.ColumnInfo{
					{Schema: "public", Table: "orders", Name: "id", DataType: "bigint", OrdinalPosition: 1},
					{Schema: "public", Table: "orders", Name: "empty_note", DataType: "text", OrdinalPosition: 2},
				},
			}},
		},
		sampleRes: &connector.QueryResult{
			Columns:  []string{"id", "empty_note"},
			Rows:     []map[string]any{{"id": int64(1), "empty_note": nil}},
			RowCount: 1,
		},
		nonNullErr:  errors.New("count batch error: " + leakMsg),
		distinctErr: errors.New("probe distinct error: " + leakMsg),
	}

	runStage2, err := compileSvc.TriggerCompile(ctx, 10, created.ID, types.OntologyCompileModeFull)
	require.NoError(t, err)
	p2, err := json.Marshal(types.OntologyCompilePayload{
		TenantID: 10, DatabaseID: created.ID, RunID: runStage2.ID, Mode: types.OntologyCompileModeFull,
	})
	require.NoError(t, err)
	_ = compileSvc.Handle(ctx, asynq.NewTask(types.TypeOntologyCompile, p2))

	statusStage2, err := compileSvc.GetCompileStatus(ctx, 10, created.ID)
	require.NoError(t, err)
	require.NotNil(t, statusStage2.LatestRun)
	assertNoSecretLeak("Stage2.Status.ErrorMessage", statusStage2.LatestRun.ErrorMessage)

	logs := logBuf.String()
	require.Contains(t, logs, "[OntologyProfile] count non-null batch failed")
	require.Contains(t, logs, "[OntologyProfile] probe key distinct values failed")
	require.Contains(t, logs, "[REDACTED]")
	assertNoSecretLeak("Stage2.LoggerOutput", logs)

	// 4. Stage 2 SampleTable 致命错误经 BuildOntologyCompilePipeline 回传 compile status 必须脱敏
	activeConn = &failingEveryOpConnector{
		dialect: types.OntologyDialectPostgres,
		leakErr: errors.New(leakMsg),
		catalog: &connector.CatalogSnapshot{
			Schemas: []connector.SchemaInfo{{Name: "public"}},
			Tables: []connector.TableInfo{{
				Schema:      "public",
				Name:        "orders",
				TableType:   connector.TableTypeBaseTable,
				PrimaryKeys: []string{"id"},
				RowCountEst: 100,
				Columns: []connector.ColumnInfo{
					{Schema: "public", Table: "orders", Name: "id", DataType: "bigint", OrdinalPosition: 1},
				},
			}},
		},
		sampleErr: errors.New("sample table error: " + leakMsg),
	}
	runStage2Fatal, err := compileSvc.TriggerCompile(ctx, 10, created.ID, types.OntologyCompileModeFull)
	require.NoError(t, err)
	p3, err := json.Marshal(types.OntologyCompilePayload{
		TenantID: 10, DatabaseID: created.ID, RunID: runStage2Fatal.ID, Mode: types.OntologyCompileModeFull,
	})
	require.NoError(t, err)
	errStage2Fatal := compileSvc.Handle(ctx, asynq.NewTask(types.TypeOntologyCompile, p3))
	require.Error(t, errStage2Fatal)
	require.Contains(t, errStage2Fatal.Error(), "[REDACTED]")
	assertNoSecretLeak("Stage2Fatal.Handle.Error", errStage2Fatal.Error())

	statusStage2Fatal, err := compileSvc.GetCompileStatus(ctx, 10, created.ID)
	require.NoError(t, err)
	require.NotNil(t, statusStage2Fatal.LatestRun)
	require.Contains(t, statusStage2Fatal.LatestRun.ErrorMessage, "[REDACTED]")
	assertNoSecretLeak("Stage2Fatal.Status.ErrorMessage", statusStage2Fatal.LatestRun.ErrorMessage)
	assertNoSecretLeak("Stage2Fatal.LoggerOutput", logBuf.String())
}

func TestOntologySecurity_SSRFBlockedEndToEndInService(t *testing.T) {
	ctx := context.Background()
	origDBAllowlist, hadDBAllowlist := os.LookupEnv(connector.EnvOntologyDBAllowlist)
	origSSRFWhitelist, hadSSRFWhitelist := os.LookupEnv("SSRF_WHITELIST")
	t.Cleanup(func() {
		if hadDBAllowlist {
			_ = os.Setenv(connector.EnvOntologyDBAllowlist, origDBAllowlist)
		} else {
			_ = os.Unsetenv(connector.EnvOntologyDBAllowlist)
		}
		if hadSSRFWhitelist {
			_ = os.Setenv("SSRF_WHITELIST", origSSRFWhitelist)
		} else {
			_ = os.Unsetenv("SSRF_WHITELIST")
		}
		utils.ResetSSRFWhitelistForTest()
	})
	_ = os.Unsetenv(connector.EnvOntologyDBAllowlist)
	_ = os.Unsetenv("SSRF_WHITELIST")
	utils.ResetSSRFWhitelistForTest()

	setTestAESKey(t, "0123456789abcdef0123456789abcdef")

	repo := newStubOntologyDBRepo(true)
	svc := NewOntologyDatabaseService(repo, nil)
	secret := "SSRFServiceSecret#2026"

	ssrfHosts := []string{"127.0.0.1", "169.254.169.254", "10.0.0.1", "localhost"}
	for _, dialect := range []string{types.OntologyDialectPostgres, types.OntologyDialectMySQL} {
		for _, host := range ssrfHosts {
			reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			res, err := svc.TestConnection(reqCtx, &interfaces.OntologyConnectionTestInput{
				Dialect:      dialect,
				Host:         host,
				DatabaseName: "analytics",
				Username:     "ro",
				Password:     secret,
			})
			cancel()
			require.NoError(t, err)
			require.False(t, res.OK, "expected SSRF target %s (%s) to fail", host, dialect)
			msgLower := strings.ToLower(res.Message)
			require.True(
				t,
				strings.Contains(msgLower, "blocked") || strings.Contains(msgLower, "restricted"),
				"unexpected message for %s (%s): %s",
				host,
				dialect,
				res.Message,
			)
			require.NotContains(t, res.Message, secret)
		}
	}

	// 已保存指向元数据 IP 的连接测试同样必须触发 SSRF 拦截且不泄漏密码
	saved, err := svc.CreateDatabase(ctx, 10, &interfaces.OntologyDatabaseCreateInput{
		Name:         "metadata-target",
		Dialect:      types.OntologyDialectPostgres,
		Host:         "169.254.169.254",
		DatabaseName: "meta",
		Username:     "ro",
		Password:     secret,
	})
	require.NoError(t, err)

	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	savedRes, err := svc.TestSavedConnection(reqCtx, 10, saved.ID)
	cancel()
	require.NoError(t, err)
	require.False(t, savedRes.OK)
	msgLower := strings.ToLower(savedRes.Message)
	require.True(
		t,
		strings.Contains(msgLower, "blocked") || strings.Contains(msgLower, "restricted"),
		"unexpected message for saved metadata target: %s",
		savedRes.Message,
	)
	require.NotContains(t, savedRes.Message, secret)
}

func TestOntologySecurity_LiteSQLiteModeDegradation(t *testing.T) {
	ctx := context.Background()
	sqliteDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := sqliteDB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	dbRepo := repository.NewOntologyDatabaseRepository(sqliteDB)
	catalogRepo := repository.NewOntologyCatalogRepository(sqliteDB)
	semanticRepo := repository.NewOntologySemanticRepository(sqliteDB)
	vecStore := vector.NewStore(sqliteDB)

	require.False(t, dbRepo.IsAvailable())
	require.False(t, catalogRepo.IsAvailable())
	require.False(t, semanticRepo.IsAvailable())
	require.False(t, vecStore.IsAvailable())

	dbSvc := NewOntologyDatabaseService(dbRepo, nil)
	compileSvc := NewOntologyCompileService(dbRepo, catalogRepo, &stubOntologyTaskEnqueuer{})
	compileSvc.SetSemanticRepository(semanticRepo)
	require.False(t, dbSvc.IsAvailable())
	require.False(t, compileSvc.IsAvailable())

	_, err = compileSvc.TriggerCompile(ctx, 1, "db-1", types.OntologyCompileModeFull)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = compileSvc.GetCompileStatus(ctx, 1, "db-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = compileSvc.GetCatalog(ctx, 1, "db-1", nil)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = compileSvc.GetTerms(ctx, 1, "db-1", nil)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	err = compileSvc.Handle(ctx, asynq.NewTask(types.TypeOntologyCompile, []byte(`{"tenant_id":1,"database_id":"db-1","run_id":"run-1"}`)))
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	require.ErrorIs(t, err, asynq.SkipRetry)

	// CustomAgent 校验：空绑定放行，非空绑定报错 ErrOntologyUnavailable
	customAgentSvc := &customAgentService{ontologyDBService: dbSvc}
	require.NoError(t, customAgentSvc.validateOntologyDatabaseIDs(ctx, 1, nil))
	err = customAgentSvc.validateOntologyDatabaseIDs(ctx, 1, []string{"db-1"})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	// Session buildAgentConfig：未绑定正常，显式绑定报错 ErrOntologyUnavailable
	sessSvc := &sessionService{
		cfg:               &config.Config{Agent: &config.AgentConfig{}},
		ontologyDBService: dbSvc,
	}
	baseAgent := &types.CustomAgent{
		ID:       types.BuiltinDataOntologyID,
		TenantID: 1,
		Config: types.CustomAgentConfig{
			KBSelectionMode:     "none",
			WebSearchProviderID: "ws-default",
		},
	}
	okCfg, err := sessSvc.buildAgentConfig(ctx, &types.QARequest{
		Session:     &types.Session{ID: "sess-lite-empty", TenantID: 1},
		Query:       "你好",
		CustomAgent: baseAgent,
	}, &types.Tenant{ID: 1}, 1)
	require.NoError(t, err)
	require.Empty(t, okCfg.OntologyDatabaseIDs)

	_, err = sessSvc.buildAgentConfig(ctx, &types.QARequest{
		Session:             &types.Session{ID: "sess-lite-bound", TenantID: 1},
		Query:               "查订单",
		OntologyDatabaseIDs: []string{"db-1"},
		CustomAgent:         baseAgent,
	}, &types.Tenant{ID: 1}, 1)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	// AgentService 在真实 SQLite Lite 依赖下不报错不 panic，并自动剥离问数工具
	agentSvc := &agentService{db: sqliteDB}
	agentSvc.SetOntologyDependencies(dbSvc, catalogRepo, vecStore)
	require.False(t, agentSvc.ontologyAvailable())

	chatModel := &fakeAgentChatModel{}
	runCtx := context.WithValue(ctx, types.TenantIDContextKey, uint64(1))
	engine, err := agentSvc.CreateAgentEngine(runCtx, &types.AgentConfig{
		MaxIterations: 3,
		AllowedTools: []string{
			tools.ToolThinking,
			tools.ToolOntologyRetrieve,
			tools.ToolOntologyRunSQL,
			tools.ToolOntologySubmit,
		},
		OntologyDatabaseIDs: []string{"db-1"},
	}, chatModel, nil, nil, "sess-lite-engine", "msg-1")
	require.NoError(t, err)
	_, err = engine.Execute(runCtx, "sess-lite-engine", "msg-1", "你好", nil)
	require.NoError(t, err)
	require.True(t, toolOffered(chatModel.lastToolNames, tools.ToolThinking))
	require.False(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologyRetrieve))
	require.False(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologyRunSQL))
	require.False(t, toolOffered(chatModel.lastToolNames, tools.ToolOntologySubmit))
	require.False(t, errors.Is(err, types.ErrOntologyUnavailable))
}

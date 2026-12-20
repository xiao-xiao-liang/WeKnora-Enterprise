package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

// --- Memory mocks for OntologyDatabaseService unit tests ---

type stubOntologyDBRepo struct {
	mu        sync.Mutex
	available bool
	items     map[string]*types.OntologyDatabase
}

func newStubOntologyDBRepo(available bool) *stubOntologyDBRepo {
	return &stubOntologyDBRepo{
		available: available,
		items:     make(map[string]*types.OntologyDatabase),
	}
}

func (r *stubOntologyDBRepo) IsAvailable() bool { return r.available }

func (r *stubOntologyDBRepo) Create(_ context.Context, db *types.OntologyDatabase) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.items {
		if existing.TenantID == db.TenantID && existing.Name == db.Name {
			return types.ErrOntologyDatabaseConflict
		}
	}
	copyItem := *db
	r.items[db.ID] = &copyItem
	return nil
}

func (r *stubOntologyDBRepo) GetByID(_ context.Context, tenantID uint64, id string) (*types.OntologyDatabase, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.items[id]
	if !ok || item.TenantID != tenantID {
		return nil, types.ErrOntologyDatabaseNotFound
	}
	copyItem := *item
	return &copyItem, nil
}

func (r *stubOntologyDBRepo) GetByName(_ context.Context, tenantID uint64, name string) (*types.OntologyDatabase, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, item := range r.items {
		if item.TenantID == tenantID && item.Name == name {
			copyItem := *item
			return &copyItem, nil
		}
	}
	return nil, types.ErrOntologyDatabaseNotFound
}

func (r *stubOntologyDBRepo) List(_ context.Context, tenantID uint64) ([]*types.OntologyDatabase, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*types.OntologyDatabase, 0)
	for _, item := range r.items {
		if item.TenantID == tenantID {
			copyItem := *item
			out = append(out, &copyItem)
		}
	}
	return out, nil
}

func (r *stubOntologyDBRepo) Update(_ context.Context, db *types.OntologyDatabase) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.items[db.ID]
	if !ok || existing.TenantID != db.TenantID {
		return types.ErrOntologyDatabaseNotFound
	}
	for id, other := range r.items {
		if id != db.ID && other.TenantID == db.TenantID && other.Name == db.Name {
			return types.ErrOntologyDatabaseConflict
		}
	}
	copyItem := *db
	r.items[db.ID] = &copyItem
	return nil
}

func (r *stubOntologyDBRepo) UpdateCompileStatus(_ context.Context, tenantID uint64, id, status string, lastCompiledAt *time.Time) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.items[id]
	if !ok || existing.TenantID != tenantID {
		return types.ErrOntologyDatabaseNotFound
	}
	existing.CompileStatus = status
	existing.LastCompiledAt = lastCompiledAt
	return nil
}

func (r *stubOntologyDBRepo) ListScheduledDatabases(_ context.Context) ([]*types.OntologyDatabase, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*types.OntologyDatabase, 0)
	for _, item := range r.items {
		if item.SyncEnabled && item.SyncCron != "" {
			copyItem := *item
			out = append(out, &copyItem)
		}
	}
	return out, nil
}

func (r *stubOntologyDBRepo) UpdateScheduleState(_ context.Context, tenantID uint64, id string, nextSyncAt *time.Time, lastScheduledAt *time.Time, lastErr string) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.items[id]
	if !ok || existing.TenantID != tenantID {
		return types.ErrOntologyDatabaseNotFound
	}
	existing.LastScheduleError = lastErr
	if nextSyncAt != nil {
		cp := nextSyncAt.UTC()
		existing.NextSyncAt = &cp
	}
	if lastScheduledAt != nil {
		cp := lastScheduledAt.UTC()
		existing.LastScheduledCompileAt = &cp
	}
	return nil
}

func (r *stubOntologyDBRepo) Delete(_ context.Context, tenantID uint64, id string) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.items[id]
	if !ok || existing.TenantID != tenantID {
		return types.ErrOntologyDatabaseNotFound
	}
	delete(r.items, id)
	return nil
}

type stubOntologyModelRepo struct {
	models map[string]*types.Model
}

func (r *stubOntologyModelRepo) Create(context.Context, *types.Model) error { return nil }
func (r *stubOntologyModelRepo) GetByID(_ context.Context, tenantID uint64, id string) (*types.Model, error) {
	m, ok := r.models[id]
	if !ok || (m.TenantID != tenantID && !m.IsBuiltin) {
		return nil, nil
	}
	return m, nil
}
func (r *stubOntologyModelRepo) List(context.Context, uint64, types.ModelType, types.ModelSource) ([]*types.Model, error) {
	return nil, nil
}
func (r *stubOntologyModelRepo) Update(context.Context, *types.Model) error             { return nil }
func (r *stubOntologyModelRepo) Delete(context.Context, uint64, string) error           { return nil }
func (r *stubOntologyModelRepo) ClearDefaultByType(context.Context, uint, types.ModelType, string) error {
	return nil
}

type stubOntologyConnector struct {
	dialect string
	pingErr error
	schemas []string
	closed  bool
}

func (c *stubOntologyConnector) Dialect() string { return c.dialect }
func (c *stubOntologyConnector) Close() error {
	c.closed = true
	return nil
}
func (c *stubOntologyConnector) Ping(context.Context) error { return c.pingErr }
func (c *stubOntologyConnector) ListSchemas(context.Context) ([]string, error) {
	return c.schemas, nil
}
func (c *stubOntologyConnector) ExtractCatalog(context.Context, []string) (*connector.CatalogSnapshot, error) {
	return nil, nil
}
func (c *stubOntologyConnector) SampleTable(context.Context, string, string, []string, int) (*connector.QueryResult, error) {
	return nil, nil
}
func (c *stubOntologyConnector) ProbeDistinctValues(context.Context, string, string, string, int, bool) ([]any, error) {
	return nil, nil
}
func (c *stubOntologyConnector) CountNonNullBatch(context.Context, string, string, []string) (map[string]int64, error) {
	return nil, nil
}
func (c *stubOntologyConnector) VerifyJoin(context.Context, string, string, string, string, string, string) (bool, error) {
	return false, nil
}
func (c *stubOntologyConnector) ExecuteReadOnly(context.Context, string, time.Duration, int) (*connector.QueryResult, error) {
	return nil, nil
}

func setTestAESKey(t *testing.T, val string) {
	t.Helper()
	orig, had := os.LookupEnv("SYSTEM_AES_KEY")
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("SYSTEM_AES_KEY", orig)
		} else {
			_ = os.Unsetenv("SYSTEM_AES_KEY")
		}
	})
	if val == "" {
		_ = os.Unsetenv("SYSTEM_AES_KEY")
	} else {
		_ = os.Setenv("SYSTEM_AES_KEY", val)
	}
}

func TestOntologyDatabaseService_CreateAndSecretProtection(t *testing.T) {
	ctx := context.Background()
	repo := newStubOntologyDBRepo(true)
	modelRepo := &stubOntologyModelRepo{
		models: map[string]*types.Model{
			"chat-1":      {ID: "chat-1", TenantID: 10, Type: types.ModelTypeKnowledgeQA},
			"fast-chat-1": {ID: "fast-chat-1", TenantID: 10, Type: types.ModelTypeKnowledgeQA},
			"emb-1":       {ID: "emb-1", TenantID: 10, Type: types.ModelTypeEmbedding},
			"rerank-1":    {ID: "rerank-1", TenantID: 10, Type: types.ModelTypeRerank},
		},
	}
	svc := newOntologyDatabaseServiceWithFactory(repo, modelRepo, nil)

	t.Run("rejects saving plaintext password when SYSTEM_AES_KEY is absent", func(t *testing.T) {
		setTestAESKey(t, "")
		_, err := svc.CreateDatabase(ctx, 10, &interfaces.OntologyDatabaseCreateInput{
			Name:         "prod-pg",
			Dialect:      "postgres",
			Host:         "db.example.com",
			DatabaseName: "analytics",
			Username:     "ro",
			Password:     "super-secret",
		})
		require.ErrorIs(t, err, types.ErrOntologyEncryptionUnavailable)
		require.Empty(t, repo.items)
	})

	t.Run("encrypts password and never leaks plaintext or ciphertext in DTO", func(t *testing.T) {
		setTestAESKey(t, "0123456789abcdef0123456789abcdef")
		dto, err := svc.CreateDatabase(ctx, 10, &interfaces.OntologyDatabaseCreateInput{
			Name:             "prod-pg",
			Dialect:          "postgres",
			Host:             "db.example.com",
			DatabaseName:     "analytics",
			Username:         "ro",
			Password:         "super-secret",
			SchemaWhitelist:  []string{" public ", "sales", "PUBLIC"},
			ChatModelID:      "chat-1",
			FastChatModelID:  "fast-chat-1",
			EmbeddingModelID: "emb-1",
			RerankModelID:    "rerank-1",
		})
		require.NoError(t, err)
		require.Equal(t, 5432, dto.Port)
		require.True(t, dto.HasPassword)
		require.Equal(t, []string{"public", "sales"}, dto.SchemaWhitelist)
		require.Equal(t, "fast-chat-1", dto.FastChatModelID)
		require.Equal(t, "rerank-1", dto.RerankModelID)

		stored := repo.items[dto.ID]
		require.NotNil(t, stored)
		require.Equal(t, "fast-chat-1", stored.FastChatModelID)
		require.Equal(t, "rerank-1", stored.RerankModelID)
		require.Contains(t, stored.ConnectionCiphertext, utils.EncPrefix)
		require.NotContains(t, stored.ConnectionCiphertext, "super-secret")

		rawJSON, err := json.Marshal(dto)
		require.NoError(t, err)
		require.NotContains(t, string(rawJSON), "super-secret")
		require.NotContains(t, string(rawJSON), stored.ConnectionCiphertext)
		require.NotContains(t, string(rawJSON), "connection_ciphertext")
	})
}

func TestOntologyDatabaseService_UpdatePreservesPassword(t *testing.T) {
	ctx := context.Background()
	setTestAESKey(t, "0123456789abcdef0123456789abcdef")

	repo := newStubOntologyDBRepo(true)
	var seenCfg connector.ConnectionConfig
	svc := newOntologyDatabaseServiceWithFactory(repo, nil, func(_ context.Context, dialect string, cfg connector.ConnectionConfig) (connector.Connector, error) {
		seenCfg = cfg
		return &stubOntologyConnector{dialect: dialect, schemas: []string{"public"}}, nil
	})

	created, err := svc.CreateDatabase(ctx, 10, &interfaces.OntologyDatabaseCreateInput{
		Name:         "mysql-orders",
		Dialect:      "mysql",
		Host:         "mysql.example.com",
		DatabaseName: "orders",
		Username:     "ro",
		Password:     "initial-pass",
	})
	require.NoError(t, err)
	require.Equal(t, 3306, created.Port)
	origCipher := repo.items[created.ID].ConnectionCiphertext

	// 空密码/nil 更新应保留原密文
	emptyPass := ""
	newDesc := "updated description"
	updated, err := svc.UpdateDatabase(ctx, 10, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		Password:    &emptyPass,
		Description: &newDesc,
	})
	require.NoError(t, err)
	require.True(t, updated.HasPassword)
	require.Equal(t, newDesc, updated.Description)
	require.Equal(t, origCipher, repo.items[created.ID].ConnectionCiphertext)

	// 验证原密码仍可正常解密并传给连接器
	res, err := svc.TestSavedConnection(ctx, 10, created.ID)
	require.NoError(t, err)
	require.True(t, res.OK)
	require.Equal(t, "initial-pass", seenCfg.Password)

	// 传入新密码时轮换密文
	newPass := "rotated-pass"
	_, err = svc.UpdateDatabase(ctx, 10, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		Password: &newPass,
	})
	require.NoError(t, err)
	require.NotEqual(t, origCipher, repo.items[created.ID].ConnectionCiphertext)

	_, err = svc.TestSavedConnection(ctx, 10, created.ID)
	require.NoError(t, err)
	require.Equal(t, "rotated-pass", seenCfg.Password)
}

func TestOntologyDatabaseService_TenantIsolationAndModelValidation(t *testing.T) {
	ctx := context.Background()
	setTestAESKey(t, "0123456789abcdef0123456789abcdef")

	repo := newStubOntologyDBRepo(true)
	modelRepo := &stubOntologyModelRepo{
		models: map[string]*types.Model{
			"chat-t1":             {ID: "chat-t1", TenantID: 1, Type: types.ModelTypeKnowledgeQA},
			"fast-chat-t1":        {ID: "fast-chat-t1", TenantID: 1, Type: types.ModelTypeKnowledgeQA},
			"fast-chat-t2":        {ID: "fast-chat-t2", TenantID: 2, Type: types.ModelTypeKnowledgeQA},
			"emb-t2":              {ID: "emb-t2", TenantID: 2, Type: types.ModelTypeEmbedding},
			"rerank-t1":           {ID: "rerank-t1", TenantID: 1, Type: types.ModelTypeRerank},
			"rerank-t2":           {ID: "rerank-t2", TenantID: 2, Type: types.ModelTypeRerank},
			"wrong-type":          {ID: "wrong-type", TenantID: 1, Type: types.ModelTypeEmbedding},
			"builtin-chat-t1":     {ID: "builtin-chat-t1", TenantID: 1, Type: types.ModelTypeKnowledgeQA, IsBuiltin: true},
			"builtin-chat-t2":     {ID: "builtin-chat-t2", TenantID: 2, Type: types.ModelTypeKnowledgeQA, IsBuiltin: true},
			"builtin-fast-t2":     {ID: "builtin-fast-t2", TenantID: 2, Type: types.ModelTypeKnowledgeQA, IsBuiltin: true},
			"builtin-emb-t2":      {ID: "builtin-emb-t2", TenantID: 2, Type: types.ModelTypeEmbedding, IsBuiltin: true},
			"builtin-rerank-t2":   {ID: "builtin-rerank-t2", TenantID: 2, Type: types.ModelTypeRerank, IsBuiltin: true},
		},
	}
	svc := newOntologyDatabaseServiceWithFactory(repo, modelRepo, nil)

	// 绑定其他租户模型被拦截
	_, err := svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{
		Name:             "bad-model-tenant",
		Dialect:          "postgres",
		Host:             "db.example.com",
		DatabaseName:     "db1",
		Username:         "ro",
		EmbeddingModelID: "emb-t2",
	})
	require.Error(t, err)

	_, err = svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{
		Name:            "bad-fast-chat-tenant",
		Dialect:         "postgres",
		Host:            "db.example.com",
		DatabaseName:    "db1",
		Username:        "ro",
		FastChatModelID: "fast-chat-t2",
	})
	require.Error(t, err)

	_, err = svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{
		Name:          "bad-rerank-tenant",
		Dialect:       "postgres",
		Host:          "db.example.com",
		DatabaseName:  "db1",
		Username:      "ro",
		RerankModelID: "rerank-t2",
	})
	require.Error(t, err)

	// 即使 modelRepo.GetByID 因 is_builtin = true 返回其他租户模型，仍须严格校验 model.TenantID == tenantID
	for _, builtinID := range []string{"builtin-chat-t2", "builtin-fast-t2", "builtin-emb-t2", "builtin-rerank-t2"} {
		m, getErr := modelRepo.GetByID(ctx, 1, builtinID)
		require.NoError(t, getErr)
		require.NotNil(t, m)
		require.True(t, m.IsBuiltin)
		require.Equal(t, uint64(2), m.TenantID)
	}

	_, err = svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{
		Name:         "bad-builtin-chat-tenant",
		Dialect:      "postgres",
		Host:         "db.example.com",
		DatabaseName: "db1",
		Username:     "ro",
		ChatModelID:  "builtin-chat-t2",
	})
	require.Error(t, err)

	_, err = svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{
		Name:            "bad-builtin-fast-tenant",
		Dialect:         "postgres",
		Host:            "db.example.com",
		DatabaseName:    "db1",
		Username:        "ro",
		FastChatModelID: "builtin-fast-t2",
	})
	require.Error(t, err)

	_, err = svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{
		Name:             "bad-builtin-emb-tenant",
		Dialect:          "postgres",
		Host:             "db.example.com",
		DatabaseName:     "db1",
		Username:         "ro",
		EmbeddingModelID: "builtin-emb-t2",
	})
	require.Error(t, err)

	_, err = svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{
		Name:          "bad-builtin-rerank-tenant",
		Dialect:       "postgres",
		Host:          "db.example.com",
		DatabaseName:  "db1",
		Username:      "ro",
		RerankModelID: "builtin-rerank-t2",
	})
	require.Error(t, err)

	// 本租户自身的 builtin 模型允许绑定
	sameTenantBuiltin, err := svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{
		Name:         "tenant1-builtin-db",
		Dialect:      "postgres",
		Host:         "db.example.com",
		DatabaseName: "db1",
		Username:     "ro",
		ChatModelID:  "builtin-chat-t1",
	})
	require.NoError(t, err)
	require.Equal(t, "builtin-chat-t1", sameTenantBuiltin.ChatModelID)

	// 绑定类型不匹配模型被拦截
	_, err = svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{
		Name:         "bad-model-type",
		Dialect:      "postgres",
		Host:         "db.example.com",
		DatabaseName: "db1",
		Username:     "ro",
		ChatModelID:  "wrong-type",
	})
	require.Error(t, err)

	_, err = svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{
		Name:            "bad-fast-chat-type",
		Dialect:         "postgres",
		Host:            "db.example.com",
		DatabaseName:    "db1",
		Username:        "ro",
		FastChatModelID: "rerank-t1",
	})
	require.Error(t, err)

	_, err = svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{
		Name:          "bad-rerank-type",
		Dialect:       "postgres",
		Host:          "db.example.com",
		DatabaseName:  "db1",
		Username:      "ro",
		RerankModelID: "chat-t1",
	})
	require.Error(t, err)

	created, err := svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{
		Name:            "tenant1-db",
		Dialect:         "postgres",
		Host:            "db.example.com",
		DatabaseName:    "db1",
		Username:        "ro",
		Password:        "secret-1",
		ChatModelID:     "chat-t1",
		FastChatModelID: "fast-chat-t1",
		RerankModelID:   "rerank-t1",
	})
	require.NoError(t, err)
	require.Equal(t, "fast-chat-t1", created.FastChatModelID)
	require.Equal(t, "rerank-t1", created.RerankModelID)

	// UpdateDatabase 校验跨租户与类型不匹配模型，并支持 nil 保留与空字符串清空
	badFast := "fast-chat-t2"
	_, err = svc.UpdateDatabase(ctx, 1, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		FastChatModelID: &badFast,
	})
	require.Error(t, err)

	badBuiltinChat := "builtin-chat-t2"
	_, err = svc.UpdateDatabase(ctx, 1, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		ChatModelID: &badBuiltinChat,
	})
	require.Error(t, err)

	badBuiltinFast := "builtin-fast-t2"
	_, err = svc.UpdateDatabase(ctx, 1, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		FastChatModelID: &badBuiltinFast,
	})
	require.Error(t, err)

	badBuiltinEmb := "builtin-emb-t2"
	_, err = svc.UpdateDatabase(ctx, 1, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		EmbeddingModelID: &badBuiltinEmb,
	})
	require.Error(t, err)

	badBuiltinRerank := "builtin-rerank-t2"
	_, err = svc.UpdateDatabase(ctx, 1, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		RerankModelID: &badBuiltinRerank,
	})
	require.Error(t, err)

	badRerank := "wrong-type"
	_, err = svc.UpdateDatabase(ctx, 1, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		RerankModelID: &badRerank,
	})
	require.Error(t, err)

	newDesc := "preserved models"
	preserved, err := svc.UpdateDatabase(ctx, 1, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		Description: &newDesc,
	})
	require.NoError(t, err)
	require.Equal(t, "fast-chat-t1", preserved.FastChatModelID)
	require.Equal(t, "rerank-t1", preserved.RerankModelID)

	emptyStr := ""
	cleared, err := svc.UpdateDatabase(ctx, 1, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		FastChatModelID: &emptyStr,
		RerankModelID:   &emptyStr,
	})
	require.NoError(t, err)
	require.Equal(t, "", cleared.FastChatModelID)
	require.Equal(t, "", cleared.RerankModelID)

	// 跨租户 Get/Update/Delete 均返回 ErrOntologyDatabaseNotFound
	_, err = svc.GetDatabase(ctx, 2, created.ID)
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
	_, err = svc.UpdateDatabase(ctx, 2, created.ID, &interfaces.OntologyDatabaseUpdateInput{})
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
	require.ErrorIs(t, svc.DeleteDatabase(ctx, 2, created.ID), types.ErrOntologyDatabaseNotFound)

	// 密文绑定校验：即使密文被复制到另一条记录，因 tenant/db ID 不匹配仍拒绝解封
	otherCipher, err := sealOntologyPassword(999, "other-id", "stolen")
	require.NoError(t, err)
	repo.items[created.ID].ConnectionCiphertext = otherCipher
	_, err = svc.OpenConnector(ctx, 1, created.ID)
	require.ErrorIs(t, err, types.ErrOntologyEncryptionUnavailable)
}

func TestOntologyDatabaseService_TestConnectionAndListRemoteSchemas(t *testing.T) {
	ctx := context.Background()
	setTestAESKey(t, "0123456789abcdef0123456789abcdef")

	repo := newStubOntologyDBRepo(true)
	var lastConn *stubOntologyConnector
	svc := newOntologyDatabaseServiceWithFactory(repo, nil, func(_ context.Context, dialect string, cfg connector.ConnectionConfig) (connector.Connector, error) {
		if cfg.Host == "unreachable.example.com" {
			return &stubOntologyConnector{dialect: dialect, pingErr: errors.New("connection refused")}, nil
		}
		lastConn = &stubOntologyConnector{dialect: dialect, schemas: []string{"public", "sales"}}
		return lastConn, nil
	})

	okRes, err := svc.TestConnection(ctx, &interfaces.OntologyConnectionTestInput{
		Dialect:      "postgres",
		Host:         "db.example.com",
		DatabaseName: "analytics",
		Username:     "ro",
		Password:     "pw",
	})
	require.NoError(t, err)
	require.True(t, okRes.OK)
	require.Equal(t, []string{"public", "sales"}, okRes.Schemas)
	require.True(t, lastConn.closed)

	failRes, err := svc.TestConnection(ctx, &interfaces.OntologyConnectionTestInput{
		Dialect:      "postgres",
		Host:         "unreachable.example.com",
		DatabaseName: "analytics",
		Username:     "ro",
	})
	require.NoError(t, err)
	require.False(t, failRes.OK)
	require.Contains(t, failRes.Message, "connection refused")

	created, err := svc.CreateDatabase(ctx, 10, &interfaces.OntologyDatabaseCreateInput{
		Name:         "saved-pg",
		Dialect:      "postgres",
		Host:         "db.example.com",
		DatabaseName: "analytics",
		Username:     "ro",
		Password:     "pw",
	})
	require.NoError(t, err)

	schemas, err := svc.ListRemoteSchemas(ctx, 10, created.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"public", "sales"}, schemas)
}

func TestOntologyDatabaseService_LiteDegradation(t *testing.T) {
	ctx := context.Background()
	repo := newStubOntologyDBRepo(false)
	svc := NewOntologyDatabaseService(repo, nil)
	require.False(t, svc.IsAvailable())

	_, err := svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{Name: "x"})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = svc.GetDatabase(ctx, 1, "id")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = svc.ListDatabases(ctx, 1)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = svc.UpdateDatabase(ctx, 1, "id", &interfaces.OntologyDatabaseUpdateInput{})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	require.ErrorIs(t, svc.DeleteDatabase(ctx, 1, "id"), types.ErrOntologyUnavailable)
	_, err = svc.TestConnection(ctx, &interfaces.OntologyConnectionTestInput{})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = svc.TestSavedConnection(ctx, 1, "id")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = svc.ListRemoteSchemas(ctx, 1, "id")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = svc.OpenConnector(ctx, 1, "id")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
}

func TestOntologyDatabaseService_ScheduleValidationAndUpdates(t *testing.T) {
	ctx := context.Background()
	setTestAESKey(t, "0123456789abcdef0123456789abcdef")

	repo := newStubOntologyDBRepo(true)
	svc := newOntologyDatabaseServiceWithFactory(repo, nil, nil)

	// 1. 启用调度但 cron 为空/高频/非法时区均返回 400
	for _, tc := range []struct {
		name string
		cron string
		tz   string
	}{
		{name: "empty cron", cron: "", tz: "UTC"},
		{name: "high frequency cron", cron: "*/5 * * * *", tz: "UTC"},
		{name: "relative every cron", cron: "@every 15m", tz: "UTC"},
		{name: "local timezone rejected", cron: "0 2 * * *", tz: "Local"},
		{name: "invalid timezone", cron: "0 2 * * *", tz: "Invalid/Zone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.CreateDatabase(ctx, 10, &interfaces.OntologyDatabaseCreateInput{
				Name:         "bad-sched-" + tc.name,
				Dialect:      "postgres",
				Host:         "db.example.com",
				DatabaseName: "analytics",
				Username:     "ro",
				SyncEnabled:  true,
				SyncCron:     tc.cron,
				SyncTimezone: tc.tz,
			})
			require.Error(t, err)
			appErr, ok := apperrors.IsAppError(err)
			require.True(t, ok, "expected AppError, got %T: %v", err, err)
			require.Equal(t, 400, appErr.HTTPCode)
		})
	}

	// 2. 创建合法调度数据库应计算初始 next_sync_at 并默认 UTC
	created, err := svc.CreateDatabase(ctx, 10, &interfaces.OntologyDatabaseCreateInput{
		Name:         "scheduled-pg",
		Dialect:      "postgres",
		Host:         "db.example.com",
		DatabaseName: "analytics",
		Username:     "ro",
		SyncEnabled:  true,
		SyncCron:     "0 2 * * *",
	})
	require.NoError(t, err)
	require.True(t, created.SyncEnabled)
	require.Equal(t, "0 2 * * *", created.SyncCron)
	require.Equal(t, "UTC", created.SyncTimezone)
	require.NotNil(t, created.NextSyncAt)

	// 模拟运行产生错误后仅更新描述：必须保留既有调度状态与错误记录
	repo.items[created.ID].LastScheduleError = "previous transient error"
	newDesc := "desc only update"
	preserved, err := svc.UpdateDatabase(ctx, 10, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		Description: &newDesc,
	})
	require.NoError(t, err)
	require.True(t, preserved.SyncEnabled)
	require.Equal(t, "0 2 * * *", preserved.SyncCron)
	require.Equal(t, created.NextSyncAt, preserved.NextSyncAt)
	require.Equal(t, "previous transient error", preserved.LastScheduleError)

	// 3. 更新为跨时区合法 Cron：重新计算 next_sync_at 并清空 last_schedule_error
	newCron := "@hourly"
	newTZ := "Asia/Shanghai"
	updated, err := svc.UpdateDatabase(ctx, 10, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		SyncCron:     &newCron,
		SyncTimezone: &newTZ,
	})
	require.NoError(t, err)
	require.Equal(t, "@hourly", updated.SyncCron)
	require.Equal(t, "Asia/Shanghai", updated.SyncTimezone)
	require.NotNil(t, updated.NextSyncAt)
	require.Equal(t, "", updated.LastScheduleError)

	// 4. 更新传入非法 Cron 返回 400
	badCron := "* * * * *"
	_, err = svc.UpdateDatabase(ctx, 10, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		SyncCron: &badCron,
	})
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	require.Equal(t, 400, appErr.HTTPCode)

	// 5. 关闭调度应清空 next_sync_at
	disabled := false
	turnedOff, err := svc.UpdateDatabase(ctx, 10, created.ID, &interfaces.OntologyDatabaseUpdateInput{
		SyncEnabled: &disabled,
	})
	require.NoError(t, err)
	require.False(t, turnedOff.SyncEnabled)
	require.Nil(t, turnedOff.NextSyncAt)
}

type dbSvcStubScheduler struct {
	mu       sync.Mutex
	upserted []*types.OntologyDatabase
	removed  []string
}

func (s *dbSvcStubScheduler) IsAvailable() bool               { return true }
func (s *dbSvcStubScheduler) Start(context.Context) error     { return nil }
func (s *dbSvcStubScheduler) Stop()                           {}
func (s *dbSvcStubScheduler) StopWithin(time.Duration)        {}
func (s *dbSvcStubScheduler) EntryCount() int                 { return 0 }
func (s *dbSvcStubScheduler) UpsertSchedule(db *types.OntologyDatabase) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *db
	s.upserted = append(s.upserted, &cp)
	return nil
}
func (s *dbSvcStubScheduler) RemoveSchedule(databaseID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removed = append(s.removed, databaseID)
}

func TestOntologyDatabaseService_UpdateDatabaseScheduleAndHooks(t *testing.T) {
	ctx := context.Background()
	setTestAESKey(t, "0123456789abcdef0123456789abcdef")

	repo := newStubOntologyDBRepo(true)
	svc := newOntologyDatabaseServiceWithFactory(repo, nil, nil)
	sched := &dbSvcStubScheduler{}
	svc.SetSyncScheduler(sched)

	// 创建启用调度的库应触发 UpsertSchedule
	created, err := svc.CreateDatabase(ctx, 10, &interfaces.OntologyDatabaseCreateInput{
		Name:         "hook-pg",
		Dialect:      "postgres",
		Host:         "db.example.com",
		DatabaseName: "analytics",
		Username:     "ro",
		SyncEnabled:  true,
		SyncCron:     "@hourly",
		SyncTimezone: "Asia/Shanghai",
	})
	require.NoError(t, err)
	require.Len(t, sched.upserted, 1)
	require.Equal(t, created.ID, sched.upserted[0].ID)

	// 独立 UpdateDatabaseSchedule 切换配置并清空错误
	repo.items[created.ID].LastScheduleError = "stale error"
	dto, err := svc.UpdateDatabaseSchedule(ctx, 10, created.ID, &interfaces.OntologyScheduleUpdateInput{
		SyncEnabled:  true,
		SyncCron:     "0 3 * * *",
		SyncTimezone: "UTC",
	})
	require.NoError(t, err)
	require.Equal(t, "0 3 * * *", dto.SyncCron)
	require.Equal(t, "UTC", dto.SyncTimezone)
	require.Equal(t, "", dto.LastScheduleError)
	require.NotNil(t, dto.NextSyncAt)
	require.Len(t, sched.upserted, 2)

	// 非法 Cron 返回 400 且不触发热更新
	_, err = svc.UpdateDatabaseSchedule(ctx, 10, created.ID, &interfaces.OntologyScheduleUpdateInput{
		SyncEnabled:  true,
		SyncCron:     "*/5 * * * *",
		SyncTimezone: "UTC",
	})
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	require.Equal(t, 400, appErr.HTTPCode)
	require.Len(t, sched.upserted, 2)

	// 跨租户更新返回 404 ErrOntologyDatabaseNotFound
	_, err = svc.UpdateDatabaseSchedule(ctx, 99, created.ID, &interfaces.OntologyScheduleUpdateInput{
		SyncEnabled: false,
	})
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)

	// 关闭调度并触发热更新
	disabledDTO, err := svc.UpdateDatabaseSchedule(ctx, 10, created.ID, &interfaces.OntologyScheduleUpdateInput{
		SyncEnabled: false,
		SyncCron:    "0 3 * * *",
	})
	require.NoError(t, err)
	require.False(t, disabledDTO.SyncEnabled)
	require.Nil(t, disabledDTO.NextSyncAt)
	require.Len(t, sched.upserted, 3)

	// 删除库应触发 RemoveSchedule
	require.NoError(t, svc.DeleteDatabase(ctx, 10, created.ID))
	require.Equal(t, []string{created.ID}, sched.removed)

	// Lite 模式返回 ErrOntologyUnavailable
	liteSvc := NewOntologyDatabaseService(newStubOntologyDBRepo(false), nil)
	_, err = liteSvc.UpdateDatabaseSchedule(ctx, 10, "db-1", &interfaces.OntologyScheduleUpdateInput{SyncEnabled: false})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
}

package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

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
			"chat-1": {ID: "chat-1", TenantID: 10, Type: types.ModelTypeKnowledgeQA},
			"emb-1":  {ID: "emb-1", TenantID: 10, Type: types.ModelTypeEmbedding},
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
			EmbeddingModelID: "emb-1",
		})
		require.NoError(t, err)
		require.Equal(t, 5432, dto.Port)
		require.True(t, dto.HasPassword)
		require.Equal(t, []string{"public", "sales"}, dto.SchemaWhitelist)

		stored := repo.items[dto.ID]
		require.NotNil(t, stored)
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
			"chat-t1":    {ID: "chat-t1", TenantID: 1, Type: types.ModelTypeKnowledgeQA},
			"emb-t2":     {ID: "emb-t2", TenantID: 2, Type: types.ModelTypeEmbedding},
			"wrong-type": {ID: "wrong-type", TenantID: 1, Type: types.ModelTypeEmbedding},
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

	created, err := svc.CreateDatabase(ctx, 1, &interfaces.OntologyDatabaseCreateInput{
		Name:         "tenant1-db",
		Dialect:      "postgres",
		Host:         "db.example.com",
		DatabaseName: "db1",
		Username:     "ro",
		Password:     "secret-1",
		ChatModelID:  "chat-t1",
	})
	require.NoError(t, err)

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

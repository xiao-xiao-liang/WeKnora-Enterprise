package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type stubOntologyMiningRepo struct {
	mu           sync.Mutex
	available    bool
	runs         map[string]*types.OntologyQueryHistoryRun
	candidates   map[string]*types.OntologyMiningCandidate
	acceptedFKs  []*types.OntologySemanticFK
	acceptedAttr []*types.OntologySQLAttribute
	acceptErr    error
	semanticRepo *stubServiceSemanticRepo
	nowFn        func() time.Time
}

func (r *stubOntologyMiningRepo) now() time.Time {
	if r.nowFn != nil {
		return r.nowFn().UTC()
	}
	return time.Now().UTC()
}

func newStubOntologyMiningRepo(available bool) *stubOntologyMiningRepo {
	return &stubOntologyMiningRepo{
		available:  available,
		runs:       make(map[string]*types.OntologyQueryHistoryRun),
		candidates: make(map[string]*types.OntologyMiningCandidate),
	}
}

func (r *stubOntologyMiningRepo) IsAvailable() bool { return r.available }

func (r *stubOntologyMiningRepo) CreateRun(_ context.Context, run *types.OntologyQueryHistoryRun) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *run
	r.runs[run.ID] = &cp
	return nil
}

func (r *stubOntologyMiningRepo) GetRunByID(_ context.Context, tenantID uint64, databaseID, runID string) (*types.OntologyQueryHistoryRun, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	run := r.runs[runID]
	if run == nil || run.TenantID != tenantID || run.DatabaseID != databaseID {
		return nil, types.ErrOntologyMiningRunNotFound
	}
	cp := *run
	return &cp, nil
}

func (r *stubOntologyMiningRepo) UpdateRun(_ context.Context, run *types.OntologyQueryHistoryRun) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	existing := r.runs[run.ID]
	if existing == nil || existing.TenantID != run.TenantID || existing.DatabaseID != run.DatabaseID {
		return types.ErrOntologyMiningRunNotFound
	}
	cp := *run
	r.runs[run.ID] = &cp
	return nil
}

func (r *stubOntologyMiningRepo) ListRuns(_ context.Context, tenantID uint64, databaseID string, _, _ int) ([]*types.OntologyQueryHistoryRun, int, error) {
	if !r.available {
		return nil, 0, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyQueryHistoryRun
	for _, run := range r.runs {
		if run.TenantID == tenantID && run.DatabaseID == databaseID {
			cp := *run
			out = append(out, &cp)
		}
	}
	return out, len(out), nil
}

func (r *stubOntologyMiningRepo) UpsertCandidate(_ context.Context, cand *types.OntologyMiningCandidate) error {
	if !r.available {
		return types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// 镜像数据库 ON CONFLICT DO UPDATE ... WHERE tenant_id = EXCLUDED.tenant_id AND status = 'pending'
	for _, existing := range r.candidates {
		if existing.DatabaseID == cand.DatabaseID && existing.CandidateType == cand.CandidateType && existing.Fingerprint == cand.Fingerprint {
			if existing.TenantID == cand.TenantID && existing.Status == types.OntologyMiningCandidateStatusPending {
				existing.RunID = cand.RunID
				existing.Payload = cand.Payload
				existing.Frequency = cand.Frequency
				existing.SampleSQLRedacted = cand.SampleSQLRedacted
				existing.UpdatedAt = cand.UpdatedAt
			}
			return nil
		}
	}
	cp := *cand
	r.candidates[cand.ID] = &cp
	return nil
}

func (r *stubOntologyMiningRepo) GetCandidateByID(_ context.Context, tenantID uint64, databaseID, candidateID string) (*types.OntologyMiningCandidate, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.candidates[candidateID]
	if c == nil || c.TenantID != tenantID || c.DatabaseID != databaseID {
		return nil, types.ErrOntologyMiningCandidateNotFound
	}
	cp := *c
	return &cp, nil
}

func (r *stubOntologyMiningRepo) ListCandidates(_ context.Context, tenantID uint64, databaseID, status, candidateType string, _, _ int) ([]*types.OntologyMiningCandidate, int, error) {
	if !r.available {
		return nil, 0, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*types.OntologyMiningCandidate
	for _, c := range r.candidates {
		if c.TenantID != tenantID || c.DatabaseID != databaseID {
			continue
		}
		if status != "" && status != "all" && c.Status != status {
			continue
		}
		if candidateType != "" && candidateType != "all" && c.CandidateType != candidateType {
			continue
		}
		cp := *c
		out = append(out, &cp)
	}
	return out, len(out), nil
}

func (r *stubOntologyMiningRepo) UpdateCandidateReview(
	_ context.Context,
	tenantID uint64,
	databaseID, candidateID, status, reviewedBy, rejectReason, acceptedObjectID string,
	reviewedAt time.Time,
) (*types.OntologyMiningCandidate, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.candidates[candidateID]
	if c == nil || c.TenantID != tenantID || c.DatabaseID != databaseID {
		return nil, types.ErrOntologyMiningCandidateNotFound
	}
	if c.Status != types.OntologyMiningCandidateStatusPending {
		return nil, types.ErrOntologyMiningCandidateAlreadyReviewed
	}
	c.Status = status
	c.ReviewedBy = reviewedBy
	c.ReviewedAt = &reviewedAt
	c.RejectReason = rejectReason
	c.AcceptedObjectID = acceptedObjectID
	c.UpdatedAt = reviewedAt
	cp := *c
	return &cp, nil
}

func (r *stubOntologyMiningRepo) AcceptCandidateAsSemanticFK(
	ctx context.Context,
	tenantID uint64,
	databaseID, candidateID, reviewedBy string,
	reviewedAt time.Time,
	fk *types.OntologySemanticFK,
	_, _ string,
) (*types.OntologyMiningCandidate, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.acceptErr != nil {
		return nil, r.acceptErr
	}
	c := r.candidates[candidateID]
	if c == nil || c.TenantID != tenantID || c.DatabaseID != databaseID {
		return nil, types.ErrOntologyMiningCandidateNotFound
	}
	if c.Status != types.OntologyMiningCandidateStatusPending {
		return nil, types.ErrOntologyMiningCandidateAlreadyReviewed
	}
	if r.semanticRepo != nil {
		if err := r.semanticRepo.CreateSemanticFK(ctx, fk); err != nil {
			return nil, err
		}
	}
	fkCopy := *fk
	r.acceptedFKs = append(r.acceptedFKs, &fkCopy)
	c.Status = types.OntologyMiningCandidateStatusAccepted
	c.ReviewedBy = reviewedBy
	c.ReviewedAt = &reviewedAt
	c.RejectReason = ""
	c.AcceptedObjectID = fk.ID
	c.UpdatedAt = reviewedAt
	cp := *c
	return &cp, nil
}

func (r *stubOntologyMiningRepo) AcceptCandidateAsSQLAttribute(
	ctx context.Context,
	tenantID uint64,
	databaseID, candidateID, reviewedBy string,
	reviewedAt time.Time,
	attr *types.OntologySQLAttribute,
) (*types.OntologyMiningCandidate, error) {
	if !r.available {
		return nil, types.ErrOntologyUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.acceptErr != nil {
		return nil, r.acceptErr
	}
	c := r.candidates[candidateID]
	if c == nil || c.TenantID != tenantID || c.DatabaseID != databaseID {
		return nil, types.ErrOntologyMiningCandidateNotFound
	}
	if c.Status != types.OntologyMiningCandidateStatusPending {
		return nil, types.ErrOntologyMiningCandidateAlreadyReviewed
	}
	if r.semanticRepo != nil {
		if err := r.semanticRepo.CreateSQLAttribute(ctx, attr); err != nil {
			return nil, err
		}
	}
	attrCopy := *attr
	r.acceptedAttr = append(r.acceptedAttr, &attrCopy)
	c.Status = types.OntologyMiningCandidateStatusAccepted
	c.ReviewedBy = reviewedBy
	c.ReviewedAt = &reviewedAt
	c.RejectReason = ""
	c.AcceptedObjectID = attr.ID
	c.UpdatedAt = reviewedAt
	cp := *c
	return &cp, nil
}

type miningStubConnector struct {
	entries    []connector.QueryHistoryEntry
	extractErr error
	verifyRes  bool
	verifyHook func()
}

func (c *miningStubConnector) Dialect() string                                  { return types.OntologyDialectMySQL }
func (c *miningStubConnector) Close() error                                     { return nil }
func (c *miningStubConnector) Ping(context.Context) error                       { return nil }
func (c *miningStubConnector) ListSchemas(context.Context) ([]string, error)    { return nil, nil }
func (c *miningStubConnector) ExtractCatalog(context.Context, []string) (*connector.CatalogSnapshot, error) {
	return nil, nil
}
func (c *miningStubConnector) SampleTable(context.Context, string, string, []string, int) (*connector.QueryResult, error) {
	return nil, nil
}
func (c *miningStubConnector) ProbeDistinctValues(context.Context, string, string, string, int, bool) ([]any, error) {
	return nil, nil
}
func (c *miningStubConnector) CountNonNullBatch(context.Context, string, string, []string) (map[string]int64, error) {
	return nil, nil
}
func (c *miningStubConnector) VerifyJoin(context.Context, string, string, string, string, string, string) (bool, error) {
	if c.verifyHook != nil {
		c.verifyHook()
	}
	return c.verifyRes, nil
}
func (c *miningStubConnector) ExecuteReadOnly(context.Context, string, time.Duration, int) (*connector.QueryResult, error) {
	return nil, nil
}
func (c *miningStubConnector) ExtractQueryHistory(context.Context, int) ([]connector.QueryHistoryEntry, error) {
	if c.extractErr != nil {
		return nil, c.extractErr
	}
	return c.entries, nil
}

type miningStubDBService struct {
	interfaces.OntologyDatabaseService
	conn    connector.Connector
	openErr error
}

func (s *miningStubDBService) OpenConnector(context.Context, uint64, string) (connector.Connector, error) {
	if s.openErr != nil {
		return nil, s.openErr
	}
	return s.conn, nil
}

type miningStubGovService struct {
	interfaces.OntologyGovernanceService
	lastValidateInput *interfaces.OntologySQLAttributeValidateInput
	validateResult    *interfaces.OntologySQLAttributeValidateResult
	validateErr       error
	syncCalls         atomic.Int32
	syncResult        bool
	syncWarning       string
}

func (g *miningStubGovService) ValidateSQLAttribute(_ context.Context, _ uint64, _ string, input *interfaces.OntologySQLAttributeValidateInput) (*interfaces.OntologySQLAttributeValidateResult, error) {
	g.lastValidateInput = input
	if g.validateErr != nil {
		return nil, g.validateErr
	}
	if g.validateResult != nil {
		return g.validateResult, nil
	}
	return &interfaces.OntologySQLAttributeValidateResult{Valid: true}, nil
}

func (g *miningStubGovService) SyncSQLAttributeEmbedding(_ context.Context, _ uint64, _ string, _ *types.OntologyTerm, _ *types.OntologySQLAttribute) (bool, string) {
	g.syncCalls.Add(1)
	return g.syncResult, g.syncWarning
}

func TestOntologyMiningService_LiteDegradation(t *testing.T) {
	ctx := context.Background()
	svc := NewOntologyMiningService(
		newStubOntologyDBRepo(false), nil,
		newStubOntologyCatalogRepo(false, nil),
		newStubServiceSemanticRepo(false, nil),
		newStubOntologyMiningRepo(false),
		nil, nil, nil,
	)
	require.False(t, svc.IsAvailable())

	_, err := svc.TriggerMining(ctx, 1, "db-1", &interfaces.OntologyMineHistoryInput{SourceType: types.OntologyMiningSourceUpload, Content: "SELECT 1"})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	require.ErrorIs(t, svc.Handle(ctx, asynq.NewTask(ontologyMineHistoryTaskType, []byte(`{}`))), types.ErrOntologyUnavailable)
	_, err = svc.ListRuns(ctx, 1, "db-1", nil)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = svc.ListCandidates(ctx, 1, "db-1", nil)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = svc.ReviewMiningCandidate(ctx, 1, "db-1", "c-1", &interfaces.OntologyMiningReviewInput{Action: "reject"})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
}

func seedMiningCatalog(t *testing.T, catalogRepo *stubOntologyCatalogRepo, semanticRepo *stubServiceSemanticRepo, tenantID uint64, dbID string) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, catalogRepo.UpsertSchema(ctx, &types.OntologySchema{ID: "sch-1", TenantID: tenantID, DatabaseID: dbID, Name: "sales"}))
	require.NoError(t, catalogRepo.UpsertTable(ctx, &types.OntologyTable{ID: "tbl-orders", TenantID: tenantID, DatabaseID: dbID, SchemaID: "sch-1", Name: "orders", PK: types.OntologyStringList{"id"}}))
	require.NoError(t, catalogRepo.UpsertTable(ctx, &types.OntologyTable{ID: "tbl-customers", TenantID: tenantID, DatabaseID: dbID, SchemaID: "sch-1", Name: "customers", PK: types.OntologyStringList{"id"}}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{ID: "c-ord-id", TenantID: tenantID, DatabaseID: dbID, TableID: "tbl-orders", Name: "id"}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{ID: "c-ord-cust", TenantID: tenantID, DatabaseID: dbID, TableID: "tbl-orders", Name: "customer_id"}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{ID: "c-ord-amt", TenantID: tenantID, DatabaseID: dbID, TableID: "tbl-orders", Name: "amount"}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{ID: "c-ord-ssn", TenantID: tenantID, DatabaseID: dbID, TableID: "tbl-orders", Name: "id_card_no", PIIType: types.OntologyPIITypeIDCard, PIIPolicy: types.OntologyPIIPolicyBlock}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{ID: "c-cust-id", TenantID: tenantID, DatabaseID: dbID, TableID: "tbl-customers", Name: "id"}))
	_, err := semanticRepo.UpsertTableTerm(ctx, "tbl-orders", &types.OntologyTerm{ID: "term-order", TenantID: tenantID, DatabaseID: dbID, Name: "order", GenerationStatus: types.OntologyTermStatusGenerated, Certified: true})
	require.NoError(t, err)
}

func TestOntologyMiningService_TriggerHandleAndNoResurrection(t *testing.T) {
	ctx := context.Background()
	setTestAESKey(t, "0123456789abcdef0123456789abcdef")
	dbRepo := newStubOntologyDBRepo(true)
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-1", TenantID: 42, Name: "shop", Dialect: types.OntologyDialectMySQL, DatabaseName: "sales",
	}))
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	semanticRepo := newStubServiceSemanticRepo(true, catalogRepo)
	miningRepo := newStubOntologyMiningRepo(true)
	seedMiningCatalog(t, catalogRepo, semanticRepo, 42, "db-1")
	enqueuer := &stubOntologyTaskEnqueuer{}
	conn := &miningStubConnector{
		verifyRes: true,
		entries: []connector.QueryHistoryEntry{
			{SQL: "SELECT SUM(o.amount) AS gmv, COUNT(DISTINCT o.id_card_no) AS bad FROM `orders` o JOIN `customers` c ON o.customer_id = c.id", Count: 11},
		},
	}
	svc := NewOntologyMiningService(dbRepo, &miningStubDBService{conn: conn}, catalogRepo, semanticRepo, miningRepo, &miningStubGovService{}, nil, enqueuer)

	// 跨租户与非法上传限制拦截
	_, err := svc.TriggerMining(ctx, 99, "db-1", &interfaces.OntologyMineHistoryInput{SourceType: types.OntologyMiningSourceUpload, Format: "sql", Content: "SELECT 1"})
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
	_, err = svc.TriggerMining(ctx, 42, "db-1", &interfaces.OntologyMineHistoryInput{SourceType: types.OntologyMiningSourceUpload, Format: "sql", Content: strings.Repeat("a", 2*1024*1024+1)})
	require.Error(t, err)

	// 1. upload 模式触发并执行
	run1, err := svc.TriggerMining(ctx, 42, "db-1", &interfaces.OntologyMineHistoryInput{
		SourceType: types.OntologyMiningSourceUpload,
		Format:     "json",
		Content:    `[{"sql":"SELECT SUM(o.amount) AS total_gmv FROM ` + "`orders`" + ` o JOIN ` + "`customers`" + ` c ON o.customer_id = c.id","count":5}]`,
	})
	require.NoError(t, err)
	require.Equal(t, types.OntologyMiningRunStatusPending, run1.Status)
	require.Len(t, enqueuer.tasks, 1)

	require.NoError(t, svc.Handle(ctx, enqueuer.tasks[0].task))
	storedRun1, err := miningRepo.GetRunByID(ctx, 42, "db-1", run1.ID)
	require.NoError(t, err)
	require.Equal(t, types.OntologyMiningRunStatusSucceeded, storedRun1.Status)
	require.Equal(t, 1, storedRun1.FKCandidates)
	require.Equal(t, 1, storedRun1.MetricCandidates)

	// 拒绝产出的外键候选，验证二次 db_stats 挖掘不会复活已拒绝候选。
	cands, err := svc.ListCandidates(ctx, 42, "db-1", &interfaces.OntologyMiningCandidatesQuery{})
	require.NoError(t, err)
	require.Len(t, cands.Items, 2)
	var fkCandID string
	for _, c := range cands.Items {
		if c.CandidateType == types.OntologyMiningCandidateTypeSemanticFK {
			fkCandID = c.ID
		}
	}
	require.NotEmpty(t, fkCandID)

	rejRes, err := svc.ReviewMiningCandidate(ctx, 42, "db-1", fkCandID, &interfaces.OntologyMiningReviewInput{
		Action:       "reject",
		ReviewedBy:   "admin-1",
		RejectReason: "false positive",
	})
	require.NoError(t, err)
	require.Equal(t, types.OntologyMiningCandidateStatusRejected, rejRes.Candidate.Status)

	// 2. db_stats 模式触发并执行（含 PII block 指标丢弃 & 已拒绝外键不复活）
	run2, err := svc.TriggerMining(ctx, 42, "db-1", &interfaces.OntologyMineHistoryInput{
		SourceType: types.OntologyMiningSourceDBStats,
		Limit:      100,
	})
	require.NoError(t, err)
	require.NoError(t, svc.Handle(ctx, enqueuer.tasks[1].task))
	storedRun2, err := miningRepo.GetRunByID(ctx, 42, "db-1", run2.ID)
	require.NoError(t, err)
	require.Equal(t, types.OntologyMiningRunStatusSucceeded, storedRun2.Status)
	require.Equal(t, 1, storedRun2.MetricCandidates) // PII block 指标被丢弃，仅剩 SUM(amount)

	afterFK, err := miningRepo.GetCandidateByID(ctx, 42, "db-1", fkCandID)
	require.NoError(t, err)
	require.Equal(t, types.OntologyMiningCandidateStatusRejected, afterFK.Status)
}

func TestOntologyMiningService_TriggerErrorsAndReviewAccept(t *testing.T) {
	ctx := context.Background()
	setTestAESKey(t, "0123456789abcdef0123456789abcdef")
	dbRepo := newStubOntologyDBRepo(true)
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-unsupported", TenantID: 42, Name: "duck", Dialect: types.OntologyDialectDuckDB,
	}))
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-1", TenantID: 42, Name: "shop", Dialect: types.OntologyDialectMySQL, DatabaseName: "sales",
		ConnectionCiphertext: "enc:v1:secret-cipher",
	}))
	miningRepo := newStubOntologyMiningRepo(true)
	govSvc := &miningStubGovService{syncResult: true}
	enqueuer := &stubOntologyTaskEnqueuer{}
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	semanticRepo := newStubServiceSemanticRepo(true, catalogRepo)
	seedMiningCatalog(t, catalogRepo, semanticRepo, 42, "db-1")
	miningRepo.semanticRepo = semanticRepo
	svc := NewOntologyMiningService(
		dbRepo, &miningStubDBService{conn: &miningStubConnector{extractErr: errors.New("insufficient privilege cipher=enc:v1:secret-cipher")}},
		catalogRepo,
		semanticRepo,
		miningRepo, govSvc, nil, enqueuer,
	)

	// 不支持方言返回 ErrOntologyQueryHistoryUnsupported。
	_, err := svc.TriggerMining(ctx, 42, "db-unsupported", &interfaces.OntologyMineHistoryInput{SourceType: types.OntologyMiningSourceDBStats})
	require.ErrorIs(t, err, types.ErrOntologyQueryHistoryUnsupported)

	// db_stats 抽取失败脱敏写入 failed。
	runFail, err := svc.TriggerMining(ctx, 42, "db-1", &interfaces.OntologyMineHistoryInput{SourceType: types.OntologyMiningSourceDBStats})
	require.NoError(t, err)
	err = svc.Handle(ctx, enqueuer.tasks[0].task)
	require.Error(t, err)
	storedFail, getErr := miningRepo.GetRunByID(ctx, 42, "db-1", runFail.ID)
	require.NoError(t, getErr)
	require.Equal(t, types.OntologyMiningRunStatusFailed, storedFail.Status)
	require.NotContains(t, storedFail.ErrorMessage, "secret-cipher")
	require.Contains(t, storedFail.ErrorMessage, "[REDACTED]")

	// 入队失败标记 run 为 failed。
	enqueuer.err = errors.New("queue down")
	_, err = svc.TriggerMining(ctx, 42, "db-1", &interfaces.OntologyMineHistoryInput{SourceType: types.OntologyMiningSourceUpload, Format: "sql", Content: "SELECT 1"})
	require.Error(t, err)

	// 审阅采纳 semantic_fk 与 sql_attribute（支持覆写与防重复审阅）。
	require.NoError(t, miningRepo.CreateRun(ctx, &types.OntologyQueryHistoryRun{
		ID: "run-ok", TenantID: 42, DatabaseID: "db-1", SourceType: types.OntologyMiningSourceUpload, Status: types.OntologyMiningRunStatusSucceeded,
	}))
	require.NoError(t, miningRepo.UpsertCandidate(ctx, &types.OntologyMiningCandidate{
		ID: "cand-fk", TenantID: 42, DatabaseID: "db-1", RunID: "run-ok",
		CandidateType: types.OntologyMiningCandidateTypeSemanticFK, Fingerprint: "fp-fk", Status: types.OntologyMiningCandidateStatusPending,
		Payload: types.JSONMap{"source_column_id": "c-ord-cust", "target_column_id": "c-cust-id"},
	}))
	require.NoError(t, miningRepo.UpsertCandidate(ctx, &types.OntologyMiningCandidate{
		ID: "cand-metric", TenantID: 42, DatabaseID: "db-1", RunID: "run-ok",
		CandidateType: types.OntologyMiningCandidateTypeSQLAttribute, Fingerprint: "fp-m", Status: types.OntologyMiningCandidateStatusPending,
		Payload: types.JSONMap{"term_id": "term-order", "name": "raw_gmv", "description": "desc", "sql_expression": "SUM(amount)"},
	}))

	isDef := true
	cert := true
	fkRes, err := svc.ReviewMiningCandidate(ctx, 42, "db-1", "cand-fk", &interfaces.OntologyMiningReviewInput{
		Action: "accept", ReviewedBy: "admin", IsDefaultJoin: &isDef, Certified: &cert,
	})
	require.NoError(t, err)
	require.NotEmpty(t, fkRes.AcceptedObjectID)
	require.Equal(t, fkRes.AcceptedObjectID, fkRes.Candidate.AcceptedObjectID)
	require.Len(t, miningRepo.acceptedFKs, 1)
	require.True(t, miningRepo.acceptedFKs[0].IsDefaultJoin)
	require.Equal(t, "c-ord-cust", miningRepo.acceptedFKs[0].SourceColumnID)

	newName := "gross_merchandise_value"
	newExpr := "SUM(amount)"
	attrRes, err := svc.ReviewMiningCandidate(ctx, 42, "db-1", "cand-metric", &interfaces.OntologyMiningReviewInput{
		Action: "accept", ReviewedBy: "admin", Name: &newName, SQLExpression: &newExpr, Certified: &cert,
	})
	require.NoError(t, err)
	require.NotEmpty(t, attrRes.AcceptedObjectID)
	require.Equal(t, attrRes.AcceptedObjectID, attrRes.Candidate.AcceptedObjectID)
	require.True(t, attrRes.EmbeddingSynced)
	require.Equal(t, int32(1), govSvc.syncCalls.Load())
	require.Len(t, miningRepo.acceptedAttr, 1)
	require.Equal(t, "gross_merchandise_value", miningRepo.acceptedAttr[0].Name)
	require.Equal(t, "SUM(amount)", govSvc.lastValidateInput.SQLExpression)

	// 重复审阅已处理候选被拒绝；跨租户返回 404。
	_, err = svc.ReviewMiningCandidate(ctx, 42, "db-1", "cand-fk", &interfaces.OntologyMiningReviewInput{Action: "reject"})
	require.Error(t, err)
	_, err = svc.ReviewMiningCandidate(ctx, 99, "db-1", "cand-fk", &interfaces.OntologyMiningReviewInput{Action: "reject"})
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)

	// 确认 json 序列化载荷可正常通过 ExecuteMiningRun 入口调用。
	rawEntries, err := json.Marshal([]connector.QueryHistoryEntry{{SQL: "SELECT 1", Count: 1}})
	require.NoError(t, err)
	require.ErrorIs(t, svc.ExecuteMiningRun(ctx, 42, "db-1", "missing", rawEntries, 10, false), types.ErrOntologyMiningRunNotFound)
}

func TestOntologyMiningService_UploadPayloadEncryptedAndPreservesMetricSemantics(t *testing.T) {
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(true)
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-1", TenantID: 42, Name: "shop", Dialect: types.OntologyDialectMySQL, DatabaseName: "sales",
	}))
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	semanticRepo := newStubServiceSemanticRepo(true, catalogRepo)
	miningRepo := newStubOntologyMiningRepo(true)
	seedMiningCatalog(t, catalogRepo, semanticRepo, 42, "db-1")
	enqueuer := &stubOntologyTaskEnqueuer{}
	svc := NewOntologyMiningService(dbRepo, nil, catalogRepo, semanticRepo, miningRepo, &miningStubGovService{}, nil, enqueuer)

	// 1. 缺少 SYSTEM_AES_KEY 时拒绝将上传 SQL 放入队列（fail-closed）。
	setTestAESKey(t, "")
	_, err := svc.TriggerMining(ctx, 42, "db-1", &interfaces.OntologyMineHistoryInput{
		SourceType: types.OntologyMiningSourceUpload,
		Format:     "sql",
		Content:    "SELECT SUM(amount) FROM `orders`",
	})
	require.ErrorIs(t, err, types.ErrOntologyEncryptionUnavailable)
	require.Empty(t, enqueuer.tasks)

	// 2. 配置密钥后，上传 SQL 经 AES-256-GCM 加密入队：Redis 载荷零明文 SQL/PII/别名/十六进制。
	setTestAESKey(t, "0123456789abcdef0123456789abcdef")
	uploadJSON := `[
		{"sql":"/* secret-comment */ SELECT SUM(o.amount * 0.9) AS ` + "`alice@example.com`" + ` FROM ` + "`orders`" + ` o JOIN ` + "`customers`" + ` c ON o.customer_id = c.id WHERE c.name = 'AliceSecret' AND c.hex_tag = 0x616C696365","count":4},
		{"sql":"SELECT SUM(o.amount * 0.8) AS ` + "`13800138000`" + ` FROM ` + "`orders`" + ` o","count":2}
	]`
	run, err := svc.TriggerMining(ctx, 42, "db-1", &interfaces.OntologyMineHistoryInput{
		SourceType: types.OntologyMiningSourceUpload,
		Format:     "json",
		Content:    uploadJSON,
	})
	require.NoError(t, err)
	require.Len(t, enqueuer.tasks, 1)

	queuedBytes := string(enqueuer.tasks[0].task.Payload())
	require.Contains(t, queuedBytes, `"uploaded_entries_ciphertext":"enc:v1:`)
	for _, secret := range []string{"secret-comment", "AliceSecret", "alice@example.com", "13800138000", "0x616C696365", "616C696365", "SELECT SUM", "orders"} {
		require.NotContains(t, queuedBytes, secret, "Redis/Asynq task payload must not contain plaintext SQL or sensitive literals")
	}

	// 3. 解密执行后必须保留 0.9 与 0.8 的独立指标语义与准确频次，且敏感别名不得进入任何候选字段。
	require.NoError(t, svc.Handle(ctx, enqueuer.tasks[0].task))
	storedRun, err := miningRepo.GetRunByID(ctx, 42, "db-1", run.ID)
	require.NoError(t, err)
	require.Equal(t, types.OntologyMiningRunStatusSucceeded, storedRun.Status)
	require.Equal(t, 1, storedRun.FKCandidates)
	require.Equal(t, 2, storedRun.MetricCandidates)

	cands, err := svc.ListCandidates(ctx, 42, "db-1", &interfaces.OntologyMiningCandidatesQuery{CandidateType: types.OntologyMiningCandidateTypeSQLAttribute})
	require.NoError(t, err)
	require.Len(t, cands.Items, 2)
	freqs := map[int]bool{}
	for _, c := range cands.Items {
		freqs[c.Frequency] = true
		rawCand, _ := json.Marshal(c)
		require.NotContains(t, string(rawCand), "alice@example.com")
		require.NotContains(t, string(rawCand), "13800138000")
		require.NotContains(t, string(rawCand), "AliceSecret")
	}
	require.True(t, freqs[4] && freqs[2], "expected distinct frequencies 4 and 2, got %v", freqs)
}

func TestOntologyMiningService_ReviewConcurrencyAndAtomicTx(t *testing.T) {
	ctx := context.Background()

	setup := func(t *testing.T, dbSvc interfaces.OntologyDatabaseService, govSvc *miningStubGovService) (interfaces.OntologyMiningService, *stubOntologyMiningRepo, *stubServiceSemanticRepo) {
		t.Helper()
		dbRepo := newStubOntologyDBRepo(true)
		require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
			ID: "db-1", TenantID: 42, Name: "shop", Dialect: types.OntologyDialectMySQL, DatabaseName: "sales",
		}))
		catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
		semanticRepo := newStubServiceSemanticRepo(true, catalogRepo)
		seedMiningCatalog(t, catalogRepo, semanticRepo, 42, "db-1")
		miningRepo := newStubOntologyMiningRepo(true)
		miningRepo.semanticRepo = semanticRepo
		require.NoError(t, miningRepo.CreateRun(ctx, &types.OntologyQueryHistoryRun{
			ID: "run-1", TenantID: 42, DatabaseID: "db-1", SourceType: types.OntologyMiningSourceUpload, Status: types.OntologyMiningRunStatusSucceeded,
		}))
		require.NoError(t, miningRepo.UpsertCandidate(ctx, &types.OntologyMiningCandidate{
			ID: "cand-1", TenantID: 42, DatabaseID: "db-1", RunID: "run-1",
			CandidateType: types.OntologyMiningCandidateTypeSemanticFK, Fingerprint: "fp-1", Status: types.OntologyMiningCandidateStatusPending,
			Payload: types.JSONMap{"source_column_id": "c-ord-cust", "target_column_id": "c-cust-id"},
		}))
		svc := NewOntologyMiningService(dbRepo, dbSvc, catalogRepo, semanticRepo, miningRepo, govSvc, nil, &stubOntologyTaskEnqueuer{})
		return svc, miningRepo, semanticRepo
	}

	t.Run("slow VerifyJoin exceeding old TTL keeps candidate pending and lets reject win cleanly", func(t *testing.T) {
		baseNow := time.Date(2026, 12, 20, 16, 0, 0, 0, time.UTC)
		entered := make(chan struct{})
		release := make(chan struct{})
		verifyJoin := true
		conn := &miningStubConnector{
			verifyRes: true,
			verifyHook: func() {
				close(entered)
				<-release
			},
		}
		svcRaw, miningRepo, semRepo := setup(t, &miningStubDBService{conn: conn}, &miningStubGovService{})
		svc := svcRaw.(*ontologyMiningService)
		svc.nowFn = func() time.Time { return baseNow }

		acceptDone := make(chan error, 1)
		go func() {
			_, err := svc.ReviewMiningCandidate(ctx, 42, "db-1", "cand-1", &interfaces.OntologyMiningReviewInput{
				Action: "accept", ReviewedBy: "u1", VerifyJoin: &verifyJoin,
			})
			acceptDone <- err
		}()

		<-entered
		// 即使时钟推进 10 分钟并反复调用 ListCandidates，候选仍保持 pending，无半采纳态、无 TTL 抢回风险。
		svc.nowFn = func() time.Time { return baseNow.Add(10 * time.Minute) }
		listed, err := svc.ListCandidates(ctx, 42, "db-1", &interfaces.OntologyMiningCandidatesQuery{})
		require.NoError(t, err)
		require.Len(t, listed.Items, 1)
		require.Equal(t, types.OntologyMiningCandidateStatusPending, listed.Items[0].Status)

		// 在 VerifyJoin 仍阻塞期间并发 reject 可合法胜出。
		rejRes, rejErr := svc.ReviewMiningCandidate(ctx, 42, "db-1", "cand-1", &interfaces.OntologyMiningReviewInput{
			Action: "reject", ReviewedBy: "u2", RejectReason: "dup",
		})
		require.NoError(t, rejErr)
		require.Equal(t, types.OntologyMiningCandidateStatusRejected, rejRes.Candidate.Status)

		// 释放慢速 VerifyJoin 后，accept 进入原子事务校验发现已 rejected，返回冲突且零对象写入。
		close(release)
		require.ErrorIs(t, <-acceptDone, types.ErrOntologyMiningCandidateAlreadyReviewed)

		fks, err := semRepo.ListSemanticFKs(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Empty(t, fks)
		require.Empty(t, miningRepo.acceptedFKs)
	})

	t.Run("slow VerifyJoin with two concurrent accepts commits exactly one FK", func(t *testing.T) {
		var once sync.Once
		entered := make(chan struct{})
		release := make(chan struct{})
		verifyJoin := true
		conn := &miningStubConnector{
			verifyRes: true,
			verifyHook: func() {
				once.Do(func() { close(entered) })
				<-release
			},
		}
		svc, miningRepo, semRepo := setup(t, &miningStubDBService{conn: conn}, &miningStubGovService{})

		errs := make(chan error, 2)
		for i := 0; i < 2; i++ {
			go func() {
				_, err := svc.ReviewMiningCandidate(ctx, 42, "db-1", "cand-1", &interfaces.OntologyMiningReviewInput{
					Action: "accept", ReviewedBy: "u1", VerifyJoin: &verifyJoin,
				})
				errs <- err
			}()
		}

		<-entered
		// 在释放前候选始终为 pending。
		mid, err := miningRepo.GetCandidateByID(ctx, 42, "db-1", "cand-1")
		require.NoError(t, err)
		require.Equal(t, types.OntologyMiningCandidateStatusPending, mid.Status)

		close(release)
		e1, e2 := <-errs, <-errs
		if e1 == nil {
			require.ErrorIs(t, e2, types.ErrOntologyMiningCandidateAlreadyReviewed)
		} else {
			require.ErrorIs(t, e1, types.ErrOntologyMiningCandidateAlreadyReviewed)
			require.NoError(t, e2)
		}
		fks, err := semRepo.ListSemanticFKs(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Len(t, fks, 1)
	})

	t.Run("transaction error leaves candidate pending without partial state", func(t *testing.T) {
		svc, miningRepo, semRepo := setup(t, nil, &miningStubGovService{})
		miningRepo.acceptErr = types.ErrOntologySemanticFKConflict

		_, err := svc.ReviewMiningCandidate(ctx, 42, "db-1", "cand-1", &interfaces.OntologyMiningReviewInput{Action: "accept", ReviewedBy: "u1"})
		require.ErrorIs(t, err, types.ErrOntologySemanticFKConflict)

		cand, getErr := miningRepo.GetCandidateByID(ctx, 42, "db-1", "cand-1")
		require.NoError(t, getErr)
		require.Equal(t, types.OntologyMiningCandidateStatusPending, cand.Status)
		require.Empty(t, cand.AcceptedObjectID)
		fks, err := semRepo.ListSemanticFKs(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Empty(t, fks)

		rejRes, err := svc.ReviewMiningCandidate(ctx, 42, "db-1", "cand-1", &interfaces.OntologyMiningReviewInput{Action: "reject", ReviewedBy: "u2"})
		require.NoError(t, err)
		require.Equal(t, types.OntologyMiningCandidateStatusRejected, rejRes.Candidate.Status)
	})

	t.Run("concurrent default join accepts on different candidates for same table pair keep only one default", func(t *testing.T) {
		dbRepo := newStubOntologyDBRepo(true)
		require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
			ID: "db-1", TenantID: 42, Name: "shop", Dialect: types.OntologyDialectMySQL, DatabaseName: "sales",
		}))
		catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
		semanticRepo := newStubServiceSemanticRepo(true, catalogRepo)
		seedMiningCatalog(t, catalogRepo, semanticRepo, 42, "db-1")
		require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
			ID: "c-ord-cust-alt", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-orders", Name: "buyer_id",
		}))
		miningRepo := newStubOntologyMiningRepo(true)
		miningRepo.semanticRepo = semanticRepo
		require.NoError(t, miningRepo.CreateRun(ctx, &types.OntologyQueryHistoryRun{
			ID: "run-1", TenantID: 42, DatabaseID: "db-1", SourceType: types.OntologyMiningSourceUpload, Status: types.OntologyMiningRunStatusSucceeded,
		}))
		require.NoError(t, miningRepo.UpsertCandidate(ctx, &types.OntologyMiningCandidate{
			ID: "cand-fk-1", TenantID: 42, DatabaseID: "db-1", RunID: "run-1",
			CandidateType: types.OntologyMiningCandidateTypeSemanticFK, Fingerprint: "fp-1", Status: types.OntologyMiningCandidateStatusPending,
			Payload: types.JSONMap{"source_column_id": "c-ord-cust", "target_column_id": "c-cust-id"},
		}))
		require.NoError(t, miningRepo.UpsertCandidate(ctx, &types.OntologyMiningCandidate{
			ID: "cand-fk-2", TenantID: 42, DatabaseID: "db-1", RunID: "run-1",
			CandidateType: types.OntologyMiningCandidateTypeSemanticFK, Fingerprint: "fp-2", Status: types.OntologyMiningCandidateStatusPending,
			Payload: types.JSONMap{"source_column_id": "c-cust-id", "target_column_id": "c-ord-cust-alt"},
		}))
		svc := NewOntologyMiningService(dbRepo, nil, catalogRepo, semanticRepo, miningRepo, &miningStubGovService{}, nil, &stubOntologyTaskEnqueuer{})

		isDef := true
		start := make(chan struct{})
		var wg sync.WaitGroup
		errs := make([]error, 2)
		wg.Add(2)
		for i, id := range []string{"cand-fk-1", "cand-fk-2"} {
			go func(idx int, cid string) {
				defer wg.Done()
				<-start
				_, errs[idx] = svc.ReviewMiningCandidate(ctx, 42, "db-1", cid, &interfaces.OntologyMiningReviewInput{
					Action: "accept", ReviewedBy: "admin", IsDefaultJoin: &isDef,
				})
			}(i, id)
		}
		close(start)
		wg.Wait()
		require.NoError(t, errs[0])
		require.NoError(t, errs[1])

		fks, err := semanticRepo.ListSemanticFKs(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Len(t, fks, 2)
		defaultCount := 0
		for _, fk := range fks {
			if fk.IsDefaultJoin {
				defaultCount++
			}
		}
		require.Equal(t, 1, defaultCount, "at most one default join may remain for the same table pair")
	})

	t.Run("concurrent mining accept and manual CreateManualSemanticFK/UpdateSemanticFK keep only one default join", func(t *testing.T) {
		dbRepo := newStubOntologyDBRepo(true)
		require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
			ID: "db-1", TenantID: 42, Name: "shop", Dialect: types.OntologyDialectMySQL, DatabaseName: "sales",
		}))
		catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
		semanticRepo := newStubServiceSemanticRepo(true, catalogRepo)
		seedMiningCatalog(t, catalogRepo, semanticRepo, 42, "db-1")
		require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
			ID: "c-ord-cust-alt", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-orders", Name: "buyer_id",
		}))
		require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
			ID: "c-ord-cust-upd", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-orders", Name: "payer_id",
		}))
		require.NoError(t, semanticRepo.CreateSemanticFK(ctx, &types.OntologySemanticFK{
			ID: "fk-existing", TenantID: 42, DatabaseID: "db-1",
			SourceColumnID: "c-ord-cust-upd", TargetColumnID: "c-cust-id",
			SourceType: types.OntologyFKSourceInferred, IsDefaultJoin: false,
		}))
		miningRepo := newStubOntologyMiningRepo(true)
		miningRepo.semanticRepo = semanticRepo
		require.NoError(t, miningRepo.CreateRun(ctx, &types.OntologyQueryHistoryRun{
			ID: "run-1", TenantID: 42, DatabaseID: "db-1", SourceType: types.OntologyMiningSourceUpload, Status: types.OntologyMiningRunStatusSucceeded,
		}))
		require.NoError(t, miningRepo.UpsertCandidate(ctx, &types.OntologyMiningCandidate{
			ID: "cand-fk-1", TenantID: 42, DatabaseID: "db-1", RunID: "run-1",
			CandidateType: types.OntologyMiningCandidateTypeSemanticFK, Fingerprint: "fp-1", Status: types.OntologyMiningCandidateStatusPending,
			Payload: types.JSONMap{"source_column_id": "c-ord-cust", "target_column_id": "c-cust-id"},
		}))

		govSvc := NewOntologyGovernanceService(dbRepo, catalogRepo, semanticRepo, nil, nil, nil)
		miningSvc := NewOntologyMiningService(dbRepo, nil, catalogRepo, semanticRepo, miningRepo, govSvc, nil, &stubOntologyTaskEnqueuer{})

		isDef := true
		start := make(chan struct{})
		var wg sync.WaitGroup
		errs := make([]error, 4)
		wg.Add(4)
		go func() {
			defer wg.Done()
			<-start
			_, errs[0] = miningSvc.ReviewMiningCandidate(ctx, 42, "db-1", "cand-fk-1", &interfaces.OntologyMiningReviewInput{
				Action: "accept", ReviewedBy: "admin", IsDefaultJoin: &isDef,
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errs[1] = govSvc.CreateManualSemanticFK(ctx, 42, "db-1", &interfaces.OntologySemanticFKCreateInput{
				SourceColumnID: "c-cust-id", TargetColumnID: "c-ord-cust-alt", IsDefaultJoin: true,
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errs[2] = govSvc.UpdateSemanticFK(ctx, 42, "db-1", "fk-existing", &interfaces.OntologySemanticFKUpdateInput{
				IsDefaultJoin: &isDef,
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			errs[3] = semanticRepo.ReplaceSemanticFKs(ctx, 42, "db-1", []*types.OntologySemanticFK{
				{
					ID: "fk-existing", SourceColumnID: "c-ord-cust-upd", TargetColumnID: "c-cust-id",
					SourceType: types.OntologyFKSourceInferred, IsDefaultJoin: false, Certified: false,
				},
			})
		}()
		close(start)
		wg.Wait()
		for i, err := range errs {
			require.NoError(t, err, "goroutine %d failed", i)
		}

		fks, err := semanticRepo.ListSemanticFKs(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Len(t, fks, 3)
		defaultCount := 0
		for _, fk := range fks {
			if fk.IsDefaultJoin {
				defaultCount++
			}
		}
		require.Equal(t, 1, defaultCount, "at most one default join may remain across mining, governance and compile writes")
	})

	t.Run("stale ReplaceSemanticFKs preserves uncertified user default join", func(t *testing.T) {
		dbRepo := newStubOntologyDBRepo(true)
		require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
			ID: "db-1", TenantID: 42, Name: "shop", Dialect: types.OntologyDialectMySQL, DatabaseName: "sales",
		}))
		catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
		semanticRepo := newStubServiceSemanticRepo(true, catalogRepo)
		seedMiningCatalog(t, catalogRepo, semanticRepo, 42, "db-1")
		require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
			ID: "c-ord-cust-alt", TenantID: 42, DatabaseID: "db-1", TableID: "tbl-orders", Name: "buyer_id",
		}))
		require.NoError(t, semanticRepo.CreateSemanticFK(ctx, &types.OntologySemanticFK{
			ID: "fk-uncert-def", TenantID: 42, DatabaseID: "db-1",
			SourceColumnID: "c-ord-cust", TargetColumnID: "c-cust-id",
			SourceType: types.OntologyFKSourceInferred, Certified: false, IsDefaultJoin: false,
		}))
		govSvc := NewOntologyGovernanceService(dbRepo, catalogRepo, semanticRepo, nil, nil, nil)
		isDef := true
		_, err := govSvc.UpdateSemanticFK(ctx, 42, "db-1", "fk-uncert-def", &interfaces.OntologySemanticFKUpdateInput{
			IsDefaultJoin: &isDef,
		})
		require.NoError(t, err)

		// 陈旧编译快照未包含 fk-uncert-def，且试图将同表对另一条 declared FK 设为默认。
		require.NoError(t, semanticRepo.ReplaceSemanticFKs(ctx, 42, "db-1", []*types.OntologySemanticFK{
			{
				ID: "fk-decl-stale", SourceColumnID: "c-ord-cust-alt", TargetColumnID: "c-cust-id",
				SourceType: types.OntologyFKSourceDeclared, IsDefaultJoin: true,
			},
		}))

		fks, err := semanticRepo.ListSemanticFKs(ctx, 42, "db-1")
		require.NoError(t, err)
		require.Len(t, fks, 2)
		byID := make(map[string]*types.OntologySemanticFK, len(fks))
		for _, fk := range fks {
			byID[fk.ID] = fk
		}
		require.NotNil(t, byID["fk-uncert-def"])
		require.True(t, byID["fk-uncert-def"].IsDefaultJoin)
		require.NotNil(t, byID["fk-decl-stale"])
		require.False(t, byID["fk-decl-stale"].IsDefaultJoin)
	})

	t.Run("concurrent accept and reject barrier race satisfies strict mutual exclusion", func(t *testing.T) {
		for round := 0; round < 30; round++ {
			svc, miningRepo, semRepo := setup(t, nil, &miningStubGovService{})

			start := make(chan struct{})
			var wg sync.WaitGroup
			var acceptErr, rejectErr error
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				_, acceptErr = svc.ReviewMiningCandidate(ctx, 42, "db-1", "cand-1", &interfaces.OntologyMiningReviewInput{Action: "accept", ReviewedBy: "u1"})
			}()
			go func() {
				defer wg.Done()
				<-start
				_, rejectErr = svc.ReviewMiningCandidate(ctx, 42, "db-1", "cand-1", &interfaces.OntologyMiningReviewInput{Action: "reject", ReviewedBy: "u2"})
			}()
			close(start)
			wg.Wait()

			cand, err := miningRepo.GetCandidateByID(ctx, 42, "db-1", "cand-1")
			require.NoError(t, err)
			fks, err := semRepo.ListSemanticFKs(ctx, 42, "db-1")
			require.NoError(t, err)

			switch cand.Status {
			case types.OntologyMiningCandidateStatusAccepted:
				require.NoError(t, acceptErr)
				require.ErrorIs(t, rejectErr, types.ErrOntologyMiningCandidateAlreadyReviewed)
				require.Len(t, fks, 1)
				require.Equal(t, fks[0].ID, cand.AcceptedObjectID)
			case types.OntologyMiningCandidateStatusRejected:
				require.NoError(t, rejectErr)
				require.ErrorIs(t, acceptErr, types.ErrOntologyMiningCandidateAlreadyReviewed)
				require.Empty(t, fks)
				require.Empty(t, cand.AcceptedObjectID)
			default:
				t.Fatalf("round %d: unexpected status %q", round, cand.Status)
			}
		}
	})
}

func TestOntologyMiningService_PostgresEndToEndDirectAccept(t *testing.T) {
	if _, err := sqlguard.Parse(sqlguard.DialectPostgres, "SELECT 1"); errors.Is(err, sqlguard.ErrParserUnavailable) {
		t.Skip("pg_query parser unavailable without CGO on this host")
	}
	ctx := context.Background()
	setTestAESKey(t, "0123456789abcdef0123456789abcdef")

	dbRepo := newStubOntologyDBRepo(true)
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-pg", TenantID: 42, Name: "pg_shop", Dialect: types.OntologyDialectPostgres, DatabaseName: "sales",
	}))
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	semanticRepo := newStubServiceSemanticRepo(true, catalogRepo)
	seedMiningCatalog(t, catalogRepo, semanticRepo, 42, "db-pg")
	miningRepo := newStubOntologyMiningRepo(true)
	miningRepo.semanticRepo = semanticRepo
	enqueuer := &stubOntologyTaskEnqueuer{}

	govSvc := NewOntologyGovernanceService(dbRepo, catalogRepo, semanticRepo, nil, nil, nil)
	svc := NewOntologyMiningService(dbRepo, nil, catalogRepo, semanticRepo, miningRepo, govSvc, nil, enqueuer)

	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "c-ord-status", TenantID: 42, DatabaseID: "db-pg", TableID: "tbl-orders", Name: "status",
	}))
	run, err := svc.TriggerMining(ctx, 42, "db-pg", &interfaces.OntologyMineHistoryInput{
		SourceType: types.OntologyMiningSourceUpload,
		Format:     "sql",
		Content: "SELECT SUM(o.amount * 0.9) AS net_rev FROM \"orders\" o;\n" +
			"SELECT SUM(CASE WHEN o.status = 'Alice' THEN o.amount ELSE 0 END) AS alice_gmv FROM \"orders\" o;\n" +
			"SELECT SUM(CASE WHEN o.customer_id = 12345 THEN o.amount ELSE 0 END) AS cid_gmv FROM \"orders\" o;",
	})
	require.NoError(t, err)
	require.NoError(t, svc.Handle(ctx, enqueuer.tasks[0].task))
	storedRun, err := miningRepo.GetRunByID(ctx, 42, "db-pg", run.ID)
	require.NoError(t, err)
	require.Equal(t, types.OntologyMiningRunStatusSucceeded, storedRun.Status)
	require.Equal(t, 1, storedRun.MetricCandidates, "'Alice' and 'customer_id = 12345' metrics must be dropped and never reach candidates or embeddings")

	cands, err := svc.ListCandidates(ctx, 42, "db-pg", &interfaces.OntologyMiningCandidatesQuery{
		CandidateType: types.OntologyMiningCandidateTypeSQLAttribute,
	})
	require.NoError(t, err)
	require.Len(t, cands.Items, 1)
	expr, _ := cands.Items[0].Payload["sql_expression"].(string)
	desc, _ := cands.Items[0].Payload["description"].(string)
	require.NotContains(t, expr, "?")
	require.Contains(t, expr, "0.9")
	require.NotContains(t, desc, "0.9", "fallback description must stay redacted")
	require.NotContains(t, desc, "Alice")
	require.NotContains(t, desc, "12345")

	// 不覆写 sql_expression，直接采纳必须通过真实 PostgreSQL ValidateSQLAttribute 并落库。
	accRes, err := svc.ReviewMiningCandidate(ctx, 42, "db-pg", cands.Items[0].ID, &interfaces.OntologyMiningReviewInput{
		Action:     "accept",
		ReviewedBy: "admin-pg",
	})
	require.NoError(t, err)
	require.Equal(t, types.OntologyMiningCandidateStatusAccepted, accRes.Candidate.Status)
	require.NotEmpty(t, accRes.AcceptedObjectID)
	attrs, err := semanticRepo.ListSQLAttributes(ctx, 42, "db-pg")
	require.NoError(t, err)
	require.Len(t, attrs, 1)
	require.Equal(t, accRes.AcceptedObjectID, attrs[0].ID)
	require.Equal(t, expr, attrs[0].SQLExpression)
}

func TestRedactingConnectorForwardsExtractQueryHistory(t *testing.T) {
	ctx := context.Background()
	inner := &miningStubConnector{
		entries: []connector.QueryHistoryEntry{{SQL: "SELECT 1", Count: 3}},
	}
	wrapped := newRedactingConnector(inner, "enc:v1:secret-cipher")
	extractor, ok := wrapped.(connector.QueryHistoryExtractor)
	require.True(t, ok)

	entries, err := extractor.ExtractQueryHistory(ctx, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	inner.extractErr = errors.New("denied cipher=enc:v1:secret-cipher")
	_, err = extractor.ExtractQueryHistory(ctx, 10)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "secret-cipher")
	require.Contains(t, err.Error(), "[REDACTED]")
}

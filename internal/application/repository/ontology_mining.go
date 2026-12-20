package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ontologyMiningRepository struct {
	db *gorm.DB
}

// NewOntologyMiningRepository 创建基于 PostgreSQL 的历史 SQL 挖掘任务与候选仓储。
// 非 PostgreSQL（如 SQLite Lite）环境下安全降级并返回 ErrOntologyUnavailable。
func NewOntologyMiningRepository(db *gorm.DB) interfaces.OntologyMiningRepository {
	return &ontologyMiningRepository{db: db}
}

func (r *ontologyMiningRepository) IsAvailable() bool {
	return isOntologyPostgresDB(r.db)
}

func normalizeMiningPagination(page, pageSize int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}
	return page, pageSize
}

func (r *ontologyMiningRepository) CreateRun(ctx context.Context, run *types.OntologyQueryHistoryRun) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if run == nil || run.TenantID == 0 || strings.TrimSpace(run.ID) == "" || strings.TrimSpace(run.DatabaseID) == "" {
		return errors.New("ontology mining run id, tenant_id and database_id are required")
	}
	if !types.IsValidOntologyMiningSourceType(run.SourceType) {
		return fmt.Errorf("invalid ontology mining source_type: %q", run.SourceType)
	}
	if !types.IsValidOntologyMiningRunStatus(run.Status) {
		return fmt.Errorf("invalid ontology mining run status: %q", run.Status)
	}
	if run.Stats == nil {
		run.Stats = types.JSONMap{}
	}
	if err := r.db.WithContext(ctx).Create(run).Error; err != nil {
		return fmt.Errorf("create ontology mining run: %w", err)
	}
	return nil
}

func (r *ontologyMiningRepository) GetRunByID(
	ctx context.Context,
	tenantID uint64,
	databaseID, runID string,
) (*types.OntologyQueryHistoryRun, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(runID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyMiningRunNotFound
	}
	var item types.OntologyQueryHistoryRun
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyMiningRunNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology mining run by id: %w", err)
	}
	return &item, nil
}

func (r *ontologyMiningRepository) UpdateRun(ctx context.Context, run *types.OntologyQueryHistoryRun) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if run == nil || run.TenantID == 0 || strings.TrimSpace(run.ID) == "" || strings.TrimSpace(run.DatabaseID) == "" {
		return errors.New("ontology mining run id, tenant_id and database_id are required")
	}
	if !types.IsValidOntologyMiningRunStatus(run.Status) {
		return fmt.Errorf("invalid ontology mining run status: %q", run.Status)
	}
	stats := run.Stats
	if stats == nil {
		stats = types.JSONMap{}
	}
	updatedAt := run.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	updates := map[string]any{
		"status":            run.Status,
		"total_queries":     run.TotalQueries,
		"parsed_queries":    run.ParsedQueries,
		"fk_candidates":     run.FKCandidates,
		"metric_candidates": run.MetricCandidates,
		"error_message":     run.ErrorMessage,
		"stats":             stats,
		"started_at":        run.StartedAt,
		"finished_at":       run.FinishedAt,
		"updated_at":        updatedAt,
	}
	res := r.db.WithContext(ctx).
		Model(&types.OntologyQueryHistoryRun{}).
		Where("id = ? AND tenant_id = ? AND database_id = ?", run.ID, run.TenantID, run.DatabaseID).
		Updates(updates)
	if res.Error != nil {
		return fmt.Errorf("update ontology mining run: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return types.ErrOntologyMiningRunNotFound
	}
	return nil
}

func (r *ontologyMiningRepository) ListRuns(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	page, pageSize int,
) ([]*types.OntologyQueryHistoryRun, int, error) {
	if !r.IsAvailable() {
		return nil, 0, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	if tenantID == 0 || dbID == "" {
		return []*types.OntologyQueryHistoryRun{}, 0, nil
	}
	page, pageSize = normalizeMiningPagination(page, pageSize)

	q := r.db.WithContext(ctx).
		Model(&types.OntologyQueryHistoryRun{}).
		Where("tenant_id = ? AND database_id = ?", tenantID, dbID)

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count ontology mining runs: %w", err)
	}

	var items []*types.OntologyQueryHistoryRun
	if err := q.
		Order("created_at DESC, id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&items).Error; err != nil {
		return nil, 0, fmt.Errorf("list ontology mining runs: %w", err)
	}
	return items, int(total), nil
}

func (r *ontologyMiningRepository) UpsertCandidate(ctx context.Context, candidate *types.OntologyMiningCandidate) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if candidate == nil ||
		candidate.TenantID == 0 ||
		strings.TrimSpace(candidate.ID) == "" ||
		strings.TrimSpace(candidate.DatabaseID) == "" ||
		strings.TrimSpace(candidate.RunID) == "" ||
		strings.TrimSpace(candidate.Fingerprint) == "" {
		return errors.New("ontology mining candidate id, tenant_id, database_id, run_id and fingerprint are required")
	}
	if !types.IsValidOntologyMiningCandidateType(candidate.CandidateType) {
		return fmt.Errorf("invalid ontology mining candidate_type: %q", candidate.CandidateType)
	}
	candidate.Status = strings.TrimSpace(candidate.Status)
	if candidate.Status == "" {
		candidate.Status = types.OntologyMiningCandidateStatusPending
	}
	if candidate.Status != types.OntologyMiningCandidateStatusPending {
		return fmt.Errorf("new ontology mining candidate status must be %q, got %q", types.OntologyMiningCandidateStatusPending, candidate.Status)
	}
	// 清空审核相关字段，确保新候选严格处于未审核初始态。
	candidate.ReviewedBy = ""
	candidate.ReviewedAt = nil
	candidate.RejectReason = ""
	candidate.AcceptedObjectID = ""
	if candidate.Payload == nil {
		candidate.Payload = types.JSONMap{}
	}
	if candidate.Frequency <= 0 {
		candidate.Frequency = 1
	}

	// 第一道防线：强制校验运行记录与当前 (tenant_id, database_id) 归属一致，防止跨租户/跨库写入。
	var ownerRun struct {
		ID string `gorm:"column:id"`
	}
	err := r.db.WithContext(ctx).
		Model(&types.OntologyQueryHistoryRun{}).
		Select("id").
		Where("id = ? AND tenant_id = ? AND database_id = ?", candidate.RunID, candidate.TenantID, candidate.DatabaseID).
		First(&ownerRun).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return types.ErrOntologyMiningRunNotFound
	}
	if err != nil {
		return fmt.Errorf("verify ontology mining run ownership: %w", err)
	}

	// 第二道防线：冲突更新仅在同租户且既有记录仍为 pending 时生效，
	// 既防止跨租户污染，也严禁复活已 accepted 或 rejected 的候选。
	err = r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "database_id"}, {Name: "candidate_type"}, {Name: "fingerprint"}},
			DoUpdates: clause.AssignmentColumns([]string{"run_id", "payload", "frequency", "sample_sql_redacted", "updated_at"}),
			Where: clause.Where{
				Exprs: []clause.Expression{
					gorm.Expr("ont_mining_candidates.tenant_id = EXCLUDED.tenant_id AND ont_mining_candidates.status = ?", types.OntologyMiningCandidateStatusPending),
				},
			},
		}).
		Create(candidate).Error
	if err != nil {
		return fmt.Errorf("upsert ontology mining candidate: %w", err)
	}
	return nil
}

func (r *ontologyMiningRepository) GetCandidateByID(
	ctx context.Context,
	tenantID uint64,
	databaseID, candidateID string,
) (*types.OntologyMiningCandidate, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(candidateID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyMiningCandidateNotFound
	}
	var item types.OntologyMiningCandidate
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyMiningCandidateNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology mining candidate by id: %w", err)
	}
	return &item, nil
}

func (r *ontologyMiningRepository) ListCandidates(
	ctx context.Context,
	tenantID uint64,
	databaseID, status, candidateType string,
	page, pageSize int,
) ([]*types.OntologyMiningCandidate, int, error) {
	if !r.IsAvailable() {
		return nil, 0, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	if tenantID == 0 || dbID == "" {
		return []*types.OntologyMiningCandidate{}, 0, nil
	}
	page, pageSize = normalizeMiningPagination(page, pageSize)

	q := r.db.WithContext(ctx).
		Model(&types.OntologyMiningCandidate{}).
		Where("tenant_id = ? AND database_id = ?", tenantID, dbID)

	if trimmedStatus := strings.TrimSpace(status); trimmedStatus != "" && trimmedStatus != "all" {
		if !types.IsValidOntologyMiningCandidateStatus(trimmedStatus) {
			return nil, 0, fmt.Errorf("invalid ontology mining candidate status filter: %q", trimmedStatus)
		}
		q = q.Where("status = ?", trimmedStatus)
	}
	if trimmedType := strings.TrimSpace(candidateType); trimmedType != "" && trimmedType != "all" {
		if !types.IsValidOntologyMiningCandidateType(trimmedType) {
			return nil, 0, fmt.Errorf("invalid ontology mining candidate type filter: %q", trimmedType)
		}
		q = q.Where("candidate_type = ?", trimmedType)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count ontology mining candidates: %w", err)
	}

	var items []*types.OntologyMiningCandidate
	if err := q.
		Order("frequency DESC, created_at DESC, id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&items).Error; err != nil {
		return nil, 0, fmt.Errorf("list ontology mining candidates: %w", err)
	}
	return items, int(total), nil
}

func (r *ontologyMiningRepository) UpdateCandidateReview(
	ctx context.Context,
	tenantID uint64,
	databaseID, candidateID, status, reviewedBy, rejectReason, acceptedObjectID string,
	reviewedAt time.Time,
) (*types.OntologyMiningCandidate, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(candidateID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyMiningCandidateNotFound
	}
	if status != types.OntologyMiningCandidateStatusAccepted &&
		status != types.OntologyMiningCandidateStatusRejected {
		return nil, fmt.Errorf("invalid ontology mining review status: %q", status)
	}
	if reviewedAt.IsZero() {
		reviewedAt = time.Now().UTC()
	} else {
		reviewedAt = reviewedAt.UTC()
	}

	updates := map[string]any{
		"status":             status,
		"reviewed_by":        strings.TrimSpace(reviewedBy),
		"reviewed_at":        reviewedAt,
		"reject_reason":      strings.TrimSpace(rejectReason),
		"accepted_object_id": strings.TrimSpace(acceptedObjectID),
		"updated_at":         reviewedAt,
	}
	res := r.db.WithContext(ctx).
		Model(&types.OntologyMiningCandidate{}).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		Updates(updates)
	if res.Error != nil {
		return nil, fmt.Errorf("update ontology mining candidate review: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, types.ErrOntologyMiningCandidateNotFound
	}

	var updated types.OntologyMiningCandidate
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&updated).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyMiningCandidateNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reload ontology mining candidate after review: %w", err)
	}
	return &updated, nil
}

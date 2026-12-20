package repository

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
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
		Where("id = ? AND tenant_id = ? AND database_id = ? AND status = ?",
			id, tenantID, dbID, types.OntologyMiningCandidateStatusPending).
		Updates(updates)
	if res.Error != nil {
		return nil, fmt.Errorf("update ontology mining candidate review: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		var existing struct {
			Status string `gorm:"column:status"`
		}
		checkErr := r.db.WithContext(ctx).
			Model(&types.OntologyMiningCandidate{}).
			Select("status").
			Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
			First(&existing).Error
		if errors.Is(checkErr, gorm.ErrRecordNotFound) {
			return nil, types.ErrOntologyMiningCandidateNotFound
		}
		if checkErr != nil {
			return nil, fmt.Errorf("check ontology mining candidate status after review conflict: %w", checkErr)
		}
		return nil, types.ErrOntologyMiningCandidateAlreadyReviewed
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

// defaultJoinPairLockKey 计算 tenant + database + 无序表对的确定性 64 位事务咨询锁键，
// 保证 (tableA, tableB) 与 (tableB, tableA) 映射为同一把锁，序列化并发默认外键采纳与手动治理。
func defaultJoinPairLockKey(tenantID uint64, databaseID, tableA, tableB string) int64 {
	a, b := strings.TrimSpace(tableA), strings.TrimSpace(tableB)
	if a > b {
		a, b = b, a
	}
	raw := fmt.Sprintf("ont_default_join:%d:%s:%s:%s", tenantID, strings.TrimSpace(databaseID), a, b)
	sum := sha256.Sum256([]byte(raw))
	return int64(binary.BigEndian.Uint64(sum[:8]))
}

func canonicalTablePairKey(tableA, tableB string) string {
	a, b := strings.TrimSpace(tableA), strings.TrimSpace(tableB)
	if a > b {
		a, b = b, a
	}
	return a + "\x00" + b
}

func lookupColumnTableMapInTx(
	tx *gorm.DB,
	tenantID uint64,
	databaseID string,
	colIDs []string,
) (map[string]string, error) {
	seen := make(map[string]struct{}, len(colIDs))
	unique := make([]string, 0, len(colIDs))
	for _, raw := range colIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return map[string]string{}, nil
	}
	sort.Strings(unique)

	type colTableRow struct {
		ID      string `gorm:"column:id"`
		TableID string `gorm:"column:table_id"`
	}
	var rows []colTableRow
	if err := tx.Model(&types.OntologyColumn{}).
		Select("id", "table_id").
		Where("tenant_id = ? AND database_id = ? AND id IN ?", tenantID, databaseID, unique).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("lookup column table map for default join lock: %w", err)
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.ID] = row.TableID
	}
	return out, nil
}

func lookupColumnTablePairInTx(
	tx *gorm.DB,
	tenantID uint64,
	databaseID, srcColID, tgtColID string,
) (string, string, error) {
	colMap, err := lookupColumnTableMapInTx(tx, tenantID, databaseID, []string{srcColID, tgtColID})
	if err != nil {
		return "", "", err
	}
	return colMap[srcColID], colMap[tgtColID], nil
}

func acquireDefaultJoinPairLockInTx(
	tx *gorm.DB,
	tenantID uint64,
	databaseID, srcTblID, tgtTblID string,
) error {
	lockKey := defaultJoinPairLockKey(tenantID, databaseID, srcTblID, tgtTblID)
	if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", lockKey).Error; err != nil {
		return fmt.Errorf("acquire default join advisory lock: %w", err)
	}
	return nil
}

func clearCompetingDefaultJoinsInTx(
	tx *gorm.DB,
	tenantID uint64,
	databaseID, excludeFKID, srcTblID, tgtTblID string,
	now time.Time,
) error {
	if strings.TrimSpace(excludeFKID) != "" {
		if err := tx.Exec(
			`UPDATE ont_semantic_fks
			 SET is_default_join = FALSE, updated_at = ?
			 WHERE tenant_id = ? AND database_id = ? AND id <> ? AND is_default_join = TRUE
			   AND (
			     (source_column_id IN (SELECT id FROM ont_columns WHERE tenant_id = ? AND database_id = ? AND table_id = ?)
			      AND target_column_id IN (SELECT id FROM ont_columns WHERE tenant_id = ? AND database_id = ? AND table_id = ?))
			     OR
			     (source_column_id IN (SELECT id FROM ont_columns WHERE tenant_id = ? AND database_id = ? AND table_id = ?)
			      AND target_column_id IN (SELECT id FROM ont_columns WHERE tenant_id = ? AND database_id = ? AND table_id = ?))
			   )`,
			now, tenantID, databaseID, strings.TrimSpace(excludeFKID),
			tenantID, databaseID, srcTblID,
			tenantID, databaseID, tgtTblID,
			tenantID, databaseID, tgtTblID,
			tenantID, databaseID, srcTblID,
		).Error; err != nil {
			return fmt.Errorf("clear competing default joins: %w", err)
		}
		return nil
	}
	if err := tx.Exec(
		`UPDATE ont_semantic_fks
		 SET is_default_join = FALSE, updated_at = ?
		 WHERE tenant_id = ? AND database_id = ? AND is_default_join = TRUE
		   AND (
		     (source_column_id IN (SELECT id FROM ont_columns WHERE tenant_id = ? AND database_id = ? AND table_id = ?)
		      AND target_column_id IN (SELECT id FROM ont_columns WHERE tenant_id = ? AND database_id = ? AND table_id = ?))
		     OR
		     (source_column_id IN (SELECT id FROM ont_columns WHERE tenant_id = ? AND database_id = ? AND table_id = ?)
		      AND target_column_id IN (SELECT id FROM ont_columns WHERE tenant_id = ? AND database_id = ? AND table_id = ?))
		   )`,
		now, tenantID, databaseID,
		tenantID, databaseID, srcTblID,
		tenantID, databaseID, tgtTblID,
		tenantID, databaseID, tgtTblID,
		tenantID, databaseID, srcTblID,
	).Error; err != nil {
		return fmt.Errorf("clear competing default joins: %w", err)
	}
	return nil
}

// AcceptCandidateAsSemanticFK 在单个 PostgreSQL 事务内锁定候选行（FOR UPDATE）、校验仍为 pending、
// 对默认外键按无序表对获取事务级咨询锁（pg_advisory_xact_lock）串行化并清理竞争默认 join、
// 创建正式语义外键、并将候选原子更新为 accepted 且写入 accepted_object_id。
// 任意步骤失败均整笔回滚，杜绝半采纳中间态、并发双默认 join 与 TTL 误判。
func (r *ontologyMiningRepository) AcceptCandidateAsSemanticFK(
	ctx context.Context,
	tenantID uint64,
	databaseID, candidateID, reviewedBy string,
	reviewedAt time.Time,
	fk *types.OntologySemanticFK,
	sourceTableID, targetTableID string,
) (*types.OntologyMiningCandidate, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(candidateID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyMiningCandidateNotFound
	}
	if fk == nil || strings.TrimSpace(fk.SourceColumnID) == "" || strings.TrimSpace(fk.TargetColumnID) == "" {
		return nil, errors.New("semantic fk requires source_column_id and target_column_id")
	}
	if reviewedAt.IsZero() {
		reviewedAt = time.Now().UTC()
	} else {
		reviewedAt = reviewedAt.UTC()
	}
	if strings.TrimSpace(fk.ID) == "" {
		fk.ID = uuid.NewString()
	}
	fk.TenantID = tenantID
	fk.DatabaseID = dbID
	if strings.TrimSpace(fk.SourceType) == "" {
		fk.SourceType = types.OntologyFKSourceManual
	}
	if fk.CreatedAt.IsZero() {
		fk.CreatedAt = reviewedAt
	}
	fk.UpdatedAt = reviewedAt
	reviewer := strings.TrimSpace(reviewedBy)
	srcTblID := strings.TrimSpace(sourceTableID)
	tgtTblID := strings.TrimSpace(targetTableID)

	var updated types.OntologyMiningCandidate
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cand types.OntologyMiningCandidate
		findErr := tx.
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
			First(&cand).Error
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			return types.ErrOntologyMiningCandidateNotFound
		}
		if findErr != nil {
			return fmt.Errorf("lock ontology mining candidate for fk accept: %w", findErr)
		}
		if cand.Status != types.OntologyMiningCandidateStatusPending {
			return types.ErrOntologyMiningCandidateAlreadyReviewed
		}
		if cand.CandidateType != types.OntologyMiningCandidateTypeSemanticFK {
			return fmt.Errorf("cannot accept candidate type %q as semantic_fk", cand.CandidateType)
		}

		if fk.IsDefaultJoin && srcTblID != "" && tgtTblID != "" {
			// 与手动治理入口共享同一把按无序表对计算的事务级咨询锁，严格序列化默认外键变更。
			if err := acquireDefaultJoinPairLockInTx(tx, tenantID, dbID, srcTblID, tgtTblID); err != nil {
				return err
			}
			if err := clearCompetingDefaultJoinsInTx(tx, tenantID, dbID, "", srcTblID, tgtTblID, reviewedAt); err != nil {
				return err
			}
		}

		if err := tx.Create(fk).Error; err != nil {
			if isOntologyUniqueViolation(err) {
				return types.ErrOntologySemanticFKConflict
			}
			return fmt.Errorf("create ontology semantic fk in accept tx: %w", err)
		}

		res := tx.Model(&types.OntologyMiningCandidate{}).
			Where("id = ? AND tenant_id = ? AND database_id = ? AND status = ?",
				id, tenantID, dbID, types.OntologyMiningCandidateStatusPending).
			Updates(map[string]any{
				"status":             types.OntologyMiningCandidateStatusAccepted,
				"reviewed_by":        reviewer,
				"reviewed_at":        reviewedAt,
				"reject_reason":      "",
				"accepted_object_id": fk.ID,
				"updated_at":         reviewedAt,
			})
		if res.Error != nil {
			return fmt.Errorf("update mining candidate accepted in fk tx: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return types.ErrOntologyMiningCandidateAlreadyReviewed
		}

		cand.Status = types.OntologyMiningCandidateStatusAccepted
		cand.ReviewedBy = reviewer
		cand.ReviewedAt = &reviewedAt
		cand.RejectReason = ""
		cand.AcceptedObjectID = fk.ID
		cand.UpdatedAt = reviewedAt
		updated = cand
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// AcceptCandidateAsSQLAttribute 在单个 PostgreSQL 事务内锁定候选行（FOR UPDATE）、校验仍为 pending、
// 创建正式 SQL 属性指标、并将候选原子更新为 accepted 且写入 accepted_object_id。
// 任意步骤失败均整笔回滚，杜绝半采纳中间态、并发竞态与 TTL 误判。
func (r *ontologyMiningRepository) AcceptCandidateAsSQLAttribute(
	ctx context.Context,
	tenantID uint64,
	databaseID, candidateID, reviewedBy string,
	reviewedAt time.Time,
	attr *types.OntologySQLAttribute,
) (*types.OntologyMiningCandidate, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(candidateID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyMiningCandidateNotFound
	}
	if attr == nil || strings.TrimSpace(attr.TermID) == "" ||
		strings.TrimSpace(attr.Name) == "" || strings.TrimSpace(attr.SQLExpression) == "" {
		return nil, errors.New("sql attribute requires term_id, name and sql_expression")
	}
	if reviewedAt.IsZero() {
		reviewedAt = time.Now().UTC()
	} else {
		reviewedAt = reviewedAt.UTC()
	}
	if strings.TrimSpace(attr.ID) == "" {
		attr.ID = uuid.NewString()
	}
	attr.TenantID = tenantID
	attr.DatabaseID = dbID
	attr.TermID = strings.TrimSpace(attr.TermID)
	attr.Name = strings.TrimSpace(attr.Name)
	attr.Description = strings.TrimSpace(attr.Description)
	attr.SQLExpression = strings.TrimSpace(attr.SQLExpression)
	if attr.CreatedAt.IsZero() {
		attr.CreatedAt = reviewedAt
	}
	attr.UpdatedAt = reviewedAt
	reviewer := strings.TrimSpace(reviewedBy)

	var updated types.OntologyMiningCandidate
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cand types.OntologyMiningCandidate
		findErr := tx.
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
			First(&cand).Error
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			return types.ErrOntologyMiningCandidateNotFound
		}
		if findErr != nil {
			return fmt.Errorf("lock ontology mining candidate for sql_attribute accept: %w", findErr)
		}
		if cand.Status != types.OntologyMiningCandidateStatusPending {
			return types.ErrOntologyMiningCandidateAlreadyReviewed
		}
		if cand.CandidateType != types.OntologyMiningCandidateTypeSQLAttribute {
			return fmt.Errorf("cannot accept candidate type %q as sql_attribute", cand.CandidateType)
		}

		if err := tx.Create(attr).Error; err != nil {
			if isOntologyUniqueViolation(err) {
				return types.ErrOntologySQLAttributeConflict
			}
			return fmt.Errorf("create ontology sql attribute in accept tx: %w", err)
		}

		res := tx.Model(&types.OntologyMiningCandidate{}).
			Where("id = ? AND tenant_id = ? AND database_id = ? AND status = ?",
				id, tenantID, dbID, types.OntologyMiningCandidateStatusPending).
			Updates(map[string]any{
				"status":             types.OntologyMiningCandidateStatusAccepted,
				"reviewed_by":        reviewer,
				"reviewed_at":        reviewedAt,
				"reject_reason":      "",
				"accepted_object_id": attr.ID,
				"updated_at":         reviewedAt,
			})
		if res.Error != nil {
			return fmt.Errorf("update mining candidate accepted in sql_attribute tx: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return types.ErrOntologyMiningCandidateAlreadyReviewed
		}

		cand.Status = types.OntologyMiningCandidateStatusAccepted
		cand.ReviewedBy = reviewer
		cand.ReviewedAt = &reviewedAt
		cand.RejectReason = ""
		cand.AcceptedObjectID = attr.ID
		cand.UpdatedAt = reviewedAt
		updated = cand
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

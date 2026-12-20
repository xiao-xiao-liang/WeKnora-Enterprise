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

type ontologyCatalogRepository struct {
	db *gorm.DB
}

// NewOntologyCatalogRepository 创建基于 PostgreSQL 的物理目录与编译记录仓储。
// 非 PostgreSQL 环境下安全降级并返回 ErrOntologyUnavailable。
func NewOntologyCatalogRepository(db *gorm.DB) interfaces.OntologyCatalogRepository {
	return &ontologyCatalogRepository{db: db}
}

func (r *ontologyCatalogRepository) IsAvailable() bool {
	return isOntologyPostgresDB(r.db)
}

func (r *ontologyCatalogRepository) ListSchemas(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologySchema, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return []*types.OntologySchema{}, nil
	}
	var items []*types.OntologySchema
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
		Order("name ASC").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("list ontology schemas: %w", err)
	}
	return items, nil
}

func (r *ontologyCatalogRepository) UpsertSchema(ctx context.Context, schema *types.OntologySchema) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if schema == nil || schema.TenantID == 0 || strings.TrimSpace(schema.DatabaseID) == "" || strings.TrimSpace(schema.Name) == "" {
		return errors.New("ontology schema tenant_id, database_id and name are required")
	}
	err := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "database_id"}, {Name: "name"}},
			DoUpdates: clause.AssignmentColumns([]string{"description", "updated_at"}),
		}).
		Create(schema).Error
	if err != nil {
		return fmt.Errorf("upsert ontology schema: %w", err)
	}
	return nil
}

func (r *ontologyCatalogRepository) DeleteSchemasNotIn(ctx context.Context, tenantID uint64, databaseID string, keepIDs []string) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return nil
	}
	q := r.db.WithContext(ctx).Where("tenant_id = ? AND database_id = ?", tenantID, databaseID)
	if len(keepIDs) > 0 {
		q = q.Where("id NOT IN ?", keepIDs)
	}
	if err := q.Delete(&types.OntologySchema{}).Error; err != nil {
		return fmt.Errorf("delete stale ontology schemas: %w", err)
	}
	return nil
}

func (r *ontologyCatalogRepository) ListTables(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyTable, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return []*types.OntologyTable{}, nil
	}
	var items []*types.OntologyTable
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
		Order("name ASC").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("list ontology tables: %w", err)
	}
	return items, nil
}

func (r *ontologyCatalogRepository) GetTableByID(ctx context.Context, tenantID uint64, tableID string) (*types.OntologyTable, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(tableID) == "" {
		return nil, nil
	}
	var item types.OntologyTable
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", tableID, tenantID).
		First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology table by id: %w", err)
	}
	return &item, nil
}

func (r *ontologyCatalogRepository) UpsertTable(ctx context.Context, table *types.OntologyTable) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if table == nil || table.TenantID == 0 || strings.TrimSpace(table.SchemaID) == "" || strings.TrimSpace(table.Name) == "" {
		return errors.New("ontology table tenant_id, schema_id and name are required")
	}
	err := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "schema_id"}, {Name: "name"}},
			DoUpdates: clause.Assignments(map[string]any{
				"table_type":        gorm.Expr("EXCLUDED.table_type"),
				"pk":                gorm.Expr("EXCLUDED.pk"),
				"is_junction_table": gorm.Expr("CASE WHEN ont_tables.description_certified THEN ont_tables.is_junction_table ELSE EXCLUDED.is_junction_table END"),
				"row_count_est":     gorm.Expr("EXCLUDED.row_count_est"),
				"description":       gorm.Expr("CASE WHEN ont_tables.description_certified THEN ont_tables.description ELSE EXCLUDED.description END"),
				"updated_at":        gorm.Expr("EXCLUDED.updated_at"),
			}),
		}).
		Create(table).Error
	if err != nil {
		return fmt.Errorf("upsert ontology table: %w", err)
	}
	return nil
}

func (r *ontologyCatalogRepository) DeleteTablesNotIn(ctx context.Context, tenantID uint64, databaseID string, keepIDs []string) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return nil
	}
	q := r.db.WithContext(ctx).Where("tenant_id = ? AND database_id = ?", tenantID, databaseID)
	if len(keepIDs) > 0 {
		q = q.Where("id NOT IN ?", keepIDs)
	}
	if err := q.Delete(&types.OntologyTable{}).Error; err != nil {
		return fmt.Errorf("delete stale ontology tables: %w", err)
	}
	return nil
}

func (r *ontologyCatalogRepository) ListColumnsByTable(ctx context.Context, tenantID uint64, tableID string) ([]*types.OntologyColumn, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(tableID) == "" {
		return []*types.OntologyColumn{}, nil
	}
	var items []*types.OntologyColumn
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND table_id = ?", tenantID, tableID).
		Order("ordinal_position ASC, name ASC").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("list ontology columns by table: %w", err)
	}
	return items, nil
}

func (r *ontologyCatalogRepository) ListColumnsByDatabase(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyColumn, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return []*types.OntologyColumn{}, nil
	}
	var items []*types.OntologyColumn
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
		Order("table_id ASC, ordinal_position ASC, name ASC").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("list ontology columns by database: %w", err)
	}
	return items, nil
}

func (r *ontologyCatalogRepository) UpsertColumn(ctx context.Context, col *types.OntologyColumn) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if col == nil || col.TenantID == 0 || strings.TrimSpace(col.TableID) == "" || strings.TrimSpace(col.Name) == "" {
		return errors.New("ontology column tenant_id, table_id and name are required")
	}
	err := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "table_id"}, {Name: "name"}},
			DoUpdates: clause.Assignments(map[string]any{
				"data_type":        gorm.Expr("EXCLUDED.data_type"),
				"is_nullable":      gorm.Expr("EXCLUDED.is_nullable"),
				"ordinal_position": gorm.Expr("EXCLUDED.ordinal_position"),
				"description":      gorm.Expr("CASE WHEN ont_columns.description_certified THEN ont_columns.description ELSE EXCLUDED.description END"),
				"updated_at":       gorm.Expr("EXCLUDED.updated_at"),
			}),
		}).
		Create(col).Error
	if err != nil {
		return fmt.Errorf("upsert ontology column: %w", err)
	}
	return nil
}

func (r *ontologyCatalogRepository) UpdateColumnProfile(ctx context.Context, col *types.OntologyColumn) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if col == nil || col.TenantID == 0 || strings.TrimSpace(col.ID) == "" {
		return errors.New("ontology column id and tenant_id are required")
	}
	if !types.IsValidOntologyPIIType(col.PIIType) {
		return fmt.Errorf("invalid ontology pii_type: %q", col.PIIType)
	}
	if !types.IsValidOntologyPIIPolicy(col.PIIPolicy) {
		return fmt.Errorf("invalid ontology pii_policy: %q", col.PIIPolicy)
	}
	updatedAt := col.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}

	var sampleVal any
	if len(col.SampleValues) > 0 {
		sampleVal = col.SampleValues
	}
	var distinctVal any
	if len(col.DistinctValues) > 0 {
		distinctVal = col.DistinctValues
	}

	updates := map[string]any{
		"sample_values":   sampleVal,
		"distinct_values": distinctVal,
		"format":          col.Format,
		"is_unique":       col.IsUnique,
		"distinct_ratio":  col.DistinctRatio,
		"updated_at":      updatedAt,
	}
	if !col.PIICertified {
		updates["pii_type"] = gorm.Expr("CASE WHEN pii_certified THEN pii_type ELSE ? END", col.PIIType)
		updates["pii_policy"] = gorm.Expr("CASE WHEN pii_certified THEN pii_policy ELSE ? END", col.PIIPolicy)
	}
	res := r.db.WithContext(ctx).
		Model(&types.OntologyColumn{}).
		Where("id = ? AND tenant_id = ?", col.ID, col.TenantID).
		Updates(updates)
	if res.Error != nil {
		return fmt.Errorf("update ontology column profile: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("ontology column %q not found", col.ID)
	}
	return nil
}

func (r *ontologyCatalogRepository) DeleteColumnsNotIn(ctx context.Context, tenantID uint64, tableID string, keepIDs []string) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(tableID) == "" {
		return nil
	}
	q := r.db.WithContext(ctx).Where("tenant_id = ? AND table_id = ?", tenantID, tableID)
	if len(keepIDs) > 0 {
		q = q.Where("id NOT IN ?", keepIDs)
	}
	if err := q.Delete(&types.OntologyColumn{}).Error; err != nil {
		return fmt.Errorf("delete stale ontology columns: %w", err)
	}
	return nil
}

func (r *ontologyCatalogRepository) ListForeignKeys(ctx context.Context, tenantID uint64, databaseID string) ([]*types.OntologyForeignKey, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return []*types.OntologyForeignKey{}, nil
	}
	var items []*types.OntologyForeignKey
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("list ontology foreign keys: %w", err)
	}
	return items, nil
}

func (r *ontologyCatalogRepository) UpsertForeignKey(ctx context.Context, fk *types.OntologyForeignKey) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if fk == nil || fk.TenantID == 0 || strings.TrimSpace(fk.SourceColumnID) == "" || strings.TrimSpace(fk.TargetColumnID) == "" {
		return errors.New("ontology foreign key tenant_id, source_column_id and target_column_id are required")
	}
	err := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "source_column_id"}, {Name: "target_column_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"last_seen"}),
		}).
		Create(fk).Error
	if err != nil {
		return fmt.Errorf("upsert ontology foreign key: %w", err)
	}
	return nil
}

func (r *ontologyCatalogRepository) DeleteStaleForeignKeys(ctx context.Context, tenantID uint64, databaseID string, keepBefore time.Time) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return nil
	}
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ? AND last_seen < ?", tenantID, databaseID, keepBefore).
		Delete(&types.OntologyForeignKey{}).Error; err != nil {
		return fmt.Errorf("delete stale ontology foreign keys: %w", err)
	}
	return nil
}

func (r *ontologyCatalogRepository) TryStartCompilationRun(ctx context.Context, run *types.OntologyCompilationRun) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if run == nil || run.TenantID == 0 || strings.TrimSpace(run.ID) == "" || strings.TrimSpace(run.DatabaseID) == "" {
		return errors.New("ontology compilation run id, tenant_id and database_id are required")
	}
	if run.Status != types.OntologyCompileStatusPending {
		return fmt.Errorf("initial ontology compile status must be pending, got %q", run.Status)
	}
	if !types.IsValidOntologyCompileMode(run.Mode) {
		return fmt.Errorf("invalid ontology compile mode: %q", run.Mode)
	}
	if run.Stats == nil {
		run.Stats = types.JSONMap{}
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var dbRow struct {
			ID            string `gorm:"column:id"`
			CompileStatus string `gorm:"column:compile_status"`
		}
		err := tx.Table(types.OntologyDatabase{}.TableName()).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "compile_status").
			Where("id = ? AND tenant_id = ?", run.DatabaseID, run.TenantID).
			First(&dbRow).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return types.ErrOntologyDatabaseNotFound
		}
		if err != nil {
			return fmt.Errorf("lock ontology database for compile: %w", err)
		}
		if dbRow.CompileStatus == types.OntologyCompileStatusPending ||
			dbRow.CompileStatus == types.OntologyCompileStatusRunning {
			return types.ErrOntologyCompileInProgress
		}

		var activeCount int64
		if err := tx.Model(&types.OntologyCompilationRun{}).
			Where("tenant_id = ? AND database_id = ? AND status IN ?", run.TenantID, run.DatabaseID, []string{
				types.OntologyCompileStatusPending,
				types.OntologyCompileStatusRunning,
			}).
			Count(&activeCount).Error; err != nil {
			return fmt.Errorf("check active ontology compilation runs: %w", err)
		}
		if activeCount > 0 {
			return types.ErrOntologyCompileInProgress
		}

		if err := tx.Create(run).Error; err != nil {
			if isOntologyUniqueViolation(err) {
				return types.ErrOntologyCompileInProgress
			}
			return fmt.Errorf("create ontology compilation run: %w", err)
		}

		now := time.Now().UTC()
		res := tx.Model(&types.OntologyDatabase{}).
			Where("id = ? AND tenant_id = ?", run.DatabaseID, run.TenantID).
			Updates(map[string]any{
				"compile_status": types.OntologyCompileStatusPending,
				"updated_at":     now,
			})
		if res.Error != nil {
			return fmt.Errorf("update ontology database compile status to pending: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return types.ErrOntologyDatabaseNotFound
		}
		return nil
	})
}

// CancelPendingCompilationRun 在单个数据库事务内原子取消指定的未启动 pending 编译记录（started_at IS NULL），
// 并在确认无其他活跃编译且库仍为 pending 时恢复数据库状态，避免取消与认领/恢复分裂。
// 返回值表示目标运行记录是否确实从 pending 被取消。
func (r *ontologyCatalogRepository) CancelPendingCompilationRun(
	ctx context.Context,
	tenantID uint64,
	databaseID, runID, reason string,
) (bool, error) {
	if !r.IsAvailable() {
		return false, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(runID)
	if tenantID == 0 || dbID == "" || id == "" {
		return false, errors.New("ontology compilation run id, tenant_id and database_id are required")
	}

	canceled := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var dbRow struct {
			ID             string     `gorm:"column:id"`
			CompileStatus  string     `gorm:"column:compile_status"`
			LastCompiledAt *time.Time `gorm:"column:last_compiled_at"`
		}
		err := tx.Table(types.OntologyDatabase{}.TableName()).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "compile_status", "last_compiled_at").
			Where("id = ? AND tenant_id = ?", dbID, tenantID).
			First(&dbRow).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return types.ErrOntologyDatabaseNotFound
		}
		if err != nil {
			return fmt.Errorf("lock ontology database for cancel: %w", err)
		}

		now := time.Now().UTC()
		res := tx.Model(&types.OntologyCompilationRun{}).
			Where("id = ? AND tenant_id = ? AND database_id = ? AND status = ? AND started_at IS NULL",
				id, tenantID, dbID, types.OntologyCompileStatusPending).
			Updates(map[string]any{
				"status":        types.OntologyCompileStatusCanceled,
				"error_message": reason,
				"finished_at":   now,
				"updated_at":    now,
			})
		if res.Error != nil {
			return fmt.Errorf("cancel pending ontology compilation run: %w", res.Error)
		}
		canceled = res.RowsAffected > 0

		var activeCount int64
		if err := tx.Model(&types.OntologyCompilationRun{}).
			Where("tenant_id = ? AND database_id = ? AND status IN ?", tenantID, dbID, []string{
				types.OntologyCompileStatusPending,
				types.OntologyCompileStatusRunning,
			}).
			Count(&activeCount).Error; err != nil {
			return fmt.Errorf("check active ontology compilation runs after cancel: %w", err)
		}
		if activeCount > 0 || dbRow.CompileStatus != types.OntologyCompileStatusPending {
			return nil
		}

		restoreStatus := types.OntologyCompileStatusIdle
		if dbRow.LastCompiledAt != nil {
			restoreStatus = types.OntologyCompileStatusSucceeded
		}
		if err := tx.Model(&types.OntologyDatabase{}).
			Where("id = ? AND tenant_id = ?", dbID, tenantID).
			Updates(map[string]any{
				"compile_status": restoreStatus,
				"updated_at":     now,
			}).Error; err != nil {
			return fmt.Errorf("restore ontology database compile status after cancel: %w", err)
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return canceled, nil
}

// ClaimPendingCompilationRun 在单个数据库事务内以 ont_databases FOR UPDATE 行锁与恢复事务互斥，
// 原子将未启动的 pending 编译记录转换为 running 并同步数据库 compile_status='running'。
// 若记录已被取消、已启动或不存在则返回 (false, nil) 且不修改 ont_databases，防止 Worker 复活已取消记录。
func (r *ontologyCatalogRepository) ClaimPendingCompilationRun(
	ctx context.Context,
	tenantID uint64,
	databaseID, runID string,
	startedAt time.Time,
) (bool, error) {
	if !r.IsAvailable() {
		return false, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(runID)
	if tenantID == 0 || dbID == "" || id == "" {
		return false, errors.New("ontology compilation run id, tenant_id and database_id are required")
	}
	if startedAt.IsZero() {
		startedAt = time.Now().UTC()
	} else {
		startedAt = startedAt.UTC()
	}

	claimed := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var dbRow struct {
			ID string `gorm:"column:id"`
		}
		err := tx.Table(types.OntologyDatabase{}.TableName()).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id").
			Where("id = ? AND tenant_id = ?", dbID, tenantID).
			First(&dbRow).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return types.ErrOntologyDatabaseNotFound
		}
		if err != nil {
			return fmt.Errorf("lock ontology database for claim: %w", err)
		}

		res := tx.Model(&types.OntologyCompilationRun{}).
			Where("id = ? AND tenant_id = ? AND database_id = ? AND status = ? AND started_at IS NULL",
				id, tenantID, dbID, types.OntologyCompileStatusPending).
			Updates(map[string]any{
				"status":        types.OntologyCompileStatusRunning,
				"stage":         types.OntologyCompileStageIngest,
				"progress":      0,
				"error_message": "",
				"started_at":    startedAt,
				"finished_at":   nil,
				"updated_at":    startedAt,
			})
		if res.Error != nil {
			return fmt.Errorf("claim pending ontology compilation run: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return nil
		}

		if err := tx.Model(&types.OntologyDatabase{}).
			Where("id = ? AND tenant_id = ?", dbID, tenantID).
			Updates(map[string]any{
				"compile_status": types.OntologyCompileStatusRunning,
				"updated_at":     startedAt,
			}).Error; err != nil {
			return fmt.Errorf("update ontology database compile status to running: %w", err)
		}
		claimed = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return claimed, nil
}

// RestoreOrphanedPendingDatabaseStatus 在单个数据库事务内锁库行检查是否仍存在活跃编译；
// 当没有任何 pending/running 运行记录且数据库仍停留在 pending 时（孤儿状态），原子恢复为 succeeded/idle。
func (r *ontologyCatalogRepository) RestoreOrphanedPendingDatabaseStatus(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
) (bool, error) {
	if !r.IsAvailable() {
		return false, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	if tenantID == 0 || dbID == "" {
		return false, nil
	}

	restored := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var dbRow struct {
			ID             string     `gorm:"column:id"`
			CompileStatus  string     `gorm:"column:compile_status"`
			LastCompiledAt *time.Time `gorm:"column:last_compiled_at"`
		}
		err := tx.Table(types.OntologyDatabase{}.TableName()).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "compile_status", "last_compiled_at").
			Where("id = ? AND tenant_id = ?", dbID, tenantID).
			First(&dbRow).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock ontology database for orphaned pending recovery: %w", err)
		}
		if dbRow.CompileStatus != types.OntologyCompileStatusPending {
			return nil
		}

		var activeCount int64
		if err := tx.Model(&types.OntologyCompilationRun{}).
			Where("tenant_id = ? AND database_id = ? AND status IN ?", tenantID, dbID, []string{
				types.OntologyCompileStatusPending,
				types.OntologyCompileStatusRunning,
			}).
			Count(&activeCount).Error; err != nil {
			return fmt.Errorf("check active ontology compilation runs during orphaned recovery: %w", err)
		}
		if activeCount > 0 {
			return nil
		}

		now := time.Now().UTC()
		restoreStatus := types.OntologyCompileStatusIdle
		if dbRow.LastCompiledAt != nil {
			restoreStatus = types.OntologyCompileStatusSucceeded
		}
		if err := tx.Model(&types.OntologyDatabase{}).
			Where("id = ? AND tenant_id = ?", dbID, tenantID).
			Updates(map[string]any{
				"compile_status": restoreStatus,
				"updated_at":     now,
			}).Error; err != nil {
			return fmt.Errorf("restore orphaned ontology database compile status: %w", err)
		}
		restored = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return restored, nil
}

func (r *ontologyCatalogRepository) CreateCompilationRun(ctx context.Context, run *types.OntologyCompilationRun) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if run == nil || run.TenantID == 0 || strings.TrimSpace(run.ID) == "" || strings.TrimSpace(run.DatabaseID) == "" {
		return errors.New("ontology compilation run id, tenant_id and database_id are required")
	}
	if !types.IsValidOntologyCompileStatus(run.Status) {
		return fmt.Errorf("invalid ontology compile status: %q", run.Status)
	}
	if !types.IsValidOntologyCompileMode(run.Mode) {
		return fmt.Errorf("invalid ontology compile mode: %q", run.Mode)
	}
	if run.Stats == nil {
		run.Stats = types.JSONMap{}
	}
	if err := r.db.WithContext(ctx).Create(run).Error; err != nil {
		return fmt.Errorf("create ontology compilation run: %w", err)
	}
	return nil
}

func (r *ontologyCatalogRepository) GetCompilationRunByID(ctx context.Context, tenantID uint64, runID string) (*types.OntologyCompilationRun, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(runID) == "" {
		return nil, nil
	}
	var run types.OntologyCompilationRun
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", runID, tenantID).
		First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology compilation run by id: %w", err)
	}
	return &run, nil
}

func (r *ontologyCatalogRepository) GetActiveCompilationRun(ctx context.Context, tenantID uint64, databaseID string) (*types.OntologyCompilationRun, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return nil, nil
	}
	var run types.OntologyCompilationRun
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ? AND status IN ?", tenantID, databaseID, []string{
			types.OntologyCompileStatusPending,
			types.OntologyCompileStatusRunning,
		}).
		Order("created_at DESC").
		First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get active ontology compilation run: %w", err)
	}
	return &run, nil
}

func (r *ontologyCatalogRepository) UpdateCompilationRun(ctx context.Context, run *types.OntologyCompilationRun) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if run == nil || run.TenantID == 0 || strings.TrimSpace(run.ID) == "" {
		return errors.New("ontology compilation run id and tenant_id are required")
	}
	if !types.IsValidOntologyCompileStatus(run.Status) {
		return fmt.Errorf("invalid ontology compile status: %q", run.Status)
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
		"status":        run.Status,
		"stage":         run.Stage,
		"progress":      run.Progress,
		"error_message": run.ErrorMessage,
		"stats":         stats,
		"started_at":    run.StartedAt,
		"finished_at":   run.FinishedAt,
		"updated_at":    updatedAt,
	}
	res := r.db.WithContext(ctx).
		Model(&types.OntologyCompilationRun{}).
		Where("id = ? AND tenant_id = ?", run.ID, run.TenantID).
		Updates(updates)
	if res.Error != nil {
		return fmt.Errorf("update ontology compilation run: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("ontology compilation run %q not found", run.ID)
	}
	return nil
}

func (r *ontologyCatalogRepository) GetLatestCompilationRun(ctx context.Context, tenantID uint64, databaseID string) (*types.OntologyCompilationRun, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return nil, nil
	}
	var run types.OntologyCompilationRun
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
		Order("created_at DESC").
		First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get latest ontology compilation run: %w", err)
	}
	return &run, nil
}

func (r *ontologyCatalogRepository) ListCompilationRuns(ctx context.Context, tenantID uint64, databaseID string, limit int) ([]*types.OntologyCompilationRun, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return []*types.OntologyCompilationRun{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var runs []*types.OntologyCompilationRun
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
		Order("created_at DESC").
		Limit(limit).
		Find(&runs).Error; err != nil {
		return nil, fmt.Errorf("list ontology compilation runs: %w", err)
	}
	return runs, nil
}

func (r *ontologyCatalogRepository) GetSchemaByID(
	ctx context.Context,
	tenantID uint64,
	databaseID, schemaID string,
) (*types.OntologySchema, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(schemaID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	var item types.OntologySchema
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology schema by id: %w", err)
	}
	return &item, nil
}

func (r *ontologyCatalogRepository) GetColumnByID(
	ctx context.Context,
	tenantID uint64,
	databaseID, columnID string,
) (*types.OntologyColumn, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(columnID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	var item types.OntologyColumn
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology column by id: %w", err)
	}
	return &item, nil
}

func (r *ontologyCatalogRepository) UpdateTableGovernance(
	ctx context.Context,
	tenantID uint64,
	databaseID, tableID string,
	description *string,
	descriptionCertified *bool,
	isJunctionTable *bool,
) (*types.OntologyTable, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(tableID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	updates := map[string]any{
		"updated_at": time.Now().UTC(),
	}
	if description != nil {
		updates["description"] = *description
	}
	if descriptionCertified != nil {
		updates["description_certified"] = *descriptionCertified
	}
	if isJunctionTable != nil {
		updates["is_junction_table"] = *isJunctionTable
	}

	res := r.db.WithContext(ctx).
		Model(&types.OntologyTable{}).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		Updates(updates)
	if res.Error != nil {
		return nil, fmt.Errorf("update ontology table governance: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, types.ErrOntologyObjectNotFound
	}

	var updated types.OntologyTable
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&updated).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reload ontology table after governance update: %w", err)
	}
	return &updated, nil
}

func (r *ontologyCatalogRepository) UpdateColumnGovernance(
	ctx context.Context,
	tenantID uint64,
	databaseID, columnID string,
	patch *interfaces.OntologyColumnGovernancePatch,
) (*types.OntologyColumn, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(columnID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	updates := map[string]any{
		"updated_at": time.Now().UTC(),
	}
	if patch != nil {
		if patch.Description != nil {
			updates["description"] = *patch.Description
		}
		if patch.DescriptionCertified != nil {
			updates["description_certified"] = *patch.DescriptionCertified
		}
		if patch.IsNotUseful != nil {
			updates["is_not_useful"] = *patch.IsNotUseful
		}
		if patch.PIIType != nil {
			piiType := strings.TrimSpace(*patch.PIIType)
			if !types.IsValidOntologyPIIType(piiType) {
				return nil, fmt.Errorf("invalid ontology pii_type: %q", *patch.PIIType)
			}
			updates["pii_type"] = piiType
		}
		if patch.PIIPolicy != nil {
			piiPolicy := strings.TrimSpace(*patch.PIIPolicy)
			if !types.IsValidOntologyPIIPolicy(piiPolicy) {
				return nil, fmt.Errorf("invalid ontology pii_policy: %q", *patch.PIIPolicy)
			}
			updates["pii_policy"] = piiPolicy
		}
		if patch.PIICertified != nil {
			updates["pii_certified"] = *patch.PIICertified
		}
		if patch.UpdateSampleValues {
			if len(patch.SampleValues) > 0 {
				updates["sample_values"] = patch.SampleValues
			} else {
				updates["sample_values"] = nil
			}
		}
		if patch.ClearDistinctValues {
			updates["distinct_values"] = nil
		}
	}

	res := r.db.WithContext(ctx).
		Model(&types.OntologyColumn{}).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		Updates(updates)
	if res.Error != nil {
		return nil, fmt.Errorf("update ontology column governance: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, types.ErrOntologyObjectNotFound
	}

	var updated types.OntologyColumn
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&updated).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reload ontology column after governance update: %w", err)
	}
	return &updated, nil
}

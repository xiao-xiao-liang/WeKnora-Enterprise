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
				"is_junction_table": gorm.Expr("EXCLUDED.is_junction_table"),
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

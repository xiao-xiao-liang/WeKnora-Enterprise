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
)

type ontologyDatabaseRepository struct {
	db *gorm.DB
}

// NewOntologyDatabaseRepository 创建基于 PostgreSQL 的外部业务数据源仓储。
// 在非 PostgreSQL（如 SQLite Lite）环境下，所有数据访问均安全降级并返回 ErrOntologyUnavailable。
func NewOntologyDatabaseRepository(db *gorm.DB) interfaces.OntologyDatabaseRepository {
	return &ontologyDatabaseRepository{db: db}
}

func isOntologyPostgresDB(db *gorm.DB) bool {
	return db != nil && db.Dialector != nil && db.Dialector.Name() == "postgres"
}

func (r *ontologyDatabaseRepository) IsAvailable() bool {
	return isOntologyPostgresDB(r.db)
}

func (r *ontologyDatabaseRepository) Create(ctx context.Context, db *types.OntologyDatabase) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if db == nil || strings.TrimSpace(db.ID) == "" || db.TenantID == 0 {
		return errors.New("ontology database identity and tenant_id are required")
	}
	if err := r.db.WithContext(ctx).Create(db).Error; err != nil {
		if isOntologyUniqueViolation(err) {
			return types.ErrOntologyDatabaseConflict
		}
		return fmt.Errorf("create ontology database: %w", err)
	}
	return nil
}

func (r *ontologyDatabaseRepository) GetByID(ctx context.Context, tenantID uint64, id string) (*types.OntologyDatabase, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(id) == "" {
		return nil, types.ErrOntologyDatabaseNotFound
	}
	var item types.OntologyDatabase
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenantID).
		First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyDatabaseNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology database by id: %w", err)
	}
	return &item, nil
}

func (r *ontologyDatabaseRepository) GetByName(ctx context.Context, tenantID uint64, name string) (*types.OntologyDatabase, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(name) == "" {
		return nil, types.ErrOntologyDatabaseNotFound
	}
	var item types.OntologyDatabase
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND name = ?", tenantID, name).
		First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyDatabaseNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology database by name: %w", err)
	}
	return &item, nil
}

func (r *ontologyDatabaseRepository) List(ctx context.Context, tenantID uint64) ([]*types.OntologyDatabase, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 {
		return []*types.OntologyDatabase{}, nil
	}
	var items []*types.OntologyDatabase
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Order("created_at DESC, name ASC").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("list ontology databases: %w", err)
	}
	return items, nil
}

func (r *ontologyDatabaseRepository) Update(ctx context.Context, db *types.OntologyDatabase) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if db == nil || strings.TrimSpace(db.ID) == "" || db.TenantID == 0 {
		return types.ErrOntologyDatabaseNotFound
	}
	res := r.db.WithContext(ctx).
		Model(&types.OntologyDatabase{}).
		Where("id = ? AND tenant_id = ?", db.ID, db.TenantID).
		Select(
			"name",
			"dialect",
			"connection_ciphertext",
			"host",
			"port",
			"database_name",
			"username",
			"ssl_mode",
			"schema_whitelist",
			"chat_model_id",
			"fast_chat_model_id",
			"embedding_model_id",
			"rerank_model_id",
			"description",
			"sync_enabled",
			"sync_cron",
			"sync_timezone",
			"next_sync_at",
			"last_schedule_error",
			"updated_at",
		).
		Updates(db)
	if res.Error != nil {
		if isOntologyUniqueViolation(res.Error) {
			return types.ErrOntologyDatabaseConflict
		}
		return fmt.Errorf("update ontology database: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return types.ErrOntologyDatabaseNotFound
	}
	return nil
}

func (r *ontologyDatabaseRepository) UpdateCompileStatus(
	ctx context.Context,
	tenantID uint64,
	id, status string,
	lastCompiledAt *time.Time,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(id) == "" {
		return types.ErrOntologyDatabaseNotFound
	}
	if !types.IsValidOntologyCompileStatus(status) {
		return fmt.Errorf("invalid ontology compile status: %q", status)
	}

	updates := map[string]any{
		"compile_status": status,
		"updated_at":     time.Now().UTC(),
	}
	if lastCompiledAt != nil {
		updates["last_compiled_at"] = *lastCompiledAt
	}

	res := r.db.WithContext(ctx).
		Model(&types.OntologyDatabase{}).
		Where("id = ? AND tenant_id = ?", id, tenantID).
		Updates(updates)
	if res.Error != nil {
		return fmt.Errorf("update ontology database compile status: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return types.ErrOntologyDatabaseNotFound
	}
	return nil
}

func (r *ontologyDatabaseRepository) ListScheduledDatabases(ctx context.Context) ([]*types.OntologyDatabase, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	var items []*types.OntologyDatabase
	if err := r.db.WithContext(ctx).
		Where("sync_enabled = ? AND sync_cron <> ''", true).
		Order("created_at ASC, id ASC").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("list scheduled ontology databases: %w", err)
	}
	return items, nil
}

func (r *ontologyDatabaseRepository) UpdateScheduleState(
	ctx context.Context,
	tenantID uint64,
	id string,
	nextSyncAt *time.Time,
	lastScheduledAt *time.Time,
	lastErr string,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(id) == "" {
		return types.ErrOntologyDatabaseNotFound
	}
	updates := map[string]any{
		"last_schedule_error": lastErr,
		"updated_at":          time.Now().UTC(),
	}
	if nextSyncAt != nil {
		updates["next_sync_at"] = nextSyncAt.UTC()
	}
	if lastScheduledAt != nil {
		updates["last_scheduled_compile_at"] = lastScheduledAt.UTC()
	}
	res := r.db.WithContext(ctx).
		Model(&types.OntologyDatabase{}).
		Where("id = ? AND tenant_id = ?", id, tenantID).
		Updates(updates)
	if res.Error != nil {
		return fmt.Errorf("update ontology database schedule state: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return types.ErrOntologyDatabaseNotFound
	}
	return nil
}

func (r *ontologyDatabaseRepository) Delete(ctx context.Context, tenantID uint64, id string) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(id) == "" {
		return types.ErrOntologyDatabaseNotFound
	}
	res := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenantID).
		Delete(&types.OntologyDatabase{})
	if res.Error != nil {
		return fmt.Errorf("delete ontology database: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return types.ErrOntologyDatabaseNotFound
	}
	return nil
}

func isOntologyUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "23505") ||
		strings.Contains(msg, "duplicate") ||
		strings.Contains(msg, "unique constraint")
}

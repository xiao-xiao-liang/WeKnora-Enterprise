package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ontologySemanticRepository struct {
	db *gorm.DB
}

// NewOntologySemanticRepository 创建基于 PostgreSQL 的语义本体产物持久化与查询仓储。
// 非 PostgreSQL（如 SQLite Lite）环境下安全降级并返回 ErrOntologyUnavailable。
func NewOntologySemanticRepository(db *gorm.DB) interfaces.OntologySemanticRepository {
	return &ontologySemanticRepository{db: db}
}

func (r *ontologySemanticRepository) IsAvailable() bool {
	return isOntologyPostgresDB(r.db)
}

func (r *ontologySemanticRepository) HasNonFallbackTermForTable(
	ctx context.Context,
	tenantID uint64,
	tableID string,
) (bool, error) {
	if !r.IsAvailable() {
		return false, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(tableID) == "" {
		return false, nil
	}
	var count int64
	err := r.db.WithContext(ctx).
		Table("ont_table_terms AS tt").
		Joins("JOIN ont_terms AS t ON t.id = tt.term_id").
		Where("tt.tenant_id = ? AND tt.table_id = ? AND t.tenant_id = ? AND t.generation_status <> ?",
			tenantID, tableID, tenantID, types.OntologyTermStatusFallback).
		Count(&count).Error
	if err != nil {
		return false, fmt.Errorf("check non-fallback terms for table: %w", err)
	}
	return count > 0, nil
}

func (r *ontologySemanticRepository) ResetTableUncertifiedSemantics(
	ctx context.Context,
	tenantID uint64,
	databaseID, tableID string,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" || strings.TrimSpace(tableID) == "" {
		return errors.New("tenant_id, database_id and table_id are required")
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		colSubquery := tx.Model(&types.OntologyColumn{}).
			Select("id").
			Where("tenant_id = ? AND database_id = ? AND table_id = ?", tenantID, databaseID, tableID)

		if err := tx.
			Where("tenant_id = ? AND database_id = ? AND certified = FALSE AND column_id IN (?)",
				tenantID, databaseID, colSubquery).
			Delete(&types.OntologyColumnAttribute{}).Error; err != nil {
			return fmt.Errorf("delete uncertified column attributes: %w", err)
		}

		if err := tx.Exec(
			`DELETE FROM ont_table_terms
			 WHERE tenant_id = ? AND table_id = ?
			   AND term_id IN (
			       SELECT id FROM ont_terms
			       WHERE tenant_id = ? AND database_id = ? AND certified = FALSE
			   )`,
			tenantID, tableID, tenantID, databaseID,
		).Error; err != nil {
			return fmt.Errorf("delete uncertified table-term links: %w", err)
		}

		if err := tx.Exec(
			`DELETE FROM ont_terms
			 WHERE tenant_id = ? AND database_id = ? AND certified = FALSE
			   AND NOT EXISTS (
			       SELECT 1 FROM ont_table_terms tt
			       WHERE tt.tenant_id = ont_terms.tenant_id AND tt.term_id = ont_terms.id
			   )`,
			tenantID, databaseID,
		).Error; err != nil {
			return fmt.Errorf("delete orphan uncertified terms: %w", err)
		}
		return nil
	})
}

func (r *ontologySemanticRepository) SetTableJunctionFlag(
	ctx context.Context,
	tenantID uint64,
	tableID string,
	isJunction bool,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(tableID) == "" {
		return errors.New("tenant_id and table_id are required")
	}
	err := r.db.WithContext(ctx).
		Model(&types.OntologyTable{}).
		Where("tenant_id = ? AND id = ?", tenantID, tableID).
		Updates(map[string]any{
			"is_junction_table": isJunction,
			"updated_at":        time.Now().UTC(),
		}).Error
	if err != nil {
		return fmt.Errorf("set table junction flag: %w", err)
	}
	return nil
}

func (r *ontologySemanticRepository) UpdateColumnSemantics(
	ctx context.Context,
	tenantID uint64,
	columnID, description string,
	isNotUseful bool,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(columnID) == "" {
		return errors.New("tenant_id and column_id are required")
	}
	err := r.db.WithContext(ctx).
		Model(&types.OntologyColumn{}).
		Where("tenant_id = ? AND id = ?", tenantID, columnID).
		Updates(map[string]any{
			"description":   gorm.Expr("CASE WHEN description_certified THEN description ELSE ? END", description),
			"is_not_useful": isNotUseful,
			"updated_at":    time.Now().UTC(),
		}).Error
	if err != nil {
		return fmt.Errorf("update column semantics: %w", err)
	}
	return nil
}

func (r *ontologySemanticRepository) UpsertTableTerm(
	ctx context.Context,
	tableID string,
	term *types.OntologyTerm,
) (*types.OntologyTerm, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if term == nil || term.TenantID == 0 || strings.TrimSpace(term.DatabaseID) == "" ||
		strings.TrimSpace(term.Name) == "" || strings.TrimSpace(tableID) == "" {
		return nil, errors.New("table_id and term with tenant_id, database_id, name are required")
	}

	now := time.Now().UTC()
	var persisted types.OntologyTerm

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing types.OntologyTerm
		findErr := tx.
			Where("tenant_id = ? AND database_id = ? AND name = ?", term.TenantID, term.DatabaseID, term.Name).
			First(&existing).Error
		switch {
		case findErr == nil:
			persisted = existing
			if !existing.Certified {
				displayName := term.DisplayName
				if strings.TrimSpace(displayName) == "" {
					displayName = existing.DisplayName
				}
				status := term.GenerationStatus
				if strings.TrimSpace(status) == "" {
					status = types.OntologyTermStatusGenerated
				}
				synonyms := term.Synonyms
				if synonyms == nil {
					synonyms = types.OntologyStringList{}
				}
				if err := tx.Model(&types.OntologyTerm{}).
					Where("tenant_id = ? AND id = ? AND certified = FALSE", term.TenantID, existing.ID).
					Updates(map[string]any{
						"display_name":      displayName,
						"description":       term.Description,
						"synonyms":          synonyms,
						"generation_status": status,
						"updated_at":        now,
					}).Error; err != nil {
					return fmt.Errorf("update ontology term: %w", err)
				}
				persisted.DisplayName = displayName
				persisted.Description = term.Description
				persisted.Synonyms = synonyms
				persisted.GenerationStatus = status
				persisted.UpdatedAt = now
			}
		case errors.Is(findErr, gorm.ErrRecordNotFound):
			persisted = *term
			if strings.TrimSpace(persisted.ID) == "" {
				persisted.ID = uuid.NewString()
			}
			if persisted.Synonyms == nil {
				persisted.Synonyms = types.OntologyStringList{}
			}
			if strings.TrimSpace(persisted.GenerationStatus) == "" {
				persisted.GenerationStatus = types.OntologyTermStatusGenerated
			}
			if persisted.CreatedAt.IsZero() {
				persisted.CreatedAt = now
			}
			persisted.UpdatedAt = now
			if err := tx.Create(&persisted).Error; err != nil {
				return fmt.Errorf("create ontology term: %w", err)
			}
		default:
			return fmt.Errorf("query existing ontology term: %w", findErr)
		}

		link := &types.OntologyTableTerm{
			TenantID: persisted.TenantID,
			TableID:  tableID,
			TermID:   persisted.ID,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "table_id"}, {Name: "term_id"}},
			DoNothing: true,
		}).Create(link).Error; err != nil {
			return fmt.Errorf("link table term: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &persisted, nil
}

func (r *ontologySemanticRepository) UpsertColumnAttribute(
	ctx context.Context,
	attr *types.OntologyColumnAttribute,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if attr == nil || attr.TenantID == 0 || strings.TrimSpace(attr.DatabaseID) == "" ||
		strings.TrimSpace(attr.TermID) == "" || strings.TrimSpace(attr.ColumnID) == "" || strings.TrimSpace(attr.Name) == "" {
		return errors.New("column attribute requires tenant_id, database_id, term_id, column_id and name")
	}

	now := time.Now().UTC()
	row := *attr
	if strings.TrimSpace(row.ID) == "" {
		row.ID = uuid.NewString()
	}
	if row.CreatedAt.IsZero() {
		row.CreatedAt = now
	}
	row.UpdatedAt = now

	err := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "term_id"}, {Name: "column_id"}},
			DoUpdates: clause.Assignments(map[string]any{
				"name":        gorm.Expr("CASE WHEN ont_column_attributes.certified THEN ont_column_attributes.name ELSE EXCLUDED.name END"),
				"description": gorm.Expr("CASE WHEN ont_column_attributes.certified THEN ont_column_attributes.description ELSE CASE WHEN EXCLUDED.description <> '' THEN EXCLUDED.description ELSE ont_column_attributes.description END END"),
				"updated_at":  now,
			}),
		}).
		Create(&row).Error
	if err != nil {
		return fmt.Errorf("upsert column attribute: %w", err)
	}
	return nil
}

func (r *ontologySemanticRepository) ListTerms(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
) ([]*types.OntologyTerm, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return []*types.OntologyTerm{}, nil
	}
	var items []*types.OntologyTerm
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
		Order("name ASC").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("list ontology terms: %w", err)
	}
	return items, nil
}

func (r *ontologySemanticRepository) ListTableTerms(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
) ([]*types.OntologyTableTerm, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return []*types.OntologyTableTerm{}, nil
	}
	var items []*types.OntologyTableTerm
	err := r.db.WithContext(ctx).
		Table("ont_table_terms AS tt").
		Select("tt.tenant_id, tt.table_id, tt.term_id").
		Joins("JOIN ont_terms AS t ON t.id = tt.term_id").
		Where("tt.tenant_id = ? AND t.tenant_id = ? AND t.database_id = ?", tenantID, tenantID, databaseID).
		Order("tt.table_id ASC, tt.term_id ASC").
		Scan(&items).Error
	if err != nil {
		return nil, fmt.Errorf("list ontology table terms: %w", err)
	}
	return items, nil
}

func (r *ontologySemanticRepository) ListColumnAttributes(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
) ([]*types.OntologyColumnAttribute, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return []*types.OntologyColumnAttribute{}, nil
	}
	var items []*types.OntologyColumnAttribute
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
		Order("name ASC, id ASC").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("list ontology column attributes: %w", err)
	}
	return items, nil
}

func (r *ontologySemanticRepository) UpdateColumnAttributeDescription(
	ctx context.Context,
	tenantID uint64,
	attrID, description string,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(attrID) == "" {
		return errors.New("tenant_id and attribute_id are required")
	}
	err := r.db.WithContext(ctx).
		Model(&types.OntologyColumnAttribute{}).
		Where("tenant_id = ? AND id = ? AND certified = FALSE", tenantID, attrID).
		Updates(map[string]any{
			"description": description,
			"updated_at":  time.Now().UTC(),
		}).Error
	if err != nil {
		return fmt.Errorf("update column attribute description: %w", err)
	}
	return nil
}

func (r *ontologySemanticRepository) ListTermFamilies(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
) ([]*types.OntologyTermFamily, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return []*types.OntologyTermFamily{}, nil
	}
	var items []*types.OntologyTermFamily
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
		Order("name ASC").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("list ontology term families: %w", err)
	}
	return items, nil
}

func (r *ontologySemanticRepository) ReplaceTermFamilies(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	families []*types.OntologyTermFamily,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return errors.New("tenant_id and database_id are required")
	}
	now := time.Now().UTC()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.
			Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
			Delete(&types.OntologyTermFamily{}).Error; err != nil {
			return fmt.Errorf("clear ontology term families: %w", err)
		}
		if len(families) == 0 {
			return nil
		}
		rows := make([]*types.OntologyTermFamily, 0, len(families))
		for _, fam := range families {
			if fam == nil || strings.TrimSpace(fam.Name) == "" {
				continue
			}
			cp := *fam
			cp.TenantID = tenantID
			cp.DatabaseID = databaseID
			if strings.TrimSpace(cp.ID) == "" {
				cp.ID = uuid.NewString()
			}
			if cp.TermIDs == nil {
				cp.TermIDs = types.OntologyStringList{}
			}
			if cp.CreatedAt.IsZero() {
				cp.CreatedAt = now
			}
			cp.UpdatedAt = now
			rows = append(rows, &cp)
		}
		if len(rows) == 0 {
			return nil
		}
		if err := tx.CreateInBatches(rows, 100).Error; err != nil {
			return fmt.Errorf("insert ontology term families: %w", err)
		}
		return nil
	})
}

func (r *ontologySemanticRepository) ListSemanticFKs(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
) ([]*types.OntologySemanticFK, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return []*types.OntologySemanticFK{}, nil
	}
	var items []*types.OntologySemanticFK
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
		Order("is_default_join DESC, source_type ASC, id ASC").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("list ontology semantic fks: %w", err)
	}
	return items, nil
}

func (r *ontologySemanticRepository) ReplaceSemanticFKs(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	fks []*types.OntologySemanticFK,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return errors.New("tenant_id and database_id are required")
	}
	now := time.Now().UTC()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.
			Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
			Delete(&types.OntologySemanticFK{}).Error; err != nil {
			return fmt.Errorf("clear ontology semantic fks: %w", err)
		}
		if len(fks) == 0 {
			return nil
		}
		rows := make([]*types.OntologySemanticFK, 0, len(fks))
		for _, fk := range fks {
			if fk == nil || strings.TrimSpace(fk.SourceColumnID) == "" || strings.TrimSpace(fk.TargetColumnID) == "" {
				continue
			}
			cp := *fk
			cp.TenantID = tenantID
			cp.DatabaseID = databaseID
			if strings.TrimSpace(cp.ID) == "" {
				cp.ID = uuid.NewString()
			}
			if strings.TrimSpace(cp.SourceType) == "" {
				cp.SourceType = types.OntologyFKSourceDeclared
			}
			if cp.CreatedAt.IsZero() {
				cp.CreatedAt = now
			}
			cp.UpdatedAt = now
			rows = append(rows, &cp)
		}
		if len(rows) == 0 {
			return nil
		}
		if err := tx.CreateInBatches(rows, 100).Error; err != nil {
			return fmt.Errorf("insert ontology semantic fks: %w", err)
		}
		return nil
	})
}

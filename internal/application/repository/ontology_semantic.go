package repository

import (
	"context"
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
			       SELECT t.id FROM ont_terms t
			       WHERE t.tenant_id = ? AND t.database_id = ? AND t.certified = FALSE
			         AND NOT EXISTS (
			             SELECT 1 FROM ont_sql_attributes sa
			             WHERE sa.tenant_id = t.tenant_id AND sa.term_id = t.id
			         )
			         AND NOT EXISTS (
			             SELECT 1 FROM ont_column_attributes ca
			             WHERE ca.tenant_id = t.tenant_id AND ca.term_id = t.id AND ca.certified = TRUE
			         )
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
			   )
			   AND NOT EXISTS (
			       SELECT 1 FROM ont_sql_attributes sa
			       WHERE sa.tenant_id = ont_terms.tenant_id AND sa.term_id = ont_terms.id
			   )
			   AND NOT EXISTS (
			       SELECT 1 FROM ont_column_attributes ca
			       WHERE ca.tenant_id = ont_terms.tenant_id AND ca.term_id = ont_terms.id AND ca.certified = TRUE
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
			"is_junction_table": gorm.Expr("CASE WHEN description_certified THEN is_junction_table ELSE ? END", isJunction),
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
			"is_not_useful": gorm.Expr("CASE WHEN description_certified THEN is_not_useful ELSE ? END", isNotUseful),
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
		var certifiedRows []*types.OntologyTermFamily
		if err := tx.
			Where("tenant_id = ? AND database_id = ? AND certified = TRUE", tenantID, databaseID).
			Find(&certifiedRows).Error; err != nil {
			return fmt.Errorf("load certified ontology term families: %w", err)
		}
		certifiedIDs := make(map[string]struct{}, len(certifiedRows))
		certifiedNames := make(map[string]struct{}, len(certifiedRows))
		for _, cf := range certifiedRows {
			if cf == nil {
				continue
			}
			if id := strings.TrimSpace(cf.ID); id != "" {
				certifiedIDs[id] = struct{}{}
			}
			if name := strings.TrimSpace(cf.Name); name != "" {
				certifiedNames[name] = struct{}{}
			}
		}

		if err := tx.
			Where("tenant_id = ? AND database_id = ? AND certified = FALSE", tenantID, databaseID).
			Delete(&types.OntologyTermFamily{}).Error; err != nil {
			return fmt.Errorf("clear uncertified ontology term families: %w", err)
		}
		if len(families) == 0 {
			return nil
		}
		rows := make([]*types.OntologyTermFamily, 0, len(families))
		seenNames := make(map[string]struct{}, len(families))
		for _, fam := range families {
			if fam == nil || fam.Certified {
				continue
			}
			name := strings.TrimSpace(fam.Name)
			if name == "" {
				continue
			}
			if _, ok := certifiedNames[name]; ok {
				continue
			}
			if _, ok := seenNames[name]; ok {
				continue
			}
			if id := strings.TrimSpace(fam.ID); id != "" {
				if _, ok := certifiedIDs[id]; ok {
					continue
				}
			}
			seenNames[name] = struct{}{}

			cp := *fam
			cp.TenantID = tenantID
			cp.DatabaseID = databaseID
			cp.Name = name
			cp.Certified = false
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
	undirectedKey := func(a, b string) string {
		if a <= b {
			return a + "\x00" + b
		}
		return b + "\x00" + a
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 严格按全局无死锁锁序执行：先查询库内既有外键列对并与输入 fks 合并，
		// 按升序获取全部涉及的无序表对咨询锁，与 AcceptCandidateAsSemanticFK / CreateSemanticFK / UpdateSemanticFK 完全串行化。
		var existingColPairs []struct {
			SourceColumnID string `gorm:"column:source_column_id"`
			TargetColumnID string `gorm:"column:target_column_id"`
		}
		if err := tx.Model(&types.OntologySemanticFK{}).
			Select("source_column_id", "target_column_id").
			Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
			Find(&existingColPairs).Error; err != nil {
			return fmt.Errorf("load existing semantic fk pairs for lock: %w", err)
		}

		allColIDs := make([]string, 0, (len(existingColPairs)+len(fks))*2)
		for _, p := range existingColPairs {
			allColIDs = append(allColIDs, p.SourceColumnID, p.TargetColumnID)
		}
		for _, fk := range fks {
			if fk == nil {
				continue
			}
			allColIDs = append(allColIDs, fk.SourceColumnID, fk.TargetColumnID)
		}

		colTableMap, err := lookupColumnTableMapInTx(tx, tenantID, databaseID, allColIDs)
		if err != nil {
			return err
		}
		lockKeySet := make(map[int64]struct{})
		for _, p := range existingColPairs {
			srcTbl := colTableMap[strings.TrimSpace(p.SourceColumnID)]
			tgtTbl := colTableMap[strings.TrimSpace(p.TargetColumnID)]
			if srcTbl != "" && tgtTbl != "" {
				lockKeySet[defaultJoinPairLockKey(tenantID, databaseID, srcTbl, tgtTbl)] = struct{}{}
			}
		}
		for _, fk := range fks {
			if fk == nil {
				continue
			}
			srcTbl := colTableMap[strings.TrimSpace(fk.SourceColumnID)]
			tgtTbl := colTableMap[strings.TrimSpace(fk.TargetColumnID)]
			if srcTbl != "" && tgtTbl != "" {
				lockKeySet[defaultJoinPairLockKey(tenantID, databaseID, srcTbl, tgtTbl)] = struct{}{}
			}
		}
		if len(lockKeySet) > 0 {
			lockKeys := make([]int64, 0, len(lockKeySet))
			for k := range lockKeySet {
				lockKeys = append(lockKeys, k)
			}
			sort.Slice(lockKeys, func(i, j int) bool { return lockKeys[i] < lockKeys[j] })
			for _, k := range lockKeys {
				if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", k).Error; err != nil {
					return fmt.Errorf("acquire default join advisory lock in replace semantic fks: %w", err)
				}
			}
		}

		// 将活跃的默认外键（is_default_join = TRUE）一并纳入受保护集合，
		// 严禁陈旧编译结果删除或替换用户刚设为默认但尚未认证的外键。
		var protectedRows []*types.OntologySemanticFK
		if err := tx.
			Where("tenant_id = ? AND database_id = ? AND (source_type = ? OR certified = TRUE OR is_rejected = TRUE OR is_default_join = TRUE)",
				tenantID, databaseID, types.OntologyFKSourceManual).
			Find(&protectedRows).Error; err != nil {
			return fmt.Errorf("load protected ontology semantic fks: %w", err)
		}
		protectedByDir := make(map[string]*types.OntologySemanticFK, len(protectedRows))
		rejectedUndirected := make(map[string]struct{})
		protectedDefaultPairs := make(map[string]bool)
		for _, pf := range protectedRows {
			if pf == nil {
				continue
			}
			src := strings.TrimSpace(pf.SourceColumnID)
			tgt := strings.TrimSpace(pf.TargetColumnID)
			if src == "" || tgt == "" {
				continue
			}
			protectedByDir[src+"\x00"+tgt] = pf
			if pf.IsRejected {
				rejectedUndirected[undirectedKey(src, tgt)] = struct{}{}
			}
			if pf.IsDefaultJoin && !pf.IsRejected {
				srcTbl := colTableMap[src]
				tgtTbl := colTableMap[tgt]
				if srcTbl != "" && tgtTbl != "" {
					protectedDefaultPairs[canonicalTablePairKey(srcTbl, tgtTbl)] = true
				}
			}
		}

		if err := tx.
			Where("tenant_id = ? AND database_id = ? AND source_type <> ? AND certified = FALSE AND is_rejected = FALSE AND is_default_join = FALSE",
				tenantID, databaseID, types.OntologyFKSourceManual).
			Delete(&types.OntologySemanticFK{}).Error; err != nil {
			return fmt.Errorf("clear unlocked ontology semantic fks: %w", err)
		}
		if len(fks) == 0 {
			return nil
		}
		rows := make([]*types.OntologySemanticFK, 0, len(fks))
		seenDirected := make(map[string]struct{}, len(fks))
		defaultUpdates := make(map[string]bool)
		for _, fk := range fks {
			if fk == nil {
				continue
			}
			src := strings.TrimSpace(fk.SourceColumnID)
			tgt := strings.TrimSpace(fk.TargetColumnID)
			if src == "" || tgt == "" {
				continue
			}
			srcType := strings.TrimSpace(fk.SourceType)
			if srcType == "" {
				srcType = types.OntologyFKSourceDeclared
			}
			srcTbl := colTableMap[src]
			tgtTbl := colTableMap[tgt]
			pairKey := ""
			if srcTbl != "" && tgtTbl != "" {
				pairKey = canonicalTablePairKey(srcTbl, tgtTbl)
			}
			dirKey := src + "\x00" + tgt
			if pf, ok := protectedByDir[dirKey]; ok {
				// 并发安全：绝不把用户刚置为 true 的受保护默认 join 降级回 false；
				// 仅当数据库最新态尚未为该表对指定受保护默认 join 时，才允许从 false 提升为 true。
				if !pf.IsRejected && !fk.IsRejected &&
					strings.TrimSpace(pf.ID) != "" &&
					strings.TrimSpace(fk.ID) == strings.TrimSpace(pf.ID) &&
					!pf.IsDefaultJoin && fk.IsDefaultJoin &&
					(pairKey == "" || !protectedDefaultPairs[pairKey]) {
					defaultUpdates[pf.ID] = true
					if pairKey != "" {
						protectedDefaultPairs[pairKey] = true
					}
				}
				continue
			}
			if srcType == types.OntologyFKSourceManual || fk.Certified || fk.IsRejected {
				continue
			}
			if _, ok := rejectedUndirected[undirectedKey(src, tgt)]; ok {
				continue
			}
			if _, ok := seenDirected[dirKey]; ok {
				continue
			}
			seenDirected[dirKey] = struct{}{}

			cp := *fk
			cp.TenantID = tenantID
			cp.DatabaseID = databaseID
			cp.SourceColumnID = src
			cp.TargetColumnID = tgt
			cp.SourceType = srcType
			cp.Certified = false
			cp.IsRejected = false
			if cp.IsDefaultJoin && pairKey != "" {
				if protectedDefaultPairs[pairKey] {
					cp.IsDefaultJoin = false
				} else {
					protectedDefaultPairs[pairKey] = true
				}
			}
			if strings.TrimSpace(cp.ID) == "" {
				cp.ID = uuid.NewString()
			}
			if cp.CreatedAt.IsZero() {
				cp.CreatedAt = now
			}
			cp.UpdatedAt = now
			rows = append(rows, &cp)
		}
		if len(defaultUpdates) > 0 {
			updateIDs := make([]string, 0, len(defaultUpdates))
			for id := range defaultUpdates {
				updateIDs = append(updateIDs, id)
			}
			sort.Strings(updateIDs)
			for _, id := range updateIDs {
				if err := tx.Model(&types.OntologySemanticFK{}).
					Where("tenant_id = ? AND database_id = ? AND id = ? AND is_rejected = FALSE",
						tenantID, databaseID, id).
					Updates(map[string]any{
						"is_default_join": defaultUpdates[id],
						"updated_at":      now,
					}).Error; err != nil {
					return fmt.Errorf("update protected semantic fk default join: %w", err)
				}
			}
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

func (r *ontologySemanticRepository) ListSQLAttributes(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
) ([]*types.OntologySQLAttribute, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 || strings.TrimSpace(databaseID) == "" {
		return []*types.OntologySQLAttribute{}, nil
	}
	var items []*types.OntologySQLAttribute
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, databaseID).
		Order("name ASC, id ASC").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("list ontology sql attributes: %w", err)
	}
	return items, nil
}

func (r *ontologySemanticRepository) GetTermByID(
	ctx context.Context,
	tenantID uint64,
	databaseID, termID string,
) (*types.OntologyTerm, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(termID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	var item types.OntologyTerm
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology term by id: %w", err)
	}
	return &item, nil
}

func (r *ontologySemanticRepository) UpdateTermGovernance(
	ctx context.Context,
	tenantID uint64,
	databaseID, termID string,
	displayName *string,
	description *string,
	synonyms *[]string,
	certified *bool,
) (*types.OntologyTerm, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(termID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	updates := map[string]any{
		"updated_at": time.Now().UTC(),
	}
	if displayName != nil {
		updates["display_name"] = *displayName
	}
	if description != nil {
		updates["description"] = *description
	}
	if synonyms != nil {
		list := types.OntologyStringList{}
		if len(*synonyms) > 0 {
			list = types.OntologyStringList(append([]string(nil), (*synonyms)...))
		}
		updates["synonyms"] = list
	}
	if certified != nil {
		updates["certified"] = *certified
	}

	res := r.db.WithContext(ctx).
		Model(&types.OntologyTerm{}).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		Updates(updates)
	if res.Error != nil {
		return nil, fmt.Errorf("update ontology term governance: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, types.ErrOntologyObjectNotFound
	}

	var updated types.OntologyTerm
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&updated).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reload ontology term after governance update: %w", err)
	}
	return &updated, nil
}

func (r *ontologySemanticRepository) GetColumnAttributeByID(
	ctx context.Context,
	tenantID uint64,
	databaseID, attrID string,
) (*types.OntologyColumnAttribute, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(attrID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	var item types.OntologyColumnAttribute
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology column attribute by id: %w", err)
	}
	return &item, nil
}

func (r *ontologySemanticRepository) UpdateColumnAttributeGovernance(
	ctx context.Context,
	tenantID uint64,
	databaseID, attrID string,
	name *string,
	description *string,
	certified *bool,
) (*types.OntologyColumnAttribute, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(attrID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	updates := map[string]any{
		"updated_at": time.Now().UTC(),
	}
	if name != nil {
		updates["name"] = *name
	}
	if description != nil {
		updates["description"] = *description
	}
	if certified != nil {
		updates["certified"] = *certified
	}

	res := r.db.WithContext(ctx).
		Model(&types.OntologyColumnAttribute{}).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		Updates(updates)
	if res.Error != nil {
		return nil, fmt.Errorf("update ontology column attribute governance: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, types.ErrOntologyObjectNotFound
	}

	var updated types.OntologyColumnAttribute
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&updated).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reload ontology column attribute after governance update: %w", err)
	}
	return &updated, nil
}

func (r *ontologySemanticRepository) GetTermFamilyByID(
	ctx context.Context,
	tenantID uint64,
	databaseID, familyID string,
) (*types.OntologyTermFamily, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(familyID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	var item types.OntologyTermFamily
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology term family by id: %w", err)
	}
	return &item, nil
}

func (r *ontologySemanticRepository) CreateTermFamily(
	ctx context.Context,
	family *types.OntologyTermFamily,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if family == nil || family.TenantID == 0 || strings.TrimSpace(family.DatabaseID) == "" || strings.TrimSpace(family.Name) == "" {
		return errors.New("term family requires tenant_id, database_id and name")
	}
	now := time.Now().UTC()
	if strings.TrimSpace(family.ID) == "" {
		family.ID = uuid.NewString()
	}
	if family.TermIDs == nil {
		family.TermIDs = types.OntologyStringList{}
	}
	if family.CreatedAt.IsZero() {
		family.CreatedAt = now
	}
	family.UpdatedAt = now
	if err := r.db.WithContext(ctx).Create(family).Error; err != nil {
		if isOntologyUniqueViolation(err) {
			return types.ErrOntologyTermFamilyConflict
		}
		return fmt.Errorf("create ontology term family: %w", err)
	}
	return nil
}

func (r *ontologySemanticRepository) UpdateTermFamily(
	ctx context.Context,
	tenantID uint64,
	databaseID, familyID string,
	name *string,
	pattern *string,
	termIDs *[]string,
	certified *bool,
) (*types.OntologyTermFamily, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(familyID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	updates := map[string]any{
		"updated_at": time.Now().UTC(),
	}
	if name != nil {
		updates["name"] = *name
	}
	if pattern != nil {
		updates["pattern"] = *pattern
	}
	if termIDs != nil {
		list := types.OntologyStringList{}
		if len(*termIDs) > 0 {
			list = types.OntologyStringList(append([]string(nil), (*termIDs)...))
		}
		updates["term_ids"] = list
	}
	if certified != nil {
		updates["certified"] = *certified
	}

	res := r.db.WithContext(ctx).
		Model(&types.OntologyTermFamily{}).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		Updates(updates)
	if res.Error != nil {
		if isOntologyUniqueViolation(res.Error) {
			return nil, types.ErrOntologyTermFamilyConflict
		}
		return nil, fmt.Errorf("update ontology term family: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, types.ErrOntologyObjectNotFound
	}

	var updated types.OntologyTermFamily
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&updated).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reload ontology term family after update: %w", err)
	}
	return &updated, nil
}

func (r *ontologySemanticRepository) DeleteTermFamily(
	ctx context.Context,
	tenantID uint64,
	databaseID, familyID string,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(familyID)
	if tenantID == 0 || dbID == "" || id == "" {
		return types.ErrOntologyObjectNotFound
	}
	res := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		Delete(&types.OntologyTermFamily{})
	if res.Error != nil {
		return fmt.Errorf("delete ontology term family: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return types.ErrOntologyObjectNotFound
	}
	return nil
}

func (r *ontologySemanticRepository) GetSemanticFKByID(
	ctx context.Context,
	tenantID uint64,
	databaseID, fkID string,
) (*types.OntologySemanticFK, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(fkID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	var item types.OntologySemanticFK
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology semantic fk by id: %w", err)
	}
	return &item, nil
}

func (r *ontologySemanticRepository) CreateSemanticFK(
	ctx context.Context,
	fk *types.OntologySemanticFK,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if fk == nil || fk.TenantID == 0 || strings.TrimSpace(fk.DatabaseID) == "" ||
		strings.TrimSpace(fk.SourceColumnID) == "" || strings.TrimSpace(fk.TargetColumnID) == "" {
		return errors.New("semantic fk requires tenant_id, database_id, source_column_id and target_column_id")
	}
	now := time.Now().UTC()
	if strings.TrimSpace(fk.ID) == "" {
		fk.ID = uuid.NewString()
	}
	if strings.TrimSpace(fk.SourceType) == "" {
		fk.SourceType = types.OntologyFKSourceManual
	}
	if fk.CreatedAt.IsZero() {
		fk.CreatedAt = now
	}
	fk.UpdatedAt = now
	if !fk.IsDefaultJoin {
		if err := r.db.WithContext(ctx).Create(fk).Error; err != nil {
			if isOntologyUniqueViolation(err) {
				return types.ErrOntologySemanticFKConflict
			}
			return fmt.Errorf("create ontology semantic fk: %w", err)
		}
		return nil
	}

	// 默认外键创建必须在单事务内获取与挖掘采纳一致的按表对咨询锁，并先清理竞争默认 join 再插入。
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		srcTblID, tgtTblID, err := lookupColumnTablePairInTx(tx, fk.TenantID, fk.DatabaseID, fk.SourceColumnID, fk.TargetColumnID)
		if err != nil {
			return err
		}
		if srcTblID != "" && tgtTblID != "" {
			if err := acquireDefaultJoinPairLockInTx(tx, fk.TenantID, fk.DatabaseID, srcTblID, tgtTblID); err != nil {
				return err
			}
			if err := clearCompetingDefaultJoinsInTx(tx, fk.TenantID, fk.DatabaseID, "", srcTblID, tgtTblID, now); err != nil {
				return err
			}
		}
		if err := tx.Create(fk).Error; err != nil {
			if isOntologyUniqueViolation(err) {
				return types.ErrOntologySemanticFKConflict
			}
			return fmt.Errorf("create ontology semantic fk: %w", err)
		}
		return nil
	})
}

func (r *ontologySemanticRepository) UpdateSemanticFK(
	ctx context.Context,
	tenantID uint64,
	databaseID, fkID string,
	isDefaultJoin *bool,
	certified *bool,
	isRejected *bool,
) (*types.OntologySemanticFK, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(fkID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	now := time.Now().UTC()
	updates := map[string]any{
		"updated_at": now,
	}
	if isDefaultJoin != nil {
		updates["is_default_join"] = *isDefaultJoin
	}
	if certified != nil {
		updates["certified"] = *certified
	}
	if isRejected != nil {
		updates["is_rejected"] = *isRejected
		if *isRejected {
			updates["is_default_join"] = false
		}
	}

	settingDefault := isDefaultJoin != nil && *isDefaultJoin && (isRejected == nil || !*isRejected)
	if !settingDefault {
		res := r.db.WithContext(ctx).
			Model(&types.OntologySemanticFK{}).
			Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
			Updates(updates)
		if res.Error != nil {
			return nil, fmt.Errorf("update ontology semantic fk: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return nil, types.ErrOntologyObjectNotFound
		}

		var updated types.OntologySemanticFK
		err := r.db.WithContext(ctx).
			Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
			First(&updated).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, types.ErrOntologyObjectNotFound
		}
		if err != nil {
			return nil, fmt.Errorf("reload ontology semantic fk after update: %w", err)
		}
		return &updated, nil
	}

	// 置为默认 join 时，按严格无死锁锁序执行：读取不可变列对 -> 查表对 -> 咨询锁 -> 锁定目标 FK -> 清理竞争默认 join -> 更新目标行。
	var updated types.OntologySemanticFK
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var meta struct {
			SourceColumnID string `gorm:"column:source_column_id"`
			TargetColumnID string `gorm:"column:target_column_id"`
		}
		findErr := tx.Model(&types.OntologySemanticFK{}).
			Select("source_column_id", "target_column_id").
			Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
			First(&meta).Error
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			return types.ErrOntologyObjectNotFound
		}
		if findErr != nil {
			return fmt.Errorf("find semantic fk columns for default join update: %w", findErr)
		}

		srcTblID, tgtTblID, err := lookupColumnTablePairInTx(tx, tenantID, dbID, meta.SourceColumnID, meta.TargetColumnID)
		if err != nil {
			return err
		}
		if srcTblID != "" && tgtTblID != "" {
			if err := acquireDefaultJoinPairLockInTx(tx, tenantID, dbID, srcTblID, tgtTblID); err != nil {
				return err
			}
		}

		var locked types.OntologySemanticFK
		lockErr := tx.
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
			First(&locked).Error
		if errors.Is(lockErr, gorm.ErrRecordNotFound) {
			return types.ErrOntologyObjectNotFound
		}
		if lockErr != nil {
			return fmt.Errorf("lock ontology semantic fk for default join update: %w", lockErr)
		}
		if locked.IsRejected && isRejected == nil {
			return errors.New("cannot set a rejected semantic foreign key as default join")
		}

		if srcTblID != "" && tgtTblID != "" {
			if err := clearCompetingDefaultJoinsInTx(tx, tenantID, dbID, id, srcTblID, tgtTblID, now); err != nil {
				return err
			}
		}

		res := tx.Model(&types.OntologySemanticFK{}).
			Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
			Updates(updates)
		if res.Error != nil {
			return fmt.Errorf("update ontology semantic fk: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return types.ErrOntologyObjectNotFound
		}

		if isDefaultJoin != nil {
			locked.IsDefaultJoin = *isDefaultJoin
		}
		if certified != nil {
			locked.Certified = *certified
		}
		if isRejected != nil {
			locked.IsRejected = *isRejected
			if *isRejected {
				locked.IsDefaultJoin = false
			}
		}
		locked.UpdatedAt = now
		updated = locked
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (r *ontologySemanticRepository) DeleteSemanticFK(
	ctx context.Context,
	tenantID uint64,
	databaseID, fkID string,
) (bool, *types.OntologySemanticFK, error) {
	if !r.IsAvailable() {
		return false, nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(fkID)
	if tenantID == 0 || dbID == "" || id == "" {
		return false, nil, types.ErrOntologyObjectNotFound
	}
	var hardDeleted bool
	var updated *types.OntologySemanticFK
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing types.OntologySemanticFK
		findErr := tx.
			Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
			First(&existing).Error
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			return types.ErrOntologyObjectNotFound
		}
		if findErr != nil {
			return fmt.Errorf("find semantic fk for delete: %w", findErr)
		}

		if existing.SourceType == types.OntologyFKSourceManual {
			res := tx.
				Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
				Delete(&types.OntologySemanticFK{})
			if res.Error != nil {
				return fmt.Errorf("delete manual semantic fk: %w", res.Error)
			}
			if res.RowsAffected == 0 {
				return types.ErrOntologyObjectNotFound
			}
			hardDeleted = true
			return nil
		}

		now := time.Now().UTC()
		res := tx.Model(&types.OntologySemanticFK{}).
			Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
			Updates(map[string]any{
				"is_rejected":     true,
				"is_default_join": false,
				"updated_at":      now,
			})
		if res.Error != nil {
			return fmt.Errorf("soft reject semantic fk: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return types.ErrOntologyObjectNotFound
		}
		existing.IsRejected = true
		existing.IsDefaultJoin = false
		existing.UpdatedAt = now
		updated = &existing
		return nil
	})
	if err != nil {
		return false, nil, err
	}
	return hardDeleted, updated, nil
}

func (r *ontologySemanticRepository) GetSQLAttributeByID(
	ctx context.Context,
	tenantID uint64,
	databaseID, attrID string,
) (*types.OntologySQLAttribute, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(attrID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	var item types.OntologySQLAttribute
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology sql attribute by id: %w", err)
	}
	return &item, nil
}

func (r *ontologySemanticRepository) ListSQLAttributesFiltered(
	ctx context.Context,
	tenantID uint64,
	databaseID, termID, certifiedFilter, search string,
	page, pageSize int,
) ([]*types.OntologySQLAttribute, int, error) {
	if !r.IsAvailable() {
		return nil, 0, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	if tenantID == 0 || dbID == "" {
		return []*types.OntologySQLAttribute{}, 0, nil
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}

	q := r.db.WithContext(ctx).
		Model(&types.OntologySQLAttribute{}).
		Where("tenant_id = ? AND database_id = ?", tenantID, dbID)

	if trimmedTermID := strings.TrimSpace(termID); trimmedTermID != "" {
		q = q.Where("term_id = ?", trimmedTermID)
	}
	switch strings.ToLower(strings.TrimSpace(certifiedFilter)) {
	case "certified":
		q = q.Where("certified = ?", true)
	case "draft":
		q = q.Where("certified = ?", false)
	}
	if trimmedSearch := strings.ToLower(strings.TrimSpace(search)); trimmedSearch != "" {
		pattern := "%" + escapeSQLAttributeLikePattern(trimmedSearch) + "%"
		q = q.Where(
			`LOWER(name) LIKE ? ESCAPE '\' OR LOWER(description) LIKE ? ESCAPE '\' OR LOWER(sql_expression) LIKE ? ESCAPE '\'`,
			pattern, pattern, pattern,
		)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count ontology sql attributes: %w", err)
	}

	var items []*types.OntologySQLAttribute
	if err := q.
		Order("certified DESC, name ASC, id ASC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&items).Error; err != nil {
		return nil, 0, fmt.Errorf("list filtered ontology sql attributes: %w", err)
	}
	return items, int(total), nil
}

func (r *ontologySemanticRepository) CreateSQLAttribute(
	ctx context.Context,
	attr *types.OntologySQLAttribute,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if attr == nil || attr.TenantID == 0 || strings.TrimSpace(attr.DatabaseID) == "" ||
		strings.TrimSpace(attr.TermID) == "" || strings.TrimSpace(attr.Name) == "" ||
		strings.TrimSpace(attr.SQLExpression) == "" {
		return errors.New("sql attribute requires tenant_id, database_id, term_id, name and sql_expression")
	}
	now := time.Now().UTC()
	if strings.TrimSpace(attr.ID) == "" {
		attr.ID = uuid.NewString()
	}
	if attr.CreatedAt.IsZero() {
		attr.CreatedAt = now
	}
	attr.UpdatedAt = now
	if err := r.db.WithContext(ctx).Create(attr).Error; err != nil {
		if isOntologyUniqueViolation(err) {
			return types.ErrOntologySQLAttributeConflict
		}
		return fmt.Errorf("create ontology sql attribute: %w", err)
	}
	return nil
}

func (r *ontologySemanticRepository) UpdateSQLAttribute(
	ctx context.Context,
	tenantID uint64,
	databaseID, attrID string,
	termID, name, description, sqlExpression *string,
	certified *bool,
) (*types.OntologySQLAttribute, error) {
	if !r.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(attrID)
	if tenantID == 0 || dbID == "" || id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	updates := map[string]any{
		"updated_at": time.Now().UTC(),
	}
	if termID != nil {
		updates["term_id"] = *termID
	}
	if name != nil {
		updates["name"] = *name
	}
	if description != nil {
		updates["description"] = *description
	}
	if sqlExpression != nil {
		updates["sql_expression"] = *sqlExpression
	}
	if certified != nil {
		updates["certified"] = *certified
	}

	res := r.db.WithContext(ctx).
		Model(&types.OntologySQLAttribute{}).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		Updates(updates)
	if res.Error != nil {
		if isOntologyUniqueViolation(res.Error) {
			return nil, types.ErrOntologySQLAttributeConflict
		}
		return nil, fmt.Errorf("update ontology sql attribute: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, types.ErrOntologyObjectNotFound
	}

	var updated types.OntologySQLAttribute
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		First(&updated).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reload ontology sql attribute after update: %w", err)
	}
	return &updated, nil
}

func (r *ontologySemanticRepository) DeleteSQLAttribute(
	ctx context.Context,
	tenantID uint64,
	databaseID, attrID string,
) error {
	if !r.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	id := strings.TrimSpace(attrID)
	if tenantID == 0 || dbID == "" || id == "" {
		return types.ErrOntologyObjectNotFound
	}
	res := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND database_id = ?", id, tenantID, dbID).
		Delete(&types.OntologySQLAttribute{})
	if res.Error != nil {
		return fmt.Errorf("delete ontology sql attribute: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return types.ErrOntologyObjectNotFound
	}
	return nil
}

func escapeSQLAttributeLikePattern(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

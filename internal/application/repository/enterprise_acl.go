package repository

import (
	"context"
	"errors"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

var (
	ErrDepartmentNotFound  = errors.New("department not found")
	ErrRankNotFound        = errors.New("rank not found")
	ErrIdentityTagNotFound = errors.New("identity tag not found")
	ErrUserGroupNotFound   = errors.New("user group not found")
)

type enterpriseACLRepository struct {
	db *gorm.DB
}

// NewEnterpriseACLRepository constructs the persistence layer for org hierarchy and resource ACL rules.
func NewEnterpriseACLRepository(db *gorm.DB) interfaces.EnterpriseACLRepository {
	return &enterpriseACLRepository{db: db}
}

// --- Departments ---

func (r *enterpriseACLRepository) CreateDepartment(ctx context.Context, dept *types.Department) error {
	return r.db.WithContext(ctx).Create(dept).Error
}

func (r *enterpriseACLRepository) GetDepartmentByID(ctx context.Context, tenantID uint64, id string) (*types.Department, error) {
	var dept types.Department
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		First(&dept).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDepartmentNotFound
		}
		return nil, err
	}
	return &dept, nil
}

func (r *enterpriseACLRepository) ListDepartments(ctx context.Context, tenantID uint64) ([]*types.Department, error) {
	var depts []*types.Department
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Order("sort_order ASC, created_at ASC").
		Find(&depts).Error; err != nil {
		return nil, err
	}
	return depts, nil
}

func (r *enterpriseACLRepository) UpdateDepartment(ctx context.Context, dept *types.Department) error {
	res := r.db.WithContext(ctx).
		Model(&types.Department{}).
		Where("tenant_id = ? AND id = ?", dept.TenantID, dept.ID).
		Updates(map[string]interface{}{
			"parent_id":  dept.ParentID,
			"name":       dept.Name,
			"sort_order": dept.SortOrder,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrDepartmentNotFound
	}
	return nil
}

func (r *enterpriseACLRepository) DeleteDepartment(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&types.Department{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrDepartmentNotFound
		}
		if err := tx.Where("tenant_id = ? AND department_id = ?", tenantID, id).Delete(&types.UserDepartment{}).Error; err != nil {
			return err
		}
		return tx.Model(&types.KnowledgeBase{}).
			Where("tenant_id = ? AND owner_department_id = ?", tenantID, id).
			Update("owner_department_id", nil).Error
	})
}

func (r *enterpriseACLRepository) CountChildDepartments(ctx context.Context, tenantID uint64, parentID string) (int64, error) {
	var cnt int64
	err := r.db.WithContext(ctx).Model(&types.Department{}).
		Where("tenant_id = ? AND parent_id = ?", tenantID, parentID).
		Count(&cnt).Error
	return cnt, err
}

// --- User Departments ---

func (r *enterpriseACLRepository) ListUserDepartmentsByTenant(ctx context.Context, tenantID uint64) ([]*types.UserDepartment, error) {
	var rows []*types.UserDepartment
	err := r.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Order("is_primary DESC, created_at ASC").
		Find(&rows).Error
	return rows, err
}

func (r *enterpriseACLRepository) ListUserDepartmentsByUser(ctx context.Context, tenantID uint64, userID string) ([]*types.UserDepartment, error) {
	var rows []*types.UserDepartment
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND user_id = ?", tenantID, userID).
		Order("is_primary DESC, created_at ASC").
		Find(&rows).Error
	return rows, err
}

func (r *enterpriseACLRepository) ReplaceUserDepartments(ctx context.Context, tenantID uint64, userID string, items []*types.UserDepartment) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND user_id = ?", tenantID, userID).Delete(&types.UserDepartment{}).Error; err != nil {
			return err
		}
		if len(items) == 0 {
			return nil
		}
		return tx.Create(&items).Error
	})
}

// --- Ranks ---

func (r *enterpriseACLRepository) CreateRank(ctx context.Context, rank *types.Rank) error {
	return r.db.WithContext(ctx).Create(rank).Error
}

func (r *enterpriseACLRepository) GetRankByID(ctx context.Context, tenantID uint64, id string) (*types.Rank, error) {
	var rank types.Rank
	if err := r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(&rank).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrRankNotFound
		}
		return nil, err
	}
	return &rank, nil
}

func (r *enterpriseACLRepository) ListRanks(ctx context.Context, tenantID uint64) ([]*types.Rank, error) {
	var ranks []*types.Rank
	err := r.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Order("level ASC, sort_order ASC, created_at ASC").
		Find(&ranks).Error
	return ranks, err
}

func (r *enterpriseACLRepository) UpdateRank(ctx context.Context, rank *types.Rank) error {
	res := r.db.WithContext(ctx).Model(&types.Rank{}).
		Where("tenant_id = ? AND id = ?", rank.TenantID, rank.ID).
		Updates(map[string]interface{}{
			"name":       rank.Name,
			"level":      rank.Level,
			"sort_order": rank.SortOrder,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrRankNotFound
	}
	return nil
}

func (r *enterpriseACLRepository) DeleteRank(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&types.Rank{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrRankNotFound
		}
		return tx.Model(&types.User{}).Where("rank_id = ?", id).Update("rank_id", nil).Error
	})
}

func (r *enterpriseACLRepository) UpdateUserRank(ctx context.Context, tenantID uint64, userID string, rankID *string) error {
	if rankID != nil && strings.TrimSpace(*rankID) != "" {
		var cnt int64
		if err := r.db.WithContext(ctx).Model(&types.Rank{}).
			Where("tenant_id = ? AND id = ?", tenantID, *rankID).
			Count(&cnt).Error; err != nil {
			return err
		}
		if cnt == 0 {
			return ErrRankNotFound
		}
	} else {
		rankID = nil
	}
	return r.db.WithContext(ctx).Model(&types.User{}).
		Where("id = ?", userID).
		Update("rank_id", rankID).Error
}

// --- Identity Tags ---

func (r *enterpriseACLRepository) CreateIdentityTag(ctx context.Context, tag *types.IdentityTag) error {
	return r.db.WithContext(ctx).Create(tag).Error
}

func (r *enterpriseACLRepository) GetIdentityTagByID(ctx context.Context, tenantID uint64, id string) (*types.IdentityTag, error) {
	var tag types.IdentityTag
	if err := r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(&tag).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrIdentityTagNotFound
		}
		return nil, err
	}
	return &tag, nil
}

func (r *enterpriseACLRepository) ListIdentityTags(ctx context.Context, tenantID uint64) ([]*types.IdentityTag, error) {
	var tags []*types.IdentityTag
	err := r.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Order("created_at ASC").
		Find(&tags).Error
	return tags, err
}

func (r *enterpriseACLRepository) UpdateIdentityTag(ctx context.Context, tag *types.IdentityTag) error {
	res := r.db.WithContext(ctx).Model(&types.IdentityTag{}).
		Where("tenant_id = ? AND id = ?", tag.TenantID, tag.ID).
		Updates(map[string]interface{}{
			"name":        tag.Name,
			"description": tag.Description,
			"color":       tag.Color,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrIdentityTagNotFound
	}
	return nil
}

func (r *enterpriseACLRepository) DeleteIdentityTag(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&types.IdentityTag{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrIdentityTagNotFound
		}
		return tx.Where("tenant_id = ? AND tag_id = ?", tenantID, id).Delete(&types.UserIdentityTag{}).Error
	})
}

func (r *enterpriseACLRepository) ListUserIdentityTagsByTenant(ctx context.Context, tenantID uint64) ([]*types.UserIdentityTag, error) {
	var rows []*types.UserIdentityTag
	err := r.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Find(&rows).Error
	return rows, err
}

func (r *enterpriseACLRepository) ListUserIdentityTagsByUser(ctx context.Context, tenantID uint64, userID string) ([]*types.UserIdentityTag, error) {
	var rows []*types.UserIdentityTag
	err := r.db.WithContext(ctx).Where("tenant_id = ? AND user_id = ?", tenantID, userID).Find(&rows).Error
	return rows, err
}

func (r *enterpriseACLRepository) ReplaceUserIdentityTags(ctx context.Context, tenantID uint64, userID string, tagIDs []string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND user_id = ?", tenantID, userID).Delete(&types.UserIdentityTag{}).Error; err != nil {
			return err
		}
		if len(tagIDs) == 0 {
			return nil
		}
		items := make([]*types.UserIdentityTag, 0, len(tagIDs))
		for _, tid := range tagIDs {
			items = append(items, &types.UserIdentityTag{
				TenantID: tenantID,
				UserID:   userID,
				TagID:    tid,
			})
		}
		return tx.Create(&items).Error
	})
}

// --- User Groups ---

func (r *enterpriseACLRepository) CreateUserGroup(ctx context.Context, group *types.UserGroup) error {
	return r.db.WithContext(ctx).Create(group).Error
}

func (r *enterpriseACLRepository) GetUserGroupByID(ctx context.Context, tenantID uint64, id string) (*types.UserGroup, error) {
	var group types.UserGroup
	if err := r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(&group).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserGroupNotFound
		}
		return nil, err
	}
	return &group, nil
}

func (r *enterpriseACLRepository) ListUserGroups(ctx context.Context, tenantID uint64) ([]*types.UserGroup, error) {
	var groups []*types.UserGroup
	err := r.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Order("created_at ASC").
		Find(&groups).Error
	return groups, err
}

func (r *enterpriseACLRepository) UpdateUserGroup(ctx context.Context, group *types.UserGroup) error {
	res := r.db.WithContext(ctx).Model(&types.UserGroup{}).
		Where("tenant_id = ? AND id = ?", group.TenantID, group.ID).
		Updates(map[string]interface{}{
			"name":        group.Name,
			"description": group.Description,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrUserGroupNotFound
	}
	return nil
}

func (r *enterpriseACLRepository) DeleteUserGroup(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&types.UserGroup{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrUserGroupNotFound
		}
		return tx.Where("tenant_id = ? AND group_id = ?", tenantID, id).Delete(&types.UserGroupMember{}).Error
	})
}

func (r *enterpriseACLRepository) ListUserGroupMembersByTenant(ctx context.Context, tenantID uint64) ([]*types.UserGroupMember, error) {
	var rows []*types.UserGroupMember
	err := r.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Find(&rows).Error
	return rows, err
}

func (r *enterpriseACLRepository) ListUserGroupIDsByUser(ctx context.Context, tenantID uint64, userID string) ([]string, error) {
	var ids []string
	err := r.db.WithContext(ctx).Model(&types.UserGroupMember{}).
		Where("tenant_id = ? AND user_id = ?", tenantID, userID).
		Pluck("group_id", &ids).Error
	return ids, err
}

func (r *enterpriseACLRepository) ReplaceUserGroupMembers(ctx context.Context, tenantID uint64, groupID string, userIDs []string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND group_id = ?", tenantID, groupID).Delete(&types.UserGroupMember{}).Error; err != nil {
			return err
		}
		if len(userIDs) == 0 {
			return nil
		}
		items := make([]*types.UserGroupMember, 0, len(userIDs))
		for _, uid := range userIDs {
			items = append(items, &types.UserGroupMember{
				TenantID: tenantID,
				GroupID:  groupID,
				UserID:   uid,
			})
		}
		return tx.Create(&items).Error
	})
}

// --- Active Member Profiles & Document Scopes ---

type activeMemberRow struct {
	UserID        string  `gorm:"column:user_id"`
	Username      string  `gorm:"column:username"`
	Email         string  `gorm:"column:email"`
	Avatar        string  `gorm:"column:avatar"`
	IsSystemAdmin bool    `gorm:"column:is_system_admin"`
	TenantRole    string  `gorm:"column:tenant_role"`
	RankID        *string `gorm:"column:rank_id"`
	RankName      string  `gorm:"column:rank_name"`
	RankLevel     *int    `gorm:"column:rank_level"`
}

func (r *enterpriseACLRepository) ListActiveTenantMemberProfiles(ctx context.Context, tenantID uint64) ([]*types.OrgMemberView, error) {
	var rows []activeMemberRow
	err := r.db.WithContext(ctx).Raw(`
		SELECT
			u.id AS user_id,
			u.username AS username,
			u.email AS email,
			COALESCE(u.avatar, '') AS avatar,
			u.is_system_admin AS is_system_admin,
			COALESCE(tm.role, 'contributor') AS tenant_role,
			u.rank_id AS rank_id,
			COALESCE(rk.name, '') AS rank_name,
			rk.level AS rank_level
		FROM users u
		LEFT JOIN tenant_members tm
			ON tm.user_id = u.id AND tm.tenant_id = ? AND tm.deleted_at IS NULL
		LEFT JOIN ranks rk
			ON rk.id = u.rank_id AND rk.tenant_id = ? AND rk.deleted_at IS NULL
		WHERE u.deleted_at IS NULL
		  AND u.is_active = TRUE
		  AND (
			(tm.id IS NOT NULL AND tm.status = 'active')
			OR (tm.id IS NULL AND u.tenant_id = ?)
		  )
		ORDER BY u.created_at ASC, u.username ASC
	`, tenantID, tenantID, tenantID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	depts, err := r.ListDepartments(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	deptNameByID := make(map[string]string, len(depts))
	for _, d := range depts {
		deptNameByID[d.ID] = d.Name
	}

	userDepts, err := r.ListUserDepartmentsByTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	deptsByUser := make(map[string][]types.OrgMemberDepartmentInfo)
	for _, ud := range userDepts {
		name := deptNameByID[ud.DepartmentID]
		if name == "" {
			continue
		}
		deptsByUser[ud.UserID] = append(deptsByUser[ud.UserID], types.OrgMemberDepartmentInfo{
			DepartmentID:   ud.DepartmentID,
			DepartmentName: name,
			IsPrimary:      ud.IsPrimary,
			IsLeader:       ud.IsLeader,
		})
	}

	tags, err := r.ListIdentityTags(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	tagByID := make(map[string]types.IdentityTag, len(tags))
	for _, t := range tags {
		tagByID[t.ID] = *t
	}
	userTags, err := r.ListUserIdentityTagsByTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	tagsByUser := make(map[string][]types.IdentityTag)
	for _, ut := range userTags {
		if t, ok := tagByID[ut.TagID]; ok {
			tagsByUser[ut.UserID] = append(tagsByUser[ut.UserID], t)
		}
	}

	groupMembers, err := r.ListUserGroupMembersByTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	groupsByUser := make(map[string][]string)
	for _, gm := range groupMembers {
		groupsByUser[gm.UserID] = append(groupsByUser[gm.UserID], gm.GroupID)
	}

	out := make([]*types.OrgMemberView, 0, len(rows))
	for _, row := range rows {
		role := types.TenantRole(row.TenantRole)
		if row.IsSystemAdmin && !role.HasPermission(types.TenantRoleAdmin) {
			// Preserve raw tenant role while exposing system admin flag via effective preview when needed
		}
		out = append(out, &types.OrgMemberView{
			UserID:        row.UserID,
			IsSystemAdmin: row.IsSystemAdmin,
			Username:     row.Username,
			Email:        row.Email,
			Avatar:       row.Avatar,
			TenantRole:   role,
			RankID:       row.RankID,
			RankName:     row.RankName,
			RankLevel:    row.RankLevel,
			Departments:  deptsByUser[row.UserID],
			IdentityTags: tagsByUser[row.UserID],
			GroupIDs:     groupsByUser[row.UserID],
		})
	}
	return out, nil
}

func (r *enterpriseACLRepository) ListDocumentScopeEntriesByKB(
	ctx context.Context, tenantID uint64, kbID string, filterIDs []string,
) ([]types.DocumentScopeEntry, error) {
	q := r.db.WithContext(ctx).Table("knowledges").
		Select("id, folder_path").
		Where("tenant_id = ? AND knowledge_base_id = ? AND deleted_at IS NULL", tenantID, kbID)
	if len(filterIDs) > 0 {
		q = q.Where("id IN ?", filterIDs)
	}
	var entries []types.DocumentScopeEntry
	if err := q.Find(&entries).Error; err != nil {
		return nil, err
	}
	return entries, nil
}

func (r *enterpriseACLRepository) CountDocumentsByKBIDs(
	ctx context.Context, tenantID uint64, kbIDs []string,
) (map[string]int64, error) {
	res := make(map[string]int64)
	if len(kbIDs) == 0 {
		return res, nil
	}
	type countRow struct {
		KnowledgeBaseID string `gorm:"column:knowledge_base_id"`
		Cnt             int64  `gorm:"column:cnt"`
	}
	var rows []countRow
	err := r.db.WithContext(ctx).Table("knowledges").
		Select("knowledge_base_id, COUNT(*) AS cnt").
		Where("tenant_id = ? AND knowledge_base_id IN ? AND deleted_at IS NULL", tenantID, kbIDs).
		Group("knowledge_base_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		res[row.KnowledgeBaseID] = row.Cnt
	}
	return res, nil
}

// --- ACL Rules ---

func (r *enterpriseACLRepository) ListRulesByTarget(
	ctx context.Context, tenantID uint64, target types.ACLTarget,
) ([]*types.ResourceACLRule, error) {
	target.Normalize()
	q := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ? AND resource_type = ?",
			tenantID, target.KnowledgeBaseID, target.ResourceType)
	switch target.ResourceType {
	case types.ACLResourceFolder:
		q = q.Where("folder_path = ?", target.FolderPath)
	case types.ACLResourceKnowledge:
		q = q.Where("knowledge_id = ?", target.KnowledgeID)
	}
	var rules []*types.ResourceACLRule
	err := q.Order("effect ASC, created_at ASC").Find(&rules).Error
	return rules, err
}

func (r *enterpriseACLRepository) ListRulesByKB(ctx context.Context, tenantID uint64, kbID string) ([]*types.ResourceACLRule, error) {
	var rules []*types.ResourceACLRule
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID).
		Order("created_at ASC").
		Find(&rules).Error
	return rules, err
}

func (r *enterpriseACLRepository) ListRulesByKBIDs(ctx context.Context, tenantID uint64, kbIDs []string) ([]*types.ResourceACLRule, error) {
	if len(kbIDs) == 0 {
		return []*types.ResourceACLRule{}, nil
	}
	var rules []*types.ResourceACLRule
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id IN ?", tenantID, kbIDs).
		Order("created_at ASC").
		Find(&rules).Error
	return rules, err
}

func (r *enterpriseACLRepository) ReplaceRulesForTarget(
	ctx context.Context, tenantID uint64, target types.ACLTarget, rules []*types.ResourceACLRule,
) error {
	target.Normalize()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		q := tx.Where("tenant_id = ? AND knowledge_base_id = ? AND resource_type = ?",
			tenantID, target.KnowledgeBaseID, target.ResourceType)
		switch target.ResourceType {
		case types.ACLResourceFolder:
			q = q.Where("folder_path = ?", target.FolderPath)
		case types.ACLResourceKnowledge:
			q = q.Where("knowledge_id = ?", target.KnowledgeID)
		}
		if err := q.Delete(&types.ResourceACLRule{}).Error; err != nil {
			return err
		}
		if len(rules) == 0 {
			return nil
		}
		return tx.Create(&rules).Error
	})
}

func (r *enterpriseACLRepository) RenameFolderACLPaths(
	ctx context.Context, tenantID uint64, kbID, oldPath, newPath string,
) error {
	oldPath = types.NormalizeKnowledgeFolderPath(oldPath)
	newPath = types.NormalizeKnowledgeFolderPath(newPath)
	if oldPath == "" || oldPath == newPath {
		return nil
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&types.ResourceACLRule{}).
			Where("tenant_id = ? AND knowledge_base_id = ? AND resource_type = ? AND folder_path = ?",
				tenantID, kbID, types.ACLResourceFolder, oldPath).
			Update("folder_path", newPath).Error; err != nil {
			return err
		}
		var children []*types.ResourceACLRule
		prefix := oldPath + "/"
		if err := tx.Where("tenant_id = ? AND knowledge_base_id = ? AND resource_type = ? AND folder_path LIKE ?",
			tenantID, kbID, types.ACLResourceFolder, prefix+"%").Find(&children).Error; err != nil {
			return err
		}
		for _, child := range children {
			suffix := strings.TrimPrefix(child.FolderPath, prefix)
			updatedPath := newPath + "/" + suffix
			if err := tx.Model(&types.ResourceACLRule{}).
				Where("id = ?", child.ID).
				Update("folder_path", updatedPath).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *enterpriseACLRepository) DeleteRulesByKB(ctx context.Context, tenantID uint64, kbID string) error {
	return r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID).
		Delete(&types.ResourceACLRule{}).Error
}

func (r *enterpriseACLRepository) DeleteRulesByKnowledge(ctx context.Context, tenantID uint64, kbID, knowledgeID string) error {
	return r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ? AND resource_type = ? AND knowledge_id = ?",
			tenantID, kbID, types.ACLResourceKnowledge, knowledgeID).
		Delete(&types.ResourceACLRule{}).Error
}

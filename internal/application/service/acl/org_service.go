package acl

import (
	"context"
	"errors"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type orgService struct {
	repo interfaces.EnterpriseACLRepository
}

// NewOrgService creates an EnterpriseOrgService backed by EnterpriseACLRepository.
func NewOrgService(repo interfaces.EnterpriseACLRepository) interfaces.EnterpriseOrgService {
	return &orgService{repo: repo}
}

func (s *orgService) ListDepartmentTree(ctx context.Context, tenantID uint64) ([]*types.Department, []*types.Department, error) {
	depts, err := s.repo.ListDepartments(ctx, tenantID)
	if err != nil {
		return nil, nil, err
	}
	userDepts, err := s.repo.ListUserDepartmentsByTenant(ctx, tenantID)
	if err != nil {
		return nil, nil, err
	}
	countByDept := make(map[string]int)
	for _, ud := range userDepts {
		countByDept[ud.DepartmentID]++
	}

	byID := make(map[string]*types.Department, len(depts))
	for _, d := range depts {
		d.Children = make([]*types.Department, 0)
		d.MemberCount = countByDept[d.ID]
		byID[d.ID] = d
	}

	var roots []*types.Department
	for _, d := range depts {
		if d.ParentID != nil && *d.ParentID != "" {
			if parent, ok := byID[*d.ParentID]; ok {
				parent.Children = append(parent.Children, d)
				continue
			}
		}
		roots = append(roots, d)
	}
	return roots, depts, nil
}

func (s *orgService) CreateDepartment(
	ctx context.Context, tenantID uint64, parentID *string, name string, sortOrder int,
) (*types.Department, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("department name is required")
	}
	var cleanParent *string
	if parentID != nil && strings.TrimSpace(*parentID) != "" {
		pid := strings.TrimSpace(*parentID)
		if _, err := s.repo.GetDepartmentByID(ctx, tenantID, pid); err != nil {
			return nil, apperrors.NewNotFoundError("parent department not found")
		}
		cleanParent = &pid
	}
	dept := &types.Department{
		TenantID:  tenantID,
		ParentID:  cleanParent,
		Name:      name,
		SortOrder: sortOrder,
	}
	if err := s.repo.CreateDepartment(ctx, dept); err != nil {
		return nil, err
	}
	return dept, nil
}

func (s *orgService) UpdateDepartment(
	ctx context.Context, tenantID uint64, id string, parentID *string, name string, sortOrder int,
) (*types.Department, error) {
	existing, err := s.repo.GetDepartmentByID(ctx, tenantID, id)
	if err != nil {
		return nil, apperrors.NewNotFoundError("department not found")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("department name is required")
	}
	var cleanParent *string
	if parentID != nil && strings.TrimSpace(*parentID) != "" {
		pid := strings.TrimSpace(*parentID)
		if pid == id {
			return nil, apperrors.NewBadRequestError("department cannot be its own parent")
		}
		depts, err := s.repo.ListDepartments(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		parentMap := make(map[string]*string, len(depts))
		found := false
		for _, d := range depts {
			parentMap[d.ID] = d.ParentID
			if d.ID == pid {
				found = true
			}
		}
		if !found {
			return nil, apperrors.NewNotFoundError("parent department not found")
		}
		// Prevent cycle in ancestor chain
		cur := &pid
		for cur != nil && *cur != "" {
			if *cur == id {
				return nil, apperrors.NewBadRequestError("cannot move department under its own descendant")
			}
			cur = parentMap[*cur]
		}
		cleanParent = &pid
	}
	existing.ParentID = cleanParent
	existing.Name = name
	existing.SortOrder = sortOrder
	if err := s.repo.UpdateDepartment(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *orgService) DeleteDepartment(ctx context.Context, tenantID uint64, id string) error {
	cnt, err := s.repo.CountChildDepartments(ctx, tenantID, id)
	if err != nil {
		return err
	}
	if cnt > 0 {
		return apperrors.NewConflictError("please delete or move sub-departments first")
	}
	return s.repo.DeleteDepartment(ctx, tenantID, id)
}

func (s *orgService) ListOrgMembers(ctx context.Context, tenantID uint64) ([]*types.OrgMemberView, error) {
	return s.repo.ListActiveTenantMemberProfiles(ctx, tenantID)
}

func (s *orgService) UpdateMemberProfile(
	ctx context.Context, tenantID uint64, userID string, req types.UpdateMemberOrgProfileRequest,
) (*types.OrgMemberView, error) {
	members, err := s.repo.ListActiveTenantMemberProfiles(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	var targetFound bool
	for _, m := range members {
		if m.UserID == userID {
			targetFound = true
			break
		}
	}
	if !targetFound {
		return nil, apperrors.NewNotFoundError("member not found in workspace")
	}

	if err := s.repo.UpdateUserRank(ctx, tenantID, userID, req.RankID); err != nil {
		return nil, apperrors.NewBadRequestError("invalid rank_id")
	}

	// Validate department IDs belong to this tenant
	depts, err := s.repo.ListDepartments(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	validDepts := make(map[string]struct{}, len(depts))
	for _, d := range depts {
		validDepts[d.ID] = struct{}{}
	}
	seenDept := make(map[string]struct{})
	assignments := make([]*types.UserDepartment, 0, len(req.Departments))
	hasPrimary := false
	for _, a := range req.Departments {
		did := strings.TrimSpace(a.DepartmentID)
		if did == "" {
			continue
		}
		if _, ok := validDepts[did]; !ok {
			return nil, apperrors.NewBadRequestError("invalid department_id")
		}
		if _, dup := seenDept[did]; dup {
			continue
		}
		seenDept[did] = struct{}{}
		isPrimary := a.IsPrimary && !hasPrimary
		if isPrimary {
			hasPrimary = true
		}
		assignments = append(assignments, &types.UserDepartment{
			TenantID:     tenantID,
			UserID:       userID,
			DepartmentID: did,
			IsPrimary:    isPrimary,
			IsLeader:     a.IsLeader,
		})
	}
	if len(assignments) > 0 && !hasPrimary {
		assignments[0].IsPrimary = true
	}
	if err := s.repo.ReplaceUserDepartments(ctx, tenantID, userID, assignments); err != nil {
		return nil, err
	}

	// Validate identity tags
	tags, err := s.repo.ListIdentityTags(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	validTags := make(map[string]struct{}, len(tags))
	for _, t := range tags {
		validTags[t.ID] = struct{}{}
	}
	seenTag := make(map[string]struct{})
	cleanTagIDs := make([]string, 0, len(req.IdentityTagIDs))
	for _, tid := range req.IdentityTagIDs {
		tid = strings.TrimSpace(tid)
		if tid == "" {
			continue
		}
		if _, ok := validTags[tid]; !ok {
			return nil, apperrors.NewBadRequestError("invalid identity_tag_id")
		}
		if _, dup := seenTag[tid]; dup {
			continue
		}
		seenTag[tid] = struct{}{}
		cleanTagIDs = append(cleanTagIDs, tid)
	}
	if err := s.repo.ReplaceUserIdentityTags(ctx, tenantID, userID, cleanTagIDs); err != nil {
		return nil, err
	}

	updated, err := s.repo.ListActiveTenantMemberProfiles(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	for _, m := range updated {
		if m.UserID == userID {
			return m, nil
		}
	}
	return nil, errors.New("failed to reload updated member profile")
}

// --- Ranks ---

func (s *orgService) ListRanks(ctx context.Context, tenantID uint64) ([]*types.Rank, error) {
	return s.repo.ListRanks(ctx, tenantID)
}

func (s *orgService) CreateRank(ctx context.Context, tenantID uint64, name string, level, sortOrder int) (*types.Rank, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("rank name is required")
	}
	rank := &types.Rank{TenantID: tenantID, Name: name, Level: level, SortOrder: sortOrder}
	if err := s.repo.CreateRank(ctx, rank); err != nil {
		return nil, err
	}
	return rank, nil
}

func (s *orgService) UpdateRank(ctx context.Context, tenantID uint64, id, name string, level, sortOrder int) (*types.Rank, error) {
	existing, err := s.repo.GetRankByID(ctx, tenantID, id)
	if err != nil {
		return nil, apperrors.NewNotFoundError("rank not found")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("rank name is required")
	}
	existing.Name = name
	existing.Level = level
	existing.SortOrder = sortOrder
	if err := s.repo.UpdateRank(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *orgService) DeleteRank(ctx context.Context, tenantID uint64, id string) error {
	return s.repo.DeleteRank(ctx, tenantID, id)
}

// --- Identity Tags ---

func (s *orgService) ListIdentityTags(ctx context.Context, tenantID uint64) ([]*types.IdentityTag, error) {
	return s.repo.ListIdentityTags(ctx, tenantID)
}

func (s *orgService) CreateIdentityTag(ctx context.Context, tenantID uint64, name, description, color string) (*types.IdentityTag, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("identity tag name is required")
	}
	tag := &types.IdentityTag{
		TenantID:    tenantID,
		Name:        name,
		Description: strings.TrimSpace(description),
		Color:       strings.TrimSpace(color),
	}
	if err := s.repo.CreateIdentityTag(ctx, tag); err != nil {
		return nil, err
	}
	return tag, nil
}

func (s *orgService) UpdateIdentityTag(ctx context.Context, tenantID uint64, id, name, description, color string) (*types.IdentityTag, error) {
	existing, err := s.repo.GetIdentityTagByID(ctx, tenantID, id)
	if err != nil {
		return nil, apperrors.NewNotFoundError("identity tag not found")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("identity tag name is required")
	}
	existing.Name = name
	existing.Description = strings.TrimSpace(description)
	existing.Color = strings.TrimSpace(color)
	if err := s.repo.UpdateIdentityTag(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *orgService) DeleteIdentityTag(ctx context.Context, tenantID uint64, id string) error {
	return s.repo.DeleteIdentityTag(ctx, tenantID, id)
}

// --- User Groups ---

func (s *orgService) ListUserGroups(ctx context.Context, tenantID uint64) ([]*types.UserGroup, error) {
	groups, err := s.repo.ListUserGroups(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	members, err := s.repo.ListUserGroupMembersByTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	byGroup := make(map[string][]string)
	for _, m := range members {
		byGroup[m.GroupID] = append(byGroup[m.GroupID], m.UserID)
	}
	for _, g := range groups {
		g.MemberIDs = byGroup[g.ID]
	}
	return groups, nil
}

func (s *orgService) CreateUserGroup(
	ctx context.Context, tenantID uint64, name, description, createdBy string, memberIDs []string,
) (*types.UserGroup, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("group name is required")
	}
	group := &types.UserGroup{
		TenantID:    tenantID,
		Name:        name,
		Description: strings.TrimSpace(description),
		CreatedBy:   createdBy,
	}
	if err := s.repo.CreateUserGroup(ctx, group); err != nil {
		return nil, err
	}
	if len(memberIDs) > 0 {
		if err := s.ReplaceUserGroupMembers(ctx, tenantID, group.ID, memberIDs); err != nil {
			return nil, err
		}
		group.MemberIDs = uniqueNonEmpty(memberIDs)
	}
	return group, nil
}

func (s *orgService) UpdateUserGroup(ctx context.Context, tenantID uint64, id, name, description string) (*types.UserGroup, error) {
	existing, err := s.repo.GetUserGroupByID(ctx, tenantID, id)
	if err != nil {
		return nil, apperrors.NewNotFoundError("user group not found")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("group name is required")
	}
	existing.Name = name
	existing.Description = strings.TrimSpace(description)
	if err := s.repo.UpdateUserGroup(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *orgService) DeleteUserGroup(ctx context.Context, tenantID uint64, id string) error {
	return s.repo.DeleteUserGroup(ctx, tenantID, id)
}

func (s *orgService) ReplaceUserGroupMembers(ctx context.Context, tenantID uint64, groupID string, userIDs []string) error {
	if _, err := s.repo.GetUserGroupByID(ctx, tenantID, groupID); err != nil {
		return apperrors.NewNotFoundError("user group not found")
	}
	return s.repo.ReplaceUserGroupMembers(ctx, tenantID, groupID, uniqueNonEmpty(userIDs))
}

func uniqueNonEmpty(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

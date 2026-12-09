package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// EnterpriseACLRepository persists tenant-scoped organization structures and resource ACL rules.
type EnterpriseACLRepository interface {
	// Departments
	CreateDepartment(ctx context.Context, dept *types.Department) error
	GetDepartmentByID(ctx context.Context, tenantID uint64, id string) (*types.Department, error)
	ListDepartments(ctx context.Context, tenantID uint64) ([]*types.Department, error)
	UpdateDepartment(ctx context.Context, dept *types.Department) error
	DeleteDepartment(ctx context.Context, tenantID uint64, id string) error
	CountChildDepartments(ctx context.Context, tenantID uint64, parentID string) (int64, error)

	// User-Department memberships
	ListUserDepartmentsByTenant(ctx context.Context, tenantID uint64) ([]*types.UserDepartment, error)
	ListUserDepartmentsByUser(ctx context.Context, tenantID uint64, userID string) ([]*types.UserDepartment, error)
	ReplaceUserDepartments(ctx context.Context, tenantID uint64, userID string, items []*types.UserDepartment) error

	// Ranks
	CreateRank(ctx context.Context, rank *types.Rank) error
	GetRankByID(ctx context.Context, tenantID uint64, id string) (*types.Rank, error)
	ListRanks(ctx context.Context, tenantID uint64) ([]*types.Rank, error)
	UpdateRank(ctx context.Context, rank *types.Rank) error
	DeleteRank(ctx context.Context, tenantID uint64, id string) error
	UpdateUserRank(ctx context.Context, tenantID uint64, userID string, rankID *string) error

	// Identity tags
	CreateIdentityTag(ctx context.Context, tag *types.IdentityTag) error
	GetIdentityTagByID(ctx context.Context, tenantID uint64, id string) (*types.IdentityTag, error)
	ListIdentityTags(ctx context.Context, tenantID uint64) ([]*types.IdentityTag, error)
	UpdateIdentityTag(ctx context.Context, tag *types.IdentityTag) error
	DeleteIdentityTag(ctx context.Context, tenantID uint64, id string) error
	ListUserIdentityTagsByTenant(ctx context.Context, tenantID uint64) ([]*types.UserIdentityTag, error)
	ListUserIdentityTagsByUser(ctx context.Context, tenantID uint64, userID string) ([]*types.UserIdentityTag, error)
	ReplaceUserIdentityTags(ctx context.Context, tenantID uint64, userID string, tagIDs []string) error

	// User groups
	CreateUserGroup(ctx context.Context, group *types.UserGroup) error
	GetUserGroupByID(ctx context.Context, tenantID uint64, id string) (*types.UserGroup, error)
	ListUserGroups(ctx context.Context, tenantID uint64) ([]*types.UserGroup, error)
	UpdateUserGroup(ctx context.Context, group *types.UserGroup) error
	DeleteUserGroup(ctx context.Context, tenantID uint64, id string) error
	ListUserGroupMembersByTenant(ctx context.Context, tenantID uint64) ([]*types.UserGroupMember, error)
	ListUserGroupIDsByUser(ctx context.Context, tenantID uint64, userID string) ([]string, error)
	ReplaceUserGroupMembers(ctx context.Context, tenantID uint64, groupID string, userIDs []string) error

	// Tenant active members + lightweight document scopes
	ListActiveTenantMemberProfiles(ctx context.Context, tenantID uint64) ([]*types.OrgMemberView, error)
	ListDocumentScopeEntriesByKB(ctx context.Context, tenantID uint64, kbID string, filterIDs []string) ([]types.DocumentScopeEntry, error)
	CountDocumentsByKBIDs(ctx context.Context, tenantID uint64, kbIDs []string) (map[string]int64, error)

	// ACL rules
	ListRulesByTarget(ctx context.Context, tenantID uint64, target types.ACLTarget) ([]*types.ResourceACLRule, error)
	ListRulesByKB(ctx context.Context, tenantID uint64, kbID string) ([]*types.ResourceACLRule, error)
	ListRulesByKBIDs(ctx context.Context, tenantID uint64, kbIDs []string) ([]*types.ResourceACLRule, error)
	ReplaceRulesForTarget(ctx context.Context, tenantID uint64, target types.ACLTarget, rules []*types.ResourceACLRule) error
	RenameFolderACLPaths(ctx context.Context, tenantID uint64, kbID, oldPath, newPath string) error
	DeleteRulesByKB(ctx context.Context, tenantID uint64, kbID string) error
	DeleteRulesByKnowledge(ctx context.Context, tenantID uint64, kbID, knowledgeID string) error
}

// EnterpriseOrgService manages departments, ranks, identity tags, groups, and member profiles.
type EnterpriseOrgService interface {
	ListDepartmentTree(ctx context.Context, tenantID uint64) ([]*types.Department, []*types.Department, error)
	CreateDepartment(ctx context.Context, tenantID uint64, parentID *string, name string, sortOrder int) (*types.Department, error)
	UpdateDepartment(ctx context.Context, tenantID uint64, id string, parentID *string, name string, sortOrder int) (*types.Department, error)
	DeleteDepartment(ctx context.Context, tenantID uint64, id string) error

	ListOrgMembers(ctx context.Context, tenantID uint64) ([]*types.OrgMemberView, error)
	UpdateMemberProfile(ctx context.Context, tenantID uint64, userID string, req types.UpdateMemberOrgProfileRequest) (*types.OrgMemberView, error)

	ListRanks(ctx context.Context, tenantID uint64) ([]*types.Rank, error)
	CreateRank(ctx context.Context, tenantID uint64, name string, level, sortOrder int) (*types.Rank, error)
	UpdateRank(ctx context.Context, tenantID uint64, id, name string, level, sortOrder int) (*types.Rank, error)
	DeleteRank(ctx context.Context, tenantID uint64, id string) error

	ListIdentityTags(ctx context.Context, tenantID uint64) ([]*types.IdentityTag, error)
	CreateIdentityTag(ctx context.Context, tenantID uint64, name, description, color string) (*types.IdentityTag, error)
	UpdateIdentityTag(ctx context.Context, tenantID uint64, id, name, description, color string) (*types.IdentityTag, error)
	DeleteIdentityTag(ctx context.Context, tenantID uint64, id string) error

	ListUserGroups(ctx context.Context, tenantID uint64) ([]*types.UserGroup, error)
	CreateUserGroup(ctx context.Context, tenantID uint64, name, description, createdBy string, memberIDs []string) (*types.UserGroup, error)
	UpdateUserGroup(ctx context.Context, tenantID uint64, id, name, description string) (*types.UserGroup, error)
	DeleteUserGroup(ctx context.Context, tenantID uint64, id string) error
	ReplaceUserGroupMembers(ctx context.Context, tenantID uint64, groupID string, userIDs []string) error
}

// EnterprisePermissionEngine evaluates resource permissions and resolves retrieval scopes.
type EnterprisePermissionEngine interface {
	EvaluateKB(ctx context.Context, kb *types.KnowledgeBase) (types.KBEffectiveAccess, error)
	EvaluateKBBatch(ctx context.Context, kbs []*types.KnowledgeBase) (map[string]types.KBEffectiveAccess, error)
	EvaluateDocument(ctx context.Context, kb *types.KnowledgeBase, folderPath, knowledgeID string) (types.ACLPermission, error)
	EvaluateDocumentsBatch(ctx context.Context, kb *types.KnowledgeBase, docs []*types.Knowledge) (map[string]types.ACLPermission, error)
	FilterVisibleKBs(ctx context.Context, kbs []*types.KnowledgeBase) ([]*types.KnowledgeBase, error)
	ResolveSearchScope(ctx context.Context, kbs []*types.KnowledgeBase, requestedKnowledgeIDs []string) (map[string]types.KBSearchScope, error)
	ResolveGraphAccessFilter(ctx context.Context, kb *types.KnowledgeBase) (types.GraphAccessFilter, error)

	ListRules(ctx context.Context, kb *types.KnowledgeBase, target types.ACLTarget) ([]*types.ResourceACLRule, error)
	ReplaceRules(ctx context.Context, kb *types.KnowledgeBase, target types.ACLTarget, ownerDeptID *string, updateOwnerDept bool, rules []*types.ResourceACLRule) error
	PreviewEffectiveMembers(ctx context.Context, kb *types.KnowledgeBase, target types.ACLTarget, ownerDeptID *string, useOwnerDeptOverride bool, draftRules []*types.ResourceACLRule, useDraftRules bool) (*types.EffectiveMembersPreview, error)
}

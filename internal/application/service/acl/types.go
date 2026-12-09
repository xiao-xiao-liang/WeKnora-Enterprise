package acl

import (
	"github.com/Tencent/WeKnora/internal/types"
)

// SubjectContext holds all resolved org/rank/identity/group attributes of the caller inside a tenant.
type SubjectContext struct {
	TenantID             uint64
	UserID               string
	TenantRole           types.TenantRole
	IsSystemAdmin        bool
	IsCrossTenantAdmin   bool
	IsAPIKey             bool
	DirectDeptIDs        map[string]struct{}
	AllAncestorDeptIDs   map[string]struct{}
	LeaderDeptSubtreeIDs map[string]struct{}
	RankLevel            *int
	IdentityTagIDs       map[string]struct{}
	GroupIDs             map[string]struct{}
	DepartmentNames      []string
	RankName             string
}

func (s *SubjectContext) isPrivilegedBypass() bool {
	if s == nil {
		return false
	}
	if s.IsAPIKey || s.IsSystemAdmin || s.IsCrossTenantAdmin {
		return true
	}
	return s.TenantRole == types.TenantRoleOwner || s.TenantRole == types.TenantRoleAdmin
}

package types

import (
	"database/sql/driver"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ACLPermission represents the effective action level on a KB, folder, or document.
type ACLPermission string

const (
	ACLPermNone     ACLPermission = "none"
	ACLPermView     ACLPermission = "view"
	ACLPermDownload ACLPermission = "download"
	ACLPermEdit     ACLPermission = "edit"
	ACLPermManage   ACLPermission = "manage"
)

var aclPermissionLevel = map[ACLPermission]int{
	ACLPermNone:     0,
	ACLPermView:     10,
	ACLPermDownload: 20,
	ACLPermEdit:     30,
	ACLPermManage:   40,
}

// IsValid reports whether p is a recognized ACL permission level.
func (p ACLPermission) IsValid() bool {
	_, ok := aclPermissionLevel[p]
	return ok
}

// Level returns the numeric hierarchy level for p (0 for none/unknown).
func (p ACLPermission) Level() int {
	return aclPermissionLevel[p]
}

// Satisfies reports whether p grants at least the required permission.
func (p ACLPermission) Satisfies(required ACLPermission) bool {
	if required == ACLPermNone {
		return true
	}
	return p.Level() >= required.Level() && p != ACLPermNone
}

// MaxACLPermission returns whichever of a and b grants higher privilege.
func MaxACLPermission(a, b ACLPermission) ACLPermission {
	if a.Level() >= b.Level() {
		return a
	}
	return b
}

// ACLEffect distinguishes allow vs explicit deny rules.
type ACLEffect string

const (
	ACLEffectAllow ACLEffect = "allow"
	ACLEffectDeny  ACLEffect = "deny"
)

func (e ACLEffect) IsValid() bool {
	return e == ACLEffectAllow || e == ACLEffectDeny
}

// ACLResourceType identifies the resource granularity of a rule.
type ACLResourceType string

const (
	ACLResourceKB        ACLResourceType = "kb"
	ACLResourceFolder    ACLResourceType = "folder"
	ACLResourceKnowledge ACLResourceType = "knowledge"
)

func (t ACLResourceType) IsValid() bool {
	return t == ACLResourceKB || t == ACLResourceFolder || t == ACLResourceKnowledge
}

// ACLConditions represents the AND-combined subject matcher on a single rule.
type ACLConditions struct {
	AllMembers            bool     `json:"all_members,omitempty"`
	UserIDs               []string `json:"user_ids,omitempty"`
	DepartmentIDs         []string `json:"department_ids,omitempty"`
	IncludeSubDepartments bool     `json:"include_sub_departments,omitempty"`
	RankOp                string   `json:"rank_op,omitempty"` // "", "eq", "gte"
	RankLevel             *int     `json:"rank_level,omitempty"`
	IdentityTagIDs        []string `json:"identity_tag_ids,omitempty"`
	GroupIDs              []string `json:"group_ids,omitempty"`
}

// IsEmpty reports whether no subject matching dimension is populated.
func (c ACLConditions) IsEmpty() bool {
	return !c.AllMembers &&
		len(c.UserIDs) == 0 &&
		len(c.DepartmentIDs) == 0 &&
		(c.RankOp == "" || c.RankLevel == nil) &&
		len(c.IdentityTagIDs) == 0 &&
		len(c.GroupIDs) == 0
}

// Normalize trims and deduplicates condition slices.
func (c *ACLConditions) Normalize() {
	if c == nil {
		return
	}
	c.UserIDs = normalizeUniqueStrings(c.UserIDs)
	c.DepartmentIDs = normalizeUniqueStrings(c.DepartmentIDs)
	c.IdentityTagIDs = normalizeUniqueStrings(c.IdentityTagIDs)
	c.GroupIDs = normalizeUniqueStrings(c.GroupIDs)
	c.RankOp = strings.TrimSpace(strings.ToLower(c.RankOp))
	if c.RankOp != "eq" && c.RankOp != "gte" {
		c.RankOp = ""
		c.RankLevel = nil
	} else if c.RankLevel == nil {
		c.RankOp = ""
	}
}

func normalizeUniqueStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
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
	if len(out) == 0 {
		return nil
	}
	return out
}

// Value implements driver.Valuer for JSONB storage.
func (c ACLConditions) Value() (driver.Value, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan implements sql.Scanner for JSONB retrieval.
func (c *ACLConditions) Scan(value interface{}) error {
	if value == nil {
		*c = ACLConditions{}
		return nil
	}
	var data []byte
	switch v := value.(type) {
	case []byte:
		data = v
	case string:
		data = []byte(v)
	default:
		*c = ACLConditions{}
		return nil
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		*c = ACLConditions{}
		return nil
	}
	return json.Unmarshal(data, c)
}

// Department represents an organizational department node inside a tenant.
type Department struct {
	ID         string         `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID   uint64         `json:"tenant_id" gorm:"not null;index"`
	ParentID   *string        `json:"parent_id,omitempty" gorm:"type:varchar(36);index"`
	Name       string         `json:"name" gorm:"type:varchar(128);not null"`
	SortOrder  int            `json:"sort_order" gorm:"default:0"`
	ExternalID string         `json:"external_id,omitempty" gorm:"type:varchar(128);default:''"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
	DeletedAt  gorm.DeletedAt `json:"deleted_at,omitempty" gorm:"index"`

	Children    []*Department `json:"children,omitempty" gorm:"-"`
	MemberCount int           `json:"member_count,omitempty" gorm:"-"`
}

func (Department) TableName() string { return "departments" }

func (d *Department) BeforeCreate(_ *gorm.DB) error {
	if d.ID == "" {
		d.ID = uuid.New().String()
	}
	return nil
}

// UserDepartment maps a user to a department (supports multi-dept & leader flag).
type UserDepartment struct {
	ID           string    `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID     uint64    `json:"tenant_id" gorm:"not null;index"`
	UserID       string    `json:"user_id" gorm:"type:varchar(36);not null;index"`
	DepartmentID string    `json:"department_id" gorm:"type:varchar(36);not null;index"`
	IsPrimary    bool      `json:"is_primary" gorm:"default:false"`
	IsLeader     bool      `json:"is_leader" gorm:"default:false"`
	CreatedAt    time.Time `json:"created_at"`
}

func (UserDepartment) TableName() string { return "user_departments" }

func (ud *UserDepartment) BeforeCreate(_ *gorm.DB) error {
	if ud.ID == "" {
		ud.ID = uuid.New().String()
	}
	return nil
}

// Rank represents a job rank/level inside a tenant.
type Rank struct {
	ID        string         `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID  uint64         `json:"tenant_id" gorm:"not null;index"`
	Name      string         `json:"name" gorm:"type:varchar(64);not null"`
	Level     int            `json:"level" gorm:"not null;default:0"`
	SortOrder int            `json:"sort_order" gorm:"default:0"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at,omitempty" gorm:"index"`
}

func (Rank) TableName() string { return "ranks" }

func (r *Rank) BeforeCreate(_ *gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.New().String()
	}
	return nil
}

// IdentityTag represents an employee identity/attribute label (e.g., regular, contractor, intern).
type IdentityTag struct {
	ID          string         `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID    uint64         `json:"tenant_id" gorm:"not null;index"`
	Name        string         `json:"name" gorm:"type:varchar(64);not null"`
	Description string         `json:"description,omitempty" gorm:"type:varchar(255);default:''"`
	Color       string         `json:"color,omitempty" gorm:"type:varchar(32);default:''"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"deleted_at,omitempty" gorm:"index"`
}

func (IdentityTag) TableName() string { return "identity_tags" }

func (t *IdentityTag) BeforeCreate(_ *gorm.DB) error {
	if t.ID == "" {
		t.ID = uuid.New().String()
	}
	return nil
}

// UserIdentityTag binds an identity tag to a user inside a tenant.
type UserIdentityTag struct {
	ID        string    `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID  uint64    `json:"tenant_id" gorm:"not null;index"`
	UserID    string    `json:"user_id" gorm:"type:varchar(36);not null;index"`
	TagID     string    `json:"tag_id" gorm:"type:varchar(36);not null;index"`
	CreatedAt time.Time `json:"created_at"`
}

func (UserIdentityTag) TableName() string { return "user_identity_tags" }

func (uit *UserIdentityTag) BeforeCreate(_ *gorm.DB) error {
	if uit.ID == "" {
		uit.ID = uuid.New().String()
	}
	return nil
}

// UserGroup represents a custom cross-department group inside a tenant.
type UserGroup struct {
	ID          string         `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID    uint64         `json:"tenant_id" gorm:"not null;index"`
	Name        string         `json:"name" gorm:"type:varchar(128);not null"`
	Description string         `json:"description,omitempty" gorm:"type:varchar(255);default:''"`
	CreatedBy   string         `json:"created_by,omitempty" gorm:"type:varchar(36);default:''"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"deleted_at,omitempty" gorm:"index"`

	MemberIDs []string `json:"member_ids,omitempty" gorm:"-"`
}

func (UserGroup) TableName() string { return "user_groups" }

func (g *UserGroup) BeforeCreate(_ *gorm.DB) error {
	if g.ID == "" {
		g.ID = uuid.New().String()
	}
	return nil
}

// UserGroupMember maps a user to a user group inside a tenant.
type UserGroupMember struct {
	ID        string    `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID  uint64    `json:"tenant_id" gorm:"not null;index"`
	GroupID   string    `json:"group_id" gorm:"type:varchar(36);not null;index"`
	UserID    string    `json:"user_id" gorm:"type:varchar(36);not null;index"`
	CreatedAt time.Time `json:"created_at"`
}

func (UserGroupMember) TableName() string { return "user_group_members" }

func (gm *UserGroupMember) BeforeCreate(_ *gorm.DB) error {
	if gm.ID == "" {
		gm.ID = uuid.New().String()
	}
	return nil
}

// ResourceACLRule represents one authorization or explicit deny rule on a KB, folder, or document.
type ResourceACLRule struct {
	ID              string          `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID        uint64          `json:"tenant_id" gorm:"not null;index"`
	ResourceType    ACLResourceType `json:"resource_type" gorm:"type:varchar(20);not null"`
	KnowledgeBaseID string          `json:"knowledge_base_id" gorm:"type:varchar(36);not null;index"`
	FolderPath      string          `json:"folder_path" gorm:"type:varchar(1024);not null;default:''"`
	KnowledgeID     string          `json:"knowledge_id" gorm:"type:varchar(36);not null;default:''"`
	Effect          ACLEffect       `json:"effect" gorm:"type:varchar(10);not null"`
	Permission      ACLPermission   `json:"permission" gorm:"type:varchar(16);not null;default:'view'"`
	Conditions      ACLConditions   `json:"conditions" gorm:"type:jsonb;not null;default:'{}'"`
	Note            string          `json:"note,omitempty" gorm:"type:varchar(255);default:''"`
	CreatedBy       string          `json:"created_by,omitempty" gorm:"type:varchar(36);default:''"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

func (ResourceACLRule) TableName() string { return "resource_acl_rules" }

func (r *ResourceACLRule) BeforeCreate(_ *gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.New().String()
	}
	return nil
}

// ACLTarget identifies the exact resource whose ACL rules are being queried, replaced, or previewed.
type ACLTarget struct {
	ResourceType    ACLResourceType `json:"resource_type" binding:"required"`
	KnowledgeBaseID string          `json:"knowledge_base_id" binding:"required"`
	FolderPath      string          `json:"folder_path"`
	KnowledgeID     string          `json:"knowledge_id"`
}

// Normalize canonicalizes folder path and clears irrelevant fields by resource type.
func (t *ACLTarget) Normalize() {
	if t == nil {
		return
	}
	t.KnowledgeBaseID = strings.TrimSpace(t.KnowledgeBaseID)
	t.FolderPath = NormalizeKnowledgeFolderPath(t.FolderPath)
	t.KnowledgeID = strings.TrimSpace(t.KnowledgeID)
	switch t.ResourceType {
	case ACLResourceKB:
		t.FolderPath = ""
		t.KnowledgeID = ""
	case ACLResourceFolder:
		t.KnowledgeID = ""
	case ACLResourceKnowledge:
		// FolderPath may optionally be passed as context for preview inheritance
	}
}

// OrgMemberDepartmentInfo describes a user's membership inside a department.
type OrgMemberDepartmentInfo struct {
	DepartmentID   string `json:"department_id"`
	DepartmentName string `json:"department_name"`
	IsPrimary      bool   `json:"is_primary"`
	IsLeader       bool   `json:"is_leader"`
}

// OrgMemberView is the API projection of a tenant member's organizational profile.
type OrgMemberView struct {
	UserID       string                    `json:"user_id"`
	Username     string                    `json:"username"`
	Email        string                    `json:"email"`
	Avatar       string                    `json:"avatar,omitempty"`
	TenantRole    TenantRole                `json:"tenant_role"`
	IsSystemAdmin bool                      `json:"is_system_admin,omitempty"`
	RankID       *string                   `json:"rank_id,omitempty"`
	RankName     string                    `json:"rank_name,omitempty"`
	RankLevel    *int                      `json:"rank_level,omitempty"`
	Departments  []OrgMemberDepartmentInfo `json:"departments"`
	IdentityTags []IdentityTag             `json:"identity_tags"`
	GroupIDs     []string                  `json:"group_ids"`
}

// MemberDepartmentAssignment is used when updating a member's department memberships.
type MemberDepartmentAssignment struct {
	DepartmentID string `json:"department_id" binding:"required"`
	IsPrimary    bool   `json:"is_primary"`
	IsLeader     bool   `json:"is_leader"`
}

// UpdateMemberOrgProfileRequest updates a member's rank, departments, and identity tags.
type UpdateMemberOrgProfileRequest struct {
	RankID          *string                      `json:"rank_id"`
	Departments     []MemberDepartmentAssignment `json:"departments"`
	IdentityTagIDs  []string                     `json:"identity_tag_ids"`
}

// EffectiveMemberEntry describes one user's resolved permission in an ACL preview.
type EffectiveMemberEntry struct {
	UserID          string        `json:"user_id"`
	Username        string        `json:"username"`
	Email           string        `json:"email"`
	Avatar          string        `json:"avatar,omitempty"`
	DepartmentNames []string      `json:"department_names"`
	RankName        string        `json:"rank_name,omitempty"`
	Permission      ACLPermission `json:"permission"`
	Source          string        `json:"source"` // "system_admin", "tenant_admin", "creator", "dept_leader", "rule", "denied"
	Reason          string        `json:"reason,omitempty"`
}

// EffectiveMembersPreview is returned for the right-hand preview pane in the ACL drawer.
type EffectiveMembersPreview struct {
	AllowedMembers []EffectiveMemberEntry `json:"allowed_members"`
	DeniedMembers  []EffectiveMemberEntry `json:"denied_members"`
}

// DocumentScopeEntry is a lightweight (id, folder_path) tuple used for search scope calculation.
type DocumentScopeEntry struct {
	ID         string `gorm:"column:id"`
	FolderPath string `gorm:"column:folder_path"`
}

// KBEffectiveAccess summarizes a user's effective access on a KnowledgeBase.
type KBEffectiveAccess struct {
	WholeKBPerm      ACLPermission `json:"whole_kb_perm"`
	EffectivePerm    ACLPermission `json:"effective_perm"`
	HasPartialAccess bool          `json:"has_partial_access"`
	CanManage        bool          `json:"can_manage"`
	ExplicitlyDenied bool          `json:"explicitly_denied"`
}

// SearchScopeMode indicates how a KB should be filtered in retrieval.
type SearchScopeMode string

const (
	SearchScopeAll     SearchScopeMode = "all"
	SearchScopeInclude SearchScopeMode = "include"
	SearchScopeExclude SearchScopeMode = "exclude"
	SearchScopeNone    SearchScopeMode = "none"
)

// KBSearchScope describes the resolved document-level filter for a single KB.
type KBSearchScope struct {
	KnowledgeBaseID     string
	TenantID            uint64
	Mode                SearchScopeMode
	AllowedKnowledgeIDs []string
	ExcludedKnowledgeIDs []string
}

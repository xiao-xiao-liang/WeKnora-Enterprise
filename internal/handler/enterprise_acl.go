package handler

import (
	"encoding/json"
	"net/http"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// EnterpriseACLHandler serves organization hierarchy and fine-grained resource ACL APIs.
type EnterpriseACLHandler struct {
	orgService   interfaces.EnterpriseOrgService
	aclEngine    interfaces.EnterprisePermissionEngine
	kbService    interfaces.KnowledgeBaseService
	auditService interfaces.AuditLogService
}

// NewEnterpriseACLHandler constructs EnterpriseACLHandler.
func NewEnterpriseACLHandler(
	orgService interfaces.EnterpriseOrgService,
	aclEngine interfaces.EnterprisePermissionEngine,
	kbService interfaces.KnowledgeBaseService,
	auditService interfaces.AuditLogService,
) *EnterpriseACLHandler {
	return &EnterpriseACLHandler{
		orgService:   orgService,
		aclEngine:    aclEngine,
		kbService:    kbService,
		auditService: auditService,
	}
}

func (h *EnterpriseACLHandler) callerTenantID(c *gin.Context) (uint64, bool) {
	tid := types.CallerFromContext(c.Request.Context()).TenantID
	if tid == 0 {
		tid = c.GetUint64(types.TenantIDContextKey.String())
	}
	if tid == 0 {
		_ = c.Error(apperrors.NewUnauthorizedError("workspace context missing"))
		return 0, false
	}
	return tid, true
}

// --- Departments ---

func (h *EnterpriseACLHandler) ListDepartments(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	tree, flat, err := h.orgService.ListDepartmentTree(c.Request.Context(), tid)
	if err != nil {
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"tree": tree,
			"flat": flat,
		},
	})
}

type departmentPayload struct {
	ParentID  *string `json:"parent_id"`
	Name      string  `json:"name" binding:"required"`
	SortOrder int     `json:"sort_order"`
}

func (h *EnterpriseACLHandler) CreateDepartment(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	var req departmentPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	dept, err := h.orgService.CreateDepartment(c.Request.Context(), tid, req.ParentID, req.Name, req.SortOrder)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": dept})
}

func (h *EnterpriseACLHandler) UpdateDepartment(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	var req departmentPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	dept, err := h.orgService.UpdateDepartment(c.Request.Context(), tid, id, req.ParentID, req.Name, req.SortOrder)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": dept})
}

func (h *EnterpriseACLHandler) DeleteDepartment(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if err := h.orgService.DeleteDepartment(c.Request.Context(), tid, id); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// --- Org Members ---

func (h *EnterpriseACLHandler) ListOrgMembers(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	members, err := h.orgService.ListOrgMembers(c.Request.Context(), tid)
	if err != nil {
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": members})
}

func (h *EnterpriseACLHandler) UpdateMemberProfile(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	userID := strings.TrimSpace(c.Param("userId"))
	var req types.UpdateMemberOrgProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	updated, err := h.orgService.UpdateMemberProfile(c.Request.Context(), tid, userID, req)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": updated})
}

// --- Ranks ---

func (h *EnterpriseACLHandler) ListRanks(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	ranks, err := h.orgService.ListRanks(c.Request.Context(), tid)
	if err != nil {
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": ranks})
}

type rankPayload struct {
	Name      string `json:"name" binding:"required"`
	Level     int    `json:"level"`
	SortOrder int    `json:"sort_order"`
}

func (h *EnterpriseACLHandler) CreateRank(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	var req rankPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	rank, err := h.orgService.CreateRank(c.Request.Context(), tid, req.Name, req.Level, req.SortOrder)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": rank})
}

func (h *EnterpriseACLHandler) UpdateRank(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	var req rankPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	rank, err := h.orgService.UpdateRank(c.Request.Context(), tid, id, req.Name, req.Level, req.SortOrder)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rank})
}

func (h *EnterpriseACLHandler) DeleteRank(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	if err := h.orgService.DeleteRank(c.Request.Context(), tid, strings.TrimSpace(c.Param("id"))); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// --- Identity Tags ---

func (h *EnterpriseACLHandler) ListIdentityTags(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	tags, err := h.orgService.ListIdentityTags(c.Request.Context(), tid)
	if err != nil {
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": tags})
}

type identityTagPayload struct {
	Name        string `json:"name" binding:"required"`
	Description string `json:"description"`
	Color       string `json:"color"`
}

func (h *EnterpriseACLHandler) CreateIdentityTag(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	var req identityTagPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	tag, err := h.orgService.CreateIdentityTag(c.Request.Context(), tid, req.Name, req.Description, req.Color)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": tag})
}

func (h *EnterpriseACLHandler) UpdateIdentityTag(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	var req identityTagPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	tag, err := h.orgService.UpdateIdentityTag(c.Request.Context(), tid, strings.TrimSpace(c.Param("id")), req.Name, req.Description, req.Color)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": tag})
}

func (h *EnterpriseACLHandler) DeleteIdentityTag(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	if err := h.orgService.DeleteIdentityTag(c.Request.Context(), tid, strings.TrimSpace(c.Param("id"))); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// --- User Groups ---

func (h *EnterpriseACLHandler) ListUserGroups(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	groups, err := h.orgService.ListUserGroups(c.Request.Context(), tid)
	if err != nil {
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": groups})
}

type userGroupPayload struct {
	Name        string   `json:"name" binding:"required"`
	Description string   `json:"description"`
	MemberIDs   []string `json:"member_ids"`
}

func (h *EnterpriseACLHandler) CreateUserGroup(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	var req userGroupPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	caller := types.CallerFromContext(c.Request.Context())
	group, err := h.orgService.CreateUserGroup(c.Request.Context(), tid, req.Name, req.Description, caller.UserID, req.MemberIDs)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": group})
}

func (h *EnterpriseACLHandler) UpdateUserGroup(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	var req userGroupPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	group, err := h.orgService.UpdateUserGroup(c.Request.Context(), tid, strings.TrimSpace(c.Param("id")), req.Name, req.Description)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": group})
}

func (h *EnterpriseACLHandler) DeleteUserGroup(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	if err := h.orgService.DeleteUserGroup(c.Request.Context(), tid, strings.TrimSpace(c.Param("id"))); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

type userGroupMembersPayload struct {
	UserIDs []string `json:"user_ids"`
}

func (h *EnterpriseACLHandler) ReplaceUserGroupMembers(c *gin.Context) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return
	}
	var req userGroupMembersPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	if err := h.orgService.ReplaceUserGroupMembers(c.Request.Context(), tid, strings.TrimSpace(c.Param("id")), req.UserIDs); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// --- Resource ACL Rules & Effective Preview ---

func (h *EnterpriseACLHandler) loadTargetKB(c *gin.Context, kbID string) (*types.KnowledgeBase, bool) {
	tid, ok := h.callerTenantID(c)
	if !ok {
		return nil, false
	}
	kb, err := h.kbService.GetKnowledgeBaseByIDOnly(c.Request.Context(), kbID)
	if err != nil || kb == nil || kb.TenantID != tid {
		_ = c.Error(apperrors.NewNotFoundError("knowledge base not found"))
		return nil, false
	}
	return kb, true
}

func (h *EnterpriseACLHandler) GetRules(c *gin.Context) {
	target := types.ACLTarget{
		ResourceType:    types.ACLResourceType(strings.TrimSpace(c.Query("resource_type"))),
		KnowledgeBaseID: strings.TrimSpace(c.Query("kb_id")),
		FolderPath:      c.Query("folder_path"),
		KnowledgeID:     strings.TrimSpace(c.Query("knowledge_id")),
	}
	if !target.ResourceType.IsValid() || target.KnowledgeBaseID == "" {
		_ = c.Error(apperrors.NewBadRequestError("resource_type and kb_id are required"))
		return
	}
	kb, ok := h.loadTargetKB(c, target.KnowledgeBaseID)
	if !ok {
		return
	}
	rules, err := h.aclEngine.ListRules(c.Request.Context(), kb, target)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"rules":               rules,
			"owner_department_id": kb.OwnerDepartmentID,
			"acl_enabled":         kb.ACLEnabled,
		},
	})
}

type putACLRulesRequest struct {
	ResourceType        types.ACLResourceType    `json:"resource_type" binding:"required"`
	KnowledgeBaseID     string                   `json:"knowledge_base_id" binding:"required"`
	FolderPath          string                   `json:"folder_path"`
	KnowledgeID         string                   `json:"knowledge_id"`
	OwnerDepartmentID   *string                  `json:"owner_department_id"`
	UpdateOwnerDept     bool                     `json:"update_owner_department"`
	Rules               []*types.ResourceACLRule `json:"rules"`
}

func (h *EnterpriseACLHandler) PutRules(c *gin.Context) {
	var req putACLRulesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	kb, ok := h.loadTargetKB(c, req.KnowledgeBaseID)
	if !ok {
		return
	}
	target := types.ACLTarget{
		ResourceType:    req.ResourceType,
		KnowledgeBaseID: req.KnowledgeBaseID,
		FolderPath:      req.FolderPath,
		KnowledgeID:     req.KnowledgeID,
	}
	if err := h.aclEngine.ReplaceRules(
		c.Request.Context(), kb, target, req.OwnerDepartmentID, req.UpdateOwnerDept, req.Rules,
	); err != nil {
		_ = c.Error(err)
		return
	}
	if h.auditService != nil {
		caller := types.CallerFromContext(c.Request.Context())
		detailsBytes, _ := json.Marshal(map[string]interface{}{
			"knowledge_base_id": kb.ID,
			"folder_path":       types.NormalizeKnowledgeFolderPath(req.FolderPath),
			"knowledge_id":      req.KnowledgeID,
			"rule_count":        len(req.Rules),
		})
		_ = h.auditService.Log(c.Request.Context(), &types.AuditLog{
			TenantID:      kb.TenantID,
			Action:        types.AuditAction("acl.rules_updated"),
			ActorUserID:   caller.UserID,
			ActorRole:     string(caller.Role),
			ScopeType:     "knowledge_base",
			ScopeID:       kb.ID,
			TargetType:    string(req.ResourceType),
			TargetID:      kb.ID,
			RequestPath:   c.Request.URL.Path,
			RequestMethod: c.Request.Method,
			Outcome:       types.AuditOutcome("success"),
			Details:       types.JSON(detailsBytes),
		})
	}
	rules, err := h.aclEngine.ListRules(c.Request.Context(), kb, target)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"rules":               rules,
			"owner_department_id": kb.OwnerDepartmentID,
		},
	})
}

func (h *EnterpriseACLHandler) GetEffectiveMembers(c *gin.Context) {
	target := types.ACLTarget{
		ResourceType:    types.ACLResourceType(strings.TrimSpace(c.Query("resource_type"))),
		KnowledgeBaseID: strings.TrimSpace(c.Query("kb_id")),
		FolderPath:      c.Query("folder_path"),
		KnowledgeID:     strings.TrimSpace(c.Query("knowledge_id")),
	}
	if !target.ResourceType.IsValid() || target.KnowledgeBaseID == "" {
		_ = c.Error(apperrors.NewBadRequestError("resource_type and kb_id are required"))
		return
	}
	kb, ok := h.loadTargetKB(c, target.KnowledgeBaseID)
	if !ok {
		return
	}
	preview, err := h.aclEngine.PreviewEffectiveMembers(
		c.Request.Context(), kb, target, nil, false, nil, false,
	)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": preview})
}

type previewEffectiveMembersRequest struct {
	ResourceType         types.ACLResourceType    `json:"resource_type" binding:"required"`
	KnowledgeBaseID      string                   `json:"knowledge_base_id" binding:"required"`
	FolderPath           string                   `json:"folder_path"`
	KnowledgeID          string                   `json:"knowledge_id"`
	OwnerDepartmentID    *string                  `json:"owner_department_id"`
	UseOwnerDeptOverride bool                     `json:"use_owner_dept_override"`
	Rules                []*types.ResourceACLRule `json:"rules"`
	UseDraftRules        bool                     `json:"use_draft_rules"`
}

func (h *EnterpriseACLHandler) PreviewEffectiveMembers(c *gin.Context) {
	var req previewEffectiveMembersRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	kb, ok := h.loadTargetKB(c, req.KnowledgeBaseID)
	if !ok {
		return
	}
	target := types.ACLTarget{
		ResourceType:    req.ResourceType,
		KnowledgeBaseID: req.KnowledgeBaseID,
		FolderPath:      req.FolderPath,
		KnowledgeID:     req.KnowledgeID,
	}
	preview, err := h.aclEngine.PreviewEffectiveMembers(
		c.Request.Context(),
		kb,
		target,
		req.OwnerDepartmentID,
		req.UseOwnerDeptOverride,
		req.Rules,
		req.UseDraftRules,
	)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": preview})
}

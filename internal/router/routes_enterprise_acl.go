package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterEnterpriseACLRoutes registers /api/v1/org/* and /api/v1/acl/* endpoints.
func RegisterEnterpriseACLRoutes(r *gin.RouterGroup, h *handler.EnterpriseACLHandler, g *rbacGuards) {
	if h == nil {
		return
	}
	org := r.Group("/org")
	{
		org.GET("/departments", g.Viewer(), h.ListDepartments)
		org.POST("/departments", g.AdminOrSystemAdmin(), h.CreateDepartment)
		org.PUT("/departments/:id", g.AdminOrSystemAdmin(), h.UpdateDepartment)
		org.DELETE("/departments/:id", g.AdminOrSystemAdmin(), h.DeleteDepartment)

		org.GET("/members", g.Viewer(), h.ListOrgMembers)
		org.PUT("/members/:userId/profile", g.AdminOrSystemAdmin(), h.UpdateMemberProfile)

		org.GET("/ranks", g.Viewer(), h.ListRanks)
		org.POST("/ranks", g.AdminOrSystemAdmin(), h.CreateRank)
		org.PUT("/ranks/:id", g.AdminOrSystemAdmin(), h.UpdateRank)
		org.DELETE("/ranks/:id", g.AdminOrSystemAdmin(), h.DeleteRank)

		org.GET("/identity-tags", g.Viewer(), h.ListIdentityTags)
		org.POST("/identity-tags", g.AdminOrSystemAdmin(), h.CreateIdentityTag)
		org.PUT("/identity-tags/:id", g.AdminOrSystemAdmin(), h.UpdateIdentityTag)
		org.DELETE("/identity-tags/:id", g.AdminOrSystemAdmin(), h.DeleteIdentityTag)

		org.GET("/groups", g.Viewer(), h.ListUserGroups)
		org.POST("/groups", g.AdminOrSystemAdmin(), h.CreateUserGroup)
		org.PUT("/groups/:id", g.AdminOrSystemAdmin(), h.UpdateUserGroup)
		org.DELETE("/groups/:id", g.AdminOrSystemAdmin(), h.DeleteUserGroup)
		org.PUT("/groups/:id/members", g.AdminOrSystemAdmin(), h.ReplaceUserGroupMembers)
	}

	aclGrp := r.Group("/acl")
	{
		aclGrp.GET("/rules", g.Viewer(), h.GetRules)
		aclGrp.PUT("/rules", g.Viewer(), h.PutRules)
		aclGrp.GET("/effective-members", g.Viewer(), h.GetEffectiveMembers)
		aclGrp.POST("/preview-effective-members", g.Viewer(), h.PreviewEffectiveMembers)
	}
}

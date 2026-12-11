package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterOntologyRoutes 注册 /api/v1/ontology/* 路由并绑定租户 RBAC 与 API-Key 策略。
// 外部业务数据库连接属于空间级基础设施与凭据资源：读列表/详情/状态/目录/术语限 Viewer+，
// 写操作、远端连接探测及触发离线编译限 Admin+，API-Key 通道仅对完全访问（Full-Access）密钥开放。
func RegisterOntologyRoutes(r *gin.RouterGroup, h *handler.OntologyHandler, g *rbacGuards) {
	if h == nil {
		return
	}
	dbs := g.apiKeyGroup(r.Group("/ontology/databases"), apiKeyFullAccess())
	{
		dbs.GET("", g.Viewer(), h.ListDatabases)
		dbs.POST("", g.Admin(), h.CreateDatabase)
		dbs.POST("/test", g.Admin(), h.TestConnection)
		dbs.GET("/:id", g.Viewer(), h.GetDatabase)
		dbs.PUT("/:id", g.Admin(), h.UpdateDatabase)
		dbs.DELETE("/:id", g.Admin(), h.DeleteDatabase)
		dbs.POST("/:id/test", g.Admin(), h.TestSavedConnection)
		dbs.GET("/:id/schemas", g.Admin(), h.ListRemoteSchemas)
		dbs.POST("/:id/compile", g.Admin(), h.TriggerCompile)
		dbs.GET("/:id/compile/status", g.Viewer(), h.GetCompileStatus)
		dbs.GET("/:id/catalog", g.Viewer(), h.GetCatalog)
		dbs.GET("/:id/terms", g.Viewer(), h.GetTerms)
	}
}

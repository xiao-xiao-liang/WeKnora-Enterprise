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
	ontRoot := g.apiKeyGroup(r.Group("/ontology"), apiKeyFullAccess())
	{
		ontRoot.POST("/check-answerable", g.Viewer(), h.CheckAnswerableMulti)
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
		dbs.GET("/:id/graph", g.Viewer(), h.GetGraph)
		dbs.POST("/:id/check-answerable", g.Viewer(), h.CheckAnswerable)

		dbs.PUT("/:id/tables/:table_id", g.Admin(), h.UpdateTable)
		dbs.PUT("/:id/columns/:column_id", g.Admin(), h.UpdateColumn)
		dbs.PUT("/:id/terms/:term_id", g.Admin(), h.UpdateTerm)
		dbs.PUT("/:id/column-attributes/:attr_id", g.Admin(), h.UpdateColumnAttribute)

		dbs.POST("/:id/semantic-fks", g.Admin(), h.CreateManualSemanticFK)
		dbs.PUT("/:id/semantic-fks/:fk_id", g.Admin(), h.UpdateSemanticFK)
		dbs.DELETE("/:id/semantic-fks/:fk_id", g.Admin(), h.DeleteSemanticFK)

		dbs.POST("/:id/term-families", g.Admin(), h.CreateTermFamily)
		dbs.PUT("/:id/term-families/:family_id", g.Admin(), h.UpdateTermFamily)
		dbs.DELETE("/:id/term-families/:family_id", g.Admin(), h.DeleteTermFamily)

		dbs.GET("/:id/sql-attributes", g.Viewer(), h.ListSQLAttributes)
		dbs.POST("/:id/sql-attributes", g.Admin(), h.CreateSQLAttribute)
		dbs.POST("/:id/sql-attributes/validate", g.Admin(), h.ValidateSQLAttribute)
		dbs.PUT("/:id/sql-attributes/:attr_id", g.Admin(), h.UpdateSQLAttribute)
		dbs.DELETE("/:id/sql-attributes/:attr_id", g.Admin(), h.DeleteSQLAttribute)
	}
}

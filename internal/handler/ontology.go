package handler

import (
	"errors"
	"io"
	"net/http"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// OntologyHandler 处理智能问数外部业务数据库连接、离线编译、目录/本体浏览与人机协同语义治理 HTTP 请求。
type OntologyHandler struct {
	dbService         interfaces.OntologyDatabaseService
	compileService    interfaces.OntologyCompileService
	governanceService interfaces.OntologyGovernanceService
}

// NewOntologyHandler 创建 OntologyHandler 实例。
func NewOntologyHandler(
	dbService interfaces.OntologyDatabaseService,
	compileService interfaces.OntologyCompileService,
	governanceService interfaces.OntologyGovernanceService,
) *OntologyHandler {
	return &OntologyHandler{
		dbService:         dbService,
		compileService:    compileService,
		governanceService: governanceService,
	}
}

// OntologySchemasPayload 表示远端数据库 Schema 列表响应载荷。
type OntologySchemasPayload struct {
	Schemas []string `json:"schemas"`
}

// OntologyCompileTriggerPayload 表示触发本体编译任务的请求体参数。
type OntologyCompileTriggerPayload struct {
	Mode string `json:"mode"`
}

func (h *OntologyHandler) callerIdentity(c *gin.Context) (uint64, string, bool) {
	caller := types.CallerFromContext(c.Request.Context())
	tenantID := caller.TenantID
	if tenantID == 0 {
		tenantID = c.GetUint64(types.TenantIDContextKey.String())
	}
	if tenantID == 0 {
		_ = c.Error(apperrors.NewUnauthorizedError("workspace context missing"))
		return 0, "", false
	}
	return tenantID, caller.UserID, true
}

func (h *OntologyHandler) ensureAvailable(c *gin.Context) bool {
	if !h.IsAvailable() {
		_ = c.Error(apperrors.NewServiceUnavailableError(types.ErrOntologyUnavailable.Error()))
		return false
	}
	return true
}

// IsAvailable 返回外部业务数据源管理能力在当前部署模式下是否可用。
func (h *OntologyHandler) IsAvailable() bool {
	return h != nil && h.dbService != nil && h.dbService.IsAvailable()
}

func (h *OntologyHandler) ensureCompileAvailable(c *gin.Context) bool {
	if h == nil || h.compileService == nil || !h.compileService.IsAvailable() {
		_ = c.Error(apperrors.NewServiceUnavailableError(types.ErrOntologyUnavailable.Error()))
		return false
	}
	return true
}

func (h *OntologyHandler) ensureGovernanceAvailable(c *gin.Context) bool {
	if h == nil || h.governanceService == nil || !h.governanceService.IsAvailable() {
		_ = c.Error(apperrors.NewServiceUnavailableError(types.ErrOntologyUnavailable.Error()))
		return false
	}
	return true
}

func (h *OntologyHandler) handleError(c *gin.Context, err error) {
	if err == nil {
		return
	}
	if appErr, ok := apperrors.IsAppError(err); ok {
		_ = c.Error(appErr)
		return
	}
	switch {
	case errors.Is(err, types.ErrOntologyUnavailable),
		errors.Is(err, types.ErrOntologyEncryptionUnavailable):
		_ = c.Error(apperrors.NewServiceUnavailableError(err.Error()))
	case errors.Is(err, types.ErrOntologyInvalidSQLAttribute):
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
	case errors.Is(err, types.ErrOntologyDatabaseNotFound),
		errors.Is(err, types.ErrOntologyObjectNotFound):
		_ = c.Error(apperrors.NewNotFoundError(err.Error()))
	case errors.Is(err, types.ErrOntologyDatabaseConflict),
		errors.Is(err, types.ErrOntologyCompileInProgress),
		errors.Is(err, types.ErrOntologySemanticFKConflict),
		errors.Is(err, types.ErrOntologyTermFamilyConflict),
		errors.Is(err, types.ErrOntologySQLAttributeConflict):
		_ = c.Error(apperrors.NewConflictError(err.Error()))
	default:
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
	}
}

// ListDatabases godoc
// @Summary      List ontology databases
// @Description  List external business database connections configured in the current workspace
// @Tags         Ontology
// @Produce      json
// @Success      200  {object}  handler.DataResponse{data=[]interfaces.OntologyDatabaseDTO}  "Database list"
// @Failure      401  {object}  apperrors.AppError  "Unauthorized"
// @Failure      403  {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      503  {object}  apperrors.AppError  "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases [get]
func (h *OntologyHandler) ListDatabases(c *gin.Context) {
	tenantID, _, ok := h.callerIdentity(c)
	if !ok || !h.ensureAvailable(c) {
		return
	}
	items, err := h.dbService.ListDatabases(c.Request.Context(), tenantID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
}

// CreateDatabase godoc
// @Summary      Create ontology database
// @Description  Create and encrypt an external business database connection for the current workspace
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        request  body      interfaces.OntologyDatabaseCreateInput  true  "Database connection config"
// @Success      201      {object}  handler.DataResponse{data=interfaces.OntologyDatabaseDTO}  "Created database"
// @Failure      400      {object}  apperrors.AppError  "Invalid request"
// @Failure      401      {object}  apperrors.AppError  "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      409      {object}  apperrors.AppError  "Duplicate database name"
// @Failure      503      {object}  apperrors.AppError  "Ontology service or encryption unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases [post]
func (h *OntologyHandler) CreateDatabase(c *gin.Context) {
	tenantID, userID, ok := h.callerIdentity(c)
	if !ok || !h.ensureAvailable(c) {
		return
	}
	var req interfaces.OntologyDatabaseCreateInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	req.CreatedBy = userID

	created, err := h.dbService.CreateDatabase(c.Request.Context(), tenantID, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data":    created,
	})
}

// GetDatabase godoc
// @Summary      Get ontology database
// @Description  Retrieve a single external business database connection by ID
// @Tags         Ontology
// @Produce      json
// @Param        id   path      string  true  "Database ID"
// @Success      200  {object}  handler.DataResponse{data=interfaces.OntologyDatabaseDTO}  "Database details"
// @Failure      401  {object}  apperrors.AppError  "Unauthorized"
// @Failure      403  {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      404  {object}  apperrors.AppError  "Database not found"
// @Failure      503  {object}  apperrors.AppError  "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id} [get]
func (h *OntologyHandler) GetDatabase(c *gin.Context) {
	tenantID, _, ok := h.callerIdentity(c)
	if !ok || !h.ensureAvailable(c) {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		_ = c.Error(apperrors.NewBadRequestError("database id is required"))
		return
	}
	item, err := h.dbService.GetDatabase(c.Request.Context(), tenantID, id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    item,
	})
}

// UpdateDatabase godoc
// @Summary      Update ontology database
// @Description  Update an external business database connection; empty password preserves existing credentials
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id       path      string                                  true  "Database ID"
// @Param        request  body      interfaces.OntologyDatabaseUpdateInput  true  "Updated database config"
// @Success      200      {object}  handler.DataResponse{data=interfaces.OntologyDatabaseDTO}  "Updated database"
// @Failure      400      {object}  apperrors.AppError  "Invalid request"
// @Failure      401      {object}  apperrors.AppError  "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      404      {object}  apperrors.AppError  "Database not found"
// @Failure      409      {object}  apperrors.AppError  "Duplicate database name"
// @Failure      503      {object}  apperrors.AppError  "Ontology service or encryption unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id} [put]
func (h *OntologyHandler) UpdateDatabase(c *gin.Context) {
	tenantID, _, ok := h.callerIdentity(c)
	if !ok || !h.ensureAvailable(c) {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		_ = c.Error(apperrors.NewBadRequestError("database id is required"))
		return
	}
	var req interfaces.OntologyDatabaseUpdateInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	updated, err := h.dbService.UpdateDatabase(c.Request.Context(), tenantID, id, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    updated,
	})
}

// DeleteDatabase godoc
// @Summary      Delete ontology database
// @Description  Delete an external business database connection and its compiled ontology metadata
// @Tags         Ontology
// @Produce      json
// @Param        id   path      string  true  "Database ID"
// @Success      200  {object}  handler.MessageResponse  "Deleted"
// @Failure      401  {object}  apperrors.AppError          "Unauthorized"
// @Failure      403  {object}  handler.ErrorMessageResponse          "Forbidden"
// @Failure      404  {object}  apperrors.AppError          "Database not found"
// @Failure      503  {object}  apperrors.AppError          "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id} [delete]
func (h *OntologyHandler) DeleteDatabase(c *gin.Context) {
	tenantID, _, ok := h.callerIdentity(c)
	if !ok || !h.ensureAvailable(c) {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		_ = c.Error(apperrors.NewBadRequestError("database id is required"))
		return
	}
	if err := h.dbService.DeleteDatabase(c.Request.Context(), tenantID, id); err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "database deleted",
	})
}

// TestConnection godoc
// @Summary      Test unsaved ontology database connection
// @Description  Probe connectivity and list remote schemas for an unsaved database configuration
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        request  body      interfaces.OntologyConnectionTestInput  true  "Connection test params"
// @Success      200      {object}  handler.DataResponse{data=interfaces.OntologyConnectionTestResult}  "Test result"
// @Failure      400      {object}  apperrors.AppError  "Invalid request"
// @Failure      401      {object}  apperrors.AppError  "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      503      {object}  apperrors.AppError  "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/test [post]
func (h *OntologyHandler) TestConnection(c *gin.Context) {
	_, _, ok := h.callerIdentity(c)
	if !ok || !h.ensureAvailable(c) {
		return
	}
	var req interfaces.OntologyConnectionTestInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	result, err := h.dbService.TestConnection(c.Request.Context(), &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    result,
	})
}

// TestSavedConnection godoc
// @Summary      Test saved ontology database connection
// @Description  Decrypt stored credentials and probe connectivity for an existing database connection
// @Tags         Ontology
// @Produce      json
// @Param        id   path      string  true  "Database ID"
// @Success      200  {object}  handler.DataResponse{data=interfaces.OntologyConnectionTestResult}  "Test result"
// @Failure      401  {object}  apperrors.AppError  "Unauthorized"
// @Failure      403  {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      404  {object}  apperrors.AppError  "Database not found"
// @Failure      503  {object}  apperrors.AppError  "Ontology service or encryption unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/test [post]
func (h *OntologyHandler) TestSavedConnection(c *gin.Context) {
	tenantID, _, ok := h.callerIdentity(c)
	if !ok || !h.ensureAvailable(c) {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		_ = c.Error(apperrors.NewBadRequestError("database id is required"))
		return
	}
	result, err := h.dbService.TestSavedConnection(c.Request.Context(), tenantID, id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    result,
	})
}

// ListRemoteSchemas godoc
// @Summary      List remote schemas of ontology database
// @Description  Connect to a saved external business database in read-only mode and list visible schemas
// @Tags         Ontology
// @Produce      json
// @Param        id   path      string  true  "Database ID"
// @Success      200  {object}  handler.DataResponse{data=handler.OntologySchemasPayload}  "Remote schemas"
// @Failure      401  {object}  apperrors.AppError  "Unauthorized"
// @Failure      403  {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      404  {object}  apperrors.AppError  "Database not found"
// @Failure      503  {object}  apperrors.AppError  "Ontology service or encryption unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/schemas [get]
func (h *OntologyHandler) ListRemoteSchemas(c *gin.Context) {
	tenantID, _, ok := h.callerIdentity(c)
	if !ok || !h.ensureAvailable(c) {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		_ = c.Error(apperrors.NewBadRequestError("database id is required"))
		return
	}
	schemas, err := h.dbService.ListRemoteSchemas(c.Request.Context(), tenantID, id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": OntologySchemasPayload{
			Schemas: schemas,
		},
	})
}

// TriggerCompile godoc
// @Summary      Trigger ontology compilation
// @Description  Enqueue an asynchronous offline ontology compilation job (incremental or full)
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id       path      string                        true   "Database ID"
// @Param        request  body      handler.OntologyCompileTriggerPayload  false  "Compile mode (incremental | full)"
// @Success      202      {object}  handler.DataResponse{data=types.OntologyCompilationRun}  "Accepted compilation run"
// @Failure      400      {object}  apperrors.AppError  "Invalid request"
// @Failure      401      {object}  apperrors.AppError  "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      404      {object}  apperrors.AppError  "Database not found"
// @Failure      409      {object}  apperrors.AppError  "Compilation already in progress"
// @Failure      503      {object}  apperrors.AppError  "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/compile [post]
func (h *OntologyHandler) TriggerCompile(c *gin.Context) {
	tenantID, _, ok := h.callerIdentity(c)
	if !ok || !h.ensureCompileAvailable(c) {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		_ = c.Error(apperrors.NewBadRequestError("database id is required"))
		return
	}
	var req OntologyCompileTriggerPayload
	if c.Request != nil && c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			_ = c.Error(apperrors.NewBadRequestError(err.Error()))
			return
		}
	}
	run, err := h.compileService.TriggerCompile(c.Request.Context(), tenantID, id, req.Mode)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{
		"success": true,
		"data":    run,
	})
}

// GetCompileStatus godoc
// @Summary      Get ontology compilation status
// @Description  Retrieve current compilation state and recent compilation runs for a database
// @Tags         Ontology
// @Produce      json
// @Param        id   path      string  true  "Database ID"
// @Success      200  {object}  handler.DataResponse{data=interfaces.OntologyCompileStatusDTO}  "Compilation status"
// @Failure      401  {object}  apperrors.AppError  "Unauthorized"
// @Failure      403  {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      404  {object}  apperrors.AppError  "Database not found"
// @Failure      503  {object}  apperrors.AppError  "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/compile/status [get]
func (h *OntologyHandler) GetCompileStatus(c *gin.Context) {
	tenantID, _, ok := h.callerIdentity(c)
	if !ok || !h.ensureCompileAvailable(c) {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		_ = c.Error(apperrors.NewBadRequestError("database id is required"))
		return
	}
	status, err := h.compileService.GetCompileStatus(c.Request.Context(), tenantID, id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    status,
	})
}

// GetCatalog godoc
// @Summary      Browse ontology physical catalog
// @Description  Return schemas, tables, columns and SQL profile statistics in a paginated tree
// @Tags         Ontology
// @Produce      json
// @Param        id         path      string  true   "Database ID"
// @Param        schema     query     string  false  "Filter by schema name"
// @Param        search     query     string  false  "Search schema, table, or column name"
// @Param        certified  query     string  false  "Filter by certification state (all | certified | draft)"
// @Param        page       query     int     false  "Page number (default 1)"
// @Param        page_size  query     int     false  "Page size (default 50, max 200)"
// @Success      200        {object}  handler.DataResponse{data=interfaces.OntologyCatalogDTO}  "Catalog tree"
// @Failure      400        {object}  apperrors.AppError  "Invalid query parameters"
// @Failure      401        {object}  apperrors.AppError  "Unauthorized"
// @Failure      403        {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      404        {object}  apperrors.AppError  "Database not found"
// @Failure      503        {object}  apperrors.AppError  "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/catalog [get]
func (h *OntologyHandler) GetCatalog(c *gin.Context) {
	tenantID, _, ok := h.callerIdentity(c)
	if !ok || !h.ensureCompileAvailable(c) {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		_ = c.Error(apperrors.NewBadRequestError("database id is required"))
		return
	}
	var query interfaces.OntologyCatalogQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	catalog, err := h.compileService.GetCatalog(c.Request.Context(), tenantID, id, &query)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    catalog,
	})
}

// GetTerms godoc
// @Summary      Browse ontology semantic terms
// @Description  Return compiled business Terms, linked tables/attributes, term families, and semantic FKs
// @Tags         Ontology
// @Produce      json
// @Param        id         path      string  true   "Database ID"
// @Param        search     query     string  false  "Search term, synonym, or column attribute"
// @Param        certified  query     string  false  "Filter by certification state (all | certified | draft)"
// @Param        page       query     int     false  "Page number (default 1)"
// @Param        page_size  query     int     false  "Page size (default 50, max 200)"
// @Success      200        {object}  handler.DataResponse{data=interfaces.OntologyTermsDTO}  "Semantic terms view"
// @Failure      400        {object}  apperrors.AppError  "Invalid query parameters"
// @Failure      401        {object}  apperrors.AppError  "Unauthorized"
// @Failure      403        {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      404        {object}  apperrors.AppError  "Database not found"
// @Failure      503        {object}  apperrors.AppError  "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/terms [get]
func (h *OntologyHandler) GetTerms(c *gin.Context) {
	tenantID, _, ok := h.callerIdentity(c)
	if !ok || !h.ensureCompileAvailable(c) {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		_ = c.Error(apperrors.NewBadRequestError("database id is required"))
		return
	}
	var query interfaces.OntologyTermsQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	terms, err := h.compileService.GetTerms(c.Request.Context(), tenantID, id, &query)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    terms,
	})
}

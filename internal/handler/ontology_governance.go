package handler

import (
	"net/http"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

var _ *types.OntologyTermFamily

func (h *OntologyHandler) requireDBAndObjectParams(c *gin.Context, objectParam, objectLabel string) (uint64, string, string, bool) {
	tenantID, _, ok := h.callerIdentity(c)
	if !ok || !h.ensureGovernanceAvailable(c) {
		return 0, "", "", false
	}
	dbID := strings.TrimSpace(c.Param("id"))
	if dbID == "" {
		_ = c.Error(apperrors.NewBadRequestError("database id is required"))
		return 0, "", "", false
	}
	objID := strings.TrimSpace(c.Param(objectParam))
	if objID == "" {
		_ = c.Error(apperrors.NewBadRequestError(objectLabel + " id is required"))
		return 0, "", "", false
	}
	return tenantID, dbID, objID, true
}

func (h *OntologyHandler) requireDBParam(c *gin.Context) (uint64, string, bool) {
	tenantID, _, ok := h.callerIdentity(c)
	if !ok || !h.ensureGovernanceAvailable(c) {
		return 0, "", false
	}
	dbID := strings.TrimSpace(c.Param("id"))
	if dbID == "" {
		_ = c.Error(apperrors.NewBadRequestError("database id is required"))
		return 0, "", false
	}
	return tenantID, dbID, true
}

// UpdateTable godoc
// @Summary      Update ontology table governance
// @Description  Edit and certify table description or junction table flag, with immediate single-object re-embedding
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id        path      string                                    true  "Database ID"
// @Param        table_id  path      string                                    true  "Table ID"
// @Param        request   body      interfaces.OntologyTableGovernanceInput   true  "Table governance payload"
// @Success      200       {object}  handler.DataResponse{data=interfaces.OntologyTableGovernanceResult}  "Updated table"
// @Failure      400       {object}  apperrors.AppError                        "Invalid request"
// @Failure      401       {object}  apperrors.AppError                        "Unauthorized"
// @Failure      403       {object}  handler.ErrorMessageResponse              "Forbidden"
// @Failure      404       {object}  apperrors.AppError                        "Database or table not found"
// @Failure      503       {object}  apperrors.AppError                        "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/tables/{table_id} [put]
func (h *OntologyHandler) UpdateTable(c *gin.Context) {
	tenantID, dbID, tableID, ok := h.requireDBAndObjectParams(c, "table_id", "table")
	if !ok {
		return
	}
	var req interfaces.OntologyTableGovernanceInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.UpdateTable(c.Request.Context(), tenantID, dbID, tableID, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// UpdateColumn godoc
// @Summary      Update ontology column governance
// @Description  Edit and certify column description or is_not_useful flag, with immediate re-embedding
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id         path      string                                     true  "Database ID"
// @Param        column_id  path      string                                     true  "Column ID"
// @Param        request    body      interfaces.OntologyColumnGovernanceInput   true  "Column governance payload"
// @Success      200        {object}  handler.DataResponse{data=interfaces.OntologyColumnGovernanceResult}  "Updated column"
// @Failure      400        {object}  apperrors.AppError                         "Invalid request"
// @Failure      401        {object}  apperrors.AppError                         "Unauthorized"
// @Failure      403        {object}  handler.ErrorMessageResponse               "Forbidden"
// @Failure      404        {object}  apperrors.AppError                         "Database or column not found"
// @Failure      503        {object}  apperrors.AppError                         "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/columns/{column_id} [put]
func (h *OntologyHandler) UpdateColumn(c *gin.Context) {
	tenantID, dbID, columnID, ok := h.requireDBAndObjectParams(c, "column_id", "column")
	if !ok {
		return
	}
	var req interfaces.OntologyColumnGovernanceInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.UpdateColumn(c.Request.Context(), tenantID, dbID, columnID, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// UpdateTerm godoc
// @Summary      Update ontology semantic term
// @Description  Edit and certify business term display name, description, and synonyms, with immediate re-embedding
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id       path      string                                   true  "Database ID"
// @Param        term_id  path      string                                   true  "Term ID"
// @Param        request  body      interfaces.OntologyTermGovernanceInput   true  "Term governance payload"
// @Success      200      {object}  handler.DataResponse{data=interfaces.OntologyTermGovernanceResult}  "Updated term"
// @Failure      400      {object}  apperrors.AppError                       "Invalid request"
// @Failure      401      {object}  apperrors.AppError                       "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse             "Forbidden"
// @Failure      404      {object}  apperrors.AppError                       "Database or term not found"
// @Failure      503      {object}  apperrors.AppError                       "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/terms/{term_id} [put]
func (h *OntologyHandler) UpdateTerm(c *gin.Context) {
	tenantID, dbID, termID, ok := h.requireDBAndObjectParams(c, "term_id", "term")
	if !ok {
		return
	}
	var req interfaces.OntologyTermGovernanceInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.UpdateTerm(c.Request.Context(), tenantID, dbID, termID, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// UpdateColumnAttribute godoc
// @Summary      Update ontology column attribute
// @Description  Edit and certify a semantic column attribute mapped under a business term
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id       path      string                                              true  "Database ID"
// @Param        attr_id  path      string                                              true  "Column Attribute ID"
// @Param        request  body      interfaces.OntologyColumnAttributeGovernanceInput   true  "Column attribute governance payload"
// @Success      200      {object}  handler.DataResponse{data=interfaces.OntologyColumnAttributeGovernanceResult}  "Updated column attribute"
// @Failure      400      {object}  apperrors.AppError                                  "Invalid request"
// @Failure      401      {object}  apperrors.AppError                                  "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse                        "Forbidden"
// @Failure      404      {object}  apperrors.AppError                                  "Database or attribute not found"
// @Failure      503      {object}  apperrors.AppError                                  "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/column-attributes/{attr_id} [put]
func (h *OntologyHandler) UpdateColumnAttribute(c *gin.Context) {
	tenantID, dbID, attrID, ok := h.requireDBAndObjectParams(c, "attr_id", "column attribute")
	if !ok {
		return
	}
	var req interfaces.OntologyColumnAttributeGovernanceInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.UpdateColumnAttribute(c.Request.Context(), tenantID, dbID, attrID, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// CreateManualSemanticFK godoc
// @Summary      Create manual semantic foreign key
// @Description  Create a curated manual semantic foreign key edge between two tables in the same database
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id       path      string                                     true  "Database ID"
// @Param        request  body      interfaces.OntologySemanticFKCreateInput   true  "Manual semantic FK payload"
// @Success      201      {object}  handler.DataResponse{data=interfaces.OntologySemanticFKDTO}  "Created semantic FK"
// @Failure      400      {object}  apperrors.AppError                         "Invalid request"
// @Failure      401      {object}  apperrors.AppError                         "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse               "Forbidden"
// @Failure      404      {object}  apperrors.AppError                         "Database or column not found"
// @Failure      409      {object}  apperrors.AppError                         "Semantic FK already exists"
// @Failure      503      {object}  apperrors.AppError                         "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/semantic-fks [post]
func (h *OntologyHandler) CreateManualSemanticFK(c *gin.Context) {
	tenantID, dbID, ok := h.requireDBParam(c)
	if !ok {
		return
	}
	var req interfaces.OntologySemanticFKCreateInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.CreateManualSemanticFK(c.Request.Context(), tenantID, dbID, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": res})
}

// UpdateSemanticFK godoc
// @Summary      Update semantic foreign key governance
// @Description  Toggle default join, certify edge, or reject/restore an existing semantic foreign key
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id       path      string                                     true  "Database ID"
// @Param        fk_id    path      string                                     true  "Semantic FK ID"
// @Param        request  body      interfaces.OntologySemanticFKUpdateInput   true  "Semantic FK update payload"
// @Success      200      {object}  handler.DataResponse{data=interfaces.OntologySemanticFKDTO}  "Updated semantic FK"
// @Failure      400      {object}  apperrors.AppError                         "Invalid request"
// @Failure      401      {object}  apperrors.AppError                         "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse               "Forbidden"
// @Failure      404      {object}  apperrors.AppError                         "Database or semantic FK not found"
// @Failure      503      {object}  apperrors.AppError                         "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/semantic-fks/{fk_id} [put]
func (h *OntologyHandler) UpdateSemanticFK(c *gin.Context) {
	tenantID, dbID, fkID, ok := h.requireDBAndObjectParams(c, "fk_id", "semantic fk")
	if !ok {
		return
	}
	var req interfaces.OntologySemanticFKUpdateInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.UpdateSemanticFK(c.Request.Context(), tenantID, dbID, fkID, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// DeleteSemanticFK godoc
// @Summary      Delete or soft-reject semantic foreign key
// @Description  Hard-delete a manual semantic FK, or mark a declared/inferred semantic FK as is_rejected
// @Tags         Ontology
// @Produce      json
// @Param        id     path      string  true  "Database ID"
// @Param        fk_id  path      string  true  "Semantic FK ID"
// @Success      200    {object}  handler.DataResponse{data=interfaces.OntologySemanticFKDeleteResult}  "Delete or soft-reject result"
// @Failure      400    {object}  apperrors.AppError              "Invalid request"
// @Failure      401    {object}  apperrors.AppError              "Unauthorized"
// @Failure      403    {object}  handler.ErrorMessageResponse    "Forbidden"
// @Failure      404    {object}  apperrors.AppError              "Database or semantic FK not found"
// @Failure      503    {object}  apperrors.AppError              "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/semantic-fks/{fk_id} [delete]
func (h *OntologyHandler) DeleteSemanticFK(c *gin.Context) {
	tenantID, dbID, fkID, ok := h.requireDBAndObjectParams(c, "fk_id", "semantic fk")
	if !ok {
		return
	}
	res, err := h.governanceService.DeleteSemanticFK(c.Request.Context(), tenantID, dbID, fkID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// CreateTermFamily godoc
// @Summary      Create ontology term family
// @Description  Create and certify a term family grouping isomorphic/sharded tables
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id       path      string                                     true  "Database ID"
// @Param        request  body      interfaces.OntologyTermFamilyCreateInput   true  "Term family payload"
// @Success      201      {object}  handler.DataResponse{data=types.OntologyTermFamily}  "Created term family"
// @Failure      400      {object}  apperrors.AppError                         "Invalid request"
// @Failure      401      {object}  apperrors.AppError                         "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse               "Forbidden"
// @Failure      404      {object}  apperrors.AppError                         "Database or referenced term not found"
// @Failure      409      {object}  apperrors.AppError                         "Duplicate term family name"
// @Failure      503      {object}  apperrors.AppError                         "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/term-families [post]
func (h *OntologyHandler) CreateTermFamily(c *gin.Context) {
	tenantID, dbID, ok := h.requireDBParam(c)
	if !ok {
		return
	}
	var req interfaces.OntologyTermFamilyCreateInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.CreateTermFamily(c.Request.Context(), tenantID, dbID, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": res})
}

// UpdateTermFamily godoc
// @Summary      Update ontology term family
// @Description  Edit and certify term family name, pattern, or member term IDs
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id         path      string                                     true  "Database ID"
// @Param        family_id  path      string                                     true  "Term Family ID"
// @Param        request    body      interfaces.OntologyTermFamilyUpdateInput   true  "Term family update payload"
// @Success      200        {object}  handler.DataResponse{data=types.OntologyTermFamily}  "Updated term family"
// @Failure      400        {object}  apperrors.AppError                         "Invalid request"
// @Failure      401        {object}  apperrors.AppError                         "Unauthorized"
// @Failure      403        {object}  handler.ErrorMessageResponse               "Forbidden"
// @Failure      404        {object}  apperrors.AppError                         "Database, family, or term not found"
// @Failure      409        {object}  apperrors.AppError                         "Duplicate term family name"
// @Failure      503        {object}  apperrors.AppError                         "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/term-families/{family_id} [put]
func (h *OntologyHandler) UpdateTermFamily(c *gin.Context) {
	tenantID, dbID, familyID, ok := h.requireDBAndObjectParams(c, "family_id", "term family")
	if !ok {
		return
	}
	var req interfaces.OntologyTermFamilyUpdateInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.UpdateTermFamily(c.Request.Context(), tenantID, dbID, familyID, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// DeleteTermFamily godoc
// @Summary      Delete ontology term family
// @Description  Delete an ontology term family by ID
// @Tags         Ontology
// @Produce      json
// @Param        id         path      string  true  "Database ID"
// @Param        family_id  path      string  true  "Term Family ID"
// @Success      200        {object}  handler.MessageResponse       "Deleted"
// @Failure      400        {object}  apperrors.AppError            "Invalid request"
// @Failure      401        {object}  apperrors.AppError            "Unauthorized"
// @Failure      403        {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      404        {object}  apperrors.AppError            "Database or term family not found"
// @Failure      503        {object}  apperrors.AppError            "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/term-families/{family_id} [delete]
func (h *OntologyHandler) DeleteTermFamily(c *gin.Context) {
	tenantID, dbID, familyID, ok := h.requireDBAndObjectParams(c, "family_id", "term family")
	if !ok {
		return
	}
	if err := h.governanceService.DeleteTermFamily(c.Request.Context(), tenantID, dbID, familyID); err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "term family deleted"})
}

// ListSQLAttributes godoc
// @Summary      List ontology standard SQL metrics
// @Description  Return paginated standard SQL metrics filtered by term_id, certified state, or search keyword
// @Tags         Ontology
// @Produce      json
// @Param        id         path      string  true   "Database ID"
// @Param        term_id    query     string  false  "Filter by business term ID"
// @Param        certified  query     string  false  "Filter by certification state (all | certified | draft)"
// @Param        search     query     string  false  "Search metric name, description, or SQL expression"
// @Param        page       query     int     false  "Page number (default 1)"
// @Param        page_size  query     int     false  "Page size (default 50, max 200)"
// @Success      200        {object}  handler.DataResponse{data=interfaces.OntologySQLAttributesDTO}  "Paginated SQL attributes"
// @Failure      400        {object}  apperrors.AppError            "Invalid query parameters"
// @Failure      401        {object}  apperrors.AppError            "Unauthorized"
// @Failure      403        {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      404        {object}  apperrors.AppError            "Database not found"
// @Failure      503        {object}  apperrors.AppError            "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/sql-attributes [get]
func (h *OntologyHandler) ListSQLAttributes(c *gin.Context) {
	tenantID, dbID, ok := h.requireDBParam(c)
	if !ok {
		return
	}
	var query interfaces.OntologySQLAttributesQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.ListSQLAttributes(c.Request.Context(), tenantID, dbID, &query)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// CreateSQLAttribute godoc
// @Summary      Create ontology standard SQL metric
// @Description  Validate SQL expression with sqlguard, persist a standard SQL metric, and index its embedding
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id       path      string                                       true  "Database ID"
// @Param        request  body      interfaces.OntologySQLAttributeCreateInput   true  "SQL metric payload"
// @Success      201      {object}  handler.DataResponse{data=interfaces.OntologySQLAttributeMutationResult}  "Created SQL metric"
// @Failure      400      {object}  apperrors.AppError                           "Invalid request or SQL expression rejected by sqlguard"
// @Failure      401      {object}  apperrors.AppError                           "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse                 "Forbidden"
// @Failure      404      {object}  apperrors.AppError                           "Database or term not found"
// @Failure      409      {object}  apperrors.AppError                           "Duplicate SQL metric name under the same term"
// @Failure      503      {object}  apperrors.AppError                           "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/sql-attributes [post]
func (h *OntologyHandler) CreateSQLAttribute(c *gin.Context) {
	tenantID, dbID, ok := h.requireDBParam(c)
	if !ok {
		return
	}
	var req interfaces.OntologySQLAttributeCreateInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.CreateSQLAttribute(c.Request.Context(), tenantID, dbID, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": res})
}

// UpdateSQLAttribute godoc
// @Summary      Update ontology standard SQL metric
// @Description  Update and certify a standard SQL metric with sqlguard validation and immediate re-embedding
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id       path      string                                       true  "Database ID"
// @Param        attr_id  path      string                                       true  "SQL Attribute ID"
// @Param        request  body      interfaces.OntologySQLAttributeUpdateInput   true  "SQL metric update payload"
// @Success      200      {object}  handler.DataResponse{data=interfaces.OntologySQLAttributeMutationResult}  "Updated SQL metric"
// @Failure      400      {object}  apperrors.AppError                           "Invalid request or SQL expression rejected by sqlguard"
// @Failure      401      {object}  apperrors.AppError                           "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse                 "Forbidden"
// @Failure      404      {object}  apperrors.AppError                           "Database, term, or SQL metric not found"
// @Failure      409      {object}  apperrors.AppError                           "Duplicate SQL metric name under the same term"
// @Failure      503      {object}  apperrors.AppError                           "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/sql-attributes/{attr_id} [put]
func (h *OntologyHandler) UpdateSQLAttribute(c *gin.Context) {
	tenantID, dbID, attrID, ok := h.requireDBAndObjectParams(c, "attr_id", "sql attribute")
	if !ok {
		return
	}
	var req interfaces.OntologySQLAttributeUpdateInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.UpdateSQLAttribute(c.Request.Context(), tenantID, dbID, attrID, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// DeleteSQLAttribute godoc
// @Summary      Delete ontology standard SQL metric
// @Description  Delete a standard SQL metric and remove its vector index entry
// @Tags         Ontology
// @Produce      json
// @Param        id       path      string  true  "Database ID"
// @Param        attr_id  path      string  true  "SQL Attribute ID"
// @Success      200      {object}  handler.DataResponse{data=interfaces.OntologySyncResult}  "Delete sync result"
// @Failure      400      {object}  apperrors.AppError            "Invalid request"
// @Failure      401      {object}  apperrors.AppError            "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      404      {object}  apperrors.AppError            "Database or SQL metric not found"
// @Failure      503      {object}  apperrors.AppError            "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/sql-attributes/{attr_id} [delete]
func (h *OntologyHandler) DeleteSQLAttribute(c *gin.Context) {
	tenantID, dbID, attrID, ok := h.requireDBAndObjectParams(c, "attr_id", "sql attribute")
	if !ok {
		return
	}
	res, err := h.governanceService.DeleteSQLAttribute(c.Request.Context(), tenantID, dbID, attrID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// ValidateSQLAttribute godoc
// @Summary      Validate and dry-run SQL metric expression
// @Description  Run sqlguard read-only and catalog hallucination checks on a metric SQL expression and optionally execute a read-only preview (up to 5 rows)
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id       path      string                                         true  "Database ID"
// @Param        request  body      interfaces.OntologySQLAttributeValidateInput   true  "SQL metric validation payload"
// @Success      200      {object}  handler.DataResponse{data=interfaces.OntologySQLAttributeValidateResult}  "Validation and preview result"
// @Failure      400      {object}  apperrors.AppError                             "Invalid request"
// @Failure      401      {object}  apperrors.AppError                             "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse                   "Forbidden"
// @Failure      404      {object}  apperrors.AppError                             "Database or term not found"
// @Failure      503      {object}  apperrors.AppError                             "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/sql-attributes/validate [post]
func (h *OntologyHandler) ValidateSQLAttribute(c *gin.Context) {
	tenantID, dbID, ok := h.requireDBParam(c)
	if !ok {
		return
	}
	var req interfaces.OntologySQLAttributeValidateInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.ValidateSQLAttribute(c.Request.Context(), tenantID, dbID, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// GetGraph godoc
// @Summary      Get ontology entity relationship graph
// @Description  Return physical tables, semantic foreign key edges, term families, and governance coverage stats
// @Tags         Ontology
// @Produce      json
// @Param        id   path      string  true  "Database ID"
// @Success      200  {object}  handler.DataResponse{data=interfaces.OntologyGraphDTO}  "Ontology graph view"
// @Failure      400  {object}  apperrors.AppError            "Invalid request"
// @Failure      401  {object}  apperrors.AppError            "Unauthorized"
// @Failure      403  {object}  handler.ErrorMessageResponse  "Forbidden"
// @Failure      404  {object}  apperrors.AppError            "Database not found"
// @Failure      503  {object}  apperrors.AppError            "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/graph [get]
func (h *OntologyHandler) GetGraph(c *gin.Context) {
	tenantID, dbID, ok := h.requireDBParam(c)
	if !ok {
		return
	}
	res, err := h.governanceService.GetGraph(c.Request.Context(), tenantID, dbID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// CheckAnswerable godoc
// @Summary      Check whether a single ontology database can answer a question
// @Description  Run a lightweight metadata-only pre-check (no external database connection or SQL execution) evaluating term/table/metric coverage, JoinGraph connectivity, and PII block restrictions
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        id       path      string                                    true  "Database ID"
// @Param        request  body      interfaces.OntologyCheckAnswerableInput   true  "Answerability pre-check payload"
// @Success      200      {object}  handler.DataResponse{data=interfaces.OntologyCheckAnswerableResult}  "Answerability pre-check result"
// @Failure      400      {object}  apperrors.AppError                        "Invalid request"
// @Failure      401      {object}  apperrors.AppError                        "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse              "Forbidden"
// @Failure      404      {object}  apperrors.AppError                        "Database not found"
// @Failure      503      {object}  apperrors.AppError                        "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/databases/{id}/check-answerable [post]
func (h *OntologyHandler) CheckAnswerable(c *gin.Context) {
	tenantID, dbID, ok := h.requireDBParam(c)
	if !ok {
		return
	}
	var req interfaces.OntologyCheckAnswerableInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.CheckAnswerable(c.Request.Context(), tenantID, &interfaces.OntologyMultiCheckAnswerableInput{
		DatabaseIDs: []string{dbID},
		Question:    req.Question,
		UseLLM:      req.UseLLM,
	})
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// CheckAnswerableMulti godoc
// @Summary      Check whether multiple ontology databases can answer a question
// @Description  Run a lightweight metadata-only pre-check across multiple bound databases (verifies tenant ownership for every database ID)
// @Tags         Ontology
// @Accept       json
// @Produce      json
// @Param        request  body      interfaces.OntologyMultiCheckAnswerableInput  true  "Multi-database answerability pre-check payload"
// @Success      200      {object}  handler.DataResponse{data=interfaces.OntologyCheckAnswerableResult}  "Answerability pre-check result"
// @Failure      400      {object}  apperrors.AppError                            "Invalid request"
// @Failure      401      {object}  apperrors.AppError                            "Unauthorized"
// @Failure      403      {object}  handler.ErrorMessageResponse                  "Forbidden"
// @Failure      404      {object}  apperrors.AppError                            "One or more databases not found"
// @Failure      503      {object}  apperrors.AppError                            "Ontology service unavailable"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /ontology/check-answerable [post]
func (h *OntologyHandler) CheckAnswerableMulti(c *gin.Context) {
	tenantID, _, ok := h.callerIdentity(c)
	if !ok {
		return
	}
	if !h.ensureGovernanceAvailable(c) {
		return
	}
	var req interfaces.OntologyMultiCheckAnswerableInput
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	res, err := h.governanceService.CheckAnswerable(c.Request.Context(), tenantID, &req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

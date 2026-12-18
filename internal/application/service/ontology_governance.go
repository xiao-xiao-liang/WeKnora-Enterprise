package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology/compiler"
	"github.com/Tencent/WeKnora/internal/ontology/pii"
	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

const (
	ontologySQLAttrModeQuery      = "query"
	ontologySQLAttrModeExpression = "expression"
	sqlAttributeDryRunMaxRows     = 5
	sqlAttributeDryRunFetchLimit  = sqlAttributeDryRunMaxRows + 1
	sqlAttributeDryRunTimeout     = 10 * time.Second
)

type ontologyGovernanceService struct {
	dbRepo       interfaces.OntologyDatabaseRepository
	catalogRepo  interfaces.OntologyCatalogRepository
	semanticRepo interfaces.OntologySemanticRepository
	dbSvc        interfaces.OntologyDatabaseService
	vecStore     vector.Store
	modelSvc     interfaces.ModelService
}

// NewOntologyGovernanceService 创建人机协同语义治理、单对象重向量化与关系图谱服务实例。
func NewOntologyGovernanceService(
	dbRepo interfaces.OntologyDatabaseRepository,
	catalogRepo interfaces.OntologyCatalogRepository,
	semanticRepo interfaces.OntologySemanticRepository,
	dbSvc interfaces.OntologyDatabaseService,
	vecStore vector.Store,
	modelSvc interfaces.ModelService,
) interfaces.OntologyGovernanceService {
	return &ontologyGovernanceService{
		dbRepo:       dbRepo,
		catalogRepo:  catalogRepo,
		semanticRepo: semanticRepo,
		dbSvc:        dbSvc,
		vecStore:     vecStore,
		modelSvc:     modelSvc,
	}
}

func (s *ontologyGovernanceService) IsAvailable() bool {
	return s != nil &&
		s.dbRepo != nil && s.dbRepo.IsAvailable() &&
		s.catalogRepo != nil && s.catalogRepo.IsAvailable() &&
		s.semanticRepo != nil && s.semanticRepo.IsAvailable()
}

func (s *ontologyGovernanceService) requireDatabase(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
) (*types.OntologyDatabase, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if tenantID == 0 {
		return nil, apperrors.NewUnauthorizedError("workspace context is required")
	}
	dbID := strings.TrimSpace(databaseID)
	if dbID == "" {
		return nil, apperrors.NewBadRequestError("database_id is required")
	}
	return s.dbRepo.GetByID(ctx, tenantID, dbID)
}

func (s *ontologyGovernanceService) UpdateTable(
	ctx context.Context,
	tenantID uint64,
	databaseID, tableID string,
	input *interfaces.OntologyTableGovernanceInput,
) (*interfaces.OntologyTableGovernanceResult, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("table governance payload is required")
	}
	tid := strings.TrimSpace(tableID)
	if tid == "" {
		return nil, types.ErrOntologyObjectNotFound
	}

	var descPtr *string
	if input.Description != nil {
		d := strings.TrimSpace(*input.Description)
		descPtr = &d
	}
	tbl, err := s.catalogRepo.UpdateTableGovernance(
		ctx, tenantID, db.ID, tid, descPtr, input.DescriptionCertified, input.IsJunctionTable,
	)
	if err != nil {
		return nil, err
	}

	schemaName := s.lookupSchemaName(ctx, tenantID, db.ID, tbl.SchemaID)
	cols, colErr := s.catalogRepo.ListColumnsByTable(ctx, tenantID, tbl.ID)
	if colErr != nil {
		logger.Warnf(ctx, "[OntologyGovernance] list columns for table %s re-embed failed: %v", tbl.ID, colErr)
	}
	content := compiler.FormatTableEmbeddingText(db.Name, schemaName, tbl, cols)
	synced, warning := s.syncRecords(ctx, db, []vector.Record{{
		TenantID:   tenantID,
		DatabaseID: db.ID,
		ObjectType: types.OntologyObjectTypeTable,
		ObjectID:   tbl.ID,
		Content:    content,
	}})
	return &interfaces.OntologyTableGovernanceResult{
		Table:            tbl,
		EmbeddingSynced:  synced,
		EmbeddingWarning: warning,
	}, nil
}

func (s *ontologyGovernanceService) UpdateColumn(
	ctx context.Context,
	tenantID uint64,
	databaseID, columnID string,
	input *interfaces.OntologyColumnGovernanceInput,
) (*interfaces.OntologyColumnGovernanceResult, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("column governance payload is required")
	}
	cid := strings.TrimSpace(columnID)
	if cid == "" {
		return nil, types.ErrOntologyObjectNotFound
	}

	var descPtr *string
	if input.Description != nil {
		d := strings.TrimSpace(*input.Description)
		descPtr = &d
	}

	var piiTypePtr *string
	if input.PIIType != nil {
		t := strings.ToLower(strings.TrimSpace(*input.PIIType))
		if !types.IsValidOntologyPIIType(t) {
			return nil, apperrors.NewBadRequestError(fmt.Sprintf("invalid pii_type: %q", *input.PIIType))
		}
		piiTypePtr = &t
	}
	var piiPolicyPtr *string
	if input.PIIPolicy != nil {
		p := strings.ToLower(strings.TrimSpace(*input.PIIPolicy))
		if !types.IsValidOntologyPIIPolicy(p) {
			return nil, apperrors.NewBadRequestError(fmt.Sprintf("invalid pii_policy: %q", *input.PIIPolicy))
		}
		piiPolicyPtr = &p
	}

	patch := &interfaces.OntologyColumnGovernancePatch{
		Description:          descPtr,
		DescriptionCertified: input.DescriptionCertified,
		IsNotUseful:          input.IsNotUseful,
		PIIType:              piiTypePtr,
		PIIPolicy:            piiPolicyPtr,
		PIICertified:         input.PIICertified,
	}

	if piiTypePtr != nil || piiPolicyPtr != nil || input.PIICertified != nil {
		existingCol, getErr := s.catalogRepo.GetColumnByID(ctx, tenantID, db.ID, cid)
		if getErr != nil {
			return nil, getErr
		}
		effectiveType := strings.ToLower(strings.TrimSpace(existingCol.PIIType))
		effectivePolicy := strings.ToLower(strings.TrimSpace(existingCol.PIIPolicy))
		if piiTypePtr != nil {
			effectiveType = *piiTypePtr
		}
		if piiPolicyPtr != nil {
			effectivePolicy = *piiPolicyPtr
		}
		if piiTypePtr != nil && piiPolicyPtr == nil {
			if effectiveType == types.OntologyPIITypeNone {
				clearPolicy := ""
				effectivePolicy = clearPolicy
				patch.PIIPolicy = &clearPolicy
			} else if effectivePolicy == "" || effectivePolicy == types.OntologyPIIPolicyAllow {
				defPolicy := types.DefaultPIIPolicyForType(effectiveType)
				effectivePolicy = defPolicy
				patch.PIIPolicy = &defPolicy
			}
		}
		if (effectivePolicy == types.OntologyPIIPolicyMask || effectivePolicy == types.OntologyPIIPolicyBlock) && effectiveType == "" {
			customType := types.OntologyPIITypeCustom
			effectiveType = customType
			patch.PIIType = &customType
		}

		// 当列策略处于或升级为 mask / block 时，立即清洗已落库样本与唯一值。
		switch effectivePolicy {
		case types.OntologyPIIPolicyBlock:
			patch.UpdateSampleValues = true
			patch.SampleValues = nil
			patch.ClearDistinctValues = true
		case types.OntologyPIIPolicyMask:
			patch.ClearDistinctValues = true
			if len(existingCol.SampleValues) > 0 {
				var vals []any
				if err := json.Unmarshal(existingCol.SampleValues, &vals); err != nil {
					patch.UpdateSampleValues = true
					patch.SampleValues = nil
				} else if len(vals) > 0 {
					maskType := effectiveType
					if maskType == "" {
						maskType = types.OntologyPIITypeCustom
					}
					masked := pii.MaskSampleValues(maskType, vals)
					if raw, mErr := json.Marshal(masked); mErr == nil {
						patch.UpdateSampleValues = true
						patch.SampleValues = types.JSON(raw)
					} else {
						patch.UpdateSampleValues = true
						patch.SampleValues = nil
					}
				}
			}
		}
	}

	col, err := s.catalogRepo.UpdateColumnGovernance(ctx, tenantID, db.ID, cid, patch)
	if err != nil {
		return nil, err
	}

	tbl, tblErr := s.catalogRepo.GetTableByID(ctx, tenantID, col.TableID)
	tableName := ""
	schemaName := ""
	var records []vector.Record
	if tblErr == nil && tbl != nil && tbl.DatabaseID == db.ID {
		tableName = tbl.Name
		schemaName = s.lookupSchemaName(ctx, tenantID, db.ID, tbl.SchemaID)
		cols, _ := s.catalogRepo.ListColumnsByTable(ctx, tenantID, tbl.ID)
		if tblText := compiler.FormatTableEmbeddingText(db.Name, schemaName, tbl, cols); tblText != "" {
			records = append(records, vector.Record{
				TenantID:   tenantID,
				DatabaseID: db.ID,
				ObjectType: types.OntologyObjectTypeTable,
				ObjectID:   tbl.ID,
				Content:    tblText,
			})
		}
	}
	if colText := compiler.FormatColumnEmbeddingText(db.Name, schemaName, tableName, col); colText != "" {
		records = append(records, vector.Record{
			TenantID:   tenantID,
			DatabaseID: db.ID,
			ObjectType: types.OntologyObjectTypeColumn,
			ObjectID:   col.ID,
			Content:    colText,
		})
	}
	var attrListWarn string
	if !col.IsNotUseful {
		attrs, listErr := s.semanticRepo.ListColumnAttributes(ctx, tenantID, db.ID)
		if listErr != nil {
			attrListWarn = redactOntologySecrets(listErr.Error(), db.ConnectionCiphertext)
		} else {
			for _, a := range attrs {
				if a == nil || a.ColumnID != col.ID {
					continue
				}
				term, _ := s.semanticRepo.GetTermByID(ctx, tenantID, db.ID, a.TermID)
				if attrText := compiler.FormatColumnAttributeEmbeddingText(term, a, tbl, col); attrText != "" {
					records = append(records, vector.Record{
						TenantID:   tenantID,
						DatabaseID: db.ID,
						ObjectType: types.OntologyObjectTypeColumnAttribute,
						ObjectID:   a.ID,
						Content:    attrText,
					})
				}
			}
		}
	}
	synced, warning := s.syncRecords(ctx, db, records)
	if attrListWarn != "" {
		synced = false
		warning = joinGovernanceWarnings(warning, attrListWarn)
	}

	// 列被标记为 is_not_useful 时，同步清除指向该列的 column_attribute 向量。
	if col.IsNotUseful {
		attrs, listErr := s.semanticRepo.ListColumnAttributes(ctx, tenantID, db.ID)
		if listErr != nil {
			synced = false
			warning = joinGovernanceWarnings(warning, redactOntologySecrets(listErr.Error(), db.ConnectionCiphertext))
		} else {
			var attrIDs []string
			for _, a := range attrs {
				if a != nil && a.ColumnID == col.ID {
					attrIDs = append(attrIDs, a.ID)
				}
			}
			if len(attrIDs) > 0 {
				delSynced, delWarn := s.deleteRecords(ctx, db, types.OntologyObjectTypeColumnAttribute, attrIDs)
				synced = synced && delSynced
				warning = joinGovernanceWarnings(warning, delWarn)
			}
		}
	}

	return &interfaces.OntologyColumnGovernanceResult{
		Column:           col,
		EmbeddingSynced:  synced,
		EmbeddingWarning: warning,
	}, nil
}

func (s *ontologyGovernanceService) UpdateTerm(
	ctx context.Context,
	tenantID uint64,
	databaseID, termID string,
	input *interfaces.OntologyTermGovernanceInput,
) (*interfaces.OntologyTermGovernanceResult, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("term governance payload is required")
	}
	tid := strings.TrimSpace(termID)
	if tid == "" {
		return nil, types.ErrOntologyObjectNotFound
	}

	var displayNamePtr *string
	if input.DisplayName != nil {
		dn := strings.TrimSpace(*input.DisplayName)
		displayNamePtr = &dn
	}
	var descPtr *string
	if input.Description != nil {
		d := strings.TrimSpace(*input.Description)
		descPtr = &d
	}
	var synPtr *[]string
	if input.Synonyms != nil {
		cleaned := cleanUniqueGovernanceStrings(*input.Synonyms)
		synPtr = &cleaned
	}

	term, err := s.semanticRepo.UpdateTermGovernance(
		ctx, tenantID, db.ID, tid, displayNamePtr, descPtr, synPtr, input.Certified,
	)
	if err != nil {
		return nil, err
	}

	text := compiler.FormatTermEmbeddingText(term)
	synced, warning := s.syncRecords(ctx, db, []vector.Record{{
		TenantID:   tenantID,
		DatabaseID: db.ID,
		ObjectType: types.OntologyObjectTypeTerm,
		ObjectID:   term.ID,
		Content:    text,
	}})
	return &interfaces.OntologyTermGovernanceResult{
		Term:             term,
		EmbeddingSynced:  synced,
		EmbeddingWarning: warning,
	}, nil
}

func (s *ontologyGovernanceService) UpdateColumnAttribute(
	ctx context.Context,
	tenantID uint64,
	databaseID, attrID string,
	input *interfaces.OntologyColumnAttributeGovernanceInput,
) (*interfaces.OntologyColumnAttributeGovernanceResult, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("column attribute governance payload is required")
	}
	aid := strings.TrimSpace(attrID)
	if aid == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	var namePtr *string
	if input.Name != nil {
		n := strings.TrimSpace(*input.Name)
		if n == "" {
			return nil, apperrors.NewBadRequestError("column attribute name must not be empty")
		}
		namePtr = &n
	}
	var descPtr *string
	if input.Description != nil {
		d := strings.TrimSpace(*input.Description)
		descPtr = &d
	}

	attr, err := s.semanticRepo.UpdateColumnAttributeGovernance(
		ctx, tenantID, db.ID, aid, namePtr, descPtr, input.Certified,
	)
	if err != nil {
		return nil, err
	}

	term, _ := s.semanticRepo.GetTermByID(ctx, tenantID, db.ID, attr.TermID)
	col, _ := s.catalogRepo.GetColumnByID(ctx, tenantID, db.ID, attr.ColumnID)
	var tbl *types.OntologyTable
	if col != nil {
		if t, tErr := s.catalogRepo.GetTableByID(ctx, tenantID, col.TableID); tErr == nil && t != nil && t.DatabaseID == db.ID {
			tbl = t
		}
	}

	var synced bool
	var warning string
	if col != nil && col.IsNotUseful {
		synced, warning = s.deleteRecords(ctx, db, types.OntologyObjectTypeColumnAttribute, []string{attr.ID})
	} else {
		text := compiler.FormatColumnAttributeEmbeddingText(term, attr, tbl, col)
		synced, warning = s.syncRecords(ctx, db, []vector.Record{{
			TenantID:   tenantID,
			DatabaseID: db.ID,
			ObjectType: types.OntologyObjectTypeColumnAttribute,
			ObjectID:   attr.ID,
			Content:    text,
		}})
	}
	return &interfaces.OntologyColumnAttributeGovernanceResult{
		Attribute:        attr,
		EmbeddingSynced:  synced,
		EmbeddingWarning: warning,
	}, nil
}

func (s *ontologyGovernanceService) CreateManualSemanticFK(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	input *interfaces.OntologySemanticFKCreateInput,
) (*interfaces.OntologySemanticFKDTO, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("semantic fk payload is required")
	}
	srcColID := strings.TrimSpace(input.SourceColumnID)
	tgtColID := strings.TrimSpace(input.TargetColumnID)
	if srcColID == "" || tgtColID == "" {
		return nil, apperrors.NewBadRequestError("source_column_id and target_column_id are required")
	}
	if srcColID == tgtColID {
		return nil, apperrors.NewBadRequestError("source_column_id and target_column_id must differ")
	}

	srcCol, err := s.catalogRepo.GetColumnByID(ctx, tenantID, db.ID, srcColID)
	if err != nil {
		return nil, err
	}
	tgtCol, err := s.catalogRepo.GetColumnByID(ctx, tenantID, db.ID, tgtColID)
	if err != nil {
		return nil, err
	}
	if srcCol.TableID == tgtCol.TableID {
		return nil, apperrors.NewBadRequestError("semantic foreign key must reference columns from different tables")
	}

	srcTbl, err := s.catalogRepo.GetTableByID(ctx, tenantID, srcCol.TableID)
	if err != nil {
		return nil, err
	}
	if srcTbl == nil || srcTbl.DatabaseID != db.ID {
		return nil, types.ErrOntologyObjectNotFound
	}
	tgtTbl, err := s.catalogRepo.GetTableByID(ctx, tenantID, tgtCol.TableID)
	if err != nil {
		return nil, err
	}
	if tgtTbl == nil || tgtTbl.DatabaseID != db.ID {
		return nil, types.ErrOntologyObjectNotFound
	}

	srcSchema := s.lookupSchemaName(ctx, tenantID, db.ID, srcTbl.SchemaID)
	tgtSchema := s.lookupSchemaName(ctx, tenantID, db.ID, tgtTbl.SchemaID)

	isDataBacked := false
	if input.VerifyJoin && s.dbSvc != nil {
		conn, openErr := s.dbSvc.OpenConnector(ctx, tenantID, db.ID)
		if openErr != nil {
			logger.Warnf(ctx, "[OntologyGovernance] open connector for manual fk verify failed: %s",
				redactOntologySecrets(openErr.Error(), db.ConnectionCiphertext))
		} else {
			matched, verifyErr := conn.VerifyJoin(
				ctx, srcSchema, srcTbl.Name, srcCol.Name, tgtSchema, tgtTbl.Name, tgtCol.Name,
			)
			_ = conn.Close()
			if verifyErr != nil {
				logger.Warnf(ctx, "[OntologyGovernance] manual fk VerifyJoin failed: %s",
					redactOntologySecrets(verifyErr.Error(), db.ConnectionCiphertext))
			} else {
				isDataBacked = matched
			}
		}
	}

	certified := true
	if input.Certified != nil {
		certified = *input.Certified
	}
	fk := &types.OntologySemanticFK{
		ID:             uuid.NewString(),
		TenantID:       tenantID,
		DatabaseID:     db.ID,
		SourceColumnID: srcCol.ID,
		TargetColumnID: tgtCol.ID,
		SourceType:     types.OntologyFKSourceManual,
		IsDataBacked:   isDataBacked,
		IsDefaultJoin:  input.IsDefaultJoin,
		Certified:      certified,
		IsRejected:     false,
	}
	if err := s.semanticRepo.CreateSemanticFK(ctx, fk); err != nil {
		return nil, err
	}

	if fk.IsDefaultJoin {
		s.clearCompetingDefaultJoins(ctx, tenantID, db.ID, fk.ID, srcCol.TableID, tgtCol.TableID)
	}

	return &interfaces.OntologySemanticFKDTO{
		ID:             fk.ID,
		SourceColumnID: fk.SourceColumnID,
		SourceSchema:   srcSchema,
		SourceTable:    srcTbl.Name,
		SourceColumn:   srcCol.Name,
		TargetColumnID: fk.TargetColumnID,
		TargetSchema:   tgtSchema,
		TargetTable:    tgtTbl.Name,
		TargetColumn:   tgtCol.Name,
		SourceType:     fk.SourceType,
		IsDataBacked:   fk.IsDataBacked,
		IsDefaultJoin:  fk.IsDefaultJoin,
		Certified:      fk.Certified,
		IsRejected:     fk.IsRejected,
	}, nil
}

func (s *ontologyGovernanceService) UpdateSemanticFK(
	ctx context.Context,
	tenantID uint64,
	databaseID, fkID string,
	input *interfaces.OntologySemanticFKUpdateInput,
) (*interfaces.OntologySemanticFKDTO, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("semantic fk governance payload is required")
	}
	id := strings.TrimSpace(fkID)
	if id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}

	existing, err := s.semanticRepo.GetSemanticFKByID(ctx, tenantID, db.ID, id)
	if err != nil {
		return nil, err
	}
	effectiveRejected := existing.IsRejected
	if input.IsRejected != nil {
		effectiveRejected = *input.IsRejected
	}
	if effectiveRejected && input.IsDefaultJoin != nil && *input.IsDefaultJoin {
		return nil, apperrors.NewBadRequestError("cannot set a rejected semantic foreign key as default join")
	}

	updated, err := s.semanticRepo.UpdateSemanticFK(
		ctx, tenantID, db.ID, id, input.IsDefaultJoin, input.Certified, input.IsRejected,
	)
	if err != nil {
		return nil, err
	}

	if updated.IsDefaultJoin && !updated.IsRejected {
		srcCol, srcErr := s.catalogRepo.GetColumnByID(ctx, tenantID, db.ID, updated.SourceColumnID)
		tgtCol, tgtErr := s.catalogRepo.GetColumnByID(ctx, tenantID, db.ID, updated.TargetColumnID)
		if srcErr == nil && tgtErr == nil && srcCol != nil && tgtCol != nil {
			s.clearCompetingDefaultJoins(ctx, tenantID, db.ID, updated.ID, srcCol.TableID, tgtCol.TableID)
		}
	}

	dto := s.buildSemanticFKDTO(ctx, tenantID, db.ID, updated)
	return &dto, nil
}

func (s *ontologyGovernanceService) DeleteSemanticFK(
	ctx context.Context,
	tenantID uint64,
	databaseID, fkID string,
) (*interfaces.OntologySemanticFKDeleteResult, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(fkID)
	if id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}

	hardDeleted, updated, err := s.semanticRepo.DeleteSemanticFK(ctx, tenantID, db.ID, id)
	if err != nil {
		return nil, err
	}
	if hardDeleted {
		return &interfaces.OntologySemanticFKDeleteResult{
			Deleted:      true,
			SoftRejected: false,
		}, nil
	}
	dto := s.buildSemanticFKDTO(ctx, tenantID, db.ID, updated)
	return &interfaces.OntologySemanticFKDeleteResult{
		Deleted:      false,
		SoftRejected: true,
		SemanticFK:   &dto,
	}, nil
}

func (s *ontologyGovernanceService) CreateTermFamily(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	input *interfaces.OntologyTermFamilyCreateInput,
) (*types.OntologyTermFamily, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("term family payload is required")
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("term family name is required")
	}
	termIDs := cleanUniqueGovernanceStrings(input.TermIDs)
	if err := s.validateTermOwnership(ctx, tenantID, db.ID, termIDs); err != nil {
		return nil, err
	}
	certified := true
	if input.Certified != nil {
		certified = *input.Certified
	}
	fam := &types.OntologyTermFamily{
		ID:         uuid.NewString(),
		TenantID:   tenantID,
		DatabaseID: db.ID,
		Name:       name,
		Pattern:    strings.TrimSpace(input.Pattern),
		TermIDs:    types.OntologyStringList(termIDs),
		Certified:  certified,
	}
	if err := s.semanticRepo.CreateTermFamily(ctx, fam); err != nil {
		return nil, err
	}
	return fam, nil
}

func (s *ontologyGovernanceService) UpdateTermFamily(
	ctx context.Context,
	tenantID uint64,
	databaseID, familyID string,
	input *interfaces.OntologyTermFamilyUpdateInput,
) (*types.OntologyTermFamily, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("term family governance payload is required")
	}
	id := strings.TrimSpace(familyID)
	if id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	var namePtr *string
	if input.Name != nil {
		n := strings.TrimSpace(*input.Name)
		if n == "" {
			return nil, apperrors.NewBadRequestError("term family name must not be empty")
		}
		namePtr = &n
	}
	var patternPtr *string
	if input.Pattern != nil {
		p := strings.TrimSpace(*input.Pattern)
		patternPtr = &p
	}
	var termIDsPtr *[]string
	if input.TermIDs != nil {
		cleaned := cleanUniqueGovernanceStrings(*input.TermIDs)
		if err := s.validateTermOwnership(ctx, tenantID, db.ID, cleaned); err != nil {
			return nil, err
		}
		termIDsPtr = &cleaned
	}
	return s.semanticRepo.UpdateTermFamily(ctx, tenantID, db.ID, id, namePtr, patternPtr, termIDsPtr, input.Certified)
}

func (s *ontologyGovernanceService) DeleteTermFamily(
	ctx context.Context,
	tenantID uint64,
	databaseID, familyID string,
) error {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return err
	}
	id := strings.TrimSpace(familyID)
	if id == "" {
		return types.ErrOntologyObjectNotFound
	}
	return s.semanticRepo.DeleteTermFamily(ctx, tenantID, db.ID, id)
}

func (s *ontologyGovernanceService) GetGraph(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
) (*interfaces.OntologyGraphDTO, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}

	schemas, err := s.catalogRepo.ListSchemas(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	tables, err := s.catalogRepo.ListTables(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	cols, err := s.catalogRepo.ListColumnsByDatabase(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	terms, err := s.semanticRepo.ListTerms(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	tableTerms, err := s.semanticRepo.ListTableTerms(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	families, err := s.semanticRepo.ListTermFamilies(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	semanticFKs, err := s.semanticRepo.ListSemanticFKs(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	sqlAttrs, err := s.semanticRepo.ListSQLAttributes(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}

	schemaByID := make(map[string]string, len(schemas))
	for _, sc := range schemas {
		if sc != nil {
			schemaByID[sc.ID] = sc.Name
		}
	}
	colCountByTable := make(map[string]int, len(tables))
	colByID := make(map[string]*types.OntologyColumn, len(cols))
	piiColumnsCount := 0
	for _, col := range cols {
		if col == nil {
			continue
		}
		colByID[col.ID] = col
		colCountByTable[col.TableID]++
		policy := strings.ToLower(strings.TrimSpace(col.PIIPolicy))
		if policy == "" && strings.TrimSpace(col.PIIType) != "" {
			policy = types.DefaultPIIPolicyForType(strings.TrimSpace(col.PIIType))
		}
		if policy == types.OntologyPIIPolicyMask || policy == types.OntologyPIIPolicyBlock {
			piiColumnsCount++
		}
	}

	termByID := make(map[string]*types.OntologyTerm, len(terms))
	certifiedTerms := 0
	for _, term := range terms {
		if term == nil {
			continue
		}
		termByID[term.ID] = term
		if term.Certified {
			certifiedTerms++
		}
	}

	familiesByTerm := make(map[string][]string)
	for _, fam := range families {
		if fam == nil {
			continue
		}
		for _, tid := range fam.TermIDs {
			familiesByTerm[tid] = append(familiesByTerm[tid], fam.ID)
		}
	}

	linkedTermsByTable := make(map[string][]interfaces.OntologyGraphTermRef)
	familyIDsByTable := make(map[string][]string)
	familySeenByTable := make(map[string]map[string]struct{})
	for _, tt := range tableTerms {
		if tt == nil {
			continue
		}
		term := termByID[tt.TermID]
		if term == nil {
			continue
		}
		linkedTermsByTable[tt.TableID] = append(linkedTermsByTable[tt.TableID], interfaces.OntologyGraphTermRef{
			ID:          term.ID,
			Name:        term.Name,
			DisplayName: term.DisplayName,
			Certified:   term.Certified,
		})
		for _, famID := range familiesByTerm[term.ID] {
			seen := familySeenByTable[tt.TableID]
			if seen == nil {
				seen = make(map[string]struct{})
				familySeenByTable[tt.TableID] = seen
			}
			if _, ok := seen[famID]; !ok {
				seen[famID] = struct{}{}
				familyIDsByTable[tt.TableID] = append(familyIDsByTable[tt.TableID], famID)
			}
		}
	}

	nodes := make([]interfaces.OntologyGraphNodeDTO, 0, len(tables))
	certifiedTables := 0
	for _, tbl := range tables {
		if tbl == nil {
			continue
		}
		if tbl.DescriptionCertified {
			certifiedTables++
		}
		lTerms := linkedTermsByTable[tbl.ID]
		sort.Slice(lTerms, func(i, j int) bool { return lTerms[i].Name < lTerms[j].Name })
		if lTerms == nil {
			lTerms = []interfaces.OntologyGraphTermRef{}
		}
		fIDs := familyIDsByTable[tbl.ID]
		sort.Strings(fIDs)
		if fIDs == nil {
			fIDs = []string{}
		}
		nodes = append(nodes, interfaces.OntologyGraphNodeDTO{
			ID:                   tbl.ID,
			Schema:               schemaByID[tbl.SchemaID],
			Name:                 tbl.Name,
			TableType:            tbl.TableType,
			IsJunctionTable:      tbl.IsJunctionTable,
			RowCountEst:          tbl.RowCountEst,
			Description:          tbl.Description,
			DescriptionCertified: tbl.DescriptionCertified,
			ColumnCount:          colCountByTable[tbl.ID],
			LinkedTerms:          lTerms,
			FamilyIDs:            fIDs,
		})
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Schema != nodes[j].Schema {
			return nodes[i].Schema < nodes[j].Schema
		}
		if nodes[i].Name != nodes[j].Name {
			return nodes[i].Name < nodes[j].Name
		}
		return nodes[i].ID < nodes[j].ID
	})

	edges := make([]interfaces.OntologyGraphEdgeDTO, 0, len(semanticFKs))
	manualFKs := 0
	rejectedFKs := 0
	for _, fk := range semanticFKs {
		if fk == nil {
			continue
		}
		srcCol := colByID[fk.SourceColumnID]
		tgtCol := colByID[fk.TargetColumnID]
		if srcCol == nil || tgtCol == nil {
			continue
		}
		if fk.SourceType == types.OntologyFKSourceManual {
			manualFKs++
		}
		if fk.IsRejected {
			rejectedFKs++
		}
		edges = append(edges, interfaces.OntologyGraphEdgeDTO{
			ID:             fk.ID,
			SourceTableID:  srcCol.TableID,
			SourceColumnID: srcCol.ID,
			SourceColumn:   srcCol.Name,
			TargetTableID:  tgtCol.TableID,
			TargetColumnID: tgtCol.ID,
			TargetColumn:   tgtCol.Name,
			SourceType:     fk.SourceType,
			IsDataBacked:   fk.IsDataBacked,
			IsDefaultJoin:  fk.IsDefaultJoin,
			Certified:      fk.Certified,
			IsRejected:     fk.IsRejected,
		})
	}

	if families == nil {
		families = []*types.OntologyTermFamily{}
	}

	return &interfaces.OntologyGraphDTO{
		DatabaseID: db.ID,
		Nodes:      nodes,
		Edges:      edges,
		Families:   families,
		Stats: interfaces.OntologyGraphStatsDTO{
			TotalTables:        len(nodes),
			CertifiedTables:    certifiedTables,
			TotalTerms:         len(terms),
			CertifiedTerms:     certifiedTerms,
			ManualFKs:          manualFKs,
			RejectedFKs:        rejectedFKs,
			SQLAttributesCount: len(sqlAttrs),
			PIIColumnsCount:    piiColumnsCount,
		},
	}, nil
}

func (s *ontologyGovernanceService) lookupSchemaName(ctx context.Context, tenantID uint64, databaseID, schemaID string) string {
	if strings.TrimSpace(schemaID) == "" {
		return ""
	}
	sc, err := s.catalogRepo.GetSchemaByID(ctx, tenantID, databaseID, schemaID)
	if err != nil || sc == nil {
		return ""
	}
	return sc.Name
}

func (s *ontologyGovernanceService) validateTermOwnership(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	termIDs []string,
) error {
	if len(termIDs) == 0 {
		return nil
	}
	terms, err := s.semanticRepo.ListTerms(ctx, tenantID, databaseID)
	if err != nil {
		return err
	}
	owned := make(map[string]struct{}, len(terms))
	for _, t := range terms {
		if t != nil {
			owned[t.ID] = struct{}{}
		}
	}
	for _, id := range termIDs {
		if _, ok := owned[id]; !ok {
			return types.ErrOntologyObjectNotFound
		}
	}
	return nil
}

func (s *ontologyGovernanceService) clearCompetingDefaultJoins(
	ctx context.Context,
	tenantID uint64,
	databaseID, keepFKID, tableA, tableB string,
) {
	fks, err := s.semanticRepo.ListSemanticFKs(ctx, tenantID, databaseID)
	if err != nil || len(fks) == 0 {
		return
	}
	cols, err := s.catalogRepo.ListColumnsByDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return
	}
	colTable := make(map[string]string, len(cols))
	for _, col := range cols {
		if col != nil {
			colTable[col.ID] = col.TableID
		}
	}
	targetPair := unorderedPairKey(tableA, tableB)
	fFalse := false
	for _, fk := range fks {
		if fk == nil || fk.ID == keepFKID || !fk.IsDefaultJoin {
			continue
		}
		if unorderedPairKey(colTable[fk.SourceColumnID], colTable[fk.TargetColumnID]) == targetPair {
			if _, updErr := s.semanticRepo.UpdateSemanticFK(ctx, tenantID, databaseID, fk.ID, &fFalse, nil, nil); updErr != nil {
				logger.Warnf(ctx, "[OntologyGovernance] clear competing default join %s failed: %v", fk.ID, updErr)
			}
		}
	}
}

func (s *ontologyGovernanceService) buildSemanticFKDTO(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	fk *types.OntologySemanticFK,
) interfaces.OntologySemanticFKDTO {
	if fk == nil {
		return interfaces.OntologySemanticFKDTO{}
	}
	resolveCol := func(colID string) (schemaName, tableName, colName string) {
		col, err := s.catalogRepo.GetColumnByID(ctx, tenantID, databaseID, colID)
		if err != nil || col == nil {
			return "", "", ""
		}
		colName = col.Name
		tbl, err := s.catalogRepo.GetTableByID(ctx, tenantID, col.TableID)
		if err == nil && tbl != nil && tbl.DatabaseID == databaseID {
			tableName = tbl.Name
			schemaName = s.lookupSchemaName(ctx, tenantID, databaseID, tbl.SchemaID)
		}
		return schemaName, tableName, colName
	}
	srcSchema, srcTable, srcCol := resolveCol(fk.SourceColumnID)
	tgtSchema, tgtTable, tgtCol := resolveCol(fk.TargetColumnID)
	return interfaces.OntologySemanticFKDTO{
		ID:             fk.ID,
		SourceColumnID: fk.SourceColumnID,
		SourceSchema:   srcSchema,
		SourceTable:    srcTable,
		SourceColumn:   srcCol,
		TargetColumnID: fk.TargetColumnID,
		TargetSchema:   tgtSchema,
		TargetTable:    tgtTable,
		TargetColumn:   tgtCol,
		SourceType:     fk.SourceType,
		IsDataBacked:   fk.IsDataBacked,
		IsDefaultJoin:  fk.IsDefaultJoin,
		Certified:      fk.Certified,
		IsRejected:     fk.IsRejected,
	}
}

func (s *ontologyGovernanceService) syncRecords(
	ctx context.Context,
	db *types.OntologyDatabase,
	records []vector.Record,
) (bool, string) {
	filtered := make([]vector.Record, 0, len(records))
	texts := make([]string, 0, len(records))
	for _, rec := range records {
		if strings.TrimSpace(rec.Content) == "" || strings.TrimSpace(rec.ObjectID) == "" {
			continue
		}
		filtered = append(filtered, rec)
		texts = append(texts, rec.Content)
	}
	if len(filtered) == 0 {
		return true, ""
	}
	if s.vecStore == nil || !s.vecStore.IsAvailable() {
		return false, "vector store is unavailable; saved changes were not re-indexed"
	}
	modelID := strings.TrimSpace(db.EmbeddingModelID)
	if modelID == "" {
		return false, "embedding model is not configured for this database; saved changes were not re-indexed"
	}
	if s.modelSvc == nil {
		return false, "embedding model service is unavailable; saved changes were not re-indexed"
	}

	modelCtx := ctx
	if _, ok := modelCtx.Value(types.TenantIDContextKey).(uint64); !ok {
		modelCtx = context.WithValue(modelCtx, types.TenantIDContextKey, db.TenantID)
	}
	embedder, err := s.modelSvc.GetEmbeddingModel(modelCtx, modelID)
	if err != nil {
		warn := redactOntologySecrets(fmt.Sprintf("failed to load embedding model %q: %v", modelID, err), db.ConnectionCiphertext)
		logger.Warnf(ctx, "[OntologyGovernance] %s", warn)
		return false, warn
	}
	vectors, err := embedder.BatchEmbed(modelCtx, texts)
	if err != nil {
		warn := redactOntologySecrets(fmt.Sprintf("failed to embed updated ontology content: %v", err), db.ConnectionCiphertext)
		logger.Warnf(ctx, "[OntologyGovernance] %s", warn)
		return false, warn
	}
	if len(vectors) != len(filtered) {
		warn := fmt.Sprintf("embedding count mismatch: got %d vectors for %d items", len(vectors), len(filtered))
		logger.Warnf(ctx, "[OntologyGovernance] %s", warn)
		return false, warn
	}
	toUpsert := make([]vector.Record, 0, len(filtered))
	skippedCount := 0
	for i := range filtered {
		if len(vectors[i]) == 0 {
			skippedCount++
			continue
		}
		filtered[i].Embedding = vectors[i]
		toUpsert = append(toUpsert, filtered[i])
	}
	if len(toUpsert) == 0 {
		warn := "embedding service returned empty vectors; saved changes were not re-indexed"
		logger.Warnf(ctx, "[OntologyGovernance] %s", warn)
		return false, warn
	}
	if err := s.vecStore.UpsertBatch(ctx, toUpsert); err != nil {
		warn := redactOntologySecrets(fmt.Sprintf("failed to upsert updated ontology vectors: %v", err), db.ConnectionCiphertext)
		logger.Warnf(ctx, "[OntologyGovernance] %s", warn)
		return false, warn
	}
	if skippedCount > 0 {
		warn := fmt.Sprintf("embedding service returned %d empty vector(s) out of %d item(s); saved changes were only partially re-indexed", skippedCount, len(filtered))
		logger.Warnf(ctx, "[OntologyGovernance] %s", warn)
		return false, warn
	}
	return true, ""
}

func (s *ontologyGovernanceService) deleteRecords(
	ctx context.Context,
	db *types.OntologyDatabase,
	objectType string,
	objectIDs []string,
) (bool, string) {
	cleaned := cleanUniqueGovernanceStrings(objectIDs)
	if len(cleaned) == 0 {
		return true, ""
	}
	if s.vecStore == nil || !s.vecStore.IsAvailable() {
		return false, "vector store is unavailable; stale embeddings were not removed"
	}
	if err := s.vecStore.DeleteByObjectIDs(ctx, db.TenantID, db.ID, objectType, cleaned); err != nil {
		warn := redactOntologySecrets(fmt.Sprintf("failed to remove stale ontology vectors: %v", err), db.ConnectionCiphertext)
		logger.Warnf(ctx, "[OntologyGovernance] %s", warn)
		return false, warn
	}
	return true, ""
}

func cleanUniqueGovernanceStrings(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func unorderedPairKey(a, b string) string {
	if a <= b {
		return a + "|" + b
	}
	return b + "|" + a
}

func joinGovernanceWarnings(a, b string) string {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	switch {
	case a == "":
		return b
	case b == "":
		return a
	default:
		return a + "; " + b
	}
}

func (s *ontologyGovernanceService) ListSQLAttributes(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	query *interfaces.OntologySQLAttributesQuery,
) (*interfaces.OntologySQLAttributesDTO, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}

	termIDFilter := ""
	certifiedFilter := ""
	searchFilter := ""
	page, pageSize := 1, 20
	if query != nil {
		termIDFilter = strings.TrimSpace(query.TermID)
		searchFilter = strings.TrimSpace(query.Search)
		var filterErr error
		certifiedFilter, filterErr = normalizeOntologyCertifiedFilter(query.Certified)
		if filterErr != nil {
			return nil, filterErr
		}
		page, pageSize = normalizeOntologyBrowsePage(query.Page, query.PageSize)
	}

	attrs, total, err := s.semanticRepo.ListSQLAttributesFiltered(
		ctx, tenantID, db.ID, termIDFilter, certifiedFilter, searchFilter, page, pageSize,
	)
	if err != nil {
		return nil, err
	}

	terms, err := s.semanticRepo.ListTerms(ctx, tenantID, db.ID)
	if err != nil {
		return nil, err
	}
	termNameByID := make(map[string]string, len(terms))
	for _, t := range terms {
		if t != nil {
			termNameByID[t.ID] = t.Name
		}
	}

	items := make([]interfaces.OntologySQLAttributeDTO, 0, len(attrs))
	for _, sa := range attrs {
		if sa == nil {
			continue
		}
		items = append(items, toSQLAttributeDTO(sa, termNameByID[sa.TermID]))
	}

	return &interfaces.OntologySQLAttributesDTO{
		DatabaseID: db.ID,
		Total:      total,
		Page:       page,
		PageSize:   pageSize,
		Items:      items,
	}, nil
}

func (s *ontologyGovernanceService) CreateSQLAttribute(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	input *interfaces.OntologySQLAttributeCreateInput,
) (*interfaces.OntologySQLAttributeMutationResult, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("sql attribute payload is required")
	}
	termID := strings.TrimSpace(input.TermID)
	name := strings.TrimSpace(input.Name)
	sqlExpr := strings.TrimSpace(input.SQLExpression)
	if termID == "" || name == "" || sqlExpr == "" {
		return nil, apperrors.NewBadRequestError("term_id, name and sql_expression are required")
	}

	term, err := s.semanticRepo.GetTermByID(ctx, tenantID, db.ID, termID)
	if err != nil {
		return nil, err
	}

	valRes, _, _, err := s.validateSQLAttributeStatic(ctx, db, term.ID, sqlExpr)
	if err != nil {
		return nil, err
	}
	if !valRes.Valid {
		return nil, fmt.Errorf("%w: %s", types.ErrOntologyInvalidSQLAttribute, strings.Join(valRes.Errors, "; "))
	}

	certified := true
	if input.Certified != nil {
		certified = *input.Certified
	}
	attr := &types.OntologySQLAttribute{
		ID:            uuid.NewString(),
		TenantID:      tenantID,
		DatabaseID:    db.ID,
		TermID:        term.ID,
		Name:          name,
		Description:   strings.TrimSpace(input.Description),
		SQLExpression: sqlExpr,
		Certified:     certified,
	}
	if err := s.semanticRepo.CreateSQLAttribute(ctx, attr); err != nil {
		return nil, err
	}

	text := compiler.FormatSQLAttributeEmbeddingText(term, attr)
	synced, warning := s.syncRecords(ctx, db, []vector.Record{{
		TenantID:   tenantID,
		DatabaseID: db.ID,
		ObjectType: types.OntologyObjectTypeSQLAttribute,
		ObjectID:   attr.ID,
		Content:    text,
	}})

	dto := toSQLAttributeDTO(attr, term.Name)
	return &interfaces.OntologySQLAttributeMutationResult{
		SQLAttribute:     &dto,
		EmbeddingSynced:  synced,
		EmbeddingWarning: warning,
	}, nil
}

func (s *ontologyGovernanceService) UpdateSQLAttribute(
	ctx context.Context,
	tenantID uint64,
	databaseID, attrID string,
	input *interfaces.OntologySQLAttributeUpdateInput,
) (*interfaces.OntologySQLAttributeMutationResult, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("sql attribute governance payload is required")
	}
	id := strings.TrimSpace(attrID)
	if id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}

	existing, err := s.semanticRepo.GetSQLAttributeByID(ctx, tenantID, db.ID, id)
	if err != nil {
		return nil, err
	}

	var termIDPtr *string
	effectiveTermID := existing.TermID
	if input.TermID != nil {
		t := strings.TrimSpace(*input.TermID)
		if t == "" {
			return nil, apperrors.NewBadRequestError("term_id must not be empty")
		}
		termIDPtr = &t
		effectiveTermID = t
	}

	var namePtr *string
	if input.Name != nil {
		n := strings.TrimSpace(*input.Name)
		if n == "" {
			return nil, apperrors.NewBadRequestError("sql attribute name must not be empty")
		}
		namePtr = &n
	}

	var descPtr *string
	if input.Description != nil {
		d := strings.TrimSpace(*input.Description)
		descPtr = &d
	}

	var sqlExprPtr *string
	effectiveSQLExpr := existing.SQLExpression
	if input.SQLExpression != nil {
		expr := strings.TrimSpace(*input.SQLExpression)
		if expr == "" {
			return nil, apperrors.NewBadRequestError("sql_expression must not be empty")
		}
		sqlExprPtr = &expr
		effectiveSQLExpr = expr
	}

	term, err := s.semanticRepo.GetTermByID(ctx, tenantID, db.ID, effectiveTermID)
	if err != nil {
		return nil, err
	}

	if input.SQLExpression != nil || input.TermID != nil {
		valRes, _, _, valErr := s.validateSQLAttributeStatic(ctx, db, term.ID, effectiveSQLExpr)
		if valErr != nil {
			return nil, valErr
		}
		if !valRes.Valid {
			return nil, fmt.Errorf("%w: %s", types.ErrOntologyInvalidSQLAttribute, strings.Join(valRes.Errors, "; "))
		}
	}

	updated, err := s.semanticRepo.UpdateSQLAttribute(
		ctx, tenantID, db.ID, id, termIDPtr, namePtr, descPtr, sqlExprPtr, input.Certified,
	)
	if err != nil {
		return nil, err
	}

	text := compiler.FormatSQLAttributeEmbeddingText(term, updated)
	synced, warning := s.syncRecords(ctx, db, []vector.Record{{
		TenantID:   tenantID,
		DatabaseID: db.ID,
		ObjectType: types.OntologyObjectTypeSQLAttribute,
		ObjectID:   updated.ID,
		Content:    text,
	}})

	dto := toSQLAttributeDTO(updated, term.Name)
	return &interfaces.OntologySQLAttributeMutationResult{
		SQLAttribute:     &dto,
		EmbeddingSynced:  synced,
		EmbeddingWarning: warning,
	}, nil
}

func (s *ontologyGovernanceService) DeleteSQLAttribute(
	ctx context.Context,
	tenantID uint64,
	databaseID, attrID string,
) (*interfaces.OntologySyncResult, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(attrID)
	if id == "" {
		return nil, types.ErrOntologyObjectNotFound
	}
	if err := s.semanticRepo.DeleteSQLAttribute(ctx, tenantID, db.ID, id); err != nil {
		return nil, err
	}
	synced, warning := s.deleteRecords(ctx, db, types.OntologyObjectTypeSQLAttribute, []string{id})
	return &interfaces.OntologySyncResult{
		EmbeddingSynced:  synced,
		EmbeddingWarning: warning,
	}, nil
}

func (s *ontologyGovernanceService) ValidateSQLAttribute(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	input *interfaces.OntologySQLAttributeValidateInput,
) (*interfaces.OntologySQLAttributeValidateResult, error) {
	db, err := s.requireDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, apperrors.NewBadRequestError("sql attribute validation payload is required")
	}

	termID := strings.TrimSpace(input.TermID)
	sqlExpr := strings.TrimSpace(input.SQLExpression)
	valRes, dryRunSQL, piiRes, err := s.validateSQLAttributeStatic(ctx, db, termID, sqlExpr)
	if err != nil {
		return nil, err
	}

	if input.DryRun && valRes.Valid {
		if s.dbSvc == nil {
			valRes.Valid = false
			valRes.Errors = append(valRes.Errors, "database connector service is unavailable")
			return valRes, nil
		}
		conn, openErr := s.dbSvc.OpenConnector(ctx, tenantID, db.ID)
		if openErr != nil {
			valRes.Valid = false
			valRes.Errors = append(valRes.Errors, redactOntologySecrets(openErr.Error(), db.ConnectionCiphertext))
			return valRes, nil
		}
		defer func() { _ = conn.Close() }()

		startedAt := time.Now()
		qRes, execErr := conn.ExecuteReadOnly(ctx, dryRunSQL, sqlAttributeDryRunTimeout, sqlAttributeDryRunMaxRows)
		valRes.LatencyMs = time.Since(startedAt).Milliseconds()
		if execErr != nil {
			valRes.Valid = false
			valRes.Errors = append(valRes.Errors, redactOntologySecrets(execErr.Error(), db.ConnectionCiphertext))
			return valRes, nil
		}
		if qRes != nil {
			qRes, _ = sqlguard.ApplyPIIMaskingWithResult(qRes, piiRes)
			valRes.PreviewColumns = append([]string{}, qRes.Columns...)
			rows := qRes.Rows
			truncated := qRes.Truncated
			if len(rows) > sqlAttributeDryRunMaxRows {
				rows = rows[:sqlAttributeDryRunMaxRows]
				truncated = true
			}
			valRes.PreviewRows = rows
			valRes.Truncated = truncated
		}
	}

	return valRes, nil
}

func (s *ontologyGovernanceService) validateSQLAttributeStatic(
	ctx context.Context,
	db *types.OntologyDatabase,
	termID, rawExpr string,
) (*interfaces.OntologySQLAttributeValidateResult, string, sqlguard.PIIResult, error) {
	trimmed := strings.TrimSpace(rawExpr)
	res := &interfaces.OntologySQLAttributeValidateResult{
		Valid:             false,
		Mode:              ontologySQLAttrModeExpression,
		ReferencedTables:  []string{},
		ReferencedColumns: []string{},
		Errors:            []string{},
	}
	if trimmed == "" {
		res.Errors = append(res.Errors, "sql_expression is required")
		return res, "", sqlguard.PIIResult{}, nil
	}

	dialect, err := sqlguard.NormalizeDialect(db.Dialect)
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		return res, "", sqlguard.PIIResult{}, nil
	}
	mode := classifySQLAttributeMode(dialect, trimmed)
	res.Mode = mode

	if termID != "" {
		if _, err := s.semanticRepo.GetTermByID(ctx, db.TenantID, db.ID, termID); err != nil {
			return nil, "", sqlguard.PIIResult{}, err
		}
	}

	catalog, piiPolicies, schemaByID, tables, err := s.buildSQLGuardCatalog(ctx, db.TenantID, db.ID)
	if err != nil {
		return nil, "", sqlguard.PIIResult{}, err
	}

	var probeSQL string
	var dryRunSQL string
	if mode == ontologySQLAttrModeQuery {
		probeSQL = trimmed
		inner := stripTrailingSQLSemicolon(dialect, trimmed)
		if inner == "" {
			res.Errors = append(res.Errors, "sql_expression is required")
			return res, "", sqlguard.PIIResult{}, nil
		}
		dryRunSQL = fmt.Sprintf("SELECT * FROM (\n%s\n) AS _ont_metric_preview LIMIT %d", inner, sqlAttributeDryRunFetchLimit)
	} else {
		if termID == "" {
			res.Errors = append(res.Errors, "term_id is required when validating an SQL metric expression")
			return res, "", sqlguard.PIIResult{}, nil
		}
		anchorSchema, anchorTable, anchorErr := s.resolveTermAnchorTable(ctx, db.TenantID, db.ID, termID, schemaByID, tables)
		if anchorErr != nil {
			return nil, "", sqlguard.PIIResult{}, anchorErr
		}
		if anchorTable == nil {
			res.Errors = append(res.Errors, "term has no linked physical table to validate expression; link a table or provide a full SELECT query")
			return res, "", sqlguard.PIIResult{}, nil
		}
		qualifiedTable := sqlguard.QuoteQualifiedTable(dialect, anchorSchema, anchorTable.Name)
		probeSQL = fmt.Sprintf("SELECT (\n%s\n) AS metric_value FROM %s LIMIT 1", trimmed, qualifiedTable)
		dryRunSQL = fmt.Sprintf("SELECT (\n%s\n) AS metric_value FROM %s LIMIT %d", trimmed, qualifiedTable, sqlAttributeDryRunFetchLimit)
	}

	checkRes := sqlguard.CheckCatalog(dialect, probeSQL, catalog, nil)
	if checkRes == nil {
		res.Errors = append(res.Errors, "sql validation failed")
		return res, "", sqlguard.PIIResult{}, nil
	}
	if len(checkRes.Problems) > 0 {
		res.Errors = append(res.Errors, checkRes.Problems...)
		return res, "", sqlguard.PIIResult{}, nil
	}

	piiRes := sqlguard.CheckPII(checkRes.Query, catalog, piiPolicies)
	if piiRes.Blocked {
		res.Errors = append(res.Errors, piiRes.BlockReason)
		return res, "", piiRes, nil
	}

	if checkRes.Query != nil {
		res.ReferencedTables, res.ReferencedColumns = extractReferencedPhysicalTablesAndColumns(checkRes.Query, catalog)
	}
	res.Valid = true
	return res, dryRunSQL, piiRes, nil
}

func (s *ontologyGovernanceService) buildSQLGuardCatalog(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
) (*sqlguard.StaticCatalog, *sqlguard.StaticPIIPolicies, map[string]string, []*types.OntologyTable, error) {
	schemas, err := s.catalogRepo.ListSchemas(ctx, tenantID, databaseID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	tables, err := s.catalogRepo.ListTables(ctx, tenantID, databaseID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	cols, err := s.catalogRepo.ListColumnsByDatabase(ctx, tenantID, databaseID)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	schemaByID := make(map[string]string, len(schemas))
	for _, sc := range schemas {
		if sc != nil {
			schemaByID[sc.ID] = sc.Name
		}
	}
	tableByID := make(map[string]*types.OntologyTable, len(tables))
	for _, tbl := range tables {
		if tbl != nil {
			tableByID[tbl.ID] = tbl
		}
	}
	colsByTable := make(map[string][]string, len(tables))
	piiPolicies := sqlguard.NewStaticPIIPolicies()
	for _, col := range cols {
		if col != nil {
			colsByTable[col.TableID] = append(colsByTable[col.TableID], col.Name)
			if strings.TrimSpace(col.PIIType) != "" || strings.TrimSpace(col.PIIPolicy) != "" {
				if tbl := tableByID[col.TableID]; tbl != nil {
					piiPolicies.Add(schemaByID[tbl.SchemaID], tbl.Name, col.Name, col.PIIType, col.PIIPolicy)
				}
			}
		}
	}

	catalog := sqlguard.NewStaticCatalog()
	for _, tbl := range tables {
		if tbl == nil {
			continue
		}
		catalog.AddTable(schemaByID[tbl.SchemaID], tbl.Name, colsByTable[tbl.ID])
	}
	return catalog, piiPolicies, schemaByID, tables, nil
}

func (s *ontologyGovernanceService) resolveTermAnchorTable(
	ctx context.Context,
	tenantID uint64,
	databaseID, termID string,
	schemaByID map[string]string,
	tables []*types.OntologyTable,
) (string, *types.OntologyTable, error) {
	tableTerms, err := s.semanticRepo.ListTableTerms(ctx, tenantID, databaseID)
	if err != nil {
		return "", nil, err
	}
	tableByID := make(map[string]*types.OntologyTable, len(tables))
	for _, tbl := range tables {
		if tbl != nil && tbl.DatabaseID == databaseID {
			tableByID[tbl.ID] = tbl
		}
	}

	type candidate struct {
		schema string
		table  *types.OntologyTable
	}
	var candidates []candidate
	for _, tt := range tableTerms {
		if tt == nil || tt.TermID != termID {
			continue
		}
		tbl := tableByID[tt.TableID]
		if tbl == nil {
			continue
		}
		candidates = append(candidates, candidate{
			schema: schemaByID[tbl.SchemaID],
			table:  tbl,
		})
	}
	if len(candidates) == 0 {
		return "", nil, nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].table.IsJunctionTable != candidates[j].table.IsJunctionTable {
			return !candidates[i].table.IsJunctionTable
		}
		if candidates[i].schema != candidates[j].schema {
			return candidates[i].schema < candidates[j].schema
		}
		if candidates[i].table.Name != candidates[j].table.Name {
			return candidates[i].table.Name < candidates[j].table.Name
		}
		return candidates[i].table.ID < candidates[j].table.ID
	})
	return candidates[0].schema, candidates[0].table, nil
}

func classifySQLAttributeMode(dialect sqlguard.Dialect, raw string) string {
	trimmed := skipLeadingSQLCommentsAndSpace(dialect, raw)
	if trimmed == "" {
		return ontologySQLAttrModeExpression
	}
	end := 0
	for end < len(trimmed) {
		r := rune(trimmed[end])
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			end++
			continue
		}
		break
	}
	if end == 0 {
		return ontologySQLAttrModeExpression
	}
	firstWord := strings.ToUpper(trimmed[:end])
	switch firstWord {
	case "SELECT", "WITH",
		"INSERT", "UPDATE", "DELETE", "MERGE",
		"CREATE", "DROP", "ALTER", "TRUNCATE",
		"GRANT", "REVOKE", "COPY", "CALL", "EXEC", "EXECUTE":
		return ontologySQLAttrModeQuery
	default:
		return ontologySQLAttrModeExpression
	}
}

func skipLeadingSQLCommentsAndSpace(dialect sqlguard.Dialect, s string) string {
	for {
		s = strings.TrimSpace(s)
		switch {
		case isDashLineCommentStart(dialect, s, 0):
			if nl := strings.IndexByte(s, '\n'); nl >= 0 {
				s = s[nl+1:]
			} else {
				return ""
			}
		case dialect == sqlguard.DialectMySQL && strings.HasPrefix(s, "#"):
			if nl := strings.IndexByte(s, '\n'); nl >= 0 {
				s = s[nl+1:]
			} else {
				return ""
			}
		case strings.HasPrefix(s, "/*"):
			endIdx, closed := findBlockCommentEnd(dialect, s, 0)
			if !closed {
				return ""
			}
			s = s[endIdx:]
		default:
			return s
		}
	}
}

func stripTrailingSQLSemicolon(dialect sqlguard.Dialect, sql string) string {
	n := len(sql)
	for i := 0; i < n; {
		ch := sql[i]
		switch {
		case isDashLineCommentStart(dialect, sql, i):
			nl := strings.IndexByte(sql[i+2:], '\n')
			if nl < 0 {
				return strings.TrimSpace(sql)
			}
			i += 2 + nl + 1
		case ch == '#' && dialect == sqlguard.DialectMySQL:
			nl := strings.IndexByte(sql[i+1:], '\n')
			if nl < 0 {
				return strings.TrimSpace(sql)
			}
			i += 1 + nl + 1
		case ch == '/' && i+1 < n && sql[i+1] == '*':
			endIdx, closed := findBlockCommentEnd(dialect, sql, i)
			if !closed {
				return strings.TrimSpace(sql)
			}
			i = endIdx
		case ch == '\'' || ch == '"' || ch == '`':
			quote := ch
			allowBackslash := (dialect == sqlguard.DialectMySQL && (quote == '\'' || quote == '"')) ||
				(dialect == sqlguard.DialectPostgres && quote == '\'' && isPostgresEscapeStringStart(sql, i))
			j := i + 1
			for j < n {
				c := sql[j]
				if allowBackslash && c == '\\' {
					j += 2
					continue
				}
				if c == quote {
					if j+1 < n && sql[j+1] == quote {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			i = j
		case ch == '$' && dialect == sqlguard.DialectPostgres:
			if tagEnd := matchDollarQuoteTag(sql, i); tagEnd > i {
				tag := sql[i : tagEnd+1]
				if closeIdx := strings.Index(sql[tagEnd+1:], tag); closeIdx >= 0 {
					i = tagEnd + 1 + closeIdx + len(tag)
					continue
				}
			}
			i++
		case ch == ';':
			return strings.TrimSpace(sql[:i])
		default:
			i++
		}
	}
	return strings.TrimSpace(sql)
}

func findBlockCommentEnd(dialect sqlguard.Dialect, sql string, start int) (int, bool) {
	n := len(sql)
	if start+1 >= n || sql[start] != '/' || sql[start+1] != '*' {
		return start, false
	}
	depth := 1
	j := start + 2
	for j < n && depth > 0 {
		if dialect == sqlguard.DialectPostgres && sql[j] == '/' && j+1 < n && sql[j+1] == '*' {
			depth++
			j += 2
			continue
		}
		if sql[j] == '*' && j+1 < n && sql[j+1] == '/' {
			depth--
			j += 2
			continue
		}
		j++
	}
	if depth > 0 {
		return n, false
	}
	return j, true
}

func isPostgresEscapeStringStart(sql string, quoteIdx int) bool {
	if quoteIdx <= 0 {
		return false
	}
	prev := sql[quoteIdx-1]
	if prev != 'e' && prev != 'E' {
		return false
	}
	if quoteIdx == 1 {
		return true
	}
	before := sql[quoteIdx-2]
	isIdent := (before >= 'a' && before <= 'z') || (before >= 'A' && before <= 'Z') ||
		(before >= '0' && before <= '9') || before == '_' || before == '$'
	return !isIdent
}

func isDashLineCommentStart(dialect sqlguard.Dialect, sql string, i int) bool {
	if i < 0 || i+1 >= len(sql) || sql[i] != '-' || sql[i+1] != '-' {
		return false
	}
	if dialect != sqlguard.DialectMySQL {
		return true
	}
	if i+2 == len(sql) {
		return true
	}
	return sql[i+2] <= 0x20
}

func matchDollarQuoteTag(sql string, start int) int {
	if start >= len(sql) || sql[start] != '$' {
		return -1
	}
	for i := start + 1; i < len(sql); i++ {
		c := sql[i]
		if c == '$' {
			return i
		}
		if i == start+1 {
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_') {
				return -1
			}
		} else if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return -1
		}
	}
	return -1
}

type refPhysicalTableEntry struct {
	qualifiedName string
	columns       []string
}

type refScopeEnv struct {
	parent         *refScopeEnv
	tablesByKey    map[string]refPhysicalTableEntry
	physicalList   []refPhysicalTableEntry
	derivedAliases map[string]struct{}
}

func extractReferencedPhysicalTablesAndColumns(q *sqlguard.ParsedQuery, catalog sqlguard.Catalog) ([]string, []string) {
	if q == nil || q.RootScope == nil {
		return []string{}, []string{}
	}
	globalDerived := q.AllDerivedNames()
	seenTables := make(map[string]struct{})
	seenCols := make(map[string]struct{})
	tables := make([]string, 0)
	columns := make([]string, 0)

	addTable := func(name string) {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if _, ok := seenTables[key]; ok {
			return
		}
		seenTables[key] = struct{}{}
		tables = append(tables, trimmed)
	}
	addCol := func(qualifiedTable, colName string) {
		if strings.TrimSpace(qualifiedTable) == "" || strings.TrimSpace(colName) == "" {
			return
		}
		full := qualifiedTable + "." + colName
		key := strings.ToLower(full)
		if _, ok := seenCols[key]; ok {
			return
		}
		seenCols[key] = struct{}{}
		columns = append(columns, full)
	}

	var walk func(scope *sqlguard.SelectScope, outer *refScopeEnv)
	walk = func(scope *sqlguard.SelectScope, outer *refScopeEnv) {
		if scope == nil {
			return
		}
		for _, cte := range scope.CTEs {
			walk(cte.Scope, nil)
		}
		if scope.IsSetOp {
			for _, branch := range scope.SetOpBranches {
				walk(branch, outer)
			}
			return
		}

		env := &refScopeEnv{
			parent:         outer,
			tablesByKey:    make(map[string]refPhysicalTableEntry),
			derivedAliases: make(map[string]struct{}),
		}

		for _, src := range scope.AllSources() {
			if src.IsDerived {
				if alias := strings.ToLower(strings.TrimSpace(src.Alias)); alias != "" {
					env.derivedAliases[alias] = struct{}{}
				}
				walk(src.Subquery, nil)
				continue
			}
			lowerName := strings.ToLower(strings.TrimSpace(src.Name))
			lowerEffective := strings.ToLower(strings.TrimSpace(src.EffectiveName()))
			_, matchesDerived := globalDerived[lowerName]
			if src.IsCTE || (src.Schema == "" && src.Catalog == "" && matchesDerived) {
				if lowerEffective != "" {
					env.derivedAliases[lowerEffective] = struct{}{}
				}
				continue
			}
			if !src.IsPhysical() {
				continue
			}

			qName := src.QualifiedName()
			addTable(qName)

			var catCols []string
			if catalog != nil {
				catCols, _ = catalog.TableColumns(src.Schema, src.Name)
			}
			entry := refPhysicalTableEntry{
				qualifiedName: qName,
				columns:       catCols,
			}
			env.physicalList = append(env.physicalList, entry)
			if lowerEffective != "" {
				env.tablesByKey[lowerEffective] = entry
			}
			if lowerName != "" {
				if _, exists := env.tablesByKey[lowerName]; !exists {
					env.tablesByKey[lowerName] = entry
				}
			}
		}

		for _, j := range scope.Joins {
			if !j.Right.IsPhysical() || len(j.UsingColumns) == 0 {
				continue
			}
			lowerEff := strings.ToLower(strings.TrimSpace(j.Right.EffectiveName()))
			rightEntry, ok := env.tablesByKey[lowerEff]
			if !ok {
				continue
			}
			for _, ucol := range j.UsingColumns {
				if canon, found := findCanonicalColumnName(rightEntry.columns, ucol); found {
					addCol(rightEntry.qualifiedName, canon)
				}
				for _, phys := range env.physicalList {
					if phys.qualifiedName == rightEntry.qualifiedName {
						continue
					}
					if canon, found := findCanonicalColumnName(phys.columns, ucol); found {
						addCol(phys.qualifiedName, canon)
					}
				}
			}
		}

		outputAliases := scope.OutputAliases()
		for _, col := range scope.Columns {
			if col.IsStar || strings.TrimSpace(col.Name) == "" || col.Name == "*" {
				continue
			}
			lowerCol := strings.ToLower(strings.TrimSpace(col.Name))
			lowerQual := strings.ToLower(strings.TrimSpace(col.Table))

			if lowerQual != "" {
				for cur := env; cur != nil; cur = cur.parent {
					if _, isDerived := cur.derivedAliases[lowerQual]; isDerived {
						break
					}
					if entry, found := cur.tablesByKey[lowerQual]; found {
						if canon, ok := findCanonicalColumnName(entry.columns, col.Name); ok {
							addCol(entry.qualifiedName, canon)
						}
						break
					}
				}
				continue
			}

			if col.Clause == sqlguard.ClauseOrderBy || col.Clause == sqlguard.ClauseGroupBy ||
				col.Clause == sqlguard.ClauseHaving || col.Clause == sqlguard.ClauseUnknown {
				if _, isOutAlias := outputAliases[lowerCol]; isOutAlias {
					continue
				}
			}

			for cur := env; cur != nil; cur = cur.parent {
				matchedInScope := false
				for _, entry := range cur.physicalList {
					if canon, ok := findCanonicalColumnName(entry.columns, col.Name); ok {
						addCol(entry.qualifiedName, canon)
						matchedInScope = true
					}
				}
				if matchedInScope {
					break
				}
			}
		}

		for _, sub := range scope.Subqueries {
			walk(sub, env)
		}
	}

	walk(q.RootScope, nil)
	return tables, columns
}

func findCanonicalColumnName(cols []string, target string) (string, bool) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return "", false
	}
	for _, c := range cols {
		if strings.EqualFold(c, trimmed) {
			return c, true
		}
	}
	return "", false
}

func toSQLAttributeDTO(sa *types.OntologySQLAttribute, termName string) interfaces.OntologySQLAttributeDTO {
	if sa == nil {
		return interfaces.OntologySQLAttributeDTO{}
	}
	return interfaces.OntologySQLAttributeDTO{
		ID:            sa.ID,
		TenantID:      sa.TenantID,
		DatabaseID:    sa.DatabaseID,
		TermID:        sa.TermID,
		TermName:      termName,
		Name:          sa.Name,
		Description:   sa.Description,
		SQLExpression: sa.SQLExpression,
		Certified:     sa.Certified,
		CreatedAt:     sa.CreatedAt,
		UpdatedAt:     sa.UpdatedAt,
	}
}

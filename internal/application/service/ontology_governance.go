package service

import (
	"context"
	"fmt"
	"sort"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology/compiler"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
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
	col, err := s.catalogRepo.UpdateColumnGovernance(
		ctx, tenantID, db.ID, cid, descPtr, input.DescriptionCertified, input.IsNotUseful,
	)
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
	for _, col := range cols {
		if col == nil {
			continue
		}
		colByID[col.ID] = col
		colCountByTable[col.TableID]++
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

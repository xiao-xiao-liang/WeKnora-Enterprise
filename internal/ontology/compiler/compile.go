package compiler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"golang.org/x/sync/errgroup"
)

// DefaultRerankTimeout 是编译器与检索器调用 Rerank 模型的默认超时保护时长。
const DefaultRerankTimeout = 5 * time.Second

// RerankModelLoader 抽象重排模型加载能力，默认由 interfaces.ModelService 满足。
type RerankModelLoader interface {
	GetRerankModel(ctx context.Context, modelID string) (rerank.Reranker, error)
}

// CompileDeps 汇总全阶段离线语义本体编译管线（Stage 1~3）所需的全部外部依赖与可选并发参数。
type CompileDeps struct {
	CatalogRepo       interfaces.OntologyCatalogRepository
	SemanticRepo      interfaces.OntologySemanticRepository
	VectorStore       vector.Store
	ChatLoader        ChatModelLoader
	EmbeddingLoader   EmbeddingModelLoader
	RerankLoader      RerankModelLoader
	RerankTimeout     time.Duration
	TableConcurrency  int
	MaxLLMConcurrency int
	ProfileSampleRows int
	EmbedBatchSize    int
	JSONRetries       int
	Now               func() time.Time
}

// CompileDatabase 执行完整的三阶段离线语义本体编译管线（ingest -> per_table -> cross_table），
// 返回本次编译的统计摘要，并通过 reporter 实时上报各阶段进度。
func CompileDatabase(
	ctx context.Context,
	conn connector.Connector,
	db *types.OntologyDatabase,
	mode string,
	reporter interfaces.OntologyCompileProgressReporter,
	deps CompileDeps,
) (types.JSONMap, error) {
	if conn == nil {
		return nil, errors.New("ontology compile: connector is required")
	}
	if db == nil || db.TenantID == 0 || strings.TrimSpace(db.ID) == "" {
		return nil, errors.New("ontology compile: valid database with tenant_id and id is required")
	}
	if deps.CatalogRepo == nil || !deps.CatalogRepo.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if deps.SemanticRepo == nil || !deps.SemanticRepo.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}

	compileMode := strings.ToLower(strings.TrimSpace(mode))
	if compileMode == "" {
		compileMode = types.OntologyCompileModeIncremental
	}
	if !types.IsValidOntologyCompileMode(compileMode) {
		return nil, fmt.Errorf("ontology compile: unsupported mode %q", mode)
	}

	ctx = ensureTenantContext(ctx, db.TenantID)

	tableConcurrency := deps.TableConcurrency
	if tableConcurrency <= 0 || tableConcurrency > DefaultTableConcurrency {
		tableConcurrency = DefaultTableConcurrency
	}
	_, maxLLM := effectiveLLMSemaphore(deps.MaxLLMConcurrency)

	stats := types.JSONMap{
		"mode": compileMode,
	}
	reportStage := func(stage string, progress int) error {
		if reporter == nil {
			return nil
		}
		return reporter.UpdateStage(ctx, stage, progress, stats)
	}

	// Stage 1: Catalog 差分入库与物理表/列向量化
	if err := reportStage(types.OntologyCompileStageIngest, 5); err != nil {
		return nil, fmt.Errorf("report ingest start: %w", err)
	}
	ingestRes, err := IngestCatalog(ctx, conn, db, IngestConfig{
		CatalogRepo:    deps.CatalogRepo,
		VectorStore:    deps.VectorStore,
		ModelLoader:    deps.EmbeddingLoader,
		EmbedBatchSize: deps.EmbedBatchSize,
		Now:            deps.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("stage 1 ingest failed: %w", err)
	}
	stats["schemas"] = ingestRes.SchemaCount
	stats["tables"] = ingestRes.TableCount
	stats["columns"] = ingestRes.ColumnCount
	stats["foreign_keys"] = ingestRes.ForeignKeyCount
	stats["physical_embeddings"] = ingestRes.EmbeddingsWritten

	if err := reportStage(types.OntologyCompileStageIngest, 30); err != nil {
		return nil, fmt.Errorf("report ingest done: %w", err)
	}

	// 构建目录索引供 Stage 2 画像、单表语义提炼与 Stage 3 跨表关联复用
	schemaByID := make(map[string]*types.OntologySchema, len(ingestRes.Schemas))
	for _, s := range ingestRes.Schemas {
		if s != nil {
			schemaByID[s.ID] = s
		}
	}
	colsByTable := make(map[string][]*types.OntologyColumn, len(ingestRes.Tables))
	colByID := make(map[string]*types.OntologyColumn, len(ingestRes.Columns))
	for _, col := range ingestRes.Columns {
		if col == nil {
			continue
		}
		colByID[col.ID] = col
		colsByTable[col.TableID] = append(colsByTable[col.TableID], col)
	}
	fksByTable := make(map[string][]*types.OntologyForeignKey)
	fkKeyColsByTable := make(map[string]map[string]struct{})
	addKeyColHint := func(tableID, colName string) {
		if tableID == "" || colName == "" {
			return
		}
		set := fkKeyColsByTable[tableID]
		if set == nil {
			set = map[string]struct{}{}
			fkKeyColsByTable[tableID] = set
		}
		set[colName] = struct{}{}
	}
	for _, fk := range ingestRes.ForeignKeys {
		if fk == nil {
			continue
		}
		srcCol := colByID[fk.SourceColumnID]
		tgtCol := colByID[fk.TargetColumnID]
		if srcCol != nil {
			fksByTable[srcCol.TableID] = append(fksByTable[srcCol.TableID], fk)
			addKeyColHint(srcCol.TableID, srcCol.Name)
		}
		if tgtCol != nil {
			addKeyColHint(tgtCol.TableID, tgtCol.Name)
		}
	}

	// Stage 2A: Per-Table SQL 数据画像与日期格式推断
	if err := reportStage(types.OntologyCompileStagePerTable, 35); err != nil {
		return nil, fmt.Errorf("report per_table profile start: %w", err)
	}

	pgGroup, pgCtx := errgroup.WithContext(ctx)
	pgGroup.SetLimit(tableConcurrency)
	for _, tbl := range ingestRes.Tables {
		if tbl == nil {
			continue
		}
		t := tbl
		schemaName := ""
		if s := schemaByID[t.SchemaID]; s != nil {
			schemaName = s.Name
		}
		tCols := colsByTable[t.ID]
		keyHints := make(map[string]struct{}, len(t.PK))
		for _, pk := range t.PK {
			if pk != "" {
				keyHints[pk] = struct{}{}
			}
		}
		for name := range fkKeyColsByTable[t.ID] {
			keyHints[name] = struct{}{}
		}
		keyHintList := sortedMapKeys(keyHints)

		pgGroup.Go(func() error {
			if _, profErr := ProfileTable(pgCtx, conn, schemaName, t, tCols, ProfileConfig{
				CatalogRepo:    deps.CatalogRepo,
				SampleLimit:    deps.ProfileSampleRows,
				KeyColumnNames: keyHintList,
				Now:            deps.Now,
			}); profErr != nil {
				return fmt.Errorf("profile table %s: %w", t.Name, profErr)
			}
			return nil
		})
	}
	if err := pgGroup.Wait(); err != nil {
		return nil, fmt.Errorf("stage 2 profile failed: %w", err)
	}

	if err := reportStage(types.OntologyCompileStagePerTable, 50); err != nil {
		return nil, fmt.Errorf("report per_table profile done: %w", err)
	}

	// Stage 2B: Per-Table LLM 语义提炼（外键候选、桥表、无用列、列描述、Term）
	tableInputs := make([]TableInput, 0, len(ingestRes.Tables))
	for _, tbl := range ingestRes.Tables {
		if tbl == nil {
			continue
		}
		schemaName := ""
		if s := schemaByID[tbl.SchemaID]; s != nil {
			schemaName = s.Name
		}
		tableInputs = append(tableInputs, TableInput{
			SchemaName:  schemaName,
			Table:       tbl,
			Columns:     colsByTable[tbl.ID],
			DeclaredFKs: fksByTable[tbl.ID],
		})
	}

	semBatch, err := CompileTablesSemantics(ctx, db, tableInputs, TableSemanticConfig{
		SemanticStore:     deps.SemanticRepo,
		VectorStore:       deps.VectorStore,
		ChatLoader:        deps.ChatLoader,
		EmbeddingLoader:   deps.EmbeddingLoader,
		Mode:              compileMode,
		TableConcurrency:  tableConcurrency,
		MaxLLMConcurrency: maxLLM,
		JSONRetries:       deps.JSONRetries,
		Now:               deps.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("stage 2 semantic compile failed: %w", err)
	}
	stats["processed_tables"] = semBatch.ProcessedCount
	stats["skipped_tables"] = semBatch.SkippedCount
	stats["fallback_tables"] = semBatch.FallbackCount

	if err := reportStage(types.OntologyCompileStagePerTable, 70); err != nil {
		return nil, fmt.Errorf("report per_table semantic done: %w", err)
	}

	// Stage 3: Cross-Table 同构表族归并、语义外键实数验证与默认 Join 选择、列属性描述与全库向量化
	if err := reportStage(types.OntologyCompileStageCrossTable, 75); err != nil {
		return nil, fmt.Errorf("report cross_table start: %w", err)
	}

	terms, err := deps.SemanticRepo.ListTerms(ctx, db.TenantID, db.ID)
	if err != nil {
		return nil, fmt.Errorf("stage 3 list terms: %w", err)
	}
	tableTerms, err := deps.SemanticRepo.ListTableTerms(ctx, db.TenantID, db.ID)
	if err != nil {
		return nil, fmt.Errorf("stage 3 list table terms: %w", err)
	}
	colAttrs, err := deps.SemanticRepo.ListColumnAttributes(ctx, db.TenantID, db.ID)
	if err != nil {
		return nil, fmt.Errorf("stage 3 list column attributes: %w", err)
	}

	existingFamilies, err := deps.SemanticRepo.ListTermFamilies(ctx, db.TenantID, db.ID)
	if err != nil {
		return nil, fmt.Errorf("stage 3 list existing term families: %w", err)
	}

	// 3.1 纯规则识别同构表族（保留已认证表族并跳过其已认领术语）
	familyRes := DetectTermFamilies(db, TermFamilyInput{
		Schemas:          ingestRes.Schemas,
		Tables:           ingestRes.Tables,
		Columns:          ingestRes.Columns,
		DeclaredFKs:      ingestRes.ForeignKeys,
		Terms:            terms,
		TableTerms:       tableTerms,
		ExistingFamilies: existingFamilies,
		Now:              deps.Now,
	})
	if err := deps.SemanticRepo.ReplaceTermFamilies(ctx, db.TenantID, db.ID, familyRes.Families); err != nil {
		return nil, fmt.Errorf("stage 3 persist term families: %w", err)
	}
	stats["term_families"] = len(familyRes.Families)

	if err := reportStage(types.OntologyCompileStageCrossTable, 80); err != nil {
		return nil, fmt.Errorf("report cross_table families done: %w", err)
	}

	// 3.2 跨表语义外键实数验证与默认 Join 选择（全量与增量均加载既有外键以保护 manual / certified / is_rejected）
	existingSemanticFKs, err := deps.SemanticRepo.ListSemanticFKs(ctx, db.TenantID, db.ID)
	if err != nil {
		return nil, fmt.Errorf("stage 3 list existing semantic fks: %w", err)
	}
	sfkRes, err := ResolveSemanticFKs(ctx, conn, db, SemanticFKInput{
		Mode:                compileMode,
		Schemas:             ingestRes.Schemas,
		Tables:              ingestRes.Tables,
		Columns:             ingestRes.Columns,
		DeclaredFKs:         ingestRes.ForeignKeys,
		ExistingSemanticFKs: existingSemanticFKs,
		TableSemantics:      semBatch.Tables,
		ColumnAttributes:    colAttrs,
		TableFamilyIndex:    familyRes.TableFamilyIndex,
	}, SemanticFKConfig{
		VectorStore:       deps.VectorStore,
		ChatLoader:        deps.ChatLoader,
		EmbeddingLoader:   deps.EmbeddingLoader,
		RerankLoader:      deps.RerankLoader,
		RerankTimeout:     deps.RerankTimeout,
		MaxLLMConcurrency: maxLLM,
		JSONRetries:       deps.JSONRetries,
		Now:               deps.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("stage 3 resolve semantic fks: %w", err)
	}
	if err := deps.SemanticRepo.ReplaceSemanticFKs(ctx, db.TenantID, db.ID, sfkRes.SemanticFKs); err != nil {
		return nil, fmt.Errorf("stage 3 persist semantic fks: %w", err)
	}
	stats["semantic_fks"] = len(sfkRes.SemanticFKs)
	stats["declared_semantic_fks"] = sfkRes.DeclaredCount
	stats["inferred_semantic_fks"] = sfkRes.InferredCount
	stats["preserved_inferred_semantic_fks"] = sfkRes.PreservedInferredCount
	stats["default_joins"] = sfkRes.DefaultJoinCount
	stats["rerank_applied"] = sfkRes.RerankApplied

	if err := reportStage(types.OntologyCompileStageCrossTable, 88); err != nil {
		return nil, fmt.Errorf("report cross_table semantic fks done: %w", err)
	}

	sqlAttrs, err := deps.SemanticRepo.ListSQLAttributes(ctx, db.TenantID, db.ID)
	if err != nil {
		return nil, fmt.Errorf("stage 3 list sql attributes: %w", err)
	}

	// 3.3 生成列属性一句话描述并全量向量化 term / column_attribute / sql_attribute
	enrichRes, err := DescribeAndEmbedColumnAttributes(ctx, db, AttributeEnrichInput{
		Mode:              compileMode,
		Schemas:           ingestRes.Schemas,
		Tables:            ingestRes.Tables,
		Columns:           ingestRes.Columns,
		Terms:             terms,
		ColumnAttributes:  colAttrs,
		SQLAttributes:     sqlAttrs,
		SemanticFKs:       sfkRes.SemanticFKs,
		SiblingTableNames: familyRes.SiblingTableNames,
	}, AttributeEnrichConfig{
		SemanticRepo:      deps.SemanticRepo,
		VectorStore:       deps.VectorStore,
		ChatLoader:        deps.ChatLoader,
		EmbeddingLoader:   deps.EmbeddingLoader,
		MaxLLMConcurrency: maxLLM,
		JSONRetries:       deps.JSONRetries,
		EmbedBatchSize:    deps.EmbedBatchSize,
	})
	if err != nil {
		return nil, fmt.Errorf("stage 3 enrich attributes failed: %w", err)
	}

	stats["terms"] = len(terms)
	stats["column_attributes"] = len(colAttrs)
	stats["sql_attributes"] = len(sqlAttrs)
	stats["attribute_descriptions_updated"] = enrichRes.DescriptionsUpdated
	stats["fast_chat_model_used"] = semBatch.FastChatModelUsed || enrichRes.FastChatModelUsed
	stats["term_embeddings"] = enrichRes.TermEmbeddings
	stats["attribute_embeddings"] = enrichRes.AttributeEmbeddings
	stats["sql_attribute_embeddings"] = enrichRes.SQLAttributeEmbeddings
	stats["embeddings"] = ingestRes.EmbeddingsWritten + enrichRes.TermEmbeddings + enrichRes.AttributeEmbeddings + enrichRes.SQLAttributeEmbeddings

	if err := reportStage(types.OntologyCompileStageCrossTable, 95); err != nil {
		return nil, fmt.Errorf("report cross_table enrich done: %w", err)
	}

	return stats, nil
}

package compiler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"
	"golang.org/x/text/unicode/norm"
)

const (
	// DefaultTableConcurrency 是 Stage 2 单表语义提炼的默认表级并发数。
	DefaultTableConcurrency = 3
	// DefaultMaxLLMConcurrency 是 Stage 2 全局 LLM 调用的默认并发信号量上限。
	DefaultMaxLLMConcurrency = 6
	// DefaultColumnDescriptionBatchSize 是列业务描述分批提炼的每批列数上限。
	DefaultColumnDescriptionBatchSize = 15
	// DefaultJSONParseRetries 是 LLM 输出 JSON 解析失败时的默认修复重试次数。
	DefaultJSONParseRetries = 2
)

// ErrChatModelRequired 表示数据源未配置用于语义提炼的 chat_model_id。
var ErrChatModelRequired = errors.New("chat_model_id is required for ontology semantic compilation")

// ChatModelLoader 抽象对话模型加载能力，默认由 interfaces.ModelService 满足。
type ChatModelLoader interface {
	GetChatModel(ctx context.Context, modelID string) (chat.Chat, error)
}

// TableSemanticStore 定义 Stage 2 单表语义产物持久化所需的最小仓储接口。
type TableSemanticStore interface {
	HasNonFallbackTermForTable(ctx context.Context, tenantID uint64, tableID string) (bool, error)
	ResetTableUncertifiedSemantics(ctx context.Context, tenantID uint64, databaseID, tableID string) error
	SetTableJunctionFlag(ctx context.Context, tenantID uint64, tableID string, isJunction bool) error
	UpdateColumnSemantics(ctx context.Context, tenantID uint64, columnID, description string, isNotUseful bool) error
	UpsertTableTerm(ctx context.Context, tableID string, term *types.OntologyTerm) (*types.OntologyTerm, error)
	UpsertColumnAttribute(ctx context.Context, attr *types.OntologyColumnAttribute) error
}

// FKSuggestion 描述 LLM 识别的一条候选外键列及其依据。
type FKSuggestion struct {
	ColumnName string `json:"column_name"`
	Rationale  string `json:"rationale"`
}

// TableInput 封装单张表参与 Stage 2 LLM 语义提炼所需的目录与外键上下文。
type TableInput struct {
	SchemaName  string
	Table       *types.OntologyTable
	Columns     []*types.OntologyColumn
	DeclaredFKs []*types.OntologyForeignKey
}

// TableSemanticConfig 定义 Stage 2 Per-Table LLM 语义提炼的配置与依赖。
type TableSemanticConfig struct {
	SemanticStore     TableSemanticStore
	VectorStore       vector.Store
	ChatLoader        ChatModelLoader
	EmbeddingLoader   EmbeddingModelLoader
	Mode              string
	TableConcurrency  int
	MaxLLMConcurrency int
	JSONRetries       int
	Now               func() time.Time
}

// TableSemanticResult 记录单张表的语义提炼结果，供 Stage 3 语义外键验证消费。
type TableSemanticResult struct {
	TableID           string                           `json:"table_id"`
	TableName         string                           `json:"table_name"`
	Skipped           bool                             `json:"skipped"`
	UsedFallback      bool                             `json:"used_fallback"`
	IsJunctionTable   bool                             `json:"is_junction_table"`
	InferredPKColumns []string                         `json:"inferred_pk_columns,omitempty"`
	FKSuggestions     []FKSuggestion                   `json:"fk_suggestions,omitempty"`
	NotUsefulColumns  []string                         `json:"not_useful_columns,omitempty"`
	Terms             []*types.OntologyTerm            `json:"terms,omitempty"`
	ColumnAttributes  []*types.OntologyColumnAttribute `json:"column_attributes,omitempty"`
}

// BatchTableSemanticResult 汇总整库 Stage 2 Per-Table 语义提炼结果。
type BatchTableSemanticResult struct {
	Tables            []TableSemanticResult `json:"tables"`
	ProcessedCount    int                   `json:"processed_count"`
	SkippedCount      int                   `json:"skipped_count"`
	FallbackCount     int                   `json:"fallback_count"`
	TermsWritten      int                   `json:"terms_written"`
	AttributesWritten int                   `json:"attributes_written"`
	EmbeddingsWritten int                   `json:"embeddings_written"`
	FastChatModelUsed bool                  `json:"fast_chat_model_used"`
}

type llmFKAndPKPayload struct {
	FKSuggestions           []FKSuggestion `json:"fk_suggestions"`
	PKColumnNames           []string       `json:"pk_column_names"`
	IsJunctionTable         bool           `json:"is_junction_table"`
	JunctionTableRationale  string         `json:"junction_table_rationale"`
	NotUsefulColumnNames    []string       `json:"not_useful_column_names"`
}

type llmColumnDescriptionsPayload struct {
	Descriptions []struct {
		ColumnName  string `json:"column_name"`
		Description string `json:"description"`
	} `json:"descriptions"`
}

type llmTableTermsPayload struct {
	Terms []struct {
		Name        string   `json:"name"`
		DisplayName string   `json:"display_name"`
		Description string   `json:"description"`
		Synonyms    []string `json:"synonyms"`
		Attributes  []struct {
			SourceColumn string `json:"source_column"`
			DisplayName  string `json:"display_name"`
		} `json:"attributes"`
	} `json:"terms"`
}

// CompileTablesSemantics 并发执行 Stage 2 单表 LLM 语义提炼：
// 1. 增量模式跳过已有非 fallback Term 的表，全量模式重置非认证语义；
// 2. 控制表级并发 3（errgroup.SetLimit(3)）与全局 LLM 并发信号量上限 6；
// 3. 提炼候选外键、关联桥表、无用列、缺失列业务描述及业务概念 Term 并写入向量索引；
// 4. 单表 LLM 彻底失败时降级写入 generation_status = 'fallback' 占位 Term，不中断整库编译。
func CompileTablesSemantics(
	ctx context.Context,
	db *types.OntologyDatabase,
	tables []TableInput,
	cfg TableSemanticConfig,
) (*BatchTableSemanticResult, error) {
	if db == nil || db.TenantID == 0 || strings.TrimSpace(db.ID) == "" {
		return nil, errors.New("ontology table semantics: valid database with tenant_id and id is required")
	}
	if cfg.SemanticStore == nil {
		return nil, errors.New("ontology table semantics: semantic store is required")
	}
	if len(tables) == 0 {
		return &BatchTableSemanticResult{Tables: []TableSemanticResult{}}, nil
	}

	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = types.OntologyCompileModeIncremental
	}
	if !types.IsValidOntologyCompileMode(mode) {
		return nil, fmt.Errorf("unsupported ontology compile mode: %q", cfg.Mode)
	}

	modelCtx := ctx
	if _, ok := modelCtx.Value(types.TenantIDContextKey).(uint64); !ok {
		modelCtx = context.WithValue(modelCtx, types.TenantIDContextKey, db.TenantID)
	}

	if strings.TrimSpace(db.ChatModelID) == "" {
		return nil, ErrChatModelRequired
	}
	if cfg.ChatLoader == nil {
		return nil, errors.New("ontology table semantics: chat model loader is required")
	}
	llm, err := cfg.ChatLoader.GetChatModel(modelCtx, strings.TrimSpace(db.ChatModelID))
	if err != nil {
		return nil, fmt.Errorf("load chat model %q: %w", db.ChatModelID, err)
	}
	fastLLM, fastLoaded := resolveFastChatModel(modelCtx, cfg.ChatLoader, db.ChatModelID, db.FastChatModelID, llm)

	var embedder embedding.Embedder
	if cfg.VectorStore != nil && cfg.VectorStore.IsAvailable() {
		if strings.TrimSpace(db.EmbeddingModelID) == "" {
			return nil, ErrEmbeddingModelRequired
		}
		if cfg.EmbeddingLoader == nil {
			return nil, errors.New("ontology table semantics: embedding model loader is required when vector store is enabled")
		}
		embedder, err = cfg.EmbeddingLoader.GetEmbeddingModel(modelCtx, strings.TrimSpace(db.EmbeddingModelID))
		if err != nil {
			return nil, fmt.Errorf("load embedding model %q: %w", db.EmbeddingModelID, err)
		}
	}

	tableConcurrency := cfg.TableConcurrency
	if tableConcurrency <= 0 || tableConcurrency > DefaultTableConcurrency {
		tableConcurrency = DefaultTableConcurrency
	}
	maxLLM := cfg.MaxLLMConcurrency
	if maxLLM <= 0 || maxLLM > DefaultMaxLLMConcurrency {
		maxLLM = DefaultMaxLLMConcurrency
	}
	jsonRetries := cfg.JSONRetries
	if jsonRetries <= 0 {
		jsonRetries = DefaultJSONParseRetries
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	// 建立全库列 ID 到表/列名及外键目标列的索引，辅助生成准确的外键提示与防误标。
	colDescByID := make(map[string]string)
	fkTargetColIDs := make(map[string]struct{})
	for _, tblIn := range tables {
		if tblIn.Table == nil {
			continue
		}
		for _, col := range tblIn.Columns {
			if col != nil && col.ID != "" {
				colDescByID[col.ID] = tblIn.Table.Name + "." + col.Name
			}
		}
		for _, fk := range tblIn.DeclaredFKs {
			if fk != nil && fk.TargetColumnID != "" {
				fkTargetColIDs[fk.TargetColumnID] = struct{}{}
			}
		}
	}

	llmSem := globalLLMSemaphore
	if maxLLM < DefaultMaxLLMConcurrency {
		llmSem = make(chan struct{}, maxLLM)
	}
	results := make([]TableSemanticResult, len(tables))
	var commitMu sync.Mutex
	var aggMu sync.Mutex
	batchRes := &BatchTableSemanticResult{}

	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(tableConcurrency)

	for idx, item := range tables {
		if item.Table == nil {
			continue
		}
		i := idx
		tblInput := item
		g.Go(func() error {
			res, embeddedCount, usedFast, tableErr := compileSingleTableSemantics(
				gCtx,
				db,
				tblInput,
				mode,
				llm,
				fastLLM,
				fastLoaded,
				embedder,
				llmSem,
				jsonRetries,
				nowFn,
				cfg.SemanticStore,
				cfg.VectorStore,
				&commitMu,
				colDescByID,
				fkTargetColIDs,
			)
			if tableErr != nil {
				return tableErr
			}

			results[i] = res
			aggMu.Lock()
			if res.Skipped {
				batchRes.SkippedCount++
			} else {
				batchRes.ProcessedCount++
				if res.UsedFallback {
					batchRes.FallbackCount++
				}
				if usedFast {
					batchRes.FastChatModelUsed = true
				}
				batchRes.TermsWritten += len(res.Terms)
				batchRes.AttributesWritten += len(res.ColumnAttributes)
				batchRes.EmbeddingsWritten += embeddedCount
			}
			aggMu.Unlock()
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return nil, err
	}

	filtered := make([]TableSemanticResult, 0, len(results))
	for _, r := range results {
		if r.TableID != "" || r.TableName != "" {
			filtered = append(filtered, r)
		}
	}
	batchRes.Tables = filtered
	return batchRes, nil
}

func compileSingleTableSemantics(
	ctx context.Context,
	db *types.OntologyDatabase,
	input TableInput,
	mode string,
	llm chat.Chat,
	fastLLM chat.Chat,
	fastLoaded bool,
	embedder embedding.Embedder,
	llmSem chan struct{},
	jsonRetries int,
	nowFn func() time.Time,
	store TableSemanticStore,
	vecStore vector.Store,
	commitMu *sync.Mutex,
	colDescByID map[string]string,
	fkTargetColIDs map[string]struct{},
) (TableSemanticResult, int, bool, error) {
	tbl := input.Table
	res := TableSemanticResult{
		TableID:   tbl.ID,
		TableName: tbl.Name,
	}

	if mode == types.OntologyCompileModeIncremental {
		hasTerm, err := store.HasNonFallbackTermForTable(ctx, db.TenantID, tbl.ID)
		if err != nil {
			return res, 0, false, fmt.Errorf("check existing terms for table %q: %w", tbl.Name, err)
		}
		if hasTerm {
			res.Skipped = true
			return res, 0, false, nil
		}
	} else {
		if err := store.ResetTableUncertifiedSemantics(ctx, db.TenantID, db.ID, tbl.ID); err != nil {
			return res, 0, false, fmt.Errorf("reset uncertified semantics for table %q: %w", tbl.Name, err)
		}
	}

	// 复制列切片避免并发写冲突
	cols := make([]*types.OntologyColumn, 0, len(input.Columns))
	colByName := make(map[string]*types.OntologyColumn, len(input.Columns))
	colByID := make(map[string]*types.OntologyColumn, len(input.Columns))
	for _, c := range input.Columns {
		if c == nil || strings.TrimSpace(c.Name) == "" {
			continue
		}
		cp := *c
		cols = append(cols, &cp)
		colByName[cp.Name] = &cp
		if cp.ID != "" {
			colByID[cp.ID] = &cp
		}
	}

	declaredPKs := make(map[string]struct{}, len(tbl.PK))
	for _, pk := range tbl.PK {
		if trimmed := strings.TrimSpace(pk); trimmed != "" {
			declaredPKs[trimmed] = struct{}{}
		}
	}
	declaredFKCols := make(map[string]struct{})
	declaredFKTargets := make(map[string]string)
	for _, fk := range input.DeclaredFKs {
		if fk == nil {
			continue
		}
		srcCol := colByID[fk.SourceColumnID]
		if srcCol == nil {
			continue
		}
		declaredFKCols[srcCol.Name] = struct{}{}
		declaredFKTargets[srcCol.Name] = colDescByID[fk.TargetColumnID]
	}

	// 1. 候选外键、疑似主键、桥表与无用列识别
	fkSuggestions, inferredPKs, isJunction, notUsefulSet := detectFKsAndTableGrain(
		ctx, llm, llmSem, jsonRetries, input.SchemaName, tbl, cols, declaredPKs, declaredFKCols, declaredFKTargets, fkTargetColIDs,
	)
	if notUsefulSet == nil {
		notUsefulSet = make(map[string]struct{})
	}
	if tbl.DescriptionCertified {
		isJunction = tbl.IsJunctionTable
	}
	for _, col := range cols {
		if !col.DescriptionCertified {
			continue
		}
		if col.IsNotUseful {
			notUsefulSet[col.Name] = struct{}{}
		} else {
			delete(notUsefulSet, col.Name)
		}
	}
	res.IsJunctionTable = isJunction
	res.InferredPKColumns = inferredPKs
	res.FKSuggestions = fkSuggestions
	res.NotUsefulColumns = sortedMapKeys(notUsefulSet)

	// 2. 为缺失业务描述（且非 certified、非 not_useful）的列批量补全一句话描述（优先使用 fastLLM）
	colDescCalled := fillMissingColumnDescriptionsViaLLM(ctx, fastLLM, llmSem, jsonRetries, tbl.Name, cols, notUsefulSet)
	usedFastModel := fastLoaded && colDescCalled

	// 3. 过滤外键列与无用列后，提炼业务概念 Term 与 ColumnAttributes（失败则生成 fallback 占位 Term）
	suggestedFKSet := make(map[string]struct{}, len(fkSuggestions))
	for _, s := range fkSuggestions {
		suggestedFKSet[s.ColumnName] = struct{}{}
	}
	termCandidates := make([]*types.OntologyColumn, 0, len(cols))
	for _, col := range cols {
		if _, isFK := declaredFKCols[col.Name]; isFK {
			continue
		}
		if _, isSugFK := suggestedFKSet[col.Name]; isSugFK {
			continue
		}
		if _, isBad := notUsefulSet[col.Name]; isBad {
			continue
		}
		termCandidates = append(termCandidates, col)
	}

	proposedTerms, attrDisplayByCol, usedFallback := extractTermsWithFallback(
		ctx, llm, llmSem, jsonRetries, tbl, termCandidates, nowFn(),
	)
	res.UsedFallback = usedFallback

	// 4. 串行持久化本表语义产物，确保同名 Term 冲突归并有序
	commitMu.Lock()
	if !tbl.DescriptionCertified {
		if err := store.SetTableJunctionFlag(ctx, db.TenantID, tbl.ID, isJunction); err != nil {
			commitMu.Unlock()
			return res, 0, usedFastModel, fmt.Errorf("persist junction flag for table %q: %w", tbl.Name, err)
		}
	}
	for _, col := range cols {
		if col.DescriptionCertified {
			continue
		}
		_, isBad := notUsefulSet[col.Name]
		if err := store.UpdateColumnSemantics(ctx, db.TenantID, col.ID, col.Description, isBad); err != nil {
			commitMu.Unlock()
			return res, 0, usedFastModel, fmt.Errorf("persist column semantics %q.%q: %w", tbl.Name, col.Name, err)
		}
	}

	persistedTerms := make([]*types.OntologyTerm, 0, len(proposedTerms))
	persistedAttrs := make([]*types.OntologyColumnAttribute, 0, len(termCandidates))
	for _, pt := range proposedTerms {
		termEntity := &types.OntologyTerm{
			ID:               uuid.NewString(),
			TenantID:         db.TenantID,
			DatabaseID:       db.ID,
			Name:             pt.Name,
			DisplayName:      pt.DisplayName,
			Description:      pt.Description,
			Synonyms:         types.OntologyStringList(pt.Synonyms),
			GenerationStatus: pt.GenerationStatus,
			CreatedAt:        nowFn().UTC(),
			UpdatedAt:        nowFn().UTC(),
		}
		savedTerm, err := store.UpsertTableTerm(ctx, tbl.ID, termEntity)
		if err != nil {
			commitMu.Unlock()
			return res, 0, usedFastModel, fmt.Errorf("persist term %q for table %q: %w", pt.Name, tbl.Name, err)
		}
		persistedTerms = append(persistedTerms, savedTerm)

		for _, colName := range pt.AssignedColumns {
			col := colByName[colName]
			if col == nil {
				continue
			}
			attrName := attrDisplayByCol[colName]
			if attrName == "" {
				attrName = ToHumanTermName(col.Name)
			}
			attr := &types.OntologyColumnAttribute{
				ID:          uuid.NewString(),
				TenantID:    db.TenantID,
				DatabaseID:  db.ID,
				TermID:      savedTerm.ID,
				ColumnID:    col.ID,
				Name:        attrName,
				Description: col.Description,
				CreatedAt:   nowFn().UTC(),
				UpdatedAt:   nowFn().UTC(),
			}
			if err := store.UpsertColumnAttribute(ctx, attr); err != nil {
				commitMu.Unlock()
				return res, 0, usedFastModel, fmt.Errorf("persist column attribute %q.%q: %w", tbl.Name, colName, err)
			}
			persistedAttrs = append(persistedAttrs, attr)
		}
	}
	commitMu.Unlock()

	res.Terms = persistedTerms
	res.ColumnAttributes = persistedAttrs

	// 5. 向量化业务概念 Term 写入 ont_embeddings（单表向量写入失败记日志不中断整库编译）
	embeddedCount := 0
	if embedder != nil && vecStore != nil && len(persistedTerms) > 0 {
		embeddedCount = embedTableTermsBestEffort(ctx, db, persistedTerms, embedder, vecStore)
	}

	return res, embeddedCount, usedFastModel, nil
}

func detectFKsAndTableGrain(
	ctx context.Context,
	llm chat.Chat,
	llmSem chan struct{},
	jsonRetries int,
	schemaName string,
	tbl *types.OntologyTable,
	cols []*types.OntologyColumn,
	declaredPKs map[string]struct{},
	declaredFKCols map[string]struct{},
	declaredFKTargets map[string]string,
	fkTargetColIDs map[string]struct{},
) ([]FKSuggestion, []string, bool, map[string]struct{}) {
	candidates := make([]*types.OntologyColumn, 0, len(cols))
	colByName := make(map[string]*types.OntologyColumn, len(cols))
	declaredKeys := make(map[string]struct{}, len(declaredPKs)+len(declaredFKCols))

	for k := range declaredPKs {
		declaredKeys[k] = struct{}{}
	}
	for k := range declaredFKCols {
		declaredKeys[k] = struct{}{}
	}

	for _, col := range cols {
		colByName[col.Name] = col
		if _, isTarget := fkTargetColIDs[col.ID]; isTarget {
			declaredKeys[col.Name] = struct{}{}
			continue
		}
		if _, isPK := declaredPKs[col.Name]; isPK {
			continue
		}
		if _, isFK := declaredFKCols[col.Name]; isFK {
			continue
		}
		candidates = append(candidates, col)
	}

	notUsefulSet := make(map[string]struct{})
	if len(candidates) == 0 && len(cols) <= 2 {
		return nil, nil, false, notUsefulSet
	}

	tableHeader := tbl.Name
	if strings.TrimSpace(schemaName) != "" {
		tableHeader = strings.TrimSpace(schemaName) + "." + tbl.Name
	}
	userPrompt := buildFKSuggesterUserPrompt(tableHeader, tbl.Description, cols, candidates, declaredPKs, declaredFKTargets)
	parsed, err := InvokeJSONWithRetry[llmFKAndPKPayload](
		ctx,
		llm,
		llmSem,
		[]chat.Message{
			{Role: "system", Content: fkSuggesterSystemPrompt},
			{Role: "user", Content: userPrompt},
		},
		jsonRetries,
	)
	if err != nil {
		logger.Warnf(ctx, "[OntologyTableSemantic] FK/grain extraction failed for table %s, continuing without it: %v", tbl.Name, err)
		return nil, nil, false, notUsefulSet
	}

	for _, rawName := range parsed.NotUsefulColumnNames {
		name := strings.TrimSpace(rawName)
		if colByName[name] == nil {
			continue
		}
		if _, protected := declaredKeys[name]; protected {
			continue
		}
		notUsefulSet[name] = struct{}{}
	}

	var inferredPKs []string
	inferredPKSet := make(map[string]struct{})
	for _, rawPK := range parsed.PKColumnNames {
		name := strings.TrimSpace(rawPK)
		col := colByName[name]
		if col == nil {
			continue
		}
		if _, bad := notUsefulSet[name]; bad {
			continue
		}
		if col.IsUnique != nil && !*col.IsUnique {
			continue
		}
		if _, seen := inferredPKSet[name]; !seen {
			inferredPKSet[name] = struct{}{}
			inferredPKs = append(inferredPKs, name)
		}
	}

	allowed := make(map[string]struct{}, len(candidates))
	for _, c := range candidates {
		if _, bad := notUsefulSet[c.Name]; !bad {
			allowed[c.Name] = struct{}{}
		}
	}

	var suggestions []FKSuggestion
	seenFK := make(map[string]struct{})
	for _, item := range parsed.FKSuggestions {
		name := strings.TrimSpace(item.ColumnName)
		if name == "" {
			continue
		}
		if _, ok := allowed[name]; !ok {
			continue
		}
		if _, dup := seenFK[name]; dup {
			continue
		}
		seenFK[name] = struct{}{}
		suggestions = append(suggestions, FKSuggestion{
			ColumnName: name,
			Rationale:  strings.TrimSpace(item.Rationale),
		})
	}

	// 兜底规则：非主键且样本非唯一的 UUID 列必然指向其他实体，补充为候选外键
	for _, c := range candidates {
		if _, dup := seenFK[c.Name]; dup {
			continue
		}
		if _, ok := allowed[c.Name]; !ok {
			continue
		}
		if _, isPK := inferredPKSet[c.Name]; isPK {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(c.DataType), "uuid") && c.IsUnique != nil && !*c.IsUnique {
			seenFK[c.Name] = struct{}{}
			suggestions = append(suggestions, FKSuggestion{
				ColumnName: c.Name,
				Rationale:  "uuid column that is not unique or a primary key likely references another entity",
			})
		}
	}

	return suggestions, inferredPKs, parsed.IsJunctionTable, notUsefulSet
}

func fillMissingColumnDescriptionsViaLLM(
	ctx context.Context,
	llm chat.Chat,
	llmSem chan struct{},
	jsonRetries int,
	tableName string,
	cols []*types.OntologyColumn,
	notUsefulSet map[string]struct{},
) bool {
	var undocumented []*types.OntologyColumn
	for _, col := range cols {
		if col == nil || col.DescriptionCertified {
			continue
		}
		if _, bad := notUsefulSet[col.Name]; bad {
			continue
		}
		if lacksColumnDescription(col) {
			undocumented = append(undocumented, col)
		}
	}
	if len(undocumented) == 0 {
		return false
	}

	called := false
	for start := 0; start < len(undocumented); start += DefaultColumnDescriptionBatchSize {
		end := start + DefaultColumnDescriptionBatchSize
		if end > len(undocumented) {
			end = len(undocumented)
		}
		batch := undocumented[start:end]
		requested := make([]string, 0, len(batch))
		colByName := make(map[string]*types.OntologyColumn, len(batch))
		for _, c := range batch {
			requested = append(requested, c.Name)
			colByName[c.Name] = c
		}

		called = true
		userPrompt := buildColumnDescriptionUserPrompt(tableName, batch)
		parsed, err := InvokeJSONWithRetry[llmColumnDescriptionsPayload](
			ctx,
			llm,
			llmSem,
			[]chat.Message{
				{Role: "system", Content: columnDescriptionSystemPrompt},
				{Role: "user", Content: userPrompt},
			},
			jsonRetries,
		)
		if err != nil {
			logger.Warnf(ctx, "[OntologyTableSemantic] column description batch failed for table %s, continuing: %v", tableName, err)
			continue
		}

		for _, item := range parsed.Descriptions {
			desc := strings.TrimSpace(item.Description)
			if desc == "" {
				continue
			}
			resolved := resolveRequestedColumnName(strings.TrimSpace(item.ColumnName), requested)
			if resolved == "" {
				continue
			}
			if col := colByName[resolved]; col != nil && !col.DescriptionCertified {
				col.Description = desc
			}
		}
	}
	return called
}

func resolveFastChatModel(
	ctx context.Context,
	loader ChatModelLoader,
	primaryModelID, fastModelID string,
	primaryLLM chat.Chat,
) (chat.Chat, bool) {
	fastID := strings.TrimSpace(fastModelID)
	if fastID == "" {
		return primaryLLM, false
	}
	if fastID == strings.TrimSpace(primaryModelID) && primaryLLM != nil {
		return primaryLLM, true
	}
	if loader == nil {
		return primaryLLM, false
	}
	loaded, err := loader.GetChatModel(ctx, fastID)
	if err != nil || loaded == nil {
		logger.Warnf(ctx, "[OntologyCompiler] load fast_chat_model_id %q failed, falling back to primary chat model: %v", fastID, err)
		return primaryLLM, false
	}
	return loaded, true
}

func resolveRequestedColumnName(raw string, requested []string) string {
	if raw == "" {
		return ""
	}
	for _, r := range requested {
		if r == raw {
			return r
		}
	}
	best := ""
	for _, r := range requested {
		if r != "" && strings.HasPrefix(raw, r) && len(r) > len(best) {
			best = r
		}
	}
	return best
}

type preparedTermProposal struct {
	Name             string
	DisplayName      string
	Description      string
	Synonyms         []string
	GenerationStatus string
	AssignedColumns  []string
}

func extractTermsWithFallback(
	ctx context.Context,
	llm chat.Chat,
	llmSem chan struct{},
	jsonRetries int,
	tbl *types.OntologyTable,
	candidates []*types.OntologyColumn,
	now time.Time,
) ([]preparedTermProposal, map[string]string, bool) {
	_ = now
	defaultName := ToHumanTermName(tbl.Name)
	if len(candidates) == 0 {
		return []preparedTermProposal{{
			Name:             defaultName,
			DisplayName:      defaultName,
			Description:      fmt.Sprintf("Business entity represented by table %s", tbl.Name),
			Synonyms:         []string{},
			GenerationStatus: types.OntologyTermStatusFallback,
		}}, map[string]string{}, true
	}

	userPrompt := buildTermExtractorUserPrompt(tbl.Name, tbl.Description, candidates)
	parsed, err := InvokeJSONWithRetry[llmTableTermsPayload](
		ctx,
		llm,
		llmSem,
		[]chat.Message{
			{Role: "system", Content: termExtractorSystemPrompt},
			{Role: "user", Content: userPrompt},
		},
		jsonRetries,
	)
	if err != nil {
		logger.Warnf(ctx, "[OntologyTableSemantic] term extraction failed for table %s, falling back to placeholder Term: %v", tbl.Name, err)
		return buildFallbackTermProposal(tbl, candidates)
	}

	candSet := make(map[string]*types.OntologyColumn, len(candidates))
	for _, c := range candidates {
		candSet[c.Name] = c
	}

	var out []preparedTermProposal
	seenTermName := make(map[string]struct{})
	assignedCols := make(map[string]struct{})
	attrDisplayByCol := make(map[string]string, len(candidates))

	for _, rawTerm := range parsed.Terms {
		termName := normalizeTermLabel(rawTerm.Name, defaultName)
		if _, exists := seenTermName[termName]; exists {
			continue
		}
		seenTermName[termName] = struct{}{}

		displayName := normalizeTermLabel(rawTerm.DisplayName, termName)
		var termCols []string
		for _, attr := range rawTerm.Attributes {
			colName := strings.TrimSpace(attr.SourceColumn)
			if colName == "" || candSet[colName] == nil {
				continue
			}
			if _, taken := assignedCols[colName]; taken {
				continue
			}
			assignedCols[colName] = struct{}{}
			termCols = append(termCols, colName)
			attrDisplayByCol[colName] = normalizeTermLabel(attr.DisplayName, ToHumanTermName(colName))
		}

		syns := make([]string, 0, len(rawTerm.Synonyms))
		seenSyn := make(map[string]struct{})
		for _, s := range rawTerm.Synonyms {
			st := strings.TrimSpace(s)
			if st == "" {
				continue
			}
			key := strings.ToLower(st)
			if _, ok := seenSyn[key]; ok || strings.EqualFold(st, termName) {
				continue
			}
			seenSyn[key] = struct{}{}
			syns = append(syns, st)
		}

		desc := strings.TrimSpace(rawTerm.Description)
		if desc == "" {
			desc = fmt.Sprintf("Business entity represented by table %s", tbl.Name)
		}

		out = append(out, preparedTermProposal{
			Name:             termName,
			DisplayName:      displayName,
			Description:      desc,
			Synonyms:         syns,
			GenerationStatus: types.OntologyTermStatusGenerated,
			AssignedColumns:  termCols,
		})
	}

	if len(out) == 0 {
		logger.Warnf(ctx, "[OntologyTableSemantic] no valid Term survived validation for table %s, falling back to placeholder Term", tbl.Name)
		return buildFallbackTermProposal(tbl, candidates)
	}

	// 未被模型分配到的候选列归入主 Term，确保检索覆盖完整
	for _, c := range candidates {
		if _, taken := assignedCols[c.Name]; !taken {
			assignedCols[c.Name] = struct{}{}
			out[0].AssignedColumns = append(out[0].AssignedColumns, c.Name)
			attrDisplayByCol[c.Name] = ToHumanTermName(c.Name)
		}
	}
	return out, attrDisplayByCol, false
}

func buildFallbackTermProposal(tbl *types.OntologyTable, candidates []*types.OntologyColumn) ([]preparedTermProposal, map[string]string, bool) {
	name := ToHumanTermName(tbl.Name)
	cols := make([]string, 0, len(candidates))
	attrDisplayByCol := make(map[string]string, len(candidates))
	for _, c := range candidates {
		cols = append(cols, c.Name)
		attrDisplayByCol[c.Name] = ToHumanTermName(c.Name)
	}
	desc := strings.TrimSpace(tbl.Description)
	if desc == "" {
		desc = fmt.Sprintf("Business entity represented by table %s", tbl.Name)
	}
	return []preparedTermProposal{{
		Name:             name,
		DisplayName:      name,
		Description:      desc,
		Synonyms:         []string{},
		GenerationStatus: types.OntologyTermStatusFallback,
		AssignedColumns:  cols,
	}}, attrDisplayByCol, true
}

func normalizeTermLabel(raw, fallback string) string {
	cleaned := strings.TrimSpace(norm.NFC.String(raw))
	if cleaned == "" {
		return fallback
	}
	lower := strings.ToLower(cleaned)
	if lower == "unnamed" || lower == "unknown" || lower == "none" || lower == "null" {
		return fallback
	}
	return ToHumanTermName(cleaned)
}

func lacksColumnDescription(col *types.OntologyColumn) bool {
	if col == nil {
		return false
	}
	desc := strings.TrimSpace(col.Description)
	return desc == "" || strings.EqualFold(desc, strings.TrimSpace(col.Name))
}

func embedTableTermsBestEffort(
	ctx context.Context,
	db *types.OntologyDatabase,
	terms []*types.OntologyTerm,
	embedder embedding.Embedder,
	vecStore vector.Store,
) int {
	texts := make([]string, len(terms))
	for i, term := range terms {
		texts[i] = FormatTermEmbeddingText(term)
	}
	vectors, err := embedder.BatchEmbed(ctx, texts)
	if err != nil {
		logger.Warnf(ctx, "[OntologyTableSemantic] batch embed terms failed for database %s: %v", db.ID, err)
		return 0
	}
	if len(vectors) != len(terms) {
		logger.Warnf(ctx, "[OntologyTableSemantic] batch embed terms count mismatch (%d != %d)", len(vectors), len(terms))
		return 0
	}
	records := make([]vector.Record, 0, len(terms))
	for i, term := range terms {
		if len(vectors[i]) == 0 {
			continue
		}
		records = append(records, vector.Record{
			TenantID:   db.TenantID,
			DatabaseID: db.ID,
			ObjectType: types.OntologyObjectTypeTerm,
			ObjectID:   term.ID,
			Content:    texts[i],
			Embedding:  vectors[i],
		})
	}
	if len(records) == 0 {
		return 0
	}
	if err := vecStore.UpsertBatch(ctx, records); err != nil {
		logger.Warnf(ctx, "[OntologyTableSemantic] upsert term embeddings failed for database %s: %v", db.ID, err)
		return 0
	}
	return len(records)
}

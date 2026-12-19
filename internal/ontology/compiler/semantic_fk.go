package compiler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"
)

const (
	// DefaultFKCandidateSearchTopK 是为 LLM 候选外键召回目标列时向量检索的 Top-K 上限。
	DefaultFKCandidateSearchTopK = 15
	// DefaultColumnAttributeDescBatchSize 是列属性一句话描述批生成的每批条数上限。
	DefaultColumnAttributeDescBatchSize = 15
	defaultFKFallbackShortlistLimit     = 12
)

// SemanticFKInput 封装 Stage 3 跨表语义外键解析与实数验证所需的完整目录与候选信息。
type SemanticFKInput struct {
	Mode                string
	Schemas             []*types.OntologySchema
	Tables              []*types.OntologyTable
	Columns             []*types.OntologyColumn
	DeclaredFKs         []*types.OntologyForeignKey
	ExistingSemanticFKs []*types.OntologySemanticFK
	TableSemantics      []TableSemanticResult
	ColumnAttributes    []*types.OntologyColumnAttribute
	TableFamilyIndex    map[string]string
}

// SemanticFKConfig 定义 Stage 3 语义外键解析的外部连接器、向量检索与 LLM 依赖。
type SemanticFKConfig struct {
	VectorStore       vector.Store
	ChatLoader        ChatModelLoader
	EmbeddingLoader   EmbeddingModelLoader
	RerankLoader      RerankModelLoader
	RerankTimeout     time.Duration
	MaxLLMConcurrency int
	JSONRetries       int
	SearchTopK        int
	Now               func() time.Time
}

// SemanticFKResult 汇总声明外键直通、实数确认的推断外键与默认 Join 选择统计。
type SemanticFKResult struct {
	SemanticFKs            []*types.OntologySemanticFK
	DeclaredCount          int
	InferredCount          int
	PreservedInferredCount int
	DefaultJoinCount       int
	RejectedDisjoint       int
	RejectedJoinCheck      int
	RerankApplied          bool
}

// AttributeEnrichInput 封装 Stage 3 列属性一句话描述生成与向量化所需的全库上下文。
type AttributeEnrichInput struct {
	Mode              string
	Schemas           []*types.OntologySchema
	Tables            []*types.OntologyTable
	Columns           []*types.OntologyColumn
	Terms             []*types.OntologyTerm
	ColumnAttributes  []*types.OntologyColumnAttribute
	SQLAttributes     []*types.OntologySQLAttribute
	SemanticFKs       []*types.OntologySemanticFK
	SiblingTableNames map[string][]string
}

// AttributeEnrichConfig 定义列属性描述生成与向量化所需的仓储和模型依赖。
type AttributeEnrichConfig struct {
	SemanticRepo      interfaces.OntologySemanticRepository
	VectorStore       vector.Store
	ChatLoader        ChatModelLoader
	EmbeddingLoader   EmbeddingModelLoader
	MaxLLMConcurrency int
	JSONRetries       int
	EmbedBatchSize    int
}

// AttributeEnrichResult 汇总列属性描述补全及语义向量入库统计。
type AttributeEnrichResult struct {
	DescriptionsUpdated    int
	TermEmbeddings         int
	AttributeEmbeddings    int
	SQLAttributeEmbeddings int
	FastChatModelUsed      bool
}

type llmSemanticFKTargetPayload struct {
	TargetColumnID *string `json:"target_column_id"`
	Rationale      string  `json:"rationale"`
}

type llmDefaultJoinPayload struct {
	DefaultFKID string `json:"default_fk_id"`
	Rationale   string `json:"rationale"`
}

type llmColumnAttrDescPayload struct {
	Descriptions []struct {
		AttributeID string `json:"attribute_id"`
		Description string `json:"description"`
	} `json:"descriptions"`
}

// HasDistinctValueOverlap 检查源列与目标列的 distinct_values 采样数组是否存在交集。
// 返回 overlap（是否存在已知交集）与 decisiveDisjoint（两侧均有效采样且交集为空，可安全快速剪枝）。
func HasDistinctValueOverlap(srcRaw, tgtRaw types.JSON) (overlap bool, decisiveDisjoint bool) {
	srcSet, okSrc := parseDistinctValueSet(srcRaw)
	tgtSet, okTgt := parseDistinctValueSet(tgtRaw)
	if !okSrc || !okTgt || len(srcSet) == 0 || len(tgtSet) == 0 {
		return false, false
	}
	for k := range srcSet {
		if _, exists := tgtSet[k]; exists {
			return true, false
		}
	}
	return false, true
}

func parseDistinctValueSet(raw types.JSON) (map[string]struct{}, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "[]" {
		return nil, false
	}
	var vals []any
	if err := json.Unmarshal(raw, &vals); err != nil || len(vals) == 0 {
		return nil, false
	}
	set := make(map[string]struct{}, len(vals))
	for _, v := range vals {
		normVal := normalizeDistinctToken(v)
		if normVal != "" {
			set[normVal] = struct{}{}
		}
	}
	if len(set) == 0 {
		return nil, false
	}
	return set, true
}

func normalizeDistinctToken(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		trimmed := strings.TrimSpace(x)
		if strings.Contains(trimmed, ".") {
			if f, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f == math.Trunc(f) {
				return strconv.FormatInt(int64(f), 10)
			}
		}
		return trimmed
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) && x == math.Trunc(x) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case float32:
		f := float64(x)
		if !math.IsNaN(f) && !math.IsInf(f, 0) && f == math.Trunc(f) {
			return strconv.FormatInt(int64(f), 10)
		}
		return strconv.FormatFloat(f, 'g', -1, 32)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case bool:
		return strconv.FormatBool(x)
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

// ResolveSemanticFKs 执行 Stage 3 跨表语义外键解析与实数验证：
// 1) 声明外键直接标记 source_type='declared', is_data_backed=true；
// 2) Stage 2 产出的候选外键通过向量检索（或降级短表）+ LLM 选择 + distinct_values 交集初筛 + Connector.VerifyJoin 真实库实数验证；
// 3) 同一无序表对多条外键边选出唯一默认 Join（is_default_join=true）。
func ResolveSemanticFKs(
	ctx context.Context,
	conn connector.Connector,
	db *types.OntologyDatabase,
	input SemanticFKInput,
	cfg SemanticFKConfig,
) (*SemanticFKResult, error) {
	if db == nil || db.TenantID == 0 || strings.TrimSpace(db.ID) == "" {
		return nil, errors.New("ontology semantic fk: valid database with tenant_id and id is required")
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn().UTC()

	schemaByID := make(map[string]*types.OntologySchema, len(input.Schemas))
	for _, s := range input.Schemas {
		if s != nil {
			schemaByID[s.ID] = s
		}
	}
	tableByID := make(map[string]*types.OntologyTable, len(input.Tables))
	pkSetByTable := make(map[string]map[string]struct{}, len(input.Tables))
	for _, tbl := range input.Tables {
		if tbl == nil {
			continue
		}
		tableByID[tbl.ID] = tbl
		pks := make(map[string]struct{}, len(tbl.PK))
		for _, pk := range tbl.PK {
			pks[strings.ToLower(strings.TrimSpace(pk))] = struct{}{}
		}
		pkSetByTable[tbl.ID] = pks
	}
	colByID := make(map[string]*types.OntologyColumn, len(input.Columns))
	colsByTable := make(map[string]map[string]*types.OntologyColumn)
	for _, col := range input.Columns {
		if col == nil {
			continue
		}
		colByID[col.ID] = col
		if colsByTable[col.TableID] == nil {
			colsByTable[col.TableID] = map[string]*types.OntologyColumn{}
		}
		colsByTable[col.TableID][strings.ToLower(strings.TrimSpace(col.Name))] = col
	}

	attrByID := make(map[string]*types.OntologyColumnAttribute, len(input.ColumnAttributes))
	for _, attr := range input.ColumnAttributes {
		if attr != nil {
			attrByID[attr.ID] = attr
		}
	}

	res := &SemanticFKResult{
		SemanticFKs: []*types.OntologySemanticFK{},
	}
	seenEdges := make(map[string]*types.OntologySemanticFK)
	declaredSourceCols := make(map[string]struct{})
	rejectedPairs := make(map[string]struct{})

	// Step 0: 全量读取既有语义外键，收集人工拒绝列对（双向）并保留 manual / certified 活跃边。
	for _, fk := range input.ExistingSemanticFKs {
		if fk == nil {
			continue
		}
		srcCol := colByID[fk.SourceColumnID]
		tgtCol := colByID[fk.TargetColumnID]
		if fk.IsRejected {
			if srcCol != nil && tgtCol != nil && srcCol.ID != tgtCol.ID {
				rejectedPairs[undirectedColPairKey(srcCol.ID, tgtCol.ID)] = struct{}{}
			} else if strings.TrimSpace(fk.SourceColumnID) != "" && strings.TrimSpace(fk.TargetColumnID) != "" {
				rejectedPairs[undirectedColPairKey(fk.SourceColumnID, fk.TargetColumnID)] = struct{}{}
			}
			continue
		}
		if fk.SourceType != types.OntologyFKSourceManual && !fk.Certified {
			continue
		}
		if srcCol == nil || tgtCol == nil || srcCol.ID == tgtCol.ID || srcCol.TableID == tgtCol.TableID {
			continue
		}
		edgeKey := srcCol.ID + "->" + tgtCol.ID
		if _, exists := seenEdges[edgeKey]; exists {
			continue
		}
		cp := *fk
		if strings.TrimSpace(cp.ID) == "" {
			cp.ID = uuid.NewString()
		}
		cp.TenantID = db.TenantID
		cp.DatabaseID = db.ID
		if cp.CreatedAt.IsZero() {
			cp.CreatedAt = now
		}
		cp.UpdatedAt = now
		seenEdges[edgeKey] = &cp
		res.SemanticFKs = append(res.SemanticFKs, &cp)
		switch cp.SourceType {
		case types.OntologyFKSourceDeclared:
			res.DeclaredCount++
		case types.OntologyFKSourceInferred:
			res.InferredCount++
		}
	}

	// Step 1: 物理声明外键直通（跳过已被人工拒绝的列对）
	for _, fk := range input.DeclaredFKs {
		if fk == nil {
			continue
		}
		srcCol := colByID[fk.SourceColumnID]
		tgtCol := colByID[fk.TargetColumnID]
		if srcCol == nil || tgtCol == nil || srcCol.ID == tgtCol.ID || tgtCol.IsNotUseful {
			continue
		}
		if _, rejected := rejectedPairs[undirectedColPairKey(srcCol.ID, tgtCol.ID)]; rejected {
			continue
		}
		declaredSourceCols[srcCol.ID] = struct{}{}
		edgeKey := srcCol.ID + "->" + tgtCol.ID
		if _, exists := seenEdges[edgeKey]; exists {
			continue
		}
		sfk := &types.OntologySemanticFK{
			ID:             uuid.NewString(),
			TenantID:       db.TenantID,
			DatabaseID:     db.ID,
			SourceColumnID: srcCol.ID,
			TargetColumnID: tgtCol.ID,
			SourceType:     types.OntologyFKSourceDeclared,
			IsDataBacked:   true,
			IsDefaultJoin:  false,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		seenEdges[edgeKey] = sfk
		res.SemanticFKs = append(res.SemanticFKs, sfk)
		res.DeclaredCount++
	}

	// 收集本轮 Stage 2 增量编译时被跳过的表 ID，以便在 Stage 3 保留其既有的有效推断语义外键。
	compileMode := strings.ToLower(strings.TrimSpace(input.Mode))
	if compileMode == "" {
		compileMode = types.OntologyCompileModeIncremental
	}
	skippedTableIDs := make(map[string]struct{})
	for _, tblRes := range input.TableSemantics {
		if tblRes.Skipped && strings.TrimSpace(tblRes.TableID) != "" {
			skippedTableIDs[tblRes.TableID] = struct{}{}
		}
	}

	// Step 1.5: 增量模式下保留被跳过表的既有推断外键（排除已删除表/列、无用列、已认证/已拒绝、已升级为声明外键或跨族违规边）
	preservedDefaults := make(map[string]bool)
	if compileMode != types.OntologyCompileModeFull && len(skippedTableIDs) > 0 && len(input.ExistingSemanticFKs) > 0 {
		for _, fk := range input.ExistingSemanticFKs {
			if fk == nil || fk.IsRejected || fk.Certified || fk.SourceType != types.OntologyFKSourceInferred {
				continue
			}
			srcCol := colByID[fk.SourceColumnID]
			tgtCol := colByID[fk.TargetColumnID]
			if srcCol == nil || tgtCol == nil || srcCol.ID == tgtCol.ID || srcCol.TableID == tgtCol.TableID {
				continue
			}
			if _, rejected := rejectedPairs[undirectedColPairKey(srcCol.ID, tgtCol.ID)]; rejected {
				continue
			}
			if srcCol.IsNotUseful || tgtCol.IsNotUseful {
				continue
			}
			if _, isSkipped := skippedTableIDs[srcCol.TableID]; !isSkipped {
				continue
			}
			if IsCrossFamilyForbidden(srcCol.TableID, tgtCol.TableID, input.TableFamilyIndex) {
				continue
			}
			if _, hasDeclared := declaredSourceCols[srcCol.ID]; hasDeclared {
				continue
			}
			edgeKey := srcCol.ID + "->" + tgtCol.ID
			if _, exists := seenEdges[edgeKey]; exists {
				continue
			}
			cp := *fk
			if strings.TrimSpace(cp.ID) == "" {
				cp.ID = uuid.NewString()
			}
			cp.TenantID = db.TenantID
			cp.DatabaseID = db.ID
			if cp.CreatedAt.IsZero() {
				cp.CreatedAt = now
			}
			cp.UpdatedAt = now
			seenEdges[edgeKey] = &cp
			preservedDefaults[cp.ID] = fk.IsDefaultJoin
			res.SemanticFKs = append(res.SemanticFKs, &cp)
			res.InferredCount++
			res.PreservedInferredCount++
		}
	}

	// 收集 Stage 2 产出的待验证候选外键
	type fkCandidateJob struct {
		srcTable  *types.OntologyTable
		srcSchema string
		srcCol    *types.OntologyColumn
		rationale string
	}
	var jobs []fkCandidateJob
	seenSuggestionCols := make(map[string]struct{})
	for _, tblRes := range input.TableSemantics {
		if len(tblRes.FKSuggestions) == 0 {
			continue
		}
		srcTbl := tableByID[tblRes.TableID]
		if srcTbl == nil {
			continue
		}
		srcSchemaName := ""
		if s := schemaByID[srcTbl.SchemaID]; s != nil {
			srcSchemaName = s.Name
		}
		tblCols := colsByTable[srcTbl.ID]
		for _, sug := range tblRes.FKSuggestions {
			srcCol := tblCols[strings.ToLower(strings.TrimSpace(sug.ColumnName))]
			if srcCol == nil || srcCol.IsNotUseful {
				continue
			}
			if _, hasDeclared := declaredSourceCols[srcCol.ID]; hasDeclared {
				continue
			}
			if _, dup := seenSuggestionCols[srcCol.ID]; dup {
				continue
			}
			seenSuggestionCols[srcCol.ID] = struct{}{}
			jobs = append(jobs, fkCandidateJob{
				srcTable:  srcTbl,
				srcSchema: srcSchemaName,
				srcCol:    srcCol,
				rationale: sug.Rationale,
			})
		}
	}

	llmSem, maxLLM := effectiveLLMSemaphore(cfg.MaxLLMConcurrency)
	jsonRetries := cfg.JSONRetries
	if jsonRetries <= 0 {
		jsonRetries = DefaultJSONParseRetries
	}
	searchTopK := cfg.SearchTopK
	if searchTopK <= 0 {
		searchTopK = DefaultFKCandidateSearchTopK
	}

	modelCtx := ensureTenantContext(ctx, db.TenantID)
	var llm chat.Chat
	if (len(jobs) > 0 || len(res.SemanticFKs) > 1) && cfg.ChatLoader != nil && strings.TrimSpace(db.ChatModelID) != "" {
		loadedChat, err := cfg.ChatLoader.GetChatModel(modelCtx, strings.TrimSpace(db.ChatModelID))
		if err != nil {
			logger.Warnf(ctx, "[OntologySemanticFK] load chat model %q failed: %v", db.ChatModelID, err)
		} else {
			llm = loadedChat
		}
	}

	var embedder embedding.Embedder
	vecEnabled := cfg.VectorStore != nil && cfg.VectorStore.IsAvailable()
	if vecEnabled && len(jobs) > 0 && cfg.EmbeddingLoader != nil && strings.TrimSpace(db.EmbeddingModelID) != "" {
		loadedEmb, err := cfg.EmbeddingLoader.GetEmbeddingModel(modelCtx, strings.TrimSpace(db.EmbeddingModelID))
		if err != nil {
			logger.Warnf(ctx, "[OntologySemanticFK] load embedding model %q failed: %v", db.EmbeddingModelID, err)
		} else {
			embedder = loadedEmb
		}
	}

	var reranker rerank.Reranker
	rerankTimeout := cfg.RerankTimeout
	if rerankTimeout <= 0 {
		rerankTimeout = DefaultRerankTimeout
	}
	if len(jobs) > 0 && cfg.RerankLoader != nil && strings.TrimSpace(db.RerankModelID) != "" {
		loadedRerank, err := cfg.RerankLoader.GetRerankModel(modelCtx, strings.TrimSpace(db.RerankModelID))
		if err != nil {
			logger.Warnf(ctx, "[OntologySemanticFK] load rerank model %q failed, degrading to vector order: %v", db.RerankModelID, err)
		} else {
			reranker = loadedRerank
		}
	}

	// Step 2: 并发解析 LLM 候选外键并强制真实库 VerifyJoin 实数验证
	if len(jobs) > 0 && llm != nil && conn != nil {
		// 预先批量计算候选源列查询向量，减少 Embedder 调用次数
		jobQueryTexts := make([]string, len(jobs))
		jobQueryVectors := make([][]float32, len(jobs))
		for i, job := range jobs {
			jobQueryTexts[i] = buildFKQueryEmbeddingText(job.srcSchema, job.srcTable, job.srcCol, job.rationale)
		}
		if embedder != nil {
			vecs, embErr := embedder.BatchEmbed(modelCtx, jobQueryTexts)
			if embErr != nil {
				logger.Warnf(ctx, "[OntologySemanticFK] batch embed fk queries failed: %v", embErr)
			} else if len(vecs) == len(jobs) {
				jobQueryVectors = vecs
			}
		}

		var mu sync.Mutex
		g, gCtx := errgroup.WithContext(ctx)
		g.SetLimit(maxLLM)

		for idx := range jobs {
			i := idx
			job := jobs[i]
			qText := jobQueryTexts[i]
			qVec := jobQueryVectors[i]
			g.Go(func() error {
				fetchK := searchTopK
				if reranker != nil {
					fetchK = searchTopK * 2
				}
				candidates := retrieveFKTargetCandidates(
					gCtx,
					db,
					job.srcTable,
					job.srcCol,
					qVec,
					fetchK,
					reranker == nil,
					cfg.VectorStore,
					schemaByID,
					tableByID,
					colByID,
					attrByID,
					pkSetByTable,
					input.TableFamilyIndex,
					rejectedPairs,
				)
				if len(candidates) == 0 {
					return nil
				}
				if reranker != nil {
					var applied bool
					candidates, applied = rerankFKTargetCandidates(gCtx, reranker, rerankTimeout, qText, candidates)
					candidates = limitFKTargetCandidates(candidates, searchTopK)
					if applied {
						mu.Lock()
						res.RerankApplied = true
						mu.Unlock()
					}
				}

				promptItems := make([]semanticFKCandidatePromptItem, 0, len(candidates))
				candidateByID := make(map[string]fkTargetCandidate, len(candidates))
				for _, c := range candidates {
					candidateByID[c.col.ID] = c
					promptItems = append(promptItems, semanticFKCandidatePromptItem{
						ColumnID:   c.col.ID,
						SchemaName: c.schemaName,
						TableName:  c.table.Name,
						ColumnName: c.col.Name,
						DataType:   c.col.DataType,
						IsPK:       c.isPK,
						IsUnique:   c.col.IsUnique,
						Desc:       c.col.Description,
						Samples:    formatPromptSamples(c.col.SampleValues),
						Score:      c.score,
					})
				}

				msgs := []chat.Message{
					{Role: "system", Content: semanticFKTargetSystemPrompt},
					{Role: "user", Content: buildSemanticFKTargetUserPrompt(
						job.srcSchema,
						job.srcTable.Name,
						job.srcTable.Description,
						job.srcCol,
						job.rationale,
						promptItems,
					)},
				}
				picked, llmErr := InvokeJSONWithRetry[llmSemanticFKTargetPayload](gCtx, llm, llmSem, msgs, jsonRetries)
				if llmErr != nil {
					logger.Warnf(ctx, "[OntologySemanticFK] LLM target selection failed for %s.%s: %v",
						job.srcTable.Name, job.srcCol.Name, llmErr)
					return nil
				}
				if picked == nil || picked.TargetColumnID == nil || strings.TrimSpace(*picked.TargetColumnID) == "" {
					return nil
				}

				targetColID := strings.TrimSpace(*picked.TargetColumnID)
				chosen, ok := candidateByID[targetColID]
				if !ok || chosen.col == nil || chosen.table == nil {
					return nil
				}
				// 防守式复检跨表/同族、无用列及人工拒绝列对约束
				if chosen.col.IsNotUseful || chosen.table.ID == job.srcTable.ID ||
					IsCrossFamilyForbidden(job.srcTable.ID, chosen.table.ID, input.TableFamilyIndex) {
					return nil
				}
				if _, rejected := rejectedPairs[undirectedColPairKey(job.srcCol.ID, chosen.col.ID)]; rejected {
					return nil
				}

				// distinct_values 交集初筛：若双方有效采样均非空且交集为空，快速拒绝
				if _, disjoint := HasDistinctValueOverlap(job.srcCol.DistinctValues, chosen.col.DistinctValues); disjoint {
					mu.Lock()
					res.RejectedDisjoint++
					mu.Unlock()
					return nil
				}

				// 强制在真实业务库执行 VerifyJoin 实数验证（JOIN ... LIMIT 1，含文本强转重试）
				matched, verifyErr := conn.VerifyJoin(
					gCtx,
					job.srcSchema,
					job.srcTable.Name,
					job.srcCol.Name,
					chosen.schemaName,
					chosen.table.Name,
					chosen.col.Name,
				)
				if verifyErr != nil || !matched {
					if verifyErr != nil {
						logger.Warnf(ctx, "[OntologySemanticFK] VerifyJoin %s.%s -> %s.%s failed: %v",
							job.srcTable.Name, job.srcCol.Name, chosen.table.Name, chosen.col.Name, verifyErr)
					}
					mu.Lock()
					res.RejectedJoinCheck++
					mu.Unlock()
					return nil
				}

				edgeKey := job.srcCol.ID + "->" + chosen.col.ID
				mu.Lock()
				if _, exists := seenEdges[edgeKey]; !exists {
					sfk := &types.OntologySemanticFK{
						ID:             uuid.NewString(),
						TenantID:       db.TenantID,
						DatabaseID:     db.ID,
						SourceColumnID: job.srcCol.ID,
						TargetColumnID: chosen.col.ID,
						SourceType:     types.OntologyFKSourceInferred,
						IsDataBacked:   true,
						IsDefaultJoin:  false,
						CreatedAt:      now,
						UpdatedAt:      now,
					}
					seenEdges[edgeKey] = sfk
					res.SemanticFKs = append(res.SemanticFKs, sfk)
					res.InferredCount++
				}
				mu.Unlock()
				return nil
			})
		}
		if err := g.Wait(); err != nil {
			return nil, err
		}
	}

	sort.Slice(res.SemanticFKs, func(i, j int) bool {
		if res.SemanticFKs[i].SourceColumnID != res.SemanticFKs[j].SourceColumnID {
			return res.SemanticFKs[i].SourceColumnID < res.SemanticFKs[j].SourceColumnID
		}
		return res.SemanticFKs[i].TargetColumnID < res.SemanticFKs[j].TargetColumnID
	})

	// Step 3: 对每个无序表对选出唯一默认 Join（is_default_join = true）
	selectDefaultJoinsWithPreserved(ctx, llm, llmSem, res.SemanticFKs, colByID, tableByID, schemaByID, jsonRetries, preservedDefaults)
	for _, sfk := range res.SemanticFKs {
		if sfk != nil && sfk.IsDefaultJoin {
			res.DefaultJoinCount++
		}
	}

	return res, nil
}

type fkTargetCandidate struct {
	col        *types.OntologyColumn
	table      *types.OntologyTable
	schemaName string
	isPK       bool
	score      float64
}

func retrieveFKTargetCandidates(
	ctx context.Context,
	db *types.OntologyDatabase,
	srcTable *types.OntologyTable,
	srcCol *types.OntologyColumn,
	queryVec []float32,
	topK int,
	applyCap bool,
	vecStore vector.Store,
	schemaByID map[string]*types.OntologySchema,
	tableByID map[string]*types.OntologyTable,
	colByID map[string]*types.OntologyColumn,
	attrByID map[string]*types.OntologyColumnAttribute,
	pkSetByTable map[string]map[string]struct{},
	familyIndex map[string]string,
	rejectedPairs map[string]struct{},
) []fkTargetCandidate {
	candidatesByColID := make(map[string]fkTargetCandidate)

	tryAccept := func(col *types.OntologyColumn, score float64) {
		if col == nil || col.IsNotUseful || col.TableID == srcTable.ID {
			return
		}
		if _, rejected := rejectedPairs[undirectedColPairKey(srcCol.ID, col.ID)]; rejected {
			return
		}
		if IsCrossFamilyForbidden(srcTable.ID, col.TableID, familyIndex) {
			return
		}
		tbl := tableByID[col.TableID]
		if tbl == nil {
			return
		}
		schemaName := ""
		if s := schemaByID[tbl.SchemaID]; s != nil {
			schemaName = s.Name
		}
		_, isPK := pkSetByTable[tbl.ID][strings.ToLower(strings.TrimSpace(col.Name))]
		if prev, exists := candidatesByColID[col.ID]; !exists || score > prev.score {
			candidatesByColID[col.ID] = fkTargetCandidate{
				col:        col,
				table:      tbl,
				schemaName: schemaName,
				isPK:       isPK,
				score:      score,
			}
		}
	}

	if vecStore != nil && vecStore.IsAvailable() && len(queryVec) > 0 {
		hits, err := vecStore.Search(ctx, queryVec, vector.SearchFilter{
			TenantID:   db.TenantID,
			DatabaseID: db.ID,
			ObjectTypes: []string{
				types.OntologyObjectTypeColumnAttribute,
				types.OntologyObjectTypeColumn,
			},
		}, topK)
		if err != nil {
			logger.Warnf(ctx, "[OntologySemanticFK] vector candidate search failed for %s.%s: %v",
				srcTable.Name, srcCol.Name, err)
		} else {
			for _, hit := range hits {
				var targetCol *types.OntologyColumn
				switch hit.ObjectType {
				case types.OntologyObjectTypeColumnAttribute:
					if attr := attrByID[hit.ObjectID]; attr != nil {
						targetCol = colByID[attr.ColumnID]
					}
				case types.OntologyObjectTypeColumn:
					targetCol = colByID[hit.ObjectID]
				}
				tryAccept(targetCol, hit.Score)
			}
		}
	}

	// 若向量召回为空或未启用向量库，按 PK / unique / 列名相似度 / distinct_values 重合度构建确定性候选短表。
	if len(candidatesByColID) == 0 {
		srcTokens := identifierTokenSet(srcCol.Name)
		for _, col := range colByID {
			if col == nil || col.IsNotUseful || col.TableID == srcTable.ID {
				continue
			}
			if _, rejected := rejectedPairs[undirectedColPairKey(srcCol.ID, col.ID)]; rejected {
				continue
			}
			if IsCrossFamilyForbidden(srcTable.ID, col.TableID, familyIndex) {
				continue
			}
			tbl := tableByID[col.TableID]
			if tbl == nil {
				continue
			}
			_, isPK := pkSetByTable[tbl.ID][strings.ToLower(strings.TrimSpace(col.Name))]
			isUnique := col.IsUnique != nil && *col.IsUnique
			score := lexicalFKAffinity(srcTokens, tbl.Name, col.Name, isPK, isUnique)
			if overlap, disjoint := HasDistinctValueOverlap(srcCol.DistinctValues, col.DistinctValues); disjoint {
				continue
			} else if overlap {
				score += 0.35
			}
			if score > 0.1 || isPK {
				tryAccept(col, score)
			}
		}
	}

	out := make([]fkTargetCandidate, 0, len(candidatesByColID))
	for _, c := range candidatesByColID {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		if out[i].isPK != out[j].isPK {
			return out[i].isPK
		}
		if out[i].table.Name != out[j].table.Name {
			return out[i].table.Name < out[j].table.Name
		}
		return out[i].col.Name < out[j].col.Name
	})
	if applyCap {
		return limitFKTargetCandidates(out, topK)
	}
	if topK > 0 && len(out) > topK {
		out = out[:topK]
	}
	return out
}

func limitFKTargetCandidates(candidates []fkTargetCandidate, topK int) []fkTargetCandidate {
	limit := topK
	if len(candidates) > defaultFKFallbackShortlistLimit && limit > defaultFKFallbackShortlistLimit {
		limit = defaultFKFallbackShortlistLimit
	}
	if limit > 0 && len(candidates) > limit {
		return candidates[:limit]
	}
	return candidates
}

func rerankFKTargetCandidates(
	ctx context.Context,
	reranker rerank.Reranker,
	timeout time.Duration,
	queryText string,
	candidates []fkTargetCandidate,
) ([]fkTargetCandidate, bool) {
	if reranker == nil || len(candidates) <= 1 || strings.TrimSpace(queryText) == "" {
		return candidates, false
	}
	maxRunes := rerank.MaxPassageRunes(reranker, queryText)
	docs := make([]string, len(candidates))
	for i, c := range candidates {
		var b strings.Builder
		if c.schemaName != "" {
			b.WriteString(c.schemaName)
			b.WriteByte('.')
		}
		fmt.Fprintf(&b, "%s.%s (%s)", c.table.Name, c.col.Name, c.col.DataType)
		if c.isPK {
			b.WriteString(" [PK]")
		}
		if desc := strings.TrimSpace(c.col.Description); desc != "" {
			fmt.Fprintf(&b, ": %s", desc)
		}
		docs[i] = clipRunes(b.String(), maxRunes)
	}

	rCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ranked, err := reranker.Rerank(rCtx, queryText, docs)
	if err != nil {
		logger.Warnf(ctx, "[OntologySemanticFK] rerank candidates failed (%s), degrading to vector order: %v",
			reranker.GetModelID(), err)
		return candidates, false
	}
	if len(ranked) == 0 {
		return candidates, false
	}

	bestByIdx := make(map[int]float64, len(ranked))
	orderedIndices := make([]int, 0, len(ranked))
	for _, r := range ranked {
		if r.Index < 0 || r.Index >= len(candidates) {
			continue
		}
		if prev, seen := bestByIdx[r.Index]; seen {
			if r.RelevanceScore > prev {
				bestByIdx[r.Index] = r.RelevanceScore
			}
			continue
		}
		bestByIdx[r.Index] = r.RelevanceScore
		orderedIndices = append(orderedIndices, r.Index)
	}
	if len(orderedIndices) == 0 {
		return candidates, false
	}

	sort.SliceStable(orderedIndices, func(i, j int) bool {
		si := bestByIdx[orderedIndices[i]]
		sj := bestByIdx[orderedIndices[j]]
		if si != sj {
			return si > sj
		}
		return orderedIndices[i] < orderedIndices[j]
	})

	reordered := make([]fkTargetCandidate, 0, len(candidates))
	used := make(map[int]struct{}, len(orderedIndices))
	for _, idx := range orderedIndices {
		used[idx] = struct{}{}
		item := candidates[idx]
		item.score = bestByIdx[idx]
		reordered = append(reordered, item)
	}
	for i, c := range candidates {
		if _, ok := used[i]; !ok {
			reordered = append(reordered, c)
		}
	}
	return reordered, true
}

func clipRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

func buildFKQueryEmbeddingText(schemaName string, tbl *types.OntologyTable, col *types.OntologyColumn, rationale string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s.%s %s", strings.TrimSpace(schemaName), strings.TrimSpace(tbl.Name), strings.TrimSpace(col.Name))
	if strings.TrimSpace(col.DataType) != "" {
		fmt.Fprintf(&b, " (%s)", strings.TrimSpace(col.DataType))
	}
	if strings.TrimSpace(col.Description) != "" {
		fmt.Fprintf(&b, ": %s", strings.TrimSpace(col.Description))
	}
	if strings.TrimSpace(rationale) != "" {
		fmt.Fprintf(&b, " | %s", strings.TrimSpace(rationale))
	}
	return b.String()
}

func identifierTokenSet(name string) map[string]struct{} {
	words := splitIdentifierWords(strings.ToLower(strings.TrimSpace(name)))
	out := make(map[string]struct{}, len(words))
	for _, w := range words {
		if w != "" && w != "id" && w != "fk" {
			out[w] = struct{}{}
		}
	}
	return out
}

func lexicalFKAffinity(srcTokens map[string]struct{}, tgtTableName, tgtColName string, isPK, isUnique bool) float64 {
	var score float64
	tgtTokens := identifierTokenSet(tgtTableName + "_" + tgtColName)
	for tok := range srcTokens {
		if _, ok := tgtTokens[tok]; ok {
			score += 0.3
		}
	}
	if isPK {
		score += 0.25
	} else if isUnique {
		score += 0.15
	}
	return score
}

// SelectDefaultJoins 按无序表对分组语义外键，确保每对相关表选出且仅选出一条默认 Join 边（is_default_join = true）。
func SelectDefaultJoins(
	ctx context.Context,
	llm chat.Chat,
	sem chan struct{},
	fks []*types.OntologySemanticFK,
	colByID map[string]*types.OntologyColumn,
	tableByID map[string]*types.OntologyTable,
	schemaByID map[string]*types.OntologySchema,
	jsonRetries int,
) {
	selectDefaultJoinsWithPreserved(ctx, llm, sem, fks, colByID, tableByID, schemaByID, jsonRetries, nil)
}

func selectDefaultJoinsWithPreserved(
	ctx context.Context,
	llm chat.Chat,
	sem chan struct{},
	fks []*types.OntologySemanticFK,
	colByID map[string]*types.OntologyColumn,
	tableByID map[string]*types.OntologyTable,
	schemaByID map[string]*types.OntologySchema,
	jsonRetries int,
	preservedDefaults map[string]bool,
) {
	if len(fks) == 0 {
		return
	}
	lockedDefaults := make(map[string]bool)
	for _, fk := range fks {
		if fk == nil {
			continue
		}
		if !fk.IsRejected && fk.IsDefaultJoin && (fk.Certified || fk.SourceType == types.OntologyFKSourceManual) {
			lockedDefaults[fk.ID] = true
		}
		fk.IsDefaultJoin = false
	}

	pairGroups := make(map[string][]*types.OntologySemanticFK)
	pairMeta := make(map[string][2]string)
	for _, fk := range fks {
		if fk == nil || fk.IsRejected {
			continue
		}
		srcCol := colByID[fk.SourceColumnID]
		tgtCol := colByID[fk.TargetColumnID]
		if srcCol == nil || tgtCol == nil {
			continue
		}
		tA, tB := srcCol.TableID, tgtCol.TableID
		if tA > tB {
			tA, tB = tB, tA
		}
		key := tA + "|" + tB
		pairGroups[key] = append(pairGroups[key], fk)
		pairMeta[key] = [2]string{tA, tB}
	}

	keys := make([]string, 0, len(pairGroups))
	for k := range pairGroups {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	formatColRef := func(colID string) string {
		col := colByID[colID]
		if col == nil {
			return colID
		}
		tbl := tableByID[col.TableID]
		if tbl == nil {
			return col.Name
		}
		if s := schemaByID[tbl.SchemaID]; s != nil && s.Name != "" {
			return fmt.Sprintf("%s.%s.%s", s.Name, tbl.Name, col.Name)
		}
		return fmt.Sprintf("%s.%s", tbl.Name, col.Name)
	}

	lockedDefaultRank := func(e *types.OntologySemanticFK) int {
		switch {
		case e.Certified && e.SourceType == types.OntologyFKSourceManual:
			return 3
		case e.Certified:
			return 2
		case e.SourceType == types.OntologyFKSourceManual:
			return 1
		default:
			return 0
		}
	}
	candidateRank := func(e *types.OntologySemanticFK) int {
		if e.Certified || e.SourceType == types.OntologyFKSourceManual {
			return 3
		}
		if e.SourceType == types.OntologyFKSourceDeclared {
			return 2
		}
		return 1
	}

	for _, key := range keys {
		edges := pairGroups[key]
		if len(edges) == 1 {
			edges[0].IsDefaultJoin = true
			continue
		}
		var bestLocked *types.OntologySemanticFK
		for _, e := range edges {
			if !lockedDefaults[e.ID] {
				continue
			}
			if bestLocked == nil {
				bestLocked = e
				continue
			}
			ri, rj := lockedDefaultRank(e), lockedDefaultRank(bestLocked)
			if ri > rj || (ri == rj && e.ID < bestLocked.ID) {
				bestLocked = e
			}
		}
		if bestLocked != nil {
			bestLocked.IsDefaultJoin = true
			continue
		}
		if len(preservedDefaults) > 0 {
			allPreserved := true
			var preservedDefaultEdge *types.OntologySemanticFK
			preservedDefaultCount := 0
			for _, e := range edges {
				wasDefault, isPreserved := preservedDefaults[e.ID]
				if !isPreserved {
					allPreserved = false
					break
				}
				if wasDefault {
					preservedDefaultEdge = e
					preservedDefaultCount++
				}
			}
			if allPreserved && preservedDefaultCount == 1 && preservedDefaultEdge != nil {
				preservedDefaultEdge.IsDefaultJoin = true
				continue
			}
		}
		sort.Slice(edges, func(i, j int) bool {
			ri, rj := candidateRank(edges[i]), candidateRank(edges[j])
			if ri != rj {
				return ri > rj
			}
			return edges[i].ID < edges[j].ID
		})

		declaredCount := 0
		hasLockedEdge := false
		var singleDeclared *types.OntologySemanticFK
		for _, e := range edges {
			if e.Certified || e.SourceType == types.OntologyFKSourceManual {
				hasLockedEdge = true
			}
			if e.SourceType == types.OntologyFKSourceDeclared {
				declaredCount++
				singleDeclared = e
			}
		}
		if !hasLockedEdge && declaredCount == 1 && singleDeclared != nil {
			singleDeclared.IsDefaultJoin = true
			continue
		}

		chosen := (*types.OntologySemanticFK)(nil)
		if llm != nil {
			ids := pairMeta[key]
			nameA := ids[0]
			nameB := ids[1]
			if tbl := tableByID[ids[0]]; tbl != nil {
				nameA = tbl.Name
			}
			if tbl := tableByID[ids[1]]; tbl != nil {
				nameB = tbl.Name
			}
			promptEdges := make([]defaultJoinPromptEdge, 0, len(edges))
			edgeByID := make(map[string]*types.OntologySemanticFK, len(edges))
			for _, e := range edges {
				edgeByID[e.ID] = e
				promptEdges = append(promptEdges, defaultJoinPromptEdge{
					FKID:         e.ID,
					SourceColRef: formatColRef(e.SourceColumnID),
					TargetColRef: formatColRef(e.TargetColumnID),
					SourceType:   e.SourceType,
					IsDataBacked: e.IsDataBacked,
				})
			}
			msgs := []chat.Message{
				{Role: "system", Content: defaultJoinSystemPrompt},
				{Role: "user", Content: buildDefaultJoinUserPrompt(nameA, nameB, promptEdges)},
			}
			picked, err := InvokeJSONWithRetry[llmDefaultJoinPayload](ctx, llm, sem, msgs, jsonRetries)
			if err == nil && picked != nil {
				if candidate := edgeByID[strings.TrimSpace(picked.DefaultFKID)]; candidate != nil {
					chosen = candidate
				}
			}
		}
		if chosen == nil {
			chosen = edges[0]
		}
		chosen.IsDefaultJoin = true
	}
}

// DescribeAndEmbedColumnAttributes 为非认证的 ont_column_attributes 批量生成一句话业务描述（保留 certified = true），
// 并将全库 term 与 column_attribute 向量化写入 ont_embeddings，同时清理失效旧向量。
func DescribeAndEmbedColumnAttributes(
	ctx context.Context,
	db *types.OntologyDatabase,
	input AttributeEnrichInput,
	cfg AttributeEnrichConfig,
) (*AttributeEnrichResult, error) {
	if db == nil || db.TenantID == 0 || strings.TrimSpace(db.ID) == "" {
		return nil, errors.New("ontology attribute enrich: valid database with tenant_id and id is required")
	}

	mode := strings.ToLower(strings.TrimSpace(input.Mode))
	if mode == "" {
		mode = types.OntologyCompileModeIncremental
	}

	schemaByID := make(map[string]*types.OntologySchema, len(input.Schemas))
	for _, s := range input.Schemas {
		if s != nil {
			schemaByID[s.ID] = s
		}
	}
	tableByID := make(map[string]*types.OntologyTable, len(input.Tables))
	for _, tbl := range input.Tables {
		if tbl != nil {
			tableByID[tbl.ID] = tbl
		}
	}
	colByID := make(map[string]*types.OntologyColumn, len(input.Columns))
	for _, col := range input.Columns {
		if col != nil {
			colByID[col.ID] = col
		}
	}
	termByID := make(map[string]*types.OntologyTerm, len(input.Terms))
	for _, term := range input.Terms {
		if term != nil {
			termByID[term.ID] = term
		}
	}

	colLabel := func(colID string) string {
		col := colByID[colID]
		if col == nil {
			return colID
		}
		if tbl := tableByID[col.TableID]; tbl != nil {
			return tbl.Name + "." + col.Name
		}
		return col.Name
	}

	fkRefsByCol := make(map[string][]string)
	fkReferrersByCol := make(map[string][]string)
	for _, fk := range input.SemanticFKs {
		if fk == nil {
			continue
		}
		fkRefsByCol[fk.SourceColumnID] = append(fkRefsByCol[fk.SourceColumnID],
			fmt.Sprintf("%s -> %s (%s)", colLabel(fk.SourceColumnID), colLabel(fk.TargetColumnID), fk.SourceType))
		fkReferrersByCol[fk.TargetColumnID] = append(fkReferrersByCol[fk.TargetColumnID],
			fmt.Sprintf("%s <- %s (%s)", colLabel(fk.TargetColumnID), colLabel(fk.SourceColumnID), fk.SourceType))
	}

	toDescribe := make([]*types.OntologyColumnAttribute, 0, len(input.ColumnAttributes))
	for _, attr := range input.ColumnAttributes {
		if attr == nil || attr.Certified {
			continue
		}
		if mode == types.OntologyCompileModeIncremental && strings.TrimSpace(attr.Description) != "" {
			continue
		}
		toDescribe = append(toDescribe, attr)
	}

	res := &AttributeEnrichResult{}
	modelCtx := ensureTenantContext(ctx, db.TenantID)
	llmSem, maxLLM := effectiveLLMSemaphore(cfg.MaxLLMConcurrency)
	jsonRetries := cfg.JSONRetries
	if jsonRetries <= 0 {
		jsonRetries = DefaultJSONParseRetries
	}

	if len(toDescribe) > 0 && cfg.ChatLoader != nil && (strings.TrimSpace(db.ChatModelID) != "" || strings.TrimSpace(db.FastChatModelID) != "") {
		var llm chat.Chat
		fastLoaded := false
		if fastID := strings.TrimSpace(db.FastChatModelID); fastID != "" {
			loadedFast, loadErr := cfg.ChatLoader.GetChatModel(modelCtx, fastID)
			if loadErr != nil || loadedFast == nil {
				logger.Warnf(ctx, "[OntologyAttributeEnrich] load fast_chat_model_id %q failed, falling back to primary chat model: %v", fastID, loadErr)
			} else {
				llm = loadedFast
				fastLoaded = true
			}
		}
		if llm == nil && strings.TrimSpace(db.ChatModelID) != "" {
			loadedPrimary, loadErr := cfg.ChatLoader.GetChatModel(modelCtx, strings.TrimSpace(db.ChatModelID))
			if loadErr != nil {
				logger.Warnf(ctx, "[OntologyAttributeEnrich] load chat model %q failed: %v", db.ChatModelID, loadErr)
			} else {
				llm = loadedPrimary
			}
		}
		if llm != nil {
			if fastLoaded {
				res.FastChatModelUsed = true
			}
			var mu sync.Mutex
			g, gCtx := errgroup.WithContext(ctx)
			g.SetLimit(maxLLM)

			for start := 0; start < len(toDescribe); start += DefaultColumnAttributeDescBatchSize {
				end := min(start+DefaultColumnAttributeDescBatchSize, len(toDescribe))
				batch := toDescribe[start:end]
				g.Go(func() error {
					items := make([]columnAttributeDescPromptItem, 0, len(batch))
					attrByID := make(map[string]*types.OntologyColumnAttribute, len(batch))
					for _, attr := range batch {
						col := colByID[attr.ColumnID]
						if col == nil {
							continue
						}
						tbl := tableByID[col.TableID]
						if tbl == nil {
							continue
						}
						schemaName := ""
						if s := schemaByID[tbl.SchemaID]; s != nil {
							schemaName = s.Name
						}
						termName := ""
						if term := termByID[attr.TermID]; term != nil {
							termName = term.Name
						}
						var samples []string
						if !IsDateType(col.DataType) && col.Format == "" {
							samples = formatPromptSamples(col.SampleValues)
						}
						attrByID[attr.ID] = attr
						items = append(items, columnAttributeDescPromptItem{
							AttributeID:     attr.ID,
							AttributeName:   attr.Name,
							TermName:        termName,
							SchemaName:      schemaName,
							TableName:       tbl.Name,
							ColumnName:      col.Name,
							DataType:        col.DataType,
							Format:          col.Format,
							ExistingColDesc: col.Description,
							Samples:         samples,
							FKRefs:          fkRefsByCol[col.ID],
							FKReferrers:     fkReferrersByCol[col.ID],
							FamilySiblings:  input.SiblingTableNames[tbl.ID],
						})
					}
					if len(items) == 0 {
						return nil
					}
					msgs := []chat.Message{
						{Role: "system", Content: columnAttributeDescSystemPrompt},
						{Role: "user", Content: buildColumnAttributeDescriptionUserPrompt(items)},
					}
					payload, err := InvokeJSONWithRetry[llmColumnAttrDescPayload](gCtx, llm, llmSem, msgs, jsonRetries)
					if err != nil {
						logger.Warnf(ctx, "[OntologyAttributeEnrich] describe column attribute batch failed: %v", err)
						return nil
					}
					if payload == nil {
						return nil
					}
					for _, d := range payload.Descriptions {
						attrID := strings.TrimSpace(d.AttributeID)
						desc := strings.TrimSpace(d.Description)
						attr := attrByID[attrID]
						if attr == nil || desc == "" || attr.Certified {
							continue
						}
						if cfg.SemanticRepo != nil && cfg.SemanticRepo.IsAvailable() {
							if err := cfg.SemanticRepo.UpdateColumnAttributeDescription(gCtx, db.TenantID, attr.ID, desc); err != nil {
								logger.Warnf(ctx, "[OntologyAttributeEnrich] persist description for attr %s failed: %v", attr.ID, err)
								continue
							}
						}
						mu.Lock()
						attr.Description = desc
						res.DescriptionsUpdated++
						mu.Unlock()
					}
					return nil
				})
			}
			if err := g.Wait(); err != nil {
				return nil, err
			}
		}
	}

	// 将全库 term 与 column_attribute 全部向量化写入 ont_embeddings，并清理已删除/失效对象向量。
	if cfg.VectorStore != nil && cfg.VectorStore.IsAvailable() {
		if strings.TrimSpace(db.EmbeddingModelID) == "" {
			return nil, ErrEmbeddingModelRequired
		}
		if cfg.EmbeddingLoader == nil {
			return nil, errors.New("ontology attribute enrich: embedding model loader is required when vector store is enabled")
		}
		embedder, err := cfg.EmbeddingLoader.GetEmbeddingModel(modelCtx, strings.TrimSpace(db.EmbeddingModelID))
		if err != nil {
			return nil, fmt.Errorf("load embedding model %q: %w", db.EmbeddingModelID, err)
		}

		batchSize := cfg.EmbedBatchSize
		if batchSize <= 0 {
			batchSize = DefaultEmbedBatchSize
		}

		termKeepIDs := make([]string, 0, len(input.Terms))
		termItems := make([]vector.Record, 0, len(input.Terms))
		for _, term := range input.Terms {
			if term == nil || strings.TrimSpace(term.ID) == "" {
				continue
			}
			text := FormatTermEmbeddingText(term)
			if text == "" {
				continue
			}
			termKeepIDs = append(termKeepIDs, term.ID)
			termItems = append(termItems, vector.Record{
				TenantID:   db.TenantID,
				DatabaseID: db.ID,
				ObjectType: types.OntologyObjectTypeTerm,
				ObjectID:   term.ID,
				Content:    text,
			})
		}

		attrKeepIDs := make([]string, 0, len(input.ColumnAttributes))
		attrItems := make([]vector.Record, 0, len(input.ColumnAttributes))
		for _, attr := range input.ColumnAttributes {
			if attr == nil || strings.TrimSpace(attr.ID) == "" {
				continue
			}
			col := colByID[attr.ColumnID]
			if col != nil && col.IsNotUseful {
				continue
			}
			var tbl *types.OntologyTable
			if col != nil {
				tbl = tableByID[col.TableID]
			}
			text := FormatColumnAttributeEmbeddingText(termByID[attr.TermID], attr, tbl, col)
			if text == "" {
				continue
			}
			attrKeepIDs = append(attrKeepIDs, attr.ID)
			attrItems = append(attrItems, vector.Record{
				TenantID:   db.TenantID,
				DatabaseID: db.ID,
				ObjectType: types.OntologyObjectTypeColumnAttribute,
				ObjectID:   attr.ID,
				Content:    text,
			})
		}

		termCount, err := embedAndUpsertRecords(modelCtx, embedder, cfg.VectorStore, termItems, batchSize)
		if err != nil {
			return nil, fmt.Errorf("embed terms: %w", err)
		}
		res.TermEmbeddings = termCount

		attrCount, err := embedAndUpsertRecords(modelCtx, embedder, cfg.VectorStore, attrItems, batchSize)
		if err != nil {
			return nil, fmt.Errorf("embed column attributes: %w", err)
		}
		res.AttributeEmbeddings = attrCount

		sqlAttrKeepIDs := make([]string, 0, len(input.SQLAttributes))
		sqlAttrItems := make([]vector.Record, 0, len(input.SQLAttributes))
		for _, sa := range input.SQLAttributes {
			if sa == nil || strings.TrimSpace(sa.ID) == "" {
				continue
			}
			text := FormatSQLAttributeEmbeddingText(termByID[sa.TermID], sa)
			if text == "" {
				continue
			}
			sqlAttrKeepIDs = append(sqlAttrKeepIDs, sa.ID)
			sqlAttrItems = append(sqlAttrItems, vector.Record{
				TenantID:   db.TenantID,
				DatabaseID: db.ID,
				ObjectType: types.OntologyObjectTypeSQLAttribute,
				ObjectID:   sa.ID,
				Content:    text,
			})
		}

		sqlAttrCount, err := embedAndUpsertRecords(modelCtx, embedder, cfg.VectorStore, sqlAttrItems, batchSize)
		if err != nil {
			return nil, fmt.Errorf("embed sql attributes: %w", err)
		}
		res.SQLAttributeEmbeddings = sqlAttrCount

		if err := cfg.VectorStore.DeleteByObjectTypeNotIn(ctx, db.TenantID, db.ID, types.OntologyObjectTypeTerm, termKeepIDs); err != nil {
			return nil, fmt.Errorf("prune stale term embeddings: %w", err)
		}
		if err := cfg.VectorStore.DeleteByObjectTypeNotIn(ctx, db.TenantID, db.ID, types.OntologyObjectTypeColumnAttribute, attrKeepIDs); err != nil {
			return nil, fmt.Errorf("prune stale column attribute embeddings: %w", err)
		}
		if err := cfg.VectorStore.DeleteByObjectTypeNotIn(ctx, db.TenantID, db.ID, types.OntologyObjectTypeSQLAttribute, sqlAttrKeepIDs); err != nil {
			return nil, fmt.Errorf("prune stale sql attribute embeddings: %w", err)
		}
	}

	return res, nil
}

func undirectedColPairKey(c1, c2 string) string {
	c1 = strings.TrimSpace(c1)
	c2 = strings.TrimSpace(c2)
	if c1 <= c2 {
		return c1 + "\x00" + c2
	}
	return c2 + "\x00" + c1
}

func embedAndUpsertRecords(
	ctx context.Context,
	embedder embedding.Embedder,
	store vector.Store,
	items []vector.Record,
	batchSize int,
) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	written := 0
	for start := 0; start < len(items); start += batchSize {
		end := min(start+batchSize, len(items))
		chunk := items[start:end]
		texts := make([]string, len(chunk))
		for i, item := range chunk {
			texts[i] = item.Content
		}
		vectors, err := embedder.BatchEmbed(ctx, texts)
		if err != nil {
			return written, err
		}
		if len(vectors) != len(chunk) {
			return written, fmt.Errorf("embedding count mismatch: got %d vectors for %d texts", len(vectors), len(chunk))
		}
		toUpsert := make([]vector.Record, 0, len(chunk))
		for i, item := range chunk {
			if len(vectors[i]) == 0 {
				continue
			}
			item.Embedding = vectors[i]
			toUpsert = append(toUpsert, item)
		}
		if len(toUpsert) > 0 {
			if err := store.UpsertBatch(ctx, toUpsert); err != nil {
				return written, err
			}
			written += len(toUpsert)
		}
	}
	return written, nil
}

func effectiveLLMSemaphore(requested int) (chan struct{}, int) {
	maxLLM := requested
	if maxLLM <= 0 || maxLLM > DefaultMaxLLMConcurrency {
		maxLLM = DefaultMaxLLMConcurrency
	}
	sem := globalLLMSemaphore
	if maxLLM < DefaultMaxLLMConcurrency {
		sem = make(chan struct{}, maxLLM)
	}
	return sem, maxLLM
}

func ensureTenantContext(ctx context.Context, tenantID uint64) context.Context {
	if _, ok := ctx.Value(types.TenantIDContextKey).(uint64); ok {
		return ctx
	}
	return context.WithValue(ctx, types.TenantIDContextKey, tenantID)
}

package retrieval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// AnswerabilityStatusAnswerable 表示当前绑定本体足以回答业务问题。
	AnswerabilityStatusAnswerable = "answerable"
	// AnswerabilityStatusPartial 表示部分概念或关联存在缺口/受限，仅能部分回答或需要澄清。
	AnswerabilityStatusPartial = "partial"
	// AnswerabilityStatusUnanswerable 表示当前本体未编译、无相关覆盖或核心字段被 PII 策略阻断。
	AnswerabilityStatusUnanswerable = "unanswerable"

	// DefaultAnswerableLLMTimeout 是可选 LLM 缺口解释的默认超时保护时长。
	DefaultAnswerableLLMTimeout = 8 * time.Second
)

// ChatModelLoader 抽象对话模型加载能力，默认由 interfaces.ModelService 满足。
type ChatModelLoader interface {
	GetChatModel(ctx context.Context, modelID string) (chat.Chat, error)
}

// AnswerableDatabaseMetadata 封装单个数据库用于可回答性预检的内部元数据快照（零外部业务库连接）。
type AnswerableDatabaseMetadata struct {
	Database        *types.OntologyDatabase
	Schemas         []*types.OntologySchema
	Tables          []*types.OntologyTable
	Columns         []*types.OntologyColumn
	DeclaredFKs     []*types.OntologyForeignKey
	SemanticFKs     []*types.OntologySemanticFK
	TermsCount      int
	SQLAttrsCount   int
}

// AnswerabilityStore 抽象纯内部元数据读取能力，不建立任何外部业务库连接。
type AnswerabilityStore interface {
	LoadAnswerabilityMetadata(ctx context.Context, tenantID uint64, databaseIDs []string) (map[string]*AnswerableDatabaseMetadata, error)
}

// CheckAnswerableRequest 描述一次轻量可回答性预检请求。
type CheckAnswerableRequest struct {
	TenantID    uint64
	DatabaseIDs []string
	Question    string
	UseLLM      bool
}

// AnswerableMatchedTerm 描述预检命中的业务术语摘要。
type AnswerableMatchedTerm struct {
	DatabaseID  string  `json:"database_id"`
	TermID      string  `json:"term_id"`
	Name        string  `json:"name"`
	DisplayName string  `json:"display_name,omitempty"`
	Certified   bool    `json:"certified"`
	Score       float64 `json:"score"`
}

// AnswerableMatchedTable 描述预检命中的物理表摘要。
type AnswerableMatchedTable struct {
	DatabaseID string  `json:"database_id"`
	TableID    string  `json:"table_id"`
	SchemaName string  `json:"schema_name,omitempty"`
	TableName  string  `json:"table_name"`
	Score      float64 `json:"score"`
}

// AnswerableMatchedMetric 描述预检命中的可复用 SQL 指标摘要。
type AnswerableMatchedMetric struct {
	DatabaseID  string  `json:"database_id"`
	AttributeID string  `json:"attribute_id"`
	Name        string  `json:"name"`
	TermName    string  `json:"term_name,omitempty"`
	Certified   bool    `json:"certified"`
	Score       float64 `json:"score"`
}

// AnswerableBlockedColumn 描述命中的受 PII block 策略限制的敏感列。
type AnswerableBlockedColumn struct {
	DatabaseID string `json:"database_id"`
	SchemaName string `json:"schema_name,omitempty"`
	TableName  string `json:"table_name"`
	ColumnName string `json:"column_name"`
	PIIType    string `json:"pii_type,omitempty"`
	PIIPolicy  string `json:"pii_policy"`
}

// CheckAnswerableResult 描述轻量可回答性预检的结构化评估结论。
type CheckAnswerableResult struct {
	Status                string                    `json:"status"`
	Confidence            float64                   `json:"confidence"`
	Reason                string                    `json:"reason"`
	MissingConcepts       []string                  `json:"missing_concepts"`
	MatchedTerms          []AnswerableMatchedTerm   `json:"matched_terms"`
	MatchedTables         []AnswerableMatchedTable  `json:"matched_tables"`
	MatchedSQLAttributes  []AnswerableMatchedMetric `json:"matched_sql_attributes"`
	JoinConnected         bool                      `json:"join_connected"`
	JoinPaths             []string                  `json:"join_paths"`
	BlockedColumns        []AnswerableBlockedColumn `json:"blocked_columns"`
	UncompiledDatabaseIDs []string                  `json:"uncompiled_database_ids"`
	LLMUsed               bool                      `json:"llm_used"`
}

// AnswerabilityCheckerDeps 汇总预检引擎所需依赖。
type AnswerabilityCheckerDeps struct {
	Searcher   *Searcher
	Store      AnswerabilityStore
	ChatLoader ChatModelLoader
	LLMTimeout time.Duration
}

// AnswerabilityChecker 执行纯内部、零外部业务库连接的可回答性预检。
type AnswerabilityChecker struct {
	searcher   *Searcher
	store      AnswerabilityStore
	chatLoader ChatModelLoader
	llmTimeout time.Duration
}

// NewAnswerabilityChecker 创建可回答性预检引擎实例。
func NewAnswerabilityChecker(deps AnswerabilityCheckerDeps) *AnswerabilityChecker {
	timeout := deps.LLMTimeout
	if timeout <= 0 {
		timeout = DefaultAnswerableLLMTimeout
	}
	return &AnswerabilityChecker{
		searcher:   deps.Searcher,
		store:      deps.Store,
		chatLoader: deps.ChatLoader,
		llmTimeout: timeout,
	}
}

// CheckAnswerable 基于内部元数据、混合检索结果、JoinGraph 连通性与 PII 策略评估问题是否可回答。
func (c *AnswerabilityChecker) CheckAnswerable(ctx context.Context, req CheckAnswerableRequest) (*CheckAnswerableResult, error) {
	if c == nil || c.store == nil || c.searcher == nil {
		return nil, types.ErrOntologyUnavailable
	}
	if req.TenantID == 0 {
		return nil, errors.New("check answerable: tenant_id is required")
	}
	question := strings.TrimSpace(req.Question)
	if question == "" {
		return nil, errors.New("check answerable: question is required")
	}
	dbIDs := compactUniqueStrings(req.DatabaseIDs)
	if len(dbIDs) == 0 {
		return nil, errors.New("check answerable: database_ids is required")
	}

	res := &CheckAnswerableResult{
		Status:                AnswerabilityStatusUnanswerable,
		Confidence:            0,
		MissingConcepts:       []string{},
		MatchedTerms:          []AnswerableMatchedTerm{},
		MatchedTables:         []AnswerableMatchedTable{},
		MatchedSQLAttributes:  []AnswerableMatchedMetric{},
		JoinConnected:         true,
		JoinPaths:             []string{},
		BlockedColumns:        []AnswerableBlockedColumn{},
		UncompiledDatabaseIDs: []string{},
	}

	// Step 1: 检查目标数据库存在性与编译状态
	metas, err := c.store.LoadAnswerabilityMetadata(ctx, req.TenantID, dbIDs)
	if err != nil {
		return nil, err
	}
	compiledDBIDs := make([]string, 0, len(dbIDs))
	for _, id := range dbIDs {
		meta := metas[id]
		if meta == nil || meta.Database == nil || meta.Database.TenantID != req.TenantID {
			return nil, types.ErrOntologyDatabaseNotFound
		}
		if len(meta.Tables) == 0 && meta.TermsCount == 0 {
			res.UncompiledDatabaseIDs = append(res.UncompiledDatabaseIDs, id)
			continue
		}
		compiledDBIDs = append(compiledDBIDs, id)
	}

	if len(compiledDBIDs) == 0 {
		res.Status = AnswerabilityStatusUnanswerable
		res.Confidence = 0
		res.JoinConnected = false
		res.Reason = "目标数据源尚未完成有效编译，暂无可用的表或术语元数据，请先触发离线本体编译。"
		return res, nil
	}

	// Step 2: 复用 Searcher 执行确定性混合召回
	searchRes, err := c.searcher.Search(ctx, SearchRequest{
		TenantID:    req.TenantID,
		DatabaseIDs: compiledDBIDs,
		Query:       question,
	})
	if err != nil {
		return nil, err
	}

	// 填充命中摘要
	for _, tm := range searchRes.Terms {
		res.MatchedTerms = append(res.MatchedTerms, AnswerableMatchedTerm{
			DatabaseID:  tm.DatabaseID,
			TermID:      tm.TermID,
			Name:        tm.Name,
			DisplayName: tm.DisplayName,
			Certified:   tm.Certified,
			Score:       roundConfidence(tm.Score),
		})
	}
	for _, tbl := range searchRes.Tables {
		res.MatchedTables = append(res.MatchedTables, AnswerableMatchedTable{
			DatabaseID: tbl.DatabaseID,
			TableID:    tbl.TableID,
			SchemaName: tbl.SchemaName,
			TableName:  tbl.TableName,
			Score:      roundConfidence(tbl.Score),
		})
	}
	for _, sa := range searchRes.SQLAttributes {
		res.MatchedSQLAttributes = append(res.MatchedSQLAttributes, AnswerableMatchedMetric{
			DatabaseID:  sa.DatabaseID,
			AttributeID: sa.AttributeID,
			Name:        sa.Name,
			TermName:    sa.TermName,
			Certified:   sa.Certified,
			Score:       roundConfidence(sa.Score),
		})
	}

	// Step 3: PII block 策略阻断检测（先于零命中返回，避免纯自然语言点名敏感列且无检索命中时漏报策略原因）
	blockedCols, safeColMatches := detectBlockedColumnsForQuestion(question, compiledDBIDs, metas, searchRes)
	res.BlockedColumns = blockedCols

	// 若命中的列全部被 block 阻断且没有可替代的安全列/指标（含零语义命中场景），优先返回敏感策略阻断说明
	if len(blockedCols) > 0 && safeColMatches == 0 && len(searchRes.SQLAttributes) == 0 {
		res.Status = AnswerabilityStatusUnanswerable
		res.Confidence = 0.1
		res.JoinConnected = false
		labels := make([]string, 0, len(blockedCols))
		for _, bc := range blockedCols {
			labels = append(labels, qualifyTableName(bc.SchemaName, bc.TableName)+"."+bc.ColumnName)
		}
		res.Reason = fmt.Sprintf(
			"问题涉及的核心字段已被敏感信息策略阻断（pii_policy=block）：%s，当前无法直接查询。",
			strings.Join(labels, ", "),
		)
		c.maybeExplainWithLLM(ctx, req, metas[compiledDBIDs[0]].Database, res)
		return res, nil
	}

	totalSemanticHits := len(searchRes.Terms) + len(searchRes.Tables) + len(searchRes.SQLAttributes)
	if totalSemanticHits == 0 {
		res.Status = AnswerabilityStatusUnanswerable
		res.Confidence = 0
		res.JoinConnected = false
		res.Reason = "在当前绑定的业务数据源中未检索到与问题匹配的术语、表或指标。"
		c.maybeExplainWithLLM(ctx, req, metas[compiledDBIDs[0]].Database, res)
		return res, nil
	}

	// Step 4: JoinGraph 连通性检查与综合置信度评分
	joinConnected, joinPaths, disconnectedPairs := evaluateJoinConnectivity(compiledDBIDs, metas, searchRes.Tables)
	res.JoinConnected = joinConnected
	res.JoinPaths = joinPaths

	confidence := computeAnswerabilityConfidence(searchRes, joinConnected, len(blockedCols) > 0, len(res.UncompiledDatabaseIDs) > 0)
	res.Confidence = confidence

	var reasonParts []string
	switch {
	case len(blockedCols) > 0:
		res.Status = AnswerabilityStatusPartial
		labels := make([]string, 0, len(blockedCols))
		for _, bc := range blockedCols {
			labels = append(labels, qualifyTableName(bc.SchemaName, bc.TableName)+"."+bc.ColumnName)
		}
		reasonParts = append(reasonParts, fmt.Sprintf("部分相关字段受敏感信息策略限制（pii_policy=block）：%s", strings.Join(labels, ", ")))
	case !joinConnected:
		res.Status = AnswerabilityStatusPartial
		reasonParts = append(reasonParts, fmt.Sprintf("已匹配到多张相关表，但部分表之间缺少可用的关联路径（%d 对表未连通）", disconnectedPairs))
	case len(res.UncompiledDatabaseIDs) > 0:
		res.Status = AnswerabilityStatusPartial
		reasonParts = append(reasonParts, fmt.Sprintf("部分目标数据源尚未编译：%s", strings.Join(res.UncompiledDatabaseIDs, ", ")))
	case confidence >= 0.60:
		res.Status = AnswerabilityStatusAnswerable
		reasonParts = append(reasonParts, "已在绑定数据源中检索到高置信度的术语、表或指标覆盖，且关联关系完整。")
	default:
		res.Status = AnswerabilityStatusPartial
		reasonParts = append(reasonParts, "检索到部分相关元数据，但整体匹配置信度偏低，建议补充具体业务指标或表字段名称。")
	}

	if len(res.MatchedSQLAttributes) > 0 {
		reasonParts = append(reasonParts, fmt.Sprintf("命中 %d 个标准 SQL 指标", len(res.MatchedSQLAttributes)))
	}
	if len(joinPaths) > 0 {
		reasonParts = append(reasonParts, fmt.Sprintf("已验证 %d 条 Join 关联路径", len(joinPaths)))
	}
	res.Reason = strings.Join(reasonParts, "；")

	// Step 5: 可选单次 LLM 缺口解释（失败软降级）
	c.maybeExplainWithLLM(ctx, req, metas[compiledDBIDs[0]].Database, res)
	return res, nil
}

func detectBlockedColumnsForQuestion(
	question string,
	compiledDBIDs []string,
	metas map[string]*AnswerableDatabaseMetadata,
	searchRes *SearchResult,
) (blocked []AnswerableBlockedColumn, safeMatches int) {
	qLower := strings.ToLower(question)
	qTokens := make(map[string]struct{})
	for _, tok := range SearchTokens(question) {
		if len([]rune(tok)) >= 2 {
			qTokens[tok] = struct{}{}
		}
	}
	for _, q := range ExtractQuotedNames(question) {
		if lower := strings.ToLower(strings.TrimSpace(q)); lower != "" {
			qTokens[lower] = struct{}{}
		}
	}

	seenBlocked := make(map[string]struct{})
	addBlocked := func(dbID, schemaName, tableName, colName, piiType string) {
		key := dbID + "\x00" + schemaName + "\x00" + tableName + "\x00" + colName
		if _, dup := seenBlocked[key]; dup {
			return
		}
		seenBlocked[key] = struct{}{}
		blocked = append(blocked, AnswerableBlockedColumn{
			DatabaseID: dbID,
			SchemaName: schemaName,
			TableName:  tableName,
			ColumnName: colName,
			PIIType:    piiType,
			PIIPolicy:  types.OntologyPIIPolicyBlock,
		})
	}

	colByID := make(map[string]*types.OntologyColumn)
	schemaByID := make(map[string]string)
	tableByID := make(map[string]*types.OntologyTable)
	for _, dbID := range compiledDBIDs {
		meta := metas[dbID]
		if meta == nil {
			continue
		}
		for _, s := range meta.Schemas {
			if s != nil {
				schemaByID[s.ID] = s.Name
			}
		}
		for _, t := range meta.Tables {
			if t != nil {
				tableByID[t.ID] = t
			}
		}
		for _, col := range meta.Columns {
			if col != nil {
				colByID[col.ID] = col
			}
		}
	}

	matchedTableIDs := make(map[string]struct{}, len(searchRes.Tables))
	for _, tm := range searchRes.Tables {
		matchedTableIDs[tm.TableID] = struct{}{}
		for _, cm := range tm.MatchedColumns {
			col := colByID[cm.ColumnID]
			if col != nil && strings.EqualFold(strings.TrimSpace(col.PIIPolicy), types.OntologyPIIPolicyBlock) {
				addBlocked(tm.DatabaseID, tm.SchemaName, tm.TableName, cm.ColumnName, col.PIIType)
			} else {
				safeMatches++
			}
		}
	}

	// 同时检查已命中表或全库中被问题词元直接点名的 block 列，防止仅因未生成语义列属性而漏检
	for _, dbID := range compiledDBIDs {
		meta := metas[dbID]
		if meta == nil {
			continue
		}
		for _, col := range meta.Columns {
			if col == nil || !strings.EqualFold(strings.TrimSpace(col.PIIPolicy), types.OntologyPIIPolicyBlock) {
				continue
			}
			tbl := tableByID[col.TableID]
			if tbl == nil {
				continue
			}
			colLower := strings.ToLower(strings.TrimSpace(col.Name))
			if colLower == "" {
				continue
			}
			_, inMatchedTable := matchedTableIDs[tbl.ID]
			_, directToken := qTokens[colLower]
			directSubstr := len([]rune(colLower)) >= 3 && strings.Contains(qLower, colLower)
			descMatch := false
			if dLower := strings.ToLower(strings.TrimSpace(col.Description)); dLower != "" && inMatchedTable {
				for tok := range qTokens {
					if len([]rune(tok)) >= 2 && strings.Contains(dLower, tok) {
						descMatch = true
						break
					}
				}
			}
			if directToken || directSubstr || descMatch {
				addBlocked(dbID, schemaByID[tbl.SchemaID], tbl.Name, col.Name, col.PIIType)
			}
		}
	}

	sort.Slice(blocked, func(i, j int) bool {
		if blocked[i].DatabaseID != blocked[j].DatabaseID {
			return blocked[i].DatabaseID < blocked[j].DatabaseID
		}
		if blocked[i].TableName != blocked[j].TableName {
			return blocked[i].TableName < blocked[j].TableName
		}
		return blocked[i].ColumnName < blocked[j].ColumnName
	})
	return blocked, safeMatches
}

func evaluateJoinConnectivity(
	compiledDBIDs []string,
	metas map[string]*AnswerableDatabaseMetadata,
	matchedTables []TableMatch,
) (allConnected bool, paths []string, disconnectedPairs int) {
	tablesByDB := make(map[string][]TableMatch)
	for _, tm := range matchedTables {
		tablesByDB[tm.DatabaseID] = append(tablesByDB[tm.DatabaseID], tm)
	}

	allConnected = true
	seenLine := make(map[string]struct{})
	for _, dbID := range compiledDBIDs {
		dbTables := tablesByDB[dbID]
		if len(dbTables) <= 1 {
			continue
		}
		meta := metas[dbID]
		if meta == nil {
			continue
		}
		schemaMap := make(map[string]string, len(meta.Schemas))
		for _, s := range meta.Schemas {
			if s != nil {
				schemaMap[s.ID] = s.Name
			}
		}
		graph := BuildJoinGraph(dbID, meta.Tables, schemaMap, meta.Columns, meta.DeclaredFKs, meta.SemanticFKs)
		dialect := types.OntologyDialectPostgres
		if meta.Database != nil && strings.TrimSpace(meta.Database.Dialect) != "" {
			dialect = meta.Database.Dialect
		}

		// 按匹配分降序，以首表作为锚点检查其余表是否可达
		sorted := make([]TableMatch, len(dbTables))
		copy(sorted, dbTables)
		sort.SliceStable(sorted, func(i, j int) bool {
			return sorted[i].Score > sorted[j].Score
		})
		anchor := sorted[0].TableID
		for _, other := range sorted[1:] {
			if other.TableID == anchor {
				continue
			}
			hops := graph.FindJoinPath(anchor, other.TableID, DefaultMaxJoinHops)
			if len(hops) == 0 {
				allConnected = false
				disconnectedPairs++
				continue
			}
			routes := graph.FindRoutesForNewTables([]string{anchor}, []string{other.TableID}, nil, dialect, DefaultMaxJoinHops, 1)
			for _, rt := range routes {
				line := strings.TrimSpace(rt.Line)
				if line == "" {
					continue
				}
				if _, dup := seenLine[line]; !dup {
					seenLine[line] = struct{}{}
					paths = append(paths, line)
				}
			}
		}
	}
	return allConnected, paths, disconnectedPairs
}

func computeAnswerabilityConfidence(
	searchRes *SearchResult,
	joinConnected bool,
	hasBlocked bool,
	hasUncompiled bool,
) float64 {
	var scores []float64
	certifiedCount := 0
	totalObjects := 0

	for _, tm := range searchRes.Terms {
		scores = append(scores, clamp01(tm.Score))
		totalObjects++
		if tm.Certified {
			certifiedCount++
		}
	}
	for _, tbl := range searchRes.Tables {
		scores = append(scores, clamp01(tbl.Score))
		totalObjects++
		if tbl.DescriptionCertified {
			certifiedCount++
		}
	}
	for _, sa := range searchRes.SQLAttributes {
		scores = append(scores, clamp01(sa.Score))
		totalObjects++
		if sa.Certified {
			certifiedCount++
		}
	}

	if len(scores) == 0 {
		return 0
	}
	sort.Slice(scores, func(i, j int) bool { return scores[i] > scores[j] })
	maxScore := scores[0]
	topN := min(3, len(scores))
	var topSum float64
	for i := 0; i < topN; i++ {
		topSum += scores[i]
	}
	avgTop := topSum / float64(topN)

	certRatio := 0.0
	if totalObjects > 0 {
		certRatio = float64(certifiedCount) / float64(totalObjects)
	}

	score := 0.55*maxScore + 0.30*avgTop + 0.15*certRatio
	if !joinConnected {
		score *= 0.72
	}
	if hasBlocked {
		score *= 0.65
	}
	if hasUncompiled {
		score *= 0.85
	}
	return roundConfidence(clamp01(score))
}

func (c *AnswerabilityChecker) maybeExplainWithLLM(
	ctx context.Context,
	req CheckAnswerableRequest,
	db *types.OntologyDatabase,
	res *CheckAnswerableResult,
) {
	if !req.UseLLM || c.chatLoader == nil || db == nil {
		return
	}
	modelID := strings.TrimSpace(db.FastChatModelID)
	if modelID == "" {
		modelID = strings.TrimSpace(db.ChatModelID)
	}
	if modelID == "" {
		return
	}

	modelCtx := ensureTenantContext(ctx, req.TenantID)
	llm, err := c.chatLoader.GetChatModel(modelCtx, modelID)
	if err != nil || llm == nil {
		if strings.TrimSpace(db.FastChatModelID) != "" && strings.TrimSpace(db.ChatModelID) != "" &&
			strings.TrimSpace(db.FastChatModelID) != strings.TrimSpace(db.ChatModelID) {
			llm, err = c.chatLoader.GetChatModel(modelCtx, strings.TrimSpace(db.ChatModelID))
		}
		if err != nil || llm == nil {
			logger.Warnf(ctx, "[OntologyAnswerable] load chat model failed, falling back to deterministic reason: %v", err)
			return
		}
	}

	payload, _ := json.Marshal(map[string]any{
		"question":        req.Question,
		"status":          res.Status,
		"confidence":      res.Confidence,
		"matched_terms":   res.MatchedTerms,
		"matched_tables":  res.MatchedTables,
		"matched_metrics": res.MatchedSQLAttributes,
		"join_connected":  res.JoinConnected,
		"join_paths":      res.JoinPaths,
		"blocked_columns": res.BlockedColumns,
		"default_reason":  res.Reason,
	})

	callCtx, cancel := context.WithTimeout(ctx, c.llmTimeout)
	defer cancel()

	resp, err := llm.Chat(callCtx, []chat.Message{
		{
			Role: "system",
			Content: "You summarize database answerability pre-check results concisely in the same language as the user question. " +
				"Return strict JSON: {\"reason\":\"...\",\"missing_concepts\":[\"...\"]}. Do not invent tables or fields not present in input.",
		},
		{Role: "user", Content: string(payload)},
	}, &chat.ChatOptions{Temperature: 0})
	if err != nil || resp == nil || strings.TrimSpace(resp.Content) == "" {
		logger.Warnf(ctx, "[OntologyAnswerable] LLM explanation failed, keeping deterministic reason: %v", err)
		return
	}

	raw := strings.TrimSpace(resp.Content)
	if start := strings.IndexByte(raw, '{'); start >= 0 {
		if end := strings.LastIndexByte(raw, '}'); end > start {
			raw = raw[start : end+1]
		}
	}
	var parsed struct {
		Reason          string   `json:"reason"`
		MissingConcepts []string `json:"missing_concepts"`
	}
	if unmarshalErr := json.Unmarshal([]byte(raw), &parsed); unmarshalErr != nil {
		logger.Warnf(ctx, "[OntologyAnswerable] invalid LLM explanation JSON, keeping deterministic reason: %v", unmarshalErr)
		return
	}
	if trimmed := strings.TrimSpace(parsed.Reason); trimmed != "" {
		res.Reason = trimmed
		res.MissingConcepts = compactUniqueStrings(parsed.MissingConcepts)
		if res.MissingConcepts == nil {
			res.MissingConcepts = []string{}
		}
		res.LLMUsed = true
	}
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func roundConfidence(v float64) float64 {
	return math.Round(v*100) / 100
}

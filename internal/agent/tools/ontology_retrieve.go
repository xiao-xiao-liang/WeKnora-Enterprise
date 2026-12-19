package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology/retrieval"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// OntologyRetrieveInput 定义 ontology_retrieve 工具的输入参数。
type OntologyRetrieveInput struct {
	Query      string   `json:"query" jsonschema:"Natural language keywords, business terms, or exact quoted table/column names (e.g. 'CDSCode') to look up. May be empty only when purpose='information' to list catalog overview."`
	Kinds      []string `json:"kinds,omitempty" jsonschema:"Optional filter: subset of ['term', 'attribute', 'definition']. Omit to search all."`
	Purpose    string   `json:"purpose,omitempty" jsonschema:"'sql' (default, returns tables/columns/join paths for writing SQL) or 'information' (returns business term definitions and metric formulas)."`
	DatabaseID string   `json:"database_id,omitempty" jsonschema:"Optional target database ID when multiple business databases are bound."`
}

var ontologyRetrieveBase = BaseTool{
	name: ToolOntologyRetrieve,
	description: `Search bound business database ontology (tables, columns, sample values, date formats, join paths, business terms, and SQL metric definitions).
Call this BEFORE writing any SQL so you know exact table/column names, join keys, and stored literal values.
- Use purpose="sql" (default) when preparing to write SQL.
- Use purpose="information" for conceptual definitions or metric formulas without running SQL.`,
	schema: utils.GenerateSchema[OntologyRetrieveInput](),
}

// OntologyRetrieveTool 实现 ReAct 问数的在线混合检索与图扩展工具。
type OntologyRetrieveTool struct {
	BaseTool
	state     *OntologyTurnState
	retriever OntologyRetriever
}

// NewOntologyRetrieveTool 创建 ontology_retrieve 工具实例。
func NewOntologyRetrieveTool(state *OntologyTurnState, retriever OntologyRetriever) *OntologyRetrieveTool {
	return &OntologyRetrieveTool{
		BaseTool:  ontologyRetrieveBase,
		state:     state,
		retriever: retriever,
	}
}

// Execute 执行确定性混合检索并将已展示表与 Join 路线同步至请求级状态机。
func (t *OntologyRetrieveTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if t == nil || t.state == nil {
		return toolFailure("ontology_retrieve: turn state is not initialized"), nil
	}
	if t.retriever == nil {
		return toolFailure("ontology_retrieve: ontology retriever is unavailable"), nil
	}

	var input OntologyRetrieveInput
	if err := json.Unmarshal(args, &input); err != nil {
		return toolFailure(fmt.Sprintf("invalid arguments for ontology_retrieve: %v", err)), nil
	}

	purpose := strings.ToLower(strings.TrimSpace(input.Purpose))
	if purpose == "" {
		purpose = retrieval.PurposeSQL
	}
	if purpose != retrieval.PurposeSQL && purpose != retrieval.PurposeInformation {
		return toolFailure(fmt.Sprintf("invalid purpose %q: expected 'sql' or 'information'", input.Purpose)), nil
	}

	query := strings.TrimSpace(input.Query)
	if purpose == retrieval.PurposeSQL && query == "" {
		return toolFailure("query cannot be empty when purpose='sql'; specify table names, column names, or business keywords"), nil
	}

	dbIDs, err := t.state.ResolveRetrieveDatabaseIDs(input.DatabaseID)
	if err != nil {
		return toolFailure(err.Error()), nil
	}

	callKey := buildRetrieveCallKey(dbIDs, purpose, input.Kinds, query)
	if t.state.HasCompletedCall(callKey) {
		return toolFailure("duplicate ontology_retrieve call with identical parameters; use the tables/definitions already shown or refine your query with different keywords"), nil
	}

	seenTables, joinedPairs, extraQuoted := t.state.SnapshotRetrieveContext(dbIDs)
	logger.Infof(ctx, "[Tool][OntologyRetrieve] tenant=%d dbs=%v purpose=%s query=%q",
		t.state.TenantID, dbIDs, purpose, query)

	res, err := t.retriever.Retrieve(ctx, retrieval.RetrieveRequest{
		TenantID:         t.state.TenantID,
		DatabaseIDs:      dbIDs,
		Query:            query,
		Kinds:            input.Kinds,
		Purpose:          purpose,
		ExtraQuotedTexts: extraQuoted,
		SeenTables:       seenTables,
		AlreadyJoined:    joinedPairs,
	})
	if err != nil {
		return toolFailure(fmt.Sprintf("ontology retrieval failed: %v", err)), nil
	}
	if res == nil {
		return toolFailure("ontology retrieval returned no result"), nil
	}

	t.state.RecordRetrieveResult(purpose, res)
	t.state.MarkCallCompleted(callKey)

	output := res.Text
	data := map[string]any{
		"purpose":           purpose,
		"database_ids":      dbIDs,
		"shown_table_names": res.ShownTableNames,
		"used_terms":        res.UsedTerms,
		"sql_budget_left":   t.state.SQLBudgetRemaining(),
	}
	if isZeroHitRetrieveResult(query, res) {
		const hint = "No matching tables, terms, or metrics were found in the bound business databases. Politely tell the user that the current data scope does not cover this question instead of guessing table/column names or retrying endlessly."
		if strings.TrimSpace(output) != "" {
			output += "\n\n"
		}
		output += "[unanswerable_hint] " + hint
		data["unanswerable_hint"] = hint
	}

	return &types.ToolResult{
		Success: true,
		Output:  output,
		Data:    data,
	}, nil
}

func isZeroHitRetrieveResult(query string, res *retrieval.RetrieveResult) bool {
	if strings.TrimSpace(query) == "" || res == nil {
		return false
	}
	if len(res.ShownTableNames) > 0 || len(res.TableDetails) > 0 || len(res.UsedTerms) > 0 {
		return false
	}
	if sr := res.SearchResult; sr != nil {
		if len(sr.Hits) > 0 || len(sr.Tables) > 0 || len(sr.Terms) > 0 || len(sr.SQLAttributes) > 0 {
			return false
		}
	}
	return true
}

func buildRetrieveCallKey(dbIDs []string, purpose string, kinds []string, query string) string {
	normKinds := make([]string, 0, len(kinds))
	for _, k := range kinds {
		if t := strings.ToLower(strings.TrimSpace(k)); t != "" {
			normKinds = append(normKinds, t)
		}
	}
	sort.Strings(normKinds)
	return "retrieve\x00" + strings.Join(dbIDs, ",") + "\x00" + purpose + "\x00" + strings.Join(normKinds, ",") + "\x00" + strings.ToLower(query)
}

func toolFailure(msg string) *types.ToolResult {
	return &types.ToolResult{
		Success: false,
		Output:  msg,
		Error:   msg,
	}
}

package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

const (
	maxPreviewRowsInText = 30
	maxPreviewTextChars  = 6000
)

// OntologyRunSQLInput 定义 ontology_run_sql 工具的输入参数。
type OntologyRunSQLInput struct {
	DatabaseID string `json:"database_id,omitempty" jsonschema:"Target business database ID. Optional when exactly one database is bound."`
	SQL        string `json:"sql" jsonschema:"Single read-only SELECT (or WITH ... SELECT) SQL query to execute for verification or probing distinct values."`
}

var ontologyRunSQLBase = BaseTool{
	name: ToolOntologyRunSQL,
	description: `Run a read-only SELECT query against a bound business database to inspect distinct values, verify joins, or test a draft query before calling ontology_submit.
All tables referenced in the SQL must have been retrieved via ontology_retrieve first. Returns up to 100 rows.`,
	schema: utils.GenerateSchema[OntologyRunSQLInput](),
}

// OntologyRunSQLTool 实现 ReAct 问数的只读试跑工具。
type OntologyRunSQLTool struct {
	BaseTool
	state    *OntologyTurnState
	executor OntologySQLExecutor
}

// NewOntologyRunSQLTool 创建 ontology_run_sql 工具实例。
func NewOntologyRunSQLTool(state *OntologyTurnState, executor OntologySQLExecutor) *OntologyRunSQLTool {
	return &OntologyRunSQLTool{
		BaseTool: ontologyRunSQLBase,
		state:    state,
		executor: executor,
	}
}

// Execute 依次执行方言只读校验、目录防幻觉与已见表校验、扣减预算并在只读事务中执行 SQL。
func (t *OntologyRunSQLTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if t == nil || t.state == nil {
		return toolFailure("ontology_run_sql: turn state is not initialized"), nil
	}
	if t.executor == nil {
		return toolFailure("ontology_run_sql: SQL executor is unavailable"), nil
	}

	var input OntologyRunSQLInput
	if err := json.Unmarshal(args, &input); err != nil {
		return toolFailure(fmt.Sprintf("invalid arguments for ontology_run_sql: %v", err)), nil
	}

	dbMeta, err := t.state.ResolveDatabaseID(input.DatabaseID)
	if err != nil {
		return toolFailure(err.Error()), nil
	}

	rawSQL := strings.TrimSpace(input.SQL)
	if rawSQL == "" {
		return toolFailure("sql cannot be empty"), nil
	}

	validated, guardErr := validateSQLBeforeExec(ctx, t.state, t.executor, dbMeta, rawSQL)
	if guardErr != "" {
		return toolFailure(guardErr), nil
	}
	parsed := validated.parsed

	canonical := parsed.CanonicalSQL()
	callKey := "run_sql\x00" + dbMeta.ID + "\x00" + canonical
	if t.state.HasCompletedCall(callKey) {
		return toolFailure("duplicate ontology_run_sql call for the exact same SQL; reuse the previous result or call ontology_submit directly"), nil
	}

	if err := t.state.ConsumeSQLBudget(); err != nil {
		return toolFailure(err.Error()), nil
	}

	conn, err := t.executor.OpenConnector(ctx, t.state.TenantID, dbMeta.ID)
	if err != nil {
		return toolFailure(fmt.Sprintf("failed to open database connector: %v", err)), nil
	}
	defer func() { _ = conn.Close() }()

	maxRows := t.state.MaxRunRows
	if maxRows <= 0 {
		maxRows = DefaultOntologyMaxRunRows
	}
	timeout := t.state.QueryTimeout
	if timeout <= 0 {
		timeout = DefaultOntologyQueryTimeout
	}

	logger.Infof(ctx, "[Tool][OntologyRunSQL] tenant=%d db=%s dialect=%s budget_left=%d",
		t.state.TenantID, dbMeta.ID, dbMeta.Dialect, t.state.SQLBudgetRemaining())

	res, err := conn.ExecuteReadOnly(ctx, rawSQL, timeout, maxRows)
	if err != nil {
		return toolFailure(fmt.Sprintf("SQL execution failed: %v", err)), nil
	}
	if res == nil {
		res = &connector.QueryResult{Columns: []string{}, Rows: []map[string]any{}}
	}
	res, maskedCols := sqlguard.ApplyPIIMaskingWithResult(res, validated.piiRes)

	t.state.SetLastRunResult(dbMeta.ID, canonical, res)
	t.state.MarkCallCompleted(callKey)

	outputText := formatQueryResultPreview(dbMeta, res, t.state.SQLBudgetRemaining())
	if len(maskedCols) > 0 {
		outputText += fmt.Sprintf("\nNote: Sensitive PII columns were automatically masked: %s.", strings.Join(maskedCols, ", "))
	}

	return &types.ToolResult{
		Success: true,
		Output:  outputText,
		Data: map[string]any{
			"database_id":     dbMeta.ID,
			"database_name":   dbMeta.Name,
			"dialect":         dbMeta.Dialect,
			"sql":             rawSQL,
			"columns":         res.Columns,
			"rows":            res.Rows,
			"row_count":       res.RowCount,
			"truncated":       res.Truncated,
			"masked_columns":  maskedCols,
			"sql_budget_left": t.state.SQLBudgetRemaining(),
		},
	}, nil
}

type validatedSQLRequest struct {
	parsed   *sqlguard.ParsedQuery
	catalog  sqlguard.Catalog
	profiles sqlguard.KeyProfileLookup
	piiRes   sqlguard.PIIResult
}

// validateSQLBeforeExec 为 ontology_run_sql 与 ontology_submit 共用：
// 执行 AST 只读校验、目录防幻觉、列名模糊纠偏、本轮已见表校验与 PII 阻断/血缘分析（拦截不消耗 SQL 预算）。
func validateSQLBeforeExec(
	ctx context.Context,
	state *OntologyTurnState,
	executor OntologySQLExecutor,
	dbMeta OntologyDatabaseMeta,
	rawSQL string,
) (validatedSQLRequest, string) {
	dialect, err := sqlguard.NormalizeDialect(dbMeta.Dialect)
	if err != nil {
		return validatedSQLRequest{}, fmt.Sprintf("unsupported database dialect %q: %v", dbMeta.Dialect, err)
	}

	roRes := sqlguard.CheckReadOnly(dialect, rawSQL)
	if !roRes.Valid() {
		return validatedSQLRequest{}, strings.Join(roRes.Problems, "\n")
	}

	catalog, profiles, piiPolicies, err := state.LoadOrGetCatalogProfilesAndPII(ctx, executor, dbMeta.ID)
	if err != nil {
		return validatedSQLRequest{}, fmt.Sprintf("failed to load database catalog: %v", err)
	}

	seenSet := state.SeenTableSetSnapshot(dbMeta.ID)
	if catProblems := sqlguard.CheckCatalogQuery(roRes.Query, catalog, seenSet); len(catProblems) > 0 {
		return validatedSQLRequest{}, strings.Join(catProblems, "\n")
	}

	piiRes := sqlguard.CheckPII(roRes.Query, catalog, piiPolicies)
	if piiRes.Blocked {
		return validatedSQLRequest{}, piiRes.BlockReason
	}

	return validatedSQLRequest{
		parsed:   roRes.Query,
		catalog:  catalog,
		profiles: profiles,
		piiRes:   piiRes,
	}, ""
}

func formatQueryResultPreview(dbMeta OntologyDatabaseMeta, res *connector.QueryResult, budgetLeft int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Database: %s (%s) | Rows: %d", dbMeta.Name, dbMeta.Dialect, res.RowCount)
	if res.Truncated {
		b.WriteString(" (truncated)")
	}
	fmt.Fprintf(&b, " | SQL budget left: %d\n", budgetLeft)

	if len(res.Columns) == 0 {
		b.WriteString("(no columns)")
		return b.String()
	}
	if len(res.Rows) == 0 {
		b.WriteString("Columns: " + strings.Join(res.Columns, ", ") + "\n(0 rows returned)")
		return b.String()
	}

	limit := len(res.Rows)
	if limit > maxPreviewRowsInText {
		limit = maxPreviewRowsInText
	}
	b.WriteString("| " + strings.Join(res.Columns, " | ") + " |\n")
	sep := make([]string, len(res.Columns))
	for i := range sep {
		sep[i] = "---"
	}
	b.WriteString("| " + strings.Join(sep, " | ") + " |\n")

	for i := 0; i < limit; i++ {
		row := res.Rows[i]
		vals := make([]string, len(res.Columns))
		for j, col := range res.Columns {
			vals[j] = formatPreviewCell(row[col])
		}
		b.WriteString("| " + strings.Join(vals, " | ") + " |\n")
		if utf8.RuneCountInString(b.String()) >= maxPreviewTextChars {
			fmt.Fprintf(&b, "... preview truncated at %d characters (%d total rows returned)", maxPreviewTextChars, res.RowCount)
			return b.String()
		}
	}
	if len(res.Rows) > limit {
		fmt.Fprintf(&b, "... %d more rows omitted in text preview", len(res.Rows)-limit)
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatPreviewCell(v any) string {
	if v == nil {
		return "NULL"
	}
	s := strings.ReplaceAll(fmt.Sprint(v), "\n", " ")
	s = strings.ReplaceAll(s, "|", "\\|")
	if utf8.RuneCountInString(s) > 120 {
		runes := []rune(s)
		return string(runes[:119]) + "…"
	}
	return s
}

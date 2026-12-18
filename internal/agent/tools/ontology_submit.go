package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/ontology/viz"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// OntologySubmitInput 定义 ontology_submit 工具的输入参数。
type OntologySubmitInput struct {
	DatabaseID  string            `json:"database_id,omitempty" jsonschema:"Target business database ID. Optional when exactly one database is bound (or when answering a pure conceptual question after purpose='information' retrieval)."`
	SQL         string            `json:"sql,omitempty" jsonschema:"Final verified SELECT SQL query. Leave empty ONLY when answering purely from ontology_retrieve(purpose='information')."`
	Response    string            `json:"response" jsonschema:"Summarize the findings in prose. The UI renders charts and tables separately."`
	Chart       *viz.ChartMapping `json:"chart,omitempty" jsonschema:"For visualization requests, map SQL result columns to an ECharts chart. Omit for automatic selection."`
	Assumptions []string          `json:"assumptions,omitempty" jsonschema:"Optional explicit assumptions or caveats made while interpreting the question or filters."`
}

var ontologySubmitBase = BaseTool{
	name: ToolOntologySubmit,
	description: `Submit the final answer for a business database question.
- For data/metric queries: pass the final SQL. It runs read-only safety, catalog, join-fanout, and empty-result checks and reuses the last matching ontology_run_sql result when identical.
- For charts, pass a column mapping such as chart={"type":"line","x_field":"month","y_fields":["sales"]}. The UI plots the query results directly. Never draw ASCII charts.
- For conceptual/definition questions answered via ontology_retrieve(purpose="information"): sql may be empty.`,
	schema: utils.GenerateSchema[OntologySubmitInput](),
}

// OntologySubmitTool 实现 ReAct 问数的最终提交与全链路护栏/可视化工具。
type OntologySubmitTool struct {
	BaseTool
	state    *OntologyTurnState
	executor OntologySQLExecutor
	planner  viz.Planner
}

// NewOntologySubmitTool 创建 ontology_submit 工具实例（planner 为 nil 时跳过图表推荐，不影响提交）。
func NewOntologySubmitTool(
	state *OntologyTurnState,
	executor OntologySQLExecutor,
	planner viz.Planner,
) *OntologySubmitTool {
	return &OntologySubmitTool{
		BaseTool: ontologySubmitBase,
		state:    state,
		executor: executor,
		planner:  planner,
	}
}

// Execute 执行最终提交检查、只读执行（或缓存复用）、空结果探针、图表推荐与结构化结果封装。
func (t *OntologySubmitTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if t == nil || t.state == nil {
		return toolFailure("ontology_submit: turn state is not initialized"), nil
	}

	var input OntologySubmitInput
	if err := json.Unmarshal(args, &input); err != nil {
		return toolFailure(fmt.Sprintf("invalid arguments for ontology_submit: %v", err)), nil
	}

	responseText := strings.TrimSpace(input.Response)
	if responseText == "" {
		return toolFailure("response cannot be empty"), nil
	}

	rawSQL := strings.TrimSpace(input.SQL)
	assumptions := normalizeAssumptions(input.Assumptions)
	usedTerms := t.state.UsedTermsSnapshot()

	// 分支 1：纯信息咨询模式（允许 sql 为空，但必须先执行过 purpose="information" 检索）。
	if rawSQL == "" {
		if !t.state.InformationRetrieved() {
			return toolFailure("sql is empty, but ontology_retrieve(purpose='information') has not been called yet; either retrieve information definitions or provide a verified SQL query"), nil
		}
		var dbMeta OntologyDatabaseMeta
		if strings.TrimSpace(input.DatabaseID) != "" {
			resolved, err := t.state.ResolveDatabaseID(input.DatabaseID)
			if err != nil {
				return toolFailure(err.Error()), nil
			}
			dbMeta = resolved
		} else {
			dbMeta, _ = t.resolveOptionalMeta("")
		}
		return buildSubmitSuccessResult(dbMeta, "", nil, nil, responseText, usedTerms, assumptions), nil
	}

	// 分支 2：数据问数模式（必须完成全部 AST 护栏与只读执行检查）。
	if t.executor == nil {
		return toolFailure("ontology_submit: SQL executor is unavailable"), nil
	}

	dbMeta, err := t.state.ResolveDatabaseID(input.DatabaseID)
	if err != nil {
		return toolFailure(err.Error()), nil
	}

	validated, guardErr := validateSQLBeforeExec(ctx, t.state, t.executor, dbMeta, rawSQL)
	if guardErr != "" {
		return toolFailure(guardErr), nil
	}
	parsed, catalog, profiles := validated.parsed, validated.catalog, validated.profiles

	// Join 扇出（Fanout）膨胀检测：同库同一规范化 SQL 最多拦截 1 次，二次提交放行。
	if fanoutErr := t.state.CheckFanoutSubmit(dbMeta.ID, parsed, catalog, profiles); fanoutErr != "" {
		return toolFailure(fanoutErr), nil
	}

	canonical := parsed.CanonicalSQL()
	var res *connector.QueryResult
	var maskedCols []string
	var reusedHeldEmpty bool

	if held := t.state.HeldEmptyResult(dbMeta.ID, parsed); held != nil {
		res = held
		reusedHeldEmpty = true
		maskedCols = sqlguard.MatchedMaskColumns(res, validated.piiRes)
	} else if cached, ok := t.state.GetLastRunResult(dbMeta.ID, canonical); ok {
		res = cached
		maskedCols = sqlguard.MatchedMaskColumns(res, validated.piiRes)
	} else {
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

		logger.Infof(ctx, "[Tool][OntologySubmit] executing final SQL tenant=%d db=%s dialect=%s",
			t.state.TenantID, dbMeta.ID, dbMeta.Dialect)

		execRes, err := conn.ExecuteReadOnly(ctx, rawSQL, timeout, maxRows)
		if err != nil {
			return toolFailure(fmt.Sprintf("SQL execution failed: %v", err)), nil
		}
		if execRes == nil {
			execRes = &connector.QueryResult{Columns: []string{}, Rows: []map[string]any{}}
		}
		res, maskedCols = sqlguard.ApplyPIIMaskingWithResult(execRes, validated.piiRes)
		t.state.SetLastRunResult(dbMeta.ID, canonical, res)
	}

	if len(maskedCols) > 0 {
		assumptions = normalizeAssumptions(append(
			assumptions,
			fmt.Sprintf("Sensitive PII columns were automatically masked: %s", strings.Join(maskedCols, ", ")),
		))
	}

	// 空结果自动滤值探针（同 SQL 最多拦截 1 次；若结果复用了前次被拦截暂存结果则不再重复探针）。
	if !reusedHeldEmpty {
		var probeConn connector.Connector
		probeExec := &lazyConnectorExecutor{
			open: func(pCtx context.Context) (connector.Connector, error) {
				if probeConn != nil {
					return probeConn, nil
				}
				c, openErr := t.executor.OpenConnector(pCtx, t.state.TenantID, dbMeta.ID)
				if openErr != nil {
					return nil, openErr
				}
				probeConn = c
				return probeConn, nil
			},
			dialect: dbMeta.Dialect,
		}
		probeRejection := t.state.ProbeEmptyResult(ctx, dbMeta.ID, parsed, res, catalog, probeExec)
		if probeConn != nil {
			_ = probeConn.Close()
		}
		if probeRejection != "" {
			return toolFailure(probeRejection), nil
		}
	}

	// 图表推荐（严格软失败：绝不中断结果与表格返回）。
	var chartSpec *viz.ChartSpec
	if t.planner != nil && len(res.Columns) > 0 && len(res.Rows) > 0 {
		question := t.state.Question
		if question == "" {
			question = responseText
		}
		planned, planErr := t.planner.PlanChart(ctx, viz.PlanRequest{
			Question: question,
			SQL:      rawSQL,
			Columns:  res.Columns,
			Rows:     res.Rows,
			Chart:    input.Chart,
		})
		if planErr == nil && planned != nil {
			chartSpec = planned
		}
	}

	return buildSubmitSuccessResult(dbMeta, rawSQL, res, chartSpec, responseText, usedTerms, assumptions), nil
}

func (t *OntologySubmitTool) resolveOptionalMeta(requested string) (OntologyDatabaseMeta, bool) {
	if meta, err := t.state.ResolveDatabaseID(requested); err == nil {
		return meta, true
	}
	if len(t.state.DatabaseIDs) > 0 {
		if meta, ok := t.state.Databases[t.state.DatabaseIDs[0]]; ok {
			return meta, true
		}
	}
	return OntologyDatabaseMeta{}, false
}

func buildSubmitSuccessResult(
	dbMeta OntologyDatabaseMeta,
	sqlText string,
	res *connector.QueryResult,
	chartSpec *viz.ChartSpec,
	responseText string,
	usedTerms []string,
	assumptions []string,
) *types.ToolResult {
	columns := []string{}
	rows := []map[string]any{}
	rowCount := 0
	truncated := false
	if res != nil {
		if res.Columns != nil {
			columns = res.Columns
		}
		if res.Rows != nil {
			rows = res.Rows
		}
		rowCount = res.RowCount
		truncated = res.Truncated
	}
	if usedTerms == nil {
		usedTerms = []string{}
	}
	if assumptions == nil {
		assumptions = []string{}
	}

	var output strings.Builder
	output.WriteString(responseText)
	if sqlText != "" {
		fmt.Fprintf(&output, "\n\nSQL (%s): %s\nRows returned: %d", dbMeta.Dialect, sqlText, rowCount)
		if truncated {
			output.WriteString(" (truncated)")
		}
		if chartSpec != nil {
			fmt.Fprintf(&output, "\nChart: %s (%s). The UI displays it with the answer. Summarize the findings in prose.", chartSpec.Type, chartSpec.Title)
		} else {
			output.WriteString("\nThe UI displays a data table only. Do not draw a text chart.")
		}
	}

	return &types.ToolResult{
		Success: true,
		Output:  output.String(),
		Data: map[string]any{
			"display_type":  OntologyDisplayTypeQueryResult,
			"database_id":   dbMeta.ID,
			"database_name": dbMeta.Name,
			"dialect":       dbMeta.Dialect,
			"sql":           sqlText,
			"columns":       columns,
			"rows":          rows,
			"row_count":     rowCount,
			"truncated":     truncated,
			"chart_spec":    chartSpec,
			"used_terms":    usedTerms,
			"assumptions":   assumptions,
		},
	}
}

func normalizeAssumptions(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, a := range in {
		trimmed := strings.TrimSpace(a)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

// lazyConnectorExecutor 延迟打开探针所需只读连接，仅在存在待探针的字面量过滤谓词时才真正建连。
type lazyConnectorExecutor struct {
	open    func(ctx context.Context) (connector.Connector, error)
	dialect string
}

func (l *lazyConnectorExecutor) Dialect() string { return l.dialect }

func (l *lazyConnectorExecutor) ExecuteReadOnly(
	ctx context.Context,
	query string,
	timeout time.Duration,
	maxRows int,
) (*connector.QueryResult, error) {
	conn, err := l.open(ctx)
	if err != nil {
		return nil, err
	}
	return conn.ExecuteReadOnly(ctx, query, timeout, maxRows)
}

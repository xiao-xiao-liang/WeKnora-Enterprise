package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/ontology/viz"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type stubDataAnalysisVizPlanner struct {
	calls   int
	lastReq viz.PlanRequest
	spec    *viz.ChartSpec
	err     error
}

func (p *stubDataAnalysisVizPlanner) PlanChart(_ context.Context, req viz.PlanRequest) (*viz.ChartSpec, error) {
	p.calls++
	p.lastReq = req
	if p.err != nil {
		return nil, p.err
	}
	return p.spec, nil
}

type stubDataAnalysisVizChat struct {
	prompts []string
	replies []string
}

func (c *stubDataAnalysisVizChat) Chat(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	if len(messages) > 0 {
		c.prompts = append(c.prompts, messages[len(messages)-1].Content)
	}
	idx := len(c.prompts) - 1
	if idx < 0 || idx >= len(c.replies) {
		return nil, errors.New("unexpected chat call")
	}
	return &types.ChatResponse{Content: c.replies[idx]}, nil
}
func (c *stubDataAnalysisVizChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not implemented")
}
func (c *stubDataAnalysisVizChat) GetModelName() string { return "stub-da-viz-chat" }
func (c *stubDataAnalysisVizChat) GetModelID() string   { return "stub-da-viz-id" }

func newTestDataAnalysisFixture(t *testing.T, title, fileName string, csvLines ...string) (*DataAnalysisTool, *types.Knowledge) {
	t.Helper()
	db := newTestDuckDB(t)
	csvPath := writeCSV(t, fileName, csvLines...)
	knowledge := &types.Knowledge{
		ID:       "doc-viz-1",
		Title:    title,
		FileName: fileName,
		FileType: "csv",
		FilePath: csvPath,
	}
	kSvc := &mapKnowledgeService{docs: map[string]*types.Knowledge{knowledge.ID: knowledge}}
	fSvc := &diskFileService{}
	tool := NewDataAnalysisTool(nil, kSvc, nil, fSvc, db, "sess-viz-test")
	return tool, knowledge
}

func TestDataAnalysisTool_VizIntegrationAndBackwardCompat(t *testing.T) {
	ctx := context.Background()

	t.Run("typed_rows_explicit_chart_and_legacy_fields", func(t *testing.T) {
		tool, knowledge := newTestDataAnalysisFixture(t, "Q1 Sales Report", "q1_sales.csv",
			"region,amount",
			"East,120.5",
			"West,80",
			"North,200",
		)
		planner := &stubDataAnalysisVizPlanner{
			spec: &viz.ChartSpec{Type: "line", Title: "should not be called"},
		}
		tool.WithVizPlanner(planner)

		// 1. Explicit bar chart skips planner and preserves legacy + new fields.
		barArgs, err := json.Marshal(DataAnalysisInput{
			KnowledgeID: knowledge.ID,
			SQL:         `SELECT "region", CAST("amount" AS DOUBLE) AS "total_amount" FROM dataset ORDER BY "region"`,
			Chart: &viz.ChartMapping{
				ChartType: "bar",
				Title:     "Sales by Region",
				XField:    "region",
				YFields:   []string{"total_amount"},
			},
		})
		require.NoError(t, err)

		res, err := tool.Execute(ctx, barArgs)
		require.NoError(t, err)
		require.True(t, res.Success)
		require.Zero(t, planner.calls, "explicit chart mapping must bypass planner")
		require.Equal(t, ToolDataAnalysis, res.Data["display_type"])
		require.Equal(t, "duckdb", res.Data["dialect"])
		require.Equal(t, "Q1 Sales Report", res.Data["database_name"])
		require.Equal(t, res.Data["query"], res.Data["sql"])
		require.Equal(t, "sess-viz-test", res.Data["session_id"])
		require.Equal(t, []string{"region", "total_amount"}, res.Data["columns"])
		require.Equal(t, 3, res.Data["row_count"])
		require.Equal(t, false, res.Data["truncated"])

		rows, ok := res.Data["rows"].([]map[string]any)
		require.True(t, ok)
		require.Len(t, rows, 3)
		require.Equal(t, "East", rows[0]["region"])
		require.Equal(t, 120.5, rows[0]["total_amount"])

		spec, ok := res.Data["chart_spec"].(*viz.ChartSpec)
		require.True(t, ok)
		require.Equal(t, "bar", spec.Type)
		require.Equal(t, "Sales by Region", spec.Title)
		require.Equal(t, "region", spec.XField)
		require.Equal(t, []string{"total_amount"}, spec.YFields)

		// 2. Single-row explicit chart produces KPI card.
		kpiArgs, err := json.Marshal(DataAnalysisInput{
			KnowledgeID: knowledge.ID,
			SQL:         `SELECT COUNT(*) AS "cnt", SUM(CAST("amount" AS DOUBLE)) AS "sum_amount" FROM dataset`,
			Chart: &viz.ChartMapping{
				ChartType: "kpi",
				Title:     "Summary",
			},
		})
		require.NoError(t, err)

		kpiRes, err := tool.Execute(ctx, kpiArgs)
		require.NoError(t, err)
		require.True(t, kpiRes.Success)
		require.Zero(t, planner.calls)
		kpiSpec, ok := kpiRes.Data["chart_spec"].(*viz.ChartSpec)
		require.True(t, ok)
		require.Equal(t, "kpi", kpiSpec.Type)
		require.Len(t, kpiSpec.KPIs, 2)
		require.Equal(t, int64(3), kpiRes.Data["rows"].([]map[string]any)[0]["cnt"])
	})

	t.Run("planner_auto_chart_and_soft_degradation", func(t *testing.T) {
		tool, knowledge := newTestDataAnalysisFixture(t, "Orders", "orders.csv",
			"month,revenue",
			"2026-01,100",
			"2026-02,150",
		)
		okPlanner := &stubDataAnalysisVizPlanner{
			spec: &viz.ChartSpec{
				Type:    "line",
				Title:   "Monthly Revenue",
				XField:  "month",
				YFields: []string{"revenue"},
			},
		}
		tool.WithVizPlanner(okPlanner)

		args, err := json.Marshal(DataAnalysisInput{
			KnowledgeID: knowledge.ID,
			SQL:         `SELECT "month", CAST("revenue" AS DOUBLE) AS "revenue" FROM dataset ORDER BY "month"`,
		})
		require.NoError(t, err)

		res, err := tool.Execute(ctx, args)
		require.NoError(t, err)
		require.True(t, res.Success)
		require.Equal(t, 1, okPlanner.calls)
		spec, ok := res.Data["chart_spec"].(*viz.ChartSpec)
		require.True(t, ok)
		require.Equal(t, "line", spec.Type)

		// Planner failure degrades softly to table-only result.
		failPlanner := &stubDataAnalysisVizPlanner{err: errors.New("viz timeout")}
		tool.WithVizPlanner(failPlanner)
		resFail, err := tool.Execute(ctx, args)
		require.NoError(t, err)
		require.True(t, resFail.Success)
		require.Equal(t, 1, failPlanner.calls)
		_, hasSpec := resFail.Data["chart_spec"]
		require.False(t, hasSpec)
		require.Len(t, resFail.Data["rows"].([]map[string]any), 2)
	})

	t.Run("truncates_card_rows_at_200_preserving_total_row_count", func(t *testing.T) {
		lines := make([]string, 0, 206)
		lines = append(lines, "id,val")
		for i := 1; i <= 205; i++ {
			lines = append(lines, fmt.Sprintf("%d,%d", i, i*10))
		}
		tool, knowledge := newTestDataAnalysisFixture(t, "Big Table", "big.csv", lines...)

		args, err := json.Marshal(DataAnalysisInput{
			KnowledgeID: knowledge.ID,
			SQL:         `SELECT CAST("id" AS INTEGER) AS "id", CAST("val" AS INTEGER) AS "val" FROM dataset ORDER BY "id"`,
		})
		require.NoError(t, err)

		res, err := tool.Execute(ctx, args)
		require.NoError(t, err)
		require.True(t, res.Success)
		require.Equal(t, 205, res.Data["row_count"])
		require.Equal(t, true, res.Data["truncated"])
		require.Len(t, res.Data["rows"].([]map[string]any), DefaultDataAnalysisMaxCardRows)
	})

	t.Run("consistency_warnings_mirrored_to_assumptions", func(t *testing.T) {
		tool, knowledge := newTestDataAnalysisFixture(t, "Bad Total", "bad_total.csv",
			"region,sales",
			"East,100",
			"West,50",
			"Total,999",
		)

		args, err := json.Marshal(DataAnalysisInput{
			KnowledgeID: knowledge.ID,
			SQL:         `SELECT "region", CAST("sales" AS DOUBLE) AS "sales" FROM dataset`,
		})
		require.NoError(t, err)

		res, err := tool.Execute(ctx, args)
		require.NoError(t, err)
		require.True(t, res.Success)
		warnings, ok := res.Data["warnings"].([]string)
		require.True(t, ok)
		require.NotEmpty(t, warnings)
		require.Equal(t, warnings, res.Data["assumptions"])
	})

	t.Run("user_question_propagation_and_no_title_fallback", func(t *testing.T) {
		tool, knowledge := newTestDataAnalysisFixture(t, "Q1 Sales Report", "q1_sales.csv",
			"region,amount",
			"East,120.5",
			"West,80",
		)
		planner := &stubDataAnalysisVizPlanner{}
		tool.WithVizPlanner(planner)

		args, err := json.Marshal(DataAnalysisInput{
			KnowledgeID: knowledge.ID,
			SQL:         `SELECT "region", CAST("amount" AS DOUBLE) AS "total_amount" FROM dataset ORDER BY "region"`,
		})
		require.NoError(t, err)

		// 1. Neither WithQuestion nor context question -> empty (never document title).
		res, err := tool.Execute(ctx, args)
		require.NoError(t, err)
		require.True(t, res.Success)
		require.Equal(t, 1, planner.calls)
		require.Empty(t, planner.lastReq.Question)

		// 2. Context question fallback when tool.question is empty.
		res, err = tool.Execute(WithUserQuestion(ctx, "仅展示表格"), args)
		require.NoError(t, err)
		require.True(t, res.Success)
		require.Equal(t, 2, planner.calls)
		require.Equal(t, "仅展示表格", planner.lastReq.Question)

		// 3. Explicit WithQuestion takes precedence.
		tool.WithQuestion("请按地区统计销售额")
		res, err = tool.Execute(WithUserQuestion(ctx, "忽略的上下文问题"), args)
		require.NoError(t, err)
		require.True(t, res.Success)
		require.Equal(t, 3, planner.calls)
		require.Equal(t, "请按地区统计销售额", planner.lastReq.Question)
	})

	t.Run("real_planner_respects_table_only_and_chart_intents", func(t *testing.T) {
		tool, knowledge := newTestDataAnalysisFixture(t, "Q1 Sales Report", "q1_sales.csv",
			"region,amount",
			"East,120.5",
			"West,80",
			"North,200",
		)
		args, err := json.Marshal(DataAnalysisInput{
			KnowledgeID: knowledge.ID,
			SQL:         `SELECT "region", CAST("amount" AS DOUBLE) AS "total_amount" FROM dataset ORDER BY "region"`,
		})
		require.NoError(t, err)

		// 1. Table-only intent: decision prompt receives the real user question (not doc title) and yields no chart.
		tableChat := &stubDataAnalysisVizChat{
			replies: []string{`{"render_as":"table"}`},
		}
		tool.WithQuestion("仅展示表格，按地区统计销售额").
			WithVizPlanner(viz.NewLLMPlanner(tableChat, viz.DefaultPlanTimeout))

		tableRes, err := tool.Execute(ctx, args)
		require.NoError(t, err)
		require.True(t, tableRes.Success)
		require.Len(t, tableChat.prompts, 1)
		require.Contains(t, tableChat.prompts[0], "仅展示表格，按地区统计销售额")
		require.NotContains(t, tableChat.prompts[0], "Q1 Sales Report")
		_, hasSpec := tableRes.Data["chart_spec"]
		require.False(t, hasSpec)
		require.Len(t, tableRes.Data["rows"].([]map[string]any), 3)
		require.Equal(t, []string{"region", "total_amount"}, tableRes.Data["columns"])

		// 2. Explicit chart intent via natural-language question builds bar chart without LLM calls.
		unusedChat := &stubDataAnalysisVizChat{}
		tool.WithQuestion("用柱状图展示各地区销售额").
			WithVizPlanner(viz.NewLLMPlanner(unusedChat, viz.DefaultPlanTimeout))

		explicitRes, err := tool.Execute(ctx, args)
		require.NoError(t, err)
		require.True(t, explicitRes.Success)
		require.Empty(t, unusedChat.prompts)
		explicitSpec, ok := explicitRes.Data["chart_spec"].(*viz.ChartSpec)
		require.True(t, ok)
		require.Equal(t, viz.ChartTypeBar, explicitSpec.Type)
		require.Equal(t, "region", explicitSpec.XField)
		require.Equal(t, []string{"total_amount"}, explicitSpec.YFields)

		// 3. LLM-recommended chart intent receives the real user question and builds line chart.
		chartChat := &stubDataAnalysisVizChat{
			replies: []string{
				`{"render_as":"chart"}`,
				`{"type":"line","title":"地区销售额趋势","x_field":"region","y_fields":["total_amount"]}`,
			},
		}
		tool.WithQuestion("对比各地区销售额变化趋势").
			WithVizPlanner(viz.NewLLMPlanner(chartChat, viz.DefaultPlanTimeout))

		chartRes, err := tool.Execute(ctx, args)
		require.NoError(t, err)
		require.True(t, chartRes.Success)
		require.Len(t, chartChat.prompts, 2)
		require.Contains(t, chartChat.prompts[0], "对比各地区销售额变化趋势")
		require.NotContains(t, chartChat.prompts[0], "Q1 Sales Report")
		chartSpec, ok := chartRes.Data["chart_spec"].(*viz.ChartSpec)
		require.True(t, ok)
		require.Equal(t, viz.ChartTypeLine, chartSpec.Type)
		require.Equal(t, "地区销售额趋势", chartSpec.Title)
		require.Equal(t, "region", chartSpec.XField)
		require.Equal(t, []string{"total_amount"}, chartSpec.YFields)
	})
}

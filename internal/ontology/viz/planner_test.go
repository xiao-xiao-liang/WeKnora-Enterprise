package viz

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type stubVizChat struct {
	calls int
	fn    func(ctx context.Context, callIdx int, messages []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error)
}

func (s *stubVizChat) Chat(ctx context.Context, messages []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error) {
	s.calls++
	if s.fn == nil {
		return nil, nil
	}
	return s.fn(ctx, s.calls, messages, opts)
}

func (s *stubVizChat) ChatStream(ctx context.Context, messages []chat.Message, opts *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not implemented")
}

func (s *stubVizChat) GetModelName() string { return "stub-viz-model" }
func (s *stubVizChat) GetModelID() string   { return "stub-viz-id" }

func newTwoStepStubChat(decisionJSON, plotJSON string) *stubVizChat {
	return &stubVizChat{
		fn: func(ctx context.Context, callIdx int, messages []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error) {
			if callIdx == 1 {
				return &types.ChatResponse{Content: decisionJSON}, nil
			}
			return &types.ChatResponse{Content: plotJSON}, nil
		},
	}
}

func TestPlanChart_SingleRowForcesKPI(t *testing.T) {
	ctx := context.Background()

	// 模型错误地把单行结果推荐成 bar，应被强制转换为 kpi
	llm := newTwoStepStubChat(
		`{"render_as": "chart"}`,
		`{"type": "bar", "title": "华东区核心成交指标", "x_field": "region", "y_fields": ["gmv"], "y_format": "currency"}`,
	)

	spec, err := PlanChart(ctx, llm, PlanRequest{
		Question: "华东区本月成交总额和订单数是多少？",
		SQL:      "SELECT region, SUM(amount) AS gmv, COUNT(*) AS order_cnt FROM orders WHERE region='East' GROUP BY region",
		Columns:  []string{"region", "gmv", "order_cnt"},
		Rows: []map[string]any{
			{"region": "East", "gmv": 125430.5, "order_cnt": 820},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, spec)
	require.Equal(t, ChartTypeKPI, spec.Type)
	require.Equal(t, "华东区核心成交指标", spec.Title)
	require.Equal(t, "region: East", spec.Subtitle)
	require.Equal(t, []string{"gmv", "order_cnt"}, spec.YFields)
	require.Len(t, spec.KPIs, 2)
	require.Equal(t, KPIItem{Label: "gmv", Value: "125,430.50", RawValue: 125430.5}, spec.KPIs[0])
	require.Equal(t, KPIItem{Label: "order_cnt", Value: "820", RawValue: 820}, spec.KPIs[1])
	require.Equal(t, ValueFormatCurrency, spec.Options["y_format"])

	// 单行全为文本（无任何数值列）时软降级返回 nil, nil
	llmTextOnly := newTwoStepStubChat(
		`{"render_as": "chart"}`,
		`{"type": "kpi", "title": "Top Customer"}`,
	)
	specText, err := PlanChart(ctx, llmTextOnly, PlanRequest{
		Question: "谁是最新注册的客户？",
		Columns:  []string{"customer_name", "city"},
		Rows: []map[string]any{
			{"customer_name": "Alice", "city": "Shenzhen"},
		},
	})
	require.NoError(t, err)
	require.Nil(t, specText)
}

func TestPlanChart_MultiRowBarLinePieScatter(t *testing.T) {
	ctx := context.Background()

	// 1. 分组柱状图（兼容 grouped-bar / hue 与大小写列名归一）
	barLLM := newTwoStepStubChat(
		`{"render_as": "chart"}`,
		`{"plot_type": "grouped-bar", "title": "各区域按渠道销售额", "x": "REGION", "y": "revenue", "hue": "channel", "y_format": "currency"}`,
	)
	barSpec, err := PlanChart(ctx, barLLM, PlanRequest{
		Question: "对比各区域不同渠道销售额",
		Columns:  []string{"region", "channel", "revenue"},
		Rows: []map[string]any{
			{"region": "East", "channel": "Online", "revenue": 500},
			{"region": "East", "channel": "Store", "revenue": 300},
			{"region": "West", "channel": "Online", "revenue": 420},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, barSpec)
	require.Equal(t, ChartTypeBar, barSpec.Type)
	require.Equal(t, "region", barSpec.XField)
	require.Equal(t, []string{"revenue"}, barSpec.YFields)
	require.Equal(t, "channel", barSpec.SeriesField)
	require.Len(t, barSpec.Data, 3)

	// 2. 折线图（80 行序列数据自动保留末尾 60 行并注明 Last 60 of 80 rows）
	lineRows := make([]map[string]any, 0, 80)
	for i := 1; i <= 80; i++ {
		lineRows = append(lineRows, map[string]any{
			"day":    fmt.Sprintf("2026-01-%02d", i),
			"orders": i * 10,
		})
	}
	lineLLM := newTwoStepStubChat(
		`{"render_as": "chart"}`,
		`{"type": "line", "title": "每日订单趋势", "x_field": "day", "y_fields": ["orders"], "y_format": "number"}`,
	)
	lineSpec, err := PlanChart(ctx, lineLLM, PlanRequest{
		Question: "最近每日订单量变化趋势",
		Columns:  []string{"day", "orders"},
		Rows:     lineRows,
	})
	require.NoError(t, err)
	require.NotNil(t, lineSpec)
	require.Equal(t, ChartTypeLine, lineSpec.Type)
	require.Equal(t, "Last 60 of 80 rows", lineSpec.Subtitle)
	require.Len(t, lineSpec.Data, DefaultMaxChartRows)
	require.Equal(t, "2026-01-21", lineSpec.Data[0]["day"])
	require.Equal(t, "2026-01-80", lineSpec.Data[59]["day"])

	// 3. 饼图（合法正值放行；包含负值则软降级跳过）
	pieLLM := newTwoStepStubChat(
		`{"render_as": "chart"}`,
		`{"type": "pie", "title": "品类收入占比", "x_field": "category", "y_fields": ["gmv"], "y_format": "percent"}`,
	)
	pieSpec, err := PlanChart(ctx, pieLLM, PlanRequest{
		Question: "各品类收入占比",
		Columns:  []string{"category", "gmv"},
		Rows: []map[string]any{
			{"category": "Electronics", "gmv": 600},
			{"category": "Books", "gmv": 400},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, pieSpec)
	require.Equal(t, ChartTypePie, pieSpec.Type)

	pieNegLLM := newTwoStepStubChat(
		`{"render_as": "chart"}`,
		`{"type": "pie", "title": "利润占比", "x_field": "category", "y_fields": ["profit"]}`,
	)
	pieNegSpec, err := PlanChart(ctx, pieNegLLM, PlanRequest{
		Question: "各品类利润占比",
		Columns:  []string{"category", "profit"},
		Rows: []map[string]any{
			{"category": "A", "profit": 500},
			{"category": "B", "profit": -100},
		},
	})
	require.NoError(t, err)
	require.Nil(t, pieNegSpec)

	// 4. 散点图（双数值列放行；非数值 X 轴软降级跳过）
	scatterLLM := newTwoStepStubChat(
		`{"render_as": "chart"}`,
		`{"type": "scatter", "title": "价格与销量分布", "x_field": "price", "y_fields": ["qty"]}`,
	)
	scatterSpec, err := PlanChart(ctx, scatterLLM, PlanRequest{
		Question: "商品价格与销量相关性",
		Columns:  []string{"price", "qty"},
		Rows: []map[string]any{
			{"price": 19.9, "qty": 120},
			{"price": 49.9, "qty": 45},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, scatterSpec)
	require.Equal(t, ChartTypeScatter, scatterSpec.Type)

	scatterBadLLM := newTwoStepStubChat(
		`{"render_as": "chart"}`,
		`{"type": "scatter", "title": "无效散点", "x_field": "category", "y_fields": ["qty"]}`,
	)
	scatterBadSpec, err := PlanChart(ctx, scatterBadLLM, PlanRequest{
		Question: "商品类别与销量",
		Columns:  []string{"category", "qty"},
		Rows: []map[string]any{
			{"category": "A", "qty": 10},
			{"category": "B", "qty": 20},
		},
	})
	require.NoError(t, err)
	require.Nil(t, scatterBadSpec)
}

func TestPlanChart_DetailListingSkipsWithTable(t *testing.T) {
	ctx := context.Background()
	llm := newTwoStepStubChat(
		`{"render_as": "table"}`,
		`{"type": "bar", "title": "Should Not Be Called", "x_field": "order_no", "y_fields": ["amount"]}`,
	)

	spec, err := PlanChart(ctx, llm, PlanRequest{
		Question: "列出最近 10 笔订单明细，包括订单号、客户、金额、状态和创建时间",
		SQL:      "SELECT order_no, customer_name, amount, status, created_at FROM orders LIMIT 10",
		Columns:  []string{"order_no", "customer_name", "amount", "status", "created_at"},
		Rows: []map[string]any{
			{"order_no": "ORD-1", "customer_name": "Alice", "amount": 100, "status": "paid", "created_at": "2026-12-01"},
			{"order_no": "ORD-2", "customer_name": "Bob", "amount": 200, "status": "paid", "created_at": "2026-12-02"},
		},
	})
	require.NoError(t, err)
	require.Nil(t, spec)
	require.Equal(t, 1, llm.calls)
}

func TestPlanChart_SoftFailOnInvalidFieldsAndModelErrors(t *testing.T) {
	ctx := context.Background()
	sampleReq := PlanRequest{
		Question: "各城市订单数量",
		Columns:  []string{"city", "cnt"},
		Rows: []map[string]any{
			{"city": "Beijing", "cnt": 10},
			{"city": "Shanghai", "cnt": 25},
		},
	}

	// 1. 幻觉字段名（hallucinated_col 不存在） -> nil, nil
	hallucinationLLM := newTwoStepStubChat(
		`{"render_as": "chart"}`,
		`{"type": "bar", "title": "Cities", "x_field": "city", "y_fields": ["hallucinated_col"]}`,
	)
	spec, err := PlanChart(ctx, hallucinationLLM, sampleReq)
	require.NoError(t, err)
	require.Nil(t, spec)

	// 2. Y 字段为非数值文本 -> nil, nil
	nonNumericLLM := newTwoStepStubChat(
		`{"render_as": "chart"}`,
		`{"type": "bar", "title": "Invalid Y", "x_field": "city", "y_fields": ["city"]}`,
	)
	spec, err = PlanChart(ctx, nonNumericLLM, sampleReq)
	require.NoError(t, err)
	require.Nil(t, spec)

	// 3. 单系列柱状图数值完全相同（无对比意义） -> nil, nil
	constLLM := newTwoStepStubChat(
		`{"render_as": "chart"}`,
		`{"type": "bar", "title": "Flat", "x_field": "city", "y_fields": ["cnt"]}`,
	)
	spec, err = PlanChart(ctx, constLLM, PlanRequest{
		Question: "各城市订单数量",
		Columns:  []string{"city", "cnt"},
		Rows: []map[string]any{
			{"city": "Beijing", "cnt": 10},
			{"city": "Shanghai", "cnt": 10},
		},
	})
	require.NoError(t, err)
	require.Nil(t, spec)

	// 4. 空结果集 & nil LLM -> nil, nil
	spec, err = PlanChart(ctx, nil, sampleReq)
	require.NoError(t, err)
	require.Nil(t, spec)

	spec, err = PlanChart(ctx, hallucinationLLM, PlanRequest{Columns: []string{"city"}, Rows: nil})
	require.NoError(t, err)
	require.Nil(t, spec)

	// 5. 模型报错 & panic & 超时 -> 软降级返回 nil, nil
	errLLM := &stubVizChat{
		fn: func(ctx context.Context, callIdx int, messages []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error) {
			return nil, errors.New("upstream 503")
		},
	}
	spec, err = PlanChart(ctx, errLLM, sampleReq)
	require.NoError(t, err)
	require.Nil(t, spec)

	panicLLM := &stubVizChat{
		fn: func(ctx context.Context, callIdx int, messages []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error) {
			panic("unexpected nil deref")
		},
	}
	spec, err = PlanChart(ctx, panicLLM, sampleReq)
	require.NoError(t, err)
	require.Nil(t, spec)

	slowLLM := &stubVizChat{
		fn: func(ctx context.Context, callIdx int, messages []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	spec, err = PlanChart(ctx, slowLLM, PlanRequest{
		Question: sampleReq.Question,
		Columns:  sampleReq.Columns,
		Rows:     sampleReq.Rows,
		Timeout:  15 * time.Millisecond,
	})
	require.NoError(t, err)
	require.Nil(t, spec)

	// 6. 损坏 JSON -> nil, nil；带 <think> 与 Markdown 代码块及尾随逗号的 JSON -> 正常解析
	badJSONLLM := newTwoStepStubChat(`not valid json`, `{}`)
	spec, err = PlanChart(ctx, badJSONLLM, sampleReq)
	require.NoError(t, err)
	require.Nil(t, spec)

	wrappedLLM := newTwoStepStubChat(
		"<think>need chart</think>\n```json\n{\"render_as\": \"chart\",}\n```",
		"<think>pick bar</think>\n```json\n{\"type\": \"bar\", \"title\": \"各城市订单\", \"x_field\": \"city\", \"y_fields\": [\"cnt\"],}\n```",
	)
	spec, err = PlanChart(ctx, wrappedLLM, sampleReq)
	require.NoError(t, err)
	require.NotNil(t, spec)
	require.Equal(t, ChartTypeBar, spec.Type)
	require.Equal(t, "各城市订单", spec.Title)
}

func TestChartSpec_Validate(t *testing.T) {
	require.Equal(t, ChartTypeBar, NormalizeChartType("hbar"))
	require.Equal(t, ChartTypeBar, NormalizeChartType("grouped-bar"))
	require.Equal(t, ChartTypeLine, NormalizeChartType("area"))
	require.Equal(t, ChartTypePie, NormalizeChartType("donut"))
	require.Equal(t, "", NormalizeChartType("radar"))

	require.Equal(t, "—", FormatKPIValue(nil))
	require.Equal(t, "1,234,567", FormatKPIValue(1234567))
	require.Equal(t, "1,234.50", FormatKPIValue(json.Number("1234.5")))
	require.Equal(t, "-9,876.54", FormatKPIValue(-9876.543))

	cols := []string{"region", "channel", "gmv"}

	valid := &ChartSpec{
		Type:        ChartTypeBar,
		Title:       "GMV",
		XField:      "region",
		YFields:     []string{"gmv"},
		SeriesField: "channel",
	}
	require.NoError(t, valid.Validate(cols))

	// 缺失列 / 冲突列 / 饼图约束校验
	require.Error(t, (&ChartSpec{Type: ChartTypeBar, XField: "missing", YFields: []string{"gmv"}}).Validate(cols))
	require.Error(t, (&ChartSpec{Type: ChartTypeBar, XField: "region", YFields: []string{"gmv"}, SeriesField: "region"}).Validate(cols))
	require.Error(t, (&ChartSpec{Type: ChartTypePie, XField: "region", YFields: []string{"gmv"}, SeriesField: "channel"}).Validate(cols))
	require.Error(t, (&ChartSpec{Type: ChartTypeKPI, KPIs: nil}).Validate(cols))
	require.NoError(t, (&ChartSpec{Type: ChartTypeKPI, YFields: []string{"gmv"}, KPIs: []KPIItem{{Label: "gmv", Value: "100"}}}).Validate(cols))
}

func TestPlanChart_PGNormalizedJSONNumber(t *testing.T) {
	ctx := context.Background()
	barLLM := newTwoStepStubChat(
		`{"render_as": "chart"}`,
		`{"type": "bar", "title": "Paid Revenue by Region", "x_field": "region_name", "y_fields": ["total_revenue"]}`,
	)
	spec, err := PlanChart(ctx, barLLM, PlanRequest{
		Question: "各区域已支付订单总销售额",
		SQL:      "SELECT r.region_name, SUM(o.order_amount) AS total_revenue FROM orders o GROUP BY r.region_name",
		Columns:  []string{"region_name", "total_revenue"},
		Rows: []map[string]any{
			{"region_name": "East China", "total_revenue": json.Number("800.00")},
			{"region_name": "North China", "total_revenue": json.Number("400.00")},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, spec)
	require.Equal(t, ChartTypeBar, spec.Type)
	require.Equal(t, "region_name", spec.XField)
	require.Equal(t, []string{"total_revenue"}, spec.YFields)
	require.Len(t, spec.Data, 2)
	require.Equal(t, 800.0, spec.Data[0]["total_revenue"])
}

func TestPlanChart_ExplicitBarRequest(t *testing.T) {
	req := PlanRequest{
		Question: "用柱状图展示各地区销售额",
		Columns:  []string{"region", "sales"},
		Rows: []map[string]any{
			{"region": "华东", "sales": 120.0},
			{"region": "华南", "sales": 80.0},
		},
	}
	spec, err := PlanChart(context.Background(), newTwoStepStubChat(`{"render_as":"table"}`, ""), req)
	require.NoError(t, err)
	require.NotNil(t, spec, "显式请求柱状图时应生成 ECharts 可用的 chart_spec")
	require.Equal(t, ChartTypeBar, spec.Type)
	require.Equal(t, "region", spec.XField)
	require.Equal(t, []string{"sales"}, spec.YFields)
	require.Equal(t, req.Rows, spec.Data)
}

func TestPlanChart_RequestedMappingUsesOnlyQueryColumns(t *testing.T) {
	req := PlanRequest{
		Question: "改成折线图",
		Columns:  []string{"month", "sales", "order_count"},
		Rows: []map[string]any{
			{"month": "2026-01", "sales": "100.50", "order_count": 5},
			{"month": "2026-02", "sales": "300", "order_count": 8},
		},
		Chart: &ChartMapping{ChartType: "line", XField: "month", YFields: []string{"sales"}, Title: "月销售额"},
	}
	llm := newTwoStepStubChat(`{"render_as":"table"}`, "")
	spec, err := PlanChart(context.Background(), llm, req)
	require.NoError(t, err)
	require.NotNil(t, spec)
	require.Zero(t, llm.calls, "explicit mappings need no additional model calls")
	require.Equal(t, ChartTypeLine, spec.Type)
	require.Equal(t, "月销售额", spec.Title)
	require.Equal(t, map[string]any{"month": "2026-01", "sales": 100.5}, spec.Data[0])

	for _, invalid := range []ChartMapping{
		{ChartType: "line", XField: "month", YFields: []string{"missing"}},
		{ChartType: "bar", XField: "sales", YFields: []string{"sales"}},
		{ChartType: "scatter", XField: "month", YFields: []string{"sales"}},
		{ChartType: "pie", XField: "month", YFields: []string{"sales", "order_count"}},
		{ChartType: "radar", XField: "month", YFields: []string{"sales"}},
	} {
		req.Chart = &invalid
		spec, err = PlanChart(context.Background(), nil, req)
		require.NoError(t, err)
		require.Nil(t, spec)
	}
}

func TestPlanChart_SimpleRequestRespectsTableAndAmbiguousColumns(t *testing.T) {
	req := PlanRequest{
		Columns: []string{"sales", "region"},
		Rows:    []map[string]any{{"sales": 120, "region": "华东"}, {"sales": 80, "region": "华南"}},
	}
	for _, question := range []string{"只要表格，不要用柱状图", "仅展示表格，按地区汇总销售额", "仅展示表格，不要柱状图", "show the data without a pie chart", "列出销售额"} {
		req.Question = question
		spec, err := PlanChart(context.Background(), newTwoStepStubChat(`{"render_as":"table"}`, ""), req)
		require.NoError(t, err)
		require.Nil(t, spec)
	}
	req.Question = "Show sales by region as a pie chart"
	spec, err := PlanChart(context.Background(), nil, req)
	require.NoError(t, err)
	require.NotNil(t, spec)
	require.Equal(t, ChartTypePie, spec.Type)
	require.Equal(t, "region", spec.XField)
	req.Rows = []map[string]any{{"sales": 120, "region": 1}, {"sales": 80, "region": 2}}
	spec, err = PlanChart(context.Background(), nil, req)
	require.NoError(t, err)
	require.Nil(t, spec)
}

package viz

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
)

const (
	// DefaultPlanTimeout 是图表推荐两步 LLM 调用的总超时预算。
	DefaultPlanTimeout = 15 * time.Second
	// DefaultMaxChartRows 是单张图表最多保留的数据行上限。
	DefaultMaxChartRows = 60
	// DefaultMaxSeries 是分组图表最多保留的系列数量上限。
	DefaultMaxSeries = 6
	// DefaultMaxKPIs 是单行 KPI 卡片最多展示的指标数量上限。
	DefaultMaxKPIs = 4
)

// PlanRequest 封装一次结果集图表推荐所需的上下文与数据样本。
type PlanRequest struct {
	Question string
	SQL      string
	Columns  []string
	Rows     []map[string]any
	Chart    *ChartMapping
	Timeout  time.Duration
}

// Planner 定义 SQL 查询结果可视化推荐接口。
type Planner interface {
	PlanChart(ctx context.Context, req PlanRequest) (*ChartSpec, error)
}

type llmPlanner struct {
	llm     chat.Chat
	timeout time.Duration
}

// NewLLMPlanner 创建基于两步轻量 LLM 判定的图表推荐器。
func NewLLMPlanner(llm chat.Chat, timeout time.Duration) Planner {
	if timeout <= 0 {
		timeout = DefaultPlanTimeout
	}
	return &llmPlanner{
		llm:     llm,
		timeout: timeout,
	}
}

// PlanChart 是便捷入口，使用指定对话模型为查询结果推荐单个经过严格校验的 ChartSpec。
// 按照软失败原则，空结果、超时、模型异常或字段校验失败均安全返回 nil, nil。
func PlanChart(ctx context.Context, llm chat.Chat, req PlanRequest) (*ChartSpec, error) {
	return NewLLMPlanner(llm, req.Timeout).PlanChart(ctx, req)
}

// BuildChartSpecFromMapping 直接基于显式传入的字段映射与结果集构造并校验 ChartSpec（不调用 LLM）。
func BuildChartSpecFromMapping(req PlanRequest, mapping ChartMapping) *ChartSpec {
	if len(req.Columns) == 0 || len(req.Rows) == 0 {
		return nil
	}
	return buildChartSpec(req, mapping)
}

type decisionPayload struct {
	RenderAs string `json:"render_as"`
}

// ChartMapping 只允许指定展示方式和列名。数据始终取自本次 SQL 查询。
type ChartMapping struct {
	ChartType   string   `json:"type" jsonschema:"One of bar, line, pie, scatter or kpi."`
	Title       string   `json:"title,omitempty" jsonschema:"Short chart title in the user's language."`
	XField      string   `json:"x_field,omitempty" jsonschema:"Exact result column for categories or X values."`
	YFields     []string `json:"y_fields,omitempty" jsonschema:"Numeric result columns. Use one for pie or grouped charts."`
	SeriesField string   `json:"series_field,omitempty" jsonschema:"Optional result column that splits the metric into series."`
	YFormat     string   `json:"y_format,omitempty" jsonschema:"compact, number, percent or currency."`
}

type rawPlotPayload struct {
	ChartMapping
	PlotType string `json:"plot_type"`
	X        string `json:"x"`
	YField   string `json:"y_field"`
	Y        string `json:"y"`
	Hue      string `json:"hue"`
}

type recommendationPayload struct {
	Plots []rawPlotPayload `json:"plots"`
	rawPlotPayload
}

func (p *llmPlanner) PlanChart(ctx context.Context, req PlanRequest) (spec *ChartSpec, err error) {
	defer func() {
		if r := recover(); r != nil {
			logger.Warnf(ctx, "[OntologyViz] recovered panic during chart planning: %v", r)
			spec = nil
			err = nil
		}
	}()

	if len(req.Columns) == 0 || len(req.Rows) == 0 {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	// 用户指定的图表直接复用与自动推荐相同的校验与数据构建逻辑。
	requested := req.Chart
	if requested == nil {
		requested = simpleChartRequest(req)
	}
	if requested != nil {
		if spec := buildChartSpec(req, *requested); spec != nil {
			return spec, nil
		}
	}
	if p == nil || p.llm == nil {
		return nil, nil
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = p.timeout
	}
	if timeout <= 0 {
		timeout = DefaultPlanTimeout
	}
	planCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Step 1: 判定结果更适合以完整表格还是图表展示（明细清单类直接跳过 Step 2）。
	decision, ok := p.decideRenderMode(planCtx, req)
	if !ok || decision != RenderAsChart {
		return nil, nil
	}

	// Step 2: 推荐图表类型与精确字段映射。
	plot, ok := p.recommendPlot(planCtx, req)
	if !ok {
		return nil, nil
	}

	return buildChartSpec(req, plot), nil
}

func buildChartSpec(req PlanRequest, plot ChartMapping) *ChartSpec {
	plot.ChartType = NormalizeChartType(plot.ChartType)
	if plot.ChartType == "" {
		return nil
	}
	plot.YFormat = NormalizeValueFormat(plot.YFormat)
	var spec *ChartSpec
	if len(req.Rows) == 1 {
		// 保持单行数值结果使用 KPI 的约定。
		spec = buildSingleRowKPI(req.Columns, req.Rows[0], plot.Title, plot.YFormat)
	} else {
		spec = buildMultiRowChartSpec(req, plot)
	}
	if spec == nil || spec.Validate(req.Columns) != nil {
		return nil
	}
	return spec
}

// 未传 chart 时，只对明确指定图型、结果为一个维度和一个指标的简单请求推断字段。
var (
	explicitChart  = regexp.MustCompile(`(?i)(?:用|画|绘制|生成|做)(?:一个|一张|个|张)?\s*(柱状图|条形图|折线图|饼图)|\b(bar|line|pie) chart\b`)
	chartExclusion = regexp.MustCompile(`(?i)不要|不用|不需要|无需|别画|勿用|(?:仅|只)(?:展示|显示|输出|返回|看|用|以|要)?表|\b(no|not|without|instead of|don't|table only)\b`)
)

func simpleChartRequest(req PlanRequest) *ChartMapping {
	if len(req.Columns) != 2 || len(req.Rows) < 2 || chartExclusion.MatchString(req.Question) {
		return nil
	}
	matches := explicitChart.FindAllStringSubmatch(req.Question, 2)
	if len(matches) != 1 {
		return nil
	}
	x, y := req.Columns[0], req.Columns[1]
	xNumeric, yNumeric := isNumericColumn(req.Rows, x), isNumericColumn(req.Rows, y)
	if xNumeric == yNumeric {
		return nil // 两列都为数值时无法确定坐标轴方向，交由模型选择。
	}
	if xNumeric {
		x, y = y, x
	}
	kind := strings.ToLower(matches[0][2])
	switch matches[0][1] {
	case "柱状图", "条形图":
		kind = ChartTypeBar
	case "折线图":
		kind = ChartTypeLine
	case "饼图":
		kind = ChartTypePie
	}
	return &ChartMapping{ChartType: kind, XField: x, YFields: []string{y}}
}

func (p *llmPlanner) decideRenderMode(ctx context.Context, req PlanRequest) (string, bool) {
	messages := []chat.Message{
		{
			Role:    "system",
			Content: "You are a data visualization expert. Return ONLY a valid JSON object.",
		},
		{
			Role:    "user",
			Content: buildDecisionPrompt(req),
		},
	}
	resp, err := p.llm.Chat(ctx, messages, &chat.ChatOptions{
		Temperature: 0.0,
		MaxTokens:   200,
	})
	if err != nil || resp == nil {
		logger.Infof(ctx, "[OntologyViz] render decision skipped due to model error: %v", err)
		return "", false
	}
	parsed, err := parseJSONPayload[decisionPayload](resp.Content)
	if err != nil {
		logger.Infof(ctx, "[OntologyViz] render decision JSON parse failed: %v", err)
		return "", false
	}
	mode := strings.ToLower(strings.TrimSpace(parsed.RenderAs))
	if mode != RenderAsChart && mode != RenderAsTable {
		return "", false
	}
	return mode, true
}

func (p *llmPlanner) recommendPlot(ctx context.Context, req PlanRequest) (ChartMapping, bool) {
	messages := []chat.Message{
		{
			Role:    "system",
			Content: "You are a data visualization expert. Return ONLY a valid JSON object matching the schema.",
		},
		{
			Role:    "user",
			Content: buildPlotPrompt(req),
		},
	}
	resp, err := p.llm.Chat(ctx, messages, &chat.ChatOptions{
		Temperature: 0.0,
		MaxTokens:   400,
	})
	if err != nil || resp == nil {
		logger.Infof(ctx, "[OntologyViz] plot recommendation skipped due to model error: %v", err)
		return ChartMapping{}, false
	}
	parsed, err := parseJSONPayload[recommendationPayload](resp.Content)
	if err != nil {
		logger.Infof(ctx, "[OntologyViz] plot recommendation JSON parse failed: %v", err)
		return ChartMapping{}, false
	}

	raw := parsed.rawPlotPayload
	if len(parsed.Plots) > 0 {
		raw = parsed.Plots[0]
	}

	yFields := make([]string, 0, len(raw.YFields)+1)
	for _, yf := range raw.YFields {
		if trimmed := strings.TrimSpace(yf); trimmed != "" {
			yFields = append(yFields, trimmed)
		}
	}
	if len(yFields) == 0 {
		if singleY := firstNonEmptyStr(raw.YField, raw.Y); singleY != "" {
			yFields = append(yFields, singleY)
		}
	}

	return ChartMapping{
		ChartType:   firstNonEmptyStr(raw.ChartType, raw.PlotType),
		Title:       strings.TrimSpace(raw.Title),
		XField:      firstNonEmptyStr(raw.XField, raw.X),
		YFields:     yFields,
		SeriesField: firstNonEmptyStr(raw.SeriesField, raw.Hue),
		YFormat:     raw.YFormat,
	}, true
}

func buildSingleRowKPI(columns []string, row map[string]any, title, yFormat string) *ChartSpec {
	var numericCols []string
	var contextParts []string

	for _, col := range columns {
		val := row[col]
		if _, isNum := ParseNumericValue(val); isNum {
			numericCols = append(numericCols, col)
		} else if val != nil {
			s := strings.TrimSpace(fmt.Sprint(val))
			if s != "" {
				contextParts = append(contextParts, fmt.Sprintf("%s: %s", col, s))
			}
		}
	}
	if len(numericCols) == 0 {
		return nil
	}
	if len(numericCols) > DefaultMaxKPIs {
		numericCols = numericCols[:DefaultMaxKPIs]
	}

	kpis := make([]KPIItem, 0, len(numericCols))
	for _, col := range numericCols {
		rawVal := row[col]
		kpis = append(kpis, KPIItem{
			Label:    col,
			Value:    FormatKPIValue(rawVal),
			RawValue: rawVal,
		})
	}

	finalTitle := strings.TrimSpace(title)
	if finalTitle == "" {
		finalTitle = numericCols[0]
	}
	return &ChartSpec{
		Type:     ChartTypeKPI,
		Title:    finalTitle,
		Subtitle: strings.Join(contextParts, " · "),
		YFields:  numericCols,
		KPIs:     kpis,
		Options: map[string]any{
			"y_format": NormalizeValueFormat(yFormat),
		},
	}
}

func buildMultiRowChartSpec(req PlanRequest, plot ChartMapping) *ChartSpec {
	chartType := plot.ChartType
	if chartType == ChartTypeKPI {
		// 多行结果误推 KPI 时回退为柱状图，防止只展示第一行丢弃其余数据。
		chartType = ChartTypeBar
	}

	xField, ok := resolveColumnName(plot.XField, req.Columns)
	if !ok {
		return nil
	}

	yFields := make([]string, 0, len(plot.YFields))
	seenY := make(map[string]struct{}, len(plot.YFields))
	for _, yf := range plot.YFields {
		mapped, exists := resolveColumnName(yf, req.Columns)
		if !exists || mapped == xField {
			return nil
		}
		if _, dup := seenY[mapped]; dup {
			continue
		}
		seenY[mapped] = struct{}{}
		yFields = append(yFields, mapped)
	}
	if len(yFields) == 0 {
		return nil
	}

	seriesField := ""
	if strings.TrimSpace(plot.SeriesField) != "" {
		mapped, exists := resolveColumnName(plot.SeriesField, req.Columns)
		if !exists || mapped == xField {
			return nil
		}
		if _, conflict := seenY[mapped]; conflict {
			return nil
		}
		seriesField = mapped
	}

	if (seriesField != "" || chartType == ChartTypeScatter) && len(yFields) != 1 {
		return nil
	}
	if chartType == ChartTypePie && (len(yFields) != 1 || seriesField != "") {
		return nil
	}

	// 验证所有 Y 列可解析为数值且至少有一个有效数值。
	for _, yf := range yFields {
		if !isNumericColumn(req.Rows, yf) {
			return nil
		}
	}
	if chartType == ChartTypeScatter && !isNumericColumn(req.Rows, xField) {
		return nil
	}
	if chartType == ChartTypePie && !isValidPieValues(req.Rows, yFields[0]) {
		return nil
	}

	// 单系列柱状图/饼图若所有非空数值相等，无比较价值直接跳过。
	if seriesField == "" && len(yFields) == 1 && (chartType == ChartTypeBar || chartType == ChartTypePie) {
		if isConstantNumericColumn(req.Rows, yFields[0]) {
			return nil
		}
	}

	rows := req.Rows
	if seriesField != "" {
		rows = capSeriesRows(rows, seriesField, yFields[0], DefaultMaxSeries)
	}

	totalRows := len(rows)
	var subtitle string
	if totalRows > DefaultMaxChartRows {
		rows = truncateChartRows(rows, yFields, chartType, DefaultMaxChartRows)
		prefix := "Top"
		if chartType == ChartTypeLine {
			prefix = "Last"
		}
		subtitle = fmt.Sprintf("%s %d of %d rows", prefix, len(rows), totalRows)
	}

	data := buildChartData(rows, xField, yFields, seriesField)
	if len(data) == 0 {
		return nil
	}

	title := strings.TrimSpace(plot.Title)
	if title == "" {
		title = fmt.Sprintf("%s by %s", strings.Join(yFields, ", "), xField)
	}

	return &ChartSpec{
		Type:        chartType,
		Title:       title,
		Subtitle:    subtitle,
		XField:      xField,
		YFields:     yFields,
		SeriesField: seriesField,
		Data:        data,
		Options: map[string]any{
			"y_format": plot.YFormat,
		},
	}
}

func resolveColumnName(candidate string, columns []string) (string, bool) {
	trimmed := strings.TrimSpace(candidate)
	if trimmed == "" {
		return "", false
	}
	for _, col := range columns {
		if col == trimmed {
			return col, true
		}
	}
	var matched string
	count := 0
	for _, col := range columns {
		if strings.EqualFold(col, trimmed) {
			matched = col
			count++
		}
	}
	if count == 1 {
		return matched, true
	}
	return "", false
}

func isNumericColumn(rows []map[string]any, col string) bool {
	validCount := 0
	for _, row := range rows {
		val, exists := row[col]
		if !exists || val == nil {
			continue
		}
		if s, ok := val.(string); ok && strings.TrimSpace(s) == "" {
			continue
		}
		if _, isNum := ParseNumericValue(val); !isNum {
			return false
		}
		validCount++
	}
	return validCount > 0
}

func isValidPieValues(rows []map[string]any, col string) bool {
	sum := 0.0
	for _, row := range rows {
		val := row[col]
		if val == nil {
			continue
		}
		f, ok := ParseNumericValue(val)
		if !ok || f < 0 {
			return false
		}
		sum += f
	}
	return sum > 0
}

func isConstantNumericColumn(rows []map[string]any, col string) bool {
	var first float64
	hasFirst := false
	count := 0
	for _, row := range rows {
		f, ok := ParseNumericValue(row[col])
		if !ok {
			continue
		}
		count++
		if !hasFirst {
			first = f
			hasFirst = true
			continue
		}
		if f != first {
			return false
		}
	}
	return count > 1
}

func capSeriesRows(rows []map[string]any, seriesField, yField string, maxSeries int) []map[string]any {
	totals := make(map[string]float64)
	order := make([]string, 0)
	for _, row := range rows {
		key := strings.TrimSpace(fmt.Sprint(row[seriesField]))
		if row[seriesField] == nil || key == "" {
			continue
		}
		if _, exists := totals[key]; !exists {
			order = append(order, key)
		}
		if v, ok := ParseNumericValue(row[yField]); ok {
			totals[key] += math.Abs(v)
		}
	}
	if len(order) <= maxSeries {
		return rows
	}

	sort.SliceStable(order, func(i, j int) bool {
		return totals[order[i]] > totals[order[j]]
	})
	keep := make(map[string]struct{}, maxSeries)
	for _, k := range order[:maxSeries] {
		keep[k] = struct{}{}
	}
	filtered := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		key := strings.TrimSpace(fmt.Sprint(row[seriesField]))
		if _, ok := keep[key]; ok {
			filtered = append(filtered, row)
		}
	}
	return filtered
}

func truncateChartRows(rows []map[string]any, yFields []string, chartType string, maxRows int) []map[string]any {
	if len(rows) <= maxRows {
		return rows
	}
	if chartType == ChartTypeLine {
		return rows[len(rows)-maxRows:]
	}

	type indexedMag struct {
		idx int
		mag float64
	}
	items := make([]indexedMag, len(rows))
	for i, r := range rows {
		total := 0.0
		for _, yf := range yFields {
			if f, ok := ParseNumericValue(r[yf]); ok {
				total += math.Abs(f)
			}
		}
		items[i] = indexedMag{idx: i, mag: total}
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].mag > items[j].mag
	})
	top := items[:maxRows]
	sort.Slice(top, func(i, j int) bool {
		return top[i].idx < top[j].idx
	})
	out := make([]map[string]any, len(top))
	for i, item := range top {
		out[i] = rows[item.idx]
	}
	return out
}

func buildChartData(rows []map[string]any, xField string, yFields []string, seriesField string) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		item := make(map[string]any, len(yFields)+2)
		item[xField] = normalizeChartCell(row[xField])
		hasNumericY := false
		for _, yf := range yFields {
			if f, ok := ParseNumericValue(row[yf]); ok {
				item[yf] = f
				hasNumericY = true
			} else {
				item[yf] = nil
			}
		}
		if !hasNumericY {
			continue
		}
		if seriesField != "" {
			item[seriesField] = normalizeChartCell(row[seriesField])
		}
		out = append(out, item)
	}
	return out
}

func normalizeChartCell(v any) any {
	if v == nil {
		return nil
	}
	if f, ok := ParseNumericValue(v); ok {
		return f
	}
	if t, ok := v.(time.Time); ok {
		return t.Format(time.RFC3339)
	}
	return fmt.Sprint(v)
}

func buildDecisionPrompt(req PlanRequest) string {
	return fmt.Sprintf(`SQL query:
%s

Question:
%s

Dataset summary:
Rows: %d
Columns: %v

Decide whether the answer should render as a chart or as the complete result table.
Use "table" when:
- The user asks for detailed records, a list, inventory, specifications, or "all" attributes per entity.
- Multiple descriptive columns are essential and charting would discard requested columns.
- The user explicitly requests tabular output.
Use "chart" when:
- The user asks for a comparison, trend, ranking, distribution, proportion, correlation, or aggregate.
- A single scalar or one-entity numeric metric naturally renders as a KPI.

Return JSON only: {"render_as": "chart"} or {"render_as": "table"}.`,
		strings.TrimSpace(req.SQL),
		strings.TrimSpace(req.Question),
		len(req.Rows),
		req.Columns,
	)
}

func buildPlotPrompt(req PlanRequest) string {
	return fmt.Sprintf(`SQL query:
%s

Question:
%s

Dataset summary:
Rows: %d
Columns: %v

Propose the SINGLE best visualization for this dataset.
Rules:
- Allowed "type" values: "kpi", "bar", "line", "pie", "scatter".
- Single-row numeric result: use "kpi".
- Time-series or ordered trend: use "line".
- Categorical comparison or ranking: use "bar" (use "series_field" only when a grouping column splits series).
- Part-to-whole composition explicitly requested: use "pie" (single y_field, no series_field).
- Two numeric variables correlation: use "scatter".
- "x_field", "y_fields", and "series_field" MUST match exact column names from Columns above.
- "y_format" must be one of "compact", "number", "percent", "currency".

Return JSON only:
{"type": "bar", "title": "...", "x_field": "...", "y_fields": ["..."], "series_field": "", "y_format": "compact"}`,
		strings.TrimSpace(req.SQL),
		strings.TrimSpace(req.Question),
		len(req.Rows),
		req.Columns,
	)
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// 轻量容错 JSON 提取器（避免 viz 包对 compiler 包形成不必要耦合）
// ---------------------------------------------------------------------------

var (
	vizThinkPattern     = regexp.MustCompile(`(?is)<think>.*?</think>`)
	vizCodeFencePattern = regexp.MustCompile("(?is)```(?:json)?\\s*([\\s\\S]*?)```")
	vizTrailingComma    = regexp.MustCompile(`,(\s*[}\]])`)
)

func parseJSONPayload[T any](raw string) (*T, error) {
	cleaned := strings.TrimSpace(vizThinkPattern.ReplaceAllString(raw, ""))
	if cleaned == "" {
		return nil, errors.New("empty LLM response")
	}

	if matches := vizCodeFencePattern.FindAllStringSubmatch(cleaned, -1); len(matches) > 0 {
		for _, m := range matches {
			if len(m) > 1 {
				if obj, err := extractBalancedObject(m[1]); err == nil {
					var out T
					if json.Unmarshal([]byte(vizTrailingComma.ReplaceAllString(obj, "$1")), &out) == nil {
						return &out, nil
					}
				}
			}
		}
	}

	obj, err := extractBalancedObject(cleaned)
	if err != nil {
		return nil, err
	}
	obj = vizTrailingComma.ReplaceAllString(obj, "$1")
	var out T
	if err := json.Unmarshal([]byte(obj), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func extractBalancedObject(s string) (string, error) {
	start := strings.IndexByte(s, '{')
	if start < 0 {
		return "", errors.New("no JSON object found")
	}
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(s); i++ {
		ch := s[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[start : i+1], nil
			}
		}
	}
	return "", errors.New("unclosed JSON object")
}

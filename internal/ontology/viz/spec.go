package viz

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// 图表类型常量（对应前端 KPI 卡片与 ECharts 渲染器）。
const (
	ChartTypeKPI     = "kpi"
	ChartTypeBar     = "bar"
	ChartTypeLine    = "line"
	ChartTypePie     = "pie"
	ChartTypeScatter = "scatter"
)

// 渲染决策常量。
const (
	RenderAsTable = "table"
	RenderAsChart = "chart"
)

// 数值展示格式常量。
const (
	ValueFormatNumber   = "number"
	ValueFormatCompact  = "compact"
	ValueFormatPercent  = "percent"
	ValueFormatCurrency = "currency"
)

// KPIItem 表示 KPI 卡片中的单个核心指标项。
type KPIItem struct {
	Label    string `json:"label"`
	Value    string `json:"value"`
	RawValue any    `json:"raw_value,omitempty"`
}

// ChartSpec 描述一次问数查询推荐生成的结构化图表或 KPI 规范。
type ChartSpec struct {
	Type        string           `json:"type"`
	Title       string           `json:"title"`
	Subtitle    string           `json:"subtitle,omitempty"`
	XField      string           `json:"x_field,omitempty"`
	YFields     []string         `json:"y_fields,omitempty"`
	SeriesField string           `json:"series_field,omitempty"`
	KPIs        []KPIItem        `json:"kpis,omitempty"`
	Data        []map[string]any `json:"data,omitempty"`
	Options     map[string]any   `json:"options,omitempty"`
}

// IsValidChartType 判断图表类型是否属于支持的 5 类标准规范（kpi / bar / line / pie / scatter）。
func IsValidChartType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case ChartTypeKPI, ChartTypeBar, ChartTypeLine, ChartTypePie, ChartTypeScatter:
		return true
	default:
		return false
	}
}

// NormalizeChartType 将模型输出的图表类型变体归一为 5 种标准类型；未知类型返回空字符串。
func NormalizeChartType(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case ChartTypeKPI:
		return ChartTypeKPI
	case ChartTypeBar, "hbar", "grouped-bar", "grouped_bar", "column":
		return ChartTypeBar
	case ChartTypeLine, "area":
		return ChartTypeLine
	case ChartTypePie, "donut", "doughnut":
		return ChartTypePie
	case ChartTypeScatter:
		return ChartTypeScatter
	default:
		return ""
	}
}

// NormalizeValueFormat 校验并归一数值展示格式，未识别时默认返回 compact。
func NormalizeValueFormat(f string) string {
	switch strings.ToLower(strings.TrimSpace(f)) {
	case ValueFormatNumber:
		return ValueFormatNumber
	case ValueFormatCompact:
		return ValueFormatCompact
	case ValueFormatPercent:
		return ValueFormatPercent
	case ValueFormatCurrency:
		return ValueFormatCurrency
	default:
		return ValueFormatCompact
	}
}

// ParseNumericValue 尝试将单元格值解析为有限浮点数，拒绝布尔值与 NaN/Inf。
func ParseNumericValue(v any) (float64, bool) {
	if v == nil {
		return 0, false
	}
	switch x := v.(type) {
	case bool:
		return 0, false
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float32:
		f := float64(x)
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case json.Number:
		f, err := x.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case string:
		trimmed := strings.TrimSpace(strings.ReplaceAll(x, ",", ""))
		if trimmed == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(trimmed, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

// FormatKPIValue 将单值格式化为适合 KPI 卡片展示的千分位文本。
func FormatKPIValue(v any) string {
	if v == nil {
		return "—"
	}
	if f, ok := ParseNumericValue(v); ok {
		if math.Trunc(f) == f && math.Abs(f) <= float64(math.MaxInt64/2) {
			return formatThousandsInt(int64(f))
		}
		return formatThousandsFloat(f, 2)
	}
	s := strings.TrimSpace(fmt.Sprint(v))
	if s == "" {
		return "—"
	}
	return s
}

func formatThousandsInt(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	var digits string
	if neg {
		digits = strconv.FormatUint(uint64(-n), 10)
	} else {
		digits = strconv.FormatInt(n, 10)
	}
	return withNegativePrefix(neg, insertThousandsCommas(digits))
}

func formatThousandsFloat(f float64, decimals int) string {
	neg := f < 0
	absVal := math.Abs(f)
	formatted := strconv.FormatFloat(absVal, 'f', decimals, 64)
	parts := strings.SplitN(formatted, ".", 2)
	out := insertThousandsCommas(parts[0])
	if len(parts) == 2 {
		out += "." + parts[1]
	}
	return withNegativePrefix(neg, out)
}

func insertThousandsCommas(digits string) string {
	n := len(digits)
	if n <= 3 {
		return digits
	}
	var b strings.Builder
	b.Grow(n + (n-1)/3)
	rem := n % 3
	if rem == 0 {
		rem = 3
	}
	b.WriteString(digits[:rem])
	for i := rem; i < n; i += 3 {
		b.WriteByte(',')
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}

func withNegativePrefix(neg bool, val string) string {
	if neg && val != "0" && val != "0.00" {
		return "-" + val
	}
	return val
}

// Validate 校验 ChartSpec 的类型合法性与全部字段映射是否真实存在于 columns 中。
func (s *ChartSpec) Validate(columns []string) error {
	if s == nil {
		return errors.New("chart spec is nil")
	}
	if !IsValidChartType(s.Type) {
		return fmt.Errorf("invalid chart type %q", s.Type)
	}
	colSet := make(map[string]struct{}, len(columns))
	for _, c := range columns {
		colSet[c] = struct{}{}
	}
	if len(colSet) == 0 {
		return errors.New("result columns must not be empty")
	}

	if s.Type == ChartTypeKPI {
		if len(s.KPIs) == 0 {
			return errors.New("kpi chart requires at least one KPI item")
		}
		for _, yf := range s.YFields {
			if _, ok := colSet[yf]; !ok {
				return fmt.Errorf("kpi y_field %q does not exist in result columns", yf)
			}
		}
		return nil
	}

	if strings.TrimSpace(s.XField) == "" {
		return fmt.Errorf("chart type %q requires x_field", s.Type)
	}
	if _, ok := colSet[s.XField]; !ok {
		return fmt.Errorf("x_field %q does not exist in result columns", s.XField)
	}
	if len(s.YFields) == 0 {
		return fmt.Errorf("chart type %q requires at least one y_field", s.Type)
	}
	ySet := make(map[string]struct{}, len(s.YFields))
	for _, yf := range s.YFields {
		if strings.TrimSpace(yf) == "" {
			return errors.New("y_fields must not contain empty column name")
		}
		if _, ok := colSet[yf]; !ok {
			return fmt.Errorf("y_field %q does not exist in result columns", yf)
		}
		ySet[yf] = struct{}{}
	}

	if sf := strings.TrimSpace(s.SeriesField); sf != "" {
		if _, ok := colSet[sf]; !ok {
			return fmt.Errorf("series_field %q does not exist in result columns", sf)
		}
		if sf == s.XField {
			return fmt.Errorf("series_field %q must differ from x_field", sf)
		}
		if _, conflict := ySet[sf]; conflict {
			return fmt.Errorf("series_field %q must not duplicate y_field", sf)
		}
	}

	if s.Type == ChartTypePie {
		if len(s.YFields) != 1 {
			return errors.New("pie chart requires exactly one y_field")
		}
		if strings.TrimSpace(s.SeriesField) != "" {
			return errors.New("pie chart does not support series_field")
		}
	}
	return nil
}

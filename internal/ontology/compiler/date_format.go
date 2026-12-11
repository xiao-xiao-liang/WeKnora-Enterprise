package compiler

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	dateFormatMaxValues   = 200
	dateFormatMaxValueLen = 40
	dateFormatYearMin     = 1900
	dateFormatYearMax     = 2099
)

var dateTypeTokens = []string{"date", "time", "timestamp", "datetime"}

type dateFormatCandidate struct {
	layout        string
	label         string
	hasCentury    bool
	hasFraction   bool
	requireT      bool
	compactDigits int
	sep           string
}

var dateFormatCandidates = []dateFormatCandidate{
	{layout: "2006-01-02T15:04:05.999999Z07:00", label: "YYYY-MM-DDTHH:MM:SS.fZ", hasCentury: true, hasFraction: true, requireT: true},
	{layout: "2006-01-02T15:04:05Z07:00", label: "YYYY-MM-DDTHH:MM:SSZ", hasCentury: true, requireT: true},
	{layout: "2006-01-02 15:04:05.999999", label: "YYYY-MM-DD HH:MM:SS.f", hasCentury: true, hasFraction: true},
	{layout: "2006-01-02T15:04:05.999999", label: "YYYY-MM-DDTHH:MM:SS.f", hasCentury: true, hasFraction: true, requireT: true},
	{layout: "2006-01-02 15:04:05", label: "YYYY-MM-DD HH:MM:SS", hasCentury: true},
	{layout: "2006-01-02T15:04:05", label: "YYYY-MM-DDTHH:MM:SS", hasCentury: true, requireT: true},
	{layout: "2006-01-02 15:04", label: "YYYY-MM-DD HH:MM", hasCentury: true},
	{layout: "2006-01-02", label: "YYYY-MM-DD", hasCentury: true, sep: "-"},
	{layout: "2006/1/2", label: "YYYY/MM/DD", hasCentury: true, sep: "/"},
	{layout: "2/1/2006", label: "DD/MM/YYYY", hasCentury: true, sep: "/"},
	{layout: "1/2/2006", label: "MM/DD/YYYY", hasCentury: true, sep: "/"},
	{layout: "2-1-2006", label: "DD-MM-YYYY", hasCentury: true, sep: "-"},
	{layout: "1-2-2006", label: "MM-DD-YYYY", hasCentury: true, sep: "-"},
	{layout: "2.1.2006", label: "DD.MM.YYYY", hasCentury: true, sep: "."},
	{layout: "1.2.2006", label: "MM.DD.YYYY", hasCentury: true, sep: "."},
	{layout: "2/1/06", label: "DD/MM/YY", sep: "/"},
	{layout: "1/2/06", label: "MM/DD/YY", sep: "/"},
	{layout: "2-1-06", label: "DD-MM-YY", sep: "-"},
	{layout: "1-2-06", label: "MM-DD-YY", sep: "-"},
	{layout: "2.1.06", label: "DD.MM.YY", sep: "."},
	{layout: "1.2.06", label: "MM.DD.YY", sep: "."},
	{layout: "20060102", label: "YYYYMMDD", hasCentury: true, compactDigits: 8},
	{layout: "200601", label: "YYYYMM", hasCentury: true, compactDigits: 6},
	{layout: "060102", label: "YYMMDD", compactDigits: 6},
	{layout: "15:04:05", label: "HH:MM:SS"},
	{layout: "15:04", label: "HH:MM"},
	{layout: "2006", label: "YYYY", hasCentury: true, compactDigits: 4},
}

var indistinguishablePairs = [][2]string{
	{"DD/MM/YYYY", "MM/DD/YYYY"},
	{"D/M/YYYY", "M/D/YYYY"},
	{"DD-MM-YYYY", "MM-DD-YYYY"},
	{"D-M-YYYY", "M-D-YYYY"},
	{"DD.MM.YYYY", "MM.DD.YYYY"},
	{"D.M.YYYY", "M.D.YYYY"},
	{"DD/MM/YY", "MM/DD/YY"},
	{"D/M/YY", "M/D/YY"},
	{"DD-MM-YY", "MM-DD-YY"},
	{"D-M-YY", "M-D-YY"},
	{"DD.MM.YY", "MM.DD.YY"},
	{"D.M.YY", "M.D.YY"},
}

type dateShapeRule struct {
	label   string
	pattern *regexp.Regexp
}

var dateShapeRules = []dateShapeRule{
	{label: "YYYY-MM-DD", pattern: regexp.MustCompile(`^\d{4}-\d{2}-\d{2}($|[T ])`)},
	{label: "YYYY/MM/DD", pattern: regexp.MustCompile(`^\d{4}/\d{1,2}/\d{1,2}$`)},
	{label: "DD/MM/YYYY or MM/DD/YYYY (ambiguous)", pattern: regexp.MustCompile(`^\d{1,2}/\d{1,2}/\d{4}$`)},
	{label: "DD/MM/YY or MM/DD/YY (ambiguous)", pattern: regexp.MustCompile(`^\d{1,2}/\d{1,2}/\d{2}$`)},
	{label: "Mon DD, YYYY", pattern: regexp.MustCompile(`^[A-Za-z]{3,9} \d{1,2},? \d{4}$`)},
	{label: "YYYYMMDD", pattern: regexp.MustCompile(`^\d{8}$`)},
}

var midnightRFC3339Pattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T00:00:00Z$`)

// IsDateType 判断列声明数据类型是否属于日期或时间类型。
func IsDateType(dataType string) bool {
	lowered := strings.ToLower(strings.TrimSpace(dataType))
	if lowered == "" {
		return false
	}
	for _, token := range dateTypeTokens {
		if strings.Contains(lowered, token) {
			return true
		}
	}
	return false
}

// InferDateFormatForType 结合列声明类型从样本值中推断统一的日期/时间格式。
// 对纯 DATE 列经连接器规整为 YYYY-MM-DDT00:00:00Z 的值收敛返回 "YYYY-MM-DD"。
func InferDateFormatForType(dataType string, values []any) string {
	lowered := strings.ToLower(strings.TrimSpace(dataType))
	isPureDate := strings.Contains(lowered, "date") && !strings.Contains(lowered, "time")
	if isPureDate {
		seen := collectDateSampleStrings(values)
		if len(seen) > 0 && allMatchMidnightRFC3339(seen) {
			return "YYYY-MM-DD"
		}
	}
	return InferDateFormat(values)
}

// InferDateFormat 通过逐候选格式校验样本集合，推断所有样本共同满足的日期时间表示法；
// 若样本格式混杂或日月顺序不可区分，返回空字符串避免误导模型。
func InferDateFormat(values []any) string {
	seen := collectDateSampleStrings(values)
	if len(seen) == 0 {
		return ""
	}

	type matchedCandidate struct {
		cand  dateFormatCandidate
		label string
	}
	var matches []matchedCandidate
	matchedLabels := make(map[string]struct{})

	for _, cand := range dateFormatCandidates {
		if !candidateParsesAll(cand, seen) {
			continue
		}
		label := narrowDatePadding(cand.label, cand.sep, seen)
		matches = append(matches, matchedCandidate{cand: cand, label: label})
		matchedLabels[label] = struct{}{}
	}
	if len(matches) == 0 {
		return ""
	}

	winner := matches[0]
	for _, pair := range indistinguishablePairs {
		_, hasA := matchedLabels[pair[0]]
		_, hasB := matchedLabels[pair[1]]
		if hasA && hasB && (winner.label == pair[0] || winner.label == pair[1]) {
			return ""
		}
	}

	if winner.cand.hasFraction {
		return widenDateFraction(winner.label, seen)
	}
	return winner.label
}

// DetectMixedDateShapes 检查文本样本中是否混杂了多种可识别的日期外观格式。
func DetectMixedDateShapes(values []any) []string {
	var shapes []string
	seenShape := make(map[string]struct{})
	for _, v := range values {
		str, ok := v.(string)
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(str)
		if trimmed == "" {
			continue
		}
		for _, rule := range dateShapeRules {
			if rule.pattern.MatchString(trimmed) {
				if _, exists := seenShape[rule.label]; !exists {
					seenShape[rule.label] = struct{}{}
					shapes = append(shapes, rule.label)
				}
				break
			}
		}
	}
	return shapes
}

func collectDateSampleStrings(values []any) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make([]string, 0, min(len(values), dateFormatMaxValues))
	unique := make(map[string]struct{}, min(len(values), dateFormatMaxValues))
	for _, v := range values {
		if v == nil {
			continue
		}
		var text string
		switch tv := v.(type) {
		case time.Time:
			text = tv.UTC().Format(time.RFC3339)
		case string:
			text = strings.TrimSpace(tv)
		default:
			text = strings.TrimSpace(fmt.Sprint(v))
		}
		if text == "" || len(text) > dateFormatMaxValueLen {
			continue
		}
		if _, exists := unique[text]; exists {
			continue
		}
		unique[text] = struct{}{}
		seen = append(seen, text)
		if len(seen) >= dateFormatMaxValues {
			break
		}
	}
	return seen
}

func allMatchMidnightRFC3339(values []string) bool {
	for _, v := range values {
		if !midnightRFC3339Pattern.MatchString(v) {
			return false
		}
	}
	return true
}

func candidateParsesAll(cand dateFormatCandidate, values []string) bool {
	for _, v := range values {
		if cand.requireT && !strings.Contains(v, "T") {
			return false
		}
		if cand.hasFraction {
			if !strings.Contains(v, ".") {
				return false
			}
		} else if strings.Contains(v, ".") && cand.sep != "." {
			return false
		}
		if cand.compactDigits > 0 {
			if len(v) != cand.compactDigits || !isAllASCIIDigits(v) {
				return false
			}
		}
		if cand.sep != "" {
			parts := strings.Split(v, cand.sep)
			if len(parts) != 3 {
				return false
			}
			for _, p := range parts {
				if p == "" || !isAllASCIIDigits(p) {
					return false
				}
			}
		}

		parsed, err := time.Parse(cand.layout, v)
		if err != nil {
			return false
		}
		if cand.hasCentury && (parsed.Year() < dateFormatYearMin || parsed.Year() > dateFormatYearMax) {
			return false
		}
	}
	return true
}

func isAllASCIIDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

func narrowDatePadding(label, sep string, values []string) string {
	if sep == "" || strings.ContainsAny(label, " T:") {
		return label
	}
	for _, v := range values {
		for _, part := range strings.Split(v, sep) {
			if len(part) == 1 {
				out := strings.ReplaceAll(label, "MM", "M")
				out = strings.ReplaceAll(out, "DD", "D")
				return out
			}
		}
	}
	return label
}

func widenDateFraction(label string, values []string) string {
	widest := 1
	for _, v := range values {
		idx := strings.LastIndexByte(v, '.')
		if idx < 0 || idx+1 >= len(v) {
			continue
		}
		frac := v[idx+1:]
		digits := 0
		for i := 0; i < len(frac); i++ {
			if frac[i] >= '0' && frac[i] <= '9' {
				digits++
			} else {
				break
			}
		}
		if digits > widest {
			widest = digits
		}
	}
	return strings.Replace(label, ".f", "."+strings.Repeat("f", widest), 1)
}

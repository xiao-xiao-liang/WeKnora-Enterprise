package connector

import (
	"context"
	"math"
	"strings"
	"unicode"
)

// 历史查询日志抽取默认与安全上限常量。
const (
	DefaultQueryHistoryLimit       = 500
	MaxQueryHistoryLimit           = 500
	DefaultQueryHistoryMaxSQLChars = 16384
)

// QueryHistoryEntry 表示从源库统计视图或用户上传文件抽取的单条历史查询及执行频次。
type QueryHistoryEntry struct {
	SQL   string `json:"sql"`
	Count int    `json:"count"`
}

// QueryHistoryExtractor 为可选连接器扩展接口，用于从源库只读统计视图抽取高频历史查询 SQL。
type QueryHistoryExtractor interface {
	ExtractQueryHistory(ctx context.Context, limit int) ([]QueryHistoryEntry, error)
}

func normalizeQueryHistoryLimit(limit int) int {
	if limit <= 0 {
		return DefaultQueryHistoryLimit
	}
	if limit > MaxQueryHistoryLimit {
		return MaxQueryHistoryLimit
	}
	return limit
}

func clampHistoryCount(v int64) int {
	if v < 1 {
		return 1
	}
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	return int(v)
}

// isReadOnlyHistorySQL 跳过前导空白与注释后判断语句是否以 SELECT 或 WITH 开头，
// 同时过滤 PostgreSQL 权限不足占位文本 "<insufficient privilege>"。
func isReadOnlyHistorySQL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "<insufficient privilege>") {
		return false
	}
	rest := skipLeadingHistoryComments(trimmed)
	if rest == "" {
		return false
	}
	end := 0
	for end < len(rest) {
		r := rune(rest[end])
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			end++
			continue
		}
		break
	}
	if end == 0 {
		return false
	}
	first := strings.ToUpper(rest[:end])
	return first == "SELECT" || first == "WITH"
}

func skipLeadingHistoryComments(s string) string {
	for {
		s = strings.TrimSpace(s)
		switch {
		case strings.HasPrefix(s, "--"):
			if nl := strings.IndexByte(s, '\n'); nl >= 0 {
				s = s[nl+1:]
				continue
			}
			return ""
		case strings.HasPrefix(s, "#"):
			if nl := strings.IndexByte(s, '\n'); nl >= 0 {
				s = s[nl+1:]
				continue
			}
			return ""
		case strings.HasPrefix(s, "/*"):
			depth := 1
			i := 2
			for i < len(s) && depth > 0 {
				if i+1 < len(s) && s[i] == '/' && s[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if i+1 < len(s) && s[i] == '*' && s[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			if depth > 0 {
				return ""
			}
			s = s[i:]
			continue
		default:
			return s
		}
	}
}

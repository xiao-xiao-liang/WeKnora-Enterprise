package miner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/ontology/compiler"
	"github.com/Tencent/WeKnora/internal/ontology/pii"
	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/types"
)

const metricNamingBatchSize = 20

var (
	aggOrDerivedPattern = regexp.MustCompile(`(?i)\b(SUM|AVG|COUNT|MIN|MAX|CASE|COALESCE|NULLIF|ROUND|ABS|STDDEV|VARIANCE|MEDIAN|PERCENTILE_CONT|PERCENTILE_DISC)\b`)
	arithOpPattern      = regexp.MustCompile(`[+\-*/]`)
	paramTokenPattern   = regexp.MustCompile(`(\$[0-9]+|\?)`)
)

func metricFingerprint(dialect sqlguard.Dialect, termID, expr string) string {
	norm := canonicalizeMetricForFingerprint(dialect, expr)
	sum := sha256.Sum256([]byte("sql_attribute:" + termID + ":" + norm))
	return hex.EncodeToString(sum[:])
}

// canonicalizeMetricForFingerprint 使用引号感知词法扫描规范化指标表达式用于去重指纹：
// - 单引号字符串字面量（及 MySQL 双引号字符串）原样保留大小写与内容，区分 'PAID' 与 'paid'；
// - PostgreSQL 双引号标识符仅当去引号后为纯小写普通标识符时去掉引号，含大写或特殊字符时保留双引号与大小写；
// - MySQL 反引号标识符去引号并转小写（对齐 SUM(`amount`) 与 SUM(amount)）；
// - 引号外关键字与未加引号标识符统一折叠空白并转小写。
func canonicalizeMetricForFingerprint(dialect sqlguard.Dialect, expr string) string {
	src := strings.TrimSpace(sqlguard.NormalizeSQL(expr))
	if src == "" {
		return ""
	}
	n := len(src)
	var b strings.Builder
	b.Grow(n)
	for i := 0; i < n; {
		ch := src[i]
		// 空白折叠为单个空格
		if isASCIIOrUnicodeSpace(src, i) {
			if b.Len() > 0 && b.String()[b.Len()-1] != ' ' {
				b.WriteByte(' ')
			}
			for i < n && isASCIIOrUnicodeSpace(src, i) {
				i++
			}
			continue
		}
		// 单引号字符串字面量：原样保留大小写
		if ch == '\'' {
			end := skipQuoted(src, i, '\'', dialect == sqlguard.DialectMySQL)
			b.WriteString(src[i:end])
			i = end
			continue
		}
		// 双引号：MySQL 按字符串保留大小写；PG 仅对纯小写普通标识符去引号
		if ch == '"' {
			if dialect == sqlguard.DialectMySQL {
				end := skipQuoted(src, i, '"', true)
				b.WriteString(src[i:end])
				i = end
				continue
			}
			end := skipQuoted(src, i, '"', false)
			rawIdent := src[i:end]
			unquoted := unquoteIdent(rawIdent)
			if isLowerSimpleIdent(unquoted) {
				b.WriteString(unquoted)
			} else {
				b.WriteString(rawIdent)
			}
			i = end
			continue
		}
		// 反引号标识符：去引号并转小写
		if ch == '`' {
			end := skipQuoted(src, i, '`', false)
			b.WriteString(strings.ToLower(unquoteIdent(src[i:end])))
			i = end
			continue
		}
		// 普通字符统一转小写
		r := src[i]
		if r >= 'A' && r <= 'Z' {
			r = r - 'A' + 'a'
		}
		b.WriteByte(r)
		i++
	}
	return strings.TrimSpace(b.String())
}

func isLowerSimpleIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 0 {
			if !((c >= 'a' && c <= 'z') || c == '_') {
				return false
			}
			continue
		}
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

type llmMetricNamingResponse struct {
	Metrics []struct {
		Index       int    `json:"index"`
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"metrics"`
}

func mineMetricCandidates(
	ctx context.Context,
	items []parsedHistoryItem,
	idx *catalogIndex,
	existingAttrs []*types.OntologySQLAttribute,
	chatModelID, fastChatModelID string,
	maxCandidates int,
	chatLoader compiler.ChatModelLoader,
) []MinedMetricCandidate {
	existing := make(map[string]struct{}, len(existingAttrs))
	for _, attr := range existingAttrs {
		if attr != nil && attr.TermID != "" && strings.TrimSpace(attr.SQLExpression) != "" {
			existing[metricFingerprint(idx.dialect, attr.TermID, attr.SQLExpression)] = struct{}{}
		}
	}

	type aggEntry struct {
		cand      MinedMetricCandidate
		bestCount int
	}
	agg := make(map[string]*aggEntry)

	for _, item := range items {
		seenInQuery := make(map[string]struct{})
		for _, scope := range item.query.AllScopes() {
			byAlias, physical := idx.buildScopeSources(scope)
			if len(physical) == 0 {
				continue
			}

			for _, sel := range scope.SelectItems {
				// 注：MySQL 解析器对 COUNT(DISTINCT col) 也会置 IsBareCount=true，
				// 因此此处仅用 len(sel.ReferencedColumns) == 0 过滤裸 COUNT(*) / COUNT(1)。
				if sel.IsStar || sel.DirectColumn != nil || len(sel.ScalarSubqueries) > 0 {
					continue
				}
				rawExpr := strings.TrimSpace(sel.ExprSQL)
				if rawExpr == "" || len(sel.ReferencedColumns) == 0 {
					continue
				}
				if !isCandidateMetricExpression(rawExpr) {
					continue
				}
				// 跳过含未绑定参数占位符（$1 / ?）的表达式，无法直接作为标准指标落地。
				if paramTokenPattern.MatchString(stripQuotedSegments(idx.dialect, rawExpr)) {
					continue
				}

				// 解析全部引用列，仅接受能唯一锚定到单张物理表的表达式。
				var anchorTable *types.OntologyTable
				valid := true
				qualifiersToStrip := make(map[string]struct{})
				for _, ref := range sel.ReferencedColumns {
					tbl, col := idx.resolveScopeColumn(ref, byAlias, physical)
					if tbl == nil || col == nil {
						valid = false
						break
					}
					if anchorTable == nil {
						anchorTable = tbl
					} else if anchorTable.ID != tbl.ID {
						valid = false
						break
					}
					if q := strings.ToLower(strings.TrimSpace(ref.Table)); q != "" {
						qualifiersToStrip[q] = struct{}{}
					}
				}
				if !valid || anchorTable == nil {
					continue
				}

				term := idx.primaryTerm[anchorTable.ID]
				if term == nil {
					continue
				}

				cleanExpr := strings.TrimSpace(stripTableQualifiers(idx.dialect, rawExpr, qualifiersToStrip))
				if cleanExpr == "" {
					continue
				}
				// 丢弃含注释、全部字符串字面量、基数及超长数字字面量的表达式，防止业务值泄露至候选、描述或向量模型。
				if hasUnsafeMetricLiteral(idx.dialect, cleanExpr) {
					continue
				}
				finalExpr := cleanExpr
				// 严格对最终持久化表达式本身执行三层 sqlguard 校验，保证可直接采纳且零语法破坏。
				anchorSchema := idx.schemaByID[anchorTable.SchemaID]
				validationSQL := fmt.Sprintf(
					"SELECT %s AS metric_val FROM %s",
					finalExpr,
					sqlguard.QuoteQualifiedTable(idx.dialect, anchorSchema, anchorTable.Name),
				)
				checkRes := sqlguard.CheckReadOnly(idx.dialect, validationSQL)
				if !checkRes.Valid() {
					continue
				}
				if catProblems := sqlguard.CheckCatalogQuery(checkRes.Query, idx.staticCat, nil); len(catProblems) > 0 {
					continue
				}
				piiRes := sqlguard.CheckPII(checkRes.Query, idx.staticCat, idx.piiPolicies)
				if piiRes.Blocked {
					continue // 命中 PII block 列直接丢弃
				}

				// 去重并排除同术语下已有指标（保留字符串与 PG 双引号标识符大小写）。
				fp := metricFingerprint(idx.dialect, term.ID, finalExpr)
				if _, dup := existing[fp]; dup {
					continue
				}
				if _, dup := seenInQuery[fp]; dup {
					continue
				}
				seenInQuery[fp] = struct{}{}

				observedAlias := sanitizeObservedAlias(sel.Alias)
				entry, ok := agg[fp]
				if !ok {
					agg[fp] = &aggEntry{
						cand: MinedMetricCandidate{
							Fingerprint:       fp,
							TermID:            term.ID,
							TermName:          term.Name,
							AnchorSchema:      anchorSchema,
							AnchorTable:       anchorTable.Name,
							SQLExpression:     finalExpr,
							ObservedAlias:     observedAlias,
							Frequency:         item.count,
							SampleSQLRedacted: item.redactedSQL,
							GuardrailPassed:   true,
						},
						bestCount: item.count,
					}
					continue
				}
				entry.cand.Frequency += item.count
				if item.count > entry.bestCount {
					entry.bestCount = item.count
					entry.cand.SampleSQLRedacted = item.redactedSQL
					if observedAlias != "" {
						entry.cand.ObservedAlias = observedAlias
					}
				}
			}
		}
	}

	out := make([]MinedMetricCandidate, 0, len(agg))
	for _, entry := range agg {
		out = append(out, entry.cand)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Frequency != out[j].Frequency {
			return out[i].Frequency > out[j].Frequency
		}
		return out[i].Fingerprint < out[j].Fingerprint
	})
	if maxCandidates > 0 && len(out) > maxCandidates {
		out = out[:maxCandidates]
	}

	// 先填确定性回退名称与脱敏描述，确保模型不可用或失败时始终输出合法候选且不泄露常量至向量模型。
	for i := range out {
		out[i].Name = fallbackMetricName(out[i])
		out[i].Description = fallbackMetricDescription(idx.dialect, out[i])
	}

	enrichMetricNamesWithLLM(ctx, idx.dialect, out, chatModelID, fastChatModelID, chatLoader)
	return out
}

func isCandidateMetricExpression(expr string) bool {
	if aggOrDerivedPattern.MatchString(expr) {
		return true
	}
	return arithOpPattern.MatchString(expr)
}

func enrichMetricNamesWithLLM(
	ctx context.Context,
	dialect sqlguard.Dialect,
	candidates []MinedMetricCandidate,
	chatModelID, fastChatModelID string,
	chatLoader compiler.ChatModelLoader,
) {
	if len(candidates) == 0 || chatLoader == nil {
		return
	}
	modelID := strings.TrimSpace(fastChatModelID)
	if modelID == "" {
		modelID = strings.TrimSpace(chatModelID)
	}
	if modelID == "" {
		return
	}
	llm, err := chatLoader.GetChatModel(ctx, modelID)
	if err != nil || llm == nil {
		return
	}

	type promptItem struct {
		Index         int    `json:"index"`
		TermName      string `json:"term_name"`
		AnchorTable   string `json:"anchor_table"`
		SQLExpression string `json:"sql_expression"`
		ObservedAlias string `json:"observed_alias,omitempty"`
		SampleSQL     string `json:"sample_sql_redacted"`
	}

	for start := 0; start < len(candidates); start += metricNamingBatchSize {
		end := start + metricNamingBatchSize
		if end > len(candidates) {
			end = len(candidates)
		}
		batch := make([]promptItem, 0, end-start)
		for i := start; i < end; i++ {
			batch = append(batch, promptItem{
				Index:         i - start,
				TermName:      candidates[i].TermName,
				AnchorTable:   candidates[i].AnchorTable,
				SQLExpression: RedactSQL(dialect, candidates[i].SQLExpression),
				ObservedAlias: candidates[i].ObservedAlias,
				SampleSQL:     candidates[i].SampleSQLRedacted,
			})
		}
		payloadBytes, marshalErr := json.Marshal(batch)
		if marshalErr != nil {
			continue
		}
		msgs := []chat.Message{
			{
				Role:    "system",
				Content: "You are a data analytics engineer. Given redacted SQL metric expressions mined from query history, propose concise snake_case or business-readable metric names and one-sentence descriptions in Chinese. Return ONLY valid JSON: {\"metrics\":[{\"index\":0,\"name\":\"...\",\"description\":\"...\"}]}.",
			},
			{
				Role:    "user",
				Content: string(payloadBytes),
			},
		}
		parsed, invokeErr := compiler.InvokeJSONWithRetry[llmMetricNamingResponse](ctx, llm, nil, msgs, 1)
		if invokeErr != nil || parsed == nil {
			continue
		}
		for _, m := range parsed.Metrics {
			idx := start + m.Index
			if idx < start || idx >= end {
				continue
			}
			if name := strings.TrimSpace(m.Name); name != "" {
				candidates[idx].Name = truncateRunes(name, 120)
			}
			if desc := strings.TrimSpace(m.Description); desc != "" {
				candidates[idx].Description = truncateRunes(desc, 500)
			}
		}
	}
}

func sanitizeObservedAlias(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !isSafeIdentifierText(trimmed) {
		return ""
	}
	if pii.DetectColumn(trimmed, "", []any{trimmed}).PIIType != "" {
		return ""
	}
	return trimmed
}

func fallbackMetricName(c MinedMetricCandidate) string {
	if alias := sanitizeIdentifierName(c.ObservedAlias); alias != "" {
		return alias
	}
	expr := strings.ToLower(c.SQLExpression)
	var parts []string
	for _, fn := range []string{"sum", "avg", "count", "min", "max"} {
		if strings.Contains(expr, fn+"(") {
			parts = append(parts, fn)
			break
		}
	}
	for _, token := range extractIdentWords(expr) {
		switch token {
		case "sum", "avg", "count", "distinct", "min", "max", "case", "when", "then", "else", "end", "and", "or", "coalesce", "nullif", "cast", "as", "numeric", "decimal", "float":
			continue
		}
		parts = append(parts, token)
		if len(parts) >= 3 {
			break
		}
	}
	if len(parts) == 0 {
		return "mined_metric"
	}
	return truncateRunes(strings.Join(parts, "_"), 120)
}

func fallbackMetricDescription(dialect sqlguard.Dialect, c MinedMetricCandidate) string {
	return fmt.Sprintf("从历史查询中挖掘的高频指标表达式（频次 %d）：%s", c.Frequency, RedactSQL(dialect, c.SQLExpression))
}

func sanitizeIdentifierName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range trimmed {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			b.WriteRune(r)
		} else if unicode.IsSpace(r) || r == '-' {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

func extractIdentWords(s string) []string {
	var words []string
	n := len(s)
	for i := 0; i < n; {
		if !isIdentStart(s, i) {
			i++
			continue
		}
		j := i + 1
		for j < n && isIdentChar(s[j]) {
			j++
		}
		words = append(words, s[i:j])
		i = j
	}
	return words
}

// stripQuotedSegments 替换引号字符串内容为空格，用于安全检测未绑定参数占位符。
func stripQuotedSegments(dialect sqlguard.Dialect, s string) string {
	n := len(s)
	var b strings.Builder
	b.Grow(n)
	for i := 0; i < n; {
		ch := s[i]
		if ch == '\'' {
			i = skipQuoted(s, i, '\'', dialect == sqlguard.DialectMySQL)
			b.WriteByte(' ')
			continue
		}
		if ch == '"' && dialect == sqlguard.DialectMySQL {
			i = skipQuoted(s, i, '"', true)
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return b.String()
}

// stripTableQualifiers 剥离表达式中属于锚定表的别名限定符（如 o.amount / "o"."amount" / `o`.`amount` -> amount）。
func stripTableQualifiers(dialect sqlguard.Dialect, expr string, qualifiers map[string]struct{}) string {
	if len(qualifiers) == 0 {
		return expr
	}
	n := len(expr)
	var b strings.Builder
	b.Grow(n)

	for i := 0; i < n; {
		ch := expr[i]
		// 跳过单引号字面量，不修改字符串内容
		if ch == '\'' {
			end := skipQuoted(expr, i, '\'', dialect == sqlguard.DialectMySQL)
			b.WriteString(expr[i:end])
			i = end
			continue
		}
		if ch == '"' && dialect == sqlguard.DialectMySQL {
			end := skipQuoted(expr, i, '"', true)
			b.WriteString(expr[i:end])
			i = end
			continue
		}

		// 检查带引号限定符："alias". 或 `alias`.
		if (ch == '"' && dialect == sqlguard.DialectPostgres) || ch == '`' {
			end := skipQuoted(expr, i, ch, false)
			if end < n && expr[end] == '.' {
				ident := unquoteIdentToken(expr[i:end])
				if _, ok := qualifiers[strings.ToLower(ident)]; ok {
					i = end + 1
					continue
				}
			}
			b.WriteString(expr[i:end])
			i = end
			continue
		}

		// 检查裸限定符：alias.
		if isIdentStart(expr, i) {
			j := i + 1
			for j < n && isIdentChar(expr[j]) {
				j++
			}
			word := expr[i:j]
			if j < n && expr[j] == '.' && (i == 0 || expr[i-1] != '.') {
				if _, ok := qualifiers[strings.ToLower(word)]; ok {
					i = j + 1
					continue
				}
			}
			b.WriteString(word)
			i = j
			continue
		}

		b.WriteByte(ch)
		i++
	}
	return b.String()
}

func unquoteIdentToken(raw string) string {
	if len(raw) < 2 {
		return raw
	}
	q := raw[0]
	if (q == '"' || q == '`') && raw[len(raw)-1] == q {
		inner := raw[1 : len(raw)-1]
		return strings.ReplaceAll(inner, string([]byte{q, q}), string(q))
	}
	return raw
}

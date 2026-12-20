package miner

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
)

const (
	maxRedactedSQLRunes = 2000
	maxSafeIdentRunes   = 64
	maxSafeDigitRunLen  = 8
	redactedAliasToken  = "redacted_alias"
)

// isSafeIdentifierText 严格校验标识符/别名文本是否不包含 PII 或自由文本敏感信息：
// 1. 非空且长度不超过 64 runes；
// 2. 仅允许 Unicode 字母、数字与下划线（拦截 @、.、-、+、/、:、空格等，封堵邮箱/IP/URL/带符号电话/自由文本）；
// 3. 连续数字长度不超过 8 位（封堵 11 位手机号、16~19 位银行卡与 18 位身份证，同时保留 8 位日期后缀如 orders_20251220）。
func isSafeIdentifierText(ident string) bool {
	trimmed := strings.TrimSpace(ident)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > maxSafeIdentRunes {
		return false
	}
	digitRun := 0
	for _, r := range trimmed {
		if r == '_' || unicode.IsLetter(r) {
			digitRun = 0
			continue
		}
		if unicode.IsDigit(r) {
			digitRun++
			if digitRun > maxSafeDigitRunLen {
				return false
			}
			continue
		}
		return false
	}
	return true
}

func unquoteIdent(raw string) string {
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

// RedactSQL 使用引号/注释感知词法扫描器剥离注释并将全部字面量替换为 "?"，
// 同时对不安全的带引号标识符或 AS 别名（例如包含邮箱/长数字的别名）替换为 redacted_alias，
// 防止敏感别名落库或进入 LLM 提示词。
// 覆盖单/双引号字符串、PG 美元引用、十六进制/二进制/八进制字面量（0x/0b/0o）、
// 前缀引号字面量（E/X/B/N/U&/_charset'...'）以及带下划线分隔符的数字字面量。
// 保留安全关键字、标识符、PG $N 占位符及十进制 LIMIT/OFFSET/TOP 分页常量。
func RedactSQL(dialect sqlguard.Dialect, rawSQL string) string {
	return redactSQLWithPlaceholders(dialect, rawSQL, "?", "?", maxRedactedSQLRunes)
}

func redactSQLWithPlaceholders(
	dialect sqlguard.Dialect,
	rawSQL string,
	strPlaceholder, numPlaceholder string,
	maxRunes int,
) string {
	src := strings.TrimSpace(rawSQL)
	if src == "" {
		return ""
	}
	n := len(src)
	var b strings.Builder
	b.Grow(len(src))

	lastKeyword := ""
	preserveNextNumber := false
	pendingTopParen := false
	parenDepthAfterTop := 0

	appendSpace := func() {
		if b.Len() > 0 {
			last := b.String()[b.Len()-1]
			if last != ' ' && last != '(' && last != '.' {
				b.WriteByte(' ')
			}
		}
	}

	resetKeywordState := func() {
		preserveNextNumber = false
		lastKeyword = ""
	}

	for i := 0; i < n; {
		ch := src[i]

		// 1. 空白折叠
		if isASCIIOrUnicodeSpace(src, i) {
			_, sz := utf8.DecodeRuneInString(src[i:])
			if b.Len() > 0 && b.String()[b.Len()-1] != ' ' {
				b.WriteByte(' ')
			}
			i += sz
			continue
		}

		// 2. 注释剥离（防止注释携带敏感业务值或 PII）
		if ch == '-' && i+1 < n && src[i+1] == '-' {
			if dialect != sqlguard.DialectMySQL || i+2 >= n || isMySQLCommentDelim(src[i+2]) {
				nl := strings.IndexByte(src[i+2:], '\n')
				appendSpace()
				if nl < 0 {
					break
				}
				i += 2 + nl + 1
				continue
			}
		}
		if ch == '#' && dialect == sqlguard.DialectMySQL {
			nl := strings.IndexByte(src[i+1:], '\n')
			appendSpace()
			if nl < 0 {
				break
			}
			i += 1 + nl + 1
			continue
		}
		if ch == '/' && i+1 < n && src[i+1] == '*' {
			end, closed := findBlockCommentEnd(dialect, src, i)
			appendSpace()
			if !closed {
				break
			}
			i = end
			continue
		}

		// 3. 带前缀引号字面量：PG U&'...'，以及 E/e/X/x/B/b/N/n'...'
		if i == 0 || !isIdentChar(src[i-1]) {
			if (ch == 'U' || ch == 'u') && i+2 < n && src[i+1] == '&' && src[i+2] == '\'' {
				i = skipQuoted(src, i+2, '\'', dialect == sqlguard.DialectMySQL)
				b.WriteString(strPlaceholder)
				resetKeywordState()
				continue
			}
			if isQuotePrefixChar(ch) && i+1 < n && src[i+1] == '\'' {
				allowBackslash := dialect == sqlguard.DialectMySQL || (ch == 'E' || ch == 'e')
				i = skipQuoted(src, i+1, '\'', allowBackslash)
				b.WriteString(strPlaceholder)
				resetKeywordState()
				continue
			}
			// 3b. MySQL 字符集前缀字符串字面量（例如 _UTF8MB4'paid'）
			if ch == '_' && dialect == sqlguard.DialectMySQL {
				j := i + 1
				for j < n && isIdentChar(src[j]) {
					j++
				}
				if j > i+1 && j < n && src[j] == '\'' {
					i = skipQuoted(src, j, '\'', true)
					b.WriteString(strPlaceholder)
					resetKeywordState()
					continue
				}
			}
		}

		// 4. PG 美元引用字符串 $$...$$ 或 $tag$...$tag$；位置参数 $1 原样保留
		if ch == '$' && dialect == sqlguard.DialectPostgres {
			if tagEnd := matchDollarQuoteTag(src, i); tagEnd > i {
				tag := src[i : tagEnd+1]
				if closeIdx := strings.Index(src[tagEnd+1:], tag); closeIdx >= 0 {
					i = tagEnd + 1 + closeIdx + len(tag)
				} else {
					i = n
				}
				b.WriteString(strPlaceholder)
				resetKeywordState()
				continue
			}
			if i+1 < n && isDigit(src[i+1]) {
				j := i + 1
				for j < n && isDigit(src[j]) {
					j++
				}
				b.WriteString(src[i:j])
				i = j
				resetKeywordState()
				continue
			}
		}

		// 5. 单引号字符串字面量
		if ch == '\'' {
			allowBackslash := dialect == sqlguard.DialectMySQL
			i = skipQuoted(src, i, '\'', allowBackslash)
			b.WriteString(strPlaceholder)
			resetKeywordState()
			continue
		}

		// 6. 双引号：MySQL 默认按字符串脱敏，PostgreSQL 按标识符校验安全性（不安全替换占位符）
		if ch == '"' {
			if dialect == sqlguard.DialectMySQL {
				i = skipQuoted(src, i, '"', true)
				b.WriteString(strPlaceholder)
				resetKeywordState()
				continue
			}
			end := skipQuoted(src, i, '"', false)
			rawIdent := src[i:end]
			if isSafeIdentifierText(unquoteIdent(rawIdent)) {
				b.WriteString(rawIdent)
			} else {
				b.WriteString(`"` + redactedAliasToken + `"`)
			}
			i = end
			resetKeywordState()
			continue
		}

		// 7. 反引号标识符校验安全性（不安全如 `alice@example.com` 或 `13800138000` 替换为安全占位符）
		if ch == '`' {
			end := skipQuoted(src, i, '`', false)
			rawIdent := src[i:end]
			if isSafeIdentifierText(unquoteIdent(rawIdent)) {
				b.WriteString(rawIdent)
			} else {
				b.WriteString("`" + redactedAliasToken + "`")
			}
			i = end
			resetKeywordState()
			continue
		}

		// 8. 十六进制（0x...）、二进制（0b...）、八进制（0o...）字面量：
		//    整体脱敏，即便紧跟 LIMIT/OFFSET/TOP 也绝不保留原始内容（分页位使用 numPlaceholder 保证语法可解析）。
		if ch == '0' && i+1 < n && (i == 0 || !isIdentChar(src[i-1])) {
			if end, ok := scanRadixLiteralEnd(src, i); ok {
				if preserveNextNumber || (pendingTopParen && parenDepthAfterTop > 0) {
					b.WriteString(numPlaceholder)
				} else {
					b.WriteString(strPlaceholder)
				}
				i = end
				resetKeywordState()
				continue
			}
		}

		// 9. 独立十进制数值字面量（含 PG 16+ 下划线分隔符，排除标识符内数字）
		if isDigit(ch) || (ch == '.' && i+1 < n && isDigit(src[i+1])) {
			prevIdent := i > 0 && isIdentChar(src[i-1])
			if !prevIdent {
				j := scanNumberEnd(src, i)
				if preserveNextNumber || (pendingTopParen && parenDepthAfterTop > 0) {
					b.WriteString(src[i:j])
				} else {
					b.WriteString(numPlaceholder)
				}
				i = j
				resetKeywordState()
				continue
			}
		}

		// 10. 标识符 / 关键字（紧跟 AS 的裸别名同步执行安全性检查）
		if isIdentStart(src, i) {
			j := i
			for j < n && isIdentPart(src, j) {
				_, sz := utf8.DecodeRuneInString(src[j:])
				j += sz
			}
			word := src[i:j]
			upper := strings.ToUpper(word)
			if lastKeyword == "AS" && !isSafeIdentifierText(word) {
				b.WriteString(redactedAliasToken)
			} else {
				b.WriteString(word)
			}
			i = j
			if upper == "LIMIT" || upper == "OFFSET" || upper == "TOP" {
				lastKeyword = upper
				preserveNextNumber = true
				pendingTopParen = (upper == "TOP")
				parenDepthAfterTop = 0
			} else if upper == "ALL" && lastKeyword == "LIMIT" {
				preserveNextNumber = false
			} else {
				lastKeyword = upper
				preserveNextNumber = false
				pendingTopParen = false
				parenDepthAfterTop = 0
			}
			continue
		}

		// 11. 符号（跟踪 TOP (N) 括号层级）
		if ch == '(' {
			b.WriteByte(ch)
			i++
			if pendingTopParen {
				parenDepthAfterTop++
			}
			continue
		}
		if ch == ')' {
			b.WriteByte(ch)
			i++
			if pendingTopParen && parenDepthAfterTop > 0 {
				parenDepthAfterTop--
				if parenDepthAfterTop == 0 {
					pendingTopParen = false
					preserveNextNumber = false
				}
			}
			continue
		}
		if ch == ',' {
			// 兼容 MySQL "LIMIT offset, count" 语法：逗号后紧跟的十进制数字同样属于分页常量。
			b.WriteByte(ch)
			i++
			if lastKeyword == "" && b.Len() > 0 {
				if isInLimitClause(b.String()) {
					preserveNextNumber = true
				}
			}
			continue
		}

		r, sz := utf8.DecodeRuneInString(src[i:])
		b.WriteRune(r)
		i += sz
		if ch != '+' && ch != '-' {
			preserveNextNumber = false
		}
	}

	out := strings.TrimSpace(collapseSpaces(b.String()))
	return truncateRunes(out, maxRunes)
}

func isQuotePrefixChar(ch byte) bool {
	switch ch {
	case 'E', 'e', 'X', 'x', 'B', 'b', 'N', 'n':
		return true
	default:
		return false
	}
}

// scanRadixLiteralEnd 扫描 0x.../0b.../0o... 基数字面量结尾（含下划线分隔符）。
func scanRadixLiteralEnd(s string, start int) (int, bool) {
	n := len(s)
	if start+2 >= n || s[start] != '0' {
		return start, false
	}
	var validDigit func(byte) bool
	switch s[start+1] {
	case 'x', 'X':
		validDigit = isHexDigit
	case 'b', 'B':
		validDigit = func(b byte) bool { return b == '0' || b == '1' }
	case 'o', 'O':
		validDigit = func(b byte) bool { return b >= '0' && b <= '7' }
	default:
		return start, false
	}
	j := start + 2
	if j >= n || !validDigit(s[j]) {
		return start, false
	}
	for j < n && (validDigit(s[j]) || s[j] == '_') {
		j++
	}
	return j, true
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func isInLimitClause(prefix string) bool {
	upper := strings.ToUpper(prefix)
	idx := strings.LastIndex(upper, "LIMIT ")
	if idx < 0 {
		return false
	}
	tail := upper[idx+len("LIMIT "):]
	return !strings.ContainsAny(tail, ";()") && len(strings.Fields(tail)) <= 2
}

func collapseSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	return strings.TrimSpace(b.String())
}

func truncateRunes(s string, maxChars int) string {
	if maxChars <= 0 || utf8.RuneCountInString(s) <= maxChars {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxChars]) + "..."
}

func isASCIIOrUnicodeSpace(s string, i int) bool {
	if s[i] < utf8.RuneSelf {
		return s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\f' || s[i] == '\v'
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return unicode.IsSpace(r)
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '$'
}

func isIdentStart(s string, i int) bool {
	if s[i] < utf8.RuneSelf {
		ch := s[i]
		return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_'
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return unicode.IsLetter(r) || r == '_'
}

func isIdentPart(s string, i int) bool {
	if s[i] < utf8.RuneSelf {
		return isIdentChar(s[i])
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func isMySQLCommentDelim(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

func skipQuoted(s string, start int, quote byte, allowBackslash bool) int {
	n := len(s)
	i := start + 1
	for i < n {
		c := s[i]
		if allowBackslash && c == '\\' {
			i += 2
			continue
		}
		if c == quote {
			if i+1 < n && s[i+1] == quote {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return n
}

func scanNumberEnd(s string, start int) int {
	n := len(s)
	i := start
	for i < n && (isDigit(s[i]) || s[i] == '_') {
		i++
	}
	if i < n && s[i] == '.' && i+1 < n && isDigit(s[i+1]) {
		i++
		for i < n && (isDigit(s[i]) || s[i] == '_') {
			i++
		}
	}
	if i < n && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < n && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < n && isDigit(s[j]) {
			i = j
			for i < n && (isDigit(s[i]) || s[i] == '_') {
				i++
			}
		}
	}
	return i
}

func matchDollarQuoteTag(s string, start int) int {
	n := len(s)
	if start >= n || s[start] != '$' {
		return -1
	}
	if start+1 < n && s[start+1] == '$' {
		return start + 1
	}
	i := start + 1
	if i >= n || !(s[i] == '_' || (s[i] >= 'a' && s[i] <= 'z') || (s[i] >= 'A' && s[i] <= 'Z')) {
		return -1
	}
	for i < n {
		c := s[i]
		if c == '$' {
			return i
		}
		if !(c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || isDigit(c)) {
			return -1
		}
		i++
	}
	return -1
}

func findBlockCommentEnd(dialect sqlguard.Dialect, s string, start int) (int, bool) {
	n := len(s)
	if start+1 >= n || s[start] != '/' || s[start+1] != '*' {
		return start, false
	}
	depth := 1
	i := start + 2
	for i < n && depth > 0 {
		if dialect == sqlguard.DialectPostgres && i+1 < n && s[i] == '/' && s[i+1] == '*' {
			depth++
			i += 2
			continue
		}
		if i+1 < n && s[i] == '*' && s[i+1] == '/' {
			depth--
			i += 2
			continue
		}
		i++
	}
	return i, depth == 0
}

type metricTokKind uint8

const (
	metricTokIdent metricTokKind = iota + 1
	metricTokNumber
	metricTokOp
)

type metricToken struct {
	kind  metricTokKind
	text  string
	upper string
}

type caseBranchState uint8

const (
	caseStateWhen caseBranchState = iota + 1
	caseStateThen
	caseStateElse
)

// hasUnsafeMetricLiteral 使用严格正向语法状态机与 4 类数值位置白名单拦截敏感字面量：
// 1. 注释、全部字符串字面量与 0x/0b/0o 基数字面量在词法阶段即一律拒绝；
// 2. 若表达式不含任何数值常量（numberCount == 0），直接放行；
// 3. 若包含数值常量，则：
//    - CASE 必须为 searched CASE（CASE WHEN ...），每个 WHEN ... THEN 的原子子句仅允许：
//      <col> <ineq> 0 / 0 <ineq> <col>、<col> IS [NOT] NULL、<col> <cmp> <col>；
//    - WHEN ... THEN 之外仅允许算术/括号/分隔/强转运算符，严禁任何比较符与谓词关键字
//      （彻底封堵 IS [NOT] DISTINCT FROM、::int、MySQL <=> 等绕过）；
//    - WHEN ... THEN 之外的每个数值必须严格命中 4 类位置之一：
//      (a) CASE 分支 THEN/ELSE 处的 0/1；
//      (b) COALESCE/IFNULL/NULLIF 末尾的精确 0；
//      (c) ROUND/TRUNC/TRUNCATE 末尾的 0~4 精度；
//      (d) 乘除上下文的单一纯小数系数或十进制缩放因子（整条表达式至多 1 个，防复合算术合成常量）。
func hasUnsafeMetricLiteral(dialect sqlguard.Dialect, expr string) bool {
	tokens, ok := tokenizeMetricExpr(dialect, expr)
	if !ok {
		return true
	}

	numberCount := 0
	for _, tok := range tokens {
		if tok.kind == metricTokNumber {
			numberCount++
		}
	}
	if numberCount == 0 {
		return false
	}

	// 1. 校验 CASE ... END 状态机并标记 WHEN ... THEN 条件区间。
	inWhenMask := make([]bool, len(tokens))
	var caseStack []caseBranchState
	var caseWhenStart []int
	for i, tok := range tokens {
		if tok.kind != metricTokIdent {
			continue
		}
		switch tok.upper {
		case "CASE":
			// 严禁简单 CASE col WHEN 1 隐式等值比较。
			if i+1 >= len(tokens) || tokens[i+1].upper != "WHEN" {
				return true
			}
			caseStack = append(caseStack, caseStateWhen)
			caseWhenStart = append(caseWhenStart, -1)
		case "WHEN":
			if len(caseStack) == 0 {
				return true
			}
			top := len(caseStack) - 1
			if caseStack[top] != caseStateWhen && caseStack[top] != caseStateThen {
				return true
			}
			caseStack[top] = caseStateWhen
			caseWhenStart[top] = i + 1
		case "THEN":
			if len(caseStack) == 0 {
				return true
			}
			top := len(caseStack) - 1
			if caseStack[top] != caseStateWhen || caseWhenStart[top] < 0 {
				return true
			}
			start := caseWhenStart[top]
			if !isValidWhenClause(tokens[start:i]) {
				return true
			}
			for j := start; j < i; j++ {
				inWhenMask[j] = true
			}
			caseStack[top] = caseStateThen
			caseWhenStart[top] = -1
		case "ELSE":
			if len(caseStack) == 0 {
				return true
			}
			top := len(caseStack) - 1
			if caseStack[top] != caseStateThen {
				return true
			}
			caseStack[top] = caseStateElse
		case "END":
			if len(caseStack) == 0 {
				return true
			}
			top := len(caseStack) - 1
			if caseStack[top] != caseStateThen && caseStack[top] != caseStateElse {
				return true
			}
			caseStack = caseStack[:top]
			caseWhenStart = caseWhenStart[:top]
		}
	}
	if len(caseStack) != 0 {
		return true
	}

	// 2. 校验 WHEN ... THEN 之外的运算符、关键字及每个数值位置白名单。
	var parenStack []string
	scaleFactorCount := 0

	for i, tok := range tokens {
		if inWhenMask[i] {
			continue
		}
		prev := ""
		if i > 0 {
			prev = tokens[i-1].upper
		}
		next := ""
		if i+1 < len(tokens) {
			next = tokens[i+1].upper
		}

		switch tok.kind {
		case metricTokOp:
			if !isAllowedNonWhenOp(tok.text) {
				return true
			}
			if tok.text == "(" {
				call := ""
				if i > 0 && tokens[i-1].kind == metricTokIdent {
					call = tokens[i-1].upper
				}
				parenStack = append(parenStack, call)
			} else if tok.text == ")" {
				if len(parenStack) > 0 {
					parenStack = parenStack[:len(parenStack)-1]
				}
			}
		case metricTokIdent:
			if isForbiddenNonWhenKeyword(tok.upper) {
				return true
			}
			// DISTINCT 仅允许紧跟在 "(" 之后（如 COUNT(DISTINCT col)），阻断 IS DISTINCT FROM。
			if tok.upper == "DISTINCT" && prev != "(" {
				return true
			}
		case metricTokNumber:
			topCall := ""
			if len(parenStack) > 0 {
				topCall = parenStack[len(parenStack)-1]
			}

			// (a) CASE 分支 THEN/ELSE 处的 0/1。
			if isZeroOrOneLiteral(tok.text) &&
				(prev == "THEN" || prev == "ELSE") &&
				(next == "WHEN" || next == "ELSE" || next == "END") {
				continue
			}
			// (b) COALESCE / IFNULL / NULLIF 末尾的精确 0。
			if isExactZeroLiteral(tok.text) &&
				(topCall == "COALESCE" || topCall == "IFNULL" || topCall == "NULLIF") &&
				prev == "," && next == ")" {
				continue
			}
			// (c) ROUND / TRUNC / TRUNCATE 末尾的 0~4 精度。
			if isSafeRoundingScale(tok.text) &&
				(topCall == "ROUND" || topCall == "TRUNC" || topCall == "TRUNCATE") &&
				prev == "," && next == ")" {
				continue
			}
			// (d) 乘除上下文的单一纯小数系数或十进制缩放因子。
			if (prev == "*" || prev == "/" || next == "*" || next == "/") &&
				(isSafeDecimalCoefficient(tok.text) || isPowerOfTenScale(tok.text)) {
				scaleFactorCount++
				if scaleFactorCount > 1 {
					return true
				}
				continue
			}
			return true
		}
	}
	return false
}

func isAllowedNonWhenOp(op string) bool {
	switch op {
	case "(", ")", "+", "-", "*", "/", ",", ".", "::":
		return true
	default:
		return false
	}
}

func isForbiddenNonWhenKeyword(upper string) bool {
	switch upper {
	case "IS", "IN", "BETWEEN", "LIKE", "ILIKE", "RLIKE", "REGEXP",
		"SIMILAR", "SOUNDS", "OPERATOR", "FROM", "WHERE", "FILTER",
		"EXISTS", "ANY", "SOME", "ALL", "OVERLAPS":
		return true
	default:
		return false
	}
}

// isValidWhenClause 按顶层 AND / OR 切分 WHEN ... THEN 条件，
// 每个原子子句必须严格匹配以下三种安全形态之一：
// 1. <col> <ineq> 0 或 0 <ineq> <col>（无额外括号或算术偏移）；
// 2. <col> IS NULL 或 <col> IS NOT NULL；
// 3. <col> <cmp> <col>（两侧均为纯列引用）。
func isValidWhenClause(seg []metricToken) bool {
	if len(seg) == 0 {
		return false
	}
	parenDepth := 0
	start := 0
	for i := 0; i <= len(seg); i++ {
		split := i == len(seg)
		if !split {
			t := seg[i]
			if t.kind == metricTokOp && t.text == "(" {
				parenDepth++
			} else if t.kind == metricTokOp && t.text == ")" {
				if parenDepth == 0 {
					return false
				}
				parenDepth--
			} else if parenDepth == 0 && t.kind == metricTokIdent && (t.upper == "AND" || t.upper == "OR") {
				split = true
			}
		}
		if split {
			if !isValidWhenAtom(seg[start:i]) {
				return false
			}
			start = i + 1
		}
	}
	return parenDepth == 0
}

func isValidWhenAtom(atom []metricToken) bool {
	n := len(atom)
	if n < 3 {
		return false
	}
	// 形态 2：<col> IS NULL 或 <col> IS NOT NULL
	if atom[n-1].kind == metricTokIdent && atom[n-1].upper == "NULL" {
		if atom[n-2].kind == metricTokIdent && atom[n-2].upper == "IS" {
			return isPureColRefTokens(atom[:n-2])
		}
		if n >= 4 &&
			atom[n-2].kind == metricTokIdent && atom[n-2].upper == "NOT" &&
			atom[n-3].kind == metricTokIdent && atom[n-3].upper == "IS" {
			return isPureColRefTokens(atom[:n-3])
		}
		return false
	}
	// 查找顶层比较运算符（必须恰好出现 1 次）。
	opIdx := -1
	for i, t := range atom {
		if t.kind == metricTokOp && (t.text == "=" || isInequalityOp(t.text)) {
			if opIdx >= 0 {
				return false
			}
			opIdx = i
		}
	}
	if opIdx <= 0 || opIdx >= n-1 {
		return false
	}
	op := atom[opIdx].text
	// 形态 1：<col> <ineq> 0 或 0 <ineq> <col>
	if isInequalityOp(op) && isPureZeroSignComparison(atom, 0, opIdx, n-1) {
		return true
	}
	// 形态 3：<col> <cmp> <col>
	return isPureColRefTokens(atom[:opIdx]) && isPureColRefTokens(atom[opIdx+1:])
}

func tokenizeMetricExpr(dialect sqlguard.Dialect, expr string) ([]metricToken, bool) {
	src := strings.TrimSpace(expr)
	if src == "" {
		return nil, true
	}
	n := len(src)
	tokens := make([]metricToken, 0, 16)
	for i := 0; i < n; {
		ch := src[i]

		// 空白跳过。
		if isASCIIOrUnicodeSpace(src, i) {
			_, sz := utf8.DecodeRuneInString(src[i:])
			i += sz
			continue
		}

		// 1. 注释一律拒绝。
		if ch == '-' && i+1 < n && src[i+1] == '-' {
			if dialect != sqlguard.DialectMySQL || i+2 >= n || isMySQLCommentDelim(src[i+2]) {
				return nil, false
			}
		}
		if ch == '#' && dialect == sqlguard.DialectMySQL {
			return nil, false
		}
		if ch == '/' && i+1 < n && src[i+1] == '*' {
			return nil, false
		}

		// 2. 带前缀引号字面量一律拒绝。
		if i == 0 || !isIdentChar(src[i-1]) {
			if (ch == 'U' || ch == 'u') && i+2 < n && src[i+1] == '&' && src[i+2] == '\'' {
				return nil, false
			}
			if isQuotePrefixChar(ch) && i+1 < n && src[i+1] == '\'' {
				return nil, false
			}
			if ch == '_' && dialect == sqlguard.DialectMySQL {
				j := i + 1
				for j < n && isIdentChar(src[j]) {
					j++
				}
				if j > i+1 && j < n && src[j] == '\'' {
					return nil, false
				}
			}
		}

		// 3. PG 美元引用字符串一律拒绝；位置参数 $N 保留为标识符 token。
		if ch == '$' && dialect == sqlguard.DialectPostgres {
			if tagEnd := matchDollarQuoteTag(src, i); tagEnd > i {
				return nil, false
			}
			if i+1 < n && isDigit(src[i+1]) {
				j := i + 1
				for j < n && isDigit(src[j]) {
					j++
				}
				raw := src[i:j]
				tokens = append(tokens, metricToken{kind: metricTokIdent, text: raw, upper: raw})
				i = j
				continue
			}
		}

		// 4. 单引号字符串字面量一律拒绝。
		if ch == '\'' {
			return nil, false
		}

		// 5. 双引号：MySQL 视为字符串字面量拒绝，PG 视为标识符 token。
		if ch == '"' {
			if dialect == sqlguard.DialectMySQL {
				return nil, false
			}
			end := skipQuoted(src, i, '"', false)
			raw := src[i:end]
			tokens = append(tokens, metricToken{kind: metricTokIdent, text: raw, upper: strings.ToUpper(unquoteIdent(raw))})
			i = end
			continue
		}

		// 6. 反引号标识符 token。
		if ch == '`' {
			end := skipQuoted(src, i, '`', false)
			raw := src[i:end]
			tokens = append(tokens, metricToken{kind: metricTokIdent, text: raw, upper: strings.ToUpper(unquoteIdent(raw))})
			i = end
			continue
		}

		// 7. 十六进制 / 二进制 / 八进制字面量一律拒绝。
		if ch == '0' && i+1 < n && (i == 0 || !isIdentChar(src[i-1])) {
			if _, ok := scanRadixLiteralEnd(src, i); ok {
				return nil, false
			}
		}

		// 8. 独立十进制数值字面量 token。
		if isDigit(ch) || (ch == '.' && i+1 < n && isDigit(src[i+1])) {
			prevIdent := i > 0 && isIdentChar(src[i-1])
			if !prevIdent {
				j := scanNumberEnd(src, i)
				raw := src[i:j]
				tokens = append(tokens, metricToken{kind: metricTokNumber, text: raw, upper: raw})
				i = j
				continue
			}
		}

		// 9. 标识符 / 关键字 token。
		if isIdentStart(src, i) {
			j := i
			for j < n && isIdentPart(src, j) {
				_, sz := utf8.DecodeRuneInString(src[j:])
				j += sz
			}
			raw := src[i:j]
			tokens = append(tokens, metricToken{kind: metricTokIdent, text: raw, upper: strings.ToUpper(raw)})
			i = j
			continue
		}

		// 10. 三字符/双字符运算符（支持 MySQL <=> 与 PG :: 类型强转）。
		if i+2 < n && src[i:i+3] == "<=>" {
			tokens = append(tokens, metricToken{kind: metricTokOp, text: "<=>", upper: "<=>"})
			i += 3
			continue
		}
		if i+1 < n {
			two := src[i : i+2]
			if two == "<>" || two == "!=" || two == "<=" || two == ">=" || two == "::" {
				tokens = append(tokens, metricToken{kind: metricTokOp, text: two, upper: two})
				i += 2
				continue
			}
		}

		// 11. 单字符运算符或分隔符。
		_, sz := utf8.DecodeRuneInString(src[i:])
		op := src[i : i+sz]
		tokens = append(tokens, metricToken{kind: metricTokOp, text: op, upper: op})
		i += sz
	}
	return tokens, true
}

func isInequalityOp(op string) bool {
	switch op {
	case ">", "<", ">=", "<=", "<>", "!=":
		return true
	default:
		return false
	}
}

// isPureZeroSignComparison 仅放行无括号包裹、无算术偏移的纯零值符号判断：
// <col_ident> <op> 0 或 0 <op> <col_ident>（含可选 table.col 限定形式）。
func isPureZeroSignComparison(tokens []metricToken, left, opIdx, right int) bool {
	if left >= opIdx || opIdx >= right {
		return false
	}
	lhs := tokens[left:opIdx]
	rhs := tokens[opIdx+1 : right+1]
	if isPureColRefTokens(lhs) && len(rhs) == 1 && rhs[0].kind == metricTokNumber && isExactZeroLiteral(rhs[0].text) {
		return true
	}
	if len(lhs) == 1 && lhs[0].kind == metricTokNumber && isExactZeroLiteral(lhs[0].text) && isPureColRefTokens(rhs) {
		return true
	}
	return false
}

func isPureColRefTokens(seg []metricToken) bool {
	if len(seg) == 1 {
		return seg[0].kind == metricTokIdent
	}
	if len(seg) == 3 {
		return seg[0].kind == metricTokIdent && seg[1].kind == metricTokOp && seg[1].text == "." && seg[2].kind == metricTokIdent
	}
	return false
}

func isExactZeroLiteral(lit string) bool {
	return lit == "0" || lit == "0.0"
}

func isZeroOrOneLiteral(lit string) bool {
	return lit == "0" || lit == "0.0" || lit == "1" || lit == "1.0"
}

// isSafeDecimalCoefficient 仅放行不含下划线与科学计数法、整数位 1 位、小数位 1~4 位的纯小数系数（如 0.9、0.8、1.13）。
func isSafeDecimalCoefficient(lit string) bool {
	if strings.ContainsAny(lit, "_eE") {
		return false
	}
	dot := strings.IndexByte(lit, '.')
	if dot != 1 || !isDigit(lit[0]) {
		return false
	}
	frac := lit[dot+1:]
	if len(frac) < 1 || len(frac) > 4 {
		return false
	}
	for i := 0; i < len(frac); i++ {
		if !isDigit(frac[i]) {
			return false
		}
	}
	return true
}

func isPowerOfTenScale(lit string) bool {
	switch lit {
	case "10", "100", "1000", "10000", "10.0", "100.0", "1000.0", "10000.0":
		return true
	default:
		return false
	}
}

func isSafeRoundingScale(lit string) bool {
	return len(lit) == 1 && lit[0] >= '0' && lit[0] <= '4'
}

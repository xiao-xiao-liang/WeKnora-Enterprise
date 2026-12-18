package pii

import (
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Tencent/WeKnora/internal/types"
)

const (
	maxInspectValues         = 200
	defaultValueThreshold    = 0.60
	hintedValueThreshold     = 0.30
	secretNameConfidence     = 0.95
	hintedPatternConfidence  = 0.95
	patternOnlyConfidence    = 0.85
)

var (
	emailRE      = regexp.MustCompile(`^[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}$`)
	cnMobileRE   = regexp.MustCompile(`^(\+?86)?1[3-9]\d{9}$`)
	e164PhoneRE  = regexp.MustCompile(`^\+[1-9]\d{6,14}$`)
	cnIDCardRE   = regexp.MustCompile(`^\d{17}[0-9Xx]$`)
	idCardWeight = [17]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
	idCardCheck  = "10X98765432"

	cnProvinceCodes = map[string]struct{}{
		"11": {}, "12": {}, "13": {}, "14": {}, "15": {},
		"21": {}, "22": {}, "23": {},
		"31": {}, "32": {}, "33": {}, "34": {}, "35": {}, "36": {}, "37": {},
		"41": {}, "42": {}, "43": {}, "44": {}, "45": {}, "46": {},
		"50": {}, "51": {}, "52": {}, "53": {}, "54": {},
		"61": {}, "62": {}, "63": {}, "64": {}, "65": {},
		"71": {}, "81": {}, "82": {},
	}

	strongSecretTokens = map[string]struct{}{
		"password":    {},
		"passwd":      {},
		"pwd":         {},
		"passhash":    {},
		"secret":      {},
		"apikey":      {},
		"credential":  {},
		"credentials": {},
		"salt":        {},
		"ciphertext":  {},
	}
	strongSecretBigrams = map[string]struct{}{
		"password_hash":  {},
		"client_secret":  {},
		"app_secret":     {},
		"api_key":        {},
		"access_key":     {},
		"secret_key":     {},
		"private_key":    {},
		"priv_key":       {},
		"access_token":   {},
		"refresh_token":  {},
		"auth_token":     {},
		"session_token":  {},
		"bearer_token":   {},
		"oauth_token":    {},
		"signing_key":    {},
		"encryption_key": {},
		"master_key":     {},
	}
	nonSecretTokenMetricHints = map[string]struct{}{
		"count":      {},
		"num":        {},
		"total":      {},
		"usage":      {},
		"limit":      {},
		"len":        {},
		"length":     {},
		"prompt":     {},
		"completion": {},
		"input":      {},
		"output":     {},
		"max":        {},
		"min":        {},
		"avg":        {},
	}

	idCardHintTokens = map[string]struct{}{
		"idcard":       {},
		"sfz":          {},
		"shenfenzheng": {},
	}
	idCardHintBigrams = map[string]struct{}{
		"id_card":       {},
		"identity_no":   {},
		"identity_card": {},
		"cert_no":       {},
		"national_id":   {},
		"citizen_id":    {},
	}

	bankCardHintTokens = map[string]struct{}{
		"bankcard": {},
		"pan":      {},
	}
	bankCardHintBigrams = map[string]struct{}{
		"bank_card":    {},
		"card_no":      {},
		"card_num":     {},
		"card_number":  {},
		"bank_account": {},
		"bank_acct":    {},
		"acct_no":      {},
		"account_no":   {},
		"credit_card":  {},
		"debit_card":   {},
	}

	emailHintTokens = map[string]struct{}{
		"email":   {},
		"mail":    {},
		"mailbox": {},
	}
	emailHintBigrams = map[string]struct{}{
		"e_mail": {},
	}

	phoneHintTokens = map[string]struct{}{
		"phone":     {},
		"mobile":    {},
		"tel":       {},
		"telephone": {},
		"cell":      {},
		"cellphone": {},
		"shouji":    {},
		"dianhua":   {},
	}
	phoneHintBigrams = map[string]struct{}{
		"contact_phone": {},
	}

	ipHintTokens = map[string]struct{}{
		"ip":     {},
		"ipv4":   {},
		"ipv6":   {},
		"ipaddr": {},
	}
	ipHintBigrams = map[string]struct{}{
		"ip_address": {},
		"ip_addr":    {},
	}
)

// DetectResult 描述单列 PII 自动识别的类型、默认治理策略、置信度与命中依据。
type DetectResult struct {
	PIIType    string  `json:"pii_type"`
	Policy     string  `json:"pii_policy"`
	Confidence float64 `json:"confidence"`
	MatchedBy  string  `json:"matched_by"`
}

// DetectColumn 结合列名分词提示、字段类型与抽样非空值，对物理列执行多信号 PII 识别。
func DetectColumn(columnName, dataType string, nonNullValues []any) DetectResult {
	tokens, bigrams := tokenizeColumnName(columnName)
	if isSecretColumn(tokens, bigrams, dataType) {
		return DetectResult{
			PIIType:    types.OntologyPIITypeSecret,
			Policy:     types.DefaultPIIPolicyForType(types.OntologyPIITypeSecret),
			Confidence: secretNameConfidence,
			MatchedBy:  "column_name",
		}
	}

	samples := extractSampleStrings(nonNullValues, maxInspectValues)
	if len(samples) == 0 {
		return DetectResult{}
	}

	// 1. 中国大陆 18 位身份证（含行政区划前缀、出生日期与 MOD-11-2 校验位）
	idHint := hasNameHint(tokens, bigrams, idCardHintTokens, idCardHintBigrams)
	if res, ok := matchByRatio(types.OntologyPIITypeIDCard, samples, isValidChineseIDCard, idHint, hintedValueThreshold, defaultValueThreshold); ok {
		return res
	}

	// 2. 银行卡号（16~19 位 + Luhn 校验，强依赖列名提示以避免订单号/雪花 ID 误报）
	bankHint := hasNameHint(tokens, bigrams, bankCardHintTokens, bankCardHintBigrams)
	if bankHint {
		if res, ok := matchByRatio(types.OntologyPIITypeBankCard, samples, isValidBankCard, true, defaultValueThreshold, defaultValueThreshold); ok {
			return res
		}
	}

	// 3. 电子邮箱（无论是否带列名提示，均要求 >= 60% 非空样本命中）
	emailHint := hasNameHint(tokens, bigrams, emailHintTokens, emailHintBigrams)
	if res, ok := matchByRatio(types.OntologyPIITypeEmail, samples, isValidEmail, emailHint, defaultValueThreshold, defaultValueThreshold); ok {
		return res
	}

	// 4. 手机号 / E.164 国际电话（无列名提示时排除通用 id / *_id 主键列）
	phoneHint := hasNameHint(tokens, bigrams, phoneHintTokens, phoneHintBigrams)
	if phoneHint {
		if res, ok := matchByRatio(types.OntologyPIITypePhone, samples, isValidPhone, true, hintedValueThreshold, defaultValueThreshold); ok {
			return res
		}
	} else if !isGenericIDColumn(tokens) {
		if res, ok := matchByRatio(types.OntologyPIITypePhone, samples, isValidPhone, false, hintedValueThreshold, defaultValueThreshold); ok {
			return res
		}
	}

	// 5. IPv4 / IPv6 地址（需列名精确提示，防止版本号 1.2.3.4 误判）
	ipHint := hasNameHint(tokens, bigrams, ipHintTokens, ipHintBigrams)
	if ipHint {
		if res, ok := matchByRatio(types.OntologyPIITypeIPAddress, samples, isValidIPAddress, true, defaultValueThreshold, defaultValueThreshold); ok {
			return res
		}
	}

	return DetectResult{}
}

func matchByRatio(
	piiType string,
	samples []string,
	matcher func(string) bool,
	hasHint bool,
	hintThreshold float64,
	plainThreshold float64,
) (DetectResult, bool) {
	if len(samples) == 0 {
		return DetectResult{}, false
	}
	hits := 0
	for _, s := range samples {
		if matcher(s) {
			hits++
		}
	}
	if hits == 0 {
		return DetectResult{}, false
	}
	ratio := float64(hits) / float64(len(samples))
	threshold := plainThreshold
	if hasHint {
		threshold = hintThreshold
	}
	if ratio < threshold {
		return DetectResult{}, false
	}
	confidence := patternOnlyConfidence
	matchedBy := "value_pattern"
	if hasHint {
		confidence = hintedPatternConfidence
		matchedBy = "column_name+value_pattern"
	}
	return DetectResult{
		PIIType:    piiType,
		Policy:     types.DefaultPIIPolicyForType(piiType),
		Confidence: confidence,
		MatchedBy:  matchedBy,
	}, true
}

func isSecretColumn(tokens, bigrams []string, dataType string) bool {
	if len(tokens) == 0 {
		return false
	}
	for _, bg := range bigrams {
		if _, ok := strongSecretBigrams[bg]; ok {
			return true
		}
	}
	hasBareToken := false
	hasMetricToken := false
	for _, tok := range tokens {
		if _, ok := strongSecretTokens[tok]; ok {
			return true
		}
		if tok == "token" || tok == "tokens" {
			hasBareToken = true
		}
		if _, ok := nonSecretTokenMetricHints[tok]; ok {
			hasMetricToken = true
		}
	}
	if hasBareToken && !hasMetricToken && !isNumericOrBoolType(dataType) {
		return true
	}
	return false
}

func isNumericOrBoolType(dataType string) bool {
	lowered := strings.ToLower(strings.TrimSpace(dataType))
	if lowered == "" {
		return false
	}
	for _, tok := range []string{"int", "bigint", "smallint", "tinyint", "mediumint", "numeric", "decimal", "number", "float", "double", "real", "bool"} {
		if strings.Contains(lowered, tok) {
			return true
		}
	}
	return false
}

func isGenericIDColumn(tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	return tokens[len(tokens)-1] == "id"
}

func hasNameHint(tokens, bigrams []string, tokenSet, bigramSet map[string]struct{}) bool {
	for _, tok := range tokens {
		if _, ok := tokenSet[tok]; ok {
			return true
		}
	}
	for _, bg := range bigrams {
		if _, ok := bigramSet[bg]; ok {
			return true
		}
	}
	return false
}

// tokenizeColumnName 将 snake_case / kebab-case / camelCase 列名切分为小写词元与相邻二元组。
func tokenizeColumnName(name string) ([]string, []string) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, nil
	}
	var tokens []string
	var cur []rune
	runes := []rune(trimmed)
	flush := func() {
		if len(cur) > 0 {
			tokens = append(tokens, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}

	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if len(cur) > 0 && unicode.IsUpper(r) {
			prev := runes[i-1]
			var next rune
			if i+1 < len(runes) {
				next = runes[i+1]
			}
			// 切分 userID -> [user, id] 以及 HTTPServer -> [http, server]
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && next != 0 && unicode.IsLower(next)) {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()

	var bigrams []string
	for i := 0; i+1 < len(tokens); i++ {
		bigrams = append(bigrams, tokens[i]+"_"+tokens[i+1])
	}
	return tokens, bigrams
}

func extractSampleStrings(values []any, limit int) []string {
	if len(values) == 0 || limit <= 0 {
		return nil
	}
	out := make([]string, 0, min(len(values), limit))
	for _, v := range values {
		if len(out) >= limit {
			break
		}
		s, ok := valueToString(v)
		if !ok {
			continue
		}
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		out = append(out, s)
	}
	return out
}

func valueToString(v any) (string, bool) {
	if v == nil {
		return "", false
	}
	switch tv := v.(type) {
	case string:
		return tv, true
	case []byte:
		return string(tv), true
	case int:
		return strconv.Itoa(tv), true
	case int8:
		return strconv.FormatInt(int64(tv), 10), true
	case int16:
		return strconv.FormatInt(int64(tv), 10), true
	case int32:
		return strconv.FormatInt(int64(tv), 10), true
	case int64:
		return strconv.FormatInt(tv, 10), true
	case uint:
		return strconv.FormatUint(uint64(tv), 10), true
	case uint8:
		return strconv.FormatUint(uint64(tv), 10), true
	case uint16:
		return strconv.FormatUint(uint64(tv), 10), true
	case uint32:
		return strconv.FormatUint(uint64(tv), 10), true
	case uint64:
		return strconv.FormatUint(tv, 10), true
	case float32:
		return strconv.FormatFloat(float64(tv), 'f', -1, 32), true
	case float64:
		return strconv.FormatFloat(tv, 'f', -1, 64), true
	default:
		return fmt.Sprint(v), true
	}
}

func isValidChineseIDCard(s string) bool {
	if !cnIDCardRE.MatchString(s) {
		return false
	}
	if _, ok := cnProvinceCodes[s[:2]]; !ok {
		return false
	}
	birthStr := s[6:14]
	birth, err := time.Parse("20060102", birthStr)
	if err != nil {
		return false
	}
	if birth.Year() < 1900 || birth.Year() > 2100 {
		return false
	}
	sum := 0
	for i := 0; i < 17; i++ {
		sum += int(s[i]-'0') * idCardWeight[i]
	}
	expected := idCardCheck[sum%11]
	actual := s[17]
	if actual == 'x' {
		actual = 'X'
	}
	return actual == expected
}

func isValidBankCard(s string) bool {
	cleaned := stripCardSeparators(s)
	n := len(cleaned)
	if n < 16 || n > 19 {
		return false
	}
	if cleaned[0] < '3' || cleaned[0] > '6' {
		return false
	}
	for i := 0; i < n; i++ {
		if cleaned[i] < '0' || cleaned[i] > '9' {
			return false
		}
	}
	return passesLuhn(cleaned)
}

func stripCardSeparators(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '-' {
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func passesLuhn(digits string) bool {
	sum := 0
	double := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}

func isValidEmail(s string) bool {
	if len(s) > 254 {
		return false
	}
	if !emailRE.MatchString(s) {
		return false
	}
	at := strings.LastIndexByte(s, '@')
	if at <= 0 || at > 64 || at >= len(s)-1 {
		return false
	}
	local := s[:at]
	domain := s[at+1:]
	if strings.Contains(local, "..") || strings.Contains(domain, "..") {
		return false
	}
	if strings.HasPrefix(domain, ".") || strings.HasPrefix(domain, "-") {
		return false
	}
	return true
}

func isValidPhone(s string) bool {
	cleaned := normalizePhoneString(s)
	if cleaned == "" {
		return false
	}
	return cnMobileRE.MatchString(cleaned) || e164PhoneRE.MatchString(cleaned)
}

func normalizePhoneString(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case ' ', '-', '(', ')':
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isValidIPAddress(s string) bool {
	addr, err := netip.ParseAddr(s)
	return err == nil && addr.IsValid()
}

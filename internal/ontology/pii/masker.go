package pii

import (
	"fmt"
	"net/netip"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

const redactedPlaceholder = "[REDACTED]"

// MaskValue 根据 PII 类型对单个原始值执行确定性脱敏，保留基本可读格式且不泄露核心身份信息。
func MaskValue(piiType string, raw any) any {
	if raw == nil {
		return nil
	}
	kind := strings.ToLower(strings.TrimSpace(piiType))
	if kind == types.OntologyPIITypeNone {
		return raw
	}
	if kind == types.OntologyPIITypeSecret || kind == types.OntologyPIIPolicyBlock {
		return redactedPlaceholder
	}

	str, ok := valueToString(raw)
	if !ok {
		return raw
	}
	str = strings.TrimSpace(str)
	if str == "" {
		return str
	}

	switch kind {
	case types.OntologyPIITypePhone:
		return maskPhone(str)
	case types.OntologyPIITypeEmail:
		return maskEmail(str)
	case types.OntologyPIITypeIDCard:
		return maskKeepEdges(str, 4, 4)
	case types.OntologyPIITypeBankCard:
		return maskKeepEdges(stripCardSeparators(str), 4, 4)
	case types.OntologyPIITypeIPAddress:
		return maskIPAddress(str)
	default:
		return maskCustom(str)
	}
}

// MaskSampleValues 对样本切片逐项执行确定性脱敏，返回新切片而不篡改入参。
func MaskSampleValues(piiType string, samples []any) []any {
	if len(samples) == 0 {
		return nil
	}
	out := make([]any, len(samples))
	for i, v := range samples {
		out[i] = MaskValue(piiType, v)
	}
	return out
}

func maskPhone(s string) string {
	cleaned := normalizePhoneString(s)
	if cleaned == "" {
		return maskCustom(s)
	}
	prefix := ""
	body := cleaned
	if strings.HasPrefix(cleaned, "+86") && len(cleaned) > 7 {
		prefix = "+86"
		body = cleaned[3:]
	}
	runes := []rune(body)
	n := len(runes)
	if n >= 7 {
		return prefix + string(runes[:3]) + "****" + string(runes[n-4:])
	}
	if n >= 4 {
		return prefix + string(runes[:1]) + "***" + string(runes[n-2:])
	}
	return prefix + strings.Repeat("*", n)
}

func maskEmail(s string) string {
	at := strings.LastIndexByte(s, '@')
	if at <= 0 || at >= len(s)-1 {
		return maskCustom(s)
	}
	local := []rune(s[:at])
	domain := s[at+1:]
	return string(local[:1]) + "***@" + domain
}

func maskKeepEdges(s string, head, tail int) string {
	runes := []rune(s)
	n := len(runes)
	if n <= head+tail {
		return maskCustom(s)
	}
	return string(runes[:head]) + strings.Repeat("*", n-head-tail) + string(runes[n-tail:])
}

func maskIPAddress(s string) string {
	addr, err := netip.ParseAddr(s)
	if err != nil || !addr.IsValid() {
		return maskCustom(s)
	}
	if addr.Is4() {
		octets := addr.As4()
		return fmt.Sprintf("%d.%d.*.*", octets[0], octets[1])
	}
	parts := strings.Split(s, ":")
	if len(parts) >= 2 && (parts[0] != "" || parts[1] != "") {
		return parts[0] + ":" + parts[1] + ":****"
	}
	expanded := strings.Split(addr.StringExpanded(), ":")
	if len(expanded) >= 2 {
		return expanded[0] + ":" + expanded[1] + ":****"
	}
	return maskCustom(s)
}

func maskCustom(s string) string {
	runes := []rune(s)
	n := len(runes)
	if n <= 2 {
		return strings.Repeat("*", n)
	}
	return string(runes[:1]) + strings.Repeat("*", n-2) + string(runes[n-1:])
}

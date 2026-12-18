package pii

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestDetectColumn_SecretAndFalsePositives(t *testing.T) {
	for _, colName := range []string{
		"password",
		"user_passwd",
		"pwd",
		"password_hash",
		"clientSecret",
		"api_key",
		"privateKey",
		"access_token",
		"refreshToken",
		"salt",
	} {
		res := DetectColumn(colName, "varchar(255)", nil)
		require.Equalf(t, types.OntologyPIITypeSecret, res.PIIType, "col=%s", colName)
		require.Equalf(t, types.OntologyPIIPolicyBlock, res.Policy, "col=%s", colName)
		require.Equal(t, "column_name", res.MatchedBy)
	}

	// Non-secret token counters and numeric columns must not trigger secret detection.
	for _, tc := range []struct {
		name     string
		dataType string
		vals     []any
	}{
		{name: "prompt_tokens", dataType: "integer", vals: []any{120, 450}},
		{name: "token_count", dataType: "bigint", vals: []any{10, 20}},
		{name: "completion_tokens", dataType: "int", vals: []any{50, 60}},
		{name: "token_limit", dataType: "integer", vals: []any{4096}},
		{name: "paid_status", dataType: "varchar(32)", vals: []any{"paid", "pending"}},
		{name: "display_name", dataType: "varchar(64)", vals: []any{"Alice", "Bob"}},
		{name: "app_version", dataType: "varchar(32)", vals: []any{"1.2.3.4", "2.0.1.0"}},
		{name: "order_id", dataType: "bigint", vals: []any{int64(13812345678), int64(13912345678)}},
		{name: "order_no", dataType: "varchar(32)", vals: []any{"6222020200001234562", "6222020200001234570"}},
	} {
		res := DetectColumn(tc.name, tc.dataType, tc.vals)
		require.Emptyf(t, res.PIIType, "unexpected PII detection for %s: %+v", tc.name, res)
	}
}

func TestDetectColumn_StructuredPIITypes(t *testing.T) {
	t.Run("id_card MOD-11-2 validation", func(t *testing.T) {
		validIDs := []any{"11010119900307125X", "440301198805124520"}
		res := DetectColumn("user_cert_code", "varchar(18)", validIDs)
		require.Equal(t, types.OntologyPIITypeIDCard, res.PIIType)
		require.Equal(t, types.OntologyPIIPolicyMask, res.Policy)

		// Invalid checksum digit must not match id_card.
		invalidIDs := []any{"110101199003071251", "440301198805124529"}
		resBad := DetectColumn("id_card", "varchar(18)", invalidIDs)
		require.Empty(t, resBad.PIIType)
	})

	t.Run("bank_card requires hint and Luhn", func(t *testing.T) {
		validCards := []any{"6222020200001234562", "4532015112830366"}
		res := DetectColumn("bank_card_no", "varchar(32)", validCards)
		require.Equal(t, types.OntologyPIITypeBankCard, res.PIIType)
		require.Equal(t, types.OntologyPIIPolicyMask, res.Policy)

		// Same Luhn numbers on a generic order_no column must not be flagged as bank_card.
		resNoHint := DetectColumn("order_no", "varchar(32)", validCards)
		require.Empty(t, resNoHint.PIIType)

		// Invalid Luhn fails even with bank_card hint.
		resBadLuhn := DetectColumn("bank_card", "varchar(32)", []any{"6222020200001234561", "4532015112830367"})
		require.Empty(t, resBadLuhn.PIIType)
	})

	t.Run("email threshold and hint", func(t *testing.T) {
		res := DetectColumn("contact", "varchar(128)", []any{"alice@example.com", "bob@corp.org", "carol@test.io", "N/A"})
		require.Equal(t, types.OntologyPIITypeEmail, res.PIIType)
		require.Equal(t, types.OntologyPIIPolicyMask, res.Policy)
		require.Equal(t, "value_pattern", res.MatchedBy)

		// Below 60% (1/3 = 33.3%) must not detect email even with email name hint.
		below := []any{"alice@example.com", "unknown", "n/a"}
		require.Empty(t, DetectColumn("contact_text", "text", below).PIIType)
		require.Empty(t, DetectColumn("userEmail", "text", below).PIIType)

		// At or above 60% (2/3 = 66.7%) detects email both with and without hint.
		above := []any{"alice@example.com", "bob@corp.org", "n/a"}
		resHint := DetectColumn("userEmail", "text", above)
		require.Equal(t, types.OntologyPIITypeEmail, resHint.PIIType)
		require.Equal(t, "column_name+value_pattern", resHint.MatchedBy)
	})

	t.Run("phone mainland and E.164", func(t *testing.T) {
		res := DetectColumn("contact", "varchar(32)", []any{"13812345678", "+86 139-8765-4321", "+14155552671"})
		require.Equal(t, types.OntologyPIITypePhone, res.PIIType)
		require.Equal(t, types.OntologyPIIPolicyMask, res.Policy)

		// Dirty column with mobile name hint (>= 30%) still detects.
		dirty := []any{"13812345678", "not-set", "unknown"}
		resHint := DetectColumn("mobile_num", "varchar(32)", dirty)
		require.Equal(t, types.OntologyPIITypePhone, resHint.PIIType)
		require.Equal(t, "column_name+value_pattern", resHint.MatchedBy)
	})

	t.Run("ip_address requires hint", func(t *testing.T) {
		ips := []any{"192.168.1.10", "2001:db8::1"}
		res := DetectColumn("clientIP", "varchar(64)", ips)
		require.Equal(t, types.OntologyPIITypeIPAddress, res.PIIType)
		require.Equal(t, types.OntologyPIIPolicyMask, res.Policy)

		require.Empty(t, DetectColumn("node_tag", "varchar(64)", ips).PIIType)
	})
}

func TestMaskValueAndSampleValues(t *testing.T) {
	require.Nil(t, MaskValue(types.OntologyPIITypePhone, nil))
	require.Equal(t, "plain", MaskValue(types.OntologyPIITypeNone, "plain"))
	require.Equal(t, "[REDACTED]", MaskValue(types.OntologyPIITypeSecret, "s3cr3t"))
	require.Equal(t, "[REDACTED]", MaskValue(types.OntologyPIIPolicyBlock, "raw"))

	require.Equal(t, "138****5678", MaskValue(types.OntologyPIITypePhone, "13812345678"))
	require.Equal(t, "+86138****5678", MaskValue(types.OntologyPIITypePhone, "+86 138-1234-5678"))
	require.Equal(t, "138****5678", MaskValue(types.OntologyPIITypePhone, int64(13812345678)))

	require.Equal(t, "a***@example.com", MaskValue(types.OntologyPIITypeEmail, "alice@example.com"))
	require.Equal(t, "张***@example.com", MaskValue(types.OntologyPIITypeEmail, []byte("张三@example.com")))

	require.Equal(t, "1101**********1234", MaskValue(types.OntologyPIITypeIDCard, "110101199001011234"))
	require.Equal(t, "6222********1234", MaskValue(types.OntologyPIITypeBankCard, "6222 0212 3456 1234"))
	require.Equal(t, "192.168.*.*", MaskValue(types.OntologyPIITypeIPAddress, "192.168.10.25"))
	require.Equal(t, "2001:db8:****", MaskValue(types.OntologyPIITypeIPAddress, "2001:db8::1"))

	// UTF-8 rune-safe custom masking
	require.Equal(t, "张*明", MaskValue(types.OntologyPIITypeCustom, "张伟明"))
	require.Equal(t, "**", MaskValue(types.OntologyPIITypeCustom, "李四"))
	require.Equal(t, "*", MaskValue(types.OntologyPIITypeCustom, "王"))

	orig := []any{"13812345678", "13900001111"}
	masked := MaskSampleValues(types.OntologyPIITypePhone, orig)
	require.Equal(t, []any{"138****5678", "139****1111"}, masked)
	require.Equal(t, []any{"13812345678", "13900001111"}, orig)
	require.Nil(t, MaskSampleValues(types.OntologyPIITypePhone, nil))
}

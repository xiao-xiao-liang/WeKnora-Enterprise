package sqlguard

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func buildPIITestCatalogAndPolicies() (*StaticCatalog, *StaticPIIPolicies) {
	cat := NewStaticCatalog().
		AddTable("public", "users", []string{"id", "name", "phone", "email", "id_card", "bank_card", "ip_address", "secret_key", "custom_tag"}).
		AddTable("public", "orders", []string{"id", "user_id", "amount", "status", "contact_phone"})

	policies := NewStaticPIIPolicies().
		Add("public", "users", "phone", types.OntologyPIITypePhone, types.OntologyPIIPolicyMask).
		Add("public", "users", "email", types.OntologyPIITypeEmail, types.OntologyPIIPolicyMask).
		Add("public", "users", "id_card", types.OntologyPIITypeIDCard, types.OntologyPIIPolicyMask).
		Add("public", "users", "bank_card", types.OntologyPIITypeBankCard, types.OntologyPIIPolicyMask).
		Add("public", "users", "ip_address", types.OntologyPIITypeIPAddress, types.OntologyPIIPolicyMask).
		Add("public", "users", "secret_key", types.OntologyPIITypeSecret, types.OntologyPIIPolicyBlock).
		Add("public", "users", "custom_tag", "", types.OntologyPIIPolicyMask).
		Add("public", "orders", "contact_phone", types.OntologyPIITypePhone, types.OntologyPIIPolicyAllow)

	return cat, policies
}

func TestCheckPII_BlockClausesAndCountStarExceptionDualDialect(t *testing.T) {
	cat, policies := buildPIITestCatalogAndPolicies()

	blockedCases := []struct {
		name string
		sql  string
	}{
		{name: "select_direct", sql: "SELECT id, secret_key FROM users"},
		{name: "select_star", sql: "SELECT * FROM users"},
		{name: "select_qualified_star", sql: "SELECT u.* FROM users u JOIN orders o ON o.user_id = u.id"},
		{name: "where_predicate", sql: "SELECT u.id FROM users u WHERE u.secret_key = 'abc'"},
		{name: "join_on", sql: "SELECT o.id FROM orders o JOIN users u ON u.secret_key = o.status"},
		{name: "group_by", sql: "SELECT u.id FROM users u GROUP BY u.id, u.secret_key"},
		{name: "having", sql: "SELECT u.id FROM users u GROUP BY u.id HAVING MAX(u.secret_key) > ''"},
		{name: "order_by", sql: "SELECT u.id FROM users u ORDER BY u.secret_key DESC"},
		{name: "cte_inner_reference", sql: "WITH s AS (SELECT id, secret_key FROM users) SELECT id FROM s"},
		{name: "derived_subquery_star", sql: "SELECT id FROM (SELECT * FROM users) t"},
		{name: "correlated_subquery", sql: "SELECT o.id FROM orders o WHERE EXISTS (SELECT 1 FROM users u WHERE u.id = o.user_id AND u.secret_key = 'x')"},
		{name: "count_on_blocked_col", sql: "SELECT COUNT(u.secret_key) AS cnt FROM users u"},
	}

	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			for _, tc := range blockedCases {
				t.Run(tc.name, func(t *testing.T) {
					parsed, err := Parse(dialect, tc.sql)
					require.NoError(t, err)
					res := CheckPII(parsed, cat, policies)
					assert.True(t, res.Blocked, "expected SQL to be blocked: %s", tc.sql)
					assert.NotEmpty(t, res.BlockedColumns)
					assert.Contains(t, res.BlockReason, types.ErrOntologyPIIBlocked.Error())
				})
			}

			// 纯 COUNT(*) 统计包含 block 列的表行数应放行且无需脱敏
			parsedStarCount, err := Parse(dialect, "SELECT COUNT(*) AS user_cnt FROM users")
			require.NoError(t, err)
			starRes := CheckPII(parsedStarCount, cat, policies)
			assert.False(t, starRes.Blocked)
			assert.Empty(t, starRes.MaskColumns)

			// SELECT 输出别名与 block 列同名但不访问物理 block 列，ORDER BY 别名不应误杀
			parsedAlias, err := Parse(dialect, "SELECT u.id AS secret_key FROM users u ORDER BY secret_key")
			require.NoError(t, err)
			aliasRes := CheckPII(parsedAlias, cat, policies)
			assert.False(t, aliasRes.Blocked)

			if dialect == DialectPostgres {
				parsedFilter, err := Parse(dialect, "SELECT COUNT(*) FILTER (WHERE u.secret_key IS NOT NULL) FROM users u")
				require.NoError(t, err)
				filterRes := CheckPII(parsedFilter, cat, policies)
				assert.True(t, filterRes.Blocked)
			}
		})
	}
}

func TestCheckPII_MaskLineageAndCountExemptionDualDialect(t *testing.T) {
	cat, policies := buildPIITestCatalogAndPolicies()

	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			// 1. 直接列、别名、表达式与显式别名值暴露聚合
			q1 := `
SELECT
	u.id,
	u.phone,
	u.email AS user_email,
	COALESCE(u.phone, '') AS contact,
	LOWER(u.email) AS normalized_email,
	CASE WHEN u.id > 0 THEN u.id_card ELSE '' END AS card_no,
	MIN(u.phone) AS min_phone,
	MAX(u.email) AS max_email,
	COUNT(u.phone) AS phone_cnt,
	COUNT(DISTINCT u.email) AS distinct_email_cnt,
	COALESCE(COUNT(u.id_card), 0) AS safe_cnt,
	u.custom_tag AS tag
FROM users u
GROUP BY u.id, u.phone, u.email, u.id_card, u.custom_tag`
			parsed1, err := Parse(dialect, q1)
			require.NoError(t, err)
			res1 := CheckPII(parsed1, cat, policies)
			require.False(t, res1.Blocked)
			assert.Equal(t, map[string]string{
				"phone":            types.OntologyPIITypePhone,
				"user_email":       types.OntologyPIITypeEmail,
				"contact":          types.OntologyPIITypePhone,
				"normalized_email": types.OntologyPIITypeEmail,
				"card_no":          types.OntologyPIITypeIDCard,
				"min_phone":        types.OntologyPIITypePhone,
				"max_email":        types.OntologyPIITypeEmail,
				"tag":              types.OntologyPIITypeCustom,
			}, res1.MaskColumns)
			assert.NotContains(t, res1.MaskColumns, "id")
			assert.NotContains(t, res1.MaskColumns, "phone_cnt")
			assert.NotContains(t, res1.MaskColumns, "distinct_email_cnt")
			assert.NotContains(t, res1.MaskColumns, "safe_cnt")

			// 2. STRING_AGG / GROUP_CONCAT 值拼接聚合必须脱敏
			var aggSQL string
			if dialect == DialectPostgres {
				aggSQL = "SELECT STRING_AGG(u.phone, ',') AS phones FROM users u"
			} else {
				aggSQL = "SELECT GROUP_CONCAT(u.phone) AS phones FROM users u"
			}
			parsedAgg, err := Parse(dialect, aggSQL)
			require.NoError(t, err)
			resAgg := CheckPII(parsedAgg, cat, policies)
			assert.False(t, resAgg.Blocked)
			assert.Equal(t, map[string]string{"phones": types.OntologyPIITypePhone}, resAgg.MaskColumns)

			// 3. CTE 与派生子查询血缘向上传播
			qCTE := `
WITH base AS (
	SELECT u.id, LOWER(u.email) AS mail, COALESCE(u.phone, '') AS mobile
	FROM users u
)
SELECT sub.id, sub.mail AS contact_mail, sub.mobile
FROM (SELECT id, mail, mobile FROM base) sub`
			parsedCTE, err := Parse(dialect, qCTE)
			require.NoError(t, err)
			resCTE := CheckPII(parsedCTE, cat, policies)
			assert.False(t, resCTE.Blocked)
			assert.Equal(t, map[string]string{
				"contact_mail": types.OntologyPIITypeEmail,
				"mobile":       types.OntologyPIITypePhone,
			}, resCTE.MaskColumns)

			// 4. UNION ALL 跨分支合并血缘（第二分支含 PII 列）
			qUnion := `
SELECT o.status AS contact_val FROM orders o
UNION ALL
SELECT u.phone AS contact_val FROM users u`
			parsedUnion, err := Parse(dialect, qUnion)
			require.NoError(t, err)
			resUnion := CheckPII(parsedUnion, cat, policies)
			assert.False(t, resUnion.Blocked)
			assert.Equal(t, map[string]string{"contact_val": types.OntologyPIITypePhone}, resUnion.MaskColumns)

			// 5. 同名输出列按 ExecuteReadOnly 重名规则对齐（仅第一列 phone 需要脱敏，第二列 orders.contact_phone AS phone 为 allow）
			qDup := `SELECT u.phone, o.contact_phone AS phone FROM users u JOIN orders o ON o.user_id = u.id`
			parsedDup, err := Parse(dialect, qDup)
			require.NoError(t, err)
			resDup := CheckPII(parsedDup, cat, policies)
			assert.False(t, resDup.Blocked)
			assert.Equal(t, map[string]string{"phone": types.OntologyPIITypePhone}, resDup.MaskColumns)
			assert.NotContains(t, resDup.MaskColumns, "phone_1")

			// 反之：第一列 allow，第二列 mask -> 仅 phone_1 脱敏
			qDup2 := `SELECT o.contact_phone AS phone, u.phone FROM orders o JOIN users u ON o.user_id = u.id`
			parsedDup2, err := Parse(dialect, qDup2)
			require.NoError(t, err)
			resDup2 := CheckPII(parsedDup2, cat, policies)
			assert.False(t, resDup2.Blocked)
			assert.Equal(t, map[string]string{"phone_1": types.OntologyPIITypePhone}, resDup2.MaskColumns)
			assert.NotContains(t, resDup2.MaskColumns, "phone")

			// 6. 无别名表达式输出列名兜底与 MaskByIndex 对齐
			qUnaliased := `SELECT LOWER(u.email) FROM users u`
			parsedUnaliased, err := Parse(dialect, qUnaliased)
			require.NoError(t, err)
			resUnaliased := CheckPII(parsedUnaliased, cat, policies)
			assert.Equal(t, types.OntologyPIITypeEmail, resUnaliased.MaskByIndex[0])

			// 7. 嵌套标量子查询（如 COALESCE((SELECT u.phone ...), '') AS contact）传播 mask 血缘
			qNestedScalar := `SELECT o.id, COALESCE((SELECT u.phone FROM users u WHERE u.id = o.user_id LIMIT 1), '') AS contact FROM orders o`
			parsedNestedScalar, err := Parse(dialect, qNestedScalar)
			require.NoError(t, err)
			resNestedScalar := CheckPII(parsedNestedScalar, cat, policies)
			assert.False(t, resNestedScalar.Blocked)
			assert.Equal(t, map[string]string{"contact": types.OntologyPIITypePhone}, resNestedScalar.MaskColumns)
		})
	}
}

func TestCheckPII_CTEAndTableColumnAliasListDualDialect(t *testing.T) {
	cat, policies := buildPIITestCatalogAndPolicies()

	for _, dialect := range []Dialect{DialectPostgres, DialectMySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			// 1. 验收复现场景：WITH x(contact) AS (SELECT phone FROM users) SELECT contact FROM x
			qSimple := `WITH x(contact) AS (SELECT phone FROM users) SELECT contact FROM x`
			parsedSimple, err := Parse(dialect, qSimple)
			require.NoError(t, err)
			resSimple := CheckPII(parsedSimple, cat, policies)
			require.False(t, resSimple.Blocked)
			assert.Equal(t, map[string]string{"contact": types.OntologyPIITypePhone}, resSimple.MaskColumns)

			maskedSimple, maskedCols := ApplyPIIMaskingWithResult(&connector.QueryResult{
				Columns:  []string{"contact"},
				Rows:     []map[string]any{{"contact": "13812345678"}},
				RowCount: 1,
			}, resSimple)
			assert.Equal(t, []string{"contact"}, maskedCols)
			assert.Equal(t, "138****5678", maskedSimple.Rows[0]["contact"])

			// 2. 多列重命名 + SELECT * + 链式 CTE 重命名
			qMulti := `
WITH x(uid, contact_mail) AS (SELECT id, LOWER(email) FROM users),
     y(user_id, mail_copy) AS (SELECT uid, contact_mail FROM x)
SELECT * FROM y`
			parsedMulti, err := Parse(dialect, qMulti)
			require.NoError(t, err)
			resMulti := CheckPII(parsedMulti, cat, policies)
			require.False(t, resMulti.Blocked)
			assert.Equal(t, map[string]string{"mail_copy": types.OntologyPIITypeEmail}, resMulti.MaskColumns)

			// 3. 递归 CTE 显式列名列表
			qRecursive := `
WITH RECURSIVE x(uid, contact) AS (
	SELECT id, phone FROM users
	UNION ALL
	SELECT u.id, x.contact FROM users u JOIN x ON u.id = x.uid
)
SELECT uid, contact FROM x`
			parsedRec, err := Parse(dialect, qRecursive)
			require.NoError(t, err)
			resRec := CheckPII(parsedRec, cat, policies)
			require.False(t, resRec.Blocked)
			assert.Equal(t, map[string]string{"contact": types.OntologyPIITypePhone}, resRec.MaskColumns)

			// 4. PostgreSQL 派生子查询/CTE 表别名/物理表显式列重命名（含 mask 与 block 列）
			if dialect == DialectPostgres {
				qDerivedCols := `SELECT sub.contact FROM (SELECT phone FROM users) AS sub(contact)`
				parsedDerived, err := Parse(dialect, qDerivedCols)
				require.NoError(t, err)
				resDerived := CheckPII(parsedDerived, cat, policies)
				assert.Equal(t, map[string]string{"contact": types.OntologyPIITypePhone}, resDerived.MaskColumns)

				qCTEAliasCols := `WITH x AS (SELECT phone FROM users) SELECT y.contact FROM x AS y(contact)`
				parsedCTEAlias, err := Parse(dialect, qCTEAliasCols)
				require.NoError(t, err)
				resCTEAlias := CheckPII(parsedCTEAlias, cat, policies)
				assert.Equal(t, map[string]string{"contact": types.OntologyPIITypePhone}, resCTEAlias.MaskColumns)

				// users 第 3 列为 phone (mask)，第 8 列为 secret_key (block)
				qPhysMask := `SELECT u.c3 FROM users AS u(c1, c2, c3)`
				parsedPhysMask, err := Parse(dialect, qPhysMask)
				require.NoError(t, err)
				resPhysMask := CheckPII(parsedPhysMask, cat, policies)
				assert.False(t, resPhysMask.Blocked)
				assert.Equal(t, map[string]string{"c3": types.OntologyPIITypePhone}, resPhysMask.MaskColumns)

				qPhysBlock := `SELECT u.c8 FROM users AS u(c1, c2, c3, c4, c5, c6, c7, c8, c9)`
				parsedPhysBlock, err := Parse(dialect, qPhysBlock)
				require.NoError(t, err)
				resPhysBlock := CheckPII(parsedPhysBlock, cat, policies)
				assert.True(t, resPhysBlock.Blocked)
			}
		})
	}
}

func TestApplyPIIMasking_DoesNotMutateInputAndMasksSafely(t *testing.T) {
	origRow1 := map[string]any{
		"id":         1,
		"phone":      "13812345678",
		"user_email": "alice@example.com",
		"tag":        "vip-alpha",
		"missing":    "",
	}
	origRow2 := map[string]any{
		"id":         2,
		"phone":      nil,
		"user_email": "bob@corp.org",
		"tag":        "secret123",
	}
	orig := &connector.QueryResult{
		Columns:  []string{"id", "phone", "USER_EMAIL", "tag", "missing"},
		Rows:     []map[string]any{origRow1, origRow2},
		RowCount: 2,
	}

	maskMap := map[string]string{
		"phone":      types.OntologyPIITypePhone,
		"user_email": types.OntologyPIITypeEmail,
		"tag":        "", // 空类型兜底为 custom，绝不返回明文
	}

	masked, maskedCols := ApplyPIIMasking(orig, maskMap)
	require.NotNil(t, masked)
	require.NotSame(t, orig, masked)
	assert.Equal(t, []string{"phone", "USER_EMAIL", "tag"}, maskedCols)

	// 验证入参未被原地篡改
	assert.Equal(t, "13812345678", orig.Rows[0]["phone"])
	assert.Equal(t, "alice@example.com", orig.Rows[0]["user_email"])
	assert.Equal(t, "vip-alpha", orig.Rows[0]["tag"])

	// 验证返回副本已脱敏且无明文
	assert.Equal(t, "138****5678", masked.Rows[0]["phone"])
	assert.Equal(t, "a***@example.com", masked.Rows[0]["user_email"])
	assert.Equal(t, "v*******a", masked.Rows[0]["tag"])
	assert.Nil(t, masked.Rows[1]["phone"])
	assert.Equal(t, "b***@corp.org", masked.Rows[1]["user_email"])
	assert.Equal(t, "s*******3", masked.Rows[1]["tag"])
}

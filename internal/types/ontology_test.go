package types

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOntologyStringListValueAndScan(t *testing.T) {
	t.Run("Value handles empty and populated slices", func(t *testing.T) {
		var nilList OntologyStringList
		val, err := nilList.Value()
		require.NoError(t, err)
		require.Equal(t, []byte("[]"), val)

		emptyList := OntologyStringList{}
		val, err = emptyList.Value()
		require.NoError(t, err)
		require.Equal(t, []byte("[]"), val)

		populated := OntologyStringList{"public", "sales"}
		val, err = populated.Value()
		require.NoError(t, err)
		require.Equal(t, []byte(`["public","sales"]`), val)
	})

	t.Run("Scan handles nil, bytes, string, null, and invalid types", func(t *testing.T) {
		var list OntologyStringList

		require.NoError(t, list.Scan(nil))
		require.Empty(t, list)

		require.NoError(t, list.Scan([]byte(`["orders","customers"]`)))
		require.Equal(t, OntologyStringList{"orders", "customers"}, list)

		require.NoError(t, list.Scan(`["a","b"]`))
		require.Equal(t, OntologyStringList{"a", "b"}, list)

		require.NoError(t, list.Scan("null"))
		require.NotNil(t, list)
		require.Empty(t, list)

		require.NoError(t, list.Scan(""))
		require.NotNil(t, list)
		require.Empty(t, list)

		require.Error(t, list.Scan(12345))
		require.Error(t, list.Scan([]byte("{invalid-json")))
	})
}

func TestOntologyEnumValidators(t *testing.T) {
	require.True(t, IsValidOntologyDialect("postgres"))
	require.True(t, IsValidOntologyDialect("MySQL"))
	require.False(t, IsValidOntologyDialect("sqlite"))
	require.False(t, IsValidOntologyDialect(""))

	for _, status := range []string{
		OntologyCompileStatusIdle,
		OntologyCompileStatusPending,
		OntologyCompileStatusRunning,
		OntologyCompileStatusSucceeded,
		OntologyCompileStatusFailed,
		OntologyCompileStatusCanceled,
	} {
		require.True(t, IsValidOntologyCompileStatus(status))
	}
	require.False(t, IsValidOntologyCompileStatus("unknown"))

	require.True(t, IsValidOntologyCompileMode(OntologyCompileModeIncremental))
	require.True(t, IsValidOntologyCompileMode(OntologyCompileModeFull))
	require.False(t, IsValidOntologyCompileMode("partial"))

	for _, stage := range []string{
		OntologyCompileStageIngest,
		OntologyCompileStagePerTable,
		OntologyCompileStageCrossTable,
	} {
		require.True(t, IsValidOntologyCompileStage(stage))
	}
	require.False(t, IsValidOntologyCompileStage("unknown"))

	for _, objType := range []string{
		OntologyObjectTypeTerm,
		OntologyObjectTypeColumnAttribute,
		OntologyObjectTypeSQLAttribute,
		OntologyObjectTypeTable,
		OntologyObjectTypeColumn,
	} {
		require.True(t, IsValidOntologyObjectType(objType))
	}
	require.False(t, IsValidOntologyObjectType("schema"))

	for _, fkSource := range []string{
		OntologyFKSourceDeclared,
		OntologyFKSourceInferred,
		OntologyFKSourceManual,
	} {
		require.True(t, IsValidOntologyFKSource(fkSource))
	}
	require.False(t, IsValidOntologyFKSource("auto"))
	require.False(t, IsValidOntologyFKSource(""))
}

func TestOntologyTableNames(t *testing.T) {
	require.Equal(t, "ont_databases", OntologyDatabase{}.TableName())
	require.Equal(t, "ont_schemas", OntologySchema{}.TableName())
	require.Equal(t, "ont_tables", OntologyTable{}.TableName())
	require.Equal(t, "ont_columns", OntologyColumn{}.TableName())
	require.Equal(t, "ont_foreign_keys", OntologyForeignKey{}.TableName())
	require.Equal(t, "ont_terms", OntologyTerm{}.TableName())
	require.Equal(t, "ont_table_terms", OntologyTableTerm{}.TableName())
	require.Equal(t, "ont_term_families", OntologyTermFamily{}.TableName())
	require.Equal(t, "ont_column_attributes", OntologyColumnAttribute{}.TableName())
	require.Equal(t, "ont_semantic_fks", OntologySemanticFK{}.TableName())
	require.Equal(t, "ont_sql_attributes", OntologySQLAttribute{}.TableName())
	require.Equal(t, "ont_compilation_runs", OntologyCompilationRun{}.TableName())
	require.Equal(t, "ont_embeddings", OntologyEmbedding{}.TableName())
}

func TestOntologyDatabaseJSONOmitsCiphertext(t *testing.T) {
	db := OntologyDatabase{
		ID:                   "db-1",
		TenantID:             42,
		Name:                 "sales_pg",
		Dialect:              OntologyDialectPostgres,
		ConnectionCiphertext: "enc:super-secret-ciphertext",
		Host:                 "db.internal",
		Port:                 5432,
		DatabaseName:         "sales",
		Username:             "readonly",
		SchemaWhitelist:      OntologyStringList{"public"},
		CompileStatus:        OntologyCompileStatusIdle,
	}

	raw, err := json.Marshal(db)
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	_, hasCipher := decoded["connection_ciphertext"]
	require.False(t, hasCipher)
	_, hasLegacyCipher := decoded["ConnectionCiphertext"]
	require.False(t, hasLegacyCipher)
	require.NotContains(t, string(raw), "super-secret-ciphertext")
	require.Equal(t, "sales_pg", decoded["name"])
}

func TestOntologyV2ErrorsAndGovernanceFields(t *testing.T) {
	errs := []error{
		ErrOntologyObjectNotFound,
		ErrOntologySemanticFKConflict,
		ErrOntologyTermFamilyConflict,
		ErrOntologySQLAttributeConflict,
		ErrOntologyInvalidSQLAttribute,
	}
	seenMsg := make(map[string]struct{}, len(errs))
	for _, err := range errs {
		require.NotNil(t, err)
		require.NotEmpty(t, err.Error())
		_, dup := seenMsg[err.Error()]
		require.False(t, dup, "duplicate error message: %s", err.Error())
		seenMsg[err.Error()] = struct{}{}
	}

	fk := OntologySemanticFK{
		ID:             "sfk-1",
		TenantID:       10,
		DatabaseID:     "db-1",
		SourceColumnID: "col-1",
		TargetColumnID: "col-2",
		SourceType:     OntologyFKSourceManual,
		IsDataBacked:   false,
		IsDefaultJoin:  true,
		Certified:      true,
		IsRejected:     true,
	}
	fkRaw, err := json.Marshal(fk)
	require.NoError(t, err)
	var fkDecoded map[string]any
	require.NoError(t, json.Unmarshal(fkRaw, &fkDecoded))
	require.Equal(t, OntologyFKSourceManual, fkDecoded["source_type"])
	require.Equal(t, true, fkDecoded["certified"])
	require.Equal(t, true, fkDecoded["is_rejected"])

	fam := OntologyTermFamily{
		ID:         "fam-1",
		TenantID:   10,
		DatabaseID: "db-1",
		Name:       "orders",
		Pattern:    "orders_*",
		TermIDs:    OntologyStringList{"t-1", "t-2"},
		Certified:  true,
	}
	famRaw, err := json.Marshal(fam)
	require.NoError(t, err)
	var famDecoded map[string]any
	require.NoError(t, json.Unmarshal(famRaw, &famDecoded))
	require.Equal(t, true, famDecoded["certified"])
}

func TestOntologyPhase8PIIAndModelFields(t *testing.T) {
	for _, piiType := range []string{
		OntologyPIITypeNone,
		OntologyPIITypePhone,
		OntologyPIITypeEmail,
		OntologyPIITypeIDCard,
		OntologyPIITypeBankCard,
		OntologyPIITypeIPAddress,
		OntologyPIITypeSecret,
		OntologyPIITypeCustom,
	} {
		require.True(t, IsValidOntologyPIIType(piiType))
	}
	require.False(t, IsValidOntologyPIIType("ssn"))

	for _, policy := range []string{
		"",
		OntologyPIIPolicyAllow,
		OntologyPIIPolicyMask,
		OntologyPIIPolicyBlock,
	} {
		require.True(t, IsValidOntologyPIIPolicy(policy))
	}
	require.False(t, IsValidOntologyPIIPolicy("redact"))

	require.Equal(t, OntologyPIIPolicyBlock, DefaultPIIPolicyForType(OntologyPIITypeSecret))
	for _, maskType := range []string{
		OntologyPIITypePhone,
		OntologyPIITypeEmail,
		OntologyPIITypeIDCard,
		OntologyPIITypeBankCard,
		OntologyPIITypeIPAddress,
		OntologyPIITypeCustom,
	} {
		require.Equal(t, OntologyPIIPolicyMask, DefaultPIIPolicyForType(maskType))
	}
	require.Equal(t, OntologyPIIPolicyAllow, DefaultPIIPolicyForType(OntologyPIITypeNone))
	require.Equal(t, OntologyPIIPolicyAllow, DefaultPIIPolicyForType("unknown"))

	require.NotNil(t, ErrOntologyPIIBlocked)
	require.NotEmpty(t, ErrOntologyPIIBlocked.Error())
	require.NotEqual(t, ErrOntologyInvalidSQLAttribute.Error(), ErrOntologyPIIBlocked.Error())

	db := OntologyDatabase{
		ID:               "db-1",
		TenantID:         10,
		Name:             "sales",
		Dialect:          OntologyDialectPostgres,
		ChatModelID:      "chat-1",
		FastChatModelID:  "fast-chat-1",
		EmbeddingModelID: "emb-1",
		RerankModelID:    "rerank-1",
	}
	dbRaw, err := json.Marshal(db)
	require.NoError(t, err)
	var dbDecoded map[string]any
	require.NoError(t, json.Unmarshal(dbRaw, &dbDecoded))
	require.Equal(t, "fast-chat-1", dbDecoded["fast_chat_model_id"])
	require.Equal(t, "rerank-1", dbDecoded["rerank_model_id"])

	col := OntologyColumn{
		ID:           "col-1",
		TenantID:     10,
		DatabaseID:   "db-1",
		TableID:      "tbl-1",
		Name:         "mobile",
		PIIType:      OntologyPIITypePhone,
		PIIPolicy:    OntologyPIIPolicyMask,
		PIICertified: true,
	}
	colRaw, err := json.Marshal(col)
	require.NoError(t, err)
	var colDecoded map[string]any
	require.NoError(t, json.Unmarshal(colRaw, &colDecoded))
	require.Equal(t, OntologyPIITypePhone, colDecoded["pii_type"])
	require.Equal(t, OntologyPIIPolicyMask, colDecoded["pii_policy"])
	require.Equal(t, true, colDecoded["pii_certified"])
}

func TestOntologyPhase9DialectsCronAndMiningTypes(t *testing.T) {
	// P9.1 仅定义 4 个新方言常量；分阶段启用策略要求连接器/护栏就绪前不得放行。
	require.Equal(t, "doris", OntologyDialectDoris)
	require.Equal(t, "duckdb", OntologyDialectDuckDB)
	require.Equal(t, "clickhouse", OntologyDialectClickHouse)
	require.Equal(t, "mssql", OntologyDialectMSSQL)
	for _, pendingDialect := range []string{
		OntologyDialectDoris,
		OntologyDialectDuckDB,
		OntologyDialectClickHouse,
		OntologyDialectMSSQL,
	} {
		require.False(t, IsValidOntologyDialect(pendingDialect), "P9.1 must not enable %s yet", pendingDialect)
	}

	// 合法 Cron 表达式与 IANA 时区
	for _, tc := range []struct {
		name string
		expr string
		tz   string
	}{
		{name: "five fields utc default", expr: "0 2 * * *", tz: ""},
		{name: "every 15 minutes", expr: "*/15 * * * *", tz: "UTC"},
		{name: "hourly descriptor", expr: "@hourly", tz: "Asia/Shanghai"},
		{name: "daily descriptor", expr: "@daily", tz: "America/New_York"},
		{name: "weekly descriptor", expr: "@weekly", tz: "UTC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next, err := ValidateOntologySyncCron(tc.expr, tc.tz)
			require.NoError(t, err)
			require.True(t, next.After(time.Now().UTC().Add(-time.Second)))
			require.Equal(t, time.UTC, next.Location())
		})
	}

	// 非法 Cron 与高频风暴拦截
	for _, tc := range []struct {
		name string
		expr string
		tz   string
	}{
		{name: "empty expression", expr: "   ", tz: "UTC"},
		{name: "embedded CRON_TZ prefix", expr: "CRON_TZ=UTC 0 2 * * *", tz: "UTC"},
		{name: "embedded TZ prefix", expr: "tz=Asia/Shanghai 0 2 * * *", tz: "UTC"},
		{name: "invalid timezone", expr: "0 2 * * *", tz: "Mars/Olympus"},
		{name: "Local timezone rejected", expr: "0 2 * * *", tz: "Local"},
		{name: "lowercase local timezone rejected", expr: "0 2 * * *", tz: "local"},
		{name: "uppercase LOCAL timezone rejected", expr: "0 2 * * *", tz: "LOCAL"},
		{name: "every 5 minutes rejected", expr: "*/5 * * * *", tz: "UTC"},
		{name: "burst minutes rejected", expr: "0,5 * * * *", tz: "UTC"},
		{name: "every descriptor below min rejected", expr: "@every 10m", tz: "UTC"},
		{name: "every 15m rejected for multi-instance drift", expr: "@every 15m", tz: "UTC"},
		{name: "every 1h rejected for multi-instance drift", expr: "@every 1h", tz: "UTC"},
		{name: "uppercase EVERY rejected", expr: "@EVERY 30m", tz: "UTC"},
		{name: "invalid syntax", expr: "not a cron", tz: "UTC"},
		{name: "never fires date", expr: "0 0 30 2 *", tz: "UTC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateOntologySyncCron(tc.expr, tc.tz)
			require.ErrorIs(t, err, ErrOntologyInvalidCron)
		})
	}

	// 挖掘枚举校验
	require.True(t, IsValidOntologyMiningSourceType(OntologyMiningSourceUpload))
	require.True(t, IsValidOntologyMiningSourceType(OntologyMiningSourceDBStats))
	require.False(t, IsValidOntologyMiningSourceType("manual"))

	for _, status := range []string{
		OntologyMiningRunStatusPending,
		OntologyMiningRunStatusRunning,
		OntologyMiningRunStatusSucceeded,
		OntologyMiningRunStatusFailed,
	} {
		require.True(t, IsValidOntologyMiningRunStatus(status))
	}
	require.False(t, IsValidOntologyMiningRunStatus("canceled"))

	require.True(t, IsValidOntologyMiningCandidateType(OntologyMiningCandidateTypeSemanticFK))
	require.True(t, IsValidOntologyMiningCandidateType(OntologyMiningCandidateTypeSQLAttribute))
	require.False(t, IsValidOntologyMiningCandidateType("term"))

	for _, status := range []string{
		OntologyMiningCandidateStatusPending,
		OntologyMiningCandidateStatusAccepted,
		OntologyMiningCandidateStatusRejected,
	} {
		require.True(t, IsValidOntologyMiningCandidateStatus(status))
	}
	require.False(t, IsValidOntologyMiningCandidateStatus("ignored"))

	// 哨兵错误唯一性与非空校验
	phase9Errs := []error{
		ErrOntologyInvalidCron,
		ErrOntologyMiningRunNotFound,
		ErrOntologyMiningCandidateNotFound,
		ErrOntologyQueryHistoryUnsupported,
	}
	seen := make(map[string]struct{}, len(phase9Errs))
	for _, err := range phase9Errs {
		require.NotNil(t, err)
		require.NotEmpty(t, err.Error())
		_, dup := seen[err.Error()]
		require.False(t, dup)
		seen[err.Error()] = struct{}{}
	}

	// 表名与 JSON 序列化
	require.Equal(t, "ont_query_history_runs", OntologyQueryHistoryRun{}.TableName())
	require.Equal(t, "ont_mining_candidates", OntologyMiningCandidate{}.TableName())

	nextAt := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	db := OntologyDatabase{
		ID:                     "db-9",
		SyncEnabled:            true,
		SyncCron:               "0 2 * * *",
		SyncTimezone:           "Asia/Shanghai",
		NextSyncAt:             &nextAt,
		LastScheduledCompileAt: &nextAt,
		LastScheduleError:      "transient error",
	}
	dbRaw, err := json.Marshal(db)
	require.NoError(t, err)
	var dbDecoded map[string]any
	require.NoError(t, json.Unmarshal(dbRaw, &dbDecoded))
	require.Equal(t, true, dbDecoded["sync_enabled"])
	require.Equal(t, "0 2 * * *", dbDecoded["sync_cron"])
	require.Equal(t, "Asia/Shanghai", dbDecoded["sync_timezone"])
	require.Equal(t, "transient error", dbDecoded["last_schedule_error"])

	run := OntologyQueryHistoryRun{
		ID:               "run-1",
		TenantID:         1,
		DatabaseID:       "db-9",
		SourceType:       OntologyMiningSourceUpload,
		Status:           OntologyMiningRunStatusSucceeded,
		TotalQueries:     20,
		ParsedQueries:    18,
		FKCandidates:     2,
		MetricCandidates: 3,
	}
	runRaw, err := json.Marshal(run)
	require.NoError(t, err)
	var runDecoded map[string]any
	require.NoError(t, json.Unmarshal(runRaw, &runDecoded))
	require.Equal(t, OntologyMiningSourceUpload, runDecoded["source_type"])
	require.Equal(t, float64(18), runDecoded["parsed_queries"])

	cand := OntologyMiningCandidate{
		ID:                "cand-1",
		TenantID:          1,
		DatabaseID:        "db-9",
		RunID:             "run-1",
		CandidateType:     OntologyMiningCandidateTypeSQLAttribute,
		Fingerprint:       "abc123",
		Status:            OntologyMiningCandidateStatusPending,
		Payload:           JSONMap{"name": "gmv"},
		Frequency:         7,
		SampleSQLRedacted: "SELECT SUM(amount) FROM orders WHERE status = ?",
	}
	candRaw, err := json.Marshal(cand)
	require.NoError(t, err)
	var candDecoded map[string]any
	require.NoError(t, json.Unmarshal(candRaw, &candDecoded))
	require.Equal(t, "abc123", candDecoded["fingerprint"])
	require.Equal(t, float64(7), candDecoded["frequency"])
	require.Equal(t, "SELECT SUM(amount) FROM orders WHERE status = ?", candDecoded["sample_sql_redacted"])
}

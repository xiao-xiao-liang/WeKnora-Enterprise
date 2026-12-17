package types

import (
	"encoding/json"
	"testing"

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

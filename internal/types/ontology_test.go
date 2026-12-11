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

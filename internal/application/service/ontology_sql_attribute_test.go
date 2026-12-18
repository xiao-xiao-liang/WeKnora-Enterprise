package service

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type stubSQLAttrConnector struct {
	*stubServiceConnector
	execFn func(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error)
}

func (c *stubSQLAttrConnector) ExecuteReadOnly(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error) {
	if c.execFn != nil {
		return c.execFn(ctx, query, timeout, maxRows)
	}
	return &connector.QueryResult{}, nil
}

func setupSQLAttributeTestEnv(t *testing.T) (
	*stubOntologyDBRepo,
	*stubOntologyCatalogRepo,
	*stubServiceSemanticRepo,
	*stubServiceVectorStore,
	*stubSQLAttrConnector,
	interfaces.OntologyGovernanceService,
	interfaces.OntologyCompileService,
) {
	t.Helper()
	ctx := context.Background()
	dbRepo := newStubOntologyDBRepo(true)
	catalogRepo := newStubOntologyCatalogRepo(true, dbRepo)
	semanticRepo := newStubServiceSemanticRepo(true, catalogRepo)
	vecStore := &stubServiceVectorStore{}
	conn := &stubSQLAttrConnector{stubServiceConnector: &stubServiceConnector{catalog: catalogRepo}}
	dbSvc := &stubServiceDBService{conn: conn}
	modelSvc := &stubServiceModelSvc{}

	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID:                   "db-1",
		TenantID:             10,
		Name:                 "sales_db",
		Dialect:              types.OntologyDialectPostgres,
		ConnectionCiphertext: "enc:super-secret-cipher-xyz",
		EmbeddingModelID:     "emb-1",
		CompileStatus:        types.OntologyCompileStatusSucceeded,
	}))
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID:               "db-other",
		TenantID:         10,
		Name:             "other_db",
		Dialect:          types.OntologyDialectPostgres,
		EmbeddingModelID: "emb-1",
	}))
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID:               "db-t20",
		TenantID:         20,
		Name:             "tenant20_db",
		Dialect:          types.OntologyDialectPostgres,
		EmbeddingModelID: "emb-1",
	}))

	require.NoError(t, catalogRepo.UpsertSchema(ctx, &types.OntologySchema{
		ID: "sch-1", TenantID: 10, DatabaseID: "db-1", Name: "public",
	}))
	require.NoError(t, catalogRepo.UpsertTable(ctx, &types.OntologyTable{
		ID: "tbl-orders-bridge", TenantID: 10, DatabaseID: "db-1", SchemaID: "sch-1",
		Name: "order_tags", IsJunctionTable: true,
	}))
	require.NoError(t, catalogRepo.UpsertTable(ctx, &types.OntologyTable{
		ID: "tbl-orders", TenantID: 10, DatabaseID: "db-1", SchemaID: "sch-1",
		Name: "orders", PK: types.OntologyStringList{"id"}, IsJunctionTable: false,
	}))
	require.NoError(t, catalogRepo.UpsertTable(ctx, &types.OntologyTable{
		ID: "tbl-other", TenantID: 10, DatabaseID: "db-other", SchemaID: "sch-other",
		Name: "other_tbl",
	}))

	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-ord-id", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders",
		Name: "id", DataType: "bigint", OrdinalPosition: 1,
	}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-ord-amt", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders",
		Name: "amount", DataType: "numeric", OrdinalPosition: 2,
	}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-ord-disc", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders",
		Name: "discount", DataType: "numeric", OrdinalPosition: 3,
	}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-ord-withdraw", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders",
		Name: "withdrawal_fee", DataType: "numeric", OrdinalPosition: 4,
	}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-ord-status", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders",
		Name: "status", DataType: "text", OrdinalPosition: 5,
	}))

	// Link tbl-orders-bridge first, then tbl-orders so anchor selection proves non-junction preference.
	_, err := semanticRepo.UpsertTableTerm(ctx, "tbl-orders-bridge", &types.OntologyTerm{
		ID: "term-ord", TenantID: 10, DatabaseID: "db-1", Name: "Order",
		DisplayName: "Order", Description: "Order term", Certified: true,
	})
	require.NoError(t, err)
	_, err = semanticRepo.UpsertTableTerm(ctx, "tbl-orders", &types.OntologyTerm{
		ID: "term-ord", TenantID: 10, DatabaseID: "db-1", Name: "Order",
		DisplayName: "Order", Description: "Order term", Certified: true,
	})
	require.NoError(t, err)

	// Unlinked term with no physical table
	semanticRepo.mu.Lock()
	semanticRepo.terms["term-orphan"] = &types.OntologyTerm{
		ID: "term-orphan", TenantID: 10, DatabaseID: "db-1", Name: "OrphanMetric",
	}
	semanticRepo.mu.Unlock()

	_, err = semanticRepo.UpsertTableTerm(ctx, "tbl-other", &types.OntologyTerm{
		ID: "term-other", TenantID: 10, DatabaseID: "db-other", Name: "OtherTerm",
	})
	require.NoError(t, err)

	govSvc := NewOntologyGovernanceService(dbRepo, catalogRepo, semanticRepo, dbSvc, vecStore, modelSvc)
	compileSvc := NewOntologyCompileService(dbRepo, catalogRepo, &stubOntologyTaskEnqueuer{})
	compileSvc.SetSemanticRepository(semanticRepo)
	return dbRepo, catalogRepo, semanticRepo, vecStore, conn, govSvc, compileSvc
}

func TestOntologySQLAttribute_LiteAndIDORIsolation(t *testing.T) {
	ctx := context.Background()
	liteDB := newStubOntologyDBRepo(false)
	liteCat := newStubOntologyCatalogRepo(false, liteDB)
	liteSem := newStubServiceSemanticRepo(false, liteCat)
	liteSvc := NewOntologyGovernanceService(liteDB, liteCat, liteSem, nil, nil, nil)

	_, err := liteSvc.ListSQLAttributes(ctx, 10, "db-1", nil)
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = liteSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = liteSvc.CreateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeCreateInput{})
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	_, err = liteSvc.DeleteSQLAttribute(ctx, 10, "db-1", "sa-1")
	require.ErrorIs(t, err, types.ErrOntologyUnavailable)

	_, _, _, _, _, govSvc, _ := setupSQLAttributeTestEnv(t)

	// Cross-tenant access
	_, err = govSvc.ListSQLAttributes(ctx, 20, "db-1", nil)
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)
	_, err = govSvc.ValidateSQLAttribute(ctx, 20, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID: "term-ord", SQLExpression: "COUNT(*)",
	})
	require.ErrorIs(t, err, types.ErrOntologyDatabaseNotFound)

	// Cross-DB IDOR on term_id during Create & Validate
	_, err = govSvc.CreateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeCreateInput{
		TermID: "term-other", Name: "net_rev", SQLExpression: "SELECT 1",
	})
	require.ErrorIs(t, err, types.ErrOntologyObjectNotFound)

	_, err = govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID: "term-other", SQLExpression: "SELECT 1",
	})
	require.ErrorIs(t, err, types.ErrOntologyObjectNotFound)

	// Cross-DB IDOR on Update & Delete
	_, err = govSvc.UpdateSQLAttribute(ctx, 10, "db-other", "sa-nonexistent", &interfaces.OntologySQLAttributeUpdateInput{})
	require.ErrorIs(t, err, types.ErrOntologyObjectNotFound)
	_, err = govSvc.DeleteSQLAttribute(ctx, 10, "db-other", "sa-nonexistent")
	require.ErrorIs(t, err, types.ErrOntologyObjectNotFound)
}

func TestOntologySQLAttribute_ValidateAndDryRun(t *testing.T) {
	ctx := context.Background()
	dbRepo, catalogRepo, semanticRepo, _, conn, govSvc, _ := setupSQLAttributeTestEnv(t)

	// 1. Expression mode validates against non-junction anchor table (public.orders) and reports referenced columns.
	res, err := govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-ord",
		SQLExpression: "SUM(amount - discount)",
	})
	require.NoError(t, err)
	require.True(t, res.Valid)
	require.Equal(t, "expression", res.Mode)
	require.Equal(t, []string{"public.orders"}, res.ReferencedTables)
	require.Equal(t, []string{"public.orders.amount", "public.orders.discount"}, res.ReferencedColumns)
	require.Empty(t, res.Errors)

	// 1.1 COUNT(*) reports anchor table and empty referenced_columns (stars omitted).
	countRes, err := govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-ord",
		SQLExpression: "COUNT(*)",
	})
	require.NoError(t, err)
	require.True(t, countRes.Valid)
	require.Equal(t, []string{"public.orders"}, countRes.ReferencedTables)
	require.Empty(t, countRes.ReferencedColumns)

	// 2. Column name starting with WITH ("withdrawal_fee") must stay in expression mode, not query mode.
	res, err = govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-ord",
		SQLExpression: "SUM(withdrawal_fee)",
	})
	require.NoError(t, err)
	require.True(t, res.Valid)
	require.Equal(t, "expression", res.Mode)
	require.Equal(t, []string{"public.orders.withdrawal_fee"}, res.ReferencedColumns)

	// 3. Query mode with WITH CTE + trailing semicolon + comment + DryRun wraps outer LIMIT 6 (maxRows=5)
	//    and produces valid SQL without inner semicolon (verified with real sqlguard parser).
	var seenQuery string
	var seenMaxRows int
	limitRe := regexp.MustCompile(`LIMIT\s+(\d+)\s*$`)
	simulateConnector := func(dialect sqlguard.Dialect, totalBackingRows int) func(context.Context, string, time.Duration, int) (*connector.QueryResult, error) {
		return func(_ context.Context, query string, _ time.Duration, maxRows int) (*connector.QueryResult, error) {
			ro := sqlguard.CheckReadOnly(dialect, query)
			require.True(t, ro.Valid(), "generated dryRunSQL must parse cleanly: %s (problems=%v)", query, ro.Problems)
			seenQuery = query
			seenMaxRows = maxRows

			sqlLimit := totalBackingRows
			if m := limitRe.FindStringSubmatch(strings.TrimSpace(query)); len(m) == 2 {
				if parsed, convErr := strconv.Atoi(m[1]); convErr == nil && parsed < sqlLimit {
					sqlLimit = parsed
				}
			}
			rows := make([]map[string]any, 0, maxRows)
			truncated := false
			for i := 0; i < sqlLimit; i++ {
				if len(rows) >= maxRows {
					truncated = true
					break
				}
				rows = append(rows, map[string]any{"paid_gmv": float64(i + 1)})
			}
			return &connector.QueryResult{
				Columns:   []string{"paid_gmv"},
				Rows:      rows,
				RowCount:  len(rows),
				Truncated: truncated,
			}, nil
		}
	}

	conn.execFn = simulateConnector(sqlguard.DialectPostgres, 1)
	res, err = govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID: "term-ord",
		SQLExpression: `/* net gmv */ WITH paid AS (
			SELECT amount, discount FROM public.orders WHERE status = 'paid'
		) SELECT SUM(amount - discount) AS paid_gmv FROM paid; -- trailing comment`,
		DryRun: true,
	})
	require.NoError(t, err)
	require.True(t, res.Valid)
	require.Equal(t, "query", res.Mode)
	require.Equal(t, []string{"public.orders"}, res.ReferencedTables)
	require.ElementsMatch(t, []string{"public.orders.amount", "public.orders.discount", "public.orders.status"}, res.ReferencedColumns)
	require.Contains(t, seenQuery, "AS _ont_metric_preview LIMIT 6")
	require.Equal(t, 5, seenMaxRows)
	require.Equal(t, []string{"paid_gmv"}, res.PreviewColumns)
	require.Len(t, res.PreviewRows, 1)
	require.False(t, res.Truncated)

	// 3.1 Semicolon inside string literal is preserved while trailing semicolon before block comment is stripped.
	conn.execFn = simulateConnector(sqlguard.DialectPostgres, 5)
	res, err = govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-ord",
		SQLExpression: `SELECT ';' AS sep, amount FROM public.orders; /* trailing block comment */`,
		DryRun:        true,
	})
	require.NoError(t, err)
	require.True(t, res.Valid)
	require.Contains(t, seenQuery, `';' AS sep`)
	require.NotContains(t, seenQuery, "public.orders;")
	require.Equal(t, []string{"public.orders.amount"}, res.ReferencedColumns)
	require.Len(t, res.PreviewRows, 5)
	require.False(t, res.Truncated, "exact 5 rows with LIMIT 6 must not set truncated=true")

	// 3.2 When >5 rows exist, LIMIT 6 + maxRows=5 detects truncation accurately.
	conn.execFn = simulateConnector(sqlguard.DialectPostgres, 8)
	res, err = govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-ord",
		SQLExpression: `SELECT id, amount FROM public.orders`,
		DryRun:        true,
	})
	require.NoError(t, err)
	require.True(t, res.Valid)
	require.ElementsMatch(t, []string{"public.orders.id", "public.orders.amount"}, res.ReferencedColumns)
	require.Len(t, res.PreviewRows, 5)
	require.True(t, res.Truncated, "6+ rows available under LIMIT 6 must set truncated=true")

	// 4. DryRun in expression mode executes wrapped expression query against anchor table LIMIT 6.
	conn.execFn = simulateConnector(sqlguard.DialectPostgres, 1)
	res, err = govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-ord",
		SQLExpression: "SUM(amount - discount)",
		DryRun:        true,
	})
	require.NoError(t, err)
	require.True(t, res.Valid)
	require.Equal(t, "expression", res.Mode)
	require.Contains(t, seenQuery, `AS metric_value FROM "public"."orders" LIMIT 6`)

	// 4.1 MySQL dialect: trailing semicolon before `# comment` stripped cleanly and parses under MySQL sqlguard.
	require.NoError(t, dbRepo.Create(ctx, &types.OntologyDatabase{
		ID: "db-mysql", TenantID: 10, Name: "sales_mysql", Dialect: types.OntologyDialectMySQL,
	}))
	require.NoError(t, catalogRepo.UpsertSchema(ctx, &types.OntologySchema{
		ID: "sch-mysql", TenantID: 10, DatabaseID: "db-mysql", Name: "sales",
	}))
	require.NoError(t, catalogRepo.UpsertTable(ctx, &types.OntologyTable{
		ID: "tbl-mysql-orders", TenantID: 10, DatabaseID: "db-mysql", SchemaID: "sch-mysql", Name: "orders",
	}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-mysql-amt", TenantID: 10, DatabaseID: "db-mysql", TableID: "tbl-mysql-orders", Name: "amount", DataType: "decimal",
	}))
	_, err = semanticRepo.UpsertTableTerm(ctx, "tbl-mysql-orders", &types.OntologyTerm{
		ID: "term-mysql-ord", TenantID: 10, DatabaseID: "db-mysql", Name: "MySQLOrder",
	})
	require.NoError(t, err)
	conn.execFn = simulateConnector(sqlguard.DialectMySQL, 2)
	res, err = govSvc.ValidateSQLAttribute(ctx, 10, "db-mysql", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-mysql-ord",
		SQLExpression: "SELECT ';' AS sep, amount FROM orders; # mysql trailing comment",
		DryRun:        true,
	})
	require.NoError(t, err)
	require.True(t, res.Valid)
	require.Contains(t, seenQuery, "LIMIT 6")
	require.NotContains(t, seenQuery, "FROM orders;")
	require.Equal(t, []string{"orders.amount"}, res.ReferencedColumns)

	// MySQL `--` without trailing whitespace is subtraction of a negative number (not a comment).
	res, err = govSvc.ValidateSQLAttribute(ctx, 10, "db-mysql", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-mysql-ord",
		SQLExpression: "SELECT 1--2;",
		DryRun:        true,
	})
	require.NoError(t, err)
	require.True(t, res.Valid, "errors=%v", res.Errors)
	require.Contains(t, seenQuery, "SELECT 1--2")
	require.NotContains(t, seenQuery, "1--2;", "trailing semicolon after MySQL 1--2 must be stripped")

	// MySQL `-- ` WITH trailing whitespace is a line comment, preserving semicolon handling after newline.
	res, err = govSvc.ValidateSQLAttribute(ctx, 10, "db-mysql", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-mysql-ord",
		SQLExpression: "SELECT 1 -- mysql dash comment\n;",
		DryRun:        true,
	})
	require.NoError(t, err)
	require.True(t, res.Valid, "errors=%v", res.Errors)
	require.Contains(t, seenQuery, "LIMIT 6")
	require.NotContains(t, seenQuery, "\n;")

	// 4.2 Postgres `#` XOR operator, standard backslash string `'\'`, and $$ dollar-quoting
	//     preserve inner tokens while stripping the trailing statement semicolon.
	conn.execFn = simulateConnector(sqlguard.DialectPostgres, 1)
	for _, pgSQL := range []string{
		`SELECT 1 # 2;`,
		`SELECT '\' AS slash, 1 # 2 AS xored;`,
		`SELECT $$a;b$$ AS s, 1 # 2;`,
	} {
		pgRes, pgErr := govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
			TermID:        "term-ord",
			SQLExpression: pgSQL,
			DryRun:        true,
		})
		require.NoError(t, pgErr, "sql=%s", pgSQL)
		require.True(t, pgRes.Valid, "sql=%s errors=%v", pgSQL, pgRes.Errors)
		require.Contains(t, seenQuery, "LIMIT 6")
		require.NotContains(t, seenQuery, "# 2;", "trailing semicolon after PG # operator must be stripped for %s", pgSQL)
	}

	// 5. DryRun failure redacts database credentials/secrets.
	conn.execFn = func(_ context.Context, _ string, _ time.Duration, _ int) (*connector.QueryResult, error) {
		return nil, errors.New("connection failed: enc:super-secret-cipher-xyz")
	}
	res, err = govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-ord",
		SQLExpression: "COUNT(*)",
		DryRun:        true,
	})
	require.NoError(t, err)
	require.False(t, res.Valid)
	require.NotEmpty(t, res.Errors)
	joinedErrs := strings.Join(res.Errors, "; ")
	require.NotContains(t, joinedErrs, "enc:super-secret-cipher-xyz")
	require.Contains(t, joinedErrs, "[REDACTED]")

	// 6. sqlguard blocks DELETE / DROP / multi-statement / pg_sleep / hallucinated columns.
	for _, badSQL := range []string{
		"DELETE FROM public.orders",
		"DROP TABLE public.orders",
		"SELECT 1; DROP TABLE public.orders",
		"SELECT pg_sleep(5) FROM public.orders",
		"1) FROM public.orders; DROP TABLE public.orders --",
	} {
		badRes, badErr := govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
			TermID:        "term-ord",
			SQLExpression: badSQL,
		})
		require.NoError(t, badErr, "sql=%s", badSQL)
		require.False(t, badRes.Valid, "expected sqlguard rejection for %s", badSQL)
		require.NotEmpty(t, badRes.Errors, "sql=%s", badSQL)
	}

	// Hallucinated column returns did-you-mean suggestion.
	hallRes, err := govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-ord",
		SQLExpression: "SUM(amnt)",
	})
	require.NoError(t, err)
	require.False(t, hallRes.Valid)
	require.Contains(t, strings.Join(hallRes.Errors, "; "), "amount")

	// Orphan term with no linked physical table in expression mode returns clear validation error.
	orphanRes, err := govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-orphan",
		SQLExpression: "COUNT(*)",
	})
	require.NoError(t, err)
	require.False(t, orphanRes.Valid)
	require.Contains(t, strings.Join(orphanRes.Errors, "; "), "no linked physical table")
}

func TestOntologySQLAttribute_CRUDVectorsFiltersAndGetTerms(t *testing.T) {
	ctx := context.Background()
	dbRepo, catalogRepo, semanticRepo, vecStore, _, govSvc, compileSvc := setupSQLAttributeTestEnv(t)

	// 1. Invalid SQL rejected by CreateSQLAttribute with ErrOntologyInvalidSQLAttribute.
	_, err := govSvc.CreateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeCreateInput{
		TermID:        "term-ord",
		Name:          "bad_metric",
		SQLExpression: "SUM(nonexistent_col)",
	})
	require.ErrorIs(t, err, types.ErrOntologyInvalidSQLAttribute)

	// 2. CreateSQLAttribute succeeds, defaults Certified=true, and upserts sql_attribute vector.
	createRes, err := govSvc.CreateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeCreateInput{
		TermID:        "term-ord",
		Name:          "net_gmv",
		Description:   "Total net order amount after discount",
		SQLExpression: "SUM(amount - discount)",
	})
	require.NoError(t, err)
	require.True(t, createRes.EmbeddingSynced)
	require.NotNil(t, createRes.SQLAttribute)
	require.True(t, createRes.SQLAttribute.Certified)
	require.Equal(t, "Order", createRes.SQLAttribute.TermName)
	vecRec, ok := vecStore.records[types.OntologyObjectTypeSQLAttribute+":"+createRes.SQLAttribute.ID]
	require.True(t, ok)
	require.Contains(t, vecRec.Content, "sql_attribute: net_gmv")
	require.Contains(t, vecRec.Content, "sql: SUM(amount - discount)")

	// 3. Duplicate name under same term -> ErrOntologySQLAttributeConflict.
	_, err = govSvc.CreateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeCreateInput{
		TermID:        "term-ord",
		Name:          "net_gmv",
		SQLExpression: "SUM(amount)",
	})
	require.ErrorIs(t, err, types.ErrOntologySQLAttributeConflict)

	// Create a second draft SQL attribute for filter & search testing.
	fFalse := false
	draftRes, err := govSvc.CreateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeCreateInput{
		TermID:        "term-ord",
		Name:          "draft_fee_sum",
		Description:   "Draft withdrawal fees",
		SQLExpression: "SUM(withdrawal_fee)",
		Certified:     &fFalse,
	})
	require.NoError(t, err)
	require.False(t, draftRes.SQLAttribute.Certified)

	// 4. ListSQLAttributes filtering (term_id, certified, search, invalid certified -> 400).
	listAll, err := govSvc.ListSQLAttributes(ctx, 10, "db-1", nil)
	require.NoError(t, err)
	require.Equal(t, 2, listAll.Total)

	listCert, err := govSvc.ListSQLAttributes(ctx, 10, "db-1", &interfaces.OntologySQLAttributesQuery{
		TermID: "term-ord", Certified: "certified", Search: "NET_GMV",
	})
	require.NoError(t, err)
	require.Equal(t, 1, listCert.Total)
	require.Equal(t, "net_gmv", listCert.Items[0].Name)

	listDraft, err := govSvc.ListSQLAttributes(ctx, 10, "db-1", &interfaces.OntologySQLAttributesQuery{
		Certified: "draft",
	})
	require.NoError(t, err)
	require.Equal(t, 1, listDraft.Total)
	require.Equal(t, "draft_fee_sum", listDraft.Items[0].Name)

	_, err = govSvc.ListSQLAttributes(ctx, 10, "db-1", &interfaces.OntologySQLAttributesQuery{Certified: "unknown"})
	require.Error(t, err)

	// 5. UpdateSQLAttribute validates new SQL expression and re-embeds.
	badExpr := "DELETE FROM public.orders"
	_, err = govSvc.UpdateSQLAttribute(ctx, 10, "db-1", createRes.SQLAttribute.ID, &interfaces.OntologySQLAttributeUpdateInput{
		SQLExpression: &badExpr,
	})
	require.ErrorIs(t, err, types.ErrOntologyInvalidSQLAttribute)

	newExpr := "SELECT SUM(amount) AS total_amount FROM public.orders WHERE status = 'paid'"
	newDesc := "Certified gross paid order amount"
	updRes, err := govSvc.UpdateSQLAttribute(ctx, 10, "db-1", createRes.SQLAttribute.ID, &interfaces.OntologySQLAttributeUpdateInput{
		Description:   &newDesc,
		SQLExpression: &newExpr,
	})
	require.NoError(t, err)
	require.True(t, updRes.EmbeddingSynced)
	require.Equal(t, newExpr, updRes.SQLAttribute.SQLExpression)
	require.Contains(t, vecStore.records[types.OntologyObjectTypeSQLAttribute+":"+createRes.SQLAttribute.ID].Content, "total_amount")

	// Soft degradation on embedding outage during UpdateSQLAttribute.
	failingSvc := NewOntologyGovernanceService(
		dbRepo, catalogRepo, semanticRepo, nil, vecStore,
		&stubGovFailingModelSvc{err: errors.New("embed error enc:super-secret-cipher-xyz")},
	)
	softDesc := "Saved even when embedder down"
	softRes, err := failingSvc.UpdateSQLAttribute(ctx, 10, "db-1", draftRes.SQLAttribute.ID, &interfaces.OntologySQLAttributeUpdateInput{
		Description: &softDesc,
	})
	require.NoError(t, err)
	require.False(t, softRes.EmbeddingSynced)
	require.Contains(t, softRes.EmbeddingWarning, "[REDACTED]")
	require.NotContains(t, softRes.EmbeddingWarning, "enc:super-secret-cipher-xyz")

	// 6. GetTerms populates SQLAttributes on OntologyTermDetailDTO and matches SQLAttribute search.
	termsRes, err := compileSvc.GetTerms(ctx, 10, "db-1", &interfaces.OntologyTermsQuery{Search: "withdrawal_fee"})
	require.NoError(t, err)
	require.Equal(t, 1, termsRes.TotalTerms)
	require.Len(t, termsRes.Terms[0].SQLAttributes, 2)

	// 7. DeleteSQLAttribute deletes DB row and removes vector from Store.
	delRes, err := govSvc.DeleteSQLAttribute(ctx, 10, "db-1", draftRes.SQLAttribute.ID)
	require.NoError(t, err)
	require.True(t, delRes.EmbeddingSynced)
	require.NotContains(t, vecStore.records, types.OntologyObjectTypeSQLAttribute+":"+draftRes.SQLAttribute.ID)

	listAfterDel, err := govSvc.ListSQLAttributes(ctx, 10, "db-1", nil)
	require.NoError(t, err)
	require.Equal(t, 1, listAfterDel.Total)
}

func TestOntologySQLAttribute_PIIBlockAndDryRunMasking(t *testing.T) {
	ctx := context.Background()
	_, catalogRepo, _, _, conn, govSvc, _ := setupSQLAttributeTestEnv(t)

	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-ord-phone", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders",
		Name: "contact_phone", DataType: "text", OrdinalPosition: 6,
		PIIType: types.OntologyPIITypePhone, PIIPolicy: types.OntologyPIIPolicyMask,
	}))
	require.NoError(t, catalogRepo.UpsertColumn(ctx, &types.OntologyColumn{
		ID: "col-ord-secret", TenantID: 10, DatabaseID: "db-1", TableID: "tbl-orders",
		Name: "secret_token", DataType: "text", OrdinalPosition: 7,
		PIIType: types.OntologyPIITypeSecret, PIIPolicy: types.OntologyPIIPolicyBlock,
	}))

	execCalls := 0
	conn.execFn = func(ctx context.Context, query string, timeout time.Duration, maxRows int) (*connector.QueryResult, error) {
		execCalls++
		if strings.Contains(query, "metric_value") {
			return &connector.QueryResult{
				Columns:  []string{"metric_value"},
				Rows:     []map[string]any{{"metric_value": "13812345678"}},
				RowCount: 1,
			}, nil
		}
		return &connector.QueryResult{
			Columns: []string{"id", "masked_phone"},
			Rows: []map[string]any{
				{"id": int64(1), "masked_phone": "13987654321"},
			},
			RowCount: 1,
		}, nil
	}

	// 1. expression 模式引用 block 列必须被拒且不触发 dry_run 执行
	blockExprRes, err := govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-ord",
		SQLExpression: "MAX(secret_token)",
		DryRun:        true,
	})
	require.NoError(t, err)
	require.False(t, blockExprRes.Valid)
	require.NotEmpty(t, blockExprRes.Errors)
	require.Contains(t, strings.Join(blockExprRes.Errors, "; "), types.ErrOntologyPIIBlocked.Error())
	require.Equal(t, 0, execCalls)

	// 2. query 模式引用 block 列同样拦截；CreateSQLAttribute 同步拒绝落库
	blockQueryRes, err := govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		SQLExpression: "SELECT id FROM public.orders WHERE secret_token = 'xyz'",
		DryRun:        true,
	})
	require.NoError(t, err)
	require.False(t, blockQueryRes.Valid)
	require.Contains(t, strings.Join(blockQueryRes.Errors, "; "), types.ErrOntologyPIIBlocked.Error())
	require.Equal(t, 0, execCalls)

	_, createErr := govSvc.CreateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeCreateInput{
		TermID:        "term-ord",
		Name:          "leaked_secret",
		SQLExpression: "secret_token",
	})
	require.ErrorIs(t, createErr, types.ErrOntologyInvalidSQLAttribute)
	require.ErrorContains(t, createErr, types.ErrOntologyPIIBlocked.Error())

	// 3. expression 模式引用 mask 列 dry_run 必须返回脱敏值
	maskExprRes, err := govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		TermID:        "term-ord",
		SQLExpression: "MAX(contact_phone)",
		DryRun:        true,
	})
	require.NoError(t, err)
	require.True(t, maskExprRes.Valid)
	require.Equal(t, 1, execCalls)
	require.Len(t, maskExprRes.PreviewRows, 1)
	require.Equal(t, "138****5678", maskExprRes.PreviewRows[0]["metric_value"])

	// 4. query 模式引用 mask 列（含表达式别名）dry_run 预览行必须脱敏
	maskQueryRes, err := govSvc.ValidateSQLAttribute(ctx, 10, "db-1", &interfaces.OntologySQLAttributeValidateInput{
		SQLExpression: "SELECT id, COALESCE(contact_phone, '') AS masked_phone FROM public.orders",
		DryRun:        true,
	})
	require.NoError(t, err)
	require.True(t, maskQueryRes.Valid)
	require.Equal(t, 2, execCalls)
	require.Len(t, maskQueryRes.PreviewRows, 1)
	require.Equal(t, "139****4321", maskQueryRes.PreviewRows[0]["masked_phone"])
}

package compiler

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestDetectTermFamilies_PartitionSuffixAndPrefixIsomorphism(t *testing.T) {
	db := &types.OntologyDatabase{
		ID:       "db-fam-1",
		TenantID: 7,
	}
	schema := &types.OntologySchema{
		ID:         "sch-1",
		TenantID:   7,
		DatabaseID: "db-fam-1",
		Name:       "public",
	}

	makeCols := func(tableID string, names ...string) []*types.OntologyColumn {
		out := make([]*types.OntologyColumn, 0, len(names))
		for idx, name := range names {
			out = append(out, &types.OntologyColumn{
				ID:              tableID + "-" + name,
				TenantID:        7,
				DatabaseID:      "db-fam-1",
				TableID:         tableID,
				Name:            name,
				DataType:        "bigint",
				OrdinalPosition: idx + 1,
			})
		}
		return out
	}

	tables := []*types.OntologyTable{
		{ID: "t-ord-2024", TenantID: 7, DatabaseID: "db-fam-1", SchemaID: "sch-1", Name: "orders_2024"},
		{ID: "t-ord-2025", TenantID: 7, DatabaseID: "db-fam-1", SchemaID: "sch-1", Name: "orders_2025"},
		{ID: "t-old-usr", TenantID: 7, DatabaseID: "db-fam-1", SchemaID: "sch-1", Name: "old_users"},
		{ID: "t-new-usr", TenantID: 7, DatabaseID: "db-fam-1", SchemaID: "sch-1", Name: "new_users"},
		// 同基名但业务完全无关（非分区后缀 + 不同列）不应归入同构表族
		{ID: "t-ord-items", TenantID: 7, DatabaseID: "db-fam-1", SchemaID: "sch-1", Name: "order_items"},
		{ID: "t-ord-pay", TenantID: 7, DatabaseID: "db-fam-1", SchemaID: "sch-1", Name: "order_payments"},
	}

	var cols []*types.OntologyColumn
	cols = append(cols, makeCols("t-ord-2024", "id", "customer_id", "amount", "created_at")...)
	cols = append(cols, makeCols("t-ord-2025", "id", "customer_id", "amount", "created_at")...)
	cols = append(cols, makeCols("t-old-usr", "id", "email", "tier", "status")...)
	cols = append(cols, makeCols("t-new-usr", "id", "email", "tier", "status")...)
	cols = append(cols, makeCols("t-ord-items", "id", "order_id", "sku", "qty")...)
	cols = append(cols, makeCols("t-ord-pay", "id", "order_id", "provider", "paid_at")...)

	terms := []*types.OntologyTerm{
		{ID: "term-ord24", TenantID: 7, DatabaseID: "db-fam-1", Name: "Orders 2024"},
		{ID: "term-ord25", TenantID: 7, DatabaseID: "db-fam-1", Name: "Orders 2025"},
		{ID: "term-oldusr", TenantID: 7, DatabaseID: "db-fam-1", Name: "Old Users"},
		{ID: "term-newusr", TenantID: 7, DatabaseID: "db-fam-1", Name: "New Users"},
	}
	tableTerms := []*types.OntologyTableTerm{
		{TenantID: 7, TableID: "t-ord-2024", TermID: "term-ord24"},
		{TenantID: 7, TableID: "t-ord-2025", TermID: "term-ord25"},
		{TenantID: 7, TableID: "t-old-usr", TermID: "term-oldusr"},
		{TenantID: 7, TableID: "t-new-usr", TermID: "term-newusr"},
	}

	res := DetectTermFamilies(db, TermFamilyInput{
		Schemas:    []*types.OntologySchema{schema},
		Tables:     tables,
		Columns:    cols,
		Terms:      terms,
		TableTerms: tableTerms,
	})

	require.Len(t, res.Families, 2)
	byName := map[string]*types.OntologyTermFamily{}
	for _, fam := range res.Families {
		byName[fam.Name] = fam
	}

	require.Contains(t, byName, "orders")
	require.Equal(t, "orders_*", byName["orders"].Pattern)
	require.ElementsMatch(t, []string{"term-ord24", "term-ord25"}, []string(byName["orders"].TermIDs))

	require.Contains(t, byName, "users")
	require.Equal(t, "*_users", byName["users"].Pattern)
	require.ElementsMatch(t, []string{"term-oldusr", "term-newusr"}, []string(byName["users"].TermIDs))

	// 同构表族内部禁止互相连成语义外键；跨族或无关表不禁止。
	require.True(t, IsCrossFamilyForbidden("t-ord-2024", "t-ord-2025", res.TableFamilyIndex))
	require.True(t, IsCrossFamilyForbidden("t-old-usr", "t-new-usr", res.TableFamilyIndex))
	require.False(t, IsCrossFamilyForbidden("t-ord-2024", "t-new-usr", res.TableFamilyIndex))
	require.False(t, IsCrossFamilyForbidden("t-ord-items", "t-ord-pay", res.TableFamilyIndex))
	require.ElementsMatch(t, []string{"orders_2025"}, res.SiblingTableNames["t-ord-2024"])
}

func TestDetectTermFamilies_PreservesCertifiedFamiliesAndSkipsClaimedTerms(t *testing.T) {
	db := &types.OntologyDatabase{
		ID:       "db-fam-cert",
		TenantID: 9,
	}
	schema := &types.OntologySchema{
		ID:         "sch-1",
		TenantID:   9,
		DatabaseID: "db-fam-cert",
		Name:       "public",
	}
	makeCols := func(tableID string, names ...string) []*types.OntologyColumn {
		out := make([]*types.OntologyColumn, 0, len(names))
		for idx, name := range names {
			out = append(out, &types.OntologyColumn{
				ID:              tableID + "-" + name,
				TenantID:        9,
				DatabaseID:      "db-fam-cert",
				TableID:         tableID,
				Name:            name,
				DataType:        "bigint",
				OrdinalPosition: idx + 1,
			})
		}
		return out
	}

	tables := []*types.OntologyTable{
		{ID: "t-ord-2024", TenantID: 9, DatabaseID: "db-fam-cert", SchemaID: "sch-1", Name: "orders_2024"},
		{ID: "t-ord-2025", TenantID: 9, DatabaseID: "db-fam-cert", SchemaID: "sch-1", Name: "orders_2025"},
		{ID: "t-ord-2026", TenantID: 9, DatabaseID: "db-fam-cert", SchemaID: "sch-1", Name: "orders_2026"},
		{ID: "t-ord-2027", TenantID: 9, DatabaseID: "db-fam-cert", SchemaID: "sch-1", Name: "orders_2027"},
		{ID: "t-ord-2028", TenantID: 9, DatabaseID: "db-fam-cert", SchemaID: "sch-1", Name: "orders_2028"},
	}
	var cols []*types.OntologyColumn
	for _, tbl := range tables {
		cols = append(cols, makeCols(tbl.ID, "id", "customer_id", "amount")...)
	}

	terms := []*types.OntologyTerm{
		{ID: "term-ord24", TenantID: 9, DatabaseID: "db-fam-cert", Name: "Orders 2024"},
		{ID: "term-ord25", TenantID: 9, DatabaseID: "db-fam-cert", Name: "Orders 2025"},
		{ID: "term-ord26", TenantID: 9, DatabaseID: "db-fam-cert", Name: "Orders 2026"},
		{ID: "term-ord27", TenantID: 9, DatabaseID: "db-fam-cert", Name: "Orders 2027"},
		{ID: "term-ord28", TenantID: 9, DatabaseID: "db-fam-cert", Name: "Orders 2028"},
	}
	// term-ord26 is claimed by certified family "orders", so t-ord-2026 stays with "orders"
	// while t-ord-2027/t-ord-2028 auto-cluster into "orders_2" without stealing term-ord26 or name "orders".
	tableTerms := []*types.OntologyTableTerm{
		{TenantID: 9, TableID: "t-ord-2024", TermID: "term-ord24"},
		{TenantID: 9, TableID: "t-ord-2025", TermID: "term-ord25"},
		{TenantID: 9, TableID: "t-ord-2026", TermID: "term-ord26"},
		{TenantID: 9, TableID: "t-ord-2027", TermID: "term-ord27"},
		{TenantID: 9, TableID: "t-ord-2028", TermID: "term-ord28"},
	}
	existingFamilies := []*types.OntologyTermFamily{
		{
			ID:         "fam-cert",
			TenantID:   9,
			DatabaseID: "db-fam-cert",
			Name:       "orders",
			Pattern:    "orders_2024..2025",
			TermIDs:    types.OntologyStringList{"term-ord24", "term-ord25", "term-ord26"},
			Certified:  true,
		},
		{
			ID:         "fam-draft",
			TenantID:   9,
			DatabaseID: "db-fam-cert",
			Name:       "old_draft",
			TermIDs:    types.OntologyStringList{"term-ord27"},
			Certified:  false,
		},
	}

	res := DetectTermFamilies(db, TermFamilyInput{
		Schemas:          []*types.OntologySchema{schema},
		Tables:           tables,
		Columns:          cols,
		Terms:            terms,
		TableTerms:       tableTerms,
		ExistingFamilies: existingFamilies,
	})

	require.Len(t, res.Families, 2)
	require.Equal(t, "fam-cert", res.Families[0].ID)
	require.True(t, res.Families[0].Certified)
	require.Equal(t, "orders", res.Families[0].Name)
	require.Equal(t, "orders_2", res.Families[1].Name)
	require.False(t, res.Families[1].Certified)
	require.Equal(t, types.OntologyStringList{"term-ord27", "term-ord28"}, res.Families[1].TermIDs)

	require.True(t, IsCrossFamilyForbidden("t-ord-2024", "t-ord-2025", res.TableFamilyIndex))
	require.ElementsMatch(t, []string{"orders_2025", "orders_2026"}, res.SiblingTableNames["t-ord-2024"])
}

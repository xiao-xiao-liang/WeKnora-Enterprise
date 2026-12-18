package retrieval

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestJoinGraph_MultiHopBFSAndEdgePriority(t *testing.T) {
	schemas := map[string]string{"sc-1": "public"}
	tables := []*types.OntologyTable{
		{ID: "t-cust", DatabaseID: "db-1", SchemaID: "sc-1", Name: "customers"},
		{ID: "t-ord", DatabaseID: "db-1", SchemaID: "sc-1", Name: "orders"},
		{ID: "t-item", DatabaseID: "db-1", SchemaID: "sc-1", Name: "order_items"},
		{ID: "t-prod", DatabaseID: "db-1", SchemaID: "sc-1", Name: "products"},
		{ID: "t-cat", DatabaseID: "db-1", SchemaID: "sc-1", Name: "categories"},
		{ID: "t-sup", DatabaseID: "db-1", SchemaID: "sc-1", Name: "suppliers"},
		{ID: "t-cnt", DatabaseID: "db-1", SchemaID: "sc-1", Name: "countries"},
		{ID: "t-reg", DatabaseID: "db-1", SchemaID: "sc-1", Name: "regions"},
		{ID: "t-other-db", DatabaseID: "db-2", SchemaID: "sc-2", Name: "external_tbl"},
	}
	columns := []*types.OntologyColumn{
		{ID: "c-cust-id", TableID: "t-cust", Name: "id", DataType: "bigint"},
		{ID: "c-ord-id", TableID: "t-ord", Name: "id", DataType: "bigint"},
		{ID: "c-ord-cust", TableID: "t-ord", Name: "customer_id", DataType: "bigint"},
		{ID: "c-item-ord", TableID: "t-item", Name: "order_id", DataType: "bigint"},
		{ID: "c-item-prod", TableID: "t-item", Name: "product_id", DataType: "varchar(64)"},
		{ID: "c-prod-id", TableID: "t-prod", Name: "id", DataType: "bigint"},
		{ID: "c-prod-cat", TableID: "t-prod", Name: "category_id", DataType: "bigint"},
		{ID: "c-cat-id", TableID: "t-cat", Name: "id", DataType: "bigint"},
		{ID: "c-cat-sup", TableID: "t-cat", Name: "supplier_id", DataType: "bigint"},
		{ID: "c-sup-id", TableID: "t-sup", Name: "id", DataType: "bigint"},
		{ID: "c-sup-cnt", TableID: "t-sup", Name: "country_id", DataType: "bigint"},
		{ID: "c-cnt-id", TableID: "t-cnt", Name: "id", DataType: "bigint"},
		{ID: "c-cnt-reg", TableID: "t-cnt", Name: "region_id", DataType: "bigint"},
		{ID: "c-reg-id", TableID: "t-reg", Name: "id", DataType: "bigint"},
		{ID: "c-other-id", TableID: "t-other-db", Name: "id", DataType: "bigint"},
	}

	declaredFKs := []*types.OntologyForeignKey{
		{DatabaseID: "db-1", SourceColumnID: "c-ord-cust", TargetColumnID: "c-cust-id"},
		{DatabaseID: "db-1", SourceColumnID: "c-item-ord", TargetColumnID: "c-ord-id"},
		{DatabaseID: "db-1", SourceColumnID: "c-prod-cat", TargetColumnID: "c-cat-id"},
		{DatabaseID: "db-1", SourceColumnID: "c-cat-sup", TargetColumnID: "c-sup-id"},
		{DatabaseID: "db-1", SourceColumnID: "c-sup-cnt", TargetColumnID: "c-cnt-id"},
		{DatabaseID: "db-1", SourceColumnID: "c-cnt-reg", TargetColumnID: "c-reg-id"},
	}
	semanticFKs := []*types.OntologySemanticFK{
		// 实数确认的语义外键（且包含 varchar vs bigint 类型差异，验证 CAST 渲染）
		{DatabaseID: "db-1", SourceColumnID: "c-item-prod", TargetColumnID: "c-prod-id", SourceType: types.OntologyFKSourceInferred, IsDataBacked: true, IsDefaultJoin: true},
		// 未经实数确认的推断捷径（customers <-> products），必须被彻底忽略！
		{DatabaseID: "db-1", SourceColumnID: "c-cust-id", TargetColumnID: "c-prod-id", SourceType: types.OntologyFKSourceInferred, IsDataBacked: false},
		// 跨库脏边，必须被忽略
		{DatabaseID: "db-1", SourceColumnID: "c-cust-id", TargetColumnID: "c-other-id", SourceType: types.OntologyFKSourceDeclared, IsDataBacked: true},
	}

	g := BuildJoinGraph("db-1", tables, schemas, columns, declaredFKs, semanticFKs)

	// 1. 3 跳路径：customers -> orders -> order_items -> products（未被 unbacked 捷径污染）
	hops3 := g.FindJoinPath("t-cust", "t-prod", 0)
	require.Len(t, hops3, 3)
	require.Equal(t, "orders", hops3[0].ToTable)
	require.Equal(t, "order_items", hops3[1].ToTable)
	require.Equal(t, "products", hops3[2].ToTable)

	// 校验异构类型 CAST（Postgres CAST(... AS TEXT) vs MySQL CAST(... AS CHAR)）
	pgLine := FormatJoinRoute("public.customers", "public.products", hops3, types.OntologyDialectPostgres)
	require.Contains(t, pgLine, "public.order_items.product_id = CAST(public.products.id AS TEXT)")
	mysqlLine := FormatJoinRoute("public.customers", "public.products", hops3, types.OntologyDialectMySQL)
	require.Contains(t, mysqlLine, "public.order_items.product_id = CAST(public.products.id AS CHAR)")

	// 2. 4 跳路径：customers -> orders -> order_items -> products -> categories
	hops4 := g.FindJoinPath("t-cust", "t-cat", 0)
	require.Len(t, hops4, 4)

	// 3. 超过 6 跳上限（customers 到 regions 需要 7 跳）返回空
	hops7 := g.FindJoinPath("t-cust", "t-reg", 6)
	require.Nil(t, hops7)

	// 4. 跨库隔离表不可达
	require.Nil(t, g.FindJoinPath("t-cust", "t-other-db", 6))

	// 5. 同跳数时优先选择 declared / default 边而非普通 inferred 边
	t2 := []*types.OntologyTable{
		{ID: "a", DatabaseID: "db-1", SchemaID: "sc-1", Name: "a"},
		{ID: "b", DatabaseID: "db-1", SchemaID: "sc-1", Name: "b"},
		{ID: "c", DatabaseID: "db-1", SchemaID: "sc-1", Name: "c"},
	}
	c2 := []*types.OntologyColumn{
		{ID: "a1", TableID: "a", Name: "k_inferred", DataType: "int"},
		{ID: "a2", TableID: "a", Name: "k_declared", DataType: "int"},
		{ID: "b1", TableID: "b", Name: "id1", DataType: "int"},
		{ID: "b2", TableID: "b", Name: "id2", DataType: "int"},
		{ID: "b3", TableID: "b", Name: "to_c", DataType: "int"},
		{ID: "c1", TableID: "c", Name: "id", DataType: "int"},
	}
	gPrio := BuildJoinGraph("db-1", t2, schemas, c2,
		[]*types.OntologyForeignKey{
			{DatabaseID: "db-1", SourceColumnID: "a2", TargetColumnID: "b2"},
			{DatabaseID: "db-1", SourceColumnID: "b3", TargetColumnID: "c1"},
		},
		[]*types.OntologySemanticFK{
			{DatabaseID: "db-1", SourceColumnID: "a1", TargetColumnID: "b1", SourceType: types.OntologyFKSourceInferred, IsDataBacked: true},
		},
	)
	bestHops := gPrio.FindJoinPath("a", "c", 6)
	require.Len(t, bestHops, 2)
	require.Equal(t, "k_declared", bestHops[0].FromColumn)
}

func TestFormatSQL_WideTableBudgetAndFilters(t *testing.T) {
	// 构造 35 列的宽表，验证：
	// - is_not_useful=true 列被直接过滤
	// - 宽表超过 25 列按优先级裁剪：命中列 > PK > FK > 描述列 > 普通列
	// - 样本值超 5 个截断为 5 个，展示日期 format，全空列提示，单列 PK 标注 vs 复合 PK 不标注
	cols := make([]ColumnDetail, 0, 36)
	cols = append(cols,
		ColumnDetail{ColumnID: "c-pk", Name: "id", DataType: "bigint", OrdinalPosition: 1},
		ColumnDetail{ColumnID: "c-useless", Name: "internal_trace_blob", DataType: "text", OrdinalPosition: 2, IsNotUseful: true, Description: "noise"},
		ColumnDetail{ColumnID: "c-fk", Name: "customer_id", DataType: "bigint", OrdinalPosition: 3, References: []string{"public.customers.id"}},
		ColumnDetail{ColumnID: "c-date", Name: "order_date", DataType: "varchar(8)", OrdinalPosition: 4, Format: "YYMMDD", SampleValues: []string{"250101", "250102", "250103", "250104", "250105", "250106"}},
		ColumnDetail{ColumnID: "c-empty", Name: "legacy_note", DataType: "text", OrdinalPosition: 5, SampleValuesEmpty: true},
		ColumnDetail{ColumnID: "c-desc", Name: "status", DataType: "varchar", OrdinalPosition: 6, Description: "订单履约状态", DescriptionCertified: true, SampleValues: []string{"paid", "pending", "cancelled", "refunded", "closed", "draft"}},
	)
	for i := 7; i <= 35; i++ {
		cols = append(cols, ColumnDetail{
			ColumnID:        fmt.Sprintf("c-extra-%d", i),
			Name:            fmt.Sprintf("extra_col_%02d", i),
			DataType:        "varchar",
			OrdinalPosition: i,
		})
	}
	// 第 36 列设为命中列，验证即使排名靠后也必定被保留
	cols = append(cols, ColumnDetail{
		ColumnID:        "c-hit-late",
		Name:            "gmv_amount",
		DataType:        "numeric",
		OrdinalPosition: 36,
		Description:     "实际成交额",
	})

	searchRes := &SearchResult{
		Query: "gmv_amount",
		Tables: []TableMatch{
			{
				DatabaseID: "db-1", SchemaName: "public", TableID: "t-wide", TableName: "wide_orders",
				MatchedColumns: []ColumnMatch{{ColumnID: "c-hit-late", ColumnName: "gmv_amount"}},
			},
			// 额外 6 张表，触发每轮最多 6 张新表限制（总计 7 张 -> 第 7 张入 ALSO FOUND）
			{DatabaseID: "db-1", SchemaName: "public", TableID: "t2", TableName: "t2"},
			{DatabaseID: "db-1", SchemaName: "public", TableID: "t3", TableName: "t3"},
			{DatabaseID: "db-1", SchemaName: "public", TableID: "t4", TableName: "t4"},
			{DatabaseID: "db-1", SchemaName: "public", TableID: "t5", TableName: "t5"},
			{DatabaseID: "db-1", SchemaName: "public", TableID: "t6", TableName: "t6"},
			{DatabaseID: "db-1", SchemaName: "public", TableID: "t7", TableName: "t7"},
		},
	}

	details := map[string]TableDetail{
		"t-wide": {
			DatabaseID: "db-1", SchemaName: "public", TableID: "t-wide", TableName: "wide_orders",
			PK: []string{"id"}, Description: "订单宽表", DescriptionCertified: true, Columns: cols,
		},
		"t2": {DatabaseID: "db-1", SchemaName: "public", TableID: "t2", TableName: "t2", PK: []string{"k1", "k2"}, Columns: []ColumnDetail{{Name: "k1", DataType: "int"}, {Name: "k2", DataType: "int"}}},
		"t3": {DatabaseID: "db-1", SchemaName: "public", TableID: "t3", TableName: "t3"},
		"t4": {DatabaseID: "db-1", SchemaName: "public", TableID: "t4", TableName: "t4"},
		"t5": {DatabaseID: "db-1", SchemaName: "public", TableID: "t5", TableName: "t5"},
		"t6": {DatabaseID: "db-1", SchemaName: "public", TableID: "t6", TableName: "t6"},
		"t7": {DatabaseID: "db-1", SchemaName: "public", TableID: "t7", TableName: "t7"},
	}

	out := FormatSQLContext(SQLFormatInput{
		Query:        "gmv_amount",
		SearchResult: searchRes,
		TableDetails: details,
	})

	require.Len(t, out.ShownFullTableIDs, 6)
	require.NotContains(t, out.Text, "internal_trace_blob")
	require.Contains(t, out.Text, "id bigint PRIMARY KEY")
	require.Contains(t, out.Text, "gmv_amount numeric ← matches the query")
	require.Contains(t, out.Text, "format: YYMMDD")
	require.Contains(t, out.Text, "no values when profiled at compile time")
	require.Contains(t, out.Text, "references public.customers.id")
	require.Contains(t, out.Text, "[certified] 订单履约状态")
	require.Contains(t, out.Text, `values: "paid", "pending", "cancelled", "refunded", "closed"`)
	require.NotContains(t, out.Text, `"draft"`)
	require.Contains(t, out.Text, "10 more columns not shown")
	require.Contains(t, out.Text, "ALSO FOUND, not shown for space — retrieve one by name to see it: public.t7")
	// t2 为复合主键，不允许在单列上标注 PRIMARY KEY
	require.NotContains(t, out.Text, "k1 int PRIMARY KEY")
}

func TestFormatSQL_MaxObservationCharsHardCap(t *testing.T) {
	// 构造 6 张高密度中英文宽表，触发 8000 rune 上限 + shortTableBlock 回退 + ALSO FOUND + certified 指标保留
	var tables []TableMatch
	details := make(map[string]TableDetail)
	for i := 1; i <= 6; i++ {
		tid := fmt.Sprintf("tbl-%d", i)
		tName := fmt.Sprintf("fact_metrics_%d", i)
		cols := make([]ColumnDetail, 0, 24)
		matchedCols := make([]ColumnMatch, 0, 12)
		for c := 1; c <= 24; c++ {
			colName := fmt.Sprintf("metric_col_%d_%d", i, c)
			cols = append(cols, ColumnDetail{
				ColumnID:     fmt.Sprintf("%s-c-%d", tid, c),
				Name:         colName,
				DataType:     "numeric(18,2)",
				Description:  strings.Repeat("业务口径中文说明与计算逻辑详情", 8),
				SampleValues: []string{"100.00", "200.00", "300.00"},
			})
			if c <= 12 {
				matchedCols = append(matchedCols, ColumnMatch{ColumnID: fmt.Sprintf("%s-c-%d", tid, c), ColumnName: colName})
			}
		}
		tables = append(tables, TableMatch{
			DatabaseID:     "db-1",
			SchemaName:     "analytics",
			TableID:        tid,
			TableName:      tName,
			MatchedColumns: matchedCols,
		})
		details[tid] = TableDetail{
			DatabaseID:  "db-1",
			SchemaName:  "analytics",
			TableID:     tid,
			TableName:   tName,
			PK:          []string{cols[0].Name},
			Description: strings.Repeat("核心事实表说明", 10),
			Columns:     cols,
		}
	}

	out := FormatSQLContext(SQLFormatInput{
		Query: "metric",
		SearchResult: &SearchResult{
			Query:  "metric",
			Tables: tables,
			SQLAttributes: []SQLAttributeMatch{
				{
					AttributeID:   "sa-1",
					TermName:      "Revenue",
					Name:          "Net Revenue",
					Description:   "净收入核心指标",
					SQLExpression: "SUM(net_amount)",
					Certified:     true,
				},
			},
		},
		TableDetails: details,
	})

	require.LessOrEqual(t, utf8.RuneCountInString(out.Text), DefaultMaxObservationChars)
	require.Contains(t, out.Text, "ATTRIBUTE Net Revenue (of Revenue) — [certified] 净收入核心指标")
	require.Contains(t, out.Text, "(shortened to fit)")
	require.Contains(t, out.Text, "ALSO FOUND, not shown for space")
	// 仅完整渲染的表计入 ShownFullTableIDs，缩短或被丢弃的表不计入
	require.Less(t, len(out.ShownFullTableIDs), 6)
}

func TestFormatSQL_SeenTablesAndSiblings(t *testing.T) {
	// 测试已见表仅渲染命中列、兄弟表警告与跨轮次 Join 路径去重
	t24 := TableDetail{
		DatabaseID:     "db-1",
		SchemaName:     "public",
		TableID:        "t-2024",
		TableName:      "orders_2024",
		RowCountEst:    12000,
		TermFamilyName: "orders_yearly",
		Columns: []ColumnDetail{
			{Name: "id", DataType: "bigint"},
			{Name: "customer_id", DataType: "bigint"},
			{Name: "amount", DataType: "numeric"},
			{Name: "legacy_2024", DataType: "text"},
		},
	}
	t25 := TableDetail{
		DatabaseID:     "db-1",
		SchemaName:     "public",
		TableID:        "t-2025",
		TableName:      "orders_2025",
		RowCountEst:    35000,
		TermFamilyName: "orders_yearly",
		Columns: []ColumnDetail{
			{Name: "id", DataType: "bigint"},
			{Name: "customer_id", DataType: "bigint"},
			{Name: "amount", DataType: "numeric"},
			{Name: "channel_v2", DataType: "text"},
		},
	}
	tCust := TableDetail{
		DatabaseID: "db-1",
		SchemaName: "public",
		TableID:    "t-cust",
		TableName:  "customers",
		Columns: []ColumnDetail{
			{Name: "cust_id", DataType: "bigint"},
			{Name: "segment", DataType: "varchar"},
		},
	}

	g := BuildJoinGraph("db-1",
		[]*types.OntologyTable{
			{ID: "t-2025", DatabaseID: "db-1", SchemaID: "s1", Name: "orders_2025"},
			{ID: "t-cust", DatabaseID: "db-1", SchemaID: "s1", Name: "customers"},
		},
		map[string]string{"s1": "public"},
		[]*types.OntologyColumn{
			{ID: "c1", TableID: "t-2025", Name: "customer_id", DataType: "bigint"},
			{ID: "c2", TableID: "t-cust", Name: "id", DataType: "bigint"},
		},
		[]*types.OntologyForeignKey{{DatabaseID: "db-1", SourceColumnID: "c1", TargetColumnID: "c2"}},
		nil,
	)

	routes1 := g.FindRoutesForNewTables([]string{"t-2025"}, []string{"t-cust"}, nil, "postgres", 6, 10)
	require.Len(t, routes1, 1)

	alreadyJoined := map[TablePair]bool{routes1[0].Pair: true}
	routes2 := g.FindRoutesForNewTables([]string{"t-2025"}, []string{"t-cust"}, alreadyJoined, "postgres", 6, 10)
	require.Empty(t, routes2)

	out := FormatSQLContext(SQLFormatInput{
		Query: "orders_2025 segment",
		SearchResult: &SearchResult{
			Query: "orders_2025 segment",
			Tables: []TableMatch{
				{DatabaseID: "db-1", SchemaName: "public", TableID: "t-2025", TableName: "orders_2025"},
				{
					DatabaseID:     "db-1",
					SchemaName:     "public",
					TableID:        "t-cust",
					TableName:      "customers",
					MatchedColumns: []ColumnMatch{{ColumnName: "segment"}},
				},
			},
		},
		TableDetails:      map[string]TableDetail{"t-2025": t25},
		SeenTables:        map[string]TableDetail{"t-cust": tCust},
		SiblingCandidates: []TableDetail{t24, t25, tCust},
		JoinRoutes:        routes1,
	})

	require.Contains(t, out.Text, "TABLE public.customers (shown earlier; matched columns only)")
	require.Contains(t, out.Text, "segment varchar ← matches the query")
	require.NotContains(t, out.Text, "cust_id")
	require.Contains(t, out.Text, "SIMILAR public.orders_2025 (~35000 rows) ~ public.orders_2024 (~12000 rows) (family: orders_yearly): 3 shared columns; only public.orders_2025 has channel_v2; only public.orders_2024 has legacy_2024")
	require.Contains(t, out.Text, "JOIN public.orders_2025 ↔ public.customers: public.orders_2025.customer_id = public.customers.id")
}

func TestFormatInformation_QueryAndEmptyOverview(t *testing.T) {
	// 1. 有 Query 时完整展开 Term 定义、同义词、物理映射与 SQL 指标公式
	outQuery := FormatInformationContext(InformationFormatInput{
		Query: "GMV 订单",
		SearchResult: &SearchResult{
			Query: "GMV 订单",
			Terms: []TermMatch{
				{TermID: "term-order", Name: "Order"},
			},
			Hits: []SearchHit{
				{
					DatabaseID:    "db-1",
					ObjectType:    types.OntologyObjectTypeSQLAttribute,
					ObjectID:      "sa-other",
					TermName:      "Customer",
					Name:          "Active Customers",
					Description:   "近 30 天有支付订单的客户数",
					SQLExpression: "COUNT(DISTINCT customer_id)",
					Certified:     true,
				},
			},
		},
		TermDetails: map[string]TermDetail{
			"term-order": {
				DatabaseID:  "db-1",
				TermID:      "term-order",
				Name:        "Order",
				DisplayName: "订单",
				Description: "客户下单主实体",
				Synonyms:    []string{"SalesOrder", "交易单"},
				Certified:   true,
				TableNames:  []string{"public.orders"},
				Attributes: []TermAttributeDetail{
					{Name: "Order Amount", Description: "订单总金额", SchemaName: "public", TableName: "orders", ColumnName: "total_amount", Certified: true},
				},
				SQLAttributes: []SQLAttributeMatch{
					{Name: "Paid GMV", Description: "已支付订单总金额", SQLExpression: "SUM(CASE WHEN status = 'paid' THEN total_amount ELSE 0 END)", Certified: true},
				},
			},
		},
	})
	require.Contains(t, outQuery.Text, "TERM Order [订单] — [certified] 客户下单主实体 (also: SalesOrder, 交易单)")
	require.Contains(t, outQuery.Text, "Stored in: public.orders")
	require.Contains(t, outQuery.Text, "Order Amount (public.orders.total_amount) — [certified] 订单总金额")
	require.Contains(t, outQuery.Text, "SQL: SUM(CASE WHEN status = 'paid' THEN total_amount ELSE 0 END)")
	require.Contains(t, outQuery.Text, "ATTRIBUTE Active Customers (of Customer)")
	require.Equal(t, []string{"Order"}, outQuery.UsedTerms)

	// 2. 空 Query 列出全库所有表与核心 Term 概览，并受 8000 字符上限控制
	overview := &CatalogOverview{
		Tables: []TableOverview{
			{SchemaName: "public", TableName: "customers", Description: "客户维表"},
			{SchemaName: "public", TableName: "orders", Description: "订单主表"},
		},
		Terms: []TermOverview{
			{Name: "Customer", Description: "购买商品的客户实体", Synonyms: []string{"Buyer"}},
			{Name: "Order", Description: "客户提交的交易订单", Synonyms: []string{"SalesOrder"}},
		},
	}

	outAll := FormatInformationContext(InformationFormatInput{
		Query:    "",
		Overview: overview,
	})
	require.Contains(t, outAll.Text, "TABLE public.customers — 客户维表")
	require.Contains(t, outAll.Text, "TABLE public.orders — 订单主表")
	require.Contains(t, outAll.Text, "TERM Customer — 购买商品的客户实体 (also: Buyer)")
	require.Contains(t, outAll.Text, "TERM Order — 客户提交的交易订单 (also: SalesOrder)")

	// kinds=["term"] 仅列出核心 Term
	outTermsOnly := FormatInformationContext(InformationFormatInput{
		Query:    "",
		Kinds:    []string{KindTerm},
		Overview: overview,
	})
	require.NotContains(t, outTermsOnly.Text, "TABLE public.orders")
	require.Contains(t, outTermsOnly.Text, "TERM Customer")

	// 预算硬截断校验（测试较小的 MaxChars 阈值）
	var manyTables []TableOverview
	for i := 1; i <= 50; i++ {
		manyTables = append(manyTables, TableOverview{
			SchemaName:  "public",
			TableName:   fmt.Sprintf("table_%02d", i),
			Description: "详细表结构描述信息",
		})
	}
	outCapped := FormatInformationContext(InformationFormatInput{
		Query:    "",
		Overview: &CatalogOverview{Tables: manyTables},
		MaxChars: 500,
	})
	require.LessOrEqual(t, utf8.RuneCountInString(outCapped.Text), 500)
	require.Contains(t, outCapped.Text, "more entries not shown")
}

func TestFormatInformation_MultiDatabaseSameTermNameNoDrop(t *testing.T) {
	// 场景 A：db-1 和 db-2 均有同名术语 "Order"，其中 db-2/Order 排在第 3 位（仅单行渲染）。
	// db-1/Order 的指标和属性已在完整块内展开需去重；db-2/Order 的指标和属性绝不可因同名而被漏掉。
	out := FormatInformationContext(InformationFormatInput{
		Query: "Order GMV",
		SearchResult: &SearchResult{
			Query: "Order GMV",
			Terms: []TermMatch{
				{TermID: "term-order-1", DatabaseID: "db-1", Name: "Order"},
				{TermID: "term-cust-1", DatabaseID: "db-1", Name: "Customer"},
				{TermID: "term-order-2", DatabaseID: "db-2", Name: "Order"},
			},
			Hits: []SearchHit{
				{
					DatabaseID:    "db-1",
					ObjectType:    types.OntologyObjectTypeSQLAttribute,
					ObjectID:      "sa-db1",
					TermID:        "term-order-1",
					TermName:      "Order",
					Name:          "DB1 Paid GMV",
					SQLExpression: "SUM(db1_paid_amount)",
					Certified:     true,
				},
				{
					DatabaseID:  "db-1",
					ObjectType:  types.OntologyObjectTypeColumnAttribute,
					ObjectID:    "ca-db1",
					TermID:      "term-order-1",
					TermName:    "Order",
					Name:        "DB1 Order Amount",
					SchemaName:  "public",
					TableName:   "orders",
					ColumnName:  "amount",
					Description: "DB1 金额",
				},
				{
					DatabaseID:    "db-2",
					ObjectType:    types.OntologyObjectTypeSQLAttribute,
					ObjectID:      "sa-db2",
					TermID:        "term-order-2",
					TermName:      "Order",
					Name:          "DB2 Gross GMV",
					Description:   "DB2 含税成交总额",
					SQLExpression: "SUM(db2_gross_amount)",
					Certified:     true,
				},
				{
					DatabaseID:  "db-2",
					ObjectType:  types.OntologyObjectTypeColumnAttribute,
					ObjectID:    "ca-db2",
					TermID:      "term-order-2",
					TermName:    "Order",
					Name:        "DB2 Order Amount",
					SchemaName:  "shop",
					TableName:   "orders",
					ColumnName:  "gross_amt",
					Description: "DB2 金额",
				},
			},
		},
		TermDetails: map[string]TermDetail{
			"term-order-1": {
				DatabaseID:  "db-1",
				TermID:      "term-order-1",
				Name:        "Order",
				Description: "DB1 订单实体",
				TableNames:  []string{"public.orders"},
				Attributes: []TermAttributeDetail{
					{Name: "DB1 Order Amount", SchemaName: "public", TableName: "orders", ColumnName: "amount", Description: "DB1 金额"},
				},
				SQLAttributes: []SQLAttributeMatch{
					{Name: "DB1 Paid GMV", SQLExpression: "SUM(db1_paid_amount)", Certified: true},
				},
			},
			"term-cust-1": {
				DatabaseID:  "db-1",
				TermID:      "term-cust-1",
				Name:        "Customer",
				Description: "DB1 客户实体",
				TableNames:  []string{"public.customers"},
			},
			"term-order-2": {
				DatabaseID:  "db-2",
				TermID:      "term-order-2",
				Name:        "Order",
				Description: "DB2 电商订单实体",
				TableNames:  []string{"shop.orders"},
				Attributes: []TermAttributeDetail{
					{Name: "DB2 Order Amount", SchemaName: "shop", TableName: "orders", ColumnName: "gross_amt", Description: "DB2 金额"},
				},
				SQLAttributes: []SQLAttributeMatch{
					{Name: "DB2 Gross GMV", SQLExpression: "SUM(db2_gross_amount)", Certified: true},
				},
			},
		},
	})

	// db-1/Order 与 db-1/Customer 完整展开；db-2/Order 单行展示
	require.Contains(t, out.Text, "Stored in: public.orders")
	require.Contains(t, out.Text, "Stored in: public.customers")
	require.Contains(t, out.Text, "TERM Order — DB2 电商订单实体")
	require.NotContains(t, out.Text, "Stored in: shop.orders")

	// db-1/Order 的属性/指标已在完整块内，不再在尾部重复一次
	require.Equal(t, 1, strings.Count(out.Text, "DB1 Paid GMV"))
	require.Equal(t, 1, strings.Count(out.Text, "DB1 Order Amount"))

	// db-2/Order 未完整展开，它的属性与 SQL 指标必须保留显示，绝不能被 db-1 的同名 Order 误过滤
	require.Contains(t, out.Text, "ATTRIBUTE DB2 Order Amount (of Order) — column shop.orders.gross_amt: DB2 金额")
	require.Contains(t, out.Text, "ATTRIBUTE DB2 Gross GMV (of Order) — [certified]")
	require.Contains(t, out.Text, "SQL: SUM(db2_gross_amount)")

	// 场景 B：前两位即为两个不同库的同名 Order，第 3 个不同名术语 Billing 不得因同名覆盖计数而越过 maxFullInfoTerms=2 限制被错误展开
	outCap := FormatInformationContext(InformationFormatInput{
		Query: "Order Billing",
		SearchResult: &SearchResult{
			Query: "Order Billing",
			Terms: []TermMatch{
				{TermID: "term-order-1", DatabaseID: "db-1", Name: "Order"},
				{TermID: "term-order-2", DatabaseID: "db-2", Name: "Order"},
				{TermID: "term-bill-3", DatabaseID: "db-1", Name: "Billing"},
			},
		},
		TermDetails: map[string]TermDetail{
			"term-order-1": {DatabaseID: "db-1", TermID: "term-order-1", Name: "Order", Description: "DB1 订单", TableNames: []string{"public.orders"}},
			"term-order-2": {DatabaseID: "db-2", TermID: "term-order-2", Name: "Order", Description: "DB2 订单", TableNames: []string{"shop.orders"}},
			"term-bill-3":  {DatabaseID: "db-1", TermID: "term-bill-3", Name: "Billing", Description: "账单", TableNames: []string{"public.billing"}},
		},
	})
	require.Contains(t, outCap.Text, "Stored in: public.orders")
	require.Contains(t, outCap.Text, "Stored in: shop.orders")
	require.Contains(t, outCap.Text, "TERM Billing — 账单")
	require.NotContains(t, outCap.Text, "Stored in: public.billing")
}

func TestExpansionStore_PostgresSQLAndLiteDegradation(t *testing.T) {
	ctx := context.Background()

	// 1. SQLite / nil Lite 模式优雅降级
	sqliteDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := sqliteDB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	for _, db := range []*gorm.DB{nil, sqliteDB} {
		_, err := LoadJoinGraph(ctx, db, 1, "db-1")
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)

		es := NewPostgresExpansionStore(db)
		require.False(t, es.IsAvailable())
		_, err = es.LoadTableDetails(ctx, 1, []string{"db-1"}, []string{"t1"})
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)
		_, err = es.LoadDatabaseJoinGraphs(ctx, 1, []string{"db-1"})
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)
		_, err = es.LoadTermDetails(ctx, 1, []string{"db-1"}, []string{"tm1"})
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)
		_, err = es.LoadCatalogOverview(ctx, 1, []string{"db-1"})
		require.ErrorIs(t, err, types.ErrOntologyUnavailable)
	}

	// 2. PostgreSQL SQL 租户与数据库隔离契约验证
	pgDB, mock := newRetrievalPostgresMockDB(t)
	pkJSON, err := json.Marshal([]string{"id"})
	require.NoError(t, err)

	mock.ExpectQuery(`SELECT \* FROM "ont_schemas" WHERE tenant_id = \$1 AND database_id = \$2`).
		WithArgs(uint64(11), "db-1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "name"}).
			AddRow("sc-1", uint64(11), "db-1", "public"))

	mock.ExpectQuery(`SELECT \* FROM "ont_tables" WHERE tenant_id = \$1 AND database_id = \$2`).
		WithArgs(uint64(11), "db-1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "schema_id", "name", "pk"}).
			AddRow("t-1", uint64(11), "db-1", "sc-1", "orders", pkJSON).
			AddRow("t-2", uint64(11), "db-1", "sc-1", "customers", pkJSON))

	mock.ExpectQuery(`SELECT \* FROM "ont_columns" WHERE tenant_id = \$1 AND database_id = \$2`).
		WithArgs(uint64(11), "db-1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "table_id", "name", "data_type"}).
			AddRow("c-1", uint64(11), "db-1", "t-1", "customer_id", "bigint").
			AddRow("c-2", uint64(11), "db-1", "t-2", "id", "bigint"))

	mock.ExpectQuery(`SELECT \* FROM "ont_foreign_keys" WHERE tenant_id = \$1 AND database_id = \$2`).
		WithArgs(uint64(11), "db-1").
		WillReturnRows(sqlmock.NewRows([]string{"tenant_id", "database_id", "source_column_id", "target_column_id"}))

	mock.ExpectQuery(`SELECT \* FROM "ont_semantic_fks" WHERE tenant_id = \$1 AND database_id = \$2`).
		WithArgs(uint64(11), "db-1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "source_column_id", "target_column_id", "source_type", "is_data_backed", "is_default_join", "certified", "is_rejected"}).
			AddRow("sfk-1", uint64(11), "db-1", "c-1", "c-2", types.OntologyFKSourceInferred, true, true, false, false))

	g, err := LoadJoinGraph(ctx, pgDB, 11, "db-1")
	require.NoError(t, err)
	hops := g.FindJoinPath("t-1", "t-2", 6)
	require.Len(t, hops, 1)
	require.Equal(t, "customer_id", hops[0].FromColumn)
	require.Equal(t, "id", hops[0].ToColumn)

	// LoadCatalogOverview 强制带 tenant_id 与 database_id IN
	es := NewPostgresExpansionStore(pgDB)
	mock.ExpectQuery(`SELECT tbl\.database_id, COALESCE\(sc\.name, ''\) AS schema_name, tbl\.id, tbl\.name, tbl\.description FROM ont_tables AS tbl LEFT JOIN ont_schemas AS sc ON sc\.id = tbl\.schema_id AND sc\.tenant_id = tbl\.tenant_id WHERE tbl\.tenant_id = \$1 AND tbl\.database_id IN \(\$2\) ORDER BY sc\.name ASC, tbl\.name ASC`).
		WithArgs(uint64(11), "db-1").
		WillReturnRows(sqlmock.NewRows([]string{"database_id", "schema_name", "id", "name", "description"}).
			AddRow("db-1", "public", "t-1", "orders", "订单表"))

	synJSON, err := json.Marshal([]string{"SalesOrder"})
	require.NoError(t, err)
	mock.ExpectQuery(`SELECT \* FROM "ont_terms" WHERE tenant_id = \$1 AND database_id IN \(\$2\) ORDER BY name ASC`).
		WithArgs(uint64(11), "db-1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "database_id", "name", "display_name", "description", "synonyms"}).
			AddRow("term-1", uint64(11), "db-1", "Order", "订单", "客户订单", synJSON))

	overview, err := es.LoadCatalogOverview(ctx, 11, []string{"db-1"})
	require.NoError(t, err)
	require.Len(t, overview.Tables, 1)
	require.Len(t, overview.Terms, 1)
	require.Equal(t, []string{"SalesOrder"}, overview.Terms[0].Synonyms)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestBuildJoinGraph_GovernanceRejectedManualCertifiedAndPriority(t *testing.T) {
	schemas := map[string]string{"sc-1": "public"}
	tables := []*types.OntologyTable{
		{ID: "t-a", DatabaseID: "db-1", SchemaID: "sc-1", Name: "a"},
		{ID: "t-b", DatabaseID: "db-1", SchemaID: "sc-1", Name: "b"},
		{ID: "t-c", DatabaseID: "db-1", SchemaID: "sc-1", Name: "c"},
	}
	columns := []*types.OntologyColumn{
		{ID: "a-decl-rej", TableID: "t-a", Name: "bad_decl_id", DataType: "bigint"},
		{ID: "a-manual", TableID: "t-a", Name: "manual_id", DataType: "bigint"},
		{ID: "a-decl", TableID: "t-a", Name: "decl_id", DataType: "bigint"},
		{ID: "a-inf", TableID: "t-a", Name: "inf_id", DataType: "bigint"},
		{ID: "b-id", TableID: "t-b", Name: "id", DataType: "bigint"},
		{ID: "b-to-c", TableID: "t-b", Name: "c_id", DataType: "bigint"},
		{ID: "c-id", TableID: "t-c", Name: "id", DataType: "bigint"},
	}
	declaredFKs := []*types.OntologyForeignKey{
		{DatabaseID: "db-1", SourceColumnID: "a-decl-rej", TargetColumnID: "b-id"},
		{DatabaseID: "db-1", SourceColumnID: "a-decl", TargetColumnID: "b-id"},
	}
	semanticFKs := []*types.OntologySemanticFK{
		// Rejects the physical declared FK (in reverse direction) -> must be dropped from graph.
		{DatabaseID: "db-1", SourceColumnID: "b-id", TargetColumnID: "a-decl-rej", SourceType: types.OntologyFKSourceDeclared, IsRejected: true},
		// Manual unbacked edge -> allowed without /* unverified */ and beats declared.
		{DatabaseID: "db-1", SourceColumnID: "a-manual", TargetColumnID: "b-id", SourceType: types.OntologyFKSourceManual, IsDataBacked: false, Certified: true},
		// Default inferred edge -> beats non-default manual/declared.
		{DatabaseID: "db-1", SourceColumnID: "b-to-c", TargetColumnID: "c-id", SourceType: types.OntologyFKSourceInferred, IsDataBacked: true, IsDefaultJoin: true},
		{DatabaseID: "db-1", SourceColumnID: "a-inf", TargetColumnID: "b-id", SourceType: types.OntologyFKSourceInferred, IsDataBacked: true},
	}

	// Verify rejected declared FK blocks path when no alternative edge exists.
	gBlocked := BuildJoinGraph("db-1", tables, schemas, columns, declaredFKs[:1], semanticFKs[:1])
	require.Nil(t, gBlocked.FindJoinPath("t-a", "t-b", 6))

	// Verify manual beats declared, and no /* unverified */ marker on manual edge.
	gFull := BuildJoinGraph("db-1", tables, schemas, columns, declaredFKs, semanticFKs)
	hops := gFull.FindJoinPath("t-a", "t-c", 6)
	require.Len(t, hops, 2)
	require.Equal(t, "manual_id", hops[0].FromColumn)
	require.Equal(t, types.OntologyFKSourceManual, hops[0].SourceType)
	require.True(t, hops[0].Certified)
	require.NotContains(t, FormatJoinHop(hops[0], types.OntologyDialectPostgres), "unverified")

	// Verify is_default_join beats manual/certified non-default edge.
	gDefaultWins := BuildJoinGraph("db-1", tables, schemas, columns, declaredFKs, []*types.OntologySemanticFK{
		{DatabaseID: "db-1", SourceColumnID: "a-manual", TargetColumnID: "b-id", SourceType: types.OntologyFKSourceManual, IsDataBacked: false, Certified: true, IsDefaultJoin: false},
		{DatabaseID: "db-1", SourceColumnID: "a-inf", TargetColumnID: "b-id", SourceType: types.OntologyFKSourceInferred, IsDataBacked: true, IsDefaultJoin: true},
		{DatabaseID: "db-1", SourceColumnID: "b-to-c", TargetColumnID: "c-id", SourceType: types.OntologyFKSourceInferred, IsDataBacked: true},
	})
	hopsDefault := gDefaultWins.FindJoinPath("t-a", "t-c", 6)
	require.Len(t, hopsDefault, 2)
	require.Equal(t, "inf_id", hopsDefault[0].FromColumn)
}

type stubExpansionStore struct {
	available bool
	tables    map[string]TableDetail
	graphs    map[string]*JoinGraph
	terms     map[string]TermDetail
	overview  *CatalogOverview
}

func (s *stubExpansionStore) IsAvailable() bool { return s.available }
func (s *stubExpansionStore) LoadTableDetails(ctx context.Context, tenantID uint64, databaseIDs, tableIDs []string) (map[string]TableDetail, error) {
	out := make(map[string]TableDetail)
	for _, id := range tableIDs {
		if td, ok := s.tables[id]; ok {
			out[id] = td
		}
	}
	return out, nil
}
func (s *stubExpansionStore) LoadDatabaseJoinGraphs(ctx context.Context, tenantID uint64, databaseIDs []string) (map[string]*JoinGraph, error) {
	return s.graphs, nil
}
func (s *stubExpansionStore) LoadTermDetails(ctx context.Context, tenantID uint64, databaseIDs, termIDs []string) (map[string]TermDetail, error) {
	return s.terms, nil
}
func (s *stubExpansionStore) LoadCatalogOverview(ctx context.Context, tenantID uint64, databaseIDs []string) (*CatalogOverview, error) {
	return s.overview, nil
}

func TestRetriever_SQLAndInformationEndToEnd(t *testing.T) {
	ctx := context.Background()
	searchStore := &stubSearchStore{
		available: true,
		dbModels:  map[string]string{"db-1": ""},
		searchByNameFn: func(ctx context.Context, req NameSearchQuery) ([]NameHit, error) {
			return []NameHit{
				{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTable, ObjectID: "t-ord", Name: "orders", Exact: true},
				{DatabaseID: "db-1", ObjectType: types.OntologyObjectTypeTerm, ObjectID: "term-ord", Name: "Order", Exact: true},
			}, nil
		},
		contexts: &ResolvedContexts{
			Tables: map[string]ResolvedTable{
				"t-ord":  {DatabaseID: "db-1", SchemaName: "public", TableID: "t-ord", TableName: "orders"},
				"t-cust": {DatabaseID: "db-1", SchemaName: "public", TableID: "t-cust", TableName: "customers"},
			},
			Terms: map[string]ResolvedTerm{
				"term-ord": {DatabaseID: "db-1", TermID: "term-ord", Name: "Order", TableIDs: []string{"t-ord"}},
			},
		},
	}

	g := BuildJoinGraph("db-1",
		[]*types.OntologyTable{
			{ID: "t-ord", DatabaseID: "db-1", SchemaID: "s1", Name: "orders"},
			{ID: "t-cust", DatabaseID: "db-1", SchemaID: "s1", Name: "customers"},
		},
		map[string]string{"s1": "public"},
		[]*types.OntologyColumn{
			{ID: "c-oc", TableID: "t-ord", Name: "customer_id", DataType: "bigint"},
			{ID: "c-cid", TableID: "t-cust", Name: "id", DataType: "bigint"},
		},
		[]*types.OntologyForeignKey{{DatabaseID: "db-1", SourceColumnID: "c-oc", TargetColumnID: "c-cid"}},
		nil,
	)

	custDetail := TableDetail{
		DatabaseID: "db-1", Dialect: "postgres", SchemaName: "public", TableID: "t-cust", TableName: "customers",
		PK: []string{"id"}, Columns: []ColumnDetail{{ColumnID: "c-cid", Name: "id", DataType: "bigint"}},
	}
	ordDetail := TableDetail{
		DatabaseID: "db-1", Dialect: "postgres", SchemaName: "public", TableID: "t-ord", TableName: "orders",
		PK: []string{"id"}, Columns: []ColumnDetail{
			{ColumnID: "c-oid", Name: "id", DataType: "bigint"},
			{ColumnID: "c-oc", Name: "customer_id", DataType: "bigint", References: []string{"public.customers.id"}},
		},
	}

	expStore := &stubExpansionStore{
		available: true,
		tables:    map[string]TableDetail{"t-ord": ordDetail, "t-cust": custDetail},
		graphs:    map[string]*JoinGraph{"db-1": g},
		terms: map[string]TermDetail{
			"term-ord": {DatabaseID: "db-1", TermID: "term-ord", Name: "Order", Description: "订单主概念", TableNames: []string{"public.orders"}},
		},
		overview: &CatalogOverview{
			Tables: []TableOverview{{SchemaName: "public", TableName: "orders", Description: "订单表"}},
		},
	}

	retriever := NewRetriever(NewSearcher(SearcherDeps{Store: searchStore}), expStore)

	// purpose = sql：自动结合 SeenTables 计算 Join 路径
	sqlRes, err := retriever.Retrieve(ctx, RetrieveRequest{
		TenantID:    1,
		DatabaseIDs: []string{"db-1"},
		Query:       "orders",
		Purpose:     PurposeSQL,
		SeenTables:  map[string]TableDetail{"t-cust": custDetail},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"t-ord"}, sqlRes.ShownFullTableIDs)
	require.Contains(t, sqlRes.Text, "JOIN public.orders ↔ public.customers: public.orders.customer_id = public.customers.id")

	// purpose = information（空 query）
	infoEmpty, err := retriever.Retrieve(ctx, RetrieveRequest{
		TenantID:    1,
		DatabaseIDs: []string{"db-1"},
		Query:       "",
		Purpose:     PurposeInformation,
	})
	require.NoError(t, err)
	require.Contains(t, infoEmpty.Text, "TABLE public.orders — 订单表")

	// purpose = information（有 query）
	infoQuery, err := retriever.Retrieve(ctx, RetrieveRequest{
		TenantID:    1,
		DatabaseIDs: []string{"db-1"},
		Query:       "Order",
		Purpose:     PurposeInformation,
	})
	require.NoError(t, err)
	require.Contains(t, infoQuery.Text, "TERM Order — 订单主概念")
}

func TestFormatSQL_PIIMarkersAndBlockSampleSuppression(t *testing.T) {
	tbl := TableDetail{
		DatabaseID: "db-1",
		SchemaName: "public",
		TableID:    "t-users",
		TableName:  "users",
		PK:         []string{"id"},
		Columns: []ColumnDetail{
			{ColumnID: "c-id", Name: "id", DataType: "bigint", OrdinalPosition: 1},
			{
				ColumnID:     "c-phone",
				Name:         "mobile",
				DataType:     "varchar(20)",
				OrdinalPosition: 2,
				PIIType:      types.OntologyPIITypePhone,
				PIIPolicy:    types.OntologyPIIPolicyMask,
				SampleValues: []string{"138****5678"},
			},
			{
				ColumnID:          "c-secret",
				Name:              "api_key",
				DataType:          "varchar(128)",
				OrdinalPosition:   3,
				PIIType:           types.OntologyPIITypeSecret,
				PIIPolicy:         types.OntologyPIIPolicyBlock,
				SampleValues:      []string{"sk-live-leaked-token"},
				SampleValuesEmpty: true,
			},
			{
				ColumnID:     "c-nick",
				Name:         "nickname",
				DataType:     "varchar(64)",
				OrdinalPosition: 4,
				PIIPolicy:    types.OntologyPIIPolicyAllow,
				SampleValues: []string{"alice"},
			},
		},
	}

	out := FormatSQLContext(SQLFormatInput{
		Query: "users",
		SearchResult: &SearchResult{
			Query: "users",
			Tables: []TableMatch{{
				DatabaseID: "db-1",
				SchemaName: "public",
				TableID:    "t-users",
				TableName:  "users",
				MatchedColumns: []ColumnMatch{
					{ColumnID: "c-phone", ColumnName: "mobile"},
					{ColumnID: "c-secret", ColumnName: "api_key"},
				},
			}},
		},
		TableDetails: map[string]TableDetail{"t-users": tbl},
	})

	require.Contains(t, out.Text, `mobile varchar(20) [PII:phone policy=mask]`)
	require.Contains(t, out.Text, `values: "138****5678"`)
	require.Contains(t, out.Text, `api_key varchar(128) [PII:secret policy=block]`)
	require.NotContains(t, out.Text, "sk-live-leaked-token")
	require.NotContains(t, out.Text, "no values when profiled at compile time")
	require.Contains(t, out.Text, `nickname varchar(64) — values: "alice"`)
	require.NotContains(t, out.Text, "policy=allow")

	// Short block also preserves PII tags and suppresses block empty-sample warning.
	short := renderShortTableBlock(tbl, map[string]ColumnMatch{
		"mobile":  {ColumnID: "c-phone", ColumnName: "mobile"},
		"api_key": {ColumnID: "c-secret", ColumnName: "api_key"},
	})
	require.Contains(t, short, `mobile varchar(20) [PII:phone policy=mask]`)
	require.Contains(t, short, `api_key varchar(128) [PII:secret policy=block]`)
	require.NotContains(t, short, "no values when profiled at compile time")
}

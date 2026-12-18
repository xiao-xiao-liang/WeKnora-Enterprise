package sqlguard

import "strings"

// StatementKind 表示 SQL 根语句的类型分类。
type StatementKind string

const (
	StatementUnknown StatementKind = "unknown"
	StatementSelect  StatementKind = "select"
	StatementSetOp   StatementKind = "set_op"
	StatementInsert  StatementKind = "insert"
	StatementUpdate  StatementKind = "update"
	StatementDelete  StatementKind = "delete"
	StatementMerge   StatementKind = "merge"
	StatementDDL     StatementKind = "ddl"
	StatementUtility StatementKind = "utility"
	StatementOther   StatementKind = "other"
)

// IsReadRoot 判断语句根节点是否为只读查询（SELECT 或集合运算）。
func (k StatementKind) IsReadRoot() bool {
	return k == StatementSelect || k == StatementSetOp
}

// WriteOrLockKind 表示在 AST 任意层级检测到的写操作、DDL、命令或行锁节点类型。
type WriteOrLockKind string

const (
	WriteInsert      WriteOrLockKind = "insert"
	WriteUpdate      WriteOrLockKind = "update"
	WriteDelete      WriteOrLockKind = "delete"
	WriteMerge       WriteOrLockKind = "merge"
	WriteCreate      WriteOrLockKind = "create"
	WriteDrop        WriteOrLockKind = "drop"
	WriteAlter       WriteOrLockKind = "alter"
	WriteTruncate    WriteOrLockKind = "truncate"
	WriteCopy        WriteOrLockKind = "copy"
	WriteCall        WriteOrLockKind = "call"
	WriteCommand     WriteOrLockKind = "command"
	WriteSelectInto  WriteOrLockKind = "select_into"
	WriteIntoOutfile WriteOrLockKind = "into_outfile"
	WriteIntoDumpfile WriteOrLockKind = "into_dumpfile"
	LockForUpdate    WriteOrLockKind = "for_update"
	LockForShare     WriteOrLockKind = "for_share"
	LockOther        WriteOrLockKind = "lock"
)

// WriteOrLockNode 记录 AST 中发现的写操作或锁定节点，供 readonly 护栏拦截。
type WriteOrLockNode struct {
	Kind   WriteOrLockKind
	Detail string
}

// FuncCall 记录 AST 中出现的函数调用（含可选 schema 前缀），供危险函数校验使用。
type FuncCall struct {
	Schema string
	Name   string
	RawSQL string
}

// JoinType 表示 JOIN 子句的连接类型。
type JoinType string

const (
	JoinInner   JoinType = "inner"
	JoinLeft    JoinType = "left"
	JoinRight   JoinType = "right"
	JoinFull    JoinType = "full"
	JoinCross   JoinType = "cross"
	JoinNatural JoinType = "natural"
)

// ColumnClause 表示列引用或谓词所在的 SQL 子句位置。
type ColumnClause string

const (
	ClauseUnknown ColumnClause = "unknown"
	ClauseSelect  ColumnClause = "select"
	ClauseWhere   ColumnClause = "where"
	ClauseJoinOn  ColumnClause = "join_on"
	ClauseGroupBy ColumnClause = "group_by"
	ClauseHaving  ColumnClause = "having"
	ClauseOrderBy ColumnClause = "order_by"
	ClauseFilter  ColumnClause = "filter"
	ClauseOther   ColumnClause = "other"
)

// PredicateOp 表示条件谓词的操作符类别。
type PredicateOp string

const (
	OpUnknown PredicateOp = "unknown"
	OpEq      PredicateOp = "eq"
	OpNeq     PredicateOp = "neq"
	OpIn      PredicateOp = "in"
	OpLike    PredicateOp = "like"
	OpILike   PredicateOp = "ilike"
	OpGt      PredicateOp = "gt"
	OpGte     PredicateOp = "gte"
	OpLt      PredicateOp = "lt"
	OpLte     PredicateOp = "lte"
	OpBetween PredicateOp = "between"
	OpIsNull  PredicateOp = "is_null"
	OpOther   PredicateOp = "other"
)

// IsEquality 判断操作符是否为等值比较（= 或 IN）。
func (op PredicateOp) IsEquality() bool {
	return op == OpEq || op == OpIn
}

// IsRange 判断操作符是否为范围比较（>, >=, <, <=, BETWEEN）。
func (op PredicateOp) IsRange() bool {
	return op == OpGt || op == OpGte || op == OpLt || op == OpLte || op == OpBetween
}

// IsPattern 判断操作符是否为模式匹配（LIKE / ILIKE）。
func (op PredicateOp) IsPattern() bool {
	return op == OpLike || op == OpILike
}

// IsProbeable 判断操作符是否支持空结果自动滤值探针。
func (op PredicateOp) IsProbeable() bool {
	return op.IsEquality() || op.IsRange() || op.IsPattern()
}

// LiteralKind 表示谓词右值字面量的类型。
type LiteralKind string

const (
	LiteralUnknown LiteralKind = "unknown"
	LiteralString  LiteralKind = "string"
	LiteralNumber  LiteralKind = "number"
	LiteralBool    LiteralKind = "bool"
	LiteralNull    LiteralKind = "null"
	LiteralExpr    LiteralKind = "expr"
)

// LiteralValue 描述谓词比较中的字面量或常量表达式值。
type LiteralValue struct {
	Kind   LiteralKind
	Value  string
	RawSQL string
}

// IsPlain 判断是否为纯字面量（非复合常量表达式）。
func (l LiteralValue) IsPlain() bool {
	switch l.Kind {
	case LiteralString, LiteralNumber, LiteralBool, LiteralNull:
		return true
	default:
		return false
	}
}

// ColumnRef 描述 SQL 中的列引用。
type ColumnRef struct {
	Table             string
	Name              string
	IsStar            bool
	Clause            ColumnClause
	InBranchCondition bool // 是否仅出现在 CASE WHEN / IF 的分支条件中（供 Fanout 判别实际聚合列）
}

// TableRef 描述 FROM 或 JOIN 中的表/派生数据源引用。
type TableRef struct {
	Catalog       string
	Schema        string
	Name          string
	Alias         string
	ColumnAliases []string
	IsDerived     bool
	IsCTE         bool
	Subquery      *SelectScope
	RawSQL        string
}

// EffectiveName 返回当前作用域内可被列限定符引用的名称（优先 Alias，否则 Name）。
func (t TableRef) EffectiveName() string {
	if strings.TrimSpace(t.Alias) != "" {
		return t.Alias
	}
	return t.Name
}

// QualifiedName 返回由非空 Catalog / Schema / Name 组成的点分限定表名。
func (t TableRef) QualifiedName() string {
	parts := make([]string, 0, 3)
	if strings.TrimSpace(t.Catalog) != "" {
		parts = append(parts, t.Catalog)
	}
	if strings.TrimSpace(t.Schema) != "" {
		parts = append(parts, t.Schema)
	}
	if strings.TrimSpace(t.Name) != "" {
		parts = append(parts, t.Name)
	}
	return strings.Join(parts, ".")
}

// IsPhysical 判断该表引用是否指向物理目录表（非派生子查询且非 CTE）。
func (t TableRef) IsPhysical() bool {
	return !t.IsDerived && !t.IsCTE && strings.TrimSpace(t.Name) != ""
}

// CTEDef 描述 WITH 子句中的单个公共表表达式定义。
type CTEDef struct {
	Name          string
	ColumnAliases []string
	Recursive     bool
	Scope         *SelectScope
}

// SelectItem 描述 SELECT 投影列表中的单个输出项。
type SelectItem struct {
	Alias             string
	ExprSQL           string
	IsStar            bool
	StarQualifier     string
	DirectColumn      *ColumnRef
	IsAggregateOnly   bool
	IsBareCount       bool
	ReferencedColumns []ColumnRef
	IsCountAggregate  bool
	DefaultColumnName string
	ScalarSubqueries  []*SelectScope
}

// GroupByItem 描述 GROUP BY 子句中的单个分组项。
type GroupByItem struct {
	Column   *ColumnRef
	Position int // 1-based 序号（如 GROUP BY 1），非序号则为 0
	ExprSQL  string
}

// ScalarSubqueryRef 描述等值条件中右侧标量子查询所引入的内部源及关联外层列。
type ScalarSubqueryRef struct {
	InnerSources      []string
	CorrelatedColumns []ColumnRef
}

// Predicate 描述 WHERE / JOIN ON / HAVING / FILTER 中的一个条件谓词。
type Predicate struct {
	Clause              ColumnClause
	Op                  PredicateOp
	Negated             bool
	TopLevelConjunct    bool
	RawSQL              string
	SubjectSQL          string
	SubjectColumns      []ColumnRef
	LeftColumn          *ColumnRef
	RightColumn         *ColumnRef
	Literals            []LiteralValue
	SubjectHasAggregate bool
	SubjectHasWindow    bool
	SubjectHasSubquery  bool
	RightHasSubquery    bool
	RightScalarSubquery *ScalarSubqueryRef
}

// JoinClause 描述 FROM 之后的单个 JOIN 子句及其连接条件。
type JoinClause struct {
	JoinType     JoinType
	Right        TableRef
	UsingColumns []string
	OnPredicates []Predicate
}

// AggregateExpr 描述单个聚合函数调用（供 Fanout 检测器分析行重复影响）。
type AggregateExpr struct {
	FuncName             string
	RawSQL               string
	Distinct             bool
	IsStar               bool
	IsWindow             bool
	ArgColumns           []ColumnRef
	HasOuterOrUnknownArg bool
	FilterPredicates     []Predicate
}

// SelectScope 表示一个独立的 SELECT 或集合运算（UNION/INTERSECT/EXCEPT）词法作用域。
type SelectScope struct {
	IsSetOp          bool
	SetOp            string
	SetOpBranches    []*SelectScope
	CTEs             []CTEDef
	SelectItems      []SelectItem
	FromTables       []TableRef
	Joins            []JoinClause
	HasWhere         bool
	WherePredicates  []Predicate
	GroupBy          []GroupByItem
	HasHaving        bool
	HavingPredicates []Predicate
	HasLimit         bool
	Aggregates       []AggregateExpr
	Columns          []ColumnRef
	Subqueries       []*SelectScope
}

// AllSources 返回当前作用域中 FROM 与 JOIN 引入的所有数据源。
func (s *SelectScope) AllSources() []TableRef {
	if s == nil {
		return nil
	}
	sources := make([]TableRef, 0, len(s.FromTables)+len(s.Joins))
	sources = append(sources, s.FromTables...)
	for _, j := range s.Joins {
		sources = append(sources, j.Right)
	}
	return sources
}

// OutputAliases 返回当前 SELECT 显式声明的输出列别名集合（全部小写）。
func (s *SelectScope) OutputAliases() map[string]struct{} {
	if s == nil {
		return nil
	}
	aliases := make(map[string]struct{})
	for _, item := range s.SelectItems {
		alias := strings.ToLower(strings.TrimSpace(item.Alias))
		if alias != "" {
			aliases[alias] = struct{}{}
		}
	}
	return aliases
}

// ParsedQuery 是与底层 SQL 解析器解耦的统一中间表示（Query IR）。
type ParsedQuery struct {
	Dialect          Dialect
	RawSQL           string
	NormalizedSQL    string
	StatementCount   int
	RootKind         StatementKind
	RootTypeName     string
	RootScope        *SelectScope
	WriteOrLockNodes []WriteOrLockNode
	FuncCalls        []FuncCall
}

// AllScopes 按先序深度优先返回查询中所有作用域（含 CTE、集合分支、派生表与嵌套子查询），并防环。
func (q *ParsedQuery) AllScopes() []*SelectScope {
	if q == nil || q.RootScope == nil {
		return nil
	}
	var out []*SelectScope
	visited := make(map[*SelectScope]struct{})
	var walk func(scope *SelectScope)
	walk = func(scope *SelectScope) {
		if scope == nil {
			return
		}
		if _, seen := visited[scope]; seen {
			return
		}
		visited[scope] = struct{}{}
		out = append(out, scope)

		for _, cte := range scope.CTEs {
			walk(cte.Scope)
		}
		for _, branch := range scope.SetOpBranches {
			walk(branch)
		}
		for _, tbl := range scope.FromTables {
			walk(tbl.Subquery)
		}
		for _, j := range scope.Joins {
			walk(j.Right.Subquery)
		}
		for _, sub := range scope.Subqueries {
			walk(sub)
		}
	}
	walk(q.RootScope)
	return out
}

// AllDerivedNames 返回整条查询中所有 CTE 名与派生子查询别名集合（全部小写）。
func (q *ParsedQuery) AllDerivedNames() map[string]struct{} {
	derived := make(map[string]struct{})
	for _, scope := range q.AllScopes() {
		for _, cte := range scope.CTEs {
			if name := strings.ToLower(strings.TrimSpace(cte.Name)); name != "" {
				derived[name] = struct{}{}
			}
		}
		for _, src := range scope.AllSources() {
			if src.IsDerived {
				if alias := strings.ToLower(strings.TrimSpace(src.Alias)); alias != "" {
					derived[alias] = struct{}{}
				}
			}
		}
	}
	return derived
}

// AllTables 返回所有作用域中出现的 FROM 与 JOIN 数据源引用。
func (q *ParsedQuery) AllTables() []TableRef {
	var tables []TableRef
	for _, scope := range q.AllScopes() {
		tables = append(tables, scope.AllSources()...)
	}
	return tables
}

// AllColumns 返回所有作用域中出现的列引用。
func (q *ParsedQuery) AllColumns() []ColumnRef {
	var cols []ColumnRef
	for _, scope := range q.AllScopes() {
		cols = append(cols, scope.Columns...)
	}
	return cols
}

// HasAnyWhere 判断查询任意作用域是否包含 WHERE 子句。
func (q *ParsedQuery) HasAnyWhere() bool {
	for _, scope := range q.AllScopes() {
		if scope.HasWhere || len(scope.WherePredicates) > 0 {
			return true
		}
	}
	return false
}

// HasAnyWhereOrHaving 判断查询任意作用域是否包含 WHERE 或 HAVING 子句。
func (q *ParsedQuery) HasAnyWhereOrHaving() bool {
	for _, scope := range q.AllScopes() {
		if scope.HasWhere || len(scope.WherePredicates) > 0 || scope.HasHaving || len(scope.HavingPredicates) > 0 {
			return true
		}
	}
	return false
}

// CanonicalSQL 返回规范化后的 SQL 文本，用于一次一SQL护栏去重。
func (q *ParsedQuery) CanonicalSQL() string {
	if q == nil {
		return ""
	}
	if strings.TrimSpace(q.NormalizedSQL) != "" {
		return q.NormalizedSQL
	}
	return NormalizeSQL(q.RawSQL)
}

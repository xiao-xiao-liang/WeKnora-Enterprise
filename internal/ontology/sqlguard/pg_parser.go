package sqlguard

import (
	"fmt"
	"strings"

	pg_query "github.com/pganalyze/pg_query_go/v6"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// PostgresParser 使用 pg_query_go/v6 解析 PostgreSQL SQL 并产出统一 Query IR。
type PostgresParser struct{}

// NewPostgresParser 创建 PostgreSQL 解析器实例。
func NewPostgresParser() *PostgresParser {
	return &PostgresParser{}
}

// Dialect 返回解析器对应的数据库方言。
func (p *PostgresParser) Dialect() Dialect {
	return DialectPostgres
}

// Parse 解析 PostgreSQL SQL 字符串并返回统一 Query IR。
func (p *PostgresParser) Parse(sql string) (*ParsedQuery, error) {
	if strings.TrimSpace(sql) == "" {
		return nil, ErrEmptySQL
	}

	res, err := parsePGSQL(sql)
	if err != nil {
		return nil, err
	}

	query := &ParsedQuery{
		Dialect:        DialectPostgres,
		RawSQL:         sql,
		NormalizedSQL:  NormalizeSQL(sql),
		StatementCount: len(res.GetStmts()),
	}

	if len(res.GetStmts()) == 0 {
		return query, nil
	}

	collectPGSecurityNodes(res.ProtoReflect(), query)

	firstStmt := res.GetStmts()[0].GetStmt()
	query.RootKind, query.RootTypeName = classifyPGRoot(firstStmt)
	if sel := firstStmt.GetSelectStmt(); sel != nil {
		query.RootScope = buildPGSelectScope(sel, nil)
	}

	return query, nil
}

func classifyPGRoot(stmt *pg_query.Node) (StatementKind, string) {
	if stmt == nil {
		return StatementUnknown, "UNKNOWN"
	}
	switch n := stmt.Node.(type) {
	case *pg_query.Node_SelectStmt:
		if n.SelectStmt.GetOp() != pg_query.SetOperation_SETOP_NONE &&
			n.SelectStmt.GetOp() != pg_query.SetOperation_SET_OPERATION_UNDEFINED {
			return StatementSetOp, pgSetOpName(n.SelectStmt.GetOp(), n.SelectStmt.GetAll())
		}
		return StatementSelect, "SELECT"
	case *pg_query.Node_InsertStmt:
		return StatementInsert, "INSERT"
	case *pg_query.Node_UpdateStmt:
		return StatementUpdate, "UPDATE"
	case *pg_query.Node_DeleteStmt:
		return StatementDelete, "DELETE"
	case *pg_query.Node_MergeStmt:
		return StatementMerge, "MERGE"
	case *pg_query.Node_CreateStmt,
		*pg_query.Node_CreateTableAsStmt,
		*pg_query.Node_CreateFunctionStmt,
		*pg_query.Node_CreateSeqStmt,
		*pg_query.Node_CreateSchemaStmt,
		*pg_query.Node_CreateRoleStmt,
		*pg_query.Node_CreateTrigStmt,
		*pg_query.Node_IndexStmt,
		*pg_query.Node_ViewStmt,
		*pg_query.Node_RuleStmt,
		*pg_query.Node_CreateExtensionStmt,
		*pg_query.Node_DefineStmt,
		*pg_query.Node_CreateDomainStmt,
		*pg_query.Node_CreateEnumStmt,
		*pg_query.Node_CompositeTypeStmt,
		*pg_query.Node_CreateForeignTableStmt,
		*pg_query.Node_CreatePolicyStmt,
		*pg_query.Node_CreatePublicationStmt,
		*pg_query.Node_CreateSubscriptionStmt,
		*pg_query.Node_DropStmt,
		*pg_query.Node_DropdbStmt,
		*pg_query.Node_DropRoleStmt,
		*pg_query.Node_DropTableSpaceStmt,
		*pg_query.Node_DropOwnedStmt,
		*pg_query.Node_DropSubscriptionStmt,
		*pg_query.Node_AlterTableStmt,
		*pg_query.Node_AlterDatabaseStmt,
		*pg_query.Node_AlterFunctionStmt,
		*pg_query.Node_AlterObjectSchemaStmt,
		*pg_query.Node_AlterOwnerStmt,
		*pg_query.Node_AlterRoleStmt,
		*pg_query.Node_AlterSeqStmt,
		*pg_query.Node_AlterSystemStmt,
		*pg_query.Node_RenameStmt,
		*pg_query.Node_TruncateStmt:
		return StatementDDL, pgNodeTypeName(stmt)
	case *pg_query.Node_ExplainStmt,
		*pg_query.Node_VariableShowStmt,
		*pg_query.Node_VariableSetStmt,
		*pg_query.Node_TransactionStmt,
		*pg_query.Node_VacuumStmt,
		*pg_query.Node_ClusterStmt,
		*pg_query.Node_ReindexStmt,
		*pg_query.Node_RefreshMatViewStmt,
		*pg_query.Node_PrepareStmt,
		*pg_query.Node_ExecuteStmt,
		*pg_query.Node_DeallocateStmt,
		*pg_query.Node_LockStmt,
		*pg_query.Node_CopyStmt,
		*pg_query.Node_CallStmt,
		*pg_query.Node_DoStmt:
		return StatementUtility, pgNodeTypeName(stmt)
	default:
		return StatementOther, pgNodeTypeName(stmt)
	}
}

func pgNodeTypeName(stmt *pg_query.Node) string {
	if stmt == nil || stmt.Node == nil {
		return "UNKNOWN"
	}
	name := fmt.Sprintf("%T", stmt.Node)
	name = strings.TrimPrefix(name, "*pg_query.Node_")
	return strings.ToUpper(name)
}

func pgSetOpName(op pg_query.SetOperation, all bool) string {
	base := "SET_OP"
	switch op {
	case pg_query.SetOperation_SETOP_UNION:
		base = "UNION"
	case pg_query.SetOperation_SETOP_INTERSECT:
		base = "INTERSECT"
	case pg_query.SetOperation_SETOP_EXCEPT:
		base = "EXCEPT"
	}
	if all {
		return base + " ALL"
	}
	return base
}

// collectPGSecurityNodes 通过 protoreflect 递归遍历整个 PG AST（包括嵌套 CTE、子查询、
// FROM 函数、表达式等），收集所有写操作、锁子句与函数调用节点。
func collectPGSecurityNodes(msg protoreflect.Message, query *ParsedQuery) {
	if !msg.IsValid() {
		return
	}

	switch n := msg.Interface().(type) {
	case *pg_query.InsertStmt:
		query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteInsert, Detail: "INSERT"})
	case *pg_query.UpdateStmt:
		query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteUpdate, Detail: "UPDATE"})
	case *pg_query.DeleteStmt:
		query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteDelete, Detail: "DELETE"})
	case *pg_query.MergeStmt:
		query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteMerge, Detail: "MERGE"})
	case *pg_query.CreateStmt,
		*pg_query.CreateTableAsStmt,
		*pg_query.CreateFunctionStmt,
		*pg_query.CreateSeqStmt,
		*pg_query.CreateSchemaStmt,
		*pg_query.CreateRoleStmt,
		*pg_query.CreateTrigStmt,
		*pg_query.IndexStmt,
		*pg_query.ViewStmt,
		*pg_query.RuleStmt,
		*pg_query.CreateExtensionStmt,
		*pg_query.DefineStmt,
		*pg_query.CreateDomainStmt,
		*pg_query.CreateEnumStmt,
		*pg_query.CompositeTypeStmt,
		*pg_query.CreateForeignTableStmt,
		*pg_query.CreatePolicyStmt,
		*pg_query.CreatePublicationStmt,
		*pg_query.CreateSubscriptionStmt,
		*pg_query.CreatedbStmt:
		query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteCreate, Detail: "CREATE"})
	case *pg_query.DropStmt,
		*pg_query.DropdbStmt,
		*pg_query.DropRoleStmt,
		*pg_query.DropTableSpaceStmt,
		*pg_query.DropOwnedStmt,
		*pg_query.DropSubscriptionStmt:
		query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteDrop, Detail: "DROP"})
	case *pg_query.AlterTableStmt,
		*pg_query.AlterDatabaseStmt,
		*pg_query.AlterFunctionStmt,
		*pg_query.AlterObjectSchemaStmt,
		*pg_query.AlterOwnerStmt,
		*pg_query.AlterRoleStmt,
		*pg_query.AlterSeqStmt,
		*pg_query.AlterSystemStmt,
		*pg_query.RenameStmt:
		query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteAlter, Detail: "ALTER"})
	case *pg_query.TruncateStmt:
		query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteTruncate, Detail: "TRUNCATE"})
	case *pg_query.CopyStmt:
		query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteCopy, Detail: "COPY"})
	case *pg_query.CallStmt:
		query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteCall, Detail: "CALL"})
	case *pg_query.DoStmt,
		*pg_query.GrantStmt,
		*pg_query.GrantRoleStmt,
		*pg_query.VacuumStmt,
		*pg_query.ClusterStmt,
		*pg_query.ReindexStmt,
		*pg_query.RefreshMatViewStmt,
		*pg_query.VariableSetStmt,
		*pg_query.TransactionStmt,
		*pg_query.ExecuteStmt,
		*pg_query.PrepareStmt,
		*pg_query.DeallocateStmt,
		*pg_query.ListenStmt,
		*pg_query.NotifyStmt,
		*pg_query.UnlistenStmt,
		*pg_query.DiscardStmt,
		*pg_query.CheckPointStmt,
		*pg_query.LoadStmt,
		*pg_query.ImportForeignSchemaStmt,
		*pg_query.CommentStmt,
		*pg_query.SecLabelStmt:
		query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteCommand, Detail: "COMMAND"})
	case *pg_query.LockStmt:
		query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: LockOther, Detail: "LOCK"})
	case *pg_query.IntoClause:
		query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteSelectInto, Detail: "SELECT INTO"})
	case *pg_query.LockingClause:
		switch n.GetStrength() {
		case pg_query.LockClauseStrength_LCS_FORUPDATE, pg_query.LockClauseStrength_LCS_FORNOKEYUPDATE:
			query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: LockForUpdate, Detail: "FOR UPDATE"})
		case pg_query.LockClauseStrength_LCS_FORSHARE, pg_query.LockClauseStrength_LCS_FORKEYSHARE:
			query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: LockForShare, Detail: "FOR SHARE"})
		default:
			if n.GetStrength() != pg_query.LockClauseStrength_LCS_NONE {
				query.WriteOrLockNodes = append(query.WriteOrLockNodes, WriteOrLockNode{Kind: LockOther, Detail: "LOCK"})
			}
		}
	case *pg_query.FuncCall:
		schema, name := extractPGFuncName(n.GetFuncname())
		if name != "" {
			query.FuncCalls = append(query.FuncCalls, FuncCall{
				Schema: schema,
				Name:   name,
			})
		}
	}

	msg.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.IsList():
			if fd.Kind() == protoreflect.MessageKind {
				list := v.List()
				for i := 0; i < list.Len(); i++ {
					collectPGSecurityNodes(list.Get(i).Message(), query)
				}
			}
		case fd.IsMap():
			if fd.MapValue().Kind() == protoreflect.MessageKind {
				m := v.Map()
				m.Range(func(_ protoreflect.MapKey, val protoreflect.Value) bool {
					collectPGSecurityNodes(val.Message(), query)
					return true
				})
			}
		case fd.Kind() == protoreflect.MessageKind:
			collectPGSecurityNodes(v.Message(), query)
		}
		return true
	})
}

func extractPGFuncName(parts []*pg_query.Node) (schema, name string) {
	if len(parts) == 0 {
		return "", ""
	}
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		if s := part.GetString_(); s != nil && s.GetSval() != "" {
			names = append(names, s.GetSval())
		}
	}
	if len(names) == 0 {
		return "", ""
	}
	if len(names) == 1 {
		return "", names[0]
	}
	return strings.Join(names[:len(names)-1], "."), names[len(names)-1]
}

func buildPGSelectScope(stmt *pg_query.SelectStmt, outerCTEs map[string]struct{}) *SelectScope {
	if stmt == nil {
		return nil
	}

	scope := &SelectScope{
		HasWhere:  stmt.GetWhereClause() != nil,
		HasHaving: stmt.GetHavingClause() != nil,
		HasLimit:  stmt.GetLimitCount() != nil || stmt.GetLimitOffset() != nil,
	}

	inScopeCTEs := make(map[string]struct{}, len(outerCTEs))
	for k := range outerCTEs {
		inScopeCTEs[k] = struct{}{}
	}

	if wc := stmt.GetWithClause(); wc != nil {
		for _, cteNode := range wc.GetCtes() {
			cte := cteNode.GetCommonTableExpr()
			if cte == nil {
				continue
			}
			cteName := strings.TrimSpace(cte.GetCtename())
			if cteName != "" {
				inScopeCTEs[strings.ToLower(cteName)] = struct{}{}
			}
			var cteScope *SelectScope
			if q := cte.GetCtequery(); q != nil && q.GetSelectStmt() != nil {
				cteScope = buildPGSelectScope(q.GetSelectStmt(), inScopeCTEs)
			}
			scope.CTEs = append(scope.CTEs, CTEDef{
				Name:          cteName,
				ColumnAliases: extractPGStringNodes(cte.GetAliascolnames()),
				Recursive:     wc.GetRecursive() || cte.GetCterecursive(),
				Scope:         cteScope,
			})
		}
	}

	if stmt.GetOp() != pg_query.SetOperation_SETOP_NONE &&
		stmt.GetOp() != pg_query.SetOperation_SET_OPERATION_UNDEFINED {
		scope.IsSetOp = true
		scope.SetOp = pgSetOpName(stmt.GetOp(), stmt.GetAll())
		if stmt.GetLarg() != nil {
			scope.SetOpBranches = append(scope.SetOpBranches, buildPGSelectScope(stmt.GetLarg(), inScopeCTEs))
		}
		if stmt.GetRarg() != nil {
			scope.SetOpBranches = append(scope.SetOpBranches, buildPGSelectScope(stmt.GetRarg(), inScopeCTEs))
		}
		return scope
	}

	for _, fromNode := range stmt.GetFromClause() {
		extractPGFromNode(fromNode, scope, inScopeCTEs)
	}

	for _, targetNode := range stmt.GetTargetList() {
		rt := targetNode.GetResTarget()
		if rt == nil {
			continue
		}
		item := buildPGSelectItem(rt, inScopeCTEs)
		scope.SelectItems = append(scope.SelectItems, item)
		collectPGExprDetails(rt.GetVal(), ClauseSelect, scope, inScopeCTEs, false)
	}

	if where := stmt.GetWhereClause(); where != nil {
		scope.WherePredicates = extractPGPredicates(where, ClauseWhere, true)
		collectPGExprDetails(where, ClauseWhere, scope, inScopeCTEs, false)
	}

	for _, groupNode := range stmt.GetGroupClause() {
		scope.GroupBy = append(scope.GroupBy, buildPGGroupByItem(groupNode))
		collectPGExprDetails(groupNode, ClauseGroupBy, scope, inScopeCTEs, false)
	}

	if having := stmt.GetHavingClause(); having != nil {
		scope.HavingPredicates = extractPGPredicates(having, ClauseHaving, true)
		collectPGExprDetails(having, ClauseHaving, scope, inScopeCTEs, false)
	}

	for _, sortNode := range stmt.GetSortClause() {
		if sb := sortNode.GetSortBy(); sb != nil {
			collectPGExprDetails(sb.GetNode(), ClauseOrderBy, scope, inScopeCTEs, false)
		} else {
			collectPGExprDetails(sortNode, ClauseOrderBy, scope, inScopeCTEs, false)
		}
	}

	return scope
}

func extractPGFromNode(node *pg_query.Node, scope *SelectScope, cteNames map[string]struct{}) {
	if node == nil {
		return
	}
	switch n := node.Node.(type) {
	case *pg_query.Node_JoinExpr:
		je := n.JoinExpr
		extractPGFromNode(je.GetLarg(), scope, cteNames)
		rightRef, ok := buildPGTableRef(je.GetRarg(), cteNames)
		if !ok {
			// 如果右侧还是嵌套 JoinExpr（例如括号显式分组），继续展开
			extractPGFromNode(je.GetRarg(), scope, cteNames)
			return
		}
		jc := JoinClause{
			JoinType: mapPGJoinType(je.GetJointype(), je.GetIsNatural()),
			Right:    rightRef,
		}
		for _, u := range je.GetUsingClause() {
			if s := u.GetString_(); s != nil && s.GetSval() != "" {
				jc.UsingColumns = append(jc.UsingColumns, s.GetSval())
			}
		}
		if je.GetQuals() != nil {
			jc.OnPredicates = extractPGPredicates(je.GetQuals(), ClauseJoinOn, true)
			collectPGExprDetails(je.GetQuals(), ClauseJoinOn, scope, cteNames, false)
		}
		scope.Joins = append(scope.Joins, jc)
	default:
		if ref, ok := buildPGTableRef(node, cteNames); ok {
			scope.FromTables = append(scope.FromTables, ref)
		}
	}
}

func buildPGTableRef(node *pg_query.Node, cteNames map[string]struct{}) (TableRef, bool) {
	if node == nil {
		return TableRef{}, false
	}
	switch n := node.Node.(type) {
	case *pg_query.Node_RangeVar:
		rv := n.RangeVar
		alias := ""
		var colAliases []string
		if rv.GetAlias() != nil {
			alias = rv.GetAlias().GetAliasname()
			colAliases = extractPGStringNodes(rv.GetAlias().GetColnames())
		}
		_, isCTE := cteNames[strings.ToLower(rv.GetRelname())]
		if rv.GetSchemaname() != "" || rv.GetCatalogname() != "" {
			isCTE = false
		}
		return TableRef{
			Catalog:       rv.GetCatalogname(),
			Schema:        rv.GetSchemaname(),
			Name:          rv.GetRelname(),
			Alias:         alias,
			ColumnAliases: colAliases,
			IsCTE:         isCTE,
			RawSQL:        deparsePGNode(node),
		}, true
	case *pg_query.Node_RangeSubselect:
		rs := n.RangeSubselect
		alias := ""
		var colAliases []string
		if rs.GetAlias() != nil {
			alias = rs.GetAlias().GetAliasname()
			colAliases = extractPGStringNodes(rs.GetAlias().GetColnames())
		}
		var subScope *SelectScope
		if rs.GetSubquery() != nil && rs.GetSubquery().GetSelectStmt() != nil {
			subScope = buildPGSelectScope(rs.GetSubquery().GetSelectStmt(), cteNames)
		}
		return TableRef{
			Alias:         alias,
			ColumnAliases: colAliases,
			IsDerived:     true,
			Subquery:      subScope,
		}, true
	default:
		return TableRef{}, false
	}
}

func extractPGStringNodes(nodes []*pg_query.Node) []string {
	if len(nodes) == 0 {
		return nil
	}
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if n == nil {
			out = append(out, "")
			continue
		}
		if s := n.GetString_(); s != nil {
			out = append(out, strings.TrimSpace(s.GetSval()))
		} else {
			out = append(out, "")
		}
	}
	return out
}

func mapPGJoinType(jt pg_query.JoinType, isNatural bool) JoinType {
	if isNatural {
		return JoinNatural
	}
	switch jt {
	case pg_query.JoinType_JOIN_LEFT:
		return JoinLeft
	case pg_query.JoinType_JOIN_RIGHT:
		return JoinRight
	case pg_query.JoinType_JOIN_FULL:
		return JoinFull
	default:
		return JoinInner
	}
}

func buildPGSelectItem(rt *pg_query.ResTarget, cteNames map[string]struct{}) SelectItem {
	item := SelectItem{
		Alias:   rt.GetName(),
		ExprSQL: deparsePGNode(rt.GetVal()),
	}
	val := unwrapPGExpr(rt.GetVal())
	if val == nil {
		return item
	}
	bare := stripPGCasts(val)
	if cr := val.GetColumnRef(); cr != nil {
		ref, isStar, starQual := parsePGColumnRef(cr, ClauseSelect)
		if isStar {
			item.IsStar = true
			item.StarQualifier = starQual
		} else {
			item.DirectColumn = &ref
		}
	}
	if !item.IsStar {
		cols, _ := collectLocalPGCols(val, ClauseSelect)
		item.ReferencedColumns = cols
		item.ScalarSubqueries = collectPGSelectSubqueries(val, cteNames)
	}
	item.IsAggregateOnly = isPGAggregateOnlyExpr(val)
	item.IsCountAggregate = isPGCountAggregateExpr(val)
	if fc := val.GetFuncCall(); fc != nil && fc.GetOver() == nil {
		_, fnName := extractPGFuncName(fc.GetFuncname())
		if strings.EqualFold(fnName, "count") {
			item.IsBareCount = true
		}
	}
	if bare != nil {
		switch {
		case bare.GetFuncCall() != nil:
			_, fnName := extractPGFuncName(bare.GetFuncCall().GetFuncname())
			item.DefaultColumnName = strings.ToLower(strings.TrimSpace(fnName))
		case bare.GetCoalesceExpr() != nil:
			item.DefaultColumnName = "coalesce"
		case bare.GetCaseExpr() != nil:
			item.DefaultColumnName = "case"
		}
	}
	return item
}

func collectPGSelectSubqueries(node *pg_query.Node, cteNames map[string]struct{}) []*SelectScope {
	var scopes []*SelectScope
	var walk func(n *pg_query.Node)
	walk = func(n *pg_query.Node) {
		if n == nil {
			return
		}
		if sl := n.GetSubLink(); sl != nil {
			if sub := sl.GetSubselect(); sub != nil && sub.GetSelectStmt() != nil {
				scopes = append(scopes, buildPGSelectScope(sub.GetSelectStmt(), cteNames))
			}
			return
		}
		walkPGChildren(n.ProtoReflect(), func(child *pg_query.Node) bool {
			walk(child)
			return true
		})
	}
	walk(node)
	return scopes
}

func isPGCountAggregateExpr(node *pg_query.Node) bool {
	bare := stripPGCasts(node)
	if bare == nil {
		return false
	}
	if fc := bare.GetFuncCall(); fc != nil {
		_, fnName := extractPGFuncName(fc.GetFuncname())
		if strings.EqualFold(fnName, "count") {
			return true
		}
		if (strings.EqualFold(fnName, "coalesce") || strings.EqualFold(fnName, "nullif")) && len(fc.GetArgs()) >= 1 {
			if !isPGCountAggregateExpr(fc.GetArgs()[0]) {
				return false
			}
			for _, arg := range fc.GetArgs()[1:] {
				if pgHasColumnsOrSubqueries(arg) {
					return false
				}
			}
			return true
		}
		return false
	}
	if ce := bare.GetCoalesceExpr(); ce != nil && len(ce.GetArgs()) >= 1 {
		if !isPGCountAggregateExpr(ce.GetArgs()[0]) {
			return false
		}
		for _, arg := range ce.GetArgs()[1:] {
			if pgHasColumnsOrSubqueries(arg) {
				return false
			}
		}
		return true
	}
	return false
}

func buildPGGroupByItem(node *pg_query.Node) GroupByItem {
	unwrapped := unwrapPGExpr(node)
	item := GroupByItem{
		ExprSQL: deparsePGNode(node),
	}
	if unwrapped == nil {
		return item
	}
	if ac := unwrapped.GetAConst(); ac != nil && ac.GetIval() != nil {
		item.Position = int(ac.GetIval().GetIval())
		return item
	}
	if cr := unwrapped.GetColumnRef(); cr != nil {
		ref, isStar, _ := parsePGColumnRef(cr, ClauseGroupBy)
		if !isStar {
			item.Column = &ref
		}
	}
	return item
}

func parsePGColumnRef(cr *pg_query.ColumnRef, clause ColumnClause) (ref ColumnRef, isStar bool, starQualifier string) {
	ref.Clause = clause
	fields := cr.GetFields()
	if len(fields) == 0 {
		return ref, false, ""
	}
	var parts []string
	for _, f := range fields {
		if f.GetAStar() != nil {
			isStar = true
			continue
		}
		if s := f.GetString_(); s != nil {
			parts = append(parts, s.GetSval())
		}
	}
	if isStar {
		ref.IsStar = true
		ref.Name = "*"
		if len(parts) > 0 {
			starQualifier = parts[len(parts)-1]
			ref.Table = starQualifier
		}
		return ref, true, starQualifier
	}
	switch len(parts) {
	case 1:
		ref.Name = parts[0]
	default:
		ref.Table = parts[len(parts)-2]
		ref.Name = parts[len(parts)-1]
	}
	return ref, false, ""
}

func unwrapPGExpr(node *pg_query.Node) *pg_query.Node {
	// pg_query 不会单独生成括号节点，但可能会出现 TypeCast 等，仅做安全空值检查
	return node
}

func stripPGCasts(node *pg_query.Node) *pg_query.Node {
	cur := node
	for cur != nil {
		if tc := cur.GetTypeCast(); tc != nil {
			cur = tc.GetArg()
			continue
		}
		break
	}
	return cur
}

func isPGAggregateFuncName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "sum", "avg", "count", "min", "max", "bool_and", "bool_or", "string_agg", "array_agg", "json_agg", "jsonb_agg":
		return true
	default:
		return false
	}
}

func isPGAggregateOnlyExpr(node *pg_query.Node) bool {
	if node == nil {
		return false
	}
	hasAgg := false
	hasInvalid := false
	var walk func(n *pg_query.Node, insideAgg bool)
	walk = func(n *pg_query.Node, insideAgg bool) {
		if n == nil || hasInvalid {
			return
		}
		if sl := n.GetSubLink(); sl != nil {
			hasInvalid = true
			return
		}
		if fc := n.GetFuncCall(); fc != nil {
			if fc.GetOver() != nil {
				hasInvalid = true
				return
			}
			_, fnName := extractPGFuncName(fc.GetFuncname())
			isAgg := isPGAggregateFuncName(fnName)
			if isAgg {
				hasAgg = true
			}
			for _, arg := range fc.GetArgs() {
				walk(arg, insideAgg || isAgg)
			}
			if fc.GetAggFilter() != nil {
				walk(fc.GetAggFilter(), true)
			}
			return
		}
		if cr := n.GetColumnRef(); cr != nil {
			if !insideAgg {
				hasInvalid = true
			}
			return
		}
		walkPGChildren(n.ProtoReflect(), func(child *pg_query.Node) bool {
			walk(child, insideAgg)
			return !hasInvalid
		})
	}
	walk(node, false)
	return hasAgg && !hasInvalid
}

func collectPGExprDetails(node *pg_query.Node, clause ColumnClause, scope *SelectScope, cteNames map[string]struct{}, inBranch bool) {
	if node == nil {
		return
	}
	switch n := node.Node.(type) {
	case *pg_query.Node_ColumnRef:
		ref, _, _ := parsePGColumnRef(n.ColumnRef, clause)
		ref.InBranchCondition = inBranch
		scope.Columns = append(scope.Columns, ref)
	case *pg_query.Node_SubLink:
		sl := n.SubLink
		if sl.GetTestexpr() != nil {
			collectPGExprDetails(sl.GetTestexpr(), clause, scope, cteNames, inBranch)
		}
		if sl.GetSubselect() != nil && sl.GetSubselect().GetSelectStmt() != nil {
			scope.Subqueries = append(scope.Subqueries, buildPGSelectScope(sl.GetSubselect().GetSelectStmt(), cteNames))
		}
	case *pg_query.Node_CaseExpr:
		ce := n.CaseExpr
		if ce.GetArg() != nil {
			collectPGExprDetails(ce.GetArg(), clause, scope, cteNames, true)
		}
		for _, whenNode := range ce.GetArgs() {
			if cw := whenNode.GetCaseWhen(); cw != nil {
				collectPGExprDetails(cw.GetExpr(), clause, scope, cteNames, true)
				collectPGExprDetails(cw.GetResult(), clause, scope, cteNames, inBranch)
			}
		}
		if ce.GetDefresult() != nil {
			collectPGExprDetails(ce.GetDefresult(), clause, scope, cteNames, inBranch)
		}
	case *pg_query.Node_FuncCall:
		fc := n.FuncCall
		_, fnName := extractPGFuncName(fc.GetFuncname())
		if isPGAggregateFuncName(fnName) {
			agg := AggregateExpr{
				FuncName: strings.ToUpper(fnName),
				RawSQL:   deparsePGNode(node),
				Distinct: fc.GetAggDistinct(),
				IsStar:   fc.GetAggStar(),
				IsWindow: fc.GetOver() != nil,
			}
			for _, arg := range fc.GetArgs() {
				argCols, hasSub := collectLocalPGCols(arg, clause)
				agg.ArgColumns = append(agg.ArgColumns, argCols...)
				if hasSub {
					agg.HasOuterOrUnknownArg = true
				}
			}
			if fc.GetAggFilter() != nil {
				agg.FilterPredicates = extractPGPredicates(fc.GetAggFilter(), ClauseFilter, true)
				collectPGExprDetails(fc.GetAggFilter(), ClauseFilter, scope, cteNames, false)
			}
			scope.Aggregates = append(scope.Aggregates, agg)
		}
		for _, arg := range fc.GetArgs() {
			collectPGExprDetails(arg, clause, scope, cteNames, inBranch)
		}
		if fc.GetOver() != nil {
			for _, p := range fc.GetOver().GetPartitionClause() {
				collectPGExprDetails(p, clause, scope, cteNames, false)
			}
			for _, o := range fc.GetOver().GetOrderClause() {
				if sb := o.GetSortBy(); sb != nil {
					collectPGExprDetails(sb.GetNode(), clause, scope, cteNames, false)
				}
			}
		}
	default:
		walkPGChildren(node.ProtoReflect(), func(child *pg_query.Node) bool {
			collectPGExprDetails(child, clause, scope, cteNames, inBranch)
			return true
		})
	}
}

func walkPGChildren(msg protoreflect.Message, visit func(*pg_query.Node) bool) bool {
	if !msg.IsValid() {
		return true
	}
	cont := true
	msg.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if !cont {
			return false
		}
		switch {
		case fd.IsList() && fd.Kind() == protoreflect.MessageKind:
			list := v.List()
			for i := 0; i < list.Len(); i++ {
				childMsg := list.Get(i).Message()
				if childNode, ok := childMsg.Interface().(*pg_query.Node); ok {
					if !visit(childNode) {
						cont = false
						return false
					}
				} else if !walkPGChildren(childMsg, visit) {
					cont = false
					return false
				}
			}
		case fd.Kind() == protoreflect.MessageKind:
			childMsg := v.Message()
			if childNode, ok := childMsg.Interface().(*pg_query.Node); ok {
				if !visit(childNode) {
					cont = false
					return false
				}
			} else if !walkPGChildren(childMsg, visit) {
				cont = false
				return false
			}
		}
		return true
	})
	return cont
}

func collectLocalPGCols(node *pg_query.Node, clause ColumnClause) ([]ColumnRef, bool) {
	var cols []ColumnRef
	hasSub := false
	var walk func(n *pg_query.Node, inBranch bool)
	walk = func(n *pg_query.Node, inBranch bool) {
		if n == nil {
			return
		}
		if n.GetSubLink() != nil {
			hasSub = true
			return
		}
		if cr := n.GetColumnRef(); cr != nil {
			ref, _, _ := parsePGColumnRef(cr, clause)
			ref.InBranchCondition = inBranch
			cols = append(cols, ref)
			return
		}
		if ce := n.GetCaseExpr(); ce != nil {
			walk(ce.GetArg(), true)
			for _, w := range ce.GetArgs() {
				if cw := w.GetCaseWhen(); cw != nil {
					walk(cw.GetExpr(), true)
					walk(cw.GetResult(), inBranch)
				}
			}
			walk(ce.GetDefresult(), inBranch)
			return
		}
		walkPGChildren(n.ProtoReflect(), func(child *pg_query.Node) bool {
			walk(child, inBranch)
			return true
		})
	}
	walk(node, false)
	return cols, hasSub
}

func extractPGPredicates(node *pg_query.Node, clause ColumnClause, topLevel bool) []Predicate {
	if node == nil {
		return nil
	}
	if be := node.GetBoolExpr(); be != nil {
		switch be.GetBoolop() {
		case pg_query.BoolExprType_AND_EXPR:
			var out []Predicate
			for _, arg := range be.GetArgs() {
				out = append(out, extractPGPredicates(arg, clause, topLevel)...)
			}
			return out
		case pg_query.BoolExprType_OR_EXPR:
			var out []Predicate
			for _, arg := range be.GetArgs() {
				out = append(out, extractPGPredicates(arg, clause, false)...)
			}
			return out
		case pg_query.BoolExprType_NOT_EXPR:
			if len(be.GetArgs()) > 0 {
				inner := extractPGPredicates(be.GetArgs()[0], clause, false)
				for i := range inner {
					inner[i].Negated = true
					inner[i].TopLevelConjunct = false
				}
				return inner
			}
			return nil
		}
	}

	if ae := node.GetAExpr(); ae != nil {
		p := buildPGAExprPredicate(node, ae, clause, topLevel)
		if p != nil {
			return []Predicate{*p}
		}
		return nil
	}

	if nt := node.GetNullTest(); nt != nil {
		p := Predicate{
			Clause:           clause,
			Op:               OpIsNull,
			Negated:          nt.GetNulltesttype() == pg_query.NullTestType_IS_NOT_NULL,
			TopLevelConjunct: topLevel,
			RawSQL:           deparsePGNode(node),
			SubjectSQL:       deparsePGNode(nt.GetArg()),
		}
		cols, _ := collectLocalPGCols(nt.GetArg(), clause)
		p.SubjectColumns = cols
		if len(cols) == 1 && nt.GetArg().GetColumnRef() != nil {
			c := cols[0]
			p.LeftColumn = &c
		}
		return []Predicate{p}
	}

	if sl := node.GetSubLink(); sl != nil && sl.GetSubLinkType() == pg_query.SubLinkType_ANY_SUBLINK {
		if sl.GetTestexpr() != nil {
			p := Predicate{
				Clause:           clause,
				Op:               OpIn,
				TopLevelConjunct: topLevel,
				RawSQL:           deparsePGNode(node),
				SubjectSQL:       deparsePGNode(sl.GetTestexpr()),
				RightHasSubquery: true,
			}
			cols, _ := collectLocalPGCols(sl.GetTestexpr(), clause)
			p.SubjectColumns = cols
			return []Predicate{p}
		}
	}

	return nil
}

func buildPGAExprPredicate(raw *pg_query.Node, ae *pg_query.A_Expr, clause ColumnClause, topLevel bool) *Predicate {
	p := &Predicate{
		Clause:           clause,
		TopLevelConjunct: topLevel,
		RawSQL:           deparsePGNode(raw),
	}

	opStr := ""
	for _, n := range ae.GetName() {
		if s := n.GetString_(); s != nil {
			opStr = s.GetSval()
		}
	}

	switch ae.GetKind() {
	case pg_query.A_Expr_Kind_AEXPR_IN:
		p.Op = OpIn
		if opStr == "<>" {
			p.Negated = true
		}
	case pg_query.A_Expr_Kind_AEXPR_LIKE:
		p.Op = OpLike
		if opStr == "!~~" {
			p.Negated = true
		}
	case pg_query.A_Expr_Kind_AEXPR_ILIKE:
		p.Op = OpILike
		if opStr == "!~~*" {
			p.Negated = true
		}
	case pg_query.A_Expr_Kind_AEXPR_BETWEEN:
		p.Op = OpBetween
	case pg_query.A_Expr_Kind_AEXPR_NOT_BETWEEN:
		p.Op = OpBetween
		p.Negated = true
	default:
		switch opStr {
		case "=":
			p.Op = OpEq
		case "<>", "!=":
			p.Op = OpNeq
		case ">":
			p.Op = OpGt
		case ">=":
			p.Op = OpGte
		case "<":
			p.Op = OpLt
		case "<=":
			p.Op = OpLte
		default:
			p.Op = OpOther
		}
	}

	lexpr := ae.GetLexpr()
	rexpr := ae.GetRexpr()
	if lexpr == nil || rexpr == nil {
		return p
	}

	// IN / BETWEEN 统一由左值作 subject，右值为列表
	if p.Op == OpIn || p.Op == OpBetween {
		populatePGSubject(p, lexpr, clause)
		if list := rexpr.GetList(); list != nil {
			for _, item := range list.GetItems() {
				p.Literals = append(p.Literals, extractPGLiteral(item))
			}
		} else {
			p.Literals = append(p.Literals, extractPGLiteral(rexpr))
		}
		return p
	}

	leftBare := stripPGCasts(lexpr)
	rightBare := stripPGCasts(rexpr)
	if leftBare.GetColumnRef() != nil && rightBare.GetColumnRef() != nil {
		lc, _, _ := parsePGColumnRef(leftBare.GetColumnRef(), clause)
		rc, _, _ := parsePGColumnRef(rightBare.GetColumnRef(), clause)
		p.LeftColumn = &lc
		p.RightColumn = &rc
		p.SubjectSQL = deparsePGNode(lexpr)
		p.SubjectColumns = []ColumnRef{lc}
		return p
	}

	leftHasCols := pgHasColumnsOrSubqueries(lexpr)
	rightHasCols := pgHasColumnsOrSubqueries(rexpr)
	if !leftHasCols && rightHasCols {
		// 字面量在左侧（例如 'OPEN' = status），翻转方向和范围操作符
		p.Op = flipComparisonOp(p.Op)
		populatePGSubject(p, rexpr, clause)
		p.Literals = []LiteralValue{extractPGLiteral(lexpr)}
		return p
	}

	populatePGSubject(p, lexpr, clause)
	if sl := rightBare.GetSubLink(); sl != nil {
		p.RightHasSubquery = true
		if sl.GetSubselect() != nil && sl.GetSubselect().GetSelectStmt() != nil {
			p.RightScalarSubquery = extractPGScalarSubqueryRef(sl.GetSubselect().GetSelectStmt())
		}
	} else if !rightHasCols {
		p.Literals = []LiteralValue{extractPGLiteral(rexpr)}
	}
	return p
}

func populatePGSubject(p *Predicate, expr *pg_query.Node, clause ColumnClause) {
	p.SubjectSQL = deparsePGNode(expr)
	cols, hasSub := collectLocalPGCols(expr, clause)
	p.SubjectColumns = cols
	p.SubjectHasSubquery = hasSub
	if len(cols) == 1 && stripPGCasts(expr).GetColumnRef() != nil {
		c := cols[0]
		p.LeftColumn = &c
	}
	p.SubjectHasAggregate, p.SubjectHasWindow = detectPGSubjectAggOrWindow(expr)
}

func detectPGSubjectAggOrWindow(node *pg_query.Node) (hasAgg, hasWindow bool) {
	if node == nil {
		return false, false
	}
	var walk func(n *pg_query.Node)
	walk = func(n *pg_query.Node) {
		if n == nil {
			return
		}
		if fc := n.GetFuncCall(); fc != nil {
			if fc.GetOver() != nil {
				hasWindow = true
			}
			_, fnName := extractPGFuncName(fc.GetFuncname())
			if isPGAggregateFuncName(fnName) && fc.GetOver() == nil {
				hasAgg = true
			}
		}
		walkPGChildren(n.ProtoReflect(), func(child *pg_query.Node) bool {
			walk(child)
			return true
		})
	}
	walk(node)
	return hasAgg, hasWindow
}

func pgHasColumnsOrSubqueries(node *pg_query.Node) bool {
	if node == nil {
		return false
	}
	found := false
	var walk func(n *pg_query.Node)
	walk = func(n *pg_query.Node) {
		if n == nil || found {
			return
		}
		if n.GetColumnRef() != nil || n.GetSubLink() != nil {
			found = true
			return
		}
		walkPGChildren(n.ProtoReflect(), func(child *pg_query.Node) bool {
			walk(child)
			return !found
		})
	}
	walk(node)
	return found
}

func extractPGLiteral(node *pg_query.Node) LiteralValue {
	if node == nil {
		return LiteralValue{Kind: LiteralUnknown}
	}
	bare := stripPGCasts(node)
	if ac := bare.GetAConst(); ac != nil {
		if ac.GetIsnull() {
			return LiteralValue{Kind: LiteralNull, Value: "NULL", RawSQL: deparsePGNode(node)}
		}
		if s := ac.GetSval(); s != nil {
			return LiteralValue{Kind: LiteralString, Value: s.GetSval(), RawSQL: deparsePGNode(node)}
		}
		if iv := ac.GetIval(); iv != nil {
			return LiteralValue{Kind: LiteralNumber, Value: fmt.Sprintf("%d", iv.GetIval()), RawSQL: deparsePGNode(node)}
		}
		if fv := ac.GetFval(); fv != nil {
			return LiteralValue{Kind: LiteralNumber, Value: fv.GetFval(), RawSQL: deparsePGNode(node)}
		}
		if bv := ac.GetBoolval(); bv != nil {
			return LiteralValue{Kind: LiteralBool, Value: fmt.Sprintf("%t", bv.GetBoolval()), RawSQL: deparsePGNode(node)}
		}
	}
	return LiteralValue{Kind: LiteralExpr, RawSQL: deparsePGNode(node)}
}

func extractPGScalarSubqueryRef(sel *pg_query.SelectStmt) *ScalarSubqueryRef {
	scope := buildPGSelectScope(sel, nil)
	if scope == nil {
		return nil
	}
	ref := &ScalarSubqueryRef{}
	innerSet := make(map[string]struct{})
	for _, cte := range scope.CTEs {
		if name := strings.ToLower(strings.TrimSpace(cte.Name)); name != "" {
			innerSet[name] = struct{}{}
			ref.InnerSources = append(ref.InnerSources, name)
		}
	}
	for _, src := range scope.AllSources() {
		if name := strings.ToLower(strings.TrimSpace(src.EffectiveName())); name != "" {
			if _, ok := innerSet[name]; !ok {
				innerSet[name] = struct{}{}
				ref.InnerSources = append(ref.InnerSources, name)
			}
		}
	}
	for _, col := range scope.Columns {
		if col.Table != "" {
			if _, isInner := innerSet[strings.ToLower(col.Table)]; !isInner {
				ref.CorrelatedColumns = append(ref.CorrelatedColumns, col)
			}
		}
	}
	return ref
}

func flipComparisonOp(op PredicateOp) PredicateOp {
	switch op {
	case OpGt:
		return OpLt
	case OpGte:
		return OpLte
	case OpLt:
		return OpGt
	case OpLte:
		return OpGte
	default:
		return op
	}
}

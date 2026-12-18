package sqlguard

import (
	"fmt"
	"strings"

	"github.com/pingcap/tidb/pkg/parser"
	"github.com/pingcap/tidb/pkg/parser/ast"
	"github.com/pingcap/tidb/pkg/parser/format"
	"github.com/pingcap/tidb/pkg/parser/opcode"
	_ "github.com/pingcap/tidb/pkg/parser/test_driver"
)

// MySQLParser 使用 tidb/pkg/parser 解析 MySQL SQL 并产出统一 Query IR。
type MySQLParser struct{}

// NewMySQLParser 创建 MySQL 解析器实例。
func NewMySQLParser() *MySQLParser {
	return &MySQLParser{}
}

// Dialect 返回解析器对应的数据库方言。
func (p *MySQLParser) Dialect() Dialect {
	return DialectMySQL
}

// Parse 解析 MySQL SQL 字符串并返回统一 Query IR。
func (p *MySQLParser) Parse(sql string) (*ParsedQuery, error) {
	if strings.TrimSpace(sql) == "" {
		return nil, ErrEmptySQL
	}

	// 每次调用独立构造 Parser 实例，避免并发调用共享内部状态。
	tp := parser.New()
	stmts, _, err := tp.ParseSQL(sql)
	if err != nil {
		return nil, err
	}

	query := &ParsedQuery{
		Dialect:        DialectMySQL,
		RawSQL:         sql,
		NormalizedSQL:  NormalizeSQL(sql),
		StatementCount: len(stmts),
	}

	if len(stmts) == 0 {
		return query, nil
	}

	visitor := &mysqlSecurityVisitor{query: query}
	for _, stmt := range stmts {
		if stmt != nil {
			stmt.Accept(visitor)
		}
	}

	first := stmts[0]
	query.RootKind, query.RootTypeName = classifyMySQLRoot(first)
	switch s := first.(type) {
	case *ast.SelectStmt:
		query.RootScope = buildMySQLSelectScope(s, nil)
	case *ast.SetOprStmt:
		query.RootScope = buildMySQLSetOprScope(s, nil)
	}

	return query, nil
}

func classifyMySQLRoot(stmt ast.StmtNode) (StatementKind, string) {
	if stmt == nil {
		return StatementUnknown, "UNKNOWN"
	}
	switch s := stmt.(type) {
	case *ast.SelectStmt:
		return StatementSelect, "SELECT"
	case *ast.SetOprStmt:
		return StatementSetOp, "SET_OP"
	case *ast.InsertStmt:
		if s.IsReplace {
			return StatementInsert, "REPLACE"
		}
		return StatementInsert, "INSERT"
	case *ast.UpdateStmt:
		return StatementUpdate, "UPDATE"
	case *ast.DeleteStmt:
		return StatementDelete, "DELETE"
	case ast.DDLNode:
		return StatementDDL, mysqlNodeTypeName(stmt)
	case *ast.ShowStmt,
		*ast.ExplainStmt,
		*ast.ExplainForStmt,
		*ast.SetStmt,
		*ast.SetConfigStmt,
		*ast.BeginStmt,
		*ast.CommitStmt,
		*ast.RollbackStmt,
		*ast.PrepareStmt,
		*ast.ExecuteStmt,
		*ast.DeallocateStmt,
		*ast.LockTablesStmt,
		*ast.UnlockTablesStmt,
		*ast.CallStmt,
		*ast.DoStmt,
		*ast.UseStmt,
		*ast.LoadDataStmt,
		*ast.AnalyzeTableStmt:
		return StatementUtility, mysqlNodeTypeName(stmt)
	default:
		return StatementOther, mysqlNodeTypeName(stmt)
	}
}

func mysqlNodeTypeName(node ast.Node) string {
	if node == nil {
		return "UNKNOWN"
	}
	name := fmt.Sprintf("%T", node)
	name = strings.TrimPrefix(name, "*ast.")
	return strings.ToUpper(name)
}

// mysqlSecurityVisitor 遍历整棵 MySQL AST，收集写语句、锁子句、导出子句及所有函数调用。
type mysqlSecurityVisitor struct {
	query *ParsedQuery
}

func (v *mysqlSecurityVisitor) Enter(in ast.Node) (ast.Node, bool) {
	switch n := in.(type) {
	case *ast.InsertStmt:
		detail := "INSERT"
		if n.IsReplace {
			detail = "REPLACE"
		}
		v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteInsert, Detail: detail})
	case *ast.UpdateStmt:
		v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteUpdate, Detail: "UPDATE"})
	case *ast.DeleteStmt:
		v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteDelete, Detail: "DELETE"})
	case *ast.NonTransactionalDMLStmt:
		v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteCommand, Detail: "NON_TRANSACTIONAL_DML"})
	case *ast.LoadDataStmt:
		v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteCopy, Detail: "LOAD DATA"})
	case *ast.TruncateTableStmt:
		v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteTruncate, Detail: "TRUNCATE"})
	case *ast.DropTableStmt, *ast.DropDatabaseStmt, *ast.DropIndexStmt, *ast.DropSequenceStmt:
		v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteDrop, Detail: "DROP"})
	case *ast.AlterTableStmt, *ast.AlterDatabaseStmt, *ast.AlterSequenceStmt, *ast.RenameTableStmt:
		v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteAlter, Detail: "ALTER"})
	case ast.DDLNode:
		v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteCreate, Detail: "DDL"})
	case *ast.CallStmt:
		v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteCall, Detail: "CALL"})
	case *ast.LockTablesStmt, *ast.UnlockTablesStmt:
		v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: LockOther, Detail: "LOCK TABLES"})
	case *ast.SetStmt,
		*ast.SetConfigStmt,
		*ast.BeginStmt,
		*ast.CommitStmt,
		*ast.RollbackStmt,
		*ast.PrepareStmt,
		*ast.ExecuteStmt,
		*ast.DeallocateStmt,
		*ast.GrantStmt,
		*ast.GrantRoleStmt,
		*ast.GrantProxyStmt,
		*ast.RevokeStmt,
		*ast.RevokeRoleStmt,
		*ast.CreateUserStmt,
		*ast.AlterUserStmt,
		*ast.DropUserStmt,
		*ast.FlushStmt,
		*ast.KillStmt,
		*ast.DoStmt,
		*ast.AdminStmt,
		*ast.ImportIntoStmt:
		v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteCommand, Detail: mysqlNodeTypeName(n)})
	case *ast.SelectStmt:
		if n.LockInfo != nil && n.LockInfo.LockType != ast.SelectLockNone {
			switch n.LockInfo.LockType {
			case ast.SelectLockForShare, ast.SelectLockForShareNoWait, ast.SelectLockForShareSkipLocked:
				v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: LockForShare, Detail: "FOR SHARE"})
			default:
				v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: LockForUpdate, Detail: "FOR UPDATE"})
			}
		}
		if n.SelectIntoOpt != nil {
			switch n.SelectIntoOpt.Tp {
			case ast.SelectIntoOutfile:
				v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteIntoOutfile, Detail: "INTO OUTFILE"})
			case ast.SelectIntoDumpfile:
				v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteIntoDumpfile, Detail: "INTO DUMPFILE"})
			default:
				v.query.WriteOrLockNodes = append(v.query.WriteOrLockNodes, WriteOrLockNode{Kind: WriteSelectInto, Detail: "SELECT INTO"})
			}
		}
	case *ast.FuncCallExpr:
		v.query.FuncCalls = append(v.query.FuncCalls, FuncCall{
			Schema: n.Schema.O,
			Name:   n.FnName.O,
			RawSQL: restoreMySQLNode(n),
		})
	case *ast.AggregateFuncExpr:
		v.query.FuncCalls = append(v.query.FuncCalls, FuncCall{
			Name:   n.F,
			RawSQL: restoreMySQLNode(n),
		})
	case *ast.WindowFuncExpr:
		v.query.FuncCalls = append(v.query.FuncCalls, FuncCall{
			Name:   n.Name,
			RawSQL: restoreMySQLNode(n),
		})
	}
	return in, false
}

func (v *mysqlSecurityVisitor) Leave(in ast.Node) (ast.Node, bool) {
	return in, true
}

func restoreMySQLNode(n ast.Node) string {
	if n == nil {
		return ""
	}
	var sb strings.Builder
	ctx := format.NewRestoreCtx(format.DefaultRestoreFlags, &sb)
	if err := n.Restore(ctx); err != nil {
		return ""
	}
	return strings.TrimSpace(sb.String())
}

func buildMySQLSetOprScope(stmt *ast.SetOprStmt, outerCTEs map[string]struct{}) *SelectScope {
	if stmt == nil {
		return nil
	}
	scope := &SelectScope{
		IsSetOp:  true,
		SetOp:    "SET_OP",
		HasLimit: stmt.Limit != nil,
	}

	inScopeCTEs := copyCTEMap(outerCTEs)
	extractMySQLWithClause(stmt.With, scope, inScopeCTEs)
	if stmt.SelectList != nil {
		extractMySQLWithClause(stmt.SelectList.With, scope, inScopeCTEs)
		if stmt.SelectList.Limit != nil {
			scope.HasLimit = true
		}
		if stmt.SelectList.AfterSetOperator != nil {
			scope.SetOp = mysqlSetOprName(*stmt.SelectList.AfterSetOperator)
		}
		for _, item := range stmt.SelectList.Selects {
			switch b := item.(type) {
			case *ast.SelectStmt:
				if b.AfterSetOperator != nil && scope.SetOp == "SET_OP" {
					scope.SetOp = mysqlSetOprName(*b.AfterSetOperator)
				}
				scope.SetOpBranches = append(scope.SetOpBranches, buildMySQLSelectScope(b, inScopeCTEs))
			case *ast.SetOprStmt:
				scope.SetOpBranches = append(scope.SetOpBranches, buildMySQLSetOprScope(b, inScopeCTEs))
			case *ast.SetOprSelectList:
				scope.SetOpBranches = append(scope.SetOpBranches, buildMySQLSetOprListScope(b, inScopeCTEs))
			}
		}
	}
	return scope
}

func buildMySQLSetOprListScope(list *ast.SetOprSelectList, outerCTEs map[string]struct{}) *SelectScope {
	if list == nil {
		return nil
	}
	scope := &SelectScope{
		IsSetOp:  true,
		SetOp:    "SET_OP",
		HasLimit: list.Limit != nil,
	}
	if list.AfterSetOperator != nil {
		scope.SetOp = mysqlSetOprName(*list.AfterSetOperator)
	}
	inScopeCTEs := copyCTEMap(outerCTEs)
	extractMySQLWithClause(list.With, scope, inScopeCTEs)
	for _, item := range list.Selects {
		switch b := item.(type) {
		case *ast.SelectStmt:
			scope.SetOpBranches = append(scope.SetOpBranches, buildMySQLSelectScope(b, inScopeCTEs))
		case *ast.SetOprStmt:
			scope.SetOpBranches = append(scope.SetOpBranches, buildMySQLSetOprScope(b, inScopeCTEs))
		case *ast.SetOprSelectList:
			scope.SetOpBranches = append(scope.SetOpBranches, buildMySQLSetOprListScope(b, inScopeCTEs))
		}
	}
	return scope
}

func mysqlSetOprName(tp ast.SetOprType) string {
	switch tp {
	case ast.Union:
		return "UNION"
	case ast.UnionAll:
		return "UNION ALL"
	case ast.Except:
		return "EXCEPT"
	case ast.ExceptAll:
		return "EXCEPT ALL"
	case ast.Intersect:
		return "INTERSECT"
	case ast.IntersectAll:
		return "INTERSECT ALL"
	default:
		return "SET_OP"
	}
}

func copyCTEMap(src map[string]struct{}) map[string]struct{} {
	out := make(map[string]struct{}, len(src))
	for k := range src {
		out[k] = struct{}{}
	}
	return out
}

func extractMySQLWithClause(wc *ast.WithClause, scope *SelectScope, cteNames map[string]struct{}) {
	if wc == nil {
		return
	}
	for _, cte := range wc.CTEs {
		if cte == nil {
			continue
		}
		name := strings.TrimSpace(cte.Name.O)
		if name != "" {
			cteNames[strings.ToLower(name)] = struct{}{}
		}
		var cteScope *SelectScope
		if cte.Query != nil {
			switch q := cte.Query.Query.(type) {
			case *ast.SelectStmt:
				cteScope = buildMySQLSelectScope(q, cteNames)
			case *ast.SetOprStmt:
				cteScope = buildMySQLSetOprScope(q, cteNames)
			}
		}
		var colAliases []string
		if len(cte.ColNameList) > 0 {
			colAliases = make([]string, 0, len(cte.ColNameList))
			for _, col := range cte.ColNameList {
				colAliases = append(colAliases, strings.TrimSpace(col.O))
			}
		}
		scope.CTEs = append(scope.CTEs, CTEDef{
			Name:          name,
			ColumnAliases: colAliases,
			Recursive:     wc.IsRecursive || cte.IsRecursive,
			Scope:         cteScope,
		})
	}
}

func buildMySQLSelectScope(stmt *ast.SelectStmt, outerCTEs map[string]struct{}) *SelectScope {
	if stmt == nil {
		return nil
	}
	scope := &SelectScope{
		HasWhere:  stmt.Where != nil,
		HasHaving: stmt.Having != nil && stmt.Having.Expr != nil,
		HasLimit:  stmt.Limit != nil,
	}

	inScopeCTEs := copyCTEMap(outerCTEs)
	extractMySQLWithClause(stmt.With, scope, inScopeCTEs)

	if stmt.From != nil && stmt.From.TableRefs != nil {
		extractMySQLJoinNode(stmt.From.TableRefs, scope, inScopeCTEs)
	}

	if stmt.Fields != nil {
		for _, field := range stmt.Fields.Fields {
			if field == nil || field.Auxiliary {
				continue
			}
			item := buildMySQLSelectItem(field, inScopeCTEs)
			scope.SelectItems = append(scope.SelectItems, item)
			if field.WildCard != nil {
				scope.Columns = append(scope.Columns, ColumnRef{
					Table:  field.WildCard.Table.O,
					Name:   "*",
					IsStar: true,
					Clause: ClauseSelect,
				})
			} else if field.Expr != nil {
				collectMySQLExprDetails(field.Expr, ClauseSelect, scope, inScopeCTEs, false)
			}
		}
	}

	if stmt.Where != nil {
		scope.WherePredicates = extractMySQLPredicates(stmt.Where, ClauseWhere, true)
		collectMySQLExprDetails(stmt.Where, ClauseWhere, scope, inScopeCTEs, false)
	}

	if stmt.GroupBy != nil {
		for _, by := range stmt.GroupBy.Items {
			if by == nil {
				continue
			}
			scope.GroupBy = append(scope.GroupBy, buildMySQLGroupByItem(by))
			collectMySQLExprDetails(by.Expr, ClauseGroupBy, scope, inScopeCTEs, false)
		}
	}

	if stmt.Having != nil && stmt.Having.Expr != nil {
		scope.HavingPredicates = extractMySQLPredicates(stmt.Having.Expr, ClauseHaving, true)
		collectMySQLExprDetails(stmt.Having.Expr, ClauseHaving, scope, inScopeCTEs, false)
	}

	if stmt.OrderBy != nil {
		for _, by := range stmt.OrderBy.Items {
			if by != nil {
				collectMySQLExprDetails(by.Expr, ClauseOrderBy, scope, inScopeCTEs, false)
			}
		}
	}

	return scope
}

func extractMySQLJoinNode(node ast.ResultSetNode, scope *SelectScope, cteNames map[string]struct{}) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case *ast.Join:
		if n.Right == nil {
			extractMySQLJoinNode(n.Left, scope, cteNames)
			return
		}
		extractMySQLJoinNode(n.Left, scope, cteNames)
		rightRef, ok := buildMySQLTableRef(n.Right, cteNames)
		if !ok {
			extractMySQLJoinNode(n.Right, scope, cteNames)
			return
		}
		jc := JoinClause{
			JoinType: mapMySQLJoinType(n),
			Right:    rightRef,
		}
		for _, u := range n.Using {
			if u != nil && u.Name.O != "" {
				jc.UsingColumns = append(jc.UsingColumns, u.Name.O)
			}
		}
		if n.On != nil && n.On.Expr != nil {
			jc.OnPredicates = extractMySQLPredicates(n.On.Expr, ClauseJoinOn, true)
			collectMySQLExprDetails(n.On.Expr, ClauseJoinOn, scope, cteNames, false)
		}
		scope.Joins = append(scope.Joins, jc)
	case *ast.TableSource:
		if ref, ok := buildMySQLTableRef(n, cteNames); ok {
			scope.FromTables = append(scope.FromTables, ref)
		} else if j, isJoin := n.Source.(*ast.Join); isJoin {
			extractMySQLJoinNode(j, scope, cteNames)
		}
	}
}

func buildMySQLTableRef(node ast.ResultSetNode, cteNames map[string]struct{}) (TableRef, bool) {
	ts, ok := node.(*ast.TableSource)
	if !ok || ts == nil {
		return TableRef{}, false
	}
	alias := ts.AsName.O
	switch src := ts.Source.(type) {
	case *ast.TableName:
		name := src.Name.O
		schema := src.Schema.O
		_, isCTE := cteNames[strings.ToLower(name)]
		if schema != "" {
			isCTE = false
		}
		return TableRef{
			Schema: schema,
			Name:   name,
			Alias:  alias,
			IsCTE:  isCTE,
			RawSQL: restoreMySQLNode(ts),
		}, true
	case *ast.SelectStmt:
		return TableRef{
			Alias:     alias,
			IsDerived: true,
			Subquery:  buildMySQLSelectScope(src, cteNames),
		}, true
	case *ast.SetOprStmt:
		return TableRef{
			Alias:     alias,
			IsDerived: true,
			Subquery:  buildMySQLSetOprScope(src, cteNames),
		}, true
	default:
		return TableRef{}, false
	}
}

func mapMySQLJoinType(j *ast.Join) JoinType {
	if j.NaturalJoin {
		return JoinNatural
	}
	switch j.Tp {
	case ast.LeftJoin:
		return JoinLeft
	case ast.RightJoin:
		return JoinRight
	default:
		if j.On != nil || len(j.Using) > 0 {
			return JoinInner
		}
		return JoinCross
	}
}

func buildMySQLSelectItem(field *ast.SelectField, cteNames map[string]struct{}) SelectItem {
	if field.WildCard != nil {
		return SelectItem{
			IsStar:        true,
			StarQualifier: field.WildCard.Table.O,
			ExprSQL:       restoreMySQLNode(field),
		}
	}
	item := SelectItem{
		Alias:   field.AsName.O,
		ExprSQL: restoreMySQLNode(field.Expr),
	}
	item.DefaultColumnName = item.ExprSQL
	bare := unparenMySQLExpr(field.Expr)
	if col, ok := bare.(*ast.ColumnNameExpr); ok && col.Name != nil {
		ref := mysqlColumnRef(col.Name, ClauseSelect)
		item.DirectColumn = &ref
	}
	cols, _ := collectLocalMySQLCols(field.Expr, ClauseSelect)
	item.ReferencedColumns = cols
	item.ScalarSubqueries = collectMySQLSelectSubqueries(field.Expr, cteNames)
	item.IsAggregateOnly = isMySQLAggregateOnlyExpr(bare)
	item.IsCountAggregate = isMySQLCountAggregateExpr(bare)
	if agg, ok := bare.(*ast.AggregateFuncExpr); ok && strings.EqualFold(agg.F, "count") {
		item.IsBareCount = true
	}
	return item
}

func collectMySQLSelectSubqueries(expr ast.ExprNode, cteNames map[string]struct{}) []*SelectScope {
	if expr == nil {
		return nil
	}
	v := &mysqlSelectSubqueryCollector{cteNames: cteNames}
	expr.Accept(v)
	return v.scopes
}

type mysqlSelectSubqueryCollector struct {
	cteNames map[string]struct{}
	scopes   []*SelectScope
}

func (v *mysqlSelectSubqueryCollector) Enter(in ast.Node) (ast.Node, bool) {
	if sq, ok := in.(*ast.SubqueryExpr); ok && sq.Query != nil {
		switch q := sq.Query.(type) {
		case *ast.SelectStmt:
			v.scopes = append(v.scopes, buildMySQLSelectScope(q, v.cteNames))
		case *ast.SetOprStmt:
			v.scopes = append(v.scopes, buildMySQLSetOprScope(q, v.cteNames))
		}
		return in, true
	}
	return in, false
}

func (v *mysqlSelectSubqueryCollector) Leave(in ast.Node) (ast.Node, bool) {
	return in, true
}

func isMySQLCountAggregateExpr(expr ast.ExprNode) bool {
	bare := unparenMySQLExpr(expr)
	if bare == nil {
		return false
	}
	switch n := bare.(type) {
	case *ast.AggregateFuncExpr:
		return strings.EqualFold(n.F, "count")
	case *ast.WindowFuncExpr:
		return strings.EqualFold(n.Name, "count")
	case *ast.FuncCastExpr:
		return isMySQLCountAggregateExpr(n.Expr)
	case *ast.FuncCallExpr:
		fn := strings.ToLower(strings.TrimSpace(n.FnName.O))
		if (fn == "coalesce" || fn == "ifnull" || fn == "nullif") && len(n.Args) >= 1 {
			if !isMySQLCountAggregateExpr(n.Args[0]) {
				return false
			}
			for _, arg := range n.Args[1:] {
				if mysqlHasColsOrSubquery(arg) {
					return false
				}
			}
			return true
		}
	}
	return false
}

func buildMySQLGroupByItem(by *ast.ByItem) GroupByItem {
	item := GroupByItem{
		ExprSQL: restoreMySQLNode(by.Expr),
	}
	bare := unparenMySQLExpr(by.Expr)
	if pos, ok := bare.(*ast.PositionExpr); ok && pos.N > 0 {
		item.Position = pos.N
		return item
	}
	if val, ok := bare.(ast.ValueExpr); ok {
		switch n := val.GetValue().(type) {
		case int64:
			item.Position = int(n)
			return item
		case uint64:
			item.Position = int(n)
			return item
		}
	}
	if col, ok := bare.(*ast.ColumnNameExpr); ok && col.Name != nil {
		ref := mysqlColumnRef(col.Name, ClauseGroupBy)
		item.Column = &ref
	}
	return item
}

func mysqlColumnRef(cn *ast.ColumnName, clause ColumnClause) ColumnRef {
	if cn == nil {
		return ColumnRef{Clause: clause}
	}
	return ColumnRef{
		Table:  cn.Table.O,
		Name:   cn.Name.O,
		Clause: clause,
	}
}

func unparenMySQLExpr(expr ast.ExprNode) ast.ExprNode {
	for expr != nil {
		p, ok := expr.(*ast.ParenthesesExpr)
		if !ok {
			return expr
		}
		expr = p.Expr
	}
	return expr
}

func isMySQLAggregateOnlyExpr(expr ast.ExprNode) bool {
	if expr == nil {
		return false
	}
	v := &mysqlAggOnlyVisitor{}
	expr.Accept(v)
	return v.hasAgg && !v.invalid
}

type mysqlAggOnlyVisitor struct {
	hasAgg   bool
	invalid  bool
	aggDepth int
}

func (v *mysqlAggOnlyVisitor) Enter(in ast.Node) (ast.Node, bool) {
	if v.invalid {
		return in, true
	}
	switch n := in.(type) {
	case *ast.WindowFuncExpr, *ast.SubqueryExpr, *ast.ExistsSubqueryExpr:
		v.invalid = true
		return in, true
	case *ast.AggregateFuncExpr:
		v.hasAgg = true
		v.aggDepth++
	case *ast.ColumnNameExpr:
		_ = n
		if v.aggDepth == 0 {
			v.invalid = true
		}
	}
	return in, false
}

func (v *mysqlAggOnlyVisitor) Leave(in ast.Node) (ast.Node, bool) {
	if _, ok := in.(*ast.AggregateFuncExpr); ok && v.aggDepth > 0 {
		v.aggDepth--
	}
	return in, true
}

func collectMySQLExprDetails(expr ast.ExprNode, clause ColumnClause, scope *SelectScope, cteNames map[string]struct{}, inBranch bool) {
	if expr == nil {
		return
	}
	v := &mysqlExprCollector{
		clause:   clause,
		scope:    scope,
		cteNames: cteNames,
		inBranch: inBranch,
	}
	expr.Accept(v)
}

type mysqlExprCollector struct {
	clause   ColumnClause
	scope    *SelectScope
	cteNames map[string]struct{}
	inBranch bool
}

func (c *mysqlExprCollector) Enter(in ast.Node) (ast.Node, bool) {
	switch n := in.(type) {
	case *ast.ColumnNameExpr:
		if n.Name != nil {
			ref := mysqlColumnRef(n.Name, c.clause)
			ref.InBranchCondition = c.inBranch
			c.scope.Columns = append(c.scope.Columns, ref)
		}
		return in, true
	case *ast.SubqueryExpr:
		switch q := n.Query.(type) {
		case *ast.SelectStmt:
			c.scope.Subqueries = append(c.scope.Subqueries, buildMySQLSelectScope(q, c.cteNames))
		case *ast.SetOprStmt:
			c.scope.Subqueries = append(c.scope.Subqueries, buildMySQLSetOprScope(q, c.cteNames))
		}
		return in, true
	case *ast.AggregateFuncExpr:
		agg := AggregateExpr{
			FuncName: strings.ToUpper(n.F),
			RawSQL:   restoreMySQLNode(n),
			Distinct: n.Distinct,
			IsStar:   strings.EqualFold(n.F, "count") && isMySQLCountStar(n),
		}
		for _, arg := range n.Args {
			cols, hasSub := collectLocalMySQLCols(arg, c.clause)
			agg.ArgColumns = append(agg.ArgColumns, cols...)
			if hasSub {
				agg.HasOuterOrUnknownArg = true
			}
		}
		c.scope.Aggregates = append(c.scope.Aggregates, agg)
		return in, false
	case *ast.WindowFuncExpr:
		agg := AggregateExpr{
			FuncName: strings.ToUpper(n.Name),
			RawSQL:   restoreMySQLNode(n),
			Distinct: n.Distinct,
			IsWindow: true,
		}
		for _, arg := range n.Args {
			cols, hasSub := collectLocalMySQLCols(arg, c.clause)
			agg.ArgColumns = append(agg.ArgColumns, cols...)
			if hasSub {
				agg.HasOuterOrUnknownArg = true
			}
		}
		c.scope.Aggregates = append(c.scope.Aggregates, agg)
		return in, false
	case *ast.CaseExpr:
		if n.Value != nil {
			collectMySQLExprDetails(n.Value, c.clause, c.scope, c.cteNames, true)
		}
		for _, wc := range n.WhenClauses {
			if wc != nil {
				collectMySQLExprDetails(wc.Expr, c.clause, c.scope, c.cteNames, true)
				collectMySQLExprDetails(wc.Result, c.clause, c.scope, c.cteNames, c.inBranch)
			}
		}
		if n.ElseClause != nil {
			collectMySQLExprDetails(n.ElseClause, c.clause, c.scope, c.cteNames, c.inBranch)
		}
		return in, true
	case *ast.FuncCallExpr:
		if strings.EqualFold(n.FnName.O, "if") && len(n.Args) >= 2 {
			collectMySQLExprDetails(n.Args[0], c.clause, c.scope, c.cteNames, true)
			for _, arg := range n.Args[1:] {
				collectMySQLExprDetails(arg, c.clause, c.scope, c.cteNames, c.inBranch)
			}
			return in, true
		}
	}
	return in, false
}

func (c *mysqlExprCollector) Leave(in ast.Node) (ast.Node, bool) {
	return in, true
}

func isMySQLCountStar(agg *ast.AggregateFuncExpr) bool {
	if agg == nil {
		return false
	}
	if len(agg.Args) == 0 {
		return true
	}
	raw := strings.ToUpper(strings.ReplaceAll(restoreMySQLNode(agg), " ", ""))
	return strings.HasPrefix(raw, "COUNT(*)")
}

func collectLocalMySQLCols(expr ast.ExprNode, clause ColumnClause) ([]ColumnRef, bool) {
	if expr == nil {
		return nil, false
	}
	v := &mysqlLocalColVisitor{clause: clause}
	expr.Accept(v)
	return v.cols, v.hasSub
}

type mysqlLocalColVisitor struct {
	clause   ColumnClause
	cols     []ColumnRef
	hasSub   bool
	inBranch bool
}

func (v *mysqlLocalColVisitor) Enter(in ast.Node) (ast.Node, bool) {
	switch n := in.(type) {
	case *ast.SubqueryExpr, *ast.ExistsSubqueryExpr:
		v.hasSub = true
		return in, true
	case *ast.ColumnNameExpr:
		if n.Name != nil {
			ref := mysqlColumnRef(n.Name, v.clause)
			ref.InBranchCondition = v.inBranch
			v.cols = append(v.cols, ref)
		}
		return in, true
	case *ast.CaseExpr:
		if n.Value != nil {
			sub := &mysqlLocalColVisitor{clause: v.clause, inBranch: true}
			n.Value.Accept(sub)
			v.cols = append(v.cols, sub.cols...)
			v.hasSub = v.hasSub || sub.hasSub
		}
		for _, wc := range n.WhenClauses {
			if wc != nil {
				subCond := &mysqlLocalColVisitor{clause: v.clause, inBranch: true}
				wc.Expr.Accept(subCond)
				v.cols = append(v.cols, subCond.cols...)
				v.hasSub = v.hasSub || subCond.hasSub

				subRes := &mysqlLocalColVisitor{clause: v.clause, inBranch: v.inBranch}
				wc.Result.Accept(subRes)
				v.cols = append(v.cols, subRes.cols...)
				v.hasSub = v.hasSub || subRes.hasSub
			}
		}
		if n.ElseClause != nil {
			subElse := &mysqlLocalColVisitor{clause: v.clause, inBranch: v.inBranch}
			n.ElseClause.Accept(subElse)
			v.cols = append(v.cols, subElse.cols...)
			v.hasSub = v.hasSub || subElse.hasSub
		}
		return in, true
	case *ast.FuncCallExpr:
		if strings.EqualFold(n.FnName.O, "if") && len(n.Args) >= 2 {
			subCond := &mysqlLocalColVisitor{clause: v.clause, inBranch: true}
			n.Args[0].Accept(subCond)
			v.cols = append(v.cols, subCond.cols...)
			v.hasSub = v.hasSub || subCond.hasSub
			for _, arg := range n.Args[1:] {
				subRes := &mysqlLocalColVisitor{clause: v.clause, inBranch: v.inBranch}
				arg.Accept(subRes)
				v.cols = append(v.cols, subRes.cols...)
				v.hasSub = v.hasSub || subRes.hasSub
			}
			return in, true
		}
	}
	return in, false
}

func (v *mysqlLocalColVisitor) Leave(in ast.Node) (ast.Node, bool) {
	return in, true
}

func extractMySQLPredicates(expr ast.ExprNode, clause ColumnClause, topLevel bool) []Predicate {
	if expr == nil {
		return nil
	}
	expr = unparenMySQLExpr(expr)

	if u, ok := expr.(*ast.UnaryOperationExpr); ok && (u.Op == opcode.Not || u.Op == opcode.Not2) {
		inner := extractMySQLPredicates(u.V, clause, false)
		for i := range inner {
			inner[i].Negated = true
			inner[i].TopLevelConjunct = false
		}
		return inner
	}

	if b, ok := expr.(*ast.BinaryOperationExpr); ok {
		switch b.Op {
		case opcode.LogicAnd:
			var out []Predicate
			out = append(out, extractMySQLPredicates(b.L, clause, topLevel)...)
			out = append(out, extractMySQLPredicates(b.R, clause, topLevel)...)
			return out
		case opcode.LogicOr:
			var out []Predicate
			out = append(out, extractMySQLPredicates(b.L, clause, false)...)
			out = append(out, extractMySQLPredicates(b.R, clause, false)...)
			return out
		case opcode.EQ, opcode.NE, opcode.LT, opcode.LE, opcode.GT, opcode.GE, opcode.NullEQ:
			p := Predicate{
				Clause:           clause,
				Op:               mapMySQLOpcode(b.Op),
				TopLevelConjunct: topLevel,
				RawSQL:           restoreMySQLNode(b),
			}
			leftBare := unparenMySQLExpr(b.L)
			rightBare := unparenMySQLExpr(b.R)
			lc, lIsCol := leftBare.(*ast.ColumnNameExpr)
			rc, rIsCol := rightBare.(*ast.ColumnNameExpr)
			if lIsCol && rIsCol && lc.Name != nil && rc.Name != nil {
				leftRef := mysqlColumnRef(lc.Name, clause)
				rightRef := mysqlColumnRef(rc.Name, clause)
				p.LeftColumn = &leftRef
				p.RightColumn = &rightRef
				p.SubjectSQL = restoreMySQLNode(b.L)
				p.SubjectColumns = []ColumnRef{leftRef}
				return []Predicate{p}
			}

			leftHasCols := mysqlHasColsOrSubquery(b.L)
			rightHasCols := mysqlHasColsOrSubquery(b.R)
			if !leftHasCols && rightHasCols {
				p.Op = flipComparisonOp(p.Op)
				populateMySQLSubject(&p, b.R, clause)
				p.Literals = []LiteralValue{extractMySQLLiteral(b.L)}
				return []Predicate{p}
			}

			populateMySQLSubject(&p, b.L, clause)
			if sq, isSub := rightBare.(*ast.SubqueryExpr); isSub {
				p.RightHasSubquery = true
				p.RightScalarSubquery = extractMySQLScalarSubqueryRef(sq)
			} else if !rightHasCols {
				p.Literals = []LiteralValue{extractMySQLLiteral(b.R)}
			}
			return []Predicate{p}
		}
	}

	if inExpr, ok := expr.(*ast.PatternInExpr); ok {
		p := Predicate{
			Clause:           clause,
			Op:               OpIn,
			Negated:          inExpr.Not,
			TopLevelConjunct: topLevel,
			RawSQL:           restoreMySQLNode(inExpr),
		}
		populateMySQLSubject(&p, inExpr.Expr, clause)
		if inExpr.Sel != nil {
			p.RightHasSubquery = true
		}
		for _, item := range inExpr.List {
			p.Literals = append(p.Literals, extractMySQLLiteral(item))
		}
		return []Predicate{p}
	}

	if likeExpr, ok := expr.(*ast.PatternLikeOrIlikeExpr); ok {
		op := OpLike
		if !likeExpr.IsLike {
			op = OpILike
		}
		p := Predicate{
			Clause:           clause,
			Op:               op,
			Negated:          likeExpr.Not,
			TopLevelConjunct: topLevel,
			RawSQL:           restoreMySQLNode(likeExpr),
		}
		populateMySQLSubject(&p, likeExpr.Expr, clause)
		if likeExpr.Pattern != nil && !mysqlHasColsOrSubquery(likeExpr.Pattern) {
			p.Literals = []LiteralValue{extractMySQLLiteral(likeExpr.Pattern)}
		}
		return []Predicate{p}
	}

	if betweenExpr, ok := expr.(*ast.BetweenExpr); ok {
		p := Predicate{
			Clause:           clause,
			Op:               OpBetween,
			Negated:          betweenExpr.Not,
			TopLevelConjunct: topLevel,
			RawSQL:           restoreMySQLNode(betweenExpr),
		}
		populateMySQLSubject(&p, betweenExpr.Expr, clause)
		if betweenExpr.Left != nil {
			p.Literals = append(p.Literals, extractMySQLLiteral(betweenExpr.Left))
		}
		if betweenExpr.Right != nil {
			p.Literals = append(p.Literals, extractMySQLLiteral(betweenExpr.Right))
		}
		return []Predicate{p}
	}

	if isNullExpr, ok := expr.(*ast.IsNullExpr); ok {
		p := Predicate{
			Clause:           clause,
			Op:               OpIsNull,
			Negated:          isNullExpr.Not,
			TopLevelConjunct: topLevel,
			RawSQL:           restoreMySQLNode(isNullExpr),
		}
		populateMySQLSubject(&p, isNullExpr.Expr, clause)
		return []Predicate{p}
	}

	return nil
}

func mapMySQLOpcode(op opcode.Op) PredicateOp {
	switch op {
	case opcode.EQ:
		return OpEq
	case opcode.NE:
		return OpNeq
	case opcode.LT:
		return OpLt
	case opcode.LE:
		return OpLte
	case opcode.GT:
		return OpGt
	case opcode.GE:
		return OpGte
	default:
		return OpOther
	}
}

func populateMySQLSubject(p *Predicate, expr ast.ExprNode, clause ColumnClause) {
	p.SubjectSQL = restoreMySQLNode(expr)
	cols, hasSub := collectLocalMySQLCols(expr, clause)
	p.SubjectColumns = cols
	p.SubjectHasSubquery = hasSub
	if len(cols) == 1 {
		if _, ok := unparenMySQLExpr(expr).(*ast.ColumnNameExpr); ok {
			c := cols[0]
			p.LeftColumn = &c
		}
	}
	v := &mysqlAggWindowCheck{}
	if expr != nil {
		expr.Accept(v)
	}
	p.SubjectHasAggregate = v.hasAgg
	p.SubjectHasWindow = v.hasWindow
}

type mysqlAggWindowCheck struct {
	hasAgg    bool
	hasWindow bool
}

func (v *mysqlAggWindowCheck) Enter(in ast.Node) (ast.Node, bool) {
	switch in.(type) {
	case *ast.AggregateFuncExpr:
		v.hasAgg = true
	case *ast.WindowFuncExpr:
		v.hasWindow = true
	}
	return in, false
}

func (v *mysqlAggWindowCheck) Leave(in ast.Node) (ast.Node, bool) {
	return in, true
}

func mysqlHasColsOrSubquery(expr ast.ExprNode) bool {
	if expr == nil {
		return false
	}
	v := &mysqlColSubChecker{}
	expr.Accept(v)
	return v.found
}

type mysqlColSubChecker struct {
	found bool
}

func (v *mysqlColSubChecker) Enter(in ast.Node) (ast.Node, bool) {
	if v.found {
		return in, true
	}
	switch in.(type) {
	case *ast.ColumnNameExpr, *ast.SubqueryExpr, *ast.ExistsSubqueryExpr:
		v.found = true
		return in, true
	}
	return in, false
}

func (v *mysqlColSubChecker) Leave(in ast.Node) (ast.Node, bool) {
	return in, true
}

func extractMySQLLiteral(expr ast.ExprNode) LiteralValue {
	if expr == nil {
		return LiteralValue{Kind: LiteralUnknown}
	}
	bare := unparenMySQLExpr(expr)
	raw := restoreMySQLNode(expr)
	if val, ok := bare.(ast.ValueExpr); ok {
		v := val.GetValue()
		if v == nil {
			return LiteralValue{Kind: LiteralNull, Value: "NULL", RawSQL: raw}
		}
		switch x := v.(type) {
		case string:
			return LiteralValue{Kind: LiteralString, Value: x, RawSQL: raw}
		case bool:
			return LiteralValue{Kind: LiteralBool, Value: fmt.Sprintf("%t", x), RawSQL: raw}
		default:
			return LiteralValue{Kind: LiteralNumber, Value: val.GetString(), RawSQL: raw}
		}
	}
	return LiteralValue{Kind: LiteralExpr, RawSQL: raw}
}

func extractMySQLScalarSubqueryRef(sq *ast.SubqueryExpr) *ScalarSubqueryRef {
	if sq == nil || sq.Query == nil {
		return nil
	}
	var scope *SelectScope
	switch q := sq.Query.(type) {
	case *ast.SelectStmt:
		scope = buildMySQLSelectScope(q, nil)
	case *ast.SetOprStmt:
		scope = buildMySQLSetOprScope(q, nil)
	}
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

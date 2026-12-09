package acl

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/config"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type permissionEngine struct {
	repo   interfaces.EnterpriseACLRepository
	kbRepo interfaces.KnowledgeBaseRepository
	cfg    *config.Config
}

// NewPermissionEngine constructs the unified enterprise permission engine.
func NewPermissionEngine(
	repo interfaces.EnterpriseACLRepository,
	kbRepo interfaces.KnowledgeBaseRepository,
	cfg *config.Config,
) interfaces.EnterprisePermissionEngine {
	return &permissionEngine{
		repo:   repo,
		kbRepo: kbRepo,
		cfg:    cfg,
	}
}

// BuildSubject loads the current caller's complete org/rank/identity/group profile.
func (e *permissionEngine) BuildSubject(ctx context.Context, tenantID uint64) (*SubjectContext, error) {
	if types.IsBackgroundTask(ctx) {
		return &SubjectContext{TenantID: tenantID, IsSystemAdmin: true}, nil
	}
	caller := types.CallerFromContext(ctx)
	_, isAPIKey := types.TenantAPIKeyScopeFromContext(ctx)
	if isAPIKey {
		return &SubjectContext{
			TenantID: tenantID,
			UserID:   caller.UserID,
			IsAPIKey: true,
		}, nil
	}
	userID := strings.TrimSpace(caller.UserID)
	if userID == "" {
		if uid, ok := types.UserIDFromContext(ctx); ok {
			userID = strings.TrimSpace(uid)
		}
	}
	if userID == "" {
		// Internal/non-web callers without a human user (e.g. embed/IM unmapped) fail closed unless privileged.
		return &SubjectContext{
			TenantID:           tenantID,
			TenantRole:         caller.Role,
			IsSystemAdmin:      types.IsSystemAdminFromContext(ctx),
			IsCrossTenantAdmin: e.isCrossTenantSuperuser(ctx),
		}, nil
	}

	subject := &SubjectContext{
		TenantID:             tenantID,
		UserID:               userID,
		TenantRole:           caller.Role,
		IsSystemAdmin:        types.IsSystemAdminFromContext(ctx),
		IsCrossTenantAdmin:   e.isCrossTenantSuperuser(ctx),
		DirectDeptIDs:        make(map[string]struct{}),
		AllAncestorDeptIDs:   make(map[string]struct{}),
		LeaderDeptSubtreeIDs: make(map[string]struct{}),
		IdentityTagIDs:       make(map[string]struct{}),
		GroupIDs:             make(map[string]struct{}),
	}

	depts, err := e.repo.ListDepartments(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	parentMap := make(map[string]*string, len(depts))
	childrenMap := make(map[string][]string, len(depts))
	for _, d := range depts {
		parentMap[d.ID] = d.ParentID
		if d.ParentID != nil && *d.ParentID != "" {
			childrenMap[*d.ParentID] = append(childrenMap[*d.ParentID], d.ID)
		}
	}

	userDepts, err := e.repo.ListUserDepartmentsByUser(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	populateSubjectDepts(subject, userDepts, parentMap, childrenMap)

	// Load user rank via active member profiles or direct rank lookup
	profiles, err := e.repo.ListActiveTenantMemberProfiles(ctx, tenantID)
	if err == nil {
		for _, p := range profiles {
			if p.UserID == userID {
				subject.RankLevel = p.RankLevel
				subject.RankName = p.RankName
				if p.TenantRole != "" && subject.TenantRole == "" {
					subject.TenantRole = p.TenantRole
				}
				break
			}
		}
	}

	userTags, err := e.repo.ListUserIdentityTagsByUser(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	for _, ut := range userTags {
		subject.IdentityTagIDs[ut.TagID] = struct{}{}
	}

	groupIDs, err := e.repo.ListUserGroupIDsByUser(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	for _, gid := range groupIDs {
		subject.GroupIDs[gid] = struct{}{}
	}

	return subject, nil
}

func (e *permissionEngine) isCrossTenantSuperuser(ctx context.Context) bool {
	if e.cfg == nil || e.cfg.Tenant == nil || !e.cfg.Tenant.EnableCrossTenantAccess {
		return false
	}
	u, ok := ctx.Value(types.UserContextKey).(*types.User)
	return ok && u != nil && u.CanAccessAllTenants
}

func populateSubjectDepts(
	subject *SubjectContext,
	userDepts []*types.UserDepartment,
	parentMap map[string]*string,
	childrenMap map[string][]string,
) {
	for _, ud := range userDepts {
		subject.DirectDeptIDs[ud.DepartmentID] = struct{}{}
		// Collect self + all ancestors so a rule with include_sub_departments=true on an ancestor matches
		cur := ud.DepartmentID
		visited := make(map[string]struct{})
		for cur != "" {
			if _, seen := visited[cur]; seen {
				break
			}
			visited[cur] = struct{}{}
			subject.AllAncestorDeptIDs[cur] = struct{}{}
			p := parentMap[cur]
			if p == nil {
				break
			}
			cur = *p
		}
		if ud.IsLeader {
			// Leader manages this department AND its descendant departments
			queue := []string{ud.DepartmentID}
			for len(queue) > 0 {
				dID := queue[0]
				queue = queue[1:]
				if _, seen := subject.LeaderDeptSubtreeIDs[dID]; seen {
					continue
				}
				subject.LeaderDeptSubtreeIDs[dID] = struct{}{}
				queue = append(queue, childrenMap[dID]...)
			}
		}
	}
}

func hasManageBypass(subject *SubjectContext, kb *types.KnowledgeBase) (bool, string) {
	if subject == nil {
		return false, ""
	}
	if subject.IsAPIKey {
		return true, "api_key"
	}
	if subject.IsSystemAdmin || subject.IsCrossTenantAdmin {
		return true, "system_admin"
	}
	if subject.TenantRole == types.TenantRoleOwner || subject.TenantRole == types.TenantRoleAdmin {
		return true, "tenant_admin"
	}
	if kb != nil && kb.CreatorID != "" && kb.CreatorID == subject.UserID {
		return true, "creator"
	}
	if kb != nil && kb.OwnerDepartmentID != nil && *kb.OwnerDepartmentID != "" {
		if _, ok := subject.LeaderDeptSubtreeIDs[*kb.OwnerDepartmentID]; ok {
			return true, "dept_leader"
		}
	}
	return false, ""
}

// MatchesCondition reports whether subject satisfies all populated dimensions of cond (AND logic).
func MatchesCondition(subject *SubjectContext, cond types.ACLConditions) bool {
	if subject == nil {
		return false
	}
	cond.Normalize()
	if cond.IsEmpty() {
		return false
	}
	if len(cond.UserIDs) > 0 {
		matched := false
		for _, uid := range cond.UserIDs {
			if uid == subject.UserID {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if len(cond.DepartmentIDs) > 0 {
		deptSet := subject.DirectDeptIDs
		if cond.IncludeSubDepartments {
			deptSet = subject.AllAncestorDeptIDs
		}
		matched := false
		for _, did := range cond.DepartmentIDs {
			if _, ok := deptSet[did]; ok {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if cond.RankOp != "" && cond.RankLevel != nil {
		if subject.RankLevel == nil {
			return false
		}
		switch cond.RankOp {
		case "eq":
			if *subject.RankLevel != *cond.RankLevel {
				return false
			}
		case "gte":
			if *subject.RankLevel < *cond.RankLevel {
				return false
			}
		default:
			return false
		}
	}
	if len(cond.IdentityTagIDs) > 0 {
		matched := false
		for _, tid := range cond.IdentityTagIDs {
			if _, ok := subject.IdentityTagIDs[tid]; ok {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if len(cond.GroupIDs) > 0 {
		matched := false
		for _, gid := range cond.GroupIDs {
			if _, ok := subject.GroupIDs[gid]; ok {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func folderAncestors(folderPath string) []string {
	norm := types.NormalizeKnowledgeFolderPath(folderPath)
	if norm == "" {
		return nil
	}
	parts := strings.Split(norm, "/")
	out := make([]string, 0, len(parts))
	for i := range parts {
		out = append(out, strings.Join(parts[:i+1], "/"))
	}
	return out
}

// evaluateDocumentRules resolves permission for (kb, folderPath, knowledgeID) given all rules for kb.
// Precedence: Admin/Creator/DeptLeader bypass -> Any matching Deny along path -> Max Allow along path -> None.
func evaluateDocumentRules(
	subject *SubjectContext,
	kb *types.KnowledgeBase,
	rules []*types.ResourceACLRule,
	folderPath string,
	knowledgeID string,
) (types.ACLPermission, string) {
	if bypass, src := hasManageBypass(subject, kb); bypass {
		return types.ACLPermManage, src
	}
	if subject == nil || subject.UserID == "" {
		return types.ACLPermNone, ""
	}
	if kb != nil && !kb.ACLEnabled {
		return types.ACLPermDownload, "acl_disabled"
	}

	ancestors := make(map[string]struct{})
	for _, anc := range folderAncestors(folderPath) {
		ancestors[anc] = struct{}{}
	}

	bestAllow := types.ACLPermNone
	matchedSource := ""
	for _, r := range rules {
		if r == nil {
			continue
		}
		applies := false
		switch r.ResourceType {
		case types.ACLResourceKB:
			applies = true
		case types.ACLResourceFolder:
			_, applies = ancestors[types.NormalizeKnowledgeFolderPath(r.FolderPath)]
		case types.ACLResourceKnowledge:
			applies = knowledgeID != "" && r.KnowledgeID == knowledgeID
		}
		if !applies || !MatchesCondition(subject, r.Conditions) {
			continue
		}
		if r.Effect == types.ACLEffectDeny {
			return types.ACLPermNone, "denied"
		}
		if r.Effect == types.ACLEffectAllow && r.Permission.IsValid() {
			if r.Permission.Level() > bestAllow.Level() {
				bestAllow = r.Permission
				matchedSource = "rule"
			}
		}
	}
	return bestAllow, matchedSource
}

func evaluateKBWholeRules(
	subject *SubjectContext,
	kb *types.KnowledgeBase,
	rules []*types.ResourceACLRule,
) (wholePerm types.ACLPermission, explicitlyDenied bool, source string) {
	if bypass, src := hasManageBypass(subject, kb); bypass {
		return types.ACLPermManage, false, src
	}
	if subject == nil || subject.UserID == "" {
		return types.ACLPermNone, false, ""
	}
	if kb != nil && !kb.ACLEnabled {
		return types.ACLPermDownload, false, "acl_disabled"
	}
	best := types.ACLPermNone
	for _, r := range rules {
		if r == nil || r.ResourceType != types.ACLResourceKB {
			continue
		}
		if !MatchesCondition(subject, r.Conditions) {
			continue
		}
		if r.Effect == types.ACLEffectDeny {
			return types.ACLPermNone, true, "denied"
		}
		if r.Effect == types.ACLEffectAllow && r.Permission.IsValid() {
			if r.Permission.Level() > best.Level() {
				best = r.Permission
			}
		}
	}
	if best != types.ACLPermNone {
		return best, false, "rule"
	}
	return types.ACLPermNone, false, ""
}

func (e *permissionEngine) EvaluateKB(ctx context.Context, kb *types.KnowledgeBase) (types.KBEffectiveAccess, error) {
	if kb == nil {
		return types.KBEffectiveAccess{}, nil
	}
	resMap, err := e.EvaluateKBBatch(ctx, []*types.KnowledgeBase{kb})
	if err != nil {
		return types.KBEffectiveAccess{}, err
	}
	return resMap[kb.ID], nil
}

func (e *permissionEngine) EvaluateKBBatch(ctx context.Context, kbs []*types.KnowledgeBase) (map[string]types.KBEffectiveAccess, error) {
	out := make(map[string]types.KBEffectiveAccess, len(kbs))
	if len(kbs) == 0 {
		return out, nil
	}
	byTenant := make(map[uint64][]*types.KnowledgeBase)
	for _, kb := range kbs {
		if kb == nil || kb.ID == "" {
			continue
		}
		byTenant[kb.TenantID] = append(byTenant[kb.TenantID], kb)
	}
	for tenantID, tenantKBs := range byTenant {
		subject, err := e.BuildSubject(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		kbIDs := make([]string, 0, len(tenantKBs))
		for _, kb := range tenantKBs {
			kbIDs = append(kbIDs, kb.ID)
		}
		allRules, err := e.repo.ListRulesByKBIDs(ctx, tenantID, kbIDs)
		if err != nil {
			return nil, err
		}
		rulesByKB := make(map[string][]*types.ResourceACLRule)
		for _, r := range allRules {
			rulesByKB[r.KnowledgeBaseID] = append(rulesByKB[r.KnowledgeBaseID], r)
		}
		for _, kb := range tenantKBs {
			kbRules := rulesByKB[kb.ID]
			whole, denied, _ := evaluateKBWholeRules(subject, kb, kbRules)
			access := types.KBEffectiveAccess{
				WholeKBPerm:      whole,
				EffectivePerm:    whole,
				CanManage:        whole == types.ACLPermManage,
				ExplicitlyDenied: denied,
			}
			// Check cross-KB subfolder / single-document exceptions when whole KB is none and not explicitly denied at KB level.
			if whole == types.ACLPermNone && !denied && hasAnyChildAllowRule(kbRules) {
				entries, err := e.repo.ListDocumentScopeEntriesByKB(ctx, tenantID, kb.ID, nil)
				if err != nil {
					return nil, err
				}
				bestChild := types.ACLPermNone
				for _, doc := range entries {
					perm, _ := evaluateDocumentRules(subject, kb, kbRules, doc.FolderPath, doc.ID)
					if perm.Satisfies(types.ACLPermView) {
						bestChild = types.MaxACLPermission(bestChild, perm)
					}
				}
				if bestChild.Satisfies(types.ACLPermView) {
					access.HasPartialAccess = true
					access.EffectivePerm = types.ACLPermView
				}
			}
			out[kb.ID] = access
		}
	}
	return out, nil
}

func hasAnyChildAllowRule(rules []*types.ResourceACLRule) bool {
	for _, r := range rules {
		if r != nil && r.ResourceType != types.ACLResourceKB && r.Effect == types.ACLEffectAllow {
			return true
		}
	}
	return false
}

func hasAnyChildDenyRule(rules []*types.ResourceACLRule) bool {
	for _, r := range rules {
		if r != nil && r.ResourceType != types.ACLResourceKB && r.Effect == types.ACLEffectDeny {
			return true
		}
	}
	return false
}

func (e *permissionEngine) EvaluateDocument(
	ctx context.Context, kb *types.KnowledgeBase, folderPath, knowledgeID string,
) (types.ACLPermission, error) {
	if kb == nil {
		return types.ACLPermNone, nil
	}
	subject, err := e.BuildSubject(ctx, kb.TenantID)
	if err != nil {
		return types.ACLPermNone, err
	}
	rules, err := e.repo.ListRulesByKB(ctx, kb.TenantID, kb.ID)
	if err != nil {
		return types.ACLPermNone, err
	}
	perm, _ := evaluateDocumentRules(subject, kb, rules, folderPath, knowledgeID)
	return perm, nil
}

func (e *permissionEngine) EvaluateDocumentsBatch(
	ctx context.Context, kb *types.KnowledgeBase, docs []*types.Knowledge,
) (map[string]types.ACLPermission, error) {
	out := make(map[string]types.ACLPermission, len(docs))
	if kb == nil || len(docs) == 0 {
		return out, nil
	}
	subject, err := e.BuildSubject(ctx, kb.TenantID)
	if err != nil {
		return nil, err
	}
	rules, err := e.repo.ListRulesByKB(ctx, kb.TenantID, kb.ID)
	if err != nil {
		return nil, err
	}
	for _, doc := range docs {
		if doc == nil {
			continue
		}
		perm, _ := evaluateDocumentRules(subject, kb, rules, doc.FolderPath, doc.ID)
		out[doc.ID] = perm
	}
	return out, nil
}

func (e *permissionEngine) FilterVisibleKBs(
	ctx context.Context, kbs []*types.KnowledgeBase,
) ([]*types.KnowledgeBase, error) {
	if len(kbs) == 0 {
		return kbs, nil
	}
	accessMap, err := e.EvaluateKBBatch(ctx, kbs)
	if err != nil {
		return nil, err
	}

	// For KBs with child deny rules or partial access, compute exact visible doc count so no count leaks.
	byTenant := make(map[uint64][]*types.KnowledgeBase)
	for _, kb := range kbs {
		if kb == nil {
			continue
		}
		acc := accessMap[kb.ID]
		if acc.WholeKBPerm.Satisfies(types.ACLPermView) || acc.HasPartialAccess {
			byTenant[kb.TenantID] = append(byTenant[kb.TenantID], kb)
		}
	}

	visibleCountOverride := make(map[string]int64)
	for tenantID, tenantKBs := range byTenant {
		subject, err := e.BuildSubject(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		kbIDs := make([]string, 0, len(tenantKBs))
		for _, kb := range tenantKBs {
			kbIDs = append(kbIDs, kb.ID)
		}
		rules, err := e.repo.ListRulesByKBIDs(ctx, tenantID, kbIDs)
		if err != nil {
			return nil, err
		}
		rulesByKB := make(map[string][]*types.ResourceACLRule)
		for _, r := range rules {
			rulesByKB[r.KnowledgeBaseID] = append(rulesByKB[r.KnowledgeBaseID], r)
		}
		for _, kb := range tenantKBs {
			acc := accessMap[kb.ID]
			kbRules := rulesByKB[kb.ID]
			if bypass, _ := hasManageBypass(subject, kb); bypass {
				continue
			}
			if acc.HasPartialAccess || hasAnyChildDenyRule(kbRules) {
				entries, err := e.repo.ListDocumentScopeEntriesByKB(ctx, tenantID, kb.ID, nil)
				if err != nil {
					return nil, err
				}
				var cnt int64
				for _, doc := range entries {
					perm, _ := evaluateDocumentRules(subject, kb, kbRules, doc.FolderPath, doc.ID)
					if perm.Satisfies(types.ACLPermView) {
						cnt++
					}
				}
				visibleCountOverride[kb.ID] = cnt
			}
		}
	}

	filtered := make([]*types.KnowledgeBase, 0, len(kbs))
	for _, kb := range kbs {
		if kb == nil {
			continue
		}
		acc := accessMap[kb.ID]
		if !acc.WholeKBPerm.Satisfies(types.ACLPermView) && !acc.HasPartialAccess {
			continue
		}
		kb.MyPermission = acc.EffectivePerm
		kb.IsPartialAccess = acc.HasPartialAccess
		if cnt, ok := visibleCountOverride[kb.ID]; ok {
			kb.KnowledgeCount = cnt
		}
		filtered = append(filtered, kb)
	}
	return filtered, nil
}

func (e *permissionEngine) ResolveSearchScope(
	ctx context.Context, kbs []*types.KnowledgeBase, requestedKnowledgeIDs []string,
) (map[string]types.KBSearchScope, error) {
	out := make(map[string]types.KBSearchScope, len(kbs))
	if len(kbs) == 0 {
		return out, nil
	}
	byTenant := make(map[uint64][]*types.KnowledgeBase)
	for _, kb := range kbs {
		if kb == nil || kb.ID == "" {
			continue
		}
		byTenant[kb.TenantID] = append(byTenant[kb.TenantID], kb)
	}

	for tenantID, tenantKBs := range byTenant {
		subject, err := e.BuildSubject(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		kbIDs := make([]string, 0, len(tenantKBs))
		for _, kb := range tenantKBs {
			kbIDs = append(kbIDs, kb.ID)
		}
		allRules, err := e.repo.ListRulesByKBIDs(ctx, tenantID, kbIDs)
		if err != nil {
			return nil, err
		}
		rulesByKB := make(map[string][]*types.ResourceACLRule)
		for _, r := range allRules {
			rulesByKB[r.KnowledgeBaseID] = append(rulesByKB[r.KnowledgeBaseID], r)
		}

		for _, kb := range tenantKBs {
			kbRules := rulesByKB[kb.ID]
			whole, denied, _ := evaluateKBWholeRules(subject, kb, kbRules)
			scope := types.KBSearchScope{
				KnowledgeBaseID: kb.ID,
				TenantID:        kb.TenantID,
			}
			if denied {
				scope.Mode = types.SearchScopeNone
				out[kb.ID] = scope
				continue
			}
			if whole == types.ACLPermManage || (whole.Satisfies(types.ACLPermView) && !hasAnyChildDenyRule(kbRules)) {
				if len(requestedKnowledgeIDs) > 0 {
					scope.Mode = types.SearchScopeInclude
					scope.AllowedKnowledgeIDs = append([]string(nil), requestedKnowledgeIDs...)
				} else {
					scope.Mode = types.SearchScopeAll
				}
				out[kb.ID] = scope
				continue
			}
			if whole == types.ACLPermNone && !hasAnyChildAllowRule(kbRules) {
				scope.Mode = types.SearchScopeNone
				out[kb.ID] = scope
				continue
			}

			entries, err := e.repo.ListDocumentScopeEntriesByKB(ctx, tenantID, kb.ID, requestedKnowledgeIDs)
			if err != nil {
				return nil, err
			}
			allowed := make([]string, 0, len(entries))
			excluded := make([]string, 0)
			for _, doc := range entries {
				perm, _ := evaluateDocumentRules(subject, kb, kbRules, doc.FolderPath, doc.ID)
				if perm.Satisfies(types.ACLPermView) {
					allowed = append(allowed, doc.ID)
				} else {
					excluded = append(excluded, doc.ID)
				}
			}
			switch {
			case len(allowed) == 0:
				scope.Mode = types.SearchScopeNone
			case len(excluded) == 0 && len(requestedKnowledgeIDs) == 0:
				scope.Mode = types.SearchScopeAll
			case len(requestedKnowledgeIDs) == 0 && len(allowed) > len(excluded):
				scope.Mode = types.SearchScopeExclude
				scope.ExcludedKnowledgeIDs = excluded
			default:
				scope.Mode = types.SearchScopeInclude
				scope.AllowedKnowledgeIDs = allowed
			}
			out[kb.ID] = scope
		}
	}
	return out, nil
}

func (e *permissionEngine) ResolveGraphAccessFilter(ctx context.Context, kb *types.KnowledgeBase) (types.GraphAccessFilter, error) {
	if kb == nil {
		return types.GraphAccessFilter{Mode: types.GraphAccessNone}, nil
	}
	scopes, err := e.ResolveSearchScope(ctx, []*types.KnowledgeBase{kb}, nil)
	if err != nil {
		return types.GraphAccessFilter{Mode: types.GraphAccessNone}, err
	}
	scope, ok := scopes[kb.ID]
	if !ok {
		return types.GraphAccessFilter{Mode: types.GraphAccessNone}, nil
	}
	switch scope.Mode {
	case types.SearchScopeAll:
		return types.GraphAccessFilter{Mode: types.GraphAccessAll}, nil
	case types.SearchScopeInclude:
		if len(scope.AllowedKnowledgeIDs) == 0 {
			return types.GraphAccessFilter{Mode: types.GraphAccessNone}, nil
		}
		return types.GraphAccessFilter{Mode: types.GraphAccessAllow, KnowledgeIDs: scope.AllowedKnowledgeIDs}, nil
	case types.SearchScopeExclude:
		if len(scope.ExcludedKnowledgeIDs) == 0 {
			return types.GraphAccessFilter{Mode: types.GraphAccessAll}, nil
		}
		return types.GraphAccessFilter{Mode: types.GraphAccessDeny, KnowledgeIDs: scope.ExcludedKnowledgeIDs}, nil
	default:
		return types.GraphAccessFilter{Mode: types.GraphAccessNone}, nil
	}
}

func (e *permissionEngine) ListRules(
	ctx context.Context, kb *types.KnowledgeBase, target types.ACLTarget,
) ([]*types.ResourceACLRule, error) {
	if kb == nil {
		return nil, apperrors.NewNotFoundError("knowledge base not found")
	}
	acc, err := e.EvaluateKB(ctx, kb)
	if err != nil {
		return nil, err
	}
	if !acc.CanManage {
		return nil, apperrors.NewForbiddenError("manage permission is required")
	}
	target.Normalize()
	return e.repo.ListRulesByTarget(ctx, kb.TenantID, target)
}

func (e *permissionEngine) ReplaceRules(
	ctx context.Context,
	kb *types.KnowledgeBase,
	target types.ACLTarget,
	ownerDeptID *string,
	updateOwnerDept bool,
	rules []*types.ResourceACLRule,
) error {
	if kb == nil {
		return apperrors.NewNotFoundError("knowledge base not found")
	}
	acc, err := e.EvaluateKB(ctx, kb)
	if err != nil {
		return err
	}
	if !acc.CanManage {
		return apperrors.NewForbiddenError("manage permission is required")
	}
	target.Normalize()
	if !target.ResourceType.IsValid() || target.KnowledgeBaseID != kb.ID {
		return apperrors.NewBadRequestError("invalid ACL target")
	}
	if target.ResourceType == types.ACLResourceFolder && target.FolderPath == "" {
		return apperrors.NewBadRequestError("folder_path is required for folder ACL rules")
	}
	if target.ResourceType == types.ACLResourceKnowledge && target.KnowledgeID == "" {
		return apperrors.NewBadRequestError("knowledge_id is required for knowledge ACL rules")
	}

	caller := types.CallerFromContext(ctx)
	cleanRules := make([]*types.ResourceACLRule, 0, len(rules))
	for _, r := range rules {
		if r == nil {
			continue
		}
		if !r.Effect.IsValid() {
			return apperrors.NewBadRequestError("invalid rule effect")
		}
		perm := r.Permission
		if r.Effect == types.ACLEffectDeny {
			perm = types.ACLPermNone
		} else if !perm.IsValid() || perm == types.ACLPermNone {
			return apperrors.NewBadRequestError("allow rule requires valid permission")
		}
		cond := r.Conditions
		cond.Normalize()
		if cond.IsEmpty() {
			return apperrors.NewBadRequestError("ACL rule conditions cannot be empty")
		}
		cleanRules = append(cleanRules, &types.ResourceACLRule{
			TenantID:        kb.TenantID,
			ResourceType:    target.ResourceType,
			KnowledgeBaseID: kb.ID,
			FolderPath:      target.FolderPath,
			KnowledgeID:     target.KnowledgeID,
			Effect:          r.Effect,
			Permission:      perm,
			Conditions:      cond,
			Note:            strings.TrimSpace(r.Note),
			CreatedBy:       caller.UserID,
		})
	}

	if updateOwnerDept && target.ResourceType == types.ACLResourceKB && e.kbRepo != nil {
		var cleanDept *string
		if ownerDeptID != nil && strings.TrimSpace(*ownerDeptID) != "" {
			d := strings.TrimSpace(*ownerDeptID)
			if _, err := e.repo.GetDepartmentByID(ctx, kb.TenantID, d); err != nil {
				return apperrors.NewBadRequestError("invalid owner_department_id")
			}
			cleanDept = &d
		}
		kb.OwnerDepartmentID = cleanDept
		if err := e.kbRepo.UpdateKnowledgeBase(ctx, kb); err != nil {
			return err
		}
	}

	return e.repo.ReplaceRulesForTarget(ctx, kb.TenantID, target, cleanRules)
}

func (e *permissionEngine) PreviewEffectiveMembers(
	ctx context.Context,
	kb *types.KnowledgeBase,
	target types.ACLTarget,
	ownerDeptID *string,
	useOwnerDeptOverride bool,
	draftRules []*types.ResourceACLRule,
	useDraftRules bool,
) (*types.EffectiveMembersPreview, error) {
	if kb == nil {
		return nil, apperrors.NewNotFoundError("knowledge base not found")
	}
	acc, err := e.EvaluateKB(ctx, kb)
	if err != nil {
		return nil, err
	}
	if !acc.CanManage {
		return nil, apperrors.NewForbiddenError("manage permission is required")
	}
	target.Normalize()

	effectiveKB := *kb
	if useOwnerDeptOverride {
		effectiveKB.OwnerDepartmentID = ownerDeptID
	}

	allKBRules, err := e.repo.ListRulesByKB(ctx, kb.TenantID, kb.ID)
	if err != nil {
		return nil, err
	}
	rules := allKBRules
	if useDraftRules {
		rules = make([]*types.ResourceACLRule, 0, len(allKBRules)+len(draftRules))
		for _, r := range allKBRules {
			if matchesTarget(r, target) {
				continue
			}
			rules = append(rules, r)
		}
		for _, r := range draftRules {
			if r == nil || !r.Effect.IsValid() {
				continue
			}
			cond := r.Conditions
			cond.Normalize()
			if cond.IsEmpty() {
				continue
			}
			perm := r.Permission
			if r.Effect == types.ACLEffectDeny {
				perm = types.ACLPermNone
			}
			rules = append(rules, &types.ResourceACLRule{
				TenantID:        kb.TenantID,
				ResourceType:    target.ResourceType,
				KnowledgeBaseID: kb.ID,
				FolderPath:      target.FolderPath,
				KnowledgeID:     target.KnowledgeID,
				Effect:          r.Effect,
				Permission:      perm,
				Conditions:      cond,
				Note:            r.Note,
			})
		}
	}

	depts, err := e.repo.ListDepartments(ctx, kb.TenantID)
	if err != nil {
		return nil, err
	}
	parentMap := make(map[string]*string, len(depts))
	childrenMap := make(map[string][]string, len(depts))
	for _, d := range depts {
		parentMap[d.ID] = d.ParentID
		if d.ParentID != nil && *d.ParentID != "" {
			childrenMap[*d.ParentID] = append(childrenMap[*d.ParentID], d.ID)
		}
	}
	userDepts, err := e.repo.ListUserDepartmentsByTenant(ctx, kb.TenantID)
	if err != nil {
		return nil, err
	}
	userDeptsByUser := make(map[string][]*types.UserDepartment)
	for _, ud := range userDepts {
		userDeptsByUser[ud.UserID] = append(userDeptsByUser[ud.UserID], ud)
	}

	profiles, err := e.repo.ListActiveTenantMemberProfiles(ctx, kb.TenantID)
	if err != nil {
		return nil, err
	}

	preview := &types.EffectiveMembersPreview{
		AllowedMembers: make([]types.EffectiveMemberEntry, 0),
		DeniedMembers:  make([]types.EffectiveMemberEntry, 0),
	}

	for _, p := range profiles {
		subj := &SubjectContext{
			TenantID:             kb.TenantID,
			UserID:               p.UserID,
			TenantRole:           p.TenantRole,
			IsSystemAdmin:        p.IsSystemAdmin,
			DirectDeptIDs:        make(map[string]struct{}),
			AllAncestorDeptIDs:   make(map[string]struct{}),
			LeaderDeptSubtreeIDs: make(map[string]struct{}),
			RankLevel:            p.RankLevel,
			RankName:             p.RankName,
			IdentityTagIDs:       make(map[string]struct{}),
			GroupIDs:             make(map[string]struct{}),
		}
		populateSubjectDepts(subj, userDeptsByUser[p.UserID], parentMap, childrenMap)
		for _, t := range p.IdentityTags {
			subj.IdentityTagIDs[t.ID] = struct{}{}
		}
		for _, gid := range p.GroupIDs {
			subj.GroupIDs[gid] = struct{}{}
		}

		deptNames := make([]string, 0, len(p.Departments))
		for _, d := range p.Departments {
			label := d.DepartmentName
			if d.IsLeader {
				label += " (Leader)"
			}
			deptNames = append(deptNames, label)
		}

		var perm types.ACLPermission
		var source string
		switch target.ResourceType {
		case types.ACLResourceKB:
			var denied bool
			perm, denied, source = evaluateKBWholeRules(subj, &effectiveKB, rules)
			if denied {
				source = "denied"
			}
		case types.ACLResourceFolder:
			perm, source = evaluateDocumentRules(subj, &effectiveKB, rules, target.FolderPath, "")
		case types.ACLResourceKnowledge:
			perm, source = evaluateDocumentRules(subj, &effectiveKB, rules, target.FolderPath, target.KnowledgeID)
		}

		entry := types.EffectiveMemberEntry{
			UserID:          p.UserID,
			Username:        p.Username,
			Email:           p.Email,
			Avatar:          p.Avatar,
			DepartmentNames: deptNames,
			RankName:        p.RankName,
			Permission:      perm,
			Source:          source,
		}
		if perm.Satisfies(types.ACLPermView) {
			preview.AllowedMembers = append(preview.AllowedMembers, entry)
		} else if source == "denied" {
			preview.DeniedMembers = append(preview.DeniedMembers, entry)
		}
	}

	return preview, nil
}

func matchesTarget(r *types.ResourceACLRule, target types.ACLTarget) bool {
	if r == nil || r.ResourceType != target.ResourceType || r.KnowledgeBaseID != target.KnowledgeBaseID {
		return false
	}
	switch target.ResourceType {
	case types.ACLResourceKB:
		return true
	case types.ACLResourceFolder:
		return types.NormalizeKnowledgeFolderPath(r.FolderPath) == target.FolderPath
	case types.ACLResourceKnowledge:
		return r.KnowledgeID == target.KnowledgeID
	default:
		return false
	}
}

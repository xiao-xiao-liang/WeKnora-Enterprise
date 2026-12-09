package acl

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

func buildTestSubjects() (
	owner, salesLeader, salesStaff, techStaff, contractor *SubjectContext,
) {
	parentMap := map[string]*string{
		"dept-root":  nil,
		"dept-sales": strPtr("dept-root"),
		"dept-tech":  strPtr("dept-root"),
		"dept-be":    strPtr("dept-tech"),
	}
	childrenMap := map[string][]string{
		"dept-root":  {"dept-sales", "dept-tech"},
		"dept-tech":  {"dept-be"},
	}

	makeSubj := func(uid string, role types.TenantRole, depts []*types.UserDepartment, rank *int, tags, groups []string) *SubjectContext {
		s := &SubjectContext{
			TenantID:             10000,
			UserID:               uid,
			TenantRole:           role,
			DirectDeptIDs:        map[string]struct{}{},
			AllAncestorDeptIDs:   map[string]struct{}{},
			LeaderDeptSubtreeIDs: map[string]struct{}{},
			RankLevel:            rank,
			IdentityTagIDs:       map[string]struct{}{},
			GroupIDs:             map[string]struct{}{},
		}
		populateSubjectDepts(s, depts, parentMap, childrenMap)
		for _, t := range tags {
			s.IdentityTagIDs[t] = struct{}{}
		}
		for _, g := range groups {
			s.GroupIDs[g] = struct{}{}
		}
		return s
	}

	owner = makeSubj("u-owner", types.TenantRoleOwner, []*types.UserDepartment{
		{UserID: "u-owner", DepartmentID: "dept-root", IsPrimary: true},
	}, intPtr(60), []string{"tag-regular"}, nil)

	salesLeader = makeSubj("u-sales-lead", types.TenantRoleContributor, []*types.UserDepartment{
		{UserID: "u-sales-lead", DepartmentID: "dept-sales", IsPrimary: true, IsLeader: true},
	}, intPtr(40), []string{"tag-regular"}, nil)

	salesStaff = makeSubj("u-sales-1", types.TenantRoleViewer, []*types.UserDepartment{
		{UserID: "u-sales-1", DepartmentID: "dept-sales", IsPrimary: true},
	}, intPtr(20), []string{"tag-regular"}, []string{"grp-project-a"})

	techStaff = makeSubj("u-tech-1", types.TenantRoleContributor, []*types.UserDepartment{
		{UserID: "u-tech-1", DepartmentID: "dept-be", IsPrimary: true},
	}, intPtr(20), []string{"tag-regular"}, []string{"grp-project-a"})

	contractor = makeSubj("u-outsource", types.TenantRoleViewer, []*types.UserDepartment{
		{UserID: "u-outsource", DepartmentID: "dept-be", IsPrimary: true},
	}, intPtr(10), []string{"tag-contractor"}, nil)

	return
}

func TestEvaluateDocumentRules_PrecedenceAndCombinations(t *testing.T) {
	owner, salesLeader, salesStaff, techStaff, contractor := buildTestSubjects()
	kb := &types.KnowledgeBase{
		ID:                "kb-sales",
		TenantID:          10000,
		CreatorID:         "u-sales-lead",
		OwnerDepartmentID: strPtr("dept-sales"),
		ACLEnabled:        true,
	}

	rules := []*types.ResourceACLRule{
		// Sales dept gets download; Tech dept denied at KB; Project A group gets view on a specific doc;
		// Contractors explicitly denied at folder level.
		{
			ResourceType:    types.ACLResourceKB,
			KnowledgeBaseID: kb.ID,
			Effect:          types.ACLEffectAllow,
			Permission:      types.ACLPermDownload,
			Conditions: types.ACLConditions{
				DepartmentIDs: []string{"dept-sales"},
			},
		},
		{
			ResourceType:    types.ACLResourceFolder,
			KnowledgeBaseID: kb.ID,
			FolderPath:      "报价/高管审批",
			Effect:          types.ACLEffectDeny,
			Permission:      types.ACLPermNone,
			Conditions: types.ACLConditions{
				RankOp:    "eq",
				RankLevel: intPtr(20),
			},
		},
		{
			ResourceType:    types.ACLResourceKnowledge,
			KnowledgeBaseID: kb.ID,
			KnowledgeID:     "doc-shared-to-tech",
			Effect:          types.ACLEffectAllow,
			Permission:      types.ACLPermView,
			Conditions: types.ACLConditions{
				GroupIDs: []string{"grp-project-a"},
			},
		},
		{
			ResourceType:    types.ACLResourceKB,
			KnowledgeBaseID: kb.ID,
			Effect:          types.ACLEffectDeny,
			Permission:      types.ACLPermNone,
			Conditions: types.ACLConditions{
				IdentityTagIDs: []string{"tag-contractor"},
			},
		},
	}

	// Owner & Sales Leader (creator + dept leader) get manage
	if perm, _ := evaluateDocumentRules(owner, kb, rules, "报价/高管审批", "doc-1"); perm != types.ACLPermManage {
		t.Fatalf("expected owner manage, got %s", perm)
	}
	if perm, _ := evaluateDocumentRules(salesLeader, kb, rules, "报价/高管审批", "doc-1"); perm != types.ACLPermManage {
		t.Fatalf("expected salesLeader manage, got %s", perm)
	}

	// Sales staff (rank 20) gets download in normal folder, but denied in 报价/高管审批
	if perm, _ := evaluateDocumentRules(salesStaff, kb, rules, "报价/普通", "doc-2"); perm != types.ACLPermDownload {
		t.Fatalf("expected salesStaff download, got %s", perm)
	}
	if perm, _ := evaluateDocumentRules(salesStaff, kb, rules, "报价/高管审批/2026", "doc-3"); perm != types.ACLPermNone {
		t.Fatalf("expected salesStaff denied in subfolder, got %s", perm)
	}

	// Tech staff has NO KB access, but gets view on doc-shared-to-tech via group exception
	if perm, _ := evaluateDocumentRules(techStaff, kb, rules, "报价/普通", "doc-2"); perm != types.ACLPermNone {
		t.Fatalf("expected techStaff none on doc-2, got %s", perm)
	}
	if perm, _ := evaluateDocumentRules(techStaff, kb, rules, "报价/普通", "doc-shared-to-tech"); perm != types.ACLPermView {
		t.Fatalf("expected techStaff view on doc-shared-to-tech, got %s", perm)
	}

	// Contractor has KB-level deny; even if added to group or child allow, parent explicit deny wins
	contractor.GroupIDs["grp-project-a"] = struct{}{}
	if perm, _ := evaluateDocumentRules(contractor, kb, rules, "报价/普通", "doc-shared-to-tech"); perm != types.ACLPermNone {
		t.Fatalf("expected contractor denied despite group, got %s", perm)
	}
}

func TestMatchesCondition_SubDeptsAndAndLogic(t *testing.T) {
	_, _, salesStaff, techStaff, _ := buildTestSubjects()

	// Ancestor dept with IncludeSubDepartments=true matches techStaff (in dept-be under dept-tech)
	condSub := types.ACLConditions{
		DepartmentIDs:         []string{"dept-tech"},
		IncludeSubDepartments: true,
		RankOp:                "gte",
		RankLevel:             intPtr(20),
	}
	if !MatchesCondition(techStaff, condSub) {
		t.Fatalf("expected techStaff in dept-be to match dept-tech with IncludeSubDepartments=true")
	}

	// Same rule with IncludeSubDepartments=false does NOT match dept-be
	condDirect := condSub
	condDirect.IncludeSubDepartments = false
	if MatchesCondition(techStaff, condDirect) {
		t.Fatalf("expected techStaff in dept-be NOT to match dept-tech direct")
	}

	// Rank gte 30 excludes rank 20
	condRankHigh := types.ACLConditions{
		DepartmentIDs:         []string{"dept-sales"},
		IncludeSubDepartments: true,
		RankOp:                "gte",
		RankLevel:             intPtr(30),
	}
	if MatchesCondition(salesStaff, condRankHigh) {
		t.Fatalf("expected salesStaff rank 20 NOT to match gte 30")
	}
}

type mockACLRepo struct {
	depts      []*types.Department
	userDepts  []*types.UserDepartment
	userTags   []*types.UserIdentityTag
	groupUsers []*types.UserGroupMember
	profiles   []*types.OrgMemberView
	docs       map[string][]types.DocumentScopeEntry
	rules      []*types.ResourceACLRule
}

func (m *mockACLRepo) CreateDepartment(context.Context, *types.Department) error { return nil }
func (m *mockACLRepo) GetDepartmentByID(_ context.Context, _ uint64, id string) (*types.Department, error) {
	for _, d := range m.depts {
		if d.ID == id {
			return d, nil
		}
	}
	return nil, nil
}
func (m *mockACLRepo) ListDepartments(context.Context, uint64) ([]*types.Department, error) {
	return m.depts, nil
}
func (m *mockACLRepo) UpdateDepartment(context.Context, *types.Department) error       { return nil }
func (m *mockACLRepo) DeleteDepartment(context.Context, uint64, string) error         { return nil }
func (m *mockACLRepo) CountChildDepartments(context.Context, uint64, string) (int64, error) {
	return 0, nil
}
func (m *mockACLRepo) ListUserDepartmentsByTenant(context.Context, uint64) ([]*types.UserDepartment, error) {
	return m.userDepts, nil
}
func (m *mockACLRepo) ListUserDepartmentsByUser(_ context.Context, _ uint64, userID string) ([]*types.UserDepartment, error) {
	var out []*types.UserDepartment
	for _, ud := range m.userDepts {
		if ud.UserID == userID {
			out = append(out, ud)
		}
	}
	return out, nil
}
func (m *mockACLRepo) ReplaceUserDepartments(context.Context, uint64, string, []*types.UserDepartment) error {
	return nil
}
func (m *mockACLRepo) CreateRank(context.Context, *types.Rank) error                  { return nil }
func (m *mockACLRepo) GetRankByID(context.Context, uint64, string) (*types.Rank, error) { return nil, nil }
func (m *mockACLRepo) ListRanks(context.Context, uint64) ([]*types.Rank, error)        { return nil, nil }
func (m *mockACLRepo) UpdateRank(context.Context, *types.Rank) error                  { return nil }
func (m *mockACLRepo) DeleteRank(context.Context, uint64, string) error                { return nil }
func (m *mockACLRepo) UpdateUserRank(context.Context, uint64, string, *string) error   { return nil }
func (m *mockACLRepo) CreateIdentityTag(context.Context, *types.IdentityTag) error     { return nil }
func (m *mockACLRepo) GetIdentityTagByID(context.Context, uint64, string) (*types.IdentityTag, error) {
	return nil, nil
}
func (m *mockACLRepo) ListIdentityTags(context.Context, uint64) ([]*types.IdentityTag, error) {
	return nil, nil
}
func (m *mockACLRepo) UpdateIdentityTag(context.Context, *types.IdentityTag) error { return nil }
func (m *mockACLRepo) DeleteIdentityTag(context.Context, uint64, string) error       { return nil }
func (m *mockACLRepo) ListUserIdentityTagsByTenant(context.Context, uint64) ([]*types.UserIdentityTag, error) {
	return m.userTags, nil
}
func (m *mockACLRepo) ListUserIdentityTagsByUser(_ context.Context, _ uint64, userID string) ([]*types.UserIdentityTag, error) {
	var out []*types.UserIdentityTag
	for _, ut := range m.userTags {
		if ut.UserID == userID {
			out = append(out, ut)
		}
	}
	return out, nil
}
func (m *mockACLRepo) ReplaceUserIdentityTags(context.Context, uint64, string, []string) error {
	return nil
}
func (m *mockACLRepo) CreateUserGroup(context.Context, *types.UserGroup) error { return nil }
func (m *mockACLRepo) GetUserGroupByID(context.Context, uint64, string) (*types.UserGroup, error) {
	return nil, nil
}
func (m *mockACLRepo) ListUserGroups(context.Context, uint64) ([]*types.UserGroup, error) {
	return nil, nil
}
func (m *mockACLRepo) UpdateUserGroup(context.Context, *types.UserGroup) error { return nil }
func (m *mockACLRepo) DeleteUserGroup(context.Context, uint64, string) error       { return nil }
func (m *mockACLRepo) ListUserGroupMembersByTenant(context.Context, uint64) ([]*types.UserGroupMember, error) {
	return m.groupUsers, nil
}
func (m *mockACLRepo) ListUserGroupIDsByUser(_ context.Context, _ uint64, userID string) ([]string, error) {
	var out []string
	for _, gm := range m.groupUsers {
		if gm.UserID == userID {
			out = append(out, gm.GroupID)
		}
	}
	return out, nil
}
func (m *mockACLRepo) ReplaceUserGroupMembers(context.Context, uint64, string, []string) error {
	return nil
}
func (m *mockACLRepo) ListActiveTenantMemberProfiles(context.Context, uint64) ([]*types.OrgMemberView, error) {
	return m.profiles, nil
}
func (m *mockACLRepo) ListDocumentScopeEntriesByKB(_ context.Context, _ uint64, kbID string, filterIDs []string) ([]types.DocumentScopeEntry, error) {
	all := m.docs[kbID]
	if len(filterIDs) == 0 {
		return all, nil
	}
	want := make(map[string]struct{}, len(filterIDs))
	for _, id := range filterIDs {
		want[id] = struct{}{}
	}
	var out []types.DocumentScopeEntry
	for _, d := range all {
		if _, ok := want[d.ID]; ok {
			out = append(out, d)
		}
	}
	return out, nil
}
func (m *mockACLRepo) CountDocumentsByKBIDs(context.Context, uint64, []string) (map[string]int64, error) {
	return map[string]int64{}, nil
}
func (m *mockACLRepo) ListRulesByTarget(context.Context, uint64, types.ACLTarget) ([]*types.ResourceACLRule, error) {
	return nil, nil
}
func (m *mockACLRepo) ListRulesByKB(_ context.Context, _ uint64, kbID string) ([]*types.ResourceACLRule, error) {
	var out []*types.ResourceACLRule
	for _, r := range m.rules {
		if r.KnowledgeBaseID == kbID {
			out = append(out, r)
		}
	}
	return out, nil
}
func (m *mockACLRepo) ListRulesByKBIDs(_ context.Context, _ uint64, kbIDs []string) ([]*types.ResourceACLRule, error) {
	want := make(map[string]struct{}, len(kbIDs))
	for _, id := range kbIDs {
		want[id] = struct{}{}
	}
	var out []*types.ResourceACLRule
	for _, r := range m.rules {
		if _, ok := want[r.KnowledgeBaseID]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}
func (m *mockACLRepo) ReplaceRulesForTarget(context.Context, uint64, types.ACLTarget, []*types.ResourceACLRule) error {
	return nil
}
func (m *mockACLRepo) RenameFolderACLPaths(context.Context, uint64, string, string, string) error {
	return nil
}
func (m *mockACLRepo) DeleteRulesByKB(context.Context, uint64, string) error              { return nil }
func (m *mockACLRepo) DeleteRulesByKnowledge(context.Context, uint64, string, string) error { return nil }

func TestPermissionEngine_ScopeFilterAndPreview(t *testing.T) {
	repo := &mockACLRepo{
		depts: []*types.Department{
			{ID: "dept-root", TenantID: 10000, Name: "络蒙科技"},
			{ID: "dept-sales", TenantID: 10000, ParentID: strPtr("dept-root"), Name: "销售部门"},
			{ID: "dept-tech", TenantID: 10000, ParentID: strPtr("dept-root"), Name: "技术部门"},
		},
		userDepts: []*types.UserDepartment{
			{UserID: "u-admin", DepartmentID: "dept-root", IsPrimary: true},
			{UserID: "u-sales-lead", DepartmentID: "dept-sales", IsPrimary: true, IsLeader: true},
			{UserID: "u-tech", DepartmentID: "dept-tech", IsPrimary: true},
		},
		userTags: []*types.UserIdentityTag{
			{UserID: "u-outsource", TagID: "tag-contractor"},
		},
		profiles: []*types.OrgMemberView{
			{
				UserID: "u-admin", Username: "Boss", TenantRole: types.TenantRoleOwner,
				RankLevel: intPtr(60), RankName: "总经理",
				Departments: []types.OrgMemberDepartmentInfo{{DepartmentID: "dept-root", DepartmentName: "络蒙科技", IsPrimary: true}},
			},
			{
				UserID: "u-sales-lead", Username: "SalesLead", TenantRole: types.TenantRoleContributor,
				RankLevel: intPtr(40), RankName: "经理",
				Departments: []types.OrgMemberDepartmentInfo{{DepartmentID: "dept-sales", DepartmentName: "销售部门", IsPrimary: true, IsLeader: true}},
			},
			{
				UserID: "u-tech", Username: "TechUser", TenantRole: types.TenantRoleContributor,
				RankLevel: intPtr(20), RankName: "专员",
				Departments: []types.OrgMemberDepartmentInfo{{DepartmentID: "dept-tech", DepartmentName: "技术部门", IsPrimary: true}},
			},
			{
				UserID: "u-outsource", Username: "Outsource", TenantRole: types.TenantRoleViewer,
				RankLevel: intPtr(10), RankName: "外包",
				IdentityTags: []types.IdentityTag{{ID: "tag-contractor", Name: "外包"}},
			},
		},
		docs: map[string][]types.DocumentScopeEntry{
			"kb-all": {
				{ID: "d1", FolderPath: "公开"},
				{ID: "d2", FolderPath: "公开"},
				{ID: "d3", FolderPath: "公开"},
				{ID: "d4", FolderPath: "薪资"},
			},
			"kb-sales": {
				{ID: "s1", FolderPath: "客户报价"},
				{ID: "s2", FolderPath: "技术对接"},
			},
		},
		rules: []*types.ResourceACLRule{
			// kb-all: all members download, except 薪资 folder denies rank < 40 (here tech/outsource)
			{
				ResourceType: types.ACLResourceKB, KnowledgeBaseID: "kb-all",
				Effect: types.ACLEffectAllow, Permission: types.ACLPermDownload,
				Conditions: types.ACLConditions{AllMembers: true},
			},
			{
				ResourceType: types.ACLResourceFolder, KnowledgeBaseID: "kb-all", FolderPath: "薪资",
				Effect: types.ACLEffectDeny, Permission: types.ACLPermNone,
				Conditions: types.ACLConditions{DepartmentIDs: []string{"dept-tech"}},
			},
			{
				ResourceType: types.ACLResourceFolder, KnowledgeBaseID: "kb-all", FolderPath: "薪资",
				Effect: types.ACLEffectDeny, Permission: types.ACLPermNone,
				Conditions: types.ACLConditions{IdentityTagIDs: []string{"tag-contractor"}},
			},
			// kb-sales: sales dept only, plus single doc s2 granted view to u-tech
			{
				ResourceType: types.ACLResourceKB, KnowledgeBaseID: "kb-sales",
				Effect: types.ACLEffectAllow, Permission: types.ACLPermDownload,
				Conditions: types.ACLConditions{DepartmentIDs: []string{"dept-sales"}},
			},
			{
				ResourceType: types.ACLResourceKnowledge, KnowledgeBaseID: "kb-sales", KnowledgeID: "s2",
				Effect: types.ACLEffectAllow, Permission: types.ACLPermView,
				Conditions: types.ACLConditions{UserIDs: []string{"u-tech"}},
			},
		},
	}

	engine := NewPermissionEngine(repo, nil, nil)

	kbAll := &types.KnowledgeBase{ID: "kb-all", TenantID: 10000, KnowledgeCount: 4, ACLEnabled: true}
	kbSales := &types.KnowledgeBase{ID: "kb-sales", TenantID: 10000, OwnerDepartmentID: strPtr("dept-sales"), KnowledgeCount: 2, ACLEnabled: true}

	techCtx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 10000, UserID: "u-tech", Role: types.TenantRoleContributor,
	})

	visible, err := engine.FilterVisibleKBs(techCtx, []*types.KnowledgeBase{kbAll, kbSales})
	if err != nil {
		t.Fatalf("FilterVisibleKBs error: %v", err)
	}
	if len(visible) != 2 {
		t.Fatalf("expected 2 visible KBs (1 full+exclude, 1 partial), got %d", len(visible))
	}
	if visible[0].KnowledgeCount != 3 || visible[0].IsPartialAccess {
		t.Fatalf("expected kb-all count 3 non-partial, got count=%d partial=%v", visible[0].KnowledgeCount, visible[0].IsPartialAccess)
	}
	if !visible[1].IsPartialAccess || visible[1].KnowledgeCount != 1 || visible[1].MyPermission != types.ACLPermView {
		t.Fatalf("expected kb-sales partial=true count=1 perm=view, got %+v", visible[1])
	}

	scopes, err := engine.ResolveSearchScope(techCtx, []*types.KnowledgeBase{kbAll, kbSales}, nil)
	if err != nil {
		t.Fatalf("ResolveSearchScope error: %v", err)
	}
	if scopes["kb-all"].Mode != types.SearchScopeExclude || len(scopes["kb-all"].ExcludedKnowledgeIDs) != 1 || scopes["kb-all"].ExcludedKnowledgeIDs[0] != "d4" {
		t.Fatalf("expected kb-all SearchScopeExclude [d4], got %+v", scopes["kb-all"])
	}
	if scopes["kb-sales"].Mode != types.SearchScopeInclude || len(scopes["kb-sales"].AllowedKnowledgeIDs) != 1 || scopes["kb-sales"].AllowedKnowledgeIDs[0] != "s2" {
		t.Fatalf("expected kb-sales SearchScopeInclude [s2], got %+v", scopes["kb-sales"])
	}

	// Sales leader (delegated dept leader on owner_department_id=dept-sales) can preview kb-sales
	salesLeadCtx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 10000, UserID: "u-sales-lead", Role: types.TenantRoleContributor,
	})
	preview, err := engine.PreviewEffectiveMembers(salesLeadCtx, kbSales, types.ACLTarget{
		ResourceType: types.ACLResourceKB, KnowledgeBaseID: "kb-sales",
	}, nil, false, nil, false)
	if err != nil {
		t.Fatalf("PreviewEffectiveMembers error: %v", err)
	}
	if len(preview.AllowedMembers) != 2 {
		t.Fatalf("expected 2 allowed members on whole kb-sales (Boss + SalesLead), got %d", len(preview.AllowedMembers))
	}
}

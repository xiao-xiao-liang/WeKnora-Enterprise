import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  ancestorFolderPaths,
  buildDeptIndex,
  buildDeptTreeSelectOptions,
  computeDeptMemberCounts,
  computeUnmatchedMembers,
  detectKbPresetMode,
  draftToRule,
  expandSingleDimensionRule,
  filterDeptTreeByKeyword,
  getInitials,
  isCompositeDraftRule,
  isMigrationBackfillNote,
  ruleToDraft,
  splitGlobalAllMembersRule,
  stripLeaderSuffix,
  validateDraftRule,
} from './enterpriseAcl.ts';
import type { Department, OrgMemberView, ResourceACLRule } from '@/api/enterprise-acl';

const sampleDepts: Department[] = [
  { id: 'root', tenant_id: 1, parent_id: null, name: '总部', sort_order: 1 },
  { id: 'tech', tenant_id: 1, parent_id: 'root', name: '技术部', sort_order: 1 },
  { id: 'fe', tenant_id: 1, parent_id: 'tech', name: '前端组', sort_order: 1 },
  { id: 'hr', tenant_id: 1, parent_id: 'root', name: '人事部', sort_order: 2 },
];

const sampleTree: Department[] = [
  {
    ...sampleDepts[0],
    children: [
      {
        ...sampleDepts[1],
        children: [{ ...sampleDepts[2], children: [] }],
      },
      { ...sampleDepts[3], children: [] },
    ],
  },
];

const sampleMembers: OrgMemberView[] = [
  {
    user_id: 'u1',
    username: 'Alice',
    email: 'alice@example.com',
    tenant_role: 'admin',
    departments: [
      { department_id: 'tech', department_name: '技术部', is_primary: true, is_leader: true },
      { department_id: 'fe', department_name: '前端组', is_primary: false, is_leader: false },
    ],
    identity_tags: [],
    group_ids: [],
  },
  {
    user_id: 'u2',
    username: 'Bob',
    email: 'bob@example.com',
    tenant_role: 'member',
    departments: [
      { department_id: 'fe', department_name: '前端组', is_primary: true, is_leader: false },
    ],
    identity_tags: [],
    group_ids: [],
  },
  {
    user_id: 'u3',
    username: 'Charlie',
    email: 'charlie@example.com',
    tenant_role: 'member',
    departments: [],
    identity_tags: [],
    group_ids: [],
  },
];

test('buildDeptIndex computes paths, ancestors, descendants and guards cycles', () => {
  const idx = buildDeptIndex(sampleTree, sampleDepts);
  assert.equal(idx.pathMap.get('fe'), '总部 / 技术部 / 前端组');
  assert.deepEqual(idx.ancestorIdsMap.get('fe'), ['root', 'tech']);
  assert.deepEqual([...(idx.descendantIdsMap.get('root') || [])].sort(), ['fe', 'hr', 'tech']);

  // Fallback from flat list with cycle guard
  const cyclicFlat: Department[] = [
    { id: 'a', tenant_id: 1, parent_id: 'b', name: 'A', sort_order: 1 },
    { id: 'b', tenant_id: 1, parent_id: 'a', name: 'B', sort_order: 2 },
  ];
  const cyclicIdx = buildDeptIndex([], cyclicFlat);
  assert.equal(cyclicIdx.byId.size, 2);
});

test('computeDeptMemberCounts deduplicates users belonging to both parent and child departments', () => {
  const { directCountByDept, subtreeCountByDept } = computeDeptMemberCounts(sampleDepts, sampleMembers);
  assert.equal(directCountByDept.root, 0);
  assert.equal(directCountByDept.tech, 1);
  assert.equal(directCountByDept.fe, 2);
  assert.equal(subtreeCountByDept.tech, 2);
  assert.equal(subtreeCountByDept.root, 2);
  assert.equal(subtreeCountByDept.hr, 0);
});

test('filterDeptTreeByKeyword reveals matched nodes and ancestors', () => {
  const { matchedIds, visibleIds } = filterDeptTreeByKeyword(sampleTree, '前端');
  assert.deepEqual([...matchedIds], ['fe']);
  assert.deepEqual([...visibleIds].sort(), ['fe', 'root', 'tech']);
});

test('buildDeptTreeSelectOptions marks disabled subtrees', () => {
  const opts = buildDeptTreeSelectOptions(sampleTree, new Set(['tech', 'fe']));
  assert.equal(opts[0].disabled, false);
  assert.equal(opts[0].children?.[0].disabled, true);
  assert.equal(opts[0].children?.[0].children?.[0].disabled, true);
  assert.equal(opts[0].children?.[1].disabled, false);
});

test('getInitials handles English and CJK names', () => {
  assert.equal(getInitials('Cai Xun'), 'CX');
  assert.equal(getInitials('张三'), '张三');
  assert.equal(getInitials('xiaoxiaoliang'), 'XI');
  assert.equal(getInitials(''), '?');
});

test('ruleToDraft and draftToRule preserve composite AND conditions without data loss', () => {
  const compositeRule: ResourceACLRule = {
    effect: 'allow',
    permission: 'edit',
    conditions: {
      department_ids: ['tech'],
      include_sub_departments: true,
      rank_op: 'gte',
      rank_level: 3,
      identity_tag_ids: ['tag-1'],
    },
    note: 'Tech leads',
  };
  const draft = ruleToDraft(compositeRule, 1);
  assert.deepEqual(draft.activeDimensions, ['department', 'rank', 'identity_tag']);
  assert.equal(draft.showNote, true);

  const roundTrip = draftToRule(draft);
  assert.deepEqual(roundTrip, {
    effect: 'allow',
    permission: 'edit',
    conditions: {
      department_ids: ['tech'],
      include_sub_departments: true,
      rank_op: 'gte',
      rank_level: 3,
      identity_tag_ids: ['tag-1'],
    },
    note: 'Tech leads',
  });
});

test('ruleToDraft hides migration backfill note in showNote flag', () => {
  const rule: ResourceACLRule = {
    effect: 'allow',
    permission: 'download',
    conditions: { all_members: true },
    note: 'Migration backfill: preserve existing workspace visibility',
  };
  assert.equal(isMigrationBackfillNote(rule.note), true);
  const draft = ruleToDraft(rule, 2);
  assert.equal(draft.showNote, false);
});

test('validateDraftRule catches incomplete rule dimensions', () => {
  const badDept = ruleToDraft({ effect: 'allow', permission: 'view', conditions: {} }, 1);
  assert.equal(validateDraftRule(badDept), 'empty_department');

  const validAll = ruleToDraft(
    { effect: 'allow', permission: 'view', conditions: { all_members: true } },
    2,
  );
  assert.equal(validateDraftRule(validAll), null);

  const badRank = ruleToDraft(
    {
      effect: 'allow',
      permission: 'view',
      conditions: { department_ids: ['tech'], include_sub_departments: true },
    },
    3,
  );
  badRank.activeDimensions.push('rank');
  assert.equal(validateDraftRule(badRank), 'empty_rank');
});

test('detectKbPresetMode recognizes private, owner_dept, all_members and custom', () => {
  assert.equal(detectKbPresetMode([], 'tech'), 'private');
  assert.equal(
    detectKbPresetMode(
      [{ effect: 'allow', permission: 'download', conditions: { all_members: true } }],
      'tech',
    ),
    'all_members',
  );
  assert.equal(
    detectKbPresetMode(
      [
        {
          effect: 'allow',
          permission: 'edit',
          conditions: { department_ids: ['tech'], include_sub_departments: true },
        },
      ],
      'tech',
    ),
    'owner_dept',
  );
  assert.equal(
    detectKbPresetMode(
      [
        {
          effect: 'allow',
          permission: 'view',
          conditions: { department_ids: ['tech'], rank_op: 'gte', rank_level: 2 },
        },
      ],
      'tech',
    ),
    'custom',
  );
});

test('ancestorFolderPaths, computeUnmatchedMembers, and stripLeaderSuffix work as expected', () => {
  assert.deepEqual(ancestorFolderPaths('A/B/C', true), ['A', 'A/B', 'A/B/C']);
  assert.deepEqual(ancestorFolderPaths('A/B/C', false), ['A', 'A/B']);
  assert.deepEqual(ancestorFolderPaths('', false), []);

  const unmatched = computeUnmatchedMembers(sampleMembers, {
    allowed_members: [
      {
        user_id: 'u1',
        username: 'Alice',
        email: 'alice@example.com',
        department_names: ['技术部 (Leader)'],
        permission: 'manage',
        source: 'dept_leader',
      },
    ],
    denied_members: [
      {
        user_id: 'u2',
        username: 'Bob',
        email: 'bob@example.com',
        department_names: ['前端组'],
        permission: 'none',
        source: 'denied',
      },
    ],
  });
  assert.deepEqual(
    unmatched.map((m) => m.user_id),
    ['u3'],
  );

  assert.deepEqual(stripLeaderSuffix('技术部 (Leader)'), { name: '技术部', isLeader: true });
  assert.deepEqual(stripLeaderSuffix('前端组'), { name: '前端组', isLeader: false });
});

test('splitGlobalAllMembersRule separates non-manage all_members allow rule and keeps others', () => {
  const rules: ResourceACLRule[] = [
    { effect: 'allow', permission: 'download', conditions: { all_members: true }, note: 'backfill' },
    { effect: 'allow', permission: 'edit', conditions: { department_ids: ['tech'] } },
    { effect: 'deny', permission: 'none', conditions: { identity_tag_ids: ['intern'] } },
  ];
  const split = splitGlobalAllMembersRule(rules, true);
  assert.equal(split.globalScopeMode, 'all_members');
  assert.equal(split.globalScopePerm, 'download');
  assert.equal(split.globalScopeNote, 'backfill');
  assert.equal(split.restRules.length, 2);

  // Disabled for folder/doc
  const folderSplit = splitGlobalAllMembersRule(rules, false);
  assert.equal(folderSplit.globalScopeMode, 'restricted');
  assert.equal(folderSplit.restRules.length, 3);
});

test('expandSingleDimensionRule splits multi-id single dimension rules and preserves composite rules', () => {
  let k = 1;
  const nextKey = () => k++;

  const multiDept: ResourceACLRule = {
    effect: 'allow',
    permission: 'view',
    conditions: { department_ids: ['tech', 'hr'], include_sub_departments: false },
  };
  const expanded = expandSingleDimensionRule(multiDept, nextKey);
  assert.equal(expanded.length, 2);
  assert.deepEqual(expanded[0].departmentIds, ['tech']);
  assert.deepEqual(expanded[1].departmentIds, ['hr']);
  assert.equal(expanded[1].includeSubDepartments, false);
  assert.equal(isCompositeDraftRule(expanded[0]), false);

  const composite: ResourceACLRule = {
    effect: 'allow',
    permission: 'edit',
    conditions: { department_ids: ['tech', 'hr'], rank_op: 'gte', rank_level: 3 },
  };
  const compExpanded = expandSingleDimensionRule(composite, nextKey);
  assert.equal(compExpanded.length, 1);
  assert.equal(isCompositeDraftRule(compExpanded[0]), true);
  assert.deepEqual(compExpanded[0].departmentIds, ['tech', 'hr']);
});

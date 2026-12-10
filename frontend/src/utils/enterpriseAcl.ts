import type {
  ACLConditions,
  ACLEffect,
  ACLPermission,
  Department,
  EffectiveMembersPreview,
  OrgMemberView,
  ResourceACLRule,
} from '@/api/enterprise-acl';

export type ACLDimension = 'all_members' | 'department' | 'rank' | 'identity_tag' | 'group' | 'user';
export type KbPresetMode = 'private' | 'owner_dept' | 'all_members' | 'custom';

export interface DeptIndex {
  byId: Map<string, Department>;
  childrenMap: Map<string, Department[]>;
  depthMap: Map<string, number>;
  pathMap: Map<string, string>;
  ancestorIdsMap: Map<string, string[]>;
  descendantIdsMap: Map<string, Set<string>>;
  roots: Department[];
}

export interface DeptTreeSelectOption {
  value: string;
  label: string;
  disabled?: boolean;
  children?: DeptTreeSelectOption[];
}

export interface DraftRuleRow {
  key: number;
  allMembers: boolean;
  departmentIds: string[];
  includeSubDepartments: boolean;
  rankOp: '' | 'eq' | 'gte';
  rankLevel: number | null;
  identityTagIds: string[];
  groupIds: string[];
  userIds: string[];
  activeDimensions: ACLDimension[];
  effect: ACLEffect;
  permission: ACLPermission;
  note: string;
  showNote: boolean;
}

export const MIGRATION_BACKFILL_NOTE = 'Migration backfill: preserve existing workspace visibility';

/**
 * 构建部门树索引：按层级展开路径、祖先链、子孙集合，支持仅传入 flat 列表时的兜底重建。
 */
export function buildDeptIndex(tree: Department[], flat: Department[]): DeptIndex {
  const byId = new Map<string, Department>();
  const childrenMap = new Map<string, Department[]>();
  const depthMap = new Map<string, number>();
  const pathMap = new Map<string, string>();
  const ancestorIdsMap = new Map<string, string[]>();
  const descendantIdsMap = new Map<string, Set<string>>();

  for (const d of flat) {
    byId.set(d.id, d);
  }

  const walkAdd = (nodes: Department[]) => {
    for (const node of nodes) {
      if (!byId.has(node.id)) byId.set(node.id, node);
      if (node.children?.length) walkAdd(node.children);
    }
  };
  walkAdd(tree);

  let roots: Department[] = tree;
  if (roots.length === 0 && flat.length > 0) {
    const builtChildren = new Map<string, Department[]>();
    const builtRoots: Department[] = [];
    const sorted = [...flat].sort((a, b) => (a.sort_order ?? 0) - (b.sort_order ?? 0));
    for (const d of sorted) {
      const cloned: Department = { ...d, children: [] };
      byId.set(d.id, cloned);
    }
    for (const d of sorted) {
      const node = byId.get(d.id)!;
      if (d.parent_id && byId.has(d.parent_id) && d.parent_id !== d.id) {
        const arr = builtChildren.get(d.parent_id) || [];
        arr.push(node);
        builtChildren.set(d.parent_id, arr);
      } else {
        builtRoots.push(node);
      }
    }
    for (const [pid, list] of builtChildren.entries()) {
      const p = byId.get(pid);
      if (p) p.children = list;
    }
    roots = builtRoots;
  }

  const walkIndex = (
    nodes: Department[],
    depth: number,
    ancestorIds: string[],
    ancestorNames: string[],
    visited: Set<string>,
  ) => {
    for (const node of nodes) {
      if (visited.has(node.id)) continue;
      const nextVisited = new Set(visited);
      nextVisited.add(node.id);

      const children = node.children || [];
      childrenMap.set(node.id, children);
      depthMap.set(node.id, depth);
      ancestorIdsMap.set(node.id, ancestorIds);
      const currentNames = [...ancestorNames, node.name];
      pathMap.set(node.id, currentNames.join(' / '));

      const desc = new Set<string>();
      descendantIdsMap.set(node.id, desc);

      if (children.length > 0) {
        walkIndex(children, depth + 1, [...ancestorIds, node.id], currentNames, nextVisited);
        for (const child of children) {
          desc.add(child.id);
          const childDesc = descendantIdsMap.get(child.id);
          if (childDesc) {
            for (const cid of childDesc) desc.add(cid);
          }
        }
      }
    }
  };

  walkIndex(roots, 0, [], [], new Set());

  return {
    byId,
    childrenMap,
    depthMap,
    pathMap,
    ancestorIdsMap,
    descendantIdsMap,
    roots,
  };
}

/**
 * 计算每个部门的直属去重人数与含所有子部门的去重人数。
 */
export function computeDeptMemberCounts(
  flat: Department[],
  members: OrgMemberView[],
): {
  directCountByDept: Record<string, number>;
  subtreeCountByDept: Record<string, number>;
} {
  const index = buildDeptIndex([], flat);
  const directUsers = new Map<string, Set<string>>();
  const subtreeUsers = new Map<string, Set<string>>();

  for (const d of flat) {
    directUsers.set(d.id, new Set<string>());
    subtreeUsers.set(d.id, new Set<string>());
  }

  for (const m of members) {
    for (const assign of m.departments || []) {
      const did = assign.department_id;
      if (!did) continue;
      if (!directUsers.has(did)) directUsers.set(did, new Set<string>());
      directUsers.get(did)!.add(m.user_id);

      if (!subtreeUsers.has(did)) subtreeUsers.set(did, new Set<string>());
      subtreeUsers.get(did)!.add(m.user_id);

      const ancestors = index.ancestorIdsMap.get(did) || [];
      for (const ancId of ancestors) {
        if (!subtreeUsers.has(ancId)) subtreeUsers.set(ancId, new Set<string>());
        subtreeUsers.get(ancId)!.add(m.user_id);
      }
    }
  }

  const directCountByDept: Record<string, number> = {};
  const subtreeCountByDept: Record<string, number> = {};
  for (const [id, set] of directUsers.entries()) {
    directCountByDept[id] = set.size;
  }
  for (const [id, set] of subtreeUsers.entries()) {
    subtreeCountByDept[id] = set.size;
  }
  return { directCountByDept, subtreeCountByDept };
}

/**
 * 按关键字过滤部门树，返回命中的节点集合以及包含所有祖先的可见节点集合。
 */
export function filterDeptTreeByKeyword(
  tree: Department[],
  keyword: string,
): {
  matchedIds: Set<string>;
  visibleIds: Set<string>;
} {
  const kw = keyword.trim().toLowerCase();
  const matchedIds = new Set<string>();
  const visibleIds = new Set<string>();

  const walk = (nodes: Department[], ancestors: string[], visited: Set<string>) => {
    for (const node of nodes) {
      if (visited.has(node.id)) continue;
      const nextVisited = new Set(visited);
      nextVisited.add(node.id);

      if (!kw) {
        visibleIds.add(node.id);
      } else if (node.name.toLowerCase().includes(kw)) {
        matchedIds.add(node.id);
        visibleIds.add(node.id);
        for (const ancId of ancestors) visibleIds.add(ancId);
      }
      if (node.children?.length) {
        walk(node.children, [...ancestors, node.id], nextVisited);
      }
    }
  };

  walk(tree, [], new Set());
  return { matchedIds, visibleIds };
}

/**
 * 将部门树转换为 TDesign TreeSelect 所需的数据结构。
 */
export function buildDeptTreeSelectOptions(
  tree: Department[],
  disabledIds?: Set<string>,
): DeptTreeSelectOption[] {
  const walk = (nodes: Department[], visited: Set<string>): DeptTreeSelectOption[] => {
    const out: DeptTreeSelectOption[] = [];
    for (const node of nodes) {
      if (visited.has(node.id)) continue;
      const nextVisited = new Set(visited);
      nextVisited.add(node.id);

      const children = node.children?.length ? walk(node.children, nextVisited) : undefined;
      out.push({
        value: node.id,
        label: node.name,
        disabled: disabledIds ? disabledIds.has(node.id) : false,
        ...(children && children.length > 0 ? { children } : {}),
      });
    }
    return out;
  };
  return walk(tree, new Set());
}

/**
 * 提取成员头像 1~2 位首字符（中文取末尾 1~2 字或首字，英文取首字母）。
 */
export function getInitials(name: string): string {
  const clean = (name || '').trim();
  if (!clean) return '?';
  const words = clean.split(/[\s._-]+/).filter(Boolean);
  if (words.length >= 2 && /^[A-Za-z0-9]/.test(words[0]) && /^[A-Za-z0-9]/.test(words[1])) {
    return `${words[0][0]}${words[1][0]}`.toUpperCase();
  }
  const firstChar = clean[0];
  if (/[\u4e00-\u9fff]/.test(firstChar)) {
    return clean.length >= 2 && /[\u4e00-\u9fff]/.test(clean[1]) ? clean.slice(0, 2) : firstChar;
  }
  return clean.slice(0, 2).toUpperCase();
}

export function isMigrationBackfillNote(note?: string): boolean {
  return (note || '').trim() === MIGRATION_BACKFILL_NOTE;
}

/**
 * 将后端规则无损转换为前端草稿行，保留全部已激活的条件维度（AND 逻辑）。
 */
export function ruleToDraft(rule: ResourceACLRule, key: number): DraftRuleRow {
  const c: ACLConditions = rule.conditions || {};
  const dims: ACLDimension[] = [];

  if (c.all_members) {
    dims.push('all_members');
  } else {
    if (c.department_ids?.length) dims.push('department');
    if (c.user_ids?.length) dims.push('user');
    if (c.group_ids?.length) dims.push('group');
    if (c.rank_op && c.rank_level != null) dims.push('rank');
    if (c.identity_tag_ids?.length) dims.push('identity_tag');
  }

  if (dims.length === 0) {
    dims.push('department');
  }

  const note = rule.note || '';
  return {
    key,
    allMembers: !!c.all_members,
    departmentIds: [...(c.department_ids || [])],
    includeSubDepartments: c.include_sub_departments ?? true,
    rankOp: c.rank_op === 'eq' ? 'eq' : c.rank_op === 'gte' ? 'gte' : '',
    rankLevel: c.rank_level ?? null,
    identityTagIds: [...(c.identity_tag_ids || [])],
    groupIds: [...(c.group_ids || [])],
    userIds: [...(c.user_ids || [])],
    activeDimensions: dims,
    effect: rule.effect === 'deny' ? 'deny' : 'allow',
    permission: rule.effect === 'deny' ? 'none' : rule.permission || 'view',
    note,
    showNote: Boolean(note.trim() && !isMigrationBackfillNote(note)),
  };
}

/**
 * 将前端草稿行转换回后端 ResourceACLRule。
 */
export function draftToRule(draft: DraftRuleRow): ResourceACLRule {
  const conditions: ACLConditions = {};
  const active = new Set(draft.activeDimensions);

  if (draft.allMembers || active.has('all_members')) {
    conditions.all_members = true;
  } else {
    if (active.has('department') && draft.departmentIds.length > 0) {
      conditions.department_ids = [...draft.departmentIds];
      conditions.include_sub_departments = draft.includeSubDepartments;
    }
    if (active.has('rank') && draft.rankOp && draft.rankLevel != null) {
      conditions.rank_op = draft.rankOp;
      conditions.rank_level = draft.rankLevel;
    }
    if (active.has('identity_tag') && draft.identityTagIds.length > 0) {
      conditions.identity_tag_ids = [...draft.identityTagIds];
    }
    if (active.has('group') && draft.groupIds.length > 0) {
      conditions.group_ids = [...draft.groupIds];
    }
    if (active.has('user') && draft.userIds.length > 0) {
      conditions.user_ids = [...draft.userIds];
    }
  }

  return {
    effect: draft.effect,
    permission: draft.effect === 'deny' ? 'none' : draft.permission,
    conditions,
    note: draft.note || '',
  };
}

/**
 * 校验单条规则草稿是否填写完整，返回具体错误类型 key（有效则返回 null）。
 */
export function validateDraftRule(draft: DraftRuleRow): string | null {
  if (draft.allMembers || draft.activeDimensions.includes('all_members')) {
    return null;
  }
  if (draft.activeDimensions.length === 0) {
    return 'empty_conditions';
  }
  for (const dim of draft.activeDimensions) {
    if (dim === 'department' && draft.departmentIds.length === 0) return 'empty_department';
    if (dim === 'rank' && (!draft.rankOp || draft.rankLevel == null)) return 'empty_rank';
    if (dim === 'identity_tag' && draft.identityTagIds.length === 0) return 'empty_identity_tag';
    if (dim === 'group' && draft.groupIds.length === 0) return 'empty_group';
    if (dim === 'user' && draft.userIds.length === 0) return 'empty_user';
  }
  return null;
}

/**
 * 根据整库规则与负责部门识别当前所处的快捷权限模式。
 */
export function detectKbPresetMode(
  rules: ResourceACLRule[],
  ownerDepartmentId: string | null,
): KbPresetMode {
  if (rules.length === 0) {
    return 'private';
  }
  if (rules.length === 1) {
    const r = rules[0];
    const c = r.conditions || {};
    const hasOnlyAllMembers =
      r.effect === 'allow' &&
      !!c.all_members &&
      !c.department_ids?.length &&
      !c.user_ids?.length &&
      !c.group_ids?.length &&
      !c.identity_tag_ids?.length &&
      !c.rank_op;
    if (hasOnlyAllMembers && r.permission !== 'manage') {
      return 'all_members';
    }

    const hasOnlyOwnerDept =
      r.effect === 'allow' &&
      !!ownerDepartmentId &&
      !c.all_members &&
      c.department_ids?.length === 1 &&
      c.department_ids[0] === ownerDepartmentId &&
      (c.include_sub_departments ?? true) &&
      !c.user_ids?.length &&
      !c.group_ids?.length &&
      !c.identity_tag_ids?.length &&
      !c.rank_op;
    if (hasOnlyOwnerDept && r.permission !== 'manage') {
      return 'owner_dept';
    }
  }
  return 'custom';
}

/**
 * 拆解目录路径为按层级递增的祖先路径列表。
 * includeSelf=true 适用于文档（包含所在目录）；includeSelf=false 适用于目录（仅包含上级目录）。
 */
export function ancestorFolderPaths(folderPath?: string, includeSelf = true): string[] {
  const norm = (folderPath || '')
    .split('/')
    .map((s) => s.trim())
    .filter(Boolean);
  if (norm.length === 0) return [];
  const limit = includeSelf ? norm.length : norm.length - 1;
  const out: string[] = [];
  for (let i = 1; i <= limit; i++) {
    out.push(norm.slice(0, i).join('/'));
  }
  return out;
}

/**
 * 计算既不在允许列表也不在显式拒绝列表中的默认无权限成员。
 */
export function computeUnmatchedMembers(
  allMembers: OrgMemberView[],
  preview: EffectiveMembersPreview,
): OrgMemberView[] {
  const seen = new Set<string>();
  for (const m of preview.allowed_members || []) seen.add(m.user_id);
  for (const m of preview.denied_members || []) seen.add(m.user_id);
  return allMembers.filter((m) => !seen.has(m.user_id));
}

/**
 * 清理后端预览接口拼接的英文 " (Leader)" 后缀，便于前端统一做本地化标识。
 */
export function stripLeaderSuffix(deptLabel: string): { name: string; isLeader: boolean } {
  const suffix = ' (Leader)';
  if (deptLabel.endsWith(suffix)) {
    return {
      name: deptLabel.slice(0, -suffix.length),
      isLeader: true,
    };
  }
  return { name: deptLabel, isLeader: false };
}

export interface GlobalScopeSplitResult {
  globalScopeMode: 'all_members' | 'restricted';
  globalScopePerm: ACLPermission;
  globalScopeNote: string;
  restRules: ResourceACLRule[];
}

/**
 * 在知识库级权限配置中，提取“空间全员可访问（allow + 非 manage + 纯 all_members）”规则
 * 作为顶部的「整体可见范围」开关，其余规则保留在授权与例外清单中，确保零数据丢失。
 */
export function splitGlobalAllMembersRule(
  rules: ResourceACLRule[],
  enableGlobalCard: boolean,
): GlobalScopeSplitResult {
  if (!enableGlobalCard) {
    return {
      globalScopeMode: 'restricted',
      globalScopePerm: 'view',
      globalScopeNote: '',
      restRules: [...rules],
    };
  }

  let matchedIndex = -1;
  for (let i = 0; i < rules.length; i++) {
    const r = rules[i];
    const c = r.conditions || {};
    const isPureAllMembersAllow =
      r.effect === 'allow' &&
      r.permission !== 'manage' &&
      r.permission !== 'none' &&
      !!c.all_members &&
      !c.department_ids?.length &&
      !c.user_ids?.length &&
      !c.group_ids?.length &&
      !c.identity_tag_ids?.length &&
      !c.rank_op;
    if (isPureAllMembersAllow) {
      matchedIndex = i;
      break;
    }
  }

  if (matchedIndex === -1) {
    return {
      globalScopeMode: 'restricted',
      globalScopePerm: 'view',
      globalScopeNote: '',
      restRules: [...rules],
    };
  }

  const matched = rules[matchedIndex];
  const restRules = rules.filter((_, idx) => idx !== matchedIndex);
  return {
    globalScopeMode: 'all_members',
    globalScopePerm: matched.permission || 'view',
    globalScopeNote: matched.note || '',
    restRules,
  };
}

/**
 * 将单维度多选规则（如 department_ids: ['d1', 'd2']）拆分为等价的单对象 DraftRuleRow 列表，
 * 使授权清单呈现清晰的“一行一对象”；多维度组合规则（AND）及 all_members / rank 保持单行。
 */
export function expandSingleDimensionRule(
  rule: ResourceACLRule,
  nextKey: () => number,
): DraftRuleRow[] {
  const base = ruleToDraft(rule, nextKey());
  if (base.activeDimensions.length !== 1) {
    return [base];
  }
  const dim = base.activeDimensions[0];
  if (dim === 'department' && base.departmentIds.length > 1) {
    return base.departmentIds.map((did, idx) => ({
      ...base,
      key: idx === 0 ? base.key : nextKey(),
      departmentIds: [did],
      activeDimensions: ['department'],
    }));
  }
  if (dim === 'user' && base.userIds.length > 1) {
    return base.userIds.map((uid, idx) => ({
      ...base,
      key: idx === 0 ? base.key : nextKey(),
      userIds: [uid],
      activeDimensions: ['user'],
    }));
  }
  if (dim === 'group' && base.groupIds.length > 1) {
    return base.groupIds.map((gid, idx) => ({
      ...base,
      key: idx === 0 ? base.key : nextKey(),
      groupIds: [gid],
      activeDimensions: ['group'],
    }));
  }
  if (dim === 'identity_tag' && base.identityTagIds.length > 1) {
    return base.identityTagIds.map((tid, idx) => ({
      ...base,
      key: idx === 0 ? base.key : nextKey(),
      identityTagIds: [tid],
      activeDimensions: ['identity_tag'],
    }));
  }
  return [base];
}

/**
 * 判断规则草稿是否为多条件组合（AND）规则。
 */
export function isCompositeDraftRule(draft: DraftRuleRow): boolean {
  return draft.activeDimensions.length > 1;
}

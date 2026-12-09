import { get, post, put, del } from '@/utils/request';

export type ACLPermission = 'none' | 'view' | 'download' | 'edit' | 'manage';
export type ACLEffect = 'allow' | 'deny';
export type ACLResourceType = 'kb' | 'folder' | 'knowledge';

export interface Department {
  id: string;
  tenant_id: number;
  parent_id?: string | null;
  name: string;
  sort_order: number;
  external_id?: string;
  children?: Department[];
  member_count?: number;
}

export interface Rank {
  id: string;
  tenant_id: number;
  name: string;
  level: number;
  sort_order: number;
}

export interface IdentityTag {
  id: string;
  tenant_id: number;
  name: string;
  description?: string;
  color?: string;
}

export interface UserGroup {
  id: string;
  tenant_id: number;
  name: string;
  description?: string;
  created_by?: string;
  member_ids?: string[];
}

export interface OrgMemberDepartmentInfo {
  department_id: string;
  department_name: string;
  is_primary: boolean;
  is_leader: boolean;
}

export interface OrgMemberView {
  user_id: string;
  username: string;
  email: string;
  avatar?: string;
  tenant_role: string;
  is_system_admin?: boolean;
  rank_id?: string | null;
  rank_name?: string;
  rank_level?: number | null;
  departments: OrgMemberDepartmentInfo[];
  identity_tags: IdentityTag[];
  group_ids: string[];
}

export interface MemberDepartmentAssignment {
  department_id: string;
  is_primary: boolean;
  is_leader: boolean;
}

export interface UpdateMemberOrgProfileRequest {
  rank_id: string | null;
  departments: MemberDepartmentAssignment[];
  identity_tag_ids: string[];
}

export interface ACLConditions {
  all_members?: boolean;
  user_ids?: string[];
  department_ids?: string[];
  include_sub_departments?: boolean;
  rank_op?: '' | 'eq' | 'gte';
  rank_level?: number | null;
  identity_tag_ids?: string[];
  group_ids?: string[];
}

export interface ResourceACLRule {
  id?: string;
  tenant_id?: number;
  resource_type?: ACLResourceType;
  knowledge_base_id?: string;
  folder_path?: string;
  knowledge_id?: string;
  effect: ACLEffect;
  permission: ACLPermission;
  conditions: ACLConditions;
  note?: string;
}

export interface EffectiveMemberEntry {
  user_id: string;
  username: string;
  email: string;
  avatar?: string;
  department_names: string[];
  rank_name?: string;
  permission: ACLPermission;
  source: string;
  reason?: string;
}

export interface EffectiveMembersPreview {
  allowed_members: EffectiveMemberEntry[];
  denied_members: EffectiveMemberEntry[];
}

export interface ResourceACLRulesResponse {
  rules: ResourceACLRule[];
  owner_department_id?: string | null;
  acl_enabled?: boolean;
}

export function listDepartments() {
  return get<{ success: boolean; data: { tree: Department[]; flat: Department[] } }>('/api/v1/org/departments');
}

export function createDepartment(data: { parent_id?: string | null; name: string; sort_order?: number }) {
  return post<{ success: boolean; data: Department }>('/api/v1/org/departments', data);
}

export function updateDepartment(id: string, data: { parent_id?: string | null; name: string; sort_order?: number }) {
  return put<{ success: boolean; data: Department }>(`/api/v1/org/departments/${encodeURIComponent(id)}`, data);
}

export function deleteDepartment(id: string) {
  return del<{ success: boolean }>(`/api/v1/org/departments/${encodeURIComponent(id)}`);
}

export function listOrgMembers() {
  return get<{ success: boolean; data: OrgMemberView[] }>('/api/v1/org/members');
}

export function updateMemberOrgProfile(userId: string, data: UpdateMemberOrgProfileRequest) {
  return put<{ success: boolean; data: OrgMemberView }>(
    `/api/v1/org/members/${encodeURIComponent(userId)}/profile`,
    data,
  );
}

export function listRanks() {
  return get<{ success: boolean; data: Rank[] }>('/api/v1/org/ranks');
}

export function createRank(data: { name: string; level: number; sort_order?: number }) {
  return post<{ success: boolean; data: Rank }>('/api/v1/org/ranks', data);
}

export function updateRank(id: string, data: { name: string; level: number; sort_order?: number }) {
  return put<{ success: boolean; data: Rank }>(`/api/v1/org/ranks/${encodeURIComponent(id)}`, data);
}

export function deleteRank(id: string) {
  return del<{ success: boolean }>(`/api/v1/org/ranks/${encodeURIComponent(id)}`);
}

export function listIdentityTags() {
  return get<{ success: boolean; data: IdentityTag[] }>('/api/v1/org/identity-tags');
}

export function createIdentityTag(data: { name: string; description?: string; color?: string }) {
  return post<{ success: boolean; data: IdentityTag }>('/api/v1/org/identity-tags', data);
}

export function updateIdentityTag(id: string, data: { name: string; description?: string; color?: string }) {
  return put<{ success: boolean; data: IdentityTag }>(`/api/v1/org/identity-tags/${encodeURIComponent(id)}`, data);
}

export function deleteIdentityTag(id: string) {
  return del<{ success: boolean }>(`/api/v1/org/identity-tags/${encodeURIComponent(id)}`);
}

export function listUserGroups() {
  return get<{ success: boolean; data: UserGroup[] }>('/api/v1/org/groups');
}

export function createUserGroup(data: { name: string; description?: string; member_ids?: string[] }) {
  return post<{ success: boolean; data: UserGroup }>('/api/v1/org/groups', data);
}

export function updateUserGroup(id: string, data: { name: string; description?: string }) {
  return put<{ success: boolean; data: UserGroup }>(`/api/v1/org/groups/${encodeURIComponent(id)}`, data);
}

export function deleteUserGroup(id: string) {
  return del<{ success: boolean }>(`/api/v1/org/groups/${encodeURIComponent(id)}`);
}

export function replaceUserGroupMembers(id: string, userIds: string[]) {
  return put<{ success: boolean }>(`/api/v1/org/groups/${encodeURIComponent(id)}/members`, { user_ids: userIds });
}

export function getResourceACLRules(params: {
  resource_type: ACLResourceType;
  kb_id: string;
  folder_path?: string;
  knowledge_id?: string;
}) {
  const qs = new URLSearchParams();
  qs.set('resource_type', params.resource_type);
  qs.set('kb_id', params.kb_id);
  if (params.folder_path) qs.set('folder_path', params.folder_path);
  if (params.knowledge_id) qs.set('knowledge_id', params.knowledge_id);
  return get<{ success: boolean; data: ResourceACLRulesResponse }>(`/api/v1/acl/rules?${qs.toString()}`);
}

export function replaceResourceACLRules(data: {
  resource_type: ACLResourceType;
  knowledge_base_id: string;
  folder_path?: string;
  knowledge_id?: string;
  owner_department_id?: string | null;
  update_owner_department?: boolean;
  rules: ResourceACLRule[];
}) {
  return put<{ success: boolean; data: ResourceACLRulesResponse }>('/api/v1/acl/rules', data);
}

export function previewEffectiveMembers(data: {
  resource_type: ACLResourceType;
  knowledge_base_id: string;
  folder_path?: string;
  knowledge_id?: string;
  owner_department_id?: string | null;
  use_owner_dept_override?: boolean;
  rules: ResourceACLRule[];
  use_draft_rules: boolean;
}) {
  return post<{ success: boolean; data: EffectiveMembersPreview }>('/api/v1/acl/preview-effective-members', data);
}

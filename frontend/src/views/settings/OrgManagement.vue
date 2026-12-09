<template>
  <div class="org-management">
    <div class="section-header">
      <div class="section-header-row">
        <div>
          <h2>{{ $t('settings.orgManagement.title') }}</h2>
          <p class="section-description">{{ $t('settings.orgManagement.description') }}</p>
        </div>
      </div>
    </div>

    <t-tabs v-model="activeTab" class="org-tabs">
      <!-- Tab 1: Departments & Members -->
      <t-tab-panel value="departments" :label="$t('settings.orgManagement.tabs.departments')">
        <div class="dept-members-layout">
          <div class="dept-tree-pane">
            <div class="pane-toolbar">
              <span class="pane-title">{{ $t('settings.orgManagement.departments.treeTitle') }}</span>
              <t-button size="small" theme="primary" variant="outline" @click="openDeptModal()">
                <template #icon><t-icon name="add" /></template>
                {{ $t('settings.orgManagement.departments.add') }}
              </t-button>
            </div>

            <div class="dept-filter-list">
              <div
                class="dept-node-row"
                :class="{ active: selectedDeptFilter === '__all__' }"
                @click="selectedDeptFilter = '__all__'"
              >
                <span class="dept-node-name">{{ $t('settings.orgManagement.departments.allMembers') }}</span>
                <span class="dept-node-count">{{ members.length }}</span>
              </div>
              <div
                class="dept-node-row"
                :class="{ active: selectedDeptFilter === '__unassigned__' }"
                @click="selectedDeptFilter = '__unassigned__'"
              >
                <span class="dept-node-name">{{ $t('settings.orgManagement.departments.unassigned') }}</span>
                <span class="dept-node-count">{{ unassignedCount }}</span>
              </div>

              <div
                v-for="item in flattenedDepts"
                :key="item.dept.id"
                class="dept-node-row"
                :class="{ active: selectedDeptFilter === item.dept.id }"
                :style="{ paddingLeft: `${12 + item.depth * 18}px` }"
                @click="selectedDeptFilter = item.dept.id"
              >
                <t-icon name="folder" size="14px" class="dept-folder-icon" />
                <span class="dept-node-name" :title="item.dept.name">{{ item.dept.name }}</span>
                <span class="dept-node-count">{{ item.dept.member_count ?? 0 }}</span>
                <div class="dept-row-actions" @click.stop>
                  <t-button size="small" variant="text" shape="square" @click="openDeptModal(undefined, item.dept.id)">
                    <t-icon name="add" size="13px" />
                  </t-button>
                  <t-button size="small" variant="text" shape="square" @click="openDeptModal(item.dept)">
                    <t-icon name="edit" size="13px" />
                  </t-button>
                  <t-popconfirm
                    :content="$t('settings.orgManagement.departments.deleteConfirm', { name: item.dept.name })"
                    @confirm="handleDeleteDept(item.dept)"
                  >
                    <t-button size="small" variant="text" shape="square" theme="danger">
                      <t-icon name="delete" size="13px" />
                    </t-button>
                  </t-popconfirm>
                </div>
              </div>
            </div>
          </div>

          <div class="members-table-pane">
            <div class="pane-toolbar">
              <t-input
                v-model="memberKeyword"
                clearable
                size="small"
                :placeholder="$t('settings.orgManagement.members.searchPlaceholder')"
                style="max-width: 280px"
              >
                <template #prefix-icon><t-icon name="search" /></template>
              </t-input>
            </div>

            <t-table
              row-key="user_id"
              :data="filteredMembers"
              :columns="memberColumns"
              :loading="loading"
              size="small"
              stripe
            >
              <template #username="{ row }">
                <div class="member-name-cell">
                  <span class="member-name-primary">{{ row.username }}</span>
                  <span class="member-email-sub">{{ row.email }}</span>
                </div>
              </template>
              <template #departments="{ row }">
                <div class="tag-group-wrap">
                  <template v-if="row.departments && row.departments.length">
                    <t-tag
                      v-for="d in row.departments"
                      :key="d.department_id"
                      size="small"
                      :theme="d.is_leader ? 'primary' : 'default'"
                      variant="light"
                    >
                      {{ d.department_name }}
                      <template v-if="d.is_leader">({{ $t('settings.orgManagement.members.leaderBadge') }})</template>
                    </t-tag>
                  </template>
                  <span v-else class="muted-text">-</span>
                </div>
              </template>
              <template #rank="{ row }">
                <t-tag v-if="row.rank_name" size="small" variant="outline">
                  {{ row.rank_name }} (L{{ row.rank_level ?? 0 }})
                </t-tag>
                <span v-else class="muted-text">-</span>
              </template>
              <template #identity_tags="{ row }">
                <div class="tag-group-wrap">
                  <template v-if="row.identity_tags && row.identity_tags.length">
                    <t-tag v-for="tag in row.identity_tags" :key="tag.id" size="small" variant="light">
                      {{ tag.name }}
                    </t-tag>
                  </template>
                  <span v-else class="muted-text">-</span>
                </div>
              </template>
              <template #op="{ row }">
                <t-button size="small" variant="text" theme="primary" @click="openMemberModal(row)">
                  {{ $t('common.edit') }}
                </t-button>
              </template>
            </t-table>
          </div>
        </div>
      </t-tab-panel>

      <!-- Tab 2: Ranks -->
      <t-tab-panel value="ranks" :label="$t('settings.orgManagement.tabs.ranks')">
        <div class="tab-top-bar">
          <span class="muted-text">{{ $t('settings.orgManagement.ranks.hint') }}</span>
          <t-button size="small" theme="primary" @click="openRankModal()">
            <template #icon><t-icon name="add" /></template>
            {{ $t('settings.orgManagement.ranks.add') }}
          </t-button>
        </div>
        <t-table row-key="id" :data="ranks" :columns="rankColumns" :loading="loading" size="small" stripe>
          <template #op="{ row }">
            <t-space size="small">
              <t-button size="small" variant="text" theme="primary" @click="openRankModal(row)">
                {{ $t('common.edit') }}
              </t-button>
              <t-popconfirm
                :content="$t('settings.orgManagement.ranks.deleteConfirm', { name: row.name })"
                @confirm="handleDeleteRank(row)"
              >
                <t-button size="small" variant="text" theme="danger">{{ $t('common.delete') }}</t-button>
              </t-popconfirm>
            </t-space>
          </template>
        </t-table>
      </t-tab-panel>

      <!-- Tab 3: Identity Tags -->
      <t-tab-panel value="identity_tags" :label="$t('settings.orgManagement.tabs.identityTags')">
        <div class="tab-top-bar">
          <span class="muted-text">{{ $t('settings.orgManagement.identityTags.hint') }}</span>
          <t-button size="small" theme="primary" @click="openTagModal()">
            <template #icon><t-icon name="add" /></template>
            {{ $t('settings.orgManagement.identityTags.add') }}
          </t-button>
        </div>
        <t-table row-key="id" :data="identityTags" :columns="tagColumns" :loading="loading" size="small" stripe>
          <template #name="{ row }">
            <t-tag size="small" variant="light">{{ row.name }}</t-tag>
          </template>
          <template #op="{ row }">
            <t-space size="small">
              <t-button size="small" variant="text" theme="primary" @click="openTagModal(row)">
                {{ $t('common.edit') }}
              </t-button>
              <t-popconfirm
                :content="$t('settings.orgManagement.identityTags.deleteConfirm', { name: row.name })"
                @confirm="handleDeleteTag(row)"
              >
                <t-button size="small" variant="text" theme="danger">{{ $t('common.delete') }}</t-button>
              </t-popconfirm>
            </t-space>
          </template>
        </t-table>
      </t-tab-panel>

      <!-- Tab 4: User Groups -->
      <t-tab-panel value="groups" :label="$t('settings.orgManagement.tabs.groups')">
        <div class="tab-top-bar">
          <span class="muted-text">{{ $t('settings.orgManagement.groups.hint') }}</span>
          <t-button size="small" theme="primary" @click="openGroupModal()">
            <template #icon><t-icon name="add" /></template>
            {{ $t('settings.orgManagement.groups.add') }}
          </t-button>
        </div>
        <t-table row-key="id" :data="groups" :columns="groupColumns" :loading="loading" size="small" stripe>
          <template #member_count="{ row }">
            <span>{{ (row.member_ids || []).length }}</span>
          </template>
          <template #op="{ row }">
            <t-space size="small">
              <t-button size="small" variant="text" theme="primary" @click="openGroupModal(row)">
                {{ $t('common.edit') }}
              </t-button>
              <t-popconfirm
                :content="$t('settings.orgManagement.groups.deleteConfirm', { name: row.name })"
                @confirm="handleDeleteGroup(row)"
              >
                <t-button size="small" variant="text" theme="danger">{{ $t('common.delete') }}</t-button>
              </t-popconfirm>
            </t-space>
          </template>
        </t-table>
      </t-tab-panel>
    </t-tabs>

    <!-- Department Modal -->
    <t-dialog
      v-model:visible="deptModalVisible"
      :header="deptForm.id ? $t('settings.orgManagement.departments.editTitle') : $t('settings.orgManagement.departments.addTitle')"
      :confirm-btn="{ content: $t('common.confirm'), loading: saving }"
      @confirm="saveDept"
    >
      <t-form label-align="top">
        <t-form-item :label="$t('settings.orgManagement.departments.parentLabel')">
          <t-select
            v-model="deptForm.parent_id"
            clearable
            :placeholder="$t('settings.orgManagement.departments.rootOption')"
          >
            <t-option
              v-for="item in deptSelectOptions"
              :key="item.value"
              :value="item.value"
              :label="item.label"
              :disabled="item.value === deptForm.id"
            />
          </t-select>
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.departments.nameLabel')">
          <t-input v-model="deptForm.name" />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.common.sortOrder')">
          <t-input-number v-model="deptForm.sort_order" :min="0" />
        </t-form-item>
      </t-form>
    </t-dialog>

    <!-- Member Org Profile Modal -->
    <t-dialog
      v-model:visible="memberModalVisible"
      :header="$t('settings.orgManagement.members.editTitle', { name: memberForm.username })"
      width="620px"
      :confirm-btn="{ content: $t('common.save'), loading: saving }"
      @confirm="saveMemberProfile"
    >
      <t-form label-align="top">
        <t-form-item :label="$t('settings.orgManagement.members.rankLabel')">
          <t-select v-model="memberForm.rank_id" clearable :placeholder="$t('settings.orgManagement.members.noRank')">
            <t-option
              v-for="r in ranks"
              :key="r.id"
              :value="r.id"
              :label="`${r.name} (Level ${r.level})`"
            />
          </t-select>
        </t-form-item>

        <t-form-item :label="$t('settings.orgManagement.members.departmentsLabel')">
          <div class="member-dept-editor">
            <div v-for="(assign, idx) in memberForm.departments" :key="idx" class="member-dept-row">
              <t-select v-model="assign.department_id" style="flex: 1" :placeholder="$t('settings.orgManagement.members.selectDepartment')">
                <t-option v-for="item in deptSelectOptions" :key="item.value" :value="item.value" :label="item.label" />
              </t-select>
              <t-checkbox v-model="assign.is_primary" @change="(checked: boolean) => onPrimaryChange(idx, checked)">
                {{ $t('settings.orgManagement.members.primary') }}
              </t-checkbox>
              <t-checkbox v-model="assign.is_leader">
                {{ $t('settings.orgManagement.members.leader') }}
              </t-checkbox>
              <t-button size="small" variant="text" theme="danger" @click="memberForm.departments.splice(idx, 1)">
                <t-icon name="delete" />
              </t-button>
            </div>
            <t-button size="small" variant="outline" @click="addMemberDeptRow">
              <template #icon><t-icon name="add" /></template>
              {{ $t('settings.orgManagement.members.addDepartment') }}
            </t-button>
          </div>
        </t-form-item>

        <t-form-item :label="$t('settings.orgManagement.members.identityTagsLabel')">
          <t-select v-model="memberForm.identity_tag_ids" multiple clearable>
            <t-option v-for="tag in identityTags" :key="tag.id" :value="tag.id" :label="tag.name" />
          </t-select>
        </t-form-item>
      </t-form>
    </t-dialog>

    <!-- Rank Modal -->
    <t-dialog
      v-model:visible="rankModalVisible"
      :header="rankForm.id ? $t('settings.orgManagement.ranks.editTitle') : $t('settings.orgManagement.ranks.addTitle')"
      :confirm-btn="{ content: $t('common.save'), loading: saving }"
      @confirm="saveRank"
    >
      <t-form label-align="top">
        <t-form-item :label="$t('settings.orgManagement.ranks.nameLabel')">
          <t-input v-model="rankForm.name" />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.ranks.levelLabel')">
          <t-input-number v-model="rankForm.level" :min="0" />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.common.sortOrder')">
          <t-input-number v-model="rankForm.sort_order" :min="0" />
        </t-form-item>
      </t-form>
    </t-dialog>

    <!-- Identity Tag Modal -->
    <t-dialog
      v-model:visible="tagModalVisible"
      :header="tagForm.id ? $t('settings.orgManagement.identityTags.editTitle') : $t('settings.orgManagement.identityTags.addTitle')"
      :confirm-btn="{ content: $t('common.save'), loading: saving }"
      @confirm="saveTag"
    >
      <t-form label-align="top">
        <t-form-item :label="$t('settings.orgManagement.identityTags.nameLabel')">
          <t-input v-model="tagForm.name" />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.common.description')">
          <t-input v-model="tagForm.description" />
        </t-form-item>
      </t-form>
    </t-dialog>

    <!-- User Group Modal -->
    <t-dialog
      v-model:visible="groupModalVisible"
      :header="groupForm.id ? $t('settings.orgManagement.groups.editTitle') : $t('settings.orgManagement.groups.addTitle')"
      width="560px"
      :confirm-btn="{ content: $t('common.save'), loading: saving }"
      @confirm="saveGroup"
    >
      <t-form label-align="top">
        <t-form-item :label="$t('settings.orgManagement.groups.nameLabel')">
          <t-input v-model="groupForm.name" />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.common.description')">
          <t-input v-model="groupForm.description" />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.groups.membersLabel')">
          <t-select v-model="groupForm.member_ids" multiple filterable clearable>
            <t-option
              v-for="m in members"
              :key="m.user_id"
              :value="m.user_id"
              :label="`${m.username} (${m.email})`"
            />
          </t-select>
        </t-form-item>
      </t-form>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue';
import { useI18n } from 'vue-i18n';
import { MessagePlugin } from 'tdesign-vue-next';
import {
  listDepartments,
  createDepartment,
  updateDepartment,
  deleteDepartment,
  listOrgMembers,
  updateMemberOrgProfile,
  listRanks,
  createRank,
  updateRank,
  deleteRank,
  listIdentityTags,
  createIdentityTag,
  updateIdentityTag,
  deleteIdentityTag,
  listUserGroups,
  createUserGroup,
  updateUserGroup,
  deleteUserGroup,
  replaceUserGroupMembers,
  type Department,
  type OrgMemberView,
  type Rank,
  type IdentityTag,
  type UserGroup,
  type MemberDepartmentAssignment,
} from '@/api/enterprise-acl';

const { t } = useI18n();

const activeTab = ref('departments');
const loading = ref(false);
const saving = ref(false);

const deptTree = ref<Department[]>([]);
const flatDepts = ref<Department[]>([]);
const members = ref<OrgMemberView[]>([]);
const ranks = ref<Rank[]>([]);
const identityTags = ref<IdentityTag[]>([]);
const groups = ref<UserGroup[]>([]);

const selectedDeptFilter = ref<string>('__all__');
const memberKeyword = ref('');

interface FlatDeptOption {
  dept: Department;
  depth: number;
}

const flattenedDepts = computed<FlatDeptOption[]>(() => {
  const out: FlatDeptOption[] = [];
  const walk = (nodes: Department[], depth: number) => {
    for (const n of nodes) {
      out.push({ dept: n, depth });
      if (n.children?.length) walk(n.children, depth + 1);
    }
  };
  walk(deptTree.value, 0);
  if (out.length === 0 && flatDepts.value.length > 0) {
    return flatDepts.value.map((dept) => ({ dept, depth: 0 }));
  }
  return out;
});

const deptSelectOptions = computed(() =>
  flattenedDepts.value.map(({ dept, depth }) => ({
    value: dept.id,
    label: `${'  '.repeat(depth)}${depth > 0 ? '└ ' : ''}${dept.name}`,
  })),
);

const unassignedCount = computed(() => members.value.filter((m) => !m.departments?.length).length);

const filteredMembers = computed(() => {
  const kw = memberKeyword.value.trim().toLowerCase();
  const collectSubtreeIDs = (rootId: string): Set<string> => {
    const ids = new Set<string>([rootId]);
    let added = true;
    while (added) {
      added = false;
      for (const d of flatDepts.value) {
        if (d.parent_id && ids.has(d.parent_id) && !ids.has(d.id)) {
          ids.add(d.id);
          added = true;
        }
      }
    }
    return ids;
  };
  const targetDepts =
    selectedDeptFilter.value !== '__all__' && selectedDeptFilter.value !== '__unassigned__'
      ? collectSubtreeIDs(selectedDeptFilter.value)
      : null;

  return members.value.filter((m) => {
    if (selectedDeptFilter.value === '__unassigned__' && m.departments?.length) return false;
    if (targetDepts && !m.departments?.some((d) => targetDepts.has(d.department_id))) return false;
    if (kw) {
      const hay = `${m.username} ${m.email}`.toLowerCase();
      if (!hay.includes(kw)) return false;
    }
    return true;
  });
});

const memberColumns = computed(() => [
  { colKey: 'username', title: t('settings.orgManagement.members.colUser'), width: 200 },
  { colKey: 'departments', title: t('settings.orgManagement.members.colDepartments') },
  { colKey: 'rank', title: t('settings.orgManagement.members.colRank'), width: 140 },
  { colKey: 'identity_tags', title: t('settings.orgManagement.members.colIdentityTags') },
  { colKey: 'op', title: t('settings.orgManagement.common.actions'), width: 80, align: 'right' as const },
]);

const rankColumns = computed(() => [
  { colKey: 'name', title: t('settings.orgManagement.ranks.nameLabel') },
  { colKey: 'level', title: t('settings.orgManagement.ranks.levelLabel'), width: 120 },
  { colKey: 'sort_order', title: t('settings.orgManagement.common.sortOrder'), width: 120 },
  { colKey: 'op', title: t('settings.orgManagement.common.actions'), width: 150, align: 'right' as const },
]);

const tagColumns = computed(() => [
  { colKey: 'name', title: t('settings.orgManagement.identityTags.nameLabel'), width: 200 },
  { colKey: 'description', title: t('settings.orgManagement.common.description') },
  { colKey: 'op', title: t('settings.orgManagement.common.actions'), width: 150, align: 'right' as const },
]);

const groupColumns = computed(() => [
  { colKey: 'name', title: t('settings.orgManagement.groups.nameLabel'), width: 220 },
  { colKey: 'description', title: t('settings.orgManagement.common.description') },
  { colKey: 'member_count', title: t('settings.orgManagement.groups.memberCount'), width: 120 },
  { colKey: 'op', title: t('settings.orgManagement.common.actions'), width: 150, align: 'right' as const },
]);

async function loadAll() {
  loading.value = true;
  try {
    const [dRes, mRes, rRes, tRes, gRes] = await Promise.all([
      listDepartments(),
      listOrgMembers(),
      listRanks(),
      listIdentityTags(),
      listUserGroups(),
    ]);
    deptTree.value = dRes?.data?.tree || [];
    flatDepts.value = dRes?.data?.flat || [];
    members.value = mRes?.data || [];
    ranks.value = rRes?.data || [];
    identityTags.value = tRes?.data || [];
    groups.value = gRes?.data || [];
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.loadFailed'));
  } finally {
    loading.value = false;
  }
}

onMounted(loadAll);

// --- Department CRUD ---
const deptModalVisible = ref(false);
const deptForm = reactive<{ id: string; parent_id: string | null; name: string; sort_order: number }>({
  id: '',
  parent_id: null,
  name: '',
  sort_order: 0,
});

function openDeptModal(dept?: Department, presetParentId?: string) {
  if (dept) {
    deptForm.id = dept.id;
    deptForm.parent_id = dept.parent_id || null;
    deptForm.name = dept.name;
    deptForm.sort_order = dept.sort_order || 0;
  } else {
    deptForm.id = '';
    deptForm.parent_id = presetParentId || null;
    deptForm.name = '';
    deptForm.sort_order = 0;
  }
  deptModalVisible.value = true;
}

async function saveDept() {
  if (!deptForm.name.trim()) {
    MessagePlugin.warning(t('settings.orgManagement.departments.nameRequired'));
    return;
  }
  saving.value = true;
  try {
    const payload = {
      parent_id: deptForm.parent_id || null,
      name: deptForm.name.trim(),
      sort_order: deptForm.sort_order || 0,
    };
    if (deptForm.id) {
      await updateDepartment(deptForm.id, payload);
    } else {
      await createDepartment(payload);
    }
    deptModalVisible.value = false;
    MessagePlugin.success(t('settings.orgManagement.common.saveSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.saveFailed'));
  } finally {
    saving.value = false;
  }
}

async function handleDeleteDept(dept: Department) {
  try {
    await deleteDepartment(dept.id);
    if (selectedDeptFilter.value === dept.id) selectedDeptFilter.value = '__all__';
    MessagePlugin.success(t('settings.orgManagement.common.deleteSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.deleteFailed'));
  }
}

// --- Member Profile ---
const memberModalVisible = ref(false);
const memberForm = reactive<{
  user_id: string;
  username: string;
  rank_id: string | null;
  departments: MemberDepartmentAssignment[];
  identity_tag_ids: string[];
}>({
  user_id: '',
  username: '',
  rank_id: null,
  departments: [],
  identity_tag_ids: [],
});

function openMemberModal(m: OrgMemberView) {
  memberForm.user_id = m.user_id;
  memberForm.username = m.username;
  memberForm.rank_id = m.rank_id || null;
  memberForm.departments = (m.departments || []).map((d) => ({
    department_id: d.department_id,
    is_primary: d.is_primary,
    is_leader: d.is_leader,
  }));
  memberForm.identity_tag_ids = (m.identity_tags || []).map((tag) => tag.id);
  memberModalVisible.value = true;
}

function addMemberDeptRow() {
  const firstDept = flatDepts.value[0]?.id || '';
  memberForm.departments.push({
    department_id: firstDept,
    is_primary: memberForm.departments.length === 0,
    is_leader: false,
  });
}

function onPrimaryChange(index: number, checked: boolean) {
  if (!checked) return;
  memberForm.departments.forEach((d, idx) => {
    if (idx !== index) d.is_primary = false;
  });
}

async function saveMemberProfile() {
  saving.value = true;
  try {
    const cleanDepts = memberForm.departments.filter((d) => d.department_id);
    await updateMemberOrgProfile(memberForm.user_id, {
      rank_id: memberForm.rank_id || null,
      departments: cleanDepts,
      identity_tag_ids: memberForm.identity_tag_ids,
    });
    memberModalVisible.value = false;
    MessagePlugin.success(t('settings.orgManagement.common.saveSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.saveFailed'));
  } finally {
    saving.value = false;
  }
}

// --- Rank CRUD ---
const rankModalVisible = ref(false);
const rankForm = reactive({ id: '', name: '', level: 1, sort_order: 0 });

function openRankModal(rank?: Rank) {
  if (rank) {
    rankForm.id = rank.id;
    rankForm.name = rank.name;
    rankForm.level = rank.level;
    rankForm.sort_order = rank.sort_order || 0;
  } else {
    rankForm.id = '';
    rankForm.name = '';
    rankForm.level = ranks.value.length + 1;
    rankForm.sort_order = ranks.value.length + 1;
  }
  rankModalVisible.value = true;
}

async function saveRank() {
  if (!rankForm.name.trim()) return;
  saving.value = true;
  try {
    const payload = { name: rankForm.name.trim(), level: rankForm.level, sort_order: rankForm.sort_order };
    if (rankForm.id) {
      await updateRank(rankForm.id, payload);
    } else {
      await createRank(payload);
    }
    rankModalVisible.value = false;
    MessagePlugin.success(t('settings.orgManagement.common.saveSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.saveFailed'));
  } finally {
    saving.value = false;
  }
}

async function handleDeleteRank(rank: Rank) {
  try {
    await deleteRank(rank.id);
    MessagePlugin.success(t('settings.orgManagement.common.deleteSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.deleteFailed'));
  }
}

// --- Identity Tag CRUD ---
const tagModalVisible = ref(false);
const tagForm = reactive({ id: '', name: '', description: '' });

function openTagModal(tag?: IdentityTag) {
  if (tag) {
    tagForm.id = tag.id;
    tagForm.name = tag.name;
    tagForm.description = tag.description || '';
  } else {
    tagForm.id = '';
    tagForm.name = '';
    tagForm.description = '';
  }
  tagModalVisible.value = true;
}

async function saveTag() {
  if (!tagForm.name.trim()) return;
  saving.value = true;
  try {
    const payload = { name: tagForm.name.trim(), description: tagForm.description.trim() };
    if (tagForm.id) {
      await updateIdentityTag(tagForm.id, payload);
    } else {
      await createIdentityTag(payload);
    }
    tagModalVisible.value = false;
    MessagePlugin.success(t('settings.orgManagement.common.saveSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.saveFailed'));
  } finally {
    saving.value = false;
  }
}

async function handleDeleteTag(tag: IdentityTag) {
  try {
    await deleteIdentityTag(tag.id);
    MessagePlugin.success(t('settings.orgManagement.common.deleteSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.deleteFailed'));
  }
}

// --- User Group CRUD ---
const groupModalVisible = ref(false);
const groupForm = reactive<{ id: string; name: string; description: string; member_ids: string[] }>({
  id: '',
  name: '',
  description: '',
  member_ids: [],
});

function openGroupModal(group?: UserGroup) {
  if (group) {
    groupForm.id = group.id;
    groupForm.name = group.name;
    groupForm.description = group.description || '';
    groupForm.member_ids = [...(group.member_ids || [])];
  } else {
    groupForm.id = '';
    groupForm.name = '';
    groupForm.description = '';
    groupForm.member_ids = [];
  }
  groupModalVisible.value = true;
}

async function saveGroup() {
  if (!groupForm.name.trim()) return;
  saving.value = true;
  try {
    if (groupForm.id) {
      await updateUserGroup(groupForm.id, { name: groupForm.name.trim(), description: groupForm.description.trim() });
      await replaceUserGroupMembers(groupForm.id, groupForm.member_ids);
    } else {
      await createUserGroup({
        name: groupForm.name.trim(),
        description: groupForm.description.trim(),
        member_ids: groupForm.member_ids,
      });
    }
    groupModalVisible.value = false;
    MessagePlugin.success(t('settings.orgManagement.common.saveSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.saveFailed'));
  } finally {
    saving.value = false;
  }
}

async function handleDeleteGroup(group: UserGroup) {
  try {
    await deleteUserGroup(group.id);
    MessagePlugin.success(t('settings.orgManagement.common.deleteSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.deleteFailed'));
  }
}
</script>

<style scoped lang="less">
.org-management {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.section-header-row {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  h2 {
    margin: 0 0 4px 0;
    font-size: 18px;
    font-weight: 600;
  }
  .section-description {
    margin: 0;
    font-size: 13px;
    color: var(--td-text-color-secondary);
  }
}

.dept-members-layout {
  display: grid;
  grid-template-columns: 280px 1fr;
  gap: 16px;
  padding-top: 12px;
}

.dept-tree-pane,
.members-table-pane {
  border: 1px solid var(--td-component-stroke);
  border-radius: 8px;
  padding: 12px;
  background: var(--td-bg-color-container);
}

.pane-toolbar,
.tab-top-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 12px;
}

.tab-top-bar {
  margin-top: 12px;
}

.pane-title {
  font-size: 13px;
  font-weight: 600;
}

.dept-filter-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.dept-node-row {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 8px;
  border-radius: 6px;
  cursor: pointer;
  font-size: 13px;

  &:hover {
    background: var(--td-bg-color-container-hover);
    .dept-row-actions {
      opacity: 1;
    }
  }
  &.active {
    background: var(--td-brand-color-light);
    color: var(--td-brand-color);
    font-weight: 500;
  }
}

.dept-folder-icon {
  flex-shrink: 0;
  color: var(--td-text-color-secondary);
}

.dept-node-name {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dept-node-count {
  font-size: 12px;
  color: var(--td-text-color-placeholder);
}

.dept-row-actions {
  display: flex;
  gap: 2px;
  opacity: 0;
  transition: opacity 0.15s ease;
}

.member-name-cell {
  display: flex;
  flex-direction: column;
  .member-name-primary {
    font-weight: 500;
  }
  .member-email-sub {
    font-size: 12px;
    color: var(--td-text-color-secondary);
  }
}

.tag-group-wrap {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.muted-text {
  color: var(--td-text-color-placeholder);
  font-size: 12px;
}

.member-dept-editor {
  display: flex;
  flex-direction: column;
  gap: 8px;
  width: 100%;
}

.member-dept-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

@media (max-width: 900px) {
  .dept-members-layout {
    grid-template-columns: 1fr;
  }
}
</style>

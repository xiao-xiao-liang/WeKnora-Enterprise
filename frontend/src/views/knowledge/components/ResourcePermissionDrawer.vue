<template>
  <t-drawer
    :visible="visible"
    :header="drawerTitle"
    size="720px"
    :close-on-overlay-click="true"
    @close="emit('close')"
  >
    <div v-if="loading" class="acl-drawer-loading">
      <t-loading />
    </div>
    <div v-else class="acl-drawer-body">
      <t-alert
        v-if="showWikiWarning"
        theme="warning"
        :message="$t('knowledgeBase.acl.wikiWarning')"
        class="acl-wiki-alert"
      />

      <!-- KB Owner Department -->
      <div v-if="resourceType === 'kb'" class="acl-section">
        <div class="acl-section-title">{{ $t('knowledgeBase.acl.ownerDepartmentLabel') }}</div>
        <div class="acl-section-desc">{{ $t('knowledgeBase.acl.ownerDepartmentHint') }}</div>
        <t-select
          v-model="ownerDepartmentId"
          clearable
          :placeholder="$t('knowledgeBase.acl.ownerDepartmentPlaceholder')"
          @change="schedulePreview"
        >
          <t-option v-for="d in flatDepts" :key="d.id" :value="d.id" :label="d.name" />
        </t-select>
      </div>

      <!-- Rules List -->
      <div class="acl-section">
        <div class="acl-section-header">
          <div>
            <div class="acl-section-title">{{ $t('knowledgeBase.acl.rulesTitle') }}</div>
            <div class="acl-section-desc">{{ $t('knowledgeBase.acl.rulesHint') }}</div>
          </div>
          <t-button size="small" theme="primary" variant="outline" @click="addRule">
            <template #icon><t-icon name="add" /></template>
            {{ $t('knowledgeBase.acl.addRule') }}
          </t-button>
        </div>

        <div v-if="draftRules.length === 0" class="acl-empty-rules">
          {{ $t('knowledgeBase.acl.noRules') }}
        </div>

        <div v-else class="acl-rules-list">
          <div v-for="(rule, idx) in draftRules" :key="rule.key" class="acl-rule-card">
            <div class="acl-rule-row">
              <t-select
                v-model="rule.subjectType"
                style="width: 145px"
                @change="() => onSubjectTypeChange(rule)"
              >
                <t-option value="all_members" :label="$t('knowledgeBase.acl.subject.allMembers')" />
                <t-option value="department" :label="$t('knowledgeBase.acl.subject.department')" />
                <t-option value="rank" :label="$t('knowledgeBase.acl.subject.rank')" />
                <t-option value="identity_tag" :label="$t('knowledgeBase.acl.subject.identityTag')" />
                <t-option value="group" :label="$t('knowledgeBase.acl.subject.group')" />
                <t-option value="user" :label="$t('knowledgeBase.acl.subject.user')" />
              </t-select>

              <!-- Subject selector -->
              <template v-if="rule.subjectType === 'department'">
                <t-select
                  v-model="rule.departmentIds"
                  multiple
                  filterable
                  style="flex: 1"
                  :placeholder="$t('knowledgeBase.acl.selectSubjects')"
                  @change="schedulePreview"
                >
                  <t-option v-for="d in flatDepts" :key="d.id" :value="d.id" :label="d.name" />
                </t-select>
                <t-checkbox v-model="rule.includeSubDepartments" @change="schedulePreview">
                  {{ $t('knowledgeBase.acl.includeSubDepts') }}
                </t-checkbox>
              </template>

              <template v-else-if="rule.subjectType === 'rank'">
                <t-select v-model="rule.rankOp" style="width: 120px" @change="schedulePreview">
                  <t-option value="gte" :label="$t('knowledgeBase.acl.rankOpGte')" />
                  <t-option value="eq" :label="$t('knowledgeBase.acl.rankOpEq')" />
                </t-select>
                <t-select
                  v-model="rule.rankLevel"
                  style="flex: 1"
                  :placeholder="$t('knowledgeBase.acl.selectRank')"
                  @change="schedulePreview"
                >
                  <t-option
                    v-for="r in ranks"
                    :key="r.id"
                    :value="r.level"
                    :label="`${r.name} (L${r.level})`"
                  />
                </t-select>
              </template>

              <template v-else-if="rule.subjectType === 'identity_tag'">
                <t-select
                  v-model="rule.identityTagIds"
                  multiple
                  filterable
                  style="flex: 1"
                  :placeholder="$t('knowledgeBase.acl.selectSubjects')"
                  @change="schedulePreview"
                >
                  <t-option v-for="tag in identityTags" :key="tag.id" :value="tag.id" :label="tag.name" />
                </t-select>
              </template>

              <template v-else-if="rule.subjectType === 'group'">
                <t-select
                  v-model="rule.groupIds"
                  multiple
                  filterable
                  style="flex: 1"
                  :placeholder="$t('knowledgeBase.acl.selectSubjects')"
                  @change="schedulePreview"
                >
                  <t-option v-for="g in groups" :key="g.id" :value="g.id" :label="g.name" />
                </t-select>
              </template>

              <template v-else-if="rule.subjectType === 'user'">
                <t-select
                  v-model="rule.userIds"
                  multiple
                  filterable
                  style="flex: 1"
                  :placeholder="$t('knowledgeBase.acl.selectSubjects')"
                  @change="schedulePreview"
                >
                  <t-option
                    v-for="m in members"
                    :key="m.user_id"
                    :value="m.user_id"
                    :label="`${m.username} (${m.email})`"
                  />
                </t-select>
              </template>

              <template v-else>
                <span class="acl-all-members-badge">{{ $t('knowledgeBase.acl.allTenantMembersHint') }}</span>
              </template>
            </div>

            <div class="acl-rule-row acl-rule-row--bottom">
              <t-select v-model="rule.effect" style="width: 110px" @change="schedulePreview">
                <t-option value="allow" :label="$t('knowledgeBase.acl.effect.allow')" />
                <t-option value="deny" :label="$t('knowledgeBase.acl.effect.deny')" />
              </t-select>

              <t-select
                v-if="rule.effect === 'allow'"
                v-model="rule.permission"
                style="width: 170px"
                @change="schedulePreview"
              >
                <t-option value="view" :label="$t('knowledgeBase.acl.perm.view')" />
                <t-option value="download" :label="$t('knowledgeBase.acl.perm.download')" />
                <t-option value="edit" :label="$t('knowledgeBase.acl.perm.edit')" />
                <t-option value="manage" :label="$t('knowledgeBase.acl.perm.manage')" />
              </t-select>

              <t-input
                v-model="rule.note"
                size="small"
                style="flex: 1"
                :placeholder="$t('knowledgeBase.acl.notePlaceholder')"
              />

              <t-button size="small" variant="text" theme="danger" @click="removeRule(idx)">
                <t-icon name="delete" />
              </t-button>
            </div>
          </div>
        </div>
      </div>

      <!-- Effective Members Preview -->
      <div class="acl-section">
        <div class="acl-section-header">
          <div class="acl-section-title">{{ $t('knowledgeBase.acl.previewTitle') }}</div>
          <t-loading v-if="previewLoading" size="small" />
        </div>

        <div class="acl-preview-grid">
          <div class="acl-preview-col">
            <div class="acl-preview-col-title is-allowed">
              {{ $t('knowledgeBase.acl.allowedMembers', { count: preview.allowed_members.length }) }}
            </div>
            <div v-if="preview.allowed_members.length === 0" class="acl-preview-empty">-</div>
            <div v-for="m in preview.allowed_members" :key="m.user_id" class="acl-preview-member">
              <div class="acl-preview-member-info">
                <span class="acl-preview-name">{{ m.username }}</span>
                <span class="acl-preview-meta">
                  {{ m.department_names?.join(', ') || m.email }}
                </span>
              </div>
              <t-tag size="small" theme="primary" variant="light">
                {{ $t(`knowledgeBase.acl.permShort.${m.permission}`) }}
              </t-tag>
            </div>
          </div>

          <div class="acl-preview-col">
            <div class="acl-preview-col-title is-denied">
              {{ $t('knowledgeBase.acl.deniedMembers', { count: preview.denied_members.length }) }}
            </div>
            <div v-if="preview.denied_members.length === 0" class="acl-preview-empty">-</div>
            <div v-for="m in preview.denied_members" :key="m.user_id" class="acl-preview-member">
              <div class="acl-preview-member-info">
                <span class="acl-preview-name">{{ m.username }}</span>
                <span class="acl-preview-meta">{{ m.reason || m.email }}</span>
              </div>
              <t-tag size="small" theme="danger" variant="light">
                {{ $t('knowledgeBase.acl.permShort.none') }}
              </t-tag>
            </div>
          </div>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="acl-drawer-footer">
        <t-button variant="outline" @click="emit('close')">{{ $t('common.cancel') }}</t-button>
        <t-button theme="primary" :loading="saving" @click="handleSave">{{ $t('common.save') }}</t-button>
      </div>
    </template>
  </t-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { MessagePlugin } from 'tdesign-vue-next';
import {
  listDepartments,
  listRanks,
  listIdentityTags,
  listUserGroups,
  listOrgMembers,
  getResourceACLRules,
  replaceResourceACLRules,
  previewEffectiveMembers,
  type ACLPermission,
  type ACLEffect,
  type ACLResourceType,
  type Department,
  type Rank,
  type IdentityTag,
  type UserGroup,
  type OrgMemberView,
  type ResourceACLRule,
  type EffectiveMembersPreview,
} from '@/api/enterprise-acl';

type SubjectType = 'all_members' | 'department' | 'rank' | 'identity_tag' | 'group' | 'user';

interface DraftRuleRow {
  key: number;
  subjectType: SubjectType;
  departmentIds: string[];
  includeSubDepartments: boolean;
  rankOp: 'eq' | 'gte';
  rankLevel: number | null;
  identityTagIds: string[];
  groupIds: string[];
  userIds: string[];
  effect: ACLEffect;
  permission: ACLPermission;
  note: string;
}

const props = defineProps<{
  visible: boolean;
  resourceType: ACLResourceType;
  knowledgeBaseId: string;
  resourceTitle?: string;
  folderPath?: string;
  knowledgeId?: string;
  wikiEnabled?: boolean;
}>();

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'saved'): void;
}>();

const { t } = useI18n();

const loading = ref(false);
const saving = ref(false);
const previewLoading = ref(false);

const flatDepts = ref<Department[]>([]);
const ranks = ref<Rank[]>([]);
const identityTags = ref<IdentityTag[]>([]);
const groups = ref<UserGroup[]>([]);
const members = ref<OrgMemberView[]>([]);

const ownerDepartmentId = ref<string | null>(null);
const draftRules = ref<DraftRuleRow[]>([]);
const preview = ref<EffectiveMembersPreview>({ allowed_members: [], denied_members: [] });

let nextKey = 1;
let previewTimer: ReturnType<typeof setTimeout> | null = null;

const showWikiWarning = computed(
  () => !!props.wikiEnabled && (props.resourceType === 'folder' || props.resourceType === 'knowledge'),
);

const drawerTitle = computed(() => {
  const target = props.resourceTitle || props.folderPath || props.knowledgeBaseId;
  return `${t('knowledgeBase.acl.drawerTitle')} - ${target}`;
});

function ruleToDraft(rule: ResourceACLRule): DraftRuleRow {
  const c = rule.conditions || {};
  let subjectType: SubjectType = 'all_members';
  if (c.all_members) subjectType = 'all_members';
  else if (c.department_ids?.length) subjectType = 'department';
  else if (c.rank_op && c.rank_level != null) subjectType = 'rank';
  else if (c.identity_tag_ids?.length) subjectType = 'identity_tag';
  else if (c.group_ids?.length) subjectType = 'group';
  else if (c.user_ids?.length) subjectType = 'user';

  return {
    key: nextKey++,
    subjectType,
    departmentIds: [...(c.department_ids || [])],
    includeSubDepartments: c.include_sub_departments ?? true,
    rankOp: c.rank_op === 'eq' ? 'eq' : 'gte',
    rankLevel: c.rank_level ?? null,
    identityTagIds: [...(c.identity_tag_ids || [])],
    groupIds: [...(c.group_ids || [])],
    userIds: [...(c.user_ids || [])],
    effect: rule.effect || 'allow',
    permission: rule.effect === 'deny' ? 'none' : rule.permission || 'view',
    note: rule.note || '',
  };
}

function draftToRules(): ResourceACLRule[] {
  return draftRules.value.map((r) => {
    const conditions: ResourceACLRule['conditions'] = {};
    if (r.subjectType === 'all_members') {
      conditions.all_members = true;
    } else if (r.subjectType === 'department') {
      conditions.department_ids = r.departmentIds;
      conditions.include_sub_departments = r.includeSubDepartments;
    } else if (r.subjectType === 'rank') {
      conditions.rank_op = r.rankOp;
      conditions.rank_level = r.rankLevel;
    } else if (r.subjectType === 'identity_tag') {
      conditions.identity_tag_ids = r.identityTagIds;
    } else if (r.subjectType === 'group') {
      conditions.group_ids = r.groupIds;
    } else if (r.subjectType === 'user') {
      conditions.user_ids = r.userIds;
    }
    return {
      effect: r.effect,
      permission: r.effect === 'deny' ? 'none' : r.permission,
      conditions,
      note: r.note || '',
    };
  });
}

function addRule() {
  draftRules.value.push({
    key: nextKey++,
    subjectType: 'department',
    departmentIds: [],
    includeSubDepartments: true,
    rankOp: 'gte',
    rankLevel: ranks.value[0]?.level ?? null,
    identityTagIds: [],
    groupIds: [],
    userIds: [],
    effect: 'allow',
    permission: 'view',
    note: '',
  });
  schedulePreview();
}

function removeRule(index: number) {
  draftRules.value.splice(index, 1);
  schedulePreview();
}

function onSubjectTypeChange(row: DraftRuleRow) {
  row.departmentIds = [];
  row.rankLevel = ranks.value[0]?.level ?? null;
  row.identityTagIds = [];
  row.groupIds = [];
  row.userIds = [];
  schedulePreview();
}

async function runPreview() {
  if (!props.knowledgeBaseId) return;
  previewLoading.value = true;
  try {
    const res = await previewEffectiveMembers({
      resource_type: props.resourceType,
      knowledge_base_id: props.knowledgeBaseId,
      folder_path: props.folderPath || '',
      knowledge_id: props.knowledgeId || '',
      owner_department_id: ownerDepartmentId.value || null,
      use_owner_dept_override: props.resourceType === 'kb',
      rules: draftToRules(),
      use_draft_rules: true,
    });
    preview.value = res?.data || { allowed_members: [], denied_members: [] };
  } catch {
    // Keep last preview if transient draft is incomplete
  } finally {
    previewLoading.value = false;
  }
}

function schedulePreview() {
  if (previewTimer) clearTimeout(previewTimer);
  previewTimer = setTimeout(() => {
    void runPreview();
  }, 220);
}

async function loadDrawerData() {
  if (!props.visible || !props.knowledgeBaseId) return;
  loading.value = true;
  try {
    const [dRes, rRes, tRes, gRes, mRes, aclRes] = await Promise.all([
      listDepartments(),
      listRanks(),
      listIdentityTags(),
      listUserGroups(),
      listOrgMembers(),
      getResourceACLRules({
        resource_type: props.resourceType,
        kb_id: props.knowledgeBaseId,
        folder_path: props.folderPath,
        knowledge_id: props.knowledgeId,
      }),
    ]);
    flatDepts.value = dRes?.data?.flat || [];
    ranks.value = rRes?.data || [];
    identityTags.value = tRes?.data || [];
    groups.value = gRes?.data || [];
    members.value = mRes?.data || [];
    ownerDepartmentId.value = aclRes?.data?.owner_department_id || null;
    draftRules.value = (aclRes?.data?.rules || []).map(ruleToDraft);
    await runPreview();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('knowledgeBase.acl.loadFailed'));
  } finally {
    loading.value = false;
  }
}

watch(
  () => [props.visible, props.resourceType, props.knowledgeBaseId, props.folderPath, props.knowledgeId],
  ([vis]) => {
    if (vis) void loadDrawerData();
  },
  { immediate: true },
);

async function handleSave() {
  saving.value = true;
  try {
    await replaceResourceACLRules({
      resource_type: props.resourceType,
      knowledge_base_id: props.knowledgeBaseId,
      folder_path: props.folderPath || '',
      knowledge_id: props.knowledgeId || '',
      owner_department_id: ownerDepartmentId.value || null,
      update_owner_department: props.resourceType === 'kb',
      rules: draftToRules(),
    });
    MessagePlugin.success(t('knowledgeBase.acl.saveSuccess'));
    emit('saved');
    emit('close');
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('knowledgeBase.acl.saveFailed'));
  } finally {
    saving.value = false;
  }
}
</script>

<style scoped lang="less">
.acl-drawer-loading {
  display: flex;
  justify-content: center;
  padding: 40px 0;
}

.acl-drawer-body {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.acl-wiki-alert {
  margin-bottom: 4px;
}

.acl-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.acl-section-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.acl-section-title {
  font-size: 14px;
  font-weight: 600;
}

.acl-section-desc {
  font-size: 12px;
  color: var(--td-text-color-secondary);
}

.acl-empty-rules {
  padding: 14px;
  border: 1px dashed var(--td-component-stroke);
  border-radius: 6px;
  font-size: 13px;
  color: var(--td-text-color-placeholder);
  text-align: center;
}

.acl-rules-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.acl-rule-card {
  border: 1px solid var(--td-component-stroke);
  border-radius: 8px;
  padding: 10px;
  display: flex;
  flex-direction: column;
  gap: 8px;
  background: var(--td-bg-color-container);
}

.acl-rule-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.acl-all-members-badge {
  flex: 1;
  font-size: 12px;
  color: var(--td-text-color-secondary);
  padding: 0 8px;
}

.acl-preview-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}

.acl-preview-col {
  border: 1px solid var(--td-component-stroke);
  border-radius: 8px;
  padding: 10px;
  max-height: 260px;
  overflow-y: auto;
}

.acl-preview-col-title {
  font-size: 12px;
  font-weight: 600;
  margin-bottom: 8px;
  &.is-allowed {
    color: var(--td-success-color);
  }
  &.is-denied {
    color: var(--td-error-color);
  }
}

.acl-preview-empty {
  font-size: 12px;
  color: var(--td-text-color-placeholder);
}

.acl-preview-member {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 5px 0;
  border-bottom: 1px solid var(--td-border-level-1-color);
  &:last-child {
    border-bottom: none;
  }
}

.acl-preview-member-info {
  display: flex;
  flex-direction: column;
  min-width: 0;
  padding-right: 8px;
}

.acl-preview-name {
  font-size: 13px;
  font-weight: 500;
}

.acl-preview-meta {
  font-size: 11px;
  color: var(--td-text-color-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.acl-drawer-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>

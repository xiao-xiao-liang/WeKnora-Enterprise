<template>
  <div class="sql-workbench">
    <t-alert
      v-if="localSyncWarning"
      theme="warning"
      close
      :message="localSyncWarning"
      @close="localSyncWarning = ''"
    />

    <div class="tab-toolbar">
      <div class="toolbar-filters">
        <t-input
          v-model="search"
          class="tab-search-input"
          clearable
          :placeholder="t('ontology.sqlAttr.searchPlaceholder')"
          @enter="loadItems(1)"
          @clear="loadItems(1)"
        >
          <template #prefix-icon><t-icon name="search" /></template>
        </t-input>

        <t-select
          v-model="termFilter"
          class="term-filter-select"
          clearable
          filterable
          :loading="filterTermSearching"
          :options="filteredToolbarTermOptions"
          :placeholder="t('ontology.sqlAttr.allTerms')"
          @search="handleFilterTermSearch"
          @popup-visible-change="handleFilterTermPopupVisible"
          @clear="handleFilterTermSearch('')"
          @change="loadItems(1)"
        />

        <t-radio-group
          v-model="certifiedFilter"
          variant="default-filled"
          size="small"
          @change="loadItems(1)"
        >
          <t-radio-button value="all">{{ t('ontology.governance.filterAll') }}</t-radio-button>
          <t-radio-button value="certified">{{ t('ontology.governance.filterCertified') }}</t-radio-button>
          <t-radio-button value="draft">{{ t('ontology.governance.filterDraft') }}</t-radio-button>
        </t-radio-group>
      </div>

      <div class="toolbar-actions">
        <t-tag size="small" variant="light">
          {{ t('ontology.sqlAttr.totalCount', { count: total }) }}
        </t-tag>
        <t-button v-if="canManage" theme="primary" size="small" @click="openCreateDrawer">
          <template #icon><t-icon name="add" /></template>
          {{ t('ontology.sqlAttr.createBtn') }}
        </t-button>
      </div>
    </div>

    <div v-if="loading" class="tab-loading"><t-loading /></div>
    <EmptyState
      v-else-if="items.length === 0"
      compact
      icon="code"
      :title="t('ontology.sqlAttr.emptyTitle')"
      :description="t('ontology.sqlAttr.emptyDesc')"
    />
    <div v-else class="sql-list-wrap">
      <div class="sql-cards-list">
        <div v-for="item in items" :key="item.id" class="sql-card">
          <div class="sql-card-header">
            <div class="sql-card-title-group">
              <span class="sql-name">{{ item.name }}</span>
              <t-tag v-if="item.term_name" size="small" variant="outline">
                {{ item.term_name }}
              </t-tag>
              <t-tag
                size="small"
                :theme="item.certified ? 'success' : 'default'"
                variant="light"
              >
                {{ item.certified ? t('ontology.detail.certified') : t('ontology.governance.draft') }}
              </t-tag>
            </div>
            <div class="row-actions">
              <template v-if="canManage">
                <t-button
                  size="small"
                  variant="text"
                  :loading="busyAttrId === item.id"
                  @click="handleToggleCertify(item)"
                >
                  {{
                    item.certified
                      ? t('ontology.governance.uncertify')
                      : t('ontology.governance.certify')
                  }}
                </t-button>
                <t-button size="small" variant="text" @click="openEditDrawer(item)">
                  {{ t('ontology.governance.edit') }}
                </t-button>
                <t-button
                  size="small"
                  variant="text"
                  theme="danger"
                  :loading="busyAttrId === item.id"
                  @click="handleDelete(item)"
                >
                  {{ t('ontology.actions.delete') }}
                </t-button>
              </template>
              <t-button v-else size="small" variant="text" @click="openEditDrawer(item)">
                {{ t('ontology.sqlAttr.viewBtn') }}
              </t-button>
            </div>
          </div>

          <p v-if="item.description" class="sql-desc">{{ item.description }}</p>
          <pre class="sql-code-preview">{{ item.sql_expression }}</pre>
        </div>
      </div>

      <div v-if="total > pageSize" class="list-pagination">
        <t-pagination
          v-model:current="page"
          :total="total"
          :page-size="pageSize"
          size="small"
          :show-page-size="false"
          @current-change="loadItems"
        />
      </div>
    </div>

    <t-drawer
      v-model:visible="drawerVisible"
      :header="drawerTitle"
      size="680px"
      :close-on-overlay-click="false"
      destroy-on-close
    >
      <div class="editor-body">
        <div class="form-field">
          <label class="form-label required">{{ t('ontology.sqlAttr.linkedTerm') }}</label>
          <t-select
            v-model="draftTermId"
            filterable
            :loading="drawerTermSearching"
            :disabled="!canManage"
            :options="filteredDrawerTermOptions"
            :placeholder="t('ontology.sqlAttr.selectTermPlaceholder')"
            :status="formErrors.term_id ? 'error' : 'default'"
            @search="handleDrawerTermSearch"
            @popup-visible-change="handleDrawerTermPopupVisible"
          />
          <span v-if="formErrors.term_id" class="form-error">{{ t(formErrors.term_id) }}</span>
        </div>

        <div class="form-field">
          <label class="form-label required">{{ t('ontology.sqlAttr.metricName') }}</label>
          <t-input
            v-model="draftName"
            :disabled="!canManage"
            :placeholder="t('ontology.sqlAttr.metricNamePlaceholder')"
            :status="formErrors.name ? 'error' : 'default'"
          />
          <span v-if="formErrors.name" class="form-error">{{ t(formErrors.name) }}</span>
        </div>

        <div class="form-field">
          <label class="form-label">{{ t('ontology.governance.descriptionLabel') }}</label>
          <t-textarea
            v-model="draftDescription"
            :disabled="!canManage"
            :autosize="{ minRows: 2, maxRows: 4 }"
            :placeholder="t('ontology.sqlAttr.descriptionPlaceholder')"
          />
        </div>

        <div class="form-field">
          <div class="sql-label-row">
            <label class="form-label required">{{ t('ontology.sqlAttr.sqlExpression') }}</label>
            <div v-if="canManage" class="validate-btns">
              <t-button
                size="small"
                variant="outline"
                :loading="validating && validateMode === 'static'"
                @click="handleValidate(false)"
              >
                {{ t('ontology.sqlAttr.staticCheckBtn') }}
              </t-button>
              <t-button
                size="small"
                theme="primary"
                variant="outline"
                :loading="validating && validateMode === 'dry_run'"
                @click="handleValidate(true)"
              >
                {{ t('ontology.sqlAttr.validateDryRunBtn') }}
              </t-button>
            </div>
          </div>
          <t-textarea
            v-model="draftSQL"
            class="sql-textarea"
            :disabled="!canManage"
            :autosize="{ minRows: 5, maxRows: 12 }"
            :placeholder="t('ontology.sqlAttr.sqlPlaceholder')"
            :status="formErrors.sql_expression ? 'error' : 'default'"
          />
          <span v-if="formErrors.sql_expression" class="form-error">
            {{ t(formErrors.sql_expression) }}
          </span>
          <span class="form-hint">{{ t('ontology.sqlAttr.sqlHint') }}</span>
        </div>

        <div class="switch-row">
          <div class="switch-meta">
            <div class="switch-title">{{ t('ontology.governance.certifyLabel') }}</div>
            <div class="switch-hint">{{ t('ontology.sqlAttr.certifyHint') }}</div>
          </div>
          <t-switch v-model="draftCertified" :disabled="!canManage" />
        </div>

        <div v-if="validateResult" class="validate-panel">
          <t-alert
            :theme="validateResult.valid ? 'success' : 'error'"
            :message="
              validateResult.valid
                ? t('ontology.sqlAttr.validatePassed', { ms: validateResult.latency_ms ?? 0 })
                : t('ontology.sqlAttr.validateFailed')
            "
          />

          <div class="validate-meta-row">
            <t-tag v-if="validateResult.mode" size="small" variant="light">
              {{ t('ontology.sqlAttr.validateModeLabel') }}: {{ validateResult.mode }}
            </t-tag>
            <t-tag size="small" variant="light">
              {{ t('ontology.sqlAttr.latencyLabel', { ms: validateResult.latency_ms ?? 0 }) }}
            </t-tag>
          </div>

          <div v-if="validateResult.referenced_tables?.length" class="ref-group">
            <span class="ref-label">{{ t('ontology.sqlAttr.referencedTables') }}:</span>
            <t-tag
              v-for="tbl in validateResult.referenced_tables"
              :key="tbl"
              size="small"
              variant="outline"
            >
              {{ tbl }}
            </t-tag>
          </div>

          <div v-if="validateResult.referenced_columns?.length" class="ref-group">
            <span class="ref-label">{{ t('ontology.sqlAttr.referencedColumns') }}:</span>
            <t-tag
              v-for="col in validateResult.referenced_columns"
              :key="col"
              size="small"
              variant="outline"
            >
              {{ col }}
            </t-tag>
          </div>

          <ul v-if="validateResult.errors?.length" class="error-list">
            <li v-for="(err, idx) in validateResult.errors" :key="idx">{{ err }}</li>
          </ul>

          <div v-if="validateResult.preview_columns?.length" class="preview-section">
            <div class="preview-header">
              <span>{{ t('ontology.sqlAttr.previewTitle') }}</span>
              <span v-if="validateResult.truncated" class="truncated-hint">
                {{ t('ontology.sqlAttr.previewTruncated') }}
              </span>
            </div>
            <div class="data-table-scroll">
              <table class="ontology-table ontology-table--compact">
                <thead>
                  <tr>
                    <th v-for="col in validateResult.preview_columns" :key="col">{{ col }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-if="!validateResult.preview_rows || validateResult.preview_rows.length === 0">
                    <td :colspan="validateResult.preview_columns.length" class="empty-preview-cell">
                      {{ t('ontology.sqlAttr.previewEmpty') }}
                    </td>
                  </tr>
                  <tr v-for="(row, rIdx) in validateResult.preview_rows || []" :key="rIdx">
                    <td v-for="col in validateResult.preview_columns" :key="col">
                      <span class="mono-text">{{ formatPreviewCellValue(row[col]) }}</span>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        </div>
      </div>

      <template #footer>
        <div class="drawer-footer">
          <t-button variant="outline" :disabled="saving" @click="drawerVisible = false">
            {{ canManage ? t('common.cancel') : t('common.close') }}
          </t-button>
          <t-button v-if="canManage" theme="primary" :loading="saving" @click="handleSave">
            {{ t('common.save') }}
          </t-button>
        </div>
      </template>
    </t-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { DialogPlugin, MessagePlugin } from 'tdesign-vue-next'
import EmptyState from '@/components/EmptyState.vue'
import {
  createOntologySQLAttribute,
  deleteOntologySQLAttribute,
  getOntologyTerms,
  listOntologySQLAttributes,
  updateOntologySQLAttribute,
  validateOntologySQLAttribute,
  type OntologyCertifiedFilter,
  type OntologySQLAttribute,
  type OntologySQLAttributeValidateResult,
  type OntologyTermDetail,
} from '@/api/ontology'
import {
  ONTOLOGY_SELECTOR_PAGE_SIZE,
  buildEmbeddingSyncWarning,
  ensureSelectedTermOption,
  filterSelectOptionsWithSelected,
  formatPreviewCellValue,
  mergeOntologyTerms,
  validateSQLAttributeForm,
} from '../ontologyState'

const props = defineProps<{
  databaseId: string
  terms: OntologyTermDetail[]
  termsHasMore?: boolean
  canManage: boolean
}>()

const emit = defineEmits<{
  changed: []
  'sync-warning': [warning: string]
}>()

const { t } = useI18n()

const items = ref<OntologySQLAttribute[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const loading = ref(false)
const search = ref('')
const termFilter = ref('')
const certifiedFilter = ref<OntologyCertifiedFilter>('all')
const busyAttrId = ref('')
const localSyncWarning = ref('')

const drawerVisible = ref(false)
const editingAttr = ref<OntologySQLAttribute | null>(null)
const draftTermId = ref('')
const draftName = ref('')
const draftDescription = ref('')
const draftSQL = ref('')
const draftCertified = ref(false)
const formErrors = ref<Record<string, string>>({})
const saving = ref(false)
const validating = ref(false)
const validateMode = ref<'static' | 'dry_run'>('dry_run')
const validateResult = ref<OntologySQLAttributeValidateResult | null>(null)

const extraRemoteTerms = ref<OntologyTermDetail[]>([])

const filterTermSearchQuery = ref('')
const filterTermSearching = ref(false)
const filterTermMatchedIds = ref<Set<string>>(new Set())
let filterTermSearchSeq = 0
let filterTermSearchTimer: ReturnType<typeof setTimeout> | null = null

const drawerTermSearchQuery = ref('')
const drawerTermSearching = ref(false)
const drawerTermMatchedIds = ref<Set<string>>(new Set())
let drawerTermSearchSeq = 0
let drawerTermSearchTimer: ReturnType<typeof setTimeout> | null = null

const mergedTerms = computed(() =>
  mergeOntologyTerms(props.terms, extraRemoteTerms.value),
)

const termOptions = computed(() =>
  mergedTerms.value.map((item) => ({
    label:
      item.display_name && item.display_name !== item.name
        ? `${item.display_name} (${item.name})`
        : item.name,
    value: item.id,
  })),
)

const filteredToolbarTermOptions = computed(() =>
  filterSelectOptionsWithSelected(
    termOptions.value,
    filterTermSearchQuery.value,
    termFilter.value,
    filterTermMatchedIds.value,
  ),
)

const drawerTermOptions = computed(() =>
  ensureSelectedTermOption(
    termOptions.value,
    editingAttr.value?.term_id || draftTermId.value,
    editingAttr.value?.term_name,
  ),
)

const filteredDrawerTermOptions = computed(() =>
  filterSelectOptionsWithSelected(
    drawerTermOptions.value,
    drawerTermSearchQuery.value,
    draftTermId.value,
    drawerTermMatchedIds.value,
  ),
)

function clearTermSearchTimers() {
  if (filterTermSearchTimer !== null) {
    clearTimeout(filterTermSearchTimer)
    filterTermSearchTimer = null
  }
  if (drawerTermSearchTimer !== null) {
    clearTimeout(drawerTermSearchTimer)
    drawerTermSearchTimer = null
  }
}

onBeforeUnmount(() => {
  clearTermSearchTimers()
})

function triggerTermSearch(target: 'filter' | 'drawer', keyword: string) {
  const kw = (keyword || '').trim()
  const queryRef = target === 'filter' ? filterTermSearchQuery : drawerTermSearchQuery
  const matchedRef = target === 'filter' ? filterTermMatchedIds : drawerTermMatchedIds
  const searchingRef = target === 'filter' ? filterTermSearching : drawerTermSearching

  if (target === 'filter') {
    if (filterTermSearchTimer !== null) {
      clearTimeout(filterTermSearchTimer)
      filterTermSearchTimer = null
    }
  } else if (drawerTermSearchTimer !== null) {
    clearTimeout(drawerTermSearchTimer)
    drawerTermSearchTimer = null
  }

  queryRef.value = kw
  const seq = target === 'filter' ? ++filterTermSearchSeq : ++drawerTermSearchSeq

  if (!kw || !props.termsHasMore) {
    matchedRef.value = new Set()
    searchingRef.value = false
    return
  }

  const targetDbId = props.databaseId
  if (!targetDbId) return

  searchingRef.value = true
  const timer = setTimeout(async () => {
    try {
      const res = await getOntologyTerms(targetDbId, {
        search: kw,
        page: 1,
        page_size: ONTOLOGY_SELECTOR_PAGE_SIZE,
      })
      const currentSeq = target === 'filter' ? filterTermSearchSeq : drawerTermSearchSeq
      if (seq !== currentSeq || props.databaseId !== targetDbId) return
      const fetched = res.data?.terms || []
      extraRemoteTerms.value = mergeOntologyTerms(extraRemoteTerms.value, fetched)
      matchedRef.value = new Set(fetched.map((item) => item.id))
    } catch {
      // Keep existing local options on transient search error.
    } finally {
      const currentSeq = target === 'filter' ? filterTermSearchSeq : drawerTermSearchSeq
      if (seq === currentSeq) {
        searchingRef.value = false
      }
    }
  }, 250)

  if (target === 'filter') {
    filterTermSearchTimer = timer
  } else {
    drawerTermSearchTimer = timer
  }
}

function handleFilterTermSearch(keyword: string) {
  triggerTermSearch('filter', keyword)
}

function handleDrawerTermSearch(keyword: string) {
  triggerTermSearch('drawer', keyword)
}

function handleFilterTermPopupVisible(visible: boolean) {
  if (!visible) {
    triggerTermSearch('filter', '')
  }
}

function handleDrawerTermPopupVisible(visible: boolean) {
  if (!visible) {
    triggerTermSearch('drawer', '')
  }
}

const drawerTitle = computed(() => {
  if (!props.canManage) return t('ontology.sqlAttr.viewBtn')
  return editingAttr.value ? t('ontology.sqlAttr.editTitle') : t('ontology.sqlAttr.createBtn')
})

function reportSyncWarning(sync?: { embedding_synced: boolean; embedding_warning?: string }) {
  const msg = buildEmbeddingSyncWarning(sync, t('ontology.governance.embeddingNotSyncedFallback'))
  if (!msg) return
  localSyncWarning.value = msg
  emit('sync-warning', msg)
}

async function loadItems(targetPage = page.value) {
  if (!props.databaseId) return
  page.value = targetPage
  loading.value = true
  try {
    const res = await listOntologySQLAttributes(props.databaseId, {
      term_id: termFilter.value || undefined,
      certified: certifiedFilter.value,
      search: search.value.trim() || undefined,
      page: targetPage,
      page_size: pageSize,
    })
    items.value = res.data?.items || []
    total.value = res.data?.total ?? 0
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.messages.loadFailed'))
  } finally {
    loading.value = false
  }
}

function setTermFilter(termId: string) {
  triggerTermSearch('filter', '')
  termFilter.value = termId || ''
  void loadItems(1)
}

defineExpose({ reload: () => loadItems(1), setTermFilter })

watch(
  () => props.databaseId,
  (id) => {
    clearTermSearchTimers()
    filterTermSearchSeq++
    drawerTermSearchSeq++
    extraRemoteTerms.value = []
    filterTermSearchQuery.value = ''
    filterTermMatchedIds.value = new Set()
    filterTermSearching.value = false
    drawerTermSearchQuery.value = ''
    drawerTermMatchedIds.value = new Set()
    drawerTermSearching.value = false
    if (!id) return
    items.value = []
    total.value = 0
    localSyncWarning.value = ''
    void loadItems(1)
  },
  { immediate: true },
)

function openCreateDrawer() {
  editingAttr.value = null
  triggerTermSearch('drawer', '')
  draftTermId.value = termFilter.value || mergedTerms.value[0]?.id || ''
  draftName.value = ''
  draftDescription.value = ''
  draftSQL.value = ''
  draftCertified.value = false
  formErrors.value = {}
  validateResult.value = null
  drawerVisible.value = true
}

function openEditDrawer(item: OntologySQLAttribute) {
  editingAttr.value = item
  triggerTermSearch('drawer', '')
  draftTermId.value = item.term_id
  draftName.value = item.name
  draftDescription.value = item.description || ''
  draftSQL.value = item.sql_expression
  draftCertified.value = Boolean(item.certified)
  formErrors.value = {}
  validateResult.value = null
  drawerVisible.value = true
}

async function handleValidate(dryRun: boolean) {
  if (!props.databaseId) return
  if (!draftSQL.value.trim()) {
    formErrors.value = { ...formErrors.value, sql_expression: 'ontology.sqlAttr.errors.sqlRequired' }
    return
  }
  formErrors.value = {}
  validateMode.value = dryRun ? 'dry_run' : 'static'
  validating.value = true
  try {
    const res = await validateOntologySQLAttribute(props.databaseId, {
      term_id: draftTermId.value || undefined,
      sql_expression: draftSQL.value.trim(),
      dry_run: dryRun,
    })
    validateResult.value = res.data
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.sqlAttr.validateFailed'))
  } finally {
    validating.value = false
  }
}

async function handleSave() {
  if (!props.databaseId) return
  const errs = validateSQLAttributeForm({
    term_id: draftTermId.value,
    name: draftName.value,
    sql_expression: draftSQL.value,
  })
  formErrors.value = errs
  if (Object.keys(errs).length > 0) return

  saving.value = true
  try {
    if (editingAttr.value) {
      const res = await updateOntologySQLAttribute(props.databaseId, editingAttr.value.id, {
        term_id: draftTermId.value,
        name: draftName.value.trim(),
        description: draftDescription.value.trim(),
        sql_expression: draftSQL.value.trim(),
        certified: draftCertified.value,
      })
      reportSyncWarning(res.data)
    } else {
      const res = await createOntologySQLAttribute(props.databaseId, {
        term_id: draftTermId.value,
        name: draftName.value.trim(),
        description: draftDescription.value.trim(),
        sql_expression: draftSQL.value.trim(),
        certified: draftCertified.value,
      })
      reportSyncWarning(res.data)
    }
    MessagePlugin.success(t('ontology.governance.saveSuccess'))
    drawerVisible.value = false
    await loadItems(editingAttr.value ? page.value : 1)
    emit('changed')
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
  } finally {
    saving.value = false
  }
}

async function handleToggleCertify(item: OntologySQLAttribute) {
  if (!props.databaseId) return
  busyAttrId.value = item.id
  try {
    const res = await updateOntologySQLAttribute(props.databaseId, item.id, {
      certified: !item.certified,
    })
    reportSyncWarning(res.data)
    MessagePlugin.success(t('ontology.governance.saveSuccess'))
    await loadItems(page.value)
    emit('changed')
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
  } finally {
    busyAttrId.value = ''
  }
}

function handleDelete(item: OntologySQLAttribute) {
  const dlg = DialogPlugin.confirm({
    header: t('ontology.sqlAttr.deleteTitle'),
    body: t('ontology.sqlAttr.deleteBody', { name: item.name }),
    confirmBtn: { content: t('ontology.actions.delete'), theme: 'danger' },
    cancelBtn: t('common.cancel'),
    onConfirm: async () => {
      busyAttrId.value = item.id
      try {
        const res = await deleteOntologySQLAttribute(props.databaseId, item.id)
        reportSyncWarning(res.data)
        MessagePlugin.success(t('ontology.sqlAttr.deleteSuccess'))
        dlg.destroy()
        await loadItems(1)
        emit('changed')
      } catch (err: any) {
        MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
      } finally {
        busyAttrId.value = ''
      }
    },
  })
}
</script>

<style scoped lang="less">
.sql-workbench {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.tab-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  margin-top: 12px;
}

.toolbar-filters,
.toolbar-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.tab-search-input {
  width: 240px;
}

.term-filter-select {
  width: 210px;
}

.tab-loading {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 180px;
}

.sql-list-wrap {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.sql-cards-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.sql-card {
  padding: 12px 14px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.sql-card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}

.sql-card-title-group,
.row-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.sql-name {
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.sql-desc {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.sql-code-preview {
  margin: 0;
  padding: 8px 10px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  font-family: var(--app-font-mono, monospace);
  font-size: var(--app-text-xs);
  color: var(--td-text-color-primary);
  white-space: pre-wrap;
  word-break: break-word;
}

.list-pagination {
  display: flex;
  justify-content: flex-end;
}

.editor-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.form-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.form-label {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-text-color-primary);

  &.required::after {
    content: ' *';
    color: var(--td-error-color);
  }
}

.form-hint {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.form-error {
  font-size: var(--app-text-xs);
  color: var(--td-error-color);
}

.sql-label-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}

.validate-btns {
  display: flex;
  align-items: center;
  gap: 6px;
}

.sql-textarea :deep(textarea) {
  font-family: var(--app-font-mono, monospace);
  font-size: var(--app-text-xs);
}

.switch-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
}

.switch-meta {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.switch-title {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.switch-hint {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.validate-panel {
  padding: 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.validate-meta-row,
.ref-group {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.ref-label {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-secondary);
}

.error-list {
  margin: 0;
  padding-left: 18px;
  font-size: var(--app-text-xs);
  color: var(--td-error-color);
}

.preview-section {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.preview-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.truncated-hint {
  font-weight: 400;
  color: var(--td-warning-color);
}

.data-table-scroll {
  overflow-x: auto;
}

.ontology-table {
  width: 100%;
  border-collapse: collapse;
  background: var(--td-bg-color-container);

  th,
  td {
    padding: 6px 8px;
    border-bottom: 1px solid var(--td-component-stroke);
    text-align: left;
    font-size: var(--app-text-xs);
  }

  th {
    font-weight: 600;
    color: var(--td-text-color-secondary);
    background: var(--td-bg-color-secondarycontainer);
    white-space: nowrap;
  }
}

.empty-preview-cell {
  text-align: center;
  color: var(--td-text-color-secondary);
}

.mono-text {
  font-family: var(--app-font-mono, monospace);
  font-size: var(--app-text-xs);
}

.drawer-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>

<template>
  <div class="semantic-fk-manager">
    <div v-if="fks.length > 0 || canManage" class="terms-section-block">
      <div class="section-header-row">
        <h4>{{ t('ontology.detail.allSemanticFKs') }} ({{ visibleFKs.length }})</h4>
        <div class="section-actions">
          <label v-if="rejectedCount > 0" class="inline-switch">
            <span>{{ t('ontology.governance.showRejectedFKs', { count: rejectedCount }) }}</span>
            <t-switch v-model="showRejected" size="small" />
          </label>
          <t-button
            v-if="canManage"
            size="small"
            theme="primary"
            variant="outline"
            @click="openCreateFKDialog"
          >
            <template #icon><t-icon name="add" /></template>
            {{ t('ontology.governance.addManualFK') }}
          </t-button>
        </div>
      </div>

      <div v-if="visibleFKs.length === 0" class="empty-inline">
        {{ t('ontology.governance.noSemanticFKs') }}
      </div>
      <div v-else class="data-table-scroll">
        <table class="ontology-table">
          <thead>
            <tr>
              <th>{{ t('ontology.detail.fkSource') }}</th>
              <th>{{ t('ontology.detail.fkTarget') }}</th>
              <th>{{ t('ontology.detail.fkType') }}</th>
              <th v-if="canManage">{{ t('ontology.governance.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="fk in visibleFKs"
              :key="fk.id"
              :class="{ 'is-rejected-row': fk.is_rejected }"
            >
              <td>
                <span class="mono-text">
                  {{ fk.source_schema }}.{{ fk.source_table }}.{{ fk.source_column }}
                </span>
              </td>
              <td>
                <span class="mono-text">
                  {{ fk.target_schema }}.{{ fk.target_table }}.{{ fk.target_column }}
                </span>
              </td>
              <td>
                <div class="fk-tags">
                  <t-tag
                    size="small"
                    :theme="fk.source_type === 'manual' ? 'primary' : 'default'"
                    variant="light"
                  >
                    {{ fkSourceLabel(fk.source_type) }}
                  </t-tag>
                  <t-tag v-if="fk.is_data_backed" size="small" theme="success" variant="light">
                    {{ t('ontology.detail.fkDataBacked') }}
                  </t-tag>
                  <t-tag v-if="fk.is_default_join" size="small" theme="primary" variant="light">
                    {{ t('ontology.detail.fkDefaultJoin') }}
                  </t-tag>
                  <t-tag v-if="fk.certified" size="small" theme="success" variant="outline">
                    {{ t('ontology.detail.certified') }}
                  </t-tag>
                  <t-tag v-if="fk.is_rejected" size="small" theme="danger" variant="light">
                    {{ t('ontology.governance.rejected') }}
                  </t-tag>
                </div>
              </td>
              <td v-if="canManage">
                <div class="row-actions">
                  <template v-if="!fk.is_rejected">
                    <t-button
                      size="small"
                      variant="text"
                      :loading="busyFKId === fk.id"
                      @click="handleToggleDefaultJoin(fk)"
                    >
                      {{
                        fk.is_default_join
                          ? t('ontology.governance.unsetDefaultJoin')
                          : t('ontology.governance.setDefaultJoin')
                      }}
                    </t-button>
                    <t-button
                      size="small"
                      variant="text"
                      :loading="busyFKId === fk.id"
                      @click="handleToggleFKCertified(fk)"
                    >
                      {{
                        fk.certified
                          ? t('ontology.governance.uncertify')
                          : t('ontology.governance.certify')
                      }}
                    </t-button>
                    <t-button
                      size="small"
                      variant="text"
                      theme="danger"
                      :loading="busyFKId === fk.id"
                      @click="handleDeleteOrRejectFK(fk)"
                    >
                      {{
                        fk.source_type === 'manual'
                          ? t('ontology.actions.delete')
                          : t('ontology.governance.rejectFK')
                      }}
                    </t-button>
                  </template>
                  <t-button
                    v-else
                    size="small"
                    variant="text"
                    theme="primary"
                    :loading="busyFKId === fk.id"
                    @click="handleRestoreFK(fk)"
                  >
                    {{ t('ontology.governance.restoreFK') }}
                  </t-button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <div v-if="families.length > 0 || canManage" class="terms-section-block">
      <div class="section-header-row">
        <h4>{{ t('ontology.detail.termFamilies') }} ({{ families.length }})</h4>
        <t-button
          v-if="canManage"
          size="small"
          variant="outline"
          @click="openCreateFamilyDialog"
        >
          <template #icon><t-icon name="add" /></template>
          {{ t('ontology.governance.addTermFamily') }}
        </t-button>
      </div>

      <div v-if="families.length === 0" class="empty-inline">
        {{ t('ontology.governance.noTermFamilies') }}
      </div>
      <div v-else class="family-cards">
        <div v-for="fam in families" :key="fam.id" class="family-card">
          <div class="family-card-header">
            <div class="family-title-group">
              <span class="family-name">{{ fam.name }}</span>
              <span v-if="fam.pattern" class="family-pattern">
                {{ t('ontology.detail.familyPattern') }}: {{ fam.pattern }}
              </span>
              <t-tag
                size="small"
                :theme="fam.certified ? 'success' : 'default'"
                variant="light"
              >
                {{ fam.certified ? t('ontology.detail.certified') : t('ontology.governance.draft') }}
              </t-tag>
            </div>
            <div v-if="canManage" class="row-actions">
              <t-button
                size="small"
                variant="text"
                :loading="busyFamilyId === fam.id"
                @click="handleToggleFamilyCertified(fam)"
              >
                {{
                  fam.certified
                    ? t('ontology.governance.uncertify')
                    : t('ontology.governance.certify')
                }}
              </t-button>
              <t-button size="small" variant="text" @click="openEditFamilyDialog(fam)">
                {{ t('ontology.governance.edit') }}
              </t-button>
              <t-button
                size="small"
                variant="text"
                theme="danger"
                :loading="busyFamilyId === fam.id"
                @click="handleDeleteFamily(fam)"
              >
                {{ t('ontology.actions.delete') }}
              </t-button>
            </div>
          </div>

          <div v-if="fam.term_ids?.length" class="family-members">
            <t-tag v-for="tid in fam.term_ids" :key="tid" size="small" variant="outline">
              {{ resolveTermLabel(tid) }}
            </t-tag>
          </div>
        </div>
      </div>
    </div>

    <t-dialog
      v-model:visible="fkDialogVisible"
      :header="t('ontology.governance.addManualFK')"
      width="560px"
      :close-on-overlay-click="false"
      :confirm-btn="{ content: t('common.save'), loading: creatingFK }"
      :cancel-btn="t('common.cancel')"
      destroy-on-close
      @confirm="handleSubmitManualFK"
    >
      <div class="dialog-form">
        <div v-if="loadingCatalogOptions" class="dialog-loading">
          <t-loading size="small" />
        </div>
        <template v-else>
          <div class="form-row-2col">
            <div class="form-field">
              <label class="form-label required">{{ t('ontology.governance.sourceTable') }}</label>
              <t-select
                v-model="sourceTableId"
                filterable
                :loading="sourceTableSearching"
                :options="sourceTableSelectOptions"
                :placeholder="t('ontology.governance.selectTablePlaceholder')"
                @search="handleSourceTableSearch"
                @popup-visible-change="handleSourceTablePopupVisible"
                @change="sourceColumnId = ''"
              />
            </div>
            <div class="form-field">
              <label class="form-label required">{{ t('ontology.governance.sourceColumn') }}</label>
              <t-select
                v-model="sourceColumnId"
                filterable
                :disabled="!sourceTableId"
                :options="sourceColumnOptions"
                :placeholder="t('ontology.governance.selectColumnPlaceholder')"
              />
            </div>
          </div>

          <div class="form-row-2col">
            <div class="form-field">
              <label class="form-label required">{{ t('ontology.governance.targetTable') }}</label>
              <t-select
                v-model="targetTableId"
                filterable
                :loading="targetTableSearching"
                :options="targetTableSelectOptions"
                :placeholder="t('ontology.governance.selectTablePlaceholder')"
                @search="handleTargetTableSearch"
                @popup-visible-change="handleTargetTablePopupVisible"
                @change="targetColumnId = ''"
              />
            </div>
            <div class="form-field">
              <label class="form-label required">{{ t('ontology.governance.targetColumn') }}</label>
              <t-select
                v-model="targetColumnId"
                filterable
                :disabled="!targetTableId"
                :options="targetColumnOptions"
                :placeholder="t('ontology.governance.selectColumnPlaceholder')"
              />
            </div>
          </div>

          <div v-if="fkFormError" class="form-error">{{ fkFormError }}</div>

          <div class="switch-row">
            <div class="switch-meta">
              <div class="switch-title">{{ t('ontology.detail.fkDefaultJoin') }}</div>
              <div class="switch-hint">{{ t('ontology.governance.defaultJoinHint') }}</div>
            </div>
            <t-switch v-model="fkIsDefaultJoin" />
          </div>

          <div class="switch-row">
            <div class="switch-meta">
              <div class="switch-title">{{ t('ontology.governance.verifyJoinLabel') }}</div>
              <div class="switch-hint">{{ t('ontology.governance.verifyJoinHint') }}</div>
            </div>
            <t-switch v-model="fkVerifyJoin" />
          </div>

          <div class="switch-row">
            <div class="switch-meta">
              <div class="switch-title">{{ t('ontology.governance.certifyLabel') }}</div>
            </div>
            <t-switch v-model="fkCertified" />
          </div>
        </template>
      </div>
    </t-dialog>

    <t-dialog
      v-model:visible="familyDialogVisible"
      :header="
        editingFamily
          ? t('ontology.governance.editTermFamily')
          : t('ontology.governance.addTermFamily')
      "
      width="540px"
      :close-on-overlay-click="false"
      :confirm-btn="{ content: t('common.save'), loading: savingFamily }"
      :cancel-btn="t('common.cancel')"
      destroy-on-close
      @confirm="handleSubmitFamily"
    >
      <div class="dialog-form">
        <div class="form-field">
          <label class="form-label required">{{ t('ontology.governance.familyNameLabel') }}</label>
          <t-input
            v-model="familyName"
            :placeholder="t('ontology.governance.familyNamePlaceholder')"
            :status="familyErrors.name ? 'error' : 'default'"
          />
          <span v-if="familyErrors.name" class="form-error">{{ t(familyErrors.name) }}</span>
        </div>

        <div class="form-field">
          <label class="form-label">{{ t('ontology.detail.familyPattern') }}</label>
          <t-input
            v-model="familyPattern"
            :placeholder="t('ontology.governance.familyPatternPlaceholder')"
          />
        </div>

        <div class="form-field">
          <label class="form-label required">{{ t('ontology.governance.familyTermsLabel') }}</label>
          <t-select
            v-model="familyTermIds"
            multiple
            filterable
            :loading="searchingTerms"
            :options="filteredFamilyTermSelectOptions"
            :placeholder="t('ontology.governance.familyTermsPlaceholder')"
            :status="familyErrors.term_ids ? 'error' : 'default'"
            @search="handleTermRemoteSearch"
            @popup-visible-change="handleTermPopupVisible"
          />
          <span v-if="familyErrors.term_ids" class="form-error">{{ t(familyErrors.term_ids) }}</span>
        </div>

        <div class="switch-row">
          <div class="switch-meta">
            <div class="switch-title">{{ t('ontology.governance.certifyLabel') }}</div>
          </div>
          <t-switch v-model="familyCertified" />
        </div>
      </div>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { DialogPlugin, MessagePlugin } from 'tdesign-vue-next'
import {
  createOntologySemanticFK,
  createOntologyTermFamily,
  deleteOntologySemanticFK,
  deleteOntologyTermFamily,
  getOntologyCatalog,
  getOntologyTerms,
  updateOntologySemanticFK,
  updateOntologyTermFamily,
  type OntologyCatalog,
  type OntologyFKSourceType,
  type OntologySemanticFK,
  type OntologyTermDetail,
  type OntologyTermFamily,
} from '@/api/ontology'
import {
  ONTOLOGY_SELECTOR_PAGE_SIZE,
  buildCatalogColumnOptions,
  collectPaginatedPages,
  ensureSelectedTermOption,
  filterSelectOptionsWithSelected,
  filterSemanticFKsByRejected,
  mergeCatalogTableOptions,
  mergeOntologyTerms,
  validateManualFKSelection,
  validateTermFamilyForm,
  type CatalogTableSelectorOption,
} from '../ontologyState'

const props = defineProps<{
  databaseId: string
  fks: OntologySemanticFK[]
  families: OntologyTermFamily[]
  terms: OntologyTermDetail[]
  allTerms?: OntologyTermDetail[]
  termsHasMore?: boolean
  catalog?: OntologyCatalog | null
  canManage: boolean
}>()

const emit = defineEmits<{
  changed: []
}>()

const { t } = useI18n()

const showRejected = ref(false)
const busyFKId = ref('')
const busyFamilyId = ref('')

const fkDialogVisible = ref(false)
const loadingCatalogOptions = ref(false)
const creatingFK = ref(false)
const catalogTableOptions = ref<CatalogTableSelectorOption[]>([])
const catalogHasMore = ref(false)
let catalogLoadSeq = 0

const sourceTableSearchQuery = ref('')
const sourceTableSearching = ref(false)
const sourceTableMatchedIds = ref<Set<string>>(new Set())
let sourceTableSearchSeq = 0
let sourceTableSearchTimer: ReturnType<typeof setTimeout> | null = null

const targetTableSearchQuery = ref('')
const targetTableSearching = ref(false)
const targetTableMatchedIds = ref<Set<string>>(new Set())
let targetTableSearchSeq = 0
let targetTableSearchTimer: ReturnType<typeof setTimeout> | null = null

const sourceTableId = ref('')
const sourceColumnId = ref('')
const targetTableId = ref('')
const targetColumnId = ref('')
const fkIsDefaultJoin = ref(false)
const fkVerifyJoin = ref(true)
const fkCertified = ref(true)
const fkFormError = ref('')

const familyDialogVisible = ref(false)
const editingFamily = ref<OntologyTermFamily | null>(null)
const savingFamily = ref(false)
const familyName = ref('')
const familyPattern = ref('')
const familyTermIds = ref<string[]>([])
const familyCertified = ref(true)
const familyErrors = ref<Record<string, string>>({})
const extraRemoteTerms = ref<OntologyTermDetail[]>([])
const familyTermSearchQuery = ref('')
const searchingTerms = ref(false)
const termSearchMatchedIds = ref<Set<string>>(new Set())
let termSearchSeq = 0
let termSearchTimer: ReturnType<typeof setTimeout> | null = null

const rejectedCount = computed(() => props.fks.filter((f) => f.is_rejected).length)

const visibleFKs = computed(() => filterSemanticFKsByRejected(props.fks, showRejected.value))

const termLookup = computed(() => {
  const merged = mergeOntologyTerms(
    mergeOntologyTerms(props.terms, props.allTerms || []),
    extraRemoteTerms.value,
  )
  const map = new Map<string, OntologyTermDetail>()
  for (const item of merged) map.set(item.id, item)
  return map
})

const termSelectOptions = computed(() =>
  Array.from(termLookup.value.values()).map((item) => ({
    label:
      item.display_name && item.display_name !== item.name
        ? `${item.display_name} (${item.name})`
        : item.name,
    value: item.id,
  })),
)

const familyTermSelectOptions = computed(() => {
  let opts = termSelectOptions.value
  for (const tid of familyTermIds.value) {
    opts = ensureSelectedTermOption(opts, tid, resolveTermLabel(tid))
  }
  return opts
})

const filteredFamilyTermSelectOptions = computed(() =>
  filterSelectOptionsWithSelected(
    familyTermSelectOptions.value,
    familyTermSearchQuery.value,
    familyTermIds.value,
    termSearchMatchedIds.value,
  ),
)

const tableSelectOptions = computed(() =>
  catalogTableOptions.value.map((tbl) => ({
    label: tbl.fullName,
    value: tbl.tableId,
  })),
)

const sourceTableSelectOptions = computed(() =>
  filterSelectOptionsWithSelected(
    tableSelectOptions.value,
    sourceTableSearchQuery.value,
    sourceTableId.value,
    sourceTableMatchedIds.value,
  ),
)

const targetTableSelectOptions = computed(() =>
  filterSelectOptionsWithSelected(
    tableSelectOptions.value,
    targetTableSearchQuery.value,
    targetTableId.value,
    targetTableMatchedIds.value,
  ),
)

const sourceColumnOptions = computed(() => {
  const tbl = catalogTableOptions.value.find((item) => item.tableId === sourceTableId.value)
  return (tbl?.columns || []).map((col) => ({
    label: `${col.name} (${col.dataType})`,
    value: col.id,
  }))
})

const targetColumnOptions = computed(() => {
  const tbl = catalogTableOptions.value.find((item) => item.tableId === targetTableId.value)
  return (tbl?.columns || []).map((col) => ({
    label: `${col.name} (${col.dataType})`,
    value: col.id,
  }))
})

function fkSourceLabel(sourceType: OntologyFKSourceType): string {
  if (sourceType === 'declared') return t('ontology.detail.fkTypeDeclared')
  if (sourceType === 'manual') return t('ontology.governance.fkTypeManual')
  return t('ontology.detail.fkTypeInferred')
}

function resolveTermLabel(termId: string): string {
  const item = termLookup.value.get(termId)
  if (!item) return termId
  return item.display_name || item.name
}

function clearRemoteSearchTimers() {
  if (sourceTableSearchTimer !== null) {
    clearTimeout(sourceTableSearchTimer)
    sourceTableSearchTimer = null
  }
  if (targetTableSearchTimer !== null) {
    clearTimeout(targetTableSearchTimer)
    targetTableSearchTimer = null
  }
  if (termSearchTimer !== null) {
    clearTimeout(termSearchTimer)
    termSearchTimer = null
  }
}

onBeforeUnmount(() => {
  clearRemoteSearchTimers()
})

watch(
  () => props.databaseId,
  () => {
    clearRemoteSearchTimers()
    catalogLoadSeq++
    sourceTableSearchSeq++
    targetTableSearchSeq++
    termSearchSeq++
    catalogTableOptions.value = []
    catalogHasMore.value = false
    sourceTableSearchQuery.value = ''
    sourceTableMatchedIds.value = new Set()
    sourceTableSearching.value = false
    targetTableSearchQuery.value = ''
    targetTableMatchedIds.value = new Set()
    targetTableSearching.value = false
    extraRemoteTerms.value = []
    familyTermSearchQuery.value = ''
    termSearchMatchedIds.value = new Set()
    searchingTerms.value = false
  },
)

function triggerTableSearch(side: 'source' | 'target', keyword: string) {
  const kw = (keyword || '').trim()
  const queryRef = side === 'source' ? sourceTableSearchQuery : targetTableSearchQuery
  const matchedRef = side === 'source' ? sourceTableMatchedIds : targetTableMatchedIds
  const searchingRef = side === 'source' ? sourceTableSearching : targetTableSearching

  if (side === 'source') {
    if (sourceTableSearchTimer !== null) {
      clearTimeout(sourceTableSearchTimer)
      sourceTableSearchTimer = null
    }
  } else if (targetTableSearchTimer !== null) {
    clearTimeout(targetTableSearchTimer)
    targetTableSearchTimer = null
  }

  queryRef.value = kw
  const seq = side === 'source' ? ++sourceTableSearchSeq : ++targetTableSearchSeq

  if (!kw || !catalogHasMore.value) {
    matchedRef.value = new Set()
    searchingRef.value = false
    return
  }

  const targetDbId = props.databaseId
  if (!targetDbId) return

  searchingRef.value = true
  const timer = setTimeout(async () => {
    try {
      const res = await getOntologyCatalog(targetDbId, {
        search: kw,
        page: 1,
        page_size: ONTOLOGY_SELECTOR_PAGE_SIZE,
      })
      const currentSeq = side === 'source' ? sourceTableSearchSeq : targetTableSearchSeq
      if (seq !== currentSeq || props.databaseId !== targetDbId) return
      const fetched = buildCatalogColumnOptions(res.data || null)
      catalogTableOptions.value = mergeCatalogTableOptions(catalogTableOptions.value, fetched)
      matchedRef.value = new Set(fetched.map((item) => item.tableId))
    } catch {
      // Keep existing local options on transient search error.
    } finally {
      const currentSeq = side === 'source' ? sourceTableSearchSeq : targetTableSearchSeq
      if (seq === currentSeq) {
        searchingRef.value = false
      }
    }
  }, 250)

  if (side === 'source') {
    sourceTableSearchTimer = timer
  } else {
    targetTableSearchTimer = timer
  }
}

function handleSourceTableSearch(keyword: string) {
  triggerTableSearch('source', keyword)
}

function handleTargetTableSearch(keyword: string) {
  triggerTableSearch('target', keyword)
}

function handleSourceTablePopupVisible(visible: boolean) {
  if (!visible) {
    triggerTableSearch('source', '')
  }
}

function handleTargetTablePopupVisible(visible: boolean) {
  if (!visible) {
    triggerTableSearch('target', '')
  }
}

function handleTermRemoteSearch(keyword: string) {
  const kw = (keyword || '').trim()
  if (termSearchTimer !== null) {
    clearTimeout(termSearchTimer)
    termSearchTimer = null
  }
  familyTermSearchQuery.value = kw
  const seq = ++termSearchSeq
  if (!kw || !props.termsHasMore) {
    termSearchMatchedIds.value = new Set()
    searchingTerms.value = false
    return
  }
  const targetDbId = props.databaseId
  if (!targetDbId) return

  searchingTerms.value = true
  termSearchTimer = setTimeout(async () => {
    try {
      const res = await getOntologyTerms(targetDbId, {
        search: kw,
        page: 1,
        page_size: ONTOLOGY_SELECTOR_PAGE_SIZE,
      })
      if (seq !== termSearchSeq || props.databaseId !== targetDbId) return
      const fetched = res.data?.terms || []
      extraRemoteTerms.value = mergeOntologyTerms(extraRemoteTerms.value, fetched)
      termSearchMatchedIds.value = new Set(fetched.map((item) => item.id))
    } catch {
      // Keep existing local options on transient search error.
    } finally {
      if (seq === termSearchSeq) {
        searchingTerms.value = false
      }
    }
  }, 250)
}

function handleTermPopupVisible(visible: boolean) {
  if (!visible) {
    handleTermRemoteSearch('')
  }
}

async function openCreateFKDialog() {
  sourceTableId.value = ''
  sourceColumnId.value = ''
  targetTableId.value = ''
  targetColumnId.value = ''
  fkIsDefaultJoin.value = false
  fkVerifyJoin.value = true
  fkCertified.value = true
  fkFormError.value = ''
  triggerTableSearch('source', '')
  triggerTableSearch('target', '')
  fkDialogVisible.value = true

  const targetDbId = props.databaseId
  if (!targetDbId) {
    catalogTableOptions.value = buildCatalogColumnOptions(props.catalog || null)
    catalogHasMore.value = false
    return
  }

  const seq = ++catalogLoadSeq
  loadingCatalogOptions.value = true
  try {
    const result = await collectPaginatedPages(
      (page, pageSize) =>
        getOntologyCatalog(targetDbId, {
          page,
          page_size: pageSize,
        }),
      (res) => ({
        items: buildCatalogColumnOptions(res.data || null),
        total: res.data?.total_tables ?? 0,
      }),
      {
        shouldContinue: () =>
          seq === catalogLoadSeq && fkDialogVisible.value && props.databaseId === targetDbId,
      },
    )
    if (seq !== catalogLoadSeq || !fkDialogVisible.value || props.databaseId !== targetDbId) {
      return
    }
    catalogTableOptions.value = mergeCatalogTableOptions([], result.items)
    catalogHasMore.value = result.hasMore
  } catch {
    if (seq === catalogLoadSeq && props.databaseId === targetDbId) {
      catalogTableOptions.value = buildCatalogColumnOptions(props.catalog || null)
      catalogHasMore.value =
        (props.catalog?.total_tables ?? 0) > catalogTableOptions.value.length
    }
  } finally {
    if (seq === catalogLoadSeq) {
      loadingCatalogOptions.value = false
    }
  }
}

async function handleSubmitManualFK() {
  const errCode = validateManualFKSelection(sourceColumnId.value, targetColumnId.value)
  if (errCode) {
    fkFormError.value = t(`ontology.governance.fkErrors.${errCode}`)
    return
  }
  fkFormError.value = ''
  creatingFK.value = true
  try {
    await createOntologySemanticFK(props.databaseId, {
      source_column_id: sourceColumnId.value,
      target_column_id: targetColumnId.value,
      is_default_join: fkIsDefaultJoin.value,
      certified: fkCertified.value,
      verify_join: fkVerifyJoin.value,
    })
    MessagePlugin.success(t('ontology.governance.fkCreated'))
    fkDialogVisible.value = false
    emit('changed')
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
  } finally {
    creatingFK.value = false
  }
}

async function handleToggleDefaultJoin(fk: OntologySemanticFK) {
  busyFKId.value = fk.id
  try {
    await updateOntologySemanticFK(props.databaseId, fk.id, {
      is_default_join: !fk.is_default_join,
    })
    MessagePlugin.success(t('ontology.governance.saveSuccess'))
    emit('changed')
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
  } finally {
    busyFKId.value = ''
  }
}

async function handleToggleFKCertified(fk: OntologySemanticFK) {
  busyFKId.value = fk.id
  try {
    await updateOntologySemanticFK(props.databaseId, fk.id, {
      certified: !fk.certified,
    })
    MessagePlugin.success(t('ontology.governance.saveSuccess'))
    emit('changed')
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
  } finally {
    busyFKId.value = ''
  }
}

async function handleRestoreFK(fk: OntologySemanticFK) {
  busyFKId.value = fk.id
  try {
    await updateOntologySemanticFK(props.databaseId, fk.id, { is_rejected: false })
    MessagePlugin.success(t('ontology.governance.fkRestored'))
    emit('changed')
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
  } finally {
    busyFKId.value = ''
  }
}

function handleDeleteOrRejectFK(fk: OntologySemanticFK) {
  const isManual = fk.source_type === 'manual'
  const pairLabel = `${fk.source_table}.${fk.source_column} -> ${fk.target_table}.${fk.target_column}`
  const dlg = DialogPlugin.confirm({
    header: isManual
      ? t('ontology.governance.deleteFKTitle')
      : t('ontology.governance.rejectFKTitle'),
    body: isManual
      ? t('ontology.governance.deleteFKBody', { pair: pairLabel })
      : t('ontology.governance.rejectFKBody', { pair: pairLabel }),
    confirmBtn: {
      content: isManual ? t('ontology.actions.delete') : t('ontology.governance.rejectFK'),
      theme: 'danger',
    },
    cancelBtn: t('common.cancel'),
    onConfirm: async () => {
      busyFKId.value = fk.id
      try {
        await deleteOntologySemanticFK(props.databaseId, fk.id)
        MessagePlugin.success(
          isManual ? t('ontology.governance.fkDeleted') : t('ontology.governance.fkRejected'),
        )
        dlg.destroy()
        emit('changed')
      } catch (err: any) {
        MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
      } finally {
        busyFKId.value = ''
      }
    },
  })
}

function openCreateFamilyDialog() {
  editingFamily.value = null
  familyName.value = ''
  familyPattern.value = ''
  familyTermIds.value = []
  familyCertified.value = true
  familyErrors.value = {}
  handleTermRemoteSearch('')
  familyDialogVisible.value = true
}

function openEditFamilyDialog(fam: OntologyTermFamily) {
  editingFamily.value = fam
  familyName.value = fam.name || ''
  familyPattern.value = fam.pattern || ''
  familyTermIds.value = [...(fam.term_ids || [])]
  familyCertified.value = Boolean(fam.certified)
  familyErrors.value = {}
  handleTermRemoteSearch('')
  familyDialogVisible.value = true
}

async function handleSubmitFamily() {
  const errs = validateTermFamilyForm({
    name: familyName.value,
    term_ids: familyTermIds.value,
  })
  familyErrors.value = errs
  if (Object.keys(errs).length > 0) return

  savingFamily.value = true
  try {
    if (editingFamily.value) {
      await updateOntologyTermFamily(props.databaseId, editingFamily.value.id, {
        name: familyName.value.trim(),
        pattern: familyPattern.value.trim(),
        term_ids: familyTermIds.value,
        certified: familyCertified.value,
      })
    } else {
      await createOntologyTermFamily(props.databaseId, {
        name: familyName.value.trim(),
        pattern: familyPattern.value.trim(),
        term_ids: familyTermIds.value,
        certified: familyCertified.value,
      })
    }
    MessagePlugin.success(t('ontology.governance.saveSuccess'))
    familyDialogVisible.value = false
    emit('changed')
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
  } finally {
    savingFamily.value = false
  }
}

async function handleToggleFamilyCertified(fam: OntologyTermFamily) {
  busyFamilyId.value = fam.id
  try {
    await updateOntologyTermFamily(props.databaseId, fam.id, {
      certified: !fam.certified,
    })
    MessagePlugin.success(t('ontology.governance.saveSuccess'))
    emit('changed')
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
  } finally {
    busyFamilyId.value = ''
  }
}

function handleDeleteFamily(fam: OntologyTermFamily) {
  const dlg = DialogPlugin.confirm({
    header: t('ontology.governance.deleteFamilyTitle'),
    body: t('ontology.governance.deleteFamilyBody', { name: fam.name }),
    confirmBtn: { content: t('ontology.actions.delete'), theme: 'danger' },
    cancelBtn: t('common.cancel'),
    onConfirm: async () => {
      busyFamilyId.value = fam.id
      try {
        await deleteOntologyTermFamily(props.databaseId, fam.id)
        MessagePlugin.success(t('ontology.governance.familyDeleted'))
        dlg.destroy()
        emit('changed')
      } catch (err: any) {
        MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
      } finally {
        busyFamilyId.value = ''
      }
    },
  })
}
</script>

<style scoped lang="less">
.semantic-fk-manager {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.terms-section-block {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.section-header-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;

  h4 {
    margin: 0;
    font-size: var(--app-text-base);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}

.section-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.inline-switch {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.empty-inline {
  padding: 14px 12px;
  border: 1px dashed var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  text-align: center;
}

.data-table-scroll {
  overflow-x: auto;
}

.ontology-table {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--app-text-sm);

  th,
  td {
    padding: 8px 10px;
    border-bottom: 1px solid var(--td-component-stroke);
    text-align: left;
    vertical-align: middle;
  }

  th {
    font-weight: 600;
    color: var(--td-text-color-secondary);
    background: var(--td-bg-color-secondarycontainer);
    white-space: nowrap;
  }
}

.is-rejected-row {
  opacity: 0.65;
  background: var(--td-bg-color-secondarycontainer);
}

.mono-text {
  font-family: var(--app-font-mono, monospace);
  font-size: var(--app-text-xs);
}

.fk-tags,
.row-actions,
.family-members {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
}

.family-cards {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 360px), 1fr));
  gap: 10px;
}

.family-card {
  padding: 10px 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.family-card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}

.family-title-group {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.family-name {
  font-weight: 600;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
}

.family-pattern {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  font-family: var(--app-font-mono, monospace);
}

.dialog-form {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.dialog-loading {
  display: flex;
  justify-content: center;
  padding: 24px 0;
}

.form-row-2col {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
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

.form-error {
  font-size: var(--app-text-xs);
  color: var(--td-error-color);
}

.switch-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 12px;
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
</style>

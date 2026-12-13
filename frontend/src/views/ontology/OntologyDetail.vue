<template>
  <div class="ontology-detail-page">
    <div class="detail-header">
      <div class="detail-header-left">
        <t-button variant="text" size="small" @click="goBack">
          <template #icon><t-icon name="chevron-left" /></template>
          {{ t('ontology.actions.backToList') }}
        </t-button>
        <div v-if="database" class="detail-title-wrap">
          <div class="detail-title-row">
            <h2>{{ database.name }}</h2>
            <t-tag size="small" variant="light">{{ t(`ontology.dialects.${database.dialect}`) }}</t-tag>
            <span class="detail-endpoint">
              {{ database.host }}:{{ database.port }} / {{ database.database_name }}
            </span>
          </div>
          <p v-if="database.description" class="detail-subtitle">{{ database.description }}</p>
        </div>
      </div>
      <div v-if="database && canManage" class="detail-header-actions">
        <t-button
          variant="outline"
          size="small"
          :loading="testing"
          @click="handleTestConnection"
        >
          <template #icon><t-icon name="link" /></template>
          {{ t('ontology.actions.testConnection') }}
        </t-button>
        <t-button variant="outline" size="small" @click="editModalVisible = true">
          <template #icon><t-icon name="edit-1" /></template>
          {{ t('ontology.actions.edit') }}
        </t-button>
      </div>
    </div>

    <div v-if="loadingDB && !database" class="detail-loading">
      <t-loading />
    </div>

    <div v-else-if="database" class="detail-body">
      <CompilationProgress
        :database-id="databaseId"
        :can-manage="canManage"
        @compiled="handleCompiled"
      />

      <div class="explorer-card">
        <t-tabs v-model="activeTab" @change="handleTabChange">
          <t-tab-panel value="catalog" :label="t('ontology.detail.tabs.catalog')">
            <div class="tab-toolbar">
              <t-input
                v-model="catalogSearch"
                class="tab-search-input"
                clearable
                :placeholder="t('ontology.detail.catalogSearchPlaceholder')"
                @enter="loadCatalog(1)"
                @clear="loadCatalog(1)"
              >
                <template #prefix-icon><t-icon name="search" /></template>
              </t-input>
              <div class="tab-summary">
                <t-tag size="small" variant="light">
                  {{ t('ontology.detail.schemasCount', { count: catalog?.total_schemas ?? 0 }) }}
                </t-tag>
                <t-tag size="small" variant="light">
                  {{ t('ontology.detail.tablesCount', { count: catalog?.total_tables ?? 0 }) }}
                </t-tag>
              </div>
            </div>

            <div v-if="loadingCatalog" class="tab-loading"><t-loading /></div>
            <EmptyState
              v-else-if="!catalog || catalog.schemas.length === 0"
              compact
              icon="table"
              :title="t('ontology.detail.noCatalogTitle')"
              :description="t('ontology.detail.noCatalogDesc')"
            />
            <div v-else class="catalog-split">
              <div class="catalog-tree-pane">
                <div class="schema-list">
                  <div v-for="schema in catalog.schemas" :key="schema.id" class="schema-group">
                    <button
                      type="button"
                      class="schema-header"
                      @click="toggleSchema(schema.name)"
                    >
                      <t-icon
                        :name="expandedSchemas[schema.name] ? 'chevron-down' : 'chevron-right'"
                        size="14px"
                      />
                      <span class="schema-name">{{ schema.name }}</span>
                      <span class="schema-table-count">{{ schema.table_count }}</span>
                    </button>
                    <div v-show="expandedSchemas[schema.name]" class="table-list">
                      <button
                        v-for="table in schema.tables"
                        :key="table.id"
                        type="button"
                        class="table-item"
                        :class="{ 'is-selected': selectedTable?.id === table.id }"
                        @click="selectedTableId = table.id"
                      >
                        <t-icon name="table" size="14px" />
                        <span class="table-name" :title="table.name">{{ table.name }}</span>
                        <span v-if="table.is_junction_table" class="junction-dot" :title="t('ontology.detail.junctionTable')" />
                        <span class="table-rows">{{ table.row_count_est }}</span>
                      </button>
                    </div>
                  </div>
                </div>
                <div v-if="catalog.total_tables > catalogPageSize" class="tree-pagination">
                  <t-pagination
                    v-model:current="catalogPage"
                    :total="catalog.total_tables"
                    :page-size="catalogPageSize"
                    size="small"
                    :show-page-size="false"
                    @current-change="loadCatalog"
                  />
                </div>
              </div>

              <div class="catalog-detail-pane">
                <EmptyState
                  v-if="!selectedTable"
                  compact
                  icon="table"
                  :title="t('ontology.detail.selectTableHint')"
                />
                <template v-else>
                  <div class="table-meta-header">
                    <div class="table-meta-title-row">
                      <h3>{{ selectedTable.schema_name }}.{{ selectedTable.name }}</h3>
                      <t-tag size="small" variant="light">{{ selectedTable.table_type }}</t-tag>
                      <t-tag size="small" variant="light">
                        {{ t('ontology.detail.rowsEstimate', { count: selectedTable.row_count_est }) }}
                      </t-tag>
                      <t-tag v-if="selectedTable.is_junction_table" size="small" theme="warning" variant="light">
                        {{ t('ontology.detail.junctionTable') }}
                      </t-tag>
                      <t-tag v-if="selectedTable.description_certified" size="small" theme="success" variant="light">
                        {{ t('ontology.detail.certified') }}
                      </t-tag>
                    </div>
                    <p class="table-meta-desc">
                      {{ selectedTable.description || t('ontology.noDescription') }}
                    </p>
                  </div>

                  <div class="data-table-scroll">
                    <table class="ontology-table">
                      <thead>
                        <tr>
                          <th>{{ t('ontology.detail.columns.name') }}</th>
                          <th>{{ t('ontology.detail.columns.type') }}</th>
                          <th>{{ t('ontology.detail.columns.distinctRatio') }}</th>
                          <th>{{ t('ontology.detail.columns.format') }}</th>
                          <th>{{ t('ontology.detail.columns.samples') }}</th>
                          <th>{{ t('ontology.detail.columns.description') }}</th>
                        </tr>
                      </thead>
                      <tbody>
                        <tr v-for="col in selectedTable.columns" :key="col.id">
                          <td>
                            <div class="col-name-cell">
                              <span class="mono-text">{{ col.name }}</span>
                              <t-tag v-if="isPrimaryKey(selectedTable, col.name)" size="small" theme="primary" variant="light">
                                {{ t('ontology.detail.primaryKey') }}
                              </t-tag>
                              <t-tag v-if="col.is_unique" size="small" theme="success" variant="light">
                                {{ t('ontology.detail.unique') }}
                              </t-tag>
                              <t-tag v-if="col.is_not_useful" size="small" theme="warning" variant="light">
                                {{ t('ontology.detail.notUseful') }}
                              </t-tag>
                              <span v-if="col.is_nullable" class="nullable-hint">{{ t('ontology.detail.nullable') }}</span>
                            </div>
                          </td>
                          <td><span class="mono-text">{{ col.data_type }}</span></td>
                          <td>{{ formatDistinctRatio(col.distinct_ratio) }}</td>
                          <td><span class="mono-text">{{ col.format || '—' }}</span></td>
                          <td>
                            <div v-if="extractSampleValues(col.sample_values).length > 0" class="sample-chips">
                              <t-tag
                                v-for="(sample, idx) in extractSampleValues(col.sample_values, 5)"
                                :key="`${col.id}-s-${idx}`"
                                size="small"
                                variant="outline"
                              >
                                {{ sample }}
                              </t-tag>
                            </div>
                            <span v-else class="muted-text">—</span>
                          </td>
                          <td>{{ col.description || '—' }}</td>
                        </tr>
                      </tbody>
                    </table>
                  </div>

                  <div v-if="selectedTableFKs.length > 0" class="table-fks-section">
                    <h4>{{ t('ontology.detail.tableSemanticFKs') }}</h4>
                    <div class="fk-list">
                      <div v-for="fk in selectedTableFKs" :key="fk.id" class="fk-row">
                        <span class="mono-text">
                          {{ fk.source_schema }}.{{ fk.source_table }}.{{ fk.source_column }}
                        </span>
                        <t-icon name="arrow-right" size="14px" />
                        <span class="mono-text">
                          {{ fk.target_schema }}.{{ fk.target_table }}.{{ fk.target_column }}
                        </span>
                        <t-tag size="small" variant="light">
                          {{
                            fk.source_type === 'declared'
                              ? t('ontology.detail.fkTypeDeclared')
                              : t('ontology.detail.fkTypeInferred')
                          }}
                        </t-tag>
                        <t-tag v-if="fk.is_data_backed" size="small" theme="success" variant="light">
                          {{ t('ontology.detail.fkDataBacked') }}
                        </t-tag>
                        <t-tag v-if="fk.is_default_join" size="small" theme="primary" variant="light">
                          {{ t('ontology.detail.fkDefaultJoin') }}
                        </t-tag>
                      </div>
                    </div>
                  </div>
                </template>
              </div>
            </div>
          </t-tab-panel>

          <t-tab-panel value="terms" :label="t('ontology.detail.tabs.terms')">
            <div class="tab-toolbar">
              <t-input
                v-model="termsSearch"
                class="tab-search-input"
                clearable
                :placeholder="t('ontology.detail.termsSearchPlaceholder')"
                @enter="loadTerms(1)"
                @clear="loadTerms(1)"
              >
                <template #prefix-icon><t-icon name="search" /></template>
              </t-input>
              <div class="tab-summary">
                <t-tag size="small" variant="light">
                  {{ terms?.total_terms ?? 0 }} Terms
                </t-tag>
                <t-tag size="small" variant="light">
                  {{ terms?.semantic_fks?.length ?? 0 }} {{ t('ontology.detail.allSemanticFKs') }}
                </t-tag>
                <t-tag size="small" variant="light">
                  {{ terms?.term_families?.length ?? 0 }} {{ t('ontology.detail.termFamilies') }}
                </t-tag>
              </div>
            </div>

            <div v-if="loadingTerms" class="tab-loading"><t-loading /></div>
            <EmptyState
              v-else-if="!terms || (terms.terms.length === 0 && terms.semantic_fks.length === 0)"
              compact
              icon="book"
              :title="t('ontology.detail.noTermsTitle')"
              :description="t('ontology.detail.noTermsDesc')"
            />
            <div v-else class="terms-view">
              <div v-if="terms.terms.length > 0" class="term-cards-grid">
                <div v-for="term in terms.terms" :key="term.id" class="term-card">
                  <div class="term-card-header">
                    <div>
                      <span class="term-display-name">{{ term.display_name || term.name }}</span>
                      <span v-if="term.display_name && term.display_name !== term.name" class="term-raw-name">
                        ({{ term.name }})
                      </span>
                    </div>
                    <div class="term-badges">
                      <t-tag v-if="term.certified" size="small" theme="success" variant="light">
                        {{ t('ontology.detail.certified') }}
                      </t-tag>
                      <t-tag v-if="term.generation_status === 'fallback'" size="small" theme="warning" variant="light">
                        {{ t('ontology.detail.fallback') }}
                      </t-tag>
                    </div>
                  </div>
                  <p class="term-desc">{{ term.description || t('ontology.noDescription') }}</p>

                  <div v-if="term.synonyms?.length" class="term-meta-line">
                    <span class="term-meta-label">{{ t('ontology.detail.synonyms') }}:</span>
                    <t-tag v-for="syn in term.synonyms" :key="syn" size="small" variant="outline">
                      {{ syn }}
                    </t-tag>
                  </div>

                  <div v-if="term.tables?.length" class="term-meta-line">
                    <span class="term-meta-label">{{ t('ontology.detail.linkedTables') }}:</span>
                    <t-tag v-for="tbl in term.tables" :key="tbl.table_id" size="small" variant="light">
                      {{ tbl.schema_name }}.{{ tbl.table_name }}
                    </t-tag>
                  </div>

                  <div v-if="term.attributes?.length" class="term-attrs-wrap">
                    <div class="term-meta-label">{{ t('ontology.detail.attributes') }}:</div>
                    <table class="ontology-table ontology-table--compact">
                      <thead>
                        <tr>
                          <th>{{ t('ontology.detail.attrName') }}</th>
                          <th>{{ t('ontology.detail.attrColumn') }}</th>
                          <th>{{ t('ontology.detail.attrDesc') }}</th>
                        </tr>
                      </thead>
                      <tbody>
                        <tr v-for="attr in term.attributes" :key="attr.id">
                          <td>{{ attr.name }}</td>
                          <td>
                            <span class="mono-text">
                              {{ attr.schema_name }}.{{ attr.table_name }}.{{ attr.column_name }}
                            </span>
                          </td>
                          <td>{{ attr.description || '—' }}</td>
                        </tr>
                      </tbody>
                    </table>
                  </div>
                </div>
              </div>

              <div v-if="terms.total_terms > termsPageSize" class="terms-pagination">
                <t-pagination
                  v-model:current="termsPage"
                  :total="terms.total_terms"
                  :page-size="termsPageSize"
                  size="small"
                  :show-page-size="false"
                  @current-change="loadTerms"
                />
              </div>

              <div v-if="terms.semantic_fks.length > 0" class="terms-section-block">
                <h4>{{ t('ontology.detail.allSemanticFKs') }}</h4>
                <div class="data-table-scroll">
                  <table class="ontology-table">
                    <thead>
                      <tr>
                        <th>{{ t('ontology.detail.fkSource') }}</th>
                        <th>{{ t('ontology.detail.fkTarget') }}</th>
                        <th>{{ t('ontology.detail.fkType') }}</th>
                      </tr>
                    </thead>
                    <tbody>
                      <tr v-for="fk in terms.semantic_fks" :key="fk.id">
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
                            <t-tag size="small" variant="light">
                              {{
                                fk.source_type === 'declared'
                                  ? t('ontology.detail.fkTypeDeclared')
                                  : t('ontology.detail.fkTypeInferred')
                              }}
                            </t-tag>
                            <t-tag v-if="fk.is_data_backed" size="small" theme="success" variant="light">
                              {{ t('ontology.detail.fkDataBacked') }}
                            </t-tag>
                            <t-tag v-if="fk.is_default_join" size="small" theme="primary" variant="light">
                              {{ t('ontology.detail.fkDefaultJoin') }}
                            </t-tag>
                          </div>
                        </td>
                      </tr>
                    </tbody>
                  </table>
                </div>
              </div>

              <div v-if="terms.term_families.length > 0" class="terms-section-block">
                <h4>{{ t('ontology.detail.termFamilies') }}</h4>
                <div class="family-list">
                  <div v-for="fam in terms.term_families" :key="fam.id" class="family-chip">
                    <span class="family-name">{{ fam.name }}</span>
                    <span v-if="fam.pattern" class="family-pattern">
                      {{ t('ontology.detail.familyPattern') }}: {{ fam.pattern }}
                    </span>
                  </div>
                </div>
              </div>
            </div>
          </t-tab-panel>
        </t-tabs>
      </div>
    </div>

    <DatabaseFormModal
      v-model:visible="editModalVisible"
      :database="database"
      @saved="handleDatabaseSaved"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import EmptyState from '@/components/EmptyState.vue'
import { useAuthStore } from '@/stores/auth'
import {
  getOntologyCatalog,
  getOntologyDatabase,
  getOntologyTerms,
  testSavedOntologyConnection,
  type OntologyCatalog,
  type OntologyCatalogTable,
  type OntologyDatabase,
  type OntologyTerms,
} from '@/api/ontology'
import CompilationProgress from './CompilationProgress.vue'
import DatabaseFormModal from './DatabaseFormModal.vue'
import {
  extractSampleValues,
  findSemanticFKsForTable,
  formatDistinctRatio,
} from './ontologyState'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()

const databaseId = computed(() => String(route.params.databaseId || ''))
const canManage = computed(() => authStore.hasRole('admin'))

const database = ref<OntologyDatabase | null>(null)
const loadingDB = ref(false)
const testing = ref(false)
const editModalVisible = ref(false)

const activeTab = ref<'catalog' | 'terms'>('catalog')

const catalog = ref<OntologyCatalog | null>(null)
const loadingCatalog = ref(false)
const catalogSearch = ref('')
const catalogPage = ref(1)
const catalogPageSize = 50
const expandedSchemas = ref<Record<string, boolean>>({})
const selectedTableId = ref('')

const terms = ref<OntologyTerms | null>(null)
const loadingTerms = ref(false)
const termsSearch = ref('')
const termsPage = ref(1)
const termsPageSize = 50

const allCatalogTables = computed<OntologyCatalogTable[]>(() => {
  if (!catalog.value) return []
  return catalog.value.schemas.flatMap((s) => s.tables || [])
})

const selectedTable = computed<OntologyCatalogTable | null>(() => {
  const list = allCatalogTables.value
  if (list.length === 0) return null
  return list.find((item) => item.id === selectedTableId.value) || list[0]
})

const selectedTableFKs = computed(() => {
  if (!selectedTable.value || !terms.value?.semantic_fks) return []
  return findSemanticFKsForTable(
    terms.value.semantic_fks,
    selectedTable.value.schema_name,
    selectedTable.value.name,
  )
})

function isPrimaryKey(table: OntologyCatalogTable, colName: string): boolean {
  return Array.isArray(table.pk) && table.pk.includes(colName)
}

function toggleSchema(name: string) {
  expandedSchemas.value = {
    ...expandedSchemas.value,
    [name]: !expandedSchemas.value[name],
  }
}

function goBack() {
  router.push('/platform/ontology')
}

async function loadDatabase() {
  if (!databaseId.value) return
  loadingDB.value = true
  try {
    const res = await getOntologyDatabase(databaseId.value)
    database.value = res.data
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.messages.loadFailed'))
  } finally {
    loadingDB.value = false
  }
}

async function loadCatalog(page = catalogPage.value) {
  if (!databaseId.value) return
  catalogPage.value = page
  loadingCatalog.value = true
  try {
    const res = await getOntologyCatalog(databaseId.value, {
      search: catalogSearch.value.trim() || undefined,
      page,
      page_size: catalogPageSize,
    })
    catalog.value = res.data
    const nextExpanded: Record<string, boolean> = {}
    for (const s of res.data?.schemas || []) {
      nextExpanded[s.name] = expandedSchemas.value[s.name] ?? true
    }
    expandedSchemas.value = nextExpanded
    if (!allCatalogTables.value.some((tbl) => tbl.id === selectedTableId.value)) {
      selectedTableId.value = allCatalogTables.value[0]?.id || ''
    }
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.messages.loadFailed'))
  } finally {
    loadingCatalog.value = false
  }
}

async function loadTerms(page = termsPage.value) {
  if (!databaseId.value) return
  termsPage.value = page
  loadingTerms.value = true
  try {
    const res = await getOntologyTerms(databaseId.value, {
      search: termsSearch.value.trim() || undefined,
      page,
      page_size: termsPageSize,
    })
    terms.value = res.data
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.messages.loadFailed'))
  } finally {
    loadingTerms.value = false
  }
}

async function handleTestConnection() {
  if (!databaseId.value) return
  testing.value = true
  try {
    const res = await testSavedOntologyConnection(databaseId.value)
    if (res.data?.ok) {
      MessagePlugin.success(t('ontology.messages.testSuccess', { ms: res.data.latency_ms ?? 0 }))
    } else {
      MessagePlugin.error(res.data?.message || t('ontology.messages.testFailed'))
    }
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.messages.testFailed'))
  } finally {
    testing.value = false
  }
}

function handleTabChange(val: string | number) {
  if (val === 'terms' && !terms.value) {
    void loadTerms(1)
  }
}

async function handleCompiled() {
  await Promise.all([loadDatabase(), loadCatalog(1), loadTerms(1)])
}

async function handleDatabaseSaved(updated: OntologyDatabase) {
  database.value = updated
}

watch(
  databaseId,
  async (id) => {
    if (!id) return
    selectedTableId.value = ''
    catalog.value = null
    terms.value = null
    await loadDatabase()
    await Promise.all([loadCatalog(1), loadTerms(1)])
  },
  { immediate: true },
)
</script>

<style scoped lang="less">
.ontology-detail-page {
  flex: 1;
  min-width: 0;
  min-height: 0;
  height: 100%;
  display: flex;
  flex-direction: column;
  padding: 20px 24px;
  box-sizing: border-box;
  overflow-y: auto;
  gap: 14px;
}

.detail-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
}

.detail-header-left {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 6px;
}

.detail-title-wrap {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.detail-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;

  h2 {
    margin: 0;
    font-size: var(--app-text-3xl);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}

.detail-endpoint {
  font-family: var(--app-font-mono, monospace);
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.detail-subtitle {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.detail-header-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.detail-loading,
.tab-loading {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 180px;
}

.detail-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-height: 0;
  flex: 1;
}

.explorer-card {
  flex: 1;
  min-height: 420px;
  padding: 8px 16px 16px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);
  display: flex;
  flex-direction: column;
}

.tab-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  margin: 12px 0;
}

.tab-search-input {
  width: 280px;
}

.tab-summary {
  display: flex;
  align-items: center;
  gap: 6px;
}

.catalog-split {
  display: grid;
  grid-template-columns: 270px minmax(0, 1fr);
  gap: 14px;
  min-height: 360px;

  @media (max-width: 900px) {
    grid-template-columns: 1fr;
  }
}

.catalog-tree-pane {
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  padding: 8px;
  display: flex;
  flex-direction: column;
  max-height: 620px;
  overflow-y: auto;
}

.schema-group + .schema-group {
  margin-top: 6px;
}

.schema-header {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 8px;
  border: 0;
  border-radius: var(--app-radius-xs);
  background: transparent;
  color: var(--td-text-color-primary);
  font-size: var(--app-text-sm);
  font-weight: 600;
  cursor: pointer;
  text-align: left;

  &:hover {
    background: var(--td-bg-color-container-hover);
  }
}

.schema-name {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.schema-table-count {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

.table-list {
  padding-left: 14px;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.table-item {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 5px 8px;
  border: 0;
  border-radius: var(--app-radius-xs);
  background: transparent;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  cursor: pointer;
  text-align: left;

  &:hover {
    background: var(--td-bg-color-container-hover);
    color: var(--td-text-color-primary);
  }

  &.is-selected {
    background: var(--td-bg-color-secondarycontainer);
    color: var(--td-brand-color);
    font-weight: 500;
  }
}

.table-name {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.junction-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--td-warning-color);
  flex-shrink: 0;
}

.table-rows {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

.tree-pagination {
  margin-top: 8px;
  padding-top: 8px;
  border-top: 1px solid var(--td-component-stroke);
}

.catalog-detail-pane {
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  padding: 14px;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.table-meta-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;

  h3 {
    margin: 0;
    font-size: var(--app-text-lg);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}

.table-meta-desc {
  margin: 6px 0 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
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
    vertical-align: top;
  }

  th {
    font-weight: 600;
    color: var(--td-text-color-secondary);
    background: var(--td-bg-color-secondarycontainer);
    white-space: nowrap;
  }

  &--compact th,
  &--compact td {
    padding: 6px 8px;
    font-size: var(--app-text-xs);
  }
}

.col-name-cell {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
}

.mono-text {
  font-family: var(--app-font-mono, monospace);
  font-size: var(--app-text-xs);
}

.nullable-hint,
.muted-text {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

.sample-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.table-fks-section,
.terms-section-block {
  margin-top: 8px;

  h4 {
    margin: 0 0 8px;
    font-size: var(--app-text-base);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}

.fk-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.fk-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  padding: 6px 10px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
}

.terms-view {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.term-cards-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 420px), 1fr));
  gap: 12px;
}

.term-card {
  padding: 12px 14px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.term-card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.term-display-name {
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.term-raw-name {
  margin-left: 6px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
  font-family: var(--app-font-mono, monospace);
}

.term-badges,
.fk-tags {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
}

.term-desc {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.term-meta-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.term-meta-label {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-secondary);
}

.term-attrs-wrap {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.terms-pagination {
  display: flex;
  justify-content: flex-end;
}

.family-list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.family-chip {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 10px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  font-size: var(--app-text-xs);
}

.family-name {
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.family-pattern {
  color: var(--td-text-color-secondary);
  font-family: var(--app-font-mono, monospace);
}
</style>

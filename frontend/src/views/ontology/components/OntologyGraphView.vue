<template>
  <div class="ontology-graph-view">
    <div class="graph-toolbar">
      <div class="toolbar-controls">
        <t-input
          v-model="keyword"
          class="graph-search-input"
          clearable
          :placeholder="t('ontology.graph.searchPlaceholder')"
        >
          <template #prefix-icon><t-icon name="search" /></template>
        </t-input>

        <t-select
          v-model="schemaFilter"
          class="graph-schema-select"
          clearable
          :options="schemaOptions"
          :placeholder="t('ontology.graph.allSchemas')"
        />

        <t-radio-group v-model="layoutMode" variant="default-filled" size="small">
          <t-radio-button value="force">{{ t('ontology.graph.layoutForce') }}</t-radio-button>
          <t-radio-button value="schema">{{ t('ontology.graph.layoutSchema') }}</t-radio-button>
        </t-radio-group>

        <t-radio-group v-model="colorMode" variant="default-filled" size="small">
          <t-radio-button value="schema">{{ t('ontology.graph.colorBySchema') }}</t-radio-button>
          <t-radio-button value="certified">{{ t('ontology.graph.colorByCertified') }}</t-radio-button>
        </t-radio-group>
      </div>

      <div class="toolbar-switches">
        <label class="inline-switch">
          <span>{{ t('ontology.graph.certifiedOnly') }}</span>
          <t-switch v-model="certifiedOnly" size="small" />
        </label>
        <label class="inline-switch">
          <span>{{ t('ontology.graph.showRejectedEdges') }}</span>
          <t-switch v-model="showRejectedEdges" size="small" />
        </label>
        <t-button variant="outline" size="small" :loading="loading" @click="emit('refresh')">
          <template #icon><t-icon name="refresh" /></template>
          {{ t('ontology.actions.refresh') }}
        </t-button>
      </div>
    </div>

    <div class="graph-legend-bar">
      <span class="legend-item">
        <span class="legend-shape legend-shape--table" />
        {{ t('ontology.graph.physicalTable') }}
      </span>
      <span class="legend-item">
        <span class="legend-shape legend-shape--junction" />
        {{ t('ontology.detail.junctionTable') }}
      </span>
      <span class="legend-item">
        <span class="legend-line legend-line--manual" />
        {{ t('ontology.governance.fkTypeManual') }}
      </span>
      <span class="legend-item">
        <span class="legend-line legend-line--declared" />
        {{ t('ontology.detail.fkTypeDeclared') }}
      </span>
      <span class="legend-item">
        <span class="legend-line legend-line--inferred" />
        {{ t('ontology.detail.fkTypeInferred') }}
      </span>
      <span v-if="showRejectedEdges" class="legend-item">
        <span class="legend-line legend-line--rejected" />
        {{ t('ontology.governance.rejected') }}
      </span>
      <span class="legend-counts">
        {{ t('ontology.graph.visibleCounts', { nodes: filteredResult.nodes.length, edges: filteredResult.edges.length }) }}
      </span>
    </div>

    <div v-if="loading && !graph" class="graph-loading">
      <t-loading />
    </div>
    <EmptyState
      v-else-if="!graph || filteredResult.nodes.length === 0"
      compact
      icon="chart-bubble"
      :title="t('ontology.graph.emptyTitle')"
      :description="t('ontology.graph.emptyDesc')"
    />
    <div v-show="graph && filteredResult.nodes.length > 0" ref="chartContainerRef" class="graph-canvas" />

    <t-drawer
      v-model:visible="drawerVisible"
      :header="selectedNode ? `${selectedNode.schema}.${selectedNode.name}` : ''"
      size="540px"
      destroy-on-close
    >
      <div v-if="selectedNode" class="node-drawer-body">
        <div class="node-header-meta">
          <t-tag size="small" variant="light">{{ selectedNode.table_type || 'table' }}</t-tag>
          <t-tag v-if="selectedNode.is_junction_table" size="small" theme="warning" variant="light">
            {{ t('ontology.detail.junctionTable') }}
          </t-tag>
          <t-tag
            size="small"
            :theme="selectedNode.description_certified ? 'success' : 'default'"
            variant="light"
          >
            {{
              selectedNode.description_certified
                ? t('ontology.detail.certified')
                : t('ontology.governance.draft')
            }}
          </t-tag>
          <t-tag size="small" variant="light">
            {{ t('ontology.detail.rowsEstimate', { count: selectedNode.row_count_est }) }}
          </t-tag>
          <t-tag size="small" variant="light">
            {{ t('ontology.graph.columnCountTag', { count: selectedNode.column_count }) }}
          </t-tag>
        </div>

        <p class="node-desc">
          {{ selectedNode.description || t('ontology.noDescription') }}
        </p>

        <div class="drawer-nav-actions">
          <t-button size="small" variant="outline" @click="jumpToCatalog">
            {{ t('ontology.graph.jumpToCatalog') }}
          </t-button>
          <t-button
            v-if="selectedNode.linked_terms?.length"
            size="small"
            variant="outline"
            @click="jumpToSQLAttributes(selectedNode.linked_terms[0].id)"
          >
            {{ t('ontology.graph.jumpToSQLAttrs') }}
          </t-button>
        </div>

        <div v-if="selectedNodeFamilies.length > 0" class="drawer-section">
          <h4>{{ t('ontology.detail.termFamilies') }}</h4>
          <div class="chip-list">
            <t-tag
              v-for="fam in selectedNodeFamilies"
              :key="fam.id"
              size="small"
              :theme="fam.certified ? 'success' : 'default'"
              variant="light"
            >
              {{ fam.name }}
            </t-tag>
          </div>
        </div>

        <div class="drawer-section">
          <h4>{{ t('ontology.graph.linkedTerms') }}</h4>
          <div v-if="!selectedNode.linked_terms?.length" class="muted-text">
            {{ t('ontology.graph.noLinkedTerms') }}
          </div>
          <div v-else class="chip-list">
            <t-tag
              v-for="term in selectedNode.linked_terms"
              :key="term.id"
              class="clickable-tag"
              size="small"
              :theme="term.certified ? 'success' : 'primary'"
              variant="light"
              @click="jumpToSQLAttributes(term.id)"
            >
              {{ term.display_name || term.name }}
            </t-tag>
          </div>
        </div>

        <div class="drawer-section">
          <h4>{{ t('ontology.graph.columnsSection') }}</h4>
          <div v-if="drawerLoading" class="drawer-loading"><t-loading size="small" /></div>
          <div v-else-if="nodeColumns.length === 0" class="muted-text">
            {{ t('ontology.graph.noColumns') }}
          </div>
          <div v-else class="data-table-scroll">
            <table class="ontology-table ontology-table--compact">
              <thead>
                <tr>
                  <th>{{ t('ontology.detail.columns.name') }}</th>
                  <th>{{ t('ontology.detail.columns.type') }}</th>
                  <th>{{ t('ontology.detail.columns.description') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="col in nodeColumns" :key="col.id">
                  <td>
                    <span class="mono-text">{{ col.name }}</span>
                    <t-tag v-if="col.description_certified" size="small" theme="success" variant="outline" style="margin-left: 4px">
                      {{ t('ontology.detail.certified') }}
                    </t-tag>
                  </td>
                  <td><span class="mono-text">{{ col.data_type }}</span></td>
                  <td>{{ col.description || '—' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <div class="drawer-section">
          <h4>{{ t('ontology.graph.sqlAttrsSection') }} ({{ nodeSQLAttrs.length }})</h4>
          <div v-if="drawerLoading" class="drawer-loading"><t-loading size="small" /></div>
          <div v-else-if="nodeSQLAttrs.length === 0" class="muted-text">
            {{ t('ontology.graph.noSQLAttrs') }}
          </div>
          <div v-else class="sql-attr-mini-list">
            <div v-for="sa in nodeSQLAttrs" :key="sa.id" class="sql-attr-mini-card">
              <div class="sql-attr-mini-top">
                <span class="sql-attr-mini-name">{{ sa.name }}</span>
                <t-tag size="small" :theme="sa.certified ? 'success' : 'default'" variant="light">
                  {{ sa.certified ? t('ontology.detail.certified') : t('ontology.governance.draft') }}
                </t-tag>
              </div>
              <pre class="sql-mini-code">{{ sa.sql_expression }}</pre>
            </div>
          </div>
        </div>
      </div>
    </t-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import EmptyState from '@/components/EmptyState.vue'
import {
  getOntologyCatalog,
  listOntologySQLAttributes,
  type OntologyCatalogTable,
  type OntologyColumn,
  type OntologyGraph,
  type OntologyGraphNode,
  type OntologySQLAttribute,
  type OntologyTermFamily,
} from '@/api/ontology'
import { ONTOLOGY_SELECTOR_PAGE_SIZE, collectPaginatedPages } from '../ontologyState'
import {
  buildOntologyGraphOption,
  echarts,
  extractGraphSchemas,
  filterOntologyGraph,
  type ECharts,
  type GraphColorMode,
  type GraphLayoutMode,
} from '../ontologyGraphEcharts'

const props = defineProps<{
  databaseId: string
  graph?: OntologyGraph | null
  loading?: boolean
}>()

const emit = defineEmits<{
  refresh: []
  'navigate-catalog': [tableId: string]
  'navigate-sql-attributes': [termId: string]
}>()

const { t } = useI18n()

const keyword = ref('')
const schemaFilter = ref('')
const layoutMode = ref<GraphLayoutMode>('force')
const colorMode = ref<GraphColorMode>('schema')
const certifiedOnly = ref(false)
const showRejectedEdges = ref(false)

const chartContainerRef = ref<HTMLElement | null>(null)
let chartInstance: ECharts | null = null
let resizeObserver: ResizeObserver | null = null

const drawerVisible = ref(false)
const selectedNode = ref<OntologyGraphNode | null>(null)
const drawerLoading = ref(false)
const nodeColumns = ref<OntologyColumn[]>([])
const nodeSQLAttrs = ref<OntologySQLAttribute[]>([])
let drawerLoadSeq = 0

const schemaOptions = computed(() =>
  extractGraphSchemas(props.graph).map((name) => ({ label: name, value: name })),
)

const filteredResult = computed(() =>
  filterOntologyGraph(props.graph, {
    keyword: keyword.value,
    schema: schemaFilter.value,
    certifiedOnly: certifiedOnly.value,
    showRejectedEdges: showRejectedEdges.value,
  }),
)

const selectedNodeFamilies = computed<OntologyTermFamily[]>(() => {
  if (!selectedNode.value || !props.graph?.families?.length) return []
  const ids = new Set(selectedNode.value.family_ids || [])
  return props.graph.families.filter((f) => ids.has(f.id))
})

const chartOption = computed(() =>
  buildOntologyGraphOption(
    props.graph,
    {
      keyword: keyword.value,
      schema: schemaFilter.value,
      certifiedOnly: certifiedOnly.value,
      showRejectedEdges: showRejectedEdges.value,
      layout: layoutMode.value,
      colorMode: colorMode.value,
    },
    {
      certified: t('ontology.detail.certified'),
      draft: t('ontology.governance.draft'),
      junctionTable: t('ontology.detail.junctionTable'),
      physicalTable: t('ontology.graph.physicalTable'),
      rowCount: t('ontology.graph.rowCount'),
      columnCount: t('ontology.graph.columnCount'),
      linkedTerms: t('ontology.graph.linkedTerms'),
      fkManual: t('ontology.governance.fkTypeManual'),
      fkDeclared: t('ontology.detail.fkTypeDeclared'),
      fkInferred: t('ontology.detail.fkTypeInferred'),
      defaultJoin: t('ontology.detail.fkDefaultJoin'),
      dataBacked: t('ontology.detail.fkDataBacked'),
      rejected: t('ontology.governance.rejected'),
      noDescription: t('ontology.noDescription'),
    },
  ),
)

function setupResizeObserver(el: HTMLElement) {
  if (typeof ResizeObserver === 'undefined' || resizeObserver) return
  resizeObserver = new ResizeObserver(() => {
    if (!el || el.clientWidth === 0 || el.clientHeight === 0) return
    if (!chartInstance) {
      renderChart()
      return
    }
    chartInstance.resize()
  })
  resizeObserver.observe(el)
}

function ensureChartInstance(): ECharts | null {
  const el = chartContainerRef.value
  if (!el) return null
  setupResizeObserver(el)
  if (el.clientWidth === 0 || el.clientHeight === 0) {
    return null
  }
  if (!chartInstance) {
    chartInstance = echarts.init(el)
    chartInstance.on('click', (params: any) => {
      if (params?.dataType === 'node' && params?.data?.graphNode) {
        void openNodeDrawer(params.data.graphNode as OntologyGraphNode)
      }
    })
  }
  return chartInstance
}

function renderChart() {
  if (!props.graph || filteredResult.value.nodes.length === 0) {
    chartInstance?.clear()
    return
  }
  const instance = ensureChartInstance()
  if (!instance) return
  instance.setOption(chartOption.value, true)
  instance.resize()
}

watch(
  chartContainerRef,
  (el) => {
    if (el) {
      setupResizeObserver(el)
      renderChart()
    }
  },
  { flush: 'post' },
)

watch(
  [chartOption, () => props.graph, () => filteredResult.value.nodes.length],
  async () => {
    await nextTick()
    renderChart()
  },
  { immediate: true },
)

watch(
  () => props.databaseId,
  () => {
    drawerLoadSeq++
    drawerVisible.value = false
    selectedNode.value = null
    nodeColumns.value = []
    nodeSQLAttrs.value = []
    keyword.value = ''
    schemaFilter.value = ''
  },
)

onBeforeUnmount(() => {
  drawerLoadSeq++
  if (resizeObserver) {
    resizeObserver.disconnect()
    resizeObserver = null
  }
  if (chartInstance) {
    chartInstance.dispose()
    chartInstance = null
  }
})

async function openNodeDrawer(node: OntologyGraphNode) {
  selectedNode.value = node
  nodeColumns.value = []
  nodeSQLAttrs.value = []
  drawerVisible.value = true

  const targetDbId = props.databaseId
  if (!targetDbId) return

  const seq = ++drawerLoadSeq
  drawerLoading.value = true
  try {
    const linkedTermIds = Array.from(
      new Set((node.linked_terms || []).map((item) => item.id).filter(Boolean)),
    )

    const [catalogRes, perTermSQLBatches] = await Promise.all([
      collectPaginatedPages<
        Awaited<ReturnType<typeof getOntologyCatalog>>,
        OntologyCatalogTable
      >(
        (page, pageSize) =>
          getOntologyCatalog(targetDbId, {
            schema: node.schema,
            search: node.name,
            page,
            page_size: pageSize,
          }),
        (res) => ({
          items: (res.data?.schemas || []).flatMap((s) => s.tables || []),
          total: res.data?.total_tables ?? 0,
        }),
        {
          pageSize: ONTOLOGY_SELECTOR_PAGE_SIZE,
          maxPages: 10,
          shouldContinue: () => seq === drawerLoadSeq && props.databaseId === targetDbId,
        },
      ),
      Promise.all(
        linkedTermIds.map((termId) =>
          collectPaginatedPages<
            Awaited<ReturnType<typeof listOntologySQLAttributes>>,
            OntologySQLAttribute
          >(
            (page, pageSize) =>
              listOntologySQLAttributes(targetDbId, {
                term_id: termId,
                page,
                page_size: pageSize,
              }),
            (res) => ({
              items: res.data?.items || [],
              total: res.data?.total ?? 0,
            }),
            {
              pageSize: ONTOLOGY_SELECTOR_PAGE_SIZE,
              maxPages: 10,
              shouldContinue: () => seq === drawerLoadSeq && props.databaseId === targetDbId,
            },
          ),
        ),
      ),
    ])

    if (seq !== drawerLoadSeq || props.databaseId !== targetDbId) return

    const matchedTable = catalogRes.items.find((tbl) => tbl.id === node.id)
    nodeColumns.value = [...(matchedTable?.columns || [])].sort(
      (a, b) => a.ordinal_position - b.ordinal_position || a.name.localeCompare(b.name),
    )

    const sqlMap = new Map<string, OntologySQLAttribute>()
    for (const batch of perTermSQLBatches) {
      for (const sa of batch.items) {
        if (!sqlMap.has(sa.id)) {
          sqlMap.set(sa.id, sa)
        }
      }
    }
    nodeSQLAttrs.value = Array.from(sqlMap.values())
  } catch {
    // Keep partial node metadata if detail fetch fails.
  } finally {
    if (seq === drawerLoadSeq) {
      drawerLoading.value = false
    }
  }
}

function jumpToCatalog() {
  if (!selectedNode.value) return
  const id = selectedNode.value.id
  drawerVisible.value = false
  emit('navigate-catalog', id)
}

function jumpToSQLAttributes(termId: string) {
  drawerVisible.value = false
  emit('navigate-sql-attributes', termId)
}
</script>

<style scoped lang="less">
.ontology-graph-view {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.graph-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  margin-top: 12px;
}

.toolbar-controls,
.toolbar-switches {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.graph-search-input {
  width: 240px;
}

.graph-schema-select {
  width: 170px;
}

.inline-switch {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.graph-legend-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 14px;
  padding: 8px 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.legend-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.legend-shape {
  display: inline-block;
  width: 12px;
  height: 12px;
  background: var(--td-brand-color-light);
  border: 1.5px solid var(--td-brand-color);

  &--table {
    border-radius: 3px;
  }

  &--junction {
    transform: rotate(45deg);
    width: 10px;
    height: 10px;
    border-style: dashed;
    border-color: var(--td-warning-color);
    background: var(--td-warning-color-light);
  }
}

.legend-line {
  display: inline-block;
  width: 18px;
  height: 0;
  border-top: 2px solid var(--td-brand-color);

  &--manual {
    border-color: #0052d9;
  }

  &--declared {
    border-color: #00a870;
  }

  &--inferred {
    border-top-style: dashed;
    border-color: #ed7b2f;
  }

  &--rejected {
    border-top-style: dotted;
    border-color: #d54941;
  }
}

.legend-counts {
  margin-left: auto;
  font-family: var(--app-font-mono, monospace);
}

.graph-loading,
.drawer-loading {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 120px;
}

.graph-canvas {
  width: 100%;
  height: 540px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
}

.node-drawer-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.node-header-meta,
.drawer-nav-actions,
.chip-list {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.node-desc {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.drawer-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding-top: 10px;
  border-top: 1px solid var(--td-component-stroke);

  h4 {
    margin: 0;
    font-size: var(--app-text-sm);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}

.clickable-tag {
  cursor: pointer;
}

.muted-text {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

.data-table-scroll {
  overflow-x: auto;
}

.ontology-table {
  width: 100%;
  border-collapse: collapse;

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

.mono-text {
  font-family: var(--app-font-mono, monospace);
  font-size: var(--app-text-xs);
}

.sql-attr-mini-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.sql-attr-mini-card {
  padding: 8px 10px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-xs);
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.sql-attr-mini-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.sql-attr-mini-name {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.sql-mini-code {
  margin: 0;
  padding: 6px 8px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  font-family: var(--app-font-mono, monospace);
  font-size: var(--app-text-xs);
  white-space: pre-wrap;
  word-break: break-word;
}
</style>

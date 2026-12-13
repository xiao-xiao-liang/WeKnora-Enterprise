<template>
  <div ref="cardRootRef" class="ontology-query-result">
    <!-- 顶部元数据栏：库名、方言、行数/截断提示、使用术语及视图切换 -->
    <div class="oqr-header">
      <div class="oqr-header-left">
        <span class="oqr-db-badge">
          <t-icon name="data-base" size="14px" />
          <span class="oqr-db-name">{{ databaseLabel }}</span>
        </span>
        <span v-if="dialectLabel" class="oqr-dialect-tag">{{ dialectLabel }}</span>
        <span v-if="hasQueryResult" class="oqr-count-badge">
          {{ $t('chat.ontologyQueryResult.rowCount', { count: effectiveRowCount }) }}
        </span>
        <span
          v-if="data.truncated"
          class="oqr-truncated-tag"
          :title="$t('chat.ontologyQueryResult.truncatedHint')"
        >
          {{ $t('chat.ontologyQueryResult.truncated') }}
        </span>
      </div>

      <div v-if="hasChart" class="oqr-tab-switch" role="tablist">
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'chart'"
          class="oqr-tab-btn"
          :class="{ 'is-active': activeTab === 'chart' }"
          @click="activeTab = 'chart'"
        >
          {{ $t('chat.ontologyQueryResult.chartTab') }}
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'table'"
          class="oqr-tab-btn"
          :class="{ 'is-active': activeTab === 'table' }"
          @click="activeTab = 'table'"
        >
          {{ $t('chat.ontologyQueryResult.tableTab') }}
        </button>
      </div>
    </div>

    <!-- 已用业务术语标签 -->
    <div v-if="usedTerms.length > 0" class="oqr-terms-row">
      <span class="oqr-terms-label">{{ $t('chat.ontologyQueryResult.usedTerms') }}</span>
      <span v-for="term in usedTerms" :key="term" class="oqr-term-tag">{{ term }}</span>
    </div>

    <!-- 主内容区：图表 / KPI / 数据表 -->
    <div v-if="hasQueryResult || hasChart" class="oqr-body">
      <!-- 图表或 KPI 视图 -->
      <div v-if="activeTab === 'chart' && hasChart" class="oqr-chart-panel">
        <div v-if="chartSpec?.title || chartSpec?.subtitle" class="oqr-chart-heading">
          <div v-if="chartSpec?.title" class="oqr-chart-title">{{ chartSpec.title }}</div>
          <div v-if="chartSpec?.subtitle" class="oqr-chart-subtitle">{{ chartSpec.subtitle }}</div>
        </div>

        <!-- KPI 卡片视图 -->
        <div v-if="isKpiChart" class="oqr-kpi-grid">
          <div
            v-for="(item, idx) in chartSpec?.kpis || []"
            :key="`${item.label}-${idx}`"
            class="oqr-kpi-card"
          >
            <div class="oqr-kpi-label" :title="item.label">{{ item.label }}</div>
            <div class="oqr-kpi-value">{{ item.value }}</div>
          </div>
        </div>

        <!-- ECharts 交互图表视图 -->
        <div v-else ref="chartElRef" class="oqr-chart-canvas" />
      </div>

      <!-- 数据表视图 -->
      <div v-else class="oqr-table-panel">
        <div class="oqr-table-toolbar">
          <span class="oqr-table-meta">
            {{
              $t('chat.ontologyQueryResult.tableSummary', {
                rows: effectiveRows.length,
                cols: effectiveColumns.length,
              })
            }}
          </span>
          <t-button
            v-if="canExportCsv"
            size="small"
            variant="outline"
            @click="handleExportCsv"
          >
            <template #icon><t-icon name="download" size="14px" /></template>
            {{ $t('chat.ontologyQueryResult.exportCsv') }}
          </t-button>
        </div>

        <div v-if="effectiveRows.length > 0 && effectiveColumns.length > 0" class="oqr-table-scroll">
          <table class="oqr-table">
            <thead>
              <tr>
                <th v-for="col in effectiveColumns" :key="col" :title="col">{{ col }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(row, rowIdx) in effectiveRows" :key="rowIdx">
                <td
                  v-for="col in effectiveColumns"
                  :key="col"
                  :class="{ 'is-numeric': isNumericCell(row?.[col]) }"
                  :title="cellText(row?.[col])"
                >
                  {{ cellText(row?.[col]) }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <div v-else class="oqr-empty-table">
          {{ $t('chat.noDatabaseRecords') }}
        </div>
      </div>
    </div>

    <!-- 可折叠 SQL 与假设说明面板 -->
    <div v-if="hasSqlOrAssumptions" class="oqr-sql-panel">
      <div class="oqr-sql-header" @click="sqlExpanded = !sqlExpanded">
        <button
          type="button"
          class="oqr-sql-toggle"
          :aria-expanded="sqlExpanded"
        >
          <t-icon :name="sqlExpanded ? 'chevron-down' : 'chevron-right'" size="14px" />
          <span>{{ sqlText ? $t('chat.ontologyQueryResult.sqlLabel') : $t('chat.ontologyQueryResult.assumptionsLabel') }}</span>
        </button>

        <t-button
          v-if="sqlText"
          size="small"
          variant="text"
          @click.stop="handleCopySql"
        >
          <template #icon><t-icon name="copy" size="14px" /></template>
          {{ $t('chat.ontologyQueryResult.copySql') }}
        </t-button>
      </div>

      <div v-if="sqlExpanded" class="oqr-sql-body">
        <pre v-if="sqlText" class="oqr-sql-pre"><code class="hljs language-sql" v-html="highlightedSql" /></pre>

        <div v-if="assumptions.length > 0" class="oqr-assumptions">
          <div class="oqr-assumptions-title">{{ $t('chat.ontologyQueryResult.assumptionsLabel') }}</div>
          <ul class="oqr-assumptions-list">
            <li v-for="(item, idx) in assumptions" :key="idx">{{ item }}</li>
          </ul>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { MessagePlugin } from 'tdesign-vue-next';
import { useI18n } from 'vue-i18n';
import hljs from 'highlight.js';
import type { OntologyQueryResultData } from '@/types/tool-results';
import { copyWithToast } from '@/utils/clipboard';
import { echarts, type ECharts } from './ontologyEcharts';
import {
  buildCsvContent,
  buildCsvFilename,
  buildEChartsOption,
  formatCellValue,
  formatDialectLabel,
  hasRenderableChart,
  normalizeChartType,
  parseFiniteNumber,
  resolveDefaultTab,
  resolveEffectiveColumns,
  type ChartThemeTokens,
} from './ontologyQueryResultHelpers';

interface Props {
  data: OntologyQueryResultData;
}

const props = defineProps<Props>();
const { t } = useI18n();

const cardRootRef = ref<HTMLElement | null>(null);
const chartElRef = ref<HTMLElement | null>(null);
const activeTab = ref<'chart' | 'table'>(resolveDefaultTab(props.data));
const sqlExpanded = ref(false);

let chartInstance: ECharts | null = null;
let resizeObserver: ResizeObserver | null = null;

const chartSpec = computed(() => props.data?.chart_spec || null);
const effectiveRows = computed(() => (Array.isArray(props.data?.rows) ? props.data.rows : []));
const effectiveColumns = computed(() => resolveEffectiveColumns(props.data || {}));
const hasChart = computed(() => hasRenderableChart(chartSpec.value, effectiveRows.value));
const isKpiChart = computed(() => normalizeChartType(chartSpec.value?.type) === 'kpi');
const hasQueryResult = computed(
  () => effectiveColumns.value.length > 0 || effectiveRows.value.length > 0 || Boolean(props.data?.sql?.trim()),
);

const databaseLabel = computed(
  () => (props.data?.database_name || props.data?.database_id || t('chat.ontologyQueryResult.unknownDatabase')).trim(),
);
const dialectLabel = computed(() => formatDialectLabel(props.data?.dialect));
const effectiveRowCount = computed(() =>
  typeof props.data?.row_count === 'number' ? props.data.row_count : effectiveRows.value.length,
);

const usedTerms = computed(() =>
  Array.isArray(props.data?.used_terms)
    ? props.data.used_terms.filter((item): item is string => typeof item === 'string' && Boolean(item.trim()))
    : [],
);
const assumptions = computed(() =>
  Array.isArray(props.data?.assumptions)
    ? props.data.assumptions.filter((item): item is string => typeof item === 'string' && Boolean(item.trim()))
    : [],
);
const sqlText = computed(() => (props.data?.sql || '').trim());
const hasSqlOrAssumptions = computed(() => Boolean(sqlText.value) || assumptions.value.length > 0);
const canExportCsv = computed(() => effectiveColumns.value.length > 0 && effectiveRows.value.length > 0);

function escapeHtml(text: string): string {
  return text
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
}

const highlightedSql = computed(() => {
  if (!sqlText.value) return '';
  try {
    return hljs.highlight(sqlText.value, { language: 'sql' }).value;
  } catch {
    return escapeHtml(sqlText.value);
  }
});

function cellText(val: unknown): string {
  return formatCellValue(val, t('chat.nullValuePlaceholder'));
}

function isNumericCell(val: unknown): boolean {
  return typeof val === 'number' || parseFiniteNumber(val) !== null;
}

function readChartThemeTokens(): ChartThemeTokens {
  if (typeof window === 'undefined' || !cardRootRef.value) {
    return {};
  }
  const style = window.getComputedStyle(cardRootRef.value);
  const pick = (name: string) => style.getPropertyValue(name).trim() || undefined;
  return {
    textColor: pick('--td-text-color-primary'),
    secondaryTextColor: pick('--td-text-color-secondary'),
    borderColor: pick('--td-component-border'),
    splitLineColor: pick('--td-component-stroke'),
    tooltipBgColor: pick('--td-bg-color-container'),
  };
}

function disposeChart() {
  if (resizeObserver) {
    resizeObserver.disconnect();
    resizeObserver = null;
  }
  if (chartInstance) {
    chartInstance.dispose();
    chartInstance = null;
  }
}

function handleWindowResize() {
  chartInstance?.resize();
}

async function renderChart() {
  if (activeTab.value !== 'chart' || !hasChart.value || isKpiChart.value || !chartSpec.value) {
    disposeChart();
    return;
  }

  await nextTick();
  const el = chartElRef.value;
  if (!el) {
    disposeChart();
    return;
  }

  const option = buildEChartsOption(chartSpec.value, effectiveRows.value, readChartThemeTokens());
  if (!option) {
    disposeChart();
    return;
  }

  if (chartInstance && chartInstance.getDom() !== el) {
    disposeChart();
  }
  if (!chartInstance) {
    chartInstance = echarts.init(el);
    if (typeof ResizeObserver !== 'undefined') {
      resizeObserver = new ResizeObserver(() => {
        chartInstance?.resize();
      });
      resizeObserver.observe(el);
    }
  }
  chartInstance.setOption(option, true);
}

watch(
  () => props.data,
  (next) => {
    activeTab.value = resolveDefaultTab(next || {});
    void renderChart();
  },
  { deep: true },
);

watch(activeTab, () => {
  void renderChart();
});

onMounted(() => {
  window.addEventListener('resize', handleWindowResize, { passive: true });
  void renderChart();
});

onBeforeUnmount(() => {
  window.removeEventListener('resize', handleWindowResize);
  disposeChart();
});

async function handleCopySql() {
  await copyWithToast(sqlText.value, 'common.copySuccess');
}

function handleExportCsv() {
  if (!canExportCsv.value) return;
  const csv = buildCsvContent(effectiveColumns.value, effectiveRows.value);
  const blob = new Blob([csv], { type: 'text/csv;charset=utf-8;' });
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = buildCsvFilename(props.data?.database_name || props.data?.database_id);
  document.body.appendChild(link);
  link.click();
  document.body.removeChild(link);
  URL.revokeObjectURL(url);
  MessagePlugin.success(t('chat.ontologyQueryResult.exportCsvSuccess'));
}
</script>

<style lang="less" scoped>
.ontology-query-result {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
}

.oqr-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}

.oqr-header-left {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
}

.oqr-db-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: var(--app-radius-xs);
  background: color-mix(in srgb, var(--td-brand-color) 12%, transparent);
  color: var(--td-brand-color);
  font-size: var(--app-text-xs);
  font-weight: 600;
}

.oqr-db-name {
  max-width: 220px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.oqr-dialect-tag {
  padding: 2px 6px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-2xs);
  font-weight: 500;
}

.oqr-count-badge {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.oqr-truncated-tag {
  padding: 1px 6px;
  border-radius: var(--app-radius-xs);
  background: color-mix(in srgb, var(--td-warning-color) 16%, transparent);
  color: var(--td-warning-color);
  font-size: var(--app-text-2xs);
  font-weight: 500;
}

.oqr-tab-switch {
  display: inline-flex;
  align-items: center;
  padding: 2px;
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
  border: 1px solid var(--td-component-stroke);
}

.oqr-tab-btn {
  border: 0;
  background: transparent;
  padding: 3px 10px;
  border-radius: var(--app-radius-xs);
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  cursor: pointer;
  transition: background var(--app-motion-fast), color var(--app-motion-fast);

  &.is-active {
    background: var(--td-bg-color-container);
    color: var(--td-text-color-primary);
    font-weight: 600;
  }
}

.oqr-terms-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.oqr-terms-label {
  font-size: var(--app-text-2xs);
  color: var(--td-text-color-placeholder);
}

.oqr-term-tag {
  padding: 1px 7px;
  border-radius: var(--app-radius-pill);
  border: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-2xs);
}

.oqr-chart-panel {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.oqr-chart-heading {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.oqr-chart-title {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.oqr-chart-subtitle {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.oqr-chart-canvas {
  width: 100%;
  height: 320px;
}

.oqr-kpi-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
  gap: 10px;
}

.oqr-kpi-card {
  padding: 12px 14px;
  border-radius: var(--app-radius-sm);
  border: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-secondarycontainer);
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.oqr-kpi-label {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.oqr-kpi-value {
  font-size: var(--app-text-2xl);
  font-weight: 700;
  color: var(--td-text-color-primary);
  font-variant-numeric: tabular-nums;
  line-height: 1.25;
}

.oqr-table-panel {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.oqr-table-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.oqr-table-meta {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.oqr-table-scroll {
  max-height: 360px;
  overflow: auto;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
}

.oqr-table {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--app-text-xs);

  thead th {
    position: sticky;
    top: 0;
    z-index: 1;
    padding: 8px 10px;
    text-align: left;
    font-weight: 600;
    color: var(--td-text-color-primary);
    background: var(--td-bg-color-secondarycontainer);
    border-bottom: 1px solid var(--td-component-stroke);
    white-space: nowrap;
  }

  tbody td {
    padding: 7px 10px;
    border-bottom: 1px solid var(--td-component-stroke);
    color: var(--td-text-color-primary);
    max-width: 280px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  tbody tr:last-child td {
    border-bottom: 0;
  }

  tbody tr:hover td {
    background: var(--td-bg-color-container-hover);
  }

  td.is-numeric {
    font-variant-numeric: tabular-nums;
  }
}

.oqr-empty-table {
  padding: 24px 12px;
  text-align: center;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
}

.oqr-sql-panel {
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
  overflow: hidden;
}

.oqr-sql-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 6px 10px;
  cursor: pointer;
}

.oqr-sql-toggle {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  border: 0;
  background: transparent;
  padding: 0;
  font-size: var(--app-text-xs);
  font-weight: 500;
  color: var(--td-text-color-secondary);
  cursor: pointer;
}

.oqr-sql-body {
  border-top: 1px solid var(--td-component-stroke);
  padding: 10px 12px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.oqr-sql-pre {
  margin: 0;
  padding: 8px 10px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-stroke);
  overflow-x: auto;
  font-family: var(--app-font-mono);
  font-size: var(--app-text-xs);
  line-height: 1.5;
  color: var(--td-text-color-primary);
}

.oqr-assumptions {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.oqr-assumptions-title {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-secondary);
}

.oqr-assumptions-list {
  margin: 0;
  padding-left: 18px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  display: flex;
  flex-direction: column;
  gap: 2px;
}
</style>

import type {
  OntologyChartSpec,
  OntologyChartType,
  OntologyQueryResultData,
} from '../../../../types/tool-results';

export interface ChartThemeTokens {
  textColor?: string;
  secondaryTextColor?: string;
  borderColor?: string;
  splitLineColor?: string;
  tooltipBgColor?: string;
  palette?: string[];
}

const DEFAULT_PALETTE = [
  '#07c05f',
  '#029cd4',
  '#ed7b2f',
  '#8b5cf6',
  '#e34d59',
  '#00a870',
];

export function formatDialectLabel(dialect?: string): string {
  const normalized = (dialect || '').trim().toLowerCase();
  if (!normalized) return '';
  if (normalized === 'postgres' || normalized === 'postgresql' || normalized === 'pg') {
    return 'PostgreSQL';
  }
  if (normalized === 'mysql') {
    return 'MySQL';
  }
  if (normalized === 'duckdb') {
    return 'DuckDB';
  }
  return (dialect || '').trim();
}

export function formatCellValue(value: unknown, nullPlaceholder = '—'): string {
  if (value === null || value === undefined) {
    return nullPlaceholder;
  }
  if (typeof value === 'object') {
    try {
      return JSON.stringify(value);
    } catch {
      return String(value);
    }
  }
  return String(value);
}

export function parseFiniteNumber(value: unknown): number | null {
  if (typeof value === 'number') {
    return Number.isFinite(value) ? value : null;
  }
  if (typeof value === 'string') {
    const cleaned = value.trim().replaceAll(',', '');
    if (!cleaned) return null;
    const parsed = Number(cleaned);
    return Number.isFinite(parsed) ? parsed : null;
  }
  return null;
}

export function formatChartValue(value: number, format = 'compact'): string {
  if (!Number.isFinite(value)) return '—';
  const norm = (format || 'compact').trim().toLowerCase();
  const abs = Math.abs(value);

  if (norm === 'percent') {
    // 若绝对值处于 [0, 1] 小数比例区间且非纯整数 1/0 之外的小数，统一按原数值 + '%' 展示还是乘 100？
    // 后端 LLM 推荐通常直接传百分数或数值列；保持直观不篡改量纲，保留最多 2 位小数。
    return `${formatDecimal(value, 2)}%`;
  }

  if (norm === 'currency') {
    if (abs >= 1_000_000_000) return `¥${formatDecimal(value / 1_000_000_000, 2)}B`;
    if (abs >= 1_000_000) return `¥${formatDecimal(value / 1_000_000, 2)}M`;
    if (abs >= 10_000) return `¥${formatDecimal(value / 1_000, 1)}K`;
    return `¥${value.toLocaleString('en-US', { maximumFractionDigits: 2 })}`;
  }

  if (norm === 'number') {
    return value.toLocaleString('en-US', { maximumFractionDigits: 4 });
  }

  // compact（默认）
  if (abs >= 1_000_000_000) return `${formatDecimal(value / 1_000_000_000, 2)}B`;
  if (abs >= 1_000_000) return `${formatDecimal(value / 1_000_000, 2)}M`;
  if (abs >= 10_000) return `${formatDecimal(value / 1_000, 1)}K`;
  if (Number.isInteger(value)) return value.toLocaleString('en-US');
  return formatDecimal(value, 2);
}

function formatDecimal(value: number, maxDecimals: number): string {
  return Number(value.toFixed(maxDecimals)).toLocaleString('en-US', {
    maximumFractionDigits: maxDecimals,
  });
}

export function escapeHtml(value: unknown): string {
  const text = value === null || value === undefined ? '' : String(value);
  return text
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
}

const CSV_FORMULA_PREFIX_RE = /^(?:[\t\r\n]|[\s\u3000]*[=+\-@\uFF1D\uFF0B\uFF0D\uFF20])/;

export function escapeCsvCell(value: unknown): string {
  if (value === null || value === undefined) return '';
  if (typeof value === 'number') {
    return Number.isFinite(value) ? String(value) : '';
  }
  const text = typeof value === 'object' ? formatCellValue(value, '') : String(value);
  const safeText = CSV_FORMULA_PREFIX_RE.test(text) ? `'${text}` : text;
  if (/[",\r\n]/.test(safeText)) {
    return `"${safeText.replaceAll('"', '""')}"`;
  }
  return safeText;
}

export function buildCsvContent(
  columns: readonly string[],
  rows: readonly Record<string, unknown>[],
): string {
  const safeColumns = columns.filter((col) => typeof col === 'string' && col.length > 0);
  if (safeColumns.length === 0) return '\uFEFF';
  const headerLine = safeColumns.map((col) => escapeCsvCell(col)).join(',');
  const dataLines = rows.map((row) =>
    safeColumns.map((col) => escapeCsvCell(row?.[col])).join(','),
  );
  return `\uFEFF${[headerLine, ...dataLines].join('\r\n')}`;
}

export function buildCsvFilename(databaseName?: string, now: Date = new Date()): string {
  const rawName = (databaseName || 'query_result').trim();
  const safeBase = rawName
    .replaceAll(/[\\/:*?"<>|\s]+/g, '_')
    .replace(/^_+|_+$/g, '') || 'query_result';
  const pad = (n: number) => String(n).padStart(2, '0');
  const stamp = [
    now.getFullYear(),
    pad(now.getMonth() + 1),
    pad(now.getDate()),
    '-',
    pad(now.getHours()),
    pad(now.getMinutes()),
    pad(now.getSeconds()),
  ].join('');
  return `${safeBase}_${stamp}.csv`;
}

export function normalizeChartType(raw?: string | null): OntologyChartType | null {
  const norm = (raw || '').trim().toLowerCase();
  if (norm === 'kpi' || norm === 'bar' || norm === 'line' || norm === 'pie' || norm === 'scatter') {
    return norm;
  }
  return null;
}

export function resolveEffectiveColumns(data: OntologyQueryResultData): string[] {
  if (Array.isArray(data.columns) && data.columns.length > 0) {
    return data.columns.filter((col): col is string => typeof col === 'string' && col.length > 0);
  }
  const firstRow = Array.isArray(data.rows) && data.rows.length > 0 ? data.rows[0] : null;
  if (firstRow && typeof firstRow === 'object') {
    return Object.keys(firstRow);
  }
  return [];
}

/**
 * 统一适配 ontology_query_result 与 data_analysis（含历史持久化仅含 rows/query/warnings 的旧消息）。
 */
export function normalizeQueryResultData(
  displayType: string | undefined,
  rawData: Record<string, any> | null | undefined,
): OntologyQueryResultData {
  const raw = rawData && typeof rawData === 'object' ? rawData : {};
  const resolvedType =
    displayType === 'data_analysis' || raw.display_type === 'data_analysis'
      ? 'data_analysis'
      : 'ontology_query_result';

  const rows = Array.isArray(raw.rows) ? raw.rows : [];
  const rawCols = Array.isArray(raw.columns)
    ? raw.columns.filter((col: unknown): col is string => typeof col === 'string' && col.length > 0)
    : [];
  const columns =
    rawCols.length > 0
      ? rawCols
      : rows.length > 0 && rows[0] && typeof rows[0] === 'object'
        ? Object.keys(rows[0])
        : [];

  const sql =
    typeof raw.sql === 'string' && raw.sql.trim()
      ? raw.sql
      : typeof raw.query === 'string'
        ? raw.query
        : '';

  const dialect =
    typeof raw.dialect === 'string' && raw.dialect.trim()
      ? raw.dialect
      : resolvedType === 'data_analysis'
        ? 'duckdb'
        : undefined;

  const rawAssumptions = Array.isArray(raw.assumptions)
    ? raw.assumptions
    : Array.isArray(raw.warnings)
      ? raw.warnings
      : [];
  const assumptions = rawAssumptions.filter(
    (item: unknown): item is string => typeof item === 'string' && Boolean(item.trim()),
  );

  return {
    display_type: resolvedType,
    database_id: typeof raw.database_id === 'string' ? raw.database_id : undefined,
    database_name: typeof raw.database_name === 'string' ? raw.database_name : undefined,
    dialect,
    sql,
    columns,
    rows,
    row_count: typeof raw.row_count === 'number' ? raw.row_count : rows.length,
    truncated: Boolean(raw.truncated),
    chart_spec: raw.chart_spec && typeof raw.chart_spec === 'object' ? raw.chart_spec : null,
    used_terms: Array.isArray(raw.used_terms) ? raw.used_terms : undefined,
    assumptions: assumptions.length > 0 ? assumptions : undefined,
  };
}

export function hasRenderableChart(
  spec?: OntologyChartSpec | null,
  fallbackRows: readonly Record<string, unknown>[] = [],
): boolean {
  if (!spec) return false;
  const chartType = normalizeChartType(spec.type);
  if (!chartType) return false;
  if (chartType === 'kpi') {
    return Array.isArray(spec.kpis) && spec.kpis.length > 0;
  }
  const rows = Array.isArray(spec.data) && spec.data.length > 0 ? spec.data : fallbackRows;
  if (!rows || rows.length === 0) return false;
  const xField = (spec.x_field || '').trim();
  const yFields = (spec.y_fields || []).map((f) => f.trim()).filter(Boolean);
  return Boolean(xField) && yFields.length > 0;
}

export function resolveDefaultTab(data: OntologyQueryResultData): 'chart' | 'table' {
  const rows = Array.isArray(data.rows) ? data.rows : [];
  return hasRenderableChart(data.chart_spec, rows) ? 'chart' : 'table';
}

export function buildEChartsOption(
  spec: OntologyChartSpec,
  fallbackRows: readonly Record<string, unknown>[] = [],
  theme: ChartThemeTokens = {},
): Record<string, any> | null {
  const chartType = normalizeChartType(spec?.type);
  if (!chartType || chartType === 'kpi') return null;

  const rows = Array.isArray(spec.data) && spec.data.length > 0 ? spec.data : fallbackRows;
  if (!rows || rows.length === 0) return null;

  const xField = (spec.x_field || '').trim();
  const yFields = (spec.y_fields || []).map((f) => f.trim()).filter(Boolean);
  if (!xField || yFields.length === 0) return null;

  const seriesField = (spec.series_field || '').trim();
  const yFormat = typeof spec.options?.y_format === 'string' ? spec.options.y_format : 'compact';

  const textColor = theme.textColor || '#1f2937';
  const secondaryTextColor = theme.secondaryTextColor || '#6b7280';
  const splitLineColor = theme.splitLineColor || 'rgba(148, 163, 184, 0.2)';
  const tooltipBgColor = theme.tooltipBgColor || '#ffffff';
  const borderColor = theme.borderColor || 'rgba(148, 163, 184, 0.35)';
  const palette = theme.palette && theme.palette.length > 0 ? theme.palette : DEFAULT_PALETTE;

  if (chartType === 'pie') {
    const yField = yFields[0];
    const pieData = rows
      .map((row) => {
        const val = parseFiniteNumber(row?.[yField]);
        if (val === null || val <= 0) return null;
        return {
          name: formatCellValue(row?.[xField], '—'),
          value: val,
        };
      })
      .filter((item): item is { name: string; value: number } => item !== null);

    if (pieData.length === 0) return null;

    return {
      color: palette,
      tooltip: {
        trigger: 'item',
        backgroundColor: tooltipBgColor,
        borderColor,
        textStyle: { color: textColor },
        formatter: (params: any) => {
          const val = parseFiniteNumber(params?.value);
          const formatted = val !== null ? formatChartValue(val, yFormat) : String(params?.value ?? '');
          const percent = typeof params?.percent === 'number' ? ` (${escapeHtml(params.percent)}%)` : '';
          return `${escapeHtml(params?.name ?? '')}<br/>${escapeHtml(params?.seriesName ?? yField)}: <b>${escapeHtml(formatted)}</b>${percent}`;
        },
      },
      legend: {
        type: 'scroll',
        bottom: 0,
        textStyle: { color: secondaryTextColor },
      },
      series: [
        {
          name: yField,
          type: 'pie',
          radius: ['42%', '70%'],
          center: ['50%', '45%'],
          avoidLabelOverlap: true,
          itemStyle: {
            borderRadius: 4,
            borderWidth: 1,
            borderColor: tooltipBgColor,
          },
          label: {
            color: textColor,
            formatter: '{b}: {d}%',
          },
          data: pieData,
        },
      ],
    };
  }

  if (chartType === 'scatter') {
    const yField = yFields[0];
    const seriesList = seriesField
      ? buildScatterGroupedSeries(rows, xField, yField, seriesField)
      : [
          {
            name: yField,
            type: 'scatter',
            symbolSize: 10,
            data: extractScatterPairs(rows, xField, yField),
          },
        ];

    if (seriesList.every((s) => s.data.length === 0)) return null;

    return {
      color: palette,
      tooltip: {
        trigger: 'item',
        backgroundColor: tooltipBgColor,
        borderColor,
        textStyle: { color: textColor },
        formatter: (params: any) => {
          const coords = Array.isArray(params?.value) ? params.value : [];
          const xText = formatChartValue(Number(coords[0]), 'compact');
          const yText = formatChartValue(Number(coords[1]), yFormat);
          return `${escapeHtml(params?.seriesName ?? yField)}<br/>${escapeHtml(xField)}: <b>${escapeHtml(xText)}</b><br/>${escapeHtml(yField)}: <b>${escapeHtml(yText)}</b>`;
        },
      },
      legend: seriesList.length > 1
        ? { type: 'scroll', top: 0, textStyle: { color: secondaryTextColor } }
        : undefined,
      grid: {
        top: seriesList.length > 1 ? 36 : 20,
        right: 20,
        bottom: 28,
        left: 16,
        containLabel: true,
      },
      xAxis: {
        type: 'value',
        name: xField,
        nameTextStyle: { color: secondaryTextColor },
        axisLabel: {
          color: secondaryTextColor,
          formatter: (val: number) => formatChartValue(val, 'compact'),
        },
        splitLine: { lineStyle: { color: splitLineColor } },
      },
      yAxis: {
        type: 'value',
        axisLabel: {
          color: secondaryTextColor,
          formatter: (val: number) => formatChartValue(val, yFormat),
        },
        splitLine: { lineStyle: { color: splitLineColor } },
      },
      series: seriesList,
    };
  }

  // bar 或 line
  const { categories, seriesList } = seriesField
    ? buildPivotedCartesianSeries(rows, xField, yFields[0], seriesField, chartType)
    : buildDirectCartesianSeries(rows, xField, yFields, chartType);

  if (categories.length === 0 || seriesList.length === 0) return null;

  const rotateLabels = categories.length > 8 || categories.some((c) => c.length > 10);

  return {
    color: palette,
    tooltip: {
      trigger: 'axis',
      backgroundColor: tooltipBgColor,
      borderColor,
      textStyle: { color: textColor },
      valueFormatter: (val: unknown) => {
        const num = parseFiniteNumber(val);
        return num !== null ? formatChartValue(num, yFormat) : formatCellValue(val);
      },
    },
    legend: seriesList.length > 1
      ? { type: 'scroll', top: 0, textStyle: { color: secondaryTextColor } }
      : undefined,
    grid: {
      top: seriesList.length > 1 ? 36 : 20,
      right: 16,
      bottom: rotateLabels ? 36 : 24,
      left: 12,
      containLabel: true,
    },
    xAxis: {
      type: 'category',
      data: categories,
      boundaryGap: chartType === 'bar',
      axisLine: { lineStyle: { color: splitLineColor } },
      axisLabel: {
        color: secondaryTextColor,
        rotate: rotateLabels ? 24 : 0,
        overflow: 'truncate',
        width: 96,
      },
    },
    yAxis: {
      type: 'value',
      axisLabel: {
        color: secondaryTextColor,
        formatter: (val: number) => formatChartValue(val, yFormat),
      },
      splitLine: { lineStyle: { color: splitLineColor } },
    },
    series: seriesList,
  };
}

function buildDirectCartesianSeries(
  rows: readonly Record<string, unknown>[],
  xField: string,
  yFields: string[],
  chartType: 'bar' | 'line',
) {
  const categories = rows.map((row) => formatCellValue(row?.[xField], '—'));
  const seriesList = yFields.map((yf) => ({
    name: yf,
    type: chartType,
    smooth: chartType === 'line',
    barMaxWidth: chartType === 'bar' ? 40 : undefined,
    itemStyle: chartType === 'bar' ? { borderRadius: [4, 4, 0, 0] } : undefined,
    data: rows.map((row) => parseFiniteNumber(row?.[yf])),
  }));
  return { categories, seriesList };
}

function buildPivotedCartesianSeries(
  rows: readonly Record<string, unknown>[],
  xField: string,
  yField: string,
  seriesField: string,
  chartType: 'bar' | 'line',
) {
  const categories: string[] = [];
  const categorySet = new Set<string>();
  const seriesOrder: string[] = [];
  const seriesMap = new Map<string, Map<string, number | null>>();

  for (const row of rows) {
    const xKey = formatCellValue(row?.[xField], '—');
    const sKey = formatCellValue(row?.[seriesField], '—');
    if (!categorySet.has(xKey)) {
      categorySet.add(xKey);
      categories.push(xKey);
    }
    if (!seriesMap.has(sKey)) {
      seriesMap.set(sKey, new Map());
      seriesOrder.push(sKey);
    }
    seriesMap.get(sKey)!.set(xKey, parseFiniteNumber(row?.[yField]));
  }

  const seriesList = seriesOrder.map((sName) => {
    const xMap = seriesMap.get(sName)!;
    return {
      name: sName,
      type: chartType,
      smooth: chartType === 'line',
      barMaxWidth: chartType === 'bar' ? 36 : undefined,
      itemStyle: chartType === 'bar' ? { borderRadius: [4, 4, 0, 0] } : undefined,
      data: categories.map((xKey) => xMap.get(xKey) ?? null),
    };
  });

  return { categories, seriesList };
}

function extractScatterPairs(rows: readonly Record<string, unknown>[], xField: string, yField: string) {
  const pairs: Array<[number, number]> = [];
  for (const row of rows) {
    const x = parseFiniteNumber(row?.[xField]);
    const y = parseFiniteNumber(row?.[yField]);
    if (x !== null && y !== null) {
      pairs.push([x, y]);
    }
  }
  return pairs;
}

function buildScatterGroupedSeries(
  rows: readonly Record<string, unknown>[],
  xField: string,
  yField: string,
  seriesField: string,
) {
  const order: string[] = [];
  const grouped = new Map<string, Array<[number, number]>>();
  for (const row of rows) {
    const x = parseFiniteNumber(row?.[xField]);
    const y = parseFiniteNumber(row?.[yField]);
    if (x === null || y === null) continue;
    const sKey = formatCellValue(row?.[seriesField], '—');
    if (!grouped.has(sKey)) {
      grouped.set(sKey, []);
      order.push(sKey);
    }
    grouped.get(sKey)!.push([x, y]);
  }
  return order.map((name) => ({
    name,
    type: 'scatter',
    symbolSize: 10,
    data: grouped.get(name)!,
  }));
}

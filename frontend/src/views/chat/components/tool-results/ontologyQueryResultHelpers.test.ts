import assert from 'node:assert/strict';
import test from 'node:test';

import {
  buildCsvContent,
  buildCsvFilename,
  buildEChartsOption,
  escapeCsvCell,
  escapeHtml,
  formatChartValue,
  formatDialectLabel,
  hasRenderableChart,
  normalizeQueryResultData,
  resolveDefaultTab,
  resolveEffectiveColumns,
} from './ontologyQueryResultHelpers';

test('escapeCsvCell and buildCsvContent handle UTF-8 BOM, commas, quotes, newlines, null, and objects', () => {
  assert.equal(escapeCsvCell('plain'), 'plain');
  assert.equal(escapeCsvCell('hello, world'), '"hello, world"');
  assert.equal(escapeCsvCell('say "hi"'), '"say ""hi"""');
  assert.equal(escapeCsvCell('line1\nline2'), '"line1\nline2"');
  assert.equal(escapeCsvCell(null), '');
  assert.equal(escapeCsvCell({ a: 1 }), '"{""a"":1}"');

  const csv = buildCsvContent(
    ['region', 'note', 'amount'],
    [
      { region: 'East, China', note: 'line1\n"line2"', amount: 1200 },
      { region: 'West', note: null, amount: 0 },
    ],
  );
  assert.ok(csv.startsWith('\uFEFF'), 'CSV must start with UTF-8 BOM');
  assert.equal(
    csv,
    '\uFEFFregion,note,amount\r\n"East, China","line1\n""line2""",1200\r\nWest,,0',
  );
});

test('buildCsvFilename sanitizes invalid path characters and formats timestamp', () => {
  const fixedDate = new Date(2026, 11, 13, 9, 5, 7);
  assert.equal(
    buildCsvFilename('Orders / Prod:2026', fixedDate),
    'Orders_Prod_2026_20261213-090507.csv',
  );
  assert.equal(buildCsvFilename('', fixedDate), 'query_result_20261213-090507.csv');
});

test('formatDialectLabel and formatChartValue cover all formats', () => {
  assert.equal(formatDialectLabel('postgres'), 'PostgreSQL');
  assert.equal(formatDialectLabel('mysql'), 'MySQL');
  assert.equal(formatDialectLabel('duckdb'), 'DuckDB');
  assert.equal(formatDialectLabel('clickhouse'), 'clickhouse');

  assert.equal(formatChartValue(1500000, 'compact'), '1.5M');
  assert.equal(formatChartValue(25000, 'compact'), '25K');
  assert.equal(formatChartValue(42.5, 'percent'), '42.5%');
  assert.equal(formatChartValue(12500, 'currency'), '¥12.5K');
  assert.equal(formatChartValue(12345.67, 'number'), '12,345.67');
});

test('hasRenderableChart and resolveDefaultTab distinguish kpi, multi-row chart, and table-only results', () => {
  assert.equal(
    resolveDefaultTab({
      display_type: 'ontology_query_result',
      columns: ['gmv'],
      rows: [{ gmv: 1000 }],
      chart_spec: {
        type: 'kpi',
        title: 'GMV',
        kpis: [{ label: 'gmv', value: '1,000' }],
      },
    }),
    'chart',
  );

  assert.equal(
    resolveDefaultTab({
      display_type: 'ontology_query_result',
      columns: ['id', 'name'],
      rows: [{ id: 1, name: 'Alice' }],
      chart_spec: null,
    }),
    'table',
  );

  assert.equal(
    hasRenderableChart(
      { type: 'bar', title: 'Empty', x_field: 'day', y_fields: ['cnt'], data: [] },
      [],
    ),
    false,
  );

  assert.deepEqual(
    resolveEffectiveColumns({ rows: [{ col_a: 1, col_b: 2 }] }),
    ['col_a', 'col_b'],
  );
});

test('normalizeQueryResultData adapts ontology_query_result, new data_analysis, and legacy data_analysis payloads', () => {
  const ont = normalizeQueryResultData('ontology_query_result', {
    display_type: 'ontology_query_result',
    database_name: 'sales_pg',
    dialect: 'postgres',
    sql: 'SELECT region, gmv FROM sales',
    columns: ['region', 'gmv'],
    rows: [{ region: 'East', gmv: 100 }],
    row_count: 1,
    truncated: false,
    chart_spec: { type: 'kpi', title: 'GMV', kpis: [{ label: 'gmv', value: '100' }] },
    used_terms: ['GMV'],
    assumptions: ['Net of refunds'],
  });
  assert.equal(ont.display_type, 'ontology_query_result');
  assert.equal(ont.database_name, 'sales_pg');
  assert.equal(ont.dialect, 'postgres');
  assert.equal(ont.sql, 'SELECT region, gmv FROM sales');
  assert.deepEqual(ont.used_terms, ['GMV']);
  assert.deepEqual(ont.assumptions, ['Net of refunds']);
  assert.equal(resolveDefaultTab(ont), 'chart');

  const modernDA = normalizeQueryResultData('data_analysis', {
    display_type: 'data_analysis',
    database_name: 'Q1 Sales.xlsx',
    dialect: 'duckdb',
    sql: 'SELECT region, amount FROM dataset',
    query: 'SELECT region, amount FROM dataset',
    columns: ['region', 'amount'],
    rows: [
      { region: 'East', amount: 120 },
      { region: 'West', amount: 80 },
    ],
    row_count: 205,
    truncated: true,
    chart_spec: {
      type: 'bar',
      title: 'Sales by Region',
      x_field: 'region',
      y_fields: ['amount'],
    },
    warnings: ['Total row mismatch'],
  });
  assert.equal(modernDA.display_type, 'data_analysis');
  assert.equal(modernDA.database_name, 'Q1 Sales.xlsx');
  assert.equal(modernDA.dialect, 'duckdb');
  assert.equal(modernDA.row_count, 205);
  assert.equal(modernDA.truncated, true);
  assert.deepEqual(modernDA.columns, ['region', 'amount']);
  assert.deepEqual(modernDA.assumptions, ['Total row mismatch']);
  assert.equal(resolveDefaultTab(modernDA), 'chart');

  const legacyDA = normalizeQueryResultData('data_analysis', {
    rows: [{ city: 'Shanghai', total: '42' }],
    query: 'SELECT city, total FROM dataset',
    warnings: ['Filtered subset'],
  });
  assert.equal(legacyDA.display_type, 'data_analysis');
  assert.equal(legacyDA.dialect, 'duckdb');
  assert.equal(legacyDA.sql, 'SELECT city, total FROM dataset');
  assert.deepEqual(legacyDA.columns, ['city', 'total']);
  assert.equal(legacyDA.row_count, 1);
  assert.equal(legacyDA.truncated, false);
  assert.equal(legacyDA.chart_spec, null);
  assert.deepEqual(legacyDA.assumptions, ['Filtered subset']);
  assert.equal(resolveDefaultTab(legacyDA), 'table');
});

test('buildEChartsOption builds bar, pivoted multi-series, line, pie, and scatter options, and returns null for kpi', () => {
  assert.equal(
    buildEChartsOption({
      type: 'kpi',
      title: 'Revenue',
      kpis: [{ label: 'Revenue', value: '100' }],
    }),
    null,
  );

  const barOption = buildEChartsOption({
    type: 'bar',
    title: 'Sales by Region',
    x_field: 'region',
    y_fields: ['sales', 'profit'],
    data: [
      { region: 'North', sales: 120, profit: 30 },
      { region: 'South', sales: 90, profit: 20 },
    ],
  });
  assert.ok(barOption);
  assert.deepEqual(barOption.xAxis.data, ['North', 'South']);
  assert.equal(barOption.series.length, 2);
  assert.equal(barOption.series[0].type, 'bar');
  assert.deepEqual(barOption.series[1].data, [30, 20]);

  const pivotedLine = buildEChartsOption({
    type: 'line',
    title: 'Monthly Trend',
    x_field: 'month',
    y_fields: ['amount'],
    series_field: 'channel',
    data: [
      { month: '2026-01', channel: 'Web', amount: 10 },
      { month: '2026-01', channel: 'App', amount: 25 },
      { month: '2026-02', channel: 'Web', amount: 15 },
    ],
  });
  assert.ok(pivotedLine);
  assert.deepEqual(pivotedLine.xAxis.data, ['2026-01', '2026-02']);
  assert.equal(pivotedLine.series.length, 2);
  assert.deepEqual(pivotedLine.series[0].data, [10, 15]);
  assert.deepEqual(pivotedLine.series[1].data, [25, null]);

  const pieOption = buildEChartsOption({
    type: 'pie',
    title: 'Share',
    x_field: 'category',
    y_fields: ['total'],
    data: [
      { category: 'A', total: 60 },
      { category: 'B', total: 40 },
      { category: 'C', total: 0 },
    ],
  });
  assert.ok(pieOption);
  assert.equal(pieOption.series[0].type, 'pie');
  assert.deepEqual(pieOption.series[0].data, [
    { name: 'A', value: 60 },
    { name: 'B', value: 40 },
  ]);

  const scatterOption = buildEChartsOption({
    type: 'scatter',
    title: 'Price vs Orders',
    x_field: 'price',
    y_fields: ['orders'],
    data: [
      { price: 10, orders: 50 },
      { price: 20, orders: 30 },
    ],
  });
  assert.ok(scatterOption);
  assert.equal(scatterOption.series[0].type, 'scatter');
  assert.deepEqual(scatterOption.series[0].data, [
    [10, 50],
    [20, 30],
  ]);
});

test('escapeCsvCell and buildCsvContent neutralize spreadsheet formula injection while preserving finite numbers', () => {
  assert.equal(escapeCsvCell('=SUM(A1:A2)'), "'=SUM(A1:A2)");
  assert.equal(escapeCsvCell("+cmd|' /C calc'!A0"), "'+cmd|' /C calc'!A0");
  assert.equal(escapeCsvCell('-2+3'), "'-2+3");
  assert.equal(escapeCsvCell('@SUM(1,2)'), `"'@SUM(1,2)"`);
  assert.equal(escapeCsvCell('\t=1+1'), "'\t=1+1");
  assert.equal(escapeCsvCell('\n=1+1'), `"\'\n=1+1"`);
  assert.equal(escapeCsvCell('\nhello'), `"\'\nhello"`);
  assert.equal(escapeCsvCell('\r=1+1'), `"\'\r=1+1"`);
  assert.equal(escapeCsvCell('＝SUM(A1:A2)'), "'＝SUM(A1:A2)");
  assert.equal(escapeCsvCell('＋1+1'), "'＋1+1");
  assert.equal(escapeCsvCell('－2+3'), "'－2+3");
  assert.equal(escapeCsvCell('＠SUM(1,2)'), `"'＠SUM(1,2)"`);
  assert.equal(escapeCsvCell('\u3000＝1+1'), "'\u3000＝1+1");
  assert.equal(
    escapeCsvCell('  =HYPERLINK("http://evil")'),
    `"'  =HYPERLINK(""http://evil"")"`,
  );
  assert.equal(escapeCsvCell('line1\nline2'), '"line1\nline2"');
  assert.equal(escapeCsvCell(-42.5), '-42.5');
  assert.equal(escapeCsvCell(Number.NaN), '');

  const csv = buildCsvContent(
    ['=HEADER', '＝FULL', 'value'],
    [{ '=HEADER': '@evil(1,2)', '＝FULL': '\n=bad', value: -99 }],
  );
  assert.equal(
    csv,
    `\uFEFF'=HEADER,'＝FULL,value\r\n"'@evil(1,2)","'\n=bad",-99`,
  );
});

test('ECharts tooltip formatters escape malicious HTML payloads in pie and scatter charts', () => {
  assert.equal(
    escapeHtml(`<img src=x onerror="alert('xss')">&`),
    '&lt;img src=x onerror=&quot;alert(&#39;xss&#39;)&quot;&gt;&amp;',
  );

  const pieOption = buildEChartsOption({
    type: 'pie',
    title: 'Share',
    x_field: 'category',
    y_fields: ['<script>evil()</script>'],
    data: [{ category: '<img src=x onerror=alert(1)>', '<script>evil()</script>': 50 }],
  });
  assert.ok(pieOption);
  const pieTooltip = pieOption.tooltip.formatter({
    name: '<img src=x onerror=alert(1)>',
    seriesName: '<script>evil()</script>',
    value: 50,
    percent: 100,
  });
  assert.equal(pieTooltip.includes('<img'), false);
  assert.equal(pieTooltip.includes('<script'), false);
  assert.ok(pieTooltip.includes('&lt;img src=x onerror=alert(1)&gt;'));
  assert.ok(pieTooltip.includes('&lt;script&gt;evil()&lt;/script&gt;'));

  const scatterOption = buildEChartsOption({
    type: 'scatter',
    title: 'Scatter',
    x_field: '<svg onload=alert(1)>',
    y_fields: ['<b>y</b>'],
    data: [{ '<svg onload=alert(1)>': 10, '<b>y</b>': 20 }],
  });
  assert.ok(scatterOption);
  const scatterTooltip = scatterOption.tooltip.formatter({
    seriesName: '<script>s()</script>',
    value: [10, 20],
  });
  assert.equal(scatterTooltip.includes('<svg'), false);
  assert.equal(scatterTooltip.includes('<script'), false);
  assert.equal(scatterTooltip.includes('<b>y</b>'), false);
  assert.ok(scatterTooltip.includes('&lt;script&gt;s()&lt;/script&gt;'));
  assert.ok(scatterTooltip.includes('&lt;svg onload=alert(1)&gt;'));
  assert.ok(scatterTooltip.includes('&lt;b&gt;y&lt;/b&gt;'));
});

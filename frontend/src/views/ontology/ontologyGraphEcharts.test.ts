import assert from 'node:assert/strict'
import test from 'node:test'

import type { OntologyGraph } from '@/types/ontology'
import {
  buildOntologyGraphOption,
  computeSchemaClusterPositions,
  escapeGraphHtml,
  extractGraphSchemas,
  filterOntologyGraph,
} from './ontologyGraphEcharts'

function makeSampleGraph(): OntologyGraph {
  return {
    database_id: 'db-1',
    nodes: [
      {
        id: 't-orders',
        schema: 'public',
        name: 'orders',
        table_type: 'table',
        is_junction_table: false,
        row_count_est: 1200,
        description: 'Order header <script>alert(1)</script>',
        description_certified: true,
        column_count: 8,
        linked_terms: [
          { id: 'term-order', name: 'Order', display_name: '订单<img src=x onerror=alert(1)>', certified: true },
        ],
        family_ids: ['fam-1'],
      },
      {
        id: 't-customers',
        schema: 'public',
        name: 'customers',
        table_type: 'table',
        is_junction_table: false,
        row_count_est: 300,
        description: 'Customer master',
        description_certified: false,
        column_count: 6,
        linked_terms: [{ id: 'term-cust', name: 'Customer', display_name: '客户', certified: false }],
        family_ids: [],
      },
      {
        id: 't-tags',
        schema: 'crm',
        name: 'customer_tags',
        table_type: 'table',
        is_junction_table: true,
        row_count_est: 500,
        description: 'Tag bridge',
        description_certified: true,
        column_count: 2,
        linked_terms: [],
        family_ids: [],
      },
      {
        id: 't-regions',
        schema: 'crm',
        name: 'regions',
        table_type: 'table',
        is_junction_table: false,
        row_count_est: 20,
        description: 'Sales regions',
        description_certified: true,
        column_count: 3,
        linked_terms: [],
        family_ids: [],
      },
    ],
    edges: [
      {
        id: 'e-manual',
        source_table_id: 't-orders',
        source_column_id: 'c-1',
        source_column: 'customer_id',
        target_table_id: 't-customers',
        target_column_id: 'c-2',
        target_column: 'id',
        source_type: 'manual',
        is_data_backed: true,
        is_default_join: true,
        certified: true,
        is_rejected: false,
      },
      {
        id: 'e-declared',
        source_table_id: 't-tags',
        source_column_id: 'c-3',
        source_column: 'customer_id',
        target_table_id: 't-customers',
        target_column_id: 'c-2',
        target_column: 'id',
        source_type: 'declared',
        is_data_backed: true,
        is_default_join: false,
        certified: false,
        is_rejected: false,
      },
      {
        id: 'e-rejected',
        source_table_id: 't-orders',
        source_column_id: 'c-4',
        source_column: 'region_id',
        target_table_id: 't-regions',
        target_column_id: 'c-5',
        target_column: 'id',
        source_type: 'inferred',
        is_data_backed: false,
        is_default_join: false,
        certified: false,
        is_rejected: true,
      },
    ],
    families: [],
    stats: {
      total_tables: 4,
      certified_tables: 3,
      total_terms: 2,
      certified_terms: 1,
      manual_fks: 1,
      rejected_fks: 1,
      sql_attributes_count: 1,
    },
  }
}

test('escapeGraphHtml escapes HTML special characters for XSS safety', () => {
  assert.equal(
    escapeGraphHtml(`<script>alert("xss") & 'img'</script>`),
    '&lt;script&gt;alert(&quot;xss&quot;) &amp; &#39;img&#39;&lt;/script&gt;',
  )
  assert.equal(escapeGraphHtml(null), '')
  assert.equal(escapeGraphHtml(42), '42')
})

test('extractGraphSchemas and filterOntologyGraph handle schema, certified, rejected edges, and keyword 1-hop neighbors', () => {
  const graph = makeSampleGraph()
  assert.deepEqual(extractGraphSchemas(graph), ['crm', 'public'])

  // Default filter hides rejected edge
  const defRes = filterOntologyGraph(graph, {})
  assert.equal(defRes.nodes.length, 4)
  assert.deepEqual(defRes.edges.map((e) => e.id), ['e-manual', 'e-declared'])

  // Showing rejected edges includes e-rejected
  const withRejected = filterOntologyGraph(graph, { showRejectedEdges: true })
  assert.equal(withRejected.edges.length, 3)

  // Schema filter excludes cross-schema edges
  const crmOnly = filterOntologyGraph(graph, { schema: 'crm', showRejectedEdges: true })
  assert.deepEqual(crmOnly.nodes.map((n) => n.id), ['t-tags', 't-regions'])
  assert.equal(crmOnly.edges.length, 0)

  // Certified-only excludes uncertified customers and its incident edges
  const certOnly = filterOntologyGraph(graph, { certifiedOnly: true })
  assert.deepEqual(certOnly.nodes.map((n) => n.id), ['t-orders', 't-tags', 't-regions'])
  assert.equal(certOnly.edges.length, 0)

  // Keyword matching linked term preserves 1-hop neighbor (t-customers) via visible edge e-manual
  const kwRes = filterOntologyGraph(graph, { keyword: '订单' })
  assert.deepEqual(Array.from(kwRes.matchedNodeIds), ['t-orders'])
  assert.deepEqual(kwRes.nodes.map((n) => n.id), ['t-orders', 't-customers'])
  assert.deepEqual(kwRes.edges.map((e) => e.id), ['e-manual'])

  // Non-matching keyword returns empty graph
  const noneRes = filterOntologyGraph(graph, { keyword: 'nonexistent_table_xyz' })
  assert.equal(noneRes.nodes.length, 0)
  assert.equal(noneRes.edges.length, 0)
})

test('computeSchemaClusterPositions and buildOntologyGraphOption produce valid ECharts config and escape tooltips', () => {
  const graph = makeSampleGraph()
  const positions = computeSchemaClusterPositions(graph.nodes)
  assert.equal(Object.keys(positions).length, 4)
  for (const pos of Object.values(positions)) {
    assert.ok(Number.isFinite(pos.x) && Number.isFinite(pos.y))
  }
  assert.notEqual(positions['t-orders'].x, positions['t-tags'].x)

  // Force layout + schema coloring
  const forceOption = buildOntologyGraphOption(graph, {
    layout: 'force',
    colorMode: 'schema',
    showRejectedEdges: true,
  }) as any
  const series = forceOption.series[0]
  assert.equal(series.layout, 'force')
  assert.equal(series.data.length, 4)
  assert.equal(series.links.length, 3)

  const junctionNode = series.data.find((d: any) => d.id === 't-tags')
  assert.equal(junctionNode.symbol, 'diamond')
  assert.equal(junctionNode.itemStyle.borderType, 'dashed')

  const regularNode = series.data.find((d: any) => d.id === 't-orders')
  assert.equal(regularNode.symbol, 'roundRect')

  const manualLink = series.links.find((l: any) => l.id === 'e-manual')
  assert.equal(manualLink.lineStyle.type, 'solid')
  assert.equal(manualLink.lineStyle.color, '#0052d9')

  const rejectedLink = series.links.find((l: any) => l.id === 'e-rejected')
  assert.equal(rejectedLink.lineStyle.type, 'dotted')
  assert.equal(rejectedLink.lineStyle.color, '#d54941')

  // Verify XSS escaping in node & edge tooltip formatters
  const nodeHtml = forceOption.tooltip.formatter({ dataType: 'node', data: regularNode })
  assert.equal(nodeHtml.includes('<script>'), false)
  assert.equal(nodeHtml.includes('<img'), false)
  assert.ok(nodeHtml.includes('&lt;script&gt;alert(1)&lt;/script&gt;'))
  assert.ok(nodeHtml.includes('&lt;img src=x onerror=alert(1)&gt;'))

  const edgeHtml = forceOption.tooltip.formatter({ dataType: 'edge', data: manualLink })
  assert.ok(edgeHtml.includes('public.orders.customer_id -&gt; public.customers.id'))

  // Schema layout + certified coloring
  const schemaOption = buildOntologyGraphOption(graph, {
    layout: 'schema',
    colorMode: 'certified',
  }) as any
  assert.equal(schemaOption.series[0].layout, 'none')
  assert.equal(schemaOption.series[0].categories.length, 2)
  assert.ok(Number.isFinite(schemaOption.series[0].data[0].x))
})

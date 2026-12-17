import * as echarts from 'echarts/core'
import { GraphChart } from 'echarts/charts'
import { LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import type { EChartsCoreOption } from 'echarts/core'
import type {
  OntologyFKSourceType,
  OntologyGraph,
  OntologyGraphEdge,
  OntologyGraphNode,
} from '@/types/ontology'

// 按需注册 ECharts 关系图模块，使产物沿用现有 vendor-echarts 异步分包。
echarts.use([
  GraphChart,
  TooltipComponent,
  LegendComponent,
  CanvasRenderer,
])

export type { ECharts, EChartsCoreOption } from 'echarts/core'
export { echarts }

export type GraphLayoutMode = 'force' | 'schema'
export type GraphColorMode = 'schema' | 'certified'

export interface OntologyGraphFilterOptions {
  keyword: string
  schema: string
  certifiedOnly: boolean
  showRejectedEdges: boolean
  layout: GraphLayoutMode
  colorMode: GraphColorMode
}

export interface OntologyGraphLabels {
  certified: string
  draft: string
  junctionTable: string
  physicalTable: string
  rowCount: string
  columnCount: string
  linkedTerms: string
  fkManual: string
  fkDeclared: string
  fkInferred: string
  defaultJoin: string
  dataBacked: string
  rejected: string
  noDescription: string
}

export const DEFAULT_GRAPH_LABELS: OntologyGraphLabels = {
  certified: 'Certified',
  draft: 'Draft',
  junctionTable: 'Junction Table',
  physicalTable: 'Table',
  rowCount: 'Rows',
  columnCount: 'Columns',
  linkedTerms: 'Linked Terms',
  fkManual: 'Manual FK',
  fkDeclared: 'Declared FK',
  fkInferred: 'Inferred FK',
  defaultJoin: 'Default Join',
  dataBacked: 'Data Verified',
  rejected: 'Rejected',
  noDescription: 'No description',
}

const SCHEMA_PALETTE = [
  '#0052d9',
  '#00a870',
  '#ed7b2f',
  '#7c3aed',
  '#0891b2',
  '#db2777',
  '#4f46e5',
  '#059669',
]

export function escapeGraphHtml(raw: unknown): string {
  const text = raw === null || raw === undefined ? '' : String(raw)
  return text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

export function extractGraphSchemas(graph?: OntologyGraph | null): string[] {
  if (!graph?.nodes?.length) return []
  const set = new Set<string>()
  for (const node of graph.nodes) {
    const schema = (node.schema || '').trim()
    if (schema) set.add(schema)
  }
  return Array.from(set).sort((a, b) => a.localeCompare(b))
}

function nodeMatchesKeyword(node: OntologyGraphNode, keywordLower: string): boolean {
  const haystacks: string[] = [
    node.schema || '',
    node.name || '',
    `${node.schema}.${node.name}`,
    node.description || '',
  ]
  for (const term of node.linked_terms || []) {
    haystacks.push(term.name || '', term.display_name || '')
  }
  return haystacks.some((val) => val.toLowerCase().includes(keywordLower))
}

export function filterOntologyGraph(
  graph?: OntologyGraph | null,
  filters?: Partial<OntologyGraphFilterOptions>,
): {
  nodes: OntologyGraphNode[]
  edges: OntologyGraphEdge[]
  matchedNodeIds: Set<string>
} {
  if (!graph) {
    return { nodes: [], edges: [], matchedNodeIds: new Set() }
  }

  const schemaFilter = (filters?.schema || '').trim()
  const certifiedOnly = Boolean(filters?.certifiedOnly)
  const showRejectedEdges = Boolean(filters?.showRejectedEdges)
  const keywordLower = (filters?.keyword || '').trim().toLowerCase()

  const baseNodes = (graph.nodes || []).filter((node) => {
    if (schemaFilter && node.schema !== schemaFilter) return false
    if (certifiedOnly && !node.description_certified) return false
    return true
  })
  const baseNodeIds = new Set(baseNodes.map((n) => n.id))

  const baseEdges = (graph.edges || []).filter((edge) => {
    if (!baseNodeIds.has(edge.source_table_id) || !baseNodeIds.has(edge.target_table_id)) {
      return false
    }
    if (!showRejectedEdges && edge.is_rejected) {
      return false
    }
    return true
  })

  if (!keywordLower) {
    return { nodes: baseNodes, edges: baseEdges, matchedNodeIds: new Set() }
  }

  const matchedNodeIds = new Set<string>()
  for (const node of baseNodes) {
    if (nodeMatchesKeyword(node, keywordLower)) {
      matchedNodeIds.add(node.id)
    }
  }
  if (matchedNodeIds.size === 0) {
    return { nodes: [], edges: [], matchedNodeIds }
  }

  const visibleEdges = baseEdges.filter(
    (edge) =>
      matchedNodeIds.has(edge.source_table_id) || matchedNodeIds.has(edge.target_table_id),
  )
  const keepNodeIds = new Set<string>(matchedNodeIds)
  for (const edge of visibleEdges) {
    keepNodeIds.add(edge.source_table_id)
    keepNodeIds.add(edge.target_table_id)
  }

  return {
    nodes: baseNodes.filter((node) => keepNodeIds.has(node.id)),
    edges: visibleEdges,
    matchedNodeIds,
  }
}

export function computeSchemaClusterPositions(
  nodes: OntologyGraphNode[],
): Record<string, { x: number; y: number }> {
  const bySchema = new Map<string, OntologyGraphNode[]>()
  for (const node of nodes) {
    const key = node.schema || 'default'
    const list = bySchema.get(key)
    if (list) {
      list.push(node)
    } else {
      bySchema.set(key, [node])
    }
  }

  const schemas = Array.from(bySchema.keys()).sort((a, b) => a.localeCompare(b))
  const cols = Math.max(1, Math.ceil(Math.sqrt(schemas.length)))
  const clusterGapX = 480
  const clusterGapY = 380

  const positions: Record<string, { x: number; y: number }> = {}
  schemas.forEach((schemaName, clusterIdx) => {
    const group = [...(bySchema.get(schemaName) || [])].sort((a, b) =>
      a.name.localeCompare(b.name),
    )
    const cx = (clusterIdx % cols) * clusterGapX
    const cy = Math.floor(clusterIdx / cols) * clusterGapY

    if (group.length === 1) {
      positions[group[0].id] = { x: cx, y: cy }
      return
    }

    const ringRadius = Math.max(85, Math.min(180, 48 + group.length * 14))
    group.forEach((node, idx) => {
      const angle = (2 * Math.PI * idx) / group.length - Math.PI / 2
      positions[node.id] = {
        x: Math.round((cx + ringRadius * Math.cos(angle)) * 100) / 100,
        y: Math.round((cy + ringRadius * Math.sin(angle)) * 100) / 100,
      }
    })
  })

  return positions
}

function edgeOriginLabel(
  sourceType: OntologyFKSourceType,
  labels: OntologyGraphLabels,
): string {
  if (sourceType === 'manual') return labels.fkManual
  if (sourceType === 'declared') return labels.fkDeclared
  return labels.fkInferred
}

function buildEdgeLineStyle(edge: OntologyGraphEdge) {
  if (edge.is_rejected) {
    return {
      color: '#d54941',
      width: 1.5,
      type: 'dotted' as const,
      opacity: 0.55,
    }
  }
  if (edge.source_type === 'manual') {
    return {
      color: '#0052d9',
      width: edge.is_default_join ? 3.2 : 2.2,
      type: 'solid' as const,
      opacity: 0.92,
    }
  }
  if (edge.source_type === 'declared') {
    return {
      color: '#00a870',
      width: edge.is_default_join ? 3 : 2,
      type: 'solid' as const,
      opacity: 0.85,
    }
  }
  return {
    color: '#ed7b2f',
    width: edge.is_default_join ? 2.6 : 1.6,
    type: 'dashed' as const,
    opacity: 0.82,
  }
}

export function buildOntologyGraphOption(
  graph: OntologyGraph | null | undefined,
  filters: Partial<OntologyGraphFilterOptions>,
  rawLabels?: Partial<OntologyGraphLabels>,
): EChartsCoreOption {
  const labels: OntologyGraphLabels = { ...DEFAULT_GRAPH_LABELS, ...rawLabels }
  const layoutMode: GraphLayoutMode = filters.layout === 'schema' ? 'schema' : 'force'
  const colorMode: GraphColorMode = filters.colorMode === 'certified' ? 'certified' : 'schema'

  const { nodes, edges, matchedNodeIds } = filterOntologyGraph(graph, filters)
  const schemas = Array.from(new Set(nodes.map((n) => n.schema || 'default'))).sort((a, b) =>
    a.localeCompare(b),
  )

  const categories =
    colorMode === 'certified'
      ? [
          { name: labels.certified, itemStyle: { color: '#00a870' } },
          { name: labels.draft, itemStyle: { color: '#7b8794' } },
        ]
      : schemas.map((schemaName, idx) => ({
          name: schemaName,
          itemStyle: { color: SCHEMA_PALETTE[idx % SCHEMA_PALETTE.length] },
        }))

  const schemaCategoryIdx = new Map<string, number>()
  schemas.forEach((s, idx) => schemaCategoryIdx.set(s, idx))

  const clusterPositions =
    layoutMode === 'schema' ? computeSchemaClusterPositions(nodes) : {}

  const nodeById = new Map<string, OntologyGraphNode>()
  for (const node of nodes) {
    nodeById.set(node.id, node)
  }

  const seriesNodes = nodes.map((node) => {
    const schemaKey = node.schema || 'default'
    const categoryIdx =
      colorMode === 'certified'
        ? node.description_certified
          ? 0
          : 1
        : schemaCategoryIdx.get(schemaKey) ?? 0
    const isMatched = matchedNodeIds.has(node.id)
    const pos = clusterPositions[node.id]
    const baseSize = node.is_junction_table ? 34 : 38

    return {
      id: node.id,
      name: `${node.schema}.${node.name}`,
      category: categoryIdx,
      symbol: node.is_junction_table ? 'diamond' : 'roundRect',
      symbolSize: isMatched ? baseSize + 8 : baseSize,
      ...(pos ? { x: pos.x, y: pos.y } : {}),
      itemStyle: {
        borderColor: isMatched ? '#0052d9' : '#ffffff',
        borderWidth: isMatched ? 3 : node.is_junction_table ? 2 : 1.5,
        borderType: node.is_junction_table ? 'dashed' : 'solid',
      },
      label: {
        show: true,
        position: 'bottom' as const,
        formatter: node.name,
        fontSize: 11,
        fontWeight: isMatched ? 600 : 500,
        color: '#1f2937',
      },
      graphNode: node,
    }
  })

  // Detect parallel edges between the same unordered node pair to assign clean curveness.
  const pairTotals = new Map<string, number>()
  for (const edge of edges) {
    const a = edge.source_table_id
    const b = edge.target_table_id
    const pairKey = a < b ? `${a}\x00${b}` : `${b}\x00${a}`
    pairTotals.set(pairKey, (pairTotals.get(pairKey) || 0) + 1)
  }
  const pairSeen = new Map<string, number>()

  const seriesLinks = edges.map((edge) => {
    const a = edge.source_table_id
    const b = edge.target_table_id
    const pairKey = a < b ? `${a}\x00${b}` : `${b}\x00${a}`
    const total = pairTotals.get(pairKey) || 1
    const idx = pairSeen.get(pairKey) || 0
    pairSeen.set(pairKey, idx + 1)

    let curveness = 0
    if (a === b) {
      curveness = 0.25
    } else if (total > 1) {
      const step = Math.floor(idx / 2) + 1
      curveness = idx % 2 === 0 ? step * 0.14 : -step * 0.14
    }

    const style = buildEdgeLineStyle(edge)
    return {
      id: edge.id,
      source: edge.source_table_id,
      target: edge.target_table_id,
      lineStyle: {
        ...style,
        curveness,
      },
      graphEdge: edge,
    }
  })

  return {
    tooltip: {
      trigger: 'item',
      confine: true,
      backgroundColor: '#ffffff',
      borderColor: '#e5e7eb',
      borderWidth: 1,
      textStyle: {
        color: '#111827',
        fontSize: 12,
      },
      formatter: (params: any) => {
        if (params?.dataType === 'edge' && params?.data?.graphEdge) {
          const edge = params.data.graphEdge as OntologyGraphEdge
          const srcNode = nodeById.get(edge.source_table_id)
          const dstNode = nodeById.get(edge.target_table_id)
          const srcLabel = srcNode
            ? `${srcNode.schema}.${srcNode.name}.${edge.source_column}`
            : edge.source_column
          const dstLabel = dstNode
            ? `${dstNode.schema}.${dstNode.name}.${edge.target_column}`
            : edge.target_column
          const tags: string[] = [edgeOriginLabel(edge.source_type, labels)]
          if (edge.is_default_join) tags.push(labels.defaultJoin)
          if (edge.is_data_backed) tags.push(labels.dataBacked)
          if (edge.certified) tags.push(labels.certified)
          if (edge.is_rejected) tags.push(labels.rejected)
          return [
            `<div style="max-width:340px;white-space:normal;">`,
            `<div style="font-weight:600;margin-bottom:4px;">${escapeGraphHtml(srcLabel)} -&gt; ${escapeGraphHtml(dstLabel)}</div>`,
            `<div style="color:#4b5563;">${escapeGraphHtml(tags.join(' | '))}</div>`,
            `</div>`,
          ].join('')
        }

        const node = params?.data?.graphNode as OntologyGraphNode | undefined
        if (!node) return ''
        const statusText = node.description_certified ? labels.certified : labels.draft
        const kindText = node.is_junction_table ? labels.junctionTable : labels.physicalTable
        const descText = node.description?.trim() ? node.description : labels.noDescription
        const termsText = (node.linked_terms || [])
          .map((item) => item.display_name || item.name)
          .filter(Boolean)
          .join(', ')

        const lines = [
          `<div style="max-width:340px;white-space:normal;line-height:1.5;">`,
          `<div style="font-weight:600;margin-bottom:4px;">${escapeGraphHtml(node.schema)}.${escapeGraphHtml(node.name)}</div>`,
          `<div style="color:#4b5563;margin-bottom:4px;">${escapeGraphHtml(kindText)} | ${escapeGraphHtml(statusText)} | ${escapeGraphHtml(labels.rowCount)}: ${escapeGraphHtml(node.row_count_est)} | ${escapeGraphHtml(labels.columnCount)}: ${escapeGraphHtml(node.column_count)}</div>`,
          `<div style="color:#1f2937;margin-bottom:4px;">${escapeGraphHtml(descText)}</div>`,
        ]
        if (termsText) {
          lines.push(
            `<div style="color:#4b5563;">${escapeGraphHtml(labels.linkedTerms)}: ${escapeGraphHtml(termsText)}</div>`,
          )
        }
        lines.push(`</div>`)
        return lines.join('')
      },
    },
    legend:
      categories.length > 0
        ? [
            {
              data: categories.map((c) => c.name),
              top: 8,
              left: 12,
              textStyle: { fontSize: 12, color: '#4b5563' },
            },
          ]
        : [],
    series: [
      {
        type: 'graph',
        layout: layoutMode === 'schema' ? 'none' : 'force',
        roam: true,
        draggable: true,
        edgeSymbol: ['none', 'arrow'],
        edgeSymbolSize: [4, 9],
        categories,
        data: seriesNodes,
        links: seriesLinks,
        emphasis: {
          focus: 'adjacency',
          lineStyle: {
            width: 3.5,
          },
        },
        ...(layoutMode === 'force'
          ? {
              force: {
                repulsion: 420,
                edgeLength: [110, 210],
                gravity: 0.08,
                layoutAnimation: true,
              },
            }
          : {}),
      },
    ],
  }
}

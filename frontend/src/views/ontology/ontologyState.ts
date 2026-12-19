import type {
  OntologyCatalog,
  OntologyCertifiedFilter,
  OntologyColumn,
  OntologyColumnGovernanceInput,
  OntologyCompileStage,
  OntologyCompileStatus,
  OntologyCompileStatusDTO,
  OntologyConnectionTestInput,
  OntologyDatabase,
  OntologyDatabaseCreateInput,
  OntologyDatabaseUpdateInput,
  OntologyDialect,
  OntologyGraph,
  OntologyPIIPolicy,
  OntologyPIIType,
  OntologySemanticFK,
  OntologySyncResult,
  OntologyTermDetail,
  OntologyTerms,
} from '@/types/ontology'

export const ONTOLOGY_SSL_MODES = [
  'disable',
  'prefer',
  'require',
  'verify-ca',
  'verify-full',
] as const

export const ONTOLOGY_PII_TYPES: ReadonlyArray<Exclude<OntologyPIIType, ''>> = [
  'phone',
  'email',
  'id_card',
  'bank_card',
  'ip_address',
  'secret',
  'custom',
]

export const ONTOLOGY_PII_POLICIES: ReadonlyArray<Exclude<OntologyPIIPolicy, ''>> = [
  'allow',
  'mask',
  'block',
]

export function defaultPIIPolicyForType(piiType?: OntologyPIIType | string): Exclude<OntologyPIIPolicy, ''> {
  const norm = (piiType || '').trim().toLowerCase()
  if (!norm) return 'allow'
  if (norm === 'secret') return 'block'
  return 'mask'
}

export function normalizePIIPolicy(
  policy?: OntologyPIIPolicy | string,
  piiType?: OntologyPIIType | string,
): Exclude<OntologyPIIPolicy, ''> {
  const norm = (policy || '').trim().toLowerCase()
  if (norm === 'allow' || norm === 'mask' || norm === 'block') return norm
  return defaultPIIPolicyForType(piiType)
}

export function isColumnPIISensitive(col?: { pii_type?: string; pii_policy?: string } | null): boolean {
  if (!col) return false
  const t = (col.pii_type || '').trim()
  const p = normalizePIIPolicy(col.pii_policy, t)
  return Boolean(t) || p === 'mask' || p === 'block'
}

export interface OntologyColumnEditorDraft {
  description: string
  description_certified: boolean
  is_not_useful: boolean
  pii_type: OntologyPIIType
  pii_policy: Exclude<OntologyPIIPolicy, ''>
  pii_certified: boolean
}

export function createColumnEditorDraft(
  column: Pick<
    OntologyColumn,
    'description' | 'description_certified' | 'is_not_useful' | 'pii_type' | 'pii_policy' | 'pii_certified'
  >,
): OntologyColumnEditorDraft {
  const piiType = (column.pii_type || '') as OntologyPIIType
  return {
    description: column.description || '',
    description_certified: Boolean(column.description_certified),
    is_not_useful: Boolean(column.is_not_useful),
    pii_type: piiType,
    pii_policy: normalizePIIPolicy(column.pii_policy, piiType),
    pii_certified: Boolean(column.pii_certified),
  }
}

export function buildColumnGovernancePayload(
  draft: OntologyColumnEditorDraft,
  forceCertify = false,
): OntologyColumnGovernanceInput {
  const normalizedType: OntologyPIIType =
    draft.pii_policy === 'mask' && !draft.pii_type ? 'custom' : draft.pii_type
  return {
    description: draft.description.trim(),
    description_certified: forceCertify ? true : draft.description_certified,
    is_not_useful: draft.is_not_useful,
    pii_type: normalizedType,
    pii_policy: draft.pii_policy,
    pii_certified: draft.pii_certified,
  }
}

export type OntologySSLMode = (typeof ONTOLOGY_SSL_MODES)[number]

export const COMPILE_STAGES = ['ingest', 'per_table', 'cross_table'] as const

export type CompilePipelineStage = (typeof COMPILE_STAGES)[number]

export interface OntologyFormDraft {
  name: string
  dialect: OntologyDialect
  host: string
  port: number
  database_name: string
  username: string
  password: string
  ssl_mode: string
  schema_whitelist: string[]
  chat_model_id: string
  fast_chat_model_id: string
  embedding_model_id: string
  rerank_model_id: string
  description: string
}

export function defaultPortForDialect(dialect: OntologyDialect): number {
  return dialect === 'mysql' ? 3306 : 5432
}

export function createEmptyFormDraft(): OntologyFormDraft {
  return {
    name: '',
    dialect: 'postgres',
    host: '',
    port: defaultPortForDialect('postgres'),
    database_name: '',
    username: '',
    password: '',
    ssl_mode: 'prefer',
    schema_whitelist: [],
    chat_model_id: '',
    fast_chat_model_id: '',
    embedding_model_id: '',
    rerank_model_id: '',
    description: '',
  }
}

export function formDraftFromDatabase(db: OntologyDatabase): OntologyFormDraft {
  const dialect: OntologyDialect = db.dialect === 'mysql' ? 'mysql' : 'postgres'
  return {
    name: db.name || '',
    dialect,
    host: db.host || '',
    port: db.port > 0 ? db.port : defaultPortForDialect(dialect),
    database_name: db.database_name || '',
    username: db.username || '',
    password: '',
    ssl_mode: db.ssl_mode || 'prefer',
    schema_whitelist: Array.isArray(db.schema_whitelist) ? [...db.schema_whitelist] : [],
    chat_model_id: db.chat_model_id || '',
    fast_chat_model_id: db.fast_chat_model_id || '',
    embedding_model_id: db.embedding_model_id || '',
    rerank_model_id: db.rerank_model_id || '',
    description: db.description || '',
  }
}

export function applyDialectChange(
  draft: OntologyFormDraft,
  nextDialect: OntologyDialect,
): OntologyFormDraft {
  const prevDefault = defaultPortForDialect(draft.dialect)
  const shouldUpdatePort = !draft.port || draft.port <= 0 || draft.port === prevDefault
  return {
    ...draft,
    dialect: nextDialect,
    port: shouldUpdatePort ? defaultPortForDialect(nextDialect) : draft.port,
  }
}

function validateConnectionFields(draft: OntologyFormDraft): Record<string, string> {
  const errors: Record<string, string> = {}
  if (!draft.host.trim()) {
    errors.host = 'ontology.form.errors.hostRequired'
  }
  if (!Number.isInteger(draft.port) || draft.port < 1 || draft.port > 65535) {
    errors.port = 'ontology.form.errors.portInvalid'
  }
  if (!draft.database_name.trim()) {
    errors.database_name = 'ontology.form.errors.databaseRequired'
  }
  if (!draft.username.trim()) {
    errors.username = 'ontology.form.errors.usernameRequired'
  }
  return errors
}

export function validateOntologyForm(draft: OntologyFormDraft): Record<string, string> {
  const errors: Record<string, string> = {}
  if (!draft.name.trim()) {
    errors.name = 'ontology.form.errors.nameRequired'
  }
  Object.assign(errors, validateConnectionFields(draft))
  return errors
}

function normalizeSchemaList(list: string[]): string[] {
  const seen = new Set<string>()
  const result: string[] = []
  for (const raw of list) {
    const item = raw.trim()
    if (!item || seen.has(item)) continue
    seen.add(item)
    result.push(item)
  }
  return result
}

export function buildCreatePayload(draft: OntologyFormDraft): OntologyDatabaseCreateInput {
  return {
    name: draft.name.trim(),
    dialect: draft.dialect,
    host: draft.host.trim(),
    port: draft.port || defaultPortForDialect(draft.dialect),
    database_name: draft.database_name.trim(),
    username: draft.username.trim(),
    password: draft.password,
    ssl_mode: draft.ssl_mode.trim() || 'prefer',
    schema_whitelist: normalizeSchemaList(draft.schema_whitelist),
    chat_model_id: draft.chat_model_id.trim(),
    fast_chat_model_id: draft.fast_chat_model_id.trim(),
    embedding_model_id: draft.embedding_model_id.trim(),
    rerank_model_id: draft.rerank_model_id.trim(),
    description: draft.description.trim(),
  }
}

export function buildUpdatePayload(draft: OntologyFormDraft): OntologyDatabaseUpdateInput {
  const payload: OntologyDatabaseUpdateInput = {
    name: draft.name.trim(),
    dialect: draft.dialect,
    host: draft.host.trim(),
    port: draft.port || defaultPortForDialect(draft.dialect),
    database_name: draft.database_name.trim(),
    username: draft.username.trim(),
    ssl_mode: draft.ssl_mode.trim() || 'prefer',
    schema_whitelist: normalizeSchemaList(draft.schema_whitelist),
    chat_model_id: draft.chat_model_id.trim(),
    fast_chat_model_id: draft.fast_chat_model_id.trim(),
    embedding_model_id: draft.embedding_model_id.trim(),
    rerank_model_id: draft.rerank_model_id.trim(),
    description: draft.description.trim(),
  }
  // 编辑时密码留空必须省略 password 字段，由后端保留原加密凭据。
  if (draft.password !== '') {
    payload.password = draft.password
  }
  return payload
}

export function buildConnectionTestPayload(draft: OntologyFormDraft): OntologyConnectionTestInput {
  return {
    dialect: draft.dialect,
    host: draft.host.trim(),
    port: draft.port || defaultPortForDialect(draft.dialect),
    database_name: draft.database_name.trim(),
    username: draft.username.trim(),
    password: draft.password,
    ssl_mode: draft.ssl_mode.trim() || 'prefer',
  }
}

export function resolveConnectionTestStrategy(
  draft: OntologyFormDraft,
  isEdit: boolean,
  original?: OntologyDatabase | null,
): 'saved' | 'unsaved' | 'invalid' {
  const connErrors = validateConnectionFields(draft)
  if (Object.keys(connErrors).length > 0) {
    return 'invalid'
  }
  if (isEdit && original && draft.password === '') {
    const origPort = original.port > 0 ? original.port : defaultPortForDialect(original.dialect)
    const origSSL = (original.ssl_mode || 'prefer').trim()
    const draftSSL = (draft.ssl_mode || 'prefer').trim()
    const unchanged =
      draft.dialect === original.dialect &&
      draft.host.trim() === original.host.trim() &&
      draft.port === origPort &&
      draft.database_name.trim() === original.database_name.trim() &&
      draft.username.trim() === original.username.trim() &&
      draftSSL === origSSL
    if (unchanged) {
      return 'saved'
    }
  }
  return 'unsaved'
}

export function mergeSchemaOptions(
  existingWhitelist: string[],
  discoveredSchemas: string[],
): string[] {
  return normalizeSchemaList([...discoveredSchemas, ...existingWhitelist])
}

export function filterOntologyDatabases(
  databases: OntologyDatabase[],
  keyword: string,
): OntologyDatabase[] {
  const q = keyword.trim().toLowerCase()
  if (!q) return databases
  return databases.filter((db) => {
    const haystacks = [db.name, db.host, db.database_name, db.dialect, db.description]
    return haystacks.some((val) => (val || '').toLowerCase().includes(q))
  })
}

export function isCompileActive(status?: OntologyCompileStatus | string): boolean {
  return status === 'pending' || status === 'running'
}

export function shouldPollCompileStatus(statusDTO?: OntologyCompileStatusDTO | null): boolean {
  if (!statusDTO) return false
  if (isCompileActive(statusDTO.compile_status)) return true
  if (statusDTO.latest_run && isCompileActive(statusDTO.latest_run.status)) return true
  return false
}

export function getCompileStageState(
  stage: CompilePipelineStage,
  status: OntologyCompileStatus,
  currentStage: OntologyCompileStage,
): 'wait' | 'process' | 'finish' | 'error' {
  if (status === 'succeeded') return 'finish'
  const stageIdx = COMPILE_STAGES.indexOf(stage)
  const currentIdx = COMPILE_STAGES.indexOf(currentStage as CompilePipelineStage)

  if (status === 'failed' || status === 'canceled') {
    if (currentIdx === -1) return stageIdx === 0 ? 'error' : 'wait'
    if (stageIdx < currentIdx) return 'finish'
    if (stageIdx === currentIdx) return 'error'
    return 'wait'
  }

  if (status === 'pending' || status === 'running') {
    if (currentIdx === -1) return stageIdx === 0 ? 'process' : 'wait'
    if (stageIdx < currentIdx) return 'finish'
    if (stageIdx === currentIdx) return 'process'
    return 'wait'
  }

  return 'wait'
}

export function getEffectiveCompileProgress(statusDTO?: OntologyCompileStatusDTO | null): number {
  if (!statusDTO) return 0
  if (statusDTO.compile_status === 'succeeded') return 100
  const raw = statusDTO.latest_run?.progress ?? 0
  if (raw < 0) return 0
  if (raw > 100) return 100
  return raw
}

export function formatDistinctRatio(ratio?: number | null): string {
  if (ratio === null || ratio === undefined || Number.isNaN(ratio)) return '—'
  const clamped = Math.max(0, Math.min(1, ratio))
  return `${Math.round(clamped * 100)}%`
}

export function extractSampleValues(raw: unknown, maxItems = 5): string[] {
  if (raw === null || raw === undefined) return []
  let arr: unknown[] | null = null
  if (Array.isArray(raw)) {
    arr = raw
  } else if (typeof raw === 'string') {
    const trimmed = raw.trim()
    if (!trimmed) return []
    try {
      const parsed = JSON.parse(trimmed)
      if (Array.isArray(parsed)) arr = parsed
    } catch {
      return [trimmed]
    }
  }
  if (!arr) return []
  return arr
    .filter((item) => item !== null && item !== undefined && String(item) !== '')
    .slice(0, maxItems)
    .map((item) => String(item))
}

export function findSemanticFKsForTable(
  fks: OntologySemanticFK[],
  schemaName: string,
  tableName: string,
): OntologySemanticFK[] {
  if (!tableName) return []
  return fks.filter(
    (fk) =>
      (fk.source_schema === schemaName && fk.source_table === tableName) ||
      (fk.target_schema === schemaName && fk.target_table === tableName),
  )
}

export function normalizeCertifiedFilter(val?: string | null): OntologyCertifiedFilter {
  if (val === 'certified' || val === 'draft') return val
  return 'all'
}

export function normalizeSynonymList(items: string[]): string[] {
  const seen = new Set<string>()
  const result: string[] = []
  for (const raw of items) {
    const trimmed = String(raw || '').trim()
    if (!trimmed) continue
    const lower = trimmed.toLowerCase()
    if (seen.has(lower)) continue
    seen.add(lower)
    result.push(trimmed)
  }
  return result
}

export function parseSynonymsInput(raw: string): string[] {
  if (!raw) return []
  return normalizeSynonymList(raw.split(/[,，;；\n]+/))
}

export function buildEmbeddingSyncWarning(
  sync?: OntologySyncResult | null,
  fallback = '',
): string {
  if (!sync || sync.embedding_synced !== false) return ''
  const detail = (sync.embedding_warning || '').trim()
  return detail || fallback.trim()
}

export interface OntologyGovernanceSummary {
  totalTables: number
  certifiedTables: number
  totalTerms: number
  certifiedTerms: number
  manualFKs: number
  defaultJoinFKs: number
  rejectedFKs: number
  sqlAttributesCount: number
  piiColumnsCount: number
}

export function buildGovernanceSummary(
  graph?: OntologyGraph | null,
  catalog?: OntologyCatalog | null,
  terms?: OntologyTerms | null,
): OntologyGovernanceSummary {
  const catalogTables = catalog?.schemas?.flatMap((s) => s.tables || []) || []
  const catalogPIICount = catalogTables.reduce(
    (sum, tbl) => sum + (tbl.columns || []).filter((col) => isColumnPIISensitive(col)).length,
    0,
  )

  if (graph?.stats) {
    const defaultJoinFKs = (graph.edges || []).filter((e) => e.is_default_join && !e.is_rejected).length
    return {
      totalTables: graph.stats.total_tables ?? 0,
      certifiedTables: graph.stats.certified_tables ?? 0,
      totalTerms: graph.stats.total_terms ?? 0,
      certifiedTerms: graph.stats.certified_terms ?? 0,
      manualFKs: graph.stats.manual_fks ?? 0,
      defaultJoinFKs,
      rejectedFKs: graph.stats.rejected_fks ?? 0,
      sqlAttributesCount: graph.stats.sql_attributes_count ?? 0,
      piiColumnsCount:
        typeof graph.stats.pii_columns_count === 'number'
          ? graph.stats.pii_columns_count
          : catalogPIICount,
    }
  }

  const tables = catalogTables
  const fks = terms?.semantic_fks || []
  const sqlAttrsCount = (terms?.terms || []).reduce(
    (sum, t) => sum + (t.sql_attributes?.length || 0),
    0,
  )

  return {
    totalTables: catalog?.total_tables ?? tables.length,
    certifiedTables: tables.filter((t) => t.description_certified).length,
    totalTerms: terms?.total_terms ?? (terms?.terms?.length || 0),
    certifiedTerms: (terms?.terms || []).filter((t) => t.certified).length,
    manualFKs: fks.filter((f) => f.source_type === 'manual' && !f.is_rejected).length,
    defaultJoinFKs: fks.filter((f) => f.is_default_join && !f.is_rejected).length,
    rejectedFKs: fks.filter((f) => f.is_rejected).length,
    sqlAttributesCount: sqlAttrsCount,
    piiColumnsCount: catalogPIICount,
  }
}

export interface CatalogColumnOption {
  id: string
  name: string
  dataType: string
  isPrimaryKey: boolean
  isNotUseful: boolean
}

export interface CatalogTableSelectorOption {
  tableId: string
  schemaName: string
  tableName: string
  fullName: string
  columns: CatalogColumnOption[]
}

export function buildCatalogColumnOptions(
  catalog?: OntologyCatalog | null,
): CatalogTableSelectorOption[] {
  if (!catalog?.schemas?.length) return []
  const options: CatalogTableSelectorOption[] = []
  for (const schema of catalog.schemas) {
    for (const table of schema.tables || []) {
      const schemaName = table.schema_name || schema.name
      const pkSet = new Set(Array.isArray(table.pk) ? table.pk : [])
      const columns: CatalogColumnOption[] = [...(table.columns || [])]
        .sort((a, b) => a.ordinal_position - b.ordinal_position || a.name.localeCompare(b.name))
        .map((col) => ({
          id: col.id,
          name: col.name,
          dataType: col.data_type,
          isPrimaryKey: pkSet.has(col.name),
          isNotUseful: col.is_not_useful,
        }))
      options.push({
        tableId: table.id,
        schemaName,
        tableName: table.name,
        fullName: `${schemaName}.${table.name}`,
        columns,
      })
    }
  }
  return options.sort((a, b) => a.fullName.localeCompare(b.fullName))
}

export function validateManualFKSelection(
  sourceColumnId: string,
  targetColumnId: string,
): 'sourceRequired' | 'targetRequired' | 'sameColumn' | null {
  const src = sourceColumnId.trim()
  const dst = targetColumnId.trim()
  if (!src) return 'sourceRequired'
  if (!dst) return 'targetRequired'
  if (src === dst) return 'sameColumn'
  return null
}

export function validateTermFamilyForm(input: {
  name: string
  term_ids: string[]
}): Record<string, string> {
  const errors: Record<string, string> = {}
  if (!input.name.trim()) {
    errors.name = 'ontology.governance.familyErrors.nameRequired'
  }
  const uniqueIds = new Set((input.term_ids || []).map((id) => id.trim()).filter(Boolean))
  if (uniqueIds.size === 0) {
    errors.term_ids = 'ontology.governance.familyErrors.termsRequired'
  }
  return errors
}

export function validateSQLAttributeForm(input: {
  term_id: string
  name: string
  sql_expression: string
}): Record<string, string> {
  const errors: Record<string, string> = {}
  if (!input.term_id.trim()) {
    errors.term_id = 'ontology.sqlAttr.errors.termRequired'
  }
  if (!input.name.trim()) {
    errors.name = 'ontology.sqlAttr.errors.nameRequired'
  }
  if (!input.sql_expression.trim()) {
    errors.sql_expression = 'ontology.sqlAttr.errors.sqlRequired'
  }
  return errors
}

export function formatPreviewCellValue(value: unknown): string {
  if (value === null || value === undefined) return 'NULL'
  if (typeof value === 'object') {
    try {
      return JSON.stringify(value)
    } catch {
      return String(value)
    }
  }
  return String(value)
}

export function filterSemanticFKsByRejected(
  fks: OntologySemanticFK[],
  showRejected: boolean,
): OntologySemanticFK[] {
  if (showRejected) return fks
  return fks.filter((fk) => !fk.is_rejected)
}

export const ONTOLOGY_SELECTOR_PAGE_SIZE = 200
export const ONTOLOGY_SELECTOR_MAX_PAGES = 25

export interface PaginatedCollectResult<TItem> {
  items: TItem[]
  total: number
  hasMore: boolean
  loadedPages: number
}

export async function collectPaginatedPages<TPage, TItem>(
  fetchPage: (page: number, pageSize: number) => Promise<TPage>,
  extractPage: (res: TPage) => { items: TItem[]; total: number },
  options?: {
    pageSize?: number
    maxPages?: number
    shouldContinue?: () => boolean
  },
): Promise<PaginatedCollectResult<TItem>> {
  const pageSize = options?.pageSize ?? ONTOLOGY_SELECTOR_PAGE_SIZE
  const maxPages = options?.maxPages ?? ONTOLOGY_SELECTOR_MAX_PAGES
  const shouldContinue = options?.shouldContinue

  const items: TItem[] = []
  let total = 0
  let loadedPages = 0
  let lastPageCount = 0

  for (let page = 1; page <= maxPages; page++) {
    if (shouldContinue && !shouldContinue()) {
      break
    }
    const res = await fetchPage(page, pageSize)
    if (shouldContinue && !shouldContinue()) {
      break
    }
    loadedPages = page
    const extracted = extractPage(res)
    const pageItems = Array.isArray(extracted.items) ? extracted.items : []
    total = Math.max(total, extracted.total || 0)
    lastPageCount = pageItems.length
    if (pageItems.length === 0) {
      break
    }
    items.push(...pageItems)
    if (total > 0 && items.length >= total) {
      break
    }
    if (total === 0 && pageItems.length < pageSize) {
      break
    }
  }

  const resolvedTotal = Math.max(total, items.length)
  const hasMore = loadedPages >= maxPages && lastPageCount > 0 && items.length < resolvedTotal
  return {
    items,
    total: resolvedTotal,
    hasMore,
    loadedPages,
  }
}

export function mergeCatalogTableOptions(
  existing: CatalogTableSelectorOption[],
  incoming: CatalogTableSelectorOption[],
): CatalogTableSelectorOption[] {
  const map = new Map<string, CatalogTableSelectorOption>()
  for (const item of existing) {
    map.set(item.tableId, item)
  }
  for (const item of incoming) {
    map.set(item.tableId, item)
  }
  return Array.from(map.values()).sort((a, b) => a.fullName.localeCompare(b.fullName))
}

export function mergeOntologyTerms(
  existing: OntologyTermDetail[],
  incoming: OntologyTermDetail[],
): OntologyTermDetail[] {
  const map = new Map<string, OntologyTermDetail>()
  for (const item of existing) {
    map.set(item.id, item)
  }
  for (const item of incoming) {
    map.set(item.id, item)
  }
  return Array.from(map.values()).sort((a, b) => {
    const labelA = a.display_name || a.name || a.id
    const labelB = b.display_name || b.name || b.id
    const cmp = labelA.localeCompare(labelB)
    return cmp !== 0 ? cmp : a.id.localeCompare(b.id)
  })
}

export interface OntologySelectOption {
  label: string
  value: string
}

export function ensureSelectedTermOption(
  options: OntologySelectOption[],
  termId?: string | null,
  fallbackLabel?: string | null,
): OntologySelectOption[] {
  const id = (termId || '').trim()
  if (!id || options.some((opt) => opt.value === id)) {
    return options
  }
  const label = (fallbackLabel || '').trim() || id
  return [{ label, value: id }, ...options]
}

export function filterSelectOptionsWithSelected(
  options: OntologySelectOption[],
  keyword: string,
  selectedValues?: string | string[] | null,
  remoteMatchedIds?: ReadonlySet<string>,
): OntologySelectOption[] {
  const kw = (keyword || '').trim().toLowerCase()
  if (!kw) {
    return options
  }
  const selectedSet = new Set<string>(
    Array.isArray(selectedValues)
      ? selectedValues.filter((v): v is string => typeof v === 'string' && v !== '')
      : selectedValues
        ? [selectedValues]
        : [],
  )
  return options.filter(
    (opt) =>
      opt.label.toLowerCase().includes(kw) ||
      selectedSet.has(opt.value) ||
      Boolean(remoteMatchedIds?.has(opt.value)),
  )
}

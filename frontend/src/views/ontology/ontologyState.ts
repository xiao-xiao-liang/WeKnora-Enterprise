import type {
  OntologyCompileStage,
  OntologyCompileStatus,
  OntologyCompileStatusDTO,
  OntologyConnectionTestInput,
  OntologyDatabase,
  OntologyDatabaseCreateInput,
  OntologyDatabaseUpdateInput,
  OntologyDialect,
  OntologySemanticFK,
} from '@/types/ontology'

export const ONTOLOGY_SSL_MODES = [
  'disable',
  'prefer',
  'require',
  'verify-ca',
  'verify-full',
] as const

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
  embedding_model_id: string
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
    embedding_model_id: '',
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
    embedding_model_id: db.embedding_model_id || '',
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
    embedding_model_id: draft.embedding_model_id.trim(),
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
    embedding_model_id: draft.embedding_model_id.trim(),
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

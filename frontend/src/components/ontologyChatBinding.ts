import type { OntologyDatabase } from '../types/ontology'

const BUILTIN_DATA_ONTOLOGY_ID = 'builtin-data-ontology'

export interface EffectiveOntologyBinding {
  ids: string[]
  source: 'override' | 'agent' | 'none'
}

function normalizeIds(ids: readonly string[] | null | undefined): string[] {
  if (!Array.isArray(ids) || ids.length === 0) return []
  const seen = new Set<string>()
  const out: string[] = []
  for (const raw of ids) {
    const id = typeof raw === 'string' ? raw.trim() : ''
    if (!id || seen.has(id)) continue
    seen.add(id)
    out.push(id)
  }
  return out
}

/**
 * Whether the ontology database selector button and chips can be shown/used.
 * Shared agents (`isSharedAgent=true`) must NOT attach external ontology databases
 * because the backend rejects shared-agent requests containing `ontology_database_ids`.
 */
export function canSelectOntologyDatabases(params: {
  embeddedMode: boolean
  ontologySupported: boolean
  isAgentStreamMode: boolean
  isSharedAgent: boolean
}): boolean {
  return !params.embeddedMode && params.ontologySupported && params.isAgentStreamMode && !params.isSharedAgent
}

/**
 * Filter outbound request `ontology_database_ids`: shared agents must never send any DB IDs.
 */
export function resolveRequestOntologyDatabaseIds(
  selectedIds: readonly string[] | null | undefined,
  isSharedAgent: boolean,
): string[] {
  if (isSharedAgent) return []
  return normalizeIds(selectedIds)
}

/**
 * Resolve the effective ontology databases for the current chat turn.
 * Matches backend merge semantics in `session_agent_qa.go`:
 * - Shared agents never use owner defaults OR user-selected ontology databases.
 * - Explicit per-turn selection overrides owned/builtin agent defaults.
 * - Otherwise an owned/builtin agent falls back to `config.ontology_database_ids`.
 */
export function resolveEffectiveOntologyDatabaseIds(
  selectedIds: readonly string[] | null | undefined,
  agentConfigDbIds: readonly string[] | null | undefined,
  isSharedAgent: boolean,
): EffectiveOntologyBinding {
  if (isSharedAgent) {
    return { ids: [], source: 'none' }
  }
  const override = normalizeIds(selectedIds)
  if (override.length > 0) {
    return { ids: override, source: 'override' }
  }
  const inherited = normalizeIds(agentConfigDbIds)
  if (inherited.length > 0) {
    return { ids: inherited, source: 'agent' }
  }
  return { ids: [], source: 'none' }
}

export function toggleEffectiveOntologyDatabase(
  currentSelected: readonly string[] | null | undefined,
  agentConfigDbIds: readonly string[] | null | undefined,
  isSharedAgent: boolean,
  targetId: string,
): string[] {
  if (isSharedAgent) return []
  const id = targetId.trim()
  if (!id) return normalizeIds(currentSelected)
  const effective = resolveEffectiveOntologyDatabaseIds(
    currentSelected,
    agentConfigDbIds,
    isSharedAgent,
  )
  const base = effective.ids
  if (base.includes(id)) {
    return base.filter((item) => item !== id)
  }
  return [...base, id]
}

export function shouldShowBuiltinOntologyGuide(params: {
  ontologySupported: boolean
  agentId?: string | null
  effectiveDbIds: readonly string[]
  isSharedAgent?: boolean
}): boolean {
  if (!params.ontologySupported || params.isSharedAgent) return false
  if (params.agentId !== BUILTIN_DATA_ONTOLOGY_ID) return false
  return params.effectiveDbIds.length === 0
}

export function filterSelectableOntologyDatabases(
  databases: readonly OntologyDatabase[],
  keyword: string,
): OntologyDatabase[] {
  const q = keyword.trim().toLowerCase()
  if (!q) return [...databases]
  return databases.filter((db) =>
    [db.name, db.database_name, db.host, db.dialect, db.description].some((v) =>
      (v || '').toLowerCase().includes(q),
    ),
  )
}

import { get, post, put, del } from '@/utils/request'
import type {
  OntologyApiResponse,
  OntologyCatalog,
  OntologyCatalogQuery,
  OntologyCompilationRun,
  OntologyCompileMode,
  OntologyCompileStatusDTO,
  OntologyConnectionTestInput,
  OntologyConnectionTestResult,
  OntologyDatabase,
  OntologyDatabaseCreateInput,
  OntologyDatabaseUpdateInput,
  OntologyMessageResponse,
  OntologyRemoteSchemasResult,
  OntologyTerms,
  OntologyTermsQuery,
} from '@/types/ontology'

export * from '@/types/ontology'

const BASE_PATH = '/api/v1/ontology/databases'
const CONNECTION_PROBE_TIMEOUT_MS = 60000

export function listOntologyDatabases() {
  return get<OntologyApiResponse<OntologyDatabase[]>>(BASE_PATH)
}

export function createOntologyDatabase(payload: OntologyDatabaseCreateInput) {
  return post<OntologyApiResponse<OntologyDatabase>>(BASE_PATH, payload)
}

export function getOntologyDatabase(id: string) {
  return get<OntologyApiResponse<OntologyDatabase>>(`${BASE_PATH}/${encodeURIComponent(id)}`)
}

export function updateOntologyDatabase(id: string, payload: OntologyDatabaseUpdateInput) {
  return put<OntologyApiResponse<OntologyDatabase>>(`${BASE_PATH}/${encodeURIComponent(id)}`, payload)
}

export function deleteOntologyDatabase(id: string) {
  return del<OntologyMessageResponse>(`${BASE_PATH}/${encodeURIComponent(id)}`)
}

export function testOntologyConnection(payload: OntologyConnectionTestInput) {
  return post<OntologyApiResponse<OntologyConnectionTestResult>>(
    `${BASE_PATH}/test`,
    payload,
    { timeout: CONNECTION_PROBE_TIMEOUT_MS },
  )
}

export function testSavedOntologyConnection(id: string) {
  return post<OntologyApiResponse<OntologyConnectionTestResult>>(
    `${BASE_PATH}/${encodeURIComponent(id)}/test`,
    {},
    { timeout: CONNECTION_PROBE_TIMEOUT_MS },
  )
}

export function listOntologyRemoteSchemas(id: string) {
  return get<OntologyApiResponse<OntologyRemoteSchemasResult>>(
    `${BASE_PATH}/${encodeURIComponent(id)}/schemas`,
    { timeout: CONNECTION_PROBE_TIMEOUT_MS },
  )
}

export function triggerOntologyCompile(id: string, mode: OntologyCompileMode = 'incremental') {
  return post<OntologyApiResponse<OntologyCompilationRun>>(
    `${BASE_PATH}/${encodeURIComponent(id)}/compile`,
    { mode },
  )
}

export function getOntologyCompileStatus(id: string) {
  return get<OntologyApiResponse<OntologyCompileStatusDTO>>(
    `${BASE_PATH}/${encodeURIComponent(id)}/compile/status`,
  )
}

export function getOntologyCatalog(id: string, query?: OntologyCatalogQuery) {
  const params: Record<string, string | number> = {}
  if (query?.schema) params.schema = query.schema
  if (query?.search) params.search = query.search
  if (query?.page != null) params.page = query.page
  if (query?.page_size != null) params.page_size = query.page_size
  return get<OntologyApiResponse<OntologyCatalog>>(
    `${BASE_PATH}/${encodeURIComponent(id)}/catalog`,
    { params },
  )
}

export function getOntologyTerms(id: string, query?: OntologyTermsQuery) {
  const params: Record<string, string | number> = {}
  if (query?.search) params.search = query.search
  if (query?.page != null) params.page = query.page
  if (query?.page_size != null) params.page_size = query.page_size
  return get<OntologyApiResponse<OntologyTerms>>(
    `${BASE_PATH}/${encodeURIComponent(id)}/terms`,
    { params },
  )
}

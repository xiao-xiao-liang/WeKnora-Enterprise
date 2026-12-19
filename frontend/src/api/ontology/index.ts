import { get, post, put, del } from '@/utils/request'
import type {
  OntologyApiResponse,
  OntologyCatalog,
  OntologyCatalogQuery,
  OntologyCheckAnswerableInput,
  OntologyCheckAnswerableResult,
  OntologyColumnAttributeGovernanceInput,
  OntologyColumnAttributeGovernanceResult,
  OntologyColumnGovernanceInput,
  OntologyColumnGovernanceResult,
  OntologyCompilationRun,
  OntologyCompileMode,
  OntologyCompileStatusDTO,
  OntologyConnectionTestInput,
  OntologyConnectionTestResult,
  OntologyDatabase,
  OntologyDatabaseCreateInput,
  OntologyDatabaseUpdateInput,
  OntologyGraph,
  OntologyMessageResponse,
  OntologyMultiCheckAnswerableInput,
  OntologyRemoteSchemasResult,
  OntologySQLAttributeCreateInput,
  OntologySQLAttributeMutationResult,
  OntologySQLAttributesQuery,
  OntologySQLAttributesResponse,
  OntologySQLAttributeUpdateInput,
  OntologySQLAttributeValidateInput,
  OntologySQLAttributeValidateResult,
  OntologySemanticFK,
  OntologySemanticFKCreateInput,
  OntologySemanticFKDeleteResult,
  OntologySemanticFKUpdateInput,
  OntologySyncResult,
  OntologyTableGovernanceInput,
  OntologyTableGovernanceResult,
  OntologyTermFamily,
  OntologyTermFamilyCreateInput,
  OntologyTermFamilyUpdateInput,
  OntologyTermGovernanceInput,
  OntologyTermGovernanceResult,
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
  if (query?.certified && query.certified !== 'all') params.certified = query.certified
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
  if (query?.certified && query.certified !== 'all') params.certified = query.certified
  if (query?.page != null) params.page = query.page
  if (query?.page_size != null) params.page_size = query.page_size
  return get<OntologyApiResponse<OntologyTerms>>(
    `${BASE_PATH}/${encodeURIComponent(id)}/terms`,
    { params },
  )
}

export function updateOntologyTable(
  databaseId: string,
  tableId: string,
  payload: OntologyTableGovernanceInput,
) {
  return put<OntologyApiResponse<OntologyTableGovernanceResult>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/tables/${encodeURIComponent(tableId)}`,
    payload,
  )
}

export function updateOntologyColumn(
  databaseId: string,
  columnId: string,
  payload: OntologyColumnGovernanceInput,
) {
  return put<OntologyApiResponse<OntologyColumnGovernanceResult>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/columns/${encodeURIComponent(columnId)}`,
    payload,
  )
}

export function updateOntologyTerm(
  databaseId: string,
  termId: string,
  payload: OntologyTermGovernanceInput,
) {
  return put<OntologyApiResponse<OntologyTermGovernanceResult>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/terms/${encodeURIComponent(termId)}`,
    payload,
  )
}

export function updateOntologyColumnAttribute(
  databaseId: string,
  attrId: string,
  payload: OntologyColumnAttributeGovernanceInput,
) {
  return put<OntologyApiResponse<OntologyColumnAttributeGovernanceResult>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/column-attributes/${encodeURIComponent(attrId)}`,
    payload,
  )
}

export function createOntologySemanticFK(
  databaseId: string,
  payload: OntologySemanticFKCreateInput,
) {
  return post<OntologyApiResponse<OntologySemanticFK>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/semantic-fks`,
    payload,
    payload.verify_join ? { timeout: CONNECTION_PROBE_TIMEOUT_MS } : undefined,
  )
}

export function updateOntologySemanticFK(
  databaseId: string,
  fkId: string,
  payload: OntologySemanticFKUpdateInput,
) {
  return put<OntologyApiResponse<OntologySemanticFK>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/semantic-fks/${encodeURIComponent(fkId)}`,
    payload,
  )
}

export function deleteOntologySemanticFK(databaseId: string, fkId: string) {
  return del<OntologyApiResponse<OntologySemanticFKDeleteResult>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/semantic-fks/${encodeURIComponent(fkId)}`,
  )
}

export function createOntologyTermFamily(
  databaseId: string,
  payload: OntologyTermFamilyCreateInput,
) {
  return post<OntologyApiResponse<OntologyTermFamily>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/term-families`,
    payload,
  )
}

export function updateOntologyTermFamily(
  databaseId: string,
  familyId: string,
  payload: OntologyTermFamilyUpdateInput,
) {
  return put<OntologyApiResponse<OntologyTermFamily>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/term-families/${encodeURIComponent(familyId)}`,
    payload,
  )
}

export function deleteOntologyTermFamily(databaseId: string, familyId: string) {
  return del<OntologyMessageResponse>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/term-families/${encodeURIComponent(familyId)}`,
  )
}

export function listOntologySQLAttributes(
  databaseId: string,
  query?: OntologySQLAttributesQuery,
) {
  const params: Record<string, string | number> = {}
  if (query?.term_id) params.term_id = query.term_id
  if (query?.certified && query.certified !== 'all') params.certified = query.certified
  if (query?.search) params.search = query.search
  if (query?.page != null) params.page = query.page
  if (query?.page_size != null) params.page_size = query.page_size
  return get<OntologyApiResponse<OntologySQLAttributesResponse>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/sql-attributes`,
    { params },
  )
}

export function createOntologySQLAttribute(
  databaseId: string,
  payload: OntologySQLAttributeCreateInput,
) {
  return post<OntologyApiResponse<OntologySQLAttributeMutationResult>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/sql-attributes`,
    payload,
  )
}

export function updateOntologySQLAttribute(
  databaseId: string,
  attrId: string,
  payload: OntologySQLAttributeUpdateInput,
) {
  return put<OntologyApiResponse<OntologySQLAttributeMutationResult>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/sql-attributes/${encodeURIComponent(attrId)}`,
    payload,
  )
}

export function deleteOntologySQLAttribute(databaseId: string, attrId: string) {
  return del<OntologyApiResponse<OntologySyncResult>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/sql-attributes/${encodeURIComponent(attrId)}`,
  )
}

export function validateOntologySQLAttribute(
  databaseId: string,
  payload: OntologySQLAttributeValidateInput,
) {
  return post<OntologyApiResponse<OntologySQLAttributeValidateResult>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/sql-attributes/validate`,
    payload,
    { timeout: CONNECTION_PROBE_TIMEOUT_MS },
  )
}

export function getOntologyGraph(databaseId: string) {
  return get<OntologyApiResponse<OntologyGraph>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/graph`,
  )
}

export function checkOntologyAnswerable(
  databaseId: string,
  payload: OntologyCheckAnswerableInput,
) {
  return post<OntologyApiResponse<OntologyCheckAnswerableResult>>(
    `${BASE_PATH}/${encodeURIComponent(databaseId)}/check-answerable`,
    payload,
  )
}

export function checkOntologyAnswerableMulti(
  payload: OntologyMultiCheckAnswerableInput,
) {
  return post<OntologyApiResponse<OntologyCheckAnswerableResult>>(
    '/api/v1/ontology/check-answerable',
    payload,
  )
}

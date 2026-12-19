export type OntologyDialect = 'postgres' | 'mysql'

export type OntologyCompileStatus =
  | 'idle'
  | 'pending'
  | 'running'
  | 'succeeded'
  | 'failed'
  | 'canceled'

export type OntologyCompileMode = 'incremental' | 'full'

export type OntologyCompileStage = '' | 'ingest' | 'per_table' | 'cross_table'

export type OntologyTermGenerationStatus = 'generated' | 'fallback'

export type OntologyFKSourceType = 'declared' | 'inferred' | 'manual'

export type OntologyCertifiedFilter = 'all' | 'certified' | 'draft'

export type OntologyPIIType =
  | ''
  | 'phone'
  | 'email'
  | 'id_card'
  | 'bank_card'
  | 'ip_address'
  | 'secret'
  | 'custom'

export type OntologyPIIPolicy = '' | 'allow' | 'mask' | 'block'

export type OntologyAnswerableStatus = 'answerable' | 'partial' | 'unanswerable'

export interface OntologyApiResponse<T> {
  success: boolean
  data: T
  message?: string
}

export interface OntologyMessageResponse {
  success: boolean
  message: string
}

export interface OntologyDatabase {
  id: string
  tenant_id: number
  name: string
  dialect: OntologyDialect
  host: string
  port: number
  database_name: string
  username: string
  has_password: boolean
  ssl_mode: string
  schema_whitelist: string[]
  chat_model_id: string
  fast_chat_model_id?: string
  embedding_model_id: string
  rerank_model_id?: string
  description: string
  compile_status: OntologyCompileStatus
  last_compiled_at?: string | null
  created_by: string
  created_at: string
  updated_at: string
}

export interface OntologyDatabaseCreateInput {
  name: string
  dialect: OntologyDialect
  host: string
  port: number
  database_name: string
  username: string
  password: string
  ssl_mode?: string
  schema_whitelist?: string[]
  chat_model_id?: string
  fast_chat_model_id?: string
  embedding_model_id?: string
  rerank_model_id?: string
  description?: string
}

export interface OntologyDatabaseUpdateInput {
  name?: string
  dialect?: OntologyDialect
  host?: string
  port?: number
  database_name?: string
  username?: string
  password?: string
  ssl_mode?: string
  schema_whitelist?: string[]
  chat_model_id?: string
  fast_chat_model_id?: string
  embedding_model_id?: string
  rerank_model_id?: string
  description?: string
}

export interface OntologyConnectionTestInput {
  dialect: OntologyDialect
  host: string
  port: number
  database_name: string
  username: string
  password: string
  ssl_mode?: string
}

export interface OntologyConnectionTestResult {
  ok: boolean
  latency_ms: number
  schemas?: string[]
  message: string
}

export interface OntologyRemoteSchemasResult {
  schemas: string[]
}

export interface OntologyCompilationRun {
  id: string
  tenant_id: number
  database_id: string
  mode: OntologyCompileMode
  status: OntologyCompileStatus
  stage: OntologyCompileStage
  progress: number
  error_message: string
  stats?: Record<string, any>
  started_at?: string | null
  finished_at?: string | null
  created_at: string
  updated_at: string
}

export interface OntologyCompileStatusDTO {
  database_id: string
  compile_status: OntologyCompileStatus
  last_compiled_at?: string | null
  latest_run?: OntologyCompilationRun | null
  recent_runs: OntologyCompilationRun[]
}

export interface OntologyColumn {
  id: string
  tenant_id: number
  database_id: string
  table_id: string
  name: string
  data_type: string
  is_nullable?: boolean | null
  ordinal_position: number
  sample_values?: unknown
  distinct_values?: unknown
  format: string
  is_unique?: boolean | null
  distinct_ratio?: number | null
  is_not_useful: boolean
  description: string
  description_certified: boolean
  pii_type?: OntologyPIIType
  pii_policy?: OntologyPIIPolicy
  pii_certified?: boolean
  created_at: string
  updated_at: string
}

export interface OntologyCatalogQuery {
  schema?: string
  search?: string
  certified?: OntologyCertifiedFilter
  page?: number
  page_size?: number
}

export interface OntologyCatalogTable {
  id: string
  schema_id: string
  schema_name: string
  name: string
  table_type: string
  pk: string[]
  is_junction_table: boolean
  row_count_est: number
  description: string
  description_certified: boolean
  columns: OntologyColumn[]
}

export interface OntologyCatalogSchema {
  id: string
  name: string
  description: string
  table_count: number
  tables: OntologyCatalogTable[]
}

export interface OntologyCatalog {
  database_id: string
  total_schemas: number
  total_tables: number
  page: number
  page_size: number
  schemas: OntologyCatalogSchema[]
}

export interface OntologyTermsQuery {
  search?: string
  certified?: OntologyCertifiedFilter
  page?: number
  page_size?: number
}

export interface OntologyTermTableRef {
  table_id: string
  schema_name: string
  table_name: string
  is_junction_table: boolean
}

export interface OntologyColumnAttribute {
  id: string
  term_id: string
  column_id: string
  table_id: string
  schema_name: string
  table_name: string
  column_name: string
  data_type: string
  name: string
  description: string
  certified: boolean
}

export interface OntologyTermDetail {
  id: string
  name: string
  display_name: string
  description: string
  synonyms: string[]
  generation_status: OntologyTermGenerationStatus
  certified: boolean
  tables: OntologyTermTableRef[]
  attributes: OntologyColumnAttribute[]
  sql_attributes?: OntologySQLAttribute[]
}

export interface OntologyTermFamily {
  id: string
  tenant_id: number
  database_id: string
  name: string
  pattern: string
  term_ids: string[]
  certified: boolean
  created_at: string
  updated_at: string
}

export interface OntologySemanticFK {
  id: string
  source_column_id: string
  source_schema: string
  source_table: string
  source_column: string
  target_column_id: string
  target_schema: string
  target_table: string
  target_column: string
  source_type: OntologyFKSourceType
  is_data_backed: boolean
  is_default_join: boolean
  certified: boolean
  is_rejected: boolean
}

export interface OntologyTerms {
  database_id: string
  total_terms: number
  page: number
  page_size: number
  terms: OntologyTermDetail[]
  term_families: OntologyTermFamily[]
  semantic_fks: OntologySemanticFK[]
}

export interface OntologySyncResult {
  embedding_synced: boolean
  embedding_warning?: string
}

export interface OntologyTableRecord {
  id: string
  tenant_id?: number
  database_id?: string
  schema_id?: string
  name: string
  table_type?: string
  pk?: string[]
  is_junction_table: boolean
  row_count_est?: number
  description: string
  description_certified: boolean
  updated_at?: string
}

export interface OntologyTableGovernanceInput {
  description?: string
  description_certified?: boolean
  is_junction_table?: boolean
}

export interface OntologyTableGovernanceResult extends OntologySyncResult {
  table: OntologyTableRecord
}

export interface OntologyColumnGovernanceInput {
  description?: string
  description_certified?: boolean
  is_not_useful?: boolean
  pii_type?: OntologyPIIType
  pii_policy?: OntologyPIIPolicy
  pii_certified?: boolean
}

export interface OntologyColumnGovernanceResult extends OntologySyncResult {
  column: OntologyColumn
}

export interface OntologyTermRecord {
  id: string
  name: string
  display_name: string
  description: string
  synonyms: string[]
  generation_status?: OntologyTermGenerationStatus
  certified: boolean
  updated_at?: string
}

export interface OntologyTermGovernanceInput {
  display_name?: string
  description?: string
  synonyms?: string[]
  certified?: boolean
}

export interface OntologyTermGovernanceResult extends OntologySyncResult {
  term: OntologyTermRecord
}

export interface OntologyColumnAttributeRecord {
  id: string
  term_id: string
  column_id: string
  name: string
  description: string
  certified: boolean
  updated_at?: string
}

export interface OntologyColumnAttributeGovernanceInput {
  name?: string
  description?: string
  certified?: boolean
}

export interface OntologyColumnAttributeGovernanceResult extends OntologySyncResult {
  attribute: OntologyColumnAttributeRecord
}

export interface OntologySemanticFKCreateInput {
  source_column_id: string
  target_column_id: string
  is_default_join?: boolean
  certified?: boolean
  verify_join?: boolean
}

export interface OntologySemanticFKUpdateInput {
  is_default_join?: boolean
  certified?: boolean
  is_rejected?: boolean
}

export interface OntologySemanticFKDeleteResult {
  deleted: boolean
  soft_rejected: boolean
  semantic_fk?: OntologySemanticFK | null
}

export interface OntologyTermFamilyCreateInput {
  name: string
  pattern?: string
  term_ids: string[]
  certified?: boolean
}

export interface OntologyTermFamilyUpdateInput {
  name?: string
  pattern?: string
  term_ids?: string[]
  certified?: boolean
}

export interface OntologySQLAttribute {
  id: string
  tenant_id?: number
  database_id: string
  term_id: string
  term_name: string
  name: string
  description: string
  sql_expression: string
  certified: boolean
  created_at: string
  updated_at: string
}

export interface OntologySQLAttributesQuery {
  term_id?: string
  certified?: OntologyCertifiedFilter
  search?: string
  page?: number
  page_size?: number
}

export interface OntologySQLAttributesResponse {
  database_id: string
  total: number
  page: number
  page_size: number
  items: OntologySQLAttribute[]
}

export interface OntologySQLAttributeCreateInput {
  term_id: string
  name: string
  description?: string
  sql_expression: string
  certified?: boolean
}

export interface OntologySQLAttributeUpdateInput {
  term_id?: string
  name?: string
  description?: string
  sql_expression?: string
  certified?: boolean
}

export interface OntologySQLAttributeMutationResult extends OntologySyncResult {
  sql_attribute: OntologySQLAttribute
}

export interface OntologySQLAttributeValidateInput {
  term_id?: string
  sql_expression: string
  dry_run?: boolean
}

export interface OntologySQLAttributeValidateResult {
  valid: boolean
  mode: string
  referenced_tables: string[]
  referenced_columns: string[]
  errors: string[]
  preview_columns?: string[]
  preview_rows?: Record<string, unknown>[]
  truncated: boolean
  latency_ms: number
}

export interface OntologyGraphTermRef {
  id: string
  name: string
  display_name: string
  certified: boolean
}

export interface OntologyGraphNode {
  id: string
  schema: string
  name: string
  table_type: string
  is_junction_table: boolean
  row_count_est: number
  description: string
  description_certified: boolean
  column_count: number
  linked_terms: OntologyGraphTermRef[]
  family_ids: string[]
}

export interface OntologyGraphEdge {
  id: string
  source_table_id: string
  source_column_id: string
  source_column: string
  target_table_id: string
  target_column_id: string
  target_column: string
  source_type: OntologyFKSourceType
  is_data_backed: boolean
  is_default_join: boolean
  certified: boolean
  is_rejected: boolean
}

export interface OntologyGraphStats {
  total_tables: number
  certified_tables: number
  total_terms: number
  certified_terms: number
  manual_fks: number
  rejected_fks: number
  sql_attributes_count: number
  pii_columns_count?: number
}

export interface OntologyGraph {
  database_id: string
  nodes: OntologyGraphNode[]
  edges: OntologyGraphEdge[]
  families: OntologyTermFamily[]
  stats: OntologyGraphStats
}

export interface OntologyCheckAnswerableInput {
  question: string
  use_llm?: boolean
}

export interface OntologyMultiCheckAnswerableInput {
  database_ids: string[]
  question: string
  use_llm?: boolean
}

export interface OntologyAnswerableTerm {
  database_id: string
  term_id: string
  name: string
  display_name?: string
  certified: boolean
  score: number
}

export interface OntologyAnswerableTable {
  database_id: string
  table_id: string
  schema_name?: string
  table_name: string
  score: number
}

export interface OntologyAnswerableMetric {
  database_id: string
  attribute_id: string
  name: string
  term_name?: string
  certified: boolean
  score: number
}

export interface OntologyAnswerableBlockedColumn {
  database_id: string
  schema_name?: string
  table_name: string
  column_name: string
  pii_type?: OntologyPIIType
  pii_policy: OntologyPIIPolicy
}

export interface OntologyCheckAnswerableResult {
  status: OntologyAnswerableStatus
  confidence: number
  reason: string
  missing_concepts: string[]
  matched_terms: OntologyAnswerableTerm[]
  matched_tables: OntologyAnswerableTable[]
  matched_sql_attributes: OntologyAnswerableMetric[]
  join_connected: boolean
  join_paths: string[]
  blocked_columns: OntologyAnswerableBlockedColumn[]
  uncompiled_database_ids: string[]
  llm_used: boolean
}

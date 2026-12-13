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

export type OntologyFKSourceType = 'declared' | 'inferred'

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
  embedding_model_id: string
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
  embedding_model_id?: string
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
  embedding_model_id?: string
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
  created_at: string
  updated_at: string
}

export interface OntologyCatalogQuery {
  schema?: string
  search?: string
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
}

export interface OntologyTermFamily {
  id: string
  tenant_id: number
  database_id: string
  name: string
  pattern: string
  term_ids: string[]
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

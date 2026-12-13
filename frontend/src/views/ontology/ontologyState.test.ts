import assert from 'node:assert/strict'
import test from 'node:test'

import type {
  OntologyCompileStatusDTO,
  OntologyDatabase,
  OntologySemanticFK,
} from '@/types/ontology'
import {
  applyDialectChange,
  buildCreatePayload,
  buildUpdatePayload,
  createEmptyFormDraft,
  extractSampleValues,
  filterOntologyDatabases,
  findSemanticFKsForTable,
  formDraftFromDatabase,
  formatDistinctRatio,
  getCompileStageState,
  getEffectiveCompileProgress,
  mergeSchemaOptions,
  resolveConnectionTestStrategy,
  shouldPollCompileStatus,
  validateOntologyForm,
} from './ontologyState'

function makeSampleDB(overrides: Partial<OntologyDatabase> = {}): OntologyDatabase {
  return {
    id: 'db-1',
    tenant_id: 10000,
    name: 'Orders Prod',
    dialect: 'postgres',
    host: '10.0.0.10',
    port: 5432,
    database_name: 'orders',
    username: 'ro_user',
    has_password: true,
    ssl_mode: 'prefer',
    schema_whitelist: ['public', 'sales'],
    chat_model_id: 'chat-1',
    embedding_model_id: 'emb-1',
    description: 'Production orders DB',
    compile_status: 'idle',
    last_compiled_at: null,
    created_by: 'user-1',
    created_at: '2026-12-13T00:00:00Z',
    updated_at: '2026-12-13T00:00:00Z',
    ...overrides,
  }
}

test('applyDialectChange updates default port and preserves custom port', () => {
  const pg = createEmptyFormDraft()
  assert.equal(pg.port, 5432)

  const mysql = applyDialectChange(pg, 'mysql')
  assert.equal(mysql.dialect, 'mysql')
  assert.equal(mysql.port, 3306)

  const customPort = { ...mysql, port: 13306 }
  const backToPg = applyDialectChange(customPort, 'postgres')
  assert.equal(backToPg.dialect, 'postgres')
  assert.equal(backToPg.port, 13306)
})

test('validateOntologyForm validates required fields and port bounds', () => {
  const empty = createEmptyFormDraft()
  const errors = validateOntologyForm(empty)
  assert.ok(errors.name)
  assert.ok(errors.host)
  assert.ok(errors.database_name)
  assert.ok(errors.username)
  assert.equal(errors.port, undefined)

  const badPort = {
    ...empty,
    name: 'Analytics',
    host: 'db.local',
    port: 70000,
    database_name: 'bi',
    username: 'reader',
  }
  const portErrors = validateOntologyForm(badPort)
  assert.deepEqual(Object.keys(portErrors), ['port'])

  const valid = { ...badPort, port: 5432 }
  assert.deepEqual(validateOntologyForm(valid), {})
})

test('buildUpdatePayload omits blank password and sends non-empty password', () => {
  const db = makeSampleDB()
  const draft = formDraftFromDatabase(db)
  assert.equal(draft.password, '')

  const withoutPassword = buildUpdatePayload(draft)
  assert.equal('password' in withoutPassword, false)

  const withPassword = buildUpdatePayload({ ...draft, password: 'new-secret' })
  assert.equal(withPassword.password, 'new-secret')

  const created = buildCreatePayload({ ...draft, password: 'init-secret' })
  assert.equal(created.password, 'init-secret')
})

test('resolveConnectionTestStrategy selects saved vs unsaved vs invalid', () => {
  const db = makeSampleDB()
  const draft = formDraftFromDatabase(db)

  assert.equal(resolveConnectionTestStrategy(draft, true, db), 'saved')
  assert.equal(resolveConnectionTestStrategy({ ...draft, host: '10.0.0.11' }, true, db), 'unsaved')
  assert.equal(resolveConnectionTestStrategy({ ...draft, password: 'typed' }, true, db), 'unsaved')
  assert.equal(resolveConnectionTestStrategy(draft, false, null), 'unsaved')
  assert.equal(resolveConnectionTestStrategy({ ...draft, host: '' }, true, db), 'invalid')
})

test('mergeSchemaOptions deduplicates and preserves order', () => {
  assert.deepEqual(mergeSchemaOptions(['sales', '  '], ['public', 'sales', 'analytics']), [
    'public',
    'sales',
    'analytics',
  ])
})

test('filterOntologyDatabases matches name, host, database, dialect and description', () => {
  const items = [
    makeSampleDB({ id: '1', name: 'Orders PG', dialect: 'postgres', host: 'pg.internal' }),
    makeSampleDB({ id: '2', name: 'CRM MySQL', dialect: 'mysql', host: 'crm.internal', database_name: 'crm_db' }),
  ]

  assert.equal(filterOntologyDatabases(items, '').length, 2)
  assert.deepEqual(filterOntologyDatabases(items, 'mysql').map((d) => d.id), ['2'])
  assert.deepEqual(filterOntologyDatabases(items, 'pg.internal').map((d) => d.id), ['1'])
  assert.deepEqual(filterOntologyDatabases(items, 'crm_db').map((d) => d.id), ['2'])
})

test('shouldPollCompileStatus polls only while pending or running', () => {
  const makeStatus = (
    compileStatus: OntologyCompileStatusDTO['compile_status'],
    runStatus?: OntologyCompileStatusDTO['compile_status'],
  ): OntologyCompileStatusDTO => ({
    database_id: 'db-1',
    compile_status: compileStatus,
    recent_runs: [],
    latest_run: runStatus
      ? {
          id: 'run-1',
          tenant_id: 1,
          database_id: 'db-1',
          mode: 'incremental',
          status: runStatus,
          stage: 'per_table',
          progress: 45,
          error_message: '',
          created_at: '',
          updated_at: '',
        }
      : null,
  })

  assert.equal(shouldPollCompileStatus(null), false)
  assert.equal(shouldPollCompileStatus(makeStatus('idle')), false)
  assert.equal(shouldPollCompileStatus(makeStatus('succeeded', 'succeeded')), false)
  assert.equal(shouldPollCompileStatus(makeStatus('failed', 'failed')), false)
  assert.equal(shouldPollCompileStatus(makeStatus('canceled', 'canceled')), false)
  assert.equal(shouldPollCompileStatus(makeStatus('pending', 'pending')), true)
  assert.equal(shouldPollCompileStatus(makeStatus('running', 'running')), true)
})

test('getCompileStageState and getEffectiveCompileProgress reflect stage progression', () => {
  assert.equal(getCompileStageState('ingest', 'running', 'per_table'), 'finish')
  assert.equal(getCompileStageState('per_table', 'running', 'per_table'), 'process')
  assert.equal(getCompileStageState('cross_table', 'running', 'per_table'), 'wait')

  assert.equal(getCompileStageState('ingest', 'failed', 'cross_table'), 'finish')
  assert.equal(getCompileStageState('per_table', 'failed', 'cross_table'), 'finish')
  assert.equal(getCompileStageState('cross_table', 'failed', 'cross_table'), 'error')

  assert.equal(getCompileStageState('cross_table', 'succeeded', ''), 'finish')

  assert.equal(
    getEffectiveCompileProgress({
      database_id: 'db-1',
      compile_status: 'succeeded',
      recent_runs: [],
      latest_run: {
        id: 'r1',
        tenant_id: 1,
        database_id: 'db-1',
        mode: 'full',
        status: 'succeeded',
        stage: 'cross_table',
        progress: 90,
        error_message: '',
        created_at: '',
        updated_at: '',
      },
    }),
    100,
  )
})

test('formatDistinctRatio, extractSampleValues, and findSemanticFKsForTable work reliably', () => {
  assert.equal(formatDistinctRatio(null), '—')
  assert.equal(formatDistinctRatio(0.954), '95%')
  assert.equal(formatDistinctRatio(1.2), '100%')

  assert.deepEqual(extractSampleValues(['a', 'b', null, 'c', 'd', 'e', 'f'], 5), [
    'a',
    'b',
    'c',
    'd',
    'e',
  ])
  assert.deepEqual(extractSampleValues('["x","y"]'), ['x', 'y'])
  assert.deepEqual(extractSampleValues(null), [])

  const fks: OntologySemanticFK[] = [
    {
      id: 'fk-1',
      source_column_id: 'c1',
      source_schema: 'public',
      source_table: 'orders',
      source_column: 'customer_id',
      target_column_id: 'c2',
      target_schema: 'public',
      target_table: 'customers',
      target_column: 'id',
      source_type: 'declared',
      is_data_backed: true,
      is_default_join: true,
    },
    {
      id: 'fk-2',
      source_column_id: 'c3',
      source_schema: 'public',
      source_table: 'invoices',
      source_column: 'user_id',
      target_column_id: 'c4',
      target_schema: 'public',
      target_table: 'users',
      target_column: 'id',
      source_type: 'inferred',
      is_data_backed: true,
      is_default_join: false,
    },
  ]

  assert.deepEqual(findSemanticFKsForTable(fks, 'public', 'customers').map((f) => f.id), ['fk-1'])
  assert.deepEqual(findSemanticFKsForTable(fks, 'public', 'orders').map((f) => f.id), ['fk-1'])
})

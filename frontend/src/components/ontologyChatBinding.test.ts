import assert from 'node:assert/strict'
import test from 'node:test'

import type { OntologyDatabase } from '../types/ontology'
import {
  canSelectOntologyDatabases,
  filterSelectableOntologyDatabases,
  resolveEffectiveOntologyDatabaseIds,
  resolveRequestOntologyDatabaseIds,
  shouldShowBuiltinOntologyGuide,
  toggleEffectiveOntologyDatabase,
} from './ontologyChatBinding'

const BUILTIN_DATA_ONTOLOGY_ID = 'builtin-data-ontology'
const BUILTIN_SMART_REASONING_ID = 'builtin-smart-reasoning'

function makeDB(id: string, name: string, dialect: 'postgres' | 'mysql' = 'postgres'): OntologyDatabase {
  return {
    id,
    tenant_id: 1,
    name,
    dialect,
    host: 'db.local',
    port: dialect === 'mysql' ? 3306 : 5432,
    database_name: name.toLowerCase(),
    username: 'ro',
    has_password: true,
    ssl_mode: 'prefer',
    schema_whitelist: [],
    chat_model_id: '',
    embedding_model_id: '',
    description: '',
    compile_status: 'succeeded',
    created_by: 'u1',
    created_at: '',
    updated_at: '',
  }
}

test('canSelectOntologyDatabases disables selector for shared agents, embedded mode, quick-answer, and unsupported deployments', () => {
  assert.equal(
    canSelectOntologyDatabases({
      embeddedMode: false,
      ontologySupported: true,
      isAgentStreamMode: true,
      isSharedAgent: false,
    }),
    true,
  )
  assert.equal(
    canSelectOntologyDatabases({
      embeddedMode: false,
      ontologySupported: true,
      isAgentStreamMode: true,
      isSharedAgent: true,
    }),
    false,
  )
  assert.equal(
    canSelectOntologyDatabases({
      embeddedMode: true,
      ontologySupported: true,
      isAgentStreamMode: true,
      isSharedAgent: false,
    }),
    false,
  )
  assert.equal(
    canSelectOntologyDatabases({
      embeddedMode: false,
      ontologySupported: false,
      isAgentStreamMode: true,
      isSharedAgent: false,
    }),
    false,
  )
  assert.equal(
    canSelectOntologyDatabases({
      embeddedMode: false,
      ontologySupported: true,
      isAgentStreamMode: false,
      isSharedAgent: false,
    }),
    false,
  )
})

test('resolveEffectiveOntologyDatabaseIds honors explicit override, owned fallback, and full shared isolation', () => {
  assert.deepEqual(resolveEffectiveOntologyDatabaseIds(['db-2', 'db-2'], ['db-1'], false), {
    ids: ['db-2'],
    source: 'override',
  })

  assert.deepEqual(resolveEffectiveOntologyDatabaseIds([], ['db-1', 'db-3'], false), {
    ids: ['db-1', 'db-3'],
    source: 'agent',
  })

  assert.deepEqual(resolveEffectiveOntologyDatabaseIds(['db-override'], ['db-1'], true), {
    ids: [],
    source: 'none',
  })

  assert.deepEqual(resolveEffectiveOntologyDatabaseIds([], ['db-1'], true), {
    ids: [],
    source: 'none',
  })

  assert.deepEqual(resolveEffectiveOntologyDatabaseIds([], [], false), {
    ids: [],
    source: 'none',
  })
})

test('toggleEffectiveOntologyDatabase transitions cleanly from agent defaults and blocks shared agents', () => {
  assert.deepEqual(toggleEffectiveOntologyDatabase([], ['db-1'], false, 'db-2'), ['db-1', 'db-2'])
  assert.deepEqual(toggleEffectiveOntologyDatabase([], ['db-1', 'db-2'], false, 'db-1'), ['db-2'])
  assert.deepEqual(toggleEffectiveOntologyDatabase(['db-2'], ['db-1'], false, 'db-2'), [])
  assert.deepEqual(toggleEffectiveOntologyDatabase(['db-1'], ['db-2'], true, 'db-3'), [])
  assert.deepEqual(toggleEffectiveOntologyDatabase([], ['db-1'], true, 'db-3'), [])
})

test('resolveRequestOntologyDatabaseIds strips ontology databases for shared agents', () => {
  assert.deepEqual(resolveRequestOntologyDatabaseIds(['db-1', 'db-1', ' db-2 '], false), ['db-1', 'db-2'])
  assert.deepEqual(resolveRequestOntologyDatabaseIds(['db-1'], true), [])
})

test('shouldShowBuiltinOntologyGuide triggers only for owned/builtin-data-ontology with no bound DBs', () => {
  assert.equal(
    shouldShowBuiltinOntologyGuide({
      ontologySupported: true,
      agentId: BUILTIN_DATA_ONTOLOGY_ID,
      effectiveDbIds: [],
    }),
    true,
  )
  assert.equal(
    shouldShowBuiltinOntologyGuide({
      ontologySupported: true,
      agentId: BUILTIN_DATA_ONTOLOGY_ID,
      effectiveDbIds: [],
      isSharedAgent: true,
    }),
    false,
  )
  assert.equal(
    shouldShowBuiltinOntologyGuide({
      ontologySupported: true,
      agentId: BUILTIN_DATA_ONTOLOGY_ID,
      effectiveDbIds: ['db-1'],
    }),
    false,
  )
  assert.equal(
    shouldShowBuiltinOntologyGuide({
      ontologySupported: false,
      agentId: BUILTIN_DATA_ONTOLOGY_ID,
      effectiveDbIds: [],
    }),
    false,
  )
  assert.equal(
    shouldShowBuiltinOntologyGuide({
      ontologySupported: true,
      agentId: BUILTIN_SMART_REASONING_ID,
      effectiveDbIds: [],
    }),
    false,
  )
})

test('filterSelectableOntologyDatabases matches name, host, database_name, and dialect', () => {
  const list = [makeDB('1', 'Orders', 'postgres'), makeDB('2', 'Billing', 'mysql')]
  assert.deepEqual(filterSelectableOntologyDatabases(list, '').map((d) => d.id), ['1', '2'])
  assert.deepEqual(filterSelectableOntologyDatabases(list, 'mysql').map((d) => d.id), ['2'])
  assert.deepEqual(filterSelectableOntologyDatabases(list, 'ord').map((d) => d.id), ['1'])
})

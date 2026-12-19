import assert from 'node:assert/strict'
import test from 'node:test'

import type {
  OntologyCatalog,
  OntologyCompileStatusDTO,
  OntologyDatabase,
  OntologyGraph,
  OntologySemanticFK,
  OntologyTermDetail,
  OntologyTerms,
} from '@/types/ontology'
import {
  applyDialectChange,
  buildCatalogColumnOptions,
  buildColumnGovernancePayload,
  buildCreatePayload,
  buildEmbeddingSyncWarning,
  buildGovernanceSummary,
  buildUpdatePayload,
  collectPaginatedPages,
  createColumnEditorDraft,
  createEmptyFormDraft,
  defaultPIIPolicyForType,
  ensureSelectedTermOption,
  extractSampleValues,
  filterOntologyDatabases,
  filterSelectOptionsWithSelected,
  filterSemanticFKsByRejected,
  findSemanticFKsForTable,
  formDraftFromDatabase,
  formatDistinctRatio,
  formatPreviewCellValue,
  getCompileStageState,
  getEffectiveCompileProgress,
  isColumnPIISensitive,
  mergeCatalogTableOptions,
  mergeOntologyTerms,
  mergeSchemaOptions,
  normalizePIIPolicy,
  normalizeCertifiedFilter,
  normalizeSynonymList,
  parseSynonymsInput,
  resolveConnectionTestStrategy,
  shouldPollCompileStatus,
  validateManualFKSelection,
  validateOntologyForm,
  validateSQLAttributeForm,
  validateTermFamilyForm,
  type CatalogTableSelectorOption,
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
      certified: true,
      is_rejected: false,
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
      certified: false,
      is_rejected: false,
    },
  ]

  assert.deepEqual(findSemanticFKsForTable(fks, 'public', 'customers').map((f) => f.id), ['fk-1'])
  assert.deepEqual(findSemanticFKsForTable(fks, 'public', 'orders').map((f) => f.id), ['fk-1'])
})

test('normalizeCertifiedFilter, synonym helpers, and buildEmbeddingSyncWarning work as expected', () => {
  assert.equal(normalizeCertifiedFilter('certified'), 'certified')
  assert.equal(normalizeCertifiedFilter('draft'), 'draft')
  assert.equal(normalizeCertifiedFilter('unknown'), 'all')
  assert.equal(normalizeCertifiedFilter(null), 'all')

  assert.deepEqual(
    normalizeSynonymList([' GMV ', 'gmv', '成交额', '', '   ', '销售额', '成交额']),
    ['GMV', '成交额', '销售额'],
  )
  assert.deepEqual(parseSynonymsInput('GMV, 成交额，Sales; 销售额\ngmv'), [
    'GMV',
    '成交额',
    'Sales',
    '销售额',
  ])

  assert.equal(buildEmbeddingSyncWarning(null, 'fallback'), '')
  assert.equal(buildEmbeddingSyncWarning({ embedding_synced: true }, 'fallback'), '')
  assert.equal(
    buildEmbeddingSyncWarning({ embedding_synced: false, embedding_warning: '  vector store timeout  ' }, 'fallback'),
    'vector store timeout',
  )
  assert.equal(
    buildEmbeddingSyncWarning({ embedding_synced: false }, '数据已保存但向量未同步'),
    '数据已保存但向量未同步',
  )
})

test('buildGovernanceSummary prefers graph stats and computes default join count', () => {
  const graph: OntologyGraph = {
    database_id: 'db-1',
    nodes: [],
    edges: [
      {
        id: 'e1',
        source_table_id: 't1',
        source_column_id: 'c1',
        source_column: 'uid',
        target_table_id: 't2',
        target_column_id: 'c2',
        target_column: 'id',
        source_type: 'manual',
        is_data_backed: true,
        is_default_join: true,
        certified: true,
        is_rejected: false,
      },
      {
        id: 'e2',
        source_table_id: 't1',
        source_column_id: 'c3',
        source_column: 'uid2',
        target_table_id: 't2',
        target_column_id: 'c2',
        target_column: 'id',
        source_type: 'inferred',
        is_data_backed: false,
        is_default_join: true,
        certified: false,
        is_rejected: true,
      },
    ],
    families: [],
    stats: {
      total_tables: 10,
      certified_tables: 4,
      total_terms: 6,
      certified_terms: 3,
      manual_fks: 1,
      rejected_fks: 1,
      sql_attributes_count: 5,
    },
  }

  assert.deepEqual(buildGovernanceSummary(graph, null, null), {
    totalTables: 10,
    certifiedTables: 4,
    totalTerms: 6,
    certifiedTerms: 3,
    manualFKs: 1,
    defaultJoinFKs: 1,
    rejectedFKs: 1,
    sqlAttributesCount: 5,
    piiColumnsCount: 0,
  })

  const fallbackCatalog: OntologyCatalog = {
    database_id: 'db-1',
    total_schemas: 1,
    total_tables: 2,
    page: 1,
    page_size: 50,
    schemas: [
      {
        id: 's1',
        name: 'public',
        description: '',
        table_count: 2,
        tables: [
          {
            id: 't1',
            schema_id: 's1',
            schema_name: 'public',
            name: 'orders',
            table_type: 'table',
            pk: ['id'],
            is_junction_table: false,
            row_count_est: 100,
            description: 'Orders',
            description_certified: true,
            columns: [],
          },
          {
            id: 't2',
            schema_id: 's1',
            schema_name: 'public',
            name: 'users',
            table_type: 'table',
            pk: ['id'],
            is_junction_table: false,
            row_count_est: 50,
            description: 'Users',
            description_certified: false,
            columns: [],
          },
        ],
      },
    ],
  }
  const fallbackTerms: OntologyTerms = {
    database_id: 'db-1',
    total_terms: 1,
    page: 1,
    page_size: 50,
    terms: [
      {
        id: 'term-1',
        name: 'Order',
        display_name: '订单',
        description: '',
        synonyms: [],
        generation_status: 'generated',
        certified: true,
        tables: [],
        attributes: [],
        sql_attributes: [
          {
            id: 'sa-1',
            database_id: 'db-1',
            term_id: 'term-1',
            term_name: '订单',
            name: 'GMV',
            description: '',
            sql_expression: 'SUM(amount)',
            certified: true,
            created_at: '',
            updated_at: '',
          },
        ],
      },
    ],
    term_families: [],
    semantic_fks: [],
  }
  assert.deepEqual(buildGovernanceSummary(null, fallbackCatalog, fallbackTerms), {
    totalTables: 2,
    certifiedTables: 1,
    totalTerms: 1,
    certifiedTerms: 1,
    manualFKs: 0,
    defaultJoinFKs: 0,
    rejectedFKs: 0,
    sqlAttributesCount: 1,
    piiColumnsCount: 0,
  })
})

test('buildCatalogColumnOptions, validation helpers, preview formatting, and FK filter work cleanly', () => {
  const catalog: OntologyCatalog = {
    database_id: 'db-1',
    total_schemas: 1,
    total_tables: 2,
    page: 1,
    page_size: 50,
    schemas: [
      {
        id: 's1',
        name: 'public',
        description: '',
        table_count: 2,
        tables: [
          {
            id: 't2',
            schema_id: 's1',
            schema_name: 'public',
            name: 'users',
            table_type: 'table',
            pk: ['id'],
            is_junction_table: false,
            row_count_est: 50,
            description: '',
            description_certified: false,
            columns: [
              {
                id: 'c2',
                tenant_id: 1,
                database_id: 'db-1',
                table_id: 't2',
                name: 'id',
                data_type: 'bigint',
                ordinal_position: 1,
                format: '',
                is_not_useful: false,
                description: '',
                description_certified: false,
                created_at: '',
                updated_at: '',
              },
            ],
          },
          {
            id: 't1',
            schema_id: 's1',
            schema_name: 'public',
            name: 'orders',
            table_type: 'table',
            pk: ['id'],
            is_junction_table: false,
            row_count_est: 100,
            description: '',
            description_certified: false,
            columns: [
              {
                id: 'c-uid',
                tenant_id: 1,
                database_id: 'db-1',
                table_id: 't1',
                name: 'user_id',
                data_type: 'bigint',
                ordinal_position: 2,
                format: '',
                is_not_useful: false,
                description: '',
                description_certified: false,
                created_at: '',
                updated_at: '',
              },
              {
                id: 'c1',
                tenant_id: 1,
                database_id: 'db-1',
                table_id: 't1',
                name: 'id',
                data_type: 'bigint',
                ordinal_position: 1,
                format: '',
                is_not_useful: false,
                description: '',
                description_certified: false,
                created_at: '',
                updated_at: '',
              },
            ],
          },
        ],
      },
    ],
  }

  const options = buildCatalogColumnOptions(catalog)
  assert.deepEqual(options.map((o) => o.fullName), ['public.orders', 'public.users'])
  assert.deepEqual(options[0].columns.map((c) => c.name), ['id', 'user_id'])
  assert.equal(options[0].columns[0].isPrimaryKey, true)
  assert.equal(options[0].columns[1].isPrimaryKey, false)

  assert.equal(validateManualFKSelection('', 'c2'), 'sourceRequired')
  assert.equal(validateManualFKSelection('c1', ''), 'targetRequired')
  assert.equal(validateManualFKSelection('c1', 'c1'), 'sameColumn')
  assert.equal(validateManualFKSelection('c-uid', 'c2'), null)

  assert.deepEqual(
    Object.keys(validateTermFamilyForm({ name: '  ', term_ids: [] })).sort(),
    ['name', 'term_ids'],
  )
  assert.deepEqual(validateTermFamilyForm({ name: '订单族', term_ids: ['term-1'] }), {})

  assert.deepEqual(
    Object.keys(validateSQLAttributeForm({ term_id: '', name: ' ', sql_expression: '' })).sort(),
    ['name', 'sql_expression', 'term_id'],
  )
  assert.deepEqual(
    validateSQLAttributeForm({ term_id: 'term-1', name: 'GMV', sql_expression: 'SUM(amount)' }),
    {},
  )

  assert.equal(formatPreviewCellValue(null), 'NULL')
  assert.equal(formatPreviewCellValue(undefined), 'NULL')
  assert.equal(formatPreviewCellValue(42.5), '42.5')
  assert.equal(formatPreviewCellValue({ total: 10 }), '{"total":10}')

  const mixedFKs: OntologySemanticFK[] = [
    {
      id: 'fk-active',
      source_column_id: 'c1',
      source_schema: 'public',
      source_table: 'orders',
      source_column: 'user_id',
      target_column_id: 'c2',
      target_schema: 'public',
      target_table: 'users',
      target_column: 'id',
      source_type: 'manual',
      is_data_backed: true,
      is_default_join: true,
      certified: true,
      is_rejected: false,
    },
    {
      id: 'fk-rej',
      source_column_id: 'c3',
      source_schema: 'public',
      source_table: 'orders',
      source_column: 'tenant_id',
      target_column_id: 'c4',
      target_schema: 'public',
      target_table: 'tenants',
      target_column: 'id',
      source_type: 'inferred',
      is_data_backed: false,
      is_default_join: false,
      certified: false,
      is_rejected: true,
    },
  ]
  assert.deepEqual(filterSemanticFKsByRejected(mixedFKs, false).map((f) => f.id), ['fk-active'])
  assert.deepEqual(filterSemanticFKsByRejected(mixedFKs, true).map((f) => f.id), ['fk-active', 'fk-rej'])
})

test('collectPaginatedPages collects multi-page results, respects caps, and stops safely', async () => {
  const allItems = Array.from({ length: 450 }, (_, idx) => `item-${idx + 1}`)
  const fetchedPages: number[] = []
  const multiRes = await collectPaginatedPages(
    async (page, pageSize) => {
      fetchedPages.push(page)
      const start = (page - 1) * pageSize
      return {
        items: allItems.slice(start, start + pageSize),
        total: allItems.length,
      }
    },
    (res) => res,
    { pageSize: 200, maxPages: 10 },
  )
  assert.deepEqual(fetchedPages, [1, 2, 3])
  assert.equal(multiRes.items.length, 450)
  assert.equal(multiRes.total, 450)
  assert.equal(multiRes.hasMore, false)
  assert.equal(multiRes.loadedPages, 3)

  // Capped at maxPages -> hasMore should be true
  const cappedRes = await collectPaginatedPages(
    async (page, pageSize) => {
      const start = (page - 1) * pageSize
      return {
        items: allItems.slice(start, start + pageSize),
        total: allItems.length,
      }
    },
    (res) => res,
    { pageSize: 200, maxPages: 2 },
  )
  assert.equal(cappedRes.items.length, 400)
  assert.equal(cappedRes.total, 450)
  assert.equal(cappedRes.hasMore, true)
  assert.equal(cappedRes.loadedPages, 2)

  // Empty trailing page stops without infinite loop even if total > items.length
  const emptyStopRes = await collectPaginatedPages(
    async (page) => ({
      items: page === 1 ? ['a', 'b'] : [],
      total: 10,
    }),
    (res) => res,
    { pageSize: 2, maxPages: 5 },
  )
  assert.deepEqual(emptyStopRes.items, ['a', 'b'])
  assert.equal(emptyStopRes.hasMore, false)
  assert.equal(emptyStopRes.loadedPages, 2)

  // Cancellation stops early
  let active = true
  const cancelRes = await collectPaginatedPages(
    async (page) => {
      if (page === 1) active = false
      return { items: [`p${page}`], total: 500 }
    },
    (res) => res,
    { pageSize: 1, maxPages: 5, shouldContinue: () => active },
  )
  assert.deepEqual(cancelRes.items, [])
  assert.equal(cancelRes.loadedPages, 0)
})

test('mergeCatalogTableOptions, mergeOntologyTerms, and ensureSelectedTermOption deduplicate and preserve selections', () => {
  const tableA: CatalogTableSelectorOption = {
    tableId: 't-1',
    schemaName: 'public',
    tableName: 'orders',
    fullName: 'public.orders',
    columns: [],
  }
  const tableB: CatalogTableSelectorOption = {
    tableId: 't-2',
    schemaName: 'public',
    tableName: 'customers',
    fullName: 'public.customers',
    columns: [],
  }
  const tableAUpdated: CatalogTableSelectorOption = {
    ...tableA,
    columns: [{ id: 'c-1', name: 'id', dataType: 'bigint', isPrimaryKey: true, isNotUseful: false }],
  }
  const mergedTables = mergeCatalogTableOptions([tableA], [tableB, tableAUpdated])
  assert.deepEqual(mergedTables.map((t) => t.tableId), ['t-2', 't-1'])
  assert.equal(mergedTables[1].columns.length, 1)

  const makeTerm = (id: string, name: string, displayName: string): OntologyTermDetail => ({
    id,
    name,
    display_name: displayName,
    description: '',
    synonyms: [],
    generation_status: 'generated',
    certified: false,
    tables: [],
    attributes: [],
  })
  const mergedTerms = mergeOntologyTerms(
    [makeTerm('term-2', 'Order', 'Order')],
    [makeTerm('term-1', 'Customer', 'Customer'), makeTerm('term-2', 'Order', 'Order Updated')],
  )
  assert.deepEqual(mergedTerms.map((t) => `${t.id}:${t.display_name}`), [
    'term-1:Customer',
    'term-2:Order Updated',
  ])

  const baseOptions = [{ label: '客户 (Customer)', value: 'term-1' }]
  assert.deepEqual(ensureSelectedTermOption(baseOptions, 'term-1', '客户'), baseOptions)
  assert.deepEqual(ensureSelectedTermOption(baseOptions, 'term-999', '退款'), [
    { label: '退款', value: 'term-999' },
    { label: '客户 (Customer)', value: 'term-1' },
  ])
  assert.deepEqual(ensureSelectedTermOption(baseOptions, 'term-999', ''), [
    { label: 'term-999', value: 'term-999' },
    { label: '客户 (Customer)', value: 'term-1' },
  ])
})

test('filterSelectOptionsWithSelected filters explicitly and preserves selected and remote-matched items', () => {
  const options = [
    { label: 'public.orders', value: 't-orders' },
    { label: 'public.customers', value: 't-customers' },
    { label: 'sales.order_items', value: 't-items' },
    { label: 'billing.invoices', value: 't-invoices' },
  ]

  assert.deepEqual(filterSelectOptionsWithSelected(options, '   ', 't-customers'), options)

  assert.deepEqual(
    filterSelectOptionsWithSelected(options, 'ORDER', null).map((o) => o.value),
    ['t-orders', 't-items'],
  )

  // Single selected value not matching keyword is preserved
  assert.deepEqual(
    filterSelectOptionsWithSelected(options, 'order', 't-customers').map((o) => o.value),
    ['t-orders', 't-customers', 't-items'],
  )

  // Multi-select selected values + remoteMatchedIds (even if label does not contain keyword) are preserved
  assert.deepEqual(
    filterSelectOptionsWithSelected(
      options,
      'gmv',
      ['t-orders', 't-customers'],
      new Set(['t-invoices']),
    ).map((o) => o.value),
    ['t-orders', 't-customers', 't-invoices'],
  )
})

test('Phase 8 model tiering fields round-trip and clear properly', () => {
  const empty = createEmptyFormDraft()
  assert.equal(empty.fast_chat_model_id, '')
  assert.equal(empty.rerank_model_id, '')

  const draft = {
    ...empty,
    name: 'Orders PG',
    host: 'db.local',
    database_name: 'orders',
    username: 'ro',
    chat_model_id: 'chat-main',
    fast_chat_model_id: ' chat-fast ',
    embedding_model_id: 'emb-1',
    rerank_model_id: ' rk-1 ',
  }
  const createPayload = buildCreatePayload(draft)
  assert.equal(createPayload.fast_chat_model_id, 'chat-fast')
  assert.equal(createPayload.rerank_model_id, 'rk-1')

  const clearedPayload = buildUpdatePayload({
    ...draft,
    fast_chat_model_id: '   ',
    rerank_model_id: '',
  })
  assert.equal(clearedPayload.fast_chat_model_id, '')
  assert.equal(clearedPayload.rerank_model_id, '')

  const hydrated = formDraftFromDatabase({
    id: 'db-1',
    tenant_id: 1,
    name: 'Orders PG',
    dialect: 'postgres',
    host: 'db.local',
    port: 5432,
    database_name: 'orders',
    username: 'ro',
    has_password: true,
    ssl_mode: 'prefer',
    schema_whitelist: [],
    chat_model_id: 'chat-main',
    fast_chat_model_id: 'chat-fast',
    embedding_model_id: 'emb-1',
    rerank_model_id: 'rk-1',
    description: '',
    compile_status: 'succeeded',
    created_by: 'u1',
    created_at: '',
    updated_at: '',
  })
  assert.equal(hydrated.fast_chat_model_id, 'chat-fast')
  assert.equal(hydrated.rerank_model_id, 'rk-1')
})

test('Phase 8 PII helpers and governance summary piiColumnsCount work for graph stats and catalog fallback', () => {
  assert.equal(defaultPIIPolicyForType(''), 'allow')
  assert.equal(defaultPIIPolicyForType('phone'), 'mask')
  assert.equal(defaultPIIPolicyForType('email'), 'mask')
  assert.equal(defaultPIIPolicyForType('secret'), 'block')
  assert.equal(normalizePIIPolicy(''), 'allow')
  assert.equal(normalizePIIPolicy('', ''), 'allow')
  assert.equal(normalizePIIPolicy('', 'secret'), 'block')
  assert.equal(normalizePIIPolicy('', 'phone'), 'mask')
  assert.equal(normalizePIIPolicy('', 'email'), 'mask')
  assert.equal(normalizePIIPolicy('allow', 'phone'), 'allow')
  assert.equal(normalizePIIPolicy('mask'), 'mask')
  assert.equal(normalizePIIPolicy('block'), 'block')
  assert.equal(isColumnPIISensitive({ pii_type: '', pii_policy: 'allow' }), false)
  assert.equal(isColumnPIISensitive({ pii_type: 'phone', pii_policy: 'allow' }), true)
  assert.equal(isColumnPIISensitive({ pii_type: '', pii_policy: 'mask' }), true)
  assert.equal(isColumnPIISensitive({ pii_type: 'secret', pii_policy: 'block' }), true)
  assert.equal(isColumnPIISensitive({ pii_type: 'secret', pii_policy: '' }), true)

  // Editing only description when pii_policy is empty must preserve the type's default protection policy.
  const secretDraft = createColumnEditorDraft({
    description: 'old desc',
    description_certified: false,
    is_not_useful: false,
    pii_type: 'secret',
    pii_policy: '',
    pii_certified: false,
  })
  assert.equal(secretDraft.pii_policy, 'block')
  const secretPayload = buildColumnGovernancePayload({ ...secretDraft, description: ' API secret key ' })
  assert.equal(secretPayload.description, 'API secret key')
  assert.equal(secretPayload.pii_type, 'secret')
  assert.equal(secretPayload.pii_policy, 'block')

  const phoneDraft = createColumnEditorDraft({
    description: 'old phone',
    description_certified: false,
    is_not_useful: false,
    pii_type: 'phone',
    pii_policy: '',
    pii_certified: false,
  })
  assert.equal(phoneDraft.pii_policy, 'mask')
  const phonePayload = buildColumnGovernancePayload({ ...phoneDraft, description: 'User mobile' })
  assert.equal(phonePayload.pii_type, 'phone')
  assert.equal(phonePayload.pii_policy, 'mask')

  const explicitAllowDraft = createColumnEditorDraft({
    description: 'public email',
    description_certified: true,
    is_not_useful: false,
    pii_type: 'email',
    pii_policy: 'allow',
    pii_certified: true,
  })
  const explicitAllowPayload = buildColumnGovernancePayload({ ...explicitAllowDraft, description: 'Contact email' })
  assert.equal(explicitAllowPayload.pii_type, 'email')
  assert.equal(explicitAllowPayload.pii_policy, 'allow')
  assert.equal(explicitAllowPayload.pii_certified, true)

  const summaryFromGraph = buildGovernanceSummary({
    database_id: 'db-1',
    nodes: [],
    edges: [],
    families: [],
    stats: {
      total_tables: 2,
      certified_tables: 1,
      total_terms: 3,
      certified_terms: 2,
      manual_fks: 1,
      rejected_fks: 0,
      sql_attributes_count: 1,
      pii_columns_count: 4,
    },
  })
  assert.equal(summaryFromGraph.piiColumnsCount, 4)

  const summaryFromCatalog = buildGovernanceSummary(null, {
    database_id: 'db-1',
    total_schemas: 1,
    total_tables: 1,
    page: 1,
    page_size: 50,
    schemas: [
      {
        id: 's1',
        name: 'public',
        description: '',
        table_count: 1,
        tables: [
          {
            id: 't1',
            schema_id: 's1',
            schema_name: 'public',
            name: 'users',
            table_type: 'BASE TABLE',
            pk: ['id'],
            is_junction_table: false,
            row_count_est: 10,
            description: '',
            description_certified: false,
            columns: [
              { id: 'c1', tenant_id: 1, database_id: 'db-1', table_id: 't1', name: 'id', data_type: 'bigint', ordinal_position: 1, format: '', is_not_useful: false, description: '', description_certified: false, created_at: '', updated_at: '' },
              { id: 'c2', tenant_id: 1, database_id: 'db-1', table_id: 't1', name: 'phone', data_type: 'text', ordinal_position: 2, format: '', is_not_useful: false, description: '', description_certified: false, pii_type: 'phone', pii_policy: 'mask', created_at: '', updated_at: '' },
              { id: 'c3', tenant_id: 1, database_id: 'db-1', table_id: 't1', name: 'token', data_type: 'text', ordinal_position: 3, format: '', is_not_useful: false, description: '', description_certified: false, pii_type: 'secret', pii_policy: 'block', created_at: '', updated_at: '' },
            ],
          },
        ],
      },
    ],
  })
  assert.equal(summaryFromCatalog.piiColumnsCount, 2)
})

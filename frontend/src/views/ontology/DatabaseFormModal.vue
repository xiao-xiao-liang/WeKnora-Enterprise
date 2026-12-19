<template>
  <t-dialog
    v-model:visible="visible"
    :header="isEdit ? t('ontology.editDatabase') : t('ontology.createDatabase')"
    width="660px"
    :close-on-overlay-click="false"
    :confirm-btn="{ content: t('common.save'), loading: submitting }"
    :cancel-btn="t('common.cancel')"
    destroy-on-close
    @confirm="handleSubmit"
    @close="handleClose"
  >
    <div class="ontology-form-body">
      <div class="form-grid">
        <div class="form-field form-field--span2">
          <label class="form-label required">{{ t('ontology.form.name') }}</label>
          <t-input
            v-model="draft.name"
            :placeholder="t('ontology.form.namePlaceholder')"
            :status="fieldErrors.name ? 'error' : 'default'"
            @change="clearError('name')"
          />
          <span v-if="fieldErrors.name" class="form-error">{{ t(fieldErrors.name) }}</span>
        </div>

        <div class="form-field">
          <label class="form-label required">{{ t('ontology.form.dialect') }}</label>
          <t-select
            :value="draft.dialect"
            :options="dialectOptions"
            @change="handleDialectChange"
          />
        </div>

        <div class="form-field">
          <label class="form-label">{{ t('ontology.form.sslMode') }}</label>
          <t-select
            v-model="draft.ssl_mode"
            :options="sslModeOptions"
          />
        </div>

        <div class="form-field">
          <label class="form-label required">{{ t('ontology.form.host') }}</label>
          <t-input
            v-model="draft.host"
            :placeholder="t('ontology.form.hostPlaceholder')"
            :status="fieldErrors.host ? 'error' : 'default'"
            @change="clearError('host')"
          />
          <span v-if="fieldErrors.host" class="form-error">{{ t(fieldErrors.host) }}</span>
        </div>

        <div class="form-field">
          <label class="form-label required">{{ t('ontology.form.port') }}</label>
          <t-input-number
            v-model="draft.port"
            :min="1"
            :max="65535"
            theme="normal"
            style="width: 100%"
            :status="fieldErrors.port ? 'error' : 'default'"
            @change="clearError('port')"
          />
          <span v-if="fieldErrors.port" class="form-error">{{ t(fieldErrors.port) }}</span>
        </div>

        <div class="form-field">
          <label class="form-label required">{{ t('ontology.form.databaseName') }}</label>
          <t-input
            v-model="draft.database_name"
            :placeholder="t('ontology.form.databaseNamePlaceholder')"
            :status="fieldErrors.database_name ? 'error' : 'default'"
            @change="clearError('database_name')"
          />
          <span v-if="fieldErrors.database_name" class="form-error">{{ t(fieldErrors.database_name) }}</span>
        </div>

        <div class="form-field">
          <label class="form-label required">{{ t('ontology.form.username') }}</label>
          <t-input
            v-model="draft.username"
            :placeholder="t('ontology.form.usernamePlaceholder')"
            :status="fieldErrors.username ? 'error' : 'default'"
            @change="clearError('username')"
          />
          <span v-if="fieldErrors.username" class="form-error">{{ t(fieldErrors.username) }}</span>
        </div>

        <div class="form-field form-field--span2">
          <label class="form-label">{{ t('ontology.form.password') }}</label>
          <t-input
            v-model="draft.password"
            type="password"
            :placeholder="isEdit && database?.has_password ? t('ontology.form.passwordKeepHint') : t('ontology.form.passwordPlaceholder')"
          />
          <span v-if="isEdit && database?.has_password" class="form-hint">
            {{ t('ontology.form.passwordKeepHint') }}
          </span>
        </div>
      </div>

      <div class="probe-toolbar">
        <t-button
          variant="outline"
          size="small"
          :loading="testingConnection"
          @click="handleTestConnection"
        >
          <template #icon><t-icon name="link" /></template>
          {{ t('ontology.actions.testConnection') }}
        </t-button>
        <t-button
          variant="outline"
          size="small"
          :loading="fetchingSchemas"
          @click="handleFetchSchemas"
        >
          <template #icon><t-icon name="refresh" /></template>
          {{ t('ontology.actions.fetchSchemas') }}
        </t-button>
      </div>

      <t-alert
        v-if="probeFeedback"
        :theme="probeFeedback.ok ? 'success' : 'error'"
        :message="probeFeedback.message"
        close-btn
        style="margin-bottom: 12px"
        @close="probeFeedback = null"
      />

      <div class="form-grid">
        <div class="form-field form-field--span2">
          <label class="form-label">{{ t('ontology.form.schemaWhitelist') }}</label>
          <t-select
            v-model="draft.schema_whitelist"
            multiple
            filterable
            creatable
            clearable
            :options="schemaSelectOptions"
            :placeholder="t('ontology.form.schemaWhitelistPlaceholder')"
          />
        </div>

        <div class="form-field">
          <label class="form-label">{{ t('ontology.form.chatModel') }}</label>
          <ModelSelector
            model-type="KnowledgeQA"
            :selected-model-id="draft.chat_model_id"
            clearable
            @update:selected-model-id="draft.chat_model_id = $event"
            @add-model="handleAddModel"
          />
          <span class="form-hint">{{ t('ontology.form.chatModelHint') }}</span>
        </div>

        <div class="form-field">
          <label class="form-label">{{ t('ontology.form.embeddingModel') }}</label>
          <ModelSelector
            model-type="Embedding"
            :selected-model-id="draft.embedding_model_id"
            clearable
            @update:selected-model-id="draft.embedding_model_id = $event"
            @add-model="handleAddModel"
          />
          <span class="form-hint">{{ t('ontology.form.embeddingModelHint') }}</span>
        </div>

        <div class="form-field">
          <label class="form-label">{{ t('ontology.form.fastChatModel') }}</label>
          <ModelSelector
            model-type="KnowledgeQA"
            :selected-model-id="draft.fast_chat_model_id"
            clearable
            @update:selected-model-id="draft.fast_chat_model_id = $event"
            @add-model="handleAddModel"
          />
          <span class="form-hint">{{ t('ontology.form.fastChatModelHint') }}</span>
        </div>

        <div class="form-field">
          <label class="form-label">{{ t('ontology.form.rerankModel') }}</label>
          <ModelSelector
            model-type="Rerank"
            :selected-model-id="draft.rerank_model_id"
            clearable
            @update:selected-model-id="draft.rerank_model_id = $event"
            @add-model="handleAddModel"
          />
          <span class="form-hint">{{ t('ontology.form.rerankModelHint') }}</span>
        </div>

        <div class="form-field form-field--span2">
          <label class="form-label">{{ t('ontology.form.description') }}</label>
          <t-textarea
            v-model="draft.description"
            :autosize="{ minRows: 2, maxRows: 4 }"
            :placeholder="t('ontology.form.descriptionPlaceholder')"
          />
        </div>
      </div>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import ModelSelector from '@/components/ModelSelector.vue'
import { useUIStore } from '@/stores/ui'
import {
  createOntologyDatabase,
  listOntologyRemoteSchemas,
  testOntologyConnection,
  testSavedOntologyConnection,
  updateOntologyDatabase,
  type OntologyDatabase,
  type OntologyDialect,
} from '@/api/ontology'
import {
  ONTOLOGY_SSL_MODES,
  applyDialectChange,
  buildConnectionTestPayload,
  buildCreatePayload,
  buildUpdatePayload,
  createEmptyFormDraft,
  formDraftFromDatabase,
  mergeSchemaOptions,
  resolveConnectionTestStrategy,
  validateOntologyForm,
  type OntologyFormDraft,
} from './ontologyState'

const props = defineProps<{
  database?: OntologyDatabase | null
}>()

const visible = defineModel<boolean>('visible', { default: false })
const emit = defineEmits<{
  saved: [database: OntologyDatabase]
}>()

const { t } = useI18n()
const uiStore = useUIStore()

const isEdit = computed(() => !!props.database?.id)
const draft = ref<OntologyFormDraft>(createEmptyFormDraft())
const fieldErrors = ref<Record<string, string>>({})
const discoveredSchemas = ref<string[]>([])
const submitting = ref(false)
const testingConnection = ref(false)
const fetchingSchemas = ref(false)
const probeFeedback = ref<{ ok: boolean; message: string } | null>(null)

const dialectOptions = computed(() => [
  { label: t('ontology.dialects.postgres'), value: 'postgres' },
  { label: t('ontology.dialects.mysql'), value: 'mysql' },
])

const sslModeOptions = computed(() =>
  ONTOLOGY_SSL_MODES.map((mode) => ({ label: mode, value: mode })),
)

const schemaSelectOptions = computed(() =>
  mergeSchemaOptions(draft.value.schema_whitelist, discoveredSchemas.value).map((s) => ({
    label: s,
    value: s,
  })),
)

watch(
  [visible, () => props.database],
  ([isOpen]) => {
    if (!isOpen) return
    fieldErrors.value = {}
    probeFeedback.value = null
    if (props.database) {
      draft.value = formDraftFromDatabase(props.database)
      discoveredSchemas.value = [...(props.database.schema_whitelist || [])]
    } else {
      draft.value = createEmptyFormDraft()
      discoveredSchemas.value = []
    }
  },
  { immediate: true },
)

function clearError(field: string) {
  if (fieldErrors.value[field]) {
    const next = { ...fieldErrors.value }
    delete next[field]
    fieldErrors.value = next
  }
}

function handleDialectChange(val: unknown) {
  const nextDialect: OntologyDialect = val === 'mysql' ? 'mysql' : 'postgres'
  draft.value = applyDialectChange(draft.value, nextDialect)
}

function handleAddModel() {
  uiStore.openSettings('models')
}

async function runConnectionProbe(reportToast: boolean): Promise<string[] | null> {
  const strategy = resolveConnectionTestStrategy(draft.value, isEdit.value, props.database)
  if (strategy === 'invalid') {
    fieldErrors.value = {
      ...fieldErrors.value,
      ...validateOntologyForm(draft.value),
    }
    return null
  }

  probeFeedback.value = null
  const res =
    strategy === 'saved' && props.database?.id
      ? await testSavedOntologyConnection(props.database.id)
      : await testOntologyConnection(buildConnectionTestPayload(draft.value))
  const data = res.data
  if (data?.ok) {
    const schemas = data.schemas || []
    discoveredSchemas.value = mergeSchemaOptions(discoveredSchemas.value, schemas)
    const msg = t('ontology.messages.testSuccess', { ms: data.latency_ms ?? 0 })
    probeFeedback.value = { ok: true, message: msg }
    if (reportToast) MessagePlugin.success(msg)
    return schemas
  }
  const failMsg = data?.message || t('ontology.messages.testFailed')
  probeFeedback.value = { ok: false, message: failMsg }
  if (reportToast) MessagePlugin.error(failMsg)
  return null
}

async function handleTestConnection() {
  testingConnection.value = true
  try {
    await runConnectionProbe(true)
  } catch (err: any) {
    const msg = err?.message || t('ontology.messages.testFailed')
    probeFeedback.value = { ok: false, message: msg }
    MessagePlugin.error(msg)
  } finally {
    testingConnection.value = false
  }
}

async function handleFetchSchemas() {
  const strategy = resolveConnectionTestStrategy(draft.value, isEdit.value, props.database)
  if (strategy === 'invalid') {
    fieldErrors.value = {
      ...fieldErrors.value,
      ...validateOntologyForm(draft.value),
    }
    return
  }

  fetchingSchemas.value = true
  try {
    let schemas: string[] | null = null
    if (strategy === 'saved' && props.database?.id) {
      const res = await listOntologyRemoteSchemas(props.database.id)
      schemas = res.data?.schemas || []
      discoveredSchemas.value = mergeSchemaOptions(discoveredSchemas.value, schemas)
    } else {
      schemas = await runConnectionProbe(false)
    }
    if (schemas !== null) {
      MessagePlugin.success(t('ontology.messages.fetchSchemasSuccess', { count: schemas.length }))
    }
  } catch (err: any) {
    const msg = err?.message || t('ontology.messages.fetchSchemasFailed')
    probeFeedback.value = { ok: false, message: msg }
    MessagePlugin.error(msg)
  } finally {
    fetchingSchemas.value = false
  }
}

async function handleSubmit() {
  const errors = validateOntologyForm(draft.value)
  fieldErrors.value = errors
  if (Object.keys(errors).length > 0) return

  submitting.value = true
  try {
    const res =
      isEdit.value && props.database?.id
        ? await updateOntologyDatabase(props.database.id, buildUpdatePayload(draft.value))
        : await createOntologyDatabase(buildCreatePayload(draft.value))
    MessagePlugin.success(
      isEdit.value ? t('ontology.messages.updateSuccess') : t('ontology.messages.createSuccess'),
    )
    emit('saved', res.data)
    visible.value = false
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.messages.saveFailed'))
  } finally {
    submitting.value = false
  }
}

function handleClose() {
  visible.value = false
}
</script>

<style scoped lang="less">
.ontology-form-body {
  max-height: 70vh;
  overflow-y: auto;
  padding-right: 4px;
}

.form-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px 14px;
}

.form-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;

  &--span2 {
    grid-column: span 2;
  }
}

.form-label {
  font-size: var(--app-text-sm);
  font-weight: 500;
  color: var(--td-text-color-primary);

  &.required::after {
    content: ' *';
    color: var(--td-error-color);
  }
}

.form-hint {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
  line-height: 16px;
}

.form-error {
  font-size: var(--app-text-xs);
  color: var(--td-error-color);
  line-height: 16px;
}

.probe-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 14px 0 10px;
}
</style>

<template>
  <t-drawer
    :visible="visible"
    :header="drawerTitle"
    size="520px"
    :close-on-overlay-click="false"
    destroy-on-close
    @update:visible="emit('update:visible', $event)"
  >
    <div v-if="targetSummary" class="editor-body">
      <div class="target-banner">
        <span class="mono-text target-name">{{ targetSummary }}</span>
        <t-tag v-if="mode === 'column' && column?.data_type" size="small" variant="light">
          {{ column.data_type }}
        </t-tag>
        <t-tag
          size="small"
          :theme="descriptionCertified ? 'success' : 'default'"
          variant="light"
        >
          {{ descriptionCertified ? t('ontology.detail.certified') : t('ontology.governance.draft') }}
        </t-tag>
      </div>

      <div class="form-field">
        <label class="form-label">{{ t('ontology.governance.descriptionLabel') }}</label>
        <t-textarea
          v-model="description"
          :disabled="!isEditable"
          :autosize="{ minRows: 4, maxRows: 8 }"
          :placeholder="t('ontology.governance.descriptionPlaceholder')"
        />
      </div>

      <div v-if="mode === 'table'" class="switch-row">
        <div class="switch-meta">
          <div class="switch-title">{{ t('ontology.detail.junctionTable') }}</div>
          <div class="switch-hint">{{ t('ontology.governance.junctionHint') }}</div>
        </div>
        <t-switch v-model="isJunctionTable" :disabled="!isEditable" />
      </div>

      <div v-else class="switch-row">
        <div class="switch-meta">
          <div class="switch-title">{{ t('ontology.detail.notUseful') }}</div>
          <div class="switch-hint">{{ t('ontology.governance.notUsefulHint') }}</div>
        </div>
        <t-switch v-model="isNotUseful" :disabled="!isEditable" />
      </div>

      <div class="switch-row">
        <div class="switch-meta">
          <div class="switch-title">{{ t('ontology.governance.certifyLabel') }}</div>
          <div class="switch-hint">{{ t('ontology.governance.certifyHint') }}</div>
        </div>
        <t-switch v-model="descriptionCertified" :disabled="!isEditable" />
      </div>

      <div v-if="mode === 'column'" class="pii-section">
        <div class="pii-section-header">
          <span class="form-label">{{ t('ontology.pii.sectionTitle') }}</span>
          <t-tag v-if="piiCertified" size="small" theme="success" variant="outline">
            {{ t('ontology.pii.certifiedTag') }}
          </t-tag>
        </div>

        <template v-if="isEditable">
          <div class="form-field">
            <label class="sub-label">{{ t('ontology.pii.typeLabel') }}</label>
            <t-select
              :value="piiType"
              :options="piiTypeOptions"
              clearable
              @change="handlePIITypeChange"
            />
          </div>

          <div class="form-field">
            <label class="sub-label">{{ t('ontology.pii.policyLabel') }}</label>
            <t-radio-group v-model="piiPolicy" variant="default-filled" size="small">
              <t-radio-button value="allow">{{ t('ontology.pii.policies.allow') }}</t-radio-button>
              <t-radio-button value="mask">{{ t('ontology.pii.policies.mask') }}</t-radio-button>
              <t-radio-button value="block">{{ t('ontology.pii.policies.block') }}</t-radio-button>
            </t-radio-group>
          </div>

          <div class="switch-row switch-row--inner">
            <div class="switch-meta">
              <div class="switch-title">{{ t('ontology.pii.certifyLabel') }}</div>
              <div class="switch-hint">{{ t('ontology.pii.certifyHint') }}</div>
            </div>
            <t-switch v-model="piiCertified" />
          </div>
        </template>

        <div v-else class="pii-readonly-badges">
          <t-tag
            v-if="piiType || piiPolicy !== 'allow'"
            size="small"
            :theme="piiPolicy === 'block' ? 'danger' : piiPolicy === 'mask' ? 'warning' : 'default'"
            variant="light"
          >
            {{ piiType ? t(`ontology.pii.types.${piiType}`) : t('ontology.pii.types.custom') }}
            ·
            {{ t(`ontology.pii.policies.${piiPolicy}`) }}
          </t-tag>
          <span v-else class="muted-text">{{ t('ontology.pii.none') }}</span>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="drawer-footer">
        <t-button variant="outline" :disabled="saving" @click="emit('update:visible', false)">
          {{ isEditable ? t('common.cancel') : t('common.close') }}
        </t-button>
        <template v-if="isEditable">
          <t-button
            v-if="!descriptionCertified"
            variant="outline"
            theme="success"
            :loading="saving"
            @click="handleSave(true)"
          >
            {{ t('ontology.governance.saveAndCertify') }}
          </t-button>
          <t-button theme="primary" :loading="saving" @click="handleSave(false)">
            {{ t('common.save') }}
          </t-button>
        </template>
      </div>
    </template>
  </t-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  updateOntologyColumn,
  updateOntologyTable,
  type OntologyCatalogTable,
  type OntologyColumn,
  type OntologyPIIPolicy,
  type OntologyPIIType,
  type OntologySyncResult,
} from '@/api/ontology'
import {
  ONTOLOGY_PII_TYPES,
  buildColumnGovernancePayload,
  createColumnEditorDraft,
  defaultPIIPolicyForType,
} from '../ontologyState'

const props = withDefaults(
  defineProps<{
    visible: boolean
    databaseId: string
    mode: 'table' | 'column'
    table?: OntologyCatalogTable | null
    column?: OntologyColumn | null
    canManage?: boolean
  }>(),
  {
    canManage: true,
  },
)

const emit = defineEmits<{
  'update:visible': [value: boolean]
  saved: [payload: { mode: 'table' | 'column'; sync: OntologySyncResult }]
}>()

const { t } = useI18n()

const description = ref('')
const descriptionCertified = ref(false)
const isJunctionTable = ref(false)
const isNotUseful = ref(false)
const piiType = ref<OntologyPIIType>('')
const piiPolicy = ref<Exclude<OntologyPIIPolicy, ''>>('allow')
const piiCertified = ref(false)
const saving = ref(false)

const isEditable = computed(() => props.canManage !== false)

const piiTypeOptions = computed(() => [
  { label: t('ontology.pii.none'), value: '' },
  ...ONTOLOGY_PII_TYPES.map((typeKey) => ({
    label: t(`ontology.pii.types.${typeKey}`),
    value: typeKey,
  })),
])

const drawerTitle = computed(() =>
  props.mode === 'table'
    ? t('ontology.governance.editTableTitle')
    : t('ontology.governance.editColumnTitle'),
)

const targetSummary = computed(() => {
  if (!props.table) return ''
  if (props.mode === 'column' && props.column) {
    return `${props.table.schema_name}.${props.table.name}.${props.column.name}`
  }
  return `${props.table.schema_name}.${props.table.name}`
})

watch(
  () => [props.visible, props.mode, props.table?.id, props.column?.id],
  () => {
    if (!props.visible) return
    if (props.mode === 'table' && props.table) {
      description.value = props.table.description || ''
      descriptionCertified.value = Boolean(props.table.description_certified)
      isJunctionTable.value = Boolean(props.table.is_junction_table)
    } else if (props.mode === 'column' && props.column) {
      const colDraft = createColumnEditorDraft(props.column)
      description.value = colDraft.description
      descriptionCertified.value = colDraft.description_certified
      isNotUseful.value = colDraft.is_not_useful
      piiType.value = colDraft.pii_type
      piiPolicy.value = colDraft.pii_policy
      piiCertified.value = colDraft.pii_certified
    }
  },
  { immediate: true },
)

function handlePIITypeChange(val: unknown) {
  const nextType = String(val || '') as OntologyPIIType
  piiType.value = nextType
  piiPolicy.value = defaultPIIPolicyForType(nextType)
}

async function handleSave(forceCertify: boolean) {
  if (!props.databaseId || !isEditable.value) return
  const nextCertified = forceCertify ? true : descriptionCertified.value
  saving.value = true
  try {
    if (props.mode === 'table') {
      if (!props.table) return
      const res = await updateOntologyTable(props.databaseId, props.table.id, {
        description: description.value.trim(),
        description_certified: nextCertified,
        is_junction_table: isJunctionTable.value,
      })
      MessagePlugin.success(t('ontology.governance.saveSuccess'))
      emit('saved', {
        mode: 'table',
        sync: {
          embedding_synced: res.data.embedding_synced,
          embedding_warning: res.data.embedding_warning,
        },
      })
      emit('update:visible', false)
      return
    }

    if (!props.column) return
    const payload = buildColumnGovernancePayload(
      {
        description: description.value,
        description_certified: descriptionCertified.value,
        is_not_useful: isNotUseful.value,
        pii_type: piiType.value,
        pii_policy: piiPolicy.value,
        pii_certified: piiCertified.value,
      },
      forceCertify,
    )
    const res = await updateOntologyColumn(props.databaseId, props.column.id, payload)
    MessagePlugin.success(t('ontology.governance.saveSuccess'))
    emit('saved', {
      mode: 'column',
      sync: {
        embedding_synced: res.data.embedding_synced,
        embedding_warning: res.data.embedding_warning,
      },
    })
    emit('update:visible', false)
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
  } finally {
    saving.value = false
  }
}
</script>

<style scoped lang="less">
.editor-body {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.target-banner {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 10px 12px;
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
}

.target-name {
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.mono-text {
  font-family: var(--app-font-mono, monospace);
  font-size: var(--app-text-xs);
}

.form-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.form-label {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.sub-label {
  font-size: var(--app-text-xs);
  font-weight: 500;
  color: var(--td-text-color-secondary);
}

.switch-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
}

.switch-row--inner {
  padding: 8px 10px;
}

.switch-meta {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.switch-title {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.switch-hint {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.pii-section {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
}

.pii-section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.pii-readonly-badges {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.muted-text {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

.drawer-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>

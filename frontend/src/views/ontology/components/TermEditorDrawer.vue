<template>
  <t-drawer
    :visible="visible"
    :header="t('ontology.governance.editTermTitle')"
    size="640px"
    :close-on-overlay-click="false"
    destroy-on-close
    @update:visible="emit('update:visible', $event)"
  >
    <div v-if="term" class="term-editor-body">
      <div class="target-banner">
        <span class="mono-text target-name">{{ term.name }}</span>
        <t-tag
          size="small"
          :theme="certified ? 'success' : 'default'"
          variant="light"
        >
          {{ certified ? t('ontology.detail.certified') : t('ontology.governance.draft') }}
        </t-tag>
        <t-tag
          v-if="term.generation_status === 'fallback'"
          size="small"
          theme="warning"
          variant="light"
        >
          {{ t('ontology.detail.fallback') }}
        </t-tag>
      </div>

      <div class="form-field">
        <label class="form-label">{{ t('ontology.governance.termDisplayName') }}</label>
        <t-input
          v-model="displayName"
          :placeholder="term.name"
          :disabled="!canManage"
        />
      </div>

      <div class="form-field">
        <label class="form-label">{{ t('ontology.governance.descriptionLabel') }}</label>
        <t-textarea
          v-model="description"
          :autosize="{ minRows: 3, maxRows: 6 }"
          :placeholder="t('ontology.governance.descriptionPlaceholder')"
          :disabled="!canManage"
        />
      </div>

      <div class="form-field">
        <label class="form-label">{{ t('ontology.detail.synonyms') }}</label>
        <t-tag-input
          v-model="synonyms"
          :placeholder="t('ontology.governance.synonymsPlaceholder')"
          :readonly="!canManage"
          clearable
          @change="handleSynonymsChange"
        />
        <span class="form-hint">{{ t('ontology.governance.synonymsHint') }}</span>
      </div>

      <div class="switch-row">
        <div class="switch-meta">
          <div class="switch-title">{{ t('ontology.governance.certifyLabel') }}</div>
          <div class="switch-hint">{{ t('ontology.governance.termCertifyHint') }}</div>
        </div>
        <t-switch v-model="certified" :disabled="!canManage" />
      </div>

      <div v-if="canManage" class="section-actions">
        <t-button theme="primary" :loading="savingTerm" @click="handleSaveTerm">
          {{ t('ontology.governance.saveTermBtn') }}
        </t-button>
      </div>

      <div v-if="attrDrafts.length > 0" class="attr-section">
        <div class="attr-section-header">
          <h4>{{ t('ontology.detail.attributes') }} ({{ attrDrafts.length }})</h4>
          <span class="form-hint">{{ t('ontology.governance.columnAttrEditHint') }}</span>
        </div>

        <div class="attr-cards">
          <div v-for="item in attrDrafts" :key="item.id" class="attr-card">
            <div class="attr-card-top">
              <div class="attr-col-ref">
                <span class="mono-text">
                  {{ item.schema_name }}.{{ item.table_name }}.{{ item.column_name }}
                </span>
                <t-tag size="small" variant="outline">{{ item.data_type }}</t-tag>
              </div>
              <t-tag
                size="small"
                :theme="item.certified ? 'success' : 'default'"
                variant="light"
              >
                {{ item.certified ? t('ontology.detail.certified') : t('ontology.governance.draft') }}
              </t-tag>
            </div>

            <div class="attr-fields">
              <t-input
                v-model="item.name"
                size="small"
                :placeholder="t('ontology.detail.attrName')"
                :disabled="!canManage"
              />
              <t-textarea
                v-model="item.description"
                :autosize="{ minRows: 2, maxRows: 4 }"
                :placeholder="t('ontology.detail.attrDesc')"
                :disabled="!canManage"
              />
            </div>

            <div v-if="canManage" class="attr-card-footer">
              <label class="inline-switch">
                <span>{{ t('ontology.detail.certified') }}</span>
                <t-switch v-model="item.certified" size="small" />
              </label>
              <t-button
                size="small"
                variant="outline"
                :loading="savingAttrId === item.id"
                @click="handleSaveAttr(item)"
              >
                {{ t('common.save') }}
              </t-button>
            </div>
          </div>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="drawer-footer">
        <t-button variant="outline" @click="emit('update:visible', false)">
          {{ t('common.close') }}
        </t-button>
      </div>
    </template>
  </t-drawer>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  updateOntologyColumnAttribute,
  updateOntologyTerm,
  type OntologyColumnAttribute,
  type OntologySyncResult,
  type OntologyTermDetail,
} from '@/api/ontology'
import { normalizeSynonymList } from '../ontologyState'

interface ColumnAttrDraft {
  id: string
  schema_name: string
  table_name: string
  column_name: string
  data_type: string
  name: string
  description: string
  certified: boolean
}

const props = defineProps<{
  visible: boolean
  databaseId: string
  term?: OntologyTermDetail | null
  canManage: boolean
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
  saved: [payload: { sync?: OntologySyncResult }]
}>()

const { t } = useI18n()

const displayName = ref('')
const description = ref('')
const synonyms = ref<string[]>([])
const certified = ref(false)
const attrDrafts = ref<ColumnAttrDraft[]>([])
const savingTerm = ref(false)
const savingAttrId = ref('')

function syncFromTerm(term?: OntologyTermDetail | null) {
  if (!term) {
    displayName.value = ''
    description.value = ''
    synonyms.value = []
    certified.value = false
    attrDrafts.value = []
    return
  }
  displayName.value = term.display_name || term.name || ''
  description.value = term.description || ''
  synonyms.value = normalizeSynonymList(term.synonyms || [])
  certified.value = Boolean(term.certified)
  attrDrafts.value = (term.attributes || []).map((attr: OntologyColumnAttribute) => ({
    id: attr.id,
    schema_name: attr.schema_name,
    table_name: attr.table_name,
    column_name: attr.column_name,
    data_type: attr.data_type,
    name: attr.name,
    description: attr.description || '',
    certified: Boolean(attr.certified),
  }))
}

watch(
  () => [props.visible, props.term],
  () => {
    if (props.visible) {
      syncFromTerm(props.term)
    }
  },
  { immediate: true },
)

function handleSynonymsChange(val: unknown) {
  if (Array.isArray(val)) {
    synonyms.value = normalizeSynonymList(val.map((item) => String(item)))
  }
}

async function handleSaveTerm() {
  if (!props.databaseId || !props.term) return
  savingTerm.value = true
  try {
    const cleanedSynonyms = normalizeSynonymList(synonyms.value)
    synonyms.value = cleanedSynonyms
    const res = await updateOntologyTerm(props.databaseId, props.term.id, {
      display_name: displayName.value.trim(),
      description: description.value.trim(),
      synonyms: cleanedSynonyms,
      certified: certified.value,
    })
    MessagePlugin.success(t('ontology.governance.saveSuccess'))
    emit('saved', {
      sync: {
        embedding_synced: res.data.embedding_synced,
        embedding_warning: res.data.embedding_warning,
      },
    })
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
  } finally {
    savingTerm.value = false
  }
}

async function handleSaveAttr(item: ColumnAttrDraft) {
  if (!props.databaseId) return
  if (!item.name.trim()) {
    MessagePlugin.warning(t('ontology.governance.attrNameRequired'))
    return
  }
  savingAttrId.value = item.id
  try {
    const res = await updateOntologyColumnAttribute(props.databaseId, item.id, {
      name: item.name.trim(),
      description: item.description.trim(),
      certified: item.certified,
    })
    MessagePlugin.success(t('ontology.governance.saveSuccess'))
    emit('saved', {
      sync: {
        embedding_synced: res.data.embedding_synced,
        embedding_warning: res.data.embedding_warning,
      },
    })
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.governance.saveFailed'))
  } finally {
    savingAttrId.value = ''
  }
}
</script>

<style scoped lang="less">
.term-editor-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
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

.form-hint {
  font-size: var(--app-text-xs);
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

.section-actions {
  display: flex;
  justify-content: flex-end;
}

.attr-section {
  margin-top: 6px;
  padding-top: 14px;
  border-top: 1px solid var(--td-component-stroke);
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.attr-section-header {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;

  h4 {
    margin: 0;
    font-size: var(--app-text-base);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}

.attr-cards {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.attr-card {
  padding: 10px 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.attr-card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.attr-col-ref {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.attr-fields {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.attr-card-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.inline-switch {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.drawer-footer {
  display: flex;
  justify-content: flex-end;
}
</style>

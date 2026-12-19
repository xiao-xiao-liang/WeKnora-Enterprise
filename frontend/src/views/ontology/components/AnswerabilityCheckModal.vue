<template>
  <t-dialog
    v-model:visible="visible"
    :header="t('ontology.answerable.title')"
    width="680px"
    :footer="false"
    destroy-on-close
  >
    <div class="answerable-body">
      <div class="form-field">
        <label class="form-label">{{ t('ontology.answerable.questionLabel') }}</label>
        <t-textarea
          v-model="question"
          :autosize="{ minRows: 2, maxRows: 4 }"
          :placeholder="t('ontology.answerable.questionPlaceholder')"
        />
      </div>

      <div class="controls-row">
        <div class="llm-toggle">
          <t-switch v-model="useLLM" size="small" />
          <div class="llm-toggle-meta">
            <span class="llm-toggle-label">{{ t('ontology.answerable.useLlmLabel') }}</span>
            <span class="llm-toggle-hint">{{ t('ontology.answerable.useLlmHint') }}</span>
          </div>
        </div>
        <t-button
          theme="primary"
          :loading="checking"
          :disabled="!question.trim()"
          @click="handleCheck"
        >
          {{ t('ontology.answerable.runBtn') }}
        </t-button>
      </div>

      <t-alert v-if="errorMsg" theme="error" :message="errorMsg" close-btn @close="errorMsg = ''" />

      <div v-if="result" class="result-panel">
        <div class="result-header">
          <t-tag :theme="statusTheme" variant="light">
            {{ t(`ontology.answerable.status.${result.status}`) }}
          </t-tag>
          <span class="confidence-text">
            {{ t('ontology.answerable.confidence', { value: Math.round((result.confidence || 0) * 100) }) }}
          </span>
          <t-tag v-if="result.llm_used" size="small" theme="primary" variant="outline">
            {{ t('ontology.answerable.llmBadge') }}
          </t-tag>
          <t-tag
            size="small"
            :theme="result.join_connected ? 'success' : 'warning'"
            variant="outline"
          >
            {{
              result.join_connected
                ? t('ontology.answerable.joinConnected')
                : t('ontology.answerable.joinDisconnected')
            }}
          </t-tag>
        </div>

        <p v-if="result.reason" class="result-reason">{{ result.reason }}</p>

        <t-alert
          v-if="result.uncompiled_database_ids.length > 0"
          theme="warning"
          :message="t('ontology.answerable.uncompiledWarning', { ids: result.uncompiled_database_ids.join(', ') })"
        />

        <div v-if="result.blocked_columns.length > 0" class="detail-group detail-group--danger">
          <div class="group-title">{{ t('ontology.answerable.blockedColumns') }}</div>
          <div class="chip-list">
            <t-tag
              v-for="col in result.blocked_columns"
              :key="`${col.database_id}-${col.table_name}-${col.column_name}`"
              size="small"
              theme="danger"
              variant="light"
            >
              {{ formatBlockedColumn(col) }}
            </t-tag>
          </div>
        </div>

        <div v-if="result.missing_concepts.length > 0" class="detail-group">
          <div class="group-title">{{ t('ontology.answerable.missingConcepts') }}</div>
          <div class="chip-list">
            <t-tag
              v-for="item in result.missing_concepts"
              :key="item"
              size="small"
              theme="warning"
              variant="outline"
            >
              {{ item }}
            </t-tag>
          </div>
        </div>

        <div v-if="result.matched_terms.length > 0" class="detail-group">
          <div class="group-title">{{ t('ontology.answerable.matchedTerms') }}</div>
          <div class="chip-list">
            <t-tag
              v-for="tm in result.matched_terms"
              :key="tm.term_id"
              size="small"
              :theme="tm.certified ? 'success' : 'default'"
              variant="light"
            >
              {{ tm.display_name || tm.name }}
            </t-tag>
          </div>
        </div>

        <div v-if="result.matched_tables.length > 0" class="detail-group">
          <div class="group-title">{{ t('ontology.answerable.matchedTables') }}</div>
          <div class="chip-list">
            <t-tag
              v-for="tbl in result.matched_tables"
              :key="tbl.table_id"
              size="small"
              variant="outline"
              class="mono-text"
            >
              {{ tbl.schema_name ? `${tbl.schema_name}.${tbl.table_name}` : tbl.table_name }}
            </t-tag>
          </div>
        </div>

        <div v-if="result.matched_sql_attributes.length > 0" class="detail-group">
          <div class="group-title">{{ t('ontology.answerable.matchedMetrics') }}</div>
          <div class="chip-list">
            <t-tag
              v-for="sa in result.matched_sql_attributes"
              :key="sa.attribute_id"
              size="small"
              :theme="sa.certified ? 'success' : 'primary'"
              variant="light"
            >
              {{ sa.name }}
            </t-tag>
          </div>
        </div>

        <div v-if="result.join_paths.length > 0" class="detail-group">
          <div class="group-title">{{ t('ontology.answerable.joinPaths') }}</div>
          <ul class="join-paths-list">
            <li v-for="(jp, idx) in result.join_paths" :key="idx" class="mono-text">{{ jp }}</li>
          </ul>
        </div>
      </div>

      <div v-else-if="!checking" class="empty-hint">
        {{ t('ontology.answerable.emptyHint') }}
      </div>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  checkOntologyAnswerable,
  type OntologyAnswerableBlockedColumn,
  type OntologyCheckAnswerableResult,
} from '@/api/ontology'

const props = defineProps<{
  databaseId: string
}>()

const visible = defineModel<boolean>('visible', { default: false })
const { t } = useI18n()

const question = ref('')
const useLLM = ref(false)
const checking = ref(false)
const errorMsg = ref('')
const result = ref<OntologyCheckAnswerableResult | null>(null)

const statusTheme = computed(() => {
  if (!result.value) return 'default'
  if (result.value.status === 'answerable') return 'success'
  if (result.value.status === 'partial') return 'warning'
  return 'danger'
})

watch(visible, (open) => {
  if (!open) return
  errorMsg.value = ''
})

function formatBlockedColumn(col: OntologyAnswerableBlockedColumn): string {
  const full = col.schema_name
    ? `${col.schema_name}.${col.table_name}.${col.column_name}`
    : `${col.table_name}.${col.column_name}`
  return `${full} (${col.pii_type || 'custom'} / ${col.pii_policy})`
}

async function handleCheck() {
  const q = question.value.trim()
  if (!props.databaseId || !q) return
  checking.value = true
  errorMsg.value = ''
  try {
    const res = await checkOntologyAnswerable(props.databaseId, {
      question: q,
      use_llm: useLLM.value,
    })
    result.value = res.data
  } catch (err: any) {
    errorMsg.value = err?.message || t('ontology.answerable.checkFailed')
  } finally {
    checking.value = false
  }
}
</script>

<style scoped lang="less">
.answerable-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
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

.controls-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.llm-toggle {
  display: flex;
  align-items: center;
  gap: 10px;
}

.llm-toggle-meta {
  display: flex;
  flex-direction: column;
}

.llm-toggle-label {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
}

.llm-toggle-hint {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.result-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
}

.result-header {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.confidence-text {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.result-reason {
  margin: 0;
  font-size: var(--app-text-sm);
  line-height: 1.5;
  color: var(--td-text-color-primary);
}

.detail-group {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.detail-group--danger .group-title {
  color: var(--td-error-color);
}

.group-title {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-secondary);
}

.chip-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.join-paths-list {
  margin: 0;
  padding-left: 18px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  color: var(--td-text-color-primary);
}

.mono-text {
  font-family: var(--app-font-mono, monospace);
  font-size: var(--app-text-xs);
}

.empty-hint {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
  text-align: center;
  padding: 16px 8px;
}
</style>

<template>
  <div class="compilation-card">
    <div class="compilation-header">
      <div class="compilation-title-group">
        <span class="compilation-title">{{ t('ontology.compile.title') }}</span>
        <t-tag :theme="statusTheme" variant="light" size="small">
          {{ t(`ontology.status.${effectiveStatus}`) }}
        </t-tag>
        <t-tag v-if="latestRun?.mode" variant="outline" size="small">
          {{ latestRun.mode === 'full' ? t('ontology.compile.modeFull') : t('ontology.compile.modeIncremental') }}
        </t-tag>
        <span class="compilation-time">
          {{ lastCompiledLabel }}
        </span>
      </div>
      <div class="compilation-actions">
        <t-button
          variant="outline"
          size="small"
          :loading="loading"
          @click="fetchStatus(false)"
        >
          <template #icon><t-icon name="refresh" /></template>
          {{ t('ontology.actions.refresh') }}
        </t-button>
        <template v-if="canManage">
          <t-button
            theme="primary"
            size="small"
            :disabled="isActive"
            :loading="triggeringMode === 'incremental'"
            @click="handleTrigger('incremental')"
          >
            <template #icon><t-icon name="play-circle" /></template>
            {{ t('ontology.actions.incrementalCompile') }}
          </t-button>
          <t-button
            variant="outline"
            size="small"
            :disabled="isActive"
            :loading="triggeringMode === 'full'"
            @click="confirmFullCompile"
          >
            {{ t('ontology.actions.fullCompile') }}
          </t-button>
        </template>
      </div>
    </div>

    <div v-if="showProgressPanel" class="compilation-body">
      <div class="progress-row">
        <span class="progress-label">{{ t('ontology.compile.progressLabel') }}</span>
        <t-progress
          class="progress-bar"
          :percentage="effectiveProgress"
          :status="progressBarStatus"
          size="small"
        />
      </div>

      <div class="stages-row">
        <div
          v-for="(stage, idx) in COMPILE_STAGES"
          :key="stage"
          class="stage-chip"
          :class="`is-${stageState(stage)}`"
        >
          <span class="stage-index">{{ idx + 1 }}</span>
          <t-icon v-if="stageState(stage) === 'finish'" name="check-circle-filled" size="14px" />
          <t-icon v-else-if="stageState(stage) === 'error'" name="close-circle-filled" size="14px" />
          <t-loading v-else-if="stageState(stage) === 'process'" size="small" />
          <span class="stage-name">{{ t(`ontology.stages.${stage}`) }}</span>
        </div>
      </div>

      <t-alert
        v-if="effectiveStatus === 'failed' && latestRun?.error_message"
        theme="error"
        :title="t('ontology.compile.errorTitle')"
        :message="latestRun.error_message"
        style="margin-top: 10px"
      />

      <div v-if="statEntries.length > 0" class="stats-row">
        <span class="stats-label">{{ t('ontology.compile.lastRunStats') }}:</span>
        <t-tag v-for="entry in statEntries" :key="entry.key" size="small" variant="light">
          {{ entry.key }}: {{ entry.value }}
        </t-tag>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { DialogPlugin, MessagePlugin } from 'tdesign-vue-next'
import {
  getOntologyCompileStatus,
  triggerOntologyCompile,
  type OntologyCompileMode,
  type OntologyCompileStatus,
  type OntologyCompileStatusDTO,
} from '@/api/ontology'
import {
  COMPILE_STAGES,
  getCompileStageState,
  getEffectiveCompileProgress,
  isCompileActive,
  shouldPollCompileStatus,
  type CompilePipelineStage,
} from './ontologyState'

const POLL_INTERVAL_MS = 2500

const props = defineProps<{
  databaseId: string
  canManage: boolean
}>()

const emit = defineEmits<{
  'status-change': [status: OntologyCompileStatusDTO]
  compiled: [status: OntologyCompileStatusDTO]
}>()

const { t } = useI18n()

const statusData = ref<OntologyCompileStatusDTO | null>(null)
const loading = ref(false)
const triggeringMode = ref<OntologyCompileMode | null>(null)
let pollTimer: ReturnType<typeof setTimeout> | null = null
let requestToken = 0
let wasActive = false

const effectiveStatus = computed<OntologyCompileStatus>(() => {
  return statusData.value?.compile_status || 'idle'
})

const latestRun = computed(() => statusData.value?.latest_run || null)
const isActive = computed(() => isCompileActive(effectiveStatus.value))
const effectiveProgress = computed(() => getEffectiveCompileProgress(statusData.value))

const showProgressPanel = computed(() => {
  return effectiveStatus.value !== 'idle' || !!latestRun.value
})

const statusTheme = computed<'default' | 'primary' | 'success' | 'danger' | 'warning'>(() => {
  switch (effectiveStatus.value) {
    case 'succeeded':
      return 'success'
    case 'running':
    case 'pending':
      return 'primary'
    case 'failed':
      return 'danger'
    case 'canceled':
      return 'warning'
    default:
      return 'default'
  }
})

const progressBarStatus = computed<'active' | 'success' | 'error' | 'warning'>(() => {
  switch (effectiveStatus.value) {
    case 'succeeded':
      return 'success'
    case 'failed':
      return 'error'
    case 'canceled':
      return 'warning'
    default:
      return 'active'
  }
})

const lastCompiledLabel = computed(() => {
  const ts = statusData.value?.last_compiled_at
  if (!ts) return t('ontology.neverCompiled')
  return t('ontology.lastCompiledAt', { time: new Date(ts).toLocaleString() })
})

const statEntries = computed(() => {
  const stats = latestRun.value?.stats
  if (!stats || typeof stats !== 'object') return []
  return Object.entries(stats)
    .filter(([, val]) => typeof val === 'number' || typeof val === 'string' || typeof val === 'boolean')
    .slice(0, 8)
    .map(([key, value]) => ({ key, value: String(value) }))
})

function stageState(stage: CompilePipelineStage) {
  return getCompileStageState(stage, effectiveStatus.value, latestRun.value?.stage || '')
}

function clearPollTimer() {
  if (pollTimer !== null) {
    clearTimeout(pollTimer)
    pollTimer = null
  }
}

function scheduleNextPoll(token: number) {
  clearPollTimer()
  if (!shouldPollCompileStatus(statusData.value)) return
  pollTimer = setTimeout(() => {
    void fetchStatus(true, token)
  }, POLL_INTERVAL_MS)
}

async function fetchStatus(silent = false, expectedToken?: number) {
  if (!props.databaseId) return
  const token = expectedToken ?? ++requestToken
  if (!silent) loading.value = true
  try {
    const res = await getOntologyCompileStatus(props.databaseId)
    if (token !== requestToken) return
    const next = res.data
    statusData.value = next
    emit('status-change', next)

    const nowActive = shouldPollCompileStatus(next)
    if (wasActive && !nowActive && next.compile_status === 'succeeded') {
      emit('compiled', next)
    }
    wasActive = nowActive
    if (nowActive) {
      scheduleNextPoll(token)
    } else {
      clearPollTimer()
    }
  } catch (err: any) {
    if (!silent) {
      MessagePlugin.error(err?.message || t('ontology.messages.loadFailed'))
    }
    clearPollTimer()
  } finally {
    if (!silent && token === requestToken) {
      loading.value = false
    }
  }
}

async function handleTrigger(mode: OntologyCompileMode) {
  if (!props.databaseId || isActive.value) return
  triggeringMode.value = mode
  try {
    await triggerOntologyCompile(props.databaseId, mode)
    const modeLabel =
      mode === 'full' ? t('ontology.compile.modeFull') : t('ontology.compile.modeIncremental')
    MessagePlugin.success(t('ontology.messages.compileTriggered', { mode: modeLabel }))
    wasActive = true
    await fetchStatus(true)
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.messages.compileFailed'))
  } finally {
    triggeringMode.value = null
  }
}

function confirmFullCompile() {
  const dialog = DialogPlugin.confirm({
    header: t('ontology.confirm.fullCompileTitle'),
    body: t('ontology.confirm.fullCompileBody'),
    confirmBtn: { content: t('ontology.actions.fullCompile'), theme: 'warning' },
    cancelBtn: t('common.cancel'),
    onConfirm: async () => {
      dialog.hide()
      await handleTrigger('full')
    },
  })
}

watch(
  () => props.databaseId,
  () => {
    clearPollTimer()
    wasActive = false
    statusData.value = null
    void fetchStatus(false)
  },
  { immediate: true },
)

onUnmounted(() => {
  requestToken++
  clearPollTimer()
})

defineExpose({
  refresh: () => fetchStatus(false),
})
</script>

<style scoped lang="less">
.compilation-card {
  padding: 14px 16px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);
}

.compilation-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
}

.compilation-title-group {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.compilation-title {
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.compilation-time {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

.compilation-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.compilation-body {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid color-mix(in srgb, var(--td-component-stroke) 60%, transparent);
}

.progress-row {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 10px;
}

.progress-label {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  flex-shrink: 0;
}

.progress-bar {
  flex: 1;
}

.stages-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.stage-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border-radius: var(--app-radius-sm);
  border: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);

  &.is-finish {
    border-color: color-mix(in srgb, var(--td-success-color) 40%, transparent);
    color: var(--td-success-color);
  }

  &.is-process {
    border-color: color-mix(in srgb, var(--td-brand-color) 50%, transparent);
    color: var(--td-brand-color);
    font-weight: 500;
  }

  &.is-error {
    border-color: color-mix(in srgb, var(--td-error-color) 50%, transparent);
    color: var(--td-error-color);
  }
}

.stage-index {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 16px;
  border-radius: 50%;
  background: color-mix(in srgb, currentColor 14%, transparent);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.stats-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 10px;
}

.stats-label {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}
</style>

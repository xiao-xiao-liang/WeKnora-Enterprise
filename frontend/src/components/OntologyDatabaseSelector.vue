<template>
  <Teleport to="body">
    <div v-if="visible" class="ont-db-overlay" @click="emit('close')">
      <div class="ont-db-dropdown" :style="dropdownStyle" @click.stop @wheel.stop>
        <div class="ont-db-header">
          <span class="ont-db-title">{{ t('input.ontology.selectorTitle') }}</span>
          <span v-if="inheritedFromAgent" class="ont-db-inherited-badge">
            {{ t('input.ontology.inheritedTag') }}
          </span>
        </div>

        <div class="ont-db-search">
          <input
            ref="searchInputRef"
            v-model="searchQuery"
            type="text"
            class="ont-db-search-input"
            :placeholder="t('input.ontology.searchPlaceholder')"
            @keydown.esc="emit('close')"
          />
        </div>

        <div class="ont-db-list" @wheel.stop>
          <div v-if="loading && databases.length === 0" class="ont-db-empty">
            <t-loading size="small" />
          </div>
          <template v-else-if="filteredDatabases.length > 0">
            <div
              v-for="db in filteredDatabases"
              :key="db.id"
              class="ont-db-item"
              :class="{ selected: selectedSet.has(db.id) }"
              @click="emit('toggle', db.id)"
            >
              <div class="ont-checkbox" :class="{ checked: selectedSet.has(db.id) }">
                <svg v-if="selectedSet.has(db.id)" width="12" height="12" viewBox="0 0 12 12" fill="none">
                  <path d="M10 3L4.5 8.5L2 6" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
                </svg>
              </div>
              <div class="ont-db-item-body">
                <div class="ont-db-item-top">
                  <span class="ont-db-name" :title="db.name">{{ db.name }}</span>
                  <span class="ont-db-dialect">
                    {{ db.dialect === 'mysql' ? 'MySQL' : 'PG' }}
                  </span>
                  <span v-if="db.compile_status !== 'succeeded'" class="ont-db-warn">
                    {{ t('input.ontology.notCompiledTag') }}
                  </span>
                </div>
                <span class="ont-db-meta">{{ db.host }}:{{ db.port }} / {{ db.database_name }}</span>
              </div>
            </div>
          </template>
          <div v-else class="ont-db-empty">
            {{ t('input.ontology.empty') }}
          </div>
        </div>

        <div class="ont-db-footer">
          <button
            type="button"
            class="ont-footer-btn"
            :disabled="selectedIds.length === 0"
            @click="emit('clear')"
          >
            {{ t('input.ontology.clearSelection') }}
          </button>
          <button type="button" class="ont-footer-btn is-primary" @click="emit('manage')">
            {{ t('input.ontology.manageLink') }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { OntologyDatabase } from '@/types/ontology'
import { cssViewportSize, getRootZoom, rectToCssPx } from '@/utils/zoom'
import { filterSelectableOntologyDatabases } from './ontologyChatBinding'

const props = withDefaults(
  defineProps<{
    visible: boolean
    anchorEl?: HTMLElement | null
    databases: OntologyDatabase[]
    selectedIds: string[]
    inheritedFromAgent?: boolean
    loading?: boolean
  }>(),
  {
    anchorEl: null,
    inheritedFromAgent: false,
    loading: false,
  },
)

const emit = defineEmits<{
  close: []
  toggle: [id: string]
  clear: []
  manage: []
}>()

const { t } = useI18n()
const searchQuery = ref('')
const searchInputRef = ref<HTMLInputElement | null>(null)
const dropdownStyle = ref<Record<string, string>>({})

const selectedSet = computed(() => new Set(props.selectedIds))
const filteredDatabases = computed(() =>
  filterSelectableOntologyDatabases(props.databases, searchQuery.value),
)

const DROPDOWN_WIDTH = 312
const OFFSET_Y = 8

function updatePosition() {
  const zoom = getRootZoom()
  const { width: vw, height: vh } = cssViewportSize(zoom)
  const anchor = props.anchorEl

  if (!anchor || typeof anchor.getBoundingClientRect !== 'function') {
    dropdownStyle.value = {
      position: 'fixed',
      width: `${DROPDOWN_WIDTH}px`,
      left: `${Math.round((vw - DROPDOWN_WIDTH) / 2)}px`,
      top: `${Math.max(80, Math.round(vh / 2 - 150))}px`,
    }
    return
  }

  const rawRect = anchor.getBoundingClientRect()
  const rect = rectToCssPx(rawRect, zoom)
  const left = Math.max(16, Math.min(Math.max(16, vw - DROPDOWN_WIDTH - 16), Math.floor(rect.left)))
  const spaceAbove = rect.top
  const spaceBelow = vh - rect.bottom

  if (spaceAbove >= 220 || spaceAbove >= spaceBelow) {
    const maxHeight = Math.max(180, Math.min(320, spaceAbove - OFFSET_Y - 20))
    dropdownStyle.value = {
      position: 'fixed',
      width: `${DROPDOWN_WIDTH}px`,
      left: `${left}px`,
      bottom: `${vh - rect.top + OFFSET_Y}px`,
      maxHeight: `${maxHeight}px`,
    }
  } else {
    const maxHeight = Math.max(180, Math.min(320, spaceBelow - OFFSET_Y - 16))
    dropdownStyle.value = {
      position: 'fixed',
      width: `${DROPDOWN_WIDTH}px`,
      left: `${left}px`,
      top: `${Math.floor(rect.bottom + OFFSET_Y)}px`,
      maxHeight: `${maxHeight}px`,
    }
  }
}

let resizeHandler: (() => void) | null = null
let scrollHandler: (() => void) | null = null

function cleanupListeners() {
  if (resizeHandler) {
    window.removeEventListener('resize', resizeHandler)
    resizeHandler = null
  }
  if (scrollHandler) {
    window.removeEventListener('scroll', scrollHandler, true)
    scrollHandler = null
  }
}

watch(
  () => props.visible,
  async (val) => {
    cleanupListeners()
    if (!val) {
      searchQuery.value = ''
      return
    }
    await nextTick()
    updatePosition()
    requestAnimationFrame(() => updatePosition())
    searchInputRef.value?.focus()

    resizeHandler = () => updatePosition()
    scrollHandler = () => updatePosition()
    window.addEventListener('resize', resizeHandler, { passive: true })
    window.addEventListener('scroll', scrollHandler, { passive: true, capture: true })
  },
)

onUnmounted(() => {
  cleanupListeners()
})
</script>

<style scoped lang="less">
.ont-db-overlay {
  position: fixed;
  inset: 0;
  z-index: 9999;
  background: transparent;
}

.ont-db-dropdown {
  display: flex;
  flex-direction: column;
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-lg);
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.14);
  overflow: hidden;
}

.ont-db-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 12px 6px;
}

.ont-db-title {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.ont-db-inherited-badge {
  font-size: var(--app-text-2xs);
  padding: 1px 6px;
  border-radius: var(--app-radius-xs);
  background: color-mix(in srgb, var(--td-brand-color) 12%, transparent);
  color: var(--td-brand-color);
}

.ont-db-search {
  padding: 4px 10px 8px;
}

.ont-db-search-input {
  width: 100%;
  box-sizing: border-box;
  height: 30px;
  padding: 0 10px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-primary);
  font-size: var(--app-text-sm);
  outline: none;

  &:focus {
    border-color: var(--td-brand-color);
  }
}

.ont-db-list {
  flex: 1;
  min-height: 80px;
  max-height: 210px;
  overflow-y: auto;
  padding: 2px 6px;
}

.ont-db-item {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 7px 8px;
  border-radius: var(--app-radius-sm);
  cursor: pointer;

  &:hover {
    background: var(--td-bg-color-container-hover);
  }

  &.selected {
    background: color-mix(in srgb, var(--td-brand-color) 8%, transparent);
  }
}

.ont-checkbox {
  width: 15px;
  height: 15px;
  margin-top: 2px;
  border: 1.5px solid var(--td-component-border);
  border-radius: var(--app-radius-xs);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  background: var(--td-bg-color-container);

  &.checked {
    background: var(--td-brand-color);
    border-color: var(--td-brand-color);
  }
}

.ont-db-item-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.ont-db-item-top {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.ont-db-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--app-text-sm);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.ont-db-dialect {
  font-size: var(--app-text-2xs);
  padding: 0 5px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  flex-shrink: 0;
}

.ont-db-warn {
  font-size: var(--app-text-2xs);
  padding: 0 5px;
  border-radius: var(--app-radius-xs);
  background: color-mix(in srgb, var(--td-warning-color) 15%, transparent);
  color: var(--td-warning-color);
  flex-shrink: 0;
}

.ont-db-meta {
  font-size: var(--app-text-2xs);
  color: var(--td-text-color-placeholder);
  font-family: var(--app-font-mono, monospace);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ont-db-empty {
  padding: 20px 12px;
  text-align: center;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}

.ont-db-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 8px 10px;
  border-top: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-secondarycontainer);
}

.ont-footer-btn {
  border: 0;
  background: transparent;
  padding: 4px 8px;
  border-radius: var(--app-radius-xs);
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  cursor: pointer;

  &:hover:not(:disabled) {
    background: var(--td-bg-color-container-hover);
    color: var(--td-text-color-primary);
  }

  &:disabled {
    opacity: 0.45;
    cursor: default;
  }

  &.is-primary {
    color: var(--td-brand-color);
    font-weight: 500;
  }
}
</style>

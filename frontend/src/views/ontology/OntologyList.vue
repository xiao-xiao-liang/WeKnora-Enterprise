<template>
  <div class="ontology-list-container">
    <div class="ontology-list-content">
      <div class="header" style="--wails-draggable: drag">
        <div class="header-title" style="--wails-draggable: drag">
          <div class="title-row" style="--wails-draggable: drag">
            <h2 style="--wails-draggable: drag">
              <img class="header-icon-img" src="@/assets/img/ontology-green.svg" alt="" aria-hidden="true" />
              {{ t('ontology.title') }}
            </h2>
            <div class="header-actions" style="--wails-draggable: no-drag">
              <t-input
                v-model="keyword"
                class="search-input"
                clearable
                :placeholder="t('ontology.searchPlaceholder')"
              >
                <template #prefix-icon><t-icon name="search" /></template>
              </t-input>
              <t-button
                v-if="canManage"
                theme="primary"
                size="medium"
                style="--wails-draggable: no-drag"
                @click="openCreateModal"
              >
                <template #icon><t-icon name="add" /></template>
                {{ t('ontology.createDatabase') }}
              </t-button>
            </div>
          </div>
          <p class="header-subtitle" style="--wails-draggable: drag">
            {{ t('ontology.subtitle') }}
          </p>
        </div>
      </div>

      <div class="ontology-list-main">
        <div v-if="loading && databases.length === 0" class="ontology-card-wrap">
          <div v-for="n in 4" :key="`skel-${n}`" class="ontology-card is-skeleton">
            <div class="card-header">
              <t-skeleton
                animation="gradient"
                :row-col="[[{ width: '28px', height: '28px', type: 'circle' }, { width: '55%', height: '18px' }]]"
              />
            </div>
            <div class="card-content">
              <t-skeleton
                animation="gradient"
                :row-col="[{ width: '100%', height: '14px' }, { width: '75%', height: '14px' }]"
              />
            </div>
            <div class="card-bottom">
              <t-skeleton
                animation="gradient"
                :row-col="[[{ width: '68px', height: '20px', type: 'rect' }, { width: '84px', height: '20px', type: 'rect' }]]"
              />
            </div>
          </div>
        </div>

        <EmptyState
          v-else-if="!loading && databases.length === 0"
          icon="data-base"
          :title="t('ontology.emptyTitle')"
          :description="t('ontology.emptyDesc')"
        >
          <t-button v-if="canManage" theme="primary" @click="openCreateModal">
            <template #icon><t-icon name="add" /></template>
            {{ t('ontology.createDatabase') }}
          </t-button>
        </EmptyState>

        <EmptyState
          v-else-if="!loading && filteredDatabases.length === 0"
          icon="search"
          :title="t('common.noResult')"
        >
          <t-button variant="outline" @click="keyword = ''">{{ t('common.clear') }}</t-button>
        </EmptyState>

        <div v-else class="ontology-card-wrap">
          <div
            v-for="db in filteredDatabases"
            :key="db.id"
            class="ontology-card"
            role="link"
            tabindex="0"
            @click="openDetail(db)"
            @keydown.enter.self.prevent="openDetail(db)"
            @keydown.space.self.prevent="openDetail(db)"
          >
            <div class="card-header">
              <div class="card-header-left">
                <span class="db-badge-icon" :class="`is-${db.dialect}`">
                  <t-icon name="data-base" size="16px" />
                </span>
                <span class="card-title" :title="db.name">{{ db.name }}</span>
              </div>

              <t-popup
                :visible="openMoreId === db.id"
                trigger="click"
                overlayClassName="card-more-popup"
                destroy-on-close
                placement="bottom-right"
                @update:visible="(v: boolean) => { openMoreId = v ? db.id : null }"
              >
                <button
                  type="button"
                  class="more-wrap"
                  :class="{ 'active-more': openMoreId === db.id }"
                  :aria-label="t('common.expand')"
                  :aria-expanded="openMoreId === db.id"
                  aria-haspopup="true"
                  @click.stop
                >
                  <t-icon name="ellipsis" size="16px" />
                </button>
                <template #content>
                  <div class="popup-menu" @click.stop>
                    <div class="popup-menu-item" @click="openDetail(db)">
                      <t-icon class="menu-icon" name="browse" />
                      <span>{{ t('ontology.actions.viewDetail') }}</span>
                    </div>
                    <div v-if="canManage" class="popup-menu-item" @click="handleTestSaved(db)">
                      <t-icon class="menu-icon" name="link" />
                      <span>{{ t('ontology.actions.testConnection') }}</span>
                    </div>
                    <div v-if="canManage" class="popup-menu-item" @click="openEditModal(db)">
                      <t-icon class="menu-icon" name="edit-1" />
                      <span>{{ t('ontology.actions.edit') }}</span>
                    </div>
                    <div v-if="canManage" class="popup-menu-item delete" @click="confirmDelete(db)">
                      <t-icon class="menu-icon" name="delete" />
                      <span>{{ t('ontology.actions.delete') }}</span>
                    </div>
                  </div>
                </template>
              </t-popup>
            </div>

            <div class="card-content">
              <div class="card-endpoint" :title="`${db.host}:${db.port}/${db.database_name}`">
                {{ db.host }}:{{ db.port }} / {{ db.database_name }}
              </div>
              <div class="card-description" :class="{ 'is-empty': !db.description }">
                {{ db.description || t('ontology.noDescription') }}
              </div>
            </div>

            <div class="card-bottom">
              <div class="feature-badges">
                <t-tag size="small" variant="light">
                  {{ t(`ontology.dialects.${db.dialect}`) }}
                </t-tag>
                <t-tag size="small" variant="light" :theme="statusTheme(db.compile_status)">
                  {{ t(`ontology.status.${db.compile_status || 'idle'}`) }}
                </t-tag>
                <span class="schema-count-text">
                  {{
                    db.schema_whitelist?.length
                      ? t('ontology.schemaWhitelistCount', { count: db.schema_whitelist.length })
                      : t('ontology.allSchemas')
                  }}
                </span>
              </div>
              <span class="compiled-time">
                {{
                  db.last_compiled_at
                    ? new Date(db.last_compiled_at).toLocaleDateString()
                    : t('ontology.neverCompiled')
                }}
              </span>
            </div>
          </div>
        </div>
      </div>
    </div>

    <DatabaseFormModal
      v-model:visible="formVisible"
      :database="editingDatabase"
      @saved="handleSaved"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { DialogPlugin, MessagePlugin } from 'tdesign-vue-next'
import EmptyState from '@/components/EmptyState.vue'
import { useAuthStore } from '@/stores/auth'
import {
  deleteOntologyDatabase,
  listOntologyDatabases,
  testSavedOntologyConnection,
  type OntologyCompileStatus,
  type OntologyDatabase,
} from '@/api/ontology'
import DatabaseFormModal from './DatabaseFormModal.vue'
import { filterOntologyDatabases } from './ontologyState'

const { t } = useI18n()
const router = useRouter()
const authStore = useAuthStore()

const databases = ref<OntologyDatabase[]>([])
const loading = ref(false)
const keyword = ref('')
const openMoreId = ref<string | null>(null)
const formVisible = ref(false)
const editingDatabase = ref<OntologyDatabase | null>(null)

const canManage = computed(() => authStore.hasRole('admin'))
const filteredDatabases = computed(() => filterOntologyDatabases(databases.value, keyword.value))

function statusTheme(status?: OntologyCompileStatus): 'default' | 'primary' | 'success' | 'danger' | 'warning' {
  switch (status) {
    case 'succeeded':
      return 'success'
    case 'pending':
    case 'running':
      return 'primary'
    case 'failed':
      return 'danger'
    case 'canceled':
      return 'warning'
    default:
      return 'default'
  }
}

async function loadDatabases() {
  loading.value = true
  try {
    const res = await listOntologyDatabases()
    databases.value = Array.isArray(res.data) ? res.data : []
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.messages.loadFailed'))
  } finally {
    loading.value = false
  }
}

function openCreateModal() {
  editingDatabase.value = null
  formVisible.value = true
}

function openEditModal(db: OntologyDatabase) {
  openMoreId.value = null
  editingDatabase.value = db
  formVisible.value = true
}

function openDetail(db: OntologyDatabase) {
  openMoreId.value = null
  router.push(`/platform/ontology/${encodeURIComponent(db.id)}`)
}

async function handleTestSaved(db: OntologyDatabase) {
  openMoreId.value = null
  try {
    const res = await testSavedOntologyConnection(db.id)
    if (res.data?.ok) {
      MessagePlugin.success(t('ontology.messages.testSuccess', { ms: res.data.latency_ms ?? 0 }))
    } else {
      MessagePlugin.error(res.data?.message || t('ontology.messages.testFailed'))
    }
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('ontology.messages.testFailed'))
  }
}

function confirmDelete(db: OntologyDatabase) {
  openMoreId.value = null
  const dialog = DialogPlugin.confirm({
    header: t('ontology.confirm.deleteTitle'),
    body: t('ontology.confirm.deleteBody', { name: db.name }),
    confirmBtn: { content: t('common.delete'), theme: 'danger' },
    cancelBtn: t('common.cancel'),
    onConfirm: async () => {
      try {
        await deleteOntologyDatabase(db.id)
        MessagePlugin.success(t('ontology.messages.deleteSuccess'))
        dialog.hide()
        await loadDatabases()
      } catch (err: any) {
        MessagePlugin.error(err?.message || t('ontology.messages.deleteFailed'))
      }
    },
  })
}

async function handleSaved() {
  await loadDatabases()
}

onMounted(() => {
  void loadDatabases()
})
</script>

<style scoped lang="less">
@import (reference) '@/components/css/resource-card.less';

.ontology-list-container {
  flex: 1;
  min-width: 0;
  min-height: 0;
  height: 100%;
  display: flex;
}

.ontology-list-content {
  .resource-list-content();
}

.ontology-list-main {
  .resource-list-main();
}

.header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 16px;
  padding-right: 12px;

  .header-title {
    width: 100%;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .title-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
  }

  h2 {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0;
    color: var(--td-text-color-primary);
    font-family: var(--app-font-family);
    font-size: var(--app-text-4xl);
    font-weight: 600;
    line-height: 32px;
  }
}

.header-icon-img {
  width: 24px;
  height: 24px;
}

.header-subtitle {
  margin: 0;
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-base);
  line-height: 20px;
}

.header-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.search-input {
  width: 240px;
}

.ontology-card-wrap {
  .resource-card-grid();
}

.ontology-card {
  .resource-card();
  .resource-card-quiet();
  min-height: 152px;
}

.db-badge-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: var(--app-radius-sm);
  background: color-mix(in srgb, var(--td-brand-color) 12%, transparent);
  color: var(--td-brand-color);
  flex-shrink: 0;

  &.is-mysql {
    background: color-mix(in srgb, var(--td-warning-color) 14%, transparent);
    color: var(--td-warning-color);
  }
}

.card-endpoint {
  font-family: var(--app-font-mono, monospace);
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  margin-bottom: 4px;
}

.schema-count-text,
.compiled-time {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

.popup-menu {
  display: flex;
  flex-direction: column;
  min-width: 136px;
  padding: 4px;
}

.popup-menu-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 7px 10px;
  border-radius: var(--app-radius-xs);
  cursor: pointer;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);

  &:hover {
    background: var(--td-bg-color-container-hover);
  }

  &.delete {
    color: var(--td-error-color);
  }
}
</style>

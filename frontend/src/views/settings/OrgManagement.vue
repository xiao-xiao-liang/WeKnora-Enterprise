<template>
  <div class="org-management">
    <div class="section-header">
      <div class="section-header-row">
        <div>
          <h2>{{ $t('settings.orgManagement.title') }}</h2>
          <p class="section-description">{{ $t('settings.orgManagement.description') }}</p>
        </div>
      </div>
    </div>

    <t-tabs v-model="activeTab" class="org-tabs">
      <!-- Tab 1: Departments & Members -->
      <t-tab-panel value="departments" :label="$t('settings.orgManagement.tabs.departments')">
        <div class="dept-members-layout">
          <!-- Left: Interactive Department Tree -->
          <div class="dept-tree-pane">
            <div class="pane-toolbar">
              <span class="pane-title">{{ $t('settings.orgManagement.departments.treeTitle') }}</span>
              <div class="pane-toolbar-actions">
                <t-tooltip :content="$t('settings.orgManagement.common.expandAll')" placement="top">
                  <t-button
                    size="small"
                    variant="text"
                    shape="square"
                    :aria-label="$t('settings.orgManagement.common.expandAll')"
                    @click="expandAllDepts"
                  >
                    <t-icon name="unfold-more" size="15px" />
                  </t-button>
                </t-tooltip>
                <t-tooltip :content="$t('settings.orgManagement.common.collapseAll')" placement="top">
                  <t-button
                    size="small"
                    variant="text"
                    shape="square"
                    :aria-label="$t('settings.orgManagement.common.collapseAll')"
                    @click="collapseAllDepts"
                  >
                    <t-icon name="unfold-less" size="15px" />
                  </t-button>
                </t-tooltip>
                <t-button size="small" theme="primary" variant="outline" @click="openDeptModal()">
                  <template #icon><t-icon name="add" /></template>
                  {{ $t('settings.orgManagement.departments.add') }}
                </t-button>
              </div>
            </div>

            <t-input
              v-model="deptSearchKeyword"
              clearable
              size="small"
              class="dept-search-input"
              :placeholder="$t('settings.orgManagement.departments.searchPlaceholder')"
            >
              <template #prefix-icon><t-icon name="search" /></template>
            </t-input>

            <div class="dept-filter-list">
              <div
                class="dept-node-row"
                :class="{ active: selectedDeptFilter === '__all__' }"
                @click="selectedDeptFilter = '__all__'"
              >
                <t-icon name="usergroup" size="15px" class="dept-folder-icon" />
                <span class="dept-node-name">{{ $t('settings.orgManagement.departments.allMembers') }}</span>
                <span class="dept-node-count">{{ members.length }}</span>
              </div>
              <div
                class="dept-node-row"
                :class="{ active: selectedDeptFilter === '__unassigned__' }"
                @click="selectedDeptFilter = '__unassigned__'"
              >
                <t-icon name="user-unknown" size="15px" class="dept-folder-icon" />
                <span class="dept-node-name">{{ $t('settings.orgManagement.departments.unassigned') }}</span>
                <span class="dept-node-count">{{ unassignedCount }}</span>
              </div>

              <div class="dept-list-divider" />

              <div v-if="deptSearchKeyword.trim() && visibleDeptRows.length === 0" class="dept-empty-search">
                {{ $t('settings.orgManagement.departments.noMatch') }}
              </div>

              <div
                v-for="row in visibleDeptRows"
                :key="row.dept.id"
                class="dept-node-row dept-tree-row"
                :class="{
                  active: selectedDeptFilter === row.dept.id,
                  'is-menu-open': deptMenuOpenId === row.dept.id,
                  'is-search-match': deptFilterResult.matchedIds.has(row.dept.id),
                }"
                :style="{ paddingLeft: `${8 + row.depth * 16}px` }"
                @click="selectedDeptFilter = row.dept.id"
              >
                <button
                  v-if="row.hasChildren"
                  type="button"
                  class="dept-expand-btn"
                  :aria-label="isDeptExpanded(row.dept.id) ? $t('settings.orgManagement.common.collapseAll') : $t('settings.orgManagement.common.expandAll')"
                  @click.stop="toggleDeptExpand(row.dept.id)"
                >
                  <t-icon :name="isDeptExpanded(row.dept.id) ? 'chevron-down' : 'chevron-right'" size="14px" />
                </button>
                <span v-else class="dept-expand-placeholder" />

                <t-icon
                  :name="row.hasChildren && isDeptExpanded(row.dept.id) ? 'folder-open' : 'folder'"
                  size="14px"
                  class="dept-folder-icon"
                />
                <span class="dept-node-name" :title="deptIndex.pathMap.get(row.dept.id) || row.dept.name">
                  {{ row.dept.name }}
                </span>

                <div class="dept-node-trailing">
                  <t-tooltip
                    :content="
                      $t('settings.orgManagement.departments.directAndTotalHint', {
                        direct: deptCounts.directCountByDept[row.dept.id] ?? 0,
                        total: deptCounts.subtreeCountByDept[row.dept.id] ?? 0,
                      })
                    "
                    placement="top"
                  >
                    <span class="dept-node-count">
                      {{ deptCounts.subtreeCountByDept[row.dept.id] ?? 0 }}
                    </span>
                  </t-tooltip>

                  <div class="dept-row-actions" @click.stop>
                    <t-tooltip :content="$t('settings.orgManagement.departments.addSub')" placement="top">
                      <t-button
                        size="small"
                        variant="text"
                        shape="square"
                        :aria-label="$t('settings.orgManagement.departments.addSub')"
                        @click="openDeptModal(undefined, row.dept.id)"
                      >
                        <t-icon name="add" size="13px" />
                      </t-button>
                    </t-tooltip>
                    <t-popup
                      :visible="deptMenuOpenId === row.dept.id"
                      trigger="click"
                      placement="bottom-right"
                      destroy-on-close
                      :z-index="3050"
                      overlay-class-name="org-dept-menu-popup"
                      @visible-change="(val: boolean) => onDeptMenuVisibleChange(row.dept.id, val)"
                    >
                      <t-button
                        size="small"
                        variant="text"
                        shape="square"
                        :aria-label="$t('settings.orgManagement.common.actions')"
                      >
                        <t-icon name="more" size="13px" />
                      </t-button>
                      <template #content>
                        <div class="popup-menu" @click.stop>
                          <div
                            class="popup-menu-item"
                            @click="closeDeptMenu(); openDeptModal(undefined, row.dept.id)"
                          >
                            <t-icon name="add" class="menu-icon" />
                            <span>{{ $t('settings.orgManagement.departments.addSub') }}</span>
                          </div>
                          <div
                            class="popup-menu-item"
                            @click="closeDeptMenu(); openDeptModal(row.dept)"
                          >
                            <t-icon name="edit" class="menu-icon" />
                            <span>{{ $t('common.edit') }}</span>
                          </div>
                          <t-tooltip
                            v-if="row.hasChildren"
                            :content="$t('settings.orgManagement.departments.deleteDisabledHasChildren')"
                            placement="left"
                          >
                            <div class="popup-menu-item is-disabled">
                              <t-icon name="delete" class="menu-icon" />
                              <span>{{ $t('common.delete') }}</span>
                            </div>
                          </t-tooltip>
                          <div
                            v-else
                            class="popup-menu-item delete"
                            @click="closeDeptMenu(); confirmDeleteDept(row.dept)"
                          >
                            <t-icon name="delete" class="menu-icon" />
                            <span>{{ $t('common.delete') }}</span>
                          </div>
                        </div>
                      </template>
                    </t-popup>
                  </div>
                </div>
              </div>
            </div>
          </div>

          <!-- Right: Department Context + Member Table -->
          <div class="members-table-pane">
            <!-- Selected Department Context Banner -->
            <div v-if="selectedDept" class="dept-context-bar">
              <div class="dept-context-main">
                <div class="dept-breadcrumb">
                  <template v-for="(crumb, cIdx) in selectedDeptBreadcrumbs" :key="crumb.id">
                    <button
                      v-if="cIdx < selectedDeptBreadcrumbs.length - 1"
                      type="button"
                      class="dept-crumb-btn"
                      @click="selectedDeptFilter = crumb.id"
                    >
                      {{ crumb.name }}
                    </button>
                    <span v-else class="dept-crumb-current">{{ crumb.name }}</span>
                    <t-icon
                      v-if="cIdx < selectedDeptBreadcrumbs.length - 1"
                      name="chevron-right"
                      size="13px"
                      class="dept-crumb-sep"
                    />
                  </template>
                  <t-tag size="small" variant="light" class="dept-context-count-tag">
                    {{
                      $t('settings.orgManagement.common.memberUnit', {
                        count: includeSubDeptMembers
                          ? (deptCounts.subtreeCountByDept[selectedDept.id] ?? 0)
                          : (deptCounts.directCountByDept[selectedDept.id] ?? 0),
                      })
                    }}
                  </t-tag>
                </div>

                <div class="dept-leaders-row">
                  <span class="dept-leaders-label">{{ $t('settings.orgManagement.departments.leadersLabel') }}:</span>
                  <template v-if="selectedDeptLeaders.length > 0">
                    <t-tag
                      v-for="leader in selectedDeptLeaders"
                      :key="leader.user_id"
                      size="small"
                      theme="primary"
                      variant="light"
                    >
                      {{ leader.username }}
                    </t-tag>
                  </template>
                  <span v-else class="muted-text">{{ $t('settings.orgManagement.departments.noLeaders') }}</span>
                </div>
              </div>

              <div class="dept-context-actions">
                <t-checkbox v-model="includeSubDeptMembers" class="subdept-toggle">
                  {{ $t('settings.orgManagement.departments.includeSubMembers') }}
                </t-checkbox>
                <t-button size="small" theme="primary" variant="outline" @click="openAddMembersModal">
                  <template #icon><t-icon name="user-add" /></template>
                  {{ $t('settings.orgManagement.departments.addMembers') }}
                </t-button>
                <t-button size="small" variant="outline" @click="openDeptModal(undefined, selectedDept.id)">
                  <template #icon><t-icon name="add" /></template>
                  {{ $t('settings.orgManagement.departments.addSub') }}
                </t-button>
                <t-button size="small" variant="text" @click="openDeptModal(selectedDept)">
                  <template #icon><t-icon name="edit" /></template>
                  {{ $t('common.edit') }}
                </t-button>
              </div>
            </div>

            <!-- Filter Bar -->
            <div class="members-filter-toolbar">
              <t-input
                v-model="memberKeyword"
                clearable
                size="small"
                class="member-search-input"
                :placeholder="$t('settings.orgManagement.members.searchPlaceholder')"
              >
                <template #prefix-icon><t-icon name="search" /></template>
              </t-input>
              <t-select
                v-model="filterRankId"
                clearable
                size="small"
                class="member-filter-select"
                :placeholder="$t('settings.orgManagement.members.filterRankPlaceholder')"
              >
                <t-option v-for="r in sortedRanks" :key="r.id" :value="r.id" :label="`${r.name} (L${r.level})`" />
              </t-select>
              <t-select
                v-model="filterTagId"
                clearable
                size="small"
                class="member-filter-select"
                :placeholder="$t('settings.orgManagement.members.filterTagPlaceholder')"
              >
                <t-option v-for="tag in identityTags" :key="tag.id" :value="tag.id" :label="tag.name" />
              </t-select>
            </div>

            <!-- Batch Action Bar -->
            <div v-if="selectedMemberIds.length > 0" class="batch-action-bar">
              <span class="batch-selected-text">
                {{ $t('settings.orgManagement.members.selectedCount', { count: selectedMemberIds.length }) }}
              </span>
              <div class="batch-action-btns">
                <t-button size="small" variant="outline" @click="openBatchDeptModal">
                  {{ $t('settings.orgManagement.members.batchSetDept') }}
                </t-button>
                <t-button size="small" variant="outline" @click="openBatchRankModal">
                  {{ $t('settings.orgManagement.members.batchSetRank') }}
                </t-button>
                <t-button size="small" variant="outline" @click="openBatchTagModal">
                  {{ $t('settings.orgManagement.members.batchAddTags') }}
                </t-button>
                <t-button size="small" variant="text" @click="selectedMemberIds = []">
                  {{ $t('settings.orgManagement.members.clearSelection') }}
                </t-button>
              </div>
            </div>

            <div class="members-table-scroll">
              <div v-if="!loading && filteredMembers.length === 0" class="empty-members-wrap">
                <t-empty :description="$t('settings.orgManagement.members.emptyTitle')" />
              </div>
              <div v-else class="org-table-shell">
                <t-table
                  row-key="user_id"
                  :data="filteredMembers"
                  :columns="memberColumns"
                  :loading="loading"
                  :selected-row-keys="selectedMemberIds"
                  size="small"
                  hover
                  @select-change="onMemberSelectChange"
                >
                  <template #username="{ row }">
                    <div class="member-cell-with-avatar">
                      <div class="member-avatar">{{ getInitials(row.username || row.email) }}</div>
                      <div class="member-name-cell">
                        <div class="member-name-top">
                          <span class="member-name-primary" :title="row.username">{{ row.username }}</span>
                          <t-tag
                            v-if="row.tenant_role === 'owner' || row.tenant_role === 'admin'"
                            size="small"
                            variant="light-outline"
                            :theme="row.tenant_role === 'owner' ? 'warning' : 'primary'"
                          >
                            {{ row.tenant_role === 'owner' ? 'Owner' : 'Admin' }}
                          </t-tag>
                        </div>
                        <span class="member-email-sub" :title="row.email">{{ row.email }}</span>
                      </div>
                    </div>
                  </template>
                  <template #departments="{ row }">
                    <div class="tag-group-wrap">
                      <template v-if="row.departments && row.departments.length">
                        <t-tooltip
                          v-for="d in row.departments"
                          :key="d.department_id"
                          :content="deptIndex.pathMap.get(d.department_id) || d.department_name"
                          placement="top"
                        >
                          <t-tag
                            size="small"
                            :theme="d.is_leader ? 'primary' : 'default'"
                            :variant="d.is_primary ? 'light-outline' : 'light'"
                          >
                            {{ d.department_name }}
                            <template v-if="d.is_leader"> · {{ $t('settings.orgManagement.members.leaderBadge') }}</template>
                          </t-tag>
                        </t-tooltip>
                      </template>
                      <span v-else class="muted-text">-</span>
                    </div>
                  </template>
                  <template #rank="{ row }">
                    <t-tag v-if="row.rank_name" size="small" variant="outline">
                      {{ row.rank_name }} (L{{ row.rank_level ?? 0 }})
                    </t-tag>
                    <span v-else class="muted-text">-</span>
                  </template>
                  <template #identity_tags="{ row }">
                    <div class="tag-group-wrap">
                      <template v-if="row.identity_tags && row.identity_tags.length">
                        <span
                          v-for="tag in row.identity_tags"
                          :key="tag.id"
                          class="identity-tag-pill"
                        >
                          <span
                            class="tag-color-dot"
                            :style="{ backgroundColor: tag.color || 'var(--td-brand-color)' }"
                          />
                          <span>{{ tag.name }}</span>
                        </span>
                      </template>
                      <span v-else class="muted-text">-</span>
                    </div>
                  </template>
                  <template #op="{ row }">
                    <t-button size="small" variant="text" theme="primary" @click="openMemberModal(row)">
                      {{ $t('common.edit') }}
                    </t-button>
                  </template>
                </t-table>
              </div>
            </div>
          </div>
        </div>
      </t-tab-panel>

      <!-- Tab 2: Ranks -->
      <t-tab-panel value="ranks" :label="$t('settings.orgManagement.tabs.ranks')">
        <div class="tab-top-bar">
          <span class="muted-text">{{ $t('settings.orgManagement.ranks.hint') }}</span>
          <t-button size="small" theme="primary" @click="openRankModal()">
            <template #icon><t-icon name="add" /></template>
            {{ $t('settings.orgManagement.ranks.add') }}
          </t-button>
        </div>
        <div class="tab-table-scroll">
          <div class="org-table-shell">
            <t-table row-key="id" :data="sortedRanks" :columns="rankColumns" :loading="loading" size="small" hover>
              <template #level="{ row }">
                <t-tag size="small" variant="light" theme="primary">L{{ row.level }}</t-tag>
              </template>
              <template #member_count="{ row }">
                <span>{{ rankMemberCountMap[row.id] ?? 0 }}</span>
              </template>
              <template #op="{ row }">
                <t-space size="small">
                  <t-button size="small" variant="text" theme="primary" @click="openRankModal(row)">
                    {{ $t('common.edit') }}
                  </t-button>
                  <t-popconfirm
                    :content="$t('settings.orgManagement.ranks.deleteConfirm', { name: row.name })"
                    @confirm="handleDeleteRank(row)"
                  >
                    <t-button size="small" variant="text" theme="danger">{{ $t('common.delete') }}</t-button>
                  </t-popconfirm>
                </t-space>
              </template>
            </t-table>
          </div>
        </div>
      </t-tab-panel>

      <!-- Tab 3: Identity Tags -->
      <t-tab-panel value="identity_tags" :label="$t('settings.orgManagement.tabs.identityTags')">
        <div class="tab-top-bar">
          <span class="muted-text">{{ $t('settings.orgManagement.identityTags.hint') }}</span>
          <t-button size="small" theme="primary" @click="openTagModal()">
            <template #icon><t-icon name="add" /></template>
            {{ $t('settings.orgManagement.identityTags.add') }}
          </t-button>
        </div>
        <div class="tab-table-scroll">
          <div class="org-table-shell">
            <t-table row-key="id" :data="identityTags" :columns="tagColumns" :loading="loading" size="small" hover>
              <template #name="{ row }">
                <span class="identity-tag-pill">
                  <span
                    class="tag-color-dot"
                    :style="{ backgroundColor: row.color || 'var(--td-brand-color)' }"
                  />
                  <span>{{ row.name }}</span>
                </span>
              </template>
              <template #member_count="{ row }">
                <span>{{ tagMemberCountMap[row.id] ?? 0 }}</span>
              </template>
              <template #op="{ row }">
                <t-space size="small">
                  <t-button size="small" variant="text" theme="primary" @click="openTagModal(row)">
                    {{ $t('common.edit') }}
                  </t-button>
                  <t-popconfirm
                    :content="$t('settings.orgManagement.identityTags.deleteConfirm', { name: row.name })"
                    @confirm="handleDeleteTag(row)"
                  >
                    <t-button size="small" variant="text" theme="danger">{{ $t('common.delete') }}</t-button>
                  </t-popconfirm>
                </t-space>
              </template>
            </t-table>
          </div>
        </div>
      </t-tab-panel>

      <!-- Tab 4: User Groups -->
      <t-tab-panel value="groups" :label="$t('settings.orgManagement.tabs.groups')">
        <div class="tab-top-bar">
          <span class="muted-text">{{ $t('settings.orgManagement.groups.hint') }}</span>
          <t-button size="small" theme="primary" @click="openGroupModal()">
            <template #icon><t-icon name="add" /></template>
            {{ $t('settings.orgManagement.groups.add') }}
          </t-button>
        </div>
        <div class="tab-table-scroll">
          <div class="org-table-shell">
            <t-table row-key="id" :data="groups" :columns="groupColumns" :loading="loading" size="small" hover>
              <template #member_count="{ row }">
                <span>{{ (row.member_ids || []).length }}</span>
              </template>
              <template #member_preview="{ row }">
                <div class="tag-group-wrap">
                  <template v-if="(row.member_ids || []).length > 0">
                    <t-tag
                      v-for="uid in (row.member_ids || []).slice(0, 4)"
                      :key="uid"
                      size="small"
                      variant="light"
                    >
                      {{ memberNameById[uid] || uid }}
                    </t-tag>
                    <t-tag v-if="(row.member_ids || []).length > 4" size="small" variant="outline">
                      +{{ (row.member_ids || []).length - 4 }}
                    </t-tag>
                  </template>
                  <span v-else class="muted-text">-</span>
                </div>
              </template>
              <template #op="{ row }">
                <t-space size="small">
                  <t-button size="small" variant="text" theme="primary" @click="openGroupModal(row)">
                    {{ $t('common.edit') }}
                  </t-button>
                  <t-popconfirm
                    :content="$t('settings.orgManagement.groups.deleteConfirm', { name: row.name })"
                    @confirm="handleDeleteGroup(row)"
                  >
                    <t-button size="small" variant="text" theme="danger">{{ $t('common.delete') }}</t-button>
                  </t-popconfirm>
                </t-space>
              </template>
            </t-table>
          </div>
        </div>
      </t-tab-panel>
    </t-tabs>

    <!-- Department Modal -->
    <t-dialog
      v-model:visible="deptModalVisible"
      :header="deptForm.id ? $t('settings.orgManagement.departments.editTitle') : $t('settings.orgManagement.departments.addTitle')"
      :confirm-btn="{ content: $t('common.confirm'), loading: saving }"
      @confirm="saveDept"
    >
      <t-form label-align="top" @submit="saveDept">
        <t-form-item :label="$t('settings.orgManagement.departments.parentLabel')">
          <t-tree-select
            v-model="deptForm.parent_id"
            :data="deptParentTreeOptions"
            clearable
            filterable
            :tree-props="{ expandAll: true }"
            :popup-props="{ zIndex: 3000 }"
            :placeholder="$t('settings.orgManagement.departments.rootOption')"
          />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.departments.nameLabel')">
          <t-input v-model="deptForm.name" @enter="saveDept" />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.common.sortOrder')">
          <t-input-number v-model="deptForm.sort_order" :min="0" />
        </t-form-item>
      </t-form>
    </t-dialog>

    <!-- Member Org Profile Modal -->
    <t-dialog
      v-model:visible="memberModalVisible"
      :header="$t('settings.orgManagement.members.editTitle', { name: memberForm.username })"
      width="640px"
      :confirm-btn="{ content: $t('common.save'), loading: saving }"
      @confirm="saveMemberProfile"
    >
      <div class="member-modal-summary">
        <div class="member-avatar member-avatar--lg">{{ getInitials(memberForm.username || memberForm.email) }}</div>
        <div class="member-modal-meta">
          <span class="member-name-primary">{{ memberForm.username }}</span>
          <span class="member-email-sub">{{ memberForm.email }}</span>
        </div>
      </div>

      <t-form label-align="top">
        <t-form-item :label="$t('settings.orgManagement.members.rankLabel')">
          <t-select v-model="memberForm.rank_id" clearable :placeholder="$t('settings.orgManagement.members.noRank')">
            <t-option
              v-for="r in sortedRanks"
              :key="r.id"
              :value="r.id"
              :label="`${r.name} (L${r.level})`"
            />
          </t-select>
        </t-form-item>

        <t-form-item :label="$t('settings.orgManagement.members.departmentsLabel')">
          <div class="member-dept-editor">
            <div v-if="memberForm.departments.length === 0" class="muted-text">
              {{ $t('settings.orgManagement.members.noDepartmentsHint') }}
            </div>
            <div v-for="(assign, idx) in memberForm.departments" :key="idx" class="member-dept-row">
              <t-tree-select
                v-model="assign.department_id"
                :data="getMemberDeptTreeOptions(idx)"
                filterable
                :tree-props="{ expandAll: true }"
                :popup-props="{ zIndex: 3000 }"
                style="flex: 1"
                :placeholder="$t('settings.orgManagement.members.selectDepartment')"
              />
              <t-checkbox v-model="assign.is_primary" @change="(checked: boolean) => onPrimaryChange(idx, checked)">
                {{ $t('settings.orgManagement.members.primary') }}
              </t-checkbox>
              <t-checkbox v-model="assign.is_leader">
                {{ $t('settings.orgManagement.members.leader') }}
              </t-checkbox>
              <t-button size="small" variant="text" theme="danger" @click="removeMemberDeptRow(idx)">
                <t-icon name="delete" />
              </t-button>
            </div>
            <t-button size="small" variant="outline" @click="addMemberDeptRow">
              <template #icon><t-icon name="add" /></template>
              {{ $t('settings.orgManagement.members.addDepartment') }}
            </t-button>
          </div>
        </t-form-item>

        <t-form-item :label="$t('settings.orgManagement.members.identityTagsLabel')">
          <t-select
            v-model="memberForm.identity_tag_ids"
            multiple
            filterable
            clearable
            :placeholder="$t('settings.orgManagement.members.identityTagsPlaceholder')"
          >
            <t-option v-for="tag in identityTags" :key="tag.id" :value="tag.id" :label="tag.name">
              <span class="tag-option-row">
                <span class="tag-color-dot" :style="{ backgroundColor: tag.color || 'var(--td-brand-color)' }" />
                <span>{{ tag.name }}</span>
              </span>
            </t-option>
          </t-select>
        </t-form-item>

        <t-form-item :label="$t('settings.orgManagement.members.groupsLabel')">
          <t-select
            v-model="memberForm.group_ids"
            multiple
            filterable
            clearable
            :placeholder="$t('settings.orgManagement.members.groupsPlaceholder')"
          >
            <t-option v-for="g in groups" :key="g.id" :value="g.id" :label="g.name" />
          </t-select>
        </t-form-item>
      </t-form>
    </t-dialog>

    <!-- Add Members to Department Modal -->
    <t-dialog
      v-model:visible="addDeptMembersVisible"
      :header="$t('settings.orgManagement.departments.addMembersTitle', { name: selectedDept?.name || '' })"
      width="560px"
      :confirm-btn="{ content: $t('common.confirm'), loading: saving }"
      @confirm="saveAddDeptMembers"
    >
      <div v-if="availableMembersForSelectedDept.length === 0" class="muted-text">
        {{ $t('settings.orgManagement.departments.noAvailableMembers') }}
      </div>
      <t-form v-else label-align="top">
        <t-form-item :label="$t('settings.orgManagement.groups.membersLabel')">
          <t-select
            v-model="addDeptMemberIds"
            multiple
            filterable
            clearable
            :placeholder="$t('settings.orgManagement.departments.selectMembersPlaceholder')"
          >
            <t-option
              v-for="m in availableMembersForSelectedDept"
              :key="m.user_id"
              :value="m.user_id"
              :label="formatMemberOptionLabel(m)"
            />
          </t-select>
        </t-form-item>
        <t-form-item>
          <t-checkbox v-model="addDeptMemberAsLeader">
            {{ $t('settings.orgManagement.departments.setAsLeader') }}
          </t-checkbox>
        </t-form-item>
      </t-form>
    </t-dialog>

    <!-- Batch Department Modal -->
    <t-dialog
      v-model:visible="batchDeptModalVisible"
      :header="$t('settings.orgManagement.members.batchDeptTitle', { count: selectedMemberIds.length })"
      width="500px"
      :confirm-btn="{ content: $t('common.confirm'), loading: saving }"
      @confirm="submitBatchDept"
    >
      <t-form label-align="top">
        <t-form-item :label="$t('settings.orgManagement.members.selectDepartment')">
          <t-tree-select
            v-model="batchDeptId"
            :data="deptSelectTreeOptions"
            filterable
            clearable
            :tree-props="{ expandAll: true }"
            :popup-props="{ zIndex: 3000 }"
            :placeholder="$t('settings.orgManagement.members.selectDepartment')"
          />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.members.batchDeptModeLabel')">
          <t-radio-group v-model="batchDeptMode">
            <t-radio value="append">{{ $t('settings.orgManagement.members.batchDeptModeAppend') }}</t-radio>
            <t-radio value="replace">{{ $t('settings.orgManagement.members.batchDeptModeReplace') }}</t-radio>
          </t-radio-group>
        </t-form-item>
      </t-form>
    </t-dialog>

    <!-- Batch Rank Modal -->
    <t-dialog
      v-model:visible="batchRankModalVisible"
      :header="$t('settings.orgManagement.members.batchRankTitle', { count: selectedMemberIds.length })"
      width="460px"
      :confirm-btn="{ content: $t('common.confirm'), loading: saving }"
      @confirm="submitBatchRank"
    >
      <t-form label-align="top">
        <t-form-item :label="$t('settings.orgManagement.members.rankLabel')">
          <t-select v-model="batchRankId" clearable :placeholder="$t('settings.orgManagement.members.noRank')">
            <t-option v-for="r in sortedRanks" :key="r.id" :value="r.id" :label="`${r.name} (L${r.level})`" />
          </t-select>
        </t-form-item>
      </t-form>
    </t-dialog>

    <!-- Batch Identity Tags Modal -->
    <t-dialog
      v-model:visible="batchTagModalVisible"
      :header="$t('settings.orgManagement.members.batchTagTitle', { count: selectedMemberIds.length })"
      width="500px"
      :confirm-btn="{ content: $t('common.confirm'), loading: saving }"
      @confirm="submitBatchTags"
    >
      <t-form label-align="top">
        <t-form-item :label="$t('settings.orgManagement.members.identityTagsLabel')">
          <t-select
            v-model="batchTagIds"
            multiple
            filterable
            clearable
            :placeholder="$t('settings.orgManagement.members.identityTagsPlaceholder')"
          >
            <t-option v-for="tag in identityTags" :key="tag.id" :value="tag.id" :label="tag.name" />
          </t-select>
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.members.batchTagModeLabel')">
          <t-radio-group v-model="batchTagMode">
            <t-radio value="append">{{ $t('settings.orgManagement.members.batchTagModeAppend') }}</t-radio>
            <t-radio value="replace">{{ $t('settings.orgManagement.members.batchTagModeReplace') }}</t-radio>
          </t-radio-group>
        </t-form-item>
      </t-form>
    </t-dialog>

    <!-- Rank Modal -->
    <t-dialog
      v-model:visible="rankModalVisible"
      :header="rankForm.id ? $t('settings.orgManagement.ranks.editTitle') : $t('settings.orgManagement.ranks.addTitle')"
      :confirm-btn="{ content: $t('common.save'), loading: saving }"
      @confirm="saveRank"
    >
      <t-form label-align="top" @submit="saveRank">
        <t-form-item :label="$t('settings.orgManagement.ranks.nameLabel')">
          <t-input v-model="rankForm.name" @enter="saveRank" />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.ranks.levelLabel')">
          <t-input-number v-model="rankForm.level" :min="0" />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.common.sortOrder')">
          <t-input-number v-model="rankForm.sort_order" :min="0" />
        </t-form-item>
      </t-form>
    </t-dialog>

    <!-- Identity Tag Modal -->
    <t-dialog
      v-model:visible="tagModalVisible"
      :header="tagForm.id ? $t('settings.orgManagement.identityTags.editTitle') : $t('settings.orgManagement.identityTags.addTitle')"
      :confirm-btn="{ content: $t('common.save'), loading: saving }"
      @confirm="saveTag"
    >
      <t-form label-align="top" @submit="saveTag">
        <t-form-item :label="$t('settings.orgManagement.identityTags.nameLabel')">
          <t-input v-model="tagForm.name" @enter="saveTag" />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.identityTags.colorLabel')">
          <div class="color-swatch-group">
            <button
              v-for="c in TAG_COLOR_PRESETS"
              :key="c"
              type="button"
              class="color-swatch-btn"
              :class="{ active: tagForm.color === c }"
              :style="{ backgroundColor: c }"
              :aria-label="c"
              @click="tagForm.color = c"
            />
          </div>
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.common.description')">
          <t-input v-model="tagForm.description" />
        </t-form-item>
      </t-form>
    </t-dialog>

    <!-- User Group Modal -->
    <t-dialog
      v-model:visible="groupModalVisible"
      :header="groupForm.id ? $t('settings.orgManagement.groups.editTitle') : $t('settings.orgManagement.groups.addTitle')"
      width="580px"
      :confirm-btn="{ content: $t('common.save'), loading: saving }"
      @confirm="saveGroup"
    >
      <t-form label-align="top">
        <t-form-item :label="$t('settings.orgManagement.groups.nameLabel')">
          <t-input v-model="groupForm.name" />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.common.description')">
          <t-input v-model="groupForm.description" />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.groups.addByDeptLabel')">
          <t-tree-select
            v-model="groupDeptQuickPick"
            :data="deptSelectTreeOptions"
            filterable
            clearable
            :tree-props="{ expandAll: true }"
            :popup-props="{ zIndex: 3000 }"
            :placeholder="$t('settings.orgManagement.groups.addByDeptPlaceholder')"
            @change="onPickDeptForGroup"
          />
        </t-form-item>
        <t-form-item :label="$t('settings.orgManagement.groups.membersLabel')">
          <t-select v-model="groupForm.member_ids" multiple filterable clearable>
            <t-option
              v-for="m in members"
              :key="m.user_id"
              :value="m.user_id"
              :label="formatMemberOptionLabel(m)"
            />
          </t-select>
        </t-form-item>
      </t-form>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue';
import { useI18n } from 'vue-i18n';
import { MessagePlugin } from 'tdesign-vue-next';
import { useConfirmDelete } from '@/components/settings/useConfirmDelete';
import {
  listDepartments,
  createDepartment,
  updateDepartment,
  deleteDepartment,
  listOrgMembers,
  updateMemberOrgProfile,
  listRanks,
  createRank,
  updateRank,
  deleteRank,
  listIdentityTags,
  createIdentityTag,
  updateIdentityTag,
  deleteIdentityTag,
  listUserGroups,
  createUserGroup,
  updateUserGroup,
  deleteUserGroup,
  replaceUserGroupMembers,
  type Department,
  type OrgMemberView,
  type Rank,
  type IdentityTag,
  type UserGroup,
  type MemberDepartmentAssignment,
} from '@/api/enterprise-acl';
import {
  buildDeptIndex,
  buildDeptTreeSelectOptions,
  computeDeptMemberCounts,
  filterDeptTreeByKeyword,
  getInitials,
} from '@/utils/enterpriseAcl';

const TAG_COLOR_PRESETS = [
  '#07c05f',
  '#2f6bff',
  '#0f8f83',
  '#7c4dff',
  '#ed7b2f',
  '#e34d59',
  '#d6a124',
  '#5e5e5e',
];

const { t } = useI18n();
const confirmDelete = useConfirmDelete();

const activeTab = ref('departments');
const loading = ref(false);
const saving = ref(false);

const deptTree = ref<Department[]>([]);
const flatDepts = ref<Department[]>([]);
const members = ref<OrgMemberView[]>([]);
const ranks = ref<Rank[]>([]);
const identityTags = ref<IdentityTag[]>([]);
const groups = ref<UserGroup[]>([]);

// Department tree UI state
const selectedDeptFilter = ref<string>('__all__');
const deptSearchKeyword = ref('');
const expandedDeptIds = ref<Set<string>>(new Set());
const hasInitializedExpand = ref(false);
const deptMenuOpenId = ref<string | null>(null);
const includeSubDeptMembers = ref(true);

// Member table filter & batch selection state
const memberKeyword = ref('');
const filterRankId = ref<string | undefined>(undefined);
const filterTagId = ref<string | undefined>(undefined);
const selectedMemberIds = ref<string[]>([]);

const deptIndex = computed(() => buildDeptIndex(deptTree.value, flatDepts.value));
const deptCounts = computed(() => computeDeptMemberCounts(flatDepts.value, members.value));
const deptFilterResult = computed(() => filterDeptTreeByKeyword(deptIndex.value.roots, deptSearchKeyword.value));
const deptSelectTreeOptions = computed(() => buildDeptTreeSelectOptions(deptIndex.value.roots));

interface DeptTreeRow {
  dept: Department;
  depth: number;
  hasChildren: boolean;
}

const visibleDeptRows = computed<DeptTreeRow[]>(() => {
  const rows: DeptTreeRow[] = [];
  const kw = deptSearchKeyword.value.trim();
  const visible = deptFilterResult.value.visibleIds;

  const walk = (nodes: Department[], depth: number, visited: Set<string>) => {
    for (const node of nodes) {
      if (visited.has(node.id)) continue;
      if (kw && !visible.has(node.id)) continue;
      const nextVisited = new Set(visited);
      nextVisited.add(node.id);
      const children = (node.children || []).filter((c) => !kw || visible.has(c.id));
      const hasChildren = (node.children?.length ?? 0) > 0;
      rows.push({ dept: node, depth, hasChildren });
      if (children.length > 0 && (kw ? true : expandedDeptIds.value.has(node.id))) {
        walk(node.children || [], depth + 1, nextVisited);
      }
    }
  };

  walk(deptIndex.value.roots, 0, new Set());
  return rows;
});

function isDeptExpanded(deptId: string): boolean {
  return expandedDeptIds.value.has(deptId);
}

function toggleDeptExpand(deptId: string) {
  const next = new Set(expandedDeptIds.value);
  if (next.has(deptId)) next.delete(deptId);
  else next.add(deptId);
  expandedDeptIds.value = next;
}

function expandAllDepts() {
  expandedDeptIds.value = new Set(flatDepts.value.map((d) => d.id));
}

function collapseAllDepts() {
  expandedDeptIds.value = new Set();
}

function onDeptMenuVisibleChange(deptId: string, visible: boolean) {
  deptMenuOpenId.value = visible ? deptId : deptMenuOpenId.value === deptId ? null : deptMenuOpenId.value;
}

function closeDeptMenu() {
  deptMenuOpenId.value = null;
}

const selectedDept = computed<Department | null>(() => {
  if (selectedDeptFilter.value === '__all__' || selectedDeptFilter.value === '__unassigned__') {
    return null;
  }
  return deptIndex.value.byId.get(selectedDeptFilter.value) || null;
});

const selectedDeptBreadcrumbs = computed<Department[]>(() => {
  if (!selectedDept.value) return [];
  const ancIds = deptIndex.value.ancestorIdsMap.get(selectedDept.value.id) || [];
  const list: Department[] = [];
  for (const id of ancIds) {
    const d = deptIndex.value.byId.get(id);
    if (d) list.push(d);
  }
  list.push(selectedDept.value);
  return list;
});

const selectedDeptLeaders = computed<OrgMemberView[]>(() => {
  if (!selectedDept.value) return [];
  const did = selectedDept.value.id;
  return members.value.filter((m) =>
    (m.departments || []).some((d) => d.department_id === did && d.is_leader),
  );
});

const unassignedCount = computed(() => members.value.filter((m) => !m.departments?.length).length);

const filteredMembers = computed(() => {
  const kw = memberKeyword.value.trim().toLowerCase();
  let targetDepts: Set<string> | null = null;
  if (selectedDeptFilter.value !== '__all__' && selectedDeptFilter.value !== '__unassigned__') {
    targetDepts = new Set([selectedDeptFilter.value]);
    if (includeSubDeptMembers.value) {
      const desc = deptIndex.value.descendantIdsMap.get(selectedDeptFilter.value);
      if (desc) {
        for (const id of desc) targetDepts.add(id);
      }
    }
  }

  return members.value.filter((m) => {
    if (selectedDeptFilter.value === '__unassigned__' && m.departments?.length) return false;
    if (targetDepts && !m.departments?.some((d) => targetDepts!.has(d.department_id))) return false;
    if (filterRankId.value && m.rank_id !== filterRankId.value) return false;
    if (filterTagId.value && !(m.identity_tags || []).some((tag) => tag.id === filterTagId.value)) {
      return false;
    }
    if (kw) {
      const hay = `${m.username} ${m.email}`.toLowerCase();
      if (!hay.includes(kw)) return false;
    }
    return true;
  });
});

const sortedRanks = computed(() => [...ranks.value].sort((a, b) => a.level - b.level));

const rankMemberCountMap = computed<Record<string, number>>(() => {
  const map: Record<string, number> = {};
  for (const m of members.value) {
    if (m.rank_id) {
      map[m.rank_id] = (map[m.rank_id] || 0) + 1;
    }
  }
  return map;
});

const tagMemberCountMap = computed<Record<string, number>>(() => {
  const map: Record<string, number> = {};
  for (const m of members.value) {
    for (const tag of m.identity_tags || []) {
      map[tag.id] = (map[tag.id] || 0) + 1;
    }
  }
  return map;
});

const memberNameById = computed<Record<string, string>>(() => {
  const map: Record<string, string> = {};
  for (const m of members.value) {
    map[m.user_id] = m.username || m.email;
  }
  return map;
});

const memberColumns = computed(() => [
  { colKey: 'row-select', type: 'multiple' as const, width: 44 },
  { colKey: 'username', title: t('settings.orgManagement.members.colUser'), minWidth: 210 },
  { colKey: 'departments', title: t('settings.orgManagement.members.colDepartments'), minWidth: 160 },
  { colKey: 'rank', title: t('settings.orgManagement.members.colRank'), width: 130 },
  { colKey: 'identity_tags', title: t('settings.orgManagement.members.colIdentityTags'), minWidth: 130 },
  { colKey: 'op', title: t('settings.orgManagement.common.actions'), width: 72, align: 'right' as const },
]);

const rankColumns = computed(() => [
  { colKey: 'name', title: t('settings.orgManagement.ranks.nameLabel') },
  { colKey: 'level', title: t('settings.orgManagement.ranks.levelLabel'), width: 130 },
  { colKey: 'member_count', title: t('settings.orgManagement.ranks.colMembers'), width: 110 },
  { colKey: 'sort_order', title: t('settings.orgManagement.common.sortOrder'), width: 110 },
  { colKey: 'op', title: t('settings.orgManagement.common.actions'), width: 140, align: 'right' as const },
]);

const tagColumns = computed(() => [
  { colKey: 'name', title: t('settings.orgManagement.identityTags.nameLabel'), width: 200 },
  { colKey: 'description', title: t('settings.orgManagement.common.description') },
  { colKey: 'member_count', title: t('settings.orgManagement.identityTags.colMembers'), width: 110 },
  { colKey: 'op', title: t('settings.orgManagement.common.actions'), width: 140, align: 'right' as const },
]);

const groupColumns = computed(() => [
  { colKey: 'name', title: t('settings.orgManagement.groups.nameLabel'), width: 200 },
  { colKey: 'description', title: t('settings.orgManagement.common.description') },
  { colKey: 'member_count', title: t('settings.orgManagement.groups.memberCount'), width: 100 },
  { colKey: 'member_preview', title: t('settings.orgManagement.groups.colMemberPreview'), minWidth: 220 },
  { colKey: 'op', title: t('settings.orgManagement.common.actions'), width: 140, align: 'right' as const },
]);

function formatMemberOptionLabel(m: OrgMemberView): string {
  const primary = m.departments?.find((d) => d.is_primary) || m.departments?.[0];
  return primary ? `${m.username} (${m.email}) · ${primary.department_name}` : `${m.username} (${m.email})`;
}

function onMemberSelectChange(keys: Array<string | number>) {
  selectedMemberIds.value = keys.map(String);
}

async function loadAll() {
  loading.value = true;
  try {
    const [dRes, mRes, rRes, tRes, gRes] = await Promise.all([
      listDepartments(),
      listOrgMembers(),
      listRanks(),
      listIdentityTags(),
      listUserGroups(),
    ]);
    deptTree.value = dRes?.data?.tree || [];
    flatDepts.value = dRes?.data?.flat || [];
    members.value = mRes?.data || [];
    ranks.value = rRes?.data || [];
    identityTags.value = tRes?.data || [];
    groups.value = gRes?.data || [];

    if (!hasInitializedExpand.value && flatDepts.value.length > 0) {
      hasInitializedExpand.value = true;
      const defaultExpanded = new Set<string>();
      for (const [id, depth] of deptIndex.value.depthMap.entries()) {
        if (depth <= 1) defaultExpanded.add(id);
      }
      expandedDeptIds.value = defaultExpanded;
    }

    const activeIds = new Set(members.value.map((m) => m.user_id));
    selectedMemberIds.value = selectedMemberIds.value.filter((id) => activeIds.has(id));
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.loadFailed'));
  } finally {
    loading.value = false;
  }
}

onMounted(loadAll);

// --- Department CRUD ---
const deptModalVisible = ref(false);
const deptForm = reactive<{ id: string; parent_id: string | null; name: string; sort_order: number }>({
  id: '',
  parent_id: null,
  name: '',
  sort_order: 0,
});

const deptParentTreeOptions = computed(() => {
  if (!deptForm.id) return deptSelectTreeOptions.value;
  const disabled = new Set<string>([deptForm.id]);
  const desc = deptIndex.value.descendantIdsMap.get(deptForm.id);
  if (desc) {
    for (const id of desc) disabled.add(id);
  }
  return buildDeptTreeSelectOptions(deptIndex.value.roots, disabled);
});

function openDeptModal(dept?: Department, presetParentId?: string) {
  if (dept) {
    deptForm.id = dept.id;
    deptForm.parent_id = dept.parent_id || null;
    deptForm.name = dept.name;
    deptForm.sort_order = dept.sort_order || 0;
  } else {
    deptForm.id = '';
    deptForm.parent_id = presetParentId || null;
    deptForm.name = '';
    deptForm.sort_order = 0;
  }
  deptModalVisible.value = true;
}

async function saveDept() {
  if (!deptForm.name.trim()) {
    MessagePlugin.warning(t('settings.orgManagement.departments.nameRequired'));
    return;
  }
  saving.value = true;
  try {
    const payload = {
      parent_id: deptForm.parent_id || null,
      name: deptForm.name.trim(),
      sort_order: deptForm.sort_order || 0,
    };
    if (deptForm.id) {
      await updateDepartment(deptForm.id, payload);
    } else {
      await createDepartment(payload);
      if (payload.parent_id) {
        const next = new Set(expandedDeptIds.value);
        next.add(payload.parent_id);
        expandedDeptIds.value = next;
      }
    }
    deptModalVisible.value = false;
    MessagePlugin.success(t('settings.orgManagement.common.saveSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.saveFailed'));
  } finally {
    saving.value = false;
  }
}

function confirmDeleteDept(dept: Department) {
  confirmDelete({
    body: t('settings.orgManagement.departments.deleteConfirm', { name: dept.name }),
    onConfirm: async () => {
      try {
        await deleteDepartment(dept.id);
        if (selectedDeptFilter.value === dept.id) selectedDeptFilter.value = '__all__';
        MessagePlugin.success(t('settings.orgManagement.common.deleteSuccess'));
        await loadAll();
      } catch (err: any) {
        MessagePlugin.error(err?.message || t('settings.orgManagement.common.deleteFailed'));
      }
    },
  });
}

// --- Member Profile ---
const memberModalVisible = ref(false);
const memberForm = reactive<{
  user_id: string;
  username: string;
  email: string;
  rank_id: string | null;
  departments: MemberDepartmentAssignment[];
  identity_tag_ids: string[];
  group_ids: string[];
  original_group_ids: string[];
}>({
  user_id: '',
  username: '',
  email: '',
  rank_id: null,
  departments: [],
  identity_tag_ids: [],
  group_ids: [],
  original_group_ids: [],
});

function openMemberModal(m: OrgMemberView) {
  memberForm.user_id = m.user_id;
  memberForm.username = m.username;
  memberForm.email = m.email;
  memberForm.rank_id = m.rank_id || null;
  memberForm.departments = (m.departments || []).map((d) => ({
    department_id: d.department_id,
    is_primary: d.is_primary,
    is_leader: d.is_leader,
  }));
  memberForm.identity_tag_ids = (m.identity_tags || []).map((tag) => tag.id);
  const currentGroupIds = [...(m.group_ids || [])];
  memberForm.group_ids = currentGroupIds;
  memberForm.original_group_ids = currentGroupIds;
  memberModalVisible.value = true;
}

function getMemberDeptTreeOptions(rowIndex: number) {
  const taken = new Set<string>();
  memberForm.departments.forEach((d, idx) => {
    if (idx !== rowIndex && d.department_id) taken.add(d.department_id);
  });
  return buildDeptTreeSelectOptions(deptIndex.value.roots, taken);
}

function addMemberDeptRow() {
  const used = new Set(memberForm.departments.map((d) => d.department_id));
  const nextDept = flatDepts.value.find((d) => !used.has(d.id))?.id || '';
  memberForm.departments.push({
    department_id: nextDept,
    is_primary: memberForm.departments.length === 0,
    is_leader: false,
  });
}

function removeMemberDeptRow(idx: number) {
  const wasPrimary = memberForm.departments[idx]?.is_primary;
  memberForm.departments.splice(idx, 1);
  if (wasPrimary && memberForm.departments.length > 0) {
    memberForm.departments[0].is_primary = true;
  }
}

function onPrimaryChange(index: number, checked: boolean) {
  if (!checked) return;
  memberForm.departments.forEach((d, idx) => {
    if (idx !== index) d.is_primary = false;
  });
}

async function saveMemberProfile() {
  saving.value = true;
  try {
    const seen = new Set<string>();
    const cleanDepts = memberForm.departments.filter((d) => {
      if (!d.department_id || seen.has(d.department_id)) return false;
      seen.add(d.department_id);
      return true;
    });
    await updateMemberOrgProfile(memberForm.user_id, {
      rank_id: memberForm.rank_id || null,
      departments: cleanDepts,
      identity_tag_ids: memberForm.identity_tag_ids,
    });

    // Synchronize user group membership differences
    const prevSet = new Set(memberForm.original_group_ids);
    const nextSet = new Set(memberForm.group_ids);
    const groupUpdates: Array<Promise<unknown>> = [];
    for (const g of groups.value) {
      const wasIn = prevSet.has(g.id);
      const nowIn = nextSet.has(g.id);
      if (wasIn === nowIn) continue;
      const existingIds = new Set(g.member_ids || []);
      if (nowIn) existingIds.add(memberForm.user_id);
      else existingIds.delete(memberForm.user_id);
      groupUpdates.push(replaceUserGroupMembers(g.id, [...existingIds]));
    }
    if (groupUpdates.length > 0) {
      await Promise.all(groupUpdates);
    }

    memberModalVisible.value = false;
    MessagePlugin.success(t('settings.orgManagement.common.saveSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.saveFailed'));
  } finally {
    saving.value = false;
  }
}

// --- Add Members to Selected Dept ---
const addDeptMembersVisible = ref(false);
const addDeptMemberIds = ref<string[]>([]);
const addDeptMemberAsLeader = ref(false);

const availableMembersForSelectedDept = computed(() => {
  if (!selectedDept.value) return [];
  const did = selectedDept.value.id;
  return members.value.filter(
    (m) => !(m.departments || []).some((d) => d.department_id === did),
  );
});

function openAddMembersModal() {
  addDeptMemberIds.value = [];
  addDeptMemberAsLeader.value = false;
  addDeptMembersVisible.value = true;
}

async function saveAddDeptMembers() {
  if (!selectedDept.value || addDeptMemberIds.value.length === 0) {
    addDeptMembersVisible.value = false;
    return;
  }
  const targetDeptId = selectedDept.value.id;
  saving.value = true;
  try {
    const memberMap = new Map(members.value.map((m) => [m.user_id, m]));
    const results = await Promise.allSettled(
      addDeptMemberIds.value.map((uid) => {
        const m = memberMap.get(uid);
        if (!m) return Promise.resolve();
        const existingDepts: MemberDepartmentAssignment[] = (m.departments || []).map((d) => ({
          department_id: d.department_id,
          is_primary: d.is_primary,
          is_leader: d.is_leader,
        }));
        existingDepts.push({
          department_id: targetDeptId,
          is_primary: existingDepts.length === 0,
          is_leader: addDeptMemberAsLeader.value,
        });
        return updateMemberOrgProfile(uid, {
          rank_id: m.rank_id || null,
          departments: existingDepts,
          identity_tag_ids: (m.identity_tags || []).map((tag) => tag.id),
        });
      }),
    );
    const failed = results.filter((r) => r.status === 'rejected').length;
    const ok = results.length - failed;
    addDeptMembersVisible.value = false;
    if (failed > 0) {
      MessagePlugin.warning(t('settings.orgManagement.departments.batchPartialSuccess', { ok, fail: failed }));
    } else {
      MessagePlugin.success(t('settings.orgManagement.common.saveSuccess'));
    }
    await loadAll();
  } finally {
    saving.value = false;
  }
}

// --- Batch Member Operations ---
const batchDeptModalVisible = ref(false);
const batchDeptId = ref<string | undefined>(undefined);
const batchDeptMode = ref<'append' | 'replace'>('append');

const batchRankModalVisible = ref(false);
const batchRankId = ref<string | null>(null);

const batchTagModalVisible = ref(false);
const batchTagIds = ref<string[]>([]);
const batchTagMode = ref<'append' | 'replace'>('append');

function openBatchDeptModal() {
  batchDeptId.value = selectedDept.value?.id || undefined;
  batchDeptMode.value = 'append';
  batchDeptModalVisible.value = true;
}

function openBatchRankModal() {
  batchRankId.value = null;
  batchRankModalVisible.value = true;
}

function openBatchTagModal() {
  batchTagIds.value = [];
  batchTagMode.value = 'append';
  batchTagModalVisible.value = true;
}

async function runBatchMemberUpdates(
  buildReq: (m: OrgMemberView) => {
    rank_id: string | null;
    departments: MemberDepartmentAssignment[];
    identity_tag_ids: string[];
  },
) {
  saving.value = true;
  try {
    const memberMap = new Map(members.value.map((m) => [m.user_id, m]));
    const results = await Promise.allSettled(
      selectedMemberIds.value.map((uid) => {
        const m = memberMap.get(uid);
        if (!m) return Promise.resolve();
        return updateMemberOrgProfile(uid, buildReq(m));
      }),
    );
    const failed = results.filter((r) => r.status === 'rejected').length;
    const ok = results.length - failed;
    if (failed > 0) {
      MessagePlugin.warning(t('settings.orgManagement.departments.batchPartialSuccess', { ok, fail: failed }));
    } else {
      MessagePlugin.success(t('settings.orgManagement.common.saveSuccess'));
    }
    selectedMemberIds.value = [];
    await loadAll();
  } finally {
    saving.value = false;
  }
}

async function submitBatchDept() {
  if (!batchDeptId.value) {
    MessagePlugin.warning(t('settings.orgManagement.members.batchSelectDeptRequired'));
    return;
  }
  const targetId = batchDeptId.value;
  await runBatchMemberUpdates((m) => {
    let nextDepts: MemberDepartmentAssignment[];
    if (batchDeptMode.value === 'replace') {
      nextDepts = [{ department_id: targetId, is_primary: true, is_leader: false }];
    } else {
      nextDepts = (m.departments || []).map((d) => ({
        department_id: d.department_id,
        is_primary: d.is_primary,
        is_leader: d.is_leader,
      }));
      if (!nextDepts.some((d) => d.department_id === targetId)) {
        nextDepts.push({
          department_id: targetId,
          is_primary: nextDepts.length === 0,
          is_leader: false,
        });
      }
    }
    return {
      rank_id: m.rank_id || null,
      departments: nextDepts,
      identity_tag_ids: (m.identity_tags || []).map((tag) => tag.id),
    };
  });
  batchDeptModalVisible.value = false;
}

async function submitBatchRank() {
  await runBatchMemberUpdates((m) => ({
    rank_id: batchRankId.value || null,
    departments: (m.departments || []).map((d) => ({
      department_id: d.department_id,
      is_primary: d.is_primary,
      is_leader: d.is_leader,
    })),
    identity_tag_ids: (m.identity_tags || []).map((tag) => tag.id),
  }));
  batchRankModalVisible.value = false;
}

async function submitBatchTags() {
  if (batchTagMode.value === 'append' && batchTagIds.value.length === 0) {
    MessagePlugin.warning(t('settings.orgManagement.members.batchSelectTagRequired'));
    return;
  }
  await runBatchMemberUpdates((m) => {
    const nextTagIds =
      batchTagMode.value === 'replace'
        ? [...batchTagIds.value]
        : [...new Set([...(m.identity_tags || []).map((tag) => tag.id), ...batchTagIds.value])];
    return {
      rank_id: m.rank_id || null,
      departments: (m.departments || []).map((d) => ({
        department_id: d.department_id,
        is_primary: d.is_primary,
        is_leader: d.is_leader,
      })),
      identity_tag_ids: nextTagIds,
    };
  });
  batchTagModalVisible.value = false;
}

// --- Rank CRUD ---
const rankModalVisible = ref(false);
const rankForm = reactive({ id: '', name: '', level: 1, sort_order: 0 });

function openRankModal(rank?: Rank) {
  if (rank) {
    rankForm.id = rank.id;
    rankForm.name = rank.name;
    rankForm.level = rank.level;
    rankForm.sort_order = rank.sort_order || 0;
  } else {
    rankForm.id = '';
    rankForm.name = '';
    rankForm.level = ranks.value.length + 1;
    rankForm.sort_order = ranks.value.length + 1;
  }
  rankModalVisible.value = true;
}

async function saveRank() {
  if (!rankForm.name.trim()) {
    MessagePlugin.warning(t('settings.orgManagement.ranks.nameRequired'));
    return;
  }
  saving.value = true;
  try {
    const payload = { name: rankForm.name.trim(), level: rankForm.level, sort_order: rankForm.sort_order };
    if (rankForm.id) {
      await updateRank(rankForm.id, payload);
    } else {
      await createRank(payload);
    }
    rankModalVisible.value = false;
    MessagePlugin.success(t('settings.orgManagement.common.saveSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.saveFailed'));
  } finally {
    saving.value = false;
  }
}

async function handleDeleteRank(rank: Rank) {
  try {
    await deleteRank(rank.id);
    MessagePlugin.success(t('settings.orgManagement.common.deleteSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.deleteFailed'));
  }
}

// --- Identity Tag CRUD ---
const tagModalVisible = ref(false);
const tagForm = reactive({ id: '', name: '', description: '', color: TAG_COLOR_PRESETS[0] });

function openTagModal(tag?: IdentityTag) {
  if (tag) {
    tagForm.id = tag.id;
    tagForm.name = tag.name;
    tagForm.description = tag.description || '';
    tagForm.color = tag.color || TAG_COLOR_PRESETS[0];
  } else {
    tagForm.id = '';
    tagForm.name = '';
    tagForm.description = '';
    tagForm.color = TAG_COLOR_PRESETS[0];
  }
  tagModalVisible.value = true;
}

async function saveTag() {
  if (!tagForm.name.trim()) {
    MessagePlugin.warning(t('settings.orgManagement.identityTags.nameRequired'));
    return;
  }
  saving.value = true;
  try {
    const payload = {
      name: tagForm.name.trim(),
      description: tagForm.description.trim(),
      color: tagForm.color,
    };
    if (tagForm.id) {
      await updateIdentityTag(tagForm.id, payload);
    } else {
      await createIdentityTag(payload);
    }
    tagModalVisible.value = false;
    MessagePlugin.success(t('settings.orgManagement.common.saveSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.saveFailed'));
  } finally {
    saving.value = false;
  }
}

async function handleDeleteTag(tag: IdentityTag) {
  try {
    await deleteIdentityTag(tag.id);
    MessagePlugin.success(t('settings.orgManagement.common.deleteSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.deleteFailed'));
  }
}

// --- User Group CRUD ---
const groupModalVisible = ref(false);
const groupDeptQuickPick = ref<string | undefined>(undefined);
const groupForm = reactive<{ id: string; name: string; description: string; member_ids: string[] }>({
  id: '',
  name: '',
  description: '',
  member_ids: [],
});

function openGroupModal(group?: UserGroup) {
  groupDeptQuickPick.value = undefined;
  if (group) {
    groupForm.id = group.id;
    groupForm.name = group.name;
    groupForm.description = group.description || '';
    groupForm.member_ids = [...(group.member_ids || [])];
  } else {
    groupForm.id = '';
    groupForm.name = '';
    groupForm.description = '';
    groupForm.member_ids = [];
  }
  groupModalVisible.value = true;
}

function onPickDeptForGroup(deptId: unknown) {
  const id = typeof deptId === 'string' ? deptId : '';
  if (!id) return;
  const targetIds = new Set<string>([id]);
  const desc = deptIndex.value.descendantIdsMap.get(id);
  if (desc) {
    for (const cid of desc) targetIds.add(cid);
  }
  const nextSet = new Set(groupForm.member_ids);
  let added = 0;
  for (const m of members.value) {
    if ((m.departments || []).some((d) => targetIds.has(d.department_id)) && !nextSet.has(m.user_id)) {
      nextSet.add(m.user_id);
      added++;
    }
  }
  groupForm.member_ids = [...nextSet];
  groupDeptQuickPick.value = undefined;
  MessagePlugin.info(t('settings.orgManagement.groups.addedFromDept', { count: added }));
}

async function saveGroup() {
  if (!groupForm.name.trim()) {
    MessagePlugin.warning(t('settings.orgManagement.groups.nameRequired'));
    return;
  }
  saving.value = true;
  try {
    if (groupForm.id) {
      await updateUserGroup(groupForm.id, {
        name: groupForm.name.trim(),
        description: groupForm.description.trim(),
      });
      await replaceUserGroupMembers(groupForm.id, groupForm.member_ids);
    } else {
      await createUserGroup({
        name: groupForm.name.trim(),
        description: groupForm.description.trim(),
        member_ids: groupForm.member_ids,
      });
    }
    groupModalVisible.value = false;
    MessagePlugin.success(t('settings.orgManagement.common.saveSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.saveFailed'));
  } finally {
    saving.value = false;
  }
}

async function handleDeleteGroup(group: UserGroup) {
  try {
    await deleteUserGroup(group.id);
    MessagePlugin.success(t('settings.orgManagement.common.deleteSuccess'));
    await loadAll();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('settings.orgManagement.common.deleteFailed'));
  }
}
</script>

<style scoped lang="less">
@import (reference) '@/components/css/settings-section.less';
@import (reference) '@/components/css/settings-table.less';

.org-management {
  .settings-list-page();
  gap: var(--app-space-3);
}

.section-header {
  .settings-section-header();
  flex-shrink: 0;
  margin-bottom: 0;
  padding-right: var(--app-space-8);
}

.org-tabs {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;

  :deep(.t-tabs__content) {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    padding-top: var(--app-space-3);
  }

  :deep(.t-tab-panel) {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
}

.dept-members-layout {
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: 300px minmax(0, 1fr);
  gap: var(--app-space-4);
  padding-bottom: var(--app-space-4);
}

.dept-tree-pane,
.members-table-pane {
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-lg);
  padding: var(--app-space-3);
  background: var(--td-bg-color-container);
  display: flex;
  flex-direction: column;
  min-height: 0;
}

.pane-toolbar,
.tab-top-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: var(--app-space-2);
  margin-bottom: var(--app-space-2);
  flex-shrink: 0;
}

.pane-toolbar-actions {
  display: flex;
  align-items: center;
  gap: var(--app-space-1);
}

.pane-title {
  font-size: var(--app-text-md);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.dept-search-input {
  margin-bottom: var(--app-space-2);
  flex-shrink: 0;
}

.dept-filter-list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding-right: 2px;
}

.dept-list-divider {
  height: 1px;
  background: var(--td-component-stroke);
  margin: var(--app-space-1) 0;
  flex-shrink: 0;
}

.dept-empty-search {
  padding: var(--app-space-4) var(--app-space-2);
  text-align: center;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}

.dept-node-row {
  display: flex;
  align-items: center;
  gap: 6px;
  min-height: 32px;
  padding: 4px 8px;
  border-radius: var(--app-radius-sm);
  cursor: pointer;
  font-size: var(--app-text-md);
  color: var(--td-text-color-primary);
  transition: background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover,
  &.is-menu-open {
    background: var(--td-bg-color-container-hover);

    .dept-node-count {
      display: none;
    }

    .dept-row-actions {
      display: flex;
    }
  }

  &.active {
    background: var(--td-brand-color-light);
    color: var(--td-brand-color);
    font-weight: 500;

    .dept-folder-icon,
    .dept-node-count {
      color: var(--td-brand-color);
    }
  }

  &.is-search-match:not(.active) .dept-node-name {
    color: var(--td-brand-color);
    font-weight: 500;
  }
}

.dept-expand-btn {
  width: 18px;
  height: 18px;
  padding: 0;
  border: 0;
  border-radius: var(--app-radius-xs);
  background: transparent;
  color: var(--td-text-color-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  cursor: pointer;

  &:hover {
    background: var(--td-bg-color-secondarycontainer-hover);
    color: var(--td-text-color-primary);
  }
}

.dept-expand-placeholder {
  width: 18px;
  flex-shrink: 0;
}

.dept-folder-icon {
  flex-shrink: 0;
  color: var(--td-text-color-secondary);
}

.dept-node-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dept-node-trailing {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-shrink: 0;
  min-width: 44px;
}

.dept-node-count {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
  padding: 0 4px;
}

.dept-row-actions {
  display: none;
  align-items: center;
  gap: 2px;
}

.dept-context-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--app-space-2);
  padding: var(--app-space-2) var(--app-space-3);
  margin-bottom: var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-secondarycontainer);
  border: 1px solid var(--td-component-stroke);
  flex-shrink: 0;
}

.dept-context-main {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.dept-breadcrumb {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
}

.dept-crumb-btn {
  padding: 0;
  border: 0;
  background: transparent;
  font-size: var(--app-text-md);
  color: var(--td-text-color-secondary);
  cursor: pointer;

  &:hover {
    color: var(--td-brand-color);
    text-decoration: underline;
  }
}

.dept-crumb-current {
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.dept-crumb-sep {
  color: var(--td-text-color-placeholder);
}

.dept-context-count-tag {
  margin-left: 4px;
}

.dept-leaders-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.dept-leaders-label {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.dept-context-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--app-space-2);
}

.subdept-toggle {
  font-size: var(--app-text-sm);
}

.members-filter-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--app-space-2);
  margin-bottom: var(--app-space-3);
  flex-shrink: 0;
}

.member-search-input {
  width: 240px;
}

.member-filter-select {
  width: 150px;
}

.batch-action-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--app-space-2);
  padding: 6px var(--app-space-3);
  margin-bottom: var(--app-space-2);
  border-radius: var(--app-radius-md);
  background: var(--td-brand-color-light);
  border: 1px solid color-mix(in srgb, var(--td-brand-color) 28%, transparent);
  flex-shrink: 0;
}

.batch-selected-text {
  font-size: var(--app-text-sm);
  font-weight: 500;
  color: var(--td-brand-color);
}

.batch-action-btns {
  display: flex;
  align-items: center;
  gap: 6px;
}

.members-table-scroll,
.tab-table-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding-bottom: var(--app-space-4);
}

.empty-members-wrap {
  padding: var(--app-space-8) 0;
}

.org-table-shell {
  .settings-data-table();
}

.member-cell-with-avatar {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.member-avatar {
  width: 30px;
  height: 30px;
  border-radius: 50%;
  background: color-mix(in srgb, var(--td-brand-color) 14%, var(--td-bg-color-secondarycontainer));
  color: var(--td-brand-color);
  font-size: var(--app-text-sm);
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;

  &--lg {
    width: 38px;
    height: 38px;
    font-size: var(--app-text-base);
  }
}

.member-name-cell {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.member-name-top {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.member-name-primary {
  font-weight: 500;
  font-size: var(--app-text-md);
  color: var(--td-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.member-email-sub {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag-group-wrap {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.identity-tag-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--td-bg-color-secondarycontainer);
  border: 1px solid var(--td-component-stroke);
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
}

.tag-color-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex-shrink: 0;
}

.tag-option-row {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.muted-text {
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-sm);
}

.member-modal-summary {
  display: flex;
  align-items: center;
  gap: var(--app-space-3);
  padding: var(--app-space-2) var(--app-space-3);
  margin-bottom: var(--app-space-4);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-secondarycontainer);
}

.member-modal-meta {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.member-dept-editor {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
  width: 100%;
}

.member-dept-row {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
}

.color-swatch-group {
  display: flex;
  align-items: center;
  gap: 10px;
}

.color-swatch-btn {
  width: 22px;
  height: 22px;
  border-radius: 50%;
  border: 2px solid transparent;
  cursor: pointer;
  padding: 0;
  transition: transform var(--app-motion-fast) ease, border-color var(--app-motion-fast) ease;

  &:hover {
    transform: scale(1.1);
  }

  &.active {
    border-color: var(--td-text-color-primary);
    box-shadow: 0 0 0 2px var(--td-bg-color-container) inset;
  }
}

@media (max-width: 960px) {
  .dept-members-layout {
    grid-template-columns: 1fr;
    overflow-y: auto;
  }

  .dept-tree-pane {
    max-height: 260px;
  }
}
</style>

<style lang="less">
.org-dept-menu-popup {
  .t-popup__content {
    padding: 4px;
    min-width: 148px;
    border-radius: var(--app-radius-lg);
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
    box-shadow: var(--td-shadow-2);
  }

  .popup-menu-item.is-disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
}
</style>

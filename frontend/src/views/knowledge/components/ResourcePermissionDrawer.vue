<template>
  <t-drawer
    :visible="visible"
    size="780px"
    :close-on-overlay-click="true"
    class="acl-permission-drawer"
    @close="emit('close')"
  >
    <template #header>
      <div class="acl-drawer-header">
        <div class="acl-drawer-header-icon">
          <t-icon :name="resourceTypeIcon" size="16px" />
        </div>
        <div class="acl-drawer-header-text">
          <div class="acl-drawer-title-row">
            <span class="acl-drawer-title">{{ drawerTitle }}</span>
            <t-tag size="small" variant="light" theme="primary">
              {{ $t(`knowledgeBase.acl.resourceTypeLabel.${resourceType}`) }}
            </t-tag>
          </div>
          <div v-if="resourceType !== 'kb'" class="acl-drawer-subtitle" :title="resourcePathDisplay">
            {{ resourcePathDisplay }}
          </div>
        </div>
      </div>
    </template>

    <div v-if="loading" class="acl-drawer-loading">
      <t-loading />
    </div>

    <div v-else class="acl-drawer-body">
      <t-alert
        v-if="showWikiWarning"
        theme="warning"
        :message="$t('knowledgeBase.acl.wikiWarning')"
        class="acl-wiki-alert"
      />

      <t-tabs v-model="activeMainTab" class="acl-main-tabs">
        <!-- Tab 1: Permission Config -->
        <t-tab-panel value="config" :label="$t('knowledgeBase.acl.configTabLabel')">
          <div class="acl-tab-content">
            <!-- Base Settings Card (KB only) -->
            <div v-if="resourceType === 'kb'" class="acl-base-card">
              <div class="acl-base-row">
                <div class="acl-base-info">
                  <div class="acl-base-title">{{ $t('knowledgeBase.acl.globalScopeTitle') }}</div>
                  <div class="acl-base-desc">{{ $t('knowledgeBase.acl.globalScopeHint') }}</div>
                </div>
                <div class="acl-base-controls">
                  <t-select
                    v-model="globalScopeMode"
                    style="width: 170px"
                    :popup-props="{ zIndex: 3000 }"
                    @change="schedulePreview"
                  >
                    <t-option value="restricted" :label="$t('knowledgeBase.acl.globalScopeRestricted')" />
                    <t-option value="all_members" :label="$t('knowledgeBase.acl.globalScopeAllMembers')" />
                  </t-select>
                  <t-select
                    v-if="globalScopeMode === 'all_members'"
                    v-model="globalScopePerm"
                    style="width: 145px"
                    :popup-props="{ zIndex: 3000 }"
                    @change="schedulePreview"
                  >
                    <t-option value="view" :label="$t('knowledgeBase.acl.permShort.view')" />
                    <t-option value="download" :label="$t('knowledgeBase.acl.permShort.download')" />
                    <t-option value="edit" :label="$t('knowledgeBase.acl.permShort.edit')" />
                  </t-select>
                </div>
              </div>

              <div class="acl-base-row">
                <div class="acl-base-info">
                  <div class="acl-base-title">{{ $t('knowledgeBase.acl.ownerDepartmentLabel') }}</div>
                  <div class="acl-base-desc">
                    <template v-if="ownerDepartmentId && ownerDeptLeaders.length > 0">
                      {{ $t('knowledgeBase.acl.ownerLeadersInfo', { names: ownerDeptLeaders.map((l) => l.username).join('、') }) }}
                    </template>
                    <template v-else-if="ownerDepartmentId">
                      {{ $t('knowledgeBase.acl.ownerLeadersEmpty') }}
                    </template>
                    <template v-else>
                      {{ $t('knowledgeBase.acl.ownerDepartmentHint') }}
                    </template>
                  </div>
                </div>
                <div class="acl-base-controls">
                  <t-tree-select
                    v-model="ownerDepartmentId"
                    :data="deptSelectTreeOptions"
                    clearable
                    filterable
                    style="width: 220px"
                    :tree-props="{ expandAll: true }"
                    :popup-props="{ zIndex: 3000 }"
                    :placeholder="$t('knowledgeBase.acl.ownerDepartmentPlaceholder')"
                    @change="schedulePreview"
                  />
                </div>
              </div>
            </div>

            <!-- Inherited Rules Strip (Folder / Document) -->
            <div v-if="resourceType !== 'kb'" class="acl-inherited-card">
              <button type="button" class="acl-inherited-toggle" @click="inheritedExpanded = !inheritedExpanded">
                <div class="acl-inherited-left">
                  <t-icon :name="inheritedExpanded ? 'chevron-down' : 'chevron-right'" size="15px" />
                  <span class="acl-inherited-title">{{ $t('knowledgeBase.acl.inheritedTitle') }}</span>
                  <t-tag size="small" variant="light">
                    {{ $t('knowledgeBase.acl.inheritedSummaryCount', { count: inheritedRules.length }) }}
                  </t-tag>
                </div>
                <span class="acl-inherited-hint">{{ $t('knowledgeBase.acl.inheritedHint') }}</span>
              </button>

              <div v-if="inheritedExpanded" class="acl-inherited-body">
                <div v-if="inheritedRules.length === 0" class="acl-inherited-empty">
                  {{ $t('knowledgeBase.acl.inheritedEmpty') }}
                </div>
                <div v-else class="acl-inherited-list">
                  <div v-for="(item, idx) in inheritedRules" :key="idx" class="acl-inherited-row">
                    <div class="acl-inherited-row-left">
                      <t-tag size="small" variant="outline">{{ item.sourceLabel }}</t-tag>
                      <span class="acl-inherited-summary">{{ formatRuleTargetText(ruleToDraft(item.rule, idx)) }}</span>
                    </div>
                    <t-tag
                      size="small"
                      :theme="item.rule.effect === 'deny' ? 'danger' : 'success'"
                      variant="light"
                    >
                      {{
                        item.rule.effect === 'deny'
                          ? $t('knowledgeBase.acl.effect.deny')
                          : $t(`knowledgeBase.acl.permShort.${item.rule.permission}`)
                      }}
                    </t-tag>
                  </div>
                </div>
              </div>
            </div>

            <!-- Collaborators & Exceptions List -->
            <div class="acl-list-section">
              <div class="acl-list-header">
                <div>
                  <div class="acl-section-title">{{ $t('knowledgeBase.acl.collaboratorsTitle') }}</div>
                  <div class="acl-section-desc">{{ $t('knowledgeBase.acl.collaboratorsHint') }}</div>
                </div>
                <div class="acl-list-actions">
                  <t-button size="small" variant="outline" @click="openComboModal()">
                    <template #icon><t-icon name="add" /></template>
                    {{ $t('knowledgeBase.acl.addComboBtn') }}
                  </t-button>
                  <t-button size="small" theme="primary" @click="openPickerModal">
                    <template #icon><t-icon name="user-add" /></template>
                    {{ $t('knowledgeBase.acl.addSubjectsBtn') }}
                  </t-button>
                </div>
              </div>

              <div class="acl-collaborators-box">
                <!-- Pinned Default Managers Row -->
                <div class="acl-collab-row is-pinned">
                  <div class="acl-collab-left">
                    <div class="acl-collab-avatar is-manager">
                      <t-icon name="secured" size="16px" />
                    </div>
                    <div class="acl-collab-info">
                      <div class="acl-collab-title">{{ $t('knowledgeBase.acl.defaultManagersTitle') }}</div>
                      <div class="acl-collab-sub">
                        <template v-if="defaultManagerNames.length > 0">
                          {{ $t('knowledgeBase.acl.defaultManagersSub', { names: defaultManagerNames.join('、') }) }}
                        </template>
                        <template v-else>
                          {{ $t('knowledgeBase.acl.defaultManagersEmpty') }}
                        </template>
                      </div>
                    </div>
                  </div>
                  <t-tag size="small" theme="warning" variant="light">
                    {{ $t('knowledgeBase.acl.defaultManageBadge') }}
                  </t-tag>
                </div>

                <!-- Dynamic Single-Row Rules -->
                <div v-if="draftRules.length === 0" class="acl-collab-empty">
                  {{ $t('knowledgeBase.acl.emptyCollaborators') }}
                </div>

                <div
                  v-for="(rule, idx) in draftRules"
                  :key="rule.key"
                  class="acl-collab-row"
                  :class="{ 'is-deny': rule.effect === 'deny' }"
                >
                  <div class="acl-collab-left">
                    <div class="acl-collab-avatar" :class="rule.effect === 'deny' ? 'is-deny' : 'is-allow'">
                      <t-icon :name="iconForRule(rule)" size="15px" />
                    </div>
                    <div class="acl-collab-info">
                      <div class="acl-collab-title-line">
                        <span class="acl-collab-title" :title="formatRuleTargetText(rule)">
                          {{ formatRuleTargetText(rule) }}
                        </span>
                        <t-tag v-if="rule.effect === 'deny'" size="small" theme="danger" variant="light">
                          {{ $t('knowledgeBase.acl.overrideAllowBadge') }}
                        </t-tag>
                        <t-tag v-if="isCompositeDraftRule(rule)" size="small" theme="primary" variant="light">
                          {{ $t('knowledgeBase.acl.combo.compositeBadge') }}
                        </t-tag>
                      </div>

                      <div class="acl-collab-meta">
                        <button
                          v-if="!isCompositeDraftRule(rule) && rule.activeDimensions[0] === 'department'"
                          type="button"
                          class="acl-subdept-chip"
                          :class="{ active: rule.includeSubDepartments }"
                          @click="toggleRowSubDept(rule)"
                        >
                          {{
                            rule.includeSubDepartments
                              ? $t('knowledgeBase.acl.includeSubDepts')
                              : $t('knowledgeBase.acl.onlyCurrentDept')
                          }}
                        </button>
                        <span v-else class="acl-collab-sub">
                          {{ formatRuleSubInfo(rule) }}
                        </span>
                      </div>
                    </div>
                  </div>

                  <div class="acl-collab-right">
                    <t-tooltip
                      v-if="isCompositeDraftRule(rule)"
                      :content="$t('knowledgeBase.acl.editComboRule')"
                      placement="top"
                    >
                      <t-button
                        size="small"
                        variant="text"
                        shape="square"
                        :aria-label="$t('knowledgeBase.acl.editComboRule')"
                        @click="openComboModal(rule, idx)"
                      >
                        <t-icon name="edit" size="14px" />
                      </t-button>
                    </t-tooltip>

                    <t-select
                      :value="rule.effect === 'deny' ? 'deny' : rule.permission"
                      size="small"
                      class="acl-row-perm-select"
                      :class="{ 'is-deny': rule.effect === 'deny' }"
                      :popup-props="{ zIndex: 3000 }"
                      @change="(val: string) => onRowPermissionChange(rule, val)"
                    >
                      <t-option value="view" :label="$t('knowledgeBase.acl.permShort.view')" />
                      <t-option value="download" :label="$t('knowledgeBase.acl.permShort.download')" />
                      <t-option value="edit" :label="$t('knowledgeBase.acl.permShort.edit')" />
                      <t-option value="manage" :label="$t('knowledgeBase.acl.permShort.manage')" />
                      <t-option value="deny" :label="$t('knowledgeBase.acl.denyAccessOption')" />
                    </t-select>

                    <t-tooltip :content="$t('knowledgeBase.acl.removeRule')" placement="top">
                      <t-button
                        size="small"
                        variant="text"
                        shape="square"
                        theme="danger"
                        :aria-label="$t('knowledgeBase.acl.removeRule')"
                        @click="removeRule(idx)"
                      >
                        <t-icon name="close" size="14px" />
                      </t-button>
                    </t-tooltip>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </t-tab-panel>

        <!-- Tab 2: Effective Members Detail -->
        <t-tab-panel value="members">
          <template #label>
            <span class="acl-tab-label">
              <span>{{ $t('knowledgeBase.acl.effectiveTabLabel') }}</span>
              <t-tag size="small" theme="success" variant="light">
                {{ $t('knowledgeBase.acl.accessibleCountBadge', { count: preview.allowed_members.length }) }}
              </t-tag>
            </span>
          </template>

          <div class="acl-tab-content acl-members-tab">
            <div class="acl-members-toolbar">
              <div class="acl-filter-pills">
                <button
                  v-for="pill in previewFilterPills"
                  :key="pill.key"
                  type="button"
                  class="acl-filter-pill"
                  :class="{ active: previewFilter === pill.key, 'is-danger': pill.key === 'denied' }"
                  @click="previewFilter = pill.key"
                >
                  {{ pill.label }}
                </button>
              </div>
              <t-input
                v-model="previewSearchKeyword"
                clearable
                size="small"
                class="acl-members-search"
                :placeholder="$t('knowledgeBase.acl.previewSearchPlaceholder')"
              >
                <template #prefix-icon><t-icon name="search" /></template>
              </t-input>
            </div>

            <div class="acl-members-table-wrap">
              <t-loading v-if="previewLoading" size="small" class="acl-members-loading" />
              <div v-if="filteredMemberRows.length === 0" class="acl-members-empty">
                {{ $t('knowledgeBase.acl.noMatchingMembers') }}
              </div>
              <table v-else class="acl-members-table">
                <thead>
                  <tr>
                    <th>{{ $t('knowledgeBase.acl.memberCol') }}</th>
                    <th>{{ $t('knowledgeBase.acl.deptRankCol') }}</th>
                    <th>{{ $t('knowledgeBase.acl.finalPermCol') }}</th>
                    <th>{{ $t('knowledgeBase.acl.sourceCol') }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="row in filteredMemberRows" :key="row.userId">
                    <td>
                      <div class="acl-member-cell">
                        <div class="acl-member-avatar" :class="row.avatarTone">
                          {{ getInitials(row.username || row.email) }}
                        </div>
                        <div class="acl-member-text">
                          <span class="acl-member-name">{{ row.username }}</span>
                          <span class="acl-member-email">{{ row.email }}</span>
                        </div>
                      </div>
                    </td>
                    <td>
                      <div class="acl-member-dept-cell">
                        <span>{{ row.deptText || '-' }}</span>
                        <span v-if="row.rankName" class="acl-member-rank-sub">{{ row.rankName }}</span>
                      </div>
                    </td>
                    <td>
                      <t-tag size="small" :theme="row.permTheme" variant="light">
                        {{ row.permLabel }}
                      </t-tag>
                    </td>
                    <td>
                      <span class="acl-member-source">{{ row.sourceLabel }}</span>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        </t-tab-panel>
      </t-tabs>
    </div>

    <template #footer>
      <div class="acl-drawer-footer">
        <span class="acl-footer-status">
          {{
            $t('knowledgeBase.acl.footerRealtimeStatus', {
              allowed: preview.allowed_members.length,
              denied: preview.denied_members.length,
              unmatched: unmatchedMembers.length,
            })
          }}
        </span>
        <div class="acl-footer-btns">
          <t-button variant="outline" @click="emit('close')">{{ $t('common.cancel') }}</t-button>
          <t-button theme="primary" :loading="saving" @click="handleSave">{{ $t('common.save') }}</t-button>
        </div>
      </div>
    </template>
  </t-drawer>

  <!-- Modal 1: Unified Dual-Pane Subject Picker -->
  <t-dialog
    v-model:visible="pickerVisible"
    attach="body"
    placement="center"
    :z-index="2650"
    width="760px"
    :header="$t('knowledgeBase.acl.picker.title')"
    :confirm-btn="{ content: $t('knowledgeBase.acl.picker.confirmAdd') }"
    :cancel-btn="{ content: $t('common.cancel') }"
    @confirm="confirmPickerSelection"
  >
    <div class="acl-picker-grid">
      <!-- Left: Search + 5 Tabs + Items -->
      <div class="acl-picker-left">
        <t-input
          v-model="pickerSearch"
          clearable
          size="small"
          :placeholder="$t('knowledgeBase.acl.picker.searchPlaceholder')"
        >
          <template #prefix-icon><t-icon name="search" /></template>
        </t-input>

        <div class="acl-picker-tabs">
          <button
            v-for="tab in PICKER_TABS"
            :key="tab"
            type="button"
            class="acl-picker-tab"
            :class="{ active: pickerTab === tab }"
            @click="pickerTab = tab"
          >
            {{ $t(`knowledgeBase.acl.picker.tabs.${tab}`) }}
          </button>
        </div>

        <div v-if="pickerTab === 'rank'" class="acl-picker-rank-op">
          <span class="acl-picker-rank-label">{{ $t('knowledgeBase.acl.picker.rankOpLabel') }}</span>
          <t-radio-group v-model="pickerRankOp" size="small" variant="default-filled">
            <t-radio-button value="gte">{{ $t('knowledgeBase.acl.rankOpGte') }}</t-radio-button>
            <t-radio-button value="eq">{{ $t('knowledgeBase.acl.rankOpEq') }}</t-radio-button>
          </t-radio-group>
        </div>

        <div class="acl-picker-list">
          <div v-if="filteredPickerItems.length === 0" class="acl-picker-empty">
            {{ $t('knowledgeBase.acl.picker.emptySearch') }}
          </div>
          <div
            v-for="item in filteredPickerItems"
            :key="item.rowKey"
            class="acl-picker-item"
            :class="{ 'is-disabled': item.disabled }"
            :style="{ paddingLeft: `${8 + item.depth * 16}px` }"
          >
            <template v-if="pickerTab === 'department'">
              <button
                v-if="item.kind === 'department' && item.expandable"
                type="button"
                class="acl-picker-expand-btn"
                :aria-label="isPickerDeptExpanded(item.id) ? $t('common.collapse') : $t('common.expand')"
                @click.stop="togglePickerDeptExpand(item.id)"
              >
                <t-icon
                  :name="isPickerDeptExpanded(item.id) ? 'chevron-down' : 'chevron-right'"
                  size="14px"
                />
              </button>
              <span v-else class="acl-picker-expand-spacer" />
            </template>

            <t-checkbox
              :checked="isItemPicked(item.kind, item.id)"
              :disabled="item.disabled"
              @change="(checked: boolean) => togglePickerItem(item, checked)"
            />

            <div
              class="acl-picker-item-main"
              :class="{ 'is-disabled': item.disabled }"
              @click="onPickerRowMainClick(item)"
            >
              <t-icon
                v-if="item.kind === 'department'"
                :name="isPickerDeptExpanded(item.id) ? 'folder-open' : 'folder'"
                size="15px"
                class="acl-picker-dept-icon"
              />
              <span v-else-if="item.kind === 'user'" class="acl-picker-mini-avatar">
                {{ item.avatarInitials || getInitials(item.label) }}
              </span>

              <div class="acl-picker-item-text">
                <div class="acl-picker-item-title-row">
                  <span class="acl-picker-item-name">{{ item.label }}</span>
                  <t-tag v-if="item.isLeader" size="small" theme="primary" variant="light">
                    {{ $t('knowledgeBase.acl.leaderTag') }}
                  </t-tag>
                  <t-tooltip
                    v-if="item.disabled && item.disabledReason"
                    :content="$t('knowledgeBase.acl.picker.defaultManagerTip')"
                    placement="top"
                  >
                    <t-tag size="small" theme="warning" variant="light">
                      {{ item.disabledReason }}
                    </t-tag>
                  </t-tooltip>
                  <t-tag v-else-if="item.existingPermLabel" size="small" variant="outline">
                    {{ item.existingPermLabel }}
                  </t-tag>
                </div>
                <span class="acl-picker-item-sub">{{ item.sub }}</span>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- Right: Selected Queue + Grant Permission -->
      <div class="acl-picker-right">
        <div class="acl-picker-right-header">
          <span class="acl-picker-right-title">
            {{ $t('knowledgeBase.acl.picker.selectedCount', { count: pickerDraft.length }) }}
          </span>
          <t-button size="small" variant="text" @click="pickerDraft = []">
            {{ $t('knowledgeBase.acl.picker.clearAll') }}
          </t-button>
        </div>

        <div class="acl-picker-selected-list">
          <div v-if="pickerDraft.length === 0" class="acl-picker-empty">
            {{ $t('knowledgeBase.acl.picker.emptySelected') }}
          </div>
          <div
            v-for="(item, idx) in pickerDraft"
            :key="`${item.kind}:${item.id}`"
            class="acl-picker-selected-chip"
          >
            <div class="acl-picker-selected-info">
              <t-tag size="small" variant="light">{{ $t(`knowledgeBase.acl.picker.tabs.${item.kind}`) }}</t-tag>
              <span class="acl-picker-selected-name">{{ item.label }}</span>
            </div>
            <t-button
              size="small"
              variant="text"
              shape="square"
              @click="pickerDraft.splice(idx, 1)"
            >
              <t-icon name="close" size="13px" />
            </t-button>
          </div>
        </div>

        <div class="acl-picker-perm-bar">
          <span class="acl-picker-perm-label">{{ $t('knowledgeBase.acl.picker.grantPermission') }}</span>
          <t-select
            v-model="pickerTargetPerm"
            style="flex: 1"
            :popup-props="{ zIndex: 3100 }"
          >
            <t-option value="view" :label="$t('knowledgeBase.acl.perm.view')" />
            <t-option value="download" :label="$t('knowledgeBase.acl.perm.download')" />
            <t-option value="edit" :label="$t('knowledgeBase.acl.perm.edit')" />
            <t-option value="manage" :label="$t('knowledgeBase.acl.perm.manage')" />
            <t-option value="deny" :label="$t('knowledgeBase.acl.denyAccessOption')" />
          </t-select>
        </div>
      </div>
    </div>
  </t-dialog>

  <!-- Modal 2: Composite AND Condition Rule Builder -->
  <t-dialog
    v-model:visible="comboVisible"
    attach="body"
    :z-index="2650"
    width="560px"
    :header="comboEditIndex !== null ? $t('knowledgeBase.acl.combo.editTitle') : $t('knowledgeBase.acl.combo.addTitle')"
    :confirm-btn="{ content: $t('knowledgeBase.acl.combo.confirmSave') }"
    :cancel-btn="{ content: $t('common.cancel') }"
    @confirm="confirmComboRule"
  >
    <div class="acl-combo-body">
      <div class="acl-section-desc">{{ $t('knowledgeBase.acl.combo.subtitle') }}</div>
      <t-form label-align="top">
        <t-form-item :label="$t('knowledgeBase.acl.combo.deptLabel')">
          <div class="acl-combo-dept-row">
            <t-tree-select
              v-model="comboForm.departmentIds"
              :data="deptSelectTreeOptions"
              multiple
              filterable
              clearable
              style="flex: 1"
              :tree-props="{ checkStrictly: true, expandAll: true }"
              :popup-props="{ zIndex: 3100 }"
              :placeholder="$t('knowledgeBase.acl.combo.deptPlaceholder')"
            />
            <t-checkbox v-model="comboForm.includeSubDepartments">
              {{ $t('knowledgeBase.acl.includeSubDepts') }}
            </t-checkbox>
          </div>
        </t-form-item>

        <t-form-item :label="$t('knowledgeBase.acl.combo.rankLabel')">
          <div class="acl-combo-rank-row">
            <t-select v-model="comboForm.rankOp" style="width: 120px" :popup-props="{ zIndex: 3100 }">
              <t-option value="" :label="$t('knowledgeBase.acl.combo.rankAny')" />
              <t-option value="gte" :label="$t('knowledgeBase.acl.rankOpGte')" />
              <t-option value="eq" :label="$t('knowledgeBase.acl.rankOpEq')" />
            </t-select>
            <t-select
              v-model="comboForm.rankLevel"
              :disabled="!comboForm.rankOp"
              style="flex: 1"
              :popup-props="{ zIndex: 3100 }"
              :placeholder="$t('knowledgeBase.acl.selectRank')"
            >
              <t-option
                v-for="r in sortedRanks"
                :key="r.id"
                :value="r.level"
                :label="`${r.name} (L${r.level})`"
              />
            </t-select>
          </div>
        </t-form-item>

        <t-form-item :label="$t('knowledgeBase.acl.combo.tagLabel')">
          <t-select
            v-model="comboForm.identityTagIds"
            multiple
            filterable
            clearable
            :popup-props="{ zIndex: 3100 }"
            :placeholder="$t('knowledgeBase.acl.combo.tagPlaceholder')"
          >
            <t-option v-for="tag in identityTags" :key="tag.id" :value="tag.id" :label="tag.name" />
          </t-select>
        </t-form-item>

        <t-form-item :label="$t('knowledgeBase.acl.combo.groupLabel')">
          <t-select
            v-model="comboForm.groupIds"
            multiple
            filterable
            clearable
            :popup-props="{ zIndex: 3100 }"
            :placeholder="$t('knowledgeBase.acl.combo.groupPlaceholder')"
          >
            <t-option v-for="g in groups" :key="g.id" :value="g.id" :label="g.name" />
          </t-select>
        </t-form-item>

        <t-form-item :label="$t('knowledgeBase.acl.combo.userLabel')">
          <t-select
            v-model="comboForm.userIds"
            multiple
            filterable
            clearable
            :popup-props="{ zIndex: 3100 }"
            :placeholder="$t('knowledgeBase.acl.combo.userPlaceholder')"
          >
            <t-option
              v-for="m in members"
              :key="m.user_id"
              :value="m.user_id"
              :disabled="defaultManagerSourceByUserId.has(m.user_id)"
              :label="formatComboUserLabel(m)"
            />
          </t-select>
        </t-form-item>

        <t-form-item :label="$t('knowledgeBase.acl.combo.permLabel')">
          <t-select v-model="comboForm.perm" :popup-props="{ zIndex: 3100 }">
            <t-option value="view" :label="$t('knowledgeBase.acl.perm.view')" />
            <t-option value="download" :label="$t('knowledgeBase.acl.perm.download')" />
            <t-option value="edit" :label="$t('knowledgeBase.acl.perm.edit')" />
            <t-option value="manage" :label="$t('knowledgeBase.acl.perm.manage')" />
            <t-option value="deny" :label="$t('knowledgeBase.acl.denyAccessOption')" />
          </t-select>
        </t-form-item>
      </t-form>

      <div class="acl-combo-preview-box">
        {{ comboPreviewText }}
      </div>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { MessagePlugin } from 'tdesign-vue-next';
import {
  listDepartments,
  listRanks,
  listIdentityTags,
  listUserGroups,
  listOrgMembers,
  getResourceACLRules,
  replaceResourceACLRules,
  previewEffectiveMembers,
  type ACLPermission,
  type ACLResourceType,
  type Department,
  type Rank,
  type IdentityTag,
  type UserGroup,
  type OrgMemberView,
  type ResourceACLRule,
  type EffectiveMembersPreview,
} from '@/api/enterprise-acl';
import {
  ancestorFolderPaths,
  buildDeptIndex,
  buildDeptTreeSelectOptions,
  computeDeptMemberCounts,
  computeUnmatchedMembers,
  draftToRule,
  expandSingleDimensionRule,
  getInitials,
  isCompositeDraftRule,
  ruleToDraft,
  splitGlobalAllMembersRule,
  stripLeaderSuffix,
  type ACLDimension,
  type DraftRuleRow,
} from '@/utils/enterpriseAcl';

type PickerTabKey = 'department' | 'user' | 'group' | 'rank' | 'identity_tag';
type PreviewFilterKey = 'all' | 'allowed' | 'manage' | 'edit' | 'download' | 'view' | 'denied' | 'none';

const PICKER_TABS: PickerTabKey[] = ['department', 'user', 'group', 'rank', 'identity_tag'];

const props = defineProps<{
  visible: boolean;
  resourceType: ACLResourceType;
  knowledgeBaseId: string;
  resourceTitle?: string;
  folderPath?: string;
  knowledgeId?: string;
  wikiEnabled?: boolean;
}>();

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'saved'): void;
}>();

const { t } = useI18n();

const loading = ref(false);
const saving = ref(false);
const previewLoading = ref(false);
const activeMainTab = ref<'config' | 'members'>('config');

const deptTree = ref<Department[]>([]);
const flatDepts = ref<Department[]>([]);
const ranks = ref<Rank[]>([]);
const identityTags = ref<IdentityTag[]>([]);
const groups = ref<UserGroup[]>([]);
const members = ref<OrgMemberView[]>([]);

const ownerDepartmentId = ref<string | null>(null);
const globalScopeMode = ref<'restricted' | 'all_members'>('restricted');
const globalScopePerm = ref<ACLPermission>('view');
const globalScopeNote = ref('');
const draftRules = ref<DraftRuleRow[]>([]);

interface InheritedRuleItem {
  sourceLabel: string;
  rule: ResourceACLRule;
}
const inheritedRules = ref<InheritedRuleItem[]>([]);
const inheritedExpanded = ref(false);

const preview = ref<EffectiveMembersPreview>({ allowed_members: [], denied_members: [] });
const previewFilter = ref<PreviewFilterKey>('all');
const previewSearchKeyword = ref('');

let nextKey = 1;
const allocKey = () => nextKey++;
let previewTimer: ReturnType<typeof setTimeout> | null = null;

const deptIndex = computed(() => buildDeptIndex(deptTree.value, flatDepts.value));
const deptCounts = computed(() => computeDeptMemberCounts(flatDepts.value, members.value));
const deptSelectTreeOptions = computed(() => buildDeptTreeSelectOptions(deptIndex.value.roots));
const sortedRanks = computed(() => [...ranks.value].sort((a, b) => a.level - b.level));

const showWikiWarning = computed(
  () => !!props.wikiEnabled && (props.resourceType === 'folder' || props.resourceType === 'knowledge'),
);

const drawerTitle = computed(() => {
  const target = props.resourceTitle || props.folderPath || props.knowledgeBaseId;
  return `${t('knowledgeBase.acl.drawerTitle')} · ${target}`;
});

const resourceTypeIcon = computed(() => {
  if (props.resourceType === 'folder') return 'folder';
  if (props.resourceType === 'knowledge') return 'file';
  return 'layers';
});

const resourcePathDisplay = computed(() => {
  if (props.resourceType === 'kb') return props.resourceTitle || props.knowledgeBaseId;
  if (props.resourceType === 'folder') return props.folderPath || t('knowledgeBase.acl.rootPath');
  const title = props.resourceTitle || props.knowledgeId || '';
  return props.folderPath ? `${props.folderPath} / ${title}` : `${t('knowledgeBase.acl.rootPath')} / ${title}`;
});

const ownerDeptLeaders = computed(() => {
  if (!ownerDepartmentId.value) return [];
  const did = ownerDepartmentId.value;
  return members.value.filter((m) =>
    (m.departments || []).some((d) => d.department_id === did && d.is_leader),
  );
});

const defaultManagerSourceByUserId = computed(() => {
  const map = new Map<string, string>();
  const ownerDept = ownerDepartmentId.value;
  const leaderMatchDepts = new Set<string>();
  if (ownerDept) {
    leaderMatchDepts.add(ownerDept);
    const ancestors = deptIndex.value.ancestorIdsMap.get(ownerDept) || [];
    for (const anc of ancestors) leaderMatchDepts.add(anc);
  }

  for (const m of members.value) {
    if (m.is_system_admin) {
      map.set(m.user_id, 'system_admin');
    } else if (m.tenant_role === 'owner' || m.tenant_role === 'admin') {
      map.set(m.user_id, 'tenant_admin');
    } else if (
      leaderMatchDepts.size > 0 &&
      (m.departments || []).some((d) => d.is_leader && leaderMatchDepts.has(d.department_id))
    ) {
      map.set(m.user_id, 'dept_leader');
    }
  }

  // Also include the KB creator when reported by the backend preview
  for (const entry of preview.value.allowed_members || []) {
    if (entry.source === 'creator' && !map.has(entry.user_id)) {
      map.set(entry.user_id, 'creator');
    }
  }
  return map;
});

const defaultManagerNames = computed(() => {
  const names: string[] = [];
  for (const m of members.value) {
    if (defaultManagerSourceByUserId.value.has(m.user_id)) {
      names.push(m.username || m.email);
    }
  }
  return names;
});

const existingSingleUserPermByUserId = computed(() => {
  const map = new Map<string, ACLPermission | 'deny'>();
  for (const r of draftRules.value) {
    if (isCompositeDraftRule(r)) continue;
    if (r.activeDimensions[0] !== 'user' || r.userIds.length !== 1) continue;
    map.set(r.userIds[0], r.effect === 'deny' ? 'deny' : r.permission);
  }
  return map;
});

function formatComboUserLabel(m: OrgMemberView): string {
  const src = defaultManagerSourceByUserId.value.get(m.user_id);
  const base = `${m.username} (${m.email})`;
  if (!src) return base;
  return `${base} · ${t('knowledgeBase.acl.picker.defaultManagerTag', { role: formatSourceLabel(src) })}`;
}

const deptNameById = computed(() => new Map(flatDepts.value.map((d) => [d.id, d.name])));
const groupById = computed(() => new Map(groups.value.map((g) => [g.id, g])));
const tagNameById = computed(() => new Map(identityTags.value.map((tag) => [tag.id, tag.name])));
const memberById = computed(() => new Map(members.value.map((m) => [m.user_id, m])));

function iconForRule(rule: DraftRuleRow): string {
  if (isCompositeDraftRule(rule)) return 'app';
  const dim = rule.activeDimensions[0];
  if (dim === 'department') return 'folder';
  if (dim === 'user') return 'user';
  if (dim === 'group') return 'usergroup';
  if (dim === 'rank') return 'star';
  if (dim === 'identity_tag') return 'tag';
  return 'usergroup';
}

function formatRuleTargetText(rule: DraftRuleRow): string {
  const parts: string[] = [];
  if (rule.allMembers || rule.activeDimensions.includes('all_members')) {
    parts.push(t('knowledgeBase.acl.ruleSummaryAllMembers'));
  } else {
    for (const dim of rule.activeDimensions) {
      if (dim === 'department' && rule.departmentIds.length > 0) {
        const names = rule.departmentIds.map((id) => deptNameById.value.get(id) || id).join('、');
        parts.push(
          isCompositeDraftRule(rule) && rule.includeSubDepartments
            ? `${names}${t('knowledgeBase.acl.ruleSummaryDeptSuffix')}`
            : names,
        );
      } else if (dim === 'user' && rule.userIds.length > 0) {
        parts.push(rule.userIds.map((id) => memberById.value.get(id)?.username || id).join('、'));
      } else if (dim === 'group' && rule.groupIds.length > 0) {
        parts.push(rule.groupIds.map((id) => groupById.value.get(id)?.name || id).join('、'));
      } else if (dim === 'rank' && rule.rankOp && rule.rankLevel != null) {
        const rankObj = ranks.value.find((r) => r.level === rule.rankLevel);
        const rankLabel = rankObj ? `${rankObj.name} (L${rankObj.level})` : `L${rule.rankLevel}`;
        const opStr = rule.rankOp === 'eq' ? '=' : '>=';
        parts.push(`${t('knowledgeBase.acl.subject.rank')} ${opStr} ${rankLabel}`);
      } else if (dim === 'identity_tag' && rule.identityTagIds.length > 0) {
        parts.push(rule.identityTagIds.map((id) => tagNameById.value.get(id) || id).join('、'));
      }
    }
  }
  return parts.length > 0
    ? parts.join(` ${t('knowledgeBase.acl.andConnector')} `)
    : t('knowledgeBase.acl.ruleSummaryIncomplete');
}

function formatRuleSubInfo(rule: DraftRuleRow): string {
  if (isCompositeDraftRule(rule)) {
    return t('knowledgeBase.acl.combo.subtitle');
  }
  const dim = rule.activeDimensions[0];
  if (dim === 'user' && rule.userIds[0]) {
    const u = memberById.value.get(rule.userIds[0]);
    if (!u) return t('knowledgeBase.acl.subject.user');
    const primaryDept = u.departments?.find((d) => d.is_primary)?.department_name || u.departments?.[0]?.department_name;
    return primaryDept ? `${u.email} · ${primaryDept}` : u.email;
  }
  if (dim === 'group' && rule.groupIds[0]) {
    const g = groupById.value.get(rule.groupIds[0]);
    const cnt = g?.member_ids?.length ?? 0;
    return `${t('knowledgeBase.acl.subject.group')} · ${t('knowledgeBase.acl.picker.groupMembers', { count: cnt })}`;
  }
  if (dim === 'rank') return t('knowledgeBase.acl.subject.rank');
  if (dim === 'identity_tag') return t('knowledgeBase.acl.subject.identityTag');
  if (dim === 'all_members') return t('knowledgeBase.acl.allTenantMembersHint');
  return '';
}

function toggleRowSubDept(rule: DraftRuleRow) {
  rule.includeSubDepartments = !rule.includeSubDepartments;
  schedulePreview();
}

function onRowPermissionChange(rule: DraftRuleRow, val: string) {
  if (val === 'deny') {
    rule.effect = 'deny';
    rule.permission = 'none';
  } else {
    rule.effect = 'allow';
    rule.permission = val as ACLPermission;
  }
  schedulePreview();
}

function removeRule(index: number) {
  draftRules.value.splice(index, 1);
  schedulePreview();
}

function buildPayloadRules(): ResourceACLRule[] {
  const out = draftRules.value.map(draftToRule);
  if (props.resourceType === 'kb' && globalScopeMode.value === 'all_members') {
    out.unshift({
      effect: 'allow',
      permission: globalScopePerm.value,
      conditions: { all_members: true },
      note: globalScopeNote.value || '',
    });
  }
  return out;
}

// --- Effective Members Tab ---
const unmatchedMembers = computed(() => computeUnmatchedMembers(members.value, preview.value));

interface NormalizedMemberRow {
  userId: string;
  username: string;
  email: string;
  deptText: string;
  rankName?: string;
  perm: ACLPermission;
  denied: boolean;
  permLabel: string;
  permTheme: 'default' | 'primary' | 'success' | 'warning' | 'danger';
  avatarTone: string;
  sourceLabel: string;
}

function formatDeptLabels(names: string[]): string {
  return names
    .map((label) => {
      const { name, isLeader } = stripLeaderSuffix(label);
      return isLeader ? `${name} (${t('knowledgeBase.acl.leaderTag')})` : name;
    })
    .join('、');
}

function formatSourceLabel(source: string): string {
  const known = new Set(['system_admin', 'tenant_admin', 'creator', 'dept_leader', 'acl_disabled', 'rule', 'denied']);
  if (known.has(source)) return t(`knowledgeBase.acl.source.${source}`);
  return source;
}

function permTagTheme(perm: ACLPermission): 'default' | 'primary' | 'success' | 'warning' | 'danger' {
  if (perm === 'manage') return 'warning';
  if (perm === 'edit') return 'primary';
  if (perm === 'download') return 'success';
  return 'default';
}

const allMemberRows = computed<NormalizedMemberRow[]>(() => {
  const rows: NormalizedMemberRow[] = [];
  for (const m of preview.value.allowed_members || []) {
    rows.push({
      userId: m.user_id,
      username: m.username,
      email: m.email,
      deptText: m.department_names?.length ? formatDeptLabels(m.department_names) : '',
      rankName: m.rank_name,
      perm: m.permission,
      denied: false,
      permLabel: t(`knowledgeBase.acl.permShort.${m.permission}`),
      permTheme: permTagTheme(m.permission),
      avatarTone: 'is-allow',
      sourceLabel: formatSourceLabel(m.source),
    });
  }
  for (const m of preview.value.denied_members || []) {
    rows.push({
      userId: m.user_id,
      username: m.username,
      email: m.email,
      deptText: m.department_names?.length ? formatDeptLabels(m.department_names) : '',
      rankName: m.rank_name,
      perm: 'none',
      denied: true,
      permLabel: t('knowledgeBase.acl.permShort.none'),
      permTheme: 'danger',
      avatarTone: 'is-deny',
      sourceLabel: formatSourceLabel(m.source || 'denied'),
    });
  }
  for (const m of unmatchedMembers.value) {
    rows.push({
      userId: m.user_id,
      username: m.username,
      email: m.email,
      deptText: (m.departments || []).map((d) => d.department_name).join('、'),
      rankName: m.rank_name,
      perm: 'none',
      denied: false,
      permLabel: t('knowledgeBase.acl.permShort.none'),
      permTheme: 'default',
      avatarTone: 'is-muted',
      sourceLabel: t('knowledgeBase.acl.permShort.none'),
    });
  }
  return rows;
});

const previewFilterPills = computed(() => {
  const rows = allMemberRows.value;
  const cnt = (fn: (r: NormalizedMemberRow) => boolean) => rows.filter(fn).length;
  return [
    { key: 'all' as const, label: t('knowledgeBase.acl.previewFilter.all', { count: rows.length }) },
    { key: 'allowed' as const, label: t('knowledgeBase.acl.previewFilter.allowed', { count: cnt((r) => !r.denied && r.perm !== 'none') }) },
    { key: 'manage' as const, label: t('knowledgeBase.acl.previewFilter.manage', { count: cnt((r) => r.perm === 'manage') }) },
    { key: 'edit' as const, label: t('knowledgeBase.acl.previewFilter.edit', { count: cnt((r) => r.perm === 'edit') }) },
    { key: 'download' as const, label: t('knowledgeBase.acl.previewFilter.download', { count: cnt((r) => r.perm === 'download') }) },
    { key: 'view' as const, label: t('knowledgeBase.acl.previewFilter.view', { count: cnt((r) => r.perm === 'view') }) },
    { key: 'denied' as const, label: t('knowledgeBase.acl.previewFilter.denied', { count: cnt((r) => r.denied) }) },
    { key: 'none' as const, label: t('knowledgeBase.acl.previewFilter.none', { count: cnt((r) => !r.denied && r.perm === 'none') }) },
  ];
});

const filteredMemberRows = computed(() => {
  const kw = previewSearchKeyword.value.trim().toLowerCase();
  return allMemberRows.value.filter((row) => {
    if (previewFilter.value === 'allowed' && (row.denied || row.perm === 'none')) return false;
    if (['manage', 'edit', 'download', 'view'].includes(previewFilter.value) && row.perm !== previewFilter.value) {
      return false;
    }
    if (previewFilter.value === 'denied' && !row.denied) return false;
    if (previewFilter.value === 'none' && (row.denied || row.perm !== 'none')) return false;
    if (kw) {
      const hay = `${row.username} ${row.email} ${row.deptText}`.toLowerCase();
      if (!hay.includes(kw)) return false;
    }
    return true;
  });
});

// --- Unified Dual-Pane Picker ---
interface PickerCandidate {
  rowKey: string;
  kind: PickerTabKey;
  id: string;
  label: string;
  sub: string;
  depth: number;
  expandable?: boolean;
  isLeader?: boolean;
  avatarInitials?: string;
  disabled?: boolean;
  disabledReason?: string;
  existingPermLabel?: string;
  rankOp?: 'eq' | 'gte';
  rankLevel?: number;
}

const pickerVisible = ref(false);
const pickerTab = ref<PickerTabKey>('department');
const pickerSearch = ref('');
const pickerRankOp = ref<'eq' | 'gte'>('gte');
const pickerDraft = ref<PickerCandidate[]>([]);
const pickerTargetPerm = ref<ACLPermission | 'deny'>('download');
const pickerExpandedDeptIds = ref<Set<string>>(new Set());

const directMembersByDeptId = computed(() => {
  const map = new Map<string, Array<{ member: OrgMemberView; isLeader: boolean }>>();
  for (const m of members.value) {
    for (const d of m.departments || []) {
      const list = map.get(d.department_id) || [];
      list.push({ member: m, isLeader: !!d.is_leader });
      map.set(d.department_id, list);
    }
  }
  return map;
});

function isPickerDeptExpanded(deptId: string): boolean {
  return pickerSearch.value.trim().length > 0 || pickerExpandedDeptIds.value.has(deptId);
}

function togglePickerDeptExpand(deptId: string) {
  const next = new Set(pickerExpandedDeptIds.value);
  if (next.has(deptId)) next.delete(deptId);
  else next.add(deptId);
  pickerExpandedDeptIds.value = next;
}

function buildUserPickerCandidate(
  member: OrgMemberView,
  rowKey: string,
  depth: number,
  subText: string,
  isLeader = false,
): PickerCandidate {
  const displayName = member.username || member.email;
  const managerSrc = defaultManagerSourceByUserId.value.get(member.user_id);
  const existingPerm = existingSingleUserPermByUserId.value.get(member.user_id);
  const existingPermLabel = !managerSrc && existingPerm
    ? t('knowledgeBase.acl.picker.existingPermTag', {
        perm: existingPerm === 'deny' ? t('knowledgeBase.acl.effect.deny') : t(`knowledgeBase.acl.permShort.${existingPerm}`),
      })
    : undefined;

  return {
    rowKey,
    kind: 'user',
    id: member.user_id,
    label: displayName,
    sub: subText,
    depth,
    isLeader,
    avatarInitials: getInitials(displayName),
    disabled: Boolean(managerSrc),
    disabledReason: managerSrc
      ? t('knowledgeBase.acl.picker.defaultManagerTag', { role: formatSourceLabel(managerSrc) })
      : undefined,
    existingPermLabel,
  };
}

function onPickerRowMainClick(item: PickerCandidate) {
  if (item.kind === 'department' && item.expandable) {
    togglePickerDeptExpand(item.id);
    return;
  }
  if (item.disabled) return;
  togglePickerItem(item, !isItemPicked(item.kind, item.id));
}

function openPickerModal() {
  pickerTab.value = 'department';
  pickerSearch.value = '';
  pickerRankOp.value = 'gte';
  pickerDraft.value = [];
  pickerTargetPerm.value = 'download';
  pickerExpandedDeptIds.value = new Set();
  pickerVisible.value = true;
}

function buildDeptPickerSubtree(
  node: Department,
  depth: number,
  kw: string,
  visited: Set<string>,
): { rows: PickerCandidate[]; matched: boolean } {
  if (visited.has(node.id)) return { rows: [], matched: false };
  const nextVisited = new Set(visited);
  nextVisited.add(node.id);

  const total = deptCounts.value.subtreeCountByDept[node.id] ?? 0;
  const hasChildDepts = (node.children?.length ?? 0) > 0;
  const directMembers = directMembersByDeptId.value.get(node.id) || [];
  const expandable = hasChildDepts || directMembers.length > 0;

  const deptRow: PickerCandidate = {
    rowKey: `dept:${node.id}`,
    kind: 'department',
    id: node.id,
    label: node.name,
    sub: `${hasChildDepts ? t('knowledgeBase.acl.picker.hasSubDepts') : t('knowledgeBase.acl.picker.leafDept')} · ${t('knowledgeBase.acl.picker.groupMembers', { count: total })}`,
    depth,
    expandable,
  };

  if (!kw) {
    const out: PickerCandidate[] = [deptRow];
    if (pickerExpandedDeptIds.value.has(node.id)) {
      for (const child of node.children || []) {
        out.push(...buildDeptPickerSubtree(child, depth + 1, kw, nextVisited).rows);
      }
      for (const { member, isLeader } of directMembers) {
        out.push(
          buildUserPickerCandidate(member, `dept-user:${node.id}:${member.user_id}`, depth + 1, member.email, isLeader),
        );
      }
    }
    return { rows: out, matched: true };
  }

  const selfMatches = node.name.toLowerCase().includes(kw);
  const childRows: PickerCandidate[] = [];
  for (const child of node.children || []) {
    const childRes = buildDeptPickerSubtree(child, depth + 1, selfMatches ? '' : kw, nextVisited);
    if (selfMatches || childRes.matched) {
      childRows.push(...childRes.rows);
    }
  }
  for (const { member, isLeader } of directMembers) {
    const displayName = member.username || member.email;
    const memberMatches = `${displayName} ${member.email}`.toLowerCase().includes(kw);
    if (selfMatches || memberMatches) {
      childRows.push(
        buildUserPickerCandidate(member, `dept-user:${node.id}:${member.user_id}`, depth + 1, member.email, isLeader),
      );
    }
  }

  if (!selfMatches && childRows.length === 0) {
    return { rows: [], matched: false };
  }
  return { rows: [deptRow, ...childRows], matched: true };
}

const pickerItemsForTab = computed<PickerCandidate[]>(() => {
  if (pickerTab.value === 'department') {
    const kw = pickerSearch.value.trim().toLowerCase();
    const out: PickerCandidate[] = [];
    for (const root of deptIndex.value.roots) {
      const res = buildDeptPickerSubtree(root, 0, kw, new Set());
      if (res.matched) out.push(...res.rows);
    }
    return out;
  }
  if (pickerTab.value === 'user') {
    return members.value.map((m) => {
      const pDept = m.departments?.find((d) => d.is_primary)?.department_name || m.departments?.[0]?.department_name;
      return buildUserPickerCandidate(m, `user:${m.user_id}`, 0, pDept ? `${pDept} · ${m.email}` : m.email, false);
    });
  }
  if (pickerTab.value === 'group') {
    return groups.value.map((g) => ({
      rowKey: `group:${g.id}`,
      kind: 'group',
      id: g.id,
      label: g.name,
      sub: t('knowledgeBase.acl.picker.groupMembers', { count: (g.member_ids || []).length }),
      depth: 0,
    }));
  }
  if (pickerTab.value === 'rank') {
    const opStr = pickerRankOp.value === 'eq' ? '=' : '>=';
    return sortedRanks.value.map((r) => ({
      rowKey: `rank:${pickerRankOp.value}:${r.level}`,
      kind: 'rank',
      id: `${pickerRankOp.value}:${r.level}`,
      label: `${t('knowledgeBase.acl.subject.rank')} ${opStr} ${r.name} (L${r.level})`,
      sub: t('knowledgeBase.acl.picker.rankMatchHint'),
      depth: 0,
      rankOp: pickerRankOp.value,
      rankLevel: r.level,
    }));
  }
  return identityTags.value.map((tag) => ({
    rowKey: `tag:${tag.id}`,
    kind: 'identity_tag',
    id: tag.id,
    label: tag.name,
    sub: tag.description || t('knowledgeBase.acl.picker.tagHint'),
    depth: 0,
  }));
});

const filteredPickerItems = computed(() => {
  if (pickerTab.value === 'department') return pickerItemsForTab.value;
  const kw = pickerSearch.value.trim().toLowerCase();
  if (!kw) return pickerItemsForTab.value;
  return pickerItemsForTab.value.filter((it) => `${it.label} ${it.sub}`.toLowerCase().includes(kw));
});

function isItemPicked(kind: PickerTabKey, id: string): boolean {
  return pickerDraft.value.some((x) => x.kind === kind && x.id === id);
}

function togglePickerItem(item: PickerCandidate, checked: boolean) {
  if (item.disabled) return;
  const idx = pickerDraft.value.findIndex((x) => x.kind === item.kind && x.id === item.id);
  if (checked && idx === -1) {
    pickerDraft.value.push({ ...item });
  } else if (!checked && idx >= 0) {
    pickerDraft.value.splice(idx, 1);
  }
}

function findMatchingSingleRow(item: PickerCandidate): DraftRuleRow | undefined {
  return draftRules.value.find((r) => {
    if (isCompositeDraftRule(r)) return false;
    const dim = r.activeDimensions[0];
    if (dim !== item.kind) return false;
    if (dim === 'department') return r.departmentIds.length === 1 && r.departmentIds[0] === item.id;
    if (dim === 'user') return r.userIds.length === 1 && r.userIds[0] === item.id;
    if (dim === 'group') return r.groupIds.length === 1 && r.groupIds[0] === item.id;
    if (dim === 'identity_tag') return r.identityTagIds.length === 1 && r.identityTagIds[0] === item.id;
    if (dim === 'rank') return r.rankOp === item.rankOp && r.rankLevel === item.rankLevel;
    return false;
  });
}

function confirmPickerSelection() {
  if (pickerDraft.value.length === 0) {
    MessagePlugin.warning(t('knowledgeBase.acl.picker.selectAtLeastOne'));
    return;
  }
  const effect = pickerTargetPerm.value === 'deny' ? 'deny' : 'allow';
  const perm: ACLPermission = pickerTargetPerm.value === 'deny' ? 'none' : pickerTargetPerm.value;

  for (const item of pickerDraft.value) {
    const existing = findMatchingSingleRow(item);
    if (existing) {
      existing.effect = effect;
      existing.permission = perm;
      continue;
    }

    const row: DraftRuleRow = {
      key: allocKey(),
      allMembers: false,
      departmentIds: item.kind === 'department' ? [item.id] : [],
      includeSubDepartments: true,
      rankOp: item.kind === 'rank' ? item.rankOp || 'gte' : '',
      rankLevel: item.kind === 'rank' ? item.rankLevel ?? null : null,
      identityTagIds: item.kind === 'identity_tag' ? [item.id] : [],
      groupIds: item.kind === 'group' ? [item.id] : [],
      userIds: item.kind === 'user' ? [item.id] : [],
      activeDimensions: [item.kind],
      effect,
      permission: perm,
      note: '',
      showNote: false,
    };
    draftRules.value.push(row);
  }

  const count = pickerDraft.value.length;
  pickerVisible.value = false;
  MessagePlugin.success(t('knowledgeBase.acl.picker.addedToast', { count }));
  schedulePreview();
}

// --- Composite AND Rule Modal ---
const comboVisible = ref(false);
const comboEditIndex = ref<number | null>(null);
const comboForm = reactive<{
  departmentIds: string[];
  includeSubDepartments: boolean;
  rankOp: '' | 'eq' | 'gte';
  rankLevel: number | null;
  identityTagIds: string[];
  groupIds: string[];
  userIds: string[];
  perm: ACLPermission | 'deny';
}>({
  departmentIds: [],
  includeSubDepartments: true,
  rankOp: 'gte',
  rankLevel: null,
  identityTagIds: [],
  groupIds: [],
  userIds: [],
  perm: 'edit',
});

function openComboModal(existing?: DraftRuleRow, index?: number) {
  if (existing && typeof index === 'number') {
    comboEditIndex.value = index;
    comboForm.departmentIds = [...existing.departmentIds];
    comboForm.includeSubDepartments = existing.includeSubDepartments;
    comboForm.rankOp = existing.rankOp;
    comboForm.rankLevel = existing.rankLevel;
    comboForm.identityTagIds = [...existing.identityTagIds];
    comboForm.groupIds = [...existing.groupIds];
    comboForm.userIds = [...existing.userIds];
    comboForm.perm = existing.effect === 'deny' ? 'deny' : existing.permission;
  } else {
    comboEditIndex.value = null;
    comboForm.departmentIds = [];
    comboForm.includeSubDepartments = true;
    comboForm.rankOp = sortedRanks.value.length > 0 ? 'gte' : '';
    comboForm.rankLevel = sortedRanks.value[0]?.level ?? null;
    comboForm.identityTagIds = [];
    comboForm.groupIds = [];
    comboForm.userIds = [];
    comboForm.perm = 'edit';
  }
  comboVisible.value = true;
}

const comboPreviewText = computed(() => {
  const parts: string[] = [];
  if (comboForm.departmentIds.length > 0) {
    const names = comboForm.departmentIds.map((id) => deptNameById.value.get(id) || id).join('、');
    parts.push(
      comboForm.includeSubDepartments ? `${names}${t('knowledgeBase.acl.ruleSummaryDeptSuffix')}` : names,
    );
  }
  if (comboForm.rankOp && comboForm.rankLevel != null) {
    const rk = ranks.value.find((r) => r.level === comboForm.rankLevel);
    const label = rk ? `${rk.name} (L${rk.level})` : `L${comboForm.rankLevel}`;
    parts.push(`${t('knowledgeBase.acl.subject.rank')} ${comboForm.rankOp === 'eq' ? '=' : '>='} ${label}`);
  }
  if (comboForm.identityTagIds.length > 0) {
    parts.push(comboForm.identityTagIds.map((id) => tagNameById.value.get(id) || id).join('、'));
  }
  if (comboForm.groupIds.length > 0) {
    parts.push(comboForm.groupIds.map((id) => groupById.value.get(id)?.name || id).join('、'));
  }
  if (comboForm.userIds.length > 0) {
    parts.push(comboForm.userIds.map((id) => memberById.value.get(id)?.username || id).join('、'));
  }
  if (parts.length === 0) return t('knowledgeBase.acl.combo.previewEmpty');
  const target = parts.join(` ${t('knowledgeBase.acl.andConnector')} `);
  if (comboForm.perm === 'deny') {
    return t('knowledgeBase.acl.combo.previewDeny', { target });
  }
  return t('knowledgeBase.acl.combo.previewAllow', {
    target,
    perm: t(`knowledgeBase.acl.permShort.${comboForm.perm}`),
  });
});

function confirmComboRule() {
  const activeDims: ACLDimension[] = [];
  if (comboForm.departmentIds.length > 0) activeDims.push('department');
  if (comboForm.userIds.length > 0) activeDims.push('user');
  if (comboForm.groupIds.length > 0) activeDims.push('group');
  if (comboForm.rankOp && comboForm.rankLevel != null) activeDims.push('rank');
  if (comboForm.identityTagIds.length > 0) activeDims.push('identity_tag');

  if (activeDims.length === 0) {
    MessagePlugin.warning(t('knowledgeBase.acl.combo.selectAtLeastOneCond'));
    return;
  }

  const effect = comboForm.perm === 'deny' ? 'deny' : 'allow';
  const permission: ACLPermission = comboForm.perm === 'deny' ? 'none' : comboForm.perm;
  const row: DraftRuleRow = {
    key: comboEditIndex.value !== null ? draftRules.value[comboEditIndex.value].key : allocKey(),
    allMembers: false,
    departmentIds: [...comboForm.departmentIds],
    includeSubDepartments: comboForm.includeSubDepartments,
    rankOp: comboForm.rankOp,
    rankLevel: comboForm.rankOp ? comboForm.rankLevel : null,
    identityTagIds: [...comboForm.identityTagIds],
    groupIds: [...comboForm.groupIds],
    userIds: [...comboForm.userIds],
    activeDimensions: activeDims,
    effect,
    permission,
    note: '',
    showNote: false,
  };

  if (comboEditIndex.value !== null) {
    draftRules.value[comboEditIndex.value] = row;
  } else {
    draftRules.value.push(row);
  }
  comboVisible.value = false;
  schedulePreview();
}

// --- API Data Loading & Saving ---
async function runPreview() {
  if (!props.knowledgeBaseId) return;
  previewLoading.value = true;
  try {
    const res = await previewEffectiveMembers({
      resource_type: props.resourceType,
      knowledge_base_id: props.knowledgeBaseId,
      folder_path: props.folderPath || '',
      knowledge_id: props.knowledgeId || '',
      owner_department_id: ownerDepartmentId.value || null,
      use_owner_dept_override: props.resourceType === 'kb',
      rules: buildPayloadRules(),
      use_draft_rules: true,
    });
    preview.value = res?.data || { allowed_members: [], denied_members: [] };
  } catch {
    // Keep last preview if transient draft is incomplete
  } finally {
    previewLoading.value = false;
  }
}

function schedulePreview() {
  if (previewTimer) clearTimeout(previewTimer);
  previewTimer = setTimeout(() => {
    void runPreview();
  }, 200);
}

async function loadInheritedRules() {
  if (props.resourceType === 'kb' || !props.knowledgeBaseId) {
    inheritedRules.value = [];
    return;
  }
  const ancestors = ancestorFolderPaths(props.folderPath, props.resourceType === 'knowledge');
  const requests = [
    getResourceACLRules({ resource_type: 'kb', kb_id: props.knowledgeBaseId }).then((res) => ({
      sourceLabel: t('knowledgeBase.acl.inheritedKbSource'),
      rules: res?.data?.rules || [],
    })),
    ...ancestors.map((path) =>
      getResourceACLRules({
        resource_type: 'folder',
        kb_id: props.knowledgeBaseId,
        folder_path: path,
      }).then((res) => ({
        sourceLabel: t('knowledgeBase.acl.inheritedFolderSource', { path }),
        rules: res?.data?.rules || [],
      })),
    ),
  ];

  const settled = await Promise.allSettled(requests);
  const collected: InheritedRuleItem[] = [];
  for (const r of settled) {
    if (r.status === 'fulfilled') {
      for (const rule of r.value.rules) {
        collected.push({ sourceLabel: r.value.sourceLabel, rule });
      }
    }
  }
  inheritedRules.value = collected;
}

async function loadDrawerData() {
  if (!props.visible || !props.knowledgeBaseId) return;
  loading.value = true;
  activeMainTab.value = 'config';
  previewFilter.value = 'all';
  previewSearchKeyword.value = '';
  inheritedExpanded.value = false;
  try {
    const [dRes, rRes, tRes, gRes, mRes, aclRes] = await Promise.all([
      listDepartments(),
      listRanks(),
      listIdentityTags(),
      listUserGroups(),
      listOrgMembers(),
      getResourceACLRules({
        resource_type: props.resourceType,
        kb_id: props.knowledgeBaseId,
        folder_path: props.folderPath,
        knowledge_id: props.knowledgeId,
      }),
    ]);
    deptTree.value = dRes?.data?.tree || [];
    flatDepts.value = dRes?.data?.flat || [];
    ranks.value = rRes?.data || [];
    identityTags.value = tRes?.data || [];
    groups.value = gRes?.data || [];
    members.value = mRes?.data || [];
    ownerDepartmentId.value = aclRes?.data?.owner_department_id || null;

    const loadedRules = aclRes?.data?.rules || [];
    const split = splitGlobalAllMembersRule(loadedRules, props.resourceType === 'kb');
    globalScopeMode.value = split.globalScopeMode;
    globalScopePerm.value = split.globalScopePerm;
    globalScopeNote.value = split.globalScopeNote;

    const rows: DraftRuleRow[] = [];
    for (const r of split.restRules) {
      rows.push(...expandSingleDimensionRule(r, allocKey));
    }
    draftRules.value = rows;

    if (props.resourceType !== 'kb') {
      await loadInheritedRules();
    } else {
      inheritedRules.value = [];
    }

    await runPreview();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('knowledgeBase.acl.loadFailed'));
  } finally {
    loading.value = false;
  }
}

watch(
  () => [props.visible, props.resourceType, props.knowledgeBaseId, props.folderPath, props.knowledgeId],
  ([vis]) => {
    if (vis) void loadDrawerData();
  },
  { immediate: true },
);

async function handleSave() {
  saving.value = true;
  try {
    await replaceResourceACLRules({
      resource_type: props.resourceType,
      knowledge_base_id: props.knowledgeBaseId,
      folder_path: props.folderPath || '',
      knowledge_id: props.knowledgeId || '',
      owner_department_id: ownerDepartmentId.value || null,
      update_owner_department: props.resourceType === 'kb',
      rules: buildPayloadRules(),
    });
    MessagePlugin.success(t('knowledgeBase.acl.saveSuccess'));
    emit('saved');
    emit('close');
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('knowledgeBase.acl.saveFailed'));
  } finally {
    saving.value = false;
  }
}
</script>

<style scoped lang="less">
.acl-drawer-header {
  display: flex;
  align-items: center;
  gap: var(--app-space-3);
  min-width: 0;
}

.acl-drawer-header-icon {
  width: 32px;
  height: 32px;
  border-radius: var(--app-radius-md);
  background: var(--td-brand-color-light);
  color: var(--td-brand-color);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.acl-drawer-header-text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.acl-drawer-title-row {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
}

.acl-drawer-title {
  font-size: var(--app-text-xl);
  font-weight: 600;
  color: var(--td-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.acl-drawer-subtitle {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.acl-drawer-loading {
  display: flex;
  justify-content: center;
  padding: var(--app-space-10) 0;
}

.acl-drawer-body {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-3);
}

.acl-wiki-alert {
  margin-bottom: var(--app-space-1);
}

.acl-main-tabs {
  :deep(.t-tabs__content) {
    padding-top: var(--app-space-4);
  }
}

.acl-tab-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.acl-tab-content {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
}

.acl-base-card {
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-lg);
  background: var(--td-bg-color-secondarycontainer);
  overflow: hidden;
}

.acl-base-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--app-space-3);
  padding: var(--app-space-3) var(--app-space-4);

  & + .acl-base-row {
    border-top: 1px solid var(--td-component-stroke);
  }
}

.acl-base-info {
  flex: 1;
  min-width: 220px;
}

.acl-base-title {
  font-size: var(--app-text-base);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.acl-base-desc {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  margin-top: 2px;
}

.acl-base-controls {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.acl-inherited-card {
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-lg);
  background: var(--td-bg-color-secondarycontainer);
  overflow: hidden;
}

.acl-inherited-toggle {
  width: 100%;
  border: 0;
  background: transparent;
  padding: var(--app-space-2) var(--app-space-3);
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--app-space-2);
  cursor: pointer;
  text-align: left;

  &:hover {
    background: var(--td-bg-color-container-hover);
  }
}

.acl-inherited-left {
  display: flex;
  align-items: center;
  gap: 6px;
}

.acl-inherited-title {
  font-size: var(--app-text-sm);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.acl-inherited-hint {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.acl-inherited-body {
  padding: var(--app-space-2) var(--app-space-3) var(--app-space-3);
  border-top: 1px solid var(--td-component-stroke);
}

.acl-inherited-empty {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}

.acl-inherited-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.acl-inherited-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  font-size: var(--app-text-sm);
}

.acl-inherited-row-left {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.acl-inherited-summary {
  color: var(--td-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.acl-list-section {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-3);
}

.acl-list-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--app-space-2);
}

.acl-section-title {
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.acl-section-desc {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  margin-top: 2px;
}

.acl-list-actions {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
}

.acl-collaborators-box {
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-lg);
  background: var(--td-bg-color-container);
  overflow: hidden;
}

.acl-collab-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-3);
  padding: 10px var(--app-space-4);
  transition: background-color var(--app-motion-fast) ease;

  & + .acl-collab-row {
    border-top: 1px solid var(--td-component-stroke);
  }

  &.is-pinned {
    background: var(--td-bg-color-secondarycontainer);
  }

  &.is-deny {
    background: color-mix(in srgb, var(--td-error-color) 5%, var(--td-bg-color-container));
  }

  &:not(.is-pinned):not(.is-deny):hover {
    background: var(--td-bg-color-container-hover);
  }
}

.acl-collab-empty {
  padding: var(--app-space-6) var(--app-space-4);
  border-top: 1px solid var(--td-component-stroke);
  text-align: center;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}

.acl-collab-left {
  display: flex;
  align-items: center;
  gap: var(--app-space-3);
  min-width: 0;
  flex: 1;
}

.acl-collab-avatar {
  width: 32px;
  height: 32px;
  border-radius: 50%;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;

  &.is-manager {
    background: var(--td-warning-color-light);
    color: var(--td-warning-color);
  }

  &.is-allow {
    background: var(--td-brand-color-light);
    color: var(--td-brand-color);
  }

  &.is-deny {
    background: var(--td-error-color-light);
    color: var(--td-error-color);
  }
}

.acl-collab-info {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
}

.acl-collab-title-line {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.acl-collab-title {
  font-size: var(--app-text-base);
  font-weight: 500;
  color: var(--td-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.acl-collab-sub {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.acl-collab-meta {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 2px;
}

.acl-subdept-chip {
  padding: 1px 8px;
  border-radius: var(--app-radius-xs);
  border: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-container);
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  cursor: pointer;
  transition: border-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover,
  &.active {
    border-color: var(--td-brand-color);
    color: var(--td-brand-color);
  }
}

.acl-collab-right {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.acl-row-perm-select {
  width: 146px;

  &.is-deny :deep(.t-input) {
    border-color: var(--td-error-color);
    color: var(--td-error-color);
  }
}

/* Tab 2: Effective Members Table */
.acl-members-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--app-space-2);
}

.acl-filter-pills {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.acl-filter-pill {
  padding: 4px 10px;
  border-radius: var(--app-radius-pill);
  border: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);
  cursor: pointer;
  transition: border-color var(--app-motion-fast) ease, background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &.active {
    border-color: var(--td-brand-color);
    background: var(--td-brand-color-light);
    color: var(--td-brand-color);
    font-weight: 500;
  }

  &.is-danger.active {
    border-color: var(--td-error-color);
    background: var(--td-error-color-light);
    color: var(--td-error-color);
  }
}

.acl-members-search {
  width: 220px;
}

.acl-members-table-wrap {
  position: relative;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-lg);
  overflow-x: auto;
  background: var(--td-bg-color-container);
}

.acl-members-loading {
  position: absolute;
  top: var(--app-space-2);
  right: var(--app-space-2);
}

.acl-members-empty {
  padding: var(--app-space-8) var(--app-space-4);
  text-align: center;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}

.acl-members-table {
  width: 100%;
  border-collapse: collapse;
  text-align: left;

  th {
    padding: 10px var(--app-space-3);
    font-size: var(--app-text-sm);
    font-weight: 600;
    color: var(--td-text-color-secondary);
    background: var(--td-bg-color-secondarycontainer);
    border-bottom: 1px solid var(--td-component-stroke);
    white-space: nowrap;
  }

  td {
    padding: 10px var(--app-space-3);
    font-size: var(--app-text-md);
    border-bottom: 1px solid var(--td-component-stroke);
    vertical-align: middle;
  }

  tbody tr:last-child td {
    border-bottom: none;
  }

  tbody tr:hover {
    background: var(--td-bg-color-container-hover);
  }
}

.acl-member-cell {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.acl-member-avatar {
  width: 28px;
  height: 28px;
  border-radius: 50%;
  font-size: var(--app-text-xs);
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;

  &.is-allow {
    background: var(--td-brand-color-light);
    color: var(--td-brand-color);
  }

  &.is-deny {
    background: var(--td-error-color-light);
    color: var(--td-error-color);
  }

  &.is-muted {
    background: var(--td-bg-color-secondarycontainer);
    color: var(--td-text-color-secondary);
  }
}

.acl-member-text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.acl-member-name {
  font-size: var(--app-text-md);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.acl-member-email {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.acl-member-dept-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
}

.acl-member-rank-sub {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.acl-member-source {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

/* Footer */
.acl-drawer-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--app-space-2);
  width: 100%;
}

.acl-footer-status {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.acl-footer-btns {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
}

/* Picker Modal */
.acl-picker-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-lg);
  overflow: hidden;
  min-height: 360px;
  max-height: 440px;
}

.acl-picker-left,
.acl-picker-right {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
  padding: var(--app-space-3);
  min-height: 0;
}

.acl-picker-right {
  background: var(--td-bg-color-secondarycontainer);
  border-left: 1px solid var(--td-component-stroke);
}

.acl-picker-tabs {
  display: flex;
  align-items: center;
  gap: 4px;
  overflow-x: auto;
  padding-bottom: 6px;
  border-bottom: 1px solid var(--td-component-stroke);
  flex-shrink: 0;
}

.acl-picker-tab {
  border: 0;
  background: transparent;
  padding: 4px 8px;
  border-radius: var(--app-radius-sm);
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  cursor: pointer;
  white-space: nowrap;

  &.active {
    background: var(--td-brand-color-light);
    color: var(--td-brand-color);
    font-weight: 500;
  }
}

.acl-picker-rank-op {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  flex-shrink: 0;
}

.acl-picker-rank-label {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.acl-picker-list,
.acl-picker-selected-list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.acl-picker-empty {
  padding: var(--app-space-6) var(--app-space-2);
  text-align: center;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}

.acl-picker-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 8px;
  border-radius: var(--app-radius-sm);

  &:hover:not(.is-disabled) {
    background: var(--td-bg-color-container-hover);
  }

  &.is-disabled {
    opacity: 0.68;
  }
}

.acl-picker-expand-btn {
  width: 20px;
  height: 20px;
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

.acl-picker-expand-spacer {
  width: 20px;
  flex-shrink: 0;
}

.acl-picker-item-main {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex: 1;
  cursor: pointer;

  &.is-disabled {
    cursor: not-allowed;
  }
}

.acl-picker-dept-icon {
  color: var(--td-brand-color);
  flex-shrink: 0;
}

.acl-picker-mini-avatar {
  width: 24px;
  height: 24px;
  border-radius: 50%;
  background: var(--td-brand-color-light);
  color: var(--td-brand-color);
  font-size: var(--app-text-xs);
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.acl-picker-item-text {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
}

.acl-picker-item-title-row {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.acl-picker-item-name {
  font-size: var(--app-text-md);
  color: var(--td-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.acl-picker-item-sub {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.acl-picker-right-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-shrink: 0;
}

.acl-picker-right-title {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.acl-picker-selected-chip {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  padding: 5px 8px;
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-stroke);
}

.acl-picker-selected-info {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.acl-picker-selected-name {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.acl-picker-perm-bar {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  padding-top: var(--app-space-2);
  border-top: 1px solid var(--td-component-stroke);
  flex-shrink: 0;
}

.acl-picker-perm-label {
  font-size: var(--app-text-sm);
  font-weight: 500;
  color: var(--td-text-color-primary);
  white-space: nowrap;
}

/* Combo Modal */
.acl-combo-body {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-3);
}

.acl-combo-dept-row,
.acl-combo-rank-row {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  width: 100%;
}

.acl-combo-preview-box {
  padding: var(--app-space-2) var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-secondarycontainer);
  border: 1px solid var(--td-component-stroke);
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

@media (max-width: 640px) {
  .acl-picker-grid {
    grid-template-columns: 1fr;
    max-height: none;
  }

  .acl-picker-right {
    border-left: none;
    border-top: 1px solid var(--td-component-stroke);
  }
}
</style>

<style lang="less">
.acl-permission-drawer .t-drawer__content-wrapper {
  max-width: 92vw;
}
</style>

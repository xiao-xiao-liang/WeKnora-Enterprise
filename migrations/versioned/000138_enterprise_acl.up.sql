-- Migration 000138: Enterprise organization structure & fine-grained ACL

CREATE TABLE IF NOT EXISTS departments (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    parent_id VARCHAR(36) NULL,
    name VARCHAR(128) NOT NULL,
    sort_order INTEGER NOT NULL DEFAULT 0,
    external_id VARCHAR(128) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMPTZ NULL
);
CREATE INDEX IF NOT EXISTS idx_departments_tenant_parent ON departments (tenant_id, parent_id);
CREATE INDEX IF NOT EXISTS idx_departments_tenant_deleted ON departments (tenant_id, deleted_at);

CREATE TABLE IF NOT EXISTS user_departments (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    user_id VARCHAR(36) NOT NULL,
    department_id VARCHAR(36) NOT NULL,
    is_primary BOOLEAN NOT NULL DEFAULT FALSE,
    is_leader BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uniq_user_departments_tenant_user_dept
    ON user_departments (tenant_id, user_id, department_id);
CREATE INDEX IF NOT EXISTS idx_user_departments_tenant_dept ON user_departments (tenant_id, department_id);
CREATE INDEX IF NOT EXISTS idx_user_departments_tenant_user ON user_departments (tenant_id, user_id);

CREATE TABLE IF NOT EXISTS ranks (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    name VARCHAR(64) NOT NULL,
    level INTEGER NOT NULL DEFAULT 0,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMPTZ NULL
);
CREATE INDEX IF NOT EXISTS idx_ranks_tenant_level ON ranks (tenant_id, level);

CREATE TABLE IF NOT EXISTS identity_tags (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    name VARCHAR(64) NOT NULL,
    description VARCHAR(255) NOT NULL DEFAULT '',
    color VARCHAR(32) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMPTZ NULL
);
CREATE INDEX IF NOT EXISTS idx_identity_tags_tenant_deleted ON identity_tags (tenant_id, deleted_at);

CREATE TABLE IF NOT EXISTS user_identity_tags (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    user_id VARCHAR(36) NOT NULL,
    tag_id VARCHAR(36) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uniq_user_identity_tags_tenant_user_tag
    ON user_identity_tags (tenant_id, user_id, tag_id);
CREATE INDEX IF NOT EXISTS idx_user_identity_tags_tenant_tag ON user_identity_tags (tenant_id, tag_id);

CREATE TABLE IF NOT EXISTS user_groups (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    name VARCHAR(128) NOT NULL,
    description VARCHAR(255) NOT NULL DEFAULT '',
    created_by VARCHAR(36) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMPTZ NULL
);
CREATE INDEX IF NOT EXISTS idx_user_groups_tenant_deleted ON user_groups (tenant_id, deleted_at);

CREATE TABLE IF NOT EXISTS user_group_members (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    group_id VARCHAR(36) NOT NULL,
    user_id VARCHAR(36) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uniq_user_group_members_tenant_group_user
    ON user_group_members (tenant_id, group_id, user_id);
CREATE INDEX IF NOT EXISTS idx_user_group_members_tenant_user ON user_group_members (tenant_id, user_id);

CREATE TABLE IF NOT EXISTS resource_acl_rules (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    resource_type VARCHAR(20) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    folder_path VARCHAR(1024) NOT NULL DEFAULT '',
    knowledge_id VARCHAR(36) NOT NULL DEFAULT '',
    effect VARCHAR(10) NOT NULL,
    permission VARCHAR(16) NOT NULL DEFAULT 'view',
    conditions JSONB NOT NULL DEFAULT '{}'::jsonb,
    note VARCHAR(255) NOT NULL DEFAULT '',
    created_by VARCHAR(36) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_resource_acl_tenant_kb_type
    ON resource_acl_rules (tenant_id, knowledge_base_id, resource_type);
CREATE INDEX IF NOT EXISTS idx_resource_acl_knowledge
    ON resource_acl_rules (tenant_id, knowledge_id) WHERE knowledge_id <> '';

ALTER TABLE users ADD COLUMN IF NOT EXISTS rank_id VARCHAR(36) NULL;
ALTER TABLE knowledge_bases ADD COLUMN IF NOT EXISTS owner_department_id VARCHAR(36) NULL;
ALTER TABLE knowledge_bases ADD COLUMN IF NOT EXISTS acl_enabled BOOLEAN NOT NULL DEFAULT TRUE;

-- Smooth backfill: pre-existing KBs without ACL rules retain all-member download access
-- so existing workspaces are not locked out upon upgrade.
INSERT INTO resource_acl_rules (
    id, tenant_id, resource_type, knowledge_base_id, folder_path, knowledge_id,
    effect, permission, conditions, note, created_by
)
SELECT
    gen_random_uuid()::text,
    kb.tenant_id,
    'kb',
    kb.id,
    '',
    '',
    'allow',
    'download',
    '{"all_members": true}'::jsonb,
    'Migration backfill: preserve existing workspace visibility',
    COALESCE(kb.creator_id, '')
FROM knowledge_bases kb
WHERE kb.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM resource_acl_rules r
      WHERE r.tenant_id = kb.tenant_id
        AND r.knowledge_base_id = kb.id
        AND r.resource_type = 'kb'
  );

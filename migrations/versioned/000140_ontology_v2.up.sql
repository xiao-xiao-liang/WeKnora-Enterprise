-- Migration 000140: 智能问数 V2 治理增量迁移（语义外键与同构表族认证/拒绝标记）
-- 仅用于 PostgreSQL 标准版；SQLite Lite 模式不启用此能力。

ALTER TABLE ont_semantic_fks
    ADD COLUMN IF NOT EXISTS certified BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE ont_semantic_fks
    ADD COLUMN IF NOT EXISTS is_rejected BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE ont_term_families
    ADD COLUMN IF NOT EXISTS certified BOOLEAN NOT NULL DEFAULT FALSE;

CREATE INDEX IF NOT EXISTS idx_ont_semantic_fks_db_flags
    ON ont_semantic_fks (tenant_id, database_id, is_rejected, certified);

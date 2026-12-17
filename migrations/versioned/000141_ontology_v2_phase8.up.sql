-- Migration 000141: 智能问数 V2 Phase 8 增量迁移（模型分层、精排与 PII 敏感治理列）
-- 仅用于 PostgreSQL 标准版；SQLite Lite 模式不启用此能力。

ALTER TABLE ont_databases
    ADD COLUMN IF NOT EXISTS fast_chat_model_id VARCHAR(36) NOT NULL DEFAULT '';

ALTER TABLE ont_databases
    ADD COLUMN IF NOT EXISTS rerank_model_id VARCHAR(36) NOT NULL DEFAULT '';

ALTER TABLE ont_columns
    ADD COLUMN IF NOT EXISTS pii_type VARCHAR(32) NOT NULL DEFAULT '';

ALTER TABLE ont_columns
    ADD COLUMN IF NOT EXISTS pii_policy VARCHAR(16) NOT NULL DEFAULT '';

ALTER TABLE ont_columns
    ADD COLUMN IF NOT EXISTS pii_certified BOOLEAN NOT NULL DEFAULT FALSE;

CREATE INDEX IF NOT EXISTS idx_ont_columns_db_pii
    ON ont_columns (tenant_id, database_id, pii_policy)
    WHERE pii_type <> '' OR pii_policy <> '';

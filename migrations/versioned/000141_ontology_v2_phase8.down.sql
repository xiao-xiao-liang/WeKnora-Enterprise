-- 回滚 Migration 000141：移除 Phase 8 模型分层、精排与 PII 治理索引与列

DROP INDEX IF EXISTS idx_ont_columns_db_pii;

ALTER TABLE ont_columns
    DROP COLUMN IF EXISTS pii_certified;

ALTER TABLE ont_columns
    DROP COLUMN IF EXISTS pii_policy;

ALTER TABLE ont_columns
    DROP COLUMN IF EXISTS pii_type;

ALTER TABLE ont_databases
    DROP COLUMN IF EXISTS rerank_model_id;

ALTER TABLE ont_databases
    DROP COLUMN IF EXISTS fast_chat_model_id;

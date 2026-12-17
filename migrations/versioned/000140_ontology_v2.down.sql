-- 回滚 Migration 000140：移除 V2 治理扩展索引与列

DROP INDEX IF EXISTS idx_ont_semantic_fks_db_flags;

ALTER TABLE ont_term_families
    DROP COLUMN IF EXISTS certified;

ALTER TABLE ont_semantic_fks
    DROP COLUMN IF EXISTS is_rejected;

ALTER TABLE ont_semantic_fks
    DROP COLUMN IF EXISTS certified;

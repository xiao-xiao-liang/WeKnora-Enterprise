-- 回滚 Migration 000142：移除 Phase 9 历史 SQL 挖掘表、调度索引与调度字段

DROP INDEX IF EXISTS idx_ont_mining_candidates_tenant_db_status_type;
DROP INDEX IF EXISTS uq_ont_mining_candidates_db_type_fp;
DROP TABLE IF EXISTS ont_mining_candidates;

DROP INDEX IF EXISTS idx_ont_query_history_runs_tenant_status;
DROP INDEX IF EXISTS idx_ont_query_history_runs_db_created;
DROP TABLE IF EXISTS ont_query_history_runs;

ALTER TABLE ont_databases
    DROP CONSTRAINT IF EXISTS uq_ont_databases_tenant_id;

DROP INDEX IF EXISTS idx_ont_databases_sync_enabled;

ALTER TABLE ont_databases
    DROP COLUMN IF EXISTS last_schedule_error;

ALTER TABLE ont_databases
    DROP COLUMN IF EXISTS last_scheduled_compile_at;

ALTER TABLE ont_databases
    DROP COLUMN IF EXISTS next_sync_at;

ALTER TABLE ont_databases
    DROP COLUMN IF EXISTS sync_timezone;

ALTER TABLE ont_databases
    DROP COLUMN IF EXISTS sync_cron;

ALTER TABLE ont_databases
    DROP COLUMN IF EXISTS sync_enabled;

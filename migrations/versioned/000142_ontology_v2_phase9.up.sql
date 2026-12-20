-- Migration 000142: 智能问数 V2 Phase 9 增量迁移（定时增量编译调度字段与历史 SQL 挖掘表）
-- 仅用于 PostgreSQL 标准版；SQLite Lite 模式不启用此能力。

ALTER TABLE ont_databases
    ADD COLUMN IF NOT EXISTS sync_enabled BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE ont_databases
    ADD COLUMN IF NOT EXISTS sync_cron VARCHAR(128) NOT NULL DEFAULT '';

ALTER TABLE ont_databases
    ADD COLUMN IF NOT EXISTS sync_timezone VARCHAR(64) NOT NULL DEFAULT 'UTC';

ALTER TABLE ont_databases
    ADD COLUMN IF NOT EXISTS next_sync_at TIMESTAMPTZ;

ALTER TABLE ont_databases
    ADD COLUMN IF NOT EXISTS last_scheduled_compile_at TIMESTAMPTZ;

ALTER TABLE ont_databases
    ADD COLUMN IF NOT EXISTS last_schedule_error TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_ont_databases_sync_enabled
    ON ont_databases (sync_enabled)
    WHERE sync_enabled = TRUE;

-- 为子表复合外键提供 (tenant_id, id) 引用目标，强制租户与数据源归属一致。
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conname = 'uq_ont_databases_tenant_id'
          AND conrelid = 'ont_databases'::regclass
    ) THEN
        ALTER TABLE ont_databases
            ADD CONSTRAINT uq_ont_databases_tenant_id UNIQUE (tenant_id, id);
    END IF;
END $$;

-- 历史 SQL 挖掘任务执行记录
CREATE TABLE IF NOT EXISTS ont_query_history_runs (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    database_id VARCHAR(36) NOT NULL,
    source_type VARCHAR(32) NOT NULL DEFAULT 'upload',
    status VARCHAR(32) NOT NULL DEFAULT 'pending',
    total_queries INTEGER NOT NULL DEFAULT 0,
    parsed_queries INTEGER NOT NULL DEFAULT 0,
    fk_candidates INTEGER NOT NULL DEFAULT 0,
    metric_candidates INTEGER NOT NULL DEFAULT 0,
    error_message TEXT NOT NULL DEFAULT '',
    stats JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_by VARCHAR(36) NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_ont_query_history_runs_tenant_db
        FOREIGN KEY (tenant_id, database_id) REFERENCES ont_databases (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT uq_ont_query_history_runs_tenant_db_id
        UNIQUE (tenant_id, database_id, id)
);
CREATE INDEX IF NOT EXISTS idx_ont_query_history_runs_db_created
    ON ont_query_history_runs (database_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ont_query_history_runs_tenant_status
    ON ont_query_history_runs (tenant_id, status);

-- 历史 SQL 挖掘候选语义外键与候选指标
CREATE TABLE IF NOT EXISTS ont_mining_candidates (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    database_id VARCHAR(36) NOT NULL,
    run_id VARCHAR(36) NOT NULL,
    candidate_type VARCHAR(32) NOT NULL,
    fingerprint VARCHAR(64) NOT NULL,
    status VARCHAR(32) NOT NULL DEFAULT 'pending',
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    frequency INTEGER NOT NULL DEFAULT 1,
    sample_sql_redacted TEXT NOT NULL DEFAULT '',
    reviewed_by VARCHAR(36) NOT NULL DEFAULT '',
    reviewed_at TIMESTAMPTZ,
    reject_reason TEXT NOT NULL DEFAULT '',
    accepted_object_id VARCHAR(36) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_ont_mining_candidates_tenant_db
        FOREIGN KEY (tenant_id, database_id) REFERENCES ont_databases (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_ont_mining_candidates_tenant_db_run
        FOREIGN KEY (tenant_id, database_id, run_id) REFERENCES ont_query_history_runs (tenant_id, database_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_ont_mining_candidates_db_type_fp
    ON ont_mining_candidates (database_id, candidate_type, fingerprint);
CREATE INDEX IF NOT EXISTS idx_ont_mining_candidates_tenant_db_status_type
    ON ont_mining_candidates (tenant_id, database_id, status, candidate_type);

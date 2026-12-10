-- Migration 000139: 智能问数（语义本体与数据库目录核心表）
-- 仅用于 PostgreSQL 标准版；SQLite Lite 模式不启用此能力。

CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- 1. 外部业务数据库连接配置
CREATE TABLE IF NOT EXISTS ont_databases (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    name VARCHAR(255) NOT NULL,
    dialect VARCHAR(32) NOT NULL,
    connection_ciphertext TEXT NOT NULL,
    host VARCHAR(255) NOT NULL DEFAULT '',
    port INTEGER NOT NULL DEFAULT 0,
    database_name VARCHAR(255) NOT NULL DEFAULT '',
    username VARCHAR(255) NOT NULL DEFAULT '',
    ssl_mode VARCHAR(64) NOT NULL DEFAULT '',
    schema_whitelist JSONB NOT NULL DEFAULT '[]'::jsonb,
    chat_model_id VARCHAR(36) NOT NULL DEFAULT '',
    embedding_model_id VARCHAR(36) NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    compile_status VARCHAR(32) NOT NULL DEFAULT 'idle',
    last_compiled_at TIMESTAMPTZ,
    created_by VARCHAR(36) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_ont_databases_tenant_name
    ON ont_databases (tenant_id, name);
CREATE INDEX IF NOT EXISTS idx_ont_databases_tenant_id
    ON ont_databases (tenant_id);

-- 2. 物理 Schema 目录
CREATE TABLE IF NOT EXISTS ont_schemas (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    database_id VARCHAR(36) NOT NULL REFERENCES ont_databases(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_ont_schemas_database_name
    ON ont_schemas (database_id, name);
CREATE INDEX IF NOT EXISTS idx_ont_schemas_tenant_db
    ON ont_schemas (tenant_id, database_id);

-- 3. 物理表目录
CREATE TABLE IF NOT EXISTS ont_tables (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    database_id VARCHAR(36) NOT NULL REFERENCES ont_databases(id) ON DELETE CASCADE,
    schema_id VARCHAR(36) NOT NULL REFERENCES ont_schemas(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    table_type VARCHAR(64) NOT NULL DEFAULT 'BASE TABLE',
    pk JSONB NOT NULL DEFAULT '[]'::jsonb,
    is_junction_table BOOLEAN NOT NULL DEFAULT FALSE,
    row_count_est BIGINT NOT NULL DEFAULT 0,
    description TEXT NOT NULL DEFAULT '',
    description_certified BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_ont_tables_schema_name
    ON ont_tables (schema_id, name);
CREATE INDEX IF NOT EXISTS idx_ont_tables_tenant_db
    ON ont_tables (tenant_id, database_id);
CREATE INDEX IF NOT EXISTS idx_ont_tables_name_trgm
    ON ont_tables USING gin (name gin_trgm_ops);

-- 4. 物理列目录与数据画像
CREATE TABLE IF NOT EXISTS ont_columns (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    database_id VARCHAR(36) NOT NULL REFERENCES ont_databases(id) ON DELETE CASCADE,
    table_id VARCHAR(36) NOT NULL REFERENCES ont_tables(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    data_type VARCHAR(128) NOT NULL DEFAULT '',
    is_nullable BOOLEAN,
    ordinal_position INTEGER NOT NULL DEFAULT 0,
    sample_values JSONB,
    distinct_values JSONB,
    format VARCHAR(64) NOT NULL DEFAULT '',
    is_unique BOOLEAN,
    distinct_ratio DOUBLE PRECISION,
    is_not_useful BOOLEAN NOT NULL DEFAULT FALSE,
    description TEXT NOT NULL DEFAULT '',
    description_certified BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_ont_columns_table_name
    ON ont_columns (table_id, name);
CREATE INDEX IF NOT EXISTS idx_ont_columns_tenant_db
    ON ont_columns (tenant_id, database_id);
CREATE INDEX IF NOT EXISTS idx_ont_columns_table_id
    ON ont_columns (table_id);
CREATE INDEX IF NOT EXISTS idx_ont_columns_name_trgm
    ON ont_columns USING gin (name gin_trgm_ops);

-- 5. 物理声明外键
CREATE TABLE IF NOT EXISTS ont_foreign_keys (
    tenant_id BIGINT NOT NULL,
    database_id VARCHAR(36) NOT NULL REFERENCES ont_databases(id) ON DELETE CASCADE,
    source_column_id VARCHAR(36) NOT NULL REFERENCES ont_columns(id) ON DELETE CASCADE,
    target_column_id VARCHAR(36) NOT NULL REFERENCES ont_columns(id) ON DELETE CASCADE,
    last_seen TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (source_column_id, target_column_id)
);
CREATE INDEX IF NOT EXISTS idx_ont_foreign_keys_tenant_db
    ON ont_foreign_keys (tenant_id, database_id);
CREATE INDEX IF NOT EXISTS idx_ont_foreign_keys_target
    ON ont_foreign_keys (target_column_id);

-- 6. 业务概念术语
CREATE TABLE IF NOT EXISTS ont_terms (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    database_id VARCHAR(36) NOT NULL REFERENCES ont_databases(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    display_name VARCHAR(255) NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    synonyms JSONB NOT NULL DEFAULT '[]'::jsonb,
    generation_status VARCHAR(32) NOT NULL DEFAULT 'generated',
    certified BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_ont_terms_db_name
    ON ont_terms (database_id, name);
CREATE INDEX IF NOT EXISTS idx_ont_terms_tenant_db
    ON ont_terms (tenant_id, database_id);
CREATE INDEX IF NOT EXISTS idx_ont_terms_name_trgm
    ON ont_terms USING gin (name gin_trgm_ops);

-- 7. 物理表与业务术语关联
CREATE TABLE IF NOT EXISTS ont_table_terms (
    tenant_id BIGINT NOT NULL,
    table_id VARCHAR(36) NOT NULL REFERENCES ont_tables(id) ON DELETE CASCADE,
    term_id VARCHAR(36) NOT NULL REFERENCES ont_terms(id) ON DELETE CASCADE,
    PRIMARY KEY (table_id, term_id)
);
CREATE INDEX IF NOT EXISTS idx_ont_table_terms_term_id
    ON ont_table_terms (term_id);

-- 8. 同构表族（分表/历史副本归族）
CREATE TABLE IF NOT EXISTS ont_term_families (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    database_id VARCHAR(36) NOT NULL REFERENCES ont_databases(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    pattern VARCHAR(255) NOT NULL DEFAULT '',
    term_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_ont_term_families_db_name
    ON ont_term_families (database_id, name);
CREATE INDEX IF NOT EXISTS idx_ont_term_families_tenant_db
    ON ont_term_families (tenant_id, database_id);

-- 9. 业务列属性（术语到物理列映射）
CREATE TABLE IF NOT EXISTS ont_column_attributes (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    database_id VARCHAR(36) NOT NULL REFERENCES ont_databases(id) ON DELETE CASCADE,
    term_id VARCHAR(36) NOT NULL REFERENCES ont_terms(id) ON DELETE CASCADE,
    column_id VARCHAR(36) NOT NULL REFERENCES ont_columns(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    certified BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_ont_column_attributes_term_col
    ON ont_column_attributes (term_id, column_id);
CREATE INDEX IF NOT EXISTS idx_ont_column_attributes_tenant_db
    ON ont_column_attributes (tenant_id, database_id);
CREATE INDEX IF NOT EXISTS idx_ont_column_attributes_column_id
    ON ont_column_attributes (column_id);

-- 10. 语义外键（声明外键 + 实数验证后的推断外键）
CREATE TABLE IF NOT EXISTS ont_semantic_fks (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    database_id VARCHAR(36) NOT NULL REFERENCES ont_databases(id) ON DELETE CASCADE,
    source_column_id VARCHAR(36) NOT NULL REFERENCES ont_columns(id) ON DELETE CASCADE,
    target_column_id VARCHAR(36) NOT NULL REFERENCES ont_columns(id) ON DELETE CASCADE,
    source_type VARCHAR(32) NOT NULL DEFAULT 'declared',
    is_data_backed BOOLEAN NOT NULL DEFAULT FALSE,
    is_default_join BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_ont_semantic_fks_src_tgt
    ON ont_semantic_fks (source_column_id, target_column_id);
CREATE INDEX IF NOT EXISTS idx_ont_semantic_fks_tenant_db
    ON ont_semantic_fks (tenant_id, database_id);
CREATE INDEX IF NOT EXISTS idx_ont_semantic_fks_target
    ON ont_semantic_fks (target_column_id);

-- 11. 可复用指标/计算口径 SQL 属性
CREATE TABLE IF NOT EXISTS ont_sql_attributes (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    database_id VARCHAR(36) NOT NULL REFERENCES ont_databases(id) ON DELETE CASCADE,
    term_id VARCHAR(36) NOT NULL REFERENCES ont_terms(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    sql_expression TEXT NOT NULL,
    certified BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_ont_sql_attributes_term_name
    ON ont_sql_attributes (term_id, name);
CREATE INDEX IF NOT EXISTS idx_ont_sql_attributes_tenant_db
    ON ont_sql_attributes (tenant_id, database_id);

-- 12. 离线编译任务执行记录
CREATE TABLE IF NOT EXISTS ont_compilation_runs (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    database_id VARCHAR(36) NOT NULL REFERENCES ont_databases(id) ON DELETE CASCADE,
    mode VARCHAR(32) NOT NULL DEFAULT 'incremental',
    status VARCHAR(32) NOT NULL DEFAULT 'pending',
    stage VARCHAR(32) NOT NULL DEFAULT '',
    progress INTEGER NOT NULL DEFAULT 0,
    error_message TEXT NOT NULL DEFAULT '',
    stats JSONB NOT NULL DEFAULT '{}'::jsonb,
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ont_compilation_runs_db_created
    ON ont_compilation_runs (database_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ont_compilation_runs_tenant_status
    ON ont_compilation_runs (tenant_id, status);

-- 13. 语义本体与物理目录向量索引（按维度动态创建 HNSW 局部表达式索引）
CREATE TABLE IF NOT EXISTS ont_embeddings (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    database_id VARCHAR(36) NOT NULL REFERENCES ont_databases(id) ON DELETE CASCADE,
    object_type VARCHAR(32) NOT NULL,
    object_id VARCHAR(36) NOT NULL,
    content TEXT NOT NULL,
    dimension INTEGER NOT NULL,
    embedding halfvec,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_ont_embeddings_db_obj
    ON ont_embeddings (database_id, object_type, object_id);
CREATE INDEX IF NOT EXISTS idx_ont_embeddings_tenant_db_type
    ON ont_embeddings (tenant_id, database_id, object_type);

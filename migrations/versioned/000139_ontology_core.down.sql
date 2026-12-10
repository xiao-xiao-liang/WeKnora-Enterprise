-- 回滚 Migration 000139：按依赖逆序删除 ont_* 表（保留公共扩展 vector 与 pg_trgm）

DROP TABLE IF EXISTS ont_embeddings;
DROP TABLE IF EXISTS ont_compilation_runs;
DROP TABLE IF EXISTS ont_sql_attributes;
DROP TABLE IF EXISTS ont_semantic_fks;
DROP TABLE IF EXISTS ont_column_attributes;
DROP TABLE IF EXISTS ont_term_families;
DROP TABLE IF EXISTS ont_table_terms;
DROP TABLE IF EXISTS ont_terms;
DROP TABLE IF EXISTS ont_foreign_keys;
DROP TABLE IF EXISTS ont_columns;
DROP TABLE IF EXISTS ont_tables;
DROP TABLE IF EXISTS ont_schemas;
DROP TABLE IF EXISTS ont_databases;

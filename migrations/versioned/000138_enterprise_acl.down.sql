ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS acl_enabled;
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS owner_department_id;
ALTER TABLE users DROP COLUMN IF EXISTS rank_id;

DROP TABLE IF EXISTS resource_acl_rules;
DROP TABLE IF EXISTS user_group_members;
DROP TABLE IF EXISTS user_groups;
DROP TABLE IF EXISTS user_identity_tags;
DROP TABLE IF EXISTS identity_tags;
DROP TABLE IF EXISTS ranks;
DROP TABLE IF EXISTS user_departments;
DROP TABLE IF EXISTS departments;

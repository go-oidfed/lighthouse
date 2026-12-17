-- Migration: Add privilege_group column to admin audit log entries
-- Purpose: Enable level-capped audit-log reads. Each admin_events row records
-- the privilege gate group of the resource it mutated ("users", "tokens",
-- "subordinates", …), resolved at capture time from the request path; the
-- read endpoint filters the log to the groups the viewer holds. Ungated
-- entries (e.g. /login, /logout) store "" and pathless background events
-- store "subordinates".
--
-- Column:
--   privilege_group   VARCHAR(64) NULL
--     Gate group captured when the entry was written. NULL/empty (pre-existing
--     rows) are readable only by full admins; no backfill is attempted.
--
-- Database-specific instructions:
-- =================================

-- For MariaDB/MySQL:
-- -------------------
ALTER TABLE admin_events ADD COLUMN privilege_group VARCHAR(64);
CREATE INDEX idx_audit_privilege_group ON admin_events (privilege_group);

-- For PostgreSQL:
-- ---------------
-- ALTER TABLE admin_events ADD COLUMN privilege_group VARCHAR(64);
-- CREATE INDEX idx_audit_privilege_group ON admin_events (privilege_group);

-- For SQLite:
-- -----------
-- No migration needed - GORM AutoMigrate will add the column (model.AdminEvent
-- is in storage/storage.go models).

-- After running this migration:
-- =============================
-- 1. Restart your application (GORM AutoMigrate will reconcile the schema).
-- 2. New entries carry their privilege group automatically; existing rows stay
--    visible to full admins only.

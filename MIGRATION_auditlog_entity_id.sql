-- Migration: Add entity_id column to admin audit log entries
-- Purpose: Record the federation entity an audit entry is about, so the v2
-- audit log can filter by entity (`GET /api/admin/v2/auditlog?entity_id=…`).
-- Request-driven entries derive entity_id from their data_before/data_after
-- snapshots (after preferred); system events set it explicitly; entries with
-- no snapshots or no entity_id field store "" (omitted from the JSON API).
--
-- Column:
--   entity_id   VARCHAR(255) NULL
--     Entity the entry is about. NULL/empty for pre-existing rows until the
--     application's boot backfill fills them from the stored snapshots.
--
-- Database-specific instructions:
-- =================================

-- For MariaDB/MySQL:
-- -------------------
ALTER TABLE admin_events ADD COLUMN entity_id VARCHAR(255);
CREATE INDEX idx_admin_events_entity_id ON admin_events (entity_id);

-- For PostgreSQL:
-- ---------------
-- ALTER TABLE admin_events ADD COLUMN entity_id VARCHAR(255);
-- CREATE INDEX idx_admin_events_entity_id ON admin_events (entity_id);

-- For SQLite:
-- -----------
-- No migration needed - GORM AutoMigrate will add the column and index
-- (model.AdminEvent is in storage/storage.go models), and the boot backfill
-- fills existing rows from their snapshots.

-- After running this migration:
-- =============================
-- 1. Restart your application (GORM AutoMigrate will reconcile the schema and
--    the boot backfill will populate entity_id from existing snapshots).
-- 2. New entries carry their entity id automatically; rows whose snapshots
--    have no entity_id field stay empty.

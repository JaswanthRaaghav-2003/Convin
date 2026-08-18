-- The webhook provider delivers at least once and may redeliver an event
-- that already returned a 200. Idempotent ingestion relies on the database
-- rejecting a second row for the same event_id, so the application can use
-- INSERT ... ON CONFLICT (event_id) DO NOTHING as an atomic "is this new?"
-- check instead of a separate SELECT-then-INSERT (which races under
-- concurrent redelivery: two requests can both see "not present" and both
-- insert, double-counting account_stats).
--
-- events.event_id had a plain (non-unique) index only, so nothing enforced
-- this. Replace it with a unique index.
DROP INDEX IF EXISTS idx_events_event_id;
CREATE UNIQUE INDEX IF NOT EXISTS uq_events_event_id ON events (event_id);

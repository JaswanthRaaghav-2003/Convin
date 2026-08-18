# Solution

## 1. Summary

Briefly describe the problems identified in the existing webhook ingestion service and the changes made to address them.

The main areas addressed were:

- Webhook idempotency and duplicate event handling
- Concurrent access to account statistics
- Background recording processing
- Graceful application shutdown
- Testing and validation

---

## 2. Issues Identified

### 2.1 Duplicate Webhook Processing

The webhook ingestion flow could process the same event more than once.

Webhook providers may retry or deliver the same event multiple times. Processing the same `event_id` multiple times could result in:

- Duplicate event records
- Incorrect call counts
- Incorrect total duration
- Repeated downstream processing

### 2.2 Concurrent Access to Statistics

The application maintains in-memory account statistics.

Multiple webhook requests can update the statistics concurrently. Direct concurrent access to a Go map can result in unsafe behavior and runtime failures.

The statistics cache therefore needs synchronization for concurrent reads and writes.

### 2.3 Background Recording Processing

Recording processing is performed asynchronously after webhook ingestion.

The background operation needs an appropriate context and lifecycle management so that it is not unexpectedly cancelled when the HTTP request finishes.

### 2.4 Graceful Shutdown

The application needs to wait for active background operations before exiting.

Without proper shutdown handling, in-flight recording processing could be terminated when the application stops.

---

## 3. Changes Made

### 3.1 Webhook Deduplication

Added database-level uniqueness for `events.event_id`.

The migration creates a unique index:

```sql
CREATE UNIQUE INDEX IF NOT EXISTS uq_events_event_id
ON events (event_id);


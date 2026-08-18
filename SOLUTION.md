# Solution

## 1. Summary

The webhook ingestion service was reviewed and updated to address reliability, concurrency, and lifecycle-management issues.

The main areas addressed were:

- Webhook idempotency and duplicate event handling
- Concurrent access to account statistics
- Transactional database processing
- Background recording processing
- Graceful application shutdown
- Testing and validation

The implementation was validated using Go tests, Docker Compose, API testing through Postman, and duplicate webhook testing.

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
```

This constraint is what makes deduplication reliable under concurrency, not just under a single sequential request.

### 3.2 Transactional Database Processing

Event persistence, the call record upsert, and the account statistics update are performed as a single database transaction, driven by an atomic insert:

```sql
INSERT INTO events (event_id, call_id, account_id, payload)
VALUES ($1, $2, $3, $4)
ON CONFLICT (event_id) DO NOTHING;
```

If the insert affects zero rows, the event has already been processed — the transaction is rolled back and no further writes happen. If the insert succeeds, the call upsert and statistics increment run in the same transaction and are committed together.

If any operation fails, the transaction is rolled back.

This prevents partial updates where one part of the webhook processing succeeds while another part fails.

### 3.3 Concurrent Statistics Access

The application maintains account statistics in memory.

Because multiple HTTP requests can be processed concurrently, the shared statistics map needs synchronization.

The statistics access is protected using locking so that concurrent reads and writes do not result in unsafe map access.

The general flow is:

```
Request
   |
   v
Acquire Lock
   |
   v
Read / Update Statistics
   |
   v
Release Lock
```

This provides safe concurrent access to the shared statistics.

### 3.4 Background Recording Processing

Recording processing is performed asynchronously after the main webhook processing.

The background operation uses its own context with a timeout.

This allows the recording operation to have a controlled lifecycle rather than depending directly on the HTTP request context after the response has been returned.

The processing flow is:

```
Webhook Request
      |
      v
Validate Request
      |
      v
Process Database Transaction
      |
      v
Return HTTP Response
      |
      v
Background Recording Processing
```

This keeps the webhook response independent from longer-running recording processing.

### 3.5 Graceful Shutdown

Background recording operations are tracked using `sync.WaitGroup`.

When background work starts, the wait group counter is incremented.

When the work completes, the counter is decremented.

During shutdown, the application waits for active background operations before closing resources and exiting.

The shutdown flow is:

```
Shutdown Signal
      |
      v
Stop HTTP Server
      |
      v
Wait for Background Operations
      |
      v
Close Database
      |
      v
Close Redis
      |
      v
Exit
```

This prevents active background operations from being terminated unexpectedly during application shutdown.

---

## 4. Design Decisions

### 4.1 Database-Level Idempotency

A database-level unique constraint was used for `event_id` instead of relying only on an application-level existence check.

A simple check-then-insert approach can still fail when two identical requests arrive concurrently:

```
Request A                 Request B
    |                         |
    v                         v
Check event               Check event
    |                         |
    v                         v
Not found                 Not found
    |                         |
    v                         v
Insert                    Insert
```

The unique database constraint provides a reliable guarantee that only one event record can exist for a particular `event_id`, regardless of how many identical requests race each other.

### 4.2 Database Transactions

Event persistence, call updates, and statistics updates represent a single logical operation.

Using a transaction ensures that these operations are committed together.

If any operation fails, the transaction is rolled back.

### 4.3 Statistics Synchronization

The statistics map is shared between concurrent HTTP requests.

Synchronization was added to prevent unsafe concurrent access and maintain consistent statistics.

### 4.4 Background Processing

Recording processing is performed asynchronously so that the webhook endpoint can return without waiting for the complete background operation.

A separate context with a timeout provides a controlled lifetime for the background work.

### 4.5 Graceful Shutdown

The application tracks background operations so that shutdown can wait for active work before closing resources.

This provides a cleaner application lifecycle and reduces the possibility of losing in-flight background operations.

---

## 5. API Endpoints

The application exposes the following endpoints.

### 5.1 Health Check

`GET /healthz`

Full URL:

```
http://localhost:8080/healthz
```

Expected response:

```
ok
```

### 5.2 Webhook Ingestion

`POST /webhooks/calls`

Full URL:

```
http://localhost:8080/webhooks/calls
```

Example request:

```json
{
  "event_id": "evt_postman_001",
  "call_id": "call_postman_001",
  "account_id": "acc_postman_001",
  "status": "completed",
  "duration_sec": 143,
  "recording_url": "https://recordings.example.com/call_postman_001.wav",
  "occurred_at": "2026-08-19T10:00:00Z"
}
```

Expected response:

```json
{
  "status": "accepted"
}
```

### 5.3 Account Statistics

`GET /accounts/{account_id}/stats`

Example:

```
http://localhost:8080/accounts/acc_postman_001/stats
```

Example response:

```json
{
  "account_id": "acc_postman_001",
  "call_count": 1,
  "total_duration_sec": 143
}
```

---

## 6. Postman Testing

The implemented API was manually tested using Postman.

The following scenarios were tested:

- GET health check
- POST webhook ingestion
- GET account statistics
- POST duplicate webhook
- GET account statistics after duplicate webhook

The application was running locally on:

```
http://localhost:8080
```

### 6.1 GET - Health Check

**Request**

Method: `GET`

URL:

```
http://localhost:8080/healthz
```

No request body is required.

**Expected Response**

```
ok
```

**Result**

The health-check endpoint returned `ok`, confirming that the application was running and accepting HTTP requests.

**Screenshot**

![Health check response](docs/screenshots/01-healthz.png)

### 6.2 POST - Webhook Ingestion

**Request**

Method: `POST`

URL:

```
http://localhost:8080/webhooks/calls
```

Header:

```
Content-Type: application/json
```

Request Body:

```json
{
  "event_id": "evt_postman_001",
  "call_id": "call_postman_001",
  "account_id": "acc_postman_001",
  "status": "completed",
  "duration_sec": 143,
  "recording_url": "https://recordings.example.com/call_postman_001.wav",
  "occurred_at": "2026-08-19T10:00:00Z"
}
```

**Expected Response**

```json
{
  "status": "accepted"
}
```

**Result**

The webhook request was successfully accepted.

The event was processed and the corresponding call and account statistics were updated.

**Screenshot**

![Webhook ingestion request](docs/screenshots/02-webhook-post.png)

### 6.3 GET - Account Statistics

After submitting the webhook, the account statistics were retrieved to verify the result of the webhook processing.

**Request**

Method: `GET`

URL:

```
http://localhost:8080/accounts/acc_postman_001/stats
```

**Expected Response**

```json
{
  "account_id": "acc_postman_001",
  "call_count": 1,
  "total_duration_sec": 143
}
```

**Result**

The response confirmed that:

- One call was recorded.
- The total duration was 143 seconds.
- The account statistics were updated correctly.

**Screenshot**

![Account statistics after first delivery](docs/screenshots/03-stats.png)

### 6.4 POST - Duplicate Webhook

The idempotency behavior was tested by submitting the same webhook again using the same `event_id`.

**Request**

Method: `POST`

URL:

```
http://localhost:8080/webhooks/calls
```

Request Body:

The exact same request body was submitted:

```json
{
  "event_id": "evt_postman_001",
  "call_id": "call_postman_001",
  "account_id": "acc_postman_001",
  "status": "completed",
  "duration_sec": 143,
  "recording_url": "https://recordings.example.com/call_postman_001.wav",
  "occurred_at": "2026-08-19T10:00:00Z"
}
```

The important value is:

```
event_id = evt_postman_001
```

The `event_id` was intentionally kept the same to simulate a duplicate webhook delivery.

**Expected Response**

```json
{
  "status": "accepted"
}
```

The HTTP request can still return the normal accepted response because the duplicate is handled internally by the ingestion logic.

**Screenshot**

![Duplicate webhook request](docs/screenshots/04-webhook-duplicate.png)

### 6.5 GET - Verify Duplicate Was Not Counted

After submitting the duplicate webhook, the account statistics were requested again.

**Request**

Method: `GET`

URL:

```
http://localhost:8080/accounts/acc_postman_001/stats
```

**Expected Response**

```json
{
  "account_id": "acc_postman_001",
  "call_count": 1,
  "total_duration_sec": 143
}
```

The values should remain unchanged.

They should **not** become:

```json
{
  "account_id": "acc_postman_001",
  "call_count": 2,
  "total_duration_sec": 286
}
```

**Result**

The account statistics remained unchanged after submitting the same event again.

This verifies that duplicate webhook deliveries are handled idempotently.

**Screenshot**

![Account statistics unchanged after duplicate](docs/screenshots/05-stats-after-duplicate.png)

---

## 7. Automated Test Coverage

In addition to manual Postman verification, regression tests were added to `go test ./...` covering the same behavior programmatically:

| Test | What it proves |
|---|---|
| `TestIngestEventIsIdempotent` | Sequential redelivery of the same `event_id` results in exactly one event, one call, and one stats increment. |
| `TestIngestEventConcurrentDuplicatesOnlyCountOnce` | 20 concurrent goroutines delivering the same `event_id` still produce exactly one inserted event and `call_count == 1`. |
| `TestConcurrentDuplicateDeliveryDoesNotDoubleCountStats` | Same guarantee exercised over real concurrent HTTP requests rather than direct store calls. |
| `TestRecordingIsMarkedProcessedAfterRequestCompletes` | `recording_processed` becomes `true` even after the originating HTTP request has already returned. |
| `TestCacheRecordConcurrentAccessIsSafe` | Concurrent statistics updates do not race (only meaningful under `go test -race`). |

Run with:

```bash
go test ./...
go test -race ./...
```

---

## 8. Scaling Considerations (10,000 webhooks/second)

- A single Postgres primary doing one transaction per webhook is the first bottleneck. Account statistics updates could be batched (aggregated deltas applied via `ON CONFLICT ... DO UPDATE`) rather than one row-level update per event.
- Redis (already connected but currently unused) could sit in front as a fast, best-effort duplicate-delivery check to skip the DB round trip for the common case, while the Postgres unique constraint remains the actual correctness guarantee.
- Recording processing could move off in-process goroutines and onto a durable queue (a job table or message broker), so it survives a process restart instead of relying on graceful-shutdown draining, and scales independently of the HTTP path.
- Connection pool sizing and backpressure (shedding load with `503`s instead of queuing unboundedly) would be needed in front of Postgres.

---

## 9. Out of Scope

Per the assignment brief, the following were intentionally not implemented:

- Authentication / webhook signature verification
- Rate limiting
- Dashboards
- Micro-optimization

Signature verification in particular would be a priority before this handled real production traffic.

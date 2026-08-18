# SOLUTION.md

## What was broken, and why

**1. Duplicate call records / stats drift.** `Ingest` checked `EventExists` then
called `InsertEvent` as two separate statements, and `events.event_id` only had
a non-unique index. Two concurrent redeliveries of the same `event_id` (which
the provider explicitly does) could both see "not present," both insert, and
both call `IncrementAccountStats` — a classic check-then-act race, invisible
to a single-threaded test.

**2. Recordings never marked processed, nothing in the logs.** `processRecording`
ran in a `go func()` but was handed the *request's* `context.Context`. `net/http`
cancels that context the moment the handler returns — which happens almost
immediately after the goroutine is launched, well before the (simulated) 50ms
of work finishes. `MarkRecordingProcessed` then failed with `context canceled`,
and the error was thrown away by `// TODO: handle`. This reproduces every time,
not intermittently.

**3. In-flight work disappears on deploy.** Even fixing #2 with a background
context, nothing tracked those detached goroutines. `srv.Shutdown()` only waits
for HTTP handlers to return, not for goroutines they spawned, so `main()` fell
through and the process exited underneath any recording still in flight.

**4. Unprotected concurrent map writes.** `stats.Cache.Record` mutated the
shared map without taking `c.mu`, while `Get` took a read lock. Concurrent
webhook requests hitting the same or different accounts raced on the map —
`go test -race` turns this into a fatal `concurrent map writes` crash; without
`-race` it's silent corruption/lost updates, another route to stats drift.

## Deduplication strategy

**Chosen: a unique index on `events.event_id`, enforced via a single
Postgres transaction that does `INSERT ... ON CONFLICT (event_id) DO NOTHING`
and, only if that insert actually landed, the `calls` upsert and
`account_stats` increment — all in one transaction (`Store.IngestEvent`).**

- **Vs. Redis dedup (e.g. `SETNX event_id`):** Redis would be faster, but it's
  a second system that has to stay consistent with Postgres by hand. A crash
  between "mark seen in Redis" and "write to Postgres" either black-holes an
  event or lets a redelivery through uncounted, and Redis restarting without
  persistence configured would forget every dedup key and let already-processed
  events double count. Postgres is already the source of truth for the data
  being deduplicated, so tying the check to the same write that has to be
  correct anyway removes an entire class of cross-system inconsistency.
- **Vs. the original check-then-insert on Postgres:** correct sequentially,
  not concurrently — exactly the bug this fixes.
- The unique index is what actually gives the guarantee under concurrency:
  Postgres serialises two transactions racing to insert the same key, so
  exactly one commits and the other's `ON CONFLICT DO NOTHING` affects zero
  rows — verified in `TestIngestEventConcurrentDuplicatesOnlyCountOnce`.
- Wrapping the call-record upsert and stats increment in the *same*
  transaction as the dedup check also closes the "insert succeeds, stats
  update fails" partial-failure window the brief calls out: it's all-or-nothing.

## At 10,000 webhooks/second

- A single Postgres primary doing a transaction per webhook (three writes plus
  a unique-index conflict check) is the first thing to fall over. I'd shard
  `account_stats` updates into a queue and batch them (e.g. `INSERT ... ON
  CONFLICT ... DO UPDATE` with aggregated deltas) instead of one row-level
  update per event, and consider partitioning `events`/`calls` by account or
  time.
- I'd put the now-unused Redis in front as a fast, best-effort "have I
  probably seen this?" cache (`SET event_id NX EX <ttl>`) purely to skip the
  DB round trip for the common case of an obvious redelivery, while keeping
  the Postgres unique constraint as the actual correctness guarantee — Redis
  never becomes load-bearing for correctness, only for shedding load.
- I'd move `processRecording` off in-process goroutines and onto a real queue
  (e.g. a Postgres-backed job table or a message broker) so recording work
  survives a process restart instead of relying on graceful-shutdown draining,
  and so it can be scaled and retried independently of the HTTP path.
- I'd add connection pool sizing/backpressure (the pool is currently a flat
  `DB_MAX_CONNS`) and shed load with 503s rather than queuing unboundedly in
  front of Postgres.

## What I'd do next if I had more time

Out of scope per the brief (auth, signature verification, rate limiting), but
worth flagging: nothing verifies these webhooks actually come from the
provider. I'd want signature verification before this sees real traffic.

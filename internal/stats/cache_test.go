package stats_test

import (
	"sync"
	"testing"

	"github.com/convin/webhook-ingest/internal/stats"
)

func TestCacheRecordAccumulates(t *testing.T) {
	c := stats.NewCache()

	c.Record("acc_1", 30)
	c.Record("acc_1", 12)
	c.Record("acc_2", 5)

	got := c.Get("acc_1")
	if got.CallCount != 2 || got.TotalDurationSec != 42 {
		t.Fatalf("acc_1: got %+v, want CallCount=2 TotalDurationSec=42", got)
	}

	other := c.Get("acc_2")
	if other.CallCount != 1 || other.TotalDurationSec != 5 {
		t.Fatalf("acc_2: got %+v, want CallCount=1 TotalDurationSec=5", other)
	}
}

func TestCacheGetUnknownAccountIsZero(t *testing.T) {
	c := stats.NewCache()
	if got := c.Get("nobody"); got.CallCount != 0 || got.TotalDurationSec != 0 {
		t.Fatalf("got %+v, want zero value", got)
	}
}

// TestCacheRecordConcurrentAccessIsSafe simulates many concurrent webhook
// deliveries updating the same account's in-memory totals.
//
// Record did not take the cache's lock, so this raced with itself (and with
// Get's read lock) on the underlying map. Under `go test -race` that is a
// fatal, unrecoverable "concurrent map writes" crash — not a normal test
// failure — which is why this must be run with -race to actually prove the
// fix: `go test -race ./internal/stats/...`.
func TestCacheRecordConcurrentAccessIsSafe(t *testing.T) {
	c := stats.NewCache()
	const goroutines = 50
	const perGoroutine = 20

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < perGoroutine; j++ {
				c.Record("acc_shared", 1)
			}
		}()
	}
	wg.Wait()

	got := c.Get("acc_shared")
	want := int64(goroutines * perGoroutine)
	if got.CallCount != want || got.TotalDurationSec != want {
		t.Fatalf("got %+v, want CallCount=%d TotalDurationSec=%d", got, want, want)
	}
}

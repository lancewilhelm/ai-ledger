package server

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestResponseCacheHitCoalescingAndInvalidation(t *testing.T) {
	c := newResponseCache(time.Minute, 32)

	var calls atomic.Int32
	gate := make(chan struct{})

	// Fire 5 concurrent misses for the same key; compute should execute only once.
	var wg sync.WaitGroup
	results := make([][]byte, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			raw, err := c.GetOrCompute(context.Background(), "overview?range=30d", func(context.Context) (any, error) {
				calls.Add(1)
				<-gate
				return map[string]int{"v": 1}, nil
			})
			if err != nil {
				t.Errorf("GetOrCompute %d: %v", idx, err)
				return
			}
			results[idx] = raw
		}(i)
	}
	time.Sleep(15 * time.Millisecond)
	close(gate)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced compute call, got %d", got)
	}
	for i, r := range results {
		if string(r) != `{"v":1}` {
			t.Fatalf("caller %d got unexpected payload %q", i, string(r))
		}
	}

	// Second call should hit cache without recomputing.
	raw, err := c.GetOrCompute(context.Background(), "overview?range=30d", func(context.Context) (any, error) {
		calls.Add(1)
		return map[string]int{"v": 2}, nil
	})
	if err != nil || string(raw) != `{"v":1}` || calls.Load() != 1 {
		t.Fatalf("expected cache hit with v=1, got %q calls=%d err=%v", string(raw), calls.Load(), err)
	}

	// Invalidate should force recomputation on the next call.
	c.Invalidate()
	raw2, err := c.GetOrCompute(context.Background(), "overview?range=30d", func(context.Context) (any, error) {
		calls.Add(1)
		return map[string]int{"v": 2}, nil
	})
	if err != nil || string(raw2) != `{"v":2}` || calls.Load() != 2 {
		t.Fatalf("expected cache miss after Invalidate with v=2, got %q calls=%d err=%v", string(raw2), calls.Load(), err)
	}
}

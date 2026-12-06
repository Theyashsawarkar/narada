package google

import (
	"context"
	"sync"
	"testing"
	"time"
)

// A send (100 units) asked for during a busy catch-up (six workers taking
// 10 units each as fast as the pace allows) goes within seconds: what you
// do is never starved by background downloads.
func TestYourCallsGoBeforeTheCatchUp(t *testing.T) {
	b := &bucket{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				_ = b.take(ctx, 10, true)
			}
		}()
	}
	time.Sleep(300 * time.Millisecond) // the catch-up has the bucket drained
	start := time.Now()
	if err := b.take(context.Background(), 100, false); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Fatalf("a send waited %s behind the catch-up", d)
	}
	cancel()
	wg.Wait()
}

// After a rate limit nothing goes until the rest is over, and there is
// no burst saved up over it.
func TestRestHoldsAndNoBurstAfter(t *testing.T) {
	old := RateLimitPause
	RateLimitPause = 200 * time.Millisecond
	defer func() { RateLimitPause = old }()
	b := &bucket{}
	_ = b.take(context.Background(), 10, false)
	b.limited(0)
	start := time.Now()
	_ = b.take(context.Background(), 10, false)
	if d := time.Since(start); d < 150*time.Millisecond {
		t.Fatalf("went during the rest (%s)", d)
	}
	b.mu.Lock()
	tokens, rate := b.tokens, b.rate
	b.mu.Unlock()
	if tokens > 20 || rate != maxRate/2 {
		t.Fatalf("after the rest: %.0f tokens (no burst wanted), rate %.0f (half wanted)", tokens, rate)
	}
}

package google

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Two naradas share a pace file. A hears a rate limit (rate halves to 20);
// B, which last made a call a few minutes ago, reads the halved rate and
// rests. After the rest both should go at the halved rate.
func TestEdgeSharedRateHoldsInTheOtherProcess(t *testing.T) {
	old := RateLimitPause
	RateLimitPause = 200 * time.Millisecond
	defer func() { RateLimitPause = old }()
	file := filepath.Join(t.TempDir(), "gmail-pace-work")
	a, b := &bucket{shared: file}, &bucket{shared: file}
	ctx := context.Background()
	_ = a.take(ctx, 10, false)
	_ = b.take(ctx, 10, false)
	// B's last call was five minutes ago
	b.mu.Lock()
	b.calm = time.Now().Add(-5 * time.Minute)
	b.mu.Unlock()
	a.limited(0)
	_ = a.take(ctx, 1, false)
	_ = b.take(ctx, 1, false) // reads the shared rest and rate, waits it out
	a.mu.Lock()
	ra := a.rate
	a.mu.Unlock()
	b.mu.Lock()
	rb := b.rate
	b.mu.Unlock()
	t.Logf("after the rest: A %.0f units/s, B %.0f units/s", ra, rb)
	if rb > ra+1 {
		t.Fatalf("the other narada ignores the halved rate: A %.0f/s, B %.0f/s", ra, rb)
	}
}

// Many goroutines hit limited() at once, plus a second bucket on the same
// file: the rate is halved once, not once per call in flight.
func TestEdgeLimitedOncePerRestConcurrent(t *testing.T) {
	old := RateLimitPause
	RateLimitPause = 300 * time.Millisecond
	defer func() { RateLimitPause = old }()
	file := filepath.Join(t.TempDir(), "gmail-pace-work")
	a, b := &bucket{shared: file}, &bucket{shared: file}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				a.limited(0)
			} else {
				b.limited(0)
			}
		}(i)
	}
	wg.Wait()
	a.mu.Lock()
	ra, ha := a.rate, a.hits
	a.mu.Unlock()
	b.mu.Lock()
	rb, hb := b.rate, b.hits
	b.mu.Unlock()
	if ra != maxRate/2 && rb != maxRate/2 || ha+hb != 1 {
		t.Fatalf("20 refusals at once: rates %.0f/%.0f, hits %d+%d (want one halving)", ra, rb, ha, hb)
	}
}

// Low priority work never starves forever when no one else waits, and a
// normal call waiting during a rest doesn't let low calls slip in first.
func TestEdgeLowVsNormalAfterRest(t *testing.T) {
	old := RateLimitPause
	RateLimitPause = 200 * time.Millisecond
	defer func() { RateLimitPause = old }()
	restore := SetPaceForTest(100, 200)
	defer restore()
	b := &bucket{}
	ctx := context.Background()
	_ = b.take(ctx, 1, false)
	b.limited(0)
	var mu sync.Mutex
	var order []string
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = b.take(ctx, 10, true)
			mu.Lock()
			order = append(order, "low")
			mu.Unlock()
		}()
	}
	time.Sleep(20 * time.Millisecond)
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = b.take(ctx, 100, false)
		mu.Lock()
		order = append(order, "normal")
		mu.Unlock()
	}()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("deadlock: takes never finished")
	}
	if order[0] != "normal" {
		t.Fatalf("after the rest a background call went before yours: %v", order)
	}
}

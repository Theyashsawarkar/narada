package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/store"
)

// A change due now that waits behind an earlier one another narada is
// still sending (claimed, running): the flush can't send it, wakes the
// deliverer, which flushes again... does it spin?
func TestR9BlockedBehindRunningDoesNotSpin(t *testing.T) {
	quickLimits(t)
	a, _ := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.SyncAll(ctx)
	first, _ := a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: []string{"t-ci"}, Remove: []string{"UNREAD"}})
	if _, ok, _ := a.Store.ClaimMailAction(first); !ok { // another process is at it
		t.Fatal("claim")
	}
	_, _ = a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: []string{"t-ci"}, Add: []string{"STARRED"}})
	before := a.DeliverRuns()
	go a.RunDeliverer(ctx, nil)
	time.Sleep(2 * time.Second)
	runs := a.DeliverRuns() - before
	acts, _ := a.Store.MailActions()
	var st []string
	for _, x := range acts {
		st = append(st, x.State+":"+time.Until(time.UnixMilli(x.NextAt)).Round(time.Second).String())
	}
	t.Logf("runs in 2s: %d; actions %s", runs, strings.Join(st, ", "))
	if runs > 6 {
		t.Fatalf("the deliverer spun: %d runs in 2 s", runs)
	}
}

// A change put off after Gmail said "later" (a 503): the flush's wake
// sets the timer by its time; no spin, and it goes when due.
func TestR9PutOffChangeWakesOnTimeNoSpin(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.SyncAll(ctx)
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasSuffix(path, "/modify") {
			return 503, "backend error"
		}
		return 0, ""
	})
	go a.RunDeliverer(ctx, nil)
	_ = a.Archive(ctx, "work", "t-ci")
	time.Sleep(300 * time.Millisecond)
	before := a.DeliverRuns()
	time.Sleep(2 * time.Second)
	if runs := a.DeliverRuns() - before; runs > 4 {
		t.Fatalf("spun: %d runs in 2 s while the change waits its retry", runs)
	}
	g.SetFault(nil)
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		if q, _ := a.Store.MailActionCounts("work"); q == 0 {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	acts, _ := a.Store.MailActions()
	t.Fatalf("the put-off change never went (retry is 15 s): %+v", acts[0])
}

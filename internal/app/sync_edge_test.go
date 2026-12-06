package app

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/config"
	"github.com/Theyashsawarkar/narada/internal/fake"
	"github.com/Theyashsawarkar/narada/internal/google"
	"github.com/Theyashsawarkar/narada/internal/store"
)

func threadPath(id string) string { return "/gmail/v1/users/me/threads/" + id }

func mustSync(t *testing.T, a *App) {
	t.Helper()
	if _, err := a.SyncMail(context.Background(), "work"); err != nil {
		t.Fatalf("sync: %v", err)
	}
}

// History id expires (404) while threads are still pending: nothing queued
// is lost, new mail arrives, the queue empties, history id is current.
func TestEdgeHistoryExpiresWhilePending(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	ids := addMails(g, 20, time.Now().Add(-2*time.Hour))
	var gets atomic.Int32
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasPrefix(path, threadPath("")) && method == "GET" && gets.Add(1) > 5 {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	_, _ = a.SyncMail(ctx, "work")
	if a.Store.PendingCount("work") == 0 {
		t.Fatal("setup: nothing pending")
	}
	g.SetFault(nil)
	_ = a.Store.SetHistoryID("work", "10") // expired at Gmail
	fresh := addMails(g, 2, time.Now().Add(-time.Minute))
	if _, err := a.SyncMail(ctx, "work"); err != nil {
		t.Fatalf("sync after expiry: %v", err)
	}
	for _, id := range append(ids, fresh...) {
		if !a.Store.HasThread("work", id) {
			t.Fatalf("thread %s lost after the history id expired", id)
		}
	}
	acc, _ := a.Store.Account("work")
	if a.Store.PendingCount("work") != 0 || acc.HistoryID == "10" || acc.LastError != "" || acc.MailWait != "" {
		t.Fatalf("after expiry: pending %d, account %+v", a.Store.PendingCount("work"), acc)
	}
}

// A thread deleted at Gmail while queued leaves the queue and the local copy,
// with no error.
func TestEdgeThreadDeletedWhileQueued(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	ids := addMails(g, 5, time.Now().Add(-time.Hour))
	gone := ids[2]
	_ = a.Store.AddPending("work", []string{"t-rohan"}, false) // a local thread, deleted too
	g.SetFault(func(method, path string) (int, string) {
		if method == "GET" && (path == threadPath(gone) || path == threadPath("t-rohan")) {
			return 404, "Requested entity was not found."
		}
		return 0, ""
	})
	mustSync(t, a)
	if a.Store.HasThread("work", gone) || a.Store.HasThread("work", "t-rohan") || a.Store.PendingCount("work") != 0 {
		t.Fatalf("deleted thread kept: %v %v pending %d", a.Store.HasThread("work", gone), a.Store.HasThread("work", "t-rohan"), a.Store.PendingCount("work"))
	}
	acc, _ := a.Store.Account("work")
	if acc.LastError != "" || acc.MailWait != "" {
		t.Fatalf("account: %+v", acc)
	}
}

// The same thread changed many times during a long catch-up: the final copy
// has every message, and it is fetched once per sync at most.
func TestEdgeSameThreadChangedRepeatedly(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	root := g.AddMail(fake.Message{From: "A <a@example.com>", To: "you@example.com", Subject: "hot", Body: "1", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now().Add(-time.Hour)})
	addMails(g, 30, time.Now().Add(-3*time.Hour))
	var gets atomic.Int32
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasPrefix(path, threadPath("")) && method == "GET" && gets.Add(1)%7 == 0 {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	for i := 0; i < 6; i++ {
		g.AddMail(fake.Message{ThreadID: root, From: "A <a@example.com>", To: "you@example.com", Subject: "hot", Body: fmt.Sprint(i + 2),
			Labels: []string{"INBOX", "UNREAD"}, Date: time.Now().Add(time.Duration(i) * time.Second)})
		_, _ = a.SyncMail(ctx, "work")
	}
	g.SetFault(nil)
	mustSync(t, a)
	msgs, _ := a.Store.Messages("work", root)
	if len(msgs) != 7 {
		t.Fatalf("thread has %d messages, want 7", len(msgs))
	}
	if a.Store.PendingCount("work") != 0 {
		t.Fatalf("pending %d", a.Store.PendingCount("work"))
	}
}

// One thread failing for its own reason must not hold back the rest of a
// big queue: one sync (no deadline) should download every good thread.
func TestEdgeOneBadThreadDoesNotStallTheQueue(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	ids := addMails(g, 200, time.Now().Add(-5*time.Hour))
	bad := ids[len(ids)-1] // the newest: first in every round
	g.SetFault(func(method, path string) (int, string) {
		if method == "GET" && path == threadPath(bad) {
			return 400, "Invalid thread"
		}
		return 0, ""
	})
	_, err := a.SyncMail(ctx, "work")
	left := a.Store.PendingCount("work")
	acc, _ := a.Store.Account("work")
	t.Logf("err=%v pending=%d mail_wait=%q mail_synced_changed=%v", err, left, acc.MailWait, acc.MailSynced)
	if left > 1 {
		t.Fatalf("one bad thread stalled the queue: %d of 200 still pending after a whole sync with no time limit", left)
	}
}

// Thousands pending, a short deadline: the sync stops cleanly (no error, no
// wait, no red), made progress, and the next sync goes on.
func TestEdgeThousandsPendingShortDeadline(t *testing.T) {
	quickLimits(t)
	oldR := drainReserve
	drainReserve = 50 * time.Millisecond * raceSlowdown
	t.Cleanup(func() { drainReserve = oldR })
	a, g := setup(t)
	a.SyncAll(context.Background())
	ids := make([]string, 0, 2000)
	for i := 0; i < 2000; i++ {
		ids = append(ids, g.AddMail(fake.Message{From: "Bulk <b@example.com>", To: "you@example.com", Subject: fmt.Sprint("m", i), Body: "x",
			Labels: []string{"INBOX"}, Date: time.Now().Add(-48*time.Hour + time.Duration(i)*time.Second)}))
	}
	rounds := 0
	for a.Store.PendingCount("work") > 0 || rounds == 0 {
		rounds++
		if rounds > 200 {
			t.Fatalf("no end: %d pending", a.Store.PendingCount("work"))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond*raceSlowdown)
		before := a.Store.PendingCount("work")
		_, err := a.SyncMail(ctx, "work")
		cancel()
		acc, _ := a.Store.Account("work")
		if err != nil || acc.LastError != "" || acc.MailWait != "" {
			t.Fatalf("round %d: err %v, account %+v", rounds, err, acc)
		}
		if rounds > 1 && a.Store.PendingCount("work") >= before {
			t.Fatalf("round %d made no progress (%d pending)", rounds, before)
		}
	}
	for _, id := range ids {
		if !a.Store.HasThread("work", id) {
			t.Fatalf("lost %s", id)
		}
	}
	t.Logf("2000 threads in %d short syncs", rounds)
}

// A deadline shorter than the reserve: nothing downloads, yet the sync
// reports "newest mail in" (MailProgress) though nothing came.
func TestEdgeDeadlineBelowReserveClaimsProgress(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	accBefore, _ := a.Store.Account("work")
	addMails(g, 10, time.Now().Add(-time.Hour))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second) // < drainReserve (20 s)
	defer cancel()
	_, err := a.SyncMail(ctx, "work")
	acc, _ := a.Store.Account("work")
	t.Logf("err=%v pending=%d progress moved=%v", err, a.Store.PendingCount("work"), acc.MailProgress > accBefore.MailProgress)
	if a.Store.PendingCount("work") == 10 && acc.MailProgress > accBefore.MailProgress {
		t.Errorf("a sync that downloaded nothing (deadline < drainReserve) marked the account's newest mail as in (mail_progress)")
	}
}

// Two narada processes (two Apps on one home) syncing the same account at
// once: no thread fetched twice, nothing lost, no error.
func TestEdgeTwoProcessesSyncTogether(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	ids := addMails(g, 150, time.Now().Add(-time.Hour))
	before := countRequests(g, threadGets)
	var wg sync.WaitGroup
	var errs atomic.Int32
	for i := 0; i < 8; i++ {
		x := a
		if i%2 == 1 {
			x = b
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := x.SyncMail(context.Background(), "work"); err != nil && !errors.Is(err, ErrBusy) { // busy: the other one has it
				errs.Add(1)
				t.Log(err)
			}
		}()
	}
	wg.Wait()
	for a.Store.PendingCount("work") > 0 {
		mustSync(t, b)
	}
	if errs.Load() > 0 {
		t.Fatalf("%d syncs failed", errs.Load())
	}
	for _, id := range ids {
		if !a.Store.HasThread("work", id) {
			t.Fatalf("lost %s", id)
		}
	}
	if got := countRequests(g, threadGets) - before; got != 150 {
		t.Fatalf("%d thread downloads for 150 new threads", got)
	}
}

// Two processes: a rate limit heard by one makes the other rest too.
func TestEdgeTwoProcessesShareTheRest(t *testing.T) {
	old := google.RateLimitPause
	google.RateLimitPause = 1500 * time.Millisecond
	restore := google.SetPaceForTest(1e6, 1e6)
	t.Cleanup(func() { google.RateLimitPause = old; restore() })
	a, g := setup(t)
	a.SyncAll(context.Background())
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	addMails(g, 3, time.Now().Add(-time.Hour))
	var hit atomic.Bool
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasPrefix(path, threadPath("")) && method == "GET" && hit.CompareAndSwap(false, true) {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	_, _ = a.SyncMail(context.Background(), "work")
	cb, _ := b.Client("work")
	if _, until := cb.Throttled(); time.Until(until) < time.Second {
		t.Fatalf("other process doesn't see the rest: until %v", until)
	}
	start := time.Now()
	mustSync(t, b)
	if d := time.Since(start); d < time.Second {
		t.Fatalf("the other process didn't rest (%s)", d)
	}
}

// A crash mid-drain (ctx cancelled at random points), then sync again:
// nothing lost, little fetched twice, history consistent.
func TestEdgeCrashMidDrain(t *testing.T) {
	quickLimits(t)
	for trial := 0; trial < 6; trial++ {
		t.Run(fmt.Sprint(trial), func(t *testing.T) {
			a, g := setup(t)
			a.SyncAll(context.Background())
			ids := addMails(g, 100, time.Now().Add(-time.Hour))
			ctx, cancel := context.WithCancel(context.Background())
			stopAt := int32(1 + rand.Intn(99))
			var n atomic.Int32
			g.SetFault(func(method, path string) (int, string) {
				if strings.HasPrefix(path, threadPath("")) && method == "GET" && n.Add(1) == stopAt {
					cancel()
				}
				return 0, ""
			})
			before := countRequests(g, threadGets)
			_, err := a.SyncMail(ctx, "work")
			acc, _ := a.Store.Account("work")
			if acc.LastError != "" || acc.MailWait != "" {
				t.Fatalf("cancelled sync left %+v (err %v)", acc, err)
			}
			g.SetFault(nil)
			mustSync(t, a)
			for _, id := range ids {
				if !a.Store.HasThread("work", id) {
					t.Fatalf("lost %s after a crash at %d", id, stopAt)
				}
			}
			if got := countRequests(g, threadGets) - before; got > 100+6 {
				t.Fatalf("%d downloads for 100 threads (crash at %d)", got, stopAt)
			}
			acc, _ = a.Store.Account("work")
			if a.Store.PendingCount("work") != 0 || acc.LastError != "" {
				t.Fatalf("after: pending %d, %+v", a.Store.PendingCount("work"), acc)
			}
		})
	}
}

// After days away: old mail isn't announced; new mail during the catch-up is.
func TestEdgeNewsAfterDaysAway(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	// 3 days of mail, 40 a day, arrived while away (the history feed has them)
	for i := 0; i < 120; i++ {
		g.AddMail(fake.Message{From: "Bulk <b@example.com>", To: "you@example.com", Subject: fmt.Sprint("old", i), Body: "x",
			Labels: []string{"INBOX", "UNREAD"}, Date: time.Now().Add(-72*time.Hour + time.Duration(i)*36*time.Minute)})
	}
	var gets atomic.Int32
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasPrefix(path, threadPath("")) && method == "GET" && gets.Add(1)%20 == 0 {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	var all []News
	for i := 0; i < 30 && (a.Store.PendingCount("work") > 0 || i == 0); i++ {
		if i == 2 {
			g.AddMail(fake.Message{From: "Boss <boss@example.com>", To: "you@example.com", Subject: "urgent new", Body: "x",
				Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
		}
		n, _ := a.SyncMail(context.Background(), "work")
		all = append(all, n...)
	}
	urgent := false
	for _, n := range all {
		if n.Body == "urgent new" {
			urgent = true
		}
	}
	t.Logf("%d notifications for a 3-day catch-up", len(all))
	if !urgent {
		t.Errorf("new mail during a catch-up was not announced")
	}
	// everything newer than the last full sync's minute is "new" here;
	// mail dated in the past day while you were away is announced
	if len(all) > 5 {
		t.Errorf("catch-up flood: %d notifications (mail dated within the last 24 h while away)", len(all))
	}
}

// The very first sync, cut short by rate limits, leaves MailSynced at 0;
// new mail arriving while that first catch-up goes on is never announced.
func TestEdgeNewsDuringFirstCatchUp(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	addMails(g, 100, time.Now().Add(-20*24*time.Hour))
	var gets atomic.Int32
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasPrefix(path, threadPath("")) && method == "GET" && gets.Add(1)%10 == 0 {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	_, _ = a.SyncMail(context.Background(), "work") // first sync, partial
	if a.Store.PendingCount("work") == 0 {
		t.Fatal("setup: first sync finished")
	}
	urgent := g.AddMail(fake.Message{From: "Boss <boss@example.com>", To: "you@example.com", Subject: "urgent new", Body: "x",
		Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	// announced in the sync it arrives in (every tenth download is refused,
	// so its own may be, once or twice: then the next sync brings it)
	got := false
	for i := 0; i < 5 && !a.Store.HasThread("work", urgent); i++ {
		n, _ := a.SyncMail(context.Background(), "work")
		for _, x := range n {
			got = got || x.Body == "urgent new"
		}
	}
	acc, _ := a.Store.Account("work")
	if !got {
		t.Errorf("new mail during the first (rate-limited) catch-up not announced (mail_synced=%d, pending %d)", acc.MailSynced, a.Store.PendingCount("work"))
	}
}

// Set aside after 5 own-fault failures; the change feed naming the thread
// again (new mail in it) resets it and it comes; sections don't reset it.
func TestEdgeSetAsideAndReset(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	ids := addMails(g, 3, time.Now().Add(-time.Hour))
	bad := ids[1]
	broken := atomic.Bool{}
	broken.Store(true)
	g.SetFault(func(method, path string) (int, string) {
		if method == "GET" && path == threadPath(bad) && broken.Load() {
			return 400, "Invalid"
		}
		return 0, ""
	})
	for i := 0; i < 6; i++ {
		_, _ = a.SyncMail(ctx, "work")
	}
	if a.Store.SetAside("work") != 1 {
		t.Fatalf("set aside: %d", a.Store.SetAside("work"))
	}
	// further syncs don't touch it
	before := countRequests(g, func(r string) bool { return r == "GET "+threadPath(bad) })
	mustSync(t, a)
	if countRequests(g, func(r string) bool { return r == "GET "+threadPath(bad) }) != before {
		t.Fatal("a set-aside thread was fetched again")
	}
	acc, _ := a.Store.Account("work")
	if acc.MailWait != "" || acc.LastError != "" {
		t.Fatalf("account after set aside + clean sync: %+v", acc)
	}
	// new mail into it: the change feed queues it again with fresh tries
	broken.Store(false)
	g.AddMail(fake.Message{ThreadID: bad, From: "X <x@example.com>", To: "you@example.com", Subject: "again", Body: "b", Labels: []string{"INBOX", "UNREAD"}})
	mustSync(t, a)
	if !a.Store.HasThread("work", bad) || a.Store.SetAside("work") != 0 {
		t.Fatalf("re-queued thread: here=%v setaside=%d", a.Store.HasThread("work", bad), a.Store.SetAside("work"))
	}
}

// A section whose query keeps failing: mail still syncs, no error.
func TestEdgeSectionFailingQuery(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.Config.Sections = append(a.Config.Sections, config.Section{Name: "Broken", Query: "from:broken"}, config.Section{Name: "Fine", Query: "from:priya"})
	a.SyncAll(context.Background())
	ids := addMails(g, 5, time.Now().Add(-time.Hour))
	g.SetFault(func(method, path string) (int, string) {
		return 0, ""
	})
	g.SetFault(func(method, path string) (int, string) {
		return 0, ""
	})
	// the fake can't tell queries apart by path; fail all list calls after the first
	var lists atomic.Int32
	g.SetFault(func(method, path string) (int, string) {
		if method == "GET" && path == "/gmail/v1/users/me/threads" && lists.Add(1) == 1 {
			return 400, "Invalid query"
		}
		return 0, ""
	})
	mustSync(t, a)
	for _, id := range ids {
		if !a.Store.HasThread("work", id) {
			t.Fatalf("lost %s", id)
		}
	}
	acc, _ := a.Store.Account("work")
	if acc.LastError != "" || acc.MailWait != "" {
		t.Fatalf("%+v", acc)
	}
}

// New mail named by the change feed should be downloaded before older
// section threads queued in the same sync ("newest first").
func TestEdgeSectionThreadsDoNotJumpAheadOfNewMail(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	// a saved search matching 60 old threads (older than initial_days: not
	// in the first sync)
	for i := 0; i < 60; i++ {
		g.AddMail(fake.Message{From: "News <news@example.com>", To: "you@example.com", Subject: fmt.Sprint("letter", i), Body: "x",
			Labels: []string{"INBOX"}, Date: time.Now().Add(-90*24*time.Hour + time.Duration(i)*time.Hour)})
	}
	a.Config.Sections = append(a.Config.Sections, config.Section{Name: "News", Query: "from:news"})
	// Gmail lets 5 downloads through per sync
	var gets atomic.Int32
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasPrefix(path, threadPath("")) && method == "GET" && gets.Add(1)%6 == 0 {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	_, _ = a.SyncMail(context.Background(), "work")
	newMail := g.AddMail(fake.Message{From: "Boss <boss@example.com>", To: "you@example.com", Subject: "new", Body: "x",
		Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	// the very next sync asks for it first: among the first six thread
	// downloads (six go at once), ahead of the 60 old section threads,
	// whatever Gmail then answers each
	// downloads the last sync gave up on may still reach the fake: let
	// them land first, so they aren't counted as this sync's
	before := len(g.RequestsSnapshot())
	for i := 0; i < 50; i++ {
		time.Sleep(20 * time.Millisecond)
		if now := len(g.RequestsSnapshot()); now == before {
			break
		} else {
			before = now
		}
	}
	// it is first in line, so it is asked for at once: in this sync, or
	// (when a refusal stops the round before its own request leaves, which
	// the race detector's slowness makes likely) the next one or two.
	// Behind the 60 old section threads it took 11 syncs.
	asked := false
	for i := 0; i < 3 && !asked; i++ {
		_, _ = a.SyncMail(context.Background(), "work")
		for _, r := range g.RequestsSnapshot()[before:] {
			if r == "GET /gmail/v1/users/me/threads/"+newMail {
				asked = true
			}
		}
	}
	if !asked {
		t.Fatalf("the next sync never asked for the new mail: old section threads went first")
	}
}

// Backfill (keep=all) refused by a rate limit: a passing reason, mail
// should wait (yellow), not show a red error.
func TestEdgeBackfillRateLimitIsAWait(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.Config.Keep = "all"
	addMails(g, 5, time.Now().Add(-200*24*time.Hour))           // older mail for the backfill
	_ = a.Store.SetBackfill("work", store.Backfill{Done: true}) // the first sync's backfill doesn't run yet
	a.SyncAll(context.Background())
	_ = a.Store.SetBackfill("work", store.Backfill{Query: "x"}) // now it does
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasPrefix(path, threadPath("")) && method == "GET" {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	_, err := a.SyncMail(context.Background(), "work")
	acc, _ := a.Store.Account("work")
	t.Logf("err=%v last_error=%q mail_wait=%q", err, acc.LastError, acc.MailWait)
	if acc.LastError != "" {
		t.Errorf("a rate limit on older mail shows as a red error: %q (want a wait)", acc.LastError)
	}
}

// Backfill meeting a thread Gmail refuses for good: the backfill should go
// on past it (set it aside), not retry the same page forever.
func TestEdgeBackfillBadThreadNeverStallsForever(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.Config.Keep = "all"
	old := addMails(g, 5, time.Now().Add(-200*24*time.Hour))
	_ = a.Store.SetBackfill("work", store.Backfill{Done: true})
	a.SyncAll(context.Background())
	_ = a.Store.SetBackfill("work", store.Backfill{Query: "x"})
	if a.Store.HasThread("work", old[0]) {
		t.Fatal("setup: old mail already here")
	}
	bad := old[0]
	g.SetFault(func(method, path string) (int, string) {
		if method == "GET" && path == threadPath(bad) {
			return 400, "Invalid thread"
		}
		return 0, ""
	})
	for i := 0; i < 10; i++ {
		_, _ = a.SyncMail(context.Background(), "work")
	}
	b := a.Store.Backfill("work")
	acc, _ := a.Store.Account("work")
	n := countRequests(g, func(r string) bool { return r == "GET "+threadPath(bad) })
	t.Logf("backfill done=%v, bad thread fetched %d times, last_error=%q", b.Done, n, acc.LastError)
	if !b.Done || n > 6 {
		t.Errorf("backfill stuck on one bad thread: done=%v, fetched it %d times in 10 syncs, error %q", b.Done, n, acc.LastError)
	}
}

// Error → wait → success; sign-in expired → re-signed.
func TestEdgeWaitErrorTransitions(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	addMails(g, 2, time.Now().Add(-time.Hour))
	state := func() (string, string) { acc, _ := a.Store.Account("work"); return acc.LastError, acc.MailWait }

	// a refusal that needs you (403, not a rate limit)
	g.SetFault(func(method, path string) (int, string) {
		if strings.Contains(path, "/history") {
			return 403, "Insufficient Permission"
		}
		return 0, ""
	})
	_, _ = a.SyncMail(ctx, "work")
	if e, w := state(); e == "" || w != "" {
		t.Fatalf("after 403: error %q wait %q", e, w)
	}
	// then a rate limit: a wait replaces the error
	g.SetFault(func(method, path string) (int, string) {
		if strings.Contains(path, "/history") {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	_, _ = a.SyncMail(ctx, "work")
	if e, w := state(); e != "" || w == "" {
		t.Fatalf("after rate limit: error %q wait %q", e, w)
	}
	// then the 403 again: the stale wait should go
	g.SetFault(func(method, path string) (int, string) {
		if strings.Contains(path, "/history") {
			return 403, "Insufficient Permission"
		}
		return 0, ""
	})
	_, _ = a.SyncMail(ctx, "work")
	if e, w := state(); e == "" || w != "" {
		t.Errorf("wait then error: error %q, wait still %q (both shown: status says 'waiting' and 'error' at once)", e, w)
	}
	// sign-in expired
	g.SetFault(func(method, path string) (int, string) { return 401, "Invalid Credentials" })
	_, _ = a.SyncMail(ctx, "work")
	if e, _ := state(); !strings.Contains(e, google.SignedOut) && !strings.Contains(e, "auth add") {
		t.Errorf("expired sign-in: error %q", e)
	}
	g.SetFault(nil)
	a.SignedInOrOut("work")
	mustSync(t, a)
	if e, w := state(); e != "" || w != "" {
		t.Fatalf("after re-sign-in: error %q wait %q", e, w)
	}
	if a.Store.PendingCount("work") != 0 {
		t.Fatal("pending after recovery")
	}
}

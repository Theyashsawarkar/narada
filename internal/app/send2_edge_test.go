package app

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/store"
)

func lostFirstMailSend(e *edge) {
	var lost atomic.Bool
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if isMailSend(r.URL.Path) && !lost.Load() {
			lost.Store(true)
			return true, nil
		}
		return false, nil
	})
}

// R2-1. Cancel after a lost answer while Gmail's search is down: it
// can't look, so it must not say "cancelled" (nothing was sent).
func TestEdge2CancelWhenSentCheckFails(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	lostFirstMailSend(e)
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "unsure", Body: "b"}, OriginYou)
	a.DeliverDue(ctx)
	e.g.SetFault(func(method, path string) (int, string) {
		if method == "GET" && path == "/gmail/v1/users/me/messages" {
			return 503, "backend error"
		}
		return 0, ""
	})
	err := a.Cancel(it.ID)
	got := item(t, a, it.ID)
	if err == nil && got.Status == store.StatusCancelled && e.sent("unsure") == 1 && a.AfterCancel(it.ID) == "nothing was sent" {
		t.Fatalf("Cancel says %q, but Gmail has the mail (the check failed, so narada couldn't know)", a.AfterCancel(it.ID))
	}
}

// R2-2. A chat message whose answers were all lost (Chat made it): Cancel
// during the retry wait says nothing went; the message is in the space.
func TestEdge2ChatCancelAfterLostAnswers(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		return isChatPost(r), nil // every answer lost (the HTTP layer's two repeats too)
	})
	it, _ := a.Queue("work", "chat", store.Outgoing{Space: "spaces/dm-priya", Body: "ghost"}, OriginYou)
	a.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusQueued {
		t.Fatalf("%+v", got)
	}
	err := a.Cancel(it.ID)
	if err == nil && e.posts("ghost") == 1 && a.AfterCancel(it.ID) == "nothing was sent" {
		got := item(t, a, it.ID)
		t.Fatalf("Cancel says nothing was sent (status %s, error %q) but Chat has the message", got.Status, got.Error)
	}
}

// R2-3. Cancel racing a delivery, many times: whatever wins, the outcome
// is true (cancelled ⇒ Gmail doesn't have it; sent ⇒ it does, once).
func TestEdge2CancelRacesDelivery(t *testing.T) {
	a, e := edgeSetup(t)
	b := openEdgeApp(t)
	ctx := context.Background()
	for i := 0; i < 25; i++ {
		subj := "race" + string(rune('a'+i))
		it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: subj, Body: "b"}, OriginYou)
		var wg sync.WaitGroup
		var cerr error
		wg.Add(2)
		go func() { defer wg.Done(); b.DeliverDue(ctx) }()
		go func() { defer wg.Done(); cerr = a.Cancel(it.ID) }()
		wg.Wait()
		b.DeliverDue(ctx)
		got := item(t, a, it.ID)
		switch {
		case got.Status == store.StatusCancelled && (cerr != nil || e.sent(subj) != 0):
			t.Fatalf("%s: cancelled but err=%v sent=%d", subj, cerr, e.sent(subj))
		case got.Status == store.StatusSent && (cerr == nil || e.sent(subj) != 1):
			t.Fatalf("%s: sent %d but Cancel said ok", subj, e.sent(subj))
		case got.Status != store.StatusSent && got.Status != store.StatusCancelled:
			t.Fatalf("%s: left %s", subj, got.Status)
		}
	}
}

// R2-4. ClaimDue at the clock's edges: send_at == now is due; one ms
// later is not; a claimed row is not claimed again.
func TestEdge2ClaimDueEdges(t *testing.T) {
	a, _ := edgeSetup(t)
	a.Config.UndoSeconds = 60
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "edge", Body: "b"}, OriginYou)
	dbExec(t, a, `UPDATE outbox SET send_at=? WHERE id=?`, time.Now().Add(time.Hour).UnixMilli(), it.ID)
	if _, ok, _ := a.Store.ClaimDue(it.ID); ok {
		t.Fatal("claimed a row due in an hour")
	}
	dbExec(t, a, `UPDATE outbox SET send_at=? WHERE id=?`, time.Now().UnixMilli(), it.ID)
	if _, ok, _ := a.Store.ClaimDue(it.ID); !ok {
		t.Fatal("a row due now wasn't claimed")
	}
	if _, ok, _ := a.Store.ClaimDue(it.ID); ok {
		t.Fatal("claimed twice")
	}
	if got := item(t, a, it.ID); got.Status != store.StatusSending {
		t.Fatalf("%+v", got)
	}
	// an approval or a cancelled row is never claimed
	for _, st := range []string{store.StatusApproval, store.StatusCancelled, store.StatusFailed, store.StatusSent} {
		dbExec(t, a, `UPDATE outbox SET status=?, send_at=0 WHERE id=?`, st, it.ID)
		if _, ok, _ := a.Store.ClaimDue(it.ID); ok {
			t.Fatalf("claimed a %s row", st)
		}
	}
}

// R2-5. A WhatsApp file send a dead process left "sending" waits 2 h
// before RecoverSending touches it, but NextStale says it is stale after
// 5 min: the deliverer wakes every 200 ms for those 2 hours.
func TestEdge2NextStaleSpinsOnWhatsAppFile(t *testing.T) {
	a, _ := edgeSetup(t)
	a.SetDaemon()
	id, err := a.Store.AddOutbox(store.OutboxItem{Account: store.WhatsAppAccount, Kind: "whatsapp", Status: store.StatusQueued, Origin: OriginYou,
		Out: store.Outgoing{Space: "919800000042@s.whatsapp.net", Files: []store.File{{Name: "v.mp4", Path: "/nonexistent/v.mp4", Size: 1 << 30}}}})
	if err != nil {
		t.Fatal(err)
	}
	dbExec(t, a, `UPDATE outbox SET status='sending', send_at=? WHERE id=?`, time.Now().Add(-10*time.Minute).UnixMilli(), id)
	ctx, cancel := context.WithCancel(context.Background())
	go a.RunDeliverer(ctx, nil)
	time.Sleep(3 * time.Second)
	cancel()
	runs := a.DeliverRuns()
	if got := item(t, a, id); got.Status != store.StatusSending {
		t.Logf("row now %s", got.Status)
	}
	if runs > 4 {
		t.Fatalf("%d deliverer runs in 3 s with nothing to do (a stale WhatsApp file claim RecoverSending won't take for 2 h)", runs)
	}
}

// R2-6. Many rows: NextStale is the earliest claim + 5 min, not later.
func TestEdge2NextStaleManyRows(t *testing.T) {
	a, _ := edgeSetup(t)
	now := time.Now()
	var first int64
	for i := 0; i < 200; i++ {
		id, _ := a.Store.AddOutbox(store.OutboxItem{Account: "work", Kind: "chat", Status: store.StatusQueued, Origin: OriginYou, Out: store.Outgoing{Space: "spaces/all", Body: "x"}})
		at := now.Add(-time.Duration(i%37) * time.Second).UnixMilli()
		if first == 0 || at < first {
			first = at
		}
		dbExec(t, a, `UPDATE outbox SET status='sending', send_at=? WHERE id=?`, at, id)
	}
	next := a.Store.NextStale()
	want := first + store.StaleAfter.Milliseconds() + 1000
	if next != want {
		t.Fatalf("NextStale %d, want %d", next, want)
	}
}

// R2-7. Pre-upgrade rows: a mail tried before (attempts>0) without a
// Message-ID is never sent blindly; a plain queued pre-upgrade mail
// (no tries) goes normally; a "sending" one without an id fails safe.
func TestEdge2PreUpgradeRows(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	a.Config.UndoSeconds = 60
	tried, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "old tried", Body: "b"}, OriginYou)
	plain, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "old plain", Body: "b"}, OriginYou)
	stuck, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "old stuck", Body: "b"}, OriginYou)
	// a try that may have reached Gmail, but no Message-ID to look for
	// (only an older narada leaves that): never sent blindly
	dbExec(t, a, `UPDATE outbox SET attempts=2, maybe_sent=1, send_at=? WHERE id=?`, time.Now().Add(-time.Second).UnixMilli(), tried.ID)
	due(t, a, plain.ID)
	dbExec(t, a, `UPDATE outbox SET status='sending', send_at=? WHERE id=?`, time.Now().Add(-6*time.Minute).UnixMilli(), stuck.ID)
	a.DeliverDue(ctx)
	if got := item(t, a, tried.ID); got.Status != store.StatusFailed || e.sent("old tried") != 0 || !strings.Contains(got.Error, "check Sent") {
		t.Errorf("tried, no id: %+v sent %d", got, e.sent("old tried"))
	}
	if got := item(t, a, plain.ID); got.Status != store.StatusSent || e.sent("old plain") != 1 {
		t.Errorf("plain: %+v", got)
	}
	if got := item(t, a, stuck.ID); got.Status != store.StatusFailed || e.sent("old stuck") != 0 {
		t.Errorf("stuck: %+v", got)
	}
	// the user checked Sent and retries: it goes (once)
	if err := a.Retry(tried.ID); err != nil {
		t.Fatal(err)
	}
	a.DeliverDue(ctx)
	if got := item(t, a, tried.ID); got.Status != store.StatusSent || e.sent("old tried") != 1 {
		t.Errorf("after Retry: %+v sent %d", got, e.sent("old tried"))
	}
	// and the fail-safe holds after it: a lost answer then a retry checks Sent
	lostFirstMailSend(e)
	x, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "new", Body: "b"}, OriginYou)
	due(t, a, x.ID)
	a.DeliverDue(ctx)
	due(t, a, x.ID)
	a.DeliverDue(ctx)
	if got := item(t, a, x.ID); got.Status != store.StatusSent || e.sent("new") != 1 {
		t.Errorf("new after lost answer: %+v sent %d", got, e.sent("new"))
	}
}

// R2-8. A try that failed before narada gave the mail its Message-ID
// (a token store that couldn't be read for a moment: a.Client fails with
// a non-Google error, counted as a passing try) leaves attempts=1 and no
// id; the next try then fails it for good, "an earlier try may have
// gone", though nothing ever reached Gmail. Reproduced by the state that
// failure leaves (the fake Google can't make a.Client fail).
func TestEdge2EarlyFailureIsNotFailSafeFailure(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "never went", Body: "b"}, OriginYou)
	// what DeliverDue leaves after a.Client's error went through retryLater
	dbExec(t, a, `UPDATE outbox SET attempts=1, error='try 1 didn''t go (secret-tool: no such secret); trying again at 10:00', send_at=? WHERE id=?`,
		time.Now().Add(-time.Second).UnixMilli(), it.ID)
	a.DeliverDue(ctx)
	got := item(t, a, it.ID)
	if got.Status == store.StatusFailed && e.sent("never went") == 0 {
		t.Fatalf("a mail that never reached Gmail failed for good: %q", got.Error)
	}
}

// R2-9. Two processes; A is alive but its claim looks stale (suspend:
// wall clock jumps, A's monotonic heartbeat hasn't fired). B recovers the
// row and sends; then A's request completes: two copies.
func TestEdge2StaleLookingLiveClaim(t *testing.T) {
	a, e := edgeSetup(t)
	b := openEdgeApp(t)
	ctx := context.Background()
	release, arrived := make(chan struct{}), make(chan struct{})
	var n atomic.Int32
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if isMailSend(r.URL.Path) && n.Add(1) == 1 {
			close(arrived)
			return false, release
		}
		return false, nil
	})
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "suspend", Body: "b"}, OriginYou)
	aDone := make(chan struct{})
	go func() { a.DeliverDue(ctx); close(aDone) }()
	<-arrived
	dbExec(t, a, `UPDATE outbox SET send_at=? WHERE id=?`, time.Now().Add(-6*time.Minute).UnixMilli(), it.ID) // the laptop slept
	b.DeliverDue(ctx)
	close(release)
	<-aDone
	if s := e.sent("suspend"); s != 1 {
		got := item(t, a, it.ID)
		t.Fatalf("Gmail sent it %d times (status %s)", s, got.Status)
	}
}

// R2-1b. The lost answer was try 1; try 2 was refused as too fast, so the
// row's error now says "didn't go". Cancel with Gmail unreachable: the
// earlier try is forgotten and Cancel says nothing was sent.
func TestEdge2CancelAfterLostThenRateLimit(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	lostFirstMailSend(e)
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "forgot", Body: "b"}, OriginYou)
	a.DeliverDue(ctx) // try 1: Gmail sent it, answer lost
	if !strings.Contains(item(t, a, it.ID).Error, "wasn't confirmed") {
		t.Fatalf("%+v", item(t, a, it.ID))
	}
	var search atomic.Int32
	e.g.SetFault(func(method, path string) (int, string) {
		if method == "GET" && path == "/gmail/v1/users/me/messages" {
			if search.Add(1) == 1 {
				return 429, "Rate Limit Exceeded" // try 2: the Sent check is refused as too fast
			}
			return 503, "backend error" // then Gmail can't be asked at Cancel
		}
		return 0, ""
	})
	due(t, a, it.ID)
	a.DeliverDue(ctx)
	t.Logf("after try 2: %q", item(t, a, it.ID).Error)
	err := a.Cancel(it.ID)
	if err == nil && e.sent("forgot") == 1 && a.AfterCancel(it.ID) == "nothing was sent" {
		t.Fatalf("Cancel says %q; Gmail has the mail from try 1", a.AfterCancel(it.ID))
	}
}

// R2-2b. Chat: try 1's answers lost (Chat made it), try 2 refused as too
// fast; Cancel says nothing was sent.
func TestEdge2ChatCancelAfterLostThenRateLimit(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	var phase atomic.Int32
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		return isChatPost(r) && phase.Load() == 0, nil
	})
	it, _ := a.Queue("work", "chat", store.Outgoing{Space: "spaces/dm-priya", Body: "ghost2"}, OriginYou)
	a.DeliverDue(ctx)
	phase.Store(1)
	e.g.SetFault(func(method, path string) (int, string) {
		if method == "POST" && strings.HasPrefix(path, "/chat/v1/spaces/") {
			return 429, "Rate Limit Exceeded"
		}
		return 0, ""
	})
	due(t, a, it.ID)
	a.DeliverDue(ctx)
	t.Logf("after try 2: %q", item(t, a, it.ID).Error)
	err := a.Cancel(it.ID)
	if err == nil && e.posts("ghost2") == 1 && a.AfterCancel(it.ID) == "nothing was sent" {
		t.Fatalf("Cancel says nothing was sent; Chat has the message from try 1")
	}
}

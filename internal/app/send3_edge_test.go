package app

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/store"
)

// startBlockedSend: A delivers id, its first matching request blocks
// until release is closed. Returns when the request reached Google.
func startBlocked(t *testing.T, a *App, e *edge, match func(*http.Request) bool, lose bool) (release chan struct{}, done chan struct{}) {
	release, done = make(chan struct{}), make(chan struct{})
	arrived := make(chan struct{})
	var n atomic.Int32
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if match(r) && n.Add(1) == 1 {
			close(arrived)
			return lose, release
		}
		return false, nil
	})
	go func() { a.DeliverDue(context.Background()); close(done) }()
	<-arrived
	return
}

// R3-1. The laptop slept mid-upload; B takes the claim for dead (2-min
// grace), A's upload is still running when the grace ends (a 25 MB
// upload gets 2 min + 500 s), B sends: two copies.
func TestEdge3GraceShorterThanUpload(t *testing.T) {
	old := sendHeartbeat
	sendHeartbeat = 50 * time.Millisecond // A's real heartbeat, quickly
	t.Cleanup(func() { sendHeartbeat = old })
	a, e := edgeSetup(t)
	b := openEdgeApp(t)
	ctx := context.Background()
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "long", Body: "b"}, OriginYou)
	release, aDone := startBlocked(t, a, e, func(r *http.Request) bool { return isMailSend(r.URL.Path) }, false)
	dbExec(t, a, `UPDATE outbox SET send_at=? WHERE id=?`, time.Now().Add(-6*time.Minute).UnixMilli(), it.ID) // slept
	b.DeliverDue(ctx)                                                                                         // recovers: queued, in 2 min
	time.Sleep(200 * time.Millisecond)                                                                        // A's heartbeat after waking takes its claim back
	due(t, a, it.ID)                                                                                          // 2 minutes pass, A still uploading
	b.DeliverDue(ctx)
	close(release)
	<-aDone
	if n := e.sent("long"); n != 1 {
		t.Fatalf("Gmail sent it %d times (status %s)", n, item(t, a, it.ID).Status)
	}
}

// R3-2. A recovered send is cancelled while the sender taken for dead is
// still at it; then its send lands. The outbox says cancelled ("nothing
// was sent"); Gmail has it.
func TestEdge3CancelRecoveredThenLateSuccess(t *testing.T) {
	a, e := edgeSetup(t)
	b := openEdgeApp(t)
	ctx := context.Background()
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "late win", Body: "b"}, OriginYou)
	release, aDone := startBlocked(t, a, e, func(r *http.Request) bool { return isMailSend(r.URL.Path) }, false)
	dbExec(t, a, `UPDATE outbox SET send_at=? WHERE id=?`, time.Now().Add(-6*time.Minute).UnixMilli(), it.ID)
	b.DeliverDue(ctx) // recovered: queued, maybe_sent
	cerr := b.Cancel(it.ID)
	after := b.AfterCancel(it.ID)
	close(release)
	<-aDone
	got := item(t, a, it.ID)
	if e.sent("late win") == 1 && got.Status != store.StatusSent {
		t.Fatalf("Gmail has it; outbox %s (Cancel err %v, told %q)", got.Status, cerr, after)
	}
}

// R3-3. Chat: A taken for dead, B recovers (queued, ◷ copy); A's try then
// ends in a refusal: A paints the copy ✗ though the row waits to go again.
func TestEdge3ChatTicksAfterRecoveredRefusal(t *testing.T) {
	a, e := edgeSetup(t)
	b := openEdgeApp(t)
	ctx := context.Background()
	it, _ := a.Queue("work", "chat", store.Outgoing{Space: "spaces/dm-priya", Body: "ticks3"}, OriginYou)
	var refuse atomic.Bool
	e.g.SetFault(func(method, path string) (int, string) {
		if refuse.Load() && method == "POST" && strings.HasPrefix(path, "/chat/v1/spaces/") {
			return 400, "bad"
		}
		return 0, ""
	})
	release, aDone := startBlocked(t, a, e, isChatPost, false)
	dbExec(t, a, `UPDATE outbox SET send_at=? WHERE id=?`, time.Now().Add(-6*time.Minute).UnixMilli(), it.ID)
	b.DeliverDue(ctx)
	refuse.Store(true)
	close(release)
	<-aDone
	got := item(t, a, it.ID)
	rows := chatRows(t, a, "spaces/dm-priya", "ticks3")
	if got.Status == store.StatusQueued && len(rows) == 1 && rows[0].Ticks == store.TickFailed {
		t.Fatalf("row %s (waits to go again) but its copy shows ✗", got.Status)
	}
}

// R3-4. The flag: set by a lost answer, kept through a later 429 and a
// gave-up; Retry of a mail with a Message-ID keeps it (Sent is checked);
// a stop mid-send sets it.
func TestEdge3MaybeSentFlag(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	lostFirstMailSend(e)
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "flag", Body: "b"}, OriginYou)
	a.DeliverDue(ctx)
	if !a.Store.MaybeSent(it.ID) {
		t.Fatal("lost answer: no flag")
	}
	e.g.SetFault(func(method, path string) (int, string) {
		if method == "GET" && path == "/gmail/v1/users/me/messages" {
			return 429, "Rate Limit Exceeded"
		}
		return 0, ""
	})
	for i := 0; i < 8; i++ {
		due(t, a, it.ID)
		a.DeliverDue(ctx)
	}
	if got := item(t, a, it.ID); got.Status != store.StatusFailed || !a.Store.MaybeSent(it.ID) {
		t.Fatalf("after giving up: %+v flag %v", got, a.Store.MaybeSent(it.ID))
	}
	_ = a.Retry(it.ID)
	if !a.Store.MaybeSent(it.ID) {
		t.Fatal("Retry cleared the flag of a mail that can be checked")
	}
	e.g.SetFault(nil)
	a.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusSent || e.sent("flag") != 1 {
		t.Fatalf("%+v sent %d", got, e.sent("flag"))
	}
	// a stop mid-send
	cctx, cancel := context.WithCancel(ctx)
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if isMailSend(r.URL.Path) {
			cancel()
			time.Sleep(30 * time.Millisecond)
		}
		return false, nil
	})
	x, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "stopflag", Body: "b"}, OriginYou)
	a.DeliverDue(cctx)
	e.setHook(nil)
	if got := item(t, a, x.ID); got.Status == store.StatusQueued && !a.Store.MaybeSent(x.ID) {
		t.Fatal("stop mid-send: no flag")
	}
	// the two minutes a stopped send waits: what was on its way (it reached
	// the server: the hook saw it) lands first
	for end := time.Now().Add(5 * time.Second); e.sent("stopflag") == 0 && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	due(t, a, x.ID)
	a.DeliverDue(ctx)
	if got := item(t, a, x.ID); got.Status != store.StatusSent || e.sent("stopflag") != 1 {
		t.Fatalf("%+v sent %d", got, e.sent("stopflag"))
	}
}

// R3-5. A plain 429 (never reached Google) leaves no flag; Cancel then
// says nothing was sent, truthfully.
func TestEdge3NoFlagForRateLimit(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	e.g.SetFault(func(method, path string) (int, string) {
		if isMailSend(path) {
			return 429, "Rate Limit Exceeded"
		}
		return 0, ""
	})
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "rl", Body: "b"}, OriginYou)
	a.DeliverDue(ctx)
	if a.Store.MaybeSent(it.ID) {
		t.Fatal("flag set for a rate limit")
	}
	if err := a.Cancel(it.ID); err != nil || a.AfterCancel(it.ID) != "nothing was sent" || e.sent("rl") != 0 {
		t.Fatalf("err %v, %q", err, a.AfterCancel(it.ID))
	}
}

// R3-6. Stopped mid-send while the request is still at Gmail: the stop
// path puts it back due at once (no grace, unlike RecoverSending); the
// next start checks Sent before Gmail has finished, and sends again.
func TestEdge3StopMidSendNoGrace(t *testing.T) {
	a, e := edgeSetup(t)
	cctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	var n atomic.Int32
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if isMailSend(r.URL.Path) && n.Add(1) == 1 {
			cancel() // narada stops; Gmail is still working on it
			return false, release
		}
		return false, nil
	})
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "stop race", Body: "b"}, OriginYou)
	a.DeliverDue(cctx)
	t.Logf("after the stop: %s, send_at in %s", item(t, a, it.ID).Status, time.Until(time.UnixMilli(item(t, a, it.ID).SendAt)).Round(time.Second))
	b := openEdgeApp(t) // the next start
	b.DeliverDue(context.Background())
	close(release)
	time.Sleep(100 * time.Millisecond)
	if s := e.sent("stop race"); s != 1 {
		t.Fatalf("Gmail sent it %d times", s)
	}
}

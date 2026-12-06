package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
	"github.com/Theyashsawarkar/narada/internal/google"
	"github.com/Theyashsawarkar/narada/internal/store"
	"golang.org/x/oauth2"
)

// quickLimits makes Gmail's "rest after a rate limit" short and the pace
// unlimited for a test (the fake has no limit to protect).
func quickLimits(t *testing.T) {
	t.Helper()
	old := google.RateLimitPause
	google.RateLimitPause = 10 * time.Millisecond
	restore := google.SetPaceForTest(1e6, 1e6)
	t.Cleanup(func() { google.RateLimitPause = old; restore() })
}

func addMails(g *fake.Server, n int, start time.Time) []string {
	var ids []string
	for i := 0; i < n; i++ {
		ids = append(ids, g.AddMail(fake.Message{From: "Bulk <bulk@example.com>", To: "you@example.com", Subject: fmt.Sprintf("mail %02d", i),
			Body: "hello", Labels: []string{"INBOX", "UNREAD"}, Date: start.Add(time.Duration(i) * time.Minute)}))
	}
	return ids
}

func countRequests(g *fake.Server, f func(string) bool) int {
	n := 0
	for _, r := range g.RequestsSnapshot() {
		if f(r) {
			n++
		}
	}
	return n
}

func threadGets(r string) bool { return strings.HasPrefix(r, "GET /gmail/v1/users/me/threads/") }

func gmailLabels(g *fake.Server, thread string) []string { return g.ThreadLabels(thread) }

// The bug that stopped mail for a week: a rate limit halfway through a
// sync threw the whole sync away (the history id stayed put), so every
// sync started over on the same old threads and never got to new mail.
func TestSyncKeepsProgressThroughRateLimits(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	if _, errs := a.SyncAll(ctx); len(errs) > 0 {
		t.Fatal(errs)
	}
	ids := addMails(g, 30, time.Now().Add(-time.Hour))
	var gets atomic.Int32
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasPrefix(path, "/gmail/v1/users/me/threads/") && method == "GET" && gets.Add(1) > 8 {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	// progress was made: not an error, nothing red on the screen
	if _, err := a.SyncMail(ctx, "work"); err != nil {
		t.Fatalf("a rate-limited sync that made progress is not an error: %v", err)
	}
	acc, _ := a.Store.Account("work")
	if acc.LastError != "" || acc.MailProgress == 0 {
		t.Fatalf("account after a slowed-down sync: %+v", acc)
	}
	left := a.Store.PendingCount("work")
	if left == 0 || left >= 30 {
		t.Fatalf("pending after a cut-short sync: %d (want some fetched, the rest kept)", left)
	}
	if !a.Store.HasThread("work", ids[29]) || a.Store.HasThread("work", ids[0]) {
		t.Fatalf("newest first: newest here=%v oldest here=%v", a.Store.HasThread("work", ids[29]), a.Store.HasThread("work", ids[0]))
	}
	// the next sync goes on from there: only the threads still pending,
	// never one already here (a request the first sync gave up on may
	// still reach the fake late: it is for a pending thread too)
	g.SetFault(nil)
	pending := map[string]bool{}
	for _, p := range mustPending(t, a, "work") {
		pending[p] = true
	}
	before := len(g.RequestsSnapshot())
	if _, err := a.SyncMail(ctx, "work"); err != nil {
		t.Fatal(err)
	}
	fetched := map[string]bool{}
	for _, r := range g.RequestsSnapshot()[before:] {
		if id, ok := strings.CutPrefix(r, "GET /gmail/v1/users/me/threads/"); ok {
			if !pending[id] {
				t.Fatalf("second sync fetched %s, which was already here", id)
			}
			fetched[id] = true
		}
	}
	if len(fetched) != left {
		t.Fatalf("second sync fetched %d of the %d threads left", len(fetched), left)
	}
	for _, id := range ids {
		if !a.Store.HasThread("work", id) {
			t.Fatalf("thread %s never arrived", id)
		}
	}
	if n := a.Store.PendingCount("work"); n != 0 {
		t.Fatalf("pending after a full sync: %d", n)
	}
}

// A sync refused before it got anything says so (the screen shows why).
func TestSyncWithNoProgressReportsTheLimit(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	addMails(g, 5, time.Now().Add(-time.Hour))
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasPrefix(path, "/gmail/v1/users/me/threads/") && method == "GET" {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	_, err := a.SyncMail(ctx, "work")
	if !google.IsRateLimit(err) {
		t.Fatalf("want the rate limit, got %v", err)
	}
	// a passing reason: mail waits, it isn't broken (no error, nothing red)
	acc, _ := a.Store.Account("work")
	if acc.LastError != "" || acc.MailWait != "Gmail asked narada to slow down" {
		t.Fatalf("error %q, wait %q: want no error and the wait in plain words", acc.LastError, acc.MailWait)
	}
}

// A thread that can't be downloaded for a reason that isn't passing is
// set aside after a few tries; it never blocks the queue for good.
func TestBrokenThreadIsSetAside(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	ids := addMails(g, 3, time.Now().Add(-time.Hour))
	bad := ids[1]
	g.SetFault(func(method, path string) (int, string) {
		if path == "/gmail/v1/users/me/threads/"+bad && method == "GET" {
			return 400, "Bad Request"
		}
		return 0, ""
	})
	for i := 0; i < 6; i++ {
		_, _ = a.SyncMail(ctx, "work")
	}
	if a.Store.PendingCount("work") != 0 {
		t.Fatalf("the broken thread still blocks the queue: %d pending", a.Store.PendingCount("work"))
	}
	if !a.Store.HasThread("work", ids[0]) || !a.Store.HasThread("work", ids[2]) {
		t.Fatal("the good threads never arrived")
	}
}

// Marking many threads read goes in batches, and a batch Gmail refuses as
// too big is cut in half and sent again, until it all goes.
func TestMarkManyReadInBatches(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 40, time.Now().Add(-2*time.Hour))
	if _, errs := a.SyncAll(ctx); len(errs) > 0 {
		t.Fatal(errs)
	}
	g.SetMaxBatch(7) // Gmail takes fewer than narada tries first
	if err := a.ModifyMany(ctx, "work", ids, nil, []string{"UNREAD"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if slices.Contains(gmailLabels(g, id), "UNREAD") {
			t.Fatalf("%s still unread at Gmail", id)
		}
	}
	batches := countRequests(g, func(r string) bool { return strings.HasSuffix(r, "/batchModify") })
	singles := countRequests(g, func(r string) bool { return strings.HasSuffix(r, "/modify") })
	if singles != 0 || batches < 6 || batches > 14 {
		t.Fatalf("batchModify calls %d, single modifies %d: want ~6 batches of ≤7 (after a few refused), none one by one", batches, singles)
	}
	acts, _ := a.Store.MailActions()
	if len(acts) != 1 || acts[0].State != store.ActionDone || acts[0].DoneCount != 40 {
		t.Fatalf("action: %+v", acts)
	}
}

// A thread whose local copy is behind Gmail (still to download) is never
// batched: a batch only reaches the messages narada knows of.
func TestThreadsBehindGmailAreNotBatched(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 5, time.Now().Add(-2*time.Hour))
	a.SyncAll(ctx)
	_ = a.Store.AddPending("work", []string{ids[2]}, false)
	if err := a.ModifyMany(ctx, "work", ids, nil, []string{"INBOX"}); err != nil {
		t.Fatal(err)
	}
	if n := countRequests(g, func(r string) bool { return r == "POST /gmail/v1/users/me/threads/"+ids[2]+"/modify" }); n != 1 {
		t.Fatalf("the thread behind Gmail went %d times by itself, want once", n)
	}
}

// A change Gmail can't take now is kept, shown done here, and goes by
// itself later; a sync meanwhile doesn't undo it on the screen.
func TestChangeWaitsInQueueAndGoesLater(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	if _, errs := a.SyncAll(ctx); len(errs) > 0 {
		t.Fatal(errs)
	}
	var limit atomic.Bool
	limit.Store(true)
	g.SetFault(func(method, path string) (int, string) {
		if limit.Load() && strings.HasSuffix(path, "/modify") {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	err := a.MarkRead(ctx, "work", "t-priya", true)
	if !IsQueued(err) {
		t.Fatalf("want a queued change, got %v", err)
	}
	if th, _ := a.Store.Thread("work", "t-priya"); th.Unread() {
		t.Fatal("not read here at once")
	}
	// a sync of the thread (still unread at Gmail) keeps it read here
	g.AddMail(fake.Message{ThreadID: "t-priya", From: "Priya <priya.k@example.com>", Subject: "Re: Release cut on Thursday?", Body: "and one more", Labels: []string{"INBOX", "UNREAD"}})
	_, _ = a.SyncMail(ctx, "work")
	if th, _ := a.Store.Thread("work", "t-priya"); th.Unread() {
		t.Fatal("a sync undid a queued change on the screen")
	}
	acts, _ := a.Store.MailActions()
	if len(acts) != 1 || acts[0].State != store.ActionQueued || acts[0].NextAt <= time.Now().UnixMilli() || acts[0].Attempts == 0 {
		t.Fatalf("queued action: %+v", acts)
	}
	// Gmail is fine again: when its turn comes, it goes
	limit.Store(false)
	_ = a.Store.DeferMailAction(acts[0].ID, 0)
	a.flushMailActions(ctx)
	acts, _ = a.Store.MailActions()
	if acts[0].State != store.ActionDone {
		t.Fatalf("after Gmail came back: %+v", acts[0])
	}
	if slices.Contains(gmailLabels(g, "t-priya"), "UNREAD") {
		t.Fatal("still unread at Gmail")
	}
}

// An undo of a change still waiting for Gmail goes after it, never before:
// the thread ends where the user left it.
func TestUndoIsNeverOvertaken(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasSuffix(path, "/modify") {
			return 503, "backend error"
		}
		return 0, ""
	})
	if err := a.Archive(ctx, "work", "t-ci"); !IsQueued(err) {
		t.Fatalf("archive: %v", err)
	}
	// the first try counted: the undo queues behind it, never ahead
	err := a.Unarchive(ctx, "work", "t-ci")
	if !IsQueued(err) {
		t.Fatalf("unarchive behind a queued archive: %v", err)
	}
	g.SetFault(nil)
	acts, _ := a.Store.MailActions()
	for _, x := range acts {
		_ = a.Store.DeferMailAction(x.ID, 0)
	}
	a.flushMailActions(ctx)
	a.flushMailActions(ctx)
	if !slices.Contains(gmailLabels(g, "t-ci"), "INBOX") {
		t.Fatal("the archive overtook its undo: not in the inbox at Gmail")
	}
	if th, _ := a.Store.Thread("work", "t-ci"); !th.Has("INBOX") {
		t.Fatal("not in the inbox here")
	}
}

// A refusal for good is put back exactly as it was, kept as failed with
// Gmail's reason, said to the caller, and doesn't stop the other threads.
func TestRefusedChangeIsPutBackAndKept(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 5, time.Now().Add(-time.Hour))
	if _, errs := a.SyncAll(ctx); len(errs) > 0 {
		t.Fatal(errs)
	}
	bad := ids[2]
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasSuffix(path, "/batchModify") || strings.Contains(path, "/threads/"+bad+"/modify") {
			return 400, "Invalid label: Label_9"
		}
		return 0, ""
	})
	err := a.ModifyMany(ctx, "work", ids, []string{"Label_9"}, nil)
	var r *RefusedError
	if !errors.As(err, &r) || r.N != 1 || !strings.Contains(r.Why, "Invalid label") {
		t.Fatalf("want one thread refused, got %v", err)
	}
	if th, _ := a.Store.Thread("work", bad); th.Has("Label_9") || !th.Unread() {
		t.Fatalf("refused thread not put back as it was: %v", th.Labels)
	}
	if th, _ := a.Store.Thread("work", ids[0]); !th.Has("Label_9") {
		t.Fatal("the others lost the change")
	}
	_, failed := a.Store.MailActionCounts("work")
	if failed != 1 {
		t.Fatalf("refused changes: %d", failed)
	}
}

// A refusal of the account (403: no permission) fails the change once,
// not once per thread.
func TestAccountRefusalFailsOnce(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 8, time.Now().Add(-time.Hour))
	a.SyncAll(ctx)
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasSuffix(path, "/batchModify") || strings.HasSuffix(path, "/modify") {
			return 403, "Insufficient Permission"
		}
		return 0, ""
	})
	err := a.ModifyMany(ctx, "work", ids, nil, []string{"INBOX"})
	var r *RefusedError
	if !errors.As(err, &r) || r.N != 8 {
		t.Fatalf("want all 8 refused at once, got %v", err)
	}
	if calls := countRequests(g, func(r string) bool { return strings.HasSuffix(r, "modify") || strings.HasSuffix(r, "Modify") }); calls != 1 {
		t.Fatalf("%d calls for one account-wide refusal", calls)
	}
	if _, failed := a.Store.MailActionCounts("work"); failed != 1 {
		t.Fatalf("one refused change, not %d", failed)
	}
}

// Cancel takes back only what hasn't gone; a change being sent can't be.
func TestCancelOnlyWhatWaits(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasSuffix(path, "/modify") {
			return 503, "backend error"
		}
		return 0, ""
	})
	_ = a.Archive(ctx, "work", "t-ci")
	acts, _ := a.Store.MailActions()
	id := acts[0].ID
	token, ok, _ := a.Store.ClaimMailAction(id)
	if !ok {
		t.Fatal("claim")
	}
	if err := a.CancelMailChange(id); err == nil {
		t.Fatal("a change being sent was cancelled")
	}
	// another process taking over a dead one's change: the old owner's
	// saves no longer land
	_, _ = a.Store.SaveMailAction(store.MailAction{ID: id, State: store.ActionQueued, Threads: []string{"t-ci"}}, token)
	if err := a.CancelMailChange(id); err != nil {
		t.Fatalf("cancel a waiting change: %v", err)
	}
	if th, _ := a.Store.Thread("work", "t-ci"); !th.Has("INBOX") {
		t.Fatal("a cancelled archive should be back in the inbox here")
	}
	if _, owned := a.Store.SaveMailAction(store.MailAction{ID: id, State: store.ActionDone}, token); owned {
		t.Fatal("a save landed on a change that isn't ours any more")
	}
}

// Threads picked from several accounts each go to their own account, and
// one account's refusal doesn't stop the other's.
func TestCrossAccountChanges(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	// a second account on the same fake, with a thread of its own
	_ = a.Store.AddAccount(store.Account{Name: "home", Email: "you@example.com"})
	_ = a.Store.PutThread("home", store.Thread{Account: "home", ID: "t-home", Labels: []string{"INBOX"}}, nil)
	g.SetFault(func(method, path string) (int, string) {
		if strings.Contains(path, "/threads/t-home/") {
			return 400, "Invalid thread"
		}
		return 0, ""
	})
	err := a.MailVerbIDs(ctx, "archive", []string{"t-ci", "t-home"})
	var r *RefusedError
	if !errors.As(err, &r) || r.N != 1 {
		t.Fatalf("want home's thread refused, work's done: %v", err)
	}
	if slices.Contains(gmailLabels(g, "t-ci"), "INBOX") {
		t.Fatal("work's thread never archived (stopped by the other account)")
	}
	acts, _ := a.Store.MailActions()
	for _, x := range acts {
		if slices.Contains(x.Threads, "t-home") && x.Account != "home" {
			t.Fatalf("home's thread went to %s", x.Account)
		}
	}
}

// A send that fails for a passing reason goes again by itself; one Gmail
// refuses for good fails at once.
func TestSendRetriesPassingFailures(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	var down atomic.Bool
	down.Store(true)
	g.SetFault(func(method, path string) (int, string) {
		if down.Load() && strings.HasSuffix(path, "/messages/send") {
			return 503, "backend error"
		}
		return 0, ""
	})
	it, err := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "hi", Body: "b"}, OriginYou)
	if err != nil {
		t.Fatal(err)
	}
	if done := a.DeliverDue(ctx); len(done) != 0 {
		t.Fatalf("a send that goes again isn't done: %+v", done)
	}
	got, _ := a.Store.OutboxItem(it.ID)
	if got.Status != store.StatusQueued || got.SendAt <= time.Now().UnixMilli() || a.Store.OutboxAttempts(it.ID) != 1 ||
		!strings.Contains(got.Error, "trying again") {
		t.Fatalf("after a 503: %+v tries=%d", got, a.Store.OutboxAttempts(it.ID))
	}
	down.Store(false)
	_, _ = a.Store.Reschedule(it.ID, got.Out, time.Now().UnixMilli())
	a.DeliverDue(ctx)
	got, _ = a.Store.OutboxItem(it.ID)
	if got.Status != store.StatusSent || len(g.Sent) != 1 {
		t.Fatalf("second try: %+v sent=%d", got, len(g.Sent))
	}
	// a refusal for good: no retry
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasSuffix(path, "/messages/send") {
			return 400, "Invalid To header"
		}
		return 0, ""
	})
	it, _ = a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "hi", Body: "b"}, OriginYou)
	a.DeliverDue(ctx)
	got, _ = a.Store.OutboxItem(it.ID)
	if got.Status != store.StatusFailed {
		t.Fatalf("a 400 should fail at once: %+v", got)
	}
}

// lostAnswerServer: Gmail sends the first mail, and its answer is lost.
func lostAnswerServer(t *testing.T) (*App, *fake.Server) {
	t.Helper()
	g := fake.New()
	g.Seed()
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/messages/send") {
			lost := false
			once.Do(func() { lost = true })
			if lost {
				g.ServeHTTP(httptest.NewRecorder(), r) // Gmail sent it…
				w.WriteHeader(502)                     // …and the answer never came
				return
			}
		}
		g.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("NARADA_GOOGLE_URL", srv.URL)
	t.Setenv("NARADA_HOME", t.TempDir())
	a, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	a.Config.UndoSeconds = 0
	_ = a.Store.AddAccount(store.Account{Name: "work", Chat: true})
	a.SyncAll(context.Background())
	return a, g
}

// A send whose answer was lost (it reached Gmail, then the connection
// dropped) is not sent twice: the retry finds it in Sent.
func TestLostAnswerIsNotSentTwice(t *testing.T) {
	quickLimits(t)
	a, g := lostAnswerServer(t)
	ctx := context.Background()
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "once", Body: "only once"}, OriginYou)
	a.DeliverDue(ctx)
	got, _ := a.Store.OutboxItem(it.ID)
	if got.Status != store.StatusQueued {
		t.Fatalf("after the lost answer: %+v", got)
	}
	_, _ = a.Store.Reschedule(it.ID, got.Out, time.Now().UnixMilli())
	a.DeliverDue(ctx)
	got, _ = a.Store.OutboxItem(it.ID)
	if got.Status != store.StatusSent || len(g.Sent) != 1 {
		t.Fatalf("sent %d times, status %s: want once, sent", len(g.Sent), got.Status)
	}
}

// The same when the retry is one the user asked for after a crash left it
// "sending": the count says nothing, the Message-ID does.
func TestManualRetryAfterCrashIsNotSentTwice(t *testing.T) {
	quickLimits(t)
	a, g := lostAnswerServer(t)
	ctx := context.Background()
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "once", Body: "only once"}, OriginYou)
	a.DeliverDue(ctx) // sent at Gmail, answer lost: queued with a try counted
	// as if that try had died instead: back to failed, and the user
	// retries it (which starts the count of tries over)
	_, _ = a.Store.Transition(it.ID, store.StatusQueued, store.StatusFailed, 0)
	if err := a.Retry(it.ID); err != nil {
		t.Fatal(err)
	}
	a.DeliverDue(ctx)
	got, _ := a.Store.OutboxItem(it.ID)
	if got.Status != store.StatusSent || len(g.Sent) != 1 {
		t.Fatalf("sent %d times, status %s: want once, sent", len(g.Sent), got.Status)
	}
}

// Error words: what is passing, what needs signing in, what is too big.
func TestErrorKinds(t *testing.T) {
	limit := &google.APIError{Status: 403, Message: fake.RateLimit}
	for _, c := range []struct {
		err                        error
		rate, transient, auth, big bool
	}{
		{limit, true, true, false, false},
		{&google.APIError{Status: 429, Message: "x"}, true, true, false, false},
		{&google.APIError{Status: 503, Message: "backend"}, false, true, false, false},
		{&google.APIError{Status: 401, Message: "x"}, false, false, true, false},
		{&google.APIError{Status: 403, Message: "Insufficient Permission"}, false, false, false, false},
		{&google.APIError{Status: 400, Message: "Too many ids"}, false, false, false, true},
		{fmt.Errorf("Get x: %w", errors.New(`oauth2: "invalid_grant" "Token has been expired or revoked."`)), false, false, true, false},
		{context.DeadlineExceeded, false, true, false, false},
		{context.Canceled, false, false, false, false},
		// Google's sign-in server down for a moment while renewing the token
		{fmt.Errorf("Get x: %w", &oauth2.RetrieveError{Response: &http.Response{StatusCode: 503}, ErrorCode: "temporarily_unavailable"}), false, true, false, false},
		{fmt.Errorf("Get x: %w", &oauth2.RetrieveError{Response: &http.Response{StatusCode: 400}, ErrorCode: "invalid_grant"}), false, false, true, false},
	} {
		if google.IsRateLimit(c.err) != c.rate || google.IsTransient(c.err) != c.transient || google.IsAuthExpired(c.err) != c.auth || google.IsTooBig(c.err) != c.big {
			t.Errorf("%v: rate=%v transient=%v auth=%v big=%v", c.err, google.IsRateLimit(c.err), google.IsTransient(c.err), google.IsAuthExpired(c.err), google.IsTooBig(c.err))
		}
	}
	if !strings.Contains(google.Explain(&google.APIError{Status: 401}), "narada auth add") {
		t.Error("an expired sign-in should say how to sign in again")
	}
}

// The deliverer wakes by itself when a waiting change's turn comes.
func TestDelivererWakesForAWaitingChange(t *testing.T) {
	quickLimits(t)
	old := actionBackoffFirst
	actionBackoffFirst = 300 * time.Millisecond
	t.Cleanup(func() { actionBackoffFirst = old })
	a, g := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.SyncAll(ctx)
	var down atomic.Bool
	down.Store(true)
	g.SetFault(func(method, path string) (int, string) {
		if down.Load() && strings.HasSuffix(path, "/modify") {
			return 503, "backend error"
		}
		return 0, ""
	})
	_ = a.Archive(ctx, "work", "t-ci")
	down.Store(false)
	go a.RunDeliverer(ctx, nil)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !slices.Contains(gmailLabels(g, "t-ci"), "INBOX") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the waiting change never went by itself")
}

// A change waiting for a later time doesn't keep the deliverer busy: it
// sleeps until then (no spinning).
func TestWaitingChangeDoesNotSpin(t *testing.T) {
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
	_ = a.Archive(ctx, "work", "t-ci")
	acts, _ := a.Store.MailActions()
	_ = a.Store.DeferMailAction(acts[0].ID, time.Now().Add(time.Hour).UnixMilli())
	before := a.DeliverRuns()
	go a.RunDeliverer(ctx, nil)
	time.Sleep(time.Second)
	if runs := a.DeliverRuns() - before; runs > 3 {
		t.Fatalf("the deliverer ran %d times in a second with nothing due", runs)
	}
}

// Downloads stopped because Gmail said "too fast" are not the threads'
// fault: no thread is ever set aside for it, however long it lasts.
func TestRateLimitsNeverSetThreadsAside(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	addMails(g, 40, time.Now().Add(-time.Hour))
	var n atomic.Int32
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasPrefix(path, "/gmail/v1/users/me/threads/") && method == "GET" && n.Add(1)%3 == 0 {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	for i := 0; i < 8; i++ {
		_, _ = a.SyncMail(ctx, "work")
	}
	if n := a.Store.SetAside("work"); n != 0 {
		t.Fatalf("%d threads set aside for rate limits", n)
	}
}

func mustPending(t *testing.T, a *App, account string) []string {
	t.Helper()
	ps, err := a.Store.Pending(account, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, p := range ps {
		ids = append(ids, p.ID)
	}
	return ids
}

// Label changes in Gmail's feed (narada's own, or yours from the phone)
// are laid straight on the local copy: marking 40 threads read and syncing
// downloads none of them again.
func TestLabelChangesNeedNoDownload(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 40, time.Now().Add(-time.Hour))
	a.SyncAll(ctx)
	if err := a.ModifyMany(ctx, "work", ids, nil, []string{"UNREAD"}); err != nil {
		t.Fatal(err)
	}
	// and one starred elsewhere (the phone)
	g.SetFault(nil)
	before := countRequests(g, threadGets)
	if _, err := a.SyncMail(ctx, "work"); err != nil {
		t.Fatal(err)
	}
	if n := countRequests(g, threadGets) - before; n != 0 {
		t.Fatalf("the sync downloaded %d threads for label changes it knew", n)
	}
	for _, id := range ids {
		if th, _ := a.Store.Thread("work", id); th.Unread() {
			t.Fatalf("%s unread here after the sync", id)
		}
	}
	if a.Store.PendingCount("work") != 0 {
		t.Fatalf("%d queued to download", a.Store.PendingCount("work"))
	}
}

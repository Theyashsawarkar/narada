package app

import (
	"context"
	"database/sql"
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
	"github.com/Theyashsawarkar/narada/internal/store"
)

// ---------------------------------------------------------------- helpers

func zzDB(t *testing.T, a *App) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+a.Paths.DB()+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func zzAllDue(a *App) {
	acts, _ := a.Store.MailActions()
	for _, x := range acts {
		_ = a.Store.DeferMailAction(x.ID, 0)
	}
}

// zzDrain flushes until nothing is queued (or n rounds).
func zzDrain(a *App, n int) {
	for i := 0; i < n; i++ {
		zzAllDue(a)
		a.flushMailActions(context.Background())
		if q, _ := a.Store.MailActionCounts(""); q == 0 {
			return
		}
	}
}

func zzDown(g *fake.Server, on *atomic.Bool) {
	g.SetFault(func(method, path string) (int, string) {
		if on.Load() && (strings.HasSuffix(path, "/modify") || strings.HasSuffix(path, "/batchModify") ||
			strings.HasSuffix(path, "/trash") || strings.HasSuffix(path, "/untrash")) {
			return 503, "backend error"
		}
		return 0, ""
	})
}

func zzStates(a *App) string {
	acts, _ := a.Store.MailActions()
	var b strings.Builder
	for _, x := range acts {
		fmt.Fprintf(&b, "#%d %s %s +%v -%v th=%v att=%d err=%q; ", x.ID, x.State, x.Op, x.Add, x.Remove, x.Threads, x.Attempts, x.Error)
	}
	return b.String()
}

func zzLocal(t *testing.T, a *App, acc, id string) []string {
	th, err := a.Store.Thread(acc, id)
	if err != nil {
		t.Fatalf("thread %s/%s: %v", acc, id, err)
	}
	return th.Labels
}

// ---------------------------------------------------- 1. undo of a no-op

// "read" on a thread that is already read is a no-op; "unread" right
// after it is then seen as its exact inverse and both are dropped, so
// Gmail never hears "unread": the user's last word is lost (and the next
// sync flips the thread back to read here).
func TestZZUndoOfANoOpIsLost(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 2, time.Now().Add(-time.Hour))
	if _, errs := a.SyncAll(ctx); len(errs) > 0 {
		t.Fatal(errs)
	}
	t1, t2 := ids[0], ids[1]
	if err := a.MarkRead(ctx, "work", t2, true); err != nil { // t2 is read, here and at Gmail
		t.Fatal(err)
	}
	var down atomic.Bool
	down.Store(true)
	zzDown(g, &down)
	// an earlier change to both, tried once (Gmail down)
	if err := a.ModifyMany(ctx, "work", []string{t1, t2}, []string{"STARRED"}, nil); !IsQueued(err) {
		t.Fatalf("star: %v", err)
	}
	// "read" both: waits behind the star, never tried
	if err := a.MailVerbIDs(ctx, "read", []string{t1, t2}); !IsQueued(err) {
		t.Fatalf("read: %v", err)
	}
	// "unread" both: the user's last word
	errUnread := a.MailVerbIDs(ctx, "unread", []string{t1, t2})
	down.Store(false)
	zzDrain(a, 5)
	a.bg.Wait()
	if !slices.Contains(gmailLabels(g, t2), "UNREAD") {
		t.Errorf("Gmail: %s is read, but the user last asked for unread (unread returned %v; queue: %s)", t2, errUnread, zzStates(a))
	}
	_, _ = a.SyncMail(ctx, "work")
	if !slices.Contains(zzLocal(t, a, "work", t2), "UNREAD") {
		t.Errorf("here after a sync: %s flipped back to read: %v", t2, zzLocal(t, a, "work", t2))
	}
}

// The same with trash: trashing an archived thread, then untrashing it
// (untrash adds INBOX), drops both; Gmail keeps it archived while this
// copy shows it in the inbox.
func TestZZUntrashOfArchivedThreadDropped(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 1, time.Now().Add(-time.Hour))
	a.SyncAll(ctx)
	th := ids[0]
	if err := a.Archive(ctx, "work", th); err != nil {
		t.Fatal(err)
	}
	var down atomic.Bool
	down.Store(true)
	zzDown(g, &down)
	_ = a.Star(ctx, "work", th, true)  // tried once, queued
	_ = a.Trash(ctx, "work", th)       // behind it, never tried
	errU := a.Untrash(ctx, "work", th) // "exact inverse": dropped
	local := zzLocal(t, a, "work", th) // what the screen shows now
	down.Store(false)
	zzDrain(a, 5)
	a.bg.Wait()
	gm := gmailLabels(g, th)
	if slices.Contains(local, "INBOX") != slices.Contains(gm, "INBOX") {
		t.Errorf("after untrash (%v): here %v, Gmail %v: they disagree on INBOX (queue: %s)", errU, local, gm, zzStates(a))
	}
}

// ------------------------------------------- 2. long chain, Gmail down

func TestZZChainArchiveUndoRedoUndo(t *testing.T) {
	for _, steps := range []int{2, 3, 4, 5, 6} {
		t.Run(fmt.Sprint(steps), func(t *testing.T) {
			quickLimits(t)
			a, g := setup(t)
			ctx := context.Background()
			a.SyncAll(ctx)
			var down atomic.Bool
			down.Store(true)
			zzDown(g, &down)
			var errs []error
			for i := 0; i < steps; i++ {
				var err error
				if i%2 == 0 {
					err = a.Archive(ctx, "work", "t-ci")
				} else {
					err = a.Unarchive(ctx, "work", "t-ci")
				}
				errs = append(errs, err)
			}
			wantInbox := steps%2 == 0
			// every answer while Gmail is down says "queued", never nil
			for i, err := range errs {
				if err == nil {
					q, _ := a.Store.MailActionCounts("work")
					t.Errorf("step %d returned nil (Gmail has it all) while Gmail is down and %d threads still wait: %s", i+1, q, zzStates(a))
				}
			}
			if got := slices.Contains(zzLocal(t, a, "work", "t-ci"), "INBOX"); got != wantInbox {
				t.Errorf("here while down: inbox=%v want %v", got, wantInbox)
			}
			down.Store(false)
			zzDrain(a, 10)
			a.bg.Wait()
			if got := slices.Contains(gmailLabels(g, "t-ci"), "INBOX"); got != wantInbox {
				t.Errorf("Gmail at the end: inbox=%v, want %v (%s)", got, wantInbox, zzStates(a))
			}
			_, _ = a.SyncMail(ctx, "work")
			if got := slices.Contains(zzLocal(t, a, "work", "t-ci"), "INBOX"); got != wantInbox {
				t.Errorf("here at the end: inbox=%v, want %v", got, wantInbox)
			}
			if q, f := a.Store.MailActionCounts("work"); q != 0 || f != 0 {
				t.Errorf("left: queued %d failed %d: %s", q, f, zzStates(a))
			}
		})
	}
}

// ------------------------------------------------- 3. cancel, every state

func TestZZCancelEveryState(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 2, time.Now().Add(-time.Hour))
	a.SyncAll(ctx)
	// done
	if err := a.Archive(ctx, "work", "t-ci"); err != nil {
		t.Fatal(err)
	}
	acts, _ := a.Store.MailActions()
	if err := a.CancelMailChange(acts[0].ID); err == nil || !strings.Contains(err.Error(), "already reached") {
		t.Errorf("cancel done: %v", err)
	}
	// partly done, then queued: only the rest is put back
	g.SetFault(func(m, p string) (int, string) {
		if strings.Contains(p, "/threads/"+ids[1]+"/modify") {
			return 503, "backend error"
		}
		return 0, ""
	})
	if err := a.MailVerb(ctx, "work", "archive", ids); !IsQueued(err) {
		t.Fatalf("partial: %v", err)
	}
	acts, _ = a.Store.MailActions()
	q := acts[0]
	if q.State != store.ActionQueued || len(q.Threads) != 1 || q.DoneCount != 1 {
		t.Fatalf("partial action: %+v", q)
	}
	if err := a.CancelMailChange(q.ID); err != nil {
		t.Errorf("cancel queued: %v", err)
	}
	a.bg.Wait()
	if !slices.Contains(zzLocal(t, a, "work", ids[1]), "INBOX") || slices.Contains(zzLocal(t, a, "work", ids[0]), "INBOX") {
		t.Errorf("after cancel: %v %v", zzLocal(t, a, "work", ids[0]), zzLocal(t, a, "work", ids[1]))
	}
	// failed: cancel drops it, local stays put back
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/modify") {
			return 400, "Invalid label: Label_9"
		}
		return 0, ""
	})
	var r *RefusedError
	if err := a.Modify(ctx, "work", "t-priya", []string{"Label_9"}, nil); !errors.As(err, &r) {
		t.Fatalf("refused: %v", err)
	}
	acts, _ = a.Store.MailActions()
	var fid int64
	for _, x := range acts {
		if x.State == store.ActionFailed {
			fid = x.ID
		}
	}
	if err := a.CancelMailChange(fid); err != nil {
		t.Errorf("cancel failed: %v", err)
	}
	if _, f := a.Store.MailActionCounts("work"); f != 0 {
		t.Errorf("failed left after cancel: %d", f)
	}
	// running: refused
	g.SetFault(nil)
	id, _ := a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: []string{"t-priya"}, Add: []string{"STARRED"}})
	if _, ok, _ := a.Store.ClaimMailAction(id); !ok {
		t.Fatal("claim")
	}
	if err := a.CancelMailChange(id); err == nil || !strings.Contains(err.Error(), "right now") {
		t.Errorf("cancel running: %v", err)
	}
	// unknown id
	if err := a.CancelMailChange(99999); err == nil {
		t.Error("cancel of an unknown id said ok")
	}
}

// Cancelling a queued change puts its threads back as they were before
// it, wiping out a later change still queued behind it (the star): the
// screen shows the thread unstarred while the star waits to go.
func TestZZCancelKeepsLaterQueuedChangesOnScreen(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	g.SetFault(func(m, p string) (int, string) { // Gmail down for everything
		if strings.HasPrefix(p, "/gmail/") {
			return 503, "backend error"
		}
		return 0, ""
	})
	_ = a.Archive(ctx, "work", "t-ci")
	if err := a.Star(ctx, "work", "t-ci", true); !IsQueued(err) {
		t.Fatal(err)
	}
	acts, _ := a.Store.MailActions()
	var archiveID int64
	for _, x := range acts {
		if len(x.Remove) == 1 && x.Remove[0] == "INBOX" {
			archiveID = x.ID
		}
	}
	if err := a.CancelMailChange(archiveID); err != nil {
		t.Fatal(err)
	}
	a.bg.Wait()
	if l := zzLocal(t, a, "work", "t-ci"); !slices.Contains(l, "STARRED") {
		t.Errorf("after cancelling the archive, the queued star is gone from the screen: %v (queue: %s)", l, zzStates(a))
	}
}

// ---------------------------------------- 4. MaxBatch=1, some refused

func TestZZMaxBatchOneSomeRefused(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 7, time.Now().Add(-time.Hour))
	a.SyncAll(ctx)
	g.SetMaxBatch(1)
	bad := map[string]bool{ids[1]: true, ids[4]: true}
	g.SetFault(func(m, p string) (int, string) {
		for b := range bad {
			if strings.Contains(p, "/threads/"+b+"/modify") {
				return 400, "Invalid label: Label_9"
			}
		}
		return 0, ""
	})
	err := a.ModifyMany(ctx, "work", ids, []string{"Label_9"}, []string{"UNREAD"})
	var r *RefusedError
	if !errors.As(err, &r) || r.N != 2 || r.Queued != 0 {
		t.Fatalf("want 2 refused, 0 queued: %v (%s)", err, zzStates(a))
	}
	for _, id := range ids {
		gm := gmailLabels(g, id)
		if bad[id] {
			if slices.Contains(gm, "Label_9") || !slices.Contains(zzLocal(t, a, "work", id), "UNREAD") || slices.Contains(zzLocal(t, a, "work", id), "Label_9") {
				t.Errorf("bad %s: gmail %v local %v", id, gm, zzLocal(t, a, "work", id))
			}
		} else if !slices.Contains(gm, "Label_9") || slices.Contains(gm, "UNREAD") {
			t.Errorf("good %s at Gmail: %v", id, gm)
		}
	}
	if _, f := a.Store.MailActionCounts("work"); f != 1 {
		t.Errorf("failed rows %d, want 1 (one reason): %s", f, zzStates(a))
	}
}

// --------------------------- 5. no local messages, pending, huge threads

func TestZZOddThreads(t *testing.T) {
	quickLimits(t)
	old := batchIDs
	batchIDs = 50
	t.Cleanup(func() { batchIDs = old })
	a, g := setup(t)
	ctx := context.Background()
	small := addMails(g, 4, time.Now().Add(-3*time.Hour))
	// a thread with 120 messages (bigger than a batch of 50)
	big := g.AddMail(fake.Message{From: "x <x@example.com>", Subject: "big", Body: "b", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now().Add(-2 * time.Hour)})
	var bigTID string
	for _, m := range g.Messages {
		if m.ID == big {
			bigTID = m.ThreadID
		}
	}
	for i := 0; i < 119; i++ {
		g.AddMail(fake.Message{ThreadID: bigTID, From: "x <x@example.com>", Subject: "big", Body: "b", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now().Add(-2*time.Hour + time.Duration(i)*time.Second)})
	}
	if _, errs := a.SyncAll(ctx); len(errs) > 0 {
		t.Fatal(errs)
	}
	// a thread at Gmail with no local copy at all, and one behind Gmail
	notHere := g.AddMail(fake.Message{From: "y <y@example.com>", Subject: "new", Body: "b", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	var notHereT string
	for _, m := range g.Messages {
		if m.ID == notHere {
			notHereT = m.ThreadID
		}
	}
	_ = a.Store.AddPending("work", []string{small[2]}, false)
	all := []string{small[0], small[1], bigTID, notHereT, small[2], small[3]}
	if err := a.ModifyMany(ctx, "work", all, nil, []string{"UNREAD"}); err != nil {
		t.Fatalf("%v (%s)", err, zzStates(a))
	}
	for _, id := range all {
		if slices.Contains(gmailLabels(g, id), "UNREAD") {
			t.Errorf("%s still has unread messages at Gmail", id)
		}
	}
	if q, f := a.Store.MailActionCounts("work"); q+f != 0 {
		t.Errorf("left: %s", zzStates(a))
	}
}

// A thread that got a new message since the last sync (Gmail's change
// feed not read yet) is batched by its known messages only: archiving 3+
// threads leaves the new message in the inbox, while archiving the same
// thread alone (threads.modify) archives all of it.
func TestZZBatchMissesMessagesNotYetSynced(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 3, time.Now().Add(-time.Hour))
	a.SyncAll(ctx)
	g.AddMail(fake.Message{ThreadID: ids[0], From: "Bulk <bulk@example.com>", Subject: "Re: mail 00", Body: "reply", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	if err := a.MailVerb(ctx, "work", "archive", ids); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(gmailLabels(g, ids[0]), "INBOX") {
		t.Errorf("archived 3 threads, but %s's newest message is still in the inbox at Gmail: %v", ids[0], gmailLabels(g, ids[0]))
	}
}

// ------------------------------------------------ 6. 404, labels, 403

func TestZZThreadGoneAndLabelGone(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 5, time.Now().Add(-time.Hour))
	a.SyncAll(ctx)
	gone := ids[3]
	g.SetFault(func(m, p string) (int, string) {
		if strings.Contains(p, "/threads/"+gone+"/") {
			return 404, "Requested entity was not found."
		}
		if strings.HasSuffix(p, "/batchModify") {
			return 400, "Invalid label: Label_7" // deleted label: batch refused as a whole
		}
		if strings.Contains(p, "/threads/"+ids[0]+"/modify") || strings.Contains(p, "/threads/"+ids[1]+"/modify") {
			return 400, "Invalid label: Label_7"
		}
		return 0, ""
	})
	err := a.ModifyMany(ctx, "work", ids, []string{"Label_7"}, nil)
	var r *RefusedError
	if !errors.As(err, &r) || r.N != 2 || !slices.Contains(r.Threads, ids[0]) || !slices.Contains(r.Threads, ids[1]) {
		t.Fatalf("want ids[0], ids[1] refused: %v", err)
	}
	if a.Store.HasThread("work", gone) {
		t.Error("a thread gone from Gmail is still here")
	}
	for _, id := range []string{ids[2], ids[4]} {
		if !slices.Contains(gmailLabels(g, id), "Label_7") {
			t.Errorf("%s: %v", id, gmailLabels(g, id))
		}
	}
	// trash a thread that's gone: no failure
	if err := a.Trash(ctx, "work", gone); err != nil {
		t.Errorf("trash of a gone thread: %v", err)
	}
}

// 403 halfway through a big change: what went stays, the rest fails once.
func TestZZAccountRefusalHalfway(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	g.SetMaxBatch(3)
	old := batchIDs
	batchIDs = 3
	t.Cleanup(func() { batchIDs = old })
	ids := addMails(g, 9, time.Now().Add(-time.Hour))
	a.SyncAll(ctx)
	var n atomic.Int32
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/batchModify") && n.Add(1) > 1 {
			return 403, "Insufficient Permission"
		}
		return 0, ""
	})
	err := a.ModifyMany(ctx, "work", ids, nil, []string{"UNREAD"})
	var r *RefusedError
	if !errors.As(err, &r) || r.N != 6 {
		t.Fatalf("want 6 refused: %v (%s)", err, zzStates(a))
	}
	for i, id := range ids {
		unread := slices.Contains(zzLocal(t, a, "work", id), "UNREAD")
		if (i < 3) == unread {
			t.Errorf("thread %d local unread=%v", i, unread)
		}
	}
}

// --------------------------------------------- 7. auth expired, then in

func TestZZAuthExpiredThenSignIn(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	var out atomic.Bool
	out.Store(true)
	g.SetFault(func(m, p string) (int, string) {
		if out.Load() && strings.HasPrefix(p, "/gmail/") {
			return 401, "Request had invalid authentication credentials."
		}
		return 0, ""
	})
	err := a.Archive(ctx, "work", "t-ci")
	var q *QueuedError
	if !errors.As(err, &q) || !strings.Contains(q.Why, "auth add") {
		t.Fatalf("archive while signed out: %v", err)
	}
	if slices.Contains(zzLocal(t, a, "work", "t-ci"), "INBOX") {
		t.Error("put back while it only waits for a sign-in")
	}
	acts, _ := a.Store.MailActions()
	if acts[0].Attempts != 0 || acts[0].NextAt < time.Now().Add(5*time.Minute).UnixMilli() {
		t.Errorf("waiting for a sign-in: %+v", acts[0])
	}
	a.flushMailActions(ctx) // not due: nothing
	if acts2, _ := a.Store.MailActions(); acts2[0].State != store.ActionQueued {
		t.Errorf("%+v", acts2[0])
	}
	out.Store(false)
	a.SignedInOrOut("work")
	a.flushMailActions(ctx)
	if slices.Contains(gmailLabels(g, "t-ci"), "INBOX") {
		t.Errorf("signing in didn't send it: %s", zzStates(a))
	}
}

// ------------------------------------- 8. 12 failed tries, then retry

func TestZZGiveUpThenRetry(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	var down atomic.Bool
	down.Store(true)
	zzDown(g, &down)
	_ = a.Archive(ctx, "work", "t-ci")
	for i := 0; i < 15; i++ {
		zzAllDue(a)
		a.flushMailActions(ctx)
	}
	a.bg.Wait()
	acts, _ := a.Store.MailActions()
	if len(acts) != 1 || acts[0].State != store.ActionFailed || acts[0].Attempts != actionTries || !strings.Contains(acts[0].Error, "gave up after 12") {
		t.Fatalf("after 15 rounds: %s", zzStates(a))
	}
	if !slices.Contains(zzLocal(t, a, "work", "t-ci"), "INBOX") {
		t.Error("given up but not put back")
	}
	down.Store(false)
	if err := a.RetryMailChange(ctx, acts[0].ID); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if slices.Contains(gmailLabels(g, "t-ci"), "INBOX") || slices.Contains(zzLocal(t, a, "work", "t-ci"), "INBOX") {
		t.Error("retry didn't archive")
	}
	if err := a.RetryMailChange(ctx, acts[0].ID); err == nil {
		t.Error("retry of a done change said ok")
	}
}

// -------------------------------------------------- 9. the deliverer

func TestZZDelivererBlockedChangeNoSpin(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.SyncAll(ctx)
	_ = g
	// another process is sending a change to t-ci (it never finishes here)
	id1, _ := a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: []string{"t-ci"}, Remove: []string{"UNREAD"}})
	if _, ok, _ := a.Store.ClaimMailAction(id1); !ok {
		t.Fatal("claim")
	}
	// one waits behind it, due now
	_, _ = a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: []string{"t-ci"}, Remove: []string{"INBOX"}})
	before := a.DeliverRuns()
	go a.RunDeliverer(ctx, nil)
	time.Sleep(2 * time.Second)
	if runs := a.DeliverRuns() - before; runs > 4 {
		t.Errorf("the deliverer ran %d times in 2 s with a blocked change", runs)
	}
}

func TestZZDelivererWakesWhenDue(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.SyncAll(ctx)
	go a.RunDeliverer(ctx, nil)
	time.Sleep(300 * time.Millisecond)
	_, _ = a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: []string{"t-ci"}, Remove: []string{"INBOX"},
		NextAt: time.Now().Add(1500 * time.Millisecond).UnixMilli()})
	time.Sleep(700 * time.Millisecond)
	if !slices.Contains(gmailLabels(g, "t-ci"), "INBOX") {
		t.Fatal("sent before its time")
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if !slices.Contains(gmailLabels(g, "t-ci"), "INBOX") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("never woke for it: %s", zzStates(a))
}

// A change to 5,000 threads (slow batches) doesn't hold up a send.
func TestZZBigChangeDoesNotBlockSends(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/batchModify") {
			time.Sleep(400 * time.Millisecond)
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
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.SyncAll(ctx)
	var th []string
	for i := 0; i < 5000; i++ {
		id := fmt.Sprintf("bulk%04d", i)
		th = append(th, id)
		_ = a.Store.PutThread("work", store.Thread{Account: "work", ID: id, Labels: []string{"INBOX", "UNREAD"}},
			[]store.Message{{Account: "work", ID: "m" + id, ThreadID: id, Labels: []string{"INBOX", "UNREAD"}}})
	}
	_, _ = a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: th, Remove: []string{"UNREAD"}})
	go a.RunDeliverer(ctx, nil)
	time.Sleep(600 * time.Millisecond) // it is running now
	it, err := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "hi", Body: "b"}, OriginYou)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for time.Since(start) < 3*time.Second {
		if got, _ := a.Store.OutboxItem(it.ID); got.Status == store.StatusSent {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got, _ := a.Store.OutboxItem(it.ID); got.Status != store.StatusSent {
		t.Fatalf("send held up by the big change: %s after %s", got.Status, time.Since(start))
	}
	// and the big change finishes
	deadline := time.Now().Add(20 * time.Second * raceSlowdown)
	for time.Now().Before(deadline) {
		if q, _ := a.Store.MailActionCounts("work"); q == 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	acts, _ := a.Store.MailActions()
	if acts[0].State != store.ActionDone || acts[0].DoneCount != 5000 {
		t.Fatalf("big change: %s %d", acts[0].State, acts[0].DoneCount)
	}
}

// A change to unrelated threads waits as long as a change that is only
// blocked behind another process's running change: "blocked" is taken
// for "Gmail said later for this account".
func TestZZBlockedChangeHoldsUpUnrelatedOnes(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	id1, _ := a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: []string{"t-ci"}, Remove: []string{"UNREAD"}})
	if _, ok, _ := a.Store.ClaimMailAction(id1); !ok { // another process at it
		t.Fatal("claim")
	}
	_, _ = a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: []string{"t-ci"}, Remove: []string{"INBOX"}})
	_, _ = a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: []string{"t-priya"}, Add: []string{"Label_1"}})
	a.flushMailActions(ctx)
	if !slices.Contains(gmailLabels(g, "t-priya"), "Label_1") {
		t.Errorf("an unrelated change was held back by one blocked on another thread: %s", zzStates(a))
	}
}

// -------------------------------------------- 10. put-back correctness

// Gmail refuses an archive for good while a later star of the same
// thread waits; Gmail can't be read back right now either. The put-back
// wipes the star off the screen.
func TestZZPutBackKeepsLaterQueuedChange(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	var refuse atomic.Bool
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/modify") && refuse.Load() {
			return 400, "Invalid label: Label_9"
		}
		if strings.HasSuffix(p, "/modify") || (m == "GET" && strings.Contains(p, "/threads/")) {
			return 503, "backend error"
		}
		return 0, ""
	})
	_ = a.Modify(ctx, "work", "t-ci", []string{"Label_9"}, nil) // queued (503)
	if err := a.Star(ctx, "work", "t-ci", true); !IsQueued(err) {
		t.Fatal(err)
	}
	refuse.Store(true)
	zzAllDue(a)
	a.flushMailActions(ctx) // Label_9 refused for good, star still waits (Gmail 400s it too here, so it is refused too)
	a.bg.Wait()
	l := zzLocal(t, a, "work", "t-ci")
	t.Logf("queue: %s labels %v", zzStates(a), l)
	if slices.Contains(l, "Label_9") {
		t.Errorf("refused label still here: %v", l)
	}
	// Gmail readable again: a sync puts it right (so it is a passing wrong state)
	g.SetFault(nil)
	_, _ = a.SyncMail(ctx, "work")
	t.Logf("after a sync: %v", zzLocal(t, a, "work", "t-ci"))
}

// Like above but the star is never refused: after the label is refused,
// with Gmail's reads down, the star (still queued) must still show.
func TestZZPutBackKeepsLaterQueuedChange2(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	var phase atomic.Int32
	g.SetFault(func(m, p string) (int, string) {
		if m == "GET" && strings.Contains(p, "/threads/") {
			return 503, "backend error" // reading Gmail back fails
		}
		if strings.HasSuffix(p, "/modify") {
			if phase.Load() == 0 {
				return 503, "backend error"
			}
			if phase.Load() == 1 {
				return 400, "Invalid label: Label_9"
			}
		}
		return 0, ""
	})
	_ = a.Modify(ctx, "work", "t-ci", []string{"Label_9"}, nil)
	_ = a.Star(ctx, "work", "t-ci", true)
	phase.Store(1)
	// only the label change is due
	acts, _ := a.Store.MailActions()
	for _, x := range acts {
		if slices.Contains(x.Add, "Label_9") {
			_ = a.Store.DeferMailAction(x.ID, 0)
		} else {
			_ = a.Store.DeferMailAction(x.ID, time.Now().Add(time.Hour).UnixMilli())
		}
	}
	a.flushMailActions(ctx)
	a.bg.Wait()
	l := zzLocal(t, a, "work", "t-ci")
	if slices.Contains(l, "Label_9") || !slices.Contains(l, "STARRED") {
		t.Errorf("after the label was refused, with the star still queued: %v (want no Label_9, STARRED kept) %s", l, zzStates(a))
	}
}

// --------------------------------------------- 11. overlay during sync

func TestZZOverlayRunningAndQueued(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	// running in another process: archive t-ci; queued: star t-ci, read t-priya
	id1, _ := a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: []string{"t-ci"}, Remove: []string{"INBOX"}})
	_, _, _ = a.Store.ClaimMailAction(id1)
	_, _ = a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: []string{"t-ci"}, Add: []string{"STARRED"}, NextAt: time.Now().Add(time.Hour).UnixMilli()})
	_, _ = a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpTrash, Threads: []string{"t-priya"}, NextAt: time.Now().Add(time.Hour).UnixMilli()})
	// Gmail changes both threads (new mail): the sync downloads them
	g.AddMail(fake.Message{ThreadID: "t-ci", From: "ci <ci@example.com>", Subject: "again", Body: "x", Labels: []string{"INBOX", "UNREAD"}})
	g.AddMail(fake.Message{ThreadID: "t-priya", From: "Priya <priya.k@example.com>", Subject: "Re", Body: "x", Labels: []string{"INBOX", "UNREAD"}})
	if _, err := a.SyncMail(ctx, "work"); err != nil {
		t.Fatal(err)
	}
	if l := zzLocal(t, a, "work", "t-ci"); slices.Contains(l, "INBOX") || !slices.Contains(l, "STARRED") {
		t.Errorf("t-ci after sync: %v", l)
	}
	if l := zzLocal(t, a, "work", "t-priya"); slices.Contains(l, "INBOX") || !slices.Contains(l, "TRASH") {
		t.Errorf("t-priya after sync: %v", l)
	}
}

// ----------------------------------------------- 12. MailVerbIDs mixes

func TestZZMailVerbIDsEdges(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	// unknown id: nothing changes
	before := zzLocal(t, a, "work", "t-ci")
	if err := a.MailVerbIDs(ctx, "archive", []string{"t-ci", "nope"}); err == nil {
		t.Error("unknown id said ok")
	}
	if l := zzLocal(t, a, "work", "t-ci"); !slices.Equal(l, before) {
		t.Errorf("unknown id but t-ci changed: %v", l)
	}
	if acts, _ := a.Store.MailActions(); len(acts) != 0 {
		t.Errorf("unknown id queued: %s", zzStates(a))
	}
	// duplicates: once
	if err := a.MailVerbIDs(ctx, "archive", []string{"t-ci", "t-ci", "t-ci"}); err != nil {
		t.Fatal(err)
	}
	if n := countRequests(g, func(r string) bool { return strings.Contains(r, "t-ci/modify") }); n != 1 {
		t.Errorf("duplicate ids went %d times", n)
	}
	// three accounts: work ok, home refused, side queued
	mk := func(acc string, n int) []string {
		var out []string
		for i := 0; i < n; i++ {
			mid := g.AddMail(fake.Message{From: "a <a@example.com>", Subject: acc, Body: "b", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
			var tid string
			for _, m := range g.Messages {
				if m.ID == mid {
					tid = m.ThreadID
				}
			}
			_ = a.Store.PutThread(acc, store.Thread{Account: acc, ID: tid, Labels: []string{"INBOX", "UNREAD"}},
				[]store.Message{{Account: acc, ID: mid, ThreadID: tid, Labels: []string{"INBOX", "UNREAD"}}})
			out = append(out, tid)
		}
		return out
	}
	_ = a.Store.AddAccount(store.Account{Name: "home", Email: "you@example.com"})
	_ = a.Store.AddAccount(store.Account{Name: "side", Email: "you@example.com"})
	work := mk("work", 3)
	home := mk("home", 4)
	side := mk("side", 2)
	set := func(l []string) map[string]bool {
		m := map[string]bool{}
		for _, x := range l {
			m[x] = true
		}
		return m
	}
	hs, ss := set(home), set(side)
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/batchModify") {
			return 400, "Invalid label" // home's batch: refused (work's too: falls back one by one)
		}
		for id := range hs {
			if strings.Contains(p, "/threads/"+id+"/") {
				return 400, "Invalid label"
			}
		}
		for id := range ss {
			if strings.Contains(p, "/threads/"+id+"/") {
				return 503, "backend error"
			}
		}
		return 0, ""
	})
	ids := append(append(append([]string{}, side[0], home[0], work[0]), work[1:]...), append(home[1:], side[1])...)
	err := a.MailVerbIDs(ctx, "read", ids)
	var r *RefusedError
	if !errors.As(err, &r) || r.N != 4 || r.Queued != 2 {
		t.Errorf("mixed: want 4 refused, 2 queued: %#v %v", err, err)
	}
	for _, id := range work {
		if slices.Contains(gmailLabels(g, id), "UNREAD") {
			t.Errorf("work %s still unread", id)
		}
	}
	acts, _ := a.Store.MailActions()
	for _, x := range acts {
		for _, th := range x.Threads {
			if hs[th] && x.Account != "home" || ss[th] && x.Account != "side" {
				t.Errorf("%s in %s's change", th, x.Account)
			}
		}
	}
}

// -------------------------------------- 13. two processes, one home

func TestZZTwoProcessesFlushTogether(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 60, time.Now().Add(-time.Hour))
	a.SyncAll(ctx)
	b, err := Open() // same NARADA_HOME, same fake
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	b.Config.UndoSeconds = 0
	var n atomic.Int32
	g.SetFault(func(m, p string) (int, string) {
		if (strings.HasSuffix(p, "/modify") || strings.HasSuffix(p, "/batchModify")) && n.Add(1)%3 == 0 {
			return 503, "backend error"
		}
		return 0, ""
	})
	g.SetMaxBatch(5)
	// many changes: each thread archived, some starred, some read
	var wg sync.WaitGroup
	for i := 0; i < 60; i += 6 {
		grp := ids[i : i+6]
		_ = a.MailVerb(ctx, "work", "archive", grp)
		_ = b.MailVerb(ctx, "work", "star", grp[:3])
		_ = a.MailVerb(ctx, "work", "read", grp[2:])
	}
	for round := 0; round < 40; round++ {
		zzAllDue(a)
		wg.Add(2)
		go func() { defer wg.Done(); a.flushMailActions(ctx) }()
		go func() { defer wg.Done(); b.flushMailActions(ctx) }()
		wg.Wait()
		if q, _ := a.Store.MailActionCounts(""); q == 0 {
			break
		}
	}
	a.bg.Wait()
	b.bg.Wait()
	if q, f := a.Store.MailActionCounts(""); q != 0 || f != 0 {
		t.Fatalf("left: %s", zzStates(a))
	}
	for i, id := range ids {
		gm := gmailLabels(g, id)
		j := i % 6
		if slices.Contains(gm, "INBOX") || (j < 3) != slices.Contains(gm, "STARRED") || (j >= 2) == slices.Contains(gm, "UNREAD") {
			t.Errorf("thread %d (%d) at Gmail: %v", i, j, gm)
		}
	}
}

// Another process takes over a change whose owner looks dead but is only
// slow (its call still in flight). The order of changes to one thread
// breaks: trash (slow, taken over) → untrash; the stale trash lands last.
// A live owner keeps its claim while a call of its own is slow: the
// heartbeat renews it, so no other narada takes the change over (and
// sends a later change ahead of it). Taking over is only for a process
// whose heartbeat stopped for five minutes, longer than any call can be in
// flight (Google must answer in 90 s; a call has about two minutes).
func TestZZTakeoverWhileOwnerSlow(t *testing.T) {
	quickLimits(t)
	old := heartbeatEvery
	heartbeatEvery = 20 * time.Millisecond
	t.Cleanup(func() { heartbeatEvery = old })
	g := fake.New()
	g.Seed()
	release := make(chan struct{})
	var first sync.Once
	entered := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/t-ci/trash") {
			slow := false
			first.Do(func() { slow = true })
			if slow {
				close(entered)
				<-release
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
	_ = a.Store.AddAccount(store.Account{Name: "work", Chat: true})
	ctx := context.Background()
	a.SyncAll(ctx)
	b, _ := Open()
	t.Cleanup(func() { b.Close() })
	done := make(chan error, 1)
	go func() { done <- a.Trash(ctx, "work", "t-ci") }()
	<-entered
	if err := b.Untrash(ctx, "work", "t-ci"); !IsQueued(err) {
		t.Fatalf("untrash: %v", err)
	}
	// the slow call lasts many heartbeats: the claim must keep moving
	db := zzDB(t, a)
	var first0, later int64
	_ = db.QueryRow(`SELECT next_at FROM mail_actions WHERE state='running'`).Scan(&first0)
	time.Sleep(10 * heartbeatEvery)
	_ = db.QueryRow(`SELECT next_at FROM mail_actions WHERE state='running'`).Scan(&later)
	if later <= first0 {
		t.Fatalf("the heartbeat didn't renew the claim during a slow call (%d → %d)", first0, later)
	}
	zzAllDue(b)
	b.flushMailActions(ctx) // must not take it over: the owner is alive
	close(release)
	<-done
	zzAllDue(b)
	b.flushMailActions(ctx)
	a.bg.Wait()
	b.bg.Wait()
	if gm := gmailLabels(g, "t-ci"); slices.Contains(gm, "TRASH") {
		t.Errorf("user's last word was untrash, Gmail has %v (queue %s)", gm, zzStates(a))
	}
}

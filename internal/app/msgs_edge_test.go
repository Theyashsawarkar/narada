package app

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
	"github.com/Theyashsawarkar/narada/internal/store"
)

func zz9Msgs(t *testing.T, a *App, th string) []store.Message {
	m, err := a.Store.Messages("work", th)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func zz9Unread(g *fake.Server, id string) bool {
	for _, m := range g.Messages {
		if m.ID == id {
			return slices.Contains(m.Labels, "UNREAD")
		}
	}
	return false
}

func zz9Reply(g *fake.Server, th string) string {
	return g.AddMail(fake.Message{ThreadID: th, From: "x <x@example.com>", Subject: "Re", Body: "new", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
}

func zz9NoThreadModify(t *testing.T, g *fake.Server, th string) {
	if n := countRequests(g, func(r string) bool { return strings.Contains(r, "/threads/"+th+"/modify") }); n != 0 {
		t.Errorf("threads.modify used %d times for a message-level change", n)
	}
}

// An unsynced reply stays unread at Gmail, also after retries.
func TestZZ9UnsyncedReplyStaysUnread(t *testing.T) {
	for _, fault := range []int{0, 429, 503} {
		t.Run(strings.Repeat("x", fault/100)+string(rune(48+fault%100/10)), func(t *testing.T) {
			quickLimits(t)
			a, g := setup(t)
			ctx := context.Background()
			a.SyncAll(ctx)
			shown := zz9Msgs(t, a, "t-priya")
			reply := zz9Reply(g, "t-priya")
			var n atomic.Int32
			g.SetFault(func(m, p string) (int, string) {
				if fault > 0 && strings.HasSuffix(p, "/batchModify") && n.Add(1) <= 2 {
					if fault == 429 {
						return 429, fake.RateLimit
					}
					return 503, "backend error"
				}
				return 0, ""
			})
			_ = a.MarkShownRead(ctx, "work", "t-priya", shown)
			for i := 0; i < 20; i++ {
				zzDrain(a, 1)
				time.Sleep(30 * time.Millisecond)
			}
			for _, m := range shown {
				if zz9Unread(g, m.ID) {
					t.Errorf("shown %s still unread at Gmail (%s)", m.ID, zzStates(a))
				}
			}
			if !zz9Unread(g, reply) {
				t.Error("the unsynced reply was marked read at Gmail")
			}
			zz9NoThreadModify(t, g, "t-priya")
			_, _ = a.SyncMail(ctx, "work")
			if th, _ := a.Store.Thread("work", "t-priya"); !th.Unread() {
				t.Errorf("after sync the thread with an unread reply shows read: %v", th.Labels)
			}
		})
	}
}

// Refused for good: put back unread here; the failed change keeps its
// messages, and a retry sends exactly those again.
func TestZZ9RefusedThenRetry(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	shown := zz9Msgs(t, a, "t-priya")
	reply := zz9Reply(g, "t-priya")
	var refuse atomic.Bool
	refuse.Store(true)
	g.SetFault(func(m, p string) (int, string) {
		if refuse.Load() && strings.HasSuffix(p, "/batchModify") {
			return 400, "Invalid argument"
		}
		return 0, ""
	})
	err := a.MarkShownRead(ctx, "work", "t-priya", shown)
	var r *RefusedError
	if !errors.As(err, &r) {
		t.Fatalf("want refused: %v", err)
	}
	a.bg.Wait()
	if th, _ := a.Store.Thread("work", "t-priya"); !th.Unread() {
		t.Errorf("refused, but read here: %v", th.Labels)
	}
	acts, _ := a.Store.MailActions()
	var fid int64
	for _, x := range acts {
		if x.State == store.ActionFailed {
			fid = x.ID
			if len(x.Messages) != len(shown) {
				t.Errorf("failed change lost its messages: %+v", x.Messages)
			}
		}
	}
	refuse.Store(false)
	if err := a.RetryMailChange(ctx, fid); err != nil {
		t.Fatal(err)
	}
	if !zz9Unread(g, reply) {
		t.Error("retry marked the unsynced reply read")
	}
	zz9NoThreadModify(t, g, "t-priya")
}
func TestZZ9MessageDeletedAtGmail(t *testing.T) {
	for _, code := range []int{404, 400} {
		t.Run(map[int]string{404: "404", 400: "400"}[code], func(t *testing.T) {
			quickLimits(t)
			a, g := setup(t)
			ctx := context.Background()
			a.SyncAll(ctx)
			shown := zz9Msgs(t, a, "t-priya")
			g.SetFault(func(m, p string) (int, string) {
				if strings.HasSuffix(p, "/batchModify") {
					if code == 404 {
						return 404, "Requested entity was not found."
					}
					return 400, "Invalid id value"
				}
				return 0, ""
			})
			err := a.MarkShownRead(ctx, "work", "t-priya", shown)
			a.bg.Wait()
			if !a.Store.HasThread("work", "t-priya") {
				t.Errorf("a %d for one message deleted the whole thread here (err %v)", code, err)
			}
			t.Logf("%d: err=%v queue=%s", code, err, zzStates(a))
		})
	}
}

// Read (messages) waiting behind another change, then unread of the
// thread: the exact inverse; both dropped, Gmail untouched.
func TestZZ9ReadThenUnreadCancel(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	shown := zz9Msgs(t, a, "t-priya")
	var down atomic.Bool
	down.Store(true)
	zzDown(g, &down)
	_ = a.Star(ctx, "work", "t-priya", false) // tried, queued
	_ = a.MarkShownRead(ctx, "work", "t-priya", shown)
	err := a.MarkRead(ctx, "work", "t-priya", false)
	down.Store(false)
	zzDrain(a, 6)
	if !IsQueued(err) {
		t.Errorf("unread behind a waiting star answered %v", err)
	}
	for _, m := range shown {
		if !zz9Unread(g, m.ID) {
			t.Errorf("%s read at Gmail: the user last asked unread (%s)", m.ID, zzStates(a))
		}
	}
	if th, _ := a.Store.Thread("work", "t-priya"); !th.Unread() {
		t.Error("here read")
	}
}
func TestZZ9CopyInFlight(t *testing.T) {
	for _, pf := range []bool{false, true} {
		t.Run(map[bool]string{false: "profile-ok", true: "profile-fails"}[pf], func(t *testing.T) {
			quickLimits(t)
			g := fake.New()
			g.Seed()
			a, h := newSrv8(t, g)
			th := "t-priya"
			h.thread.Store(&th)
			ctx := context.Background()
			a.SyncAll(ctx)
			shown := zz9Msgs(t, a, "t-priya")
			reply := zz9Reply(g, "t-priya")
			h.early.Store(true)
			h.hold.Store(true)
			done := make(chan struct{})
			go func() { _, _ = a.SyncMail(ctx, "work"); close(done) }()
			<-h.got
			h.profileFail.Store(pf)
			_ = a.MarkShownRead(ctx, "work", "t-priya", shown)
			h.profileFail.Store(false)
			close(h.release)
			<-done
			a.bg.Wait()
			l := zzLocal(t, a, "work", "t-priya")
			t.Logf("right after: here %v pending %v", l, a.Store.HasPending("work", "t-priya"))
			h.hold.Store(false)
			_, _ = a.SyncMail(ctx, "work")
			th2, _ := a.Store.Thread("work", "t-priya")
			if !th2.Unread() || !zz9Unread(g, reply) {
				t.Errorf("after the next sync: here %v, reply unread at Gmail %v", th2.Labels, zz9Unread(g, reply))
			}
			for _, m := range shown {
				if zz9Unread(g, m.ID) {
					t.Errorf("shown %s unread at Gmail", m.ID)
				}
			}
		})
	}
}

// A v23 database with a queued and a failed change opens as v24 and the
// changes still work.
func TestZZ9UpgradeFromV23(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	var down atomic.Bool
	down.Store(true)
	zzDown(g, &down)
	_ = a.Archive(ctx, "work", "t-ci") // queued
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/t-priya/modify") {
			return 400, "Invalid label"
		}
		return 0, ""
	})
	_ = a.Modify(ctx, "work", "t-priya", []string{"Label_9"}, nil) // failed
	a.bg.Wait()
	path := a.Paths.DB()
	a.Close()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`ALTER TABLE mail_actions DROP COLUMN messages`, `PRAGMA user_version=23`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	b, err := Open()
	if err != nil {
		t.Fatalf("open v23: %v", err)
	}
	t.Cleanup(func() { b.Close() })
	acts, err := b.Store.MailActions()
	if err != nil || len(acts) < 2 {
		t.Fatalf("after upgrade: %v %+v", err, acts)
	}
	g.SetFault(nil)
	zzDrain(b, 5)
	if slices.Contains(gmailLabels(g, "t-ci"), "INBOX") {
		t.Errorf("the queued archive didn't go after the upgrade: %s", zzStates(b))
	}
	for _, x := range acts {
		if x.State == store.ActionFailed {
			if err := b.RetryMailChange(ctx, x.ID); err != nil {
				t.Errorf("retry after upgrade: %v", err)
			}
		}
	}
	if !slices.Contains(gmailLabels(g, "t-priya"), "Label_9") {
		t.Error("retried change didn't go")
	}
	shown := zz9Msgs(t, b, "t-priya")
	if err := b.MarkShownRead(ctx, "work", "t-priya", shown); err != nil {
		t.Errorf("message-level change after upgrade: %v", err)
	}
}

// Another narada syncing: SyncMail says ErrBusy, SyncAll doesn't fail.
func TestZZ9SyncBusy(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	a, h := newSrv8(t, g)
	th := "t-ci"
	h.thread.Store(&th)
	ctx := context.Background()
	a.SyncAll(ctx)
	b, _ := Open()
	t.Cleanup(func() { b.Close() })
	g.AddMail(fake.Message{ThreadID: "t-ci", From: "ci <ci@example.com>", Subject: "again", Body: "x", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	h.hold.Store(true)
	done := make(chan struct{})
	go func() { _, _ = a.SyncMail(ctx, "work"); close(done) }()
	<-h.got
	if _, err := b.SyncMail(ctx, "work"); !errors.Is(err, ErrBusy) {
		t.Errorf("second narada: %v, want ErrBusy", err)
	}
	if _, errs := b.SyncAll(ctx); errs["work"] != nil {
		t.Errorf("SyncAll: %v", errs)
	}
	if acc, _ := b.Store.Account("work"); acc.LastError != "" {
		t.Errorf("busy left an error: %q", acc.LastError)
	}
	close(h.release)
	<-done
}

// A message-level read is still queued (Gmail down) when a sync
// downloads the thread with a new reply: the overlay lays "read" on every
// message, the reply too. The change then goes for the shown ids only;
// Gmail keeps the reply unread; here it stays read, sync after sync.
func TestZZ9QueuedReadOverlaysReply(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	shown := zz9Msgs(t, a, "t-priya")
	var down atomic.Bool
	down.Store(true)
	zzDown(g, &down)
	_ = a.MarkShownRead(ctx, "work", "t-priya", shown) // queued
	reply := zz9Reply(g, "t-priya")
	_, _ = a.SyncMail(ctx, "work") // downloads the reply, overlay applied
	down.Store(false)
	zzDrain(a, 5)
	a.bg.Wait()
	_, _ = a.SyncMail(ctx, "work")
	_, _ = a.SyncMail(ctx, "work")
	th, _ := a.Store.Thread("work", "t-priya")
	var replyHere []string
	for _, m := range zz9Msgs(t, a, "t-priya") {
		if m.ID == reply {
			replyHere = m.Labels
		}
	}
	if !zz9Unread(g, reply) {
		t.Fatal("Gmail: reply read")
	}
	if !th.Unread() || !slices.Contains(replyHere, "UNREAD") {
		t.Errorf("Gmail has the reply unread; here thread %v, reply %v, after two more syncs", th.Labels, replyHere)
	}
}

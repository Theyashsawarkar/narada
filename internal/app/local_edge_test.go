package app

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Theyashsawarkar/narada/internal/store"
)

// A whole-thread change (archive, trash) changes the thread's labels
// here; a read of the shown messages right after recomputes the thread
// from its messages, which never got the whole-thread change.
func TestZZ10ThreadChangeThenShownRead(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(a *App, ctx context.Context) error
		lab  string
	}{
		{"archive", func(a *App, ctx context.Context) error { return a.Archive(ctx, "work", "t-priya") }, "INBOX"},
		{"trash", func(a *App, ctx context.Context) error { return a.Trash(ctx, "work", "t-priya") }, "TRASH"},
		{"label", func(a *App, ctx context.Context) error {
			return a.Modify(ctx, "work", "t-priya", []string{"Label_1"}, nil)
		}, "Label_1"},
	} {
		for _, down := range []bool{false, true} {
			t.Run(c.name+map[bool]string{false: "-up", true: "-down"}[down], func(t *testing.T) {
				quickLimits(t)
				a, g := setup(t)
				ctx := context.Background()
				a.SyncAll(ctx)
				var d atomic.Bool
				d.Store(down)
				zzDown(g, &d)
				shown := zz9Msgs(t, a, "t-priya")
				_ = c.do(a, ctx)
				_ = a.MarkShownRead(ctx, "work", "t-priya", shown)
				d.Store(false)
				zzDrain(a, 5)
				a.bg.Wait()
				gm, l := gmailLabels(g, "t-priya"), zzLocal(t, a, "work", "t-priya")
				for _, lab := range []string{c.lab, "UNREAD"} {
					if slices.Contains(gm, lab) != slices.Contains(l, lab) {
						t.Errorf("%s: Gmail %v, here %v (%s)", lab, gm, l, zzStates(a))
					}
				}
				_, _ = a.SyncMail(ctx, "work")
				t.Logf("after the next sync: here %v, Gmail %v", zzLocal(t, a, "work", "t-priya"), gmailLabels(g, "t-priya"))
			})
		}
	}
}

// Refused read-shown: the thread is put back unread here, but its
// messages stay read; the next label event on the thread recomputes the
// thread from its messages: read again here, unread at Gmail.
func TestZZ10RefusedShownReadMessagesStayRead(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	shown := zz9Msgs(t, a, "t-priya")
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/batchModify") {
			return 400, "Invalid argument"
		}
		if m == "GET" && strings.Contains(p, "/threads/") {
			return 503, "backend error"
		}
		return 0, ""
	})
	_ = a.MarkShownRead(ctx, "work", "t-priya", shown)
	a.bg.Wait()
	l1 := zzLocal(t, a, "work", "t-priya")
	var msgRead bool
	for _, m := range zz9Msgs(t, a, "t-priya") {
		if !slices.Contains(m.Labels, "UNREAD") {
			msgRead = true
		}
	}
	t.Logf("after refusal: thread %v, a message read here: %v, Gmail %v", l1, msgRead, gmailLabels(g, "t-priya"))
	// a message-level change to the thread later (another shown read of none, via a star by id)
	_, _ = a.Store.ApplyMessageLabels("work", shown[0].ID, []string{"STARRED"}, nil, 0)
	if th, _ := a.Store.Thread("work", "t-priya"); !th.Unread() {
		t.Errorf("Gmail has it unread; after a label event here it shows read: %v", th.Labels)
	}
}

// A queued read-shown, a queued trash of the thread, and a reply: then
// a sync; everything goes; here must match Gmail.
func TestZZ10MixQueued(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	var d atomic.Bool
	d.Store(true)
	zzDown(g, &d)
	shown := zz9Msgs(t, a, "t-priya")
	_ = a.MarkShownRead(ctx, "work", "t-priya", shown)
	_ = a.Trash(ctx, "work", "t-priya")
	reply := zz9Reply(g, "t-priya")
	_, _ = a.SyncMail(ctx, "work")
	_ = a.Untrash(ctx, "work", "t-priya")
	d.Store(false)
	zzDrain(a, 8)
	a.bg.Wait()
	_, _ = a.SyncMail(ctx, "work")
	gm, l := gmailLabels(g, "t-priya"), zzLocal(t, a, "work", "t-priya")
	for _, lab := range []string{"INBOX", "TRASH", "UNREAD"} {
		if slices.Contains(gm, lab) != slices.Contains(l, lab) {
			t.Errorf("%s: Gmail %v, here %v (%s)", lab, gm, l, zzStates(a))
		}
	}
	if !zz9Unread(g, reply) {
		t.Error("reply read at Gmail")
	}
	for i := 0; i < 3; i++ {
		_, _ = a.SyncMail(ctx, "work")
	}
	t.Logf("after 3 more syncs: here %v, Gmail %v", zzLocal(t, a, "work", "t-priya"), gmailLabels(g, "t-priya"))
}

// v24 → v25 with queued and done rows present.
func TestZZ10UpgradeV24(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	shown := zz9Msgs(t, a, "t-priya")
	_ = a.MarkShownRead(ctx, "work", "t-priya", shown) // done
	var d atomic.Bool
	d.Store(true)
	zzDown(g, &d)
	_ = a.MarkShownRead(ctx, "work", "t-ci", zz9Msgs(t, a, "t-ci")) // queued
	_ = a.Archive(ctx, "work", "t-ci")                              // queued behind
	path := a.Paths.DB()
	a.Close()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`ALTER TABLE mail_done DROP COLUMN messages`, `PRAGMA user_version=24`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	b, err := Open()
	if err != nil {
		t.Fatalf("open v24: %v", err)
	}
	t.Cleanup(func() { b.Close() })
	d.Store(false)
	zzDrain(b, 6)
	if q, f := b.Store.MailActionCounts(""); q+f != 0 {
		t.Errorf("left after upgrade: %s", zzStates(b))
	}
	if slices.Contains(gmailLabels(g, "t-ci"), "INBOX") || slices.Contains(gmailLabels(g, "t-ci"), "UNREAD") {
		t.Errorf("t-ci at Gmail: %v", gmailLabels(g, "t-ci"))
	}
	if d := b.Store.DoneSince("work", "t-priya", 0, 0); len(d) == 0 {
		t.Log("old done rows: none readable (fine if pruned)")
	}
	_ = store.ActionDone
}

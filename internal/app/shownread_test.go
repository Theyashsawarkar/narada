package app

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
	"github.com/Theyashsawarkar/narada/internal/store"
)

// Marking read what was shown never reaches a reply that came to Gmail but
// isn't here yet: it stays unread there, and comes in unread.
func TestMarkShownReadSparesAnUnseenReply(t *testing.T) {
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	ths, _ := a.Store.Threads(store.ThreadQuery{Accounts: []string{"work"}, Label: "INBOX", Limit: 50})
	var th string
	for _, x := range ths {
		if x.Unread() {
			th = x.ID
			break
		}
	}
	if th == "" {
		t.Fatal("setup: no unread thread")
	}
	shown, _ := a.Store.Messages("work", th)
	reply := g.AddMail(fake.Message{ThreadID: th, From: "ravi <ravi@example.com>", Subject: "re", Body: "one more thing", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	if err := a.MarkShownRead(ctx, "work", th, shown); err != nil && !IsQueued(err) {
		t.Fatal(err)
	}
	a.FlushMailChanges(ctx)
	for _, m := range shown {
		if slices.Contains(g.MessageLabels(m.ID), "UNREAD") {
			t.Fatalf("a shown message is still unread at Gmail: %s", m.ID)
		}
	}
	if !slices.Contains(g.MessageLabels(reply), "UNREAD") {
		t.Fatal("a reply never shown was marked read at Gmail")
	}
	a.SyncAll(ctx)
	if got, _ := a.Store.Thread("work", th); !got.Unread() {
		t.Fatal("the unseen reply came in read")
	}
}

// unreadThread is an unread inbox thread here and its messages.
func unreadThread(t *testing.T, a *App) (string, []store.Message) {
	t.Helper()
	ths, _ := a.Store.Threads(store.ThreadQuery{Accounts: []string{"work"}, Label: "INBOX", Limit: 50})
	for _, x := range ths {
		if x.Unread() {
			msgs, _ := a.Store.Messages("work", x.ID)
			return x.ID, msgs
		}
	}
	t.Fatal("setup: no unread thread")
	return "", nil
}

func localUnread(a *App, id string) bool {
	msgs, _ := a.Store.Messages("work", id)
	for _, m := range msgs {
		for _, l := range m.Labels {
			if l == "UNREAD" {
				return true
			}
		}
	}
	return false
}

// A mark-read of what was shown waits (Gmail asked narada to slow down);
// meanwhile a sync brings a reply. The reply stays unread here and at
// Gmail, while the change waits and after it goes.
func TestQueuedShownReadSparesANewReply(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	th, shown := unreadThread(t, a)
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasSuffix(path, "/batchModify") {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	if err := a.MarkShownRead(ctx, "work", th, shown); err == nil || !IsQueued(err) {
		t.Fatalf("setup: the change should wait: %v", err)
	}
	if got, _ := a.Store.Thread("work", th); got.Unread() {
		t.Fatal("what was shown isn't read here")
	}
	reply := g.AddMail(fake.Message{ThreadID: th, From: "ravi <ravi@example.com>", Subject: "re", Body: "one more thing", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	g.SetFault(nil)
	if _, err := a.SyncMail(ctx, "work"); err != nil && !IsQueued(err) {
		t.Logf("sync: %v", err)
	}
	if !localUnread(a, th) {
		t.Fatal("the new reply came in read while the change waited")
	}
	if got, _ := a.Store.Thread("work", th); !got.Unread() {
		t.Fatal("the thread with an unread reply shows read")
	}
	time.Sleep(20 * time.Millisecond)   // Gmail's short rest (quickLimits)
	a.Store.WakeAfterSignIn("work", "") // its retry is due now
	a.FlushMailChanges(ctx)
	if n := len(a.Store.QueuedLabelChanges("work", th)); n != 0 {
		t.Fatalf("setup: %d changes still waiting", n)
	}
	_, _ = a.SyncMail(ctx, "work")
	if !slices.Contains(g.MessageLabels(reply), "UNREAD") {
		t.Fatal("the reply was marked read at Gmail")
	}
	for _, m := range shown {
		if slices.Contains(g.MessageLabels(m.ID), "UNREAD") {
			t.Fatalf("a shown message is still unread at Gmail")
		}
	}
	if !localUnread(a, th) {
		t.Fatal("after the change went, the reply shows read here")
	}
}

// A message the change names is gone from Gmail: the thread isn't deleted
// here; it comes again from Gmail.
func TestShownReadOfAGoneMessageKeepsTheThread(t *testing.T) {
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	th, shown := unreadThread(t, a)
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasSuffix(path, "/batchModify") {
			return 404, "Requested entity was not found."
		}
		return 0, ""
	})
	_ = a.MarkShownRead(ctx, "work", th, shown)
	a.FlushMailChanges(ctx)
	g.SetFault(nil)
	if _, err := a.Store.Thread("work", th); err != nil {
		t.Fatalf("the thread was deleted here: %v", err)
	}
	if !a.Store.HasPending("work", th) {
		t.Fatal("the thread isn't queued to come again")
	}
}

// Marking read what was shown, then the whole thread unread before Gmail
// saw either: not an exact undo (different messages), so both go.
func TestShownReadThenThreadUnreadBothGo(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	th, shown := unreadThread(t, a)
	g.SetFault(func(method, path string) (int, string) {
		if strings.Contains(path, "/modify") || strings.HasSuffix(path, "/batchModify") {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	_ = a.MarkShownRead(ctx, "work", th, shown)
	_ = a.MarkRead(ctx, "work", th, false)
	if n := len(a.Store.QueuedLabelChanges("work", th)); n != 2 {
		t.Fatalf("%d changes waiting, want both", n)
	}
}

// One of the shown messages was deleted on the web: Gmail says "not
// found"; the others are still marked read.
func TestShownReadWithOneGoneStillReadsTheRest(t *testing.T) {
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	var th string
	var shown []store.Message
	ths, _ := a.Store.Threads(store.ThreadQuery{Accounts: []string{"work"}, Limit: 100})
	for _, x := range ths {
		if msgs, _ := a.Store.Messages("work", x.ID); len(msgs) >= 2 {
			th, shown = x.ID, msgs
			break
		}
	}
	if th == "" {
		t.Fatal("setup: no thread of several mails")
	}
	_ = a.Store.SetThreadLabels("work", th, []string{"UNREAD"}, nil)
	gone := shown[0].ID
	g.RemoveMessage(gone)                   // deleted on the web
	zzPhone(g, th, []string{"UNREAD"}, nil) // the rest unread at Gmail
	for _, m := range shown[1:] {
		if !slices.Contains(g.MessageLabels(m.ID), "UNREAD") {
			t.Fatal("setup: not unread at Gmail")
		}
	}
	first := true
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasSuffix(path, "/batchModify") && first {
			first = false
			return 404, "Requested entity was not found."
		}
		return 0, ""
	})
	_ = a.MarkShownRead(ctx, "work", th, shown)
	a.FlushMailChanges(ctx)
	for _, m := range shown[1:] {
		if slices.Contains(g.MessageLabels(m.ID), "UNREAD") {
			t.Fatalf("a shown message still there wasn't marked read: %s", m.ID)
		}
	}
	if _, err := a.Store.Thread("work", th); err != nil {
		t.Fatalf("the thread was deleted here: %v", err)
	}
}

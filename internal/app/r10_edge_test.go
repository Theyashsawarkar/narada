package app

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
)

func gmailMsgHas(g *fake.Server, msg, label string) bool {
	for _, m := range g.Messages {
		if m.ID == msg {
			return slices.Contains(m.Labels, label)
		}
	}
	return false
}

func twoMsgThread(t *testing.T) (*App, *fake.Server, string, string) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	root := g.AddMail(fake.Message{From: "A <a@example.com>", To: "you@example.com", Subject: "s", Body: "1", Labels: []string{"INBOX"}, Date: time.Now().Add(-2 * time.Hour)})
	second := g.AddMail(fake.Message{ThreadID: root, From: "B <b@example.com>", To: "you@example.com", Subject: "s", Body: "2", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now().Add(-time.Hour)})
	mustSync(t, a)
	return a, g, root, second
}

func agree(t *testing.T, a *App, g *fake.Server, root string, msgs []string, step string) {
	t.Helper()
	for _, l := range []string{"INBOX", "UNREAD", "STARRED", "Label_1", "TRASH"} {
		for _, m := range msgs {
			if msgHas(a, root, m, l) != gmailMsgHas(g, m, l) {
				t.Errorf("%s: message %s %s: local %v Gmail %v", step, m, l, msgHas(a, root, m, l), gmailMsgHas(g, m, l))
			}
		}
		if threadHas(a, root, l) != gmailHas(g, root, l) {
			t.Errorf("%s: thread %s: local %v Gmail %v (%v)", step, l, threadHas(a, root, l), gmailHas(g, root, l), mustThread(a, root).Labels)
		}
	}
}

// A whole-thread change waiting in the queue, then label news from another
// device on one message: the thread recomputed from messages keeps the
// local change; once it goes, local equals Gmail per message.
func TestR10LabelFeedAfterLocalWholeThreadChange(t *testing.T) {
	a, g, root, second := twoMsgThread(t)
	blocked := true
	g.SetFault(func(method, path string) (int, string) {
		if blocked && method == "POST" && (strings.Contains(path, "/modify") || strings.Contains(path, "batchModify")) {
			return 503, "down"
		}
		return 0, ""
	})
	_ = a.Archive(context.Background(), "work", root)
	_ = a.MarkRead(context.Background(), "work", root, true)
	g.SetFault(nil)
	gmailModify(t, []string{root}, []string{"Label_1"}, nil) // phone labels the first message
	mustSync(t, a)
	if threadHas(a, root, "INBOX") || threadHas(a, root, "UNREAD") || !threadHas(a, root, "Label_1") {
		t.Fatalf("queued archive+read lost under label news: %v", mustThread(a, root).Labels)
	}
	if msgHas(a, root, second, "UNREAD") || msgHas(a, root, second, "INBOX") {
		t.Fatal("messages don't carry the whole-thread change")
	}
	acts, _ := a.Store.MailActions()
	for _, x := range acts {
		_ = a.Store.DeferMailAction(x.ID, 0)
	}
	a.FlushMailChanges(context.Background())
	mustSync(t, a)
	agree(t, a, g, root, []string{root, second}, "after the changes went")
	// the phone stars the second; unread it
	gmailModify(t, []string{second}, []string{"STARRED", "UNREAD"}, nil)
	mustSync(t, a)
	agree(t, a, g, root, []string{root, second}, "after more news")
}

// A whole-thread change Gmail refuses for good is put back; afterwards
// local messages equal Gmail's (the put-back must not mark every message
// unread when only one was), also after later label news.
func TestR10PutBackKeepsMessagesTrue(t *testing.T) {
	a, g, root, second := twoMsgThread(t)
	g.SetFault(func(method, path string) (int, string) {
		if method == "POST" && (strings.Contains(path, "/modify") || strings.Contains(path, "batchModify")) {
			return 400, "Invalid label"
		}
		return 0, ""
	})
	_ = a.MarkRead(context.Background(), "work", root, true)
	time.Sleep(300 * time.Millisecond) // a refetch after the refusal, if any
	g.SetFault(nil)
	t.Logf("right after put-back: root unread=%v second unread=%v", msgHas(a, root, root, "UNREAD"), msgHas(a, root, second, "UNREAD"))
	mustSync(t, a)
	agree(t, a, g, root, []string{root, second}, "after put-back + sync")
	gmailModify(t, []string{second}, nil, []string{"UNREAD"}) // read on the phone
	mustSync(t, a)
	agree(t, a, g, root, []string{root, second}, "after the phone read it")
}

// Trash locally (queued), then the feed reports a label on one message,
// then untrash locally: thread and messages end equal to Gmail.
func TestR10TrashUntrashWithFeed(t *testing.T) {
	a, g, root, second := twoMsgThread(t)
	blocked := true
	g.SetFault(func(method, path string) (int, string) {
		if blocked && method == "POST" && (strings.Contains(path, "/trash") || strings.Contains(path, "/untrash")) {
			return 503, "down"
		}
		return 0, ""
	})
	_ = a.Trash(context.Background(), "work", root)
	gmailModify(t, []string{second}, []string{"STARRED"}, nil)
	mustSync(t, a)
	if !threadHas(a, root, "TRASH") || !threadHas(a, root, "STARRED") {
		t.Fatalf("queued trash: %v", mustThread(a, root).Labels)
	}
	blocked = false
	g.SetFault(nil)
	acts, _ := a.Store.MailActions()
	for _, x := range acts {
		_ = a.Store.DeferMailAction(x.ID, 0)
	}
	a.FlushMailChanges(context.Background())
	mustSync(t, a)
	agree(t, a, g, root, []string{root, second}, "after trash went")
	_ = a.ChangeMail(context.Background(), "work", "untrash", []string{root}, nil, nil)
	mustSync(t, a)
	agree(t, a, g, root, []string{root, second}, "after untrash")
}

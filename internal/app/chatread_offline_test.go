package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
)

// A chat marked read (or unread) while Google Chat can't be reached is
// read here at once and reaches Chat once it can be: the phone and the web
// show it read too, and a sync that brings a new message doesn't bring the
// old ones back as unread.
func TestChatReadWhileOffline(t *testing.T) {
	a, g := setup(t)
	ctx := context.Background()
	if _, errs := a.SyncAll(ctx); len(errs) > 0 {
		t.Fatal(errs)
	}
	const sp = "spaces/dm-priya"
	unread := func() int {
		s, _ := a.Store.Space("work", sp)
		return s.Unread
	}
	googleRead := func() bool {
		for _, s := range g.Spaces {
			if s.Name == sp {
				for _, c := range g.Chat {
					if c.Space == sp && c.Sender != "users/1" && c.Created.After(s.LastRead) {
						return false
					}
				}
			}
		}
		return true
	}
	if unread() == 0 || googleRead() {
		t.Fatal("dm-priya should start unread")
	}
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasSuffix(path, "/spaceReadState") && method == "PATCH" {
			return 503, "backend unavailable"
		}
		return 0, ""
	})
	_ = a.MarkSpaceRead(ctx, "work", sp)
	if unread() != 0 {
		t.Fatalf("read here at once: %d unread", unread())
	}
	if googleRead() {
		t.Fatal("the fault didn't hold")
	}
	// still down: a sync keeps it read here, even one bringing a new message
	a.SyncAll(ctx)
	if unread() != 0 {
		t.Fatalf("a sync while Chat refuses brought it back: %d unread", unread())
	}
	g.AddChat(fake.ChatMessage{Space: sp, Sender: "users/2", Text: "are you there?", Created: time.Now().Add(time.Second)})
	a.SyncAll(ctx)
	if unread() != 1 {
		t.Fatalf("a new message while Chat refuses: %d unread, want just it", unread())
	}
	_ = a.MarkSpaceRead(ctx, "work", sp)
	g.SetFault(nil)
	a.SyncAll(ctx)
	if !googleRead() {
		t.Fatal("Chat never got the read: the phone and web still show it unread")
	}
	// a new message: only it is unread
	g.AddChat(fake.ChatMessage{Space: sp, Sender: "users/2", Text: "one more thing", Created: time.Now().Add(2 * time.Second)})
	a.SyncAll(ctx)
	if unread() != 1 {
		t.Fatalf("after a new message: %d unread, want 1", unread())
	}
	if n, _ := a.Store.ChatReadsPending("work"); len(n) != 0 {
		t.Fatalf("still waiting: %+v", n)
	}

	// unread, offline the same way
	g.SetFault(func(method, path string) (int, string) {
		if strings.HasSuffix(path, "/spaceReadState") && method == "PATCH" {
			return 503, "backend unavailable"
		}
		return 0, ""
	})
	_ = a.MarkSpaceRead(ctx, "work", sp)
	_ = a.MarkSpaceUnread(ctx, "work", sp)
	if unread() != 1 {
		t.Fatalf("unread here at once: %d", unread())
	}
	a.SyncAll(ctx)
	g.SetFault(nil)
	a.SyncAll(ctx)
	if googleRead() || unread() != 1 {
		t.Fatalf("unread must reach Chat and stay: google read=%v, %d unread here", googleRead(), unread())
	}
}

// Marking read up to the newest message shown (what the screen saw, or an
// agent read) reads that message at Google too, though Chat's times are
// finer than the milliseconds narada keeps.
func TestChatReadUpToShownReadsItAtGoogle(t *testing.T) {
	a, g := setup(t)
	ctx := context.Background()
	const sp = "spaces/dm-priya"
	g.AddChat(fake.ChatMessage{Space: sp, Sender: "users/2", Text: "last one", Created: time.Now().Add(-time.Minute).Add(123456 * time.Nanosecond)})
	if _, errs := a.SyncAll(ctx); len(errs) > 0 {
		t.Fatal(errs)
	}
	upto := a.Store.LastOtherMessage("work", sp)
	if err := a.MarkSpaceReadUpTo(ctx, "work", sp, upto); err != nil {
		t.Fatal(err)
	}
	for _, s := range g.Spaces {
		if s.Name != sp {
			continue
		}
		for _, c := range g.Chat {
			if c.Space == sp && c.Sender != "users/1" && c.Created.After(s.LastRead) {
				t.Fatalf("%q is still unread at Google: read up to %s, it came %s", c.Text, s.LastRead.Format(time.RFC3339Nano), c.Created.Format(time.RFC3339Nano))
			}
		}
	}
	if s, _ := a.Store.Space("work", sp); s.Unread != 0 {
		t.Fatalf("%d unread here", s.Unread)
	}
}

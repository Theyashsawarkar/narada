package tui

import (
	"context"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Theyashsawarkar/narada/internal/fake"
)

// Marking Google Chat spaces read and unread, one or many, from every key
// that does it: the chat here and Chat's own read time (what the web and
// phone apps show) must both change, and a sync after must not undo it.
func TestChatMarkReadEveryWay(t *testing.T) {
	m := model(t)
	g := lastFake
	mm, _ := m.goPlace(1)
	m = mm.(Model)
	m.a.Config.ReadAfter.Duration = 0 // only what's asked marks read here, not the cursor resting
	// the newest message someone else wrote in a space, at Google
	newest := func(space string) time.Time {
		var n time.Time
		for _, c := range g.Chat {
			if c.Space == space && c.Sender != "users/1" && c.Created.After(n) {
				n = c.Created
			}
		}
		return n
	}
	check := func(step, space string, wantRead bool) {
		t.Helper()
		sp, err := m.a.Store.Space("work", space)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if (sp.Unread == 0) != wantRead {
			t.Errorf("%s: %s here: %d unread, want read=%v", step, space, sp.Unread, wantRead)
		}
		var gs *fake.Space
		for _, x := range g.Spaces {
			if x.Name == space {
				gs = x
			}
		}
		if read := !gs.LastRead.Before(newest(space)); read != wantRead {
			t.Errorf("%s: %s at Google: read up to %s, newest %s, want read=%v", step, space, gs.LastRead.Format(time.RFC3339Nano), newest(space).Format(time.RFC3339Nano), wantRead)
		}
	}
	act := func(name string) {
		t.Helper()
		nm, cmd := m.runAct(name, 1)
		m = runCmds(nm.(Model), cmd)
		m.reload()
	}
	keys := func(ks ...string) {
		t.Helper()
		for _, k := range ks {
			nm, cmd := m.Update(keyMsgOf(k))
			m = runCmds(nm.(Model), cmd)
		}
		m.reload()
	}
	// at moves the cursor to a space with j/k, as you would
	at := func(space string) {
		t.Helper()
		want := -1
		for i, sp := range m.spaces {
			if sp.Name == space {
				want = i
			}
		}
		if want < 0 {
			t.Fatalf("%s isn't listed", space)
		}
		for m.sel < want {
			keys("j")
		}
		for m.sel > want {
			keys("k")
		}
	}

	check("to start", "spaces/dm-priya", false)
	check("to start", "spaces/portal-dev", false)

	// one: Space m r, Space m u, ~
	at("spaces/dm-priya")
	act("read")
	check("Space m r", "spaces/dm-priya", true)
	check("Space m r", "spaces/portal-dev", false)
	at("spaces/dm-priya")
	act("unread")
	check("Space m u", "spaces/dm-priya", false)
	at("spaces/dm-priya")
	act("read.toggle")
	check("~ on unread", "spaces/dm-priya", true)
	at("spaces/dm-priya")
	act("read.toggle")
	check("~ on read", "spaces/dm-priya", false)

	// many: VISUAL over both, ~ (the first decides)
	visualBoth := func() {
		t.Helper()
		at("spaces/dm-priya")
		from := m.sel
		at("spaces/portal-dev")
		to := m.sel
		at(m.spaces[min(from, to)].Name)
		keys("v")
		for m.sel < max(from, to) {
			keys("j")
		}
		if len(m.selected) != 2 {
			t.Fatalf("VISUAL picked %v", m.selected)
		}
		keys("~")
	}
	visualBoth()
	check("VISUAL ~", "spaces/dm-priya", true)
	check("VISUAL ~", "spaces/portal-dev", true)
	visualBoth()
	check("VISUAL ~ again", "spaces/dm-priya", false)
	check("VISUAL ~ again", "spaces/portal-dev", false)

	// everything in the list: Space m R
	act("read.all")
	check("Space m R", "spaces/dm-priya", true)
	check("Space m R", "spaces/portal-dev", true)

	// a sync after keeps it read, here and at Google
	m.a.SyncAll(context.Background())
	m.reload()
	check("after a sync", "spaces/dm-priya", true)
	check("after a sync", "spaces/portal-dev", true)
	_ = tea.Quit
}

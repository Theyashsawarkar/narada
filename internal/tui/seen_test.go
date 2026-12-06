package tui

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Theyashsawarkar/narada/internal/fake"
	"github.com/Theyashsawarkar/narada/internal/store"
)

// seenTick is the 1-second tick's seen step, run at once.
func seenTick(m Model) Model {
	return runCmds(m, m.markShownSeen())
}

func quickSeen(m Model) Model {
	m.a.Config.ReadAfter.Duration = 60 * time.Millisecond
	m.userMoved = true // you went there
	return m
}

func init() { paneLookedFn = func() bool { return true } } // tests aren't in a tmux pane

// What you see is seen: a mail shown in the right pane a moment is
// marked read, here and at Gmail, without opening it.
func TestShownMailIsMarkedRead(t *testing.T) {
	m := quickSeen(model(t))
	th, ok := m.curThread()
	if !ok || !th.Unread() {
		t.Fatalf("setup: the first thread should be unread: %+v", th)
	}
	m = seenTick(m) // starts counting
	if th, _ := m.a.Store.Thread(th.Account, th.ID); !th.Unread() {
		t.Fatal("marked read before it had been on the screen a moment")
	}
	time.Sleep(80 * time.Millisecond)
	m = seenTick(m)
	if th, _ := m.a.Store.Thread(th.Account, th.ID); th.Unread() {
		t.Fatal("shown a moment, still unread here")
	}
	if slices.Contains(lastFake.ThreadLabels(th.ID), "UNREAD") {
		t.Fatal("still unread at Gmail")
	}
}

// Moving quickly through the list marks nothing read.
func TestSkimmingMarksNothing(t *testing.T) {
	m := quickSeen(model(t))
	var unread []string
	for _, th := range m.threads {
		if th.Unread() {
			unread = append(unread, th.ID)
		}
	}
	for i := 0; i < 4; i++ {
		m = seenTick(m)
		m = press(m, "j") // gone before the moment is up
	}
	for _, id := range unread {
		if th, _ := m.a.Store.Thread("work", id); !th.Unread() {
			t.Fatalf("%s was marked read while skimming past it", id)
		}
	}
}

// Nothing is marked seen while the terminal isn't looked at.
func TestNothingSeenWhileNotLooking(t *testing.T) {
	m := quickSeen(model(t))
	th, _ := m.curThread()
	nm, _ := m.Update(tea.BlurMsg{})
	m = nm.(Model)
	m = seenTick(m)
	time.Sleep(80 * time.Millisecond)
	m = seenTick(m)
	if th, _ := m.a.Store.Thread(th.Account, th.ID); !th.Unread() {
		t.Fatal("marked read while the terminal wasn't looked at")
	}
	// looked at again: it counts from then
	nm, _ = m.Update(tea.FocusMsg{})
	m = nm.(Model)
	m = seenTick(m)
	time.Sleep(80 * time.Millisecond)
	m = seenTick(m)
	if th, _ := m.a.Store.Thread(th.Account, th.ID); th.Unread() {
		t.Fatal("looked at again a moment, still unread")
	}
}

// A chat shown on the screen is seen; a reply that comes in while it is
// on the screen is seen too, without answering it.
func TestShownChatAndNewReplyAreSeen(t *testing.T) {
	m := quickSeen(model(t))
	m.tab = tabChat
	m.reload()
	for i := 0; i < m.count(); i++ {
		if sp, ok := m.curSpace(); ok && sp.Unread > 0 {
			break
		}
		m = press(m, "j")
	}
	sp, ok := m.curSpace()
	if !ok || sp.Unread == 0 {
		t.Fatalf("setup: no unread chat to look at: %+v", sp)
	}
	m = seenTick(m)
	time.Sleep(80 * time.Millisecond)
	m = seenTick(m)
	m.reload()
	if got, _ := m.a.Store.Space(sp.Account, sp.Name); got.Unread != 0 {
		t.Fatalf("shown a moment, still %d unread", got.Unread)
	}
	// a reply arrives while it's on the screen
	lastFake.AddChat(fake.ChatMessage{Space: sp.Name, Sender: "users/2", Text: "one more thing", Created: time.Now().Add(time.Second)})
	if _, errs := m.a.SyncAll(context.Background()); len(errs) > 0 {
		t.Fatal(errs)
	}
	m.reload()
	if got, _ := m.a.Store.Space(sp.Account, sp.Name); got.Unread == 0 {
		t.Fatal("setup: the reply didn't arrive unread")
	}
	m = seenTick(m) // the reply is drawn: its moment starts
	if got, _ := m.a.Store.Space(sp.Account, sp.Name); got.Unread == 0 {
		t.Fatal("the reply was seen the moment it was drawn")
	}
	time.Sleep(80 * time.Millisecond)
	m = seenTick(m)
	m.reload()
	if got, _ := m.a.Store.Space(sp.Account, sp.Name); got.Unread != 0 {
		t.Fatalf("a reply that came in on the screen wasn't seen: %d unread", got.Unread)
	}
}

// On a narrow screen showing only the list, nothing behind it is seen.
func TestListAloneMarksNothing(t *testing.T) {
	m := quickSeen(model(t))
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	m = nm.(Model)
	if !m.narrow() {
		t.Skip("60 columns isn't narrow here")
	}
	th, _ := m.curThread()
	m = seenTick(m)
	time.Sleep(80 * time.Millisecond)
	m = seenTick(m)
	if th, _ := m.a.Store.Thread(th.Account, th.ID); !th.Unread() {
		t.Fatal("marked read while only the list was on the screen")
	}
}

// read_after = 0: only opening it marks it read.
func TestReadAfterZeroOnlyWhenOpened(t *testing.T) {
	m := model(t)
	m.a.Config.ReadAfter.Duration = 0
	th, _ := m.curThread()
	m = seenTick(m)
	time.Sleep(50 * time.Millisecond)
	m = seenTick(m)
	if th, _ := m.a.Store.Thread(th.Account, th.ID); !th.Unread() {
		t.Fatal("read_after = 0 marked it read without opening it")
	}
}

func unreadThreads(m Model) (ids []string) {
	for _, th := range m.threads {
		if th.Unread() {
			ids = append(ids, th.ID)
		}
	}
	return ids
}

// Sitting in the Unread section reads only what you went to: the thread
// read there stays on the list (the cursor doesn't jump to the next one),
// and the next one waits until you go to it.
func TestUnreadSectionDoesntReadItself(t *testing.T) {
	m := quickSeen(model(t))
	for i, s := range m.sections {
		if s.Label == "UNREAD" {
			m.sec = i
		}
	}
	m.reload()
	ids := unreadThreads(m)
	if len(ids) < 2 {
		t.Fatalf("setup: want 2 unread in Unread, have %v", ids)
	}
	first, _ := m.curThread()
	for i := 0; i < 6; i++ {
		m = seenTick(m)
		time.Sleep(70 * time.Millisecond)
		m.reload()
	}
	if th, _ := m.a.Store.Thread(first.Account, first.ID); th.Unread() {
		t.Fatal("the thread you went to wasn't read")
	}
	if cur, _ := m.curThread(); cur.ID != first.ID {
		t.Fatalf("the list jumped: cursor on %s, not the one just read (%s)", cur.ID, first.ID)
	}
	for _, id := range ids[1:] {
		if th, _ := m.a.Store.Thread("work", id); !th.Unread() {
			t.Fatalf("%s was read without going to it", id)
		}
	}
	m = press(m, "j") // now you go to the next one
	for i := 0; i < 3; i++ {
		m = seenTick(m)
		time.Sleep(70 * time.Millisecond)
	}
	if cur, _ := m.curThread(); cur.Unread() {
		t.Fatal("the one you went to wasn't read")
	}
	m = press(m, "tab") // leaving the section lets the read ones go
	m = press(m, "shift+tab")
	for _, th := range m.threads {
		if th.ID == first.ID {
			t.Fatal("back in Unread, the read thread is still listed")
		}
	}
}

// What the list moves under the cursor (starting up, a reload) waits for
// a key; a key while it's shown counts as looking at it.
func TestMovedUnderYouWaitsForAKey(t *testing.T) {
	m := model(t)
	m.a.Config.ReadAfter.Duration = 60 * time.Millisecond
	th, _ := m.curThread()
	for i := 0; i < 3; i++ {
		m = seenTick(m)
		time.Sleep(70 * time.Millisecond)
	}
	if got, _ := m.a.Store.Thread(th.Account, th.ID); !got.Unread() {
		t.Fatal("read at start-up without a key")
	}
	m.userMoved = true // any key
	for i := 0; i < 3; i++ {
		m = seenTick(m)
		time.Sleep(70 * time.Millisecond)
	}
	if got, _ := m.a.Store.Thread(th.Account, th.ID); got.Unread() {
		t.Fatal("looked at after a key, still unread")
	}
}

// A chat scrolled up doesn't show its newest messages: nothing is seen
// until you're at its end.
func TestScrolledUpChatIsntSeen(t *testing.T) {
	m := quickSeen(model(t))
	m.tab = tabChat
	m.reload()
	for i := 0; i < m.count(); i++ {
		if sp, ok := m.curSpace(); ok && sp.Unread > 0 {
			break
		}
		m = press(m, "j")
	}
	sp, _ := m.curSpace()
	var long []store.ChatMessage
	for i := 0; i < 80; i++ { // a chat longer than the screen, read up to here
		long = append(long, store.ChatMessage{Account: sp.Account, Name: fmt.Sprintf("%s/messages/old%02d", sp.Name, i), Space: sp.Name,
			Sender: "users/2", SenderName: "Old", Text: fmt.Sprintf("old line %d", i), Created: 1000 + int64(i)})
	}
	if err := m.a.Store.PutChatMessages(long); err != nil {
		t.Fatal(err)
	}
	m.reload()
	m.loadPreview(true)
	m.scroll = 0
	m.fixView()
	if m.atBottom {
		t.Fatalf("setup: the chat fits on the screen: %d msgs, %d lines, scroll %d, space %s", len(m.chatMsgs), len(m.preview), m.scroll, sp.Name)
	}
	m.userMoved = true
	for i := 0; i < 3; i++ {
		m = seenTick(m)
		time.Sleep(70 * time.Millisecond)
	}
	if got, _ := m.a.Store.Space(sp.Account, sp.Name); got.Unread == 0 {
		t.Fatal("seen while scrolled up")
	}
	m.scroll, m.userMoved = 1<<30, true // scrolled down to the end
	m.fixView()
	for i := 0; i < 3; i++ {
		m = seenTick(m)
		time.Sleep(70 * time.Millisecond)
	}
	if got, _ := m.a.Store.Space(sp.Account, sp.Name); got.Unread != 0 {
		t.Fatalf("at the end a moment, still %d unread", got.Unread)
	}
}

// A popup over the right pane hides it; closing it shows it again.
func TestPopupHidesWhatsBehind(t *testing.T) {
	for _, md := range []mode{modeFind, modeCommand, modeQueue, modeNews, modeConvo, modePick, modeReact, modeWhen} {
		m := quickSeen(model(t))
		th, _ := m.curThread()
		m.mode = md
		for i := 0; i < 3; i++ {
			m = seenTick(m)
			time.Sleep(70 * time.Millisecond)
		}
		if got, _ := m.a.Store.Thread(th.Account, th.ID); !got.Unread() {
			t.Fatalf("mode %d: read while a popup covered it", md)
		}
		m.mode, m.userMoved = modeNormal, true
		for i := 0; i < 3; i++ {
			m = seenTick(m)
			time.Sleep(70 * time.Millisecond)
		}
		if got, _ := m.a.Store.Thread(th.Account, th.ID); got.Unread() {
			t.Fatalf("mode %d: shown again a moment, still unread", md)
		}
	}
}

// In a tmux window you aren't looking at, nothing is seen.
func TestHiddenTmuxPaneSeesNothing(t *testing.T) {
	m := quickSeen(model(t))
	th, _ := m.curThread()
	paneLookedFn = func() bool { return false }
	defer func() { paneLookedFn = func() bool { return true } }()
	for i := 0; i < 3; i++ {
		m = seenTick(m)
		time.Sleep(70 * time.Millisecond)
	}
	if got, _ := m.a.Store.Thread(th.Account, th.ID); !got.Unread() {
		t.Fatal("read in a tmux window nobody was looking at")
	}
	paneLookedFn = func() bool { return true }
	for i := 0; i < 3; i++ {
		m = seenTick(m)
		time.Sleep(70 * time.Millisecond)
	}
	if got, _ := m.a.Store.Thread(th.Account, th.ID); got.Unread() {
		t.Fatal("looked at again a moment, still unread")
	}
}

// A mail that arrived in the shown thread but isn't drawn yet keeps the
// thread unread at Gmail until it has been on the screen a moment.
func TestMailNotDrawnYetKeepsThreadUnread(t *testing.T) {
	m := quickSeen(model(t))
	for i := 0; i < m.count() && len(m.msgs) < 2; i++ {
		m = press(m, "j")
	}
	th, _ := m.curThread()
	if len(m.msgs) < 2 {
		t.Fatalf("setup: no thread of several mails")
	}
	_ = m.a.Store.SetThreadLabels(th.Account, th.ID, []string{"UNREAD"}, nil)
	m.reload()
	if th, _ = m.curThread(); !th.Unread() {
		t.Fatal("setup: not unread")
	}
	m.userMoved = true
	m.msgs = m.msgs[:len(m.msgs)-1] // as if the newest landed after the last draw
	for i := 0; i < 3; i++ {
		m = seenTick(m)
		time.Sleep(70 * time.Millisecond)
	}
	if got, _ := m.a.Store.Thread(th.Account, th.ID); !got.Unread() {
		t.Fatal("the thread was marked read with a message not yet drawn")
	}
	m.loadPreview(true) // drawn now: read after its moment
	for i := 0; i < 3; i++ {
		m = seenTick(m)
		time.Sleep(70 * time.Millisecond)
	}
	if got, _ := m.a.Store.Thread(th.Account, th.ID); got.Unread() {
		t.Fatal("drawn a moment, still unread")
	}
}

// Archiving slides the next thread under the cursor: that one isn't seen
// until your next key (you didn't go there; your archive moved it).
func TestArchiveDoesntReadTheNextThread(t *testing.T) {
	m := quickSeen(model(t))
	var next string
	for i, th := range m.threads {
		if i > m.sel && th.Unread() {
			next = th.ID
			break
		}
	}
	if next == "" {
		t.Skip("no unread thread after the first")
	}
	for m.threads[m.sel+1].ID != next {
		m = press(m, "j")
	}
	nm, _ := m.Update(keyMsgOf("e"))
	m = nm.(Model)
	if cur, _ := m.curThread(); cur.ID != next {
		t.Fatalf("setup: after e the cursor is on %s, not %s", cur.ID, next)
	}
	for i := 0; i < 4; i++ {
		m = seenTick(m)
		time.Sleep(70 * time.Millisecond)
	}
	if th, _ := m.a.Store.Thread("work", next); !th.Unread() {
		t.Fatal("the thread the archive slid under the cursor was marked read")
	}
	if cur, _ := m.curThread(); cur.ID != next {
		t.Fatalf("setup: the cursor left %s", next)
	}
	m.userMoved = true // a key while it's shown: you're looking at it now
	for i := 0; i < 4; i++ {
		m = seenTick(m)
		time.Sleep(70 * time.Millisecond)
	}
	if th, _ := m.a.Store.Thread("work", next); th.Unread() {
		t.Fatal("looked at a moment after a key, still unread")
	}
}

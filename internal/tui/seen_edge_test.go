package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
	"github.com/Theyashsawarkar/narada/internal/store"
	"github.com/Theyashsawarkar/narada/internal/whatsapp"
)

// E1: a Google Chat message that reached the local copy after the screen
// last drew the chat (the daemon wrote it; the screen reloads after the
// seen step in the same tick) is marked read although it was never shown.
func TestE2ESeenDoesNotReadUnshownChatMessage(t *testing.T) {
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
		t.Fatalf("setup: no unread chat: %+v", sp)
	}
	m = seenTick(m) // starts counting what is shown now
	// a new message lands in the local copy; the screen hasn't drawn it yet
	newAt := time.Now().Add(2 * time.Second)
	lastFake.AddChat(fake.ChatMessage{Space: sp.Name, Sender: "users/2", Text: "never on screen", Created: newAt})
	if _, errs := m.a.SyncAll(context.Background()); len(errs) > 0 {
		t.Fatal(errs)
	}
	for _, c := range m.chatMsgs {
		if c.Text == "never on screen" {
			t.Fatal("setup: the screen already shows it")
		}
	}
	time.Sleep(80 * time.Millisecond)
	m = seenTick(m) // marks what was shown
	m.reload()
	if got, _ := m.a.Store.Space(sp.Account, sp.Name); got.Unread == 0 {
		t.Fatalf("a message that was never on the screen was marked read (space %s)", sp.Name)
	}
}

// E2: the same on WhatsApp: read receipts go for a message never shown.
func TestE2ESeenDoesNotReceiptUnshownWhatsApp(t *testing.T) {
	m, w := waModel(t, "919800000001@s.whatsapp.net")
	m = quickSeen(m)
	w.Receive(whatsapp.Message{ID: "SHOWN1", Chat: "919800000001@s.whatsapp.net", Sender: "919800000001@s.whatsapp.net", Text: "shown one", Time: time.Now()})
	time.Sleep(50 * time.Millisecond)
	m.reload()
	m.loadPreview(true)
	sp, _ := m.curSpace()
	if sp.Unread == 0 {
		t.Fatalf("setup: chat not unread: %+v", sp)
	}
	m = seenTick(m)
	w.Receive(whatsapp.Message{ID: "UNSHOWN1", Chat: "919800000001@s.whatsapp.net", Sender: "919800000001@s.whatsapp.net", Text: "not drawn yet", Time: time.Now().Add(time.Second)})
	time.Sleep(50 * time.Millisecond)
	time.Sleep(80 * time.Millisecond)
	m = seenTick(m)
	un, _ := m.a.Store.UnreadChatMessages(store.WhatsAppAccount, "919800000001@s.whatsapp.net")
	if len(un) == 0 {
		t.Fatal("a WhatsApp message never on the screen was marked seen (and a read receipt queued for it)")
	}
}

// E3: the search window covers what's open like help does; nothing
// behind it should be marked read.
func TestE2ENothingSeenUnderSearchWindow(t *testing.T) {
	m := quickSeen(model(t))
	th, _ := m.curThread()
	m = press(m, "/")
	if m.mode != modeFind {
		t.Skipf("/ opened mode %v", m.mode)
	}
	m = seenTick(m)
	time.Sleep(80 * time.Millisecond)
	m = seenTick(m)
	if th, _ := m.a.Store.Thread(th.Account, th.ID); !th.Unread() {
		t.Fatal("marked read while the search window covered it")
	}
}

// E9: sending resolves a picked name only as a whole tag; regex
// characters in a name are literal; a picked name inside an address
// (no space before the @) stays as written.
func TestE2EResolveTagsEdges(t *testing.T) {
	m, _ := waModel(t, "919800000001@s.whatsapp.net")
	sp, _ := m.curSpace()
	set := func() {
		m.taggedIn = sp.Name
		m.tagged = map[string]string{"Dana": "919800000011", "R. (Dev)+": "919800000012"}
	}
	set()
	if got := m.resolveTags("hi @R. (Dev)+ and @Dana!"); got != "hi @919800000012 and @919800000011!" {
		t.Fatalf("regex name / punctuation: %q", got)
	}
	set()
	if got := m.resolveTags("@Danae and @RX (Dev)+"); got != "@Danae and @RX (Dev)+" {
		t.Fatalf("longer names touched: %q", got)
	}
	set()
	if got := m.resolveTags("write to dana@Dana or @Dana"); got != "write to dana@Dana or @919800000011" {
		t.Fatalf("a picked name inside an address was turned into a tag: %q", got)
	}
	// picked in another chat: nothing changes
	m.tagged, m.taggedIn = map[string]string{"Dana": "919800000011"}, "other@g.us"
	if got := m.resolveTags("@Dana"); got != "@Dana" {
		t.Fatalf("a name picked in another chat was resolved: %q", got)
	}
}

// E11 (expected to pass): a chat marked once isn't marked again every tick.
func TestE2ENoDoubleMark(t *testing.T) {
	m, w := waModel(t, "919800000001@s.whatsapp.net")
	m = quickSeen(m)
	w.Receive(whatsapp.Message{ID: "D1", Chat: "919800000001@s.whatsapp.net", Sender: "919800000001@s.whatsapp.net", Text: "x", Time: time.Now()})
	time.Sleep(50 * time.Millisecond)
	m.reload()
	m.loadPreview(true)
	for i := 0; i < 5; i++ {
		m = seenTick(m)
		time.Sleep(80 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if len(w.Read) > 1 {
		t.Fatalf("receipts sent %d times: %v", len(w.Read), w.Read)
	}
}

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/store"
)

// Opening a chat with unread messages (Enter) sends their read receipts.
func TestEnterOnAChatSendsReceipts(t *testing.T) {
	const amma = "919800000001@s.whatsapp.net"
	m, w := waModel(t, amma)
	m.focus = 0
	if sp, _ := m.a.Store.Space(store.WhatsAppAccount, amma); sp.Unread != 2 {
		t.Fatalf("setup: %d unread", sp.Unread)
	}
	nm, cmd := m.Update(keyMsgOf("enter"))
	m = runCmds(nm.(Model), cmd)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sp, _ := m.a.Store.Space(store.WhatsAppAccount, amma); sp.Unread == 0 && len(w.Read) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	sp, _ := m.a.Store.Space(store.WhatsAppAccount, amma)
	if sp.Unread != 0 {
		t.Fatalf("still %d unread", sp.Unread)
	}
	if !strings.Contains(strings.Join(w.Read, " "), amma) {
		t.Fatalf("no read receipt for her messages: %v", w.Read)
	}
}

// Search finds WhatsApp messages: in the chat you're on, and across
// WhatsApp from its tab.
func TestSearchFindsWhatsAppMessages(t *testing.T) {
	const amma = "919800000001@s.whatsapp.net"
	m, _ := waModel(t, amma)
	m.wa, m.tab = true, tabChat
	m.openFinder()
	if m.find.scope != scopeSpace {
		t.Fatalf("setup: scope %v", m.find.scope)
	}
	m = typeText(m, "curtains")
	m = runSearch(t, m)
	if len(m.find.chat) != 1 {
		t.Fatalf("in her chat: %d found", len(m.find.chat))
	}
	m.find.scope = scopeAllChat
	m = runSearch(t, m)
	if len(m.find.chat) != 1 {
		t.Fatalf("across WhatsApp: %d found", len(m.find.chat))
	}
}

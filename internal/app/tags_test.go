package app

import (
	"context"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/store"
	"github.com/Theyashsawarkar/narada/internal/whatsapp"
)

// A tag that came as WhatsApp's hidden id (before WhatsApp said whose it
// was) gets its phone number once WhatsApp tells it, so it shows by name.
func TestHiddenTagsAreRepaired(t *testing.T) {
	a, w := setupWhatsApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := a.StartWhatsApp(ctx); err != nil {
		t.Fatal(err)
	}
	const group, hidden, pn = "120363000000000001@g.us", "123456789012345", "919800000055"
	w.Receive(whatsapp.Message{ID: "TAG1", Chat: group, Sender: "919800000002@s.whatsapp.net", SenderName: "Ravi",
		Text: "ask @" + hidden + " and @987654321098765 about it", Time: time.Now()})
	w.Hidden = map[string]string{hidden: pn}
	w.Emit(whatsapp.Event{Contacts: map[string]string{pn + "@s.whatsapp.net": "Meera"}})
	m, err := a.Store.ChatMessage(store.WhatsAppAccount, waName(group, "TAG1"))
	if err != nil || m.Text != "ask @"+pn+" and @987654321098765 about it" {
		t.Fatalf("tag not repaired as a whole tag: %q %v", m.Text, err)
	}
	if left, _ := a.Store.HiddenTags(10); len(left) != 1 || left[0] != "987654321098765" {
		t.Fatalf("still hidden: %v", left)
	}
}

package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func tagStore(t *testing.T) *Store {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// E4: a repair rewrites "@<hidden id>" inside a link (not a tag).
func TestE2ERenameTagsLeavesLinksAlone(t *testing.T) {
	s := tagStore(t)
	const hid, pn = "123456789012345", "919800000055"
	text := "profile https://example.com/@" + hid + " and ask @" + hid
	if err := s.PutChatMessages([]ChatMessage{{Account: WhatsAppAccount, Name: "g@g.us/M1", Space: "g@g.us", Sender: "919800000002@s.whatsapp.net", Text: text, Created: time.Now().UnixMilli()}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameTags(map[string]string{hid: pn}); err != nil {
		t.Fatal(err)
	}
	m, _ := s.ChatMessage(WhatsAppAccount, "g@g.us/M1")
	want := "profile https://example.com/@" + hid + " and ask @" + pn
	if m.Text != want {
		t.Fatalf("repair touched the link:\n got %q\nwant %q", m.Text, want)
	}
}

// E5: the @n badge counts a tag of a longer number that merely starts
// with yours (LIKE '%@<mine>%').
func TestE2EMentionCountsWholeNumberOnly(t *testing.T) {
	s := tagStore(t)
	if err := s.AddWhatsApp("+919876500000", "919876500000@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	_ = s.PutSpace(Space{Account: WhatsAppAccount, Name: "g@g.us", Type: "SPACE", DisplayName: "g"})
	now := time.Now().UnixMilli()
	_ = s.PutChatMessages([]ChatMessage{
		{Account: WhatsAppAccount, Name: "g@g.us/A", Space: "g@g.us", Sender: "919800000002@s.whatsapp.net", Text: "ping @9198765000001234 please", Created: now},
	})
	if n := s.MentionCounts(WhatsAppAccount, "919876500000")["g@g.us"]; n != 0 {
		t.Fatalf("a tag of another (longer) number counted as tagging you: %d", n)
	}
}

// E6: Google Chat's @n counts "@Priyanka" as a mention of "Priya".
func TestE2EMentionCountsWholeNameOnly(t *testing.T) {
	s := tagStore(t)
	_ = s.AddAccount(Account{Name: "work", Chat: true})
	_ = s.PutSpace(Space{Account: "work", Name: "spaces/x", Type: "SPACE", DisplayName: "x"})
	_ = s.PutChatMessages([]ChatMessage{{Account: "work", Name: "spaces/x/messages/1", Space: "spaces/x", Sender: "users/9", Text: "@Priyanka can you check", Created: time.Now().UnixMilli()}})
	if n := s.MentionCounts("work", "Priya")["spaces/x"]; n != 0 {
		t.Fatalf("@Priyanka counted as a mention of Priya: %d", n)
	}
}

// E7: performance: HiddenTags + RenameTags over many tagged messages.
func TestE2ERepairManyMessagesIsQuick(t *testing.T) {
	s := tagStore(t)
	var msgs []ChatMessage
	now := time.Now().UnixMilli()
	for i := 0; i < 30000; i++ {
		msgs = append(msgs, ChatMessage{Account: WhatsAppAccount, Name: fmt.Sprintf("g@g.us/M%d", i), Space: "g@g.us",
			Sender: "919800000002@s.whatsapp.net", Text: fmt.Sprintf("hi @1234567890%05d and @9876543210%05d", i%500, i), Created: now + int64(i)})
	}
	if err := s.PutChatMessages(msgs); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	hidden, err := s.HiddenTags(2000)
	if err != nil {
		t.Fatal(err)
	}
	to := map[string]string{}
	for _, h := range hidden[:min(500, len(hidden))] {
		to[h] = "91980000" + h[len(h)-4:]
	}
	n, err := s.RenameTags(to)
	el := time.Since(t0)
	t.Logf("hidden=%d renamed=%d in %v", len(hidden), n, el)
	// about half a second normally: the limit only catches a blowup (a
	// scan per tag), not a busy machine
	if el > 15*time.Second*raceSlowdown {
		t.Fatalf("repair took %v", el)
	}
	// a second Contacts event with nothing new to learn: cheap?
	t1 := time.Now()
	_, _ = s.HiddenTags(2000)
	t.Logf("second HiddenTags scan %v", time.Since(t1))
}

// Searching a tagged person's name finds the messages that tag them.
func TestSearchFindsTagsByName(t *testing.T) {
	s := tagStore(t)
	_ = s.AddWhatsApp("+919876500000", "919876500000@s.whatsapp.net")
	_ = s.PutUser(WhatsAppAccount, "919800000011@s.whatsapp.net", "Dana Reyes", "")
	_ = s.PutChatMessages([]ChatMessage{{Account: WhatsAppAccount, Name: "g/T1", Space: "g", Sender: "919800000012@s.whatsapp.net", Text: "ask @919800000011 about it", Created: 5}})
	hits, err := s.SearchChat([]string{WhatsAppAccount}, "dana", 10, "")
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits %v %v", hits, err)
	}
	// a longer number that only starts like hers isn't her
	_ = s.PutChatMessages([]ChatMessage{{Account: WhatsAppAccount, Name: "g/T2", Space: "g", Sender: "919800000012@s.whatsapp.net", Text: "call @9198000000119 now", Created: 6}})
	if hits, _ := s.SearchChat([]string{WhatsAppAccount}, "dana", 10, ""); len(hits) != 1 {
		t.Fatalf("a longer number matched as Dana's tag: %v", hits)
	}
}

// Printed text and JSON name tags: by name, you as the reader calls you,
// plain spaces; the JSON keeps the number and says who it is.
func TestPrintedTagsByName(t *testing.T) {
	s := tagStore(t)
	_ = s.AddWhatsApp("+919876500000", "919876500000@s.whatsapp.net")
	_ = s.PutUser(WhatsAppAccount, "919800000011@s.whatsapp.net", "Dana Reyes", "")
	named := s.TagNamer("the user")
	if got := named("@919800000011 and @919876500000, see @919800000099"); got != "@Dana Reyes and @the user, see @919800000099" {
		t.Fatalf("%q", got)
	}
	msgs := []ChatMessage{{Account: WhatsAppAccount, Space: "g@g.us", Text: "@919800000011 @919876500000 @919800000011"}}
	s.WithTags(msgs)
	if len(msgs[0].Tags) != 2 || msgs[0].Tags[0] != (Tag{Number: "919800000011", Name: "Dana Reyes"}) || !msgs[0].Tags[1].You {
		t.Fatalf("%+v", msgs[0].Tags)
	}
}

// A group member known only by the name they show in chats is found by it
// in messages that tag them, and "@Name" (as the tag reads) works too.
func TestSearchFindsTagsByShownName(t *testing.T) {
	s := tagStore(t)
	_ = s.AddWhatsApp("+919876500000", "919876500000@s.whatsapp.net")
	_ = s.PutChatMessages([]ChatMessage{
		{Account: WhatsAppAccount, Name: "g@g.us/S1", Space: "g@g.us", Sender: "919800000003@s.whatsapp.net", SenderName: "Sneha", Text: "I'm in", Created: 1},
		{Account: WhatsAppAccount, Name: "g@g.us/S2", Space: "g@g.us", Sender: "919876500000@s.whatsapp.net", SenderName: "You", Text: "@919800000003 see you at 6", Created: 2},
	})
	for _, q := range []string{"sneha see", "@Sneha see"} {
		hits, err := s.SearchChat([]string{WhatsAppAccount}, q, 10, "")
		if err != nil || len(hits) != 1 || hits[0].Name != "g@g.us/S2" {
			t.Fatalf("%q: %+v %v", q, hits, err)
		}
	}
}

package whatsapp

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// The real key store opens on narada's SQLite driver, private, unlinked
// (nothing here goes online).
func TestOpenKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "whatsapp.db")
	c, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.Linked() || c.Me() != "" {
		t.Fatal("a fresh store is linked")
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("keys file: %v %v", st.Mode(), err)
	}
	if err := c.Connect(func(Event) {}); err == nil {
		t.Fatal("connected without linking")
	}
}

func TestText(t *testing.T) {
	for _, c := range []struct {
		msg  *waE2E.Message
		want string
	}{
		{&waE2E.Message{Conversation: proto.String("hi")}, "hi"},
		{&waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String(" sunset ")}}, "📷 Photo: sunset"},
		{&waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true)}}, "🎤 Voice message"},
		{&waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("bill.pdf")}}, "📎 bill.pdf"},
		{&waE2E.Message{}, ""},
	} {
		if got := Text(c.msg); got != c.want {
			t.Errorf("Text = %q, want %q", got, c.want)
		}
	}
	if Digits("+91 98765-43210") != "919876543210" || PhoneJID("+1 555") != "1555@s.whatsapp.net" || !IsGroup("1203@g.us") {
		t.Fatal("phone helpers")
	}
}

// "@<phone number>" in the text tags that person; anything else stays plain.
func TestOutgoingTags(t *testing.T) {
	send := func(text string, hidden map[string]string, quote *Message) *waE2E.Message {
		text, tagged := tagAs(text, hidden)
		return outgoing("1@s.whatsapp.net", text, tagged, quote)
	}
	if m := send("hello", nil, nil); m.GetConversation() != "hello" {
		t.Fatalf("plain text: %v", m)
	}
	m := send("@919800000077 Sir, please check. Mail me@x.com, call @12", nil, nil)
	got := m.GetExtendedTextMessage().GetContextInfo().GetMentionedJID()
	if len(got) != 1 || got[0] != "919800000077@s.whatsapp.net" {
		t.Fatalf("tagged: %v", got)
	}
	q := send("ok @919800000077 @919800000077", nil, &Message{ID: "A", Sender: "1@s.whatsapp.net", Text: "hi"})
	ci := q.GetExtendedTextMessage().GetContextInfo()
	if ci.GetStanzaID() != "A" || len(ci.GetMentionedJID()) != 1 {
		t.Fatalf("quote and tag: %v", ci)
	}
	if ci.RemoteJID != nil {
		t.Fatal("a reply in the same chat names no other chat")
	}
	// replying privately: the quoted message is in a group
	p := outgoing("1@s.whatsapp.net", "about this", nil, &Message{ID: "G1", Chat: "120363000000000001@g.us", Sender: "2@s.whatsapp.net", Text: "plan?"})
	if got := p.GetExtendedTextMessage().GetContextInfo().GetRemoteJID(); got != "120363000000000001@g.us" {
		t.Fatalf("a private reply must name the group it quotes, got %q", got)
	}
}

// A group that knows its members by hidden ids takes a tag only by that id, in
// the text and in the list; one that still uses numbers takes the number.
func TestTagsInHiddenIDGroup(t *testing.T) {
	pn := func(u string) types.JID { return types.NewJID(u, types.DefaultUserServer) }
	lid := func(u string) types.JID { return types.NewJID(u, types.HiddenUserServer) }
	info := &types.GroupInfo{Participants: []types.GroupParticipant{
		{JID: lid("111111111111111"), LID: lid("111111111111111"), PhoneNumber: pn("919800000001")},
		{JID: lid("222222222222222"), PhoneNumber: pn("919800000002")},
	}}
	const text = "@919800000001 and @919800000002, ask @919800000009. Not ops@919800000001"

	info.AddressingMode = types.AddressingModeLID
	got, tagged := tagAs(text, hiddenIDs(info))
	if got != "@111111111111111 and @222222222222222, ask @919800000009. Not ops@919800000001" {
		t.Fatalf("text: %q", got)
	}
	if want := []string{"111111111111111@lid", "222222222222222@lid", "919800000009@s.whatsapp.net"}; !slices.Equal(tagged, want) {
		t.Fatalf("tagged %v, want %v", tagged, want)
	}

	info.AddressingMode = types.AddressingModePN
	got, tagged = tagAs(text, hiddenIDs(info))
	if got != text || tagged[0] != "919800000001@s.whatsapp.net" {
		t.Fatalf("by number: %q %v", got, tagged)
	}
}

// A file's caption tags like a message does.
func TestCaptionTags(t *testing.T) {
	_, tagged := tagAs("@919800000001 please test this build", nil)
	if ci := contextFor("1@g.us", tagged, nil); len(ci.GetMentionedJID()) != 1 {
		t.Fatalf("caption context: %v", ci)
	}
	if contextFor("1@g.us", nil, nil) != nil {
		t.Fatal("nothing tagged or quoted: no context")
	}
}

package whatsapp

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// offline is a client that is never connected, whose keys know that hidden
// id 111111111111111 is +919800000001.
func offline(t *testing.T) *Client {
	t.Helper()
	cl, err := Open(context.Background(), filepath.Join(t.TempDir(), "keys.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.store.Close() })
	cl.c.Store.LIDs = cl.store.LIDMap
	if err := cl.store.LIDMap.PutLIDMapping(context.Background(), types.NewJID("111111111111111", types.HiddenUserServer),
		types.NewJID("919800000001", types.DefaultUserServer)); err != nil {
		t.Fatal(err)
	}
	return cl
}

// An edit's tags come as hidden ids like any message's: they show by name too.
func TestEditedMessageTagsAreNumbers(t *testing.T) {
	cl := offline(t)
	group := types.NewJID("120363000000000001", types.GroupServer)
	edit := &waE2E.Message{ProtocolMessage: cl.c.BuildEdit(group, "M1", outgoing(group.String(), "@111111111111111 at 6",
		[]string{"111111111111111@lid"}, nil)).GetEditedMessage().GetMessage().GetProtocolMessage()}
	m, ok := cl.convert(context.Background(), &events.Message{Message: edit, Info: types.MessageInfo{ID: "E1",
		MessageSource: types.MessageSource{Chat: group, Sender: types.NewJID("919800000002", types.DefaultUserServer), IsGroup: true}}})
	if !ok || !m.Edit || m.ID != "M1" || m.Text != "@919800000001 at 6" {
		t.Fatalf("%v %+v", ok, m)
	}
}

// A tag written as the hidden id itself (as a member without a known number
// shows) is a hidden id in the list too, and the same person counts once.
func TestTagByHiddenID(t *testing.T) {
	lid := types.NewJID("111111111111111", types.HiddenUserServer)
	hidden := hiddenIDs(&types.GroupInfo{AddressingMode: types.AddressingModeLID, Participants: []types.GroupParticipant{
		{JID: lid, LID: lid, PhoneNumber: types.NewJID("919800000001", types.DefaultUserServer)},
		{JID: types.NewJID("222222222222222", types.HiddenUserServer)},
	}})
	text, tagged := tagAs("@222222222222222, @111111111111111 and @919800000001", hidden)
	if text != "@222222222222222, @111111111111111 and @111111111111111" ||
		!slices.Equal(tagged, []string{"222222222222222@lid", "111111111111111@lid"}) {
		t.Fatalf("%q %v", text, tagged)
	}
}

// Audio and stickers show no caption: nobody is told of a tag they can't see.
func TestNoTagsWithoutACaption(t *testing.T) {
	cl := offline(t)
	to := types.NewJID("919800000002", types.DefaultUserServer)
	for kind, want := range map[string]int{"image": 1, "gif": 1, "video": 1, "document": 1, "audio": 0, "voice": 0, "sticker": 0} {
		if _, tagged := cl.captionTags(context.Background(), to, kind, "hi @919800000001"); len(tagged) != want {
			t.Errorf("%s: tagged %v", kind, tagged)
		}
	}
}

// When the group can't be asked, the message still goes, tagged by number.
func TestTagsWhenTheGroupCantBeAsked(t *testing.T) {
	text, tagged := offline(t).tags(context.Background(), types.NewJID("120363000000000001", types.GroupServer), "hi @919800000001")
	if text != "hi @919800000001" || !slices.Equal(tagged, []string{"919800000001@s.whatsapp.net"}) {
		t.Fatalf("%q %v", text, tagged)
	}
}

// Each tag becomes its own person: one number that starts another, a tag
// beside punctuation, and what only looks like a tag.
func TestTagEdges(t *testing.T) {
	hidden := map[string]string{"919800000001": "111111111111111", "91980000000": "222222222222222"}
	for in, want := range map[string]string{
		"@91980000000 @919800000001":                                "@222222222222222 @111111111111111",
		"(@919800000001), \"@919800000001\"!\n@919800000001's":      "(@111111111111111), \"@111111111111111\"!\n@111111111111111's",
		"a@919800000001 https://x.com/@919800000001 @919800000001x": "a@919800000001 https://x.com/@919800000001 @919800000001x",
	} {
		if got, _ := tagAs(in, hidden); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
	if !proto.Equal(outgoing("1@g.us", "plain", nil, nil), &waE2E.Message{Conversation: proto.String("plain")}) {
		t.Error("an edit or message without a tag stays plain text")
	}
}

// Package whatsapp links narada to a WhatsApp account as a companion
// device, the way WhatsApp Web is linked, through whatsmeow. It turns
// WhatsApp's events into plain chats and messages for the app layer and
// does what the app asks; it keeps nothing itself except whatsmeow's device keys
// (whatsapp.db). See docs/adr/0005-whatsapp-as-a-linked-device.md.
package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	_ "modernc.org/sqlite" // the keys' database, like the local copy's
)

// Message is one WhatsApp message, as narada keeps it. Chat and Sender
// are JIDs ("919876543210@s.whatsapp.net", "1203…@g.us").
type Message struct {
	ID         string
	Chat       string
	Sender     string
	SenderName string
	Text       string
	Time       time.Time
	FromMe     bool
	Quoted     string // the id of the message this one replies to
	Edit       bool   // Text replaces message ID's text
	Revoke     bool   // message ID was deleted for everyone
	Media      *Media // a photo, GIF, file... it carries
	Ticks      int    // yours: how far it got (TickSent, TickDelivered, TickRead)
	Forwarded  bool   // marked "Forwarded"
	Poll       *Poll  // a poll it asks
	Disappear  int    // seconds: the chat's disappearing-messages timer, as this message says (-1: turned off)
}

// Poll is a poll's question and options; Multi lets people pick several.
type Poll struct {
	Question string
	Options  []string
	Multi    bool
}

// Vote is someone's vote in a poll: the options they picked now (none:
// they took their vote back), as WhatsApp's hashes of the option names
// (see OptionHash).
type Vote struct {
	Chat, Poll, Voter string
	Hashes            [][]byte
	FromMe            bool
}

// How far a message you sent got: the ticks WhatsApp shows beside it.
const (
	TickSent      = 1 // ✓ the server has it
	TickDelivered = 2 // ✓✓ on their phone
	TickRead      = 3 // ✓✓ in blue: read (or played)
)

// Ticks: messages of yours in Chat reached Level.
type Ticks struct {
	Chat  string
	IDs   []string
	Level int
}

// MsgPin: a message pinned in its chat for everyone (On), or unpinned.
type MsgPin struct {
	Chat, Msg string
	On        bool
}

// Chat is a conversation: a person or a group.
type Chat struct {
	JID     string
	Name    string
	Group   bool
	People  int      // a group's members, when known
	Members []string // who they are, when known
	Last    time.Time
	Unread  int // from the phone's history: how many are unread
	// Disappear: the disappearing-messages timer in seconds (0 off), from
	// the phone's history
	Disappear int
}

// Event is what the connection hears. Exactly one part is set.
type Event struct {
	Messages  []Message // new ones, or a page of history
	History   bool      // Messages came from the phone's history
	Progress  int       // with History: how far the phone's sending of it is, 0-100 (0: unknown)
	Chats     []Chat    // names and unread counts
	Read      string    // a chat read on another device ...
	ReadAt    time.Time // ... up to this time
	Contacts  map[string]string
	Ticks     *Ticks     // receipts for messages you sent
	Reactions []Reaction // someone reacted, or took a reaction back
	Votes     []Vote     // someone voted in a poll
	Pin       *MsgPin    // a message pinned or unpinned in a chat
	ChatState *ChatState // a chat archived, pinned, muted or marked unread (on another device)
	Star      *Star      // a message starred or unstarred (on another device)
	Presence  *Presence  // someone online, away or typing
	State     string     // connected, disconnected, logged-out, replaced, banned
	MyName    string     // your WhatsApp profile name, when it's known or changes
	Err       error
}

// ChatState is a change to a chat made on another device; nil parts
// didn't change.
type ChatState struct {
	Chat       string
	Archived   *bool
	Pinned     *bool
	MutedUntil *int64 // ms; -1 for ever, 0 unmuted
	Unread     *bool
}

// Star: a message starred (On) or unstarred.
type Star struct {
	Chat, ID string
	On       bool
}

// Presence is someone's online state, or their typing in a chat.
type Presence struct {
	Who      string
	Chat     string // with Typing: where
	Online   bool
	LastSeen time.Time
	Typing   string // composing, recording or "" (stopped); only with Chat
}

// Reaction is one person's reaction to a message; an empty Emoji takes it back.
type Reaction struct {
	Chat, Msg, Reactor, Emoji string
	FromMe                    bool
}

// Client is a WhatsApp account linked to this machine.
type Client struct {
	c     *whatsmeow.Client
	store *sqlstore.Container

	log       waLog.Logger
	mu        sync.Mutex
	handler   func(Event)
	disappear map[string]int // chat → its disappearing-messages timer (seconds)
}

func init() {
	// what the phone shows under Linked devices
	store.SetOSInfo("narada", [3]uint32{0, 3, 0})
}

// Open opens the device keys in path (made 0600), linked or not.
func Open(ctx context.Context, path string) (*Client, error) {
	sc, err := sqlstore.New(ctx, "sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)", waLog.Noop)
	if err != nil {
		return nil, fmt.Errorf("whatsapp keys: %w", err)
	}
	for _, x := range []string{"", "-wal", "-shm"} {
		_ = os.Chmod(path+x, 0o600)
	}
	dev, err := sc.GetFirstDevice(ctx)
	if err != nil {
		sc.Close()
		return nil, err
	}
	cl := &Client{store: sc, log: newLog(Log, "")}
	cl.c = whatsmeow.NewClient(dev, cl.log.Sub("client"))
	cl.c.EmitAppStateEventsOnFullSync = true // archived, pinned and muted chats from the phone, at linking too
	cl.c.AddEventHandler(cl.event)
	return cl, nil
}

// Linked: this machine has been linked (it may still be logged out by
// the phone later).
func (cl *Client) Linked() bool { return cl.c.Store.ID != nil }

// Me is your own JID ("" before linking).
func (cl *Client) Me() string {
	if cl.c.Store.ID == nil {
		return ""
	}
	return cl.c.Store.ID.ToNonAD().String()
}

// Link links this machine. Without a phone number, show gets each QR
// code to draw (they change every ~20 seconds); with one, show gets the
// eight-character code to type on the phone. Once the phone accepts,
// WhatsApp has the new device reconnect and log in with its new keys:
// Link waits for that (going offline before it makes the phone report
// the link failed) and returns online, handing events to handler like
// Connect.
func (cl *Client) Link(ctx context.Context, phone string, show func(qr, code string), handler func(Event)) error {
	if cl.Linked() {
		return errors.New("already linked")
	}
	loggedIn := make(chan error, 1)
	cl.mu.Lock()
	cl.handler = func(e Event) {
		switch e.State {
		case "connected":
			select {
			case loggedIn <- nil:
			default:
			}
		case "logged-out", "replaced", "banned":
			select {
			case loggedIn <- e.Err:
			default:
			}
		}
		handler(e)
	}
	cl.mu.Unlock()
	qrs, err := cl.c.GetQRChannel(ctx)
	if err != nil {
		return err
	}
	if err := cl.c.Connect(); err != nil {
		return err
	}
	if phone != "" {
		code, err := cl.c.PairPhone(ctx, Digits(phone), true, whatsmeow.PairClientChrome, "Chrome (Linux)")
		if err != nil {
			cl.c.Disconnect()
			return err
		}
		show("", code)
	}
	paired := false
	for it := range qrs {
		if it.Event == whatsmeow.QRChannelEventCode {
			if phone == "" {
				show(it.Code, "")
			}
			continue
		}
		if it == whatsmeow.QRChannelSuccess {
			paired = true
			break
		}
		cl.c.Disconnect()
		switch {
		case it.Error != nil:
			return it.Error
		case it.Event == "timeout":
			return errors.New("timed out: nobody scanned the code")
		}
		return fmt.Errorf("linking failed (%s)", it.Event)
	}
	if !paired {
		cl.c.Disconnect()
		return ctx.Err()
	}
	select {
	case err := <-loggedIn:
		if err != nil {
			cl.c.Disconnect()
			return fmt.Errorf("the phone accepted, but logging in failed: %w", err)
		}
		return nil
	case <-time.After(90 * time.Second):
		cl.c.Disconnect()
		return errors.New("the phone accepted, but WhatsApp never logged this device in; try again")
	case <-ctx.Done():
		cl.c.Disconnect()
		return ctx.Err()
	}
}

// Connect goes online and hands every event to handler, until Close.
func (cl *Client) Connect(handler func(Event)) error {
	if !cl.Linked() {
		return errors.New("WhatsApp is not linked: run `narada whatsapp link`")
	}
	cl.mu.Lock()
	cl.handler = handler
	cl.mu.Unlock()
	if cl.c.IsConnected() {
		return nil // still online from Link
	}
	return cl.c.Connect()
}

func (cl *Client) emit(e Event) {
	cl.mu.Lock()
	h := cl.handler
	cl.mu.Unlock()
	if h != nil {
		h(e)
	}
}

// Close goes offline and closes the keys.
func (cl *Client) Close() {
	cl.c.Disconnect()
	_ = cl.store.Close()
}

// Logout unlinks this machine (it disappears from the phone's Linked
// devices) and forgets the keys.
func (cl *Client) Logout(ctx context.Context) error {
	if !cl.c.IsConnected() {
		if err := cl.c.Connect(); err != nil {
			return err
		}
	}
	return cl.c.Logout(ctx)
}

// Send sends a text message to chat; quote (optional) is the message it
// replies to. Returns the new message's id.
func (cl *Client) Send(ctx context.Context, chat, text string, quote *Message) (string, error) {
	to, err := types.ParseJID(chat)
	if err != nil {
		return "", fmt.Errorf("%q is not a WhatsApp chat: %w", chat, err)
	}
	text, tagged := cl.tags(ctx, to, text)
	msg := outgoing(chat, text, tagged, quote)
	if chat == StatusChat && msg.ExtendedTextMessage == nil {
		msg = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text)}} // statuses are never plain
	}
	if exp := cl.expiration(chat); exp > 0 { // the chat's messages disappear: so does this one
		if msg.ExtendedTextMessage == nil {
			msg = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text)}}
		}
		if msg.ExtendedTextMessage.ContextInfo == nil {
			msg.ExtendedTextMessage.ContextInfo = &waE2E.ContextInfo{}
		}
		msg.ExtendedTextMessage.ContextInfo.Expiration = proto.Uint32(uint32(exp))
	}
	resp, err := cl.c.SendMessage(ctx, to, msg)
	if err != nil {
		return "", err
	}
	return resp.ID, nil
}

// React puts your reaction on a message: sender is who wrote it. An empty
// emoji takes your reaction back.
func (cl *Client) React(ctx context.Context, chat, sender, id, emoji string) error {
	to, err := types.ParseJID(chat)
	if err != nil {
		return fmt.Errorf("%q is not a WhatsApp chat: %w", chat, err)
	}
	from, err := types.ParseJID(sender)
	if err != nil {
		return fmt.Errorf("%q is not a WhatsApp sender: %w", sender, err)
	}
	_, err = cl.c.SendMessage(ctx, to, cl.c.BuildReaction(to, from, id, emoji))
	return err
}

// MarkRead tells the sender (and your other devices) that these
// messages of one chat were read.
func (cl *Client) MarkRead(ctx context.Context, chat string, msgs []Message) error {
	if chat == StatusChat || strings.HasPrefix(chat, StatusChat) {
		return nil // never: viewing a status stays unseen by its sender
	}
	jid, err := types.ParseJID(chat)
	if err != nil {
		return err
	}
	// receipts go per sender (a group has many)
	bySender := map[string][]types.MessageID{}
	for _, m := range msgs {
		if !m.FromMe {
			bySender[m.Sender] = append(bySender[m.Sender], m.ID)
		}
	}
	for sender, ids := range bySender {
		var s types.JID
		if jid.Server == types.GroupServer {
			if s, err = types.ParseJID(sender); err != nil {
				continue
			}
		}
		if err := cl.c.MarkRead(ctx, ids, time.Now(), jid, s); err != nil {
			return err
		}
	}
	return nil
}

// Resolve turns a phone number into the person's chat JID, checking
// they are on WhatsApp.
func (cl *Client) Resolve(ctx context.Context, phone string) (string, error) {
	d := Digits(phone)
	res, err := cl.c.IsOnWhatsApp(ctx, []string{"+" + d})
	if err != nil {
		return "", err
	}
	for _, r := range res {
		if r.IsIn {
			return r.JID.ToNonAD().String(), nil
		}
	}
	return "", fmt.Errorf("+%s is not on WhatsApp", d)
}

// GroupName asks WhatsApp for a group's subject.
func (cl *Client) GroupName(ctx context.Context, chat string) (string, error) {
	jid, err := types.ParseJID(chat)
	if err != nil {
		return "", err
	}
	info, err := cl.c.GetGroupInfo(ctx, jid)
	if err != nil {
		return "", err
	}
	return info.Name, nil
}

// Digits keeps a phone number's digits: "+91 98765-43210" → "919876543210".
func Digits(phone string) string {
	var b strings.Builder
	for _, r := range phone {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// PhoneJID is a phone number's chat JID, without asking WhatsApp.
func PhoneJID(phone string) string { return Digits(phone) + "@" + types.DefaultUserServer }

// statusKind is a status's kind, for the log.
func statusKind(m Message) string {
	if m.Media != nil {
		return m.Media.Kind
	}
	return "text"
}

// messageKinds names the parts a message has, for the log: what a
// dropped status was.
func messageKinds(msg *waE2E.Message) string {
	if msg == nil {
		return "empty"
	}
	var kinds []string
	msg.ProtoReflect().Range(func(f protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		kinds = append(kinds, string(f.Name()))
		return true
	})
	if len(kinds) == 0 {
		return "empty"
	}
	return strings.Join(kinds, ",")
}

// IsGroup: the JID is a group chat.
func IsGroup(jid string) bool { return strings.HasSuffix(jid, "@"+types.GroupServer) }

// ------------------------------------------------------------------ events

func (cl *Client) event(evt any) {
	ctx := context.Background()
	switch e := evt.(type) {
	case *events.Connected:
		cl.emit(Event{State: "connected"})
		if n := cl.c.Store.PushName; n != "" {
			cl.emit(Event{MyName: n})
		}
		cl.emit(Event{Contacts: cl.contacts(ctx)})
		go cl.groups(ctx)
	case *events.Disconnected:
		cl.emit(Event{State: "disconnected"})
	case *events.LoggedOut:
		cl.emit(Event{State: "logged-out", Err: errors.New("the phone unlinked this device: run `narada whatsapp link` again")})
	case *events.StreamReplaced:
		cl.emit(Event{State: "replaced", Err: errors.New("another program connected with these keys")})
	case *events.TemporaryBan:
		cl.emit(Event{State: "banned", Err: errors.New(e.String())})
	case *events.Message:
		if e.Message.GetPollUpdateMessage() != nil {
			if v, ok := cl.vote(ctx, e); ok {
				cl.emit(Event{Votes: []Vote{v}})
			}
			return
		}
		if p := e.Message.GetPinInChatMessage(); p != nil {
			cl.emit(Event{Pin: &MsgPin{Chat: cl.chatJID(ctx, e.Info.Chat), Msg: p.GetKey().GetID(), On: p.GetType() == waE2E.PinInChatMessage_PIN_FOR_ALL}})
			return
		}
		if r, ok := cl.reaction(ctx, e); ok {
			cl.emit(Event{Reactions: []Reaction{r}})
		} else if m, ok := cl.convert(ctx, e); ok {
			if e.Info.Chat == types.StatusBroadcastJID {
				cl.note("status %s by %s stored (%s)", m.ID, m.Sender, statusKind(m))
			}
			cl.emit(Event{Messages: []Message{m}})
		} else if e.Info.Chat == types.StatusBroadcastJID {
			cl.note("status %s by %s dropped: nothing narada shows (%s)", e.Info.ID, e.Info.Sender, messageKinds(e.Message))
		}
	case *events.UndecryptableMessage:
		if e.Info.Chat == types.StatusBroadcastJID {
			cl.note("status %s by %s could not be decrypted (WhatsApp asks the phone to send it again)", e.Info.ID, e.Info.Sender)
		}
	case *events.HistorySync:
		cl.history(ctx, e)
	case *events.Receipt:
		// you read it on your phone (or another linked device)
		if e.IsFromMe && (e.Type == types.ReceiptTypeRead || e.Type == types.ReceiptTypeReadSelf) {
			cl.emit(Event{Read: cl.chatJID(ctx, e.Chat), ReadAt: e.Timestamp})
		}
		// they got or read a message of yours
		if !e.IsFromMe {
			if level := receiptTicks(e.Type, e.IsGroup); level > 0 {
				ids := make([]string, len(e.MessageIDs))
				copy(ids, e.MessageIDs)
				cl.emit(Event{Ticks: &Ticks{Chat: cl.chatJID(ctx, e.Chat), IDs: ids, Level: level}})
			}
		}
	case *events.MarkChatAsRead:
		if e.Action.GetRead() {
			cl.emit(Event{Read: cl.chatJID(ctx, e.JID), ReadAt: e.Timestamp})
		} else {
			cl.emit(Event{ChatState: &ChatState{Chat: cl.chatJID(ctx, e.JID), Unread: new(true)}})
		}
	case *events.Archive:
		cl.emit(Event{ChatState: &ChatState{Chat: cl.chatJID(ctx, e.JID), Archived: new(e.Action.GetArchived())}})
	case *events.Pin:
		cl.emit(Event{ChatState: &ChatState{Chat: cl.chatJID(ctx, e.JID), Pinned: new(e.Action.GetPinned())}})
	case *events.Mute:
		until := int64(0)
		if e.Action.GetMuted() {
			if until = e.Action.GetMuteEndTimestamp(); until == 0 {
				until = -1
			}
		}
		cl.emit(Event{ChatState: &ChatState{Chat: cl.chatJID(ctx, e.JID), MutedUntil: &until}})
	case *events.Star:
		cl.emit(Event{Star: &Star{Chat: cl.chatJID(ctx, e.ChatJID), ID: e.MessageID, On: e.Action.GetStarred()}})
	case *events.ChatPresence:
		typing := ""
		if e.State == types.ChatPresenceComposing {
			typing = "composing"
			if e.Media == types.ChatPresenceMediaAudio {
				typing = "recording"
			}
		}
		cl.emit(Event{Presence: &Presence{Who: cl.chatJID(ctx, e.Sender), Chat: cl.chatJID(ctx, e.Chat), Online: true, Typing: typing}})
	case *events.Presence:
		cl.emit(Event{Presence: &Presence{Who: cl.chatJID(ctx, e.From), Online: !e.Unavailable, LastSeen: e.LastSeen}})
	case *events.PushNameSetting:
		if n := e.Action.GetName(); n != "" {
			cl.emit(Event{MyName: n})
		}
	case *events.PushName:
		cl.emit(Event{Contacts: map[string]string{cl.chatJID(ctx, e.JID): e.NewPushName}})
	case *events.GroupInfo:
		if e.Name != nil {
			cl.emit(Event{Chats: []Chat{{JID: e.JID.String(), Name: e.Name.Name, Group: true}}})
		}
		if len(e.Join) > 0 || len(e.Leave) > 0 {
			go func() {
				if info, err := cl.c.GetGroupInfo(ctx, e.JID); err == nil {
					cl.emit(Event{Chats: []Chat{{JID: e.JID.String(), Name: info.Name, Group: true, Members: cl.members(ctx, info.Participants), People: len(info.Participants)}}})
				}
			}()
		}
	}
}

// members are a group's people, by phone number where WhatsApp knows it.
func (cl *Client) members(ctx context.Context, ps []types.GroupParticipant) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		j := p.JID
		if !p.PhoneNumber.IsEmpty() {
			j = p.PhoneNumber
		}
		out = append(out, cl.chatJID(ctx, j))
	}
	return out
}

// groups tells how many people each of your groups has (one call for all).
func (cl *Client) groups(ctx context.Context) {
	gs, err := cl.c.GetJoinedGroups(ctx)
	if err != nil {
		return
	}
	var chats []Chat
	for _, g := range gs {
		d := 0
		if g.IsEphemeral {
			d = int(g.DisappearingTimer)
		}
		cl.SetDisappearing(g.JID.String(), d)
		chats = append(chats, Chat{JID: g.JID.String(), Name: g.Name, Group: true, People: len(g.Participants), Members: cl.members(ctx, g.Participants), Disappear: d})
	}
	if len(chats) > 0 {
		cl.emit(Event{Chats: chats})
	}
}

// chatJID: a person's phone-number JID when WhatsApp addressed them by
// their hidden id (LID), so one person is one chat.
// receiptTicks is the ticks a receipt from someone else means. In a group
// each member sends their own, and blue ticks need them all, which narada
// doesn't count: a group message shows at most delivered.
func receiptTicks(t types.ReceiptType, group bool) int {
	level := 0
	switch t {
	case types.ReceiptTypeDelivered:
		level = TickDelivered
	case types.ReceiptTypeRead, types.ReceiptTypePlayed:
		level = TickRead
	}
	if group {
		level = min(level, TickDelivered)
	}
	return level
}

// historyTicks maps a history message's status (WebMessageInfo.Status:
// 2 server ack, 3 delivered, 4 read, 5 played) to ticks.
func historyTicks(status int, group bool) int {
	level := map[int]int{2: TickSent, 3: TickDelivered, 4: TickRead, 5: TickRead}[status]
	if group {
		level = min(level, TickDelivered)
	}
	return level
}

func (cl *Client) chatJID(ctx context.Context, j types.JID) string {
	j = j.ToNonAD()
	if j.Server == types.HiddenUserServer && cl.c.Store.LIDs != nil {
		if pn, err := cl.c.Store.LIDs.GetPNForLID(ctx, j); err == nil && !pn.IsEmpty() {
			return pn.ToNonAD().String()
		}
	}
	return j.String()
}

func (cl *Client) contacts(ctx context.Context) map[string]string {
	if cl.c.Store.Contacts == nil { // not linked yet
		return nil
	}
	all, err := cl.c.Store.Contacts.GetAllContacts(ctx)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for jid, c := range all {
		n := firstNonEmpty(c.FullName, c.FirstName, c.BusinessName)
		if n == "" && c.PushName != "" {
			n = "~" + c.PushName // their own name: not in your contacts
		}
		if n != "" {
			out[cl.chatJID(ctx, jid)] = n
		}
	}
	return out
}

func (cl *Client) history(ctx context.Context, e *events.HistorySync) {
	var chats []Chat
	var msgs []Message
	var reactions []Reaction
	for _, conv := range e.Data.GetConversations() {
		jid, err := types.ParseJID(conv.GetID())
		if err != nil {
			continue
		}
		if jid == types.StatusBroadcastJID {
			// people's statuses: only the ones still up (a day)
			msgs = append(msgs, cl.historyStatuses(ctx, conv.GetMessages())...)
			continue
		}
		if Hidden(jid.String()) || jid.Server == types.BroadcastServer || jid.Server == types.NewsletterServer {
			continue
		}
		ch := Chat{JID: cl.chatJID(ctx, jid), Name: conv.GetName(), Group: jid.Server == types.GroupServer,
			Last: time.Unix(int64(conv.GetConversationTimestamp()), 0), Unread: int(conv.GetUnreadCount()), Disappear: int(conv.GetEphemeralExpiration())}
		cl.SetDisappearing(ch.JID, ch.Disappear)
		chats = append(chats, ch)
		for _, hm := range conv.GetMessages() {
			evt, err := cl.c.ParseWebMessage(jid, hm.GetMessage())
			if err != nil {
				continue
			}
			if m, ok := cl.convert(ctx, evt); ok {
				if m.FromMe {
					m.Ticks = historyTicks(int(hm.GetMessage().GetStatus()), ch.Group)
				}
				msgs = append(msgs, m)
				for _, r := range hm.GetMessage().GetReactions() { // the reactions it had
					reactor, fromMe := r.GetKey().GetParticipant(), r.GetKey().GetFromMe()
					if !ch.Group && reactor == "" {
						reactor = ch.JID
					}
					if j, err := types.ParseJID(reactor); err == nil && reactor != "" {
						reactor = cl.chatJID(ctx, j)
					}
					reactions = append(reactions, Reaction{Chat: m.Chat, Msg: m.ID, Reactor: reactor, Emoji: r.GetText(), FromMe: fromMe})
				}
			}
		}
	}
	pct := int(e.Data.GetProgress())
	if len(chats) > 0 {
		cl.emit(Event{Chats: chats, History: true, Progress: pct})
	}
	if len(msgs) > 0 || len(chats) == 0 {
		cl.emit(Event{Messages: msgs, History: true, Progress: pct})
	}
	if len(reactions) > 0 {
		cl.emit(Event{Reactions: reactions})
	}
	cl.emit(Event{Contacts: cl.contacts(ctx)})
}

// StatusLife is how long a status stays up.
const StatusLife = 24 * time.Hour

// historyStatuses are the statuses in the phone's history that are
// still up.
func (cl *Client) historyStatuses(ctx context.Context, hms []*waHistorySync.HistorySyncMsg) []Message {
	var out []Message
	for _, hm := range hms {
		evt, err := cl.c.ParseWebMessage(types.StatusBroadcastJID, hm.GetMessage())
		if err != nil {
			cl.note("status from history: unreadable: %v", err)
			continue
		}
		if time.Since(evt.Info.Timestamp) > StatusLife {
			continue
		}
		if m, ok := cl.convert(ctx, evt); ok {
			out = append(out, m)
			cl.note("status from history: %s by %s stored", m.ID, m.Sender)
		} else {
			cl.note("status from history: %s by %s dropped: nothing narada shows", evt.Info.ID, evt.Info.Sender)
		}
	}
	return out
}

// reaction is a message that's someone's reaction, as ours.
func (cl *Client) reaction(ctx context.Context, e *events.Message) (Reaction, bool) {
	r := e.Message.GetReactionMessage()
	if r == nil {
		return Reaction{}, false
	}
	info := e.Info
	sender, chat := info.Sender, info.Chat
	if sender.Server == types.HiddenUserServer && info.SenderAlt.Server == types.DefaultUserServer {
		sender = info.SenderAlt
	}
	if chat.Server == types.HiddenUserServer {
		if alt := firstPN(info.SenderAlt, info.RecipientAlt); !alt.IsEmpty() && !info.IsGroup {
			chat = alt
		}
	}
	return Reaction{Chat: cl.chatJID(ctx, chat), Msg: r.GetKey().GetID(), Reactor: cl.chatJID(ctx, sender),
		Emoji: r.GetText(), FromMe: info.IsFromMe}, true
}

// convert turns a whatsmeow message into ours; ok is false for what
// narada doesn't show (status updates, key exchanges, reactions).
func (cl *Client) convert(ctx context.Context, e *events.Message) (Message, bool) {
	info := e.Info
	if info.Chat != types.StatusBroadcastJID && (Hidden(info.Chat.String()) || info.Chat.Server == types.BroadcastServer || info.Chat.Server == types.NewsletterServer) {
		return Message{}, false
	}
	sender := info.Sender
	if sender.Server == types.HiddenUserServer && info.SenderAlt.Server == types.DefaultUserServer {
		sender = info.SenderAlt // the phone number WhatsApp sent beside the hidden id
	}
	chat := info.Chat
	if chat.Server == types.HiddenUserServer {
		if alt := firstPN(info.SenderAlt, info.RecipientAlt); !alt.IsEmpty() && !info.IsGroup {
			chat = alt
		}
	}
	m := Message{ID: info.ID, Chat: cl.chatJID(ctx, chat), Sender: cl.chatJID(ctx, sender), SenderName: info.PushName,
		Time: info.Timestamp, FromMe: info.IsFromMe}
	msg := e.Message
	if pm := msg.GetProtocolMessage(); pm != nil {
		switch pm.GetType() {
		case waE2E.ProtocolMessage_REVOKE:
			m.ID, m.Revoke = pm.GetKey().GetID(), true
			return m, true
		case waE2E.ProtocolMessage_MESSAGE_EDIT:
			m.ID, m.Edit = pm.GetKey().GetID(), true
			m.Text = cl.mentions(ctx, Text(pm.GetEditedMessage()), contextInfo(pm.GetEditedMessage()).GetMentionedJID())
			return m, m.Text != ""
		case waE2E.ProtocolMessage_EPHEMERAL_SETTING:
			secs := int(pm.GetEphemeralExpiration())
			cl.SetDisappearing(m.Chat, secs)
			m.Disappear = secs
			if secs == 0 {
				m.Disappear = -1
			}
			m.Text = DisappearText(secs)
			return m, true
		}
		return Message{}, false
	}
	if e.IsEdit {
		m.Edit = true
	}
	m.Text = Text(msg)
	if m.Text == "" {
		return Message{}, false
	}
	m.Media = media(msg)
	m.Poll = poll(msg)
	if ci := contextInfo(msg); ci != nil {
		if exp := int(ci.GetExpiration()); exp > 0 {
			cl.SetDisappearing(m.Chat, exp)
			m.Disappear = exp
		}
		m.Forwarded = ci.GetIsForwarded()
		m.Quoted = ci.GetStanzaID()
		m.Text = cl.mentions(ctx, m.Text, ci.GetMentionedJID())
	}
	return m, true
}

// reMention is a phone number tagged in a message: "@919800000077".
// It starts the text or follows a space, bracket or quote, so an address
// or a link (ops@…, example.com/@…) isn't one.
var reMention = regexp.MustCompile(`(?:^|[\s(\[{"'“‘«])@(\d{7,15})\b`)

// tags finds the people tagged in a message to chat and returns the text and
// their JIDs as that chat needs them. Most groups now know their members by a
// hidden id: there a tag by phone number is only text, and notifies nobody.
func (cl *Client) tags(ctx context.Context, chat types.JID, text string) (string, []string) {
	if !reMention.MatchString(text) {
		return text, nil
	}
	if chat.Server != types.GroupServer {
		return tagAs(text, nil)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	info, err := cl.c.GetGroupInfo(ctx, chat)
	if err != nil {
		cl.note("tags in %s: asking for its members failed, tagging by phone number: %v", chat, err)
		return tagAs(text, nil)
	}
	hidden := hiddenIDs(info)
	if hidden != nil && cl.c.Store.LIDs != nil { // a member listed without their number
		for _, m := range reMention.FindAllStringSubmatch(text, -1) {
			if hidden[m[1]] == "" {
				if lid, err := cl.c.Store.LIDs.GetLIDForPN(ctx, types.NewJID(m[1], types.DefaultUserServer)); err == nil && !lid.IsEmpty() {
					hidden[m[1]] = lid.User
				}
			}
		}
	}
	return tagAs(text, hidden)
}

// hiddenIDs is each member's hidden id by phone number (and by itself: a tag
// can be written with it), in a group that uses them; nil in one that still
// uses phone numbers.
func hiddenIDs(info *types.GroupInfo) map[string]string {
	if info.AddressingMode != types.AddressingModeLID {
		return nil
	}
	out := map[string]string{}
	for _, p := range info.Participants {
		lid := p.LID
		if lid.IsEmpty() && p.JID.Server == types.HiddenUserServer {
			lid = p.JID
		}
		if lid.IsEmpty() {
			continue
		}
		out[lid.User] = lid.User
		if !p.PhoneNumber.IsEmpty() {
			out[p.PhoneNumber.User] = lid.User
		}
	}
	return out
}

// tagAs lists the people tagged in text, each once: by hidden id (in the text
// too) when hidden knows the number, else by the number itself.
func tagAs(text string, hidden map[string]string) (string, []string) {
	var tagged []string
	for _, m := range reMention.FindAllStringSubmatch(text, -1) {
		jid := m[1] + "@" + types.DefaultUserServer
		if id := hidden[m[1]]; id != "" {
			text = replaceTag(text, m[1], id)
			jid = id + "@" + types.HiddenUserServer
		}
		if !slices.Contains(tagged, jid) {
			tagged = append(tagged, jid)
		}
	}
	return text, tagged
}

// outgoing is the message Send sends: plain text, or (to tag people or
// quote a message) an extended text whose context names them.
func outgoing(chat, text string, tagged []string, quote *Message) *waE2E.Message {
	ci := contextFor(chat, tagged, quote)
	if ci == nil {
		return &waE2E.Message{Conversation: proto.String(text)}
	}
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text), ContextInfo: ci}}
}

// contextFor names the people a message (or a file's caption) tags, so it
// notifies them, and the message it replies to. Nil when it does neither.
func contextFor(chat string, tagged []string, quote *Message) *waE2E.ContextInfo {
	if quote == nil && len(tagged) == 0 {
		return nil
	}
	ci := &waE2E.ContextInfo{MentionedJID: tagged}
	if quote != nil {
		ci.StanzaID = proto.String(quote.ID)
		ci.Participant = proto.String(quote.Sender)
		ci.QuotedMessage = &waE2E.Message{Conversation: proto.String(quote.Text)}
		if quote.Chat != "" && quote.Chat != chat {
			ci.RemoteJID = proto.String(quote.Chat) // replying privately to a group's message
		}
	}
	return ci
}

// mentions turns the "@1234…" WhatsApp puts in the text for each person
// tagged (a hidden id or a phone number) into their phone number, which the
// screen shows by name, whatever they're called by then. A hidden id whose
// number isn't known yet stays; HiddenTags/PhonesOf fix it once it is. A tag
// of you is always your own number, so "you were tagged" can be found.
func (cl *Client) mentions(ctx context.Context, text string, jids []string) string {
	for _, s := range jids {
		j, err := types.ParseJID(s)
		if err != nil || j.User == "" || !strings.Contains(text, "@"+j.User) {
			continue
		}
		pn := ""
		if id := cl.c.Store.ID; id != nil && (j.User == id.User || cl.c.Store.LID.User == j.User) {
			pn = id.User
		} else if p := mustJID(cl.chatJID(ctx, j)); p.Server == types.DefaultUserServer {
			pn = p.User
		}
		if pn != "" && pn != j.User {
			text = replaceTag(text, j.User, pn)
		}
	}
	return text
}

// replaceTag swaps the tag "@from" for "@to", only where it is a whole tag
// (as reMention finds them).
func replaceTag(text, from, to string) string {
	re := regexp.MustCompile(`(^|[\s(\[{"'“‘«])@` + regexp.QuoteMeta(from) + `\b`)
	return re.ReplaceAllString(text, "${1}@"+to)
}

// PhonesOf is the phone number behind each hidden id (its digits) that
// WhatsApp has told this device; ids it hasn't are left out.
func (cl *Client) PhonesOf(ctx context.Context, hidden []string) map[string]string {
	out := map[string]string{}
	for _, h := range hidden {
		j := types.JID{User: h, Server: types.HiddenUserServer}
		if id := cl.c.Store.ID; id != nil && cl.c.Store.LID.User == h {
			out[h] = id.User
		} else if p := mustJID(cl.chatJID(ctx, j)); p.Server == types.DefaultUserServer {
			out[h] = p.User
		}
	}
	return out
}

// name is what you call someone: your contact name, else theirs.
func (cl *Client) name(ctx context.Context, j types.JID) string {
	for _, try := range []types.JID{j, mustJID(cl.chatJID(ctx, j))} {
		if c, err := cl.c.Store.Contacts.GetContact(ctx, try); err == nil && c.Found {
			if n := firstNonEmpty(c.FullName, c.FirstName, c.PushName, c.BusinessName); n != "" {
				return n
			}
		}
	}
	return ""
}

func mustJID(s string) types.JID { j, _ := types.ParseJID(s); return j }

func firstPN(js ...types.JID) types.JID {
	for _, j := range js {
		if j.Server == types.DefaultUserServer {
			return j
		}
	}
	return types.JID{}
}

// Hidden: WhatsApp's own service chats (its announcements), not people.
func Hidden(jid string) bool { return jid == "0@s.whatsapp.net" || strings.HasPrefix(jid, "status@") }

// StatusChat is where people's status updates arrive, and yours go.
const StatusChat = "status@broadcast"

// Known names for WhatsApp's own accounts.
var Known = map[string]string{"13135550002@s.whatsapp.net": "Meta AI", StatusChat: "Status"}

func contextInfo(msg *waE2E.Message) *waE2E.ContextInfo {
	switch {
	case msg.GetExtendedTextMessage() != nil:
		return msg.GetExtendedTextMessage().GetContextInfo()
	case msg.GetImageMessage() != nil:
		return msg.GetImageMessage().GetContextInfo()
	case msg.GetVideoMessage() != nil:
		return msg.GetVideoMessage().GetContextInfo()
	case msg.GetDocumentMessage() != nil:
		return msg.GetDocumentMessage().GetContextInfo()
	case msg.GetAudioMessage() != nil:
		return msg.GetAudioMessage().GetContextInfo()
	case msg.GetLocationMessage() != nil:
		return msg.GetLocationMessage().GetContextInfo()
	case msg.GetContactMessage() != nil:
		return msg.GetContactMessage().GetContextInfo()
	case msg.GetStickerMessage() != nil:
		return msg.GetStickerMessage().GetContextInfo()
	}
	return nil
}

// Text is what a message says, with a word for what it carries ("📷
// Photo: caption"); "" for messages with nothing to show.
func Text(msg *waE2E.Message) string {
	with := func(label, caption string) string {
		if caption = strings.TrimSpace(caption); caption != "" {
			return label + ": " + caption
		}
		return label
	}
	switch {
	case msg == nil:
		return ""
	case msg.GetConversation() != "":
		return msg.GetConversation()
	case msg.GetExtendedTextMessage() != nil:
		return msg.GetExtendedTextMessage().GetText()
	case msg.GetImageMessage() != nil:
		return with("📷 Photo", msg.GetImageMessage().GetCaption())
	case msg.GetVideoMessage() != nil:
		if msg.GetVideoMessage().GetGifPlayback() {
			return with("GIF", msg.GetVideoMessage().GetCaption())
		}
		return with("🎬 Video", msg.GetVideoMessage().GetCaption())
	case msg.GetAudioMessage() != nil:
		if msg.GetAudioMessage().GetPTT() {
			return "🎤 Voice message"
		}
		return "🎵 Audio"
	case msg.GetDocumentMessage() != nil:
		d := msg.GetDocumentMessage()
		return with("📎 "+firstNonEmpty(d.GetFileName(), d.GetTitle(), "Document"), d.GetCaption())
	case msg.GetStickerMessage() != nil:
		return "Sticker"
	case msg.GetLocationMessage() != nil:
		l := msg.GetLocationMessage()
		return with(fmt.Sprintf("📍 Location https://maps.google.com/?q=%f,%f", l.GetDegreesLatitude(), l.GetDegreesLongitude()), l.GetName())
	case msg.GetContactMessage() != nil:
		c := msg.GetContactMessage()
		return "👤 Contact: " + c.GetDisplayName() + vcardPhones(c.GetVcard())
	case msg.GetContactsArrayMessage() != nil:
		var names []string
		for _, c := range msg.GetContactsArrayMessage().GetContacts() {
			names = append(names, c.GetDisplayName()+vcardPhones(c.GetVcard()))
		}
		return "👤 Contacts: " + strings.Join(names, "; ")
	case msg.GetPollCreationMessage() != nil:
		return "📊 Poll: " + msg.GetPollCreationMessage().GetName()
	case msg.GetPollCreationMessageV3() != nil:
		return "📊 Poll: " + msg.GetPollCreationMessageV3().GetName()
	}
	return ""
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

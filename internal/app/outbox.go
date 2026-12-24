package app

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Theyashsawarkar/narada/internal/chatfmt"
	"github.com/Theyashsawarkar/narada/internal/config"
	"github.com/Theyashsawarkar/narada/internal/google"
	"github.com/Theyashsawarkar/narada/internal/mime"
	"github.com/Theyashsawarkar/narada/internal/store"
	"github.com/Theyashsawarkar/narada/internal/whatsapp"
)

// sendAt is when a queued message goes: its scheduled time, else after the
// undo window.
func (a *App) sendAt(kind string, out store.Outgoing) int64 {
	undo := time.Now().Add(a.UndoWindow(kind)).UnixMilli()
	return max(undo, out.ScheduledFor)
}

// Reschedule moves a scheduled (or waiting) send to another time.
func (a *App) Reschedule(id int64, at time.Time) error {
	it, err := a.Store.OutboxItem(id)
	if err != nil {
		return err
	}
	if !at.After(time.Now()) {
		return errors.New("that time has passed")
	}
	out := it.Out
	out.ScheduledFor = at.UnixMilli()
	ok, err := a.Store.Reschedule(id, out, at.UnixMilli())
	if err == nil && !ok {
		err = fmt.Errorf("#%d is %s: too late to move", id, it.Status)
	}
	return err
}

// UndoWindow is how long a send of this kind waits before going out.
func (a *App) UndoWindow(kind string) time.Duration {
	if kind == "chat" || kind == "whatsapp" {
		return time.Duration(a.Config.ChatUndoSeconds) * time.Second
	}
	return time.Duration(a.Config.UndoSeconds) * time.Second
}

// Origins of a send.
const (
	OriginYou   = "you"
	OriginAgent = "agent"
)

// Queue puts a message in the outbox. Yours go straight to the undo
// window; an agent's go through the send policy and usually wait for
// your approval first. Returns the outbox item.
func (a *App) Queue(account, kind string, out store.Outgoing, origin string) (store.OutboxItem, error) {
	files, err := a.ResolveFilesUpTo(out.Files, MaxAttachFor(account))
	if err != nil {
		return store.OutboxItem{}, err
	}
	out.Files = files
	if store.IsPending(out.Quote) {
		out.Quote = "" // it isn't a message yet
	}
	if kind == "chat" && account == store.WhatsAppAccount {
		kind = "whatsapp" // the chat screen sends WhatsApp's as chat
	}
	if err := validate(kind, out); err != nil {
		return store.OutboxItem{}, err
	}
	if kind == "whatsapp" && (out.Space == whatsapp.StatusChat) != (out.Action == ActStatus) || out.Action == ActStatus && origin != OriginYou {
		return store.OutboxItem{}, errors.New("a status goes to all your contacts: only narada whatsapp status post posts one")
	}
	if kind == "whatsapp" {
		if n := a.Store.SentSince(kind, time.Now().Add(-time.Hour)); n >= a.Config.WhatsAppPerHour {
			return store.OutboxItem{}, fmt.Errorf("%d WhatsApp sends in the last hour, the limit (whatsapp_per_hour); try later", n)
		}
	}
	it := store.OutboxItem{Account: account, Kind: kind, Out: out, Origin: origin}
	if origin == OriginAgent {
		if reason := a.needsApproval(account, kind, out); reason != "" {
			it.Status = store.StatusApproval
			it.Reason = reason
		}
	}
	if it.Status == "" {
		it.Status = store.StatusQueued
		it.SendAt = a.sendAt(kind, out)
		if origin == OriginAgent {
			// nobody looked at it: a moment to take it back
			it.SendAt = max(it.SendAt, time.Now().Add(time.Duration(a.Config.AgentUndoSeconds)*time.Second).UnixMilli())
		}
	}
	id, err := a.Store.AddOutbox(it)
	if err != nil {
		return it, err
	}
	if origin == OriginYou && it.Status == store.StatusQueued && out.ScheduledFor == 0 && (kind == "chat" || kind == "whatsapp") &&
		(out.Action == "" || out.Action == ActForward || out.Action == ActPoll || out.Action == ActLocation || out.Action == ActContact) {
		a.showPending(id, account, kind, out)
	}
	if origin == OriginAgent {
		a.LogAgent("queue #%d %s %s status=%s %s", id, kind, describe(kind, out), it.Status, it.Reason)
		if it.Status == store.StatusQueued {
			go a.notifySending(id, kind, out, time.UnixMilli(it.SendAt))
		}
	}
	return a.Store.OutboxItem(id)
}

// showPending puts your message in the chat the moment you send it; the
// real one replaces it when it goes out (DeliverDue).
func (a *App) showPending(id int64, account, kind string, out store.Outgoing) {
	var me string
	if kind == "whatsapp" {
		wa, _ := a.Store.WhatsApp()
		me = wa.ChatUser
	} else if acc, err := a.Store.Account(account); err == nil {
		me = acc.ChatUser
	}
	t := time.Now().UnixMilli()
	text := out.Body
	var files []store.ChatFile
	for _, f := range out.Files {
		name := firstNonEmpty(f.Name, filepath.Base(f.Source))
		if text != "" {
			text += "\n"
		}
		text += "📎 " + name
		files = append(files, store.ChatFile{Name: name, Type: f.Type})
	}
	if kind == "whatsapp" {
		a.queueWhatsAppReads(out.Space, 0) // answering a chat reads it, as on the phone
		_ = a.Store.PutSpace(store.Space{Account: account, Name: out.Space, DisplayName: a.waChatName(out.Space, out.SpaceName),
			Type: waType(out.Space), LastActive: t})
	}
	_ = a.Store.PutChatMessages([]store.ChatMessage{{Account: account, Name: store.PendingName(id), Space: out.Space, Thread: out.Thread,
		Sender: me, SenderName: "You", Text: text, Created: t, Quoted: out.Quote, Files: files, Ticks: store.TickPending}})
	_ = a.Store.SetSpaceRead(account, out.Space, t)
}

func validate(kind string, out store.Outgoing) error {
	switch kind {
	case "mail":
		if out.DraftID == "" && len(out.To)+len(out.Cc)+len(out.Bcc) == 0 {
			return errors.New("no recipients")
		}
		for _, list := range [][]string{out.To, out.Cc, out.Bcc} {
			for _, addr := range list {
				if _, a := mime.ParseAddress(addr); !strings.Contains(a, "@") {
					return fmt.Errorf("%q is not an email address", addr)
				}
			}
		}
		if strings.TrimSpace(out.Body) == "" && out.DraftID == "" && len(out.Files) == 0 {
			return errors.New("the message is empty")
		}
	case "whatsapp":
		if out.Space == "" {
			return errors.New("no chat")
		}
		switch out.Action {
		case "", ActStatus:
		case ActEdit:
			if out.Target == "" || strings.TrimSpace(out.Body) == "" {
				return errors.New("an edit needs the message and its new text")
			}
			return nil
		case ActDelete, ActForward, ActPin:
			if out.Target == "" {
				return errors.New("which message?")
			}
			return nil
		case ActPoll:
			if out.Poll == nil {
				return errors.New("no poll")
			}
			_, err := cleanPoll(out.Poll.Question, out.Poll.Options)
			return err
		case ActVote:
			if out.Target == "" || out.Poll == nil {
				return errors.New("a vote needs the poll")
			}
			return nil
		case ActLocation:
			if out.Location == nil {
				return errors.New("no place to share")
			}
			return nil
		case ActContact:
			if out.Card == nil || out.Card.Phone == "" {
				return errors.New("no contact to share")
			}
			return nil
		default:
			return fmt.Errorf("unknown WhatsApp action %q", out.Action)
		}
		if strings.TrimSpace(out.Body) == "" && len(out.Files) == 0 {
			return errors.New("the message is empty")
		}
	case "chat":
		if out.Space == "" {
			return errors.New("no space")
		}
		if strings.TrimSpace(out.Body) == "" && len(out.Files) == 0 {
			return errors.New("the message is empty")
		}
	default:
		return fmt.Errorf("unknown kind %q", kind)
	}
	return nil
}

func describe(kind string, out store.Outgoing) string {
	files := ""
	for _, f := range out.Files {
		files += fmt.Sprintf(" +file %q (%s)", f.Name, HumanSize(f.Size))
	}
	if kind == "chat" || kind == "whatsapp" {
		return "to " + firstNonEmpty(out.SpaceName, out.Space) + files
	}
	return fmt.Sprintf("to %s subject %q", strings.Join(append(append([]string{}, out.To...), out.Cc...), ","), out.Subject) + files
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// needsApproval returns why an agent's send must wait for you ("" = it
// may go out). Recipients you have never written to always ask.
func (a *App) needsApproval(account, kind string, out store.Outgoing) string {
	policy := a.Config.SendPolicy
	if out.AskFirst {
		return "you asked to see it first"
	}
	if policy == config.PolicyTrust {
		return ""
	}
	if kind == "whatsapp" {
		return "WhatsApp messages from agents ask (send_policy trust lets them through)"
	}
	if policy == config.PolicyConfirm {
		return "send_policy is confirm"
	}
	if len(out.Files) > 0 {
		return "files from this machine always ask"
	}
	if kind == "chat" {
		return "chat messages from agents always ask"
	}
	for _, list := range [][]string{out.To, out.Cc, out.Bcc} {
		for _, addr := range list {
			_, ad := mime.ParseAddress(addr)
			if !a.Store.KnownContact(account, ad) {
				return "you have never written to " + ad
			}
		}
	}
	if policy == config.PolicyKnownContacts && out.ThreadID == "" {
		return "known-contacts only lets replies through"
	}
	return ""
}

// Approve moves an item from approval to the undo window, with the
// (possibly edited) message.
func (a *App) Approve(id int64, edited *store.Outgoing) error {
	it, err := a.Store.OutboxItem(id)
	if err != nil {
		return err
	}
	if it.Status != store.StatusApproval {
		return fmt.Errorf("#%d is %s, not waiting for approval", id, it.Status)
	}
	if edited != nil {
		switch it.Out.Action {
		case "", ActEdit, ActStatus:
		default:
			if edited.Body != it.Out.Body {
				return fmt.Errorf("a %s can't be edited: approve it as it is, or decline it", it.Out.Action)
			}
		}
		edited.Action, edited.Target, edited.Poll, edited.Location, edited.Card = it.Out.Action, it.Out.Target, it.Out.Poll, it.Out.Location, it.Out.Card // what it does isn't the editor's to change
		files, err := a.ResolveFilesUpTo(edited.Files, MaxAttachFor(it.Account))
		if err != nil {
			return err
		}
		edited.Files = files
		if err := validate(it.Kind, *edited); err != nil {
			return err
		}
		if err := a.Store.UpdateOutgoing(id, *edited); err != nil {
			return err
		}
	}
	out := it.Out
	if edited != nil {
		out = *edited
	}
	ok, err := a.Store.Transition(id, store.StatusApproval, store.StatusQueued, a.sendAt(it.Kind, out))
	if err == nil && !ok {
		err = fmt.Errorf("#%d changed meanwhile", id)
	}
	if err == nil {
		a.LogAgent("approved #%d", id)
	}
	return err
}

func (a *App) Decline(id int64) error {
	ok, err := a.Store.Transition(id, store.StatusApproval, store.StatusDeclined, 0)
	if ok {
		if it, e := a.Store.OutboxItem(id); e == nil {
			a.dropFiles(it.Out.Files)
		}
	}
	if err == nil && !ok {
		return fmt.Errorf("#%d is not waiting for approval", id)
	}
	a.LogAgent("declined #%d", id)
	return err
}

// AfterCancel says what a cancelled send means: nothing went, or (an
// earlier try may have reached Gmail before its answer was lost) check.
func (a *App) AfterCancel(id int64) string {
	it, err := a.Store.OutboxItem(id)
	if err == nil && strings.HasPrefix(it.Error, "unchecked:") {
		return "an earlier try may have gone (Gmail couldn't be asked): check Sent"
	}
	if err == nil && it.Kind != "mail" && a.Store.MaybeSent(id) {
		// a chat message can't be looked up the way a mail is
		return "an earlier try may have gone: check the chat"
	}
	// a mail tried before was looked up in Gmail by Cancel (not there);
	// a try refused, slowed down or never sent never went
	return "nothing was sent"
}

// Cancel stops a queued send during its undo window.
func (a *App) Cancel(id int64) error {
	unchecked := false
	// a mail tried before may already be in Gmail (its answer lost): look
	// before calling it cancelled, so "nothing was sent" is never a lie
	if it, err := a.Store.OutboxItem(id); err == nil && it.Status == store.StatusQueued && it.Kind == "mail" &&
		it.Out.MessageID != "" && a.Store.OutboxAttempts(id) > 0 {
		checked := false
		if c, err := a.Client(it.Account); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			got, err := c.SentWithID(ctx, it.Out.MessageID)
			cancel()
			if err == nil && got != "" {
				_ = a.Store.FinishOutbox(id, store.StatusSent, "", got)
				return fmt.Errorf("too late: #%d went (an earlier try reached Gmail)", id)
			}
			checked = err == nil
		}
		if !checked && a.Store.MaybeSent(id) {
			// Gmail couldn't be asked: say so, once it is cancelled
			unchecked = true
		}
	}
	ok, err := a.Store.Transition(id, store.StatusQueued, store.StatusCancelled, 0)
	if err != nil {
		return err
	}
	if !ok {
		it, err := a.Store.OutboxItem(id)
		if err != nil {
			return fmt.Errorf("no outbox #%d (narada outbox lists them)", id)
		}
		switch it.Status {
		case store.StatusApproval:
			return a.Decline(id)
		case store.StatusCancelled, store.StatusDeclined:
			return fmt.Errorf("#%d is already %s", id, it.Status)
		}
		return fmt.Errorf("too late: #%d is %s", id, it.Status)
	}
	if unchecked {
		_ = a.Store.NoteOutbox(id, "unchecked: an earlier try may have gone")
	}
	if it, err := a.Store.OutboxItem(id); err == nil {
		a.dropFiles(it.Out.Files)
		_ = a.Store.DeleteChatMessage(it.Account, store.PendingName(id))
	}
	return nil
}

// DeliverDue sends every queued item whose undo window is over.
// RunDeliverer calls it when woken (deliver.go); claiming an item is
// atomic, so each is sent once even when two processes deliver.
func (a *App) DeliverDue(ctx context.Context) []store.OutboxItem {
	_ = a.Store.RecoverSending()
	_ = a.Store.RecoverMailActions() // stale ones become due: the flush below takes them
	a.fetchAsked(ctx)
	a.flushWhatsAppReads(ctx)
	a.flushWhatsAppReactions(ctx)
	a.flushWhatsAppActions(ctx)
	a.startMailActions(ctx)
	due, err := a.Store.DueOutbox()
	if err != nil {
		return nil
	}
	var done []store.OutboxItem
	for _, it := range due {
		if it.Kind == "whatsapp" && !a.WhatsAppOnline() {
			continue // the process that holds WhatsApp sends it
		}
		// claimed now, only if still due (another narada may have tried it
		// and put it back to wait), and then worked from the row as it is
		// now: its Message-ID, its tries (never an older copy of it)
		token, ok, err := a.Store.ClaimDue(it.ID)
		if err != nil || !ok {
			continue
		}
		if fresh, err := a.Store.OutboxItem(it.ID); err == nil {
			it = fresh
		} else {
			continue
		}
		// while it sends (a big upload takes minutes) its claim stays
		// fresh, so no other narada takes it for one a dead process left
		beat := time.NewTicker(sendHeartbeat)
		stopBeat, beatDone := make(chan struct{}), make(chan struct{})
		go func(id int64) {
			defer close(beatDone)
			for {
				select {
				case <-beat.C:
					_ = a.Store.TouchClaim(id, token) // and takes it back if it was taken for dead
				case <-stopBeat:
					return
				}
			}
		}(it.ID)
		mine := func() bool { return a.Store.TouchClaim(it.ID, token) && a.Store.StillMine(it.ID, token) }
		result, err := a.deliver(ctx, it, mine)
		beat.Stop()
		close(stopBeat)
		<-beatDone // no heartbeat lands after this send is put back or ended
		if errors.Is(err, errTakenOver) {
			continue // another narada has it now: nothing went from here
		}
		if err != nil && ctx.Err() == nil {
			if mayHaveGone(err) {
				_ = a.Store.MarkMaybeSent(it.ID) // kept, whatever later tries say
			}
			if at, why, again := a.retryLater(ctx, it, err); again {
				// a passing failure: it goes again by itself, still ◷
				tries := a.Store.OutboxAttempts(it.ID) + 1
				if google.IsAuthExpired(err) {
					tries-- // waiting for a sign-in isn't a try
				}
				a.Store.RetryClaim(it.ID, token, tries, at.UnixMilli(), why)
				it.Status, it.SendAt, it.Error = store.StatusQueued, at.UnixMilli(), why
				if it.Origin == OriginAgent {
					a.LogAgent("deliver #%d retry at %s: %s", it.ID, at.Format("15:04:05"), why)
				}
				continue // not done: it goes again
			} else if why != "" {
				err = errors.New(why)
			}
		}
		if err != nil && ctx.Err() != nil {
			// we are stopping: not the send's fault, try it again next start
			// (the request may have reached Gmail: the next try checks)
			// (in two minutes: what was on its way lands first, and is found)
			_ = a.Store.MarkMaybeSent(it.ID)
			a.Store.RetryClaim(it.ID, token, a.Store.OutboxAttempts(it.ID), time.Now().Add(2*time.Minute).UnixMilli(), "")
			continue
		}
		if err != nil {
			why := a.explain(it.Account, err)
			if !a.Store.FinishClaim(it.ID, token, store.StatusFailed, why, "") {
				continue // no longer this claim's: its row goes on elsewhere (no ✗)
			}
			it.Status, it.Error = store.StatusFailed, why
			_ = a.Store.SetTicks(it.Account, store.PendingName(it.ID), store.TickFailed)
		} else {
			_ = a.Store.FinishClaim(it.ID, token, store.StatusSent, "", result)
			it.Status, it.Result = store.StatusSent, result
			_ = a.Store.DeleteChatMessage(it.Account, store.PendingName(it.ID))
			a.dropFiles(it.Out.Files)
			if s := it.Out.ScheduledFor; s > 0 && time.Since(time.UnixMilli(s)) > 5*time.Minute {
				// the computer was off (or asleep) at the time
				a.notify("narada: a scheduled message went out late",
					fmt.Sprintf("%s was due %s; sent now.", describe(it.Kind, it.Out), time.UnixMilli(s).Format("Mon 02 Jan 15:04")))
			}
		}
		if it.Origin == OriginAgent {
			a.LogAgent("deliver #%d %s %s", it.ID, it.Status, it.Error)
		}
		done = append(done, it)
	}
	return done
}

// errTakenOver: another narada took the send over (this one was taken for
// dead): nothing was sent from here.
var errTakenOver = errors.New("taken over by another narada")

// sendHeartbeat is how often a send being sent renews its claim.
var sendHeartbeat = time.Minute

// deliver sends one item. mine says whether this process still holds its
// claim: asked right before anything goes to Google.
func (a *App) deliver(ctx context.Context, it store.OutboxItem, mine func() bool) (string, error) {
	if it.Kind == "whatsapp" {
		return a.deliverWhatsApp(ctx, it)
	}
	if it.Kind == "mail" && it.Out.MessageID == "" && !a.Store.MaybeSent(it.ID) {
		// narada's own Message-ID first, before anything that can fail:
		// every try after it can be checked in Gmail
		if acc, err := a.Store.Account(it.Account); err == nil {
			it.Out.MessageID = newMessageID(acc.Email)
			if err := a.Store.UpdateOutgoing(it.ID, it.Out); err != nil {
				return "", err
			}
		}
	}
	c, err := a.Client(it.Account)
	if err != nil {
		if _, aerr := a.Store.Account(it.Account); aerr != nil {
			return "", permanent(err) // the account is gone: nothing to wait for
		}
		return "", err
	}
	out := it.Out
	if it.Kind == "chat" {
		refs, err := a.uploadChat(ctx, it.Account, out.Space, out.Files)
		if err != nil {
			return "", err
		}
		if !mine() {
			return "", errTakenOver
		}
		name, err := c.PostMessageOnce(ctx, sendRequestID(it), out.Space, out.Body, out.Thread, out.Quote, refs...)
		if err != nil {
			return "", err
		}
		// show it at once; the next sync fills in the thread and file refs
		if acc, err := a.Store.Account(it.Account); err == nil {
			text := out.Body
			var files []store.ChatFile
			for _, f := range out.Files {
				if text != "" {
					text += "\n"
				}
				text += "📎 " + f.Name
				files = append(files, store.ChatFile{Name: f.Name, Type: f.Type})
			}
			_ = a.Store.ReplacePending(it.ID, store.ChatMessage{Account: it.Account, Name: name, Space: out.Space, Thread: out.Thread,
				Sender: acc.ChatUser, SenderName: "You", Text: text, Formatted: chatfmt.ForSend(out.Body), Created: time.Now().UnixMilli(), Files: files, Quoted: out.Quote, Ticks: 1})
			_ = a.Store.SetSpaceRead(it.Account, out.Space, time.Now().UnixMilli())
		}
		return name, nil
	}
	acc, err := a.Store.Account(it.Account)
	if err != nil {
		return "", err
	}
	// a try before this one may have reached Gmail: its tries say so, or
	// the flag a manual retry (which starts the count over) doesn't clear
	tried := a.Store.OutboxAttempts(it.ID) > 0 || a.Store.MaybeSent(it.ID)
	if out.MessageID == "" && a.Store.MaybeSent(it.ID) {
		// a try that may have reached Gmail without narada's Message-ID
		// (an older narada): it can't be checked, so it isn't sent blindly
		// again
		return "", permanent(errors.New("an earlier try may have gone; check Sent before sending it again"))
	}
	if out.MessageID == "" {
		// narada's own Message-ID, kept for the retries
		out.MessageID = newMessageID(acc.Email)
		if err := a.Store.UpdateOutgoing(it.ID, out); err != nil {
			return "", err
		}
	}
	fetchedRefs := false
	for i, f := range out.Files {
		if f.Ref != "" && f.Path == "" {
			got, err := a.fetchRef(f)
			if err != nil {
				return "", err // a passing failure goes again with the send
			}
			out.Files[i], fetchedRefs = got, true
		}
	}
	if fetchedRefs {
		if err := a.Store.UpdateOutgoing(it.ID, out); err != nil {
			return "", err
		}
	}
	files, err := readFiles(out.Files)
	if err != nil {
		return "", permanent(err)
	}
	id := ""
	if tried || a.Store.OutboxAttempts(it.ID) > 0 {
		// tried before, and that try may have gone through before it
		// failed: if Gmail has it, it went; never send it twice
		// only an exact match counts: a looser one (same subject, same
		// person) could take another mail for this one and lose it
		got, err := c.SentWithID(ctx, out.MessageID)
		if err != nil {
			return "", err
		}
		id = got
	}
	if id == "" {
		raw, err := mime.Build(mime.Draft{From: a.fromHeader(ctx, c, acc.Email), To: out.To, Cc: out.Cc, Bcc: out.Bcc, Subject: out.Subject, Body: out.Body, HTML: out.HTML,
			InReplyTo: out.InReplyTo, References: out.References, Files: files, MessageID: out.MessageID})
		if err != nil {
			return "", permanent(err)
		}
		if !mine() {
			return "", errTakenOver
		}
		if id, err = c.Send(ctx, raw, out.ThreadID); err != nil {
			return "", err
		}
	}
	if out.DraftID != "" {
		_ = c.DeleteDraft(ctx, out.DraftID)
	}
	for _, addr := range append(append(append([]string{}, out.To...), out.Cc...), out.Bcc...) {
		_, ad := mime.ParseAddress(addr)
		_ = a.Store.NoteContact(it.Account, ad, "", true, time.Now().UnixMilli())
	}
	// pull the sent message into the local copy
	if gt, err := c.GetThread(ctx, firstNonEmpty(out.ThreadID, id)); err == nil {
		t, msgs := convertThread(acc, gt)
		if errors.Is(a.Store.PutThread(it.Account, t, msgs), store.ErrOlder) {
			_ = a.Store.AddPending(it.Account, []string{t.ID}, false) // fetched fresh by the next sync
		}
	}
	return id, nil
}

// SaveDraft saves a Gmail draft (it shows up in Gmail on every device).
func (a *App) SaveDraft(ctx context.Context, account string, out store.Outgoing) (string, error) {
	acc, err := a.Store.Account(account)
	if err != nil {
		return "", err
	}
	c, err := a.Client(account)
	if err != nil {
		return "", err
	}
	resolved, err := a.ResolveFiles(out.Files)
	if err != nil {
		return "", err
	}
	files, err := readFiles(resolved)
	if err != nil {
		return "", err
	}
	raw, err := mime.Build(mime.Draft{From: a.fromHeader(ctx, c, acc.Email), To: out.To, Cc: out.Cc, Bcc: out.Bcc, Subject: out.Subject, Body: out.Body, HTML: out.HTML,
		InReplyTo: out.InReplyTo, References: out.References, Files: files})
	if err != nil {
		return "", err
	}
	if out.DraftID != "" {
		return out.DraftID, c.UpdateDraft(ctx, out.DraftID, raw, out.ThreadID)
	}
	return c.CreateDraft(ctx, raw, out.ThreadID)
}

// WaitFor waits until an outbox item leaves the given statuses, or ctx
// ends. With deliver, it sends what is due itself while it waits when
// this process runs no deliverer (RunDeliverer) and no daemon does.
func (a *App) WaitFor(ctx context.Context, id int64, deliver bool, statuses ...string) (store.OutboxItem, error) {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		if deliver && !a.dl().running.Load() && a.delivers() {
			a.DeliverDue(ctx)
		}
		it, err := a.Store.OutboxItem(id)
		if err != nil {
			return it, err
		}
		still := false
		for _, s := range statuses {
			if it.Status == s {
				still = true
			}
		}
		if !still || it.Status == store.StatusQueued && (a.Store.OutboxAttempts(id) > 0 || it.Error != "") {
			// done, or a try failed and it waits to go again by itself:
			// the caller says so rather than waiting the retry out
			return it, nil
		}
		select {
		case <-ctx.Done():
			return it, ctx.Err()
		case <-t.C:
		}
	}
}

// Env is the environment of the agent that asked, when it isn't this
// process's own: pranali's hello hands the daemon the agent's tmux (so
// the approval pops up beside the agent), its display (links open on its
// screen) and PATH. nil means this process's environment.
type Env map[string]string

// EnvKeys are the agent's surroundings pranali's hello carries.
var EnvKeys = []string{"TMUX", "TMUX_PANE", "DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "PATH"}

// Get is the agent's value of k.
func (e Env) Get(k string) string {
	if e == nil {
		return os.Getenv(k)
	}
	return e[k]
}

// command runs name with the agent's tmux, display and PATH: none of
// the daemon's own (it has no tmux; the agent may have none either), the
// daemon's PATH only when the agent's isn't known.
func (e Env) command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	if e != nil {
		var env []string
		for _, kv := range os.Environ() {
			k, _, _ := strings.Cut(kv, "=")
			if slices.Contains(EnvKeys, k) && (k != "PATH" || e[k] != "") {
				continue
			}
			env = append(env, kv)
		}
		for _, k := range EnvKeys {
			if v := e[k]; v != "" {
				env = append(env, k+"="+v)
			}
		}
		cmd.Env = env
	}
	return cmd
}

// AskApproval shows the approval prompt: a tmux popup when there is a
// tmux server to show it on, and a desktop notification either way.
func (a *App) AskApproval(it store.OutboxItem) { a.AskApprovalFrom(it, nil) }

// AskApprovalFrom is AskApproval for an agent with its own environment.
func (a *App) AskApprovalFrom(it store.OutboxItem, env Env) {
	if a.Config.Notify {
		Notify("narada: approve a send?", "An agent wants to send "+it.Kind+" "+describe(it.Kind, it.Out)+". Open narada (or run narada approve) to answer.")
	}
	if env.Get("TMUX") == "" {
		return
	}
	// the popup is a new shell: it must open this narada's store, not the
	// default one (a NARADA_HOME, a test's fake Google)
	prefix := ""
	for _, k := range []string{"NARADA_HOME", "NARADA_GOOGLE_URL"} {
		if v := os.Getenv(k); v != "" {
			prefix += k + "=" + shellQuote(v) + " "
		}
	}
	if prefix != "" {
		prefix = "env " + prefix
	}
	args := []string{"display-popup", "-E", "-B", "-w", "84%", "-h", "80%",
		fmt.Sprintf("%s%s approve %d", prefix, shellQuote(Executable()), it.ID)}
	if pane := env.Get("TMUX_PANE"); pane != "" {
		args = append(args[:1], append([]string{"-t", pane}, args[1:]...)...)
	}
	cmd := env.command("tmux", args...)
	_ = cmd.Start()
	go func() { _ = cmd.Wait() }()
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// notify is Notify when you turned notifications on (notify = true).
func (a *App) notify(title, body string) {
	if a.Config.Notify {
		Notify(title, body)
	}
}

// Notify sends a desktop notification when notify-send exists.
func Notify(title, body string) {
	if _, err := exec.LookPath("notify-send"); err != nil {
		return
	}
	_ = exec.Command("notify-send", "-a", "narada", "-i", "mail-unread", title, body).Start()
}

// notifySending tells you an agent's send is about to go, with a Cancel
// button (when notify-send can show one) good until it goes.
func (a *App) notifySending(id int64, kind string, out store.Outgoing, at time.Time) {
	if _, err := exec.LookPath("notify-send"); err != nil || !a.Config.Notify || os.Getenv("NARADA_GOOGLE_URL") != "" { // none from tests and the demo
		return
	}
	what := map[string]string{"mail": "a mail", "chat": "a chat message", "whatsapp": "a WhatsApp message"}[kind]
	body := describe(kind, out)
	if b := strings.TrimSpace(out.Body); b != "" {
		r := []rune(strings.Join(strings.Fields(b), " "))
		if len(r) > 140 {
			r = append(r[:139], '…')
		}
		body += "\n" + string(r)
	}
	wait := max(time.Until(at), time.Second)
	if out.ScheduledFor > 0 {
		Notify("narada: an agent scheduled "+what, body+"\n"+fmt.Sprintf("Goes %s; narada outbox cancel %d stops it.", at.Format("Mon 15:04"), id))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "notify-send", "-a", "narada", "-i", "mail-send", "-t", fmt.Sprint(wait.Milliseconds()),
		"-A", "cancel=Cancel", fmt.Sprintf("narada: sending %s in %ds", what, int(wait.Seconds()+0.5)), body)
	b, _ := cmd.Output()
	if strings.TrimSpace(string(b)) == "cancel" {
		if err := a.Cancel(id); err == nil {
			a.LogAgent("cancelled #%d from the notification", id)
			note := a.AfterCancel(id)
			Notify("narada: cancelled", strings.ToUpper(note[:1])+note[1:]+".")
		}
	}
}

// fromHeader is the From of a mail: "Name <address>" with the name Gmail
// sends as (its "Send mail as" setting), so recipients see a name and not a
// bare address; just the address when Gmail has none or can't say. Asked
// once per address while narada runs.
func (a *App) fromHeader(ctx context.Context, c *google.Client, email string) string {
	a.senderMu.Lock()
	name, ok := a.senderNames[email]
	a.senderMu.Unlock()
	if !ok {
		n, err := c.SenderName(ctx)
		if err != nil {
			return email // try again next time; the mail still goes
		}
		name = n
		a.senderMu.Lock()
		if a.senderNames == nil {
			a.senderNames = map[string]string{}
		}
		a.senderNames[email] = name
		a.senderMu.Unlock()
	}
	if strings.TrimSpace(name) == "" {
		return email
	}
	return (&mail.Address{Name: name, Address: email}).String()
}

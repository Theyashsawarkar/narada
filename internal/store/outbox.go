package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

// Outbox statuses. Every send goes through here: "approval" waits for
// you, "queued" waits out the undo window, then one process claims it
// ("sending") and delivers it.
const (
	StatusApproval  = "approval"
	StatusQueued    = "queued"
	StatusSending   = "sending"
	StatusSent      = "sent"
	StatusCancelled = "cancelled"
	StatusDeclined  = "declined"
	StatusFailed    = "failed"
)

// statusQueuedAction is how a queued WhatsApp action (Outgoing.Action) is
// kept. narada before ADR 7 knows nothing of actions and would send one's
// Body as a plain message to real people, so a binary still running from
// before an upgrade must not see it as queued. It reads as StatusQueued
// everywhere in this version.
const statusQueuedAction = "queued-action"

// Outgoing is what is sent: a mail or a chat message.
type Outgoing struct {
	// mail
	To         []string `json:"to,omitempty"`
	Cc         []string `json:"cc,omitempty"`
	Bcc        []string `json:"bcc,omitempty"`
	Subject    string   `json:"subject,omitempty"`
	ThreadID   string   `json:"thread_id,omitempty"`
	InReplyTo  string   `json:"in_reply_to,omitempty"`
	References string   `json:"references,omitempty"`
	DraftID    string   `json:"draft_id,omitempty"`
	// MessageID is the Message-ID narada gave the mail (made at the first
	// try, kept for the retries: how a retry finds it already went)
	MessageID string `json:"message_id,omitempty"`
	// chat
	Space     string `json:"space,omitempty"`
	SpaceName string `json:"space_name,omitempty"`
	Thread    string `json:"thread,omitempty"`
	Quote     string `json:"quote,omitempty"` // the message this one replies to (quoting it)
	// WhatsApp: what the item does besides sending a message (ADR 7):
	// "edit" or "delete" (for everyone) the message Target, "forward"
	// Target here, "poll" or "vote" (below); "" sends Body
	Action string `json:"action,omitempty"`
	Target string `json:"target,omitempty"`
	// "poll" asks Poll; "vote" picks Poll.Options in the poll Target
	Poll *Poll `json:"poll,omitempty"`
	// "location" shares Location, "contact" Card
	Location *Location `json:"location,omitempty"`
	Card     *Card     `json:"contact,omitempty"`
	// "pin" pins Target for this long (0: unpins)
	PinSecs int `json:"pin_secs,omitempty"`
	// both
	Body  string `json:"body"`
	HTML  string `json:"html,omitempty"` // mail: sent beside Body when set
	Files []File `json:"files,omitempty"`
	// ScheduledFor (ms) holds it until then instead of the undo window
	ScheduledFor int64 `json:"scheduled_for,omitempty"`
	// AskFirst: an agent's send the user said to show them first
	AskFirst bool `json:"ask_first,omitempty"`
	// an agent's send: who it is (its MCP client name) and what the user
	// asked for, in their words; the approval shows both
	Agent string `json:"agent,omitempty"`
	Why   string `json:"why,omitempty"`
}

// Poll is a WhatsApp poll to ask, or (voting) the options picked.
type Poll struct {
	Question string   `json:"question,omitempty"`
	Options  []string `json:"options"`
	Multi    bool     `json:"multi,omitempty"`
}

// Location is a place to share on WhatsApp.
type Location struct {
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	Name string  `json:"name,omitempty"`
}

// Card is a contact card to share on WhatsApp.
type Card struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
}

// File is an attachment to send: a private copy made when it was queued
// (so what was approved is what goes out).
type File struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Size int64  `json:"size"`
	Path string `json:"path"` // the private copy; "" until it is made
	// Source is where it came from, as typed (shown in the editor)
	Source string `json:"source,omitempty"`
	// Ref is a Gmail attachment to fetch instead of a local file
	// ("account/messageID/index"): a forwarded mail's attachments
	Ref string `json:"ref,omitempty"`
	// Voice: WhatsApp sends this audio file as a voice note
	Voice bool `json:"voice,omitempty"`
}

type OutboxItem struct {
	ID      int64    `json:"id"`
	Account string   `json:"account"`
	Kind    string   `json:"kind"` // mail | chat
	Out     Outgoing `json:"message"`
	Status  string   `json:"status"`
	SendAt  int64    `json:"send_at"`
	Created int64    `json:"created"`
	Origin  string   `json:"origin"` // you | agent
	Reason  string   `json:"reason,omitempty"`
	Error   string   `json:"error,omitempty"`
	Result  string   `json:"result,omitempty"` // the sent message's id
}

func (s *Store) AddOutbox(it OutboxItem) (int64, error) {
	payload, _ := json.Marshal(it.Out)
	status := it.Status
	if status == StatusQueued && it.Out.Action != "" {
		status = statusQueuedAction
	}
	res, err := s.exec(`INSERT INTO outbox(account,kind,payload,status,send_at,created,origin,reason) VALUES(?,?,?,?,?,?,?,?)`,
		it.Account, it.Kind, string(payload), status, it.SendAt, now(), it.Origin, it.Reason)
	if err != nil {
		return 0, err
	}
	s.queued(nil)
	return res.LastInsertId()
}

const outboxCols = `id,account,kind,payload,status,send_at,created,origin,reason,error,result`

func scanOutbox(rows *sql.Rows) ([]OutboxItem, error) {
	defer rows.Close()
	var out []OutboxItem
	for rows.Next() {
		var it OutboxItem
		var payload string
		if err := rows.Scan(&it.ID, &it.Account, &it.Kind, &payload, &it.Status, &it.SendAt, &it.Created, &it.Origin, &it.Reason, &it.Error, &it.Result); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(payload), &it.Out)
		if it.Status == statusQueuedAction {
			it.Status = StatusQueued
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) OutboxItem(id int64) (OutboxItem, error) {
	rows, err := s.db.Query(`SELECT `+outboxCols+` FROM outbox WHERE id=?`, id)
	if err != nil {
		return OutboxItem{}, err
	}
	items, err := scanOutbox(rows)
	if err != nil {
		return OutboxItem{}, err
	}
	if len(items) == 0 {
		return OutboxItem{}, ErrNotFound
	}
	return items[0], nil
}

// Outbox lists items with one of the statuses (none: every item from the
// last week), newest first.
func (s *Store) Outbox(statuses ...string) ([]OutboxItem, error) {
	q := `SELECT ` + outboxCols + ` FROM outbox`
	var args []any
	if len(statuses) > 0 {
		q += ` WHERE status IN (`
		for i, st := range statuses {
			if i > 0 {
				q += ","
			}
			q += "?"
			args = append(args, st)
			if st == StatusQueued {
				q += ",?"
				args = append(args, statusQueuedAction)
			}
		}
		q += `)`
	} else {
		q += ` WHERE created > ?`
		args = append(args, time.Now().Add(-7*24*time.Hour).UnixMilli())
	}
	q += ` ORDER BY id DESC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	return scanOutbox(rows)
}

// ClaimDue claims a queued item for sending if it is still queued and
// due now (not one another process put back to wait meanwhile), marking
// the claim's time and its token; the caller then works from the row as
// it is now (OutboxItem), never from an older listing of it.
func (s *Store) ClaimDue(id int64) (token string, ok bool, err error) {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	token = hex.EncodeToString(b)
	t := now()
	res, err := s.exec(`UPDATE outbox SET status=?, send_at=?, claim=? WHERE id=? AND status IN (?,?) AND send_at<=?`,
		StatusSending, t, token, id, StatusQueued, statusQueuedAction, t)
	if err != nil {
		return "", false, err
	}
	n, _ := res.RowsAffected()
	return token, n == 1, nil
}

// TouchClaim is a send's heartbeat: it renews the claim, and takes it
// back when another process put it back in the queue taking this one for
// dead (a laptop waking mid-upload). False: the claim is no longer this
// one's (another took it, or it was cancelled).
func (s *Store) TouchClaim(id int64, token string) bool {
	res, err := s.db.Exec(`UPDATE outbox SET status=?, send_at=? WHERE id=? AND claim=? AND status IN (?,?,?)`,
		StatusSending, now(), id, token, StatusSending, StatusQueued, statusQueuedAction)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// StillMine: the send is still being sent under this claim.
func (s *Store) StillMine(id int64, token string) bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM outbox WHERE id=? AND claim=? AND status=?`, id, token, StatusSending).Scan(&n)
	return n == 1
}

// RetryClaim puts a send back in the queue for another try, if this
// claim still has it.
func (s *Store) RetryClaim(id int64, token string, attempts int, sendAt int64, why string) bool {
	// the claim ends with it (only a claim RecoverSending put back may be
	// taken back by its sender)
	res, err := s.exec(`UPDATE outbox SET status=CASE WHEN json_extract(payload,'$.action') IS NOT NULL THEN ? ELSE ? END,
	  send_at=?, attempts=?, error=?, claim='' WHERE id=? AND status=? AND claim=?`,
		statusQueuedAction, StatusQueued, sendAt, attempts, why, id, StatusSending, token)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	if n == 1 {
		s.queued(nil)
	}
	return n == 1
}

// FinishClaim ends a send: "sent" whoever says it and whatever the row
// says now (it is the truth: a sender taken for dead, a cancel that came
// too late); any other end only from the claim still on. True when the
// row changed.
func (s *Store) FinishClaim(id int64, token, status, errMsg, result string) bool {
	var res sql.Result
	var err error
	if status == StatusSent {
		res, err = s.exec(`UPDATE outbox SET status=?, error=?, result=?, claim='' WHERE id=? AND status IN (?,?,?,?)`,
			status, errMsg, result, id, StatusSending, StatusQueued, statusQueuedAction, StatusCancelled)
	} else {
		res, err = s.exec(`UPDATE outbox SET status=?, error=?, result=?, claim='' WHERE id=? AND status=? AND claim=?`,
			status, errMsg, result, id, StatusSending, token)
	}
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// Transition moves an item from one status to another; false when it was
// no longer in `from` (someone else got there first).
func (s *Store) Transition(id int64, from, to string, sendAt int64) (bool, error) {
	also := from
	if from == StatusQueued {
		also = statusQueuedAction
	}
	res, err := s.exec(`UPDATE outbox SET status=CASE WHEN ?=? AND json_extract(payload,'$.action') IS NOT NULL THEN ? ELSE ? END,
	  send_at=CASE WHEN ?>0 THEN ? ELSE send_at END WHERE id=? AND status IN (?,?)`,
		to, StatusQueued, statusQueuedAction, to, sendAt, sendAt, id, from, also)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 1 && to == StatusQueued {
		s.queued(nil)
	}
	return n == 1, nil
}

func (s *Store) UpdateOutgoing(id int64, out Outgoing) error {
	payload, _ := json.Marshal(out)
	_, err := s.exec(`UPDATE outbox SET payload=? WHERE id=?`, string(payload), id)
	return err
}

func (s *Store) FinishOutbox(id int64, status, errMsg, result string) error {
	// "sent" is the truth whoever says it (also a sender that was taken
	// for dead and whose send went after all, or a Cancel that found it in
	// Gmail); any other end only from the claim that is still on
	from := []any{StatusSending}
	if status == StatusSent {
		from = []any{StatusSending, StatusQueued, statusQueuedAction}
	}
	q := `UPDATE outbox SET status=?, error=?, result=? WHERE id=? AND status IN (?` + strings.Repeat(",?", len(from)-1) + `)`
	_, err := s.exec(q, append([]any{status, errMsg, result, id}, from...)...)
	return err
}

// DueOutbox: queued items whose undo window is over.
func (s *Store) DueOutbox() ([]OutboxItem, error) {
	rows, err := s.db.Query(`SELECT `+outboxCols+` FROM outbox WHERE status IN (?,?) AND send_at<=?`, StatusQueued, statusQueuedAction, now())
	if err != nil {
		return nil, err
	}
	return scanOutbox(rows)
}

// RecoverSending puts items stuck in "sending" (a process died mid-send)
// older than five minutes back to failed, so they are visible, not lost. Every
// process calls it, so a WhatsApp file (up to 2 GB, uploading for a while)
// gets two hours before it counts as stuck.
func (s *Store) RecoverSending() error {
	// a mail with narada's Message-ID or a chat message (its request id)
	// goes again: the retry checks first, so it never goes twice
	stale := time.Now().Add(-StaleAfter).UnixMilli() // no heartbeat for longer than any one send takes
	// it goes again in two minutes, not at once: a sender that only looked
	// dead (a laptop waking) finishes first and says "sent", and then
	// nothing goes twice; the retry also checks Gmail first
	if _, err := s.exec(`UPDATE outbox SET status=?, attempts=attempts+1, maybe_sent=1, send_at=?, error='interrupted while sending; trying again (checked first, so it never goes twice)'
	  WHERE status=? AND send_at < ? AND (kind='chat' OR kind='mail' AND COALESCE(json_extract(payload,'$.message_id'),'')<>'')`,
		StatusQueued, time.Now().Add(2*time.Minute).UnixMilli(), StatusSending, stale); err != nil {
		return err
	}
	_, err := s.exec(`UPDATE outbox SET status=?, error='interrupted while sending; check Sent before retrying' WHERE status=? AND send_at < ?
	  AND (kind<>'whatsapp' OR json_array_length(payload,'$.files') IS NULL OR json_array_length(payload,'$.files')=0 OR send_at < ?)`,
		StatusFailed, StatusSending, stale, time.Now().Add(-2*time.Hour).UnixMilli())
	return err
}

// Reschedule moves a waiting send to another time (and its payload too).
func (s *Store) Reschedule(id int64, out Outgoing, at int64) (bool, error) {
	payload, _ := json.Marshal(out)
	// a new time: an old retry's "trying again at …" no longer holds
	res, err := s.exec(`UPDATE outbox SET send_at=?, payload=?, error='' WHERE id=? AND status IN (?,?)`, at, string(payload), id, StatusQueued, statusQueuedAction)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 1 {
		s.queued(nil)
	}
	return n == 1, nil
}

// SentSince counts sends of one kind queued since t that weren't called
// off (cancelled or declined).
func (s *Store) SentSince(kind string, t time.Time) int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM outbox WHERE kind=? AND created>=? AND status NOT IN (?,?)`, kind, t.UnixMilli(), StatusCancelled, StatusDeclined).Scan(&n)
	return n
}

// NextSendAt is when the next queued send is due (0: none). WhatsApp's
// count only for the process holding WhatsApp (withWhatsApp).
func (s *Store) NextSendAt(withWhatsApp bool) int64 {
	var at sql.NullInt64
	_ = s.db.QueryRow(`SELECT MIN(send_at) FROM outbox WHERE status IN (?,?) AND (kind<>'whatsapp' OR ?)`,
		StatusQueued, statusQueuedAction, withWhatsApp).Scan(&at)
	return at.Int64
}

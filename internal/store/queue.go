package store

import (
	"database/sql"
	"encoding/json"
	"slices"
	"time"
)

// ------------------------------------------------- threads still to fetch

// PendingThread is a thread a mail sync saw change and still has to
// download. Notify: it came from the change feed (new mail may be in it).
type PendingThread struct {
	ID     string
	Notify bool
}

// AddPending queues threads to fetch, in the order given (later = newer;
// the newest are fetched first). A thread already queued keeps its place
// unless this queues it again as newer.
func (s *Store) AddPending(account string, ids []string, notify bool) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var seq int64
	_ = tx.QueryRow(`SELECT COALESCE(MAX(seq),0) FROM mail_pending WHERE account=?`, account).Scan(&seq)
	n := 0
	if notify {
		n = 1
	}
	for _, id := range ids {
		seq++
		if _, err := tx.Exec(`INSERT INTO mail_pending(account,thread_id,seq,notify) VALUES(?,?,?,?)
		  ON CONFLICT(account,thread_id) DO UPDATE SET seq=excluded.seq, notify=MAX(notify, excluded.notify),
		  tries=CASE WHEN excluded.notify=1 THEN 0 ELSE tries END`,
			account, id, seq, n); err != nil {
			return err
		}
	}
	return s.commit(tx)
}

// AddPendingLast queues threads behind everything already queued (older
// mail a section or the backfill found: it never goes before new mail).
// A thread already queued keeps its place.
func (s *Store) AddPendingLast(account string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var seq int64
	_ = tx.QueryRow(`SELECT COALESCE(MIN(seq),0) FROM mail_pending WHERE account=?`, account).Scan(&seq)
	for _, id := range ids {
		seq--
		if _, err := tx.Exec(`INSERT INTO mail_pending(account,thread_id,seq,notify) VALUES(?,?,?,0)
		  ON CONFLICT(account,thread_id) DO NOTHING`, account, id, seq); err != nil {
			return err
		}
	}
	return s.commit(tx)
}

// Pending lists up to limit threads still to fetch, newest first.
func (s *Store) Pending(account string, limit int) ([]PendingThread, error) {
	rows, err := s.db.Query(`SELECT thread_id, notify FROM mail_pending WHERE account=? AND tries<? ORDER BY seq DESC LIMIT ?`, account, SetAsideTries, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingThread
	for rows.Next() {
		var p PendingThread
		if err := rows.Scan(&p.ID, &p.Notify); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DonePending takes a fetched (or vanished) thread off the queue.
func (s *Store) DonePending(account, id string) error {
	_, err := s.exec(`DELETE FROM mail_pending WHERE account=? AND thread_id=?`, account, id)
	return err
}

// PendingFailed counts a failed download of a queued thread that isn't
// a passing failure; after max of them the thread is set aside (true).
func (s *Store) PendingFailed(account, id string, max int) (setAside bool) {
	var n int
	_ = s.db.QueryRow(`UPDATE mail_pending SET tries=tries+1 WHERE account=? AND thread_id=? RETURNING tries`, account, id).Scan(&n)
	return n >= max // kept, set aside: SetAside lists it, RefetchSetAside tries again
}

// SetAsideTries is how many failed downloads set a thread aside.
const SetAsideTries = 5

// SetAside counts the threads set aside after failing to download.
func (s *Store) SetAside(account string) int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM mail_pending WHERE (account=? OR ?='') AND tries>=?`, account, account, SetAsideTries).Scan(&n)
	return n
}

// RefetchSetAside puts the set-aside threads back in the queue.
func (s *Store) RefetchSetAside(account string) (int, error) {
	res, err := s.exec(`UPDATE mail_pending SET tries=0 WHERE (account=? OR ?='') AND tries>=?`, account, account, SetAsideTries)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// HasPending: the thread is queued to download (its local copy is behind).
func (s *Store) HasPending(account, id string) bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM mail_pending WHERE account=? AND thread_id=?`, account, id).Scan(&n)
	return n > 0
}

// SetThreadLabelsTo sets a thread's labels to exactly these (putting back
// what a refused change changed).
func (s *Store) SetThreadLabelsTo(account, id string, labels []string) error {
	// what changes on the thread changes on its messages too
	return s.setThread(account, id, func(now []string) (add, remove []string) {
		for _, l := range labels {
			if !slices.Contains(now, l) {
				add = append(add, l)
			}
		}
		for _, l := range now {
			if !slices.Contains(labels, l) {
				remove = append(remove, l)
			}
		}
		return add, remove
	})
}

// PendingCount is how many threads are still to fetch.
func (s *Store) PendingCount(account string) int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM mail_pending WHERE account=? AND tries<?`, account, SetAsideTries).Scan(&n)
	return n
}

// ------------------------------------------------------ mail action queue

// Mail action ops.
const (
	OpModify  = "modify"  // add / remove labels (read, archive, star, a label)
	OpTrash   = "trash"   // move to the bin
	OpUntrash = "untrash" // take out of the bin
)

// Mail action states.
const (
	ActionQueued  = "queued"  // waiting (NextAt: not before)
	ActionRunning = "running" // a process is sending it (NextAt: since when)
	ActionDone    = "done"
	ActionFailed  = "failed" // Google refused it for good; Error says why
)

// MailAction is a change to threads waiting to reach Gmail. It shrinks as
// it goes: Threads is what is left; DoneCount how many already went.
type MailAction struct {
	ID       int64    `json:"id"`
	Account  string   `json:"account"`
	Op       string   `json:"op"`
	Threads  []string `json:"threads"`
	Add      []string `json:"add,omitempty"`
	Remove   []string `json:"remove,omitempty"`
	Attempts int      `json:"attempts"`
	NextAt   int64    `json:"next_at"`
	// Batch is how many message ids one batchModify call carries now (0:
	// the default; 1: no batches, a call a thread)
	Batch int `json:"batch"`
	// Messages, when set, are the only messages the change is for (one
	// thread's, as the screen showed them): it goes to Gmail as those
	// message ids, never as the whole thread, which would reach messages
	// not downloaded yet
	Messages []string `json:"messages,omitempty"`
	// Before is each thread's labels before the change, to put back
	// exactly if Gmail refuses it
	Before    map[string][]string `json:"-"`
	Created   int64               `json:"created"`
	State     string              `json:"state"`
	Error     string              `json:"error,omitempty"`
	DoneCount int                 `json:"done_count"`
	// Refused and RefusedWhy: threads Gmail refused during this run (kept
	// apart as failed changes); not stored
	Refused    int      `json:"-"`
	RefusedWhy string   `json:"-"`
	RefusedIDs []string `json:"-"`
	// Blocked: it waits behind an earlier change of yours (not for Gmail)
	Blocked bool `json:"-"`
}

// AddMailAction queues a change and wakes the deliverer.
func (s *Store) AddMailAction(a MailAction) (int64, error) {
	th, _ := json.Marshal(a.Threads)
	add, _ := json.Marshal(nonNil(a.Add))
	rm, _ := json.Marshal(nonNil(a.Remove))
	msgs, _ := json.Marshal(nonNil(a.Messages))
	res, err := s.exec(`INSERT INTO mail_actions(account,op,threads,add_labels,remove_labels,next_at,batch,created,state,before,messages)
	  VALUES(?,?,?,?,?,?,?,?,?,?,?)`, a.Account, a.Op, string(th), string(add), string(rm), a.NextAt, a.Batch, now(), ActionQueued, beforeJSON(a.Before), string(msgs))
	if err != nil {
		return 0, err
	}
	s.queued(nil)
	return res.LastInsertId()
}

func beforeJSON(m map[string][]string) string {
	if m == nil {
		return "{}"
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func nonNil(x []string) []string {
	if x == nil {
		return []string{}
	}
	return x
}

const mailActionCols = `id,account,op,threads,add_labels,remove_labels,attempts,next_at,batch,created,state,error,done_count,before,messages`

func scanMailActions(rows *sql.Rows) ([]MailAction, error) {
	defer rows.Close()
	var out []MailAction
	for rows.Next() {
		var a MailAction
		var th, add, rm, before, msgs string
		if err := rows.Scan(&a.ID, &a.Account, &a.Op, &th, &add, &rm, &a.Attempts, &a.NextAt, &a.Batch, &a.Created, &a.State, &a.Error, &a.DoneCount, &before, &msgs); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(msgs), &a.Messages)
		_ = json.Unmarshal([]byte(before), &a.Before)
		_ = json.Unmarshal([]byte(th), &a.Threads)
		_ = json.Unmarshal([]byte(add), &a.Add)
		_ = json.Unmarshal([]byte(rm), &a.Remove)
		out = append(out, a)
	}
	return out, rows.Err()
}

// DueMailActions are the queued changes whose time has come, oldest
// first (so changes to one thread reach Gmail in the order made).
func (s *Store) DueMailActions() ([]MailAction, error) {
	rows, err := s.db.Query(`SELECT `+mailActionCols+` FROM mail_actions WHERE state=? AND next_at<=? ORDER BY id`, ActionQueued, now())
	if err != nil {
		return nil, err
	}
	return scanMailActions(rows)
}

// NextMailAction is when the next queued change is due (0: none queued).
func (s *Store) NextMailAction() int64 {
	var t sql.NullInt64
	_ = s.db.QueryRow(`SELECT MIN(next_at) FROM mail_actions WHERE state=?`, ActionQueued).Scan(&t)
	if t.Valid && t.Int64 == 0 {
		return 1 // due now
	}
	return t.Int64
}

// StaleAfter is how long a claim (a change or a send being worked) lives
// without its heartbeat before another process takes it over.
const StaleAfter = 5 * time.Minute

// NextStale is when the next claim left by a process (if it died) goes
// stale and is taken over (0: none): the deliverer wakes then, so work
// a killed narada left half-done goes on by itself.
func (s *Store) NextStale() int64 {
	var a, b sql.NullInt64
	_ = s.db.QueryRow(`SELECT MIN(next_at) FROM mail_actions WHERE state=?`, ActionRunning).Scan(&a)
	// a WhatsApp file gets two hours (RecoverSending's rule): its claim
	// goes stale then, not after five minutes
	_ = s.db.QueryRow(`SELECT MIN(CASE WHEN kind='whatsapp' AND json_array_length(payload,'$.files')>0 THEN send_at+? ELSE send_at END)
	  FROM outbox WHERE status=?`, (2*time.Hour - StaleAfter).Milliseconds(), StatusSending).Scan(&b)
	next := int64(0)
	for _, t := range []sql.NullInt64{a, b} {
		if t.Valid && (next == 0 || t.Int64 < next) {
			next = t.Int64
		}
	}
	if next == 0 {
		return 0
	}
	return next + StaleAfter.Milliseconds() + 1000
}

// MailActions lists changes: queued and failed ones, and those done in
// the last day, newest first.
func (s *Store) MailActions() ([]MailAction, error) {
	rows, err := s.db.Query(`SELECT `+mailActionCols+` FROM mail_actions WHERE state<>? OR created>? ORDER BY id DESC`,
		ActionDone, time.Now().Add(-24*time.Hour).UnixMilli())
	if err != nil {
		return nil, err
	}
	return scanMailActions(rows)
}

// MailAction is one change by id.
func (s *Store) MailAction(id int64) (MailAction, error) {
	rows, err := s.db.Query(`SELECT `+mailActionCols+` FROM mail_actions WHERE id=?`, id)
	if err != nil {
		return MailAction{}, err
	}
	as, err := scanMailActions(rows)
	if err != nil {
		return MailAction{}, err
	}
	if len(as) == 0 {
		return MailAction{}, ErrNotFound
	}
	return as[0], nil
}

// SaveMailAction writes back how far a running change got (what is left,
// its tries, when to go on, the batch size, its state, the last error),
// but only while this process still owns it: token is the claim (from
// ClaimMailAction, then each save's). It returns the next token, and
// false when the change is no longer ours (taken over after this process
// looked dead): the caller stops.
func (s *Store) SaveMailAction(a MailAction, token int64) (int64, bool) {
	th, _ := json.Marshal(nonNil(a.Threads))
	next := a.NextAt
	if a.State == ActionRunning {
		next = max(now(), token+1) // the heartbeat: still at it
	}
	res, err := s.exec(`UPDATE mail_actions SET threads=?, attempts=?, next_at=?, batch=?, state=?, error=?, done_count=?
	  WHERE id=? AND state=? AND next_at=?`,
		string(th), a.Attempts, next, a.Batch, a.State, a.Error, a.DoneCount, a.ID, ActionRunning, token)
	if err != nil {
		return token, false
	}
	n, _ := res.RowsAffected()
	if n == 1 && a.State == ActionDone {
		_, _ = s.db.Exec(`DELETE FROM mail_actions WHERE state=? AND created<?`, ActionDone, time.Now().Add(-7*24*time.Hour).UnixMilli())
	}
	return next, n == 1
}

// ClaimMailAction marks a queued change as being sent by this process;
// false when it isn't queued (another process has it, or it is over).
func (s *Store) ClaimMailAction(id int64) (token int64, ok bool, err error) {
	token = now()
	res, err := s.db.Exec(`UPDATE mail_actions SET state=?, next_at=? WHERE id=? AND state=?`, ActionRunning, token, id, ActionQueued)
	if err != nil {
		return 0, false, err
	}
	n, _ := res.RowsAffected()
	return token, n == 1, nil
}

// WaitBehind moves a queued change's turn to at, saying why.
func (s *Store) WaitBehind(id, at int64, why string) error {
	_, err := s.db.Exec(`UPDATE mail_actions SET next_at=?, error=? WHERE id=? AND state=?`, at, why, id, ActionQueued)
	return err
}

// DeferMailAction moves a queued change's turn to at.
func (s *Store) DeferMailAction(id int64, at int64) error {
	_, err := s.db.Exec(`UPDATE mail_actions SET next_at=? WHERE id=? AND state=?`, at, id, ActionQueued)
	return err
}

// TouchMailAction renews a running change's claim (the heartbeat): the
// next token, and false when it is no longer this process's.
func (s *Store) TouchMailAction(id, token int64) (int64, bool) {
	next := max(now(), token+1)
	res, err := s.db.Exec(`UPDATE mail_actions SET next_at=? WHERE id=? AND state=? AND next_at=?`, next, id, ActionRunning, token)
	if err != nil {
		return token, false
	}
	n, _ := res.RowsAffected()
	return next, n == 1
}

// RecoverMailActions puts changes left "running" by a process that died
// (its heartbeat, every call it makes, stopped five minutes ago: longer than
// any one call) back in the queue: a label change is safe to
// make twice.
func (s *Store) RecoverMailActions() error {
	_, err := s.db.Exec(`UPDATE mail_actions SET state=?, next_at=0 WHERE state=? AND next_at<?`,
		ActionQueued, ActionRunning, time.Now().Add(-StaleAfter).UnixMilli())
	return err
}

// AddFailedMailAction keeps a change Gmail refused for good, to show and
// retry (it doesn't wake the deliverer).
func (s *Store) AddFailedMailAction(a MailAction) (int64, error) {
	th, _ := json.Marshal(nonNil(a.Threads))
	add, _ := json.Marshal(nonNil(a.Add))
	rm, _ := json.Marshal(nonNil(a.Remove))
	msgs, _ := json.Marshal(nonNil(a.Messages))
	res, err := s.exec(`INSERT INTO mail_actions(account,op,threads,add_labels,remove_labels,created,state,error,attempts,before,messages)
	  VALUES(?,?,?,?,?,?,?,?,1,?,?)`, a.Account, a.Op, string(th), string(add), string(rm), now(), ActionFailed, a.Error, beforeJSON(a.Before), string(msgs))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// MailActionCounts: changes waiting for Gmail and changes it refused.
func (s *Store) MailActionCounts(account string) (queued, failed int) {
	_ = s.db.QueryRow(`SELECT COALESCE(SUM(CASE WHEN state IN (?,?) THEN json_array_length(threads) END),0),
	  COALESCE(SUM(CASE WHEN state=? THEN 1 END),0) FROM mail_actions WHERE account=? OR ?=''`,
		ActionQueued, ActionRunning, ActionFailed, account, account).Scan(&queued, &failed)
	return queued, failed
}

// RetryMailAction puts a failed change back in the queue, due now.
func (s *Store) RetryMailAction(id int64) (bool, error) {
	res, err := s.exec(`UPDATE mail_actions SET state=?, next_at=0, attempts=0, batch=0, error='' WHERE id=? AND state=?`, ActionQueued, id, ActionFailed)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 1 {
		s.queued(nil)
	}
	return n == 1, nil
}

// CancelMailAction drops a change that hasn't reached Gmail yet.
// One being sent can't be called back (Gmail may have it already).
func (s *Store) CancelMailAction(id int64) (bool, error) {
	res, err := s.exec(`DELETE FROM mail_actions WHERE id=? AND state IN (?,?)`, id, ActionQueued, ActionFailed)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// QueuedLabelChanges are the label changes still waiting for this
// thread, oldest first: a sync applies them to what Gmail sent, so it
// never undoes on the screen what you did a moment ago.
func (s *Store) QueuedLabelChanges(account, thread string) (changes []MailAction) {
	rows, err := s.db.Query(`SELECT `+mailActionCols+` FROM mail_actions WHERE account=? AND state IN (?,?)
	  AND EXISTS (SELECT 1 FROM json_each(mail_actions.threads) WHERE value=?) ORDER BY id`, account, ActionQueued, ActionRunning, thread)
	if err != nil {
		return nil
	}
	as, _ := scanMailActions(rows)
	return as
}

// EarlierMailActions is the newest change still waiting (queued or being
// sent) that touches any of these threads: a new change to them goes
// after it. Zero ID: none.
func (s *Store) EarlierMailActions(account string, threads []string) MailAction {
	th, _ := json.Marshal(threads)
	rows, err := s.db.Query(`SELECT `+mailActionCols+` FROM mail_actions WHERE account=? AND state IN (?,?)
	  AND EXISTS (SELECT 1 FROM json_each(mail_actions.threads) a JOIN json_each(?) b ON a.value=b.value) ORDER BY id DESC LIMIT 1`,
		account, ActionQueued, ActionRunning, string(th))
	if err != nil {
		return MailAction{}
	}
	as, _ := scanMailActions(rows)
	if len(as) == 0 {
		return MailAction{}
	}
	return as[0]
}

// BlockedBy is the oldest change before this one, still waiting or being
// sent, that touches one of its threads (0: none): this one waits for it.
func (s *Store) BlockedBy(a MailAction) int64 {
	th, _ := json.Marshal(a.Threads)
	var id int64
	_ = s.db.QueryRow(`SELECT COALESCE(MIN(id),0) FROM mail_actions WHERE account=? AND id<? AND state IN (?,?)
	  AND EXISTS (SELECT 1 FROM json_each(mail_actions.threads) x JOIN json_each(?) y ON x.value=y.value)`,
		a.Account, a.ID, ActionQueued, ActionRunning, string(th)).Scan(&id)
	return id
}

// MessageIDs are the ids of a thread's messages in the local copy.
func (s *Store) MessageIDs(account, thread string) []string {
	rows, err := s.db.Query(`SELECT id FROM messages WHERE account=? AND thread_id=? ORDER BY date`, account, thread)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

// ---------------------------------------------------------- send retries

// RetryOutbox puts a send that failed for a passing reason back in the
// queue for another try at sendAt, counting the try and keeping why.
func (s *Store) RetryOutbox(id int64, attempts int, sendAt int64, why string) error {
	_, err := s.exec(`UPDATE outbox SET status=CASE WHEN json_extract(payload,'$.action') IS NOT NULL THEN ? ELSE ? END,
	  send_at=?, attempts=?, error=? WHERE id=? AND status=?`,
		statusQueuedAction, StatusQueued, sendAt, attempts, why, id, StatusSending)
	if err == nil {
		s.queued(nil)
	}
	return err
}

// OutboxAttempts is how many times a send has been tried.
func (s *Store) OutboxAttempts(id int64) int {
	var n int
	_ = s.db.QueryRow(`SELECT attempts FROM outbox WHERE id=?`, id).Scan(&n)
	return n
}

// ResetOutboxAttempts starts a send's count of tries over (the user
// asked for it to go again).
func (s *Store) ResetOutboxAttempts(id int64) error {
	_, err := s.exec(`UPDATE outbox SET attempts=0, error='' WHERE id=?`, id)
	return err
}

// RetryingSends counts sends waiting to go again after a passing failure.
func (s *Store) RetryingSends() int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM outbox WHERE status IN (?,?) AND (attempts>0 OR error<>'') AND error NOT LIKE '%signed narada out%'`,
		StatusQueued, statusQueuedAction).Scan(&n)
	return n
}

// TouchSending renews a send's claim while it is being sent.
func (s *Store) TouchSending(id int64) error {
	_, err := s.db.Exec(`UPDATE outbox SET send_at=? WHERE id=? AND status=?`, now(), id, StatusSending)
	return err
}

// WakeAfterSignIn makes the account's sends and mail changes that wait
// for a sign-in due now.
func (s *Store) WakeAfterSignIn(account, phrase string) {
	like := "%" + phrase + "%"
	_, _ = s.db.Exec(`UPDATE mail_actions SET next_at=0 WHERE account=? AND state=? AND error LIKE ?`, account, ActionQueued, like)
	_, _ = s.db.Exec(`UPDATE outbox SET send_at=? WHERE account=? AND status IN (?,?) AND error LIKE ?`, now(), account, StatusQueued, statusQueuedAction, like)
	s.queued(nil)
}

// ApplyMessageLabels lays a label change Gmail's feed reported on a
// message over the local copy, and works the thread's labels out again
// from its messages (as a download would). False when the message isn't
// here: then the thread must be downloaded.
func (s *Store) ApplyMessageLabels(account, msgID string, add, remove []string, version int64) (thread string, ok bool) {
	var labels string
	if err := s.db.QueryRow(`SELECT thread_id, labels FROM messages WHERE account=? AND id=?`, account, msgID).Scan(&thread, &labels); err != nil {
		return "", false
	}

	set := map[string]bool{}
	for _, l := range splitLabels(labels) {
		set[l] = true
	}
	for _, l := range add {
		set[l] = true
	}
	for _, l := range remove {
		delete(set, l)
	}
	var now []string
	for l := range set {
		now = append(now, l)
	}
	tx, err := s.db.Begin() // the message and its thread together
	if err != nil {
		return "", false
	}
	defer tx.Rollback()
	if version > 0 {
		var have int64
		_ = tx.QueryRow(`SELECT version FROM threads WHERE account=? AND id=?`, account, thread).Scan(&have)
		if have > version {
			// the copy here is newer (one change can be several records
			// with the same id: those all apply)
			return thread, true
		}
	}
	if _, err := tx.Exec(`UPDATE messages SET labels=? WHERE account=? AND id=?`, joinLabels(now), account, msgID); err != nil {
		return "", false
	}
	// the thread's labels: every label of its messages not in the bin or
	// spam (all of them when every message is)
	rows, err := tx.Query(`SELECT labels FROM messages WHERE account=? AND thread_id=?`, account, thread)
	if err != nil {
		return "", false
	}
	var all [][]string
	for rows.Next() {
		var l string
		if rows.Scan(&l) == nil {
			all = append(all, splitLabels(l))
		}
	}
	rows.Close()
	tl := ThreadLabelsFrom(all)
	if _, err := tx.Exec(`UPDATE threads SET labels=?, version=MAX(version, ?) WHERE account=? AND id=?`, joinLabels(tl), version, account, thread); err != nil {
		return "", false
	}
	if s.commit(tx) != nil {
		return "", false
	}
	return thread, true
}

// SignInWaits counts an account's sends and mail changes waiting for it
// to sign in again.
func (s *Store) SignInWaits(account string) int {
	var a, b int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM outbox WHERE account=? AND status IN (?,?) AND error LIKE '%signed narada out%'`, account, StatusQueued, statusQueuedAction).Scan(&a)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM mail_actions WHERE account=? AND state=? AND error LIKE '%signed narada out%'`, account, ActionQueued).Scan(&b)
	return a + b
}

// SendsWaitingForSignIn counts sends waiting for an account to sign in
// again (their reason says so).
func (s *Store) SendsWaitingForSignIn() int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM outbox WHERE status IN (?,?) AND error LIKE '%signed narada out%'`, StatusQueued, statusQueuedAction).Scan(&n)
	return n
}

// SendsStuck counts sends a process left "sending" longer than a live
// one could (it died): they are taken over by the next delivery.
func (s *Store) SendsStuck() int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM outbox WHERE status=? AND send_at<?`, StatusSending, time.Now().Add(-StaleAfter).UnixMilli()).Scan(&n)
	return n
}

// PendingAccount is the account a thread waiting to download belongs to
// ("" when it isn't queued).
func (s *Store) PendingAccount(id string) string {
	var acc string
	_ = s.db.QueryRow(`SELECT account FROM mail_pending WHERE thread_id=? LIMIT 1`, id).Scan(&acc)
	return acc
}

// NoteOutbox sets a send's note (its error column) without changing its
// status.
func (s *Store) NoteOutbox(id int64, note string) error {
	_, err := s.db.Exec(`UPDATE outbox SET error=? WHERE id=?`, note, id)
	return err
}

// MarkMaybeSent records that a try of this send may have reached Google
// (it stays until the send is over).
func (s *Store) MarkMaybeSent(id int64) error {
	_, err := s.db.Exec(`UPDATE outbox SET maybe_sent=1 WHERE id=?`, id)
	return err
}

// MaybeSent: some try of this send may have reached Google.
func (s *Store) MaybeSent(id int64) bool {
	var n int
	_ = s.db.QueryRow(`SELECT maybe_sent FROM outbox WHERE id=?`, id).Scan(&n)
	return n == 1
}

// ClearMaybeSent forgets that a try may have gone (the user checked).
func (s *Store) ClearMaybeSent(id int64) error {
	_, err := s.db.Exec(`UPDATE outbox SET maybe_sent=0 WHERE id=?`, id)
	return err
}

// ForgetVersion marks a thread's copy as of unknown version, so the next
// download replaces it whatever its version (messages were deleted).
func (s *Store) ForgetVersion(account, id string) error {
	_, err := s.db.Exec(`UPDATE threads SET version=0 WHERE account=? AND id=?`, account, id)
	return err
}

// NoteDone records that a change reached Gmail for these threads, with
// Gmail's version just after it (kept fifteen minutes): a download that
// started before it and is older than that version lays it on again.
func (s *Store) NoteDone(account string, threads []string, op string, add, remove []string, version int64, messages ...string) {
	a, _ := json.Marshal(nonNil(add))
	r, _ := json.Marshal(nonNil(remove))
	ms, _ := json.Marshal(nonNil(messages))
	t := now()
	tx, err := s.db.Begin() // one write for the whole step (thousands of threads)
	if err != nil {
		return
	}
	defer tx.Rollback()
	for _, id := range threads {
		if _, err := tx.Exec(`INSERT INTO mail_done(account,thread_id,op,add_labels,remove_labels,done_at,version,messages) VALUES(?,?,?,?,?,?,?,?)`,
			account, id, op, string(a), string(r), t, version, string(ms)); err != nil {
			return
		}
	}
	if s.pruneDone.Load() < t-60_000 { // old ones go once a minute, not every step
		s.pruneDone.Store(t)
		_, _ = tx.Exec(`DELETE FROM mail_done WHERE done_at<?`, time.Now().Add(-15*time.Minute).UnixMilli())
	}
	_ = tx.Commit()
}

// UnknownDoneSince: a change reached Gmail for the thread at or after since
// (a download's start) without Gmail saying its version (the read after a
// batch failed). A copy from that download may be from before the change
// or after it, and after a later change on the web too: neither laying the
// change on nor leaving it off is safe, so the copy isn't stored and the
// thread is downloaded again (the change already shows here meanwhile).
func (s *Store) UnknownDoneSince(account, thread string, since int64) bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM mail_done WHERE account=? AND thread_id=? AND done_at>=? AND version=0`, account, thread, since).Scan(&n)
	return n > 0
}

// DoneSince are the changes that reached Gmail for a thread at or after
// since (a download's start) and after its copy's version, oldest first.
func (s *Store) DoneSince(account, thread string, since, copyVersion int64) []MailAction {
	// only those the copy can't have: it is older than Gmail just after
	// them. One whose version Gmail didn't tell (0) can't be placed either
	// way: UnknownDoneSince keeps such a copy from being stored at all.
	rows, err := s.db.Query(`SELECT op, add_labels, remove_labels, messages FROM mail_done WHERE account=? AND thread_id=? AND done_at>=?
	  AND (?=0 OR (version>0 AND version>?)) ORDER BY done_at`, account, thread, since, copyVersion, copyVersion)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []MailAction
	for rows.Next() {
		var m MailAction
		var a, r, ms string
		if rows.Scan(&m.Op, &a, &r, &ms) == nil {
			_ = json.Unmarshal([]byte(a), &m.Add)
			_ = json.Unmarshal([]byte(r), &m.Remove)
			_ = json.Unmarshal([]byte(ms), &m.Messages)
			out = append(out, m)
		}
	}
	return out
}

// ThreadLabelsFrom is a thread's labels from its messages': every label of
// its messages not in the bin or spam (all of them when every message is).
func ThreadLabelsFrom(all [][]string) []string {
	union := map[string]bool{}
	live := false
	for _, ls := range all {
		trashed := false
		for _, l := range ls {
			if l == "TRASH" || l == "SPAM" {
				trashed = true
			}
		}
		if !trashed {
			live = true
			for _, l := range ls {
				union[l] = true
			}
		}
	}
	if !live {
		for _, ls := range all {
			for _, l := range ls {
				union[l] = true
			}
		}
	}
	var tl []string
	for l := range union {
		tl = append(tl, l)
	}
	slices.Sort(tl)
	return tl
}

// SetMessagesLabels changes some of a thread's messages (a change that
// names them: marking read what the screen showed) and its labels with
// them, by ThreadLabelsFrom; the thread's other messages stay as they are.
func (s *Store) SetMessagesLabels(account, thread string, ids, add, remove []string) error {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT id, labels FROM messages WHERE account=? AND thread_id=?`, account, thread)
	if err != nil {
		return err
	}
	type msg struct {
		id     string
		labels []string
	}
	var ms []msg
	for rows.Next() {
		var m msg
		var l string
		if rows.Scan(&m.id, &l) == nil {
			m.labels = splitLabels(l)
			ms = append(ms, m)
		}
	}
	rows.Close()
	if len(ms) == 0 {
		return ErrNotFound
	}
	var all [][]string
	for _, m := range ms {
		if want[m.id] {
			m.labels = ChangeLabels(m.labels, add, remove)
			if _, err := tx.Exec(`UPDATE messages SET labels=? WHERE account=? AND id=?`, joinLabels(m.labels), account, m.id); err != nil {
				return err
			}
		}
		all = append(all, m.labels)
	}
	if _, err := tx.Exec(`UPDATE threads SET labels=? WHERE account=? AND id=?`, joinLabels(ThreadLabelsFrom(all)), account, thread); err != nil {
		return err
	}
	return s.commit(tx)
}

// ChangeLabels is labels with add added and remove taken away.
func ChangeLabels(labels, add, remove []string) []string {
	set := map[string]bool{}
	for _, l := range labels {
		set[l] = true
	}
	for _, l := range add {
		set[l] = true
	}
	for _, l := range remove {
		delete(set, l)
	}
	out := make([]string, 0, len(set))
	for l := range set {
		out = append(out, l)
	}
	slices.Sort(out)
	return out
}

// LabelChange is what to add to and take away from one message's labels.
type LabelChange struct{ Add, Remove []string }

// SetEachMessageLabels changes each named message as given (a put-back:
// each as it was) and the thread's labels from its messages, in one
// transaction; messages not named keep theirs.
func (s *Store) SetEachMessageLabels(account, thread string, changes map[string]LabelChange) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT id, labels FROM messages WHERE account=? AND thread_id=?`, account, thread)
	if err != nil {
		return err
	}
	type msg struct {
		id     string
		labels []string
	}
	var ms []msg
	for rows.Next() {
		var m msg
		var l string
		if rows.Scan(&m.id, &l) == nil {
			m.labels = splitLabels(l)
			ms = append(ms, m)
		}
	}
	rows.Close()
	if len(ms) == 0 {
		return ErrNotFound
	}
	var all [][]string
	for _, m := range ms {
		if ch, ok := changes[m.id]; ok {
			m.labels = ChangeLabels(m.labels, ch.Add, ch.Remove)
			if _, err := tx.Exec(`UPDATE messages SET labels=? WHERE account=? AND id=?`, joinLabels(m.labels), account, m.id); err != nil {
				return err
			}
		}
		all = append(all, m.labels)
	}
	if _, err := tx.Exec(`UPDATE threads SET labels=? WHERE account=? AND id=?`, joinLabels(ThreadLabelsFrom(all)), account, thread); err != nil {
		return err
	}
	return s.commit(tx)
}

// MessageLabels are a thread's messages' labels by id, without reading
// their bodies (a snapshot before a change, on the screen's key path).
func (s *Store) MessageLabels(account, thread string) (map[string][]string, error) {
	rows, err := s.db.Query(`SELECT id, labels FROM messages WHERE account=? AND thread_id=?`, account, thread)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id, l string
		if rows.Scan(&id, &l) == nil {
			out[id] = splitLabels(l)
		}
	}
	return out, rows.Err()
}

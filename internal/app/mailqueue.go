package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Theyashsawarkar/narada/internal/google"
	"github.com/Theyashsawarkar/narada/internal/store"
)

// Mail changes (read, archive, star, labels, trash) are work that must not
// be lost when Gmail says "not now". Each one is changed in the local copy
// at once (the screen reacts), saved in the mail_actions queue with each
// thread's labels from before, then sent to Gmail: many threads at a time
// in batches (messages.batchModify, 50 quota units for up to 1,000
// messages), the rest one by one. What Gmail refuses for a passing reason
// (too fast, a bad moment, no network) waits and goes again by itself,
// sooner after progress, later after each miss; what it refuses for
// carrying too much is cut in half and sent again; what it refuses for
// good is put back here exactly as it was (and fetched again, to be sure)
// and kept, with Gmail's reason, for `narada mail queue` to show or retry.
// A change waits for any earlier change to the same threads, so an undo
// is never overtaken by what it undoes. A process works a change only
// while it owns it: its claim is renewed with every call (a heartbeat), and
// one whose heartbeat stopped for five minutes is taken over.

// ErrQueued says a change is safe in the queue but hasn't reached Gmail
// yet: it will go by itself. Not a failure.
var ErrQueued = errors.New("saved; it goes to Gmail by itself")

// QueuedError is ErrQueued with what is left and why it waits.
type QueuedError struct {
	Left int
	Why  string
}

func (e *QueuedError) Error() string {
	them := "them"
	if e.Left == 1 {
		them = "it"
	}
	if cmd, ok := SignInNeeded(e.Why); ok {
		// not by itself: it waits for you
		reach := "they reach"
		if e.Left == 1 {
			reach = "it reaches"
		}
		return fmt.Sprintf("%s saved here; %s Gmail once you sign in again (%s)", threadsWord(e.Left), reach, cmd)
	}
	if e.Why == "" {
		return fmt.Sprintf("%s saved; Gmail gets %s in a moment", threadsWord(e.Left), them)
	}
	return fmt.Sprintf("%s saved; Gmail gets %s by itself (%s)", threadsWord(e.Left), them, e.Why)
}

func (e *QueuedError) Is(target error) bool { return target == ErrQueued }

// waitWhy is why a change waits: the account's sign-in when Google signed
// narada out (that is what it really waits for), else why.
func (a *App) waitWhy(account, why string) string {
	if a.Store.SignInWaits(account) > 0 {
		return google.SignedOut + ": run narada auth add " + account
	}
	return why
}

// SignInNeeded: a reason that says Google signed narada out, and the
// command that signs in again.
func SignInNeeded(why string) (cmd string, ok bool) {
	if !strings.Contains(why, google.SignedOut) {
		return "", false
	}
	if i := strings.Index(why, "narada auth add"); i >= 0 {
		cmd = why[i:]
		if j := strings.IndexAny(cmd, ";)"); j >= 0 {
			cmd = cmd[:j]
		}
		return strings.TrimSpace(cmd), true
	}
	return "narada auth add", true
}

// IsQueued: the change waits in the queue (not lost, not failed).
func IsQueued(err error) bool { return errors.Is(err, ErrQueued) }

// RefusedError: Gmail refused the change to N threads for good; they are
// back as they were here, kept in the queue with Gmail's reason. Queued:
// more of the same change still waits to go (it will by itself).
type RefusedError struct {
	N       int
	Why     string
	Queued  int
	Threads []string // the ones refused (when known)
}

func (e *RefusedError) Error() string {
	why := strings.TrimPrefix(e.Why, "Gmail refused it: ")
	msg := fmt.Sprintf("Gmail refused the change to %s (%s); put back as it was", threadsWord(e.N), why)
	if e.Queued > 0 {
		msg += fmt.Sprintf(" · %s more on their way", threadsWord(e.Queued))
	}
	return msg
}

func threadsWord(n int) string {
	if n == 1 {
		return "1 thread"
	}
	return fmt.Sprintf("%d threads", n)
}

// Batching and retrying.
var (
	// batchMin: a change to at least this many threads goes in batches
	batchMin = 3
	// batchIDs is how many message ids one batchModify call carries at
	// first (Gmail takes 1,000; a refusal for size halves it)
	batchIDs = 500
	// actionTries is how many failed tries in a row a change gets before
	// it is given up (with progress in between, the count starts over)
	actionTries = 12
	// tryNow is how long an action waits for Gmail before it is left to
	// the queue (the screen is not kept waiting)
	tryNow = 20 * time.Second
	// actionBackoffFirst is the first wait after a miss (tests shorten it)
	actionBackoffFirst = 15 * time.Second
)

// heartbeatEvery is how often a change being worked renews its claim.
var heartbeatEvery = time.Minute

// actionBackoff is the wait before try n+1 after n failures in a row:
// 15 s, 30 s, 1 m, 2 m, 5 m, 10 m, then every 30 m.
func actionBackoff(n int) time.Duration {
	steps := []time.Duration{actionBackoffFirst, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}
	if n >= 1 && n-1 < len(steps) {
		return steps[n-1]
	}
	return 30 * time.Minute
}

// ChangeMail changes threads, here at once and on Gmail through the
// queue: op is store.OpModify (add, remove labels), OpTrash or OpUntrash.
// It returns nil when Gmail has it all, a *QueuedError (IsQueued) when
// some of it waits to go by itself, or a *RefusedError when Gmail refused
// some of it for good (put back here).
func (a *App) ChangeMail(ctx context.Context, account, op string, threads []string, add, remove []string) error {
	threads = dedupe(threads)
	if len(threads) == 0 {
		return nil
	}
	if _, err := a.Client(account); err != nil {
		// not signed in: nothing to queue for; what the screen already
		// changed goes back as it was
		for k, l := range beforeFrom(ctx) {
			if acc, id, ok := strings.Cut(k, "/"); ok && acc == account && !strings.Contains(id, "#") { // threads; their messages come again from Gmail
				_ = a.Store.SetThreadLabelsTo(acc, id, l)
				// the thread's labels are back; its messages only roughly
				// (the change put back on each): Gmail's copy, once signed
				// in, says exactly
				_ = a.Store.AddPending(acc, []string{id}, false)
			}
		}
		return fmt.Errorf("%s: %w", account, err)
	}
	ladd, lrem := opLabels(op, add, remove)
	before := map[string][]string{}
	given := beforeFrom(ctx)
	for _, id := range threads {
		if l, ok := given[account+"/"+id]; ok {
			before[id] = l // the caller changed the screen first and kept these
			for k, ml := range given {
				if strings.HasPrefix(k, account+"/"+id+"#") {
					before[strings.TrimPrefix(k, account+"/")] = ml
				}
			}
		} else {
			snap := map[string][]string{}
			SnapshotLabels(a.Store, snap, account, id)
			for k, l := range snap {
				before[strings.TrimPrefix(k, account+"/")] = l
			}
		}
		if err := a.applyLocally(account, id, messagesFrom(ctx), op, len(threads), ladd, lrem); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	// an earlier change to one of these threads still on its way: this
	// one goes after it, never before
	behind := a.Store.EarlierMailActions(account, threads)
	if behind.ID > 0 && behind.State == store.ActionQueued && behind.Attempts == 0 && sameThreads(behind.Threads, threads) &&
		slices.Equal(behind.Messages, scopedMessages(ctx, op, threads)) && // the same messages, or both the whole thread
		isInverse(behind, op, add, remove) && undoesExactly(behind, op, add, remove) {
		// the exact undo of a change Gmail hasn't seen at all: drop both
		if ok, _ := a.Store.CancelMailAction(behind.ID); ok {
			if still := a.Store.EarlierMailActions(account, threads); still.ID > 0 {
				// an older change to them still waits: not all at Gmail yet
				return &QueuedError{Left: len(threads), Why: a.waitWhy(account, fmt.Sprintf("waits for #%d, your earlier change to some of these threads", still.ID))}
			}
			return nil
		}
	}
	act := store.MailAction{Account: account, Op: op, Threads: threads, Add: add, Remove: remove, Before: before}
	act.Messages = scopedMessages(ctx, op, threads)
	if behind.ID > 0 && behind.State == store.ActionQueued {
		act.NextAt = behind.NextAt
	}
	id, err := a.Store.AddMailAction(act)
	if err != nil {
		return err
	}
	if behind.ID > 0 {
		a.Kick()
		return &QueuedError{Left: len(threads), Why: a.waitWhy(account, "it waits for your earlier change to them")}
	}
	// try at once, but never keep the caller long: what doesn't go now
	// goes from the queue
	tctx, cancel := context.WithTimeout(ctx, tryNow)
	defer cancel()
	got, err := a.runMailAction(tctx, id)
	if err != nil {
		return err
	}
	return a.result(got)
}

// SnapshotLabels records a thread's labels and each of its messages'
// ("acc/id" and "acc/id#message") in before, ahead of a change made on the
// screen: a refusal puts each message back as it was, not the thread's
// labels onto every message.
func SnapshotLabels(st *store.Store, before map[string][]string, account, id string) {
	if t, err := st.Thread(account, id); err == nil {
		before[account+"/"+id] = t.Labels
	}
	if ml, err := st.MessageLabels(account, id); err == nil { // labels only: no bodies on the key path
		for m, l := range ml {
			before[account+"/"+id+"#"+m] = l
		}
	}
}

type beforeKey struct{}

// WithLabelsBefore tells ChangeMail the threads' labels from before the
// caller changed them on the screen ("account/thread" -> labels), so a
// refusal puts back what really was.
func WithLabelsBefore(ctx context.Context, before map[string][]string) context.Context {
	return context.WithValue(ctx, beforeKey{}, before)
}

// scopedMessages are the messages a change will name (none: the whole
// thread), as ChangeMail decides it.
func scopedMessages(ctx context.Context, op string, threads []string) []string {
	if msgs := messagesFrom(ctx); len(msgs) > 0 && len(threads) == 1 && op == store.OpModify {
		return msgs
	}
	return nil
}

// applyLocally makes a change in the local copy: to the messages it names
// (and the thread's labels from its messages), else to the whole thread.
func (a *App) applyLocally(account, thread string, named []string, op string, threads int, add, remove []string) error {
	if len(named) > 0 && threads == 1 && op == store.OpModify {
		return a.Store.SetMessagesLabels(account, thread, named, add, remove)
	}
	return a.Store.SetThreadLabels(account, thread, add, remove)
}

type messagesKey struct{}

// WithMessages tells ChangeMail which messages of the (one) thread the
// change is for: the screen marking read what it showed. Gmail gets those
// message ids, so a reply that reached Gmail but isn't here yet stays
// unread there.
func WithMessages(ctx context.Context, ids []string) context.Context {
	return context.WithValue(ctx, messagesKey{}, ids)
}

func messagesFrom(ctx context.Context) []string {
	m, _ := ctx.Value(messagesKey{}).([]string)
	return m
}

func beforeFrom(ctx context.Context) map[string][]string {
	b, _ := ctx.Value(beforeKey{}).(map[string][]string)
	return b
}

// result turns how a change was left into what its caller hears.
func (a *App) result(act store.MailAction) error {
	queued := 0
	if act.State == store.ActionQueued || act.State == store.ActionRunning {
		queued = len(act.Threads)
		a.Kick() // the daemon (or this process's deliverer) takes it from here
	}
	switch {
	case act.State == store.ActionFailed:
		return &RefusedError{N: len(act.Threads) + act.Refused, Why: act.Error, Threads: append(append([]string{}, act.RefusedIDs...), act.Threads...)}
	case act.Refused > 0:
		return &RefusedError{N: act.Refused, Why: act.RefusedWhy, Queued: queued, Threads: act.RefusedIDs}
	case queued > 0:
		return &QueuedError{Left: queued, Why: act.Error}
	}
	return nil
}

func sameThreads(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := map[string]bool{}
	for _, x := range a {
		set[x] = true
	}
	for _, x := range b {
		if !set[x] {
			return false
		}
	}
	return true
}

// undoesExactly: doing old and then the new change leaves every thread's
// labels as they were before old (old changed something the new one
// puts back, and nothing else): only then can both be dropped.
func undoesExactly(old store.MailAction, op string, add, remove []string) bool {
	oa, or := opLabels(old.Op, old.Add, old.Remove)
	na, nr := opLabels(op, add, remove)
	for _, id := range old.Threads {
		before, ok := old.Before[id]
		if !ok {
			return false
		}
		after := changeLabels(changeLabels(before, oa, or), na, nr)
		if !sameThreads(after, dedupe(before)) {
			return false
		}
	}
	return true
}

// isInverse: the new change exactly undoes the old one.
func isInverse(old store.MailAction, op string, add, remove []string) bool {
	switch {
	case old.Op == store.OpTrash:
		return op == store.OpUntrash
	case old.Op == store.OpUntrash:
		return op == store.OpTrash
	case op != store.OpModify:
		return false
	}
	return sameThreads(old.Add, remove) && sameThreads(old.Remove, add)
}

// explain is google.Explain with the account named.
func (a *App) explain(account string, err error) string {
	return strings.ReplaceAll(google.Explain(err), "<account>", account)
}

func opLabels(op string, add, remove []string) ([]string, []string) {
	switch op {
	case store.OpTrash:
		return []string{"TRASH"}, []string{"INBOX"}
	case store.OpUntrash:
		return []string{"INBOX"}, []string{"TRASH"}
	}
	return add, remove
}

// flushMailActions sends the queued changes that are due. A change whose
// account Gmail is resting (after a rate limit) waits its turn without
// holding up the others.
func (a *App) flushMailActions(ctx context.Context) {
	d := a.dl()
	if !d.mailMu.TryLock() {
		return // already at it
	}
	d.flushing.Store(true)
	defer func() {
		d.flushing.Store(false)
		d.mailMu.Unlock()
		if next := a.Store.NextMailAction(); next > 0 {
			// a change still waits (due now, or put off to a later try):
			// the deliverer sets its timer by it now. While this flush ran
			// it couldn't (it skips the next change's time while a flush
			// is at it), and would otherwise sleep its idle five minutes
			a.Wake()
		}
	}()
	_ = a.Store.RecoverMailActions()
	due, err := a.Store.DueMailActions()
	if err != nil {
		return
	}
	busy := map[string]int64{}
	for _, act := range due {
		if ctx.Err() != nil {
			return
		}
		if until, ok := busy[act.Account]; ok {
			// Gmail said "later" for this account: this one waits as long
			_ = a.Store.DeferMailAction(act.ID, max(until, time.Now().Add(5*time.Second).UnixMilli()))
			continue
		}
		got, err := a.runMailAction(ctx, act.ID)
		if err == nil && got.State == store.ActionQueued && !got.Blocked {
			// Gmail said "later" (not: this one waits behind another of
			// yours): the rest of this account later too
			busy[act.Account] = got.NextAt
		}
	}
}

// stillThere are those of ids Gmail still has in the thread (none when it
// can't say).
func (a *App) stillThere(ctx context.Context, c *google.Client, thread string, ids []string) []string {
	gt, err := c.GetThread(ctx, thread)
	if err != nil {
		return nil
	}
	var left []string
	for _, m := range gt.Messages {
		if slices.Contains(ids, m.ID) {
			left = append(left, m.ID)
		}
	}
	return left
}

// startMailActions flushes the queued changes on their own goroutine: a
// long one (thousands of threads) never holds up a send.
func (a *App) startMailActions(ctx context.Context) {
	next := a.Store.NextMailAction()
	if next == 0 || next > time.Now().UnixMilli() || a.dl().flushing.Load() {
		return // nothing due now (the deliverer's timer comes back at its time)
	}
	go a.flushMailActions(ctx)
}

// runMailAction claims a change and sends as much of it as Gmail takes
// now, saving progress after every call. It returns the change as it was
// left: done, failed, queued again for later, or (another process has it)
// as it was found.
func (a *App) runMailAction(ctx context.Context, id int64) (store.MailAction, error) {
	act, err := a.Store.MailAction(id)
	if err != nil || act.State != store.ActionQueued {
		return act, err
	}
	if first := a.Store.BlockedBy(act); first > 0 {
		// an earlier change to the same threads goes first
		at := time.Now().Add(5 * time.Second).UnixMilli()
		if b, err := a.Store.MailAction(first); err == nil && b.State == store.ActionQueued && b.NextAt > at {
			at = b.NextAt
		}
		act.NextAt = at
		act.Error = a.waitWhy(act.Account, fmt.Sprintf("waits for #%d, your earlier change to some of these threads", first))
		_ = a.Store.WaitBehind(id, at, act.Error)
		act.Blocked = true
		return act, nil
	}
	token, ok, err := a.Store.ClaimMailAction(id)
	if err != nil || !ok {
		return act, err // someone else got there first
	}
	act.State = store.ActionRunning
	// threads refused one by one, kept as one refused change per reason;
	// what was put back is fetched again once this change is saved
	refusedFor := map[string][]string{}
	var putBack []string
	defer func() {
		if len(putBack) > 0 {
			a.refetch(act.Account, putBack)
		}
		for why, ids := range refusedFor {
			before := map[string][]string{}
			for _, id := range ids {
				for k, l := range act.Before {
					if k == id || strings.HasPrefix(k, id+"#") { // the thread's, and each message's
						before[k] = l
					}
				}
			}
			_, _ = a.Store.AddFailedMailAction(store.MailAction{Account: act.Account, Op: act.Op, Threads: ids,
				Add: act.Add, Remove: act.Remove, Error: why, Before: before, Messages: act.Messages})
		}
	}()
	// the claim is renewed every minute while this works, even inside a
	// long call or a long wait for Gmail's pace: a live process is never
	// taken over (only one whose heartbeat stopped five minutes ago)
	var tokMu sync.Mutex
	beat := time.NewTicker(heartbeatEvery)
	stopBeat := make(chan struct{})
	defer func() { beat.Stop(); close(stopBeat) }()
	go func() {
		for {
			select {
			case <-beat.C:
				tokMu.Lock()
				if t, ok := a.Store.TouchMailAction(id, token); ok {
					token = t
				}
				tokMu.Unlock()
			case <-stopBeat:
				return
			}
		}
	}()
	save := func() bool {
		tokMu.Lock()
		defer tokMu.Unlock()
		var owned bool
		token, owned = a.Store.SaveMailAction(act, token)
		return owned
	}
	stop := func(state string) (store.MailAction, error) {
		act.State = state
		save()
		return act, nil
	}
	c, err := a.Client(act.Account)
	if err != nil {
		act.Error = err.Error()
		if !save() {
			return act, nil
		}
		a.restoreLabels(act, act.Threads)
		putBack = append(putBack, act.Threads...)
		return stop(store.ActionFailed)
	}
	if act.Op == store.OpModify && act.Batch != 1 && len(act.Threads) >= batchMin {
		// a batch reaches only the messages we know of: what changed at
		// Gmail since the last sync is queued to download first, and those
		// threads go one by one (threads.modify covers all their messages)
		if acc, err := a.Store.Account(act.Account); err == nil && acc.HistoryID != "" {
			if ch, _, err := c.Changes(ctx, acc.HistoryID); err == nil {
				_ = a.Store.AddPending(act.Account, ch.Threads, true) // new messages: to fetch first
				for _, l := range ch.Labels {
					if thread, ok := a.Store.ApplyMessageLabels(act.Account, l.MsgID, l.Add, l.Remove, l.HistoryID); ok {
						a.overlayQueued(act.Account, thread)
					} else {
						_ = a.Store.AddPending(act.Account, []string{l.ThreadID}, true)
					}
				}
			}
		}
	}
	for len(act.Threads) > 0 {
		if _, until := c.Throttled(); time.Now().Before(until) {
			// Gmail is resting after a rate limit: wait in the queue,
			// not in a call
			act.NextAt, act.Error = until.UnixMilli(), "Gmail asked narada to slow down"
			return stop(store.ActionQueued)
		}
		took, version, callErr := a.mailActionStep(ctx, c, &act)
		var apiErr *google.APIError
		switch {
		case callErr == nil:
			// Gmail's version of the change itself (a thread's change says
			// it; for a batch, the mailbox's right after, 1 quota unit): a
			// copy older than that gets it laid on again, a newer one
			// already has it. Unknown (0): a copy whose download started
			// before it isn't stored (store.UnknownDoneSince). The
			// mailbox's version is read a moment after the call: a change
			// on the web in that moment gets a lower number, and a copy
			// from before the batch has the batch laid on over it, until
			// the thread next changes (a window of milliseconds)
			if version == 0 {
				if _, hid, err := c.Profile(ctx); err == nil {
					version, _ = strconv.ParseInt(hid, 10, 64)
				}
			}
			a.Store.NoteDone(act.Account, act.Threads[:took], act.Op, act.Add, act.Remove, version, act.Messages...)
			act.Threads = act.Threads[took:]
			act.DoneCount += took
			act.Attempts, act.Error = 0, ""
		case google.IsNotFound(callErr) && took == 1 && len(act.Messages) > 0:
			// a message it names is gone (deleted on the web), not the
			// thread: the others still get it (asked again with those that
			// are left, once fewer); the thread comes again from Gmail
			_ = a.Store.AddPending(act.Account, act.Threads[:1], false)
			if left := a.stillThere(ctx, c, act.Threads[0], act.Messages); len(left) > 0 && len(left) < len(act.Messages) {
				act.Messages = left
				continue
			}
			act.Threads = act.Threads[1:]
		case google.IsNotFound(callErr) && took == 1:
			// the thread is gone from Gmail: nothing left to change
			_ = a.Store.DeleteThread(act.Account, act.Threads[0])
			act.Threads = act.Threads[1:]
		case google.IsAuthExpired(callErr):
			// only signing in again helps: wait for it, put nothing back
			a.ForgetClient(act.Account)
			act.Error, act.NextAt = a.explain(act.Account, callErr), time.Now().Add(10*time.Minute).UnixMilli()
			return stop(store.ActionQueued)
		case took > 1 && google.IsTooBig(callErr):
			act.Batch = max(1, effectiveBatch(act)/2) // smaller pieces, at once
		case ctx.Err() != nil && !google.IsRateLimit(callErr):
			// our own time ran out (the screen's short try): the deliverer
			// goes on at once. It counts as a try: the request may have
			// reached Gmail (so an undo can't just drop it)
			act.Attempts++
			act.NextAt = 0
			return stop(store.ActionQueued)
		case google.IsTransient(callErr) || !errors.As(callErr, &apiErr):
			// passing, or not an answer from Gmail at all (we can't tell
			// it refused): wait and try again, never refuse for good
			act.Attempts++
			act.Error = a.explain(act.Account, callErr)
			if act.Attempts >= actionTries {
				if !save() {
					return act, nil // another process has it now
				}
				a.restoreLabels(act, act.Threads)
				putBack = append(putBack, act.Threads...)
				act.Error = fmt.Sprintf("gave up after %d tries: %s", act.Attempts, act.Error)
				return stop(store.ActionFailed)
			}
			act.NextAt = time.Now().Add(actionBackoff(act.Attempts)).UnixMilli()
			if _, until := c.Throttled(); until.After(time.UnixMilli(act.NextAt)) {
				act.NextAt = until.UnixMilli()
			}
			return stop(store.ActionQueued)
		case errors.As(callErr, &apiErr) && apiErr.Status == 403 || google.IsMissingScope(callErr):
			// a refusal of the account, not of one thread (no permission,
			// an API turned off, a daily limit): every thread would get the
			// same answer, so the whole change fails once
			act.Error = a.explain(act.Account, callErr)
			if !save() {
				return act, nil // another process has it now
			}
			a.restoreLabels(act, act.Threads)
			putBack = append(putBack, act.Threads...)
			return stop(store.ActionFailed)
		case took > 1:
			// a batch refused as a whole: go one thread at a time, so
			// one bad thread can't hold back the rest
			act.Batch = 1
		default:
			// this one thread was refused for good: put it back here,
			// keep it apart as failed, and go on with the others (if the
			// change is still ours: a process that took it over does that)
			if !save() {
				return act, nil
			}
			bad := act.Threads[0]
			why := a.explain(act.Account, callErr)
			a.restoreLabels(act, []string{bad})
			putBack = append(putBack, bad)
			refusedFor[why] = append(refusedFor[why], bad) // one row per reason, at the end
			act.Threads = act.Threads[1:]
			act.Refused++
			act.RefusedWhy = why
			act.RefusedIDs = append(act.RefusedIDs, bad)
		}
		if !save() {
			return act, nil // no longer ours: another process took it over
		}
	}
	act.Error = ""
	return stop(store.ActionDone)
}

func effectiveBatch(act store.MailAction) int {
	if act.Batch > 0 {
		return act.Batch
	}
	return batchIDs
}

// mailActionStep makes one call for the front of act.Threads and says how
// many threads it covered.
func (a *App) mailActionStep(ctx context.Context, c *google.Client, act *store.MailAction) (took int, version int64, err error) {
	first := act.Threads[0]
	switch act.Op {
	case store.OpTrash:
		version, err = c.TrashThreadV(ctx, first, true)
		return 1, version, err
	case store.OpUntrash:
		// Gmail's untrash only takes it out of the bin (Google: it "does
		// not return the message to the Inbox"); back in the inbox, as
		// here, takes the label too. A retry of both is harmless
		if _, err = c.TrashThreadV(ctx, first, false); err != nil {
			return 1, 0, err
		}
		version, err = c.ModifyThreadV(ctx, first, []string{"INBOX"}, nil)
		return 1, version, err
	}
	if len(act.Messages) > 0 {
		// only the messages the screen showed: by id, never the thread
		return 1, 0, c.BatchModify(ctx, act.Messages, act.Add, act.Remove)
	}
	if act.Batch == 1 || len(act.Threads) < batchMin {
		version, err = c.ModifyThreadV(ctx, first, act.Add, act.Remove)
		return 1, version, err
	}
	// a batch: whole threads' messages, up to the batch size. A thread
	// whose local copy may be behind Gmail (none here yet, or waiting to
	// download) goes on its own: a batch only reaches the messages we
	// know of, threads.modify all of them
	limit := effectiveBatch(*act)
	var ids []string
	n := 0
	for _, t := range act.Threads {
		m := a.Store.MessageIDs(act.Account, t)
		if len(m) == 0 || a.Store.HasPending(act.Account, t) {
			if n == 0 {
				version, err = c.ModifyThreadV(ctx, t, act.Add, act.Remove)
				return 1, version, err
			}
			break
		}
		if n > 0 && len(ids)+len(m) > limit {
			break
		}
		ids = append(ids, m...)
		n++
	}
	if len(ids) > limit {
		// one thread alone is bigger than a batch: its own call
		version, err = c.ModifyThreadV(ctx, first, act.Add, act.Remove)
		return 1, version, err
	}
	return n, 0, c.BatchModify(ctx, ids, act.Add, act.Remove) // a batch says no version
}

// putBack shows these threads here as they were before the change (their
// labels were kept with it), then asks Gmail, which has the last word
// (another device may have changed them meanwhile).
func (a *App) putBack(act store.MailAction, threads []string) {
	a.restoreLabels(act, threads)
	a.refetch(act.Account, threads)
}

// restoreLabels is putBack's first half: each label this change touched
// goes back to how it was before it (labels it didn't touch stay as they
// are now: other changes, earlier or later, keep theirs), and changes
// still waiting after it are laid on top again.
func (a *App) restoreLabels(act store.MailAction, threads []string) {
	add, remove := opLabels(act.Op, act.Add, act.Remove)
	touched := append(append([]string{}, add...), remove...)
	for _, id := range threads {
		t, err := a.Store.Thread(act.Account, id)
		if err != nil {
			continue
		}
		if a.restoreMessages(act, id, touched) {
			continue
		}
		before, known := act.Before[id]
		if !known {
			// no record of how it was (it was still downloading): no
			// guessing; Gmail's copy (refetched) has the last word
			continue
		}
		var back, drop []string
		for _, l := range touched {
			if slices.Contains(before, l) {
				back = append(back, l)
			} else {
				drop = append(drop, l)
			}
		}
		labels := changeLabels(t.Labels, back, drop)
		for _, later := range a.Store.QueuedLabelChanges(act.Account, id) {
			if later.ID > act.ID {
				la, lr := opLabels(later.Op, later.Add, later.Remove)
				labels = changeLabels(labels, la, lr)
			}
		}
		_ = a.Store.SetThreadLabelsTo(act.Account, id, labels)
	}
}

// restoreMessages puts each message of a thread back as it was before a
// change, for the labels the change touched (a message that came after it
// keeps its own), then lays the later changes still waiting over it. False
// when the change kept no message's labels (it is put back by the thread).
func (a *App) restoreMessages(act store.MailAction, id string, touched []string) bool {
	add, _ := opLabels(act.Op, act.Add, act.Remove)
	now, _ := a.Store.MessageLabels(act.Account, id)
	changes := map[string]store.LabelChange{}
	for k, was := range act.Before {
		msg, ok := strings.CutPrefix(k, id+"#")
		if !ok || len(act.Messages) > 0 && !slices.Contains(act.Messages, msg) {
			continue // a change that names its messages put back on those alone
		}
		cur, here := now[msg]
		if !here {
			continue
		}
		var ch store.LabelChange
		for _, l := range touched {
			// only where the message still shows what the change made it:
			// another device that changed this label since has the last word
			if slices.Contains(cur, l) != slices.Contains(add, l) {
				continue
			}
			if slices.Contains(was, l) {
				ch.Add = append(ch.Add, l)
			} else {
				ch.Remove = append(ch.Remove, l)
			}
		}
		changes[msg] = ch
	}
	if len(changes) == 0 {
		// a change that named its messages, none of them here now: nothing
		// of it to put back (the refetch brings Gmail's copy); the whole
		// thread's put-back would touch messages it never named
		return len(act.Messages) > 0
	}
	if err := a.Store.SetEachMessageLabels(act.Account, id, changes); err != nil {
		return false
	}
	for _, later := range a.Store.QueuedLabelChanges(act.Account, id) {
		if later.ID > act.ID {
			la, lr := opLabels(later.Op, later.Add, later.Remove)
			_ = a.applyLocally(act.Account, id, later.Messages, later.Op, len(later.Threads), la, lr)
		}
	}
	return true
}

// refetch fetches threads from Gmail again: at once for a few (the screen
// shows the truth now), else through the download queue. Call it once no
// waiting change names them (a sync lays those over what Gmail sends).
func (a *App) refetch(account string, threads []string) {
	// a thread another change is still working on is left to the sync,
	// which lays that change over what Gmail sends (a fetch racing it
	// could save Gmail's copy from before it)
	var now, later []string
	for _, id := range threads {
		if len(a.Store.QueuedLabelChanges(account, id)) > 0 {
			later = append(later, id)
		} else {
			now = append(now, id)
		}
	}
	_ = a.Store.AddPending(account, later, false)
	threads = now
	if len(threads) == 0 {
		return
	}
	// queued to download first (then taken off when the fetch lands): while
	// it is in flight, a change to these threads goes one by one, with its
	// own version, never in a batch that can't say which copy it beats
	_ = a.Store.AddPending(account, threads, false)
	if len(threads) <= 20 {
		a.bg.Add(1)
		go func() { // never keeps the caller waiting
			defer a.bg.Done()
			a.refetchNow(account, threads)
		}()
		return
	}
	_ = a.Store.AddPending(account, threads, false)
}

func (a *App) refetchNow(account string, threads []string) {
	if c, err := a.Client(account); err == nil {
		if acc, err := a.Store.Account(account); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if _, err := a.fetchThreads(ctx, c, acc, threads, false); err == nil {
				return
			}
		}
	}
	_ = a.Store.AddPending(account, threads, false)
}

// RetryMailChange puts a failed change back in the queue and sends it:
// the local copy shows it again at once.
func (a *App) RetryMailChange(ctx context.Context, id int64) error {
	act, err := a.Store.MailAction(id)
	if err != nil {
		return err
	}
	if act.State != store.ActionFailed {
		return fmt.Errorf("change #%d is %s, not refused", id, act.State)
	}
	ok, err := a.Store.RetryMailAction(id)
	if err != nil || !ok {
		return err
	}
	ladd, lrem := opLabels(act.Op, act.Add, act.Remove)
	for _, t := range act.Threads {
		_ = a.Store.SetThreadLabels(act.Account, t, ladd, lrem)
	}
	tctx, cancel := context.WithTimeout(ctx, tryNow)
	defer cancel()
	got, err := a.runMailAction(tctx, id)
	if err != nil {
		return err
	}
	return a.result(got)
}

// CancelMailChange drops a change that hasn't been sent: one waiting in
// the queue (put back here as it was) or one Gmail refused. One being
// sent right now can't be called back.
func (a *App) CancelMailChange(id int64) error {
	act, err := a.Store.MailAction(id)
	if err != nil {
		return err
	}
	ok, err := a.Store.CancelMailAction(id)
	if err != nil {
		return err
	}
	if !ok {
		if act.State == store.ActionRunning {
			return fmt.Errorf("change #%d is being sent right now; undo it once it's done", id)
		}
		return fmt.Errorf("change #%d already reached Gmail", id)
	}
	if act.State == store.ActionQueued {
		a.putBack(act, act.Threads)
	}
	return nil
}

// MailVerbIDs does a mail verb (see MailVerb) to threads named by id
// (any account): one batched change per account, every account even when
// one is refused. Unknown ids fail before anything changes. Returns a
// *RefusedError when Gmail refused some, else a *QueuedError for what
// waits in the queue.
func (a *App) MailVerbIDs(ctx context.Context, verb string, ids []string) error {
	var order []string
	groups := map[string][]string{}
	for _, id := range ids {
		acc := ""
		if t, err := a.Store.FindThread(id); err == nil {
			acc = t.Account
		} else if p := a.Store.PendingAccount(id); p != "" {
			acc = p // still downloading: Gmail has it, the change can go
		} else {
			return fmt.Errorf("%s: %w", id, err)
		}
		if _, ok := groups[acc]; !ok {
			order = append(order, acc)
		}
		groups[acc] = append(groups[acc], id)
	}
	return EachAccount(order, groups, func(acc string, list []string) error {
		return a.MailVerb(ctx, acc, verb, list)
	})
}

// EachAccount runs f for every account's threads and puts their answers
// together: every account goes; the first error that is neither queued
// nor refused is the answer, else refused and queued counts add up.
func EachAccount(order []string, groups map[string][]string, f func(acc string, list []string) error) error {
	var refused *RefusedError
	var hard error
	queued, why := 0, ""
	for _, acc := range order {
		err := f(acc, groups[acc])
		var q *QueuedError
		var r *RefusedError
		switch {
		case err == nil:
		case errors.As(err, &r):
			if refused == nil {
				refused = &RefusedError{Why: r.Why}
			}
			refused.N += r.N
			refused.Threads = append(refused.Threads, r.Threads...)
			queued += r.Queued
		case errors.As(err, &q):
			queued += q.Left
			if why == "" {
				why = q.Why
			}
		default:
			if hard == nil {
				hard = err // the other accounts still go
			}
		}
	}
	if hard != nil {
		return hard
	}
	if refused != nil {
		refused.Queued = queued
		return refused
	}
	if queued > 0 {
		return &QueuedError{Left: queued, Why: why}
	}
	return nil
}

// FlushMailChanges sends the queued changes that are due now and waits
// for it (a command run with no daemon to do it later).
func (a *App) FlushMailChanges(ctx context.Context) {
	a.flushMailActions(ctx)
}

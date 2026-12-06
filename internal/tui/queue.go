package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/Theyashsawarkar/narada/internal/app"
	"github.com/Theyashsawarkar/narada/internal/store"
)

// Mail waiting for Gmail, on the screen: a catch-up bar and badges in the
// top bar (yellow while things are on their way, red when Gmail refused a
// change), and :queue, a window listing the changes, to retry or cancel.

// loadQueueState reads what waits for Gmail (reload calls it).
func (m *Model) loadQueueState() {
	m.behind, m.queuedN, m.refusedN, m.gmailRest, m.syncErr = 0, 0, 0, time.Time{}, ""
	m.retryingN = m.a.Store.RetryingSends()
	m.signInAcc = ""
	accs, _ := m.a.Store.Accounts()
	for _, x := range accs {
		// the background sync's last error, when it needs you (a passing
		// one is the catch-up's business)
		if e := firstNonEmpty(x.LastError, x.ChatError); e != "" && m.syncErr == "" && !passing(e) {
			m.syncErr = x.Name + ": " + e
		}
	}
	for _, acc := range m.a.AccountNames() {
		if m.signInAcc == "" && m.a.Store.SignInWaits(acc) > 0 {
			m.signInAcc = acc // Google signed narada out: what waits, waits for you
		}
		m.behind += m.a.Store.PendingCount(acc)
		q, r := m.a.Store.MailActionCounts(acc)
		m.queuedN += q
		m.refusedN += r
		if until := m.a.GmailRest(acc); until.After(m.gmailRest) {
			m.gmailRest = until
		}
	}
	if m.behind == 0 {
		m.behindPeak = 0 // caught up: the next catch-up starts its own bar
	}
	m.behindPeak = max(m.behindPeak, m.behind)
}

// queueParts are the pieces of the section line's right side about mail
// waiting for Gmail, least important first (they drop off in that order
// when there's no room): each has a full and a short form.
func (m Model) queueParts() (parts [][2]string) {
	s := m.styles
	if time.Now().Before(m.gmailRest) && (m.behind > 0 || m.queuedN > 0) {
		parts = append(parts, [2]string{s.yellow.Render("Gmail asked to slow down, on at " + m.gmailRest.Format("15:04")), ""})
	}
	if m.behind > 0 {
		const n = 8
		done := m.behindPeak - m.behind
		filled := min(n, done*n/max(1, m.behindPeak))
		bar := s.yellow.Render(strings.Repeat("▰", filled)) + s.muted.Render(strings.Repeat("▱", n-filled))
		parts = append(parts, [2]string{s.yellow.Render("catching up ") + bar + s.yellow.Render(fmt.Sprintf(" %s to go", thousands(m.behind))),
			s.yellow.Render(fmt.Sprintf("↓%s to go", thousands(m.behind)))})
	}
	if m.retryingN > 0 {
		parts = append(parts, [2]string{s.yellow.Render(fmt.Sprintf("◷ %s waiting", countOf(m.retryingN, "send", "sends"))),
			s.yellow.Render(fmt.Sprintf("◷ %s", countOf(m.retryingN, "send", "sends")))})
	}
	if m.queuedN > 0 && m.signInAcc == "" {
		parts = append(parts, [2]string{s.yellow.Render(fmt.Sprintf("◷ %s on their way", countOf(m.queuedN, "change", "changes"))),
			s.yellow.Render(fmt.Sprintf("◷ %s", countOf(m.queuedN, "change", "changes")))})
	}
	if m.signInAcc != "" {
		// it waits for you, not for Gmail: say what to do
		parts = append(parts, [2]string{s.red.Render("! signed out of " + m.signInAcc + " · run narada auth add " + m.signInAcc),
			s.red.Render("! signed out · narada auth add")})
	} else if m.syncErr != "" {
		parts = append(parts, [2]string{s.red.Render("! " + ansi.Truncate(m.syncErr, 60, "…")), s.red.Render("! sync · narada doctor")})
	}
	if m.refusedN > 0 {
		parts = append(parts, [2]string{s.red.Render(fmt.Sprintf("! Gmail refused %s · :queue", countOf(m.refusedN, "change", "changes"))),
			s.red.Render(fmt.Sprintf("! %d refused · :queue", m.refusedN))})
	}
	return parts
}

// queueBar fits the waiting parts in room cells: full forms if they fit,
// else short ones, else the least important drop off first (what needs
// you, red, goes last). "" when nothing waits or nothing fits.
func (m Model) queueBar(room int) string {
	parts := m.queueParts()
	sep := m.styles.muted.Render(" · ")
	join := func(ps [][2]string, short bool) string {
		var out []string
		for _, p := range ps {
			t := p[0]
			if short {
				t = p[1]
			}
			if t != "" {
				out = append(out, t)
			}
		}
		return strings.Join(out, sep)
	}
	fit := func(parts [][2]string) string {
		for len(parts) > 0 {
			if t := join(parts, false); lipgloss.Width(t) <= room {
				return t
			}
			if t := join(parts, true); t != "" && lipgloss.Width(t) <= room {
				return t
			}
			parts = parts[1:]
		}
		return ""
	}
	if t := fit(parts); t != "" && (m.queueUrgent() == "" || strings.Contains(ansi.Strip(t), "! ")) {
		return t
	}
	// the red part goes to the footer (queueUrgent): the rest fits here
	// on its own
	var rest [][2]string
	for _, p := range parts {
		if !strings.HasPrefix(ansi.Strip(p[0]), "! ") {
			rest = append(rest, p)
		}
	}
	return fit(rest)
}

// queueUrgent is the red part (what needs you) for the footer, when the
// section line has no room for it.
func (m Model) queueUrgent() string {
	switch {
	case m.signInAcc != "":
		return m.styles.red.Render("! signed out · narada auth add " + m.signInAcc)
	case m.refusedN > 0:
		return m.styles.red.Render(fmt.Sprintf("! %d refused · :queue", m.refusedN))
	case m.syncErr != "":
		return m.styles.red.Render("! sync · narada doctor")
	}
	return ""
}

func countOf(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%s %s", thousands(n), many)
}

// passing: an account error that goes away by itself (Gmail slowing
// narada down, the network, Google's own hiccup).
func passing(e string) bool {
	for _, w := range []string{"slow down", "too long to answer", "no internet", "can't reach Google", "problem on its side"} {
		if strings.Contains(e, w) {
			return true
		}
	}
	return false
}

// queueItems are the changes :queue lists: waiting, being sent, refused.
func (m Model) queueItems() []store.MailAction {
	acts, _ := m.a.Store.MailActions()
	var out []store.MailAction
	for _, x := range acts {
		if x.State != store.ActionDone {
			out = append(out, x)
		}
	}
	return out
}

// describeChange says what a mail change does, in words (labels by name).
func (m Model) describeChange(x store.MailAction) string {
	names := map[string]string{}
	if ls, err := m.a.Store.Labels(x.Account); err == nil {
		for _, l := range ls {
			names[l.ID] = l.Name
		}
	}
	name := func(id string) string { return firstNonEmpty(names[id], id) }
	switch x.Op {
	case store.OpTrash:
		return "trash"
	case store.OpUntrash:
		return "out of the trash"
	}
	words := map[string][2]string{"UNREAD": {"unread", "read"}, "INBOX": {"unarchive", "archive"}, "STARRED": {"star", "unstar"}}
	var parts []string
	for _, l := range x.Add {
		if w, ok := words[l]; ok {
			parts = append(parts, w[0])
		} else {
			parts = append(parts, "label "+name(l))
		}
	}
	for _, l := range x.Remove {
		if w, ok := words[l]; ok {
			parts = append(parts, w[1])
		} else {
			parts = append(parts, "no label "+name(l))
		}
	}
	return strings.Join(parts, ", ")
}

func (m Model) queuePopup() []string {
	s := m.styles
	w := min(m.w-4, 100)
	items := m.queueItems()
	body := []string{s.text.Bold(true).Render("Mail waiting for Gmail")}
	if m.behind > 0 {
		body = append(body, s.yellow.Render(fmt.Sprintf("catching up: %s still to download, newest first; they come by themselves", countOf(m.behind, "thread", "threads"))))
	}
	if len(items) == 0 {
		body = append(body, s.green.Render("no changes waiting: Gmail has everything you did"))
	}
	room := max(3, m.bodyHeight()-10)
	sel := min(m.queueSel, max(0, len(items)-1))
	top := max(0, min(sel-room/2, len(items)-room))
	for i := top; i < min(len(items), top+room); i++ {
		x := items[i]
		var state string
		col := s.yellow
		switch x.State {
		case store.ActionFailed:
			state, col = "refused", s.red
		case store.ActionRunning:
			state = "sending now"
		default:
			state = "waiting"
			if x.NextAt > time.Now().UnixMilli() {
				state += ", next try " + time.UnixMilli(x.NextAt).Format("15:04")
			}
		}
		line := fmt.Sprintf("%s · %s · %s", m.describeChange(x), countOf(len(x.Threads), "thread", "threads"), state)
		if subj := m.firstSubject(x); subj != "" {
			line += s.muted.Render("  " + subj)
		}
		mark := "  "
		if i == sel {
			mark = s.text.Bold(true).Render("▌ ")
		}
		body = append(body, mark+col.Render(line))
		if x.Error != "" {
			body = append(body, "    "+s.muted.Render(x.Error))
		}
	}
	if m.queueAsk != 0 {
		body = append(body, "", s.peach.Bold(true).Render("Cancel this change? It's put back as it was here; Gmail never gets it."), s.muted.Render("y cancels · any other key keeps it"))
	} else {
		body = append(body, "", s.muted.Render("j / k pick · R sends it now (a refused one: tries again)"), s.muted.Render("x cancels it (or forgets a refused one) · q or Esc closes"))
	}
	return m.popupFrame("queue", body, w)
}

// firstSubject is the subject of a change's first thread, to know it by.
func (m Model) firstSubject(x store.MailAction) string {
	if len(x.Threads) == 0 {
		return ""
	}
	if t, err := m.a.Store.Thread(x.Account, x.Threads[0]); err == nil {
		return t.Subject
	}
	return ""
}

func (m Model) queueKey(s string) (tea.Model, tea.Cmd) {
	items := m.queueItems()
	if id := m.queueAsk; id != 0 {
		m.queueAsk = 0
		if s != "y" {
			m.say("kept")
			return m, nil
		}
		// in the background: the screen never waits on it
		m.wait("cancelling…")
		a := m.a
		return m, func() tea.Msg {
			if err := a.CancelMailChange(id); err != nil {
				if strings.Contains(err.Error(), "being sent right now") {
					return queueDoneMsg{wait: "it's being sent right now; undo it once it's done"}
				}
				return queueDoneMsg{err: err}
			}
			return queueDoneMsg{done: "cancelled; put back as it was"}
		}
	}
	switch s {
	case "j", "down":
		m.queueSel = min(m.queueSel+1, max(0, len(items)-1))
	case "k", "up":
		m.queueSel = max(0, m.queueSel-1)
	case "q", "esc", "ctrl+c":
		m.mode = modeNormal
	case "R":
		if len(items) == 0 {
			return m, nil
		}
		x := items[min(m.queueSel, len(items)-1)]
		a := m.a
		m.wait("sending it to Gmail…")
		return m, m.actQueue(func(ctx context.Context) error {
			if x.State == store.ActionFailed {
				return a.RetryMailChange(ctx, x.ID)
			}
			_ = a.Store.DeferMailAction(x.ID, 0) // its turn is now
			a.FlushMailChanges(ctx)
			if got, err := a.Store.MailAction(x.ID); err == nil && got.State != store.ActionDone {
				return &app.QueuedError{Left: len(got.Threads), Why: got.Error}
			}
			return nil
		})
	case "x":
		if len(items) == 0 {
			return m, nil
		}
		m.queueAsk = items[min(m.queueSel, len(items)-1)].ID // y cancels it; any other key keeps it
		m.toast = ""                                         // an old toast's hints don't apply here
	}
	return m, nil
}

// actQueue runs what :queue's R does and says how it went, in its own
// words (no undo hint: :queue has none).
func (m *Model) actQueue(f func(ctx context.Context) error) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err := f(ctx)
		var q *app.QueuedError
		if errors.As(err, &q) {
			return queueDoneMsg{wait: "still waiting: " + firstNonEmpty(q.Why, "Gmail hasn't taken it yet") + "; it goes by itself"}
		}
		if err != nil {
			return queueDoneMsg{err: err}
		}
		return queueDoneMsg{done: "Gmail has it"}
	}
}

type queueDoneMsg struct {
	done, wait string
	err        error
}

// queueFits: the section line shows the red part itself.
func (m Model) queueFits() bool {
	if m.queueUrgent() == "" {
		return true
	}
	plain := m
	plain.hits = nil // only asking: no click areas twice
	return strings.Contains(ansi.Strip(plain.sectionStrip()), "! ")
}

// retryCheckMsg looks at a send R tried again, a moment later.
type retryCheckMsg struct{ id int64 }

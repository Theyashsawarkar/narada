package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Theyashsawarkar/narada/internal/app"
	"github.com/Theyashsawarkar/narada/internal/store"
)

// What you see is seen. A mail thread, a Google Chat space or a WhatsApp
// chat shown in the right pane for read_after (a second) is marked read
// (seen, with read receipts where the chat has them), whether you opened
// it with Enter or are moving through the list; a reply that comes in
// while it is on the screen is marked seen the same way, without having
// to answer it. Only what you went to yourself counts: a row that comes
// under the cursor because the list moved (an Unread section dropping
// what you read, a reload, starting up) waits for your next key, and the
// Unread section keeps what was read there on the list until you leave
// it, so it doesn't jump. A chat counts only at its end (scrolled up,
// the newer messages aren't on the screen). Moving on within read_after
// marks nothing, and nothing is marked while it can't be looked at: a
// popup over the right pane, a terminal without focus (focus events), a
// tmux window or pane that isn't the active one. WhatsApp statuses are
// never marked seen for their senders (MarkSpaceRead keeps them local).

// shownKey is what the right pane shows now ("" when nothing that can be
// read: the list alone on a narrow screen, a popup over the whole screen,
// the composer).
func (m *Model) shownKey() string {
	switch {
	case m.mode != modeNormal && m.mode != modeChatMsg && m.mode != modeFilter && m.mode != modeConvSearch:
		return "" // a popup, picker or full screen over the right pane
	case m.tab == tabChat && m.wa && !m.waLinked:
		return ""
	case m.narrow() && m.focus == 0:
		return "" // one pane: the list is what's on the screen
	}
	if t, ok := m.curThread(); ok {
		return "t:" + t.Account + "/" + t.ID
	}
	if sp, ok := m.curSpace(); ok {
		if !m.atBottom {
			return "s:" + sp.Account + "/" + sp.Name + "#up" // its newest messages aren't on the screen
		}
		return "s:" + sp.Account + "/" + sp.Name
	}
	return ""
}

// seenOne remembers what was read in an Unread section, which keeps it on
// the list until you leave the section.
// For a thread it notes its labels then: archived, moved or deleted after,
// it goes as it would anywhere.
func (m *Model) seenOne(key string, labels []string) {
	if m.inUnreadSection() {
		if m.stayShown == nil {
			m.stayShown = map[string]string{}
		}
		m.stayShown[key] = labelsBut(labels, "UNREAD")
	}
}

func labelsBut(labels []string, drop string) string {
	l := slices.DeleteFunc(slices.Clone(labels), func(s string) bool { return s == drop })
	slices.Sort(l)
	return strings.Join(l, ",")
}

// inUnreadSection: the list shows only what is unread.
func (m *Model) inUnreadSection() bool {
	if m.search != nil {
		return false
	}
	if m.tab == tabMail {
		return m.currentSection().Label == "UNREAD"
	}
	return chatSections[m.sec%len(chatSections)] == "Unread"
}

// paneLooked: inside tmux, narada's pane is the active pane of the active
// window of an attached session (tmux without focus-events doesn't tell
// narada when you switch away). Outside tmux, or when tmux can't say: yes.
func paneLooked() bool {
	pane := os.Getenv("TMUX_PANE")
	if pane == "" || os.Getenv("TMUX") == "" {
		return true
	}
	out, err := exec.Command("tmux", "display-message", "-p", "-t", pane, "#{window_active}#{pane_active}#{session_attached}").Output()
	if err != nil {
		return true
	}
	v := strings.TrimSpace(string(out))
	return strings.HasPrefix(v, "11") && v != "110"
}

var paneLookedFn = paneLooked

// markShownSeen marks what has been on the screen for read_after as read
// (the tick calls it), up to what is drawn: a message that came in since
// stays unread until it, too, has been on the screen a moment.
func (m *Model) markShownSeen() tea.Cmd {
	after := m.a.Config.ReadAfter.Duration
	key := m.shownKey()
	moved := m.userMoved
	m.userMoved = false
	newest := m.shownNewest()
	if key != m.seenKey {
		// counts only when you went there: not when the list moved under you
		m.seenKey, m.seenSince, m.seenAsked, m.seenArmed, m.seenNewest = key, time.Now(), "", moved, newest
		return nil
	}
	if newest != m.seenNewest {
		m.seenNewest, m.seenSince = newest, time.Now() // something new drawn: a moment from now
		return nil
	}
	if !m.seenArmed {
		if !moved {
			return nil
		}
		m.seenArmed, m.seenSince = true, time.Now() // a key while it's shown: you're looking at it
		return nil
	}
	if key == "" || strings.HasSuffix(key, "#up") || after <= 0 || m.blurred || time.Since(m.seenSince) < after {
		return nil
	}
	a := m.a
	if t, ok := m.curThread(); ok && t.Unread() {
		ask := key + "#" + newest
		if ask == m.seenAsked {
			return nil
		}
		// Gmail marks the whole thread: only when what's here is what's drawn
		if now, err := a.Store.Thread(t.Account, t.ID); err != nil || now.Count != len(m.msgs) {
			return nil // the next reload draws it, and it gets its moment
		}
		if !paneLookedFn() {
			m.seenSince = time.Now() // looked at again: a moment from then
			return nil
		}
		m.seenAsked = ask
		m.seenOne("t:"+t.Account+"/"+t.ID, t.Labels)
		before := map[string][]string{}
		app.SnapshotLabels(a.Store, before, t.Account, t.ID) // a refusal puts these back, message by message
		shown := m.msgs
		ids := make([]string, 0, len(shown))
		for _, msg := range shown {
			ids = append(ids, msg.ID)
		}
		// the list shows it at once: the messages drawn, never a reply
		// a sync stored a moment ago (only those ids go to Gmail too)
		_ = a.Store.SetMessagesLabels(t.Account, t.ID, ids, nil, []string{"UNREAD"})
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			err := a.MarkShownRead(app.WithLabelsBefore(ctx, before), t.Account, t.ID, shown) // what was drawn, by id
			if err != nil && !isQueuedErr(err) {
				return doneMsg{err: fmt.Errorf("marking it read: %w", err)}
			}
			return doneMsg{}
		}
	}
	if sp, ok := m.curSpace(); ok && sp.Unread > 0 && len(m.chatMsgs) > 0 { // a status: seen here only (MarkSpaceRead)
		ask := key + "#" + newest
		if ask == m.seenAsked {
			return nil
		}
		if !paneLookedFn() {
			m.seenSince = time.Now()
			return nil
		}
		m.seenAsked = ask
		m.seenOne("s:"+sp.Account+"/"+sp.Name, nil)
		upto := m.chatMsgs[len(m.chatMsgs)-1].Created
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if err := a.MarkSpaceReadUpTo(ctx, sp.Account, sp.Name, upto); err != nil {
				return doneMsg{err: fmt.Errorf("marking it seen: %w", err)}
			}
			return doneMsg{}
		}
	}
	return nil
}

// shownNewest names the newest message drawn on the right.
func (m *Model) shownNewest() string {
	if n := len(m.chatMsgs); n > 0 {
		return fmt.Sprintf("%s@%d", m.chatMsgs[n-1].Name, m.chatMsgs[n-1].Created)
	}
	if n := len(m.msgs); n > 0 {
		return fmt.Sprintf("%d/%s", n, m.msgs[n-1].ID)
	}
	return ""
}

func isQueuedErr(err error) bool { return app.IsQueued(err) }

// keepStayShown puts back on an Unread section's list the threads read
// there since you came to it, in their places.
func (m *Model) keepStayShown(ts []store.Thread) []store.Thread {
	if len(m.stayShown) == 0 || !m.inUnreadSection() {
		return ts
	}
	have := map[string]bool{}
	for _, t := range ts {
		have["t:"+t.Account+"/"+t.ID] = true
	}
	for k, labels := range m.stayShown {
		if have[k] || !strings.HasPrefix(k, "t:") {
			continue
		}
		acc, id, _ := strings.Cut(strings.TrimPrefix(k, "t:"), "/")
		if t, err := m.a.Store.Thread(acc, id); err == nil && labelsBut(t.Labels, "UNREAD") == labels {
			ts = append(ts, t)
		}
	}
	sort.SliceStable(ts, func(i, j int) bool { return ts[i].LastDate > ts[j].LastDate })
	return ts
}

func (m *Model) hasStay(key string) bool { _, ok := m.stayShown[key]; return ok }

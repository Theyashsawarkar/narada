package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Theyashsawarkar/narada/internal/app"
	"github.com/Theyashsawarkar/narada/internal/store"
)

// Space g A opens the sign-in over the screen; Esc comes back to it, and
// the name offered is one not taken yet.
func TestAddAccountFromScreen(t *testing.T) {
	t.Setenv("NARADA_HOME", t.TempDir())
	a, err := app.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.Store.AddAccount(store.Account{Name: "work", Email: "w@example.com", Chat: true}); err != nil {
		t.Fatal(err)
	}
	m := New(a, "")
	got, _ := m.run("account.add", 1)
	s, ok := got.(setup)
	if !ok {
		t.Fatalf("Space g A gave %T, want the sign-in", got)
	}
	if s.name != "personal" || s.chat {
		t.Fatalf("offered %q chat=%v, want personal, mail only", s.name, s.chat)
	}
	back, cmd := s.key(tea.KeyMsg{Type: tea.KeyEsc})
	if _, ok := back.(Model); !ok || cmd != nil {
		t.Fatalf("Esc gave %T (cmd %v), want the screen back", back, cmd != nil)
	}

	// a signed-out account comes back with its own name and kind
	s = newAddAccount(m, "work")
	if s.name != "work" || !s.chat {
		t.Fatalf("re-sign offered %q chat=%v, want work with chat", s.name, s.chat)
	}
}

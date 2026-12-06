package tui

import (
	"errors"
	"testing"

	"github.com/Theyashsawarkar/narada/internal/app"
)

// The toast says why a change waits: behind your own earlier change (not
// Gmail's doing), Gmail's reason, or Gmail busy when there's none.
func TestWaitingWhy(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&app.QueuedError{Left: 1, Why: "waits for #12, your earlier change to some of these threads"}, "it goes after your earlier change"},
		{&app.QueuedError{Left: 1, Why: "Gmail asked narada to slow down"}, "Gmail asked narada to slow down, it goes by itself"},
		{&app.QueuedError{Left: 2}, "Gmail is busy, it goes by itself"},
		{errors.New("other"), "Gmail is busy, it goes by itself"},
	} {
		if got := waitingWhy(c.err); got != c.want {
			t.Errorf("%v: %q, want %q", c.err, got, c.want)
		}
	}
}

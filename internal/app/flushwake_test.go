package app

import (
	"context"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/store"
)

// A flush that ends with a change put off to a later try wakes the
// deliverer, so it sets its timer by that try (while the flush ran it
// skipped the change's time, and would otherwise sleep five minutes).
func TestFlushEndWakesForALaterTry(t *testing.T) {
	a, _ := setup(t)
	if _, err := a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: []string{"t-ci"},
		Remove: []string{"UNREAD"}, NextAt: time.Now().Add(30 * time.Second).UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	d := a.dl()
	select { // drain what queueing it sent
	case <-d.wake:
	default:
	}
	a.flushMailActions(context.Background()) // nothing due: it only ends
	select {
	case <-d.wake:
	case <-time.After(time.Second):
		t.Fatal("the deliverer wasn't woken: it would sleep its idle wait past the try")
	}
}

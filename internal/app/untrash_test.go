package app

import (
	"context"
	"slices"
	"testing"
)

// Gmail's untrash takes a thread out of the bin but not back to the inbox
// (Google says so): narada adds INBOX too, so trash then untrash ends in
// the inbox at Gmail (every device) and here, also after a sync.
func TestUntrashIsBackInTheInbox(t *testing.T) {
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	const th = "t-priya"
	if err := a.Trash(ctx, "work", th); err != nil {
		t.Fatal(err)
	}
	a.FlushMailChanges(ctx) // Gmail has the trash (not dropped as an undo pair)
	if gl := g.ThreadLabels(th); !slices.Contains(gl, "TRASH") {
		t.Fatalf("setup: not in the bin at Gmail: %v", gl)
	}
	if err := a.Untrash(ctx, "work", th); err != nil {
		t.Fatal(err)
	}
	a.FlushMailChanges(ctx)
	if gl := g.ThreadLabels(th); !slices.Contains(gl, "INBOX") || slices.Contains(gl, "TRASH") {
		t.Fatalf("at Gmail: %v", gl)
	}
	a.SyncAll(ctx)
	got, err := a.Store.Thread("work", th)
	if err != nil || !got.Has("INBOX") || got.Has("TRASH") {
		t.Fatalf("here after a sync: %v %v", got.Labels, err)
	}
}

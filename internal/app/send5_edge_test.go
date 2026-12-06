package app

import "testing"

// R5-1. Kick starts pokeDaemon in a goroutine, which calls pokes.Add(1);
// settle (Close, Settle) calls pokes.Wait() at the same time: a
// WaitGroup Add racing a Wait at zero (the race detector's report).
func TestEdge5KickRacesSettle(t *testing.T) {
	_, _ = edgeSetup(t)
	a := openEdgeApp(t)
	for i := 0; i < 300; i++ {
		a.Kick()
		a.settle()
	}
}

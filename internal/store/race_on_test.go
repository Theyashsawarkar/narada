//go:build race

package store

// raceSlowdown stretches tests' time limits under the race detector,
// which makes the pure-Go SQLite many times slower.
const raceSlowdown = 20

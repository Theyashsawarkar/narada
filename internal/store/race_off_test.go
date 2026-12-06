//go:build !race

package store

// raceSlowdown stretches tests' time limits under the race detector
// (1 without it).
const raceSlowdown = 1

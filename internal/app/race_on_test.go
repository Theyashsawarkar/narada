//go:build race

package app

// raceSlowdown stretches tests' short time windows under the race
// detector, which makes everything about ten times slower.
const raceSlowdown = 10

//go:build !race

package app

// raceSlowdown stretches tests' short time windows under the race
// detector (1 without it).
const raceSlowdown = 1

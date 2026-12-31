//go:build race

package testutil

// raceSlowdown widens latency budgets under the race detector, which makes code several times slower:
// that run looks for data races; the plain run holds the budgets.
const raceSlowdown = 10

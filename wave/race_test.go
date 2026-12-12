//go:build race

package wave

// raceEnabled skips the long physics runs under the race detector, which
// makes them about thirty times slower. TestWorkersAgree still runs, and
// it is the one that exercises the goroutines.
const raceEnabled = true

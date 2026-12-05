//go:build race

package contract

// raceDetectorOn is true when the tests run with -race, which makes everything
// five to ten times slower. Speed promises are only checked without it.
const raceDetectorOn = true

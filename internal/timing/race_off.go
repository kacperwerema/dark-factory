//go:build !race

package timing

// RaceDetector is true in a test binary built with -race (make race).
const RaceDetector = false

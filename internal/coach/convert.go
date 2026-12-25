package coach

import "math"

// toInt32 converts to the width of a Postgres integer column. Out-of-range
// values are clamped rather than wrapped to an unrelated number;
// validateProfileWrite rejects them before they get here.
func toInt32(n int) int32 {
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	if n < math.MinInt32 {
		return math.MinInt32
	}
	return int32(n)
}

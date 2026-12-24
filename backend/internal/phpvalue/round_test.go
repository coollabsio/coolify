package phpvalue

import "testing"

// The expected values are the output of round() in PHP 8.4.
func TestRoundDecidesTheMiddleAsPHPDoes(t *testing.T) {
	factor := 1.337
	for _, test := range []struct {
		value    float64
		decimals int
		want     float64
	}{
		{25 * factor, 2, 33.43},
		{75 * factor, 2, 100.27},
		{-25 * factor, 2, -33.43},
		{1.005, 2, 1.01},
		{2.5, 0, 3},
		{-0.04, 1, 0},
		{12.34, 1, 12.3},
		{1e16 + 2, 2, 1e16 + 2},
	} {
		if got := Round(test.value, test.decimals); got != test.want {
			t.Errorf("Round(%v, %d) = %v, want %v", test.value, test.decimals, got, test.want)
		}
	}
}

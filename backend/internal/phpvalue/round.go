package phpvalue

import "math"

// Round is round() of PHP 8.4 for the decimals 0 to 15: half away from zero. The value itself is
// compared with the middle, because value*100 can land on the other side of it: 33.425 gives 33.43.
func Round(value float64, decimals int) float64 {
	exponent := math.Pow10(decimals)
	scaled := math.Abs(value) * exponent
	if value == 0 || math.IsNaN(scaled) || scaled >= 1e16 {
		return value
	}
	whole := math.Floor(scaled)
	if math.Abs(value) >= (whole+.5)/exponent {
		whole++
	}
	return math.Copysign(whole/exponent, value)
}

package phpvalue

import (
	"math"
	"strconv"
	"strings"
)

// CompactNumber is compactNumber(): 26360 is 26.36K.
func CompactNumber(n int64) string {
	for _, unit := range []struct {
		size   int64
		suffix string
	}{{1_000_000_000, "B"}, {1_000_000, "M"}, {1000, "K"}} {
		if n >= unit.size {
			text := strconv.FormatFloat(math.Round(float64(n)/float64(unit.size)*100)/100, 'f', 2, 64)
			return strings.TrimRight(strings.TrimRight(text, "0"), ".") + unit.suffix
		}
	}
	return strconv.FormatInt(n, 10)
}

// FormatBytes is formatBytes() with two decimals.
func FormatBytes(bytes float64) string {
	if bytes = math.Trunc(bytes); bytes <= 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	exponent := min(int(math.Floor(math.Log(bytes)/math.Log(1024))), len(units)-1)
	return strconv.FormatFloat(math.Round(bytes/math.Pow(1024, float64(exponent))*100)/100, 'f', -1, 64) + " " + units[exponent]
}

// NumberFormat is number_format() with a comma for thousands.
func NumberFormat(value float64, decimals int) string {
	text := strconv.FormatFloat(math.Round(value*math.Pow10(decimals))/math.Pow10(decimals), 'f', decimals, 64)
	whole, fraction, found := strings.Cut(text, ".")
	sign := ""
	if rest, negative := strings.CutPrefix(whole, "-"); negative {
		sign, whole = "-", rest
	}
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if found {
		whole += "." + fraction
	}
	return sign + whole
}

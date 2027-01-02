package phpvalue

import "fmt"

// ScanInt reads the integer at the start of a text. It is 0 without one.
func ScanInt(text string) (n int64) {
	_, _ = fmt.Sscan(text, &n)
	return n
}

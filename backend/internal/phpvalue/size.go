package phpvalue

// JSONSize is at least the number of values in a JSON text. It needs no memory, so it can refuse a text before its decoding:
// a decoded value can need 30 times the memory of its text.
func JSONSize(raw []byte) int {
	size, quoted := 1, false
	for i := 0; i < len(raw); i++ {
		switch letter := raw[i]; {
		case quoted && letter == '\\':
			i++
		case letter == '"':
			quoted = !quoted
		case !quoted && (letter == ',' || letter == '[' || letter == '{'):
			size++
		}
	}
	return size
}

package websession

// Messages returns every message of an error bag in order. "" is the default bag. Errors has only the first one of each field.
func (s *Session) Messages(bag string) []FieldError {
	if bag == "" {
		bag = "default"
	}
	var out []FieldError
	for _, found := range s.Get("errors").Protected(bagClass, "bags").Items() {
		if found.Key.String() != bag {
			continue
		}
		for _, field := range found.Value.Protected(errorClass, "messages").Items() {
			for _, message := range field.Value.Items() {
				if text, ok := message.Value.Str(); ok {
					out = append(out, FieldError{field.Key.String(), text})
				}
			}
		}
	}
	return out
}

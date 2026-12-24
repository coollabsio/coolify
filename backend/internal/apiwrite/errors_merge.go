package apiwrite

// Merge is MessageBag::merge(): it adds the messages of another validator.
func (e *Errors) Merge(other *Errors) *Errors {
	for _, key := range other.fields.Keys() {
		for _, message := range other.fields.Get(key).([]string) {
			e.Add(key, message)
		}
	}
	return e
}

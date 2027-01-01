package apiwrite

// Fields are the attributes with an error, in the order of the rules.
func (e *Errors) Fields() []string { return e.fields.Keys() }

// FirstOf is the first message of an attribute.
func (e *Errors) FirstOf(attribute string) string {
	switch messages := e.fields.Get(attribute).(type) {
	case []any:
		return String(messages[0])
	case []string:
		return messages[0]
	}
	return ""
}

// Failed tells if an earlier rule refused the attribute. PHP skips an exists or unique rule then.
func (v *Validation) Failed(attribute string) bool { return v.errors.Has(attribute) }

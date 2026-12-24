package envvars

// IsReference is isSharedReference(): the value is one reference to a shared variable.
func IsReference(value *string) bool { return isShared(value) }

package apikeys

// LoadError is PrivateKey::validationError(strict: false): only a key that cannot be loaded has one. A server transfer
// uses it, because the key works already.
func LoadError(private string) string {
	switch message := ValidationError(private); message {
	case invalidKey:
		return message
	default:
		return ""
	}
}

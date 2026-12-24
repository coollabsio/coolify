package apiwrite

import (
	"crypto/subtle"
	"unicode/utf8"
)

// ManualWebhookSecret is App\Rules\ManualWebhookSecret. It accepts the stored
// secret, which can be older than the minimum length. current is nil for a new
// application.
func ManualWebhookSecret(current any) RuleFunc {
	return func(_ *Validation, _ string, value any) []string {
		if value == nil || value == "" {
			return nil
		}
		secret, ok := value.(string)
		if !ok {
			return []string{"The :attribute must be a string."}
		}
		if current != nil && subtle.ConstantTimeCompare([]byte(String(current)), []byte(secret)) == 1 {
			return nil
		}
		if utf8.RuneCountInString(secret) < 16 {
			return []string{"The :attribute must be at least 16 characters."}
		}
		return nil
	}
}

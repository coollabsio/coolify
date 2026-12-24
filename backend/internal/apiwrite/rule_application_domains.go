package apiwrite

import "app/internal/compose"

func init() {
	closureRules["applicationDomainRules"] = func(_ *Validation, _ string, value any) []string {
		if Blank(value) {
			return nil
		}
		text, ok := value.(string)
		if !ok {
			return []string{"The domains field must be a string."}
		}
		return compose.DomainErrors(text)
	}
}

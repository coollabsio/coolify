package storageprobe

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/models"
)

// EndpointRules are the rules of the endpoint in S3Storage::connectionRules(). saved is the current endpoint, which can
// keep a password from before this check.
func EndpointRules(u *apiwrite.Unit, settingsURL string, storage Storage, presence string, saved any) apiwrite.FieldRules {
	return EndpointRulesAs(u, settingsURL, storage, presence, saved, "endpoint")
}

// EndpointRulesAs is EndpointRules for a form that shows another name for the field.
func EndpointRulesAs(u *apiwrite.Unit, settingsURL string, storage Storage, presence string, saved any, attribute string) apiwrite.FieldRules {
	safe := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) (messages []string) {
		text, ok := value.(string)
		if !ok {
			return nil
		}
		// Members and read tokens see the endpoint, so it must not hold a login.
		trimmed := phpvalue.Trim(text)
		if hasLogin(trimmed) && trimmed != phpvalue.Trim(apiwrite.String(saved)) {
			messages = append(messages, "The "+attribute+" must not contain a username or password. Enter the credentials in their own fields.")
		}
		if HasControlCharacters(EndpointPath(trimmed)) {
			messages = append(messages, "The "+attribute+" path must not contain control characters.")
		}
		return messages
	})
	address := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		text, ok := value.(string)
		if !ok {
			return []string{"The " + attribute + " must be a valid URL."}
		}
		message := u.HTTP.Validate(u.Ctx, storage.Rule(), attribute, text, settingsURL)
		if strings.Contains(message, " points to a local or private address ") {
			// PHP puts the field itself, and not its name in the form, into this message.
			message = "The endpoint" + strings.TrimPrefix(message, "The "+attribute)
		}
		if message != "" {
			return []string{message}
		}
		return nil
	})
	return apiwrite.F("endpoint", presence, "string", "max:255", safe, address)
}

// hasLogin tells if parse_url() finds a user or a password.
func hasLogin(endpoint string) bool {
	parsed, ok := phpvalue.ParseURL(endpoint)
	if !ok || parsed.Host == "" {
		return false
	}
	_, rest, found := strings.Cut(endpoint, "//")
	if !found {
		return false
	}
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		rest = rest[:end]
	}
	return strings.Contains(rest, "@")
}

// LoginName is the format of a username. It has no quote, because rclone gets it in a config.
var LoginName = `regex:/^[^\x00-\x1f\x7f"]+$/`

// PrivateKeyRule is Rule::exists('private_keys', $column) for the keys of the team that are no Git deploy keys. PHP
// skips it for a value that failed an earlier rule.
func PrivateKeyRule(u *apiwrite.Unit, column sqltext.SQL, attribute string, team int64) apiwrite.RuleFunc {
	return func(v *apiwrite.Validation, field string, value any) []string {
		if v.Failed(field) {
			return nil
		}
		switch value.(type) {
		case string, int64:
		default:
			return nil
		}
		found, err := models.ExistsOwned[models.PrivateKey](u.Ctx, team, column+"::text=$2 AND NOT is_git_related", apiwrite.String(value))
		if err != nil || !found {
			return []string{"The selected " + attribute + " is invalid."}
		}
		return nil
	}
}

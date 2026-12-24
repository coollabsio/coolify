package storageprobe

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// EndpointRules are the rules of the endpoint in S3Storage::connectionRules(). saved is the current endpoint, which can
// keep a password from before this check.
func EndpointRules(u *apiwrite.Unit, settingsURL string, storage Storage, presence string, saved any) apiwrite.FieldRules {
	safe := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) (messages []string) {
		text, ok := value.(string)
		if !ok {
			return nil
		}
		// Members and read tokens see the endpoint, so it must not hold a login.
		trimmed := phpvalue.Trim(text)
		if hasLogin(trimmed) && trimmed != phpvalue.Trim(apiwrite.String(saved)) {
			messages = append(messages, "The endpoint must not contain a username or password. Enter the credentials in their own fields.")
		}
		if HasControlCharacters(EndpointPath(trimmed)) {
			messages = append(messages, "The endpoint path must not contain control characters.")
		}
		return messages
	})
	address := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		text, ok := value.(string)
		if !ok {
			return []string{"The endpoint must be a valid URL."}
		}
		if message := u.HTTP.Validate(u.Ctx, storage.Rule(), "endpoint", text, settingsURL); message != "" {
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
// skips it for a value that failed the rule for its type.
func PrivateKeyRule(u *apiwrite.Unit, column, attribute string, team any) apiwrite.RuleFunc {
	return func(_ *apiwrite.Validation, _ string, value any) []string {
		switch value.(type) {
		case string, int64:
		default:
			return nil
		}
		found, err := u.Exists("private_keys WHERE "+column+"::text=$1 AND team_id=$2 AND NOT is_git_related", apiwrite.String(value), team)
		if err != nil || !found {
			return []string{"The selected " + attribute + " is invalid."}
		}
		return nil
	}
}

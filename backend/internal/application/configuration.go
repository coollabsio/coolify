package application

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/config"
)

var sharedReference = regexp.MustCompile(`\{\{[\s\v]*[0-9A-Za-z_]+\.[^{}\s\v]+[\s\v]*\}\}`)

func normalized(value any) any {
	if value == "" {
		return nil
	}
	return sortedDeep(value)
}

// sortedDeep is Arr::sortRecursive().
func sortedDeep(value any) any {
	switch v := value.(type) {
	case []string:
		list := make([]any, len(v))
		for i, item := range v {
			list[i] = item
		}
		return sortedDeep(list)
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = sortedDeep(item)
		}
		slices.SortStableFunc(out, php.Compare)
		return out
	case *apiwrite.Map:
		if v.Len() == 0 {
			return []any{}
		}
		out := apiwrite.M()
		for _, key := range v.Keys() {
			out.Set(key, sortedDeep(v.Get(key)))
		}
		return out.Sort()
	}
	return value
}

func sensitiveHash(value any) (string, error) {
	text, err := apiwrite.Encode(value)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(config.Get().App.Key))
	mac.Write(text)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// MarkConfigurationApplied is isConfigurationChanged(true): it reads the
// application again and stores the hash of its configuration.
func MarkConfigurationApplied(u *apiwrite.Unit, app *apiwrite.Record) error {
	if err := u.Refresh(app); err != nil {
		return err
	}
	opened, err := Open(u, app)
	if err != nil {
		return err
	}
	hash, err := opened.ConfigurationHash()
	if err != nil {
		return err
	}
	if err := app.Set("config_hash", hash); err != nil {
		return err
	}
	return u.Save(app)
}

package integrationtokens

import (
	"strconv"

	"app/internal/apiwrite"
	"app/internal/idtoken"
	"app/internal/phpvalue"
)

func anyList(texts []string) []any {
	out := make([]any, len(texts))
	for i, text := range texts {
		out[i] = text
	}
	return out
}

// phpArray gives a list the keys that it has in PHP. Other values give an empty map.
func phpArray(value any) *apiwrite.Map { return idtoken.Array(value) }

func filledOnly(metadata *apiwrite.Map) *apiwrite.Map {
	out := apiwrite.M()
	for _, key := range metadata.Keys() {
		if value := metadata.Get(key); !apiwrite.Blank(value) {
			out.Set(key, value)
		}
	}
	return out
}

func orNull(metadata *apiwrite.Map) any {
	if metadata.Len() == 0 {
		return nil
	}
	return metadata
}

// looselyEqual is $a == $b for two arrays of provider settings.
func looselyEqual(a, b *apiwrite.Map) bool {
	if a.Len() != b.Len() {
		return false
	}
	for _, key := range a.Keys() {
		x, y := a.Get(key), b.Get(key)
		_, boolX := x.(bool)
		_, boolY := y.(bool)
		switch {
		case !b.Has(key):
			return false
		case boolX || boolY:
			if apiwrite.Bool(x) != apiwrite.Bool(y) {
				return false
			}
		case isArray(x) != isArray(y):
			return false
		case isArray(x):
			if !looselyEqual(phpArray(x), phpArray(y)) {
				return false
			}
		case phpvalue.Compare(apiwrite.String(x), apiwrite.String(y)) != 0:
			return false
		}
	}
	return true
}

func isArray(value any) bool {
	switch value.(type) {
	case *apiwrite.Map, []any:
		return true
	}
	return false
}

// auditURL is auditUrl(): the URL without user info, query and fragment.
func auditURL(value any) any {
	text, _ := value.(string)
	if text == "" {
		return nil
	}
	parts, ok := phpvalue.ParseURL(text)
	if !ok || parts.Scheme == "" || parts.Host == "" {
		return "[invalid-url]"
	}
	out := parts.Scheme + "://" + parts.Host
	if parts.HasPort {
		out += ":" + strconv.Itoa(parts.Port)
	}
	return out + parts.Path
}

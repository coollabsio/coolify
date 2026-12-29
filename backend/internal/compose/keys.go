package compose

import (
	"errors"
	"strings"

	"app/internal/compose/php"
)

// IsGeneratedMagic is EnvironmentVariable::isGeneratedMagicVariable().
func IsGeneratedMagic(key string) bool { return isGeneratedMagic(key) }

// IsEndpointVariable is ServiceEndpoints::isEndpointVariable().
func IsEndpointVariable(key string) bool { return isEndpointVariable(key) }

// StoredValueKeys is dockerComposeVariablesWithStoredValueBeforeExactEscaping().
func StoredValueKeys(source string) []string { return storedValueKeys(source) }

// ServiceNames are the names under "services". It is empty for a file that is not valid YAML.
func ServiceNames(source string) []string {
	document, err := ParseDocument(source)
	if err != nil {
		return nil
	}
	services, ok := get(document, "services").(*php.Array)
	if !ok {
		return nil
	}
	return services.StringKeys()
}

// ErrTooManyValues has the message of composeReferenceText().
var ErrTooManyValues = errors.New("The Docker Compose file has too many values after its YAML aliases are expanded.")

const referenceNodeLimit = 100_000

// ReferenceText is composeReferenceText(): the file, and then each text key and value of the decoded YAML.
func ReferenceText(source string) (string, error) {
	document, err := ParseDocument(source)
	if err != nil || php.Blank(source) {
		return source, nil
	}
	texts := []string{source}
	budget := referenceNodeLimit
	var walk func(node any) bool
	walk = func(node any) bool {
		if budget--; budget < 0 {
			return false
		}
		switch v := node.(type) {
		case string:
			texts = append(texts, v)
		case *php.Array:
			for _, key := range v.Keys() {
				if !walk(key) || !walk(v.Get(key)) {
					return false
				}
			}
		}
		return true
	}
	if !walk(document) {
		return "", ErrTooManyValues
	}
	return strings.Join(texts, "\n"), nil
}

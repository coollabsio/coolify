package apiwrite

import (
	_ "embed"
	"slices"
	"strings"
	"sync"
)

// patterns.json is App\Support\ValidationPatterns, made by Patterns.php.
//
//go:embed patterns.json
var patternsJSON []byte

var phpPatterns = sync.OnceValue(func() *Map {
	value, err := Decode(patternsJSON)
	if err != nil {
		panic(err)
	}
	return value.(*Map)
})

func phpPattern(name string) any {
	if !phpPatterns().Has(name) {
		panic("ValidationPatterns::" + name + " is not in patterns.json: add the call to Patterns.php")
	}
	return phpPatterns().Get(name)
}

// PatternOf is a constant of ValidationPatterns, for example "VOLUME_NAME_PATTERN".
func PatternOf(constant string) *Pattern { return Regex(phpPattern(constant).(string)) }

// RulesOf takes a call as PHP writes it, for F: "nameRules(required: false)".
func RulesOf(call string) []any {
	rules := slices.Clone(phpPattern(call).([]any))
	for i, item := range rules {
		if name, ok := strings.CutPrefix(item.(string), "closure:"); ok {
			if closureRules[name] == nil {
				panic("the closure in ValidationPatterns::" + name + " is not ported: add it to closureRules")
			}
			rules[i] = closureRules[name]
		}
	}
	return rules
}

// MessagesOf merges the messages of calls such as "combinedMessages()".
func MessagesOf(calls ...string) Messages {
	out := Messages{}
	for _, call := range calls {
		messages := phpPattern(call).(*Map)
		for _, key := range messages.Keys() {
			out[key] = messages.Get(key).(string)
		}
	}
	return out
}

// closureRules are the closures in the rules of ValidationPatterns. A port adds
// itself from init() in its own file.
var closureRules = map[string]RuleFunc{
	"exposedPortsRules": func(_ *Validation, _ string, value any) []string {
		for port := range strings.SplitSeq(String(value), ",") {
			if n := Int(port); n < 1 || n > 65535 {
				return []string{"Each exposed port must be between 1 and 65535."}
			}
		}
		return nil
	},
}

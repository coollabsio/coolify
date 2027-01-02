package apiwrite

import (
	"math/big"
	"net/mail"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// modifiers change how other rules run and have no check.
var modifiers = []string{"bail", "nullable", "sometimes"}

var numericRules = []string{"numeric", "integer"}

// implicitRules also run for an absent or empty attribute.
var implicitRules = []string{
	"accepted", "filled", "missing", "present", "required", "required_if", "required_unless", "required_with",
	"required_with_all", "required_without", "required_without_all",
}

type check func(v *Validation, attribute string, value any, r rule) bool

func matches(php string) check {
	p := Regex(php)
	return func(_ *Validation, _ string, value any, _ rule) bool {
		s, ok := value.(string)
		return ok && p.Match(s)
	}
}

// compareSize checks the size of a value: a number, the items of an array, or
// the characters of a string.
func compareSize(ok func(size *big.Rat, params []*big.Rat) bool) check {
	return func(v *Validation, attribute string, value any, r rule) bool {
		size := new(big.Rat)
		switch items := value.(type) {
		case []any:
			size.SetInt64(int64(len(items)))
		case *Map:
			size.SetInt64(int64(items.Len()))
		default:
			if isNumeric(value) && v.has(attribute, numericRules...) {
				text := strings.TrimSpace(String(value))
				if _, exponent, found := strings.Cut(strings.ToLower(text), "e"); found {
					if n, err := strconv.Atoi(exponent); err != nil || n > 1000 || n < -1000 {
						return false
					}
				}
				if _, valid := size.SetString(text); !valid {
					return false
				}
			} else {
				size.SetInt64(int64(utf8.RuneCountInString(String(value))))
			}
		}
		params := make([]*big.Rat, len(r.params))
		for i, param := range r.params {
			params[i], _ = new(big.Rat).SetString(strings.TrimSpace(param))
			if params[i] == nil {
				panic("invalid size in rule " + r.name)
			}
		}
		return ok(size, params)
	}
}

func digits(ok func(n int, params []string) bool) check {
	return func(_ *Validation, _ string, value any, r rule) bool {
		_, isText := value.(string)
		s := String(value)
		return (isText || isNumeric(value)) && !strings.ContainsFunc(s, func(c rune) bool { return c < '0' || c > '9' }) && ok(len(s), r.params)
	}
}

// dependent reports whether the other field has one of the listed values.
func (v *Validation) dependent(params []string) bool {
	other := v.Value(params[0])
	for _, want := range params[1:] {
		if other != nil && v.has(params[0], "boolean") && (want == "true" || want == "false") && !identical(other, want) {
			if Bool(other) == (want == "true") {
				return true
			}
			continue
		}
		switch o := other.(type) {
		case nil:
			if strings.ToLower(want) == "null" {
				return true
			}
		case bool:
			if want == strconv.FormatBool(o) {
				return true
			}
		case string:
			if looseEqual(o, want) {
				return true
			}
		case int64, float64:
			if looseEqual(other, want) {
				return true
			}
		}
	}
	return false
}

// LooseEqual is == between column values.
func LooseEqual(a, b any) bool { return looseEqual(a, b) }

// looseEqual is == between scalars.
func looseEqual(a, b any) bool {
	if isNumeric(a) && isNumeric(b) {
		return Float(a) == Float(b)
	}
	_, boolA := a.(bool)
	_, boolB := b.(bool)
	if boolA || boolB || a == nil || b == nil {
		return Bool(a) == Bool(b)
	}
	return String(a) == String(b)
}

func anyMissing(v *Validation, names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return !Filled(v.Value(name)) })
}

func allMissing(v *Validation, names []string) bool {
	return !slices.ContainsFunc(names, func(name string) bool { return Filled(v.Value(name)) })
}

func ipCheck(valid func(netip.Addr) bool) check {
	return func(_ *Validation, _ string, value any, _ rule) bool { return validIP(String(value), valid) }
}

// validIP is filter_var(FILTER_VALIDATE_IP), which refuses zones.
func validIP(s string, valid func(netip.Addr) bool) bool {
	addr, err := netip.ParseAddr(s)
	return err == nil && addr.Zone() == "" && valid(addr)
}

func anyIP(netip.Addr) bool { return true }

var checks map[string]check

func init() {
	checks = map[string]check{
		"accepted": func(_ *Validation, _ string, value any, _ rule) bool {
			switch v := value.(type) {
			case string:
				return slices.Contains([]string{"yes", "on", "1", "true"}, v)
			case int64:
				return v == 1
			}
			return value == true
		},
		"alpha":      matches(`/\A[\pL\pM]+\z/u`),
		"alpha_dash": scalar(`/\A[\pL\pM\pN_-]+\z/u`),
		"alpha_num":  scalar(`/\A[\pL\pM\pN]+\z/u`),
		"array": func(_ *Validation, _ string, value any, r rule) bool {
			switch value.(type) {
			case []any, *Map:
			default:
				return false
			}
			return len(r.params) == 0 || !slices.ContainsFunc(keysOf(value), func(key string) bool { return !slices.Contains(r.params, key) })
		},
		"between": compareSize(func(n *big.Rat, p []*big.Rat) bool { return n.Cmp(p[0]) >= 0 && n.Cmp(p[1]) <= 0 }),
		"max":     compareSize(func(n *big.Rat, p []*big.Rat) bool { return n.Cmp(p[0]) <= 0 }),
		"min":     compareSize(func(n *big.Rat, p []*big.Rat) bool { return n.Cmp(p[0]) >= 0 }),
		"size":    compareSize(func(n *big.Rat, p []*big.Rat) bool { return n.Cmp(p[0]) == 0 }),
		"boolean": func(_ *Validation, _ string, value any, r rule) bool {
			if _, ok := value.(bool); ok {
				return true
			}
			strict := len(r.params) > 0 && r.params[0] == "strict"
			return !strict && (value == int64(0) || value == int64(1) || value == "0" || value == "1")
		},
		"confirmed": func(v *Validation, attribute string, value any, r rule) bool {
			return identical(value, v.Value(append(r.params, attribute+"_confirmation")[0]))
		},
		"same": func(v *Validation, _ string, value any, r rule) bool { return identical(value, v.Value(r.params[0])) },
		"different": func(v *Validation, _ string, value any, r rule) bool {
			other, present := v.lookup(r.params[0])
			return !present || !identical(value, other)
		},
		"digits": digits(func(n int, p []string) bool { return strconv.Itoa(n) == p[0] }),
		"digits_between": digits(func(n int, p []string) bool {
			low, _ := strconv.Atoi(p[0])
			high, _ := strconv.Atoi(p[1])
			return n >= low && n <= high
		}),
		"max_digits": digits(func(n int, p []string) bool { limit, _ := strconv.Atoi(p[0]); return n <= limit }),
		"min_digits": digits(func(n int, p []string) bool { limit, _ := strconv.Atoi(p[0]); return n >= limit }),
		"distinct": func(v *Validation, attribute string, value any, r rule) bool {
			for name, pattern := range v.wildcard {
				if name != attribute && pattern == v.wildcard[attribute] && v.has(name, "distinct") {
					other := v.Value(name)
					switch {
					case slices.Contains(r.params, "ignore_case"):
						if strings.EqualFold(String(other), String(value)) {
							return false
						}
					case slices.Contains(r.params, "strict") && identical(other, value), !slices.Contains(r.params, "strict") && looseEqual(other, value):
						return false
					}
				}
			}
			return true
		},
		"email": func(_ *Validation, _ string, value any, _ rule) bool {
			s, ok := value.(string)
			return ok && validEmail(s)
		},
		"exclude":        func(*Validation, string, any, rule) bool { return true },
		"exclude_if":     func(v *Validation, _ string, _ any, r rule) bool { return v.dependent(r.params) },
		"exclude_unless": func(v *Validation, _ string, _ any, r rule) bool { return !v.dependent(r.params) },
		"filled": func(v *Validation, attribute string, value any, _ rule) bool {
			_, present := v.lookup(attribute)
			return !present || Filled(value)
		},
		"in": func(v *Validation, attribute string, value any, r rule) bool {
			return contained(v, attribute, value, r.params)
		},
		"not_in": func(v *Validation, attribute string, value any, r rule) bool {
			for _, key := range keysOf(value) {
				if slices.Contains(r.params, String(v.Value(attribute+"."+key))) {
					return false
				}
			}
			return !contained(v, attribute, value, r.params)
		},
		"integer": func(_ *Validation, _ string, value any, r rule) bool {
			if len(r.params) > 0 && r.params[0] == "strict" {
				_, ok := value.(int64)
				return ok
			}
			_, ok := FilterInt(value)
			return ok
		},
		"numeric": func(_ *Validation, _ string, value any, _ rule) bool { return isNumeric(value) },
		"ip":      ipCheck(anyIP),
		"ipv4":    ipCheck(netip.Addr.Is4),
		"ipv6":    ipCheck(netip.Addr.Is6),
		"json": func(_ *Validation, _ string, value any, _ rule) bool {
			switch value.(type) {
			case nil, []any, *Map:
				return false
			}
			_, err := Decode([]byte(String(value)))
			return err == nil
		},
		"list": func(_ *Validation, _ string, value any, _ rule) bool { return isPHPList(value) },
		"lowercase": func(_ *Validation, _ string, value any, _ rule) bool {
			s, ok := value.(string)
			return ok && strings.ToLower(s) == s
		},
		"uppercase": func(_ *Validation, _ string, value any, _ rule) bool {
			s, ok := value.(string)
			return ok && strings.ToUpper(s) == s
		},
		"missing": func(v *Validation, attribute string, _ any, _ rule) bool {
			_, present := v.lookup(attribute)
			return !present
		},
		"present": func(v *Validation, attribute string, _ any, _ rule) bool {
			_, present := v.lookup(attribute)
			return present
		},
		"prohibited":    func(_ *Validation, _ string, value any, _ rule) bool { return !Filled(value) },
		"prohibited_if": func(v *Validation, _ string, value any, r rule) bool { return !v.dependent(r.params) || !Filled(value) },
		"prohibited_unless": func(v *Validation, _ string, value any, r rule) bool {
			return v.dependent(r.params) || !Filled(value)
		},
		"prohibits": func(v *Validation, _ string, value any, r rule) bool {
			return !Filled(value) || allMissing(v, r.params)
		},
		"regex": func(_ *Validation, _ string, value any, r rule) bool {
			return textual(value) && r.regex.Match(String(value))
		},
		"not_regex": func(_ *Validation, _ string, value any, r rule) bool {
			return textual(value) && !r.regex.Match(String(value))
		},
		"required": func(_ *Validation, _ string, value any, _ rule) bool { return Filled(value) },
		"required_if": func(v *Validation, _ string, value any, r rule) bool {
			_, present := v.lookup(r.params[0])
			return !present || !v.dependent(r.params) || Filled(value)
		},
		"required_unless":   func(v *Validation, _ string, value any, r rule) bool { return v.dependent(r.params) || Filled(value) },
		"required_with":     func(v *Validation, _ string, value any, r rule) bool { return allMissing(v, r.params) || Filled(value) },
		"required_with_all": func(v *Validation, _ string, value any, r rule) bool { return anyMissing(v, r.params) || Filled(value) },
		"required_without": func(v *Validation, _ string, value any, r rule) bool {
			return !anyMissing(v, r.params) || Filled(value)
		},
		"required_without_all": func(v *Validation, _ string, value any, r rule) bool {
			return !allMissing(v, r.params) || Filled(value)
		},
		"starts_with": func(_ *Validation, _ string, value any, r rule) bool {
			return textual(value) && slices.ContainsFunc(r.params, func(p string) bool { return p != "" && strings.HasPrefix(String(value), p) })
		},
		"ends_with": func(_ *Validation, _ string, value any, r rule) bool {
			return textual(value) && slices.ContainsFunc(r.params, func(p string) bool { return p != "" && strings.HasSuffix(String(value), p) })
		},
		"string": func(_ *Validation, _ string, value any, _ rule) bool { _, ok := value.(string); return ok },
		"timezone": func(_ *Validation, _ string, value any, _ rule) bool {
			s, ok := value.(string)
			return ok && slices.Contains(strings.Fields(timezoneText), s)
		},
		"url": func(_ *Validation, _ string, value any, r rule) bool {
			s, ok := value.(string)
			return ok && IsURL(s, r.params...)
		},
		"uuid": func(_ *Validation, _ string, value any, _ rule) bool {
			s, ok := value.(string)
			return ok && uuidPattern.Match(s)
		},
	}
}

func textual(value any) bool { _, ok := value.(string); return ok || isNumeric(value) }

func scalar(php string) check {
	p := Regex(php)
	return func(_ *Validation, _ string, value any, _ rule) bool { return textual(value) && p.Match(String(value)) }
}

func isPHPList(value any) bool {
	switch v := value.(type) {
	case []any:
		return true
	case *Map:
		return isList(v)
	}
	return false
}

func contained(v *Validation, attribute string, value any, params []string) bool {
	keys := keysOf(value)
	switch value.(type) {
	case []any, *Map:
		if !v.has(attribute, "array") {
			return false
		}
		return !slices.ContainsFunc(keys, func(key string) bool {
			item := v.Value(attribute + "." + key)
			switch item.(type) {
			case []any, *Map:
				return true
			}
			return !slices.Contains(params, String(item))
		})
	}
	return slices.Contains(params, String(value))
}

var (
	emailLocal  = Regex(`/\A(?:[\pL\pM\pN!#$%&'*+\/=?^_\x60{|}~-]+(?:\.[\pL\pM\pN!#$%&'*+\/=?^_\x60{|}~-]+)*|"(?:[^"\\\r\n]|\\.)*")\z/u`)
	emailDomain = Regex(`/\A[\pL\pM\pN](?:[\pL\pM\pN-]{0,61}[\pL\pM\pN])?(?:\.[\pL\pM\pN](?:[\pL\pM\pN-]{0,61}[\pL\pM\pN])?)*\z/u`)
)

// validEmail is the RFCValidation of egulias/email-validator for addresses
// without comments and folding whitespace. A domain without a dot is valid.
func validEmail(s string) bool {
	at := strings.LastIndexByte(s, '@')
	if at < 1 || len(s) > 254 || strings.ContainsAny(s, "\r\n") {
		return false
	}
	domain := s[at+1:]
	if strings.HasPrefix(domain, "[") {
		_, err := mail.ParseAddress(s)
		return err == nil
	}
	return emailLocal.Match(s[:at]) && len(domain) <= 253 && emailDomain.Match(domain)
}

var defaultMessages = map[string]string{
	"accepted":             "The :attribute field must be accepted.",
	"alpha":                "The :attribute field must only contain letters.",
	"alpha_dash":           "The :attribute field must only contain letters, numbers, dashes, and underscores.",
	"alpha_num":            "The :attribute field must only contain letters and numbers.",
	"array":                "The :attribute field must be an array.",
	"between.array":        "The :attribute field must have between :min and :max items.",
	"between.numeric":      "The :attribute field must be between :min and :max.",
	"between.string":       "The :attribute field must be between :min and :max characters.",
	"boolean":              "The :attribute field must be true or false.",
	"confirmed":            "The :attribute field confirmation does not match.",
	"different":            "The :attribute field and :other must be different.",
	"digits":               "The :attribute field must be :digits digits.",
	"digits_between":       "The :attribute field must be between :min and :max digits.",
	"distinct":             "The :attribute field has a duplicate value.",
	"email":                "The :attribute field must be a valid email address.",
	"ends_with":            "The :attribute field must end with one of the following: :values.",
	"filled":               "The :attribute field must have a value.",
	"in":                   "The selected :attribute is invalid.",
	"integer":              "The :attribute field must be an integer.",
	"ip":                   "The :attribute field must be a valid IP address.",
	"ipv4":                 "The :attribute field must be a valid IPv4 address.",
	"ipv6":                 "The :attribute field must be a valid IPv6 address.",
	"json":                 "The :attribute field must be a valid JSON string.",
	"list":                 "The :attribute field must be a list.",
	"lowercase":            "The :attribute field must be lowercase.",
	"max.array":            "The :attribute field must not have more than :max items.",
	"max.numeric":          "The :attribute field must not be greater than :max.",
	"max.string":           "The :attribute field must not be greater than :max characters.",
	"max_digits":           "The :attribute field must not have more than :max digits.",
	"min.array":            "The :attribute field must have at least :min items.",
	"min.numeric":          "The :attribute field must be at least :min.",
	"min.string":           "The :attribute field must be at least :min characters.",
	"min_digits":           "The :attribute field must have at least :min digits.",
	"missing":              "The :attribute field must be missing.",
	"not_in":               "The selected :attribute is invalid.",
	"not_regex":            "The :attribute field format is invalid.",
	"numeric":              "The :attribute field must be a number.",
	"present":              "The :attribute field must be present.",
	"prohibited":           "The :attribute field is prohibited.",
	"prohibited_if":        "The :attribute field is prohibited when :other is :value.",
	"prohibited_unless":    "The :attribute field is prohibited unless :other is in :values.",
	"prohibits":            "The :attribute field prohibits :other from being present.",
	"regex":                "The :attribute field format is invalid.",
	"required":             "The :attribute field is required.",
	"required_if":          "The :attribute field is required when :other is :value.",
	"required_unless":      "The :attribute field is required unless :other is in :values.",
	"required_with":        "The :attribute field is required when :values is present.",
	"required_with_all":    "The :attribute field is required when :values are present.",
	"required_without":     "The :attribute field is required when :values is not present.",
	"required_without_all": "The :attribute field is required when none of :values are present.",
	"same":                 "The :attribute field must match :other.",
	"size.array":           "The :attribute field must contain :size items.",
	"size.numeric":         "The :attribute field must be :size.",
	"size.string":          "The :attribute field must be :size characters.",
	"starts_with":          "The :attribute field must start with one of the following: :values.",
	"string":               "The :attribute field must be a string.",
	"timezone":             "The :attribute field must be a valid timezone.",
	"uppercase":            "The :attribute field must be uppercase.",
	"url":                  "The :attribute field must be a valid URL.",
	"uuid":                 "The :attribute field must be a valid UUID.",
}

// ResourceLimitRules mirrors SaveResourceLimits::apiRules for partial API writes.
func ResourceLimitRules() []FieldRules {
	const memory = `regex:/^\d+(\.\d+)?([kKmMgG]?[bB]?)$/`
	return []FieldRules{
		F("limits_memory", "string", memory),
		F("limits_memory_swap", "string", `regex:/^(-1|\d+(\.\d+)?([kKmMgG]?[bB]?))$/`),
		F("limits_memory_swappiness", "integer|min:0|max:100"),
		F("limits_memory_reservation", "string", memory),
		F("limits_cpus", "string", `regex:/^\d*\.?\d+$/`),
		F("limits_cpuset", "nullable|string", `regex:/^\d+([,-]\d+)*$/`),
		F("limits_cpu_shares", "integer|min:0"),
	}
}

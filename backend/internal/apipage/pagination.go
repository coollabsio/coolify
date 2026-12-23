package apipage

import (
	"math"
	"net/url"
	"strconv"
	"strings"
)

type Validation struct {
	Message string              `json:"message"`
	Errors  map[string][]string `json:"errors"`
}

// Pagination matches apiPaginationRules and apiPaginate. A zero limit leaves the list
// unpaginated. The page bound keeps the largest possible offset in int64.
func Pagination(raw string) (int64, int64, *Validation) {
	return WithDefault(raw, 0)
}

// WithDefault always paginates when a default limit in [1,100] is given.
func WithDefault(raw string, defaultLimit int64) (int64, int64, *Validation) {
	if defaultLimit < 0 || defaultLimit > 100 {
		panic("invalid API pagination default")
	}
	return parsePage(raw, defaultLimit, false)
}

// DeploymentHistory uses the older skip and take parameters only when
// both page and per_page are absent or empty.
func DeploymentHistory(raw string) (int64, int64, *Validation) {
	return parsePage(raw, 10, true)
}

func parsePage(raw string, defaultLimit int64, history bool) (int64, int64, *Validation) {
	values := map[string]string{}
	normalize := strings.NewReplacer(".", "_", " ", "_")
	for pair := range strings.SplitSeq(raw, "&") {
		k, v, _ := strings.Cut(pair, "=")
		key, _ := url.QueryUnescape(k)
		key, _, array := strings.Cut(key, "[")
		key = normalize.Replace(strings.TrimLeft(key, " "))
		if key != "page" && key != "per_page" && !(history && (key == "skip" || key == "take")) {
			continue
		}
		value, err := url.QueryUnescape(v)
		if array || err != nil {
			value = "invalid"
		}
		values[key] = strings.TrimSpace(value)
	}
	if !history && values["page"] == "" && values["per_page"] == "" {
		return defaultLimit, 0, nil
	}
	if defaultLimit == 0 {
		defaultLimit = 50
	}
	failure := Validation{Errors: map[string][]string{}}
	count := 0
	parse := func(key string, fallback, min, max int64) int64 {
		text := values[key]
		if text == "" {
			return fallback
		}
		add := func(rule string) {
			message := "The " + strings.ReplaceAll(key, "_", " ") + " field " + rule + "."
			if count == 0 {
				failure.Message = message
			}
			failure.Errors[key] = append(failure.Errors[key], message)
			count++
		}
		n, err := strconv.ParseInt(text, 10, 64)
		low, high := n < min, n > max
		unsigned := strings.TrimLeft(text, "+-")
		if err != nil || (len(unsigned) > 1 && unsigned[0] == '0') {
			add("must be an integer")
			// Laravel still applies numeric min/max to a non-integer decimal.
			x, err := strconv.ParseFloat(text, 64)
			if err != nil && !math.IsInf(x, 0) {
				return 0
			}
			low, high = x < float64(min), max != math.MaxInt64 && x > float64(max)
		}
		if low {
			add("must be at least " + strconv.FormatInt(min, 10))
		}
		if high {
			add("must not be greater than " + strconv.FormatInt(max, 10))
		}
		return n
	}
	var limit, offset int64
	if history && values["page"] == "" && values["per_page"] == "" {
		offset = parse("skip", 0, 0, math.MaxInt64)
		limit = parse("take", defaultLimit, 1, math.MaxInt64)
	} else {
		page := parse("page", 1, 1, math.MaxInt64/100+1)
		limit = parse("per_page", defaultLimit, 1, 100)
		if count == 0 {
			offset = (page - 1) * limit
		}
	}
	if count > 0 {
		if count == 2 {
			failure.Message += " (and 1 more error)"
		}
		if count > 2 {
			failure.Message += " (and " + strconv.Itoa(count-1) + " more errors)"
		}
		return 0, 0, &failure
	}
	return limit, offset, nil
}

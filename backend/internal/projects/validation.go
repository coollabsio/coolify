package projects

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Match ValidationPatterns::nameRules(false) and descriptionRules(). Go's
// regexp \s covers only ASCII, so include Unicode separators and NEL.
var (
	projectName        = regexp.MustCompile(`^[\pL\pM\pN\pZ\s\v\x{85}_.@/&()#,:+-]+$`)
	projectDescription = regexp.MustCompile(`^[\pL\pM\pN\pZ\s\v\x{85}_.,!?()'"+=*/@&-]+$`)
)

// TrimStrings uses Str::trim, which also removes invisible characters.
func trimProjectValue(value string) string {
	const invisible = "\x00\u00ad\u034f\u061c\u115f\u1160\u17b4\u17b5\u180e\u200b\u200c\u200d\u200e\u200f" +
		"\u2060\u2061\u2062\u2063\u2064\u2065\u206a\u206b\u206c\u206d\u206e\u206f\u2800\u3164\ufeff\uffa0" +
		"\U0001d159\U0001d173\U0001d174\U0001d175\U0001d176\U0001d177\U0001d178\U0001d179\U0001d17a\U000e0020"
	return strings.TrimFunc(value, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(invisible, r) })
}

// Omitted fields must stay absent. HasSafeStringAttribute converts a null
// name to an empty string and preserves a null description.
func validatePatch(w http.ResponseWriter, r *http.Request) (map[string]*string, bool) {
	return validateFields(w, r, false, true)
}

func validateFields(w http.ResponseWriter, r *http.Request, requireName, allowDescription bool) (map[string]*string, bool) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	invalid := func(reason string) (map[string]*string, bool) {
		w.WriteHeader(http.StatusBadRequest)
		json.MarshalWrite(w, map[string]string{"message": "Invalid request.", "error": reason})
		return nil, false
	}
	contentType := r.Header.Get("Content-Type")
	if !strings.Contains(contentType, "/json") && !strings.Contains(contentType, "+json") {
		return invalid("Content-Type must be application/json.")
	}
	var body any
	if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 1<<20), &body, jsontext.AllowDuplicateNames(true)); err != nil {
		return invalid("Invalid JSON.")
	}
	input, ok := body.(map[string]any)
	if !ok {
		// validateIncomingRequest rejects falsy JSON. PHP casts any other
		// scalar or list to an array of numerically indexed extra fields.
		n := 1
		switch v := body.(type) {
		case []any:
			n = len(v)
		case nil:
			n = 0
		default:
			if v == false || v == float64(0) || v == "" || v == "0" {
				n = 0
			}
		}
		if n == 0 {
			return invalid("Invalid JSON.")
		}
		errs := make([][]string, n)
		for i := range errs {
			errs[i] = []string{"This field is not allowed."}
		}
		if requireName {
			issues := map[string][]string{"name": {"The name field is required."}}
			for i, messages := range errs {
				issues[strconv.Itoa(i)] = messages
			}
			patchErrors(w, issues)
		} else {
			patchErrors(w, errs)
		}
		return nil, false
	}
	if len(input) == 0 {
		return invalid("Empty JSON.")
	}
	query, ok := patchQuery(r.URL.RawQuery)
	if !ok {
		return invalid("Invalid request.")
	}
	// Laravel's Request::all() gives JSON fields precedence over query fields.
	for field, value := range query {
		if _, exists := input[field]; !exists {
			input[field] = value
		}
	}
	fields := make(map[string]*string)
	errs := make(map[string][]string)
	for key, value := range input {
		if key != "name" && (!allowDescription || key != "description") {
			errs[key] = []string{"This field is not allowed."}
			continue
		}
		text, isString := value.(string)
		text = trimProjectValue(text)
		if value == nil || (isString && text == "") {
			if key == "name" {
				fields[key] = &text
			} else {
				fields[key] = nil
			}
			continue
		}
		// Laravel runs all rules, including length and regex on non-strings.
		length := utf8.RuneCountInString(text)
		if !isString {
			errs[key] = append(errs[key], "The "+key+" field must be a string.")
			switch v := value.(type) {
			case float64:
				text = strconv.FormatFloat(v, 'f', -1, 64)
				length = len(text)
			case []any:
				length = len(v)
			case []string:
				length = len(v)
			case map[string]any:
				length = len(v)
			}
		}
		if key == "name" && length < 3 {
			errs[key] = append(errs[key], "The name must be at least 3 characters.")
		}
		if length > 255 {
			errs[key] = append(errs[key], "The "+key+" may not be greater than 255 characters.")
		}
		if key == "name" && !projectName.MatchString(text) {
			errs[key] = append(errs[key], "The name may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . / @ & ( ) # , : +")
		}
		if key == "description" && !projectDescription.MatchString(text) {
			errs[key] = append(errs[key], `The description may only contain letters (including Unicode), numbers, spaces, and common punctuation: - _ . , ! ? ( ) ' " + = * / @ &`)
		}
		fields[key] = &text
	}
	if requireName {
		if name := fields["name"]; name == nil || (*name == "" && len(errs["name"]) == 0) {
			errs["name"] = []string{"The name field is required."}
		}
	}
	if len(errs) > 0 {
		patchErrors(w, errs)
		return nil, false
	}
	return fields, true
}

func patchErrors(w http.ResponseWriter, errs any) {
	w.WriteHeader(http.StatusUnprocessableEntity)
	json.MarshalWrite(w, map[string]any{"message": "Validation failed.", "errors": errs})
}

// Parse in order as PHP does. URL.Query drops parameters containing semicolons
// and loses the order of assignments like name[]=old&name=Latest.
func patchQuery(raw string) (map[string]any, bool) {
	params := make(map[string]any)
	for pair := range strings.SplitSeq(raw, "&") {
		key, value, _ := strings.Cut(pair, "=")
		key, keyErr := url.QueryUnescape(key)
		value, valueErr := url.QueryUnescape(value)
		if keyErr != nil || valueErr != nil || !utf8.ValidString(key) || !utf8.ValidString(value) {
			return nil, false
		}
		field, _, array := strings.Cut(strings.TrimLeft(key, " "), "[")
		if field == "" {
			continue
		}
		field = strings.ReplaceAll(strings.ReplaceAll(field, ".", "_"), " ", "_")
		if array {
			entries, _ := params[field].([]string)
			params[field] = append(entries, value)
		} else {
			params[field] = value
		}
	}
	return params, true
}

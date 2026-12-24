package apivulnerabilities

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// get is $data[$key] ?? null.
func get(data any, key string) any {
	switch data := data.(type) {
	case *phpvalue.Map:
		return data.Get(key)
	case []any:
		if i, err := strconv.Atoi(key); err == nil && i >= 0 && i < len(data) {
			return data[i]
		}
	}
	return nil
}

func getPath(data any, keys ...string) any {
	for _, key := range keys {
		data = get(data, key)
	}
	return data
}

// items are the values of the (array) cast.
func items(data any) []any {
	switch data := data.(type) {
	case nil:
		return nil
	case []any:
		return data
	case *phpvalue.Map:
		values := make([]any, 0, data.Len())
		for _, key := range data.Keys() {
			values = append(values, data.Get(key))
		}
		return values
	}
	return []any{data}
}

func isArray(data any) bool {
	switch data.(type) {
	case *phpvalue.Map, []any:
		return true
	}
	return false
}

// nullable is isset($value) ? (string) $value : null.
func nullable(value any) *string {
	if value == nil {
		return nil
	}
	return new(apiwrite.String(value))
}

var numeric = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?[ \t\n\r\v\f]*$`)

func isNumeric(value any) bool {
	switch value := value.(type) {
	case int64, float64:
		return true
	case string:
		return numeric.MatchString(value)
	}
	return false
}

func deref(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

type finding struct {
	id, severity, pkg, version, kind string
	fixState, title, displayID       string
	namespace, summary               string
	aliases                          []string
	fixedIn                          *string
	kev                              bool
	epss, risk, cvss                 *float64
}

var cveID = regexp.MustCompile(`(?i)^CVE-[0-9]{4}-[0-9]{4,}\n?$`)

func readFindings(raw []byte) ([]finding, error) {
	if raw == nil {
		return nil, nil
	}
	data, err := apiwrite.Decode(raw)
	if err != nil {
		return nil, err
	}
	var found []finding
	for _, row := range items(data) {
		found = append(found, readFinding(row))
	}
	return found, nil
}

func readFinding(row any) finding {
	text := func(key string) string { return apiwrite.String(get(row, key)) }
	number := func(key string) *float64 {
		if value := get(row, key); value != nil {
			return new(apiwrite.Float(value))
		}
		return nil
	}
	f := finding{
		id: text("id"), severity: text("severity"), pkg: text("package"), version: text("version"), kind: text("type"),
		fixState: text("fixState"), displayID: text("displayId"), namespace: text("namespace"), summary: text("summary"),
		fixedIn: nullable(get(row, "fixedIn")), kev: apiwrite.Bool(get(row, "kev")), epss: number("epss"), risk: number("risk"),
	}
	if get(row, "severity") == nil {
		f.severity = "unknown"
	}
	if isNumeric(get(row, "cvssScore")) {
		f.cvss = number("cvssScore")
	}
	for _, alias := range items(get(row, "aliases")) {
		f.aliases = append(f.aliases, apiwrite.String(alias))
	}
	f.title = storedTitle(text("title"), f)
	if f.displayID == "" {
		f.displayID = f.id
		for _, id := range f.names() {
			if cveID.MatchString(id) {
				f.displayID = id
				break
			}
		}
	}
	return f
}

func (f finding) names() []string { return append([]string{f.id}, f.aliases...) }

// ids are the lower-case names, without empty ones.
func (f finding) ids() []string {
	var ids []string
	for _, id := range f.names() {
		if id != "" {
			ids = append(ids, strings.ToLower(id))
		}
	}
	return ids
}

func (f finding) hasFix() bool { return f.fixState == "fixed" && phpvalue.Filled(deref(f.fixedIn)) }

func (f finding) isOSPackage() bool {
	return slices.Contains([]string{"apk", "deb", "rpm"}, apiwrite.Lower(f.kind))
}

func (f finding) isSerious() bool {
	severity := apiwrite.Lower(f.severity)
	return severity == "critical" || severity == "high"
}

const likelyEPSS, likelyScore = 0.10, 7.0

// signal is SecurityRules::exploitSignal().
func (f finding) signal() string {
	severe := f.isSerious()
	if f.cvss != nil {
		severe = *f.cvss >= likelyScore
	}
	switch {
	case f.kev:
		return "exploited"
	case severe && f.epss != nil && *f.epss >= likelyEPSS:
		return "likely"
	}
	return ""
}

// isCPEMatch reports an operating system package that only the generic NVD data matches.
func (f finding) isCPEMatch() bool {
	return strings.HasPrefix(apiwrite.Lower(f.namespace), "nvd:cpe") && f.isOSPackage()
}

type ignore struct {
	id, pkg, reason string
	teamWide        bool
	expires, made   *time.Time
}

const signalIgnoreDays = 90

// relevance is RelevanceRules: the ignores and the medium setting of one resource.
type relevance struct {
	ignores     []ignore
	countMedium bool
	now         time.Time
}

func (r relevance) ignored(f finding) *ignore {
	signal := f.signal() != "" && !f.isCPEMatch()
	applies := func(i ignore) bool {
		return !signal || i.made == nil || !i.made.Before(r.now.UTC().AddDate(0, 0, -signalIgnoreDays))
	}
	for _, name := range f.names() {
		name = strings.ToLower(phpvalue.Trim(name))
		for i, rule := range r.ignores {
			if rule.id != "" && rule.id == name && (rule.pkg == "" || rule.pkg == f.pkg) && applies(rule) {
				return &r.ignores[i]
			}
		}
	}
	for i, rule := range r.ignores {
		if rule.id == "" && rule.pkg != "" && rule.pkg == f.pkg && applies(rule) {
			return &r.ignores[i]
		}
	}
	return nil
}

func (r relevance) relevant(f finding) bool {
	medium := apiwrite.Lower(f.severity) == "medium" && (r.countMedium || f.epss != nil && *f.epss >= likelyEPSS)
	return !f.isCPEMatch() && (f.signal() != "" || f.isSerious() || medium) && r.ignored(f) == nil
}

// With the u flag, \s of PCRE also matches the Unicode spaces.
const (
	space    = `[\s\v\x{85}\p{Z}]`
	notSpace = `[^\s\v\x{85}\p{Z}]`
)

var (
	changelog      = regexp.MustCompile(`^(?:\[[^\]]*\]` + space + `*[-:]|-)` + space + `+`)
	changelogs     = regexp.MustCompile(`^(?:(?:\[[^\]]*\]` + space + `*[-:]|-)` + space + `+)+`)
	oracleBug      = regexp.MustCompile(`(?i)` + space + `*\[Orabug:[^\]]*\]`)
	trailingCVEs   = regexp.MustCompile(`(?i)(?:` + space + `*\[CVE-\p{Nd}{4}-\p{Nd}+\])+(` + space + `*[.…]?` + space + `*)$`)
	spaces         = regexp.MustCompile(space + `+`)
	changelogTitle = regexp.MustCompile(`^(.+?)` + space + `+-` + space + `+` + notSpace)
	titlePrefix    = regexp.MustCompile(`(?i)^(?:(?:issue` + space + `+summary|summary|description|vulnerability)` + space + `*:` + space + `*)+`)
	controls       = regexp.MustCompile(`[\p{Cc}\p{Cf}]`)
)

func storedTitle(title string, f finding) string {
	title = phpvalue.Trim(title)
	start := strings.TrimLeft(title, " \t\n\r\x00\v")
	if title == "" || strings.HasPrefix(start, "[") || strings.HasPrefix(start, "- ") || strings.Contains(title, "Orabug") || strings.Contains(title, "Resolves:") {
		return fallbackTitle(f)
	}
	if title = tidyTitle(title); title != "" {
		return title
	}
	return fallbackTitle(f)
}

func tidyTitle(text string) string {
	isChangelog := changelog.MatchString(text)
	text = changelogs.ReplaceAllString(text, "")
	text = oracleBug.ReplaceAllString(text, "")
	text = trailingCVEs.ReplaceAllString(text, "$1")
	text = phpvalue.Trim(spaces.ReplaceAllString(text, " "))
	if m := changelogTitle.FindStringSubmatch(text); isChangelog && m != nil {
		text = m[1]
	}
	stripped := titlePrefix.ReplaceAllString(text, "")
	if stripped == text || stripped == "" {
		return stripped
	}
	first := []rune(stripped)[0]
	return strings.ToUpper(string(first)) + stripped[len(string(first)):]
}

func fallbackTitle(f finding) string {
	clean := func(text string, limit int) string {
		runes := []rune(controls.ReplaceAllString(text, ""))
		return string(runes[:min(len(runes), limit)])
	}
	prefix := phpvalue.Trim(spaces.ReplaceAllString(clean(phpvalue.Trim(f.pkg+" "+f.version), 80), " "))
	label := phpvalue.Trim(clean(f.severity, 16))
	if label == "" {
		label = "unknown"
	}
	if prefix != "" {
		return prefix + ": " + label + " vulnerability"
	}
	return label + " vulnerability"
}

var advisoryID = regexp.MustCompile(`\A[A-Za-z0-9][A-Za-z0-9._:-]{0,63}\z`)

func advisoryURL(id string) *string {
	switch {
	case !advisoryID.MatchString(id):
		return nil
	case strings.HasPrefix(id, "CVE-"):
		return new("https://nvd.nist.gov/vuln/detail/" + id)
	case strings.HasPrefix(id, "GHSA-"):
		return new("https://github.com/advisories/" + id)
	}
	return nil
}

package webhooks

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// invalidField is InvalidWebhookPayloadException: a signed payload with a wrong
// field gets a normal reply and deploys nothing.
type invalidField string

func (e invalidField) Error() string {
	return fmt.Sprintf("Nothing to do. Invalid '%s' in the request.", string(e))
}

const (
	maxDatabaseInteger = 2147483647
	maxInteger         = 1<<63 - 1
)

var (
	commitPattern = regexp.MustCompile(`\A[0-9a-fA-F]{7,64}\z`)
	idPattern     = regexp.MustCompile(`\A[1-9][0-9]{0,18}\z`)
	zeros         = regexp.MustCompile(`\A0+\z`)
	unsafeURL     = regexp.MustCompile(`[\s\x00-\x1F\x7F]`)
)

// payload is the decoded JSON of a delivery: *apiwrite.Map, []any or nil.
type payload struct{ value any }

// readPayload is webhookBodyPayload(). Only the raw body counts, because only
// the raw body is signed.
func readPayload(body []byte) payload {
	value, err := apiwrite.Decode(body)
	if form, ok := strings.CutPrefix(string(body), "payload="); (err != nil || !isArray(value)) && ok {
		form, _, _ = strings.Cut(form, "&")
		value, _ = apiwrite.Decode([]byte(urlDecode(form)))
	}
	if !isArray(value) {
		value = nil
	}
	return payload{value}
}

// urlDecode is urldecode(). It keeps a percent sign without two hex digits.
func urlDecode(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '+':
			out = append(out, ' ')
		case s[i] == '%' && i+2 < len(s):
			if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				out = append(out, byte(n))
				i += 2
				continue
			}
			out = append(out, '%')
		default:
			out = append(out, s[i])
		}
	}
	return string(out)
}

func isArray(value any) bool {
	switch value.(type) {
	case []any, *apiwrite.Map:
		return true
	}
	return false
}

type entry struct {
	key   string
	value any
}

// entries are the members of a PHP array.
func entries(value any) []entry {
	var out []entry
	switch v := value.(type) {
	case []any:
		for i := range v {
			out = append(out, entry{strconv.Itoa(i), v[i]})
		}
	case *apiwrite.Map:
		for _, key := range v.Keys() {
			out = append(out, entry{key, v.Get(key)})
		}
	}
	return out
}

// get is data_get() for a path without wildcards.
func get(value any, path string) any {
	for key := range strings.SplitSeq(path, ".") {
		switch v := value.(type) {
		case *apiwrite.Map:
			value = v.Get(key)
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(v) || strconv.Itoa(i) != key {
				return nil
			}
			value = v[i]
		default:
			return nil
		}
	}
	return value
}

func (p payload) get(path string) any { return get(p.value, path) }

// text is webhookString(): a non-empty string, or "".
func text(value any) string {
	s, _ := value.(string)
	return s
}

// str is webhookPayloadString(). "" stands for a missing value.
func (p payload) str(path string, required bool) (string, error) {
	value := p.get(path)
	s, ok := value.(string)
	if value != nil && !ok || required && s == "" {
		return "", invalidField(path)
	}
	return s, nil
}

// id is webhookPayloadId(). 0 stands for a missing value.
func (p payload) id(path string, required bool, limit int64) (int64, error) {
	value := p.get(path)
	if value == nil && !required {
		return 0, nil
	}
	if s, ok := value.(string); ok && idPattern.MatchString(s) {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			value = n
		}
	}
	if n, ok := value.(int64); ok && n >= 1 && n <= limit {
		return n, nil
	}
	return 0, invalidField(path)
}

// commit is webhookCommitSha(). "" stands for a missing value.
func (p payload) commit(path string) (string, error) {
	value := p.get(path)
	if value == nil || value == "" {
		return "", nil
	}
	if s, ok := value.(string); ok && commitPattern.MatchString(s) {
		return s, nil
	}
	return "", invalidField(path)
}

// url is webhookPayloadUrl(). "" stands for a missing value.
func (p payload) url(path string, required bool) (string, error) {
	value, err := p.str(path, required)
	if err != nil || value == "" {
		return "", err
	}
	parts, ok := phpvalue.ParseURL(value)
	scheme := apiwrite.Lower(parts.Scheme)
	if !ok || len(value) > 255 || unsafeURL.MatchString(value) || scheme != "http" && scheme != "https" || parts.Host == "" {
		return "", invalidField(path)
	}
	return value, nil
}

// pushBranch is webhookPushBranch(): "" for a tag or another ref.
func pushBranch(ref any) string {
	branch, ok := strings.CutPrefix(text(ref), "refs/heads/")
	if !ok {
		return ""
	}
	return branch
}

// deletesBranch is isWebhookBranchDeletionPush().
func (p payload) deletesBranch() bool {
	return p.get("deleted") == true || zeros.MatchString(text(p.get("after")))
}

// changedFiles is webhookPushChangedFiles(). known is false without a list of
// commits; watch paths must not skip such a push.
func (p payload) changedFiles() (files []string, known bool) {
	commits := p.get("commits")
	if !isArray(commits) {
		return nil, false
	}
	files = []string{}
	for _, commit := range entries(commits) {
		for _, kind := range []string{"added", "removed", "modified"} {
			for _, file := range entries(get(commit.value, kind)) {
				if name := text(file.value); name != "" {
					files = append(files, name)
				}
			}
		}
	}
	return unique(files), true
}

// unique is Collection::unique(), which compares numeric strings by value.
func unique(list []string) []string {
	out := []string{}
	for _, item := range list {
		if !slices.ContainsFunc(out, func(other string) bool { return looseEqual(item, other) }) {
			out = append(out, item)
		}
	}
	return out
}

var numericText = regexp.MustCompile(`\A[ \t\n\r\v\f]*[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?[ \t\n\r\v\f]*\z`)

func isNumeric(value any) bool {
	switch v := value.(type) {
	case int64, float64:
		return true
	case string:
		return numericText.MatchString(v)
	}
	return false
}

func looseEqual(a, b string) bool {
	return a == b || isNumeric(a) && isNumeric(b) && apiwrite.Float(a) == apiwrite.Float(b)
}

// commitMessages is webhookPushCommitMessages().
func commitMessages(commits any) []any {
	var out []any
	for _, commit := range entries(commits) {
		out = append(out, get(commit.value, "message"))
	}
	return out
}

func skipMarker(message string) bool {
	lower := apiwrite.Lower(message)
	return strings.Contains(lower, "[skip cd]") || strings.Contains(lower, "[skip ci]")
}

func messages(values []any) []string {
	var out []string
	for _, value := range values {
		if s := text(value); !apiwrite.Blank(s) {
			out = append(out, s)
		}
	}
	return out
}

// skipsDeploy is shouldSkipDeploy(): every message has a skip marker.
func skipsDeploy(values []any) bool {
	list := messages(values)
	return len(list) > 0 && !slices.ContainsFunc(list, func(m string) bool { return !skipMarker(m) })
}

// SkipsDeployAny is shouldSkipDeployAny(): one message has a skip marker.
func SkipsDeployAny(values ...any) bool { return slices.ContainsFunc(messages(values), skipMarker) }

// repositoryID is normalizeRepositoryIdentity(). "" is an unknown repository.
func repositoryID(value any) string {
	switch v := value.(type) {
	case int64:
		return strconv.FormatInt(v, 10)
	case string:
		return phpvalue.Trim(v)
	}
	return ""
}

// trustedPreview is isPreviewDeploymentRepositoryTrusted().
func trustedPreview(source, target, webhook any, public bool) bool {
	s, t, w := repositoryID(source), repositoryID(target), repositoryID(webhook)
	return s != "" && t != "" && t == w && (s == t || public)
}

// isFork is isForkPreviewRepository().
func isFork(source, target any) bool {
	s, t := repositoryID(source), repositoryID(target)
	return s == "" || t == "" || s != t
}

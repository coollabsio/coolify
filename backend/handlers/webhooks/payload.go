package webhooks

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/gitevents"
	"app/internal/memorybudget"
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

var errBusy = errors.New("other large requests use the memory")

// payload is the decoded JSON of a delivery: *apiwrite.Map, []any or nil.
type payload struct{ value any }

// readPayload is webhookBodyPayload(). Only the raw body counts, because only
// the raw body is signed.
func readPayload(body []byte, memory *memorybudget.Reservation) (payload, error) {
	// No JSON starts with this name, so the body is only one of both.
	if form, ok := strings.CutPrefix(string(body), "payload="); ok {
		form, _, _ = strings.Cut(form, "&")
		body = []byte(urlDecode(form))
	}
	size := phpvalue.JSONSize(body)
	if size > maxValues {
		return payload{}, errors.New("the payload has too many values")
	}
	if !memory.AddValues(size) {
		return payload{}, errBusy
	}
	value, _ := apiwrite.Decode(body)
	if !phpvalue.IsArray(value) {
		value = nil
	}
	return payload{value}, nil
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

func (p payload) get(path string) any { return gitevents.Get(p.value, path) }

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
	scheme := phpvalue.ASCIILower(parts.Scheme)
	if !ok || len(value) > 255 || unsafeURL.MatchString(value) || scheme != "http" && scheme != "https" || parts.Host == "" {
		return "", invalidField(path)
	}
	return value, nil
}

// pushBranch is webhookPushBranch(): "" for a tag or another ref.
func pushBranch(ref any) string {
	branch, ok := strings.CutPrefix(gitevents.Text(ref), "refs/heads/")
	if !ok {
		return ""
	}
	return branch
}

// deletesBranch is isWebhookBranchDeletionPush().
func (p payload) deletesBranch() bool {
	return p.get("deleted") == true || zeros.MatchString(gitevents.Text(p.get("after")))
}

// changedFiles is webhookPushChangedFiles(). known is false without a list of
// commits; watch paths must not skip such a push.
func (p payload) changedFiles() (files []string, known bool) {
	commits := p.get("commits")
	if !phpvalue.IsArray(commits) {
		return nil, false
	}
	files = []string{}
	for _, commit := range gitevents.Entries(commits) {
		for _, kind := range []string{"added", "removed", "modified"} {
			for _, file := range gitevents.Entries(gitevents.Get(commit.Value, kind)) {
				if name := gitevents.Text(file.Value); name != "" {
					files = append(files, name)
				}
			}
		}
	}
	return gitevents.Unique(files), true
}

// commitMessages is webhookPushCommitMessages().
func commitMessages(commits any) []any {
	var out []any
	for _, commit := range gitevents.Entries(commits) {
		out = append(out, gitevents.Get(commit.Value, "message"))
	}
	return out
}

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

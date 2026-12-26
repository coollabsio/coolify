package applications

import (
	"encoding/base64"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/compose/php"
)

var (
	labelBreak    = regexp.MustCompile(`\r\n|\n|\r`)
	protocol      = regexp.MustCompile(`/(tcp|udp|sctp)`)
	otherProtocol = regexp.MustCompile(`/(udp|sctp)`)
)

// decodeBase64 is base64_decode() of a text that isBase64Encoded() accepts.
func decodeBase64(value any) (string, bool) {
	text := apiwrite.String(value)
	decoded, err := base64.StdEncoding.DecodeString(text)
	return string(decoded), value != nil && err == nil && base64.StdEncoding.EncodeToString(decoded) == text
}

// encodedText reads a base64 field that must hold UTF-8.
func encodedText(field string, value any) (string, error) {
	text, ok := decodeBase64(value)
	if !ok || !utf8.ValidString(text) {
		return "", apiwrite.InvalidField(field, "The "+field+" should be base64 encoded.")
	}
	return text, nil
}

// decodeLabels is decodeBase64EncodedLabels(). Labels can be encoded twice.
func decodeLabels(value any) (string, bool) {
	decoded, ok := decodeBase64(value)
	if !ok {
		return "", false
	}
	labels := decoded
	for decoded != "" {
		next, ok := decodeBase64(decoded)
		if !ok {
			break
		}
		decoded = next
		onlyLabels := !slices.ContainsFunc(labelBreak.Split(decoded, -1), func(line string) bool {
			return line != "" && (!strings.Contains(line, "=") || line[0] == '=')
		})
		if utf8.ValidString(decoded) && onlyLabels {
			labels = decoded
		}
	}
	return labels, utf8.ValidString(labels)
}

// repeatsHostPort finds a host IP, port and protocol that ports_mappings binds twice.
func repeatsHostPort(mappings string) bool {
	var seen []string
	for mapping := range strings.SplitSeq(mappings, ",") {
		binding := protocol.ReplaceAllString(mapping[:max(strings.LastIndexByte(mapping, ':'), 0)], "")
		if binding == "" || strings.HasSuffix(binding, ":") {
			continue
		}
		kind := "tcp"
		if match := otherProtocol.FindStringSubmatch(mapping); match != nil {
			kind = match[1]
		}
		if binding += "/" + kind; slices.Contains(seen, binding) {
			return true
		}
		seen = append(seen, binding)
	}
	return false
}

func encodeBase64(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }

// githubPath is the first two segments of the path of a repository URL.
func githubPath(path string) string {
	segments := append(strings.Split(strings.Trim(path, "/"), "/"), "")
	return php.StrTrim(segments[0] + "/" + segments[1])
}

// GithubPath is the owner and the name of the repository in the path of a GitHub address.
func GithubPath(path string) string { return githubPath(path) }

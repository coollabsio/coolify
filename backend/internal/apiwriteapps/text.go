package apiwriteapps

import (
	"encoding/base64"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/compose/php"
)

var (
	lineBreak     = regexp.MustCompile(`\r\n|[\n\v\f\r\x{85}\x{2028}\x{2029}]`)
	labelBreak    = regexp.MustCompile(`\r\n|\n|\r`)
	protocol      = regexp.MustCompile(`/(tcp|udp|sctp)`)
	otherProtocol = regexp.MustCompile(`/(udp|sctp)`)
	notInName     = regexp.MustCompile(`[^\p{L}\p{M}\p{N}\s\v\x{85}\p{Z}\-_.@/&()#,:+]+`)
	digest        = regexp.MustCompile(`(?i)^(.+)@sha256:([a-f0-9]{64})\n?$`)
	sha256Hash    = regexp.MustCompile(`(?i)^[a-f0-9]{64}\n?$`)
	leadingInt    = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?[0-9]+`)
)

func isIPv6(host string) bool {
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && addr.Is6() && addr.Zone() == ""
}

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

// applicationName is generate_application_name().
func applicationName(repository, branch string) (string, error) {
	id, err := apiwrite.NewPublicID()
	if err != nil {
		return "", err
	}
	repository = repository[strings.LastIndexByte(repository, '/')+1:]
	return notInName.ReplaceAllString(kebab(repository+":"+branch+"-"+id), ""), nil
}

// kebab is Str::kebab() of a text that is not all lower case letters.
func kebab(text string) string {
	var out []rune
	word := true
	for _, r := range text {
		if unicode.IsSpace(r) {
			word = true
			continue
		}
		if word && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		word = false
		if r >= 'A' && r <= 'Z' && len(out) > 0 {
			out = append(out, '-')
		}
		out = append(out, r)
	}
	return strings.ToLower(string(out))
}

// exposedPort is get_port_from_dockerfile(), or 80 without EXPOSE.
func exposedPort(dockerfile string) string {
	for line := range strings.SplitSeq(dockerfile, "\n") {
		line = php.TrimSpace(line)
		if !strings.HasPrefix(line, "EXPOSE") {
			continue
		}
		port, _ := strconv.Atoi(php.TrimSpace(leadingInt.FindString(php.TrimSpace(strings.ReplaceAll(line, "EXPOSE", "")))))
		return strconv.Itoa(port)
	}
	return "80"
}

// splitImage is DockerImageParser: the name with its registry and the tag. The
// name of a digest gets "@sha256", and its tag is the hash.
func splitImage(image string) (name, tag string) {
	hashed := false
	name, tag = image, "latest"
	if match := digest.FindStringSubmatch(image); match != nil {
		name, tag, hashed = match[1], match[2], true
	} else if start := strings.LastIndexByte(image, '/') + 1; strings.Contains(image[start:], ":") {
		colon := start + strings.IndexByte(image[start:], ':')
		name, tag = image[:colon], image[colon+1:]
		hashed = sha256Hash.MatchString(tag)
	}
	if hashed && !strings.HasSuffix(name, "@sha256") {
		name += "@sha256"
	}
	return name, tag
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

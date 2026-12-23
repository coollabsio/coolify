package php

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// URLParts is the result of parse_url(). A nil field is a missing key.
type URLParts struct {
	Scheme, Host, User, Pass, Path, Query, Fragment *string
	Port                                            *int
}

func text(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func isAlnum(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func urlPart(s string) *string {
	b := []byte(s)
	for i, c := range b {
		if c < 0x20 || c == 0x7f {
			b[i] = '_'
		}
	}
	s = string(b)
	return &s
}

func digitsLength(s string, limit int) int {
	n := 0
	for n < len(s) && n < limit && isDigit(s[n]) {
		n++
	}
	return n
}

// ParseURL is parse_url(). It returns false for the texts that PHP rejects.
func ParseURL(s string) (URLParts, bool) {
	var parts URLParts
	rest := s
	colon := strings.IndexByte(s, ':')
	portAfterColon := false
	switch {
	case colon > 0:
		validScheme := true
		for i := range colon {
			if c := s[i]; !isAlnum(c) && c != '+' && c != '.' && c != '-' {
				validScheme = false
				break
			}
		}
		if !validScheme {
			end := strings.IndexAny(s, "?#")
			if end < 0 {
				end = len(s)
			}
			switch {
			case colon+1 < len(s) && colon < end:
				portAfterColon = true
			case strings.HasPrefix(s, "//"):
				rest = s[2:]
			default:
				return parts.withPath(s), true
			}
			break
		}
		if colon+1 == len(s) {
			parts.Scheme = urlPart(s[:colon])
			return parts, true
		}
		if s[colon+1] != '/' {
			n := digitsLength(s[colon+1:], 6)
			if end := colon + 1 + n; (end == len(s) || s[end] == '/') && n < 6 {
				portAfterColon = true
				break
			}
			parts.Scheme = urlPart(s[:colon])
			return parts.withPath(s[colon+1:]), true
		}
		parts.Scheme = urlPart(s[:colon])
		if colon+2 >= len(s) || s[colon+2] != '/' {
			return parts.withPath(s[colon+1:]), true
		}
		rest = s[colon+3:]
		if strings.EqualFold(s[:colon], "file") && strings.HasPrefix(rest, "/") {
			if colon+5 < len(s) && s[colon+5] == ':' {
				rest = s[colon+4:]
			}
			return parts.withPath(rest), true
		}
	case colon == 0:
		portAfterColon = true
	case strings.HasPrefix(s, "//"):
		rest = s[2:]
	default:
		return parts.withPath(s), true
	}
	if portAfterColon {
		n := digitsLength(s[colon+1:], 6)
		end := colon + 1 + n
		switch {
		case n > 0 && n < 6 && (end == len(s) || s[end] == '/'):
			port, _ := strconv.Atoi(s[colon+1 : end])
			if port > 65535 {
				return parts, false
			}
			parts.Port = &port
			rest = strings.TrimPrefix(s, "//")
		case n == 0 && end == len(s):
			return parts, false
		case strings.HasPrefix(s, "//"):
			rest = s[2:]
		default:
			return parts.withPath(s), true
		}
	}

	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	authority := rest[:end]
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		user, pass, hasPass := strings.Cut(authority[:at], ":")
		parts.User = urlPart(user)
		if hasPass {
			parts.Pass = urlPart(pass)
		}
		authority = authority[at+1:]
	}
	host := authority
	if !strings.HasPrefix(authority, "[") || !strings.HasSuffix(authority, "]") {
		if i := strings.LastIndexByte(authority, ':'); i >= 0 {
			host = authority[:i]
			if port := authority[i+1:]; (parts.Port == nil || *parts.Port == 0) && port != "" {
				n, ok := leadingInt(port)
				if len(port) > 5 || !ok || n < 0 || n > 65535 {
					return parts, false
				}
				parts.Port = &n
			}
		}
	}
	if host == "" {
		return parts, false
	}
	parts.Host = urlPart(host)
	if end == len(rest) {
		return parts, true
	}
	return parts.withPath(rest[end:]), true
}

// leadingInt is strtol(): ok is false when the text does not start with a number.
func leadingInt(s string) (int, bool) {
	s = strings.TrimLeft(s, " \t\n\r\v\f")
	unsigned := strings.TrimPrefix(strings.TrimPrefix(s, "+"), "-")
	if len(s)-len(unsigned) > 1 {
		return 0, false
	}
	n := digitsLength(unsigned, len(unsigned))
	if n == 0 {
		return 0, false
	}
	value, _ := strconv.Atoi(unsigned[:n])
	if strings.HasPrefix(s, "-") {
		value = -value
	}
	return value, true
}

func (u URLParts) withPath(s string) URLParts {
	atEnd := s == ""
	if before, fragment, ok := strings.Cut(s, "#"); ok {
		u.Fragment = urlPart(fragment)
		s = before
	}
	if before, query, ok := strings.Cut(s, "?"); ok {
		u.Query = urlPart(query)
		s = before
	}
	if s != "" || atEnd {
		u.Path = urlPart(s)
	}
	return u
}

// URL has the fields of Spatie\Url\Url.
type URL struct {
	Scheme, Host, Path, Fragment string
	user                         string
	pass                         *string
	query                        string
	Port                         *int
}

// NewURL is Url::fromString().
func NewURL(s string) (*URL, error) {
	parts, ok := ParseURL(s)
	if !ok {
		return nil, errors.New("The string `" + s + "` is no valid url.")
	}
	u := &URL{
		Scheme: Lower(text(parts.Scheme)), Host: text(parts.Host), Path: "/", Fragment: text(parts.Fragment),
		user: text(parts.User), pass: parts.Pass, query: normalizeQuery(text(parts.Query)), Port: parts.Port,
	}
	if parts.Path != nil {
		u.Path = *parts.Path
	}
	switch u.Scheme {
	case "", "http", "https", "mailto", "tel":
		return u, nil
	}
	return nil, errors.New("The scheme `" + u.Scheme + "` isn't valid. It should be either `http`, `https`, `mailto`, `tel`.")
}

// normalizeQuery is parse_str() followed by http_build_query(). Empty values are dropped.
func normalizeQuery(query string) string {
	values := NewArray()
	for part := range strings.SplitSeq(query, "&") {
		key, value, _ := strings.Cut(part, "=")
		setQueryValue(values, strings.TrimLeft(unescapeQuery(key), " "), unescapeQuery(value))
	}
	var parts []string
	for _, key := range values.Keys() {
		if value := values.Get(key); value != "" {
			parts = append(parts, buildQuery(escapeQuery(String(key)), value)...)
		}
	}
	return strings.Join(parts, "&")
}

// setQueryValue stores "a[b][]" as nested arrays, like parse_str().
func setQueryValue(values *Array, name, value string) {
	open := strings.IndexByte(name, '[')
	if name == "" || open == 0 {
		return
	}
	var keys []string
	if open > 0 {
		rest := name[open:]
		for strings.HasPrefix(rest, "[") {
			end := strings.IndexByte(rest, ']')
			if end < 0 {
				break
			}
			keys = append(keys, strings.TrimLeft(rest[1:end], " \t\n\r"))
			rest = rest[end+1:]
		}
		if keys != nil {
			name = name[:open]
		} else {
			name = name[:open] + "_" + name[open+1:]
			open = -1
		}
	}
	end := len(name)
	if keys == nil && open > 0 {
		end = open
	}
	name = strings.NewReplacer(".", "_", " ", "_").Replace(name[:end]) + name[end:]
	target, key := values, any(name)
	for _, next := range keys {
		child, ok := target.Get(key).(*Array)
		if !ok || key == "" {
			child = NewArray()
			setOrAppend(target, key, child)
		}
		target, key = child, next
	}
	setOrAppend(target, key, value)
}

func setOrAppend(target *Array, key, value any) {
	if key == "" {
		target.Append(value)
	} else {
		target.Set(key, value)
	}
}

func buildQuery(name string, value any) []string {
	array, ok := value.(*Array)
	if !ok {
		return []string{name + "=" + escapeQuery(String(value))}
	}
	var parts []string
	for _, key := range array.Keys() {
		parts = append(parts, buildQuery(name+"%5B"+escapeQuery(String(key))+"%5D", array.Get(key))...)
	}
	return parts
}

func unescapeQuery(s string) string {
	if decoded, err := url.QueryUnescape(s); err == nil {
		return decoded
	}
	return s
}

func escapeQuery(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// WithoutPort returns a copy without a port.
func (u URL) WithoutPort() *URL {
	u.Port = nil
	return &u
}

func (u *URL) String() string {
	authority := u.Host
	userInfo := u.user
	if u.pass != nil {
		userInfo += ":" + *u.pass
	}
	if userInfo != "" && userInfo != "0" {
		authority = userInfo + "@" + authority
	}
	if u.Port != nil {
		authority += ":" + strconv.Itoa(*u.Port)
	}
	opaque := u.Scheme == "mailto" || u.Scheme == "tel"
	path := u.Path
	var b strings.Builder
	switch {
	case opaque:
		if u.Path != "" {
			b.WriteString(u.Scheme + ":")
		}
		path = strings.TrimLeft(path, "/")
	case u.Scheme != "":
		b.WriteString(u.Scheme + "://")
	case authority != "":
		b.WriteString("//")
	}
	b.WriteString(authority)
	if u.Path != "/" {
		b.WriteString(path)
	}
	if u.query != "" {
		b.WriteString("?" + u.query)
	}
	if u.Fragment != "" {
		b.WriteString("#" + u.Fragment)
	}
	return b.String()
}

// ValidURL is filter_var(FILTER_VALIDATE_URL) for an http or https URL.
func ValidURL(s string) bool {
	if strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return false
	}
	parts, ok := ParseURL(s)
	if !ok || parts.Scheme == nil || parts.Host == nil {
		return false
	}
	host := *parts.Host
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		address, err := netip.ParseAddr(host[1 : len(host)-1])
		if err != nil || !address.Is6() || address.Zone() != "" {
			return false
		}
	} else if !validHostname(host) {
		return false
	}
	return validUserInfo(parts.User) && validUserInfo(parts.Pass)
}

func validUserInfo(info *string) bool {
	s := text(info)
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case isAlnum(c) || strings.IndexByte("-._~!$&'()*+,;=:", c) >= 0:
		case c == '%' && i+2 < len(s) && isDigit(s[i+1]) && isHex(s[i+2]):
			i += 2
		default:
			return false
		}
	}
	return true
}

func isHex(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func validHostname(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 || host == "" {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > 63 || !isAlnum(label[0]) || !isAlnum(label[len(label)-1]) {
			return false
		}
		for i := range len(label) {
			if !isAlnum(label[i]) && label[i] != '-' {
				return false
			}
		}
	}
	return true
}

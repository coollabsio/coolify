package phpvalue

import (
	"strconv"
	"strings"
)

// URL holds the parts of parse_url() that Coolify reads.
type URL struct {
	Scheme, User, Pass, Host, Path, Query string
	HasPort, HasQuery                     bool
	Port                                  int
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '_'
		}
		return r
	}, s)
}

// ParseURL follows php_url_parse_ex2, which accepts input that net/url rejects
// and splits a missing scheme differently. ok is false where PHP returns false.
func ParseURL(s string) (u URL, ok bool) {
	e := strings.IndexByte(s, ':')
	switch {
	case e > 0:
		for i := range e {
			c := s[i]
			if isDigit(c) || c|0x20 >= 'a' && c|0x20 <= 'z' || c == '+' || c == '-' || c == '.' {
				continue
			}
			if limit := strings.IndexAny(s, "?#"); e+1 < len(s) && (limit < 0 || e < limit) {
				return u.port(s, e)
			}
			if strings.HasPrefix(s, "//") {
				return u.host(s[2:])
			}
			return u.path(s), true
		}
		if e+1 == len(s) {
			u.Scheme = clean(s[:e])
			return u, true
		}
		if s[e+1] != '/' {
			p := e + 1
			for p < len(s) && p-e < 7 && isDigit(s[p]) {
				p++
			}
			if (p == len(s) || s[p] == '/') && p-e < 7 {
				return u.port(s, e)
			}
			u.Scheme = clean(s[:e])
			return u.path(s[e+1:]), true
		}
		u.Scheme = clean(s[:e])
		if !strings.HasPrefix(s[e+1:], "//") {
			return u.path(s[e+1:]), true
		}
		rest := s[e+3:]
		if strings.EqualFold(u.Scheme, "file") && strings.HasPrefix(rest, "/") {
			if len(rest) > 2 && rest[2] == ':' {
				rest = rest[1:]
			}
			return u.path(rest), true
		}
		return u.host(rest)
	case e == 0:
		return u.port(s, e)
	case strings.HasPrefix(s, "//"):
		return u.host(s[2:])
	}
	return u.path(s), true
}

func (u URL) port(s string, e int) (URL, bool) {
	p := e + 1
	end := p
	for end < len(s) && end-p < 6 && isDigit(s[end]) {
		end++
	}
	switch {
	case end > p && end-p < 6 && (end == len(s) || s[end] == '/'):
		port, _ := strconv.Atoi(s[p:end])
		if port > 65535 {
			return u, false
		}
		u.Port, u.HasPort = port, true
		return u.host(strings.TrimPrefix(s, "//"))
	case p == end && end == len(s):
		return u, false
	case strings.HasPrefix(s, "//"):
		return u.host(s[2:])
	}
	return u.path(s), true
}

func (u URL) host(s string) (URL, bool) {
	e := strings.IndexAny(s, "/?#")
	if e < 0 {
		e = len(s)
	}
	authority, rest := s[:e], s[e:]
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		user, pass, _ := strings.Cut(authority[:at], ":")
		u.User, u.Pass = clean(user), clean(pass)
		authority = authority[at+1:]
	}
	if !strings.HasPrefix(authority, "[") || !strings.HasSuffix(authority, "]") {
		if colon := strings.LastIndexByte(authority, ':'); colon >= 0 {
			if text := authority[colon+1:]; !u.HasPort || u.Port == 0 {
				if len(text) > 5 {
					return u, false
				}
				if text != "" {
					n := 0
					for n < len(text) && isDigit(text[n]) {
						n++
					}
					port, err := strconv.Atoi(text[:n])
					if err != nil || port > 65535 {
						return u, false
					}
					u.Port, u.HasPort = port, true
				}
			}
			authority = authority[:colon]
		}
	}
	if authority == "" {
		return u, false
	}
	u.Host = clean(authority)
	if rest == "" {
		return u, true
	}
	return u.path(rest), true
}

func (u URL) path(s string) URL {
	s, _, _ = strings.Cut(s, "#")
	path, query, found := strings.Cut(s, "?")
	u.Path = clean(path)
	u.Query, u.HasQuery = clean(query), found
	return u
}

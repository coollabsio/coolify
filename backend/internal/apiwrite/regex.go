package apiwrite

import (
	_ "embed"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Pattern is a PCRE pattern of the PHP code, such as "/^[a-z]+$/D".
type Pattern struct {
	re       *regexp.Regexp
	min, max int
}

// Match is preg_match() > 0.
func (p *Pattern) Match(s string) bool {
	if n := utf8.RuneCountInString(s); n < p.min || p.max > 0 && n > p.max {
		return false
	}
	return p.re.MatchString(s)
}

var patterns sync.Map

// Regex compiles a PHP pattern with its delimiters and flags. Declare patterns
// as package variables: it panics on syntax that RE2 cannot express. Then
// write a RuleFunc instead.
//
// Possessive quantifiers become greedy, and a leading length assertion
// `\A(?=.{1,255}\z)` becomes a length check.
func Regex(php string) *Pattern {
	if p, ok := patterns.Load(php); ok {
		return p.(*Pattern)
	}
	p, err := compile(php)
	if err != nil {
		panic(fmt.Sprintf("unsupported PHP pattern %s: %v", php, err))
	}
	patterns.Store(php, p)
	return p
}

var lengthAssertion = regexp.MustCompile(`^(\\A|\^)\(\?=\.\{(\d+),(\d+)\}\\z\)`)

func compile(php string) (*Pattern, error) {
	if len(php) < 2 {
		return nil, fmt.Errorf("missing delimiters")
	}
	end := strings.LastIndexByte(php, php[0])
	if end == 0 {
		return nil, fmt.Errorf("missing end delimiter")
	}
	body, flags := php[1:end], php[end+1:]
	has := func(flag string) bool { return strings.Contains(flags, flag) }
	p := &Pattern{}
	if m := lengthAssertion.FindStringSubmatch(body); m != nil {
		p.min, _ = strconv.Atoi(m[2])
		p.max, _ = strconv.Atoi(m[3])
		body = m[1] + body[len(m[0]):]
	}
	var out strings.Builder
	class, quantifier := false, false
	for i := 0; i < len(body); i++ {
		c := body[i]
		wasQuantifier := quantifier
		quantifier = false
		if c == '\\' && i+1 < len(body) {
			i++
			replacement := `\` + string(body[i])
			switch body[i] {
			case 's':
				replacement = `\s\v`
				if has("u") {
					replacement += `\x{85}\pZ`
				}
			case 'd':
				if has("u") {
					replacement = `\p{Nd}`
				}
			case 'w':
				if has("u") {
					replacement = `\p{L}\p{N}\p{Mn}\p{Pc}`
				}
			case 'S', 'D', 'W':
				if has("u") {
					return nil, fmt.Errorf(`\%c with the u flag`, body[i])
				}
				if body[i] == 'S' {
					if class {
						return nil, fmt.Errorf(`\S in a class`)
					}
					out.WriteString(`[^\s\v]`)
					continue
				}
			}
			if !class && len(replacement) > 2 {
				replacement = "[" + replacement + "]"
			}
			out.WriteString(replacement)
			continue
		}
		if class {
			class = c != ']'
			out.WriteByte(c)
			continue
		}
		switch {
		case c == '[':
			class = true
			out.WriteByte(c)
			if strings.HasPrefix(body[i+1:], "^") {
				out.WriteByte('^')
				i++
			}
		case c == '$' && !has("D") && !has("m"):
			// Without D, $ also matches before a final newline.
			out.WriteString(`(?:\n?\z)`)
		case has("x") && strings.IndexByte(" \t\r\n", c) >= 0:
			quantifier = wasQuantifier
		case has("x") && c == '#':
			for i < len(body) && body[i] != '\n' {
				i++
			}
		case c == '+' && wasQuantifier:
		default:
			quantifier = c == '+' || c == '*' || c == '?' && !strings.HasSuffix(out.String(), "(") || c == '}'
			out.WriteByte(c)
		}
	}
	prefix := ""
	for flag, name := range map[string]string{"i": "i", "s": "s", "m": "m"} {
		if has(flag) {
			prefix += name
		}
	}
	if prefix != "" {
		prefix = "(?" + prefix + ")"
	}
	re, err := regexp.Compile(prefix + out.String())
	p.re = re
	return p, err
}

//go:embed url_pattern.txt
var urlPatternText string

//go:embed timezones.txt
var timezoneText string

var (
	urlPattern   = sync.OnceValue(func() *Pattern { return Regex(strings.TrimSpace(urlPatternText)) })
	uuidPattern  = Regex(`/^[\da-fA-F]{8}-[\da-fA-F]{4}-[\da-fA-F]{4}-[\da-fA-F]{4}-[\da-fA-F]{12}$/D`)
	protocolList = sync.OnceValue(func() string {
		head, _, _ := strings.Cut(urlPatternText, ")://")
		_, list, _ := strings.Cut(head, "(")
		return list
	})
)

// IsURL is Str::isUrl(). Without protocols it accepts the list of Laravel.
func IsURL(s string, protocols ...string) bool {
	if len(protocols) == 0 {
		return urlPattern().Match(s)
	}
	return Regex(strings.Replace(strings.TrimSpace(urlPatternText), protocolList(), strings.Join(protocols, "|"), 1)).Match(s)
}

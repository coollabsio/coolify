package application

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/internal/apiwrite"
)

// Kebab is Str::kebab().
func Kebab(text string) string {
	if text != "" && strings.Trim(text, "abcdefghijklmnopqrstuvwxyz") == "" {
		return text
	}
	return kebab(text)
}

// NameOf is generate_application_name().
func NameOf(repository, branch, id string) (string, error) {
	repository = repository[strings.LastIndexByte(repository, '/')+1:]
	name := notInName.ReplaceAllString(Kebab(repository+":"+branch+"-"+id), "")
	if name == "" || name == "0" || utf8.RuneCountInString(name) < 3 {
		return RandomNameOf(id)
	}
	return name, nil
}

// RandomNameOf is generate_random_name($id).
func RandomNameOf(id string) (string, error) {
	name, err := apiwrite.RandomName()
	if err != nil {
		return "", err
	}
	return Kebab(name[:strings.LastIndexByte(name, '-')+1] + id), nil
}

var notInName = regexp.MustCompile(`[^\p{L}\p{M}\p{N}\s\v\x{85}\p{Z}\-_.@/&()#,:+]+`)

// NewName is generate_application_name().
func NewName(repository, branch string) (string, error) {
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

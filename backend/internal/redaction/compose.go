package redaction

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/access"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/cryptreader"
)

const maxTextNodes = 100_000

// referenceText adds the parsed strings to the file, because YAML escapes can hide a reference.
func referenceText(source string) (string, bool) {
	if strings.TrimSpace(source) == "" {
		return source, false
	}
	decoded, err := compose.ParseDocument(source)
	if err != nil {
		return source, true
	}
	texts := []string{source}
	budget := maxTextNodes
	var collect func(any) bool
	collect = func(node any) bool {
		if budget--; budget < 0 {
			return false
		}
		switch node := node.(type) {
		case string:
			texts = append(texts, node)
		case *php.Array:
			for _, key := range node.Keys() {
				if !collect(key) || !collect(node.Get(key)) {
					return false
				}
			}
		}
		return true
	}
	if !collect(decoded) {
		return "", false
	}
	return strings.Join(texts, "\n"), true
}

// Compose is redactLockedValuesInGeneratedCompose(). It masks the locked variables of the resource and
// the shared variables that are locked or that the reader cannot read.
func (r *Resource) Compose(p access.Principal, generated *string) (*string, error) {
	if generated == nil || strings.TrimSpace(*generated) == "" {
		return generated, nil
	}
	values, err := r.credentials()
	if err != nil {
		return nil, err
	}
	raw, _ := r.attributes["docker_compose_raw"].(string)
	text, known := referenceText(raw)
	for _, v := range r.variables {
		text += "\n" + v.value
		if !r.lockedInLogs(v) {
			continue
		}
		forms, err := r.logValues(v)
		if err != nil {
			return nil, err
		}
		values = append(values, forms...)
	}
	references := map[[2]string]bool{}
	for _, match := range sharedReference.FindAllStringSubmatch(text, -1) {
		references[[2]string{match[1], match[2]}] = true
	}
	for _, s := range r.shared {
		scope, ok := r.scope(s.kind, r.destinationServer)
		if !ok || s.scope != scope || known && !references[[2]string{s.kind, s.key}] || !s.locked && r.canReveal(p, s.kind) {
			continue
		}
		value, err := cryptreader.String(r.crypt, s.encrypted)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	masked := mask(*generated, values)
	return &masked, nil
}

func mask(text string, values []string) string {
	type span struct{ start, end int }
	var spans []span
	for _, value := range values {
		for _, variant := range []string{value, strings.ReplaceAll(value, "$", "$$"), strings.ReplaceAll(value, "'", "''"), jsonText(value)} {
			if utf8.RuneCountInString(variant) < 4 {
				continue
			}
			for offset := 0; ; {
				at := strings.Index(text[offset:], variant)
				if at < 0 {
					break
				}
				spans = append(spans, span{offset + at, offset + at + len(variant)})
				offset += at + 1
			}
		}
	}
	slices.SortFunc(spans, func(a, b span) int { return a.start - b.start })
	var out strings.Builder
	copied := 0
	for i := 0; i < len(spans); {
		start, end := spans[i].start, spans[i].end
		for i++; i < len(spans) && spans[i].start <= end; i++ {
			end = max(end, spans[i].end)
		}
		out.WriteString(text[copied:start] + "<locked>")
		copied = end
	}
	return out.String() + text[copied:]
}

func jsonText(value string) string {
	if !utf8.ValidString(value) {
		return ""
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(value) != nil {
		return ""
	}
	return strings.TrimSuffix(out.String(), "\"\n")[1:]
}

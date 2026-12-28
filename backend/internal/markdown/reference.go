package markdown

import (
	"strings"
	"unicode/utf8"

	"app/internal/phpvalue"
)

type referenceState int

const (
	startDefinition referenceState = iota
	inLabel
	inDestination
	startTitle
	inTitle
	inParagraph
)

// references reads the link definitions at the start of a paragraph, line by line.
type references struct {
	paragraph string
	state     referenceState
	list      []link
	current   link
	quote     byte
	valid     bool
	found     bool
}

func (r *references) finish() []link {
	if r.valid && r.state == inTitle {
		r.current.title = ""
	}
	r.complete()
	return r.list
}

func (r *references) complete() {
	if r.valid {
		r.list = append(r.list, r.current)
		r.current, r.quote, r.valid, r.found = link{}, 0, false, true
	}
}

func (r *references) parse(line string) {
	if r.paragraph != "" {
		r.paragraph += "\n"
	}
	r.paragraph += line
	if line == "" || r.state == inParagraph {
		return
	}
	for i := 0; i < len(line); {
		next, ok := r.step(line, i)
		if !ok {
			r.state = inParagraph
			return
		}
		i = next
	}
}

func skipBlank(line string, i int) int { return len(line) - len(strings.TrimLeft(line[i:], " \t")) }

func (r *references) step(line string, i int) (int, bool) {
	if r.state == inTitle { // Leading blanks of a line are part of the title.
		return r.readTitle(line, i)
	}
	i = skipBlank(line, i)
	switch r.state {
	case startDefinition:
		if i >= len(line) || line[i] != '[' {
			return 0, false
		}
		r.state, r.current.label = inLabel, ""
		if i++; i == len(line) {
			r.current.label = "\n"
		}
		return i, true
	case inLabel:
		return r.label(line, i)
	case inDestination:
		return r.destination(line, i)
	case startTitle:
		if i >= len(line) {
			r.state = startDefinition
			return i, true
		}
		if strings.IndexByte(`"'(`, line[i]) < 0 {
			r.complete()
			r.state = startDefinition
			return i, true
		}
		r.quote, r.state = closingQuote(line[i]), inTitle
		if i++; i == len(line) {
			r.current.title += "\n"
		}
		return i, true
	}
	return 0, false
}

func (r *references) label(line string, i int) (int, bool) {
	start := i
	for i < len(line) && line[i] != '[' && line[i] != ']' {
		if line[i] == '\\' {
			i++
		}
		i++
	}
	i = min(i, len(line))
	r.current.label += line[start:i]
	if i == len(line) {
		r.current.label += "\n"
		return i, true
	}
	if !strings.HasPrefix(line[i:], "]:") || utf8.RuneCountInString(r.current.label) > 999 || phpvalue.Trim(r.current.label) == "" {
		return 0, false
	}
	r.state = inDestination
	return skipBlank(line, i+2), true
}

func (r *references) destination(line string, i int) (int, bool) {
	url, end, ok := destination(line, i)
	if !ok {
		return 0, false
	}
	r.current.url = url
	next := skipBlank(line, end)
	if next == len(line) {
		r.valid, r.paragraph = true, ""
	} else if next == end || strings.IndexByte(`"'(`, line[next]) < 0 {
		return 0, false
	}
	r.state = startTitle
	return next, true
}

func (r *references) readTitle(line string, i int) (int, bool) {
	end := i + partialTitle(line[i:], r.quote)
	r.current.title += unescape(line[i:end])
	if end == len(line) {
		r.current.title += "\n"
		return end, true
	}
	if line[end] != r.quote || skipBlank(line, end+1) != len(line) {
		r.current.title = ""
		return 0, false
	}
	r.valid = true
	r.complete()
	r.paragraph, r.state = "", startDefinition
	return len(line), true
}

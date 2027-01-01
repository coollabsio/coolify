package operator

import (
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
)

// The options of every artisan command.
const common = ` {--h|help : Show the arguments and options} {--q|quiet : Print nothing} {--n|no-interaction : Ask no question} {--ansi} {--no-ansi} {--v|verbose} {--env=}`

// Input has the arguments and options of one run.
type Input struct {
	values map[string]*string // Nil means that the value is missing.
	set    map[string]bool
}

func (i Input) Flag(name string) bool { return i.set[name] }

func (i Input) Text(name string) string {
	if value := i.values[name]; value != nil {
		return *value
	}
	return ""
}

type parameter struct {
	name, short, help         string
	option, value, many, need bool
	fallback                  *string
}

var parameterPattern = regexp.MustCompile(`(?s)\{\s*(.*?)\s*\}`)

// parameters reads the notation of $signature, for example "{email : The address} {--days=60} {--force}".
func parameters(signature string) []parameter {
	var out []parameter
	for _, found := range parameterPattern.FindAllStringSubmatch(signature, -1) {
		text, help, _ := strings.Cut(found[1], " : ")
		p := parameter{help: strings.TrimSpace(help)}
		text = strings.TrimSpace(text)
		if rest, ok := strings.CutPrefix(text, "--"); ok {
			p.option, text = true, rest
			if short, long, ok := strings.Cut(text, "|"); ok {
				p.short, text = short, long
			}
		}
		if name, fallback, ok := strings.Cut(text, "="); ok {
			p.value, text = true, name
			if fallback != "" {
				p.fallback = &fallback
			}
		}
		if name, ok := strings.CutSuffix(text, "*"); ok {
			p.many, text = true, name
		}
		name, optional := strings.CutSuffix(text, "?")
		p.name, p.need = name, !p.option && !optional && p.fallback == nil
		out = append(out, p)
	}
	return out
}

func parseInput(signature string, args []string) (Input, error) {
	known := parameters(signature + common)
	in := Input{values: map[string]*string{}, set: map[string]bool{}}
	var places []parameter
	for _, p := range known {
		if p.fallback != nil {
			in.values[p.name] = p.fallback
		}
		if !p.option {
			places = append(places, p)
		}
	}
	onlyArguments := false
	for i := 0; i < len(args); i++ {
		word := args[i]
		switch {
		case word == "--" && !onlyArguments:
			onlyArguments = true
		case !onlyArguments && strings.HasPrefix(word, "--"):
			name, value, given := strings.Cut(word[2:], "=")
			at := slices.IndexFunc(known, func(p parameter) bool { return p.option && p.name == name })
			if at < 0 {
				return in, fmt.Errorf(`the "--%s" option does not exist`, name)
			}
			in.set[name] = true
			if !known[at].value {
				if given {
					return in, fmt.Errorf(`the "--%s" option does not accept a value`, name)
				}
				continue
			}
			if !given && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				value, given = args[i], true
			}
			in.values[name] = nil
			if given {
				in.values[name] = &value
			}
		case !onlyArguments && len(word) > 1 && word[0] == '-':
			for _, letter := range word[1:] {
				at := slices.IndexFunc(known, func(p parameter) bool { return p.short == string(letter) })
				if at < 0 {
					return in, fmt.Errorf(`the "-%c" option does not exist`, letter)
				}
				in.set[known[at].name] = true
			}
		case len(places) == 0:
			return in, fmt.Errorf("too many arguments: %q", word)
		default:
			in.values[places[0].name] = &word
			places = places[1:]
		}
	}
	if in.Flag("help") {
		return in, nil
	}
	for _, p := range places {
		if p.need {
			return in, fmt.Errorf(`not enough arguments (missing: "%s")`, p.name)
		}
	}
	return in, nil
}

func (command Command) usage(out io.Writer) {
	fmt.Fprintf(out, "%s\n\nUsage:\n  %s", command.Help, command.Name)
	var lines []string
	for _, p := range parameters(command.Input + common) {
		name := p.name
		if p.option {
			name = "--" + name
			if p.short != "" {
				name = "-" + p.short + ", " + name
			}
			if p.value {
				name += "="
			}
		} else {
			fmt.Fprintf(out, " <%s>", name)
		}
		help := p.help
		if p.fallback != nil {
			help += " [default: " + *p.fallback + "]"
		}
		lines = append(lines, strings.TrimRight(fmt.Sprintf("  %-28s %s", name, help), " "))
	}
	fmt.Fprintf(out, " [options]\n\nArguments and options:\n%s\n", strings.Join(lines, "\n"))
}

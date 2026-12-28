// Package operator has the commands that people, install.sh, and the start of the container run: what "php artisan" does in
// the PHP image. The commands keep their names, arguments, options, messages, and exit codes. Only the commands of Horizon
// have a new name, worker:*, and their old names are aliases.
package operator

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"app/internal/config"
	"app/internal/live"
	"golang.org/x/sys/unix"
)

// Command is one command. Input has its arguments and options in the notation of $signature.
type Command struct {
	Name, Input, Help string
	Aliases           []string // Other names, for example the one of Horizon in the PHP image.
	// Offline commands connect to no database and no Redis.
	Offline bool
	Run     func(c *Console) error
}

// Exit ends the program with a code. The command printed the reason.
type Exit int

func (e Exit) Error() string { return "exit code " + strconv.Itoa(int(e)) }

// Failed is self::FAILURE.
const Failed = Exit(1)

var errNoInput = errors.New("this command asks a question, but it got no answer. Run it in a terminal, for example with: docker exec -it coolify php artisan ...")

// Console is one run of a command.
type Console struct {
	context.Context
	*live.Deps // Nil for an offline command.
	In         io.Reader
	Out        io.Writer
	Args       []string // The words after the name.

	input  Input
	silent bool // --no-interaction
	lines  *bufio.Reader
}

// Start reads the settings and runs the command.
func (command Command) Start(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	c := &Console{Context: ctx, In: in, Out: out, Args: args}
	input, err := parseInput(command.Input, args)
	if err != nil {
		return err
	}
	c.input, c.silent = input, input.Flag("no-interaction")
	if input.Flag("quiet") {
		c.Out = io.Discard
	}
	if input.Flag("help") {
		command.usage(out)
		return nil
	}
	if err := config.Load(); err != nil {
		return err
	}
	if !command.Offline {
		if c.Deps, err = live.FromEnv(); err != nil {
			return err
		}
		defer c.Deps.Close()
		c.Context = c.Write.Context(c.Context)
	}
	return command.Run(c)
}

// call runs another command with the connections of this one, like $this->call().
func (c *Console) call(run func(c *Console) error, options ...string) error {
	inner := *c
	inner.input = Input{values: map[string]*string{}, set: map[string]bool{}}
	for _, option := range options {
		inner.input.set[option] = true
	}
	inner.silent = true
	return run(&inner)
}

func (c *Console) Line(format string, args ...any) {
	if len(args) > 0 {
		format = fmt.Sprintf(format, args...)
	}
	fmt.Fprintln(c.Out, format)
}

// Fail prints an error and returns the exit code 1.
func (c *Console) Fail(format string, args ...any) error {
	c.Line(format, args...)
	return Failed
}

func (c *Console) Flag(name string) bool   { return c.input.Flag(name) }
func (c *Console) Text(name string) string { return c.input.Text(name) }
func (c *Console) Has(name string) bool    { return c.input.values[name] != nil }

// Number is (int) $this->option($name).
func (c *Console) Number(name string) int {
	text := strings.TrimSpace(c.Text(name))
	end := 0
	for end < len(text) && (text[end] >= '0' && text[end] <= '9' || end == 0 && (text[end] == '-' || text[end] == '+')) {
		end++
	}
	n, _ := strconv.Atoi(text[:end])
	return n
}

func (c *Console) read() (string, error) {
	if c.lines == nil {
		c.lines = bufio.NewReader(c.In)
	}
	type answer struct {
		text string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		text, err := c.lines.ReadString('\n')
		got <- answer{text, err}
	}()
	select {
	case <-c.Done(): // Ctrl+C
		return "", c.Err()
	case a := <-got:
		if a.err != nil && a.text == "" {
			return "", errNoInput
		}
		return strings.TrimRight(a.text, "\r\n"), nil
	}
}

// Ask returns the answer without the spaces around it.
func (c *Console) Ask(question string) (string, error) {
	if c.silent {
		return "", errNoInput
	}
	fmt.Fprintf(c.Out, "\n %s:\n > ", strings.TrimRight(question, ": "))
	answer, err := c.read()
	fmt.Fprintln(c.Out)
	return strings.TrimSpace(answer), err
}

// Password does not show the answer when the input is a terminal.
func (c *Console) Password(question string) (string, error) {
	if c.silent {
		return "", errNoInput
	}
	fmt.Fprintf(c.Out, "\n %s:\n > ", strings.TrimRight(question, ": "))
	if file, ok := c.In.(*os.File); ok {
		if shown, err := unix.IoctlGetTermios(int(file.Fd()), unix.TCGETS); err == nil {
			hidden := *shown
			hidden.Lflag &^= unix.ECHO
			if err := unix.IoctlSetTermios(int(file.Fd()), unix.TCSETSF, &hidden); err != nil {
				return "", fmt.Errorf("cannot hide the password: %w", err)
			}
			defer unix.IoctlSetTermios(int(file.Fd()), unix.TCSETS, shown)
		}
	}
	answer, err := c.read()
	fmt.Fprintln(c.Out)
	return answer, err
}

// Confirm takes the fallback for an empty answer and with --no-interaction.
func (c *Console) Confirm(question string, fallback bool) (bool, error) {
	if c.silent {
		return fallback, nil
	}
	word := map[bool]string{true: "yes", false: "no"}[fallback]
	fmt.Fprintf(c.Out, "\n %s (yes/no) [%s]:\n > ", question, word)
	answer, err := c.read()
	fmt.Fprintln(c.Out)
	if err != nil {
		return false, err
	}
	if answer = strings.ToLower(strings.TrimSpace(answer)); answer == "" {
		return fallback, nil
	}
	return answer[0] == 'y', nil
}

// Choice is one entry of a list. The user types its key or its label.
type Choice struct{ Key, Label string }

// Select asks for one entry.
func (c *Console) Select(question string, choices []Choice) (string, error) {
	keys, err := c.choose(question, choices, false)
	if err != nil {
		return "", err
	}
	return keys[0], nil
}

// Multiselect asks for entries with commas between them. An empty answer selects nothing.
func (c *Console) Multiselect(question string, choices []Choice) ([]string, error) {
	return c.choose(question+" (separate with commas)", choices, true)
}

func (c *Console) choose(question string, choices []Choice, many bool) ([]string, error) {
	if c.silent {
		return nil, errNoInput
	}
	width := 0
	for _, choice := range choices {
		width = max(width, utf8.RuneCountInString(choice.Key))
	}
	for {
		fmt.Fprintf(c.Out, "\n %s\n", question)
		for _, choice := range choices {
			fmt.Fprintf(c.Out, "  [%-*s] %s\n", width, choice.Key, choice.Label)
		}
		fmt.Fprint(c.Out, " > ")
		answer, err := c.read()
		fmt.Fprintln(c.Out)
		if err != nil {
			return nil, err
		}
		words := []string{strings.TrimSpace(answer)}
		if many {
			words = strings.Split(answer, ",")
		}
		out, wrong := []string{}, ""
		for _, word := range words {
			if word = strings.TrimSpace(word); word == "" && many {
				continue
			}
			i := slices.IndexFunc(choices, func(choice Choice) bool { return choice.Key == word || choice.Label == word })
			if i < 0 {
				wrong = word
				break
			}
			if !slices.Contains(out, choices[i].Key) {
				out = append(out, choices[i].Key)
			}
		}
		if wrong == "" && (many || len(out) == 1) {
			return out, nil
		}
		c.Line(" [ERROR] Value %q is invalid", wrong)
	}
}

// Table prints rows below their titles.
func (c *Console) Table(titles []string, rows [][]string) {
	widths := make([]int, len(titles))
	for _, row := range append([][]string{titles}, rows...) {
		for i, cell := range row {
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	rule := "+"
	for _, width := range widths {
		rule += strings.Repeat("-", width+2) + "+"
	}
	print := func(row []string) {
		line := "|"
		for i, cell := range row {
			line += " " + cell + strings.Repeat(" ", widths[i]-utf8.RuneCountInString(cell)) + " |"
		}
		fmt.Fprintln(c.Out, line)
	}
	fmt.Fprintln(c.Out, rule)
	print(titles)
	fmt.Fprintln(c.Out, rule)
	for _, row := range rows {
		print(row)
	}
	if len(rows) > 0 {
		fmt.Fprintln(c.Out, rule)
	}
}

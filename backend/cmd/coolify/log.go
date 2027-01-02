package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"app/internal/config"
	"app/internal/remote"
)

// log and slog write one record per call. Keep multi-line keys together and
// write immediately, including the last message before a panic or exit.
type logWriter struct{ file *os.File }

func (w logWriter) Write(p []byte) (int, error) {
	if !config.Get().Audit.Redact {
		return w.file.Write(p)
	}
	_, err := w.file.WriteString(remote.Redact(string(p), nil, nil))
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

// output is the log of the container. Each line has the time, the name of the step or service, and the message.
var output io.Writer = os.Stdout

// decoration is what the programs put before a message: the time of the package log, and the level INFO. WARN and ERROR stay.
var decoration = regexp.MustCompile(`^(?:\d{4}/\d\d/\d\d \d\d:\d\d:\d\d |\s+INFO\s+|\s+(WARN|ERROR)\s+)`)

func say(name, format string, args ...any) {
	write(name, fmt.Sprintf(format, args...))
}

func write(name, message string) {
	// One call for each line, so lines of parallel services do not mix.
	fmt.Fprintf(output, "%s  %-8s  %s\n", time.Now().Format(time.DateTime), name, message)
}

// relay logs the lines of a program until it closes its output. It splits a line that is longer than the buffer.
func relay(name string, from io.Reader) {
	lines := bufio.NewReaderSize(from, 64<<10)
	for {
		raw, _, err := lines.ReadLine()
		if err != nil {
			return
		}
		line := strings.TrimRight(string(raw), " \t\r")
		if match := decoration.FindStringSubmatch(line); match != nil {
			line = line[len(match[0]):]
			if match[1] != "" {
				line = match[1] + "  " + line
			}
		}
		if line = strings.TrimPrefix(line, name+": "); line != "" {
			write(name, line)
		}
	}
}

package nodetask

import (
	"context"
	"errors"
	"strings"
	"time"

	"app/internal/live"
	"app/internal/nodeexec"
	"app/models"
)

// taskExecResult is the WorkloadExecResult of one Sentinel command.
type taskExecResult struct {
	state     string
	exitCode  *int
	output    []byte
	truncated bool
	timedOut  bool
	runError  string
}

// taskRunCommand runs argv in the container on the Node with workload.exec.v1.
func taskRunCommand(ctx context.Context, d *live.Deps, node *models.Node, container string, argv []string, timeout time.Duration) (taskExecResult, error) {
	result, err := nodeexec.Run(ctx, d.Now, node, container, argv, timeout)
	if err != nil {
		return taskExecResult{}, err
	}
	return taskExecResult{state: result.State, exitCode: result.ExitCode, output: result.Output, truncated: result.Truncated,
		timedOut: result.TimedOut, runError: result.Error}, nil
}

// taskCommandArguments is ScheduledTask::commandArguments(): sh -c for a shell command, or the split arguments.
func taskCommandArguments(command string, shell bool) ([]string, error) {
	if shell {
		return []string{"sh", "-c", command}, nil
	}
	words, err := taskSplitCommand(command)
	if err != nil {
		return nil, err
	}
	if len(words) == 0 {
		return nil, errors.New("The command is empty.")
	}
	return words, nil
}

// taskSplitCommand splits like a POSIX shell, but expands nothing.
func taskSplitCommand(command string) ([]string, error) {
	var words []string
	var word []byte // Nil between two words.
	var quote byte
	for i := 0; i < len(command); i++ {
		char := command[i]
		var next byte
		more := i+1 < len(command)
		if more {
			next = command[i+1]
		}
		switch {
		case quote == '\'' || quote == '"':
			if char == quote {
				quote = 0
			} else if quote == '"' && char == '\\' && more && strings.IndexByte("\"\\$`", next) >= 0 {
				word = append(word, next)
				i++
			} else {
				word = append(word, char)
			}
		case char == '\\' && more && next == '\n':
			i++
		case strings.IndexByte(" \t\n\r\v\f", char) >= 0:
			if word != nil {
				words, word = append(words, string(word)), nil
			}
		default:
			if word == nil {
				word = []byte{}
			}
			if char == '\'' || char == '"' {
				quote = char
			} else if char == '\\' && more {
				word = append(word, next)
				i++
			} else {
				word = append(word, char)
			}
		}
	}
	if quote != 0 {
		return nil, errors.New("The command has a quote that is not closed.")
	}
	if word != nil {
		words = append(words, string(word))
	}
	return words, nil
}

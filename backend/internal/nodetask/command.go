package nodetask

import (
	"context"
	"errors"
	"strings"
	"time"

	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodelink"
	"app/internal/phpvalue"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const (
	taskPollInterval = 2 * time.Second
	taskPollTimeout  = 45 * time.Second
	taskPollMargin   = 60 * time.Second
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
// Sentinel starts the command in the background and every poll gives its state.
func taskRunCommand(ctx context.Context, d *live.Deps, node *models.Node, container string, argv []string, timeout time.Duration) (taskExecResult, error) {
	if supported, _ := clusternode.Supports(node, protocol.CapabilityWorkloadExec); !supported {
		return taskExecResult{}, errors.New("Upgrade Sentinel on this server to run commands in its containers.")
	}
	execID := phpvalue.UUID()
	deadline := d.Now().Add(timeout + taskPollMargin)
	timeoutSeconds := uint32(max(0, int64(timeout/time.Second)))
	poll := func() (taskExecResult, error) {
		pollCtx, cancel := context.WithTimeout(ctx, taskPollTimeout)
		defer cancel()
		result, err := nodelink.Send(pollCtx, clusternode.Link(), node.UUID, &controlv1.Command{
			CommandType: protocol.CapabilityWorkloadExec,
			Payload: &controlv1.Command_WorkloadExec{WorkloadExec: &controlv1.WorkloadExecRequest{
				ExecId: execID, Container: container, Argv: argv, TimeoutSeconds: timeoutSeconds,
			}},
		})
		if err != nil {
			if errors.Is(err, nodelink.ErrUnsupported) {
				return taskExecResult{}, errors.New("The server does not support " + protocol.CapabilityWorkloadExec + ". Upgrade Sentinel and try again.")
			}
			return taskExecResult{}, err
		}
		exec := result.GetWorkloadExec()
		if exec == nil {
			return taskExecResult{}, nil
		}
		value := taskExecResult{
			state: exec.State, output: append([]byte(nil), exec.Output...), truncated: exec.Truncated,
			timedOut: exec.TimedOut, runError: exec.Error,
		}
		if exec.ExitCode != nil {
			code := int(*exec.ExitCode)
			value.exitCode = &code
		}
		return value, nil
	}
	value, err := poll()
	if err != nil {
		return taskExecResult{}, err
	}
	lastError := ""
	for value.state == "running" {
		if d.Now().After(deadline) {
			if lastError != "" {
				return value, errors.New(lastError)
			}
			return value, errors.New("Sentinel did not report the end of the command.")
		}
		if err := phpvalue.Sleep(ctx, taskPollInterval); err != nil {
			return value, err
		}
		next, err := poll()
		if err != nil {
			if ctx.Err() != nil {
				return value, ctx.Err()
			}
			lastError = err.Error()
			continue
		}
		value, lastError = next, ""
	}
	if value.state != "succeeded" && value.state != "failed" {
		return value, errors.New("Sentinel returned an invalid command result.")
	}
	return value, nil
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

// Package nodeexec runs one command in a workload container on a Node through Sentinel's workload.exec.v1 command.
package nodeexec

import (
	"context"
	"errors"
	"time"

	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/internal/phpvalue"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const (
	firstPoll    = 50 * time.Millisecond // Most file commands end at once. Each wait is twice the one before.
	pollInterval = 2 * time.Second
	pollTimeout  = 45 * time.Second
	pollMargin   = 60 * time.Second
)

// Result is the WorkloadExecResult of one Sentinel command.
type Result struct {
	State     string
	ExitCode  *int
	Output    []byte
	Truncated bool
	TimedOut  bool
	Error     string
}

// Run runs argv in the container on the Node with workload.exec.v1, as RunNodeWorkloadCommand does. Sentinel starts the
// command in the background and every poll gives its state.
func Run(ctx context.Context, now func() time.Time, node *models.Node, container string, argv []string, timeout time.Duration) (Result, error) {
	if now == nil {
		now = time.Now
	}
	if supported, _ := clusternode.Supports(node, protocol.CapabilityWorkloadExec); !supported {
		return Result{}, errors.New("Upgrade Sentinel on this server to run commands in its containers.")
	}
	execID := phpvalue.UUID()
	deadline := now().Add(timeout + pollMargin)
	timeoutSeconds := uint32(max(0, int64(timeout/time.Second)))
	poll := func() (Result, error) {
		pollCtx, cancel := context.WithTimeout(ctx, pollTimeout)
		defer cancel()
		result, err := nodelink.Send(pollCtx, clusternode.Link(), node.UUID, &controlv1.Command{
			CommandType: protocol.CapabilityWorkloadExec,
			Payload: &controlv1.Command_WorkloadExec{WorkloadExec: &controlv1.WorkloadExecRequest{
				ExecId: execID, Container: container, Argv: argv, TimeoutSeconds: timeoutSeconds,
			}},
		})
		if err != nil {
			if errors.Is(err, nodelink.ErrUnsupported) {
				return Result{}, errors.New("The server does not support " + protocol.CapabilityWorkloadExec + ". Upgrade Sentinel and try again.")
			}
			return Result{}, err
		}
		exec := result.GetWorkloadExec()
		if exec == nil {
			return Result{}, nil
		}
		value := Result{
			State: exec.State, Output: append([]byte(nil), exec.Output...), Truncated: exec.Truncated,
			TimedOut: exec.TimedOut, Error: exec.Error,
		}
		if exec.ExitCode != nil {
			code := int(*exec.ExitCode)
			value.ExitCode = &code
		}
		return value, nil
	}
	value, err := poll()
	if err != nil {
		return value, err
	}
	lastError, wait := "", firstPoll
	for value.State == "running" {
		if now().After(deadline) {
			if lastError != "" {
				return value, errors.New(lastError)
			}
			return value, errors.New("Sentinel did not report the end of the command.")
		}
		if err := phpvalue.Sleep(ctx, wait); err != nil {
			return value, err
		}
		wait = min(2*wait, pollInterval)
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
	if value.State != "succeeded" && value.State != "failed" {
		return value, errors.New("Sentinel returned an invalid command result.")
	}
	return value, nil
}

// Package nodelink connects Coolify to the Sentinels of its Nodes (decision 0047).
//
// Sentinel opens one TLS gRPC stream to "coolify server", which keeps it in a Server. Other programs, for example the worker, reach
// the same streams with a Client over a Unix socket. Callers use Send with a Link, and do not know which program or host has the
// stream.
package nodelink

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
	"google.golang.org/protobuf/proto"
)

// Link gives a command to the Sentinel of a Node one time and waits for its result. A command with an ID that already runs on the
// same stream is not sent again: both callers get its result.
type Link interface {
	Do(ctx context.Context, node string, command *controlv1.Command) (*controlv1.CommandResult, error)
	// Offer lets the Node download an uploaded file one time in the next hour. path is relative to the directory of the uploads, and
	// id is the transfer ID of the command that needs the file.
	Offer(ctx context.Context, node, id, path string) error
}

var (
	// ErrOffline means that Do did not send the command, because the Node has no stream. Send returns it only for a command that
	// Sentinel never got.
	ErrOffline = errors.New("the server is not connected")
	// ErrDisconnected means that the stream ended before the result. Sentinel may have run the command.
	ErrDisconnected = errors.New("the connection to the server closed before the result")
	// ErrUnsupported means that the Sentinel of the Node does not know the command.
	ErrUnsupported = errors.New("the server does not support this command. Upgrade Sentinel and try again")
	// ErrOutcomeUnknown means that Sentinel may have run the command, completely or in part. Read the state of the Node before you
	// send a new command.
	ErrOutcomeUnknown = errors.New("the result of the command did not come, and it is not known if the command finished")
)

// Failure is the answer of Sentinel to a command that failed or that it refused.
type Failure struct{ Code, Message string }

func (f *Failure) Error() string { return f.Message }

const (
	retryDelay = time.Second
	// defaultTime is the time of a command without a deadline.
	defaultTime = 15 * time.Minute
)

// notStored are the commands whose result Sentinel does not keep, because they have secrets or stream data. Sentinel would run them
// again. The read commands that it does not keep are not here, because a second run changes nothing.
var notStored = []string{
	protocol.CapabilityVolumeServe, protocol.CapabilityVolumeReceive, protocol.CapabilityVolumeBackup, protocol.CapabilityVolumeRestore,
	protocol.CapabilityVolumeImport, protocol.CapabilityDatabaseDump, protocol.CapabilityDatabaseRestore, protocol.CapabilityDatabaseImport,
	protocol.CapabilityDatabaseImportHostFile, protocol.CapabilityImageServe, protocol.CapabilityImageFetch,
	protocol.CapabilityIngressCertificateImport, protocol.CapabilityWorkloadExec, protocol.CapabilityWorkloadTerminal,
}

// Send runs a command on a Node until ctx ends. The caller sets the type and the payload, and the ID when it must survive a restart
// of its own program.
//
// When the stream drops, Send waits for the Node and sends the same ID again. Sentinel then waits for the active run or returns the
// stored result, so the command runs one time. It returns ErrOutcomeUnknown when Sentinel may have run the command and the result
// did not come before the end of ctx.
func Send(ctx context.Context, link Link, node string, command *controlv1.Command) (*controlv1.CommandResult, error) {
	deadline, limited := ctx.Deadline()
	if !limited {
		deadline = time.Now().Add(defaultTime)
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	if command.CommandId == "" {
		command.CommandId = uuid.New().String()
	}
	command.PayloadVersion = 1
	command.CreatedAtUnixMs = time.Now().UnixMilli()
	command.ExpiresAtUnixMs = deadline.UnixMilli()
	// A message above the limit would end the stream. The margin is for the fields around the command.
	if proto.Size(command) > protocol.MaxMessageBytes-1024 {
		return nil, errors.New("the command is too large for one message")
	}
	reached := false // Sentinel may have the command from an earlier try.
	for {
		result, err := link.Do(ctx, node, command)
		switch {
		case err == nil:
			return outcome(result, reached)
		case errors.Is(err, ErrOffline):
		case errors.Is(err, ErrDisconnected) || ctx.Err() != nil:
			reached = true
			if slices.Contains(notStored, command.CommandType) {
				return nil, ErrOutcomeUnknown
			}
		case reached:
			return nil, fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
		default:
			return nil, err
		}
		select {
		case <-ctx.Done():
			if reached {
				err = ErrOutcomeUnknown
			}
			return nil, fmt.Errorf("%w: %w", err, ctx.Err())
		case <-time.After(retryDelay):
		}
	}
}

func outcome(result *controlv1.CommandResult, reached bool) (*controlv1.CommandResult, error) {
	if result.GetStatus() == controlv1.CommandStatus_COMMAND_STATUS_SUCCEEDED {
		return result, nil
	}
	failure := result.GetError()
	switch failure.GetCode() {
	case "command_interrupted", "command_journal_corrupt": // The command started, and Sentinel lost its result.
		return nil, ErrOutcomeUnknown
	case "command_journal_unavailable":
		if reached {
			return nil, ErrOutcomeUnknown
		}
	}
	message := failure.GetMessage()
	if message == "" {
		message = "The server refused the command without a reason."
	}
	return nil, &Failure{Code: failure.GetCode(), Message: message}
}

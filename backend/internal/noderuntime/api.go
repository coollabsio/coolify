// Package noderuntime holds the container runtime options of a cluster application (decision 0032) and its pre- and
// post-deployment commands: the parsing and checks of the Custom Docker Options, container labels, GPU, and the commands
// that run in a container of the workload with workload.exec.v1.
package noderuntime

import "app/internal/apiwrite"

// The limits of NodeRuntimeOptions.
const (
	MaxLabels          = 64
	MaxExtraHosts      = 32
	MaxEntrypointWords = 64
	MaxPidsLimit       = 4194304
	MaxGPUDevices      = 16
	MaxCommandLength   = 16384
	MaxCommandTimeout  = 3600
	lockMarginSeconds  = 180
)

// Invalid has the errors of the fields of the runtime options, with the names of the columns.
type Invalid struct{ Errors *apiwrite.Errors }

func (e *Invalid) Error() string { return e.Errors.First() }

// ParsedDockerOptions are the typed options of a Custom Docker Options text.
type ParsedDockerOptions struct {
	RuntimeOptions *apiwrite.Map // Never nil.
	GPU            *apiwrite.Map // Nil without a GPU request.
}

// Label is one key=value of the container labels.
type Label struct{ Key, Value string }

// LogLine is one line of a deployment log for a deployment command.
type LogLine struct {
	Text  string
	Error bool
}

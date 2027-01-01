// Package nodemove moves a cluster application, database, or stack service from one Node of a
// cluster to another Node of the same cluster (decision 0014), with its volumes when it has data
// (decision 0007) and with the other services of its volume group (decision 0024).
//
// The exported API is small because automatic failover (part M3) also starts moves:
//
//   - Create validates a move, stores the coordinated workload.move.v1 operation, and starts
//     MoveNodeWorkloadJob. TargetID nil selects a target server, and FailoverSourceID set (or
//     SourceID of an offline server with KeepVolumes false) creates a recovery move for a workload
//     without volume data.
//   - Run runs a move operation. MoveNodeWorkloadJob calls it.
//   - CleanUp undoes a failed move, CleanUpStopped does so and fails the operation, and RecoverStale
//     cleans up move operations of workers that stopped.
//
// Part M8: the props of the Resource Operations page are built by moveProps in
// handlers/web/clusterapps/move.go (same package clusterapps), which returns the value of its
// "operations" prop. The environment move endpoint is MoveResource and MoveStack in that file.
package nodemove

import "app/models"

// Command is the command type of a move operation. Coolify runs it itself and never sends it to
// Sentinel as one command.
const Command = "workload.move.v1"

// RecoveryError is the message of a move operation that stopped before completion. RecoverStale
// writes it when it fails a move without volume data.
const RecoveryError = "The move stopped before completion. Check the workload on both servers."

// Request describes one move of a cluster workload.
type Request struct {
	// WorkloadID is the cluster application, database, or stack service to move. It must be
	// placed on SourceID (or on the source server chosen from its placements when SourceID is nil).
	WorkloadID int64
	// SourceID is the server to move from. Nil uses the first server of the workload.
	SourceID *int64
	// TargetID is the destination server of the same cluster. Nil selects a server that can take a
	// deployment and does not run the workload, with the rules of create placement.
	TargetID *int64
	// RequesterID is the user who asked for the move, or nil for an automatic failover.
	RequesterID *int64
	// FailoverSourceID is the offline server of an automatic failover (decision 0039). When set,
	// the move is a recovery move: no source command runs, no volume data is copied, and the old
	// container goes away when the server comes back, because its set no longer has the workload. The workload must have no volume data.
	FailoverSourceID *int64
	// KeepVolumes copies the volume data to the target before the target starts. A normal move of
	// a workload with volume data requires it. False skips volume data and is allowed only when
	// the workload has no volume data (a recovery move or a stateless failover).
	KeepVolumes bool
}

// Result is the queued move.
type Result struct {
	Operation *models.NodeOperation
	Source    *models.Node
	Target    *models.Node
	// Recovery tells whether the move is a recovery move from an offline source.
	Recovery bool
	// Group holds the stack services that share a volume with the workload and move with it.
	Group []string
}

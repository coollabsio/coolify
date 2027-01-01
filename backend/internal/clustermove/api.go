// Package clustermove ports the move of a v4 application, database or service to a cluster and back (decision 0041):
// the checks before a move, the mapping of the v4 settings to a cluster application, database or stack, the move job
// with its steps and log, the move back, the stop and start of the v4 resource, the domain changes and the purge of
// the stopped v4 resource.
//
// The data copy, the certificates and the forward file of the v4 proxy live in package clustermovedata. This package
// calls clustermovedata; clustermovedata never imports this package.
package clustermove

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/clustermovedata"
	"app/models"
)

// Statuses of a move (models.ClusterMove.Status).
const (
	Running   = "running"
	Failed    = "failed"
	Completed = "completed"
	MovedBack = "moved_back"
	Purged    = "purged"
)

// KeepDays is the number of days that the stopped v4 resource stays after a move.
const KeepDays = models.ClusterMoveKeepDays

// MaxKeepDays is the most days that the v4 resource stays while the v4 proxy still forwards domains.
const MaxKeepDays = models.ClusterMoveMaxKeepDays

// DeleteWarningDays and CertificateWarningDays are the days before the delete and before the copied certificates
// expire that the team gets a notification.
const (
	DeleteWarningDays      = 2
	CertificateWarningDays = 14
)

// VolumeImport is the Sentinel command that writes exported volume data into a cluster volume.
const VolumeImport = "volume.import.v1"

// DataPairs gives the v4 volume and directory data sources of a move and the cluster volumes that receive them.
// It is the input of clustermovedata.CopyVolumes. A stack volume that two services share appears once.
func DataPairsFrom(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove) ([]clustermovedata.VolumePair, error) {
	return DataPairs(ctx, s, move)
}

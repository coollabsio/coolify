package nodes

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodebackup"
	"app/internal/phptime"
	"app/internal/workload"
	"app/models"
)

func init() {
	live.Register("DeleteExpiredNodeVolumeCopiesJob", volumeCopiesJob, live.Options{
		Tries: 1, Timeout: 15 * time.Minute, Unique: &live.Unique{},
	})
}

// volumeCopiesJob is DeleteExpiredNodeVolumeCopiesJob::handle(). It deletes retained volume copies after their
// retention, but keeps a copy while its Node or the Node of the live volume is not reachable.
func volumeCopiesJob(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	var last int64
	first := true
	for {
		condition := "state='retained' AND delete_after <= $1"
		args := []any{phptime.DateTime(d.Now())}
		if !first {
			condition += " AND id>$2"
			args = append(args, last)
		}
		copies, err := models.List[models.NodeVolumeCopy](d.Write.Context(ctx), "id LIMIT 100", condition, args...)
		if err != nil {
			return err
		}
		if len(copies) == 0 {
			return nil
		}
		first = false
		last = copies[len(copies)-1].ID
		for _, copy := range copies {
			if err := volumeCopiesDelete(ctx, d, copy); err != nil {
				log.Printf("nodes: cannot delete retained volume copy %s: %v", copy.UUID, err)
			}
		}
	}
}

func volumeCopiesDelete(ctx context.Context, d *live.Deps, copy *models.NodeVolumeCopy) error {
	read := d.Write.Context(ctx)
	volume, err := models.First[models.NodeVolume](read, "", "id=$1", copy.NodeVolumeID)
	if err != nil {
		return err
	}
	if volume == nil || volume.NodeID == nil {
		return nil
	}
	copyNode, err := models.First[models.Node](read, "", "id=$1", copy.NodeID)
	if err != nil {
		return err
	}
	volumeNode, err := models.First[models.Node](read, "", "id=$1", *volume.NodeID)
	if err != nil {
		return err
	}
	if !volumeCopiesReachable(copyNode) || !volumeCopiesReachable(volumeNode) {
		return nil
	}
	if volumeCopiesLive(volume, copy) {
		workloadID, found, err := volumeCopiesWorkloadID(read, volume)
		if err != nil || !found {
			return err
		}
		return volumeCopiesCall(ctx, d, workloadID, copy.UUID)
	}
	active, err := nodebackup.HasActiveMove(read, volume)
	if err != nil || active {
		return err
	}
	workloadID, found, err := volumeCopiesWorkloadID(read, volume)
	if err != nil || !found {
		return err
	}
	return volumeCopiesCall(ctx, d, workloadID, copy.UUID)
}

// volumeCopiesCall deletes one copy through workload.DeleteVolumeCopy.
func volumeCopiesCall(ctx context.Context, d *live.Deps, workloadID int64, uuid string) error {
	_, err := workload.DeleteVolumeCopy(ctx, d.Write, clusternode.Link(), workloadID, uuid)
	return err
}

func volumeCopiesReachable(node *models.Node) bool {
	return node != nil && node.IsUsable && node.IsReachable
}

func volumeCopiesLive(volume *models.NodeVolume, copy *models.NodeVolumeCopy) bool {
	return volume.NodeID != nil && *volume.NodeID == copy.NodeID && volumeCopiesCopyName(volume, copy) == volumeCopiesPodmanName(volume)
}

func volumeCopiesPodmanName(volume *models.NodeVolume) string { return "coolify-vol-" + volume.UUID }

func volumeCopiesCopyName(volume *models.NodeVolume, copy *models.NodeVolumeCopy) string {
	if copy.PodmanName != nil && *copy.PodmanName != "" {
		return *copy.PodmanName
	}
	return volumeCopiesPodmanName(volume)
}

// volumeCopiesWorkloadID returns a workload that uses the volume, which workload.DeleteVolumeCopy needs. When no
// such workload exists, the copy stays; PHP deletes it, but Go has no function for a copy without a workload.
func volumeCopiesWorkloadID(ctx context.Context, volume *models.NodeVolume) (int64, bool, error) {
	if volume.NodeStackID != nil {
		workloads, err := models.List[models.NodeWorkload](ctx, "id",
			"id IN (SELECT node_workload_id FROM node_volume_mounts WHERE node_volume_id=$1)", volume.ID)
		if err != nil || len(workloads) == 0 {
			return 0, false, err
		}
		return workloads[0].ID, true, nil
	}
	if volume.NodeWorkloadID == nil {
		return 0, false, nil
	}
	owner, err := models.First[models.NodeWorkload](ctx, "", "id=$1", *volume.NodeWorkloadID)
	if err != nil || owner == nil {
		return 0, false, err
	}
	return owner.ID, true, nil
}

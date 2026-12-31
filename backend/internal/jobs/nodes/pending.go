package nodes

import (
	"time"

	"app/internal/live"
)

// registerPending registers the jobs that nothing queues yet. Call it from an init function in the change that adds their classes to
// GoHandoff, to queues.json and to the scheduler.
func registerPending() {
	live.Register("NotifyNodeHealthJob", nodeHealthJob, live.Options{Tries: 1, Timeout: time.Minute, Unique: &live.Unique{For: 2 * time.Minute}})
	live.Register("NotifyNodeWorkloadStoppedJob", nodeStoppedWorkloadJob, live.Options{Tries: 1, Wait: 2 * time.Minute})
	live.Register("DeleteExpiredNodeVolumeCopiesJob", volumeCopiesJob, live.Options{
		Tries: 1, Timeout: 15 * time.Minute, Unique: &live.Unique{},
	})
	live.Register("UpdateNodePreviewCommentJob", updatePreviewComment, live.Options{Tries: 1})
	live.Register("DeleteNodePreviewCommentJob", deletePreviewComment, live.Options{Tries: 3})
	live.Register("RemoveClosedNodePreviewsJob", removeClosedPreviews, live.Options{Tries: 1, Timeout: 10 * time.Minute})
}

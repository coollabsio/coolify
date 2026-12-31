package nodes

import (
	"time"

	"app/internal/live"
)

// registerPending registers the jobs that nothing queues yet. Call it from an init function in the change that adds their classes to
// GoHandoff, to queues.json and to the scheduler.
func registerPending() {
	live.Register("UpdateNodePreviewCommentJob", updatePreviewComment, live.Options{Tries: 1})
	live.Register("DeleteNodePreviewCommentJob", deletePreviewComment, live.Options{Tries: 3})
	live.Register("RemoveClosedNodePreviewsJob", removeClosedPreviews, live.Options{Tries: 1, Timeout: 10 * time.Minute})
}

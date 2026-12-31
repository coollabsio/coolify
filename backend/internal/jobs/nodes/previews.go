package nodes

import (
	"context"
	"encoding/json"
	"time"

	"app/internal/live"
	"app/internal/nodepreview"
)

func init() {
	live.Register("UpdateNodePreviewCommentJob", updatePreviewComment, live.Options{Tries: 1})
	live.Register("DeleteNodePreviewCommentJob", deletePreviewComment, live.Options{Tries: 3})
	live.Register("RemoveClosedNodePreviewsJob", removeClosedPreviews, live.Options{Tries: 1, Timeout: 10 * time.Minute})
}

type updatePreviewCommentArgs struct {
	PreviewID    int64   `json:"previewId"`
	BuildID      int64   `json:"buildId"`
	PostedStatus *string `json:"postedStatus"`
	Check        int     `json:"check"`
}

type deletePreviewCommentArgs struct {
	GithubAppID int64  `json:"githubAppId"`
	Repository  string `json:"repository"`
	CommentID   int64  `json:"commentId"`
}

func updatePreviewComment(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args updatePreviewCommentArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return nodepreview.UpdatePreviewComment(ctx, d, args.PreviewID, args.BuildID, args.PostedStatus, args.Check)
}

func deletePreviewComment(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args deletePreviewCommentArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return nodepreview.DeletePreviewComment(ctx, d, args.GithubAppID, args.Repository, args.CommentID)
}

func removeClosedPreviews(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	return nodepreview.RemoveClosedPreviews(ctx, d)
}

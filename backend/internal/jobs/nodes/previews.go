package nodes

import (
	"context"
	"encoding/json"

	"app/internal/live"
	"app/internal/nodepreview"
)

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

func removeClosedPreviews(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	if len(raw) > 0 && string(raw) != "null" && string(raw) != "[]" && string(raw) != "{}" {
		var ignored map[string]any
		if err := json.Unmarshal(raw, &ignored); err != nil {
			return err
		}
	}
	return nodepreview.RemoveClosedPreviews(ctx, d)
}

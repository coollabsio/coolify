package configlinks

import (
	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/projectconfig"
	"app/models"
)

// Release is ConfigLinks::release().
func Release(c *apiwrite.Call, link *projectconfig.Link, revision *models.EnvironmentConfigRevision) error {
	if revision.Status != projectconfig.Applying {
		return nil
	}
	name, err := models.Value[models.User, string](c.Ctx, "name", "id=$1", c.P.UserID)
	if err != nil {
		return err
	}
	return link.Fail(c.Unit, revision, "Released by "+name+".")
}

// Removed are the keys of the resources that the plan of a revision removes.
func Removed(revision *models.EnvironmentConfigRevision) (keys []string) {
	plan, _ := revision.Plan.Decode().(*apiwrite.Map)
	if plan == nil {
		return nil
	}
	changes, _ := plan.Get("changes").([]any)
	for _, change := range changes {
		if change, ok := change.(*apiwrite.Map); ok && change.Get("kind") == "remove" {
			keys = append(keys, apiwrite.String(change.Get("key")))
		}
	}
	return keys
}

// Approve is ConfigLinks::approve() for a revision that waits for approval. deleteData has keys of Removed.
func Approve(c *apiwrite.Call, revision *models.EnvironmentConfigRevision, deleteData []any) error {
	if err := models.Update(c.Ctx, revision, apiwrite.M("status", projectconfig.Planned, "approved_by", c.P.UserID, "approved_at", c.Now(), "delete_data", deleteData)); err != nil {
		return err
	}
	projectconfig.QueueApply(c.Unit, revision)
	return nil
}

// Retry is ConfigLinks::retry(). It returns the new revision.
func Retry(c *apiwrite.Call, link *projectconfig.Link, revision *models.EnvironmentConfigRevision) (*models.EnvironmentConfigRevision, error) {
	return Record(c, link, projectconfig.File{Raw: revision.FileContents.Text(c.Crypt), Trigger: "retry", Commit: phpvalue.Nullable(revision.CommitSha), Held: projectconfig.HeldOf(revision)})
}

// Record plans a file, and queues its apply when the plan is safe.
func Record(c *apiwrite.Call, link *projectconfig.Link, f projectconfig.File) (*models.EnvironmentConfigRevision, error) {
	revision, err := projectconfig.ForActor(c, link).Record(f)
	if err != nil {
		return nil, err
	}
	return revision, link.Settle(c.Unit, revision)
}

package configlinks

import (
	"app/internal/apiwrite"
	"app/internal/projectconfig"
)

// Release is ConfigLinks::release().
func Release(c *apiwrite.Call, link *projectconfig.Link, revision *apiwrite.Record) error {
	if revision.Raw("status") != projectconfig.Applying {
		return nil
	}
	var name string
	if err := c.Tx.QueryRowContext(c.Ctx, "SELECT name FROM users WHERE id=$1", c.P.UserID).Scan(&name); err != nil {
		return err
	}
	return link.Fail(c.Unit, revision, "Released by "+name+".")
}

// Removed are the keys of the resources that the plan of a revision removes.
func Removed(revision *apiwrite.Record) (keys []string) {
	plan, _ := revision.Get("plan").(*apiwrite.Map)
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
func Approve(c *apiwrite.Call, revision *apiwrite.Record, deleteData []any) error {
	if err := revision.Fill(apiwrite.M("status", projectconfig.Planned, "approved_by", c.P.UserID, "approved_at", c.Now(), "delete_data", deleteData)); err != nil {
		return err
	}
	if err := c.Save(revision); err != nil {
		return err
	}
	projectconfig.QueueApply(c.Unit, revision)
	return nil
}

// Retry is ConfigLinks::retry(). It returns the new revision.
func Retry(c *apiwrite.Call, link *projectconfig.Link, revision *apiwrite.Record) (*apiwrite.Record, error) {
	return Record(c, link, projectconfig.File{Raw: revision.Text("file_contents"), Trigger: "retry", Commit: revision.Raw("commit_sha"), Held: projectconfig.HeldOf(revision)})
}

// Record plans a file, and queues its apply when the plan is safe.
func Record(c *apiwrite.Call, link *projectconfig.Link, f projectconfig.File) (*apiwrite.Record, error) {
	revision, err := projectconfig.ForActor(c, link).Record(f)
	if err != nil {
		return nil, err
	}
	return revision, link.Settle(c.Unit, revision)
}

package clusterapplications

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/workload"
)

var (
	Stop    = changing("Stop", "stop", findID, workload.Stop)
	Restart = changing("Restart", "restart", findID, workload.Restart)
)

func findID(c *apiwrite.Call) (int64, string, error) {
	found, err := find(c, clusternode.Deploy)
	if err != nil {
		return 0, "", err
	}
	return found.ID, found.Name, nil
}

func changing(title, action string, find func(*apiwrite.Call) (int64, string, error),
	run func(context.Context, *apiwrite.Service, int64, *int64) (*workload.Changed, error)) func(*apiwrite.Call) (*apiwrite.Response, error) {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		id, name, err := find(c)
		if err != nil {
			return nil, err
		}
		if err := c.Commit(); err != nil {
			return nil, err
		}
		changed, err := run(c.Ctx, c.Acting(), id, &c.P.UserID)
		if err != nil {
			return nil, answer(err)
		}
		operations, failures := []string{}, append([]string{}, changed.Failures...)
		for _, operation := range changed.Operations {
			operations = append(operations, operation.UUID)
		}
		status, message := 200, title+" of "+name+" queued."
		switch {
		case len(operations) == 0:
			status, message = 400, "No server accepted the "+action+"."
		case len(failures) > 0:
			message += " Some servers refused it."
		}
		return apiwrite.JSON(status, apiwrite.M("message", message, "deployment_uuids", operations, "failures", failures))
	}
}

// Delete removes the containers from each server and then deletes the application, in the background.
func Delete(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Delete)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if err := workload.QueueDelete(c.Unit, found, c.P.UserID, false, in.Boolean("delete_volumes", true)); err != nil {
		return nil, answer(err)
	}
	if err := c.Audit("api.cluster.workload_deleted", apiwrite.M("team_id", found.TeamID, "workload_uuid", found.UUID, "workload_name", found.Name)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("message", kindOf(c).label+" deletion request queued."))
}

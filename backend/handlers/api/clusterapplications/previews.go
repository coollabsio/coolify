package clusterapplications

import (
	"net/http"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodenetwork"
	"app/internal/nodepreview"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
)

// Previews lists the preview deployments of a cluster application, one for each pull request.
func Previews(c *apiwrite.Call) (*apiwrite.Response, error) {
	parent, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	previews, err := models.List[models.NodeWorkload](c.Ctx, "pull_request_id", "preview_of_id=$1", parent.ID)
	if err != nil {
		return nil, err
	}
	statuses, err := workload.Statuses(c.Unit, previews...)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, preview := range previews {
		domains := []string{}
		for _, route := range nodenetwork.Routes(preview) {
			domains = append(domains, route.URL())
		}
		number := int64(0)
		if preview.PullRequestID != nil {
			number = *preview.PullRequestID
		}
		list = append(list, apiwrite.M(
			"uuid", preview.UUID,
			"pull_request_id", number,
			"pull_request_url", phpvalue.Nullable(preview.PullRequestURL),
			"pull_request_from_fork", preview.PullRequestFromFork,
			"status", statuses[preview.ID],
			"removing", preview.DesiredState == "removed",
			"domains", domains,
		))
	}
	return apiwrite.JSON(200, list)
}

// DeployPreview builds and deploys the preview of a pull request, like Deploy on the Previews page.
func DeployPreview(c *apiwrite.Call) (*apiwrite.Response, error) {
	if !c.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(http.StatusForbidden, "Missing required permissions: deploy")
	}
	if enabled, err := clusternode.Enabled(c.Ctx); err != nil {
		return nil, err
	} else if !enabled {
		return nil, apiwrite.FailMessage(http.StatusNotFound, "Not found.")
	}
	parent, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if err := validate(in, []string{"pull_request_id"}, apiwrite.F("pull_request_id", "required|integer|min:1|max:2147483647")); err != nil {
		return nil, err
	}
	number := apiwrite.Int(in.Get("pull_request_id"))
	ref, err := nodepreview.ManualRef(parent, number)
	if err != nil {
		return nil, answer(err)
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	result, err := nodepreview.Deploy(c.Ctx, c.Acting(), parent, nodepreview.DeployOptions{
		PullRequestID: number, Ref: ref, Actor: c.P, Requester: &c.P.UserID,
	})
	if err != nil {
		return nil, answer(err)
	}
	message := "A build of pull request #" + strconv.FormatInt(number, 10) + " is already running."
	if result.BuildCreated {
		message = "Preview build of pull request #" + strconv.FormatInt(number, 10) + " queued."
	}
	var domainError any
	if result.DomainError != nil {
		domainError = *result.DomainError
	}
	return apiwrite.JSON(200, apiwrite.M("message", message, "build_uuid", result.Build.UUID, "domain_error", domainError))
}

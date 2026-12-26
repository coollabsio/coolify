package main

import (
	"app/handlers/api/applications"
	"app/handlers/api/deployments"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		const app = "/api/v1/applications/{uuid}"
		a.handleWrite(routes, "POST "+app+"/start", applications.Start)
		a.handleWrite(routes, "POST "+app+"/restart", applications.Restart)
		a.handleWrite(routes, "POST "+app+"/stop", applications.Stop)
		a.handleWrite(routes, "POST "+app+"/rollback", applications.Rollback)
		a.handleWrite(routes, "GET "+app+"/rollback-images", applications.RollbackImages)
		a.handleWrite(routes, "POST "+app+"/destinations", applications.AddDestination)
		a.handleWrite(routes, "DELETE "+app+"/destinations/{destination_uuid}", applications.RemoveDestination)
		a.handleWrite(routes, "POST "+app+"/destinations/{destination_uuid}/deploy", applications.DeployDestination)
		a.handleWrite(routes, "POST "+app+"/previews", applications.CreatePreview)
		a.handleWrite(routes, "PATCH "+app+"/previews/{pull_request_id}", applications.UpdatePreview)
		a.handleWrite(routes, "DELETE "+app+"/previews/{pull_request_id}", applications.DeletePreview)
		a.handleWrite(routes, "POST "+app+"/previews/{pull_request_id}/approve", applications.ApprovePreview)
		a.handleWrite(routes, "GET "+app+"/logs", applications.Logs)
		a.handleWrite(routes, "GET "+app+"/previews/{pull_request_id}/logs", applications.PreviewLogs)
		a.handleTerminal(routes, "POST "+app+"/exec", applications.Exec)
		a.handleWrite(routes, "POST /api/v1/deploy", deployments.Deploy)
		a.handleWrite(routes, "POST /api/v1/deployments/{uuid}/cancel", deployments.Cancel)
	})
}

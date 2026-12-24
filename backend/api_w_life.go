package main

import (
	"app/internal/apiwritelife"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		const app = "/api/v1/applications/{uuid}"
		a.handleWrite(routes, "POST "+app+"/start", apiwritelife.Start)
		a.handleWrite(routes, "POST "+app+"/restart", apiwritelife.Restart)
		a.handleWrite(routes, "POST "+app+"/stop", apiwritelife.Stop)
		a.handleWrite(routes, "POST "+app+"/rollback", apiwritelife.Rollback)
		a.handleWrite(routes, "GET "+app+"/rollback-images", apiwritelife.RollbackImages)
		a.handleWrite(routes, "POST "+app+"/destinations", apiwritelife.AddDestination)
		a.handleWrite(routes, "DELETE "+app+"/destinations/{destination_uuid}", apiwritelife.RemoveDestination)
		a.handleWrite(routes, "POST "+app+"/destinations/{destination_uuid}/deploy", apiwritelife.DeployDestination)
		a.handleWrite(routes, "POST "+app+"/previews", apiwritelife.CreatePreview)
		a.handleWrite(routes, "PATCH "+app+"/previews/{pull_request_id}", apiwritelife.UpdatePreview)
		a.handleWrite(routes, "DELETE "+app+"/previews/{pull_request_id}", apiwritelife.DeletePreview)
		a.handleWrite(routes, "POST "+app+"/previews/{pull_request_id}/approve", apiwritelife.ApprovePreview)
		a.handleWrite(routes, "GET "+app+"/logs", apiwritelife.Logs)
		a.handleWrite(routes, "GET "+app+"/previews/{pull_request_id}/logs", apiwritelife.PreviewLogs)
		a.handleTerminal(routes, "POST "+app+"/exec", apiwritelife.Exec)
		a.handleWrite(routes, "POST /api/v1/deploy", apiwritelife.Deploy)
		a.handleWrite(routes, "POST /api/v1/deployments/{uuid}/cancel", apiwritelife.Cancel)
	})
}

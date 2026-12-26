// Package routes lists the routes of the API, the webhooks, the MCP server and the web pages, with the handler of each.
package routes

import "app/internal/api"

// API registers the REST API below /api/v1. The method of the router says which checks and which setting a route has.
func API(r *api.Router) {
	applicationRoutes(r)
	auditRoutes(r)
	cloudProviderRoutes(r)
	configRoutes(r)
	credentialRoutes(r)
	databaseRoutes(r)
	deploymentRoutes(r)
	destinationRoutes(r)
	dnsRoutes(r)
	exportRoutes(r)
	metricRoutes(r)
	projectRoutes(r)
	resourceRoutes(r)
	secretRoutes(r)
	serverRoutes(r)
	serviceRoutes(r)
	storageRoutes(r)
	systemRoutes(r)
	tagRoutes(r)
	taskRoutes(r)
	teamRoutes(r)
	variableRoutes(r)
	vulnerabilityRoutes(r)
	workerRoutes(r)
}

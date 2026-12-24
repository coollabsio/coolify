package apiwriteservices

import "app/internal/apiwrite"

// Run is StartService::run() with its options. It commits the open transaction and returns the ID of the activity.
func Run(c *apiwrite.Call, service *apiwrite.Record, pull, stopFirst bool) (int64, error) {
	return run(c, service, pull, stopFirst)
}

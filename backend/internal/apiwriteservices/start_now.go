package apiwriteservices

import "app/internal/apiwrite"

// StartNow is StartService::run() with pullLatestImages, for POST /deploy. It
// commits the open transaction and returns the ID of the activity.
func StartNow(c *apiwrite.Call, service *apiwrite.Record) (int64, error) {
	return run(c, service, true, false)
}

// Package events publishes deployment refresh hints without log content.
package events

import (
	"errors"
	"regexp"
	"strconv"

	"github.com/pusher/pusher-http-go/v5"
)

var deploymentID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// BroadcastStatusChanged mirrors ApplicationDeploymentQueue::broadcastStatusChanged.
// The caller supplies the application's team and a trusted Reverb client.
// Delivery errors are diagnostic only. Never replay a deployment for a lost hint.
func BroadcastStatusChanged(client *pusher.Client, teamID *int64, uuid string) error {
	const prefix = "private-deployment."
	if client == nil || client.Host == "" || client.HTTPClient == nil {
		return errors.New("missing Reverb client configuration")
	}
	if !deploymentID.MatchString(uuid) || len(prefix)+len(uuid) > 200 || (teamID != nil && *teamID < 0) {
		return errors.New("invalid deployment identity")
	}

	// Do not return SDK errors containing a signed URL or a server response.
	var failure error
	if teamID != nil {
		channel := "private-team." + strconv.FormatInt(*teamID, 10)
		if err := client.Trigger(channel, `App\Events\DeploymentQueueChanged`, []string{}); err != nil {
			failure = errors.New("deployment queue refresh failed")
		}
	}
	if err := client.Trigger(prefix+uuid, `App\Events\DeploymentLogUpdated`, []string{}); err != nil {
		failure = errors.Join(failure, errors.New("deployment log refresh failed"))
	}
	return failure
}

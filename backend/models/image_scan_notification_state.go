package models

import "time"

// ImageScanNotificationState is a row of image_scan_notification_states.
type ImageScanNotificationState struct {
	ID                        int64      `db:"id" json:"id"`
	ResourceType              string     `db:"resource_type" json:"resource_type"`
	ResourceID                int64      `db:"resource_id" json:"resource_id"`
	TeamID                    int64      `db:"team_id" json:"team_id"`
	NotifiedIDs               *JSON      `db:"notified_ids" json:"notified_ids"`
	NotifiedCandidates        *JSON      `db:"notified_candidates" json:"notified_candidates"`
	DigestIDs                 *JSON      `db:"digest_ids" json:"digest_ids"`
	IsBaseline                bool       `db:"is_baseline" json:"is_baseline"`
	CheckReported             bool       `db:"check_reported" json:"check_reported"`
	HeldDigests               int64      `db:"held_digests" json:"held_digests"`
	BaselineDeploymentQueueID *int64     `db:"baseline_deployment_queue_id" json:"baseline_deployment_queue_id"`
	CreatedAt                 *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                 *time.Time `db:"updated_at" json:"updated_at"`
}

func (ImageScanNotificationState) TableName() string  { return "image_scan_notification_states" }
func (ImageScanNotificationState) RecordKind() string { return "image_scan_notification_state" }

package models

import "time"

// NotificationThrottle is a row of notification_throttles.
type NotificationThrottle struct {
	ID             int64     `db:"id" json:"id"`
	NotifiableType string    `db:"notifiable_type" json:"notifiable_type"`
	NotifiableID   int64     `db:"notifiable_id" json:"notifiable_id"`
	Notification   string    `db:"notification" json:"notification"`
	SentAt         time.Time `db:"sent_at" json:"sent_at"`
}

func (NotificationThrottle) TableName() string  { return "notification_throttles" }
func (NotificationThrottle) RecordKind() string { return "notification_throttle" }

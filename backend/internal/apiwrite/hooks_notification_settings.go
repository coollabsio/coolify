package apiwrite

import "slices"

func init() {
	// TracksDeliveryFailures::bootTracksDeliveryFailures()
	for _, channel := range []string{"discord", "email", "gotify", "pushover", "slack", "telegram", "webhook"} {
		RegisterHook(channel+"_notification_settings", "saving", func(_ *Unit, rec *Record) error {
			if rec.Exists && slices.ContainsFunc(rec.Dirty(), func(field string) bool { return field != "failure_count" }) {
				return rec.Set("failure_count", int64(0))
			}
			return nil
		})
	}
}

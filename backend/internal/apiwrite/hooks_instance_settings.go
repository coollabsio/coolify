package apiwrite

import (
	"errors"
	"slices"
)

func init() {
	// InstanceSettings::booted(). Go reads the settings again for each request, so
	// it has no once() cache to flush.
	RegisterHook("instance_settings", "updated", func(_ *Unit, rec *Record) error {
		if slices.ContainsFunc(rec.Changed, func(field string) bool {
			return field == "fqdn" || field == "public_ipv4" || field == "public_ipv6"
		}) {
			return errors.New("ServerSetting::followInstanceUrlChange() is not ported")
		}
		return nil
	})
}

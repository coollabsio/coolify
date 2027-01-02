package apiwrite

import "slices"

func init() {
	// InstanceSettings::booted(). Go reads the settings again for each request, so
	// it has no once() cache to flush.
	RegisterHook("instance_settings", "creating", func(_ *Unit, rec *Record) error {
		if !Blank(rec.Raw("auto_update_frequency")) {
			return nil
		}
		return rec.Set("auto_update_frequency", RandomAutoUpdateFrequency())
	})
	RegisterHook("instance_settings", "created", func(*Unit, *Record) error { return nil }) // Once::flush()
	RegisterHook("instance_settings", "updated", func(u *Unit, rec *Record) error {
		if !slices.ContainsFunc(rec.Changed, func(field string) bool {
			return field == "fqdn" || field == "public_ipv4" || field == "public_ipv6"
		}) {
			return nil
		}
		return u.FollowInstanceURLChange(
			InstanceSentinelURL(rec.OriginalRaw("fqdn"), rec.OriginalRaw("public_ipv4"), rec.OriginalRaw("public_ipv6")),
			InstanceSentinelURL(rec.Raw("fqdn"), rec.Raw("public_ipv4"), rec.Raw("public_ipv6")),
		)
	})
}

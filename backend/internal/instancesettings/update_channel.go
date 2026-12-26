package instancesettings

import (
	"slices"

	"app/internal/apiwrite"
)

// SwitchChannel is InstanceSettings::switchUpdateChannel(): after a switch to a more stable channel, the instance keeps the
// updates of the channel it left until the stable release of its version is out.
func SwitchChannel(settings *apiwrite.Record, channel string) error {
	channels := []string{"stable", "preview", "nightly"}
	rank := func(name any) int {
		text, _ := name.(string)
		return slices.Index(channels, text)
	}
	from := settings.Original("update_channel")
	if err := settings.Set("update_channel", channel); err != nil || from == channel {
		return err
	}
	followed := settings.Original("previous_update_channel")
	previous := from
	switch {
	case rank(from) < 0 || rank(channel) < 0 || rank(channel) >= rank(from):
		previous = nil
	case rank(followed) > rank(from):
		previous = followed
	}
	return settings.Set("previous_update_channel", previous)
}

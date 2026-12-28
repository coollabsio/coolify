package instancesettings

import (
	"cmp"
	"regexp"
	"slices"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

var (
	updateChannels = []string{"stable", "preview", "nightly"}
	releaseStart   = regexp.MustCompile(`^\d+\.\d+\.\d+`)
)

// NewestChannel is newest_update_channel(). published gives the Coolify version of a channel in versions.json.
func NewestChannel(published func(channel string) string, follow, previous, running string) string {
	follows, until := max(0, slices.Index(updateChannels, follow)), -1
	if previous != "" {
		until = max(0, slices.Index(updateChannels, previous))
	}
	release := cmp.Or(releaseStart.FindString(running), running)
	newest := "stable"
	for rank, channel := range updateChannels {
		version := published(channel)
		if version == "" || phpvalue.CompareVersions(version, published(newest)) <= 0 {
			continue
		}
		if rank <= follows || rank <= until && phpvalue.CompareVersions(version, release) < 0 {
			newest = channel
		}
	}
	return newest
}

// SwitchChannel is InstanceSettings::switchUpdateChannel(): after a switch to a more stable channel, the instance keeps the
// updates of the channel it left until the stable release of its version is out.
func SwitchChannel(settings *apiwrite.Record, channel string) error {
	rank := func(name any) int {
		text, _ := name.(string)
		return slices.Index(updateChannels, text)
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

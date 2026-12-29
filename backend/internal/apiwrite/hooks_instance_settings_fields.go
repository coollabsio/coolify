package apiwrite

import (
	"fmt"
	"math/rand/v2"

	"app/internal/compose/php"
)

func init() {
	cron := func(_ *Unit, _ *Record, value any) (any, error) {
		if value == nil {
			return nil, nil
		}
		return TranslateCron(String(value)), nil
	}
	for _, field := range []string{"auto_update_frequency", "update_check_frequency"} {
		RegisterMutator("instance_settings", field, cron)
		RegisterAccessor("instance_settings", field, cron)
	}
	RegisterMutator("instance_settings", "fqdn", func(_ *Unit, _ *Record, value any) (any, error) {
		if !Bool(value) {
			return nil, nil
		}
		url, err := php.NewURL(String(value))
		if err != nil {
			return nil, err
		}
		return url.Scheme + "://" + url.Host, nil
	})
}

// RandomAutoUpdateFrequency is InstanceSettings::randomAutoUpdateFrequency(): daily at a random minute after midnight.
func RandomAutoUpdateFrequency() string { return fmt.Sprintf("%d 0 * * *", rand.IntN(60)) }

// Timezones are the names that Timezone accepts, sorted.
func Timezones() []string { return timezones() }

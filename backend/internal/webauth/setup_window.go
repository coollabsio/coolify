package webauth

import (
	"context"
	"strings"
	"time"

	"app/internal/phpserialize"
	"app/internal/remote"
)

const setupWindowMinutes = 10

// OpenSetupWindow lets the first person register for ten minutes after a start. The caller checks that no user exists. With
// ROOT_USER_EMAIL and ROOT_USER_PASSWORD only the seeder creates the root user, so the window stays closed.
func OpenSetupWindow(ctx context.Context, cache remote.RedisCache, now time.Time) error {
	if predefinedRoot() {
		return nil
	}
	return cache.PutValue(ctx, setupWindowKey, phpserialize.Number(now.Add(setupWindowMinutes*time.Minute).Unix()), 0)
}

func predefinedRoot() bool {
	given := func(name string) bool {
		value := Setting(name, "")
		return value != "" && value != "0" && !strings.EqualFold(value, "false")
	}
	return given("ROOT_USER_EMAIL") && given("ROOT_USER_PASSWORD")
}

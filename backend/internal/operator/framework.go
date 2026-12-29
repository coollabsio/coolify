package operator

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/downtime"
	"app/internal/instancesettings"
	"app/internal/live"

	"go.laravel.com/str"
)

func init() {
	add(Command{Name: "app:update-channel", Input: "{channel : stable, preview or nightly}", Help: "Switch the update channel of the instance, as the update page does", Run: updateChannel})
	add(Command{Name: "down", Input: `{--redirect= : The path that users should be redirected to} {--retry= : The number of seconds after which the request may be retried}
 {--refresh= : The number of seconds after which the browser may refresh} {--secret= : The secret phrase that may be used to bypass maintenance mode} {--with-secret : Generate a random secret phrase} {--status=503 : The status code}`,
		Help: "Put the application into maintenance / demo mode", Run: down})
	add(Command{Name: "up", Help: "Bring the application out of maintenance mode", Run: up})
	add(Command{Name: "cache:clear", Help: "Flush the application cache", Run: func(c *Console) error {
		if err := c.clearCache(); err != nil {
			return err
		}
		c.Line("Application cache cleared successfully.")
		return nil
	}})
	add(Command{Name: "optimize:clear", Help: "Remove the cached bootstrap files and the application cache", Run: func(c *Console) error {
		if err := c.clearCache(); err != nil {
			return err
		}
		c.Line("Application cache cleared. Coolify has no other cached files.")
		return nil
	}})
	for _, name := range []string{"optimize", "config:cache", "config:clear", "route:cache", "route:clear", "view:cache", "view:clear", "event:cache", "event:clear", "clear-compiled", "package:discover"} {
		add(Command{Name: name, Input: "{--force}", Offline: true, Help: "Does nothing: Coolify reads its settings at each start and has no such cache", Run: func(c *Console) error {
			c.Line("Nothing to do. Coolify reads its settings at each start. Restart the container to use a changed .env.")
			return nil
		}})
	}
	for _, name := range []string{"tinker", "db", "serve"} {
		add(Command{Name: name, Input: "{include?*} {--execute=}", Offline: true, Help: "Not available: it runs PHP code", Run: func(c *Console) error {
			return c.Fail("This installation has no PHP, so it cannot run %s. Use the API, or open the database: psql in the coolify-db container, or sqlite3 with a copy from db:dump. To reset the two-factor authentication of an account, run user:reset-2fa.", name)
		}})
	}
}

func updateChannel(c *Console) error {
	channel := c.Text("channel")
	switch channel {
	case "stable", "preview", "nightly":
	default:
		return c.Fail("%s is not an update channel, expected stable, preview or nightly", channel)
	}
	if err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
		settings, err := u.Load("instance_settings", "id=$1", 0)
		if err != nil {
			return err
		}
		if settings == nil {
			return live.ErrMissingModel
		}
		if err := instancesettings.SwitchChannel(settings, channel); err != nil {
			return err
		}
		u.ForgetCache("coolify:versions")
		return u.Save(settings)
	}); err != nil {
		return err
	}
	c.Line("The instance follows the %s channel", channel)
	return nil
}

// clearCache deletes the keys of this instance. PHP empties the whole database of the cache, also when the queues or
// another program use the same one.
func (c *Console) clearCache() error {
	keys := c.Redis.Scan(c, 0, escapeGlob(c.CachePrefix)+"*", 1000).Iterator()
	var batch []string
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := c.Redis.Unlink(c, batch...).Err()
		batch = batch[:0]
		return err
	}
	for keys.Next(c) {
		if batch = append(batch, keys.Val()); len(batch) == 1000 {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return cmpErr(keys.Err(), flush())
}

func escapeGlob(text string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`).Replace(text)
}

func down(c *Console) error {
	redirect := c.Text("redirect")
	if redirect != "" && redirect != "/" {
		redirect = "/" + strings.Trim(redirect, "/")
	}
	mode := downtime.Mode{Redirect: redirect, Retry: c.Text("retry"), Refresh: c.Text("refresh"), Secret: c.Text("secret"), Status: c.Number("status")}
	if c.Flag("with-secret") {
		mode.Secret = str.Random(16)
	}
	if err := downtime.Start(c, c.Redis, c.CachePrefix, mode); err != nil {
		return err
	}
	c.Line("Application is now in maintenance mode.")
	if mode.Secret != "" {
		c.Line("You may bypass maintenance mode via [%s/%s].", strings.TrimRight(config.Get().App.URL, "/"), mode.Secret)
	}
	return nil
}

func up(c *Console) error {
	mode, err := downtime.Read(c, c.Redis, c.CachePrefix)
	if err != nil {
		return err
	}
	if mode == nil {
		c.Line("Application is already up.")
		return nil
	}
	if err := downtime.End(c, c.Redis, c.CachePrefix); err != nil {
		return err
	}
	c.Line("Application is now live.")
	return nil
}

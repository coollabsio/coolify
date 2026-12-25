package operator

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/proxy"
	"app/internal/serverstate"
	"app/internal/webauth"
	"app/internal/websettings"
)

func init() {
	add(Command{Name: "start:seeder", Help: "Create the rows and SSH keys that an installation needs", Run: func(c *Console) error {
		if !on(webauth.Setting("SEEDER_ENABLED", "true")) {
			c.Line("Seeder is disabled on this server.")
			return nil
		}
		c.Line("Seeder is enabled on this server.")
		return seedProduction(c)
	}})
	add(Command{Name: "db:seed", Input: "{class? : The class name of the root seeder} {--class= : The class name of the root seeder} {--database= : The database connection to seed} {--force : Force the operation to run when in production}",
		Help: "Run one of the seeders of an installation: ProductionSeeder or RootUserSeeder", Run: seed})
}

func seed(c *Console) error {
	class := c.Text("class")
	switch class = class[strings.LastIndex(class, `\`)+1:]; class {
	case "ProductionSeeder":
		return seedProduction(c)
	case "RootUserSeeder":
		return seedRootUser(c)
	}
	return c.Fail("This installation has the seeders ProductionSeeder and RootUserSeeder. Name one with --class. The development seeders need the PHP source code.")
}

func seedProduction(c *Console) error {
	if c.Instance.Cloud {
		c.Line("  Running in cloud mode.")
	} else {
		c.Line("  Running in self-hosted mode.")
	}
	if err := c.Write.InTx(c, seedRows); err != nil {
		return err
	}
	if !c.Instance.Cloud {
		if err := c.seedLocalhost(); err != nil {
			return err
		}
	}
	c.savePublicAddresses()
	if err := c.Write.InTx(c, seedProviders); err != nil {
		return err
	}
	if err := c.storeKeys(); err != nil {
		if c.Err() != nil {
			return err
		}
		c.Line("Error: %v", err)
	}
	if err := c.seedSentinel(); err != nil {
		return err
	}
	return seedRootUser(c)
}

// ensure creates a record with the id 0 when the table has none.
func ensure(u *apiwrite.Unit, kind string, fields *apiwrite.Map) error {
	found, err := u.Exists(u.New(kind).Model.Table + " WHERE id=0")
	if err != nil || found {
		return err
	}
	fields.Set("id", int64(0))
	_, err = u.Create(kind, fields)
	return err
}

func seedRows(u *apiwrite.Unit) error {
	if err := ensure(u, "team", apiwrite.M("name", "Root Team", "description", "The root team", "personal_team", true, "show_boarding", true)); err != nil {
		return err
	}
	now := u.Now().UTC().Format("2006-01-02 15:04:05")
	if _, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO team_user(user_id,team_id,role,created_at,updated_at) SELECT 0,0,'owner',$1::timestamp,$1::timestamp
 WHERE EXISTS(SELECT 1 FROM users WHERE id=0) AND NOT EXISTS(SELECT 1 FROM team_user WHERE user_id=0)`, now); err != nil {
		return err
	}
	return cmpErr(
		ensure(u, "instance_settings", apiwrite.M("auto_update_frequency", apiwrite.RandomAutoUpdateFrequency())),
		ensure(u, "github_app", apiwrite.M("name", "Public GitHub", "api_url", "https://api.github.com", "html_url", "https://github.com", "is_public", true, "team_id", 0)),
		ensure(u, "gitlab_app", apiwrite.M("name", "Public GitLab", "api_url", "https://gitlab.com/api/v4", "html_url", "https://gitlab.com", "is_public", true, "team_id", 0)),
	)
}

// seedLocalhost creates the server that Coolify runs on, with the key that the install script made. The next runs start its
// proxy and Sentinel again.
func (c *Console) seedLocalhost() error {
	user := "root"
	err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
		if found, err := u.Exists("private_keys WHERE id=0"); err != nil || found {
			return err
		}
		file, content, ok, err := c.Remote.FindKey("*@host.docker.internal*")
		if err != nil {
			return err
		}
		if !ok {
			c.Line("No SSH key found for the Coolify host machine (localhost).")
			c.Line("Please read the following documentation (point 3) to fix it: https://coolify.io/docs/knowledge-base/server/openssh/")
			c.Line("Your localhost connection won't work until then.")
			return nil
		}
		user, _, _ = strings.Cut(file, "@")
		if _, after, found := strings.Cut(user, "id."); found {
			user = after
		}
		key := u.New("private_key")
		// The install script made this key, so an older type of key must not block the server.
		key.Extra = map[string]any{apiwrite.AllowLegacyKey: true}
		if err := key.Fill(apiwrite.M("id", 0, "team_id", 0, "name", "localhost's key", "description", "The private key for the Coolify host machine (localhost).", "private_key", content)); err != nil {
			return err
		}
		if err := u.Save(key); err != nil {
			return err
		}
		c.Line("SSH key found for the Coolify host machine (localhost).")
		return nil
	})
	if err != nil {
		return err
	}
	created := false
	if err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
		server, err := u.Load("server", "id=0")
		if err != nil {
			return err
		}
		if created = server == nil; created {
			if server, err = u.Create("server", apiwrite.M("id", 0, "name", "localhost", "description", "This is the server where Coolify is running on. Don't delete this!",
				"user", user, "ip", "host.docker.internal", "team_id", 0, "private_key_id", 0,
				"proxy", apiwrite.M("type", proxy.Traefik, "status", "exited", "last_saved_settings", nil, "last_applied_settings", nil))); err != nil {
				return err
			}
		}
		settings, err := u.ServerSettings(server.ID())
		if err != nil {
			return err
		}
		if err := settings.Fill(apiwrite.M("is_reachable", true, "is_usable", true)); err != nil {
			return err
		}
		return u.Save(settings)
	}); err != nil {
		return err
	}
	jobs, err := c.localhostNeeds(created)
	if err != nil {
		return err
	}
	for _, class := range jobs {
		if err := c.pushFor(class, 0); err != nil {
			return err
		}
	}
	return c.Write.InTx(c, func(u *apiwrite.Unit) error {
		return ensure(u, "standalone_docker", apiwrite.M("name", "localhost-coolify", "network", "coolify", "server_id", 0))
	})
}

const startSentinel = `App\Jobs\CheckAndStartSentinelJob`

// localhostNeeds names the jobs that the localhost server needs.
func (c *Console) localhostNeeds(created bool) (jobs []string, err error) {
	const startProxy = `App\Actions\Proxy\StartProxy`
	if created {
		return []string{startProxy, startSentinel}, nil
	}
	if err := c.withProxy(0, func(p *proxy.Proxy) error {
		if start, err := p.ShouldStart(false); err != nil {
			return err
		} else if start {
			jobs = append(jobs, startProxy)
		}
		if p.State.SentinelEnabled() {
			jobs = append(jobs, startSentinel)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return jobs, nil
}

func (c *Console) withProxy(server int64, run func(*proxy.Proxy) error) error {
	return c.Write.InTx(c, func(u *apiwrite.Unit) error {
		record, err := u.Load("server", "id=$1", server)
		if err != nil || record == nil {
			return err
		}
		p, err := proxy.Open(u, record)
		if err != nil {
			return err
		}
		return run(p)
	})
}

// savePublicAddresses is get_public_ips(): it fills the public addresses that are empty. An error does not stop the start.
func (c *Console) savePublicAddresses() {
	columns := []string{"public_ipv4", "public_ipv6"}
	var missing bool
	err := c.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM instance_settings WHERE id=0 AND (btrim(coalesce(public_ipv4,''))='' OR btrim(coalesce(public_ipv6,''))=''))`).Scan(&missing)
	if err == nil && missing {
		found := websettings.PublicAddresses(c)
		err = c.Write.InTx(c, func(u *apiwrite.Unit) error {
			settings, err := u.Load("instance_settings", "id=0")
			if err != nil || settings == nil {
				return err
			}
			for i, column := range columns {
				if found[i] != "" && apiwrite.Blank(settings.Get(column)) {
					if err := settings.Set(column, found[i]); err != nil {
						return err
					}
				}
			}
			return u.Save(settings)
		})
	}
	if err != nil {
		c.Line("Error: %v", err)
	}
}

// providers are the sign-in providers in the order of their rows.
var providers = []string{"azure", "bitbucket", "clerk", "discord", "github", "gitlab", "google", "oidc", "authentik", "infomaniak", "zitadel"}

func seedProviders(u *apiwrite.Unit) error {
	stored, err := u.List("oauth_setting", "id", "true")
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, provider := range stored {
		known[provider.Text("provider")] = true
	}
	// An installation without authentik has the rows of an old release, which started at the id 0. They get new ids.
	if len(stored) > 0 && !known["authentik"] {
		for _, provider := range stored {
			if err := u.Delete(provider); err != nil {
				return err
			}
		}
		for _, provider := range stored {
			if err := u.Save(u.Replicate(provider)); err != nil {
				return err
			}
		}
	}
	for _, provider := range providers {
		if known[provider] {
			continue
		}
		// Only the generic OIDC provider creates users while the registration is off. authentik does not verify emails by default.
		fields := apiwrite.M("provider", provider, "allow_registration", provider == "oidc")
		if provider == "authentik" {
			fields.Set("require_email_verified", false)
		}
		if _, err := u.Create("oauth_setting", fields); err != nil {
			return err
		}
	}
	return nil
}

// storeKeys writes the files of all SSH keys again.
func (c *Console) storeKeys() error {
	return c.Write.InTx(c, func(u *apiwrite.Unit) error {
		keys, err := u.List("private_key", "id", "true")
		if err != nil {
			return err
		}
		if err := c.Remote.ResetKeys(); err != nil {
			return err
		}
		for _, key := range keys {
			content := key.Text("private_key")
			if content == "" {
				c.Line("Error: cannot decrypt the SSH key %s", key.UUID())
			} else if err := c.Remote.StoreKey(key.UUID(), content); err != nil {
				c.Line("Error: %v", err)
			}
		}
		c.Remote.OwnKeys(9999, 0)
		return nil
	})
}

// seedSentinel gives each server a token and an address for Sentinel, and starts it where it is enabled.
func (c *Console) seedSentinel() error {
	servers, err := c.ids(`SELECT id FROM servers WHERE deleted_at IS NULL ORDER BY id`)
	if err != nil {
		return err
	}
	for _, id := range servers {
		if err := c.seedSentinelOf(id); err != nil {
			if c.Err() != nil {
				return err
			}
			c.Line("Error seeding sentinel: %v", err)
		}
	}
	return nil
}

func (c *Console) seedSentinelOf(id int64) error {
	start := false
	if err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
		state, err := serverstate.Load(u.Ctx, u.Tx, id)
		if err != nil {
			return err
		}
		record, err := u.Load("server", "id=$1", id)
		if err != nil || record == nil {
			return err
		}
		settings, err := u.ServerSettings(id)
		if err != nil || settings == nil {
			return err
		}
		if state.SentinelEnabled() {
			if err := settings.Set("is_sentinel_enabled", true); err != nil {
				return err
			}
		}
		if settings.Text("sentinel_token") == "" {
			if err := u.GenerateSentinelToken(settings, record); err != nil {
				return err
			}
		}
		if settings.Text("sentinel_custom_url") == "" {
			address, err := u.SentinelURL(record)
			if err != nil {
				return err
			}
			if err := settings.Set("sentinel_custom_url", address); err != nil {
				return err
			}
		}
		start = state.Functional() && state.SentinelEnabled() && !apiwrite.Blank(settings.Get("sentinel_custom_url"))
		return u.SaveQuietly(settings)
	}); err != nil || !start {
		return err
	}
	return c.pushFor(startSentinel, id)
}

// seedRootUser creates the user that the install script asked for. It prints why it cannot, and the start goes on.
func seedRootUser(c *Console) error {
	exists := false
	if err := c.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM users WHERE id=0)`).Scan(&exists); err != nil {
		return err
	}
	if exists {
		c.Line("\n  INFO  Root user already exists. Skipping creation.\n")
		return nil
	}
	email, password, name := setting("ROOT_USER_EMAIL"), setting("ROOT_USER_PASSWORD"), setting("ROOT_USERNAME")
	if !on(email) || !on(password) {
		return nil
	}
	if !on(name) {
		name = "Root User"
	}
	in := apiwrite.Input{Map: apiwrite.M("email", email, "username", name)}
	var problems []string
	errs := in.Validate(nil, apiwrite.F("email", "required", "email", "max:255"), apiwrite.F("username", "required", "string", "min:3", "max:255", `regex:/^[\w\s-]+$/`))
	errs.All(func(_, message string) { problems = append(problems, message) })
	if problems = append(problems, webauth.WeakPassword(c, c.HTTP, "password", password, true)...); len(problems) > 0 {
		c.Line("\n  ERROR  Invalid Root User Environment Variables")
		for _, problem := range problems {
			c.Line("  → %s", problem)
		}
		c.Line("")
		return nil
	}
	if err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
		if err := ensure(u, "team", apiwrite.M("name", "Root Team", "personal_team", true, "show_boarding", true)); err != nil {
			return err
		}
		if err := ensure(u, "instance_settings", apiwrite.M("auto_update_frequency", apiwrite.RandomAutoUpdateFrequency())); err != nil {
			return err
		}
		return webauth.CreateRoot(u, name, email, password, c.Instance.Version)
	}); err != nil {
		if c.Err() != nil {
			return err
		}
		c.Line("\n  ERROR  Failed to create root user: %v\n", err)
		return nil
	}
	c.Line("\n  SUCCESS  Root user created successfully.\n")
	c.Line("\n  SUCCESS  Registration has been disabled successfully.\n")
	return nil
}

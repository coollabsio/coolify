package webshell

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/cryptreader"
	"app/internal/inertia"
	"app/internal/instancesettings"
	"app/internal/nophp"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/sshkeys"
	"app/internal/webauth"
	"app/models"
)

// Shell makes the shared props of HandleInertiaRequests::share() .
type Shell struct{ Files }

func (s Shell) Props(c *webauth.Context) inertia.Props {
	return inertia.P(
		"auth", inertia.Lazy(func() (any, error) { return authProps(c) }),
		"nav", inertia.Lazy(func() (any, error) { return navigation(c) }),
		"navContext", []string{},
		"instance", inertia.Lazy(func() (any, error) { return instanceProps(c) }),
		"teams", inertia.Lazy(func() (any, error) { return teamProps(c) }),
		"breadcrumbs", inertia.Lazy(func() (any, error) { return shellBreadcrumbs(c) }),
		// The first list of the deployments indicator, so it shows with the page like Livewire\DeploymentsIndicator. The poll refreshes it.
		"activeDeployments", inertia.Lazy(func() (any, error) { return ActiveDeployments(c) }),
		"upgrade", inertia.Lazy(func() (any, error) { return s.upgrade(c) }),
		"popups", inertia.Lazy(func() (any, error) { return popups(c) }),
		"uiAlphaBadge", c.App.Env != "local" && !nophp.On(),
		"changelogUnreadCount", inertia.Lazy(func() (any, error) { return s.UnreadChanges(c) }),
		"confirmation", inertia.Lazy(func() (any, error) { return confirmation(c) }),
	)
}

func authProps(c *webauth.Context) (any, error) {
	var user, team any
	if c.User != nil {
		avatar, err := c.ImageURL(c.User.Avatar, "profile.avatar")
		if err != nil {
			return nil, err
		}
		user = inertia.P("id", c.User.ID, "name", c.User.Name, "email", c.User.Email, "avatarUrl", avatar)
	}
	if c.Team != nil {
		team = inertia.P("id", c.Team.ID, "name", c.Team.Name)
	}
	return inertia.P("user", user, "team", team), nil
}

func instanceProps(c *webauth.Context) (any, error) {
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	plan, err := c.Plan()
	if err != nil {
		return nil, err
	}
	version := ""
	if c.User != nil {
		version = c.App.Version
	}
	return inertia.P("version", version, "isCloud", c.Cloud(), "isSubscribed", plan.Active, "isInstanceAdmin", c.User != nil && c.User.InstanceAdmin(),
		"titleDisplayName", settings.TitlePrefix(), "iconSprite", c.App.Table.IconSprite), nil
}

func teamProps(c *webauth.Context) (any, error) {
	teams := []inertia.Props{}
	if c.User == nil {
		return teams, nil
	}
	for _, team := range c.User.Teams() {
		avatar, err := c.ImageURL(team.Avatar, "team.avatar", "team_id", strconv.FormatInt(team.ID, 10))
		if err != nil {
			return nil, err
		}
		teams = append(teams, inertia.P("id", team.ID, "name", team.Name, "avatarUrl", avatar, "current", c.Team != nil && c.Team.ID == team.ID))
	}
	return teams, nil
}

func confirmation(c *webauth.Context) (any, error) {
	if c.User == nil {
		return nil, nil
	}
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	required, err := c.RequiresPassword()
	if err != nil {
		return nil, err
	}
	skip := !required || c.RecentlyConfirmed()
	return inertia.P("disableTwoStepConfirmation", settings.DisableTwoStepConfirmation, "skipPassword", settings.DisableTwoStepConfirmation || skip,
		"skipPasswordForAccountSecurity", skip), nil
}

func popups(c *webauth.Context) (any, error) {
	if c.User == nil || c.Team == nil {
		return nil, nil
	}
	cloud := c.Cloud()
	plan, err := c.Plan()
	if err != nil || cloud && !plan.Active {
		return nil, err
	}
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	overflow := false
	if cloud && c.Team.ID != 0 {
		// Team::serverOverflow(): more servers than the plan allows.
		err := c.App.DB.QueryRowContext(c, `SELECT (SELECT count(*) FROM servers s WHERE s.team_id=t.id AND s.deleted_at IS NULL
 AND COALESCE(s.server_metadata#>>'{transfer,status}','')<>'transferred')>COALESCE(t.custom_server_limit,2) FROM teams t WHERE t.id=$1`, c.Team.ID).Scan(&overflow)
		if err != nil {
			return nil, err
		}
	}
	var notifies bool
	err = c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM email_notification_settings WHERE team_id=$1 AND (resend_enabled OR smtp_enabled OR use_instance_email_settings))
 OR EXISTS(SELECT 1 FROM discord_notification_settings WHERE team_id=$1 AND discord_enabled)
 OR EXISTS(SELECT 1 FROM slack_notification_settings WHERE team_id=$1 AND slack_enabled)
 OR EXISTS(SELECT 1 FROM telegram_notification_settings WHERE team_id=$1 AND telegram_enabled)
 OR EXISTS(SELECT 1 FROM pushover_notification_settings WHERE team_id=$1 AND pushover_enabled)
 OR EXISTS(SELECT 1 FROM webhook_notification_settings WHERE team_id=$1 AND webhook_enabled)
 OR EXISTS(SELECT 1 FROM ntfy_notification_settings WHERE team_id=$1 AND ntfy_enabled)
 OR EXISTS(SELECT 1 FROM gotify_notification_settings WHERE team_id=$1 AND gotify_enabled)`, c.Team.ID).Scan(&notifies)
	if err != nil {
		return nil, err
	}
	var announcement any
	if text, ok := c.App.Table.Announcements[c.App.Version]; ok {
		read, err := models.Exists[models.UserChangelogRead](c, "user_id=$1 AND release_tag=$2", c.User.ID, "announcement:"+c.App.Version)
		if err != nil {
			return nil, err
		}
		if !read {
			announcement = text
		}
	}
	local := c.App.Env == "local"
	truthy := func(name string) bool { value := c.Query(name); return value != "" && value != "0" }
	return inertia.P("isDevelopment", local, "realtimeWarning", !cloud, "sponsorship", !cloud && (local || settings.SponsorshipPopup), "subscriptionPastDue", plan.PastDue,
		"serverOverflow", overflow, "notificationReminder", !cloud && !notifies, "subscriptionCancelled", truthy("cancelled"), "subscriptionActivated", truthy("success"),
		"subscriptionUrl", c.Path("subscription.show"), "notificationsUrl", c.Path("notifications.email"), "contactUrl", c.App.Table.ContactURL,
		"announcement", announcement, "currentVersion", "v"+c.App.Version), nil
}

// ActiveDeployments is ListActiveDeployments::rows() of the session team, with only what the user may see.
func ActiveDeployments(c *webauth.Context) ([]inertia.Props, error) {
	list := []inertia.Props{}
	if c.User == nil || c.Team == nil {
		return list, nil
	}
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	projects, environments, resources := access.Scope()
	err = Rows(c, `SELECT q.application_name,CASE WHEN a.deleted_at IS NULL THEN a.uuid END,q.deployment_url,q.status,q.server_name,NULLIF(q.pull_request_id,0)
 FROM application_deployment_queues q JOIN applications a ON a.id::text=q.application_id JOIN environments e ON e.id=a.environment_id JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$1 AND q.status IN ('in_progress','queued')
 AND ($2 OR a.deleted_at IS NULL AND (p.uuid=ANY($3) OR e.uuid=ANY($4) OR a.uuid=ANY($5))) ORDER BY q.id`, func(rows *sql.Rows) error {
		var name, uuid, url, server *string
		var status string
		var pull *int64
		if err := rows.Scan(&name, &uuid, &url, &status, &server, &pull); err != nil {
			return err
		}
		list = append(list, inertia.P("applicationName", name, "applicationUuid", uuid, "url", url, "status", status, "serverName", server, "pullRequestId", pull))
		return nil
	}, c.Team.ID, access.WholeTeam(), projects, environments, resources)
	if err != nil {
		return nil, err
	}
	return list, nil
}

// shellBreadcrumbs is ShellBreadcrumbs::forRequest().
func shellBreadcrumbs(c *webauth.Context) (any, error) {
	if c.User == nil {
		return nil, nil
	}
	list, err := switchers(c)
	if err != nil {
		return nil, err
	}
	var section any
	if c.Params["project_uuid"] == "" {
		for _, item := range sections {
			if slices.ContainsFunc(item.names, func(pattern string) bool {
				prefix, wild := strings.CutSuffix(pattern, "*")
				return pattern == c.Route.Name || wild && strings.HasPrefix(c.Route.Name, prefix)
			}) {
				section = inertia.P("label", item.label, "href", c.RouteURL(item.route))
				break
			}
		}
	}
	return inertia.P("context", section, "switchers", list), nil
}

// weakKeys is PrivateKey::teamHasWeakKeys(). It reads the PHP cache and does not fill it.
func weakKeys(c *webauth.Context) (bool, error) {
	cached, err := c.App.Cached(c, "team:"+strconv.FormatInt(c.Team.ID, 10)+":has-weak-private-keys")
	if err != nil {
		return false, err
	}
	if v, err := phpserialize.Parse(cached); err == nil && v.Kind() == phpserialize.Bool {
		return v.Truthy(), nil
	}
	rows, err := c.App.DB.QueryContext(c, `SELECT k.private_key,EXISTS(SELECT 1 FROM github_apps g WHERE g.private_key_id=k.id)
 AND NOT EXISTS(SELECT 1 FROM servers s WHERE s.private_key_id=k.id AND s.deleted_at IS NULL)
 AND NOT EXISTS(SELECT 1 FROM applications a WHERE a.private_key_id=k.id AND a.deleted_at IS NULL)
 AND NOT EXISTS(SELECT 1 FROM gitlab_apps g WHERE g.private_key_id=k.id)
 AND NOT EXISTS(SELECT 1 FROM gitea_apps g WHERE g.private_key_id=k.id)
 AND NOT EXISTS(SELECT 1 FROM s3_storages s WHERE s.private_key_id=k.id) FROM private_keys k WHERE k.team_id=$1`, c.Team.ID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	weak := false
	for rows.Next() {
		var sealed string
		var githubOnly bool
		if err := rows.Scan(&sealed, &githubOnly); err != nil {
			return false, err
		}
		if weak || githubOnly {
			continue
		}
		text, err := cryptreader.String(c.App.Crypt, sealed)
		if err != nil {
			continue
		}
		weak = sshkeys.StrengthOf(text).Weak
	}
	return weak, rows.Err()
}

type Entry struct {
	Tag       string `json:"tag_name"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Published string `json:"published_at"`
}

// UnreadChanges is getUnreadChangelogCount(). It reads the PHP cache and does not fill it.
func (s Shell) UnreadChanges(c *webauth.Context) (any, error) {
	if c.User == nil {
		return 0, nil
	}
	if cached, err := c.App.Cached(c, "user_unread_changelog_count_"+strconv.FormatInt(c.User.ID, 10)); err != nil {
		return nil, err
	} else if n, err := strconv.Atoi(cached); err == nil {
		return n, nil
	}
	tags := []string{}
	for _, item := range s.Entries(c.App.Now()) {
		tags = append(tags, item.Tag)
	}
	if len(tags) == 0 {
		return 0, nil
	}
	var read int
	err := c.App.DB.QueryRowContext(c, `SELECT count(DISTINCT release_tag) FROM user_changelog_reads WHERE user_id=$1 AND release_tag=ANY($2)`, c.User.ID, tags).Scan(&read)
	return len(tags) - read, err
}

func (s Shell) Entries(now time.Time) []Entry {
	names := []string{filepath.Join(s.Root, "changelog.json")}
	if _, err := os.Stat(names[0]); err != nil {
		names, _ = filepath.Glob(filepath.Join(s.Root, "changelogs", "[0-9][0-9][0-9][0-9]-[0-9][0-9].json"))
		slices.Sort(names)
		names = names[max(0, len(names)-3):]
	}
	var out []Entry
	for _, name := range names {
		raw, err := os.ReadFile(name)
		var data struct{ Entries []Entry }
		if err != nil || json.Unmarshal(raw, &data) != nil {
			continue
		}
		for _, item := range data.Entries {
			at, err := time.Parse(time.RFC3339, item.Published)
			if err == nil && !at.After(now) && item.Tag != "" && item.Title != "" && item.Content != "" {
				out = append(out, item)
			}
		}
	}
	return out
}

func (s Shell) upgrade(c *webauth.Context) (any, error) {
	if c.User == nil || !c.User.InstanceAdmin() || c.Cloud() {
		return nil, nil
	}
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	latest, err := UpgradeTarget(c)
	if err != nil {
		return nil, err
	}
	local := c.App.Env == "local"
	available := local || settings.UpdateChannel != "custom" && settings.NewVersionAvailable && phpvalue.CompareVersions(latest, c.App.Version) > 0
	return inertia.P("currentVersion", c.App.Version, "latestVersion", latest, "devMode", local, "updateChannel", settings.UpdateChannel,
		"isUpgradeAvailable", available, "statusUrl", c.Path("shell.upgrade.status"), "startUrl", c.Path("shell.upgrade.start"),
		"settingsUrl", c.Path("settings.updates")), nil
}

// LatestVersion is get_latest_version_of_coolify(). It reads the PHP cache and does not fill it.
func (s Shell) LatestVersion(c *webauth.Context, settings *webauth.Settings) (string, error) {
	app := c.App
	cached, err := app.Cached(c, "coolify:versions")
	if err != nil {
		return "", err
	}
	if v, err := phpserialize.Parse(cached); err == nil {
		if text, ok := v.Get("coolify").Get("version").Str(); ok {
			return text, nil
		}
	}
	raw, err := os.ReadFile(filepath.Join(s.Storage, "app", "versions.json"))
	if err != nil {
		return app.Version, nil
	}
	var channels map[string]struct{ Coolify struct{ Version string } }
	if err := json.Unmarshal(raw, &channels); err != nil {
		return "0.0.0", nil
	}
	newest := channels[instancesettings.NewestChannel(func(channel string) string { return channels[channel].Coolify.Version },
		settings.UpdateChannel, settings.PreviousChannel, app.Version)].Coolify.Version
	if phpvalue.CompareVersions(app.Version, newest) > 0 {
		return app.Version, nil
	}
	return newest, nil
}

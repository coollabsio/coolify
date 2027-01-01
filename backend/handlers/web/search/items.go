package search

import "app/internal/webauth"

// audience are the users who see an entry of the search.
type audience func(c *webauth.Context, writer bool) bool

func anyone(*webauth.Context, bool) bool             { return true }
func writers(_ *webauth.Context, writer bool) bool   { return writer }
func admins(c *webauth.Context, _ bool) bool         { return c.Team.Admin() }
func owners(c *webauth.Context, _ bool) bool         { return c.Team.Role == "owner" }
func instanceAdmins(c *webauth.Context, _ bool) bool { return c.User.InstanceAdmin() }

// rootTeam sees the settings of a self-hosted instance. payers see the subscription of Coolify Cloud.
func rootTeam(c *webauth.Context, _ bool) bool { return c.Team.ID == 0 && !c.Cloud() }
func payers(c *webauth.Context, _ bool) bool   { return c.Team.Admin() && c.Cloud() }

// creatableItem has the name, the description, the quick command, the type and the category, and then more names and values.
type creatableItem struct {
	seen audience
	text []string
}

type navigationItem struct {
	seen                             audience
	name, description, route, search string
}

// limitedPages are the pages in the search of a member with grants on some projects only.
var limitedPages = []string{"dashboard", "project.index", "shared-variables.project.index", "shared-variables.environment.index", "profile", "profile.appearance", "security.api-tokens", "vulnerabilities"}

var creatable = []creatableItem{
	{writers, []string{"Project", "Create a new project to organize your resources", "(type: new project)", "project", "Quick Actions", "component", "project.add-empty"}},
	{admins, []string{"Server", "Add a new server to deploy your applications", "(type: new server)", "server", "Quick Actions", "component", "server.create"}},
	{anyone, []string{"Team", "Create a new team to collaborate with others", "(type: new team)", "team", "Quick Actions", "component", "team.create"}},
	{admins, []string{"Storage", "Add S3, SFTP, FTPS, or WebDAV storage for backups", "(type: new storage)", "storage", "Quick Actions", "component", "storage.create"}},
	{admins, []string{"Private Key", "Add an SSH private key for server access", "(type: new private key)", "private-key", "Quick Actions", "component", "security.private-key.create"}},
	{admins, []string{"GitHub App", "Connect a GitHub app for source control", "(type: new github)", "source", "Quick Actions", "component", "source.github.create"}},
	{writers, []string{"Canvas", "Deploy resources visually on the deploy canvas", "(type: new canvas)", "canvas", "Quick Actions", "route", "deploy-canvas"}},
	{writers, []string{"Public Git Repository", "Deploy from any public Git repository", "(type: new public)", "public", "Applications", "resourceType", "application"}},
	{writers, []string{"Private Repository (GitHub App)", "Deploy private repositories through GitHub Apps", "(type: new private github)", "private-gh-app", "Applications", "resourceType", "application"}},
	{writers, []string{"Private Repository (Gitea App)", "Deploy private repositories through Gitea Apps", "(type: new private gitea)", "private-gitea-app", "Applications", "resourceType", "application"}},
	{writers, []string{"Private Repository (Deploy Key)", "Deploy private repositories with a deploy key", "(type: new private deploy)", "private-deploy-key", "Applications", "resourceType", "application"}},
	{writers, []string{"Dockerfile", "Deploy a simple Dockerfile without Git", "(type: new dockerfile)", "dockerfile", "Applications", "resourceType", "application"}},
	{writers, []string{"Docker Compose", "Deploy complex applications with Docker Compose", "(type: new compose)", "docker-compose-empty", "Applications", "resourceType", "application"}},
	{writers, []string{"Docker Image", "Deploy an existing Docker image from any registry", "(type: new image)", "docker-image", "Applications", "resourceType", "application"}},
	{writers, []string{"PostgreSQL", "Robust, advanced open-source database", "(type: new postgresql)", "postgresql", "Databases", "logo", "svgs/postgresql.svg", "resourceType", "database"}},
	{writers, []string{"MySQL", "Popular open-source relational database", "(type: new mysql)", "mysql", "Databases", "logo", "svgs/mysql.svg", "resourceType", "database"}},
	{writers, []string{"MariaDB", "Community-developed fork of MySQL", "(type: new mariadb)", "mariadb", "Databases", "logo", "svgs/mariadb.svg", "resourceType", "database"}},
	{writers, []string{"Redis / Valkey", "In-memory data structure store (Redis or Valkey)", "(type: new redis or new valkey)", "redis", "Databases", "logo", "svgs/resources/redis-valkey.svg", "resourceType", "database"}},
	{writers, []string{"KeyDB", "High-performance Redis alternative", "(type: new keydb)", "keydb", "Databases", "logo", "svgs/keydb.svg", "resourceType", "database"}},
	{writers, []string{"Dragonfly", "Modern in-memory datastore", "(type: new dragonfly)", "dragonfly", "Databases", "logo", "svgs/dragonfly.svg", "resourceType", "database"}},
	{writers, []string{"MongoDB", "Document-oriented NoSQL database", "(type: new mongodb)", "mongodb", "Databases", "logo", "svgs/mongodb.svg", "resourceType", "database"}},
	{writers, []string{"Clickhouse", "Column-oriented database for analytics", "(type: new clickhouse)", "clickhouse", "Databases", "logo", "svgs/clickhouse-icon.svg", "resourceType", "database"}},
	{writers, []string{"InfluxDB", "Time series database for metrics and events", "(type: new influxdb)", "influxdb", "Databases", "logo", "svgs/resources/influxdb.svg", "resourceType", "database"}},
	{writers, []string{"SQLite", "Lightweight file-based relational database", "(type: new sqlite)", "sqlite", "Databases", "logo", "svgs/resources/sqlite.svg", "resourceType", "database"}},
}

var searchNavigation = []navigationItem{
	{anyone, "Dashboard", "Go to main dashboard", "dashboard", "dashboard home main overview"},
	{anyone, "Servers", "View all servers", "server.index", "servers all list view"},
	{anyone, "Projects", "View all projects", "project.index", "projects all list view"},
	{anyone, "Destinations", "View all destinations", "destination.index", "destinations docker networks"},
	{anyone, "Keys & Tokens", "Manage private keys and API tokens", "security.private-key.index", "security private keys ssh api tokens cloud-init scripts"},
	{admins, "Cloud-Init Scripts", "Manage reusable cloud-init scripts", "security.cloud-init-scripts", "cloud-init scripts cloud init cloudinit initialization startup server setup"},
	{anyone, "Sources", "Manage GitHub apps and Git sources", "source.all", "sources github apps git repositories"},
	{anyone, "Storages", "Manage S3 storage for backups", "storage.index", "storages s3 backups"},
	{anyone, "Shared Variables", "View all shared variables", "shared-variables.index", "shared variables environment all"},
	{anyone, "Team Shared Variables", "Manage team-wide shared variables", "shared-variables.team.index", "shared variables team environment"},
	{anyone, "Project Shared Variables", "Manage project shared variables", "shared-variables.project.index", "shared variables project environment"},
	{anyone, "Environment Shared Variables", "Manage environment shared variables", "shared-variables.environment.index", "shared variables environment"},
	{anyone, "Tags", "View resources by tags", "tags.show", "tags labels organize"},
	{admins, "Terminal", "Access server terminal", "terminal", "terminal ssh console shell command line"},
	{anyone, "Profile", "Manage your profile and preferences", "profile", "profile account user settings preferences"},
	{anyone, "Team", "Manage team members and settings", "team.index", "team settings members users invitations"},
	{anyone, "Notifications", "Configure email, Discord, Telegram notifications", "notifications.email", "notifications alerts email discord telegram slack pushover ntfy gotify"},
	{anyone, "Analytics", "View traffic analytics for your servers", "analytics", "analytics traffic requests visitors metrics"},
	{admins, "Registries", "Manage Docker registry credentials", "registries.index", "registries docker registry credentials login private images"},
	{anyone, "Server Shared Variables", "Manage server shared variables", "shared-variables.server.index", "shared variables server environment"},
	{anyone, "Team Members", "Manage team members and invitations", "team.member.index", "team members users invitations invite roles"},
	{admins, "Team Audit Log", "View team activity history", "team.audit-log", "team audit log activity history events"},
	{anyone, "Vulnerabilities", "What each resource of your team needs, from its last image scan", "vulnerabilities", "vulnerabilities cve ghsa image scanning fixable packages security"},
	{anyone, "Team Image Scanning", "Scan rules and ignored vulnerabilities of the team", "team.image-scanning", "team image scanning vulnerabilities cve scan rules alert block deploys ignored security"},
	{instanceAdmins, "Team Admin View", "Manage all users of this instance", "team.admin-view", "team admin view users instance delete"},
	{owners, "Team Danger Zone", "Delete this team", "team.danger-zone", "team danger zone delete remove"},
	{anyone, "API Tokens", "Manage API tokens", "security.api-tokens", "security api tokens personal access token"},
	{admins, "Cloud Tokens", "Manage cloud provider tokens", "security.cloud-tokens", "security cloud provider tokens hetzner digitalocean"},
	{admins, "Integration Tokens", "Manage integration tokens", "security.integration-tokens", "security integration tokens"},
	{anyone, "Discord Notifications", "Configure Discord notifications", "notifications.discord", "notifications alerts discord webhook"},
	{anyone, "Telegram Notifications", "Configure Telegram notifications", "notifications.telegram", "notifications alerts telegram bot"},
	{anyone, "Slack Notifications", "Configure Slack notifications", "notifications.slack", "notifications alerts slack webhook"},
	{anyone, "Pushover Notifications", "Configure Pushover notifications", "notifications.pushover", "notifications alerts pushover"},
	{anyone, "Ntfy Notifications", "Configure Ntfy notifications", "notifications.ntfy", "notifications alerts ntfy push"},
	{anyone, "Gotify Notifications", "Configure Gotify notifications", "notifications.gotify", "notifications alerts gotify push"},
	{anyone, "Webhook Notifications", "Configure webhook notifications", "notifications.webhook", "notifications alerts webhook http"},
	{anyone, "Appearance", "Change theme and display preferences", "profile.appearance", "profile appearance theme dark light mode preferences"},
	{payers, "Subscription", "Manage your subscription and billing", "subscription.show", "subscription billing plan payment invoices"},
	{rootTeam, "Settings", "Instance settings and configuration", "settings.index", "settings general configuration instance url domain name timezone public ip https redirect"},
	{rootTeam, "Advanced Settings", "Registration, API access, MCP server, DNS validation and telemetry", "settings.advanced", "settings advanced registration api access allowed ips mcp server dns validation custom dns domain connect confirmation telemetry sponsorship cdn"},
	{rootTeam, "Update Settings", "Configure Coolify auto updates", "settings.updates", "settings updates auto update upgrade version frequency postgresql postgres database"},
	{rootTeam, "Image Scanning Settings", "Allow image scanning, the vulnerability database, and default scan rules", "settings.image-scanning", "settings image scanning vulnerabilities cve scan rules grype database mirror alert block deploys security"},
	{rootTeam, "Workers", "Go worker nodes, their running jobs and queues", "settings.workers", "settings workers go nodes queues jobs horizon pools slots scheduler"},
	{rootTeam, "Instance Backup", "Back up the Coolify instance database", "settings.backup", "settings instance backup coolify database restore"},
	{rootTeam, "Instance Email", "Configure SMTP or Resend for system emails", "settings.email", "settings instance email smtp resend transactional mail"},
	{rootTeam, "Authentication", "Configure OAuth login providers", "settings.oauth", "settings authentication oauth sso login providers github google gitlab azure"},
}

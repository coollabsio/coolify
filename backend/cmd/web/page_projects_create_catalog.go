package main

import (
	"path"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
)

const catalogTime = "Jan 2, 2006 15:04"

type catalogEntry struct {
	id, name, description, documentation, logo string
	dark, experimental                         bool
}

func (e catalogEntry) props(c *webauth.Context) inertia.Props {
	out := inertia.P("id", e.id, "name", e.name, "description", e.description)
	if e.documentation != "" {
		out = out.With("documentation", "https://coolify.io/docs/applications"+strings.TrimSuffix(e.documentation, "/"))
	}
	if strings.Contains(e.logo, ".") {
		out = out.With("logo", assetURL(c, e.logo))
	} else {
		out = out.With("logo", logoURL(c, e.logo))
	}
	if e.dark {
		out = out.With("logoDark", logoURL(c, e.logo+"-dark"))
	}
	if e.experimental {
		out = out.With("experimental", true)
	}
	return out
}

var (
	gitApplications = []catalogEntry{
		{id: "public", name: "Public Git Repository", description: "Deploy any public Git repository. Coolify builds it from source, no credentials required.", documentation: "/ci-cd", logo: "public-repo"},
		{id: "private-deploy-key", name: "Private Git Repository (with Deploy Key)", description: "Deploy a private repository over SSH with a repository-scoped deploy key. Set the URL and branch manually, no automatic deploys.", documentation: "/ci-cd/github/deploy-key", logo: "deploy-key"},
		{id: "private-gh-app", name: "Git Repository (with GitHub App)", description: "Deploy public or private GitHub repositories through a GitHub App, with automatic webhooks and pull request previews.", documentation: "/ci-cd/github/setup-app", logo: "github-app", dark: true},
		{id: "private-gitlab-app", name: "Git Repository (with GitLab App)", description: "Deploy public or private GitLab projects through a GitLab App, with automatic webhooks and merge request previews.", logo: "gitlab-app"},
		{id: "private-gitea-app", name: "Git Repository (with Gitea / Forgejo App)", description: "Deploy public or private Gitea, Forgejo, or Codeberg repositories through a Gitea / Forgejo App, with automatic webhooks and pull request previews.", logo: "svgs/gitea.svg"},
	}
	dockerApplications = []catalogEntry{
		{id: "dockerfile", name: "Dockerfile", description: "Deploy an application using a Dockerfile, without a Git repository.", documentation: "/build-packs/dockerfile", logo: "dockerfile"},
		{id: "docker-compose-empty", name: "Docker Compose", description: "Deploy a multi-container application using a Docker Compose file, without a Git repository.", documentation: "/build-packs/docker-compose", logo: "docker-compose"},
		{id: "docker-image", name: "Docker Image", description: "Deploy an application using a prebuilt image from any Docker registry, without a Git repository.", documentation: "/", logo: "docker-image"},
		{id: "static-archive", name: "Static Site (Upload)", description: "Deploy a static site from an uploaded .tar, .tar.gz, or .tgz archive, without a Git repository.", logo: "static-archive"},
	}
	databaseEngines = []catalogEntry{
		{id: "postgresql", name: "PostgreSQL", description: "An extensible relational database with strong SQL support.", logo: "postgres"},
		{id: "mysql", name: "MySQL", description: "A relational database for web and general-purpose applications.", logo: "mysql"},
		{id: "mariadb", name: "MariaDB", description: "A relational database and drop-in replacement for MySQL.", logo: "mariadb"},
		{id: "redis", name: "Redis / Valkey", description: "An in-memory key-value store for caching, queues, and sessions.", logo: "redis-valkey", dark: true},
		{id: "keydb", name: "KeyDB", description: "A multithreaded, Redis-compatible in-memory store.", logo: "keydb", dark: true},
		{id: "dragonfly", name: "Dragonfly", description: "An in-memory datastore compatible with Redis and Memcached.", logo: "dragonfly", dark: true},
		{id: "mongodb", name: "MongoDB", description: "A NoSQL database that stores JSON-like documents.", logo: "mongodb"},
		{id: "clickhouse", name: "ClickHouse", description: "A column-oriented database for real-time analytics.", logo: "clickhouse"},
		{id: "influxdb", name: "InfluxDB", description: "A time series database for metrics, events, and real-time analytics.", logo: "influxdb"},
		{id: "sqlite", name: "SQLite", description: "A lightweight relational database stored in a single file.", logo: "sqlite", experimental: true},
	}
)

// templateLogos is service_logo_urls().
func templateLogos(c *webauth.Context, logo any) inertia.Props {
	standard := assetURL(c, "svgs/default.webp")
	name, _ := logo.(string)
	if name == "" || path.Base(name) == "default.webp" {
		return inertia.P("logo", standard, "logo_cdn_url", standard, "logo_default_url", standard)
	}
	if rest, ok := strings.CutPrefix(name, "svg/"); ok {
		name = "svgs/" + rest
	}
	name = strings.TrimLeft(name, "/")
	return inertia.P("logo", assetURL(c, name), "logo_cdn_url", serviceLogoCDN+name, "logo_default_url", standard)
}

// website is the page of a project from the address of its documentation. A shared host keeps the path of the project.
func website(documentation any) any {
	text, _ := documentation.(string)
	u, ok := phpvalue.ParseURL(text)
	if !ok || u.Scheme != "http" && u.Scheme != "https" || phpvalue.Trim(u.Host) == "" {
		return nil
	}
	keep := map[string]int{"github.com": 2, "gitlab.com": 2, "codeberg.org": 2, "hub.docker.com": 3}[strings.TrimPrefix(strings.ToLower(u.Host), "www.")]
	segments := slices.DeleteFunc(strings.Split(u.Path, "/"), func(s string) bool { return s == "" || s == "0" })
	return strings.TrimRight(u.Scheme+"://"+u.Host+"/"+strings.Join(segments[:min(keep, len(segments))], "/"), "/") + "?ref=coolify.io"
}

var acronyms = strings.Fields(`ai api ci cd cms crm erp iot vpn vps dns ssl tls ssh ftp http https smtp imap pop3 sql nosql json xml yaml csv pdf sms mfa 2fa oauth
 saml jwt rest soap grpc graphql websocket webrtc p2p b2b b2c seo sem ppc roi kpi ui ux ide sdk api cli gui cdn ddos dos xss csrf sqli rce lfi rfi ssrf xxe idor
 owasp gdpr hipaa pci dss iso nist cve cwe cvss`)

func categoriesOf(catalog []composestore.Entry) []string {
	out := []string{}
	for _, entry := range catalog {
		names, _ := entry.Data.Get("category").(string)
		if names == "" || names == "0" {
			continue
		}
		list := []string{names}
		if strings.Contains(names, ",") {
			list = strings.Split(names, ",")
			for i := range list {
				list[i] = phpvalue.Trim(list[i])
			}
		}
		for _, name := range list {
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	for i, name := range out {
		if slices.Contains(acronyms, strings.ToLower(name)) {
			out[i] = strings.ToUpper(name)
		}
	}
	slices.SortStableFunc(out, webshell.CompareNatural)
	return out
}

func templateUpdated(entry composestore.Entry) any {
	if stamp, _ := entry.Data.Get("template_last_updated_at").(string); stamp != "" {
		if at, err := time.Parse(time.RFC3339, stamp); err == nil {
			return at.UTC().Format(catalogTime)
		}
	}
	if at, ok := composestore.TemplateFile(entry.Key); ok {
		return at.UTC().Format(catalogTime)
	}
	return nil
}

// resourceCatalog is LoadResourceCatalog without the Compose files of the templates.
func resourceCatalog(c *webauth.Context) (any, error) {
	var catalog []composestore.Entry
	var updated any
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		if catalog, err = composestore.Catalog(u); err != nil {
			return err
		}
		at, ok, err := composestore.LastUpdated(u)
		if ok {
			updated = at.UTC().Format(catalogTime)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	services := []inertia.Props{}
	for _, entry := range catalog {
		service := inertia.P("id", entry.Key, "name", apiwrite.Headline(entry.Key), "docsSlug", apiwrite.Lower(entry.Key), "templateLastUpdated", templateUpdated(entry),
			"website", website(entry.Data.Get("documentation")))
		service = append(service, templateLogos(c, entry.Data.Get("logo"))...)
		for _, field := range entry.Data.Keys() {
			if field != "compose" && field != "envs" && !slices.ContainsFunc(service, func(p inertia.Prop) bool { return p.Name == field }) {
				service = service.With(field, entry.Data.Get(field))
			}
		}
		services = append(services, service)
	}
	lists := make([][]inertia.Props, 3)
	for i, entries := range [][]catalogEntry{gitApplications, dockerApplications, databaseEngines} {
		for _, entry := range entries {
			lists[i] = append(lists[i], entry.props(c))
		}
	}
	return inertia.P("serviceTemplatesLastUpdated", updated, "services", services, "categories", categoriesOf(catalog),
		"gitBasedApplications", lists[0], "dockerBasedApplications", lists[1], "databases", lists[2]), nil
}

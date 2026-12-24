package main

import (
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"app/internal/composestore"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

// assetURL is asset().
func assetURL(c *webauth.Context, name string) string {
	return c.URL("/" + strings.TrimLeft(name, "/"))
}

// publicDirectory is public_path().
func publicDirectory() string {
	return webauth.Setting("COOLIFY_PUBLIC", filepath.Join(webauth.Setting("COOLIFY_ROOT", ".."), "public"))
}

// logoURL is resource_logo_url().
func logoURL(c *webauth.Context, name string) string {
	file := "svgs/resources/" + name + ".svg"
	url := assetURL(c, file)
	if info, err := os.Stat(filepath.Join(publicDirectory(), file)); err == nil && info.Mode().IsRegular() {
		url += "?v=" + strconv.FormatInt(info.ModTime().Unix(), 10)
	}
	return url
}

func fileLogo(c *webauth.Context, name string, dark bool, favicon any) inertia.Props {
	var night any
	if dark {
		night = logoURL(c, name+"-dark")
	}
	return inertia.P("src", logoURL(c, name), "dark", night, "fallback", nil, "padded", false, "favicon", favicon)
}

const serviceLogoCDN = "https://raw.githubusercontent.com/coollabsio/coolify/refs/heads/main/public/"

// serviceLogo is the logo of a service template, or nil for the default one.
func serviceLogo(c *webauth.Context, catalog []composestore.Entry, serviceType, name string) any {
	kind := composestore.TypeOf(serviceType, name)
	logo := ""
	for _, key := range []string{kind, map[string]string{"denoKV": "deno-kv"}[kind]} {
		for _, entry := range catalog {
			if key != "" && entry.Key == key && logo == "" {
				logo, _ = entry.Data.Get("logo").(string)
			}
		}
	}
	if logo == "" || path.Base(logo) == "default.webp" {
		return nil
	}
	if rest, ok := strings.CutPrefix(logo, "svg/"); ok {
		logo = "svgs/" + rest
	}
	logo = strings.TrimLeft(logo, "/")
	return inertia.P("src", assetURL(c, logo), "dark", nil, "fallback", serviceLogoCDN+logo, "padded", true, "favicon", nil)
}

type logoSource struct {
	archive, basicAuth         bool
	buildPack, source, domains string
}

func applicationLogo(c *webauth.Context, app logoSource) any {
	name, dark := "public-repo", false
	switch {
	case app.archive:
		name = "static-archive"
	case app.buildPack == "dockerimage":
		name = "docker-image"
	case app.buildPack == "dockerfile":
		name = "dockerfile"
	case app.buildPack == "dockercompose":
		name = "docker-compose"
	case app.source == `App\Models\GithubApp`:
		name, dark = "github-app", true
	case app.source == `App\Models\GitlabApp`:
		name = "gitlab-app"
	}
	var favicon any
	if !app.basicAuth {
		favicon = faviconURL(app.domains)
	}
	return fileLogo(c, name, dark, favicon)
}

// faviconURL is resource_favicon_url().
func faviconURL(domains string) any {
	for domain := range strings.SplitSeq(domains, ",") {
		if domain = phpvalue.Trim(domain); domain == "" {
			continue
		}
		u, ok := phpvalue.ParseURL(domain)
		scheme := strings.ToLower(u.Scheme)
		if !ok || scheme != "http" && scheme != "https" || u.Host == "" || strings.Contains(u.Host, "*") {
			return nil
		}
		port := ""
		if u.HasPort {
			port = ":" + strconv.Itoa(u.Port)
		}
		return scheme + "://" + u.Host + port + "/favicon.ico"
	}
	return nil
}

// databaseLogos are the logos by table, and whether a dark one exists.
var databaseLogos = map[string]struct {
	name string
	dark bool
}{
	"standalone_postgresqls": {"postgres", false}, "standalone_mysqls": {"mysql", false}, "standalone_mariadbs": {"mariadb", false},
	"standalone_mongodbs": {"mongodb", false}, "standalone_redis": {"redis", false}, "standalone_keydbs": {"keydb", true},
	"standalone_dragonflies": {"dragonfly", true}, "standalone_clickhouses": {"clickhouse", false}, "standalone_influxdbs": {"influxdb", false},
	"standalone_sqlites": {"sqlite", false},
}

// Package logos finds the logos of resources and templates.
package logos

import (
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"app/internal/composestore"
	"app/internal/config"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

// AssetURL is asset().
func AssetURL(c *webauth.Context, name string) string {
	return c.URL("/" + strings.TrimLeft(name, "/"))
}

// PublicDirectory is public_path().
func PublicDirectory() string {
	return config.Get().Paths.Public
}

// URL is resource_logo_url().
func URL(c *webauth.Context, name string) string {
	file := "svgs/resources/" + name + ".svg"
	url := AssetURL(c, file)
	if info, err := os.Stat(filepath.Join(PublicDirectory(), file)); err == nil && info.Mode().IsRegular() {
		url += "?v=" + strconv.FormatInt(info.ModTime().Unix(), 10)
	}
	return url
}

func File(c *webauth.Context, name string, dark bool, favicon any) inertia.Props {
	var night any
	if dark {
		night = URL(c, name+"-dark")
	}
	return inertia.P("src", URL(c, name), "dark", night, "fallback", nil, "padded", false, "favicon", favicon)
}

const serviceLogoCDN = "https://raw.githubusercontent.com/coollabsio/coolify/refs/heads/main/public/"

// Service is the logo of a service template, or nil for the default one.
func Service(c *webauth.Context, catalog []composestore.Entry, serviceType, name string) any {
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
	return inertia.P("src", AssetURL(c, logo), "dark", nil, "fallback", serviceLogoCDN+logo, "padded", true, "favicon", nil)
}

type Source struct {
	Archive, BasicAuth         bool
	BuildPack, Source, Domains string
}

func Application(c *webauth.Context, app Source) any {
	name, dark := "public-repo", false
	switch {
	case app.Archive:
		name = "static-archive"
	case app.BuildPack == "dockerimage":
		name = "docker-image"
	case app.BuildPack == "dockerfile":
		name = "dockerfile"
	case app.BuildPack == "dockercompose":
		name = "docker-compose"
	case app.Source == `App\Models\GithubApp`:
		name, dark = "github-app", true
	case app.Source == `App\Models\GitlabApp`:
		name = "gitlab-app"
	}
	var favicon any
	if !app.BasicAuth {
		favicon = faviconURL(app.Domains)
	}
	return File(c, name, dark, favicon)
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

// ClusterDatabase is the logo of a database on a cluster by its type, for example "postgresql".
func ClusterDatabase(c *webauth.Context, kind string) any {
	for table, logo := range Databases {
		if name := strings.TrimPrefix(table, "standalone_"); name == kind || name == kind+"s" || logo.Name == kind {
			return File(c, logo.Name, logo.Dark, nil)
		}
	}
	return nil
}

// Databases are the logos by table, and whether a dark one exists.
var Databases = map[string]struct {
	Name string
	Dark bool
}{
	"standalone_postgresqls": {"postgres", false}, "standalone_mysqls": {"mysql", false}, "standalone_mariadbs": {"mariadb", false},
	"standalone_mongodbs": {"mongodb", false}, "standalone_redis": {"redis", false}, "standalone_keydbs": {"keydb", true},
	"standalone_dragonflies": {"dragonfly", true}, "standalone_clickhouses": {"clickhouse", false}, "standalone_influxdbs": {"influxdb", false},
	"standalone_sqlites": {"sqlite", false},
}

package webshell

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/internal/config"
	"app/internal/database"
	"app/internal/inertia"
	"app/internal/webauth"
)

const (
	postgresTarget    = 19           // The major version that scripts/upgrade-postgres.sh upgrades to.
	postgresContainer = "coolify-db" // The container that the script upgrades. It cannot upgrade an external database.
)

// postgresSupportEnds has the final release of each major version: https://www.postgresql.org/support/versioning/
var postgresSupportEnds = map[int]time.Time{
	14: time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC),
	15: time.Date(2027, 11, 11, 0, 0, 0, 0, time.UTC),
	16: time.Date(2028, 11, 9, 0, 0, 0, 0, time.UTC),
	17: time.Date(2029, 11, 8, 0, 0, 0, 0, time.UTC),
	18: time.Date(2030, 11, 14, 0, 0, 0, 0, time.UTC),
}

// Postgres is App\Support\InstancePostgres: the server that stores the data of this instance. Its methods accept nil.
type Postgres struct {
	version, host string
	major         int
	now           time.Time
}

// InstancePostgres is nil on Coolify Cloud, where no user can upgrade the database, and on an installation with SQLite.
func InstancePostgres(c *webauth.Context) (*Postgres, error) {
	if c.Cloud() || database.IsSQLite(config.Get().Database.URL) {
		return nil, nil
	}
	var version string
	if err := c.App.DB.QueryRowContext(c, "SHOW server_version").Scan(&version); err != nil {
		return nil, err
	}
	host := postgresContainer // The database container of the development setup has another name.
	if c.App.Env != "local" {
		host = ""
		if dsn, err := url.Parse(config.Get().Database.URL); err == nil {
			host = dsn.Hostname()
		}
	}
	return newPostgres(version, host, c.App.Now()), nil
}

func newPostgres(version, host string, now time.Time) *Postgres {
	version, _, _ = strings.Cut(version, " ") // Debian images report "15.20 (Debian 15.20-1.pgdg13+1)".
	digits, _, _ := strings.Cut(version, ".")
	major, _ := strconv.Atoi(digits)
	return &Postgres{version: version, host: host, major: major, now: now}
}

func (p *Postgres) canUpgrade() bool { return p.host == postgresContainer && p.major < postgresTarget }

func (p *Postgres) supportEnding() bool {
	end, known := postgresSupportEnds[p.major]
	return known && end.AddDate(0, -6, 0).Before(p.now)
}

// NeedsUpgrade marks the Updates item of the sidebar.
func (p *Postgres) NeedsUpgrade() bool { return p != nil && p.canUpgrade() && p.supportEnding() }

// Props is what the Updates settings page shows.
func (p *Postgres) Props() any {
	if p == nil {
		return nil
	}
	var until, upgrade any
	if end, known := postgresSupportEnds[p.major]; known {
		until = end.Format("January 2006")
	}
	if p.canUpgrade() {
		major := strconv.Itoa(postgresTarget)
		upgrade = inertia.P("major", postgresTarget, "command", "/data/coolify/source/upgrade-postgres.sh "+major)
	}
	return inertia.P("version", p.version, "supportedUntil", until, "isSupportEnding", p.supportEnding(), "upgrade", upgrade)
}

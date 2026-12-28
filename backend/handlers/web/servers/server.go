// Package servers has the server pages of the Svelte interface: the frame of App\Support\ServerLayout and the pages
// of App\Http\Controllers\Web\Server.
package servers

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"

	"app/internal/serverstate"
	"app/internal/sshkeys"
	"app/internal/webauth"
	"app/models"
)

// Server is a server that the user can open. Row and Settings hold every column as the database stores it: encrypted
// values stay encrypted, and times are text in UTC.
type Server struct {
	*serverstate.Server
	Row      *apiwrite.Map
	Settings *apiwrite.Map
}

// Find is Server::ownedByCurrentTeam()->where('uuid', $uuid)->firstOrFail(): the pages use it.
func Find(c *webauth.Context, uuid string) (*Server, error) {
	return find(c, []int64{c.Team.ID}, uuid)
}

// FindOwn finds a server in every team of the user: the actions use it, because the user can switch teams in another tab.
func FindOwn(c *webauth.Context, uuid string) (*Server, error) {
	teams := []int64{}
	for _, team := range c.User.OpenTeams() {
		teams = append(teams, team.ID)
	}
	return find(c, teams, uuid)
}

// findOwnTeamWide is FindOwn for a user with access to the whole team of the server. EnsureTeamWideAccess checks only the
// session team for a route with the parameter uuid.
func findOwnTeamWide(c *webauth.Context, uuid string) (*Server, error) {
	s, err := FindOwn(c, uuid)
	if err != nil {
		return nil, err
	}
	access, err := c.AccessTo(s.TeamID)
	if err != nil {
		return nil, err
	}
	if !access.WholeTeam() {
		return nil, webauth.Forbidden
	}
	return s, nil
}

func find(c *webauth.Context, teams []int64, uuid string) (*Server, error) {
	ids, err := models.Pluck[models.Server, int64](c, "id", "id LIMIT 1", "uuid=$1 AND team_id=ANY($2)", uuid, teams)
	if err == nil && len(ids) == 0 {
		err = webauth.Missing("Server")
	}
	if err != nil {
		return nil, err
	}
	return Load(c, c.App.DB, ids[0])
}

// Load reads a server without a check of its team.
func Load(ctx context.Context, db *sql.DB, id int64) (*Server, error) {
	state, err := serverstate.Load(ctx, db, id)
	if err != nil {
		return nil, err
	}
	s := &Server{Server: state}
	var row, settings []byte
	if err := db.QueryRowContext(ctx, `SELECT to_json(s),to_json(t) FROM servers s JOIN server_settings t ON t.server_id=s.id WHERE s.id=$1 ORDER BY t.id LIMIT 1`, id).Scan(&row, &settings); err != nil {
		return nil, err
	}
	if s.Row, err = object(row); err != nil {
		return nil, err
	}
	s.Settings, err = object(settings)
	return s, err
}

func object(raw []byte) (*apiwrite.Map, error) {
	value, err := apiwrite.Decode(raw)
	if err != nil {
		return nil, err
	}
	m, ok := value.(*apiwrite.Map)
	if !ok {
		return nil, errors.New("servers: a row is not an object")
	}
	return m, nil
}

// Text returns a text column, or "" for null.
func (s *Server) Text(column string) string { return apiwrite.String(s.Row.Get(column)) }

// Setting returns a text or number setting, or "" for null.
func (s *Server) Setting(column string) string { return apiwrite.String(s.Settings.Get(column)) }

// Is returns a boolean setting.
func (s *Server) Is(column string) bool { return apiwrite.Bool(s.Settings.Get(column)) }

// Number returns a whole number setting.
func (s *Server) Number(column string) int64 {
	n, _ := s.Settings.Get(column).(int64)
	return n
}

// Time parses a time column of Row or Settings. The zero time is null.
func Time(value any) time.Time {
	text, _ := value.(string)
	at, err := time.Parse("2006-01-02T15:04:05.999999", text)
	if err != nil {
		at, _ = time.Parse(time.RFC3339Nano, text)
	}
	return at.UTC()
}

var state serverstate.Env

// Functional is isFunctional().
func (s *Server) Functional() bool { return state.Functional(s.Server) }

// ProxySet is proxySet().
func (s *Server) ProxySet() bool { return state.ProxySet(s.Server) }

// CanHostResources is canHostResources().
func (s *Server) CanHostResources() bool { return !s.IsBuild() }

// IsLocalhost is isLocalhost().
func (s *Server) IsLocalhost() bool { return s.IP == "host.docker.internal" || s.ID == 0 }

func filled(value any) bool {
	text, isText := value.(string)
	return value != nil && (!isText || strings.TrimSpace(text) != "")
}

// TraefikOutdated is hasCurrentTraefikOutdatedInfo().
func (s *Server) TraefikOutdated() bool {
	info, _ := s.Row.Get("traefik_outdated_info").(*apiwrite.Map)
	if s.ProxyType() != "TRAEFIK" || info == nil {
		return false
	}
	version := strings.TrimLeft(s.Text("detected_traefik_version"), "v")
	return filled(version) && strings.TrimLeft(apiwrite.String(info.Get("current")), "v") == version &&
		slices.Contains([]any{"patch_update", "minor_upgrade"}, info.Get("type"))
}

// SentinelStatus is sentinelStatus().
func (s *Server) SentinelStatus(now time.Time) string {
	live := s.SentinelLive(now)
	if s.SentinelWaiting.Valid {
		if live = s.SentinelWaiting.Time.After(now.Add(-s.firstReport())); live {
			return "waiting"
		}
	}
	if live {
		return "in_sync"
	}
	return "out_of_sync"
}

// firstReport is firstSentinelReportTimeoutSeconds().
func (s *Server) firstReport() time.Duration {
	return time.Duration(max(30, s.SentinelPushInterval+30)) * time.Second
}

func (s *Server) pendingProxyConfiguration() bool {
	if s.Proxy.Get("status") != "running" {
		return false
	}
	if apiwrite.Bool(s.Proxy.Get("certificates_restart_required")) {
		return true
	}
	saved, applied := s.Proxy.Get("last_saved_settings"), s.Proxy.Get("last_applied_settings")
	return filled(saved) && filled(applied) && saved != applied
}

// p384Certificates is proxyRequestsP384Certificates(). known is false when the configuration does not tell it.
func (s *Server) p384Certificates() (requested, known bool) {
	configuration, option := apiwrite.String(s.Proxy.Get("last_saved_proxy_configuration")), ""
	switch s.ProxyType() {
	case "TRAEFIK":
		if strings.Contains(configuration, "--certificatesresolvers.letsencrypt.") {
			option = "--certificatesresolvers.letsencrypt.acme.keytype="
		}
	case "CADDY":
		if configuration != "" {
			option = "caddy.key_type="
		}
	}
	switch {
	case option == "":
		return false, false
	case strings.Contains(configuration, option+"EC384") || strings.Contains(configuration, option+"p384"):
		return true, true
	}
	return false, !strings.Contains(configuration, option)
}

// Admin tells whether the user is an admin or an owner of the team of the server. All policies of a server except view,
// transfer and placeResource ask for this.
func (s *Server) Admin(c *webauth.Context) bool {
	team := c.User.TeamByID(s.TeamID)
	return team != nil && team.Admin()
}

// Authorize is $this->authorize() for a policy that needs an admin of the team of the server.
func (s *Server) Authorize(c *webauth.Context) error {
	if !s.Admin(c) {
		return webauth.Forbidden
	}
	return nil
}

// weakKey tells whether the private key of the server is weak. A key that cannot be read is not.
func (s *Server) weakKey(c *webauth.Context) (bool, error) {
	if !s.PrivateKeyID.Valid {
		return false, nil
	}
	key, err := models.Find[models.PrivateKey](c, s.PrivateKeyID.Int64)
	if err != nil || key == nil {
		return false, err
	}
	private, err := key.PrivateKey.Open(c.App.Crypt)
	return err == nil && sshkeys.Weak(private), nil
}

package remote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"

	"app/internal/phpvalue"
)

// ErrServerNotFound is returned by LoadServer for a missing or deleted server.
var ErrServerNotFound = errors.New("server not found")

// Server is the part of the servers and server_settings rows that a connection needs.
// LoadServer applies the attribute getters of the PHP model, so User, IP and Port are clean.
type Server struct {
	ID           int64 // 0 is the localhost server
	UUID         string
	Name         string
	TeamID       int64
	PrivateKeyID sql.NullInt64
	User         string
	IP           string
	Port         int
	Unreachable  int
	Settings     Settings
	// Enabling is for a caller whose open transaction enables the server. The connection that checks the saved flag cannot see it.
	Enabling bool
	// IsNode is for a server of a cluster. It has no server_settings row, so no disabled flag and no pinned host key.
	IsNode bool

	transferredAway bool
}

// Settings mirrors the connection columns of server_settings.
type Settings struct {
	ID                int64
	CloudflareTunnel  bool
	ForceDisabled     bool
	Reachable         bool
	Usable            bool
	ConnectionTimeout sql.NullInt64
	HostKey           sql.NullString
	HostKeyDisabled   bool
	HostKeyEnforced   bool
}

// Querier is a *sql.DB, *sql.Conn or *sql.Tx.
type Querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

var (
	invalidUser = regexp.MustCompile(`[^A-Za-z0-9.\-_]`)
	invalidIP   = regexp.MustCompile(`[^0-9a-zA-Z.:%-]`)
	notDigit    = regexp.MustCompile(`[^0-9]`)
)

// LoadServer reads a server by id. The caller must check that the actor may use the server.
func LoadServer(ctx context.Context, db Querier, id int64) (*Server, error) {
	return loadServer(ctx, db, `s.id = $1 AND s.deleted_at IS NULL`, id)
}

// LoadServerWithTrashed also finds a soft-deleted server, for jobs that clean up after a deletion.
func LoadServerWithTrashed(ctx context.Context, db Querier, id int64) (*Server, error) {
	return loadServer(ctx, db, `s.id = $1`, id)
}

func loadServer(ctx context.Context, db Querier, where string, id int64) (*Server, error) {
	s := &Server{}
	var port string
	var metadata []byte
	err := db.QueryRowContext(ctx, `SELECT s.id, s.uuid, s.name, s.team_id, s.private_key_id, s."user", s.ip, s.port::text,
			s.unreachable_count, s.server_metadata, t.id, t.is_cloudflare_tunnel, t.force_disabled, t.is_reachable, t.is_usable,
			t.connection_timeout, t.ssh_host_key, t.is_ssh_host_key_check_disabled, t.is_ssh_host_key_check_enforced
		FROM servers s JOIN server_settings t ON t.server_id = s.id WHERE `+where+` ORDER BY t.id LIMIT 1`, id).
		Scan(&s.ID, &s.UUID, &s.Name, &s.TeamID, &s.PrivateKeyID, &s.User, &s.IP, &port,
			&s.Unreachable, &metadata, &s.Settings.ID, &s.Settings.CloudflareTunnel, &s.Settings.ForceDisabled, &s.Settings.Reachable, &s.Settings.Usable,
			&s.Settings.ConnectionTimeout, &s.Settings.HostKey, &s.Settings.HostKeyDisabled, &s.Settings.HostKeyEnforced)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrServerNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", id, err)
	}
	s.User = invalidUser.ReplaceAllString(s.User, "")
	s.IP = invalidIP.ReplaceAllString(s.IP, "")
	s.Port, _ = strconv.Atoi(notDigit.ReplaceAllString(port, ""))
	var parsed struct{ Transfer struct{ Status string } }
	if len(metadata) > 0 && json.Unmarshal(metadata, &parsed) == nil {
		s.transferredAway = parsed.Transfer.Status == "transferred"
	}
	return s, nil
}

func (s *Server) IsNonRoot() bool { return s.User != "root" }

func (s *Server) isIPv6() bool { return strings.Contains(s.IP, ":") }

// IsTransferredAway tells if another Coolify instance manages the host now.
func (s *Server) IsTransferredAway() bool { return s.transferredAway }

// AssertNotTransferredAway stops an action that changes the host, its cloud server, its tunnel or its DNS records.
func (s *Server) AssertNotTransferredAway() error {
	if s.transferredAway {
		return &Error{Message: "This server is managed by another Coolify instance."}
	}
	return nil
}

// PlaceholderIPs are the addresses of a server without an address, as a list in SQL: blank and Server::PLACEHOLDER_IPS.
const PlaceholderIPs = `('','1.2.3.4','0.0.0.0','::')`

// FunctionalServer is Functional in SQL, for the server s with its settings t.
const FunctionalServer = `COALESCE(t.is_reachable AND t.is_usable AND NOT t.force_disabled AND btrim(COALESCE(s.ip,'')) NOT IN ` + PlaceholderIPs + `,false)`

// Functional is isFunctional() without the removal of the SSH socket, see FunctionalOrClose.
func (s *Server) Functional() bool {
	return s.Settings.Reachable && s.Settings.Usable && !s.Settings.ForceDisabled && !s.HasPlaceholderIP()
}

// FunctionalOrClose is isFunctional(): it also removes the SSH socket of a server that is not functional.
func (s *Server) FunctionalOrClose() bool {
	if s.Functional() {
		return true
	}
	if os.Remove(muxSocket(s)) == nil {
		log.Printf("removed the SSH socket of server %d, which is not functional", s.ID)
	}
	return false
}

// HasPlaceholderIP tells if the cloud provider did not report an address yet.
func (s *Server) HasPlaceholderIP() bool {
	switch phpvalue.Trim(s.IP) {
	case "", "1.2.3.4", "0.0.0.0", "::":
		return true
	}
	return false
}

// Skip is skipServer() of PHP: scheduled jobs leave these servers alone.
func (s *Server) Skip() bool { return s.HasPlaceholderIP() || s.Settings.ForceDisabled }

// NormalizeIP is Server::normalizeIp() of PHP, the form in which an address is stored.
func NormalizeIP(value string) string {
	value = phpvalue.Trim(invalidIP.ReplaceAllString(value, ""))
	if address, err := netip.ParseAddr(value); err == nil && address.Is6() && address.Zone() == "" {
		return address.String()
	}
	return value
}

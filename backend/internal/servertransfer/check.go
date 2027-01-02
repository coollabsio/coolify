package servertransfer

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/remote"
	"app/internal/servers"
	"app/internal/sqltext"
	"app/models"
)

// SchemaVersion is ServerTransferBundle::SCHEMA_VERSION.
const SchemaVersion = 2
const oldestSchemaVersion = 1

func supportsSchemaVersion(version int64) bool {
	return version >= oldestSchemaVersion && version <= SchemaVersion
}

// ImportCheck is one condition for the import of a server. Field is the part of the bundle that a problem is about.
type ImportCheck struct{ Field, Label, Problem string }

func (i ImportCheck) fields() *apiwrite.Map {
	if i.Problem == "" {
		return apiwrite.M("label", i.Label, "ok", true, "message", nil)
	}
	return apiwrite.M("label", i.Label, "ok", false, "message", i.Problem)
}

// ImportChecks is ServerTransferImporter::importChecks(). archive is the copy that this instance kept when it
// transferred the server away, which the import replaces. The uuid is empty for an import with new ones.
func ImportChecks(u *apiwrite.Unit, uuid, ip string, team, port int64) (checks []ImportCheck, archive *models.Server, err error) {
	limit, err := u.ServerLimitReached(team)
	if err != nil {
		return nil, nil, err
	}
	slot := ImportCheck{Field: "server", Label: "the team can have one more server"}
	if limit {
		slot.Problem = "Server limit reached for your subscription."
	}
	name := ImportCheck{Field: "server.uuid", Label: "no server with the same UUID exists"}
	existing, err := models.List[models.Server](models.WithTrashed(u.Ctx), "id", "uuid=$1 AND uuid<>''", uuid)
	if err != nil {
		return nil, nil, err
	}
	var except *int64
	if len(existing) > 0 {
		server := existing[0]
		trashed, away := server.DeletedAt != nil, server.IsTransferredAway()
		switch {
		case !trashed && away && server.TeamID == team:
			archive, except, name.Label = server, &server.ID, "the archived copy of this server on this instance is replaced"
		case trashed:
			name.Problem = "The server with UUID " + uuid + " is still being deleted on this instance. Wait a minute, then transfer again."
		case away:
			name.Problem = "Another team of this instance has the archived copy of this server. Transfer the server into that team, or delete the archive there first."
		default:
			name.Problem = "A server with UUID " + uuid + " already exists on this instance. Delete/transfer it first, or import with preserve_uuids=false."
		}
	}
	address := ImportCheck{Field: "server.ip", Label: "no server with the same IP and SSH port exists"}
	used, err := servers.EndpointInUse(u, ip, port, except)
	if err != nil {
		return nil, nil, err
	}
	if used {
		address.Problem = fmt.Sprintf("A server with IP/domain %s and SSH port %d already exists on this instance. Remove it first.", ip, port)
	}
	return []ImportCheck{slot, name, address}, archive, nil
}

// probe opens a TCP connection to the SSH port of the server. On Coolify Cloud
// it refuses private, loopback and link-local addresses, so users cannot scan
// the network of Cloud. A name is resolved once, and the connection uses that
// address, so DNS cannot change it in between.
func probe(c *apiwrite.Call, ip string, port int64) (connected, allowed bool) {
	host := remote.NormalizeIP(ip)
	if c.Cloud {
		address, err := netip.ParseAddr(host)
		if err != nil {
			if address, err = resolve(c.Ctx, host); err != nil {
				return false, false
			}
		}
		host = address.String()
		if address.Zone() != "" || c.HTTP.Validate(c.Ctx, outbound.Rule{}, "ip", "http://"+net.JoinHostPort(host, strconv.FormatInt(port, 10)), "") != "" {
			return false, false
		}
	}
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(c.Ctx, "tcp", net.JoinHostPort(host, strconv.FormatInt(port, 10)))
	if err != nil {
		return false, true
	}
	conn.Close()
	return true, true
}

// resolve is resolveHostToIp(): the first IPv4 address, or else the first IPv6 address.
func resolve(ctx context.Context, host string) (netip.Addr, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil || len(addresses) == 0 {
		if addresses, err = net.DefaultResolver.LookupNetIP(ctx, "ip6", host); err != nil {
			return netip.Addr{}, err
		}
	}
	if len(addresses) == 0 {
		return netip.Addr{}, &net.DNSError{Err: "no address", Name: host, IsNotFound: true}
	}
	return addresses[0].Unmap(), nil
}

// CheckImport tells whether this instance can import a server. The result are
// the checks and the messages of the failed ones. Call Commit before, because it
// waits for the connection.
func CheckImport(c *apiwrite.Call, uuid, ip string, port, version int64) (checks []any, failed []string, err error) {
	bundle := ImportCheck{Label: "the transfer bundle version is supported"}
	if !supportsSchemaVersion(version) {
		bundle.Problem = fmt.Sprintf("This instance reads transfer bundle versions %d to %d, but the source sends version %d. Upgrade both instances to the same Coolify version.", oldestSchemaVersion, SchemaVersion, version)
	}
	connected, allowed := probe(c, ip, port)
	more, _, err := ImportChecks(c.Unit, uuid, ip, c.P.TeamID, port)
	if err != nil {
		return nil, nil, err
	}
	ssh := ImportCheck{Label: fmt.Sprintf("the target can reach the SSH port of the server (%s:%d)", ip, port)}
	switch {
	case connected:
	case !allowed:
		ssh.Problem = "This instance cannot connect to " + ip + ": it is a private, loopback, or link-local address, or it does not resolve to a public IPv4 address. Use the public IP address of the server."
	default:
		ssh.Problem = fmt.Sprintf("This instance cannot reach the server at %s:%d. Allow SSH from this instance to the server, then transfer again.", ip, port)
	}
	for _, check := range append(append([]ImportCheck{bundle}, more...), ssh) {
		checks = append(checks, check.fields())
		if check.Problem != "" {
			failed = append(failed, check.Problem)
		}
	}
	return checks, failed, nil
}

// MissingSystemSources are the uuids that name no system-wide Git source here.
func MissingSystemSources(u *apiwrite.Unit, kind string, uuids []any) ([]any, error) {
	missing := []any{}
	for _, uuid := range uuids {
		found, err := u.Exists(sqltext.Name(kind)+" WHERE is_system_wide AND uuid=$1", apiwrite.String(uuid))
		if err != nil {
			return nil, err
		}
		if !found {
			missing = append(missing, uuid)
		}
	}
	return missing, nil
}

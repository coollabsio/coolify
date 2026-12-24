package dns

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/netip"
	"strings"

	"app/internal/phpvalue"
)

// Addresses is ServerDnsAddresses::addresses(): the addresses that DNS records
// of the resources of a server point to. The public addresses in the settings
// come before the SSH address, and a tunnel hides the SSH address.
type Addresses struct {
	V4, V6 string
	// Target is serverDnsTargetIp(): the resolved address of the server, or the configured host name when it does not resolve.
	Target string
}

// Querier is a *sql.DB or *sql.Tx.
type Querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// ServerAddresses reads the addresses of a server. The Coolify host has its
// public addresses in the instance settings. A deleted server has none.
func ServerAddresses(ctx context.Context, db Querier, server int64) (Addresses, error) {
	var ssh string
	var public4, public6 sql.NullString
	var tunnel sql.NullBool
	err := db.QueryRowContext(ctx, `SELECT s.ip,
 CASE WHEN s.id=0 THEN i.public_ipv4 ELSE t.public_ipv4 END, CASE WHEN s.id=0 THEN i.public_ipv6 ELSE t.public_ipv6 END, t.is_cloudflare_tunnel
 FROM servers s LEFT JOIN server_settings t ON t.server_id=s.id LEFT JOIN instance_settings i ON i.id=0
 WHERE s.id=$1 AND s.deleted_at IS NULL`, server).Scan(&ssh, &public4, &public6, &tunnel)
	if errors.Is(err, sql.ErrNoRows) {
		return Addresses{}, nil
	}
	if err != nil {
		return Addresses{}, err
	}
	return resolveAddresses(ctx, falsy(public4.String), falsy(public6.String), serverIP(ssh), tunnel.Bool), nil
}

func falsy(value string) string {
	if value == "0" {
		return ""
	}
	return value
}

// serverIP is the ip accessor of the Server model.
func serverIP(value string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || strings.ContainsRune(".:%-", r) {
			return r
		}
		return -1
	}, value)
}

func resolveAddresses(ctx context.Context, public4, public6, ssh string, tunnel bool) Addresses {
	if tunnel {
		ssh = ""
	}
	configured := public4
	if configured == "" {
		configured = public6
	}
	if configured == "" {
		configured = ssh
	}
	target := hostAddress(ctx, configured)
	if target == "" {
		target = phpvalue.Trim(configured)
	}
	out := Addresses{Target: target}
	out.add(target)
	out.add(public4)
	out.add(public6)
	// Avoid the second lookup when both families are known already.
	if public4 == "" || public6 == "" {
		out.add(hostAddress(ctx, ssh))
	}
	return out
}

func (a *Addresses) add(value string) {
	ip, ok := parseIP(value)
	switch {
	case !ok:
	case ip.Is4() && a.V4 == "":
		a.V4 = value
	case ip.Is6() && a.V6 == "":
		a.V6 = value
	}
}

// Public are the addresses that a DNS provider may publish, IPv4 first.
func (a Addresses) Public() []string {
	list := []string{}
	for _, value := range []string{a.V4, a.V6} {
		if IsPublic(value) {
			list = append(list, value)
		}
	}
	return list
}

// Content is recordContent($requested): the public address that equals the
// requested one, or "".
func (a Addresses) Content(requested string) string {
	for _, address := range a.Public() {
		if SameAddress(address, requested) {
			return address
		}
	}
	return ""
}

// First is recordContent() without a request: the first public address, or "".
func (a Addresses) First() string {
	if list := a.Public(); len(list) > 0 {
		return list[0]
	}
	return ""
}

func parseIP(value string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(value)
	return ip, err == nil && ip.Zone() == ""
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// IsPublic is DnsRecordHints::isPublicAddress(): filter_var with its private
// and reserved range flags, and the CGNAT and multicast checks.
func IsPublic(address string) bool {
	ip, ok := parseIP(address)
	if !ok {
		return false
	}
	ip = ip.Unmap()
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
		return false
	}
	if ip.Is4() {
		first := ip.As4()[0]
		return first != 0 && first < 240 && !cgnat.Contains(ip)
	}
	return true
}

// SameAddress is DnsRecordHints::sameAddress(): addresses compare in binary
// form, other values as text.
func SameAddress(a, b string) bool {
	first, ok1 := parseIP(phpvalue.Trim(a))
	second, ok2 := parseIP(phpvalue.Trim(b))
	if ok1 && ok2 {
		return first == second
	}
	return a == b
}

// hostAddress returns an IP literal unchanged. A host name needs one DNS query,
// IPv4 first. PHP keeps that answer for 60 seconds. Go asks the resolver again.
func hostAddress(ctx context.Context, value string) string {
	value = strings.Trim(phpvalue.Trim(value), "[]")
	if value == "" {
		return ""
	}
	if _, ok := parseIP(value); ok {
		return value
	}
	for _, family := range []string{"ip4", "ip6"} {
		if found, err := net.DefaultResolver.LookupNetIP(ctx, family, value); err == nil && len(found) > 0 {
			return found[0].Unmap().String()
		}
	}
	return ""
}

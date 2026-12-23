package apidns

import (
	"context"
	"net"
	"net/netip"
	"strings"

	"app/internal/phpvalue"
)

// addresses mirrors ServerDnsAddresses. The public addresses in the settings
// come before the SSH address, and a tunnel hides the SSH address.
type addresses struct{ v4, v6 string }

func resolveAddresses(ctx context.Context, public4, public6, ssh string, tunnel bool) addresses {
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
	var out addresses
	out.add(target)
	out.add(public4)
	out.add(public6)
	// Avoid the second lookup when both families are known already.
	if public4 == "" || public6 == "" {
		out.add(hostAddress(ctx, ssh))
	}
	return out
}

func (a *addresses) add(value string) {
	ip, ok := parseIP(value)
	switch {
	case !ok:
	case ip.Is4() && a.v4 == "":
		a.v4 = value
	case ip.Is6() && a.v6 == "":
		a.v6 = value
	}
}

func (a addresses) public() []string {
	list := []string{}
	for _, value := range []string{a.v4, a.v6} {
		if ip, ok := parseIP(value); ok && isPublic(ip) {
			list = append(list, value)
		}
	}
	return list
}

func parseIP(value string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(value)
	return ip, err == nil && ip.Zone() == ""
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// isPublic combines filter_var with its private and reserved range flags and
// the CGNAT and multicast checks of DnsRecordHints.
func isPublic(ip netip.Addr) bool {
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

package outbound

import (
	"context"
	"net/netip"
	"strings"

	"app/internal/phpvalue"
)

// HostStatus is the result of SafeWebhookUrl::checkConnectionHost().
type HostStatus string

const (
	HostAllowed    HostStatus = "allowed"
	HostBlocked    HostStatus = "blocked"
	HostLinkLocal  HostStatus = "link_local"
	HostUnresolved HostStatus = "unresolved"
	HostInvalid    HostStatus = "invalid" // Not a host name or address.
)

// CheckSMTPHost is the check in SafeSmtpHost::validate().
func (c *Client) CheckSMTPHost(ctx context.Context, host string) HostStatus {
	_, status := c.SMTPAddress(ctx, host)
	return status
}

// SMTPAddress is SafeSmtpHost::connectionAddress(): the address to connect to when the host is allowed.
func (c *Client) SMTPAddress(ctx context.Context, host string) (string, HostStatus) {
	host = phpvalue.Trim(host)
	if ip, ok := ParseIP(strings.Trim(host, "[]")); ok && ip.Is6() {
		host = ip.String()
	} else {
		host = strings.TrimSuffix(strings.ToLower(host), ".")
	}
	if !validHost(host) {
		return "", HostInvalid
	}
	rule, s := c.SMTPHost(), c.loadSettings(ctx)
	if blockedHost(rule, host) && !s.allowedHost(rule, host) {
		return "", HostBlocked
	}
	ips := []netip.Addr(nil)
	if ip, ok := ParseIP(host); ok {
		ips = []netip.Addr{ip}
	} else if ips = c.lookup(ctx, s, rule, host); len(ips) == 0 {
		return "", HostUnresolved
	}
	for _, ip := range ips {
		if s.allowedIP(rule, ip, host) {
			continue
		}
		if linkLocal(ip) {
			return "", HostLinkLocal
		}
		return "", HostBlocked
	}
	for _, ip := range ips {
		if ip.Is4() {
			return ip.String(), HostAllowed
		}
	}
	return ips[0].String(), HostAllowed
}

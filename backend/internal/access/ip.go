package access

import (
	"context"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Same edge ranges as isCloudflareIp in bootstrap/helpers/shared.php.
const cloudflare = "173.245.48.0/20,103.21.244.0/22,103.22.200.0/22,103.31.4.0/22," +
	"141.101.64.0/18,108.162.192.0/18,190.93.240.0/20,188.114.96.0/20," +
	"197.234.240.0/22,198.41.128.0/17,162.158.0.0/15,104.16.0.0/13,104.24.0.0/14," +
	"172.64.0.0/13,131.0.72.0/22,2400:cb00::/32,2606:4700::/32,2803:f800::/32," +
	"2405:b500::/32,2405:8100::/32,2a06:98c0::/29,2c0f:f248::/32"

// ClientIP mirrors client_ip. Forwarded addresses are meaningful only when
// the TCP peer is a trusted proxy. Use the nearest hop added by that peer.
func ClientIP(r *http.Request, trustedProxies string, cloud bool) netip.Addr {
	peer := parseIP(r.RemoteAddr)
	hop := peer
	if header := strings.Join(r.Header.Values("X-Forwarded-For"), ","); header != "" && proxyHosts.trusted(r.Context(), peer.Unmap(), trustedProxies) {
		chain := strings.Split(header, ",")
		for i := len(chain) - 1; i >= 0; i-- {
			value := strings.TrimSpace(chain[i])
			if value == "" {
				continue
			}
			forwarded := parseIP(value)
			if !forwarded.IsValid() {
				break
			}
			hop = forwarded
			if forwarded != peer {
				break
			}
		}
	}
	if cf, err := netip.ParseAddr(r.Header.Get("CF-Connecting-IP")); err == nil && cf.Zone() == "" && (cloud || allowedIP(hop, cloudflare)) {
		return cf
	}
	return hop
}

func parseIP(value string) netip.Addr {
	if host, _, err := net.SplitHostPort(value); err == nil {
		value = host
	}
	ip, _ := netip.ParseAddr(strings.Trim(value, "[]"))
	if ip.Zone() != "" {
		return netip.Addr{}
	}
	return ip
}

type proxyEntry struct {
	addresses []netip.Addr
	expires   time.Time
}

type proxyCache struct {
	mu      sync.Mutex
	entries map[string]proxyEntry
	now     func() time.Time
	lookup  func(context.Context, string, string) ([]netip.Addr, error)
}

var proxyHosts = proxyCache{now: time.Now, lookup: net.DefaultResolver.LookupNetIP}

// Like trustedProxySubnets, cache both resolved and empty answers for ten seconds.
func (c *proxyCache) resolve(ctx context.Context, host string) []netip.Addr {
	key := strings.ToLower(host)
	c.mu.Lock()
	entry, ok := c.entries[key]
	c.mu.Unlock()
	if ok && c.now().Before(entry.expires) {
		return entry.addresses
	}

	// DNS may block. Do not hold up requests for other proxies.
	ips, _ := c.lookup(ctx, "ip", host)
	if ctx.Err() != nil {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if current, ok := c.entries[key]; ok && now.Before(current.expires) {
		return current.addresses
	}
	if c.entries == nil {
		c.entries = make(map[string]proxyEntry)
	}
	maps.DeleteFunc(c.entries, func(_ string, entry proxyEntry) bool { return !now.Before(entry.expires) })
	// A single trusted_proxies setting is limited to 2,000 characters.
	if len(c.entries) < 1024 {
		c.entries[key] = proxyEntry{addresses: ips, expires: now.Add(10 * time.Second)}
	}
	return ips
}

func (c *proxyCache) trusted(ctx context.Context, peer netip.Addr, settings string) bool {
	if !peer.IsValid() {
		return false
	}
	if peer.IsLoopback() {
		return true
	}
	if strings.TrimSpace(settings) == "" {
		interfaces, _ := net.InterfaceAddrs()
		for _, addr := range interfaces {
			if network, err := netip.ParsePrefix(addr.String()); err == nil && network.Bits() > 0 && network.Contains(peer) {
				return true
			}
		}
		return false
	}
	for item := range strings.SplitSeq(settings, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			if prefix, err := netip.ParsePrefix(item); err == nil && prefix.Contains(peer) {
				return true
			}
			continue
		}
		if ip, err := netip.ParseAddr(item); err == nil {
			if ip.Unmap() == peer {
				return true
			}
			continue
		}
		ips := c.resolve(ctx, item)
		for _, ip := range ips {
			if ip.Unmap() == peer {
				return true
			}
		}
	}
	return false
}

func allowedIP(ip netip.Addr, list string) bool {
	hasEntries := false
	for entry := range strings.SplitSeq(list, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		hasEntries = true
		if entry == "0.0.0.0" || strings.HasPrefix(entry, "0.0.0.0/") {
			return true
		}
		if prefix, err := netip.ParsePrefix(entry); err == nil && prefix.Contains(ip) {
			return true
		}
		if exact, err := netip.ParseAddr(strings.Trim(entry, "[]")); err == nil && exact == ip {
			return true
		}
	}
	return !hasEntries
}

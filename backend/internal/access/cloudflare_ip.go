package access

import "net/netip"

// IsCloudflare is isCloudflareIp(): the address is an edge address of Cloudflare.
func IsCloudflare(ip netip.Addr) bool { return allowedIP(ip, cloudflare) }

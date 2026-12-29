package access

import (
	"context"
	"net/netip"
	"testing"
	"time"
)

func TestProxyAddressChanges(t *testing.T) {
	oldIP := netip.MustParseAddr("192.0.2.3")
	newIP := netip.MustParseAddr("2001:db8::1")
	now := time.Unix(0, 0)
	answers := []netip.Addr{oldIP}
	cache := proxyCache{
		now: func() time.Time { return now },
		lookup: func(ctx context.Context, network, name string) ([]netip.Addr, error) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return answers, nil
		},
	}
	check := func(peer netip.Addr, settings string, want bool) {
		t.Helper()
		if got := cache.trusted(t.Context(), peer, settings); got != want {
			t.Fatalf("at %v trusted(%v, %q) = %t, want %t", now, peer, settings, got, want)
		}
	}
	check(oldIP, "Proxy", true)
	answers = []netip.Addr{newIP}
	now = now.Add(9 * time.Second)
	check(oldIP, "proxy", true)
	check(oldIP, "2001:db8::1", false)
	check(newIP, "proxy", false)
	now = now.Add(time.Second)
	check(oldIP, "proxy", false)
	check(newIP, "proxy", true)
	now = now.Add(10 * time.Second)
	answers = nil
	check(newIP, "proxy", false)
	answers = []netip.Addr{newIP}
	check(newIP, "proxy", false)
	now = now.Add(10 * time.Second)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if cache.trusted(ctx, newIP, "proxy") {
		t.Fatal("cancelled lookup reused stale address")
	}
	check(newIP, "proxy", true)
}

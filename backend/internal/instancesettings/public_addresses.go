package instancesettings

import (
	"context"
	"net/netip"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// PublicAddresses gives the public addresses of this host to the commands that run at the start.
func PublicAddresses(ctx context.Context) [2]string { return DetectPublicAddresses(ctx) }

// DetectPublicAddresses is detect_public_ips(): the IPv4 and the IPv6 address of this host, or "".
func DetectPublicAddresses(ctx context.Context) (found [2]string) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var group sync.WaitGroup
	for i, family := range []string{"-4s", "-6s"} {
		group.Go(func() {
			output, _ := exec.CommandContext(ctx, "curl", family, "--max-time", "10", "https://ifconfig.io").Output()
			text := strings.Trim(string(output), " \t\n\r\x00\v")
			if ip, err := netip.ParseAddr(text); err == nil && ip.Zone() == "" && ip.Is4() == (i == 0) {
				found[i] = text
			}
		})
	}
	group.Wait()
	return found
}

// Package instancesettings has parts of the instance settings that the settings page and the start of the instance share.
package instancesettings

import (
	"context"
	"net/netip"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// PublicAddresses is detect_public_ips(): the IPv4 and the IPv6 address of this host, or "".
func PublicAddresses(ctx context.Context) (found [2]string) {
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

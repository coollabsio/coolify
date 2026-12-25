package websettings

import "context"

// PublicAddresses gives the public addresses of this host to the commands that run at the start.
func PublicAddresses(ctx context.Context) [2]string { return publicAddresses(ctx) }

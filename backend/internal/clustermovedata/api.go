// Package clustermovedata runs the remote steps of a move from a v4 server to a cluster (decision 0041):
// the data copy into Node volumes, the copy of the proxy certificates, and the forward of the v4 proxy to
// the cluster ingress while DNS still points to it. Package clustermove calls these functions.
package clustermovedata

import "app/models"

const (
	// MinimumHours is the time after a move before the DNS end may stop a forward. Some clients keep DNS
	// answers longer than the TTL.
	MinimumHours = 24
	// TraefikPriority is below the ACME challenge router and above every label router.
	TraefikPriority = 1000000
	// RenewalDays is the time before the end of a copied certificate that the move log tells the user.
	RenewalDays = 30
)

// CaddyIssuers are the issuer folders of Caddy: Let's Encrypt, and ZeroSSL, its fallback.
var CaddyIssuers = []string{"acme-v02.api.letsencrypt.org-directory", "acme.zerossl.com-v2-dv90"}

// VolumeSource is one v4 volume, bind mount, or directory mount with its source on the v4 server.
type VolumeSource struct {
	Name      string
	Source    string
	HostPath  bool
	MountPath string
}

// VolumePair joins a v4 source with the Node volume that receives its data.
type VolumePair struct {
	Source VolumeSource
	Volume *models.NodeVolume
	Node   *models.Node // Optional; the Node of Volume.NodeID is used when nil.
}

// Route is a public domain of a moved resource, as the forward uses it.
type Route struct {
	Scheme string // "http" or "https"
	Host   string
	Path   string // Empty, or a prefix as "/api".
}

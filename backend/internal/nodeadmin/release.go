// Package nodeadmin has the actions of a cluster server that need SSH or a Sentinel release: the delete, the upgrade of Sentinel, its
// logs and its metrics.
package nodeadmin

import (
	"context"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodesetup"
	"app/internal/phpvalue"
	"app/models"
)

var (
	stableVersion = regexp.MustCompile(`\A(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)\z`)
	imageDigest   = regexp.MustCompile(`@(sha256:[a-f0-9]{64})\z`)
	imageTag      = regexp.MustCompile(`:([a-zA-Z0-9._-]+)\z`)
)

// Release is the Sentinel that Coolify installs on the servers of a cluster.
type Release struct{ Version, Digest, Image string }

// LatestRelease is the pinned release of this Coolify version. It is nil when Nodes are off, or when the environment sets an image
// without a digest or a version that is no release: such an image cannot be compared.
func LatestRelease(ctx context.Context) (*Release, error) {
	enabled, err := clusternode.Enabled(ctx)
	if err != nil || !enabled {
		return nil, err
	}
	image, version := nodesetup.SentinelImage(), nodesetup.SentinelVersion()
	digest := imageDigest.FindStringSubmatch(image)
	if digest == nil || !stableVersion.MatchString(version) {
		return nil, nil
	}
	return &Release{Version: version, Digest: digest[1], Image: image}, nil
}

// Label is the version and the image tag when it has one.
func Label(version, image string) string {
	image, _, _ = strings.Cut(image, "@")
	if tag := imageTag.FindStringSubmatch(image); tag != nil && version != "" {
		return version + " (" + tag[1] + ")"
	}
	return version
}

// RunningVersion is the version that Sentinel reported, or "".
func RunningVersion(node *models.Node) string {
	if version := phpvalue.OrEmpty(node.SentinelVersion); version != "" {
		return version
	}
	return apiwrite.String(clusternode.Metadata(node).Get("sentinel_version"))
}

// InstalledImage is the image of the last installation, or "".
func InstalledImage(node *models.Node) string {
	return apiwrite.String(clusternode.Metadata(node).Get("sentinel_host_image"))
}

// NeedsUpgrade tells whether the Node runs an older version, or another image of the same version.
func NeedsUpgrade(node *models.Node, release *Release) bool {
	running := RunningVersion(node)
	if release == nil || running == "" {
		return false
	}
	if !stableVersion.MatchString(running) {
		return true
	}
	if order := phpvalue.CompareVersions(running, release.Version); order != 0 {
		return order < 0
	}
	installed := InstalledImage(node)
	return installed != "" && identity(installed) != identity(release.Image)
}

func identity(image string) string {
	if digest := imageDigest.FindStringSubmatch(image); digest != nil {
		return digest[1]
	}
	return image
}

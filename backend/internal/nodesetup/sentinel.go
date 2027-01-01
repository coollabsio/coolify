package nodesetup

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/cryptreader"
	"app/internal/nodelink"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

// defaultImage is constants.sentinel.host_image. A digest pins the release, so versions.json does not matter.
const defaultImage = "ghcr.io/coollabsio/sentinel-host:1.2.8@sha256:2f4c93a47866ec328b1eb81be1b67a8524f593236b3044465a11e5373af363a9"

// connectTime is the time for Sentinel to connect after its installation.
const connectTime = 2 * time.Minute

var (
	validToken = regexp.MustCompile(`\A[a-zA-Z0-9._\-+=/]+\z`)
	validImage = regexp.MustCompile(`\A[a-zA-Z0-9][a-zA-Z0-9._:/-]*(@sha256:[a-f0-9]{64})?\z`)
)

// SentinelImage is the image that InstallSentinel installs.
func SentinelImage() string { return cmp.Or(os.Getenv("SENTINEL_HOST_IMAGE"), defaultImage) }

// SentinelVersion is the version that the binary of SentinelImage reports. Another image without SENTINEL_HOST_VERSION has it in its tag.
func SentinelVersion() string {
	if version := os.Getenv("SENTINEL_HOST_VERSION"); version != "" {
		return version
	}
	name, _, _ := strings.Cut(SentinelImage(), "@")
	return name[strings.LastIndex(name, ":")+1:]
}

// trustBundle returns the CA certificates that the Node must trust, with their version. During a rotation, these are two.
func TrustBundle(ctx context.Context) (version int64, certificates string, err error) {
	if version, err = nodelink.TrustBundleVersion(ctx, nil); err != nil {
		return 0, "", err
	}
	rotation, err := models.First[models.FluxCaRotation](ctx, "id DESC", "true")
	if err != nil {
		return 0, "", err
	}
	if rotation == nil {
		authority, err := nodelink.EnsureAuthority(ctx)
		if err != nil {
			return 0, "", err
		}
		return version, pemText(authority), nil
	}
	first, second := rotation.FromCertificateAuthorityID, rotation.FromCertificateAuthorityID
	switch rotation.Status {
	case "distributing", "switched":
		second = rotation.ToCertificateAuthorityID
	case "retiring", "completed":
		first, second = rotation.ToCertificateAuthorityID, rotation.ToCertificateAuthorityID
	}
	list, err := models.List[models.FluxCertificateAuthority](ctx, "version", "id IN ($1,$2)", first, second)
	if err != nil {
		return 0, "", err
	}
	if len(list) == 0 {
		return 0, "", errors.New("the CA certificates for the connection do not exist")
	}
	for _, authority := range list {
		certificates += pemText(authority)
	}
	return version, certificates, nil
}

func pemText(authority *models.FluxCertificateAuthority) string {
	return strings.TrimSpace(authority.CertificatePEM) + "\n"
}

// EnsureToken returns the login of the Sentinel at the assignment endpoint, which reads the UUID in it. The Node keeps a valid one.
func EnsureToken(u *apiwrite.Unit, node *models.Node) (string, error) {
	token := node.SentinelToken.Text(u.Crypt)
	if _, err := cryptreader.SerializedString(u.Crypt, token); err == nil && validToken.MatchString(token) {
		return token, nil
	}
	return NewToken(u, node)
}

// NewToken replaces the login of Sentinel. The old one stops at once, so the caller installs Sentinel again.
func NewToken(u *apiwrite.Unit, node *models.Node) (string, error) {
	payload, err := apiwrite.Encode(apiwrite.M("node_uuid", node.UUID, "nonce", rand.Text()))
	if err != nil {
		return "", err
	}
	token := u.Crypt.EncryptString(phpserialize.Text(string(payload)).Encode())
	return token, models.UpdateQuietly(u.Ctx, node, apiwrite.M("sentinel_token", token))
}

// MetricsEnabled tells whether Sentinel collects metrics. That is the default.

func MetricsEnabled(node *models.Node) bool {
	settings, _ := node.Settings.Decode().(*apiwrite.Map)
	if settings == nil || settings.Get("is_metrics_enabled") == nil {
		return true
	}
	return apiwrite.Bool(settings.Get("is_metrics_enabled"))
}

// CheckConnection opens a TLS connection from the Node to Coolify with the CA of Sentinel. Without it, Sentinel would be installed
// but never connect.
func CheckConnection(ctx context.Context, s *apiwrite.Service, node *models.Node) error {
	var address *url.URL
	var certificates string
	err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if address, err = nodelink.PublicURL(u.Ctx); err != nil {
			return &Failure{Shown: "Coolify has no valid address for the connections of servers. Set the Flux URL in Settings > Advanced.", Detail: err.Error()}
		}
		_, certificates, err = TrustBundle(u.Ctx)
		return err
	})
	if err != nil {
		return err
	}
	output, err := run(ctx, s.Remote, node, hostCommand(node, connectionScript(certificates, address.String())), time.Minute)
	if err != nil {
		return err
	}
	if strings.Contains(output, "flux-tls-ok") {
		return nil
	}
	hint := fmt.Sprintf("Allow TCP port %s from this server to Coolify, or change the Flux URL in Settings > Advanced.", cmp.Or(address.Port(), "443"))
	if strings.Contains(output, "SSL certificate problem") {
		hint = "The server reached Coolify, but does not trust its certificate. Retry the installation. If it fails again, restart Coolify."
	}
	return &Failure{fmt.Sprintf("The server cannot reach Coolify at %s. %s", address.Host, hint), output}
}

func connectionScript(certificates, address string) string {
	return script("connection.sh", "certificate", remote.Quote(encoded(certificates)), "url", remote.Quote(address+"/"))
}

type installation struct {
	token, endpoint, image, certificates string
	bundle                               int64
	metrics                              bool
}

func (i installation) environment() string {
	metrics := strconv.FormatBool(i.metrics)
	return strings.Join([]string{
		"TOKEN=" + i.token,
		"PUSH_ENDPOINT=" + i.endpoint,
		"PUSH_ENABLED=false",
		"FLUX_CA_PATH=/etc/coolify/sentinel-flux-ca.pem",
		"FLUX_TRUST_BUNDLE_VERSION=" + strconv.FormatInt(i.bundle, 10),
		"CONTROL_PLANE_ENABLED=true",
		"COLLECTOR_ENABLED=" + metrics,
		"STORAGE_ENABLED=" + metrics,
		"STORAGE_VOLUMES_ENABLED=false",
		"TRAFFIC_ENABLED=false",
		"SENTINEL_DEVELOPMENT=false",
	}, "\n") + "\n"
}

func (i installation) script() (string, error) {
	// The environment file has one variable in each line, so no value can have a line break.
	endpoint, err := url.Parse(i.endpoint)
	if err != nil || endpoint.Host == "" || endpoint.Scheme != "http" && endpoint.Scheme != "https" || strings.ContainsAny(i.endpoint, " \r\n\t") {
		return "", &Problem{Message: "The Coolify URL of this server must be an HTTP or HTTPS URL. Set it on the Sentinel page."}
	}
	if !validToken.MatchString(i.token) || !validImage.MatchString(i.image) || i.bundle < 1 {
		return "", errors.New("the Sentinel token, image or trust bundle version is not valid")
	}
	return script("sentinel.sh", "image", remote.Quote(i.image), "environment", encoded(i.environment()), "unit", encoded(script("sentinel.service")),
		"certificate", remote.Quote(encoded(i.certificates)), "version", remote.Quote(encoded(strconv.FormatInt(i.bundle, 10)))), nil
}

// InstallSentinel installs Sentinel, or replaces it. The script restores the earlier one when the new one does not start.
func InstallSentinel(ctx context.Context, s *apiwrite.Service, node *models.Node) error {
	install := installation{image: SentinelImage()}
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil {
			return err
		}
		if current == nil {
			return errGone
		}
		install.endpoint, install.metrics = phpvalue.OrEmpty(current.SentinelURL), MetricsEnabled(current)
		if install.token, err = EnsureToken(u, current); err != nil {
			return err
		}
		install.bundle, install.certificates, err = TrustBundle(u.Ctx)
		return err
	})
	if err != nil {
		return err
	}
	text, err := install.script()
	if err != nil {
		return err
	}
	if _, err := run(ctx, s.Remote, node, oneCommand(text), 10*time.Minute); err != nil {
		return err
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		// The cleanup of images keeps this image.
		_, err := clusternode.MergeMetadata(u.Ctx, node.ID, apiwrite.M("sentinel_host_image", install.image), apiwrite.M(
			"flux_trust_bundle_version", install.bundle, "flux_trust_bundle_acknowledged_at", u.Now(), "flux_trust_bundle_error", nil))
		return err
	})
}

// WaitForConnection returns when Sentinel has a connection and answers a command.
func WaitForConnection(ctx context.Context, s *apiwrite.Service, link nodelink.Link, id int64) error {
	last := error(nodelink.ErrOffline)
	for deadline := time.Now().Add(connectTime); ; {
		var node *models.Node
		if err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
			node, err = models.Find[models.Node](u.Ctx, id)
			return err
		}); err != nil {
			return err
		}
		if node == nil {
			return errGone
		}
		if node.IsReachable {
			if last = clusternode.RefreshInformation(ctx, s, link, node); last == nil {
				return nil
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			return &Failure{"The server did not connect to Coolify.", last.Error()}
		}
		if err := phpvalue.Sleep(ctx, time.Second); err != nil {
			return err
		}
	}
}

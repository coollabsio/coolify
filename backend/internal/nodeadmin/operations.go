package nodeadmin

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/internal/nodesetup"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

// TestConnection is PingFluxConnection::run() over the control link.
func TestConnection(ctx context.Context, link nodelink.Link, node *models.Node) (version string, latencyMs int64, err error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	started, nonce := time.Now(), phpvalue.UUID()
	result, err := nodelink.Send(ctx, link, node.UUID, &controlv1.Command{
		CommandType: protocol.CapabilitySystemPing,
		Payload:     &controlv1.Command_SystemPing{SystemPing: &controlv1.SystemPingRequest{Nonce: nonce}},
	})
	if err != nil {
		return "", 0, err
	}
	answer := result.GetSystemPing()
	if answer == nil || answer.GetNonce() != nonce || answer.GetSentinelVersion() == "" {
		return "", 0, Refusal("Sentinel returned an invalid ping response.")
	}
	return answer.GetSentinelVersion(), time.Since(started).Milliseconds(), nil
}

// RestartSentinel is Node::restartSentinel().
func RestartSentinel(ctx context.Context, s *apiwrite.Service, node *models.Node) error {
	_, err := s.Remote.Run(ctx, clusternode.SSH(node), []string{"systemctl restart sentinel.service"}, remote.Opts{DisableMultiplexing: true})
	return err
}

// RepairTrust is RepairFluxTrust::run().
func RepairTrust(ctx context.Context, s *apiwrite.Service, node *models.Node) error {
	var version int64
	var certificates string
	err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		version, certificates, err = nodesetup.TrustBundle(u.Ctx)
		return err
	})
	if err != nil {
		return err
	}
	script := repairScript(certificates, version)
	if _, err := runScript(ctx, s, node, script, 10*time.Minute); err != nil {
		return err
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil || current == nil {
			return err
		}
		return models.UpdateQuietly(u.Ctx, current, apiwrite.M("flux_trust_bundle_version", version,
			"flux_trust_bundle_acknowledged_at", u.Now(), "flux_trust_bundle_error", nil))
	})
}

func trustStaging(certificate string, version int64) string {
	encodedCertificate := remote.Quote(base64.StdEncoding.EncodeToString([]byte(certificate)))
	encodedVersion := remote.Quote(base64.StdEncoding.EncodeToString([]byte(strconv.FormatInt(version, 10))))
	return "printf %s " + encodedCertificate + " | base64 -d > /etc/coolify/sentinel-flux-ca.pem.new\n" +
		"chmod 0644 /etc/coolify/sentinel-flux-ca.pem.new\n" +
		"openssl x509 -in /etc/coolify/sentinel-flux-ca.pem.new -noout\n" +
		"printf %s " + encodedVersion + " | base64 -d > /etc/coolify/sentinel-flux-ca.version.new\n" +
		"chmod 0644 /etc/coolify/sentinel-flux-ca.version.new\n" +
		"grep -Eq '^[1-9][0-9]*$' /etc/coolify/sentinel-flux-ca.version.new\n"
}

func repairScript(certificate string, version int64) string {
	return `set -eu
umask 077

environment_file=/etc/coolify/sentinel.env
install -d -m 0700 /etc/coolify
backup_directory="$(mktemp -d /etc/coolify/.sentinel-repair.XXXXXX)"
completed=false
changed=false
was_active=false
was_enabled=false
had_environment=false
had_ca=false
had_ca_version=false

if systemctl is-active --quiet sentinel.service >/dev/null 2>&1; then was_active=true; fi
if systemctl is-enabled --quiet sentinel.service >/dev/null 2>&1; then was_enabled=true; fi

cleanup() {
    rm -f /etc/coolify/sentinel.env.new /etc/coolify/sentinel-flux-ca.pem.new /etc/coolify/sentinel-flux-ca.version.new
    rm -rf "$backup_directory"
}

restore_file() {
    if [ "$2" = true ]; then
        mv -f "$3" "$1" || true
    else
        rm -f "$1"
    fi
}

rollback() {
    exit_code=$?
    trap - EXIT
    if [ "$changed" = true ] && [ "$completed" != true ]; then
        systemctl stop sentinel.service || true
        if [ "$was_enabled" != true ]; then
            systemctl disable sentinel.service || true
        fi
        restore_file /etc/coolify/sentinel.env "$had_environment" "$backup_directory/sentinel.env"
        restore_file /etc/coolify/sentinel-flux-ca.pem "$had_ca" "$backup_directory/sentinel-flux-ca.pem"
        restore_file /etc/coolify/sentinel-flux-ca.version "$had_ca_version" "$backup_directory/sentinel-flux-ca.version"
        if [ "$was_enabled" = true ]; then
            systemctl enable sentinel.service || true
        fi
        if [ "$was_active" = true ]; then
            systemctl start sentinel.service || true
        fi
    fi
    cleanup
    exit "$exit_code"
}
trap rollback EXIT

test -r "$environment_file"
grep -v -E '^(FLUX_CA_PATH|FLUX_TRUST_BUNDLE_VERSION)=' "$environment_file" > /etc/coolify/sentinel.env.new || grep -Eq '^(FLUX_CA_PATH|FLUX_TRUST_BUNDLE_VERSION)=' "$environment_file"
printf '%s\n' 'FLUX_CA_PATH=/etc/coolify/sentinel-flux-ca.pem' 'FLUX_TRUST_BUNDLE_VERSION=` + strconv.FormatInt(version, 10) + `' >> /etc/coolify/sentinel.env.new
chmod 0600 /etc/coolify/sentinel.env.new
` + trustStaging(certificate, version) + `
if [ -e /etc/coolify/sentinel.env ]; then cp -a /etc/coolify/sentinel.env "$backup_directory/sentinel.env"; had_environment=true; fi
if [ -e /etc/coolify/sentinel-flux-ca.pem ]; then cp -a /etc/coolify/sentinel-flux-ca.pem "$backup_directory/sentinel-flux-ca.pem"; had_ca=true; fi
if [ -e /etc/coolify/sentinel-flux-ca.version ]; then cp -a /etc/coolify/sentinel-flux-ca.version "$backup_directory/sentinel-flux-ca.version"; had_ca_version=true; fi

changed=true
mv -f /etc/coolify/sentinel-flux-ca.pem.new /etc/coolify/sentinel-flux-ca.pem
mv -f /etc/coolify/sentinel-flux-ca.version.new /etc/coolify/sentinel-flux-ca.version
mv -f /etc/coolify/sentinel.env.new /etc/coolify/sentinel.env
systemctl restart sentinel.service
systemctl is-active --quiet sentinel.service

attempt=0
until curl --fail --silent --connect-timeout 2 --max-time 5 http://127.0.0.1:8888/api/health >/dev/null; do
    attempt=$((attempt + 1))
    if [ "$attempt" -ge 30 ]; then
        journalctl --unit sentinel.service --no-pager --lines 50
        exit 1
    fi
    sleep 1
done

completed=true
trap - EXIT
cleanup
`
}

// RotateToken gives Sentinel a new login and installs it again. A failed installation brings the old login back.
func RotateToken(ctx context.Context, s *apiwrite.Service, node *models.Node) error {
	var previous *models.Secret
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil {
			return err
		}
		if current == nil {
			return Refusal("The server no longer exists.")
		}
		previous = current.SentinelToken
		_, err = nodesetup.NewToken(u, current)
		return err
	})
	if err != nil {
		return err
	}
	installErr := nodesetup.InstallSentinel(ctx, s, node)
	if installErr == nil {
		return nil
	}
	// Also when the user closed the page, because the server still has the old login.
	restored := s.InTx(context.WithoutCancel(ctx), func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil || current == nil {
			return err
		}
		return models.UpdateQuietly(u.Ctx, current, apiwrite.M("sentinel_token", phpvalue.OrNil(previous.Text(u.Crypt))))
	})
	return errors.Join(installErr, restored)
}

// ConfigureMetrics is ConfigureSentinelMetrics::run().
func ConfigureMetrics(ctx context.Context, s *apiwrite.Service, node *models.Node, enabled bool) error {
	value := "false"
	if enabled {
		value = "true"
	}
	script := `set -eu
umask 077
environment=/etc/coolify/sentinel.env
test -f "$environment"
backup="$(mktemp "${environment}.backup.XXXXXX")"
staged="$(mktemp "${environment}.new.XXXXXX")"
trap 'rm -f "$backup" "$staged"' EXIT
cp -p "$environment" "$backup"
sed '/^COLLECTOR_ENABLED=/d; /^STORAGE_ENABLED=/d' "$environment" > "$staged"
printf 'COLLECTOR_ENABLED=%s\nSTORAGE_ENABLED=%s\n' ` + value + ` ` + value + ` >> "$staged"
mv -f "$staged" "$environment"
if ! systemctl restart sentinel.service || ! systemctl is-active --quiet sentinel.service; then
    cp -p "$backup" "$environment"
    systemctl restart sentinel.service || true
    exit 1
fi
`
	_, err := runScript(ctx, s, node, script, time.Minute)
	return err
}

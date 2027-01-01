package nodelink

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/models"
	"go.laravel.com/crypt"
)

const (
	authorityYears  = 100
	certificateTime = 90 * 24 * time.Hour
	renewBefore     = 30 * 24 * time.Hour
	// clockMargin makes a new certificate valid on a Node whose clock is behind.
	clockMargin = time.Hour
)

// InUse tells whether this instance has Nodes or can add them.
func InUse(ctx context.Context) (bool, error) {
	settings, err := models.Find[models.InstanceSettings](ctx, 0)
	if err != nil || settings == nil {
		return false, err
	}
	if settings.IsNodesEnabled {
		return true, nil
	}
	return models.Exists[models.Node](ctx, "true")
}

// PublicURL is the address where the Sentinels connect: FLUX_PUBLIC_URL, or the host of the instance settings.
func PublicURL(ctx context.Context) (*url.URL, error) {
	fixed := config.Get().Nodes
	if fixed.PublicURL != "" {
		address, err := url.Parse(strings.TrimRight(fixed.PublicURL, "/"))
		if err != nil || address.Scheme != "https" || address.Hostname() == "" {
			return nil, errors.New("FLUX_PUBLIC_URL must be an https URL")
		}
		return address, nil
	}
	settings, err := models.Find[models.InstanceSettings](ctx, 0)
	if err != nil {
		return nil, err
	}
	if settings == nil {
		return nil, errors.New("the instance settings do not exist")
	}
	host, port := first(settings.FluxHost), fixed.Port
	if host == "" && settings.FQDN != nil {
		if address, err := url.Parse(*settings.FQDN); err == nil {
			host = address.Hostname()
		}
	}
	if host == "" {
		host = first(settings.PublicIPv4, settings.PublicIPv6)
	}
	if settings.FluxPort != nil && *settings.FluxPort != 0 {
		port = int(*settings.FluxPort)
	}
	if host == "" || port < 1 || port > 65535 {
		return nil, errors.New("the address for the connections of servers is not valid. Set it in Settings > Advanced")
	}
	return &url.URL{Scheme: "https", Host: net.JoinHostPort(host, strconv.Itoa(port))}, nil
}

func first(values ...*string) string {
	for _, value := range values {
		if value != nil && *value != "" {
			return *value
		}
	}
	return ""
}

// EnsureAuthority returns the CA that signs the certificate of this server, and makes it on the first use. ctx is the context of a
// unit.
func EnsureAuthority(ctx context.Context) (*models.FluxCertificateAuthority, error) {
	const active = "state='active'"
	if found, err := models.First[models.FluxCertificateAuthority](ctx, "", active); err != nil || found != nil {
		return found, err
	}
	// The CA table is empty, so this row is the lock.
	if _, err := models.Lock[models.InstanceSettings](ctx, 0); err != nil {
		return nil, err
	}
	if found, err := models.First[models.FluxCertificateAuthority](ctx, "", active); err != nil || found != nil {
		return found, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	pair, err := issue(&x509.Certificate{
		Subject: pkix.Name{CommonName: "Coolify Node CA"}, NotBefore: now.Add(-clockMargin), NotAfter: now.AddDate(authorityYears, 0, 0),
		BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}, nil)
	if err != nil {
		return nil, err
	}
	last, err := models.First[models.FluxCertificateAuthority](ctx, "version DESC", "true")
	if err != nil {
		return nil, err
	}
	version := int64(1)
	if last != nil {
		version = last.Version + 1
	}
	return models.Create[models.FluxCertificateAuthority](ctx, pair.attributes("version", version))
}

// TrustBundleVersion is the version of the CA bundle for the assignment of a Node. Sentinel does not connect when it has another
// one. A Node whose bundle still trusts the certificate of this server keeps its version, so that it can connect and get the new
// bundle. installed is nil when it is not known.
func TrustBundleVersion(ctx context.Context, installed *int64) (int64, error) {
	authority, err := EnsureAuthority(ctx)
	if err != nil {
		return 0, err
	}
	rotation, err := models.First[models.FluxCaRotation](ctx, "id DESC", "true")
	if err != nil {
		return 0, err
	}
	current := authority.Version
	if rotation != nil {
		current = rotation.DualBundleVersion
		if rotation.Status != "distributing" && rotation.Status != "switched" && rotation.FinalBundleVersion != nil {
			current = *rotation.FinalBundleVersion
		}
	}
	// The CA of the certificate that the server uses. During a rotation, it is not always the active one.
	signer := authority
	if used, err := models.First[models.FluxCertificate](ctx, "id DESC", "state='active'"); err != nil {
		return 0, err
	} else if used != nil && used.CertificateAuthorityID != authority.ID {
		if signer, err = models.FirstOrFail[models.FluxCertificateAuthority](ctx, "", "id=$1", used.CertificateAuthorityID); err != nil {
			return 0, err
		}
	}
	oldest := signer.Version
	if switched, err := models.First[models.FluxCaRotation](ctx, "id DESC", "to_certificate_authority_id=$1", signer.ID); err != nil {
		return 0, err
	} else if switched != nil {
		oldest = switched.DualBundleVersion
	}
	if installed != nil && *installed >= oldest && *installed <= current {
		return *installed, nil
	}
	return current, nil
}

// RenewCertificate replaces the active certificate of this server now, signed by the current certificate authority. Run it in a
// unit transaction, so a failure changes nothing. The running server reads the active certificate again on its minute refresh and
// swaps it into the TLS handshake; existing connections and streams stay open, and the server writes no files and restarts no
// process.
func RenewCertificate(ctx context.Context, key *crypt.Encrypter) (*models.FluxCertificate, error) {
	address, err := PublicURL(ctx)
	if err != nil {
		return nil, err
	}
	authority, err := EnsureAuthority(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := models.Lock[models.InstanceSettings](ctx, 0); err != nil {
		return nil, err
	}
	current, err := models.First[models.FluxCertificate](ctx, "id DESC", "state='active'")
	if err != nil {
		return nil, err
	}
	return replaceCertificate(ctx, key, authority, current, address.Hostname())
}

// serverCertificate returns the certificate for the public address. It makes a new one when there is none, when the address changed,
// or before the end.
func serverCertificate(ctx context.Context, key *crypt.Encrypter) (*tls.Certificate, error) {
	address, err := PublicURL(ctx)
	if err != nil {
		return nil, err
	}
	host := address.Hostname()
	active := func() (*models.FluxCertificate, error) {
		return models.First[models.FluxCertificate](ctx, "id DESC", "state='active'")
	}
	usable := func(certificate *models.FluxCertificate) bool {
		names, _ := certificate.Identities.Decode().([]any)
		return slices.Contains(names, any(host)) && time.Until(certificate.ValidUntil) > renewBefore
	}
	current, err := active()
	if err != nil {
		return nil, err
	}
	if current == nil || !usable(current) {
		authority, err := EnsureAuthority(ctx)
		if err != nil {
			return nil, err
		}
		if _, err := models.Lock[models.InstanceSettings](ctx, 0); err != nil {
			return nil, err
		}
		if current, err = active(); err != nil {
			return nil, err
		}
		if current == nil || !usable(current) {
			if current, err = replaceCertificate(ctx, key, authority, current, host); err != nil {
				return nil, err
			}
		}
	}
	private, err := current.PrivateKeyPEM.Open(key)
	if err != nil {
		return nil, fmt.Errorf("the key of the server certificate: %w", err)
	}
	pair, err := tls.X509KeyPair([]byte(current.CertificatePEM), []byte(private))
	if err != nil {
		return nil, errors.New("the server certificate and its key do not match")
	}
	return &pair, nil
}

func replaceCertificate(ctx context.Context, key *crypt.Encrypter, authority *models.FluxCertificateAuthority, old *models.FluxCertificate, host string) (*models.FluxCertificate, error) {
	private, err := authority.PrivateKeyPEM.Open(key)
	if err != nil {
		return nil, fmt.Errorf("the key of the CA: %w", err)
	}
	signer, err := tls.X509KeyPair([]byte(authority.CertificatePEM), []byte(private))
	if err != nil {
		return nil, errors.New("the CA and its key do not match")
	}
	now := time.Now().UTC().Truncate(time.Second)
	template := &x509.Certificate{
		Subject: pkix.Name{CommonName: "Coolify"}, NotBefore: now.Add(-clockMargin), NotAfter: now.Add(certificateTime),
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(host); ip != nil {
		template.IPAddresses = []net.IP{ip}
	} else {
		template.DNSNames = []string{host}
	}
	pair, err := issue(template, &signer)
	if err != nil {
		return nil, err
	}
	version := int64(1)
	if old != nil {
		version = old.Version + 1
		if err := models.Update(ctx, old, apiwrite.M("state", "previous")); err != nil {
			return nil, err
		}
	}
	return models.Create[models.FluxCertificate](ctx, pair.attributes("version", version, "certificate_authority_id", authority.ID, "identities", []any{host}))
}

type issued struct {
	certificate     *x509.Certificate
	public, private string // PEM
}

// issue signs a certificate with a new key. Without a signer, the certificate signs itself.
func issue(template *x509.Certificate, signer *tls.Certificate) (*issued, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial := make([]byte, 16)
	if _, err := rand.Read(serial); err != nil {
		return nil, err
	}
	template.SerialNumber = new(big.Int).SetBytes(serial)
	parent, signs := template, any(key)
	if signer != nil {
		parent, signs = signer.Leaf, signer.PrivateKey
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, signs)
	if err != nil {
		return nil, err
	}
	certificate, err := x509.ParseCertificate(raw)
	if err != nil {
		return nil, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return &issued{certificate, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}))}, nil
}

func (i *issued) attributes(more ...any) *apiwrite.Map {
	fingerprint := sha256.Sum256(i.certificate.Raw)
	return apiwrite.M(append([]any{
		"certificate_pem", i.public, "private_key_pem", i.private, "fingerprint", hex.EncodeToString(fingerprint[:]),
		"serial_number", i.certificate.SerialNumber.Text(16), "valid_from", i.certificate.NotBefore, "valid_until", i.certificate.NotAfter, "state", "active",
	}, more...)...)
}

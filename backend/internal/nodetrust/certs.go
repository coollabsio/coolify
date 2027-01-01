package nodetrust

import (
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
	"math/big"
	"net"
	"regexp"
	"strings"
	"time"

	"app/models"
	"go.laravel.com/crypt"
)

const (
	authorityYears     = 100
	certificateTime    = 90 * 24 * time.Hour
	clockMargin        = time.Hour
	authoritySubject   = "Coolify Flux Installation CA"
	certificateSubject = "Coolify Flux"
)

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

type issuedAuthority struct {
	certificatePEM string
	privateKeyPEM  string
	fingerprint    string
	serialNumber   string
	notBefore      time.Time
	notAfter       time.Time
}

type issuedCertificate struct {
	certificatePEM string
	privateKeyPEM  string
	fingerprint    string
	serialNumber   string
	notBefore      time.Time
	notAfter       time.Time
}

// issueAuthority makes a self-signed CA with the same fields as EnsureFluxCertificateAuthority::createAuthority().
func issueAuthority(now time.Time) (*issuedAuthority, error) {
	now = now.UTC().Truncate(time.Second)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, errors.New("Cannot generate the Flux CA private key.")
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, errors.New("Cannot generate the Flux CA serial number.")
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: authoritySubject},
		NotBefore:             now.Add(-clockMargin),
		NotAfter:              now.AddDate(authorityYears, 0, 0),
		BasicConstraintsValid: true, IsCA: true, MaxPathLen: 0, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, errors.New("Cannot sign or export the Flux CA certificate.")
	}
	certificate, err := x509.ParseCertificate(raw)
	if err != nil {
		return nil, errors.New("Cannot read the Flux CA certificate.")
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, errors.New("Cannot export the Flux CA private key.")
	}
	fingerprint := sha256.Sum256(raw)
	return &issuedAuthority{
		certificatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})),
		privateKeyPEM:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})),
		fingerprint:    hex.EncodeToString(fingerprint[:]),
		serialNumber:   serial.Text(16),
		notBefore:      certificate.NotBefore.UTC(),
		notAfter:       certificate.NotAfter.UTC(),
	}, nil
}

// issueServerCertificate signs a server certificate for the identities with the given CA.
func issueServerCertificate(authority *models.FluxCertificateAuthority, key *crypt.Encrypter, identities []string, now time.Time) (*issuedCertificate, error) {
	if authority == nil {
		return nil, errors.New("The CA of the server certificate does not exist.")
	}
	if len(identities) == 0 || len(identities) > 100 {
		return nil, errors.New("Use an exact DNS name or IP address without a scheme, port, or wildcard.")
	}
	seen := map[string]bool{}
	dnsNames := []string{}
	ips := []net.IP{}
	for _, identity := range identities {
		normalized := strings.ToLower(identity)
		if seen[normalized] {
			return nil, errors.New("Use an exact DNS name or IP address without a scheme, port, or wildcard.")
		}
		seen[normalized] = true
		if len(identity) == 0 || len(identity) > 253 {
			return nil, errors.New("Use an exact DNS name or IP address without a scheme, port, or wildcard.")
		}
		if ip := net.ParseIP(identity); ip != nil {
			ips = append(ips, ip)
			continue
		}
		if !validDNSName(identity) {
			return nil, errors.New("Use an exact DNS name or IP address without a scheme, port, or wildcard.")
		}
		dnsNames = append(dnsNames, identity)
	}
	privateKey, err := authority.PrivateKeyPEM.Open(key)
	if err != nil {
		return nil, errors.New("The key of the CA is not readable.")
	}
	pair, err := tls.X509KeyPair([]byte(authority.CertificatePEM), []byte(privateKey))
	if err != nil {
		return nil, errors.New("The CA and its key do not match.")
	}
	// tls.X509KeyPair accepts the PEM pair and fills Leaf, but a pair from an older key can leave it nil.
	caCertificate := pair.Leaf
	if caCertificate == nil {
		if caCertificate, err = x509.ParseCertificate(pair.Certificate[0]); err != nil {
			return nil, errors.New("The CA certificate is not readable.")
		}
	}
	now = now.UTC().Truncate(time.Second)
	notBefore := now.Add(-clockMargin)
	if authority.ValidFrom.After(notBefore) {
		notBefore = authority.ValidFrom
	}
	notAfter := now.Add(certificateTime)
	if !authority.ValidUntil.IsZero() && notAfter.After(authority.ValidUntil) {
		return nil, errors.New("The Flux CA cannot cover the full certificate validity period.")
	}
	leaseKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, errors.New("Cannot generate the Flux certificate private key.")
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, errors.New("Cannot generate the Flux certificate serial number.")
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: certificateSubject},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              dnsNames, IPAddresses: ips,
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, caCertificate, &leaseKey.PublicKey, pair.PrivateKey)
	if err != nil {
		return nil, errors.New("Cannot sign or export the Flux certificate.")
	}
	certificate, err := x509.ParseCertificate(raw)
	if err != nil {
		return nil, errors.New("Cannot read the Flux certificate.")
	}
	private, err := x509.MarshalPKCS8PrivateKey(leaseKey)
	if err != nil {
		return nil, errors.New("Cannot export the Flux certificate private key.")
	}
	fingerprint := sha256.Sum256(raw)
	return &issuedCertificate{
		certificatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})),
		privateKeyPEM:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})),
		fingerprint:    hex.EncodeToString(fingerprint[:]),
		serialNumber:   serial.Text(16),
		notBefore:      certificate.NotBefore.UTC(),
		notAfter:       certificate.NotAfter.UTC(),
	}, nil
}

func randomSerial() (*big.Int, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return nil, err
	}
	return new(big.Int).SetBytes(bytes), nil
}

func validDNSName(identity string) bool {
	if strings.ContainsAny(identity, " \t\r\n/:*[]") || strings.HasPrefix(identity, ".") || strings.HasSuffix(identity, ".") {
		return false
	}
	lower := strings.ToLower(identity)
	allDigitsAndDots := true
	for _, r := range lower {
		if r != '.' && (r < '0' || r > '9') {
			allDigitsAndDots = false
			break
		}
	}
	if allDigitsAndDots {
		return false
	}
	for label := range strings.SplitSeq(lower, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func certificateIdentities(certificate *models.FluxCertificate) []string {
	if certificate == nil {
		return nil
	}
	decoded, _ := certificate.Identities.Decode().([]any)
	out := make([]string, 0, len(decoded))
	for _, item := range decoded {
		if text, ok := item.(string); ok && text != "" {
			out = append(out, text)
		}
	}
	return out
}

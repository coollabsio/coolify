package certs

import (
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"time"

	"app/internal/apiwrite"
)

// CreateAuthority makes the CA certificate of a server that has none. It returns nil when the server has one.
func CreateAuthority(u *apiwrite.Unit, server int64) (*Pair, error) {
	if ca, err := storedCA(u, server); err != nil || ca != nil {
		return nil, err
	}
	return ReplaceAuthority(u, server)
}

// ReplaceAuthority makes a new CA certificate for a server and deletes the old one.
func ReplaceAuthority(u *apiwrite.Unit, server int64) (*Pair, error) {
	ca, err := generate("Coolify CA Certificate", nil, caDays, nil, false)
	if err != nil {
		return nil, failed(err)
	}
	return ca, store(u, ca, server, caDays, apiwrite.M("is_ca_certificate", true, "common_name", "Coolify CA Certificate", "subject_alternative_names", []any{}))
}

// NewCA makes the CA certificate of a cluster, with its last day.
func NewCA(now time.Time) (*Pair, time.Time, error) {
	pair, err := generate("Coolify CA Certificate", nil, caDays, nil, false)
	return pair, now.AddDate(0, 0, caDays), err
}

// New makes a certificate for "DNS:<name>" and "IP:<address>" entries, with its last day.
func New(commonName string, names []string, ca *Pair, now time.Time) (*Pair, time.Time, error) {
	pair, err := generate(commonName, names, databaseDays, ca, true)
	return pair, now.AddDate(0, 0, databaseDays), err
}

// SignedBy tells whether the CA signed the certificate.
func (p *Pair) SignedBy(ca *Pair) bool {
	certificate, err := x509.ParseCertificate(find(p.Certificate, "CERTIFICATE"))
	if err != nil {
		return false
	}
	parent, err := x509.ParseCertificate(find(ca.Certificate, "CERTIFICATE"))
	return err == nil && certificate.CheckSignatureFrom(parent) == nil
}

// ReadCertificate is openssl_x509_read() and openssl_x509_export() for the first certificate of a PEM text. readable is
// false for a certificate that OpenSSL may accept and Go does not.
func ReadCertificate(text string) (certificate *x509.Certificate, clean string, readable bool) {
	if !strings.Contains(text, "-----BEGIN ") {
		return nil, "", true
	}
	raw := find(text, "CERTIFICATE")
	if raw == nil {
		return nil, "", !strings.Contains(text, "CERTIFICATE-----")
	}
	certificate, err := x509.ParseCertificate(raw)
	if err != nil {
		return nil, "", false
	}
	return certificate, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})), true
}

// Signs tells whether the private key is the key of the certificate.
func Signs(privateKey string, certificate *x509.Certificate) bool {
	_, signer, err := (&Pair{string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Raw})), privateKey}).parse()
	if err != nil {
		return false
	}
	public, ok := certificate.PublicKey.(interface{ Equal(x crypto.PublicKey) bool })
	if !ok {
		return false
	}
	return public.Equal(signer.Public())
}

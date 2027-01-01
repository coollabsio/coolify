package proxy

import (
	"encoding/base64"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// KeyPair is a certificate of acme.json with its private key, for a copy to a cluster.
type KeyPair struct {
	Names          []string
	CertificatePEM string
	PrivateKeyPEM  string
}

// KeyPairs is TraefikAcmeService::keyPairs(): the certificates of acme.json with their PEM chain and
// private key. Entries without a PEM certificate or key are skipped.
func (a *Acme) KeyPairs() []KeyPair {
	pairs := []KeyPair{}
	for _, resolver := range a.data.Keys() {
		stored, _ := a.stored(resolver)
		for _, item := range stored {
			certificate, _ := item.(*apiwrite.Map)
			if certificate == nil {
				continue
			}
			certificateRaw, err := base64.StdEncoding.DecodeString(apiwrite.String(certificate.Get("certificate")))
			if err != nil || !strings.Contains(string(certificateRaw), "-----BEGIN CERTIFICATE-----") {
				continue
			}
			keyRaw, err := base64.StdEncoding.DecodeString(apiwrite.String(certificate.Get("key")))
			if err != nil || !strings.Contains(string(keyRaw), "PRIVATE KEY-----") {
				continue
			}
			names := []string{}
			if domain, ok := certificate.Get("domain").(*apiwrite.Map); ok {
				if main := apiwrite.String(domain.Get("main")); main != "" {
					names = append(names, main)
				}
				for _, name := range phpvalue.ArrayItems(domain.Get("sans")) {
					if text, ok := name.(string); ok && text != "" {
						names = append(names, text)
					}
				}
			}
			pairs = append(pairs, KeyPair{Names: names, CertificatePEM: string(certificateRaw), PrivateKeyPEM: string(keyRaw)})
		}
	}
	return pairs
}

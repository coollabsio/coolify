// Package certs makes the CA certificate of a server and the certificates that it signs for databases. It ports
// App\Helpers\SslHelper.
package certs

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	validCommonName = regexp.MustCompile(`\A[A-Za-z0-9*_][A-Za-z0-9 ._*-]{0,63}\z`)
	validDNSName    = regexp.MustCompile(`\A[A-Za-z0-9*_][A-Za-z0-9._*-]{0,252}\z`)
)

// Pair is a certificate with its private key, both as PEM text.
type Pair struct{ Certificate, Key string }

func utf8Name(id asn1.ObjectIdentifier, value string) pkix.AttributeTypeAndValue {
	return pkix.AttributeTypeAndValue{Type: id, Value: asn1.RawValue{Tag: asn1.TagUTF8String, Bytes: []byte(value)}}
}

// subject keeps the order and the string types of openssl_csr_new().
func subject(commonName string) ([]byte, error) {
	var name pkix.RDNSequence
	for _, attribute := range []pkix.AttributeTypeAndValue{
		utf8Name(asn1.ObjectIdentifier{2, 5, 4, 3}, commonName),
		utf8Name(asn1.ObjectIdentifier{2, 5, 4, 10}, "Coolify"),
		{Type: asn1.ObjectIdentifier{2, 5, 4, 6}, Value: asn1.RawValue{Tag: asn1.TagPrintableString, Bytes: []byte("XX")}},
		utf8Name(asn1.ObjectIdentifier{2, 5, 4, 8}, "Default"),
	} {
		name = append(name, pkix.RelativeDistinguishedNameSET{attribute})
	}
	return asn1.Marshal(name)
}

// entry is an extension below 2.5.29.
type entry struct {
	id       int
	critical bool
	value    any
}

// alternativeNames encodes "DNS:<name>" and "IP:<address>" entries.
func alternativeNames(names []string) ([]asn1.RawValue, error) {
	var out []asn1.RawValue
	for _, name := range names {
		kind, value, _ := strings.Cut(name, ":")
		address, err := netip.ParseAddr(value)
		switch {
		case kind == "DNS" && validDNSName.MatchString(value):
			out = append(out, asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 2, Bytes: []byte(value)})
		case kind == "IP" && err == nil && address.Zone() == "":
			out = append(out, asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 7, Bytes: address.AsSlice()})
		default:
			return nil, errors.New("Invalid subject alternative name.")
		}
	}
	return out, nil
}

type basicConstraints struct {
	IsCA    bool `asn1:"optional"`
	PathLen int  `asn1:"optional,default:-1"`
}

// extensions gives the v3_req section of SslHelper in its order. names is nil for a CA certificate.
func extensions(public *ecdsa.PublicKey, names []string) ([]pkix.Extension, error) {
	bits, err := public.ECDH()
	if err != nil {
		return nil, err
	}
	hash := sha1.Sum(bits.Bytes())
	constraints, usage := basicConstraints{true, 0}, asn1.BitString{Bytes: []byte{0x06}, BitLength: 7}
	if names != nil {
		constraints, usage = basicConstraints{false, -1}, asn1.BitString{Bytes: []byte{0x88}, BitLength: 5}
	}
	entries := []entry{{19, true, constraints}, {15, true, usage}}
	if names != nil {
		entries = append(entries, entry{37, false, []asn1.ObjectIdentifier{{1, 3, 6, 1, 5, 5, 7, 3, 1}, {1, 3, 6, 1, 5, 5, 7, 3, 2}}})
	}
	entries = append(entries, entry{14, false, hash[:]})
	if names != nil {
		alternatives, err := alternativeNames(names)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry{17, false, alternatives})
	}
	var out []pkix.Extension
	for _, entry := range entries {
		raw, err := asn1.Marshal(entry.value)
		if err != nil {
			return nil, err
		}
		out = append(out, pkix.Extension{Id: asn1.ObjectIdentifier{2, 5, 29, entry.id}, Critical: entry.critical, Value: raw})
	}
	return out, nil
}

// keyIdentifier is method 1 of RFC 5280, Section 4.2.1.2: the SHA-1 hash of the subjectPublicKey BIT STRING.
func keyIdentifier(rawSubjectPublicKeyInfo []byte) ([]byte, error) {
	var info struct {
		Algorithm        pkix.AlgorithmIdentifier
		SubjectPublicKey asn1.BitString
	}
	if _, err := asn1.Unmarshal(rawSubjectPublicKeyInfo, &info); err != nil {
		return nil, err
	}
	hash := sha1.Sum(info.SubjectPublicKey.Bytes)
	return hash[:], nil
}

// generate makes a P-384 server certificate that ca signs, or with a nil ca a P-521 CA certificate that signs itself.
func generate(commonName string, names []string, days int, ca *Pair) (*Pair, error) {
	if !validCommonName.MatchString(commonName) {
		return nil, errors.New("Invalid certificate common name.")
	}
	curve := elliptic.P384()
	if ca == nil {
		curve = elliptic.P521()
	}
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		return nil, err
	}
	name, err := subject(commonName)
	if err != nil {
		return nil, err
	}
	if ca != nil && names == nil {
		names = []string{}
	}
	extra, err := extensions(&key.PublicKey, names)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(math.MaxInt64))
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	template := &x509.Certificate{
		SerialNumber: serial.Add(serial, big.NewInt(1)), RawSubject: name, NotBefore: now, NotAfter: now.Add(time.Duration(days) * 24 * time.Hour),
		ExtraExtensions: extra, SignatureAlgorithm: x509.ECDSAWithSHA512,
	}
	parent, signer := template, crypto.Signer(key)
	if ca != nil {
		if parent, signer, err = ca.parse(); err != nil {
			return nil, err
		}
		if parent.PublicKeyAlgorithm == x509.RSA {
			template.SignatureAlgorithm = x509.SHA512WithRSA
		}
		template.AuthorityKeyId = parent.SubjectKeyId
		if len(template.AuthorityKeyId) == 0 {
			// An older CA certificate can lack a subject key identifier. RFC 5280, Section 4.2.1.1 uses a key
			// identifier derived from the issuer public key when the CA has none.
			if template.AuthorityKeyId, err = keyIdentifier(parent.RawSubjectPublicKeyInfo); err != nil {
				return nil, err
			}
		}
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, signer)
	if err != nil {
		return nil, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return &Pair{
		Certificate: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})),
		Key:         string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})),
	}, nil
}

func (p *Pair) parse() (*x509.Certificate, crypto.Signer, error) {
	block := find(p.Certificate, "CERTIFICATE")
	if block == nil {
		return nil, nil, errors.New("the CA certificate is not PEM text")
	}
	certificate, err := x509.ParseCertificate(block)
	if err != nil {
		return nil, nil, fmt.Errorf("read the CA certificate: %w", err)
	}
	for kind, parse := range map[string]func([]byte) (any, error){
		"PRIVATE KEY":     x509.ParsePKCS8PrivateKey,
		"EC PRIVATE KEY":  func(raw []byte) (any, error) { return x509.ParseECPrivateKey(raw) },
		"RSA PRIVATE KEY": func(raw []byte) (any, error) { return x509.ParsePKCS1PrivateKey(raw) },
	} {
		if block := find(p.Key, kind); block != nil {
			key, err := parse(block)
			if err != nil {
				return nil, nil, errors.New("the CA key cannot be read")
			}
			if signer, ok := key.(crypto.Signer); ok {
				return certificate, signer, nil
			}
		}
	}
	return nil, nil, errors.New("the CA key is not PEM text")
}

func find(text, kind string) []byte {
	for rest := []byte(text); ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			return nil
		} else if block.Type == kind {
			return block.Bytes
		}
	}
}

// serverName is the entry for the address of a server.
func serverName(address string) string {
	if ip, err := netip.ParseAddr(address); err == nil && ip.Zone() == "" {
		return "IP:" + address
	}
	return "DNS:" + address
}

func uniqueNames(names ...string) []string {
	var out []string
	for _, name := range names {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

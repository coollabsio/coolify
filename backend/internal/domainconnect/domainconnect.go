// Package domainconnect signs the addresses of Cloudflare Domain Connect: a tab of Cloudflare that creates the DNS records of a
// domain, see https://developers.cloudflare.com/dns/reference/domain-connect/. Only Coolify Cloud has the key.
package domainconnect

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"slices"
	"strings"

	"app/internal/webauth"
)

// NormalizeKey gives a key its line breaks. A variable of the environment has them as \n.
func NormalizeKey(key string) string {
	key = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(key)
	if !strings.Contains(key, "\n") {
		key = strings.ReplaceAll(key, `\n`, "\n")
	}
	return key
}

// URL is the signed address that points a hostname at the server. The signature covers the query without key and sig,
// and Cloudflare needs sig as the last field.
func URL(key, hostname, address string) (string, error) {
	zone, host, err := splitHostname(hostname)
	if err != nil {
		return "", err
	}
	encode := webauth.RawEncode
	query := "domain=" + encode(zone) + "&host=" + encode(host) + "&ip=" + encode(address)
	signature, err := sign(key, query)
	if err != nil {
		return "", err
	}
	return "https://dash.cloudflare.com/domainconnect/v2/domainTemplates/providers/" + encode(webauth.Setting("DOMAIN_CONNECT_PROVIDER_ID", "coolify.io")) +
		"/services/" + encode(webauth.Setting("DOMAIN_CONNECT_SERVICE_ID", "hosting")) + "/apply?" + query +
		"&key=" + encode(webauth.Setting("DOMAIN_CONNECT_KEY_ID", "_dcpubkeyv1")) + "&sig=" + encode(signature), nil
}

func sign(key, query string) (string, error) {
	invalid := errors.New("Invalid Domain Connect private key.")
	block, _ := pem.Decode([]byte(key))
	if block == nil {
		return "", invalid
	}
	private, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return "", invalid
		}
		var ok bool
		if private, ok = parsed.(*rsa.PrivateKey); !ok {
			return "", invalid
		}
	}
	sum := sha256.Sum256([]byte(query))
	signature, err := rsa.SignPKCS1v15(rand.Reader, private, crypto.SHA256, sum[:])
	if err != nil {
		return "", errors.New("Failed to sign Domain Connect apply URL.")
	}
	return base64.StdEncoding.EncodeToString(signature), nil
}

// splitHostname splits a hostname into the registrable domain and the rest. An unknown suffix counts as one label.
func splitHostname(hostname string) (zone, host string, err error) {
	hostname = strings.ToLower(hostname)
	labels := slices.DeleteFunc(strings.Split(hostname, "."), func(label string) bool { return label == "" })
	if len(labels) < 2 {
		return "", "", errors.New("Hostname must include a domain (e.g. example.com or app.example.com).")
	}
	size := 2
	for length := min(3, len(labels)-1); length >= 2; length-- {
		if slices.Contains(longSuffixes, strings.Join(labels[len(labels)-length:], ".")) {
			size = length + 1
			break
		}
	}
	return strings.Join(labels[len(labels)-size:], "."), strings.Join(labels[:len(labels)-size], "."), nil
}

// longSuffixes are common public suffixes with more than one label, from CloudflareDomainConnect.
var longSuffixes = strings.Fields(`
ac.uk co.uk gov.uk ltd.uk me.uk net.uk org.uk plc.uk sch.uk com.au net.au org.au edu.au gov.au asn.au id.au
co.nz net.nz org.nz govt.nz ac.nz co.jp or.jp ne.jp ac.jp go.jp com.br net.br org.br gov.br co.in net.in
org.in gen.in firm.in ind.in co.za org.za web.za net.za com.mx org.mx gob.mx com.ar com.co com.pe com.cl
com.cn net.cn org.cn com.hk com.sg com.tw com.my com.ph com.tr com.ua com.pl com.ru co.kr co.il com.sa com.eg
com.ng co.at or.at co.nl com.de github.io pages.dev
`)

package domainconnect

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"net/url"
	"strings"
	"testing"
)

func newKey(t *testing.T) (*rsa.PrivateKey, string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return key, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})),
		string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

func TestCloudflareCanVerifyTheAddress(t *testing.T) {
	key, pkcs8, pkcs1 := newKey(t)
	for name, text := range map[string]string{"PKCS 8": pkcs8, "PKCS 1": pkcs1, "one line": strings.ReplaceAll(strings.TrimSpace(pkcs8), "\n", `\n`), "Windows": strings.ReplaceAll(pkcs8, "\n", "\r\n")} {
		address, err := URL(NormalizeKey(text), "App.Example.com", "2606:4700::1111")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, query, _ := strings.Cut(address, "?")
		signed, rest, _ := strings.Cut(query, "&key=")
		if want := "domain=example.com&host=app&ip=2606%3A4700%3A%3A1111"; signed != want {
			t.Errorf("%s: signed %q, want %q", name, signed, want)
		}
		_, encoded, last := strings.Cut(rest, "&sig=")
		text, err := url.QueryUnescape(encoded)
		if err != nil || !last {
			t.Fatalf("%s: no signature at the end of %s", name, address)
		}
		signature, err := base64.StdEncoding.DecodeString(text)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(signed))
		if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], signature); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestBadKeyGivesNoAddress(t *testing.T) {
	if address, err := URL("no key", "example.com", "192.0.2.1"); err == nil || address != "" {
		t.Errorf("got %q, %v", address, err)
	}
}

func TestZoneOfAHostname(t *testing.T) {
	for hostname, want := range map[string][2]string{
		"example.com": {"example.com", ""}, "a.b.example.com": {"example.com", "a.b"}, "shop.example.co.uk": {"example.co.uk", "shop"},
		"example.co.uk": {"example.co.uk", ""}, "a.user.github.io": {"user.github.io", "a"}, "co.uk": {"co.uk", ""}, "Example.COM.": {"example.com", ""},
	} {
		zone, host, err := splitHostname(hostname)
		if err != nil || zone != want[0] || host != want[1] {
			t.Errorf("%s: got %q and %q, %v", hostname, zone, host, err)
		}
	}
	if _, _, err := splitHostname("localhost"); err == nil {
		t.Error("localhost has no zone")
	}
}

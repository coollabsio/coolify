package postquantum

import (
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"app/internal/database"
	"app/internal/outbound"
	"app/internal/sqltext"
)

func TestCheckedAddresses(t *testing.T) {
	dir := t.TempDir()
	db, err := database.Open("sqlite:"+filepath.Join(dir, "settings.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, query := range []sqltext.SQL{
		"CREATE TABLE instance_settings (id INTEGER, webhook_allow_localhost BOOLEAN, webhook_allowed_internal_hosts TEXT, custom_dns_servers TEXT)",
		`INSERT INTO instance_settings VALUES (0,false,'["allowed.example"]',NULL)`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	const script = `#!/bin/sh
echo "$3 $5" >> "$CALLS"
echo 'CONNECTED(1)
New, TLSv1.3, Cipher is TLS_AES_128_GCM_SHA256
Negotiated TLS1.3 group: X25519
-----BEGIN CERTIFICATE-----test-----END CERTIFICATE-----'
`
	if err := os.WriteFile(filepath.Join(dir, "openssl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for _, tc := range []struct {
		name          string
		cloud         bool
		server, proxy string
	}{
		{"self-hosted private server", false, "10.0.0.2", "10.0.0.2"},
		{"Cloud private server", true, "10.0.0.2", ""},
		{"Cloud public server", true, "public.example", "93.184.216.34"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "calls")
			t.Setenv("CALLS", path)
			client := &outbound.Client{DB: db, Cloud: tc.cloud, LookupHost: func(host string) []netip.Addr {
				switch host {
				case "public.example":
					return []netip.Addr{netip.MustParseAddr("2606:4700::1111"), netip.MustParseAddr("93.184.216.34")}
				case "private.example", "allowed.example":
					return []netip.Addr{netip.MustParseAddr("10.0.0.1")}
				case "v6.example":
					return []netip.Addr{netip.MustParseAddr("2001:4860:4860::8888")}
				}
				return nil
			}}

			checked, err := Check(t.Context(), client, []string{"private.example", "public.example", "missing.example", "allowed.example", "v6.example"}, tc.server)
			if err != nil {
				t.Fatal(err)
			}
			for _, domain := range []string{"private.example", "missing.example"} {
				if hops := checked[domain]; len(hops) != 1 || !strings.HasPrefix(hops[0].Error, "Not checked") || hops[0].KeyExchange != "" {
					t.Errorf("%s: %+v", domain, hops)
				}
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			calls := strings.Split(strings.TrimSpace(string(data)), "\n")
			var expected []string
			for domain, address := range map[string]string{"public.example": "93.184.216.34", "allowed.example": "10.0.0.1", "v6.example": "[2001:4860:4860::8888]"} {
				if hops := checked[domain]; len(hops) != 1 || hops[0].KeyExchange != "X25519" {
					t.Errorf("%s: %+v", domain, hops)
				}
				for _, target := range []string{address, tc.proxy} {
					if target != "" {
						for range 3 {
							expected = append(expected, target+":443 "+domain)
						}
					}
				}
			}
			slices.Sort(calls)
			slices.Sort(expected)
			if !slices.Equal(calls, expected) {
				t.Errorf("unexpected calls: %s", data)
			}
		})
	}
}

package proxy

import (
	"os"
	"testing"
)

const editedLabels = "traefik.enable=true\ntraefik.http.routers.a.rule=Host(`a.example.com`) && PathPrefix(`/x`)\ntraefik.http.routers.a.entryPoints=https, http,0,\n" +
	"traefik.http.routers.a.tls=TRUE\ntraefik.http.routers.a.priority=1e3\ntraefik.http.routers.b.Rule=Host(`no.example.com`)\ntraefik.http.routers.0.rule=Host(`b.example.com`)\n" +
	"traefik.http.routers.0.TLS.CertResolver=my\n# x=y\ncaddy_0=https://a.example.com\ncaddy_0.handle_path=/api/*\ncaddy_1=http://b.example.com, https://b.example.com\n" +
	"caddy_1.handle=0\ncaddy=bad{host\ncaddy_2=c.example.com\ncaddy_2.handle=/x y"

// The files in testdata are the output of Server::maintenanceTraefikConfiguration() and Server::caddyBaseCaddyfile().
func TestMaintenanceConfigurationIsTheOneOfPHP(t *testing.T) {
	one, two := maintainedResource{uuid: "one"}, maintainedResource{uuid: "two", labels: labelValues(editedLabels)}
	one.addDomains("https://App.Example.com/a,ftp://x.example.com, http://b.example.com ,https://App.Example.com/a?x=1,https://c.example.com/a b,0", false)
	two.addDomains("https://unused.example.com", true)
	resources := []maintainedResource{one, two}
	for file, got := range map[string]string{"maintenance.yaml": traefikMaintenance(resources), "maintenance.Caddyfile": caddyMaintenance(resources)} {
		want, err := os.ReadFile("testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s:\n%s\nwant:\n%s", file, got, want)
		}
	}
	if got := traefikMaintenance(nil); got != "" {
		t.Errorf("a server without maintenance gets %q", got)
	}
}

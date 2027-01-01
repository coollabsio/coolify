package compose

import (
	"regexp"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"app/internal/compose/php"
)

func TestComposeApplicationLimitsAccess(t *testing.T) {
	domains := `{"web":{"domain":"https://app.example.com,http://plain.example.com"},"api.v1":{"domain":"https://app.example.com/api"}}`
	document, err := ParseApplication(&Application{
		Resource: Resource{
			UUID: "app", Name: "probe", ParsingVersion: "3", Server: &Server{IP: "10.0.0.1"}, Network: "coolify", Generator: RandomGenerator{},
			ComposeRaw: "services:\n  web:\n    image: nginx\n  api.v1:\n    image: nginx\n  worker:\n    image: busybox\n",
		},
		BuildPack: "dockercompose", ComposeDomains: &domains, IPAllowlist: "192.0.2.0/24",
		BasicAuth: &BasicAuthSettings{Username: "de$mo", Password: "pa$$word", BcryptCost: 4},
	}, ApplicationParse{})
	if err != nil {
		t.Fatal(err)
	}
	router := regexp.MustCompile(`^traefik\.http\.routers\.[^.]+\.middlewares=(.*)$`)
	caddyUser := regexp.MustCompile(`^caddy_\d+\.basicauth\.de\$\$mo="(.*)"$`)
	routers, caddyHashes, declared := 0, map[string]bool{}, map[string]string{}
	for _, service := range []string{"web", "api.v1"} {
		labels := map[string]string{}
		var used []string
		caddyAllowlists := 0
		for _, item := range document.Get("services").(*php.Array).Get(service).(*php.Array).Get("labels").(*php.Array).Values() {
			label := php.String(item)
			name, value, _ := strings.Cut(label, "=")
			labels[name] = value
			if match := router.FindStringSubmatch(label); match != nil {
				used = append(used, match[1])
			}
			if match := caddyUser.FindStringSubmatch(label); match != nil {
				caddyHashes[strings.ReplaceAll(match[1], "$$", "$")] = true
			}
			if strings.HasSuffix(label, ".@ip_not_allowed=not remote_ip 192.0.2.0/24") {
				caddyAllowlists++
			}
		}
		if caddyAllowlists == 0 {
			t.Errorf("%s has no Caddy allowlist", service)
		}
		for _, list := range used {
			routers++
			allowed, protected := false, strings.Contains(list, "redirect-to-https")
			for name := range strings.SplitSeq(list, ",") {
				allowed = allowed || labels["traefik.http.middlewares."+name+".ipallowlist.sourcerange"] == "192.0.2.0/24"
				users, found := labels["traefik.http.middlewares."+name+".basicauth.users"]
				if !found {
					continue
				}
				if other, exists := declared[name]; exists && other != service {
					t.Errorf("%s and %s declare the middleware %s", other, service, name)
				}
				declared[name] = service
				user, hash, _ := strings.Cut(strings.ReplaceAll(users, "$$", "$"), ":")
				protected = user == "de$mo" && bcrypt.CompareHashAndPassword([]byte(hash), []byte("pa$$word")) == nil
			}
			if !allowed || !protected {
				t.Errorf("%s has a router with the middlewares %s: allowlist %v, password %v", service, list, allowed, protected)
			}
		}
	}
	if routers != 5 {
		t.Errorf("checked %d routers, want 5", routers)
	}
	if len(caddyHashes) != 1 {
		t.Errorf("Caddy gets %d hashes, want 1", len(caddyHashes))
	}
}

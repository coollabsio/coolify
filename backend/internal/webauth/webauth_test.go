package webauth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"app/internal/apiwrite"
)

func TestOriginComesFromTheProxyHeaders(t *testing.T) {
	for _, test := range []struct{ host, proto, forwardedHost, port, want string }{
		{"coolify.test", "", "", "", "http://coolify.test"},
		{"Coolify.Test:80", "", "", "", "http://coolify.test"},
		{"coolify.test:8000", "", "", "", "http://coolify.test:8000"},
		{"coolify:8080", "https", "panel.test", "443", "https://panel.test"},
		{"coolify:8080", "https,http", "panel.test, inner", "", "https://panel.test"},
		{"[::1]:8000", "", "", "", "http://[::1]:8000"},
		{"evil.test/x", "", "", "", ""},
		{"a b", "", "", "", ""},
		{`evil"><script>`, "", "", "", ""},
		{"user@evil.test", "", "", "", ""},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = test.host
		for name, value := range map[string]string{"Proto": test.proto, "Host": test.forwardedHost, "Port": test.port} {
			if value != "" {
				r.Header.Set("X-Forwarded-"+name, value)
			}
		}
		scheme, host, ok := origin(r)
		got := scheme + "://" + host
		if !ok {
			got = ""
		}
		if got != test.want {
			t.Errorf("%+v: got %q", test, got)
		}
	}
}

func TestStoredRedirectsStayOnTheInstance(t *testing.T) {
	c := &Context{scheme: "https", HostTemp: "coolify.test"}
	for location, want := range map[string]bool{
		"https://coolify.test/projects": true, "http://COOLIFY.test?x=1": true,
		"": false, "/projects": false, "//evil.test/": false, "https://evil.test/": false, "https://coolify.test.evil.test/": false,
		"https://coolify.test@evil.test/": false, "https://user@coolify.test/": false, `https://coolify.test\@evil.test/`: false,
		"https://coolify.test:81/": false, "javascript://coolify.test/%0aalert(1)": false, "https://coolify.test/\r\nX: 1": false,
	} {
		if c.sameHost(location) != want {
			t.Errorf("%q: got %v", location, !want)
		}
	}
}

// The SHA-1 vectors of RFC 6238, appendix B, with six digits.
func TestCodesFollowRFC6238(t *testing.T) {
	key := []byte("12345678901234567890")
	for unix, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 20000000000: "353130"} {
		if got := totp(key, unix/30); got != want {
			t.Errorf("%d: got %s, want %s", unix, got, want)
		}
		for offset, step := range map[int64]int64{-2: -1, -1: unix / 30, 0: unix / 30, 1: unix / 30, 2: -1} {
			if got := matchStep(key, want, unix/30+offset); got != step {
				t.Errorf("%d at %+d: got step %d, want %d", unix, offset, got, step)
			}
		}
	}
	if matchStep(key, "", 1) != -1 {
		t.Error("an empty code matched")
	}
}

func TestRoutesMatchLikeLaravel(t *testing.T) {
	table, err := ParseTable([]byte(`{"routes":[
{"name":"show","methods":"GET|HEAD","uri":"a/{id}"},
{"name":"import","methods":"GET|HEAD","uri":"s/{id}/import","pattern":"(?s)^/s/(?P<id>(?!secret/)[^/]+)/import$"},
{"name":"secret","methods":"GET|HEAD","uri":"s/secret/{tab}"},
{"name":"tags","methods":"GET|HEAD","uri":"tags/{tag?}","pattern":"(?s)^/tags(?:/(?P<tag>[^/]+))?$"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"/a/1": "show 1", "/a/1/": "show 1", "/a/x\ny": "show x\ny", "/s/one/import": "import one", "/s/secret/import": "secret import",
		"/tags": "tags ", "/tags/x": "tags x", "/a/": "", "/A/1": "", "/a/1/2": ""} {
		route, params, _ := table.Find("GET", path)
		got := ""
		if route != nil {
			got = route.Name + " " + params["id"] + params["tab"] + params["tag"]
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", path, got, want)
		}
	}
	if route, _, known := table.Find(http.MethodPost, "/a/1"); route != nil || !known {
		t.Error("a path with another method must be known")
	}
	if got := table.path("show", "id", "a b/../?#"); got != "/a/a%20b%2F..%2F%3F%23" || table.path("tags") != "/tags" {
		t.Errorf("got %q", got)
	}
}

func TestOnlyTheCSRFCheckOfTheSessionCanBeLeftOut(t *testing.T) {
	for without, want := range map[string]string{"VerifyCsrfToken": "", "StartSession": "web without StartSession", "EncryptCookies": "web without EncryptCookies"} {
		if got := (&Route{Without: []string{without}}).unsupported(); got != want {
			t.Errorf("without %s: got %q, want %q", without, got, want)
		}
	}
}

func TestPagesWithUnknownMiddlewareCannotStart(t *testing.T) {
	table, err := ParseTable([]byte(`{"routes":[{"name":"x","methods":"GET","uri":"x","middleware":["Unknown"]},{"name":"y","methods":"GET","uri":"y","without":["VerifyCsrfToken","StartSession"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"x", "y", "z"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("route %s started", name)
				}
			}()
			(&App{Table: table, HandlersTemp: map[string]Handler{}}).Handle(name, nil)
		}()
	}
}

func TestAliasesOfOneMailboxShareTheLimit(t *testing.T) {
	for given, want := range map[string]string{" First.Last+x@Gmail.com": "firstlast@gmail.com", "a.b+c@coolify.test": "a.b+c@coolify.test", "x": "", "@a": "", "a@": ""} {
		if got := emailIdentity(given); got != want {
			t.Errorf("%q: got %q", given, got)
		}
	}
}

func TestAccessNeedsAGrantOnTheRecord(t *testing.T) {
	a := &Access{grants: []accessGrant{{levels: levels["write"]}}}
	a.grants[0].Project, a.grants[0].Environment = "p", "e"
	for _, test := range []struct {
		level, project, environment, resource string
		want                                  bool
	}{
		{"write", "p", "e", "", true}, {"read", "p", "e", "r", true}, {"delete", "p", "e", "", false}, {"write", "p", "", "", false},
		{"write", "p", "other", "", false}, {"write", "q", "e", "", false}, {"write", "", "", "", false},
	} {
		if a.Allows(test.level, test.project, test.environment, test.resource) != test.want {
			t.Errorf("%+v", test)
		}
	}
	if a.WholeTeam() || !a.OpensProject("p") || a.OpensProject("") || a.OpensEnvironment("p", "other") || (&Access{}).Allows("read", "", "", "") {
		t.Error("a grant on one environment opened something else")
	}
}

func TestAFailedFormKeepsTheURLOfItsPage(t *testing.T) {
	for referer, want := range map[string]string{"http://coolify.test/projects?ui=svelte&a=1": "/projects?ui=svelte&a=1", "http://coolify.test/projects": "/projects",
		"http://evil.test/projects?ui=svelte": "/projects", "": "/projects"} {
		r := httptest.NewRequest("POST", "/projects", nil)
		r.Header.Set("Referer", referer)
		c := &Context{R: r, scheme: "http", HostTemp: "coolify.test"}
		c.RenderAs("/projects")
		if got := c.pageURL(); got != want {
			t.Errorf("%q: got %q", referer, got)
		}
	}
}

func TestOldSessionSettingsStopTheServerOnlyWhilePHPReadsTheSessions(t *testing.T) {
	for name, value := range map[string]string{"SESSION_DRIVER": "redis", "SESSION_ENCRYPT": "false", "SESSION_SERIALIZATION": "json", "ASSET_URL": "https://cdn.example.com"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("COOLIFY_VERSION", "4.0.0")
			t.Setenv(name, value)
			t.Setenv("COOLIFY_GO_ONLY", "false")
			if _, err := LoadConfig(); err == nil {
				t.Error("the mixed image must refuse the setting")
			}
			t.Setenv("COOLIFY_GO_ONLY", "true")
			if _, err := LoadConfig(); err != nil {
				t.Error("without PHP:", err)
			}
		})
	}
}

func TestOnlyTheSourceOfTheAddressCanVerifyIt(t *testing.T) {
	m := apiwrite.M
	for name, test := range map[string]struct {
		claims, info *apiwrite.Map
		want         bool
	}{
		"ID token":                      {m("sub", "1", "email", "a@x.test", "email_verified", true), m("sub", "1"), true},
		"Entra ID token":                {m("sub", "1", "email", "a@x.test", "xms_edov", true), m("sub", "1"), true},
		"userinfo":                      {m("sub", "1"), m("sub", "1", "email", "a@x.test", "email_verified", true), true},
		"userinfo with the same":        {m("sub", "1", "email", "a@x.test"), m("sub", "1", "email", "A@x.test", "email_verified", true), true},
		"userinfo with another address": {m("sub", "1", "email", "a@x.test"), m("sub", "1", "email", "b@x.test", "email_verified", true), false},
		"ID token without the address":  {m("sub", "1", "email_verified", true), m("sub", "1", "email", "a@x.test"), false},
		"userinfo without a subject":    {m("sub", "1"), m("email", "a@x.test", "email_verified", true), false},
		"nobody":                        {m("sub", "1", "email", "a@x.test"), m("sub", "1"), false},
	} {
		if got := verifiesEmail(test.claims, test.info); got != test.want {
			t.Errorf("%s: %t", name, got)
		}
	}
}

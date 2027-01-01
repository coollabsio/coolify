package websession

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"app/internal/phpserialize"
	"go.laravel.com/cookie"
	"go.laravel.com/crypt"
	"go.laravel.com/str"
)

const testKey = "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

func php(t *testing.T, script string, input any) []byte {
	t.Helper()
	if _, err := os.Stat("../../../vendor/autoload.php"); err != nil {
		t.Skip("requires the Composer packages")
	}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("php", "-r", `require '../../../vendor/autoload.php'; $in = json_decode(stream_get_contents(STDIN), true); `+script)
	cmd.Stdin = bytes.NewReader(raw)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("php: %v\n%s%s", err, out, stderr.String())
	}
	return out
}

// An edit in front of a reference changes the numbers that it uses.
func TestEditsKeepReferencesValid(t *testing.T) {
	out := php(t, `$o = new stdClass; $o->n = 7; $l = ['v']; $l['w'] = &$l[0];
echo json_encode([serialize(['first' => 1, 'gone' => $o, 'kept' => $o, 'again' => $o, 'list' => $l])]);`, nil)
	var in []string
	if err := json.Unmarshal(out, &in); err != nil {
		t.Fatal(err)
	}
	data, err := phpserialize.ParseInert(in[0])
	if err != nil {
		t.Fatal(err)
	}
	s := &Session{data: data}
	s.Forget("gone")
	s.Put("first", []string{"more", "values"})
	got := php(t, `$v = unserialize($in[0]); $v['kept']->n = 8; $v['list'][0] = 'changed';
echo json_encode([$v['first'], array_key_exists('gone', $v), $v['again']->n, $v['list']['w']]);`, []string{s.data.Encode()})
	if string(got) != `[["more","values"],false,8,"changed"]` {
		t.Fatalf("PHP read %s", got)
	}
}

func testStore(t *testing.T) (*Store, *crypt.Encrypter) {
	e, err := crypt.New(testKey, crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	return &Store{Crypt: e, Lifetime: time.Hour, Now: time.Now}, e
}

func TestPHPReadsGoErrorsFlashAndTeam(t *testing.T) {
	st, _ := testStore(t)
	s := newSession("")
	s.RegenerateToken()
	s.Put("login.id", 4)
	s.Put("login.remember", true)
	s.FlashErrors("", FieldError{"email", `He said "no" é`}, FieldError{"email", "second"}, FieldError{"password", "third"})
	s.FlashInput(map[string]any{"email": "a@b.test", "tags": []any{"x", nil}})
	s.SetTeamID(0)
	s.age()
	out := php(t, `$app = new Illuminate\Foundation\Application('/tmp'); $e = new Illuminate\Encryption\Encrypter(base64_decode('MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY='), 'aes-256-cbc');
$handler = new class($in[0]) extends Illuminate\Session\ArraySessionHandler { function __construct(public $p) { parent::__construct(5); } function read($id): string|false { return base64_decode($this->p); } };
$s = new Illuminate\Session\EncryptedStore('x', $handler, $e); $s->start(); $bag = $s->get('errors');
echo json_encode([$bag->getBag('default')->toArray(), $bag->first('email'), $s->get('login.id'), $s->get('login'), $s->getOldInput('tags'), data_get($s->get('currentTeam'), 'id'), strlen($s->token())], JSON_UNESCAPED_UNICODE);`, []string{st.encode(s.data)})
	want := `[{"email":["He said \"no\" é","second"],"password":["third"]},"He said \"no\" é",4,{"id":4,"remember":true},["x",null],0,40]`
	if string(out) != want {
		t.Fatalf("PHP read %q\n    want %q", out, want)
	}
	if errors := s.Errors()["default"]; len(errors) != 2 || errors[0] != (FieldError{"email", `He said "no" é`}) {
		t.Fatalf("Go read %v", errors)
	}
	s.age()
	if s.Has("errors") || s.Has("_old_input") || !s.Has("login.id") {
		t.Fatal("flash data must live for one request")
	}
}

func TestCookieIsBoundToItsName(t *testing.T) {
	_, e := testStore(t)
	secure := true
	for name, test := range map[string]struct {
		config            Config
		https             bool
		session, xsrf     string
		wantSecureCookies bool
	}{
		"https":            {Config{Cookie: "c_session"}, true, "c_session", "XSRF-TOKEN", true},
		"http":             {Config{Cookie: "c_session"}, false, "c_session_http", "XSRF-TOKEN-HTTP", false},
		"secure by config": {Config{Cookie: "c_session", Secure: &secure}, false, "c_session", "XSRF-TOKEN", true},
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			s := newSession("")
			s.RegenerateToken()
			test.config.Jar(httptest.NewRequest("GET", "/", nil), test.https, e, time.Now()).Write(w, s, true)
			got := map[string]*http.Cookie{}
			for _, c := range w.Result().Cookies() {
				got[c.Name] = c
			}
			if len(got) != 2 || got[test.session] == nil || got[test.xsrf] == nil || got[test.session].Secure != test.wantSecureCookies {
				t.Fatalf("cookies %v", got)
			}
			r := httptest.NewRequest("GET", "/", nil)
			r.AddCookie(got[test.session])
			if id := test.config.Jar(r, test.https, e, time.Now()).SessionID(); id != s.ID() {
				t.Fatalf("session id %q", id)
			}
			// The value of the readable XSRF cookie must not work as a session id.
			r = httptest.NewRequest("GET", "/", nil)
			r.AddCookie(&http.Cookie{Name: test.session, Value: got[test.xsrf].Value})
			if id := test.config.Jar(r, test.https, e, time.Now()).SessionID(); id != "" {
				t.Fatalf("accepted the value of another cookie as %q", id)
			}
		})
	}
}

func TestCSRFToken(t *testing.T) {
	_, e := testStore(t)
	s := newSession("")
	s.RegenerateToken()
	header := func(name, value string) http.Header { return http.Header{name: {value}} }
	for name, test := range map[string]struct {
		method string
		input  Input
		header http.Header
		want   bool
	}{
		"read":               {"GET", nil, nil, true},
		"missing":            {"POST", nil, nil, false},
		"input":              {"POST", Input{"_token": s.Token()}, nil, true},
		"wrong input":        {"DELETE", Input{"_token": str.Random(40)}, header("X-Csrf-Token", s.Token()), false},
		"array input":        {"POST", Input{"_token": []any{s.Token()}}, header("X-Csrf-Token", s.Token()), false},
		"header":             {"PATCH", nil, header("X-Csrf-Token", s.Token()), true},
		"encrypted header":   {"POST", nil, header("X-Xsrf-Token", cookie.Encrypt(e, "XSRF-TOKEN", s.Token())), true},
		"plain xsrf":         {"POST", nil, header("X-Xsrf-Token", s.Token()), false},
		"other session":      {"POST", nil, header("X-Xsrf-Token", cookie.Encrypt(e, "XSRF-TOKEN", str.Random(40))), false},
		"empty":              {"POST", Input{"_token": nil}, header("X-Csrf-Token", ""), false},
		"token without data": {"POST", nil, header("X-Xsrf-Token", e.EncryptString("")), false},
	} {
		r := httptest.NewRequest(test.method, "/", nil)
		if test.header != nil {
			r.Header = test.header
		}
		if got := s.Verified(r, test.input, e); got != test.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	empty := newSession("")
	r := httptest.NewRequest("POST", "/", nil)
	if empty.Verified(r, Input{"_token": ""}, e) {
		t.Error("a session without a token must refuse every write")
	}
}

func TestInputLikePHP(t *testing.T) {
	for _, test := range []struct{ kind, body, want string }{
		{"application/x-www-form-urlencoded", "email=+a%40b.test%E2%80%8B+&password=+x+&empty=&a%5Bb%5D%5B%5D=1&a%5Bb%5D%5B%5D=2&q=body", `{"a":{"b":["1","2"]},"email":"a@b.test","empty":null,"password":" x ","q":"body"}`},
		{"application/json", `{"email":" a ","n":1,"data":[{"key":" k ","value":" v "}],"q":true}`, `{"data":[{"key":"k","value":" v "}],"email":"a","n":1,"q":true}`},
		{"application/json", `not json`, `{"q":"query"}`},
		{"application/json", `{"data":{"a":{"b":{"value":" v ","other":" o "}}},"list":{"value":" l "},"value":" v "}`, `{"data":{"a":{"b":{"other":"o","value":" v "}}},"list":{"value":"l"},"q":"query","value":" v "}`},
		{"application/json", `{"a":"` + strings.Repeat("[", 600) + `\"["}`, `{"a":"` + strings.Repeat("[", 600) + `\"[","q":"query"}`},
		{"application/json", nested(510), strings.TrimSuffix(nested(510), "}") + `,"q":"query"}`},
		{"application/json", nested(511), `{"q":"query"}`},
	} {
		r := httptest.NewRequest("POST", "/?q=query", strings.NewReader(test.body))
		r.Header.Set("Content-Type", test.kind)
		input, err := ReadInput(r)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := json.Marshal(input); string(got) != test.want {
			t.Errorf("%s: %s", test.body, got)
		}
	}
	r := httptest.NewRequest("POST", "/", strings.NewReader("a="+strings.Repeat("x", maxBody)))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if _, err := ReadInput(r); err != ErrTooLarge {
		t.Error("a large body must be refused")
	}
}

// nested is an object with that many arrays inside each other.
func nested(arrays int) string {
	return `{"a":` + strings.Repeat("[", arrays) + strings.Repeat("]", arrays) + `}`
}

func TestInputTakesAsManyVariablesAsPHP(t *testing.T) {
	r := httptest.NewRequest("POST", "/?q=query", strings.NewReader(strings.Repeat("a[]=1&", 1100)+"last=1"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	input, err := ReadInput(r)
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := input["a"].([]any); len(list) != 1000 || input["last"] != nil || input["q"] != "query" {
		t.Errorf("%d values, last %v, q %v", len(list), input["last"], input["q"])
	}
}

// The time must follow the size of the body, not the depth times the length of the names.
func TestInputWithLongNamesNeedsLittleMemory(t *testing.T) {
	body := strings.Repeat(`{"`+strings.Repeat("x", 4000)+`":[`, 200) + strings.Repeat("1,", 100_000) + "1" + strings.Repeat("]}", 200)
	var before, after runtime.MemStats
	r := httptest.NewRequest("POST", "/", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	runtime.ReadMemStats(&before)
	input, err := ReadInput(r)
	runtime.ReadMemStats(&after)
	if err != nil || len(input) != 1 {
		t.Fatalf("input: %d, %v", len(input), err)
	}
	if used := (after.TotalAlloc - before.TotalAlloc) >> 20; used > 200 {
		t.Errorf("a body of 1 MB takes %d MB", used)
	}
}

func TestRegenerateReplacesIDAndToken(t *testing.T) {
	s := newSession(str.Random(40))
	s.RegenerateToken()
	s.Put("kept", 1)
	id, token := s.ID(), s.Token()
	s.Regenerate()
	if s.ID() == id || s.Token() == token || !s.Has("kept") || len(s.drop) != 1 || s.drop[0] != id {
		t.Fatal("the old session must end")
	}
	s.Invalidate()
	if s.Has("kept") {
		t.Fatal("invalidate must remove all data")
	}
}

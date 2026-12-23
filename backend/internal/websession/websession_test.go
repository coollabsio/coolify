package websession

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"go.laravel.com/cookie"
	"go.laravel.com/crypt"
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

// PHP builds random nested values with shared objects and references. Go must write back the same bytes.
func TestPHPPayloadsKeepTheirBytes(t *testing.T) {
	out := php(t, `
class P { public $a; protected $b; private $c; function __construct($a,$b,$c){$this->a=$a;$this->b=$b;$this->c=$c;} }
enum S: string { case One = 'one'; }
mt_srand(7); $pool = [];
function make(int $d) { global $pool; $n = mt_rand(0, $d > 0 ? 11 : 6); switch ($n) {
 case 0: return null; case 1: return (bool) mt_rand(0,1); case 2: return mt_rand(-9, 9) * 10**mt_rand(0,12); case 3: return [0.1, -1.5e300, INF, NAN, 3.0][mt_rand(0,4)];
 case 4: return ["", "é\0\";s:1:\"", "5", "x;y"][mt_rand(0,3)]; case 5: return S::One; case 6: return $pool ? $pool[array_rand($pool)] : 1;
 case 7: case 8: return $pool[] = new P(make($d-1), make($d-1), make($d-1));
 case 9: $a = [make($d-1)]; $a['again'] = &$a[0]; return $a;
 default: $a = []; for ($i = mt_rand(0,4); $i > 0; $i--) { $a[mt_rand(0,1) ? mt_rand(-3,99) : 'k'.mt_rand(0,9)] = make($d-1); } return $a; } }
$out = []; for ($i = 0; $i < 3000; $i++) { $pool = []; $out[] = base64_encode(serialize([make(5), make(4), make(3)])); }
$self = new P(1, 2, 3); $self->a = $self; $out[] = base64_encode(serialize(['x' => $self, 'y' => $self]));
echo json_encode($out);`, nil)
	var payloads [][]byte
	if err := json.Unmarshal(out, &payloads); err != nil || len(payloads) != 3001 {
		t.Fatal(err, len(payloads))
	}
	references := 0
	for _, payload := range payloads {
		v, err := Parse(string(payload))
		if err != nil {
			t.Fatalf("refused %q", payload)
		}
		if got := v.Encode(); got != string(payload) {
			t.Fatalf("wrote %q\n want %q", got, payload)
		}
		if bytes.Contains(payload, []byte("r:")) && bytes.Contains(payload, []byte("R:")) {
			references++
		}
	}
	if references < 50 {
		t.Fatalf("only %d payloads have both kinds of references", references)
	}
}

// An edit in front of a reference changes the numbers that it uses.
func TestEditsKeepReferencesValid(t *testing.T) {
	out := php(t, `$o = new stdClass; $o->n = 7; $l = ['v']; $l['w'] = &$l[0];
echo json_encode([serialize(['first' => 1, 'gone' => $o, 'kept' => $o, 'again' => $o, 'list' => $l])]);`, nil)
	var in []string
	if err := json.Unmarshal(out, &in); err != nil {
		t.Fatal(err)
	}
	data, err := Parse(in[0])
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

func TestMalformedPayloadsAreRefused(t *testing.T) {
	for _, in := range []string{"", "N", "i:1", "i:01;", "i:1;x", "b:2;", "s:5:\"abc\";", "s:-1:\"\";", "s:3:\"abc;", "a:1:{}", "a:-1:{}",
		"a:99999999:{i:0;N;}", "a:2:{i:0;N;i:0;N;}", "a:1:{s:1:\"5\";N;}", "a:1:{N;N;}", "R:1;", "a:1:{i:0;R:9;}", "a:1:{i:0;r:1;}", "a:1:{i:0;r:2;}",
		`C:11:"ArrayObject":2:{x}`, `O:8:"stdClass":1:{i:0;}`, "d:0x1p4;", "a:1:{i:0;a:1:{i:0;N;}", strings.Repeat("a:1:{i:0;", 300) + "N;" + strings.Repeat("}", 300)} {
		if v, err := Parse(in); err == nil {
			t.Errorf("%q gave %v", in, v)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(`a:2:{i:0;O:8:"stdClass":0:{}s:1:"a";r:2;}`)
	f.Fuzz(func(t *testing.T, in string) {
		v, err := Parse(in)
		if err != nil {
			return
		}
		again, err := Parse(v.Encode())
		if err != nil {
			t.Fatalf("%q became %q", in, v.Encode())
		}
		if again.Encode() != v.Encode() {
			t.Fatal("the encoding is not stable")
		}
		_, _ = json.Marshal(v)
	})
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
		"wrong input":        {"DELETE", Input{"_token": Random(40)}, header("X-Csrf-Token", s.Token()), false},
		"array input":        {"POST", Input{"_token": []any{s.Token()}}, header("X-Csrf-Token", s.Token()), false},
		"header":             {"PATCH", nil, header("X-Csrf-Token", s.Token()), true},
		"encrypted header":   {"POST", nil, header("X-Xsrf-Token", cookie.Encrypt(e, "XSRF-TOKEN", s.Token())), true},
		"plain xsrf":         {"POST", nil, header("X-Xsrf-Token", s.Token()), false},
		"other session":      {"POST", nil, header("X-Xsrf-Token", cookie.Encrypt(e, "XSRF-TOKEN", Random(40))), false},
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

func TestRegenerateReplacesIDAndToken(t *testing.T) {
	s := newSession(Random(40))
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

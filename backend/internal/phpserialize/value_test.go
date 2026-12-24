package phpserialize

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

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
		v, err := ParseInert(string(payload))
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

// The shared cache must never give Go an object, also not deep in an array.
func TestParseRefusesObjectsAndReferences(t *testing.T) {
	for _, in := range []string{`O:8:"stdClass":0:{}`, `E:5:"S:One";`, `a:1:{i:0;O:8:"stdClass":0:{}}`, `a:1:{i:0;a:1:{s:1:"a";E:5:"S:One";}}`, `a:2:{i:0;a:0:{}i:1;R:2;}`} {
		if _, err := ParseInert(in); err != nil {
			t.Errorf("%q must be readable in a session", in)
		}
		if _, err := Parse(in); err == nil {
			t.Errorf("Parse accepted %q", in)
		}
	}
}

func TestLimits(t *testing.T) {
	nested := func(n int) string { return strings.Repeat("a:1:{i:0;", n) + "N;" + strings.Repeat("}", n) }
	if _, err := Parse(nested(maxDepth)); err != nil {
		t.Error("the greatest depth must work")
	}
	if _, err := Parse(nested(maxDepth + 1)); err == nil {
		t.Error("a deeper value must be refused")
	}
	if _, err := Parse(Text(strings.Repeat("x", maxPayload)).Encode()); err == nil {
		t.Error("a larger payload must be refused")
	}
}

// Laravel stores a numeric value as it is, and serializes all others.
func TestCacheValuesLikeLaravel(t *testing.T) {
	out := php(t, `$store = new class extends Illuminate\Cache\RedisStore { function __construct() {} function toRaw($v) { return $this->serialize($v); } function fromRaw($v) { return $this->unserialize($v); } };
$out = []; foreach ([0, -5, 1.5, '12', ' 12', '12 ', '1e3', '', 'x', true, null, ['a' => ['b', 2.5], 7 => null], '0x1A', '.5', '-', '+7', '5.'] as $v) { $raw = $store->toRaw($v); $out[] = [$v, (string) $raw, $store->fromRaw((string) $raw)]; }
echo json_encode($out, JSON_PRESERVE_ZERO_FRACTION);`, nil)
	var cases [][3]json.RawMessage
	if err := json.Unmarshal(out, &cases); err != nil || len(cases) == 0 {
		t.Fatal(err)
	}
	for _, c := range cases {
		var want string
		if err := json.Unmarshal(c[1], &want); err != nil {
			t.Fatal(err)
		}
		v, err := FromCache(want)
		if err != nil {
			t.Fatalf("refused %q", want)
		}
		if got := v.ForCache(); got != want {
			t.Errorf("%s: wrote %q, want %q", c[0], got, want)
		}
		if got, _ := json.Marshal(v); !bytes.Equal(got, bytes.ReplaceAll(c[2], []byte("1.5e0"), []byte("1.5"))) {
			t.Errorf("%q: read %s, want %s", want, got, c[2])
		}
	}
}

func TestMalformedPayloadsAreRefused(t *testing.T) {
	for _, in := range []string{"", "N", "i:1", "i:01;", "i:1;x", "b:2;", "s:5:\"abc\";", "s:-1:\"\";", "s:3:\"abc;", "a:1:{}", "a:-1:{}",
		"a:99999999:{i:0;N;}", "a:2:{i:0;N;i:0;N;}", "a:1:{s:1:\"5\";N;}", "a:1:{N;N;}", "R:1;", "a:1:{i:0;R:9;}", "a:1:{i:0;r:1;}", "a:1:{i:0;r:2;}",
		`C:11:"ArrayObject":2:{x}`, `O:8:"stdClass":1:{i:0;}`, "d:0x1p4;", "a:1:{i:0;a:1:{i:0;N;}", strings.Repeat("a:1:{i:0;", 300) + "N;" + strings.Repeat("}", 300)} {
		for name, parse := range map[string]func(string) (*Value, error){"Parse": Parse, "ParseInert": ParseInert} {
			if v, err := parse(in); err == nil {
				t.Errorf("%s: %q gave %v", name, in, v)
			}
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(`a:2:{i:0;O:8:"stdClass":0:{}s:1:"a";r:2;}`)
	f.Add(`a:2:{i:0;d:0.5;s:1:"a";a:1:{i:-3;b:1;}}`)
	f.Fuzz(func(t *testing.T, in string) {
		v, err := ParseInert(in)
		plain, plainErr := Parse(in)
		if err != nil {
			if plainErr == nil {
				t.Fatalf("Parse accepts more than ParseInert: %q", in)
			}
			return
		}
		again, err := ParseInert(v.Encode())
		if err != nil {
			t.Fatalf("%q became %q", in, v.Encode())
		}
		if again.Encode() != v.Encode() {
			t.Fatal("the encoding is not stable")
		}
		if _, err := json.Marshal(v); plainErr == nil && err != nil && !strings.Contains(in, "d:") {
			t.Fatalf("%q has no JSON form", in)
		}
		if plainErr == nil {
			noObjects(t, plain)
		}
	})
}

func noObjects(t *testing.T, v *Value) {
	if v.kind > Array {
		t.Fatalf("Parse returned kind %d", v.kind)
	}
	for _, item := range v.items {
		noObjects(t, item.Value)
	}
}

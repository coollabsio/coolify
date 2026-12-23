package cryptreader

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"go.laravel.com/crypt"
)

func TestLaravelColumnFormatsAfterRotation(t *testing.T) {
	if _, err := os.Stat("../../../vendor/autoload.php"); os.IsNotExist(err) {
		t.Skip("requires Composer dependencies")
	}
	previous := crypt.GenerateKey(crypt.AES256CBC)
	cmd := exec.Command("php", "-r", `
require 'vendor/autoload.php';
$key = base64_decode(substr(stream_get_contents(STDIN), 7), true);
$writer = new Illuminate\Encryption\Encrypter($key, 'AES-256-CBC');
$text = "界\x00\";café";
echo json_encode([$writer->encryptString($text), $writer->encrypt($text), $writer->encrypt("")], JSON_THROW_ON_ERROR);
`)
	cmd.Dir = "../../.."
	cmd.Stdin = strings.NewReader(previous)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var payloads []string
	if json.Unmarshal(out, &payloads) != nil || len(payloads) != 3 {
		t.Fatal("PHP encryption fixture was not generated")
	}
	t.Setenv("APP_KEY", crypt.GenerateKey(crypt.AES256CBC))
	t.Setenv("APP_PREVIOUS_KEYS", crypt.GenerateKey(crypt.AES256CBC)+",,"+previous+",")
	e, err := New()
	if err != nil {
		t.Fatal(err)
	}
	const want = "界\x00\";café"
	if got, err := String(e, payloads[0]); err != nil || got != want {
		t.Fatal("failed to read the encrypted column")
	}
	if got, err := SerializedString(e, payloads[1]); err != nil || got != want {
		t.Fatal("failed to read the serialized column")
	}
	if got, err := SerializedString(e, payloads[2]); err != nil || got != "" {
		t.Fatal("failed to read the serialized empty string")
	}
	t.Setenv("APP_PREVIOUS_KEYS", "")
	current, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := String(current, payloads[0]); err == nil || got != "" {
		t.Fatal("removed key still accepted")
	}
}

func TestRejectMalformedSerializedValues(t *testing.T) {
	t.Setenv("APP_KEY", crypt.GenerateKey(crypt.AES256CBC))
	t.Setenv("APP_PREVIOUS_KEYS", "")
	e, err := New()
	if err != nil {
		t.Fatal(err)
	}
	for i, value := range []string{
		"", "N;", "b:0;", "i:1;", "a:0:{}", `O:8:"stdClass":0:{}`,
		`s:1:"界";`, `s:01:"a";`, `s:1:"a"`, `s:0:"";i:1;`, `s:1:"a";tail`,
	} {
		if got, err := SerializedString(e, e.EncryptString(value)); err == nil || got != "" {
			t.Errorf("accepted malformed value %d", i)
		}
	}
	for _, reader := range []*crypt.Encrypter{e, nil} {
		if got, err := String(reader, "invalid"); err == nil || got != "" {
			t.Error("invalid input exposed data")
		}
	}
}

func TestInvalidKeyConfiguration(t *testing.T) {
	for _, name := range []string{"APP_KEY", "APP_PREVIOUS_KEYS"} {
		t.Setenv("APP_KEY", crypt.GenerateKey(crypt.AES256CBC))
		t.Setenv("APP_PREVIOUS_KEYS", "")
		t.Setenv(name, "invalid-test-value")
		if e, err := New(); e != nil || err == nil || strings.Contains(err.Error(), "invalid-test-value") {
			t.Fatal("invalid configuration must fail without exposing the key")
		}
	}
}

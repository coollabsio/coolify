package projects

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"go.laravel.com/crypt"
)

// Exercise the actual Eloquent cast with a disposable key. The PHP feature
// test checks the other direction by loading the rows written by PATCH.
func TestReadPHPAuditChanges(t *testing.T) {
	if _, err := os.Stat("../../../../vendor/autoload.php"); os.IsNotExist(err) {
		t.Skip("requires Composer dependencies")
	}
	key := crypt.GenerateKey(crypt.AES256CBC)
	cmd := exec.Command("php", "-r", `
require 'vendor/autoload.php';
$key = base64_decode(substr(stream_get_contents(STDIN), 7), true);
App\Models\AuditEvent::encryptUsing(new Illuminate\Encryption\Encrypter($key, 'AES-256-CBC'));
$event = new App\Models\AuditEvent;
$event->changes = ['description' => ['old' => null, 'new' => '界 / café']];
echo $event->getAttributes()['changes'];
`)
	cmd.Dir = "../../../.."
	cmd.Stdin = strings.NewReader(key)
	payload, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	reader, err := crypt.New(key, crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := reader.Decrypt[map[string]map[string]*string](string(payload))
	if err != nil {
		t.Fatal(err)
	}
	old, ok := changes["description"]["old"]
	next := changes["description"]["new"]
	if !ok || old != nil || next == nil || *next != "界 / café" {
		t.Fatal("PHP audit values changed")
	}
}

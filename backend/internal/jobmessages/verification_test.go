package jobmessages

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"

	"go.laravel.com/crypt"
)

func TestVerificationURLCompatibility(t *testing.T) {
	if _, err := os.Stat("../../../vendor/autoload.php"); os.IsNotExist(err) {
		t.Skip("requires Composer dependencies")
	}
	key := crypt.GenerateKey(crypt.AES256CBC)
	now := time.Unix(1750000000, 0).UTC()
	mail, err := verification(0, "owner@example.com", "https://coolify.example.com/", key, now, 60)
	if err != nil || mail.recipient != "owner@example.com" || !mail.expires.Equal(now.Add(time.Hour)) {
		t.Fatal("incorrect verification message")
	}
	data, err := json.Marshal([]string{key, mail.link})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("php", "backend/internal/jobmessages/testdata/verify.php")
	cmd.Dir = "../../.."
	cmd.Env = append(os.Environ(), "APP_ENV=testing", "APP_DEBUG=false", "CACHE_DRIVER=array", "DB_CONNECTION=testing", "LOG_CHANNEL=null")
	cmd.Stdin = bytes.NewReader(data)
	if err := cmd.Run(); err != nil {
		t.Fatal("PHP verification link or expiry mismatch")
	}
	if _, err = verification(0, "owner@example.com", "https://other.invalid", key, now, 60); err == nil {
		t.Fatal("foreign origin accepted")
	}
}

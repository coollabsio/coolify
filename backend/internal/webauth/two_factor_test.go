package webauth

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"fmt"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"app/internal/phpserialize"
	"app/internal/runtimestore"

	"go.laravel.com/crypt"
)

func TestTwoFactorCodeUsesThePHPKey(t *testing.T) {
	client, err := runtimestore.Open("sqlite:" + filepath.Join(t.TempDir(), "runtime.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	encrypter, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	const secret = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	const step = int64(60_000_000)
	c := &Context{Context: context.Background(), App: &App{
		CachePrefix: "pilot_",
		Redis:       client,
		Crypt:       encrypter,
		Now:         func() time.Time { return time.Unix(step*30, 0) },
	}}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	user := &User{secret: encrypter.EncryptString(phpserialize.Text(secret).Encode())}
	code := totp(key, step)

	if ok, err := c.UseCode(user, code); err != nil || !ok {
		t.Fatalf("first use: ok=%v err=%v", ok, err)
	}
	if ok, err := c.UseCode(user, code); err != nil || ok {
		t.Fatalf("second use: ok=%v err=%v", ok, err)
	}
	hash := sha256.Sum256([]byte(secret + "|" + strconv.FormatInt(step, 10)))
	name := fmt.Sprintf("pilot_two-factor-code:%x", hash)
	if value, err := client.Get(context.Background(), name).Result(); err != nil || value != "b:1;" {
		t.Fatalf("stored value is %q, %v", value, err)
	}
	if ttl, err := client.TTL(context.Background(), name).Result(); err != nil || ttl <= 0 || ttl > 120*time.Second {
		t.Fatalf("stored TTL is %s, %v", ttl, err)
	}
}

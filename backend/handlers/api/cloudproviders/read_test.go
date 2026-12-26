package cloudproviders

import (
	"encoding/json"
	"testing"

	"go.laravel.com/crypt"
)

func TestGiteaConnectionStatusDoesNotExposeCredentials(t *testing.T) {
	reader, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		access, refresh string
		connected       bool
	}{
		{"owned", "refresh", true},
		{"", "refresh", false},
		{"owned", "0", false},
	} {
		item := record{}
		encrypted, err := json.Marshal(map[string]string{
			"access_token":  reader.EncryptString(tc.access),
			"refresh_token": reader.EncryptString(tc.refresh),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := addSensitive(reader, item, encrypted, true, false); err != nil {
			t.Fatal(err)
		}
		var connected bool
		if len(item) != 1 || json.Unmarshal(item["is_connected"], &connected) != nil || connected != tc.connected {
			t.Fatal("expected only the connection status derived from both decrypted fields")
		}
	}
}

func TestLegacyWebhookTokenAndFailedDecryption(t *testing.T) {
	reader, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	item := record{}
	if err := addSensitive(reader, item, []byte(`{"webhook_token":"legacy","access_token":null}`), false, true); err != nil {
		t.Fatal(err)
	}
	if string(item["webhook_token"]) != `"legacy"` || string(item["access_token"]) != "null" {
		t.Fatal("expected legacy text and a nullable access token")
	}
	if err := addSensitive(reader, record{}, []byte(`{"token":"unreadable"}`), false, true); err == nil {
		t.Fatal("ordinary encrypted fields must not fall back to plaintext")
	}
	other, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	wrongKey, err := json.Marshal(map[string]string{"webhook_token": other.EncryptString("example")})
	if err != nil {
		t.Fatal(err)
	}
	if err := addSensitive(reader, record{}, wrongKey, false, true); err == nil {
		t.Fatal("expected invalid authentication to fail closed")
	}
}

package apiservers

import (
	"encoding/json"
	"strings"
	"testing"

	"go.laravel.com/crypt"
)

func TestLogDrainFieldsRespectServerScope(t *testing.T) {
	key := crypt.GenerateKey(crypt.AES256CBC)
	t.Setenv("APP_KEY", key)
	t.Setenv("APP_PREVIOUS_KEYS", "")
	c, err := crypt.New(key, crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := c.Encrypt(object{"axiom": object{"dataset_name": "public", "api_key": "sensitive"}, "custom": object{"parser_config": "sensitive"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, allowed := range []bool{false, true} {
		settings := object{"logdrain_type": "axiom", "logdrain_config": payload}
		if err := prepareSettings(settings, allowed, false); err != nil {
			t.Fatal(err)
		}
		if settings["is_logdrain_axiom_enabled"] != true || settings["logdrain_axiom_dataset_name"] != "public" {
			t.Fatal("missing public settings")
		}
		result, _ := json.Marshal(settings)
		if strings.Contains(string(result), "sensitive") != allowed || strings.Contains(string(result), payload) {
			t.Fatal("wrong visibility for log drain settings")
		}
	}
}

func TestScannerCacheString(t *testing.T) {
	for raw, want := range map[string]any{`s:4:"done";`: "done", `s:3:"界";`: "界", `s:1:"界";`: nil, `a:0:{}`: nil, `s:4:"done";x`: nil} {
		if cacheString(raw) != want {
			t.Fatal("invalid scanner state handling")
		}
	}
}

func TestRedactNestedServerMetadata(t *testing.T) {
	item := object{
		"proxy":           object{"type": "TRAEFIK", "last_saved_proxy_configuration": "sensitive"},
		"validation_logs": "sensitive",
		"server_metadata": object{"migration": object{"log": "sensitive", "error": "sensitive", "state": "complete"}},
	}
	root := object{"server_metadata": object{"servers": []any{item}}}
	redact(root)
	result, _ := json.Marshal(root)
	if string(result) != `{"server_metadata":{"servers":[{"proxy":{"type":"TRAEFIK"},"server_metadata":{"migration":{"state":"complete"}}}]}}` {
		t.Fatal("nested metadata not properly redacted")
	}
}

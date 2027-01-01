package apiview

import (
	"encoding/json"
	"strings"
	"testing"

	"go.laravel.com/crypt"
)

func TestServerLogDrainFieldsRespectScope(t *testing.T) {
	key := crypt.GenerateKey(crypt.AES256CBC)
	t.Setenv("APP_KEY", key)
	t.Setenv("APP_PREVIOUS_KEYS", "")
	c, err := crypt.New(key, crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := c.Encrypt(serverObject{"axiom": serverObject{"dataset_name": "public", "api_key": "sensitive"}, "custom": serverObject{"parser_config": "sensitive"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, allowed := range []bool{false, true} {
		settings := serverObject{"logdrain_type": "axiom", "logdrain_config": payload}
		if err := prepareServerSettings(settings, allowed, false); err != nil {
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

func TestRedactNestedServerMetadata(t *testing.T) {
	item := serverObject{
		"proxy":           serverObject{"type": "TRAEFIK", "last_saved_proxy_configuration": "sensitive"},
		"validation_logs": "sensitive",
		"server_metadata": serverObject{"migration": serverObject{"log": "sensitive", "error": "sensitive", "state": "complete"}},
	}
	root := serverObject{"server_metadata": serverObject{"servers": []any{item}}}
	redactServer(root)
	result, _ := json.Marshal(root)
	if string(result) != `{"server_metadata":{"servers":[{"proxy":{"type":"TRAEFIK"},"server_metadata":{"migration":{"state":"complete"}}}]}}` {
		t.Fatal("nested metadata not properly redacted")
	}
}

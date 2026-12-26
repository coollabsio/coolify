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
	payload, err := c.Encrypt(ServerObject{"axiom": ServerObject{"dataset_name": "public", "api_key": "sensitive"}, "custom": ServerObject{"parser_config": "sensitive"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, allowed := range []bool{false, true} {
		settings := ServerObject{"logdrain_type": "axiom", "logdrain_config": payload}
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
	item := ServerObject{
		"proxy":           ServerObject{"type": "TRAEFIK", "last_saved_proxy_configuration": "sensitive"},
		"validation_logs": "sensitive",
		"server_metadata": ServerObject{"migration": ServerObject{"log": "sensitive", "error": "sensitive", "state": "complete"}},
	}
	root := ServerObject{"server_metadata": ServerObject{"servers": []any{item}}}
	redactServer(root)
	result, _ := json.Marshal(root)
	if string(result) != `{"server_metadata":{"servers":[{"proxy":{"type":"TRAEFIK"},"server_metadata":{"migration":{"state":"complete"}}}]}}` {
		t.Fatal("nested metadata not properly redacted")
	}
}

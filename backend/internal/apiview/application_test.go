package apiview

import "testing"

func TestRedactedResourceOmitsCredentials(t *testing.T) {
	data := map[string]any{
		"git_repository": "https://reader@example.invalid/path",
		"git_full_url":   "HTTPS://reader@example.invalid/another",
		"private_key_id": 4, "manual_webhook_secret_github": "hidden",
		"docker_compose": "hidden", "custom_nginx_configuration": "hidden",
		"build_command": "hidden", "id": 1,
	}
	if err := prepareApplication(data, false, false); err != nil {
		t.Fatal(err)
	}
	if len(data) != 2 || data["git_repository"] != "https://example.invalid/path" || data["git_full_url"] != "HTTPS://example.invalid/another" {
		t.Fatal("unexpected fields or credentials in read-only application response")
	}
}

func TestFunctionalServerRequiresAllSettings(t *testing.T) {
	settings := map[string]any{"is_usable": true, "is_reachable": true, "force_disabled": false}
	server := map[string]any{"ip": "example.invalid", "settings": settings}
	if !applicationServerFunctional(server) {
		t.Fatal("eligible server was unavailable")
	}
	for _, ip := range []string{"1.2.3.4", "::", "0.0.0.0", ""} {
		server["ip"] = ip
		if applicationServerFunctional(server) {
			t.Fatal("placeholder server was marked functional")
		}
	}
	server["ip"] = "example.invalid"
	settings["force_disabled"] = true
	if applicationServerFunctional(server) {
		t.Fatal("disabled server was marked functional")
	}
}

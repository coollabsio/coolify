package apiservices

import (
	"encoding/json"
	"testing"
)

func TestEditableURLRetainsUnchangedPorts(t *testing.T) {
	got := editableURL("https://a.test:80/path, https://b.test:81/path", object{"https://a.test/path": json.Number("8080")})
	if got != "https://a.test:8080/path,https://b.test:81/path" {
		t.Fatalf("editable URL: %v", got)
	}
}

func TestServiceStatusIgnoresRemovedAndExcludedContainers(t *testing.T) {
	apps := []object{{"status": "exited", "is_removed_from_compose": true}, {"status": "running:healthy"}}
	databases := []object{{"status": "exited", "exclude_from_status": true}}
	if got := status(false, apps, databases); got != "running:healthy" {
		t.Fatalf("status: %s", got)
	}
	if got := status(true, apps, databases); got != "starting:unhealthy" {
		t.Fatalf("starting status: %s", got)
	}
}

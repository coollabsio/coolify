package apiview

import (
	"encoding/json"
	"testing"
)

func TestEditableURLRetainsUnchangedPorts(t *testing.T) {
	got := editableServiceURL("https://a.test:80/path, https://b.test:81/path", ServiceItem{"https://a.test/path": json.Number("8080")})
	if got != "https://a.test:8080/path,https://b.test:81/path" {
		t.Fatalf("editable URL: %v", got)
	}
}

func TestServiceStatusIgnoresRemovedAndExcludedContainers(t *testing.T) {
	apps := []ServiceItem{{"status": "exited", "is_removed_from_compose": true}, {"status": "running:healthy"}}
	databases := []ServiceItem{{"status": "exited", "exclude_from_status": true}}
	if got := combinedServiceStatus(false, apps, databases); got != "running:healthy" {
		t.Fatalf("status: %s", got)
	}
	if got := combinedServiceStatus(true, apps, databases); got != "starting:unhealthy" {
		t.Fatalf("starting status: %s", got)
	}
}

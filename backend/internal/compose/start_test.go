package compose

import (
	"slices"
	"testing"
)

func TestBindSource(t *testing.T) {
	const config = `{"services":{"web":{"volumes":[{"type":"bind","source":"/data/app/conf","target":"/conf"},{"type":"volume","source":"data","target":"/data"}]},
"api":{"volumes":[{"type":"bind","source":"/data/app/other","target":"/conf"}]}}}`
	if got, err := BindSource(config, "web", "/conf"); got != "/data/app/conf" || err != nil {
		t.Errorf("got %q, %v", got, err)
	}
	for _, place := range [][2]string{{"", "/conf"}, {"web", "/data"}, {"web", "/missing"}} {
		if got, err := BindSource(config, place[0], place[1]); err == nil {
			t.Errorf("%v: got %q without an error", place, got)
		}
	}
}

func TestContainersWithRemovedVolumes(t *testing.T) {
	services := Services("services:\n  db:\n    image: postgres\n    volumes: ['stack_kept:/kept']\n")
	line := `{"service":"db","name":"/db-stack","imageVolumes":{"/var/lib/data":{},"/kept":{}},"mounts":[` +
		`{"Type":"volume","Name":"stack_old","Destination":"/var/lib/data"},{"Type":"volume","Name":"stack_kept","Destination":"/kept"}]}`
	if got := ContainersWithRemovedVolumes(line, services, "stack", nil); !slices.Equal(got, []RemovedVolume{{"db-stack", "stack_old"}}) {
		t.Errorf("got %v", got)
	}
	if got := ContainersWithRemovedVolumes(line, services, "stack", []string{"stack_old"}); len(got) != 0 {
		t.Errorf("got %v for a volume that the resource still has", got)
	}
}

func TestDomainsOfServices(t *testing.T) {
	const domains = `{"web":{"domain":"https://shop.example.com"},"old":{"domain":"https://old.example.com"}}`
	if got := DomainsOfServices(domains, []string{"web"}); got == nil || *got != `{"web":{"domain":"https:\/\/shop.example.com"}}` {
		t.Errorf("got %v", got)
	}
	if got := DomainsOfServices(domains, []string{"api"}); got != nil {
		t.Errorf("got %s without a service", *got)
	}
}

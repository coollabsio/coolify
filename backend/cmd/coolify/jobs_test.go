package main

import (
	"cmp"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"app/internal/handoff"
	"app/internal/live"
)

// TestLiveJobCoverage lists the PHP jobs that a real Go handler can run.
//
// CleanupLivewireTemporaryUploads, CleanupStaleMultiplexedConnections and CleanupUnusedSshKeys have none, because the Go
// scheduler runs their work itself and nothing queues them.
func TestLiveJobCoverage(t *testing.T) {
	const missingLimit = 3
	files, err := os.ReadDir("../../../app/Jobs")
	if err != nil {
		t.Fatal(err)
	}
	// The jobs of the v5 Nodes that are not ported yet (docs/v5/roadmap.md). The list can only get shorter.
	list, err := os.ReadFile("testdata/pending-node-jobs.txt")
	if err != nil {
		t.Fatal(err)
	}
	pending := strings.Fields(string(list))
	names := map[string]bool{}
	var missing []string
	for _, f := range files {
		name, ok := strings.CutSuffix(f.Name(), ".php")
		if !ok || f.IsDir() {
			continue
		}
		names[name] = true
		if handled := live.Handles(`App\Jobs\` + name); handled && slices.Contains(pending, name) {
			t.Errorf("%s has a live handler: remove it from pending-node-jobs.txt", name)
		} else if !handled && !slices.Contains(pending, name) {
			missing = append(missing, name)
		}
	}
	for _, name := range pending {
		if !names[name] {
			t.Errorf("%s is not a PHP job: remove it from pending-node-jobs.txt", name)
		}
	}
	allowed, err := os.ReadFile("../../../app/Queue/GoHandoff.php")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range live.Names() {
		// PHP queues GoVolumeTransfer as a chain, see handoff.VolumeTransfer.
		if action, _ := filepath.Glob("../../../app/Actions/*/" + name + ".php"); !names[name] && action == nil && name != "GoVolumeTransfer" {
			t.Errorf("%s is not a PHP job or action", name)
		}
		if !strings.Contains(string(allowed), " "+name+"::class") {
			t.Errorf("add %s to GoHandoff::ALLOWED, because PHP runs it when the Go worker cannot", name)
		}
	}
	t.Logf("%d of %d PHP jobs have a live handler, %d wait for the port of the Nodes: %s\nmissing: %s",
		len(names)-len(missing)-len(pending), len(names), len(pending), strings.Join(live.Names(), ", "), strings.Join(missing, ", "))
	if len(missing) > missingLimit {
		t.Errorf("%d PHP jobs have no live handler, the limit is %d", len(missing), missingLimit)
	}
}

// TestEveryClassOfTheQueueHasAHandler covers each class of GoHandoff::ALLOWED: the jobs, actions, events and notifications
// that Go queues. Without PHP, a class without a handler fails.
func TestEveryClassOfTheQueueHasAHandler(t *testing.T) {
	source, err := os.ReadFile("../../../app/Queue/GoHandoff.php")
	if err != nil {
		t.Fatal(err)
	}
	classes := map[string]string{}
	for _, use := range regexp.MustCompile(`(?m)^use (App\\[\w\\]+?)(?: as (\w+))?;`).FindAllStringSubmatch(string(source), -1) {
		classes[cmp.Or(use[2], handoff.ShortName(use[1]))] = use[1]
	}
	_, list, _ := strings.Cut(string(source), "public const ALLOWED = [")
	list, _, _ = strings.Cut(list, "];")
	names := regexp.MustCompile(`(\w+)::class`).FindAllStringSubmatch(list, -1)
	if len(names) < 150 {
		t.Fatalf("read only %d classes", len(names))
	}
	for _, name := range names {
		if class := cmp.Or(classes[name[1]], `App\Queue\`+name[1]); !live.Handles(class) {
			t.Errorf("%s has no handler", class)
		}
	}
}

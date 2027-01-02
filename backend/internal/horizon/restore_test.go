package horizon

import (
	"encoding/json"
	"testing"

	"app/internal/phpserialize"
)

func TestCloneRestartRestoresApprovedConfiguration(t *testing.T) {
	for _, tc := range []struct{ stored, want string }{
		{`a:1:{s:6:"target";s:3:"web";}`, `{"target":"web"}`},
		{`a:0:{}`, "[]"},
		{"N;", "null"},
	} {
		raw := `O:34:"Illuminate\Queue\CallQueuedClosure":1:{s:7:"closure";O:8:"stdClass":2:{s:8:"function";s:11:"startSource";s:3:"use";a:2:{s:6:"source";i:1;s:13:"configuration";` + tc.stored + `}}}`
		v, err := phpserialize.ParseInert(raw)
		if err != nil {
			t.Fatal(err)
		}
		job, found, err := new(reader).volumes(v)
		if err != nil || !found {
			t.Fatalf("clone chain: %v", err)
		}
		got, err := json.Marshal(job.Args["configuration"])
		if err != nil || string(got) != tc.want {
			t.Errorf("restored configuration = %s, want %s: %v", got, tc.want, err)
		}
	}
}

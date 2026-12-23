package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A repeated name would measure the no-op path. A shared UUID would measure
// lock contention instead of separate updates.
func TestWorkersChangeTheirOwnProjects(t *testing.T) {
	var calls int
	expected := []struct{ uuid, name string }{{"one", "Bench B"}, {"two", "Bench B"}, {"one", "Bench A"}, {"two", "Bench A"}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct{ Name string }
		want := expected[calls]
		calls++
		if r.Method != "PATCH" || r.URL.Path != "/"+want.uuid || json.NewDecoder(r.Body).Decode(&input) != nil || input.Name != want.name {
			t.Error("worker sent an unexpected update")
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(201)
		if calls == len(expected) {
			want.uuid = "wrong"
		}
		json.NewEncoder(w).Encode(map[string]any{"uuid": want.uuid, "name": input.Name, "description": nil})
	}))
	defer server.Close()
	target := target{url: server.URL + "/", patch: &patchWork{fixture: fixture{Targets: []string{"one", "two"}}, counts: make([]int, 2)}}
	for i := range expected {
		err := target.update(new(bytes.Buffer), i%2)
		if (err != nil) != (i == len(expected)-1) {
			t.Fatalf("update %d: unexpected validation result %v", i, err)
		}
	}
}

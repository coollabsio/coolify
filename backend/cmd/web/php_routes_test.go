package main

import "testing"

// Go answers 404 for a path that is not in the table, also when only PHP knows it.
func TestRoutesOfOtherClientsBelongToPHP(t *testing.T) {
	app := testApp(t)
	for path, method := range map[string]string{
		"/broadcasting/auth": "POST", "/livewire/livewire.js": "GET", "/livewire/livewire.min.js": "GET",
		"/mcp": "POST", "/webhooks/source/github/events": "POST",
	} {
		if route, _, _ := app.Table.Find(method, path); route == nil || !route.PHP {
			t.Errorf("%s %s is not a route of PHP", method, path)
		}
	}
	if route, _, _ := app.Table.Find("GET", "/projects"); route == nil || route.PHP {
		t.Error("a page belongs to Go")
	}
}

package webstorage

import (
	"testing"

	"app/internal/apiwrite"
)

// The web harness cannot answer an https request of the PHP storage clients, so this is no comparison case.
func TestSpaceAddressLosesItsBucket(t *testing.T) {
	for host, want := range map[string]string{
		"Bucket.fra1.digitaloceanspaces.com": "https://fra1.digitaloceanspaces.com",
		"a.b.nyc3.digitaloceanspaces.com":    "https://nyc3.digitaloceanspaces.com",
		"fra1.digitaloceanspaces.com":        "http://fra1.digitaloceanspaces.com:81/x",
		"s3.example.com":                     "http://s3.example.com:81/x",
	} {
		in := apiwrite.Input{Map: apiwrite.M("endpointParts", apiwrite.M("scheme", "http", "host", host, "port", "81", "path", "x"))}
		if got := newValues(in, "s3").Get("endpoint"); got != want {
			t.Errorf("%s: got %v, want %s", host, got, want)
		}
	}
}

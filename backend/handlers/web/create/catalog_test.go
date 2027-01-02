package create

import "testing"

func TestSharedDocumentationHosts(t *testing.T) {
	for url, want := range map[string]string{
		"https://demo.github.io/tool/docs/":                    "https://demo.github.io/tool/docs?ref=coolify.io",
		"https://docs.linuxserver.io/images/docker-test/usage": "https://docs.linuxserver.io/images/docker-test?ref=coolify.io",
	} {
		if got := website(url); got != want {
			t.Errorf("got %v, want %s", got, want)
		}
	}
}

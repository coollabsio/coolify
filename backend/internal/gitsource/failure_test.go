package gitsource

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"app/internal/outbound"
)

func TestAppFailure(t *testing.T) {
	_, missing := (&Client{}).GithubJWT(&Github{PrivateKeyID: sql.NullInt64{}})
	_, wrong := SignGithubJWT("no key", "1", time.Unix(0, 0))
	const lost = "Could not connect to the GitHub API. Check the API URL of the GitHub App and the network connection of Coolify."
	for name, test := range map[string]struct {
		err     error
		status  int
		message string
	}{
		"missing key":  {missing, 422, "Private key not found for this GitHub App."},
		"wrong key":    {wrong, 422, "The private key of this GitHub App is not valid."},
		"clock":        {&ClockError{"Wrong time:<br>- Now"}, 502, "Wrong time: - Now"},
		"no answer":    {&outbound.ConnectionError{Message: "cURL error 7"}, 502, lost},
		"refused host": {outbound.RefusedURL("Webhook URL host could not be resolved."), 502, lost},
	} {
		if status, message, ok := AppFailure(test.err); !ok || status != test.status || message != test.message {
			t.Errorf("%s: got %d %q %v", name, status, message, ok)
		}
	}
	if _, _, ok := AppFailure(errors.New("other")); ok {
		t.Error("an unknown error must stay internal")
	}
}

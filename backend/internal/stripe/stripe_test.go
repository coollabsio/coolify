package stripe

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"app/internal/outbound"
)

func reply(status int, body string, header ...string) *outbound.Response {
	response := &outbound.Response{Status: status, Body: []byte(body), Header: http.Header{}}
	for i := 0; i+1 < len(header); i += 2 {
		response.Header.Set(header[i], header[i+1])
	}
	return response
}

func TestRetries(t *testing.T) {
	for _, c := range []struct {
		response *outbound.Response
		err      error
		want     bool
	}{
		{reply(200, ""), nil, false}, {reply(404, ""), nil, false}, {reply(429, ""), nil, false}, {reply(409, ""), nil, true}, {reply(503, ""), nil, true},
		{reply(500, "", "Stripe-Should-Retry", "false"), nil, false}, {reply(400, "", "Stripe-Should-Retry", "true"), nil, true},
		{nil, &outbound.ConnectionError{}, true}, {nil, errors.New("refused"), false},
	} {
		if got := retries(c.response, c.err); got != c.want {
			t.Errorf("%+v %v: %v", c.response, c.err, got)
		}
	}
	for try := 1; try < 9; try++ {
		if wait := pause(try, nil); wait < 500*time.Millisecond || wait > 2*time.Second {
			t.Errorf("try %d waits %s", try, wait)
		}
	}
	if wait := pause(1, reply(429, "", "Retry-After", "7")); wait != 7*time.Second {
		t.Errorf("waits %s", wait)
	}
}

func TestErrors(t *testing.T) {
	_, err := parse(reply(404, `{"error":{"message":"No such subscription","code":"resource_missing"}}`))
	if !Missing(err) || err.Error() != "No such subscription" {
		t.Errorf("%v", err)
	}
	for body, want := range map[string]string{
		"<html>":  "Invalid response body from API: <html> (HTTP response code was 502, json_last_error() was 4)",
		`{"a":1}`: `Invalid response object from API: {"a":1} (HTTP response code was 502)`,
	} {
		if _, err := parse(reply(502, body)); err == nil || err.Error() != want || Missing(err) {
			t.Errorf("%v", err)
		}
	}
	for _, id := range []string{"", " \t"} {
		if _, err := Path("customers", id); err == nil {
			t.Errorf("accepted the ID %q", id)
		}
	}
	if path, _ := Path("customers", "a/b?c"); path != "customers/a%2Fb%3Fc" {
		t.Error(path)
	}
}

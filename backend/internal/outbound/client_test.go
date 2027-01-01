package outbound

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testClient() *Client {
	c := New(nil, false)
	c.Sleep = func(context.Context, time.Duration) error { return nil }
	return c
}

func TestSignatureMatchesTheAWSExample(t *testing.T) {
	// "GET Bucket (List Objects)" in https://docs.aws.amazon.com/AmazonS3/latest/API/sig-v4-header-based-auth.html
	s := Storage{Region: "us-east-1", Key: "AKIAIOSFODNN7EXAMPLE", Secret: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
	endpoint := &url.URL{Scheme: "https", Host: "examplebucket.s3.amazonaws.com"}
	header := sign(s, "GET", endpoint, "/", "max-keys=2&prefix=J", nil, time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	if !strings.HasSuffix(header["Authorization"], "Signature=34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7") {
		t.Fatal(header["Authorization"])
	}
}

func TestConnectionGoesOnlyToTheCheckedAddress(t *testing.T) {
	var host atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { host.Store(r.Host) }))
	defer server.Close()
	port := server.URL[strings.LastIndex(server.URL, ":")+1:]
	c := testClient()
	answers := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	lookups := 0
	c.LookupHost = func(string) []netip.Addr { lookups++; return answers }

	if _, err := c.Do(t.Context(), Request{Method: "GET", URL: "http://rebind.example.com:" + port, Rule: &Rule{TrustedHosts: []string{"rebind.example.com"}}}); err == nil {
		t.Fatal("a trusted name must not reach loopback while localhost is not allowed")
	}
	target := Target{Host: "rebind.example.com", IPs: answers}
	response, err := c.httpClient(Request{URL: "http://rebind.example.com:" + port}, &Target{Host: target.Host, Port: mustPort(t, port), IPs: answers}).Get("http://rebind.example.com:" + port)
	if err != nil || host.Load() != "rebind.example.com:"+port {
		t.Fatalf("the pinned address was not used: %v %v", host.Load(), err)
	}
	response.Body.Close()
	if _, err := c.httpClient(Request{URL: "http://rebind.example.com:" + port}, &Target{Host: target.Host, Port: mustPort(t, port), IPs: answers}).Get(server.URL); err == nil {
		t.Fatal("connected to an address that was not checked")
	}
	if lookups != 1 {
		t.Errorf("%d lookups, want 1 for each request", lookups)
	}
}

func mustPort(t *testing.T, text string) int {
	t.Helper()
	parts, ok := parseURL("http://a:" + text)
	if !ok {
		t.Fatal(text)
	}
	return parts.port
}

func TestErrorsHaveNoSecretsAndLimitsApply(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(strings.Repeat("x", 100)))
	}))
	address := server.URL
	c := testClient()
	_, err := c.Do(t.Context(), Request{Method: "GET", URL: address + "/slow?token=hunter2", Timeout: 50 * time.Millisecond, Token: "hunter2"})
	failure, ok := errors.AsType[*ConnectionError](err)
	if !ok || !strings.Contains(failure.Message, "timed out") || strings.Contains(failure.Message, "hunter2") {
		t.Errorf("got %v", err)
	}
	if _, err := c.Do(t.Context(), Request{Method: "GET", URL: address + "/large", MaxBytes: 99}); err == nil {
		t.Error("accepted a response over the limit")
	}
	if _, err := c.Do(t.Context(), Request{Method: "GET", URL: address + "/large", MaxBytes: 100}); err != nil {
		t.Error(err)
	}
	server.Close()
	_, err = c.Do(t.Context(), Request{Method: "GET", URL: strings.Replace(address, "://", "://user:hunter2@", 1) + "/bot-hunter2"})
	if err == nil || !strings.Contains(err.Error(), "Connection refused") || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("got %v", err)
	}
}

func TestFixtureNeedsTheTestEnvironment(t *testing.T) {
	t.Setenv("COOLIFY_OUTBOUND_FIXTURE", "http://127.0.0.1:1")
	for environment, want := range map[string]bool{"production": false, "": false, "testing": true} {
		t.Setenv("APP_ENV", environment)
		if got := New(nil, false).fixture != nil; got != want {
			t.Errorf("APP_ENV=%q: %v", environment, got)
		}
	}
	t.Setenv("COOLIFY_OUTBOUND_FIXTURE", "http://example.com")
	if New(nil, false).fixture != nil {
		t.Error("accepted a fixture server on another host")
	}
}

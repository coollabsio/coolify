// Package outbound sends HTTP requests to providers with the retry, timeout, redirect and address rules
// of the Laravel HTTP client and App\Rules\SafeWebhookUrl.
package outbound

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"app/internal/config"
	"app/internal/phpvalue"
	"app/internal/sqltext"
)

const (
	// defaultMaxBytes is enough for each JSON answer of a provider: a page of 100 repositories has about 1 MiB.
	defaultMaxBytes = 8 << 20
	// maxValues limits a JSON answer as phpvalue.JSONSize counts it, because a decoded value needs up to 200 bytes: 8 MiB of
	// "{}," keep 265 MiB. The largest known answers have about 10 000 values.
	maxValues = 500_000
)

// Client is safe for concurrent use.
type Client struct {
	DB    *sqltext.DB
	Cloud bool
	// LookupHost replaces DNS in tests.
	LookupHost func(host string) []netip.Addr
	// Sleep waits between tries. Tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error

	fixture *url.URL
}

// New makes a client. db gives the allowlist and the DNS servers of the instance settings.
// With APP_ENV=testing and COOLIFY_OUTBOUND_FIXTURE=http://127.0.0.1:<port>, every request goes to that
// server instead, with the original URL in X-Fixture-Url, and no DNS query is sent.
func New(db *sqltext.DB, cloud bool) *Client {
	c := &Client{DB: db, Cloud: cloud, Sleep: phpvalue.Sleep}
	if settings := config.Get(); settings.Testing.OutboundFixture != "" && settings.App.Env == "testing" {
		if fixture, err := url.Parse(settings.Testing.OutboundFixture); err == nil && fixture.Scheme == "http" && fixture.Hostname() == "127.0.0.1" {
			c.fixture, c.LookupHost = fixture, fixtureLookup
		}
	}
	return c
}

// fixtureLookup answers like the resolver of tests/TestCase.php.
func fixtureLookup(host string) []netip.Addr {
	if host == "localhost" {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.IPv6Loopback()}
	}
	for _, reserved := range []string{".invalid", ".test", ".example"} {
		if strings.HasSuffix(host, reserved) {
			return nil
		}
	}
	return []netip.Addr{netip.MustParseAddr("93.184.216.34")}
}

// Redirects tells which redirects a request follows.
type Redirects int

const (
	// FollowRedirects follows up to five redirects, as Http:: does by default. With a Rule it means NoRedirects,
	// because the check covers only the first host.
	FollowRedirects Redirects = iota
	NoRedirects
	// SameOriginRedirects follows up to five redirects on the same scheme, host and port, for renamed Git repositories.
	SameOriginRedirects
)

// Request is one call. Only one of JSON, Form and Body can be set.
type Request struct {
	Method string
	URL    string
	// Query replaces the query string of URL when it is not nil, as the query option of Guzzle does.
	Query  url.Values
	Header map[string]string
	// Token adds "Authorization: Bearer <Token>".
	Token string
	JSON  any
	Form  url.Values
	Body  []byte

	// Rule checks the host and pins its addresses. Every URL that a user can set needs one.
	Rule      *Rule
	Redirects Redirects
	// Timeout is 30 seconds and ConnectTimeout is 10 seconds when 0, as in AppServiceProvider.
	Timeout, ConnectTimeout time.Duration
	Retry                   Retry
	SkipTLSVerify           bool
	// MaxBytes limits the response body, 8 MiB when 0. A JSON body can also have at most 500 000 values.
	MaxBytes int64
	// Sink takes the body of a successful answer in place of Response.Body. It gets at most MaxBytes. The request then has
	// no total time limit: it fails when the server sends nothing for Timeout.
	Sink io.Writer

	// raw is a request of the S3 client. It turns off the second try of RetryHttpConnectionFailures, which only the Http facade
	// has, and the limit of JSON values, because the body can be a part of a file.
	raw bool
}

// Retry is ->retry(times, delay, when, throw: false) of Laravel.
type Retry struct {
	Times int
	// Delay gets the number of the failed try, from 1. It is 100 ms when nil.
	Delay func(attempt int, err error) time.Duration
	// When gets a *StatusError or a *ConnectionError. Every failure is tried again when it is nil.
	When func(err error) bool
}

// Backoff is the delay fn ($attempt) => $attempt * step.
func Backoff(step time.Duration) func(int, error) time.Duration {
	return func(attempt int, _ error) time.Duration { return time.Duration(attempt) * step }
}

// ConnectionError means that no complete response arrived. Its text has no path and no query, because
// these can hold secrets.
type ConnectionError struct {
	Message string
	// sent tells that the request reached the server, so it must not be sent again.
	sent bool
}

func (e *ConnectionError) Error() string { return e.Message }

// TooLarge is an answer above the limits of the request. Its text has no address, so every user can see it.
type TooLarge struct{ Message string }

func (e *TooLarge) Error() string { return e.Message }

func tooLarge(m *message, limit string) error {
	return &TooLarge{"The response of " + m.url.Hostname() + " is too large. The limit is " + limit + "."}
}

// StatusError is a response with a status of 400 or more.
type StatusError struct{ Response *Response }

func (e *StatusError) Error() string {
	message := fmt.Sprintf("HTTP request returned status code %d", e.Response.Status)
	if summary := bodySummary(e.Response.Body); summary != "" {
		message += ":\n" + summary + "\n"
	}
	return message
}

var unprintable = regexp.MustCompile(`[^\pL\pM\pN\pP\pS\pZ\n\r\t]`)

func bodySummary(body []byte) string {
	summary := body
	if len(body) > 120 {
		summary = body[:120]
		for cut := 0; cut < 3 && !utf8.Valid(summary); cut++ {
			summary = summary[:len(summary)-1]
		}
	}
	if !utf8.Valid(summary) || unprintable.Match(summary) {
		return ""
	}
	if len(body) > 120 {
		return string(summary) + " (truncated...)"
	}
	return string(summary)
}

// Response is a complete response.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
	Reason string // The text of the status line.
}

func (r *Response) Successful() bool { return r.Status >= 200 && r.Status < 300 }

// Err returns a *StatusError for a status of 400 or more, as $response->throw() does.
func (r *Response) Err() error {
	if r.Status < 400 {
		return nil
	}
	return &StatusError{r}
}

// Decode reads the JSON body into target.
func (r *Response) Decode(target any) error {
	if err := json.Unmarshal(r.Body, target); err != nil {
		return errors.New("the response is not the expected JSON")
	}
	return nil
}

// JSON is $response->json($path): the value at a dotted path, or nil. Numbers are json.Number.
func (r *Response) JSON(path string) any {
	decoder := json.NewDecoder(bytes.NewReader(r.Body))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return nil
	}
	if path == "" {
		return value
	}
	for key := range strings.SplitSeq(path, ".") {
		switch current := value.(type) {
		case map[string]any:
			value = current[key]
		case []any:
			index, err := strconv.Atoi(key)
			if err != nil || index < 0 || index >= len(current) {
				return nil
			}
			value = current[index]
		default:
			return nil
		}
	}
	return value
}

// String is JSON as text, or fallback when the path has no text.
func (r *Response) String(path, fallback string) string {
	switch value := r.JSON(path).(type) {
	case string:
		return value
	case json.Number:
		return value.String()
	}
	return fallback
}

// Do sends the request. A response with any status is returned without an error, as with throw: false.
func (c *Client) Do(ctx context.Context, req Request) (*Response, error) {
	for attempt := 1; ; attempt++ {
		response, err := c.try(ctx, req)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		failure := err
		if err == nil {
			failure = response.Err()
		} else if _, ok := errors.AsType[*ConnectionError](err); !ok {
			return nil, err
		}
		if failure == nil || attempt >= req.Retry.Times || req.Retry.When != nil && !req.Retry.When(failure) {
			return response, err
		}
		delay := 100 * time.Millisecond
		if req.Retry.Delay != nil {
			delay = req.Retry.Delay(attempt, failure)
		}
		if err := c.Sleep(ctx, delay); err != nil {
			return nil, err
		}
	}
}

type message struct {
	method string
	url    *url.URL
	header http.Header
	body   []byte
}

func (c *Client) try(ctx context.Context, req Request) (*Response, error) {
	m, err := build(req)
	if err != nil {
		return nil, err
	}
	var target *Target
	redirects := req.Redirects
	if req.Rule != nil {
		checked, err := c.Resolve(ctx, *req.Rule, req.URL)
		if err != nil {
			return nil, err
		}
		target = &checked
		if redirects == FollowRedirects {
			redirects = NoRedirects
		}
	}
	client := c.httpClient(req, target)
	defer client.CloseIdleConnections()
	for followed := 0; ; followed++ {
		response, err := c.sendWithReconnect(ctx, client, req, m)
		location := ""
		if err == nil && redirects != NoRedirects && response.Status >= 300 && response.Status < 400 {
			location = response.Header.Get("Location")
		}
		if err != nil || location == "" {
			return response, err
		}
		if followed == 5 {
			return nil, errors.New("Will not follow more than 5 redirects")
		}
		if err := m.redirect(response.Status, location, redirects == SameOriginRedirects); err != nil {
			return nil, err
		}
	}
}

func build(req Request) (*message, error) {
	parsed, err := url.Parse(req.URL)
	if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" {
		return nil, errors.New("invalid request URL")
	}
	if req.Query != nil {
		parsed.RawQuery = encodeQuery(req.Query)
	}
	m := &message{method: strings.ToUpper(req.Method), url: parsed, header: http.Header{"User-Agent": {"GuzzleHttp/7"}}}
	switch {
	case req.JSON != nil:
		var body bytes.Buffer
		encoder := json.NewEncoder(&body)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(req.JSON); err != nil {
			return nil, errors.New("cannot encode the request body")
		}
		m.body = bytes.TrimSuffix(body.Bytes(), []byte("\n"))
		m.header.Set("Content-Type", "application/json")
	case req.Form != nil:
		m.body = []byte(req.Form.Encode())
		m.header.Set("Content-Type", "application/x-www-form-urlencoded")
	default:
		m.body = req.Body
	}
	if req.Token != "" {
		m.header.Set("Authorization", "Bearer "+req.Token)
	}
	for name, value := range req.Header {
		m.header.Set(name, value)
	}
	return m, nil
}

// encodeQuery follows PHP_QUERY_RFC3986, which writes a space as %20.
func encodeQuery(query url.Values) string {
	var pairs []string
	for _, name := range slices.Sorted(maps.Keys(query)) {
		for _, value := range query[name] {
			pairs = append(pairs, phpvalue.RawURLEncode(name)+"="+phpvalue.RawURLEncode(value))
		}
	}
	return strings.Join(pairs, "&")
}

func origin(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = strconv.Itoa(defaultPorts[u.Scheme])
	}
	return u.Scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

func (m *message) redirect(status int, location string, sameOrigin bool) error {
	next, err := m.url.Parse(location)
	if err != nil || next.Scheme != "http" && next.Scheme != "https" || next.Host == "" {
		return errors.New("Refused a redirect to an unsupported URL")
	}
	if origin(next) != origin(m.url) {
		if sameOrigin {
			return fmt.Errorf("Refused a redirect to another host (%s://%s).", next.Scheme, next.Host)
		}
		m.header.Del("Authorization")
		m.header.Del("Cookie")
	}
	if next.Fragment == "" {
		next.Fragment = m.url.Fragment
	}
	m.header.Del("Referer")
	if status == http.StatusSeeOther || status <= http.StatusFound && !sameOrigin {
		if m.method != http.MethodGet && m.method != http.MethodHead && m.method != http.MethodOptions {
			m.method = http.MethodGet
		}
		m.body = nil
	}
	m.url = next
	return nil
}

func (c *Client) httpClient(req Request, target *Target) *http.Client {
	connectTimeout := req.ConnectTimeout
	if connectTimeout == 0 {
		connectTimeout = 10 * time.Second
	}
	dialer := &net.Dialer{Timeout: connectTimeout}
	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         dialer.DialContext,
		TLSHandshakeTimeout: connectTimeout,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: req.SkipTLSVerify},
		ForceAttemptHTTP2:   true,
		DisableCompression:  true,
	}
	if target != nil {
		pinned := net.JoinHostPort(target.Host, strconv.Itoa(target.Port))
		proxied := false
		if u, err := url.Parse(req.URL); err == nil {
			proxy, err := http.ProxyFromEnvironment(&http.Request{URL: u})
			proxied = proxy != nil || err != nil
		}
		transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			if !strings.EqualFold(address, pinned) {
				if !proxied {
					return nil, errors.New("refused an unchecked address")
				}
				return dialer.DialContext(ctx, network, address)
			}
			return dialPinned(ctx, target.addresses(), target.Port, connectTimeout)
		}
	}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if c.fixture != nil {
		transport.Proxy, transport.DialContext = nil, dialer.DialContext
		client.Transport = fixtureTransport{c.fixture, transport}
	}
	return client
}

func dialPinned(ctx context.Context, addresses []netip.Addr, port int, timeout time.Duration) (net.Conn, error) {
	deadline := time.Now().Add(timeout)
	var first error
	for i, address := range addresses {
		share := time.Until(deadline) / time.Duration(len(addresses)-i)
		conn, err := (&net.Dialer{Timeout: max(share, time.Millisecond)}).DialContext(ctx, "tcp", netip.AddrPortFrom(address, uint16(port)).String())
		if err == nil {
			return conn, nil
		}
		if first == nil {
			first = err
		}
	}
	if first == nil {
		first = errors.New("no address")
	}
	return nil, first
}

// sendWithReconnect is App\Support\RetryHttpConnectionFailures: one more try after a connection failure,
// only for idempotent methods, and not when the request already reached the server.
func (c *Client) sendWithReconnect(ctx context.Context, client *http.Client, req Request, m *message) (*Response, error) {
	response, err := send(ctx, client, req, m)
	failure, ok := errors.AsType[*ConnectionError](err)
	if !ok || req.raw || failure.sent || !slices.Contains([]string{"GET", "HEAD", "OPTIONS", "PUT", "DELETE"}, m.method) {
		return response, err
	}
	if err := c.Sleep(ctx, 500*time.Millisecond); err != nil {
		return nil, err
	}
	return send(ctx, client, req, m)
}

func send(ctx context.Context, client *http.Client, req Request, m *message) (*Response, error) {
	timeout := req.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	parent := ctx
	if req.Sink != nil {
		return stream(ctx, client, req, m, timeout)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var sent atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteHeaders: func() { sent.Store(true) }})
	request, err := http.NewRequestWithContext(ctx, m.method, m.url.String(), bytes.NewReader(m.body))
	if err != nil {
		return nil, errors.New("invalid request")
	}
	request.Header = m.header.Clone()
	if host := request.Header.Get("Host"); host != "" {
		request.Host = host
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, connectionError(parent, err, m.url, timeout, sent.Load())
	}
	defer response.Body.Close()
	limit := req.MaxBytes
	if limit == 0 {
		limit = defaultMaxBytes
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, connectionError(parent, err, m.url, timeout, true)
	}
	if int64(len(body)) > limit {
		return nil, tooLarge(m, fmt.Sprintf("%d bytes", limit))
	}
	if !req.raw && tooManyValues(body) {
		return nil, tooLarge(m, fmt.Sprintf("%d JSON values", maxValues))
	}
	_, reason, _ := strings.Cut(response.Status, " ")
	return &Response{response.StatusCode, response.Header, body, cmp.Or(reason, http.StatusText(response.StatusCode))}, nil
}

// tooManyValues is for a JSON array or object only. Other text needs no more memory after its decoding.
func tooManyValues(body []byte) bool {
	text := bytes.TrimLeft(body, " \t\r\n")
	return len(text) > 0 && (text[0] == '[' || text[0] == '{') && phpvalue.JSONSize(text) > maxValues
}

// connectionError uses the words of cURL, which callers search for ("timed out", "connection refused").
func connectionError(ctx context.Context, err error, u *url.URL, timeout time.Duration, sent bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		port = strconv.Itoa(defaultPorts[u.Scheme])
	}
	text := ""
	var dns *net.DNSError
	var network net.Error
	var certificate *tls.CertificateVerificationError
	timedOut := errors.As(err, &network) && network.Timeout()
	switch {
	case errors.As(err, &dns) && !timedOut:
		text = "cURL error 6: Could not resolve host: " + host
	case timedOut && sent:
		text = fmt.Sprintf("cURL error 28: Operation timed out after %d milliseconds", timeout.Milliseconds())
	case timedOut:
		text = "cURL error 28: Connection timed out"
	case errors.Is(err, syscall.ECONNREFUSED):
		text = fmt.Sprintf("cURL error 7: Failed to connect to %s port %s: Connection refused", host, port)
	case errors.As(err, &certificate):
		text = "cURL error 60: SSL certificate problem"
	case sent:
		text = "cURL error 56: The connection closed before the response was complete"
	default:
		text = fmt.Sprintf("cURL error 7: Failed to connect to %s port %s", host, port)
	}
	return &ConnectionError{text + " for " + RedactURL(u.String()), sent && timedOut}
}

type fixtureTransport struct {
	server *url.URL
	next   http.RoundTripper
}

func (t fixtureTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	redirected := request.Clone(request.Context())
	redirected.Header.Set("X-Fixture-Url", request.URL.String())
	redirected.URL.Scheme, redirected.URL.Host, redirected.Host = t.server.Scheme, t.server.Host, t.server.Host
	response, err := t.next.RoundTrip(redirected)
	if err != nil || response.Header.Get("X-Fixture-Error") == "" {
		return response, err
	}
	response.Body.Close()
	if response.Header.Get("X-Fixture-Error") == "timeout" {
		return nil, context.DeadlineExceeded
	}
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
}

package terminalserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	requestTimeout = 10 * time.Second
	maxAnswerBytes = 1 << 20
	// Limits the requests to Coolify that one connection can cause before its login.
	maxCandidates = 5
)

type answer struct {
	status int
	body   []byte
}

// decode reads a JSON answer.
func (a answer) decode(value any) bool { return json.Unmarshal(a.body, value) == nil }

// post sends a request to Coolify in the same container.
func (s *Server) post(ctx context.Context, path string, header http.Header, body any) (answer, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var content []byte
	if body != nil {
		var err error
		if content, err = json.Marshal(body); err != nil {
			return answer{}, err
		}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.coolify+path, bytes.NewReader(content))
	if err != nil {
		return answer{}, err
	}
	for name, values := range header {
		request.Header[name] = values
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := s.client.Do(request)
	if err != nil {
		return answer{}, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxAnswerBytes))
	return answer{response.StatusCode, data}, err
}

// loginHeaders returns the headers that can log in to Coolify, one set for each XSRF cookie. The browser sends more than
// one when another application on a parent domain also sets one, and their order does not tell which one is from Coolify.
// Plain HTTP has its own cookie name: X-Forwarded-Proto makes Coolify read the session cookie of the same scheme. The
// cookies with the scheme of the page come first.
func loginHeaders(cookies, origin string) []http.Header {
	pageScheme := "http"
	if strings.HasPrefix(origin, "https:") {
		pageScheme = "https"
	}
	var first, second []http.Header
	seen := map[string]bool{}
	for pair := range strings.SplitSeq(cookies, ";") {
		name, value, _ := strings.Cut(pair, "=")
		scheme := map[string]string{"XSRF-TOKEN": "https", "XSRF-TOKEN-HTTP": "http"}[strings.Trim(name, " \t")]
		value = strings.Trim(value, " \t")
		if decoded, err := url.PathUnescape(value); err == nil && utf8.ValidString(decoded) {
			value = decoded
		}
		if scheme == "" || value == "" || seen[scheme+" "+value] {
			continue
		}
		seen[scheme+" "+value] = true
		header := http.Header{"Cookie": {cookies}, "X-Xsrf-Token": {value}, "X-Forwarded-Proto": {scheme}}
		if scheme == pageScheme {
			first = append(first, header)
		} else {
			second = append(second, header)
		}
	}
	all := slices.Concat(first, second)
	return all[:min(len(all), maxCandidates)]
}

// refusal is why the server closes a connection. A browser cannot read the HTTP status of a refused WebSocket, so the
// page gets a close code.
type refusal struct {
	code   int
	reason string
}

const (
	loginRefused = 4401
	tokenRefused = 4403
	unavailable  = 1011
)

// login returns the headers that Coolify accepted for a user who may open terminals.
func (s *Server) login(r *http.Request) (http.Header, *refusal) {
	candidates := loginHeaders(strings.Join(r.Header.Values("Cookie"), "; "), r.Header.Get("Origin"))
	if len(candidates) == 0 {
		return nil, &refusal{loginRefused, "Unauthorized: Missing required tokens"}
	}
	for _, header := range candidates {
		response, err := s.post(r.Context(), "/terminal/auth", header, nil)
		if err != nil {
			s.debug("The login failed.", "error", err)
			return nil, &refusal{unavailable, "Internal Server Error"}
		}
		if response.status == http.StatusOK {
			return header, nil
		}
		s.debug("Coolify refused the login.", "status", response.status)
	}
	return nil, &refusal{loginRefused, "Unauthorized: Invalid credentials"}
}

func (s *Server) authorizedHosts(ctx context.Context, header http.Header) ([]string, bool) {
	var body struct {
		Addresses []string `json:"ipAddresses"`
	}
	response, err := s.post(ctx, "/terminal/auth/ips", header, nil)
	return body.Addresses, err == nil && response.status == http.StatusOK && response.decode(&body)
}

type access int

const (
	accessUnknown access = iota
	accessAllowed
	accessRevoked
)

// checkAccess asks whether the user may still use the session. Only a clear answer revokes it at once.
func (s *Server) checkAccess(header http.Header, id string) access {
	header = header.Clone()
	header.Set("Accept", "application/json") // A 401 after a logout, not a redirect to the login page.
	response, err := s.post(context.Background(), "/terminal/session/check", header, map[string]string{"session_id": id})
	if err != nil {
		return accessUnknown
	}
	switch response.status {
	case http.StatusOK:
		var body struct{ Active bool }
		if response.decode(&body) && body.Active {
			return accessAllowed
		}
	case 401, 403, 404, 419:
		return accessRevoked
	}
	return accessUnknown
}

// reportEnd tells Coolify why a session ended, for the audit log. The request has no cookie: the secret ID is enough, and
// the user can be logged out.
func (s *Server) reportEnd(id, reason string) {
	s.running.Go(func() {
		response, err := s.post(context.Background(), "/terminal/session/end", nil, map[string]string{"session_id": id, "reason": reason})
		if err != nil || response.status != http.StatusNoContent {
			s.debug("Coolify did not take the end of a session.", "reason", reason, "status", response.status, "error", err)
		}
	})
}

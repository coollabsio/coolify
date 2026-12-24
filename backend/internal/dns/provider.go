package dns

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/phpvalue"
)

// Error is a RuntimeException with a message for the user.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// restoredError is DnsRecordRestoredException: a type change failed after the
// provider deleted the old record, and the old record has a new ID now.
type restoredError struct {
	cause error
	ID    string
}

func (e *restoredError) Error() string { return e.cause.Error() }

// Remote is one record at a provider. ID names it there. It can change when the
// type or value changes.
type Remote struct {
	ID, Type, Name, Content string
	TTL                     any     // int64 or nil
	Comment                 *string // Nil when the record has no comment.
}

// provider has the API calls of one DNS provider, as DnsProviderApi. A nil
// Remote means that the record is gone.
type provider interface {
	zones() ([]remoteZone, error)
	list(z *Zone, hostname, kind string, timeout time.Duration) ([]Remote, error)
	find(z *Zone, id string) (*Remote, error)
	create(z *Zone, kind, hostname, content string, proxied bool, comment string) (string, error)
	update(z *Zone, remote Remote, kind, content string, proxied bool) (string, error)
	comment(z *Zone, remote Remote, comment string) error
	// remove returns false when the record was already gone.
	remove(z *Zone, remote Remote) (bool, error)
}

type remoteZone struct{ id, name, account, accountName any }

// client sends the requests of a provider with the token of its zones.
type client struct {
	u     *apiwrite.Unit
	token string
}

func (c client) do(method, url string, body any, timeout time.Duration) (*reply, error) {
	response, err := c.u.HTTP.Do(c.u.Ctx, outbound.Request{Method: method, URL: url, JSON: body, Token: c.token, Timeout: timeout,
		Header: map[string]string{"Accept": "application/json"}})
	if err != nil {
		return nil, err
	}
	return &reply{Response: response}, nil
}

func (c client) get(url string, timeout time.Duration) (*reply, error) {
	return c.do(http.MethodGet, url, nil, timeout)
}

type reply struct{ *outbound.Response }

// at is $response->json($path).
func (r *reply) at(path string) any {
	value, _ := apiwrite.Decode(r.Body)
	return dig(value, path)
}

func (r *reply) items(path string) []any {
	list, _ := r.at(path).([]any)
	return list
}

func dig(value any, path string) any {
	for key := range strings.SplitSeq(path, ".") {
		m, _ := value.(*phpvalue.Map)
		value = m.Get(key)
	}
	return value
}

// query is http_build_query() after array_filter().
func query(pairs ...string) string {
	var parts []string
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" && pairs[i+1] != "0" {
			parts = append(parts, pairs[i]+"="+strings.ReplaceAll(url.QueryEscape(pairs[i+1]), "+", "%20"))
		}
	}
	return "?" + strings.Join(parts, "&")
}

func text(m *phpvalue.Map, key, fallback string) string {
	if value := m.Get(key); value != nil {
		return apiwrite.String(value)
	}
	return fallback
}

func optionalInt(value any) any {
	if value == nil {
		return nil
	}
	return apiwrite.Int(value)
}

// relativeName is the name in the zone. @ is the zone itself.
func relativeName(z *Zone, hostname string) string {
	hostname = Normalize(hostname)
	if hostname == z.Name {
		return "@"
	}
	return hostname[:max(0, len(hostname)-len(z.Name)-1)]
}

func absoluteName(z *Zone, name string) string {
	if name == "@" {
		return z.Name
	}
	return asciiLower(name) + "." + z.Name
}

// recordValue ends a CNAME target with a dot, which makes it a full name.
func recordValue(kind, content string) string {
	if kind == "CNAME" {
		return strings.TrimRight(content, ".") + "."
	}
	return content
}

func shownValue(kind, value string) string {
	if kind == "CNAME" {
		return strings.TrimRight(value, ".")
	}
	return value
}

// ownershipName is OwnershipTxtRecord::name(): the TXT record with the
// ownership comment, for providers without record comments.
func ownershipName(z *Zone, hostname, kind string) (string, error) {
	hostname = Normalize(hostname)
	prefix := "_coolify-" + asciiLower(kind)
	name := prefix + "-" + hostname
	if hostname == z.Name {
		name = prefix + "." + z.Name
	}
	fits := func() bool {
		label, _, _ := strings.Cut(name, ".")
		return len(name) <= 253 && len(label) <= 63
	}
	if !fits() && hostname != z.Name {
		sum := sha256.Sum256([]byte(hostname))
		name = prefix + "-" + hex.EncodeToString(sum[:])[:32] + "." + z.Name
	}
	if !fits() {
		return "", &Error{"The name of " + hostname + " is too long for the ownership TXT record of Coolify."}
	}
	return name, nil
}

// Package gitsource talks to GitHub, GitLab and Gitea with the credentials of a
// connected git source. It ports bootstrap/helpers/{github,gitlab,gitea}.php and
// App\Actions\Application\LookupGitAppRepository.
//
// The caller checks that its team may use a source: the loaders do not.
package gitsource

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/outbound"
	"app/internal/remote"
	"go.laravel.com/crypt"
)

// Client is safe for concurrent use. A Github value is not.
type Client struct {
	DB    *sql.DB
	HTTP  *outbound.Client
	Key   *crypt.Encrypter
	Locks remote.Cache // The Laravel cache, whose locks also exclude PHP.
	Now   func() time.Time
	// Update runs fn in a transaction that is saved before Update returns.
	Update func(ctx context.Context, fn func(u *apiwrite.Unit) error) error
}

// ForJob is the client of a live job: ForJob(d.Write, d.HTTP, d.Remote.Cache).
func ForJob(write *apiwrite.Service, client *outbound.Client, locks remote.Cache) *Client {
	return &Client{
		DB: write.Effects.Writer, HTTP: client, Key: write.Crypt, Locks: locks, Update: write.InTx,
		Now: func() time.Time {
			if write.Clock != nil {
				return write.Clock()
			}
			return time.Now()
		},
	}
}

// ForCall is the client of a write route. It saves the open transaction of the
// request before it reads a source, so no row stays locked during a request to
// the provider.
func ForCall(c *apiwrite.Call) (*Client, error) {
	if err := c.Commit(); err != nil {
		return nil, err
	}
	client := ForJob(c.Service, c.HTTP, c.Remote.Cache)
	client.Now = c.Now
	client.Update = func(_ context.Context, fn func(u *apiwrite.Unit) error) error {
		if err := fn(c.Unit); err != nil {
			return err
		}
		return c.Commit()
	}
	return client, nil
}

// Error is an exception with the text and the code of PHP.
type Error struct {
	Message string
	Code    int
}

func (e *Error) Error() string { return e.Message }

func fail(code int, message string) error { return &Error{message, code} }

var errNoSource = errors.New("the git source does not exist")

// ErrNotFound reports a source that does not exist.
func ErrNotFound(err error) bool { return errors.Is(err, errNoSource) }

func (c *Client) decrypt(values ...*sql.NullString) error {
	for _, value := range values {
		if !value.Valid {
			continue
		}
		text, err := cryptreader.String(c.Key, value.String)
		if err != nil {
			return errors.New("The payload is invalid.")
		}
		value.String = text
	}
	return nil
}

// retryShort is ->retry(3, 200, throw: false).
func retryShort(when func(error) bool) outbound.Retry {
	return outbound.Retry{Times: 3, Delay: func(int, error) time.Duration { return 200 * time.Millisecond }, When: when}
}

func join(base, endpoint string) string {
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(endpoint, "/")
}

func decode(response *outbound.Response) any {
	value, _ := apiwrite.Decode(response.Body)
	return value
}

// field is data_get($response->json(), $path, $fallback) for keys of objects.
func field(value any, path string, fallback any) any {
	for key := range strings.SplitSeq(path, ".") {
		m, _ := value.(*apiwrite.Map)
		if m == nil || !m.Has(key) {
			return fallback
		}
		value = m.Get(key)
	}
	return value
}

// message is data_get($response->json(), 'message', $fallback).
func message(response *outbound.Response, fallback string) string {
	return apiwrite.String(field(decode(response), "message", fallback))
}

func rawURLEncode(text string) string { return strings.ReplaceAll(url.QueryEscape(text), "+", "%20") }

func encodePath(path string) string {
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = rawURLEncode(parts[i])
	}
	return strings.Join(parts, "/")
}

func denied(status int) bool { return status == http.StatusNotFound || status == http.StatusForbidden }

package bootstrap

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"time"

	"app/internal/api"
)

// Keep test credentials out of process arguments and avoid starting a second server.
func Compare(a *api.App, h http.Handler, in io.Reader, out io.Writer) error {
	var q struct {
		Method, Path string
		Headers      map[string]string
		Body         json.RawMessage
		// Raw is a body that need not be JSON.
		Raw string
		// Bytes is a body that is not UTF-8, in base64.
		Bytes []byte
		// Now freezes the clock of the write routes and audit events, so stored times are equal in PHP and Go.
		Now *time.Time
	}
	if err := json.NewDecoder(in).Decode(&q); err != nil {
		return errors.New("invalid comparison input")
	}
	if q.Now != nil && a.Write != nil {
		a.Write.Clock = func() time.Time { return *q.Now }
		a.Effects.Clock = a.Write.Clock
		if a.Write.Remote != nil {
			a.Write.Remote.Now = a.Write.Clock
		}
		a.Write.Debug = true
		// The harness reads the audit table, not the log file.
		a.Effects.LogAudit = nil
	}
	if q.Raw != "" {
		q.Body = []byte(q.Raw)
	}
	if len(q.Bytes) > 0 {
		q.Body = q.Bytes
	}
	r, err := http.NewRequest(q.Method, q.Path, bytes.NewReader(q.Body))
	if err != nil || r.URL.IsAbs() || r.URL.Host != "" {
		return errors.New("expected a local request path")
	}
	r.RemoteAddr = "127.0.0.1:12345"
	for k, v := range q.Headers {
		r.Header.Set(k, v)
	}
	if len(q.Body) > 0 && r.Header.Get("Content-Type") == "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	headers := map[string]string{}
	for k := range w.Header() {
		headers[k] = w.Header().Get(k)
	}
	return json.NewEncoder(out).Encode(map[string]any{"status": w.Code, "headers": headers, "body": w.Body.String()})
}

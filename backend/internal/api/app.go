package api

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/auditlog"
	"app/internal/handoff"
	"app/internal/mcp"
	"app/internal/sqltext"

	"go.laravel.com/crypt"
)

// App has the settings and the connections of the API program.
type App struct {
	Write                                   *apiwrite.Service
	Queue                                   *handoff.Queue
	Writes, Webhooks, MCPServer             bool
	MCP                                     *mcp.Server
	Effects                                 *access.Effects
	Audit                                   *crypt.Encrypter // seals the audit rows of the project writes
	AuditFile                               *auditlog.File
	Root                                    string
	DB                                      *sqltext.DB
	Version                                 string
	Migrations                              []string
	Enabled, Cloud, ProjectWrites, Extended bool
	Rate, Failed                            int
	Limits                                  limits
}

func (a *App) client(r *http.Request) string {
	var proxies string
	if a.DB != nil {
		// Health must still work while the instance settings table is being migrated.
		_ = a.DB.QueryRowContext(r.Context(), "SELECT COALESCE(trusted_proxies,'') FROM instance_settings WHERE id=0").Scan(&proxies)
	}
	return "ip:" + access.ClientIP(r, proxies, a.Cloud).String()
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

// Unwrap gives http.ResponseController the connection, for Call.SlowReply.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (a *App) Protected(next func(http.ResponseWriter, *http.Request, access.Principal)) http.HandlerFunc {
	return a.throttled(nil, next)
}

// throttled is Protected with one more limit. PHP applies every limit before it
// checks the membership and the abilities, so a refused request also counts.
func (a *App) throttled(limit func(http.ResponseWriter, *http.Request, access.Principal) bool, next func(http.ResponseWriter, *http.Request, access.Principal)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if access.BridgeOf(r.Context()) != nil {
			allow := func(access.Principal) bool { return true }
			if p, ok := access.Authenticate(w, r, a.DB, a.Cloud, allow, a.Effects); ok {
				next(w, r, p)
			}
			return
		}
		a.countFailures(w, r, func(response *statusWriter, now int64) {
			p, ok := access.Authenticate(response, r, a.DB, a.Cloud, func(p access.Principal) bool {
				return a.allowUser(response, r, p, now) && (limit == nil || limit(response, r, p))
			}, a.Effects)
			if ok {
				next(response, r, p)
			}
		})
	}
}

func (a *App) allowUser(w http.ResponseWriter, r *http.Request, p access.Principal, now int64) bool {
	client := "user:" + strconv.FormatInt(p.UserID, 10)
	if p.UserID == 0 {
		client = a.client(r)
	}
	return a.Limits.allow(r.Context(), w, client, a.Rate, now)
}

// countFailures blocks a client after too many refused requests.
func (a *App) countFailures(w http.ResponseWriter, r *http.Request, serve func(*statusWriter, int64)) {
	now := time.Now().Unix()
	key := ""
	header := r.Header.Get("Authorization")
	if scheme, token, ok := strings.Cut(header, " "); ok && strings.EqualFold(scheme, "Bearer") && token != "" {
		key = fmt.Sprintf("token:%x", sha256.Sum256([]byte(token)))
	} else {
		key = a.client(r)
	}
	if a.Failed > 0 && a.Limits.checkBlock(r.Context(), w, key, now) {
		return
	}
	response := &statusWriter{w, http.StatusOK}
	defer func() {
		if a.Limits.record(r.Context(), key, response.code, a.Failed, now) && a.Effects != nil {
			a.notifyFailure(r, response.code)
		}
	}()
	serve(response, now)
}

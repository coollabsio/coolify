// Package ingress connects the loopback servers of Go to the Nginx of the Coolify container.
package ingress

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// peerHeader has the address of the TCP client of Nginx, which PHP gets as REMOTE_ADDR. Nginx always sets it.
const peerHeader = "X-Coolify-Peer"

// Peer gives handlers the client of Nginx as the peer of the request. Only a server on loopback may use it: another
// process of the container is trusted already.
func Peer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := r.Header.Get(peerHeader)
		r.Header.Del(peerHeader)
		if peer, err := netip.ParseAddr(value); err == nil {
			r.RemoteAddr = net.JoinHostPort(peer.Unmap().String(), "0")
		}
		next.ServeHTTP(w, r)
	})
}

// Unported gives the request to PHP. Call it before the first change.
func Unported(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Coolify-Runtime", "unported")
	w.WriteHeader(http.StatusNotImplemented)
	_, _ = w.Write([]byte("PHP serves this request.\n"))
}

// CORS lets the pages of every site call the API with a token, as config/cors.php does. No cookie works there.
func CORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		if strings.HasPrefix(r.URL.Path, "/api/") {
			header.Set("Access-Control-Allow-Origin", "*")
			if method := r.Header.Get("Access-Control-Request-Method"); r.Method == http.MethodOptions && method != "" {
				header.Set("Access-Control-Allow-Methods", strings.ToUpper(method))
				header.Set("Access-Control-Allow-Headers", r.Header.Get("Access-Control-Request-Headers"))
				header.Set("Access-Control-Max-Age", "0")
				header.Set("Vary", "Access-Control-Request-Method, Access-Control-Request-Headers")
				w.WriteHeader(http.StatusNoContent)
				return
			}
			header.Set("Access-Control-Expose-Headers", "X-Total-Count")
		}
		next.ServeHTTP(w, r)
	})
}

// StopTime is the time of the running requests after SIGTERM. "docker stop" kills the container after 10 seconds.
const StopTime = 7 * time.Second

// Serve answers requests until ctx ends. Then it takes no new request, which Nginx gives to PHP, and running requests
// have the time of grace to finish.
func Serve(ctx context.Context, server *http.Server, grace time.Duration) error {
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), grace)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped
	return nil
}

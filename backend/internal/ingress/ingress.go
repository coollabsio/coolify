// Package ingress connects the loopback servers of Go to the Nginx of the Coolify container.
package ingress

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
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

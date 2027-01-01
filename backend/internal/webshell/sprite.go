package webshell

import (
	_ "embed"
	"net/http"
)

// sprite is App\Support\Reicons::sprite().
//
//go:embed reicons.svg
var sprite []byte

// WithSprite answers the icon sprite, which is outside the web middleware in PHP too.
func WithSprite(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/reicons.svg" || r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "immutable, max-age=31536000, public")
		_, _ = w.Write(sprite)
	})
}

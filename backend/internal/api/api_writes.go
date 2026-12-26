package api

import (
	"net/http"

	"app/internal/access"
	"app/internal/apiwrite"
	"go.laravel.com/routing"
)

// writeAreas are the write routes behind COOLIFY_API_WRITES. Each area has a
// file api_w_<area>.go that adds itself here from init().
var writeAreas []func(*App, *routing.Router)

func registerWrites(area func(*App, *routing.Router)) { writeAreas = append(writeAreas, area) }

func (a *App) RegisterWriteAreas(routes *routing.Router) {
	for _, area := range writeAreas {
		area(a, routes)
	}
}

// handleWrite registers one write route, for example "POST /api/v1/tags".
func (a *App) handleWrite(routes *routing.Router, pattern string, handler apiwrite.Handler) {
	handle := a.Write.Handle(handler)
	routes.Handle(pattern, a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) { handle(w, r, p) }))
}

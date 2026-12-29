// Package canvasview remembers the view on which the user left a list, and has the shared props of the canvas pages.
package canvasview

import (
	"slices"
	"strconv"

	"app/internal/webauth"
)

func viewCookie(c *webauth.Context, page string) string {
	return "coolify_" + strconv.FormatInt(c.User.ID, 10) + "_" + page + "_view"
}

// Opens is RemembersCanvasView::prefersCanvasView(): the user left the list on the canvas. A ?view= link picks the
// list again.
func Opens(c *webauth.Context, page string) bool {
	if asked := c.Query("view"); slices.Contains([]string{"table", "grid", "list"}, asked) {
		c.Cookies.Forever(viewCookie(c, page), asked)
		return false
	}
	return c.Cookies.Get(viewCookie(c, page)) == "canvas"
}

// ListView is the view of a list, or canvas when the user left the list on the canvas.
func ListView(c *webauth.Context, page, standard string) (view string, canvas bool) {
	if Opens(c, page) {
		return "", true
	}
	return ShownView(c, page, standard), false
}

// ShownView is RemembersCanvasView::listView().
func ShownView(c *webauth.Context, page, standard string) string {
	for _, view := range []string{c.Query("view"), c.Cookies.Get(viewCookie(c, page))} {
		if view == "table" || view == "grid" {
			return view
		}
	}
	return standard
}

func Remember(c *webauth.Context, page string) {
	c.Cookies.Forever(viewCookie(c, page), "canvas")
}

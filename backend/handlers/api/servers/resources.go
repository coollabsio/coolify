package servers

import (
	"app/internal/api"
	"app/internal/apipage"
	"app/internal/apiview"
)

func Resources(c *api.Context) {
	items, err := apiview.ServerResources(c.R.Context(), c.DB, c.P, c.R.PathValue("uuid"))
	apipage.Reply(c.W, items, err, "Server not found.")
}

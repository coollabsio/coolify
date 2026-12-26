package main

import (
	"app/handlers/web/serverops"
	"app/routes"
)

func init() { routes.Pages = append(routes.Pages, serverops.Register) }

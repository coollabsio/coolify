package main

import (
	"app/handlers/web/security"
	"app/routes"
)

func init() { routes.Pages = append(routes.Pages, security.Register) }

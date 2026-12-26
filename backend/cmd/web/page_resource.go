package main

import (
	"app/handlers/web/resources"
	"app/routes"
)

func init() { routes.Pages = append(routes.Pages, resources.Register) }

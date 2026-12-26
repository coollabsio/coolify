package main

import (
	"app/internal/webresource"
	"app/routes"
)

func init() { routes.Pages = append(routes.Pages, webresource.Register) }

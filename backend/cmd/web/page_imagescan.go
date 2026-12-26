package main

import (
	"app/handlers/web/imagescan"
	"app/routes"
)

func init() { routes.Pages = append(routes.Pages, imagescan.Register) }

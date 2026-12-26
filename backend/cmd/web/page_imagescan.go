package main

import (
	"app/internal/webimagescan"
	"app/routes"
)

func init() { routes.Pages = append(routes.Pages, webimagescan.Register) }

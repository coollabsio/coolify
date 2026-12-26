package main

import (
	"app/internal/websecurity"
	"app/routes"
)

func init() { routes.Pages = append(routes.Pages, websecurity.Register) }

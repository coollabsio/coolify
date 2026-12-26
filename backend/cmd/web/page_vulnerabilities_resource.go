package main

import (
	"app/internal/webvulnerabilities"
	"app/routes"
)

func init() { routes.Pages = append(routes.Pages, webvulnerabilities.Register) }

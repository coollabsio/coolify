package main

import (
	"app/handlers/web/vulnerabilities"
	"app/routes"
)

func init() { routes.Pages = append(routes.Pages, vulnerabilities.Register) }

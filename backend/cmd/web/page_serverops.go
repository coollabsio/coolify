package main

import (
	"app/internal/webserverops"
	"app/routes"
)

func init() { routes.Pages = append(routes.Pages, webserverops.Register) }

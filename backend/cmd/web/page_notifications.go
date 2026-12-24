package main

import (
	"app/internal/webauth"
	"app/internal/webnotifications"
)

func init() {
	pages = append(pages, func(app *webauth.App) { webnotifications.Register(app, jobs) })
}

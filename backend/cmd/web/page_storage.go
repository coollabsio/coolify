package main

import (
	"app/internal/webauth"
	"app/internal/webstorage"
)

func init() {
	pages = append(pages, func(app *webauth.App) { webstorage.Register(app, jobs) })
}

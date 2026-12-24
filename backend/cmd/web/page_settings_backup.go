package main

import (
	"app/internal/webauth"
	"app/internal/webdata"
)

func init() {
	pages = append(pages, func(app *webauth.App) { webdata.RegisterInstanceBackup(app, jobs) })
}

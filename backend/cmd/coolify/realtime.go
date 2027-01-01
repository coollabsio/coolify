package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"

	"app/internal/config"
	"app/internal/database"
	"app/internal/realtime"
)

func init() {
	register("realtime", "Runs the WebSocket server for live updates: realtime [address]", loaded(serveRealtime))
}

func serveRealtime(ctx context.Context, args []string) error {
	s := config.Get()
	settings := realtime.Config{AppID: s.Pusher.ID, Key: s.Pusher.Key, Secret: s.Pusher.Secret, Cloud: s.Cloud}
	if settings.Secret == "" || settings.Secret == "coolify" {
		const reason = "PUSHER_APP_SECRET is not set, so everybody can read the live updates. Set a random value in .env"
		if !slices.Contains([]string{"local", "development", "testing"}, strings.ToLower(string(s.App.Env))) {
			return errors.New(reason)
		}
		fmt.Fprintln(os.Stderr, "   WARN  "+reason+".")
	}
	db, err := database.Open(s.Database.URL, database.Options{Connections: 4, ReadOnly: true})
	if err != nil {
		return err
	}
	defer db.Close()
	settings.DB = db
	address := "0.0.0.0:" + s.Pusher.BackendPort
	if len(args) > 0 {
		address = args[0]
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	fmt.Println("   INFO  Realtime server listens on", listener.Addr())
	return realtime.New(settings).Serve(ctx, listener)
}

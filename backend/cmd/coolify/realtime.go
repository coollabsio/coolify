package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"

	"app/internal/config"
	"app/internal/realtime"
)

func init() {
	register("realtime", "Runs the WebSocket server for live updates: realtime [address]", serveRealtime)
}

func serveRealtime(ctx context.Context, args []string) error {
	if err := config.Load(); err != nil {
		return err
	}
	settings := realtime.Config{
		AppID: config.String("PUSHER_APP_ID", "coolify"), Key: config.String("PUSHER_APP_KEY", "coolify"), Secret: config.String("PUSHER_APP_SECRET", "coolify"),
	}
	if settings.Secret == "" || settings.Secret == "coolify" {
		const reason = "PUSHER_APP_SECRET is not set, so everybody can read the live updates. Set a random value in .env"
		if !slices.Contains([]string{"local", "development", "testing"}, strings.ToLower(config.String("APP_ENV", ""))) {
			return errors.New(reason)
		}
		fmt.Fprintln(os.Stderr, "   WARN  "+reason+".")
	}
	address := "0.0.0.0:" + cmp.Or(config.String("PUSHER_BACKEND_PORT", ""), "6001")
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

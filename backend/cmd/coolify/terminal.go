package main

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"

	"app/internal/config"
	"app/internal/terminalserver"
)

func init() {
	register("terminal", "Runs the WebSocket server for terminals: terminal [address]", serveTerminal)
}

func serveTerminal(ctx context.Context, args []string) error {
	if err := config.Load(); err != nil {
		return err
	}
	address := ":6002"
	if len(args) > 0 {
		address = args[0]
	}
	var log *slog.Logger
	env := strings.ToLower(config.String("APP_ENV", ""))
	if env == "local" || env == "development" || config.Bool("TERMINAL_DEBUG", false) {
		log = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	fmt.Println("   INFO  Terminal server listens on", listener.Addr())
	coolify := net.JoinHostPort(cmp.Or(config.String("TERMINAL_AUTH_HOST", ""), "127.0.0.1"), "8080")
	return terminalserver.New("http://"+coolify, log).Serve(ctx, listener)
}

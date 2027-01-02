package main

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"net"
	"strings"

	"app/internal/config"
	"app/internal/terminalserver"
)

func init() {
	register("terminal", "Runs the WebSocket server for terminals: terminal [address]", loaded(serveTerminal))
}

func serveTerminal(ctx context.Context, args []string) error {
	address := ":6002"
	if len(args) > 0 {
		address = args[0]
	}
	var logger *slog.Logger
	s := config.Get()
	env := strings.ToLower(string(s.App.Env))
	if env == "local" || env == "development" || s.Terminal.Debug {
		logger = slog.New(slog.NewTextHandler(log.Writer(), nil))
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	fmt.Println("   INFO  Terminal server listens on", listener.Addr())
	coolify := net.JoinHostPort(s.Terminal.AuthHost, "8080")
	return terminalserver.New("http://"+coolify, logger).Serve(ctx, listener)
}

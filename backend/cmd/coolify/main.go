// Command coolify runs the parts of Coolify that need no PHP: coolify <command> [argument...]
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"app/internal/config"
	"app/internal/operator"
)

type command struct {
	help string
	run  func(ctx context.Context, args []string) error
}

var commands = map[string]command{}

// register adds a command. Each group of commands has its own file, which calls it from init.
func register(name, help string, run func(ctx context.Context, args []string) error) {
	if _, taken := commands[name]; taken {
		panic("coolify: two commands have the name " + name)
	}
	commands[name] = command{help, run}
}

// loaded reads .env before a command that "coolify start" does not prepare.
func loaded(run func(ctx context.Context, args []string) error) func(ctx context.Context, args []string) error {
	return func(ctx context.Context, args []string) error {
		if err := config.Load(); err != nil {
			return err
		}
		return run(ctx, args)
	}
}

func main() {
	// Cache settings before the writer reads them. Parsing the environment can itself log warnings.
	config.Use()
	// The default slog handler also writes through log. Commands can reload settings from .env.
	log.SetOutput(logWriter{os.Stderr})
	output = logWriter{os.Stdout}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	name := os.Args[1]
	switch name {
	case "list", "help", "--help", "-h":
		usage()
		return
	case "--version", "-V":
		if err := config.Load(); err != nil {
			fmt.Fprintln(log.Writer(), "coolify:", err)
			os.Exit(1)
		}
		fmt.Println("Coolify", config.Get().Version)
		return
	}
	found, ok := commands[name]
	if !ok {
		fmt.Fprintf(log.Writer(), "coolify: unknown command %q\n", name)
		usage()
		os.Exit(2)
	}
	err := found.run(ctx, os.Args[2:])
	var code operator.Exit
	if errors.As(err, &code) { // The command printed the reason.
		os.Exit(int(code))
	}
	if err != nil {
		fmt.Fprintln(log.Writer(), "coolify:", err)
		os.Exit(1)
	}
}

func usage() {
	names := make([]string, 0, len(commands))
	for name := range commands {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		fmt.Fprintf(os.Stderr, "  %-32s %s\n", name, commands[name].help)
	}
}

// Command coolify runs the parts of Coolify that need no PHP: coolify <command> [argument...]
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"syscall"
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

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	found, ok := commands[os.Args[1]]
	if !ok {
		fmt.Fprintf(os.Stderr, "coolify: unknown command %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err := found.run(ctx, os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "coolify:", err)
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

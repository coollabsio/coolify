package main

import (
	"context"
	"os"

	"app/internal/operator"
)

func init() {
	for _, command := range operator.Commands() {
		register(command.Name, command.Help, func(ctx context.Context, args []string) error {
			return command.Start(ctx, args, os.Stdin, os.Stdout)
		})
	}
}

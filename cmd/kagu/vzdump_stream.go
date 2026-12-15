package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"github.com/ldesfontaine/kagu/internal/edge/agent"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// kagu agent vzdump-stream : ce que restic lance sous le compte de l'agent
// pour sauvegarder un invité ; le flux de vzdump sur la sortie standard, par la
// porte root. L'ordre signé que la porte juge vient de l'environnement
// (brand.GateOrderEnv) que l'agent a donné à restic.
func runVzdumpStream(args []string) error {
	if len(args) != 0 {
		return errors.New("vzdump-stream takes no argument")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return agent.StreamVzdump(ctx, os.Getenv(brand.GateOrderEnv), os.Stdout, os.Stderr)
}

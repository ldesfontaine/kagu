package main

import (
	"context"
	"errors"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/ldesfontaine/kagu/internal/edge/agent"
	"github.com/ldesfontaine/kagu/internal/edge/gate"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/version"
)

// kagu gate : une connexion de la porte root, servie en root par
// kagu-gate@.service, la socket sur l'entrée standard (Accept=yes). systemd
// seul la lance ; elle ne prend aucune option. La politique est celle que
// root a écrite, jamais l'identité de l'agent ; les ordres servis vivent dans
// le dossier d'état de la porte, à root.
func runGate(args []string) error {
	if len(args) > 0 {
		return errors.New("gate takes no argument")
	}
	if os.Geteuid() != 0 {
		return errors.New("the gate runs as root")
	}
	conn, err := net.FileConn(os.Stdin)
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	return gate.Serve(ctx, conn, gate.Options{
		Version:  version.Number(),
		AgentUID: gate.AgentAccountUID,
		Policy:   agent.ReadPolicyForGate,
		Clock:    agent.SystemClock,
		Served:   gate.Served{Dir: brand.GateStateDir},
		Audit:    auditToSystemJournal,
		Handlers: map[string]gate.Handler{gate.GestureVzdump: gate.VzdumpHandler(gate.SystemdRunLauncher(machine.SystemdRunBinary))},
	})
}

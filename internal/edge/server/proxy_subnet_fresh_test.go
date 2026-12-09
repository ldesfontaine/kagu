package server

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// R-D5-15 : une machine neuve tire sa première /28 dans la plage par défaut,
// sans que personne ait réglé la plage.
func TestR_D5_15_AFreshMachineDrawsItsFirst28(t *testing.T) {
	db := storetest.Open(t)
	machines := machine.New(db, machine.NewSessions(), slog.New(slog.NewTextHandler(os.Stderr, nil)))
	enrolled := storetest.EnrollMachine(t, machines, "11111111-2222-4333-8444-000000000001", "vps")

	servicesRange, taken, err := db.MachineProxySubnets(context.Background(), enrolled.ID)
	if err != nil {
		t.Fatal(err)
	}
	if servicesRange != deploy.DefaultServicesRange {
		t.Fatalf("range %q, want %q", servicesRange, deploy.DefaultServicesRange)
	}
	got, err := deploy.DrawProxySubnet(servicesRange, taken)
	if err != nil || got != "172.29.0.0/28" {
		t.Fatalf("first /28 %q, %v; want 172.29.0.0/28", got, err)
	}
}

package deploy_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
)

// R-D5-21 : un mot de passe d'adresse que l'envoi refuse n'écrit rien en base.
// Les refus que la base réelle ne produit pas facilement (projet partagé,
// agent non scellé) sont posés ici ; TestR_D5_21_ARefusedOrderLeavesTheAddressAsItWas
// (internal/edge/server) tient les autres sur une vraie base.
func TestR_D5_21_ARefusedSendWritesNoAddressUser(t *testing.T) {
	protection := directory.AddressProtection{BasicUser: "client"}
	const password = "temoin-mot-de-passe-adresse-3f81" // gitleaks:allow
	refusals := []struct {
		name  string
		build func() (*deploy.Service, *fakeDeclarations, *fakeSender)
		want  error
	}{
		{"project shared", func() (*deploy.Service, *fakeDeclarations, *fakeSender) {
			sibling := nextcloud()
			sibling.ID, sibling.Name = "svc_sibling", "sibling"
			return protectBench(fakeServices{service: deployedNextcloud(), neighbours: []directory.Service{sibling}}, &fakeSender{})
		}, directory.ErrProjectShared},
		{"agent not sealed", func() (*deploy.Service, *fakeDeclarations, *fakeSender) {
			return protectBench(fakeServices{service: deployedNextcloud()}, &fakeSender{err: action.ErrAgentUnsealed})
		}, action.ErrAgentUnsealed},
		{"machine offline", func() (*deploy.Service, *fakeDeclarations, *fakeSender) {
			return protectBench(fakeServices{service: deployedNextcloud()}, &fakeSender{err: action.ErrMachineOffline})
		}, action.ErrMachineOffline},
		{"service busy", func() (*deploy.Service, *fakeDeclarations, *fakeSender) {
			return protectBench(fakeServices{service: deployedNextcloud()}, &fakeSender{err: deploy.ErrServiceBusy})
		}, deploy.ErrServiceBusy},
	}
	for _, refusal := range refusals {
		t.Run(refusal.name, func(t *testing.T) {
			service, declarations, sender := refusal.build()
			run, err := service.ProtectAddress(context.Background(), serviceID, "adr_main", protection, password)
			if !errors.Is(err, refusal.want) || run != nil {
				t.Fatalf("run %+v, error %v, want %v", run, err, refusal.want)
			}
			if len(declarations.protected) != 0 || len(sender.sent) != 0 {
				t.Fatalf("written %+v, sent %d", declarations.protected, len(sender.sent))
			}
		})
	}

	t.Run("an accepted send writes the user once", func(t *testing.T) {
		service, declarations, sender := protectBench(fakeServices{service: deployedNextcloud()}, &fakeSender{})
		run, err := service.ProtectAddress(context.Background(), serviceID, "adr_main", protection, password)
		if err != nil || run == nil {
			t.Fatalf("run %+v, error %v", run, err)
		}
		if len(declarations.protected) != 1 || declarations.protected[0] != protection || len(sender.sent) != 1 {
			t.Fatalf("written %+v, sent %d", declarations.protected, len(sender.sent))
		}
	})
}

func deployedNextcloud() directory.Service {
	service := nextcloud()
	service.Life = directory.LifeRunning
	return service
}

func protectBench(services fakeServices, sender *fakeSender) (*deploy.Service, *fakeDeclarations, *fakeSender) {
	machines := fakeMachines{status: activeMachine("observe,docker.deploy,docker.update")}
	machines.status.Agent.ServiceRollbackVersion = 1
	declarations := &fakeDeclarations{}
	return deploy.New(services, declarations, machines, fakeRuns{last: succeededRun()}, nil, sender, slog.New(slog.DiscardHandler)), declarations, sender
}

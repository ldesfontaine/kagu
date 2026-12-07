package restic

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// staleStore lit une destination sans empreinte épinglée, comme un rapport qui
// a lu avant qu'un autre épingle la sienne ; l'écriture dit l'empreinte déjà posée.
type staleStore struct {
	Store
}

func (staleStore) GetExternalDestination(context.Context, string) (Destination, error) {
	return Destination{ID: "0123456789abcdef", Kind: DestinationKindSFTP}, nil
}

func (staleStore) NoteExternalSFTP(context.Context, string, string, string, string) error {
	return ErrHostKeyPinnedOther
}

// R-E3-14 : un rapport lu avant l'épinglage d'une autre empreinte est refusé
// à l'écriture, sans clé publique gardée (pas de comparaison hors transaction).
func TestR_E3_14_AReportThatLosesTheRaceForThePinIsRefusedAsAChangedHostKey(t *testing.T) {
	service := &Service{store: staleStore{}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	report := &agentwire.ExternalSFTPReport{
		PublicKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
		HostKeyFP: "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB",
	}
	outcome := service.judgeSFTPReport(context.Background(), ExternalSource{DestinationID: "0123456789abcdef", MachineID: "m1"}, report,
		ProvisionOutcome{RunID: "r1", State: StateSucceeded})
	if outcome.State != StateFailed || outcome.Reason != agentwire.ReasonSFTPHostKeyChanged {
		t.Errorf("issue %+v, il faut un échec %s", outcome, agentwire.ReasonSFTPHostKeyChanged)
	}
}

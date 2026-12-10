package restic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// orderStore garde ce que le rattachement d'un rapport lit et écrit : la
// dernière exécution de chaque sauvegarde et son historique. Le reste de Store
// n'est jamais appelé.
type orderStore struct {
	Store
	mu      sync.Mutex
	backups map[string]Backup
	history map[string][]Outcome
}

func (s *orderStore) FindResticBackupByRun(_ context.Context, sourceID, runID string) (Backup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, backup := range s.backups {
		if runID != "" && backup.LastRunID == runID && backup.SourceMachineID == sourceID {
			return backup, nil
		}
	}
	return Backup{}, ErrBackupNotFound
}

func (s *orderStore) NoteResticRunSent(_ context.Context, id, runID string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	backup := s.backups[id]
	backup.LastRunID, backup.Last = runID, Outcome{RunID: runID, State: StateSent}
	s.backups[id] = backup
	return nil
}

func (s *orderStore) GetResticBackup(_ context.Context, id string) (Backup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	backup, ok := s.backups[id]
	if !ok {
		return Backup{}, ErrBackupNotFound
	}
	return backup, nil
}

func (s *orderStore) RecordResticOutcome(_ context.Context, id string, outcome Outcome) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	backup := s.backups[id]
	backup.Last = outcome
	s.backups[id] = backup
	if outcome.IsFinished() {
		s.history[id] = append(s.history[id], outcome)
	}
	return nil
}

func (s *orderStore) FindResticLinkByVerifyRun(context.Context, string, string) (Link, error) {
	return Link{}, ErrLinkNotFound
}

func (s *orderStore) FindExternalSourceByVerifyRun(context.Context, string, string) (ExternalSource, error) {
	return ExternalSource{}, errors.New("not found")
}

func (s *orderStore) FindExternalSourceByProvisionRun(context.Context, string, string) (ExternalSource, error) {
	return ExternalSource{}, errors.New("not found")
}

func (s *orderStore) FindExternalSourceByProbeRun(context.Context, TestProbe, string, string) (ExternalSource, error) {
	return ExternalSource{}, errors.New("not found")
}

// instantSender est un agent plus prompt que le serveur : il rapporte la
// réussite dès que le run est écrit, avant que l'envoi ne rende la main. Il
// joue ce que fait action.send : Locked, puis la livraison. Send et
// SendWithSecret, qui n'ont pas de crochet, rapportent dès l'écriture aussi :
// un ordre qui passerait par eux perdrait son rapport.
type instantSender struct {
	Sender
	service *Service
	t       *testing.T
}

func (i *instantSender) SendForService(ctx context.Context, order action.ServiceOrder) (action.Run, error) {
	run := action.Run{ID: "run-1", MachineID: order.MachineID, State: action.StateSent}
	if order.Locked != nil {
		order.Locked(ctx, run)
	}
	i.report(ctx, run)
	return run, nil
}

func (i *instantSender) Send(ctx context.Context, machineID string, _ agentwire.Kind, _ json.RawMessage) (action.Run, error) {
	run := action.Run{ID: "run-1", MachineID: machineID, State: action.StateSent}
	i.report(ctx, run)
	return run, nil
}

func (i *instantSender) SendWithSecret(ctx context.Context, machineID string, kind agentwire.Kind, params, _ json.RawMessage, _ string) (action.Run, error) {
	return i.Send(ctx, machineID, kind, params)
}

func (i *instantSender) report(ctx context.Context, run action.Run) {
	results := []agentwire.ActionResult{{RunID: run.ID, State: agentwire.ActionSucceeded}}
	if err := i.service.RecordResults(ctx, run.MachineID, results); err != nil {
		i.t.Fatal(err)
	}
}

// lostSender écrit le run et ne le livre pas : le flux est tombé entre-temps.
type lostSender struct{ Sender }

func (lostSender) SendForService(ctx context.Context, order action.ServiceOrder) (action.Run, error) {
	run := action.Run{ID: "run-1", MachineID: order.MachineID, State: action.StateSent}
	if order.Locked != nil {
		order.Locked(ctx, run)
	}
	run.State, run.Reason = action.StateFailed, action.ReasonUndelivered
	return run, nil
}

func countRuns(store *orderStore, backupID string) int {
	return len(store.history[backupID])
}

// R-SAUV-x : un rapport reçu juste après l'écriture de l'ordre trouve sa
// sauvegarde ; l'issue s'écrit une fois et « envoyé » ne la recouvre pas. La
// nuit (service vide) et un service (verrou) passent par le même envoi.
func TestR_SAUV_x_AResultReportedRightAfterTheOrderIsRecorded(t *testing.T) {
	for name, serviceID := range map[string]string{"night": "", "service": "service-1"} {
		t.Run(name, func(t *testing.T) {
			store := &orderStore{
				backups: map[string]Backup{"backup-1": {ID: "backup-1", SourceMachineID: "source"}},
				history: map[string][]Outcome{},
			}
			service := New(store, nil, slog.New(slog.DiscardHandler))
			service.SetSender(&instantSender{service: service, t: t})

			run, err := service.sendBackup(context.Background(), store.backups["backup-1"], serviceID, json.RawMessage(`{}`), ErrSourceRightMissing)
			if err != nil {
				t.Fatal(err)
			}
			got := store.backups["backup-1"]
			if got.LastRunID != run.ID || got.Last.State != StateSucceeded {
				t.Fatalf("the outcome is lost or overwritten: %+v", got)
			}
			if count := countRuns(store, "backup-1"); count != 1 {
				t.Fatalf("%d runs in the history, want 1", count)
			}
		})
	}
}

// Un rapport de sauvegarde qui ne se rattache à aucune sauvegarde est jeté avec
// une trace (S-9), et rien n'est écrit.
func TestRecordResults_AReportMatchingNoBackupIsLogged(t *testing.T) {
	store := &orderStore{backups: map[string]Backup{"backup-1": {ID: "backup-1", SourceMachineID: "source"}}, history: map[string][]Outcome{}}
	var journal bytes.Buffer
	service := New(store, nil, slog.New(slog.NewTextHandler(&journal, nil)))
	results := []agentwire.ActionResult{{RunID: "ghost", State: agentwire.ActionSucceeded, Restic: &agentwire.ResticRunReport{}}}
	if err := service.RecordResults(context.Background(), "source", results); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(journal.String(), "matches no backup") || !strings.Contains(journal.String(), "ghost") {
		t.Fatalf("the dropped report left no trace: %q", journal.String())
	}
	if countRuns(store, "backup-1") != 0 || store.backups["backup-1"].Last.State != "" {
		t.Fatalf("something was written: %+v", store.backups["backup-1"])
	}
}

// Un ordre noté avec son run mais jamais livré ne reste pas « envoyé » : rien ne
// le suivra, il finit non livré.
func TestSendBackup_AnOrderNotedButNotDeliveredEndsUndelivered(t *testing.T) {
	store := &orderStore{
		backups: map[string]Backup{"backup-1": {ID: "backup-1", SourceMachineID: "source"}},
		history: map[string][]Outcome{},
	}
	service := New(store, nil, slog.New(slog.DiscardHandler))
	service.SetSender(lostSender{})

	if _, err := service.sendBackup(context.Background(), store.backups["backup-1"], "", json.RawMessage(`{}`), ErrSourceRightMissing); !errors.Is(err, ErrMachineOffline) {
		t.Fatalf("err = %v, want ErrMachineOffline", err)
	}
	got := store.backups["backup-1"].Last
	if got.State != StateFailed || got.Reason != action.ReasonUndelivered {
		t.Fatalf("the undelivered order is left %+v", got)
	}
}

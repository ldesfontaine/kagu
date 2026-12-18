package backup_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/backup"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// stubCarrier tient lieu du composant restic : il dit si une destination externe
// porte la base, et garde le bouton qu'on lui délègue.
type stubCarrier struct {
	carries bool
	err     error
	ran     int
	run     action.Run
}

func (c *stubCarrier) CarriesDatabase(context.Context) (bool, error) { return c.carries, c.err }
func (c *stubCarrier) RunDatabaseNow(context.Context) (action.Run, error) {
	c.ran++
	return c.run, nil
}

// connectLocalAgent connecte l'agent de la machine Kagu avec backup.receive sur
// son dossier des sauvegardes de la base, comme setup le pose quel que soit le jeu.
func (b *bench) connectLocalAgent() {
	b.t.Helper()
	enrolled := storetest.EnsureLocalMachine(b.t, b.machines)
	session, err := b.machines.Connect(context.Background(), enrolled, "192.0.2.10", currentAgentVersion, "backup.receive="+brand.AgentDatabaseBackupsDir, "", "", "")
	if err != nil {
		b.t.Fatal(err)
	}
	storetest.AnnounceKinds(b.t, b.machines, enrolled.Agent.ID)
	b.t.Cleanup(func() { b.machines.Disconnect(session) })
}

// R-SAUV-2 : l'archive de la nuit d'une base que porte une destination externe
// va à l'agent de la machine Kagu, dans son dossier fixe, et non à la
// destination du plan ; le type d'archive reste « database » (le plafond de 2 Gio
// suit le type signé, TU-17), l'élagage suit, l'historique du plan la garde.
func TestR_SAUV_2_TheDatabaseArchiveGoesToTheFixedFolderOfTheLocalAgent(t *testing.T) {
	b := newBench(t, rights)
	b.ready()
	b.connectLocalAgent()

	run, err := b.backups.SendDatabaseArchive(operator())
	if err != nil || run.Kind != agentwire.KindBackupReceive {
		t.Fatalf("archive : %+v %v", run, err)
	}
	if len(b.commands.orders) != 2 || b.commands.kinds[0] != agentwire.KindBackupReceive || b.commands.kinds[1] != agentwire.KindBackupPrune {
		t.Fatalf("ordres : %v", b.commands.kinds)
	}
	var receive agentwire.BackupReceiveParams
	if err := json.Unmarshal(b.commands.orders[0].Params, &receive); err != nil {
		t.Fatal(err)
	}
	if receive.Path != brand.AgentDatabaseBackupsDir || receive.Archive != agentwire.ArchiveDatabase {
		t.Errorf("backup.receive : dossier %q, type %q", receive.Path, receive.Archive)
	}
	var prune agentwire.BackupPruneParams
	if err := json.Unmarshal(b.commands.orders[1].Params, &prune); err != nil || prune.Path != brand.AgentDatabaseBackupsDir || prune.Keep != 3 {
		t.Errorf("backup.prune : %+v %v", prune, err)
	}
	if len(b.commands.orders) > 0 && b.commands.orders[0].MachineID == machineID {
		t.Error("l'archive est partie à la destination du plan")
	}
}

// Négatif : sans clé des sauvegardes ou sans le droit backup.receive
// de l'agent local, l'archive est refusée avant tout ordre ; rien n'est envoyé
// ailleurs, et le refus se lit dans l'historique du plan.
func TestR_SAUV_2_TheDatabaseArchiveIsRefusedBeforeAnyOrder(t *testing.T) {
	t.Run("agent local sans le droit", func(t *testing.T) {
		b := newBench(t, rights)
		b.ready()
		enrolled := storetest.EnsureLocalMachine(t, b.machines)
		session, err := b.machines.Connect(context.Background(), enrolled, "192.0.2.10", currentAgentVersion, "backup.receive=/srv/autre", "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		storetest.AnnounceKinds(t, b.machines, enrolled.Agent.ID)
		t.Cleanup(func() { b.machines.Disconnect(session) })
		if _, err := b.backups.SendDatabaseArchive(operator()); !errors.Is(err, backup.ErrRightMissing) {
			t.Fatalf("sans le droit : %v", err)
		}
		if len(b.commands.orders) != 0 {
			t.Errorf("des ordres sont partis : %v", b.commands.kinds)
		}
		runs, err := b.db.ListBackupRuns(context.Background(), backup.RunQuery{Limit: 5})
		if err != nil || len(runs) != 1 || runs[0].Result != backup.ResultRefused || runs[0].DestinationID != brand.AgentDatabaseBackupsName {
			t.Errorf("historique : %+v %v", runs, err)
		}
	})
}

// R-SAUV-2 (FIX-1.0-BASE-NUIT) : sur une installation neuve, une destination
// externe seule porte la base, sans plan « database » préexistant : l'archive
// part quand même, avec le nombre gardé par défaut, et « Sauvegarder maintenant »
// ne tombe plus sur backup.plan_missing.
func TestR_SAUV_2_TheDatabaseArchiveNeedsNoStoredPlan(t *testing.T) {
	b := newBench(t, rights)
	if _, err := b.backups.CreateKeyring(operator(), testPassphrase, false); err != nil {
		t.Fatal(err)
	}
	b.connectLocalAgent()

	run, err := b.backups.SendDatabaseArchive(operator())
	if err != nil || run.Kind != agentwire.KindBackupReceive {
		t.Fatalf("archive sans plan : %+v %v", run, err)
	}
	if len(b.commands.orders) != 2 || b.commands.kinds[1] != agentwire.KindBackupPrune {
		t.Fatalf("ordres : %v", b.commands.kinds)
	}
	var prune agentwire.BackupPruneParams
	if err := json.Unmarshal(b.commands.orders[1].Params, &prune); err != nil || prune.Keep != backup.DefaultKeep {
		t.Errorf("backup.prune : %+v %v", prune, err)
	}
}

// R-E3-2, piège de T09-02 : une base que porte une destination externe n'est pas
// lancée par la nuit du plan : la nuit est menée une fois, par le porteur
// (archive puis dossier). Une lecture du porteur qui échoue laisse le plan à
// lui-même : l'archive part quand même.
func TestR_E3_2_ACarriedDatabasePlanIsLeftToItsCarrier(t *testing.T) {
	b := newBench(t, rights)
	b.ready()
	carrier := &stubCarrier{carries: true}
	b.backups.SetDatabaseCarrier(carrier)
	b.now = time.Date(2026, 10, 22, 3, 5, 0, 0, time.UTC)
	b.backups.RunIfDue(context.Background())
	if len(b.commands.orders) != 0 {
		t.Fatalf("la nuit du plan a lancé une base portée : %v", b.commands.kinds)
	}

	carrier.carries, carrier.err = false, errors.New("lecture impossible")
	b.backups.RunIfDue(context.Background())
	if len(b.commands.orders) != 2 {
		t.Fatalf("une lecture du porteur qui échoue doit laisser le plan partir : %v", b.commands.kinds)
	}
}

// R-SAUV-2 : « Lancer maintenant » reste backup.plan.run, et lance la même
// chaîne que la nuit : tant que la base est portée, le plan la délègue au
// porteur, sans rien envoyer lui-même.
func TestR_SAUV_2_RunNowHandsACarriedDatabaseToItsCarrier(t *testing.T) {
	b := newBench(t, rights)
	b.ready()
	carrier := &stubCarrier{carries: true, run: action.Run{ID: "run-archive"}}
	b.backups.SetDatabaseCarrier(carrier)
	run, err := b.backups.RunNow(operator(), backup.SubjectDatabase)
	if err != nil || run.ID != "run-archive" || carrier.ran != 1 || len(b.commands.orders) != 0 {
		t.Fatalf("lancer maintenant : %+v %v, %d délégation(s), %v", run, err, carrier.ran, b.commands.kinds)
	}
	// Un autre plan que la base n'est jamais délégué.
	carrier.carries = false
	if _, err := b.backups.RunNow(operator(), backup.SubjectDatabase); err != nil || carrier.ran != 1 || len(b.commands.orders) != 2 {
		t.Fatalf("base non portée : %v, %d délégation(s), %v", err, carrier.ran, b.commands.kinds)
	}
}

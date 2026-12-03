package store

import (
	"context"
	"errors"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
)

// Où se range le verdict de « Tester » (R-E3-14, R-E3-15) et ce qui garde les
// identifiants par machine. Les identifiants sont sur external_sources,
// scellés colonne par colonne (T09-06) ; T09-07 ajoute les trois verdicts.

// verdictColumns : les trois colonnes de la rubrique 5 de la fiche E3.
var verdictColumns = []string{"scoped", "locked", "single_machine"}

// R-E3-14, R-E3-15 : les trois verdicts vivent sur la destination, en entiers
// (0 ou 1), NULL tant que rien n'est éprouvé (ARB-67).
func TestR_E3_15_VerdictColumnsLiveOnTheDestination(t *testing.T) {
	db := openTestDB(t)
	columns := columnsOf(t, db, "external_destinations")
	for _, name := range verdictColumns {
		kind, found := columns[name]
		if !found {
			t.Errorf("external_destinations n'a pas la colonne %s", name)
			continue
		}
		if kind != "INTEGER" {
			t.Errorf("external_destinations.%s est %s, il faut INTEGER (0 ou 1)", name, kind)
		}
	}
}

// R-E3-14 : une paire par machine, jamais une paire commune. Garde verte
// aujourd'hui, qui doit le rester : aucune clé d'accès ni clé secrète ne
// remonte sur la destination, et chacune de external_sources reste une ligne
// de secretColumns liée à la ligne de sa source.
func TestR_E3_14_CredentialsStayOnTheSourceRowsNeverOnTheDestination(t *testing.T) {
	db := openTestDB(t)
	destination := columnsOf(t, db, "external_destinations")
	for _, name := range []string{"access_key", "secret_key", "repo_password", "credentials"} {
		if _, found := destination[name]; found {
			t.Errorf("external_destinations.%s : une paire commune à toutes les machines (R-E3-14)", name)
		}
	}
	source := columnsOf(t, db, "external_sources")
	for _, name := range []string{"access_key", "secret_key"} {
		if _, found := source[name]; !found {
			t.Errorf("external_sources.%s manque", name)
		}
		sealed := false
		for _, column := range secretColumns {
			if column.table == "external_sources" && column.column == name && column.keyColumn == externalSourceKey {
				sealed = true
			}
		}
		if !sealed {
			t.Errorf("external_sources.%s n'est pas scellée pour sa ligne dans secretColumns", name)
		}
	}
}

// R-E3-14 : un identifiant recopié de la source A sur la source B ne s'ouvre
// pas (le scellé est lié à la ligne). Le verdict `scoped` ne vaut que si
// chaque machine a ses propres clés : une copie entre sources casserait la
// preuve. Garde verte ; elle complète TestR_E3_5_ExternalSecretsAreBoundToTheirRow.
func TestR_E3_14_AKeyCopiedBetweenSourcesDoesNotOpen(t *testing.T) {
	db, destination := externalFixture(t)
	ctx := context.Background()
	var sealedByM1 string
	if err := db.sql.QueryRowContext(ctx, `SELECT access_key FROM external_sources WHERE destination_id = ? AND machine_id = 'm1'`, destination.ID).Scan(&sealedByM1); err != nil {
		t.Fatal(err)
	}
	exec(t, db, `UPDATE external_sources SET access_key = ? WHERE destination_id = ? AND machine_id = 'm2'`, sealedByM1, destination.ID)
	if _, err := db.GetExternalSource(ctx, destination.ID, "m2"); err == nil {
		t.Error("la clé d'accès de m1, recopiée sur m2, s'ouvre : le scellé ne lie pas la ligne")
	}
}

// R-E3-15, R-SAUV-9 : le verdict d'une destination s'écrit et se relit, et
// une destination supprimée l'emporte avec elle. L'adaptateur est le seul
// endroit qui nomme la méthode du store.
func TestR_E3_15_AVerdictIsWrittenAndReadBack(t *testing.T) {
	db, destination := externalFixture(t)
	ctx := context.Background()
	if got := readVerdict(t, db, destination.ID); got.Locked != nil || got.Scoped != nil || got.SingleMachine != nil {
		t.Errorf("une destination jamais testée a un verdict : %+v", got)
	}
	verdict := restic.Verdict{Scoped: new(true), Locked: new(false), SingleMachine: new(false), UnlockedReason: "versions_off"}
	if err := db.NoteExternalVerdict(ctx, destination.ID, verdict); err != nil {
		t.Fatal(err)
	}
	got := readVerdict(t, db, destination.ID)
	if got.Scoped == nil || !*got.Scoped || got.Locked == nil || *got.Locked || got.SingleMachine == nil || *got.SingleMachine {
		t.Errorf("verdict relu %+v, écrit %+v", got, verdict)
	}
	if got.UnlockedReason != "versions_off" {
		t.Errorf("la raison du verrou n'est pas relue : %q", got.UnlockedReason)
	}
	// Un second test remplace le premier, il ne s'y ajoute pas.
	if err := db.NoteExternalVerdict(ctx, destination.ID, restic.Verdict{Scoped: new(false), Locked: new(true), SingleMachine: new(true)}); err != nil {
		t.Fatal(err)
	}
	got = readVerdict(t, db, destination.ID)
	if got.Locked == nil || !*got.Locked || got.SingleMachine == nil || !*got.SingleMachine || got.UnlockedReason != "" {
		t.Errorf("le second verdict ne remplace pas le premier : %+v", got)
	}
	// Un test qui recommence efface le verdict : « non vérifié », jamais l'ancien.
	if err := db.ResetExternalTest(ctx, destination.ID); err != nil {
		t.Fatal(err)
	}
	if got := readVerdict(t, db, destination.ID); got.Locked != nil || got.Scoped != nil || got.SingleMachine != nil {
		t.Errorf("le verdict survit au nouveau test : %+v", got)
	}
}

func readVerdict(t *testing.T, db *DB, id string) restic.Verdict {
	t.Helper()
	destination, err := db.GetExternalDestination(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return destination.Verdict
}

// addSource ajoute la machine `machineID`, avec ses propres identifiants.
func addSource(t *testing.T, db *DB, destinationID, machineID string) error {
	t.Helper()
	return db.AddExternalSource(context.Background(), restic.ExternalSource{
		DestinationID: destinationID, MachineID: machineID, RepoPath: "kagu/" + machineID,
		Secrets: restic.ExternalSecrets{AccessKey: "AKIAADDED0T0907" + machineID, SecretKey: "secret-added-0t0907", RepoPassword: "password-added-0t0907"},
	})
}

// R-SAUV-9, R-E3-14 : sur une destination `single_machine = 1`, le store
// refuse une seconde ligne dans external_sources (le refus du domaine est
// ErrDestinationSingleMachine, voir le PREP). La première ligne reste ; la
// seconde ne s'écrit pas, même en passant par la méthode d'ajout.
func TestR_SAUV_9_ASecondSourceIsRefusedOnASingleMachineDestination(t *testing.T) {
	db, destination := externalFixture(t)
	// externalFixture pose déjà m1 et m2 : on repart d'une destination à une
	// source, que le test marque ensuite single_machine.
	exec(t, db, `DELETE FROM external_sources WHERE destination_id = ? AND machine_id = 'm2'`, destination.ID)
	exec(t, db, `UPDATE external_destinations SET single_machine = 1 WHERE id = ?`, destination.ID)
	err := addSource(t, db, destination.ID, "m2")
	if !errors.Is(err, restic.ErrDestinationSingleMachine) {
		t.Fatalf("une seconde source sur une destination qui ne sait pas borner : %v, il faut ErrDestinationSingleMachine", err)
	}
	var count int
	if err := db.sql.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM external_sources WHERE destination_id = ?`, destination.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("%d source(s) après le refus, il en faut 1", count)
	}
}

// R-SAUV-9 (contre-épreuve) : sur une destination bornée (`single_machine =
// 0`), une seconde source s'ajoute, avec ses propres identifiants scellés.
func TestR_SAUV_9_ASecondSourceIsAcceptedOnAScopedDestination(t *testing.T) {
	db, destination := externalFixture(t)
	exec(t, db, `DELETE FROM external_sources WHERE destination_id = ? AND machine_id = 'm2'`, destination.ID)
	exec(t, db, `UPDATE external_destinations SET single_machine = 0, scoped = 1 WHERE id = ?`, destination.ID)
	if err := addSource(t, db, destination.ID, "m2"); err != nil {
		t.Fatalf("une seconde source est refusée sur une destination bornée : %v", err)
	}
	opened, err := db.GetExternalSource(context.Background(), destination.ID, "m2")
	if err != nil || opened.Secrets.AccessKey == "" || opened.Secrets.AccessKey == witnessAccessKey {
		t.Errorf("la source ajoutée n'a pas ses propres identifiants : %v %+v", err, opened.Secrets)
	}
	// Une machine déjà source ne s'ajoute pas une seconde fois.
	if err := addSource(t, db, destination.ID, "m2"); !errors.Is(err, restic.ErrDestinationSourceTwice) {
		t.Errorf("la même machine deux fois : %v, il faut ErrDestinationSourceTwice", err)
	}
}

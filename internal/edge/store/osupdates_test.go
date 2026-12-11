package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/osupdate"
)

// Le relevé remplace le précédent en entier, une machine sans relevé se lit
// vide et sans date, et la ligne part avec la machine.
func TestOSUpdates_ReplaceReadAndGoWithTheMachine(t *testing.T) {
	ctx := context.Background()
	db := deletionBench(t)

	before, err := db.MachineOSUpdates(ctx, "m1")
	if err != nil || !before.ReportedAt.IsZero() || before.PackageManager != "" || before.Packages == nil || len(before.Packages) != 0 {
		t.Fatalf("avant tout relevé : %+v, %v", before, err)
	}
	if _, err := db.MachineOSUpdates(ctx, "absente"); !errors.Is(err, machine.ErrNotFound) {
		t.Fatalf("machine inconnue : %v", err)
	}

	first := osupdate.Report{
		PackageManager: osupdate.PackageManagerApt, Pending: 2, Security: 1,
		KernelRunning: "6.1.0-25-amd64", KernelInstalled: "6.1.0-26-amd64", ListsRefreshedAt: 90,
		Packages: []osupdate.Package{{Name: "openssl", From: "3.0.14-1", To: "3.0.15-1", Security: true}, {Name: "libc6", To: "2.36-9"}},
	}
	if err := db.ReplaceOSUpdates(ctx, "m1", first, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	second := osupdate.Report{PackageManager: osupdate.PackageManagerApt, Pending: 1, ListsRefreshedAt: 190, Packages: []osupdate.Package{{Name: "libc6", To: "2.36-9"}}}
	if err := db.ReplaceOSUpdates(ctx, "m1", second, time.Unix(200, 0)); err != nil {
		t.Fatal(err)
	}

	got, err := db.MachineOSUpdates(ctx, "m1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Packages, second.Packages) || got.Pending != 1 || got.Security != 0 || got.KernelRunning != "" ||
		got.ListsRefreshedAt != 190 || got.ReportedAt.Unix() != 200 || got.RebootExpected() || got.Failed {
		t.Fatalf("le second relevé remplace le premier : %+v", got)
	}

	all, err := db.OSUpdatesOfMachines(ctx)
	if err != nil || len(all) == 0 {
		t.Fatalf("toutes les machines : %+v, %v", all, err)
	}
	if err := db.DeleteMachine(ctx, "m1"); err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM machine_os_updates`); got != 0 {
		t.Errorf("%d ligne(s) survivent à la machine", got)
	}
}

// Un redémarrage attendu se juge sur le noyau, et un échec d'apt se relit
// comme un échec : jamais comme zéro mise à jour.
func TestOSUpdates_RebootAndFailureSurviveTheRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := deletionBench(t)

	kernel := osupdate.Report{PackageManager: osupdate.PackageManagerApt, KernelRunning: "6.1.0-25-amd64", KernelInstalled: "6.1.0-26-amd64", Packages: []osupdate.Package{}}
	if err := db.ReplaceOSUpdates(ctx, "m1", kernel, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	got, _ := db.MachineOSUpdates(ctx, "m1")
	if !got.RebootExpected() {
		t.Errorf("le noyau installé est plus récent : %+v", got)
	}

	failed := osupdate.Report{PackageManager: osupdate.PackageManagerApt, Failed: true, Reason: osupdate.ReasonAptFailed, Packages: []osupdate.Package{}}
	if err := db.ReplaceOSUpdates(ctx, "m1", failed, time.Unix(200, 0)); err != nil {
		t.Fatal(err)
	}
	got, _ = db.MachineOSUpdates(ctx, "m1")
	if !got.Failed || got.Reason != osupdate.ReasonAptFailed || got.CountsKnown() {
		t.Errorf("l'échec se relit : %+v", got)
	}
}

// Depuis quand la sécurité attend : gardé d'un relevé au suivant, remis à zéro
// quand elle n'attend plus, jamais décidé par un relevé sans compte.
func TestOSUpdates_SecuritySinceIsKeptUntilItEnds(t *testing.T) {
	ctx := context.Background()
	db := deletionBench(t)
	waiting := osupdate.Report{PackageManager: osupdate.PackageManagerApt, Pending: 1, Security: 1, ListsRefreshedAt: 1, Packages: []osupdate.Package{}}
	done := osupdate.Report{PackageManager: osupdate.PackageManagerApt, ListsRefreshedAt: 1, Packages: []osupdate.Package{}}
	failed := osupdate.Report{PackageManager: osupdate.PackageManagerApt, Failed: true, Reason: osupdate.ReasonTimeout, Packages: []osupdate.Package{}}

	since := func(report osupdate.Report, at int64) int64 {
		t.Helper()
		if err := db.ReplaceOSUpdates(ctx, "m1", report, time.Unix(at, 0)); err != nil {
			t.Fatal(err)
		}
		got, _ := db.MachineOSUpdates(ctx, "m1")
		if got.SecuritySince.IsZero() {
			return 0
		}
		return got.SecuritySince.Unix()
	}
	for step, want := range []struct {
		report osupdate.Report
		at     int64
		since  int64
	}{
		{waiting, 100, 100}, {waiting, 200, 100}, {failed, 300, 100}, {waiting, 400, 100}, {done, 500, 0}, {waiting, 600, 600},
	} {
		if got := since(want.report, want.at); got != want.since {
			t.Errorf("relevé %d : depuis %d, %d attendu", step, got, want.since)
		}
	}
}

package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/kit/deletion"
	"github.com/ldesfontaine/kagu/internal/view/status"
)

var linksNow = time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)

// declaredOnLocal pose la machine Kagu et un service déclaré à une
// unité, que les tests de ce fichier relient à des sondes et des composants.
func declaredOnLocal(t *testing.T, db *DB) directory.Service {
	t.Helper()
	ctx := context.Background()
	exec(t, db, `INSERT INTO machines (id, name, hostname, created_at) VALUES (?, 'kagu', 'host', ?)`, machine.LocalID, linksNow.Unix())
	declared := directory.Service{
		ID: "svc_0123456789abcdef", MachineID: machine.LocalID, Name: "whoami", Nature: directory.NatureApplication,
		Origin: directory.OriginContainer, DeclaredBy: directory.ByOperator, CreatedAt: linksNow, UpdatedAt: linksNow,
		Units: []directory.Unit{{
			ID: "unit_0123456789abcdef", ServiceID: "svc_0123456789abcdef", Name: "whoami", Kind: directory.UnitContainer,
			Image: "traefik/whoami", ContainerName: "whoami", UpdatePolicy: container.PolicyWatch,
		}},
	}
	if err := db.InsertDeclaredService(ctx, declared); err != nil {
		t.Fatal(err)
	}
	return declared
}

// Un service que des sondes ou des composants visent ne se supprime pas : le
// refus porte la liste des deux, la base n'a pas bougé. Détaché, il part.
func TestDeleteDeclaredService_LinkedIsRefusedWithItsLinks(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	declared := declaredOnLocal(t, db)
	err := db.InsertProbe(ctx, probe.Probe{
		ID: "p1", Name: "site", Kind: probe.KindHTTP, Target: "https://a.fr/", MachineID: machine.LocalID, ServiceID: declared.ID,
		Status: probe.StatusNew, Interval: time.Minute, Timeout: 10 * time.Second,
		FailureThreshold: 3, RecoveryThreshold: 2, Method: "GET", ExpectedStatus: "2xx", CreatedAt: linksNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	component := status.Component{
		ID: "cmp1", ProjectID: insertTestPage(t, db, "statut"), Name: "Whoami", CreatedAt: linksNow,
		Members: []status.Member{{Kind: status.KindService, ID: declared.ID}},
	}
	if err := db.InsertComponent(ctx, component); err != nil {
		t.Fatal(err)
	}

	err = db.DeleteDeclaredService(ctx, declared.ID)

	var refused *deletion.RefusedError
	if !errors.As(err, &refused) || !errors.Is(err, directory.ErrServiceLinked) {
		t.Fatalf("attendu un refus avec le plan, obtenu %v", err)
	}
	wantBlockers := []deletion.Blocker{
		{Kind: deletion.KindProbes, Objects: []deletion.Object{{ID: "p1", Name: "site"}}},
		{Kind: deletion.KindComponents, Objects: []deletion.Object{{ID: "cmp1", Name: "Whoami"}}},
	}
	if !reflect.DeepEqual(refused.Plan.Blockers, wantBlockers) {
		t.Fatalf("bloqueurs = %+v", refused.Plan.Blockers)
	}
	if _, err := db.GetDeclaredService(ctx, declared.ID); err != nil {
		t.Fatalf("le service a disparu malgré le refus: %v", err)
	}
	if err := db.DeleteDeclaredService(ctx, "svc_inconnu"); !errors.Is(err, directory.ErrNotFound) {
		t.Fatalf("service inconnu: %v", err)
	}

	// La clé étrangère en restrict est le filet : un DELETE direct échoue aussi.
	if _, err := db.sql.ExecContext(ctx, `DELETE FROM declared_services WHERE id = ?`, declared.ID); err == nil {
		t.Fatal("la clé étrangère doit retenir un service visé")
	}

	if _, err := db.sql.ExecContext(ctx, `DELETE FROM probes WHERE id = 'p1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.ExecContext(ctx, `DELETE FROM status_components WHERE id = 'cmp1'`); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteDeclaredService(ctx, declared.ID); err != nil {
		t.Fatalf("détaché, le service doit partir: %v", err)
	}
}

// La fiche d'un conteneur lit la politique de son unité, et le service qui la
// porte ; sans unité elle se suit. Recréé sous un autre identifiant, un
// conteneur rattaché à la même unité lit la même politique.
func TestListServices_ReadsThePolicyOfItsUnit(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	declared := declaredOnLocal(t, db)
	unitID := declared.Units[0].ID
	item := func(id, name string) container.Container {
		return container.Container{
			ID: id, MachineID: machine.LocalID, Kind: container.KindContainer, Name: name, ContainerID: id,
			State: container.StateRunning, CreatedAt: linksNow, FirstSeenAt: linksNow, LastSeenAt: linksNow,
		}
	}
	err := db.ApplyChanges(ctx, container.Changes{
		MachineID: machine.LocalID, Now: linksNow,
		Containers: []container.Container{item("local:old", "whoami"), item("local:other", "other")},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = db.SetContainerUnits(ctx, []container.UnitAssignment{{ContainerID: "local:old", UnitID: unitID, Level: container.MatchName}})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetUnitUpdatePolicy(ctx, unitID, container.PolicyIgnore); err != nil {
		t.Fatal(err)
	}

	old, err := db.GetContainer(ctx, "local:old")
	if err != nil || old.UpdatePolicy != container.PolicyIgnore || old.DeclaredServiceID != declared.ID {
		t.Fatalf("fiche rattachée = %+v, %v", old, err)
	}
	other, err := db.GetContainer(ctx, "local:other")
	if err != nil || other.UpdatePolicy != container.PolicyWatch || other.DeclaredServiceID != "" {
		t.Fatalf("fiche non déclarée = %+v, %v", other, err)
	}

	// Le conteneur est recréé : une autre fiche, la même unité, la même politique.
	err = db.ApplyChanges(ctx, container.Changes{MachineID: machine.LocalID, Now: linksNow, Containers: []container.Container{item("local:new", "whoami")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetContainerUnits(ctx, []container.UnitAssignment{{ContainerID: "local:new", UnitID: unitID, Level: container.MatchName}}); err != nil {
		t.Fatal(err)
	}
	listed, err := db.ListContainers(ctx, machine.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	policies := map[string]container.UpdatePolicy{}
	for _, found := range listed {
		policies[found.ID] = found.UpdatePolicy
	}
	if policies["local:new"] != container.PolicyIgnore || policies["local:old"] != container.PolicyIgnore || policies["local:other"] != container.PolicyWatch {
		t.Fatalf("politiques = %v", policies)
	}

	// Une politique ne s'écrit que sur l'unité : l'écriture de la fiche n'y touche pas.
	if err := db.ApplyChanges(ctx, container.Changes{MachineID: machine.LocalID, Now: linksNow, Containers: []container.Container{item("local:new", "whoami")}}); err != nil {
		t.Fatal(err)
	}
	if got := text(t, db, `SELECT update_policy FROM service_units WHERE id = ?`, unitID); got != "ignore" {
		t.Fatalf("politique de l'unité = %q", got)
	}
}

func TestSetUnitUpdatePolicy_UnknownUnit(t *testing.T) {
	db := openTestDB(t)
	declared := declaredOnLocal(t, db)

	if err := db.SetUnitUpdatePolicy(context.Background(), "unit_inconnue", container.PolicyHold); !errors.Is(err, directory.ErrUnitNotFound) {
		t.Fatalf("attendu %v, obtenu %v", directory.ErrUnitNotFound, err)
	}
	if _, err := db.GetUnit(context.Background(), "unit_inconnue"); !errors.Is(err, directory.ErrUnitNotFound) {
		t.Fatalf("GetUnit: %v", err)
	}
	if err := db.SetUnitUpdatePolicy(context.Background(), declared.Units[0].ID, container.PolicyHold); err != nil {
		t.Fatal(err)
	}
	if unit, err := db.GetUnit(context.Background(), declared.Units[0].ID); err != nil || unit.UpdatePolicy != container.PolicyHold {
		t.Fatalf("unité = %+v, %v", unit, err)
	}
}

// Un service géré ou libre a son dossier sur la machine : la déclaration ne
// part pas sans lui. Le refus porte le plan (le dossier) et rien ne bouge ;
// un service observé, sans dossier, part comme avant.
func TestR_D1_8_DeleteDeclaredServiceIsRefusedWhileItHasAFolder(t *testing.T) {
	for _, mode := range []directory.Mode{directory.ModeManaged, directory.ModeFree} {
		t.Run(string(mode), func(t *testing.T) {
			db := openTestDB(t)
			ctx := context.Background()
			declared := declaredOnLocal(t, db)
			exec(t, db, `INSERT INTO projects (id, name, created_at, updated_at) VALUES ('prj_a', 'a', 1, 1)`)
			exec(t, db, `INSERT INTO environments (id, project_id, name, main, created_at, updated_at) VALUES ('env_a', 'prj_a', 'production', 1, 1, 1)`)
			exec(t, db, `UPDATE declared_services SET mode = ?, folder = 'whoami', environment_id = 'env_a' WHERE id = ?`, string(mode), declared.ID)

			err := db.DeleteDeclaredService(ctx, declared.ID)

			var refused *deletion.RefusedError
			if !errors.As(err, &refused) || !errors.Is(err, directory.ErrServiceHasFolder) {
				t.Fatalf("attendu le refus du dossier avec son plan, obtenu %v", err)
			}
			wantBlockers := []deletion.Blocker{{Kind: deletion.KindFolders, Objects: []deletion.Object{{ID: declared.ID, Name: "whoami"}}}}
			if !reflect.DeepEqual(refused.Plan.Blockers, wantBlockers) {
				t.Fatalf("bloqueurs = %+v", refused.Plan.Blockers)
			}
			kept, err := db.GetDeclaredService(ctx, declared.ID)
			if err != nil || kept.Folder != "whoami" || len(kept.Units) != 1 {
				t.Fatalf("la déclaration doit rester entière: %+v, %v", kept, err)
			}
		})
	}
}

// Sans dossier, la suppression est inchangée.
func TestR_D1_8_DeleteDeclaredServiceWithoutFolderIsUnchanged(t *testing.T) {
	db := openTestDB(t)
	declared := declaredOnLocal(t, db)
	if err := db.DeleteDeclaredService(context.Background(), declared.ID); err != nil {
		t.Fatalf("un service observé doit partir: %v", err)
	}
}

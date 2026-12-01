package store

import (
	"context"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/view/status"
)

// Les membres de chaque composant reviennent à leur composant, dans l'ordre
// écrit, et un composant sans membre a une liste vide, jamais nulle : la
// liste se lit en bloc, pas un composant à la fois.
func TestListComponents_AttachesTheMembersOfEachComponent(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	declared := declaredOnLocal(t, db)
	pageID := insertTestPage(t, db, "statut")
	components := []status.Component{
		{ID: "c-site", ProjectID: pageID, Name: "Site", Position: 2, CreatedAt: incidentNow, Members: []status.Member{
			{Kind: status.KindService, ID: declared.ID}, {Kind: status.KindMachine, ID: machine.LocalID},
		}},
		{ID: "c-empty", ProjectID: pageID, Name: "Vide", Position: 1, CreatedAt: incidentNow},
		{ID: "c-host", ProjectID: pageID, Name: "Hôte", Position: 3, CreatedAt: incidentNow, Members: []status.Member{{Kind: status.KindMachine, ID: machine.LocalID}}},
	}
	for _, component := range components {
		if err := db.InsertComponent(ctx, component); err != nil {
			t.Fatal(err)
		}
	}

	listed, err := db.ListComponents(ctx, pageID)
	if err != nil {
		t.Fatal(err)
	}

	if len(listed) != 3 || listed[0].ID != "c-empty" || listed[1].ID != "c-site" || listed[2].ID != "c-host" {
		t.Fatalf("ordre = %+v", listed)
	}
	if listed[0].Members == nil || len(listed[0].Members) != 0 {
		t.Fatalf("sans membre, la liste doit être vide et non nulle : %#v", listed[0].Members)
	}
	site := listed[1].Members
	if len(site) != 2 || site[0] != (status.Member{Kind: status.KindService, ID: declared.ID}) || site[1] != (status.Member{Kind: status.KindMachine, ID: machine.LocalID}) {
		t.Fatalf("membres du site = %+v", site)
	}
	if len(listed[2].Members) != 1 || listed[2].Members[0].Kind != status.KindMachine {
		t.Fatalf("membres de l'hôte = %+v", listed[2].Members)
	}
	one, err := db.GetComponent(ctx, "c-site")
	if err != nil || len(one.Members) != 2 {
		t.Fatalf("GetComponent = %+v, %v", one, err)
	}
}

// Les cibles et le fil de chaque incident reviennent à leur incident, le
// filtre de la liste s'applique aux parties comme aux incidents, et un
// incident sans cible a des listes vides, jamais nulles.
func TestListIncidents_AttachesThePartsOfEachIncident(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	open := seedIncident(t, db)
	resolvedAt := incidentNow.Add(-2 * time.Hour)
	old := status.Incident{
		ID: "i-old", Title: "Réglée", Impact: status.ImpactDegraded, Status: status.StatusResolved,
		CreatedAt: incidentNow.Add(-3 * time.Hour), UpdatedAt: resolvedAt, ResolvedAt: resolvedAt,
		Targets: []status.Target{{Kind: status.KindMachine, ID: "m2"}, {Kind: status.KindMachine, ID: "m1"}},
		Updates: []status.Update{
			{Status: status.StatusInvestigating, Message: "Début.", CreatedAt: incidentNow.Add(-3 * time.Hour)},
			{Status: status.StatusResolved, Message: "Fin.", CreatedAt: resolvedAt},
		},
	}
	if err := db.InsertIncident(ctx, old); err != nil {
		t.Fatal(err)
	}
	bare := status.Incident{ID: "i-bare", Title: "Sans cible", Impact: status.ImpactDown, Status: status.StatusMonitoring, CreatedAt: incidentNow.Add(time.Minute), UpdatedAt: incidentNow.Add(time.Minute)}
	if err := db.InsertIncident(ctx, bare); err != nil {
		t.Fatal(err)
	}

	all, err := db.ListIncidents(ctx, time.Time{})
	if err != nil {
		t.Fatal(err)
	}

	if len(all) != 3 || all[0].ID != "i-bare" || all[1].ID != open.ID || all[2].ID != "i-old" {
		t.Fatalf("ordre = %+v", all)
	}
	if all[0].Targets == nil || len(all[0].Targets) != 0 || all[0].Updates == nil || len(all[0].Updates) != 0 {
		t.Fatalf("sans partie, les listes doivent être vides et non nulles : %#v", all[0])
	}
	if len(all[1].Targets) != 1 || all[1].Targets[0].ID != "m1" || len(all[1].Updates) != 1 {
		t.Fatalf("parties de l'incident ouvert = %+v", all[1])
	}
	// Les cibles dans l'ordre écrit, le fil du plus récent au plus ancien.
	if got := all[2]; len(got.Targets) != 2 || got.Targets[0].ID != "m2" || got.Targets[1].ID != "m1" ||
		len(got.Updates) != 2 || got.Updates[0].Message != "Fin." || got.Updates[1].Message != "Début." {
		t.Fatalf("parties de l'incident réglé = %+v", got)
	}

	// Résolu avant la fenêtre : l'incident réglé n'y est plus, les autres
	// gardent leurs parties.
	recent, err := db.ListIncidents(ctx, incidentNow.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 2 || len(recent[1].Targets) != 1 || len(recent[1].Updates) != 1 {
		t.Fatalf("fenêtre = %+v", recent)
	}
}

// Le retour aux composants automatiques se fait en entier ou pas du tout : un
// composant qui n'est plus figé (modifié entre la lecture et le retrait)
// annule tout, et la marque se lit sur chaque composant.
func TestDeleteFrozenComponents_AllOrNothing(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	pageID := insertTestPage(t, db, "statut")
	for _, id := range []string{"c-a", "c-b"} {
		if err := db.InsertComponent(ctx, status.Component{ID: id, ProjectID: pageID, Name: id, CreatedAt: incidentNow}); err != nil {
			t.Fatal(err)
		}
	}
	exec(t, db, `UPDATE status_components SET frozen_at = 1 WHERE id = 'c-a'`)
	listed, err := db.ListComponents(ctx, pageID)
	if err != nil || !listed[0].Frozen || listed[1].Frozen {
		t.Fatalf("marques lues : %+v, %v", listed, err)
	}
	if err := db.DeleteFrozenComponents(ctx, []string{"c-a", "c-b"}); err != status.ErrNotFrozen {
		t.Fatalf("un composant saisi : %v, attendu ErrNotFrozen", err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM status_components`); got != 2 {
		t.Fatalf("rien ne doit partir : %d composants", got)
	}
	if err := db.DeleteFrozenComponents(ctx, []string{"c-a"}); err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM status_components`); got != 1 {
		t.Fatalf("le figé doit partir : %d composants", got)
	}
}

package server

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// R-A4-1 : vérifier les images et confirmer une demande sont des gestes du
// registre, chacun sous l'action d'audit qu'il écrit vraiment. Un refus
// n'écrit rien.
func TestR_A4_1_CheckingImagesWritesItsAuditLine(t *testing.T) {
	server := newTestServer(t)
	enrolled, _ := server.enroll(t, "vps-paris-1", remoteID)
	if gesture, found := verb.Default.ByRoute("POST /api/machines/{id}/actions/check-updates"); !found || gesture.Token || gesture.Audit != audit.MachineUpdatesCheck {
		t.Fatalf("check-updates au registre : %+v %v", gesture, found)
	}

	before := server.latestAuditID(t)
	if got := callAPI(server.Server, http.MethodPost, "/api/machines/"+remoteID+"/actions/check-updates", nil); got.Code != http.StatusConflict {
		t.Fatalf("hors ligne : %d %s", got.Code, got.Body.String())
	}
	if events := server.auditSince(t, before); len(events) != 0 {
		t.Fatalf("un refus écrit %+v", events)
	}

	session, err := server.machines.Connect(context.Background(), enrolled, "203.0.113.114", "v0.0.1", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer server.machines.Disconnect(session)
	if got := callAPI(server.Server, http.MethodPost, "/api/machines/"+remoteID+"/actions/check-updates", nil); got.Code >= 300 {
		t.Fatalf("en ligne : %d %s", got.Code, got.Body.String())
	}
	events := server.auditSince(t, before)
	if len(events) != 1 || events[0].Action != audit.MachineUpdatesCheck || events[0].ObjectID != remoteID || events[0].Actor.Kind != audit.ActorOperator {
		t.Fatalf("audit %+v, une seule ligne machine.updates_check attendue", events)
	}
}

func TestR_A4_1_ConfirmingARequestWritesItsAuditLine(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	if gesture, found := verb.Default.ByRoute("POST /api/verb-requests/{id}/actions/confirm"); !found || gesture.Token || gesture.Audit != audit.VerbConfirm {
		t.Fatalf("la confirmation au registre : %+v %v", gesture, found)
	}
	bearer, _ := server.issueWriteToken(t, "agent", "machine.delete")
	reply := server.askDeletion(t, bearer, remoteID)
	before := server.latestAuditID(t)

	if got := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", nil); got.Code >= 300 {
		t.Fatalf("confirm : %d %s", got.Code, got.Body.String())
	}
	events := server.auditSince(t, before)
	confirmed := slices.IndexFunc(events, func(event audit.Event) bool { return event.Action == audit.VerbConfirm })
	deleted := slices.IndexFunc(events, func(event audit.Event) bool { return event.Action == audit.MachineDelete })
	if confirmed < 0 || deleted < confirmed || events[confirmed].ObjectID != reply.RequestID || events[confirmed].Actor.Kind != audit.ActorOperator {
		t.Fatalf("audit %+v : verb.confirm par l'opérateur, puis le geste rejoué", events)
	}
	if events[confirmed].Details["verb"] != "machine.delete" {
		t.Errorf("détails %+v : le verbe confirmé, jamais le corps", events[confirmed].Details)
	}
}

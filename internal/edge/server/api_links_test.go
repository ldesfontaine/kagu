package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/view/status"
)

// Un service que des sondes ou des composants visent ne se supprime pas : 409,
// la clé du catalogue et le plan avec la liste de ce qui le lie, que la fiche
// donne aussi. Détaché, il part.
func TestAPI_DeleteLinkedService_Answers409WithThePlan(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	var created declaredServiceJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/services", nextcloudRequest(remoteID)), &created)
	probeCreated := server.createProbeVia(t, probeRequest{Name: "site", Kind: "http", Target: "https://a.fr/", MachineID: machine.LocalID, ServiceID: created.ID})
	component, err := server.status.CreateComponent(context.Background(), status.ComponentDefinition{ProjectID: storetest.PublishedProject(t, server.db, "statut"),
		Name: "Nuage", Members: []status.MemberRef{{Kind: status.KindService, ID: created.ID}},
	})
	if err != nil {
		t.Fatal(err)
	}

	var detail declaredServiceDetailJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/services/"+created.ID, nil), &detail)
	if len(detail.Links.Probes) != 1 || detail.Links.Probes[0].ID != probeCreated.ID || len(detail.Links.Components) != 1 || detail.Links.Components[0].ID != component.ID {
		t.Fatalf("la fiche doit dire ce qui la lie: %+v", detail.Links)
	}

	got := callAPI(server.Server, http.MethodDelete, "/api/directory/services/"+created.ID, nil)
	if got.Code != http.StatusConflict || errorCode(t, got) != "directory.service_linked" {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	var refusal deletionRefusalJSON
	decodeAPI(t, got, &refusal)
	blockers := refusal.Plan.Blockers
	if !refusal.Plan.Blocked || len(blockers) != 2 || blockers[0].Kind != "probes" || blockers[0].Objects[0].Name != "site" ||
		blockers[1].Kind != "components" || blockers[1].Objects[0].Name != "Nuage" {
		t.Fatalf("le refus doit porter le plan: %+v", refusal)
	}
	if got := callAPI(server.Server, http.MethodGet, "/api/directory/services/"+created.ID, nil); got.Code != http.StatusOK {
		t.Fatalf("le service a disparu malgré le refus: %d", got.Code)
	}

	callAPI(server.Server, http.MethodDelete, "/api/status/components/"+component.ID, nil)
	callAPI(server.Server, http.MethodDelete, "/api/probes/"+probeCreated.ID, nil)
	if got := callAPI(server.Server, http.MethodDelete, "/api/directory/services/"+created.ID, nil); got.Code != http.StatusNoContent {
		t.Fatalf("détaché: %d %s", got.Code, got.Body.String())
	}
	if got := callAPI(server.Server, http.MethodDelete, "/api/directory/services/"+created.ID, nil); got.Code != http.StatusNotFound {
		t.Fatalf("supprimé deux fois: %d", got.Code)
	}
}

// La politique d'une unité : une valeur hors liste, ou autre que watch sur un
// binaire, est refusée avec la clé du catalogue ; un corps illisible est une
// mauvaise requête ; rien n'est écrit.
func TestAPI_UnitUpdatePolicy_RefusesWithTheKey(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	server.seedDirectory(t)
	proxy, err := server.db.ListDeclaredServices(context.Background(), directory.Filter{MachineID: machine.LocalID})
	if err != nil || len(proxy) != 1 {
		t.Fatalf("proxy = %+v, %v", proxy, err)
	}
	binaryUnit := proxy[0].Units[0].ID

	for name, policy := range map[string]string{"hors liste": "pinned", "vide": "", "majuscules": "HOLD"} {
		got := callAPI(server.Server, http.MethodPut, "/api/directory/units/"+binaryUnit+"/update-policy", unitPolicyRequest{Policy: policy})
		if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "directory.update_policy_invalid" {
			t.Errorf("%s: %d %s", name, got.Code, got.Body.String())
		}
	}
	// Un binaire n'a pas d'image à interroger : hold n'a pas de sens.
	got := callAPI(server.Server, http.MethodPut, "/api/directory/units/"+binaryUnit+"/update-policy", unitPolicyRequest{Policy: "hold"})
	if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "directory.update_policy_invalid" {
		t.Fatalf("binaire: %d %s", got.Code, got.Body.String())
	}
	if got := callAPI(server.Server, http.MethodPut, "/api/directory/units/"+binaryUnit+"/update-policy", map[string]any{"policy": "watch", "autre": 1}); got.Code != http.StatusBadRequest {
		t.Fatalf("champ inconnu: %d", got.Code)
	}
	got = callAPI(server.Server, http.MethodPut, "/api/directory/units/unit_inconnue/update-policy", unitPolicyRequest{Policy: "hold"})
	if got.Code != http.StatusNotFound || errorCode(t, got) != "directory.unit_not_found" {
		t.Fatalf("unité inconnue: %d %s", got.Code, got.Body.String())
	}
	if got := callAPI(server.Server, http.MethodPut, "/api/directory/units/"+binaryUnit+"/update-policy", unitPolicyRequest{Policy: "watch"}); got.Code != http.StatusNoContent {
		t.Fatalf("watch sur un binaire: %d %s", got.Code, got.Body.String())
	}
}

// Un service déployé a son dossier sur la machine : DELETE est refusé, avec
// la clé qui renvoie vers Retirer et Purger et le plan ; la déclaration reste.
// Retiré puis purgé, il part. Un service jamais déployé part comme avant.
func TestR_D1_8_DeleteAServiceWithAFolderIsRefusedAndPointsToRemoveAndPurge(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	var project projectJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/projects", projectRequest{Name: "client-a"}), &project)
	request := nextcloudRequest(remoteID)
	request.EnvironmentID = project.Environments[0].ID
	var service declaredServiceJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/services", request), &service)
	server.succeededDeploy(t, service.ID)

	for _, query := range []string{"", "?ignore=true"} {
		got := callAPI(server.Server, http.MethodDelete, "/api/directory/services/"+service.ID+query, nil)
		if got.Code != http.StatusConflict || errorCode(t, got) != "directory.service_has_folder" {
			t.Fatalf("DELETE%s: %d %s", query, got.Code, got.Body.String())
		}
		var refusal deletionRefusalJSON
		decodeAPI(t, got, &refusal)
		if !refusal.Plan.Blocked || len(refusal.Plan.Blockers) != 1 || refusal.Plan.Blockers[0].Kind != "folders" {
			t.Fatalf("le refus doit porter le dossier: %+v", refusal)
		}
		if read := callAPI(server.Server, http.MethodGet, "/api/directory/services/"+service.ID, nil); read.Code != http.StatusOK {
			t.Fatalf("la déclaration a disparu malgré le refus: %d", read.Code)
		}
	}
	requireKeyInEveryCatalog(t, server, "directory.service_has_folder")

	// Les corps de ce catalogue nomment Retirer et Purger.
	if message := server.catalogs.For("fr").Get("directory.service_has_folder"); !strings.Contains(message, "retirez") || !strings.Contains(message, "purgez") {
		t.Fatalf("le texte doit renvoyer vers Retirer et Purger: %q", message)
	}

	unfolded := nextcloudRequest(remoteID)
	unfolded.Name, unfolded.ComposeProject = "libre", "libre"
	var draft declaredServiceJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/services", unfolded), &draft)
	if got := callAPI(server.Server, http.MethodDelete, "/api/directory/services/"+draft.ID, nil); got.Code != http.StatusNoContent {
		t.Fatalf("sans dossier: %d %s", got.Code, got.Body.String())
	}
}

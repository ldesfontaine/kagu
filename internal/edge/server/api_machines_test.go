package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/anchor"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// joinServer est un serveur qui a un domaine : la ligne d'ajout existe.
func joinServer(t *testing.T) *testServer {
	t.Helper()
	server := newTestServer(t)
	server.publicURL = "https://kagu.exemple.fr"
	return server
}

func TestAPI_RemoveMachine_ForgetsItTheKaguOneToo(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	if got := callAPI(server.Server, http.MethodDelete, "/api/machines/"+remoteID, nil); got.Code != http.StatusNoContent {
		t.Fatalf("remove: %d %s", got.Code, got.Body.String())
	}
	if got := callAPI(server.Server, http.MethodGet, "/api/machines/"+remoteID, nil); got.Code != http.StatusNotFound {
		t.Fatalf("after remove: %d", got.Code)
	}
	if got := callAPI(server.Server, http.MethodDelete, "/api/machines/"+remoteID, nil); got.Code != http.StatusNotFound {
		t.Fatalf("remove again: %d", got.Code)
	}
	if got := callAPI(server.Server, http.MethodDelete, "/api/machines/local", nil); got.Code != http.StatusNoContent {
		t.Fatalf("remove local: %d %s", got.Code, got.Body.String())
	}
}

// L'API rend le verdict de chaque droit connu (F-6) : un agent qui n'a pas
// parlé est inconnu quoi que son jeton demande, un droit porté mais
// inexerçable dit sa raison, un agent révoqué n'a aucun droit.
func TestAgentJSON_RendersTheFitOfEachRight(t *testing.T) {
	requested, err := agentpolicy.ParseCapabilities("docker.deploy")
	if err != nil {
		t.Fatal(err)
	}
	silent := machine.Agent{ID: "agt_1", Requested: requested}
	reported := machine.Agent{ID: "agt_1", Capabilities: requested, ReportedAt: testNow, Unavailable: map[string]string{agentpolicy.CapabilityDockerDeploy: "docker_denied"}}
	revoked := reported
	revoked.RevokedAt = testNow
	cases := []struct {
		name  string
		agent machine.Agent
		want  fitJSON
	}{
		{"silent", silent, fitJSON{State: "unknown"}},
		{"unavailable", reported, fitJSON{State: "unavailable", Reason: "docker_denied"}},
		{"revoked", revoked, fitJSON{State: "missing"}},
	}
	for _, c := range cases {
		fits := agentToJSON(c.agent, testNow).Fit
		if got := fits[agentpolicy.CapabilityDockerDeploy]; got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		for _, right := range agentpolicy.Names() {
			if _, rendered := fits[right]; !rendered {
				t.Errorf("%s: no verdict for %s", c.name, right)
			}
		}
	}
}

// Supprimer sans corps (ou avec keep_history à faux) efface la machine ;
// avec keep_history elle reste, archivée : 204, la fiche dit l'agent révoqué,
// l'audit garde agent.revoke et jamais machine.delete ; une seconde fois, 409
// machine.no_agent. Ce qui retient le retrait (une sonde) ne retient pas
// l'archive. L'ancienne route de révocation n'existe plus. Ré-enrôler la désarchive :
// c'est TestRemove_KeepHistory_RefusesTheAgent…, au niveau du composant.
func TestAPI_RemoveMachine_KeepHistory_ArchivesItAndErasesNothing(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	if got := callAPI(server.Server, http.MethodPost, "/api/probes", probeRequest{Name: "site", Kind: "http", Target: "https://a.fr/", MachineID: remoteID}); got.Code != http.StatusCreated {
		t.Fatalf("probe: %d %s", got.Code, got.Body.String())
	}
	before := server.latestAuditID(t)

	if got := callAPI(server.Server, http.MethodDelete, "/api/machines/"+remoteID, removeMachineRequest{}); got.Code != http.StatusConflict {
		t.Fatalf("without history, held back by the probe: %d %s", got.Code, got.Body.String())
	}
	if got := callAPI(server.Server, http.MethodDelete, "/api/machines/"+remoteID, removeMachineRequest{KeepHistory: true}); got.Code != http.StatusNoContent {
		t.Fatalf("keep history: %d %s", got.Code, got.Body.String())
	}

	var archived machineJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/machines/"+remoteID, nil), &archived)
	if archived.Agent == nil || archived.Agent.RevokedAt == nil || archived.Online {
		t.Fatalf("machine after archive %+v", archived)
	}
	actions := []audit.Action{}
	for _, event := range server.auditSince(t, before) {
		actions = append(actions, event.Action)
	}
	if !slices.Equal(actions, []audit.Action{audit.AgentRevoke}) {
		t.Fatalf("audit %v, want agent.revoke alone", actions)
	}
	if got := callAPI(server.Server, http.MethodDelete, "/api/machines/"+remoteID, removeMachineRequest{KeepHistory: true}); got.Code != http.StatusConflict || errorCode(t, got) != "machine.no_agent" {
		t.Fatalf("archive twice: %d %s", got.Code, got.Body.String())
	}
	if got := callAPI(server.Server, http.MethodDelete, "/api/machines/nobody", removeMachineRequest{KeepHistory: true}); got.Code != http.StatusNotFound {
		t.Fatalf("unknown machine: %d", got.Code)
	}
	if got := callAPI(server.Server, http.MethodDelete, "/api/machines/local", removeMachineRequest{KeepHistory: true}); got.Code != http.StatusNoContent {
		t.Fatalf("archive local: %d %s", got.Code, got.Body.String())
	}
	if got := callAPI(server.Server, http.MethodPost, "/api/machines/"+remoteID+"/actions/revoke", nil); got.Code < 400 {
		t.Fatalf("the revoke route is gone: %d", got.Code)
	}
}

// Un corps de retrait qui n'est pas celui du geste est refusé, rien n'est
// retiré.
func TestAPI_RemoveMachine_RefusesAnUnknownField(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	if got := callAPI(server.Server, http.MethodDelete, "/api/machines/"+remoteID, map[string]bool{"purge": true}); got.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d %s", got.Code, got.Body.String())
	}
	if !server.machineExists(t, remoteID) {
		t.Fatal("a refused body removed the machine")
	}
}

// Un refus par ancre rend sa clé et la commande qui le lèverait, avec un 409 :
// l'écran montre la commande à lancer sur la machine.
func TestFailed_AnAnchorRefusalCarriesItsKeyAndCommand(t *testing.T) {
	server := newTestServer(t)
	params, _ := json.Marshal(agentwire.BackupProduceParams{Producer: "proxmox-vzdump", Target: "312", Recipient: "age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p"})
	finding := anchor.Judge(anchor.FromFile(map[string][]string{"backup.recipient": {"age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p"}}), agentwire.PresentedOf(agentwire.KindBackupProduce, params))
	if finding == nil {
		t.Fatal("expected a finding")
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/anything", nil)
	wrapped := fmt.Errorf("send backup.produce: %w", &anchor.Refused{Finding: *finding})
	if !server.Server.failed(recorder, request, wrapped, nil) {
		t.Fatal("a refusal is a failure")
	}
	var body apiError
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusConflict || body.Error != "anchor.backup_guest_missing" || body.Fix == nil || !body.Fix.Exact || body.Fix.Command != "sudo "+brand.Command+" agent trust add backup.guest 312" {
		t.Fatalf("%d %+v", recorder.Code, body)
	}
}

// R-B1-11 : setup écrit les étapes de l'agent de la machine Kagu par la
// socket de contrôle, sous le jeton que cet agent a consommé ; sa fiche les
// rend. Un parcours mal formé est refusé.
func TestControlLocalProgress_LandsOnTheServerMachineSheet(t *testing.T) {
	ts := newTestServer(t)
	body := `{"steps":[{"key":"step.enroll.system","state":"done","at":"2026-11-27T10:00:00Z"},{"key":"step.setup.agent","state":"done","detail":"Gérer","at":"2026-11-27T10:01:00Z"}]}`
	if got := callControl(ts, http.MethodPost, "/control/admin/local-enrollment/progress", body, rootUID); got.Code != http.StatusNoContent {
		t.Fatalf("progress: %d %s", got.Code, got.Body.String())
	}
	var sheet machineSheetJSON
	decodeAPI(t, callAPI(ts.Server, http.MethodGet, "/api/machines/"+machine.LocalID, nil), &sheet)
	if len(sheet.Arrival) != 2 || sheet.Arrival[1].Key != step.SetupAgent {
		t.Fatalf("local arrival %+v", sheet.Arrival)
	}
	bad := `{"steps":[{"key":"setup.agent","state":"done","at":"2026-11-27T10:00:00Z"}]}`
	if got := callControl(ts, http.MethodPost, "/control/admin/local-enrollment/progress", bad, rootUID); got.Code != http.StatusBadRequest {
		t.Fatalf("bad key: %d %s", got.Code, got.Body.String())
	}
}

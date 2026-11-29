package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

func TestManifest_WarningKeysExistInEveryCatalog(t *testing.T) {
	server := newTestServer(t)
	for _, key := range append(manifest.WarningKeys(), "manifest.warnings_title") {
		requireKeyInEveryCatalog(t, server, key)
	}
}

// Le plan rend ses signaux avant ses changements, et le passage les garde
// (QA-28) : le détail du journal les montre en tête.
func TestR_C1_11_PlanAnswersItsSignalsAndTheApplyKeepsThem(t *testing.T) {
	server := newTestServer(t)
	server.seedManifest(t)
	file := replaceFirst(t, server.exportedFile(t), "\nheartbeats:\n",
		"\n  - name: lan-ssh\n    kind: tcp\n    target: 192.168.1.10:22\n    interval: 1m\n    timeout: 10s\nheartbeats:\n")
	var plan planJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/manifest/plan", manifestPayload(file, false, "")), &plan)
	want := warningJSON{Key: manifest.KeyWarnProbePrivate, Kind: "probe", Name: "lan-ssh", Value: "192.168.1.10:22"}
	if !plan.Applicable || len(plan.Warnings) != 1 || plan.Warnings[0] != want {
		t.Fatalf("plan: %+v", plan)
	}
	applied := callAPI(server.Server, http.MethodPost, "/api/manifest/apply", manifestPayload(file, false, plan.PlanHash))
	if applied.Code != http.StatusCreated {
		t.Fatalf("apply: %d %s", applied.Code, applied.Body.String())
	}
	var result applyJSON
	decodeAPI(t, applied, &result)
	var detail applyJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/manifest/applies/"+result.ID, nil), &detail)
	if len(detail.Warnings) != 1 || detail.Warnings[0] != want {
		t.Fatalf("detail: %+v", detail.Warnings)
	}
}

// W-M8 : aucun jeton n'applique un fichier, ni n'en demande le plan, même un
// jeton en écriture qui porte tous les verbes qu'un jeton peut porter. Rien
// ne s'écrit.
func TestR_A4_21_ApplyAndPlanAreLevelThreeForEveryToken(t *testing.T) {
	server := newTestServer(t)
	server.seedManifest(t)
	file := editedFile(t, server.exportedFile(t))
	var plan planJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/manifest/plan", manifestPayload(file, false, "")), &plan)
	reader := server.issueAPIToken(t, "lecteur")
	writer, _ := server.issueWriteToken(t, "agent-ia", allVerbIDs()...)
	for _, bearer := range []string{reader, writer} {
		for _, path := range []string{"/api/manifest/plan", "/api/manifest/apply"} {
			body, err := json.Marshal(manifestPayload(file, false, plan.PlanHash))
			if err != nil {
				t.Fatal(err)
			}
			if got := callBearerBody(server.Server, http.MethodPost, path, bearer, string(body)); got.Code != http.StatusForbidden {
				t.Errorf("POST %s with a token: %d %s", path, got.Code, got.Body.String())
			}
		}
	}
	var journal appliesResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/manifest/applies", nil), &journal)
	if len(journal.Applies) != 0 {
		t.Fatalf("a token applied: %+v", journal.Applies)
	}
}

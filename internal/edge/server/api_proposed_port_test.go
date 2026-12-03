package server

import (
	"encoding/json"
	"net/http"
	"testing"
)

// L'écran lit le port proposé, il ne calcule pas « libre » (une règle, un côté).
func TestR_D1_11_TheServerRendersTheProposedPort(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	server.seedDirectory(t) // nextcloud déclare 8080:80 sur la machine distante

	recorder := callAPI(server.Server, http.MethodGet, "/api/directory/proposed-port?machine="+remoteID, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		HostPort int  `json:"host_port"`
		ViaProxy bool `json:"via_proxy"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.ViaProxy {
		t.Error("via_proxy true, but no proxy serves the machine")
	}
	if body.HostPort != 8081 {
		t.Errorf("host_port %d, want 8081 (8080 déclaré, jamais proposé)", body.HostPort)
	}
}

// Négatif : une machine inconnue est refusée, pas proposée à vide.
func TestProposedPort_AnUnknownMachineIsRefused(t *testing.T) {
	server := newTestServer(t)
	recorder := callAPI(server.Server, http.MethodGet, "/api/directory/proposed-port?machine=inconnue", nil)
	if recorder.Code != http.StatusNotFound && recorder.Code != http.StatusUnprocessableEntity {
		t.Errorf("status %d, want 404 ou 422", recorder.Code)
	}
}

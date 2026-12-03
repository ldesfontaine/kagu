package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
)

// T07-04 : public_url n'est plus écrite (D5 §5). Le champ reçu est ignoré, pas
// refusé : le formulaire et un fichier d'export qui le portent encore restent
// acceptés. L'adresse d'un service est une Adresse (service_addresses).
func TestPublicURLIsNoLongerWrittenByTheDeclaration(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	request := nextcloudRequest(remoteID)
	request.PublicURL = "https://cloud.example.org"

	created, err := server.directory.CreateService(t.Context(), declaredServiceDefinition(request))
	if err != nil {
		t.Fatal(err)
	}
	if read, err := server.db.GetDeclaredService(t.Context(), created.ID); err != nil || read.PublicURL != "" {
		t.Fatalf("une création écrit la public_url : %q %v", read.PublicURL, err)
	}

	// Une valeur d'avant la 065 reste, quoi que dise l'édition ; la lecture la rend.
	storetest.SetLegacyPublicURL(t, server.state, created.ID, "https://legacy.example.org")
	request.PublicURL = "https://changed.example.org"
	updated := callAPI(server.Server, http.MethodPut, "/api/directory/services/"+created.ID, request)
	if updated.Code != http.StatusOK {
		t.Fatalf("édition : %d %s", updated.Code, updated.Body.String())
	}
	if !strings.Contains(updated.Body.String(), `"public_url":"https://legacy.example.org"`) {
		t.Errorf("l'édition a écrit la public_url : %s", updated.Body.String())
	}
	read, err := server.db.GetDeclaredService(t.Context(), created.ID)
	if err != nil || read.PublicURL != "https://legacy.example.org" {
		t.Errorf("valeur gardée %q %v", read.PublicURL, err)
	}
}

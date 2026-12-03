package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
)

// T07-04 : public_url n'est plus écrite (D5 §5). La déclaration ne la porte pas ;
// celle que la base garde d'avant la 065 reste. T07-13 : reçue par l'API, une
// valeur autre que celle de la base est refusée (api_public_url_written_test.go).
// L'adresse d'un service est une Adresse (service_addresses).
func TestPublicURLIsNoLongerWrittenByTheDeclaration(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	request := nextcloudRequest(remoteID)
	request.PublicURL = "https://cloud.example.org"

	// La définition du domaine n'a pas de public_url : le compilateur le tient.
	created, err := server.directory.CreateService(t.Context(), declaredServiceDefinition(request))
	if err != nil {
		t.Fatal(err)
	}
	if read, err := server.db.GetDeclaredService(t.Context(), created.ID); err != nil || read.PublicURL != "" {
		t.Fatalf("une création écrit la public_url : %q %v", read.PublicURL, err)
	}

	// Une valeur d'avant la 065 reste après l'édition ; la lecture la rend.
	storetest.SetLegacyPublicURL(t, server.state, created.ID, "https://legacy.example.org")
	request.PublicURL = "https://legacy.example.org"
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

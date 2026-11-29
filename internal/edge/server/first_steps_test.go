package server

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
	"github.com/ldesfontaine/kagu/internal/view/firststeps"
)

// Sur le banc, la machine Kagu a son agent : sa ligne est faite ; rien
// d'autre ne l'est. Un jeton reçoit la route en 403 : elle est de session.
func TestFirstSteps_ASessionReadsTheLinesAndATokenIsRefused(t *testing.T) {
	server := newTestServer(t)

	got := callAPI(server.Server, http.MethodGet, "/api/first-steps", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("first steps: %d %s", got.Code, got.Body.String())
	}
	var response firstStepsResponse
	decodeAPI(t, got, &response)
	want := firststeps.Steps()
	if len(response.Steps) != len(want) {
		t.Fatalf("steps %+v, want %v", response.Steps, want)
	}
	for index, line := range response.Steps {
		done := line.Step == string(firststeps.StepFollowed)
		if line.Step != string(want[index]) || line.Done != done || line.Screen == "" {
			t.Errorf("line %d: %+v", index, line)
		}
	}
	goldentest.Compare(t, filepath.Join("testdata", "first_steps.golden.json"), normalize(got.Body.String()))

	bearer, _ := server.issueWriteToken(t, "plein", allVerbIDs()...)
	refused := callBearer(server.Server, "/api/first-steps", bearer)
	if refused.Code != http.StatusForbidden || errorCode(t, refused) != codeAPITokenRouteForbidden {
		t.Fatalf("token: %d %s", refused.Code, refused.Body.String())
	}
}

// En SSO, la ligne du code n'existe pas.
func TestFirstSteps_SSOHasNoCodeLine(t *testing.T) {
	server := newFirstSetupServer(t)
	server.enableForward(t)

	got := callForwarded(server.Server, http.MethodGet, "/api/first-steps", "192.0.2.10", "lucas")
	if got.Code != http.StatusOK {
		t.Fatalf("first steps: %d %s", got.Code, got.Body.String())
	}
	var response firstStepsResponse
	decodeAPI(t, got, &response)
	if len(response.Steps) != 3 {
		t.Fatalf("steps %+v, want three", response.Steps)
	}
	for _, line := range response.Steps {
		if line.Step == string(firststeps.StepTOTP) {
			t.Fatalf("a code line in SSO: %+v", response.Steps)
		}
	}
}

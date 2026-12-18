package server

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
	"github.com/ldesfontaine/kagu/internal/view/attention"
)

// seedAttention pose un sujet de chaque genre de l'étape 5 : une demande en
// attente, la machine distante hors ligne (aucun flux ouvert), et une sonde
// dont la migration a retiré le mot de passe. La machine Kagu a son flux
// ouvert : elle répond.
func (ts *testServer) seedAttention(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	local, err := ts.machines.Get(ctx, machine.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.machines.Connect(ctx, local.Machine, "127.0.0.1", "v0.0.1", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	ts.enroll(t, "vps-paris-1", remoteID)
	ts.signaledAt(t, remoteID, testNow.Add(-6*time.Minute))
	ts.issueAPIToken(t, "mcp-maison")
	ts.fileVerbRequest(t, remoteID)
	paused, err := ts.probes.Create(ctx, probe.Definition{
		Name: "base nextcloud", Kind: probe.KindTCP, Target: "127.0.0.1:5432", MachineID: machine.LocalID,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts.alerts.ProbeCredentialsRemoved(ctx, paused)
}

// attentionLines rend les lignes de tous les groupes, dans leur ordre ;
// chaque ligne doit être sous le groupe de son genre, et aucun groupe vide.
func (ts *testServer) attentionLines(t *testing.T) []attentionLineJSON {
	t.Helper()
	got := callAPI(ts.Server, http.MethodGet, "/api/attention", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("attention: %d %s", got.Code, got.Body.String())
	}
	var response attentionResponse
	decodeAPI(t, got, &response)
	var lines []attentionLineJSON
	for _, group := range response.Groups {
		if len(group.Lines) == 0 {
			t.Fatalf("empty group %s", group.Kind)
		}
		for _, line := range group.Lines {
			if line.Kind != group.Kind {
				t.Fatalf("line %+v under the group %s", line, group.Kind)
			}
		}
		lines = append(lines, group.Lines...)
	}
	return lines
}

// R-G1-11 : une session lit la liste « à traiter » entière, groupée par genre,
// une ligne par sujet, chacune avec son genre, son objet, depuis quand et son
// écran, et le genre de l'alerte pour une alerte ouverte ;
// l'accueil la lit telle quelle (Overview.test.tsx). Un jeton la lit aussi,
// sans les demandes (api_agents_page_test.go).
func TestR_G1_11_TheHomeAndASessionReadOneList(t *testing.T) {
	server := newTestServer(t)
	server.seedAttention(t)

	lines := server.attentionLines(t)
	want := []attention.Kind{attention.KindRequestPending, attention.KindMachineOffline, attention.KindAlertOpen}
	if len(lines) != len(want) {
		t.Fatalf("lines %+v, want one per kind %v", lines, want)
	}
	for index, line := range lines {
		if line.Kind != string(want[index]) || line.Object.Type == "" || line.Object.ID == "" || line.Object.Name == "" || line.Since.IsZero() || line.Screen == "" {
			t.Errorf("line %d: %+v", index, line)
		}
	}
	if lines[1].Object.ID != remoteID || lines[2].Object.Type != "probe" || lines[2].AlertKind != "probe_password_removed" || lines[0].AlertKind != "" {
		t.Fatalf("lines %+v", lines)
	}
	got := callAPI(server.Server, http.MethodGet, "/api/attention", nil)
	goldentest.Compare(t, filepath.Join("testdata", "attention.golden.json"), normalize(got.Body.String()))

	// Un jeton lit la même liste, sans les demandes qui attendent une personne.
	bearer, _ := server.issueWriteToken(t, "plein", allVerbIDs()...)
	byToken := callBearer(server.Server, "/api/attention", bearer)
	if byToken.Code != http.StatusOK {
		t.Fatalf("token: %d %s", byToken.Code, byToken.Body.String())
	}
	var read attentionResponse
	decodeAPI(t, byToken, &read)
	kinds := []string{}
	for _, group := range read.Groups {
		kinds = append(kinds, group.Kind)
	}
	if strings.Join(kinds, ",") != string(attention.KindMachineOffline)+","+string(attention.KindAlertOpen) {
		t.Fatalf("a token reads the groups %v", kinds)
	}
}

// QA-32 : la machine hors ligne dont l'alerte machine_lost est ouverte n'a
// qu'une ligne, machine_offline.
func TestAttention_AnOfflineMachineWithItsLostAlertIsOneLine(t *testing.T) {
	server := newTestServer(t)
	lost, _ := server.enroll(t, "vps-paris-1", remoteID)
	server.alerts.MachineLost(context.Background(), lost)

	lines := server.attentionLines(t)
	var subjects []string
	for _, line := range lines {
		if line.Object.ID == remoteID {
			subjects = append(subjects, line.Kind)
		}
	}
	if len(subjects) != 1 || subjects[0] != string(attention.KindMachineOffline) {
		t.Fatalf("lines for the machine %v, want only machine_offline (%+v)", subjects, lines)
	}
}

// Rien ne calcule « à traiter » à côté : le serveur n'appelle attention.List
// qu'une fois.
func TestAttention_TheServerCallsListOnce(t *testing.T) {
	calls := 0
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		content, err := os.ReadFile(path)
		calls += strings.Count(string(content), "attention.List(")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("attention.List called %d times in the server, want 1", calls)
	}
}

package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/view/status"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// X-2, B-7 : la carte et la page de statut lisent un seul état d'un service
// (directory.ServiceState) et le traduisent chacune dans ses mots. Avant
// T06-05, un unhealthy était « degraded » sur la carte et « down » sur la
// page, un restarting « degraded » sur les deux : la même puce, deux pages.

// stateReading est ce que chacun des deux lecteurs montre d'un même service.
type stateReading struct {
	mapWord    string
	statusWord status.State
}

// whoamiCase : le service observé whoami, un conteneur seul sur la machine
// distante, dans l'état donné ; mute rend la machine muette.
type whoamiCase struct {
	name     string
	observed container.Observed
	mute     bool
	// run : un ordre écrit pour le service avant la lecture (le verrou,
	// FIX-T0605-VERROU) ; nil, aucun.
	run *openRun
}

// openRun : le genre et l'état d'un run du service whoami.
type openRun struct {
	kind  agentwire.Kind
	state action.State
}

func whoamiContainer(state container.State) container.Observed {
	started := testNow.Add(-time.Hour)
	return container.Observed{
		ContainerID: strings.Repeat("e", 64), Name: "whoami", Image: "traefik/whoami:v1.10",
		State: state, CreatedAt: testNow.Add(-2 * time.Hour), StartedAt: &started,
	}
}

func whoamiCases() []whoamiCase {
	unhealthy := whoamiContainer(container.StateRunning)
	unhealthy.Health = container.HealthUnhealthy
	healthy := whoamiContainer(container.StateRunning)
	healthy.Health = container.HealthHealthy
	crashed := whoamiContainer(container.StateExited)
	crashed.ExitCode = 1
	stopped := whoamiContainer(container.StateExited)
	stopped.ExitCode = 143
	restarting := whoamiContainer(container.StateRestarting)
	restarting.RestartCount = 5
	return []whoamiCase{
		{name: "en marche", observed: healthy},
		{name: "unhealthy", observed: unhealthy},
		{name: "restarting", observed: restarting},
		{name: "sorti en erreur", observed: crashed},
		{name: "arrêté à la demande", observed: stopped},
		{name: "machine muette", observed: healthy, mute: true},
	}
}

// readWhoami monte un banc, rapporte le conteneur, et lit le service sous les
// deux lecteurs : sa puce sur la carte, son membre dans un composant.
func readWhoami(t *testing.T, row whoamiCase) stateReading {
	t.Helper()
	return readWhoamiEverywhere(t, row).stateReading
}

// everyReading ajoute aux deux lecteurs l'état que l'API de l'annuaire rend
// pour le service (le `state` de sa fiche et de sa liste).
type everyReading struct {
	stateReading
	apiState string
}

// readWhoamiEverywhere : readWhoami, avec l'état de l'API.
func readWhoamiEverywhere(t *testing.T, row whoamiCase) everyReading {
	t.Helper()
	ctx := context.Background()
	ts := newTestServer(t)
	enrolled, _ := ts.enroll(t, "vps-paris-1", remoteID)
	session, err := ts.machines.Connect(ctx, enrolled, "203.0.113.114", "v0.0.1", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	ts.signaledAt(t, remoteID, testNow)
	if row.mute {
		ts.signaledAt(t, remoteID, testNow.Add(-5*time.Hour))
		ts.machines.Disconnect(session)
	}
	project, err := ts.directory.CreateProject(ctx, directory.ProjectDefinition{Name: "maison", Publication: directory.PublicationDefinition{Slug: "maison"}})
	if err != nil {
		t.Fatal(err)
	}
	whoami, err := ts.directory.CreateService(ctx, directory.ServiceDefinition{
		MachineID: remoteID, Name: "whoami", Nature: directory.NatureApplication, Origin: directory.OriginContainer,
		EnvironmentID: project.Environments[0].ID,
		Units:         []directory.UnitDefinition{{Name: "whoami", Image: "traefik/whoami", Version: "v1.10", ContainerName: "whoami"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	report := container.Report{Engine: &container.EngineReport{Present: true, Version: "29.8.0", APIVersion: "1.56"}, Complete: true, Inventory: []container.Observed{row.observed}}
	if err := ts.containers.Record(ctx, remoteID, report); err != nil {
		t.Fatal(err)
	}
	if row.run != nil {
		writeRun(t, ts, whoami.ID, *row.run)
	}
	component, err := ts.status.CreateComponent(ctx, status.ComponentDefinition{ProjectID: project.ID, Name: "Qui", Members: []status.MemberRef{{Kind: status.KindService, ID: whoami.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	read, err := ts.status.GetComponent(ctx, component.ID)
	if err != nil || len(read.Members) != 1 {
		t.Fatalf("composant : %+v, %v", read, err)
	}
	var fiche declaredServiceJSON
	decodeAPI(t, callAPI(ts.Server, http.MethodGet, "/api/directory/services/"+whoami.ID, nil), &fiche)
	return everyReading{stateReading: stateReading{mapWord: mapWordOf(t, ts, whoami.ID), statusWord: read.Members[0].State}, apiState: fiche.State}
}

// writeRun écrit pour le service un run du genre et de l'état donnés, comme
// la demande d'un opérateur le ferait (InsertRun prend le verrou).
func writeRun(t *testing.T, ts *testServer, serviceID string, run openRun) {
	t.Helper()
	ctx := context.Background()
	found, err := ts.machines.Get(ctx, remoteID)
	if err != nil {
		t.Fatal(err)
	}
	written := action.Run{
		ID: "a0a0a0a0a0a0b001", Kind: run.kind, MachineID: remoteID, MachineName: found.Name, AgentID: found.Agent.ID, ServiceID: serviceID,
		State: action.StateQueued, NotAfter: testNow.Add(action.OrderLifetime), RequestedAt: testNow,
		RequestedBy: "operator:" + testSessionID, RequestedByLabel: testUsername,
	}
	if _, err := ts.db.InsertRun(ctx, written); err != nil {
		t.Fatal(err)
	}
	if run.state != action.StateQueued {
		if err := ts.db.SetRunState(ctx, written.ID, run.state, "", testNow); err != nil {
			t.Fatal(err)
		}
	}
}

// mapWordOf rend le mot de la puce du service sur la carte, où qu'elle soit.
func mapWordOf(t *testing.T, ts *testServer, serviceID string) string {
	t.Helper()
	result := networkMapOf(t, ts)
	boxes := append(mapBoxes(result), result.Outside...)
	for _, box := range boxes {
		for _, chip := range box.Services {
			if chip.ServiceID == serviceID {
				return chip.State
			}
		}
	}
	t.Fatalf("aucune puce pour %s sur la carte", serviceID)
	return ""
}

// X-2 et le critère de D1 §8 : « un conteneur unhealthy donne le même état
// sous les trois mots ». Deux cas qui ont la même puce sur la carte ont le
// même mot sur la page de statut, et chaque cas a les mots de sa traduction.
func TestServiceState_TheMapAndTheStatusPageReadOneState(t *testing.T) {
	want := map[string]stateReading{
		"en marche":           {"running", status.StateOperational},
		"unhealthy":           {"failed", status.StateDown},
		"restarting":          {"failed", status.StateDown},
		"sorti en erreur":     {"failed", status.StateDown},
		"arrêté à la demande": {"stopped", status.StateDown},
		"machine muette":      {"unknown", status.StateDown},
	}
	statusWordOfMapWord := map[string]status.State{}
	firstCase := map[string]string{}
	for _, row := range whoamiCases() {
		reading := readWhoami(t, row)
		if reading != want[row.name] {
			t.Errorf("%s : carte %q, page %q ; want %+v", row.name, reading.mapWord, reading.statusWord, want[row.name])
		}
		known, seen := statusWordOfMapWord[reading.mapWord]
		if seen && known != reading.statusWord {
			t.Errorf("puce %q : page %q pour %q, page %q pour %q", reading.mapWord, known, firstCase[reading.mapWord], reading.statusWord, row.name)
			continue
		}
		statusWordOfMapWord[reading.mapWord] = reading.statusWord
		firstCase[reading.mapWord] = row.name
	}
}

// R-MODE-7 et D1 §8 : un service observé dont un conteneur sort en erreur
// porte la puce « en échec » sur la carte, la page publique garde son mot
// « down ». Un arrêt demandé reste « arrêté ».
func TestR_MODE_7_AnObservedServiceThatCrashedIsFailedOnTheMap(t *testing.T) {
	for _, row := range whoamiCases() {
		var wantMap string
		var wantStatus status.State
		switch row.name {
		case "sorti en erreur":
			wantMap, wantStatus = "failed", status.StateDown
		case "arrêté à la demande":
			wantMap = "stopped"
		case "en marche":
			wantMap, wantStatus = "running", status.StateOperational
		default:
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			reading := readWhoami(t, row)
			if reading.mapWord != wantMap {
				t.Errorf("carte %q, want %q", reading.mapWord, wantMap)
			}
			if wantStatus != "" && reading.statusWord != wantStatus {
				t.Errorf("page %q, want %q (la page publique garde ses mots)", reading.statusWord, wantStatus)
			}
		})
	}
}

// Sécurité : une machine muette ne montre « en marche » nulle part, ni sur
// la carte ni sur la page publique.
func TestServiceState_AMuteMachineShowsRunningNowhere(t *testing.T) {
	healthy := whoamiContainer(container.StateRunning)
	reading := readWhoami(t, whoamiCase{name: "machine muette", observed: healthy, mute: true})
	if reading.mapWord == "running" || reading.statusWord == status.StateOperational {
		t.Fatalf("machine muette : carte %q, page %q", reading.mapWord, reading.statusWord)
	}
}

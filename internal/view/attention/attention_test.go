package attention

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
)

// missingLabels rend les genres que le catalogue ne connaît pas.
func missingLabels(catalog lang.Catalog, kinds []Kind) []Kind {
	known := catalog.Keys()
	var missing []Kind
	for _, kind := range kinds {
		if !slices.Contains(known, labelPrefix+string(kind)) {
			missing = append(missing, kind)
		}
	}
	return missing
}

// R-G1-11 : chaque genre déclaré a son libellé dans chaque langue, et un genre
// sans libellé est refusé.
func TestR_G1_11_AKindWithoutLabelIsRefused(t *testing.T) {
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(Kinds()) == 0 {
		t.Fatal("no attention kind defined: the guard sees nothing")
	}
	for code, catalog := range catalogs {
		if missing := missingLabels(catalog, Kinds()); len(missing) > 0 {
			t.Errorf("%s.toml has no label for %v", code, missing)
		}
	}
	missing := missingLabels(catalogs.For(lang.French), []Kind{KindAlertOpen, "nowhere"})
	if !slices.Equal(missing, []Kind{"nowhere"}) {
		t.Fatalf("missing %v, want the kind without a label", missing)
	}
}

func TestDefine_RefusesAMalformedOrRepeatedKind(t *testing.T) {
	for _, name := range []string{"", "Alert", "alert-open", "alert.open", string(KindAlertOpen)} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Define(%q) did not panic", name)
				}
			}()
			Define(name)
		}()
	}
}

type fakeSources struct {
	requests   []verbrequest.Request
	machines   []machine.Status
	alerts     []alert.Alert
	services   []directory.Service
	containers []container.Container
	// busy : les services dont le verrou est pris.
	busy map[string]bool
}

func (f fakeSources) ServicesWithOpenRun(context.Context) (map[string]bool, error) {
	return f.busy, nil
}

func (f fakeSources) ListDeclaredServices(context.Context, directory.Filter) ([]directory.Service, error) {
	return f.services, nil
}

type fakeContainers []container.Container

func (f fakeContainers) List(context.Context, string) ([]container.Container, error) {
	return f, nil
}

func (f fakeSources) ListPending(context.Context) ([]verbrequest.Request, error) {
	return f.requests, nil
}

func (f fakeSources) List(context.Context) ([]machine.Status, error) {
	return f.machines, nil
}

type fakeAlerts []alert.Alert

func (f fakeAlerts) List(_ context.Context, status alert.Status) ([]alert.Alert, error) {
	if status != alert.StatusOpen {
		return nil, nil
	}
	return f, nil
}

func groupsOf(t *testing.T, sources fakeSources) []Group {
	t.Helper()
	groups, err := List(context.Background(), Sources{
		Requests: sources, Machines: sources, Alerts: fakeAlerts(sources.alerts),
		Services: sources, Containers: fakeContainers(sources.containers), Now: testNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	return groups
}

// listOf rend les lignes de tous les groupes, dans leur ordre ; chaque ligne
// est sous le groupe de son genre.
func listOf(t *testing.T, sources fakeSources) []Line {
	t.Helper()
	var lines []Line
	for _, group := range groupsOf(t, sources) {
		for _, line := range group.Lines {
			if line.Kind != group.Kind {
				t.Fatalf("line %+v under the group %s", line, group.Kind)
			}
		}
		lines = append(lines, group.Lines...)
	}
	return lines
}

var testNow = time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

func activeAgent() machine.Agent {
	return machine.Agent{ID: "agt_1", EnrolledAt: testNow.Add(-time.Hour)}
}

// QA-32 : une ligne par sujet. La machine hors ligne dont machine_lost est
// ouverte n'a que sa ligne machine_offline ; les autres alertes restent.
func TestList_AnOfflineMachineWithItsLostAlertIsOneLine(t *testing.T) {
	offline := machine.Status{Machine: machine.Machine{ID: "m1", Name: "vps-paris-1", LastSeenAt: testNow.Add(-6 * time.Minute), Agent: activeAgent()}}
	lines := listOf(t, fakeSources{
		machines: []machine.Status{offline},
		alerts: []alert.Alert{
			{ID: 7, Kind: alert.KindMachineLost, Object: alert.Object{Kind: alert.ObjectMachine, ID: "m1", Name: "vps-paris-1"}, OpenedAt: testNow},
			{ID: 8, Kind: alert.KindDiskFull, Object: alert.Object{Kind: alert.ObjectVolume, ID: "m1:/", Name: "/"}, OpenedAt: testNow},
		},
	})
	if len(lines) != 2 || lines[0].Kind != KindMachineOffline || lines[1].Kind != KindAlertOpen || lines[1].Screen != "/alertes/alerte/8" {
		t.Fatalf("lines %+v", lines)
	}
	if lines[0].Since != offline.LastSeenAt || lines[0].Screen != "/machines/m1" {
		t.Fatalf("machine line %+v", lines[0])
	}
	if lines[0].Diagnosis != "/api/machines/m1/diagnosis" || lines[1].Diagnosis != "" {
		t.Fatalf("only the machine line has its diagnosis address: %+v", lines)
	}
}

// Ni une machine en ligne, ni une sans agent, ni une à l'agent révoqué : seule
// une machine attendue ne répond pas.
func TestList_OnlyAnAwaitedMachineIsOffline(t *testing.T) {
	revoked := activeAgent()
	revoked.RevokedAt = testNow
	never := machine.Status{Machine: machine.Machine{ID: "m4", Name: "neuve", Agent: activeAgent()}}
	lines := listOf(t, fakeSources{machines: []machine.Status{
		{Machine: machine.Machine{ID: "m1", Name: "en-ligne", Agent: activeAgent()}, Online: true},
		{Machine: machine.Machine{ID: "m2", Name: "sans-agent"}},
		{Machine: machine.Machine{ID: "m3", Name: "archivee", Agent: revoked}},
		never,
	}})
	if len(lines) != 1 || lines[0].Object.ID != "m4" || lines[0].Since != never.Agent.EnrolledAt {
		t.Fatalf("lines %+v", lines)
	}
}

// Les genres viennent dans l'ordre de Kinds, chacun dans l'ordre de son
// composant.
func TestList_KeepsTheKindOrderAndEachSourceOrder(t *testing.T) {
	lines := listOf(t, fakeSources{
		requests: []verbrequest.Request{
			{ID: "vrq_1", ObjectName: "vps-paris-1", CreatedAt: testNow.Add(-2 * time.Minute)},
			{ID: "vrq_2", ObjectName: "vps-lyon-2", CreatedAt: testNow.Add(-time.Minute)},
		},
		machines: []machine.Status{{Machine: machine.Machine{ID: "m1", Name: "vps-paris-1", LastSeenAt: testNow, Agent: activeAgent()}}},
		alerts:   []alert.Alert{{ID: 3, Kind: alert.KindProbePasswordRemoved, Object: alert.Object{Kind: alert.ObjectProbe, ID: "p1", Name: "base"}, OpenedAt: testNow}},
	})
	var got []string
	for _, line := range lines {
		got = append(got, string(line.Kind)+":"+line.Object.ID)
	}
	want := []string{"request_pending:vrq_1", "request_pending:vrq_2", "machine_offline:m1", "alert_open:p1"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if lines[0].Object.Type != ObjectVerbRequest || lines[0].Screen != "/agents-ia" || lines[3].Object.Type != string(alert.ObjectProbe) {
		t.Fatalf("lines %+v", lines)
	}
	if lines[3].AlertKind != alert.KindProbePasswordRemoved || lines[2].AlertKind != "" {
		t.Fatalf("alert kinds %+v", lines)
	}
}

// Un groupe par genre qui a des lignes, dans l'ordre de Kinds : un genre sans
// ligne n'a pas de groupe vide.
func TestList_GroupsTheLinesByKindWithoutEmptyGroups(t *testing.T) {
	groups := groupsOf(t, fakeSources{
		requests: []verbrequest.Request{{ID: "vrq_1", ObjectName: "vps-paris-1", CreatedAt: testNow}},
		alerts: []alert.Alert{
			{ID: 3, Kind: alert.KindProbePasswordRemoved, Object: alert.Object{Kind: alert.ObjectProbe, ID: "p1", Name: "base"}, OpenedAt: testNow},
			{ID: 4, Kind: alert.KindDiskFull, Object: alert.Object{Kind: alert.ObjectVolume, ID: "m1:/", Name: "/"}, OpenedAt: testNow},
		},
	})
	var got []string
	for _, group := range groups {
		got = append(got, fmt.Sprintf("%s:%d", group.Kind, len(group.Lines)))
	}
	if want := []string{"request_pending:1", "alert_open:2"}; !slices.Equal(got, want) {
		t.Fatalf("groups %v, want %v", got, want)
	}
	if empty := groupsOf(t, fakeSources{}); len(empty) != 0 {
		t.Fatalf("groups %+v, want none", empty)
	}
}

// Les lignes de service qui demandent une personne portent l'adresse du
// dossier du service (G1) ; chaque genre y a la sienne.
func TestList_ATroubledServiceLineHasItsDiagnosisAddress(t *testing.T) {
	online := machine.Status{Machine: machine.Machine{ID: "m1", Name: "vps-paris-1", LastSeenAt: testNow, Agent: activeAgent()}}
	managed := func(id string, life directory.Life) directory.Service {
		return directory.Service{ID: id, Name: id, MachineID: "m1", Mode: directory.ModeManaged, Life: life}
	}
	lines := listOf(t, fakeSources{
		machines: []machine.Status{online},
		services: []directory.Service{
			managed("svc_failed", directory.LifeFailed),
			managed("svc_back", directory.LifeRolledBack),
			managed("svc_waiting", directory.LifeAwaitingDecision),
			managed("svc_fine", directory.LifeRunning),
		},
	})
	got := map[string]string{}
	for _, line := range lines {
		if line.Object.Type == ObjectService {
			got[line.Object.ID] = line.Diagnosis
		}
	}
	want := map[string]string{
		"svc_failed":  "/api/services/svc_failed/diagnosis",
		"svc_back":    "/api/services/svc_back/diagnosis",
		"svc_waiting": "/api/services/svc_waiting/diagnosis",
	}
	if len(got) != len(want) {
		t.Fatalf("lignes %+v", lines)
	}
	for id, address := range want {
		if got[id] != address {
			t.Errorf("%s : %q, attendu %q", id, got[id], address)
		}
	}
}

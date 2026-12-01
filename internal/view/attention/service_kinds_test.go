package attention

import (
	"slices"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// Les genres de l'étape 6 que T06-05 déclare (G1 R-G1-11, 12-tickets T06-05).
var serviceKinds = []Kind{"deploy_failed", "rolled_back", "awaiting_decision", "stopped_by_error"}

// R-G1-11 : chaque genre d'un service est déclaré une fois, par Define, après
// ceux de l'étape 5. Le libellé de chacun est tenu par
// TestR_G1_11_AKindWithoutLabelIsRefused, qui lit Kinds.
func TestR_G1_11_TheServiceKindsAreDefinedOnce(t *testing.T) {
	kinds := Kinds()
	for _, kind := range serviceKinds {
		if count := countOf(kinds, kind); count != 1 {
			t.Errorf("genre %q déclaré %d fois, want 1", kind, count)
		}
	}
	alertOpen := slices.Index(kinds, KindAlertOpen)
	for _, kind := range serviceKinds {
		if index := slices.Index(kinds, kind); index >= 0 && index < alertOpen {
			t.Errorf("genre %q avant ceux de l'étape 5 : %v", kind, kinds)
		}
	}
}

func countOf(kinds []Kind, wanted Kind) int {
	count := 0
	for _, kind := range kinds {
		if kind == wanted {
			count++
		}
	}
	return count
}

// QA-32 : une ligne par sujet. Le service revenu à la version d'avant a sa
// ligne rolled_back ; l'alerte service_rolled_back qui dit la même chose ne
// fait pas une seconde ligne alert_open (note de T05-19 : « T06-05 ajoute
// service_rolled_back » à alertsWithTheirOwnLine).
func TestList_ARolledBackServiceIsNotAlsoAnOpenAlert(t *testing.T) {
	lines := listOf(t, fakeSources{alerts: []alert.Alert{
		{ID: 9, Kind: alert.KindServiceRolledBack, Object: alert.Object{Kind: alert.ObjectService, ID: "svc_1", Name: "blog"}, OpenedAt: testNow},
	}})
	for _, line := range lines {
		if line.Kind == KindAlertOpen && line.AlertKind == alert.KindServiceRolledBack {
			t.Fatalf("service_rolled_back reste une ligne alert_open : %+v", lines)
		}
	}
}

// Les lignes d'un service viennent de son état (directory.ServiceState) : un
// géré en échec est un déploiement en échec, un service lancé à la main en
// échec est arrêté par erreur ; un service en marche, ou dont la machine ne
// signale plus, n'a pas de ligne.
func TestList_AServiceLineFollowsItsState(t *testing.T) {
	alive := machine.Status{Machine: machine.Machine{ID: "m1", Name: "vps", LastSeenAt: testNow, Agent: activeAgent()}, Online: true}
	mute := machine.Status{Machine: machine.Machine{ID: "m2", Name: "muette", LastSeenAt: testNow.Add(-time.Hour), Agent: activeAgent()}}
	app := []directory.Unit{{ID: "u_web", Kind: directory.UnitContainer}}
	services := []directory.Service{
		{ID: "svc_managed", Name: "wiki", MachineID: "m1", Mode: directory.ModeManaged, Life: directory.LifeFailed},
		{ID: "svc_back", Name: "blog", MachineID: "m1", Mode: directory.ModeManaged, Life: directory.LifeRolledBack},
		{ID: "svc_wait", Name: "cloud", MachineID: "m1", Mode: directory.ModeFree, Life: directory.LifeAwaitingDecision},
		{ID: "svc_hand", Name: "web", MachineID: "m1", Mode: directory.ModeObserved, Units: app},
		{ID: "svc_fine", Name: "ok", MachineID: "m1", Mode: directory.ModeManaged, Life: directory.LifeRunning},
		{ID: "svc_mute", Name: "tu", MachineID: "m2", Mode: directory.ModeManaged, Life: directory.LifeFailed},
	}
	crashed := container.Container{ID: "c1", MachineID: "m1", UnitID: "u_web", DeclaredServiceID: "svc_hand", State: container.StateExited, ExitCode: 1}
	lines := listOf(t, fakeSources{machines: []machine.Status{alive, mute}, services: services, containers: []container.Container{crashed}})
	var got []string
	for _, line := range lines {
		if line.Object.Type == ObjectService {
			got = append(got, string(line.Kind)+":"+line.Object.ID)
		}
	}
	want := []string{"deploy_failed:svc_managed", "rolled_back:svc_back", "awaiting_decision:svc_wait", "stopped_by_error:svc_hand"}
	if !slices.Equal(got, want) {
		t.Fatalf("lignes de service %v, want %v", got, want)
	}
	if lines[len(lines)-1].Screen != "/services/annuaire/svc_hand" {
		t.Fatalf("écran %q", lines[len(lines)-1].Screen)
	}
}

// Un geste en cours sur un service en échec est la réponse à sa ligne : elle
// disparaît le temps du geste (R-D1-6) et revient s'il échoue encore.
func TestList_AServiceUnderALockHasNoLine(t *testing.T) {
	alive := machine.Status{Machine: machine.Machine{ID: "m1", Name: "vps", LastSeenAt: testNow, Agent: activeAgent()}, Online: true}
	failed := directory.Service{ID: "svc_failed", Name: "wiki", MachineID: "m1", Mode: directory.ModeManaged, Life: directory.LifeFailed}
	for _, busy := range []bool{false, true} {
		lines := listOf(t, fakeSources{machines: []machine.Status{alive}, services: []directory.Service{failed}, busy: map[string]bool{"svc_failed": busy}})
		if got := len(lines) == 1; got == busy {
			t.Fatalf("verrou pris %v : lignes %v", busy, lines)
		}
	}
}

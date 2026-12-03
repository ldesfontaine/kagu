package server

import (
	"net/http"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/view/status"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// X-2, B-7, R-D1-6, ARB-45 : un run ouvert du service (quel que soit son
// genre, le veto excepté) met le service « en cours » pour la carte, la page
// de statut et la fiche ; la page publique garde ses mots. Un run fini, un
// veto ouvert : le service garde l'état que ses conteneurs disent.
func TestServiceState_AnOpenRunPutsTheServiceInProgressEverywhere(t *testing.T) {
	healthy := whoamiContainer(container.StateRunning)
	healthy.Health = container.HealthHealthy
	for _, row := range []struct {
		name       string
		run        openRun
		inProgress bool
	}{
		{"déploiement envoyé", openRun{agentwire.KindDockerDeploy, action.StateSent}, true},
		{"montée de version acceptée", openRun{agentwire.KindDockerUpdate, action.StateAccepted}, true},
		// Hors DeploymentKinds : ce que DeployCard ne voyait pas (arrêt, relance, retrait de T06-12).
		{"genre hors DeploymentKinds, en file", openRun{agentwire.KindResticBackup, action.StateQueued}, true},
		{"veto ouvert", openRun{agentwire.KindDockerRollback, action.StateAccepted}, false},
		{"déploiement réussi", openRun{agentwire.KindDockerDeploy, action.StateSucceeded}, false},
		{"déploiement expiré", openRun{agentwire.KindDockerDeploy, action.StateExpired}, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			run := row.run
			got := readWhoamiEverywhere(t, whoamiCase{name: row.name, observed: healthy, run: &run})
			wantWord, wantAPI := "running", "running"
			if row.inProgress {
				wantWord, wantAPI = string(directory.StateInProgress), string(directory.StateInProgress)
			}
			if got.mapWord != wantWord || got.apiState != wantAPI {
				t.Fatalf("carte %q, fiche %q ; want %q et %q", got.mapWord, got.apiState, wantWord, wantAPI)
			}
			// La page publique garde ses mots : jamais un mot de l'opérateur.
			switch got.statusWord {
			case status.StateOperational, status.StateDegraded, status.StateDown:
			default:
				t.Fatalf("page publique %q : un mot que le visiteur ne connaît pas", got.statusWord)
			}
			if !row.inProgress && got.statusWord != status.StateOperational {
				t.Fatalf("sans verrou, la page publique garde « opérationnel » : %q", got.statusWord)
			}
			if row.inProgress && got.statusWord != status.StateDegraded {
				t.Fatalf("verrou pris, la page publique dit son mot le plus proche, « dégradé » : %q", got.statusWord)
			}
		})
	}
}

// Sécurité : le verrou d'un service ne touche pas son voisin de machine
// (R-VIE-5) ; ici, la machine muette ne devient pas « en marche ».
func TestServiceState_AMuteMachineWithAnOpenRunShowsRunningNowhere(t *testing.T) {
	healthy := whoamiContainer(container.StateRunning)
	run := openRun{agentwire.KindDockerDeploy, action.StateSent}
	got := readWhoamiEverywhere(t, whoamiCase{name: "machine muette", observed: healthy, mute: true, run: &run})
	if got.mapWord == "running" || got.apiState == "running" || got.statusWord == status.StateOperational {
		t.Fatalf("machine muette, run ouvert : carte %q, fiche %q, page %q", got.mapWord, got.apiState, got.statusWord)
	}
}

// ARB-45 : l'API du plan de déploiement rend l'état ; la fiche grise
// « Redéployer » d'après lui, sans relire last_run. Un run ouvert d'un genre
// hors DeploymentKinds le met « en cours » alors que last_run (qui ne voit
// que les genres de déploiement) reste vide ; un veto ouvert, non.
func TestR_D1_6_ThePlanSaysTheServiceIsInProgress(t *testing.T) {
	for _, row := range []struct {
		name       string
		run        openRun
		inProgress bool
	}{
		{"genre hors DeploymentKinds", openRun{agentwire.KindResticBackup, action.StateAccepted}, true},
		{"déploiement en file", openRun{agentwire.KindDockerDeploy, action.StateQueued}, true},
		{"veto ouvert", openRun{agentwire.KindDockerRollback, action.StateAccepted}, false},
		{"déploiement fini", openRun{agentwire.KindDockerDeploy, action.StateFailed}, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			server := newTestServer(t)
			id := deploySetup(t, server, "observe,docker.deploy,docker.update")
			writeRun(t, server, id, row.run)
			var plan struct {
				State   string         `json:"state"`
				LastRun map[string]any `json:"last_run"`
			}
			got := callAPI(server.Server, http.MethodGet, "/api/directory/services/"+id+"/deploy-plan", nil)
			if got.Code != http.StatusOK {
				t.Fatalf("plan : %d %s", got.Code, got.Body.String())
			}
			decodeAPI(t, got, &plan)
			if (plan.State == string(directory.StateInProgress)) != row.inProgress {
				t.Fatalf("state %q, en cours attendu : %v", plan.State, row.inProgress)
			}
			if row.name == "genre hors DeploymentKinds" && plan.LastRun != nil {
				t.Fatalf("last_run %v : le banc veut un run que last_run ne voit pas", plan.LastRun)
			}
		})
	}
}

// HC-1076, ARB-46 : une machine dont le dernier signal date de plus de
// LostAfter, flux encore ouvert, tait l'état du service ; le plan dit quand
// même que le verrou est pris, et les cartes grisent d'après ce champ.
func TestR_D1_6_ThePlanSaysTheLockIsHeldWhileTheMachineIsMute(t *testing.T) {
	for _, row := range []struct {
		name string
		run  *openRun
		mute bool
		busy bool
	}{
		{"muette, run ouvert", &openRun{agentwire.KindDockerUpdate, action.StateSent}, true, true},
		{"muette, sans run", nil, true, false},
		{"muette, veto ouvert", &openRun{agentwire.KindDockerRollback, action.StateAccepted}, true, false},
		{"muette, run fini", &openRun{agentwire.KindDockerDeploy, action.StateFailed}, true, false},
		{"signalée, run ouvert", &openRun{agentwire.KindDockerDeploy, action.StateAccepted}, false, true},
		{"signalée, sans run", nil, false, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			server := newTestServer(t)
			id := deploySetup(t, server, "observe,docker.deploy,docker.update")
			if row.run != nil {
				writeRun(t, server, id, *row.run)
			}
			if row.mute {
				// Le flux reste ouvert : seul le dernier signal vieillit.
				server.signaledAt(t, remoteID, testNow.Add(-5*time.Hour))
			}
			var plan struct {
				State       string `json:"state"`
				ServiceBusy bool   `json:"service_busy"`
			}
			got := callAPI(server.Server, http.MethodGet, "/api/directory/services/"+id+"/deploy-plan", nil)
			if got.Code != http.StatusOK {
				t.Fatalf("plan : %d %s", got.Code, got.Body.String())
			}
			decodeAPI(t, got, &plan)
			if plan.ServiceBusy != row.busy {
				t.Fatalf("service_busy %v, attendu %v", plan.ServiceBusy, row.busy)
			}
			if row.mute && plan.State != "" {
				t.Fatalf("la machine muette tait son état : %q", plan.State)
			}
		})
	}
}

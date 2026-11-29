package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
)

// Les machines de la liste « à traiter » des données fictives
// (web/e2e/accueil-a-traiter.spec.ts) : relais-sud répond, vps-neuve est
// enrôlée sans avoir jamais donné signe de vie.
const (
	e2eRelayID = "eeeeeeee-1111-4222-8333-888888888888"
	e2eFreshID = "eeeeeeee-1111-4222-8333-999999999999"
)

// e2eAttentionScenePath est la route du seul serveur de parcours qui coupe ou
// rouvre le flux de relais-sud : la liste doit se relire en direct.
const e2eAttentionScenePath = "/__e2e/attention-scene"

// e2eAttentionScene garde le flux de relais-sud pour le couper à la demande.
type e2eAttentionScene struct {
	ts      *testServer
	mu      sync.Mutex
	session *machine.Session
}

// seedE2EAttention pose ce que la liste lit, de forme réelle : une demande de
// suppression de vps-neuve déposée par un jeton, vps-neuve hors ligne sans
// aucun signe de vie, relais-sud en ligne, une sonde que la migration a mise
// en pause en retirant le mot de passe de sa cible, et l'alerte machine_lost
// de vps-paris-1, que sa ligne machine_offline dit déjà (QA-32).
func seedE2EAttention(t *testing.T, ts *testServer) *e2eAttentionScene {
	t.Helper()
	ctx := context.Background()
	fresh, _ := ts.enroll(t, "vps-neuve", e2eFreshID)
	// Ses genres notés sans signe de vie, comme la machine Kagu des données
	// fictives : la colonne Agent ne la dit pas incomplète.
	storetest.AnnounceKinds(t, ts.machines, fresh.Agent.ID)
	relay, _ := ts.enroll(t, "relais-sud", e2eRelayID)
	session, err := ts.machines.Connect(ctx, relay, "192.0.2.41", "v0.0.1", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	storetest.AnnounceKinds(t, ts.machines, relay.Agent.ID)

	_, token, err := ts.apiTokens.Create(ctx, apitoken.Request{Name: "mcp-maison", Scope: apitoken.ScopeWrite, Verbs: []string{"machine.delete"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.requests.Submit(ctx, verbrequest.Submission{
		Verb: "machine.delete", ObjectName: fresh.Name, Params: map[string]string{"id": fresh.ID},
		TokenID: token.ID, TokenName: token.Name, OnBehalfOf: "alice",
	}); err != nil {
		t.Fatal(err)
	}

	paused, err := ts.probes.Create(ctx, probe.Definition{Name: "webdav photos", Kind: probe.KindHTTP, Target: "https://photos.example.org/dav", MachineID: e2eRelayID})
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.probes.Pause(ctx, paused.ID); err != nil {
		t.Fatal(err)
	}
	ts.alerts.ProbeCredentialsRemoved(ctx, paused)

	lost, err := ts.machines.Get(ctx, remoteID)
	if err != nil {
		t.Fatal(err)
	}
	ts.alerts.MachineLost(ctx, lost.Machine)
	return &e2eAttentionScene{ts: ts, session: session}
}

// e2eWithAttentionScene rend le serveur du parcours, la route de la scène en
// tête : « disconnect » ferme le flux de relais-sud (le composant publie
// « machines »), « reconnect » le rouvre.
func e2eWithAttentionScene(scene *e2eAttentionScene, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != e2eAttentionScenePath || r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		var body struct {
			Scene string `json:"scene"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := scene.play(r.Context(), body.Scene); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (scene *e2eAttentionScene) play(ctx context.Context, name string) error {
	scene.mu.Lock()
	defer scene.mu.Unlock()
	switch name {
	case "disconnect":
		scene.ts.machines.Disconnect(scene.session)
		return nil
	case "reconnect":
		relay, err := scene.ts.machines.Get(ctx, e2eRelayID)
		if err != nil {
			return err
		}
		session, err := scene.ts.machines.Connect(ctx, relay.Machine, "192.0.2.41", "v0.0.1", "", "", "", "")
		if err != nil {
			return err
		}
		scene.session = session
		return nil
	default:
		return fmt.Errorf("unknown scene %q", name)
	}
}

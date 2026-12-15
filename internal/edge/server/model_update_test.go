package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// cloudModel : trois unités, dont « cache » que la personne tient à l'écart.
// La version 5 change l'image de chacune, ajoute une variable et un réglage.
func cloudModel(version int) assistantModel {
	app, db, cache, extra := "30.0.4", "16.4", "7.4.1", ""
	digestOf := map[string]string{"app": hex64("1"), "db": hex64("2"), "cache": hex64("3")}
	if version == 5 {
		app, db, cache = "30.0.5", "16.5", "7.4.2"
		digestOf = map[string]string{"app": hex64("4"), "db": hex64("5"), "cache": hex64("6")}
		extra = `
    - { name: ADMIN_TOKEN, birth: generated, generator: password, length: 32 }`
	}
	return assistantModel{
		Name: "nextcloud", Version: version, Title: "Nextcloud", Category: "files", Nature: "application",
		Fragment: `service:
  units:
    - { name: app, image: docker.io/library/nextcloud, version: "` + app + `", digest: "sha256:` + digestOf["app"] + `", expose: ["80"], data: [{ name: data, path: /var/www/html }] }
    - { name: db, image: docker.io/library/postgres, version: "` + db + `", digest: "sha256:` + digestOf["db"] + `", data: [{ name: data, path: /var/lib/postgresql/data }] }
    - { name: cache, image: docker.io/library/redis, version: "` + cache + `", digest: "sha256:` + digestOf["cache"] + `" }
  variables:
    - { name: DB_PASSWORD, birth: generated, generator: password, length: 32 }` + extra + `
`,
	}
}

type modelUpdateBench struct {
	*testServer
	serviceID string
	units     map[string]string
}

// newModelUpdateBench installe nextcloud@4 sous le nom « files », met son unité
// « cache » en hold, le déploie (l'agent dit l'ordre réussi), puis range la
// version 5 au catalogue.
func newModelUpdateBench(t *testing.T) modelUpdateBench {
	t.Helper()
	ts := newTestServer(t)
	_, session := deploySetupSession(t, ts, "observe,docker.deploy,docker.update")
	ts.seedAssistantModel(t, cloudModel(4))
	installed := ts.mustInstall(t, installRequest{Model: "nextcloud", MachineID: remoteID, Project: "acme", Name: "files"})
	bench := modelUpdateBench{testServer: ts, serviceID: installed.Service.ID, units: map[string]string{}}
	for _, name := range []string{"app", "db", "cache"} {
		bench.units[name] = ts.unitIDOf(t, bench.serviceID, name)
	}
	if got := callAPI(ts.Server, http.MethodPut, "/api/directory/units/"+bench.units["cache"]+"/update-policy", unitPolicyRequest{Policy: "hold"}); got.Code != http.StatusNoContent {
		t.Fatalf("hold: %d %s", got.Code, got.Body.String())
	}
	sent := callAPI(ts.Server, http.MethodPost, "/api/directory/services/"+bench.serviceID+"/actions/deploy", map[string]any{})
	if sent.Code != http.StatusCreated {
		t.Fatalf("deploy: %d %s", sent.Code, sent.Body.String())
	}
	var run actionRunJSON
	decodeAPI(t, sent, &run)
	finished := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: run.ID, State: agentwire.ActionSucceeded}}}
	if got := ts.agentPost(session.Token, "/agent/signal", agentwire.SignalRequest{Actions: &finished}); got.Code != http.StatusNoContent {
		t.Fatalf("deploy result: %d %s", got.Code, got.Body.String())
	}
	ts.seedAssistantModel(t, cloudModel(5))
	return bench
}

func (b modelUpdateBench) path(suffix string) string {
	return "/api/directory/services/" + b.serviceID + suffix
}

func (b modelUpdateBench) plan(t *testing.T) modelUpdateJSON {
	t.Helper()
	got := callAPI(b.Server, http.MethodGet, b.path("/model-update"), nil)
	if got.Code != http.StatusOK {
		t.Fatalf("model-update: %d %s", got.Code, got.Body.String())
	}
	var plan modelUpdateJSON
	decodeAPI(t, got, &plan)
	return plan
}

func (b modelUpdateBench) version(t *testing.T, unit string) string {
	t.Helper()
	return b.versionOf(t, b.units[unit])
}

// R-D6-8 : un service de nextcloud@4, un modèle @5 qui change deux images, une
// variable et une unité en hold. Seules les deux images hors hold changent ;
// le diff montre le reste sans l'appliquer ; la réponse nomme l'unité sautée.
func TestR_D6_8_AModelUpdateDeploysTheImagesAndShowsTheRest(t *testing.T) {
	bench := newModelUpdateBench(t)
	ordersBefore := bench.updateOrders(t)

	plan := bench.plan(t)
	if !plan.Available || plan.From != 4 || plan.To != 5 || len(plan.Images) != 2 {
		t.Fatalf("plan %+v: want available, 4 -> 5, two images", plan)
	}
	if plan.Images[0].Unit != "app" || plan.Images[1].Unit != "db" {
		t.Errorf("images %+v: want app then db", plan.Images)
	}
	if len(plan.Skipped) != 1 || plan.Skipped[0] != "cache" {
		t.Errorf("skipped %v: want the hold unit cache", plan.Skipped)
	}
	// Le reste : la variable et l'image de l'unité sautée, jamais les images déployées.
	if !strings.Contains(plan.After, "ADMIN_TOKEN") || strings.Contains(plan.Before, "ADMIN_TOKEN") {
		t.Errorf("the new variable must show only on the after side:\n%s\n---\n%s", plan.Before, plan.After)
	}
	if !strings.Contains(plan.After, "7.4.2") || !strings.Contains(plan.Before, "7.4.1") {
		t.Errorf("the image of the skipped unit is part of the rest:\n%s\n---\n%s", plan.Before, plan.After)
	}
	if strings.Contains(plan.After, "30.0.5") || strings.Contains(plan.After, "16.5") {
		t.Errorf("a deployed image is not part of the rest:\n%s", plan.After)
	}

	applied := callAPI(bench.Server, http.MethodPost, bench.path("/actions/update-model"), map[string]any{"version": 5})
	if applied.Code != http.StatusCreated {
		t.Fatalf("update-model: %d %s", applied.Code, applied.Body.String())
	}
	var reply modelUpdateAppliedJSON
	decodeAPI(t, applied, &reply)
	if len(reply.Skipped) != 1 || reply.Skipped[0] != "cache" || !reply.Rest {
		t.Errorf("reply %+v: want the skipped unit named and a rest to carry by hand", reply)
	}
	if got := bench.version(t, "app"); got != "30.0.5" {
		t.Errorf("app version %q, want 30.0.5", got)
	}
	if got := bench.version(t, "db"); got != "16.5" {
		t.Errorf("db version %q, want 16.5", got)
	}
	if got := bench.version(t, "cache"); got != "7.4.1" {
		t.Errorf("the hold unit moved to %q", got)
	}
	if got := bench.updateOrders(t) - ordersBefore; got != 1 {
		t.Errorf("%d redeploy orders, want exactly one (the DeployImages path)", got)
	}
	service, err := bench.db.GetDeclaredService(context.Background(), bench.serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(service.Variables) != 1 || service.Model.Version != 4 {
		t.Errorf("variables %+v, model version %d: the rest is applied by hand, nothing else is written", service.Variables, service.Model.Version)
	}

	// Les images sont passées : il ne reste que la variable et l'unité sautée.
	if after := bench.plan(t); len(after.Images) != 0 || len(after.Skipped) != 1 || after.Before == after.After {
		t.Errorf("plan after the apply %+v: want no image, the skipped unit, the rest", after)
	}
}

// Une demande qui ne porte pas la version vue, ou qui n'a plus d'image à
// déployer, est refusée sans rien écrire.
func TestR_D6_8_AStaleOrEmptyUpdateIsRefusedWithoutWriting(t *testing.T) {
	bench := newModelUpdateBench(t)
	ordersBefore := bench.updateOrders(t)

	if got := callAPI(bench.Server, http.MethodPost, bench.path("/actions/update-model"), map[string]any{"version": 4}); got.Code != http.StatusConflict || errorCode(t, got) != "catalog.model_changed" {
		t.Errorf("stale version: %d %s, want 409 catalog.model_changed", got.Code, got.Body.String())
	}
	if got := callAPI(bench.Server, http.MethodPost, bench.path("/actions/update-model"), map[string]any{"version": 5, "force": true}); got.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d %s, want 400", got.Code, got.Body.String())
	}
	if got := bench.version(t, "app"); got != "30.0.4" || bench.updateOrders(t) != ordersBefore {
		t.Errorf("a refused update wrote: app %q, %d orders", got, bench.updateOrders(t)-ordersBefore)
	}

	if got := callAPI(bench.Server, http.MethodPost, bench.path("/actions/update-model"), map[string]any{"version": 5}); got.Code != http.StatusCreated {
		t.Fatalf("update-model: %d %s", got.Code, got.Body.String())
	}
	if got := callAPI(bench.Server, http.MethodPost, bench.path("/actions/update-model"), map[string]any{"version": 5}); got.Code != http.StatusConflict || errorCode(t, got) != "catalog.model_update_nothing" {
		t.Errorf("second apply: %d %s, want 409 catalog.model_update_nothing", got.Code, got.Body.String())
	}
}

// Un service qui ne vient d'aucun modèle n'a pas de mise à jour à montrer.
func TestR_D6_8_AServiceWithoutModelHasNoUpdate(t *testing.T) {
	server := newTestServer(t)
	serviceID, _ := deploySetupSession(t, server, "observe,docker.deploy,docker.update")
	got := callAPI(server.Server, http.MethodGet, "/api/directory/services/"+serviceID+"/model-update", nil)
	var plan modelUpdateJSON
	decodeAPI(t, got, &plan)
	if got.Code != http.StatusOK || plan.Available {
		t.Errorf("%d %+v: want 200 and nothing available", got.Code, plan)
	}
}

// Un modèle plus récent qui ne change rien au service n'a rien à montrer : la
// différence ne compte ni le nom, ni la politique, ni les défauts.
func TestR_D6_8_ANewerModelThatChangesNothingShowsNothing(t *testing.T) {
	ts := newTestServer(t)
	deploySetupSession(t, ts, "observe,docker.deploy,docker.update")
	ts.seedAssistantModel(t, cloudModel(4))
	installed := ts.mustInstall(t, installRequest{Model: "nextcloud", MachineID: remoteID, Project: "acme", Name: "files"})
	same := cloudModel(4)
	same.Version = 5
	ts.seedAssistantModel(t, same)

	got := callAPI(ts.Server, http.MethodGet, "/api/directory/services/"+installed.Service.ID+"/model-update", nil)
	var plan modelUpdateJSON
	decodeAPI(t, got, &plan)
	if got.Code != http.StatusOK || plan.Available {
		t.Errorf("%d %+v: want nothing to show for an identical model", got.Code, plan)
	}
}

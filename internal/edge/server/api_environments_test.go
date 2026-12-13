package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
)

// environmentIn range le service de la banque dans l'environnement : il y est
// déclaré, géré, jamais déployé.
func (b moveBench) environmentIn(t *testing.T, environmentID string) {
	t.Helper()
	moved := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+b.serviceID+"/actions/move", moveRequest{EnvironmentID: &environmentID})
	if moved.Code != http.StatusOK {
		t.Fatalf("ranger : %d %s", moved.Code, moved.Body.String())
	}
	b.succeededDeploy(t, b.serviceID)
}

func (b moveBench) addEnvironment(t *testing.T, project, name string) environmentJSON {
	t.Helper()
	var created environmentJSON
	got := callAPI(b.Server, http.MethodPost, "/api/directory/projects/"+project+"/environments", environmentRequest{Name: name})
	if got.Code != http.StatusCreated {
		t.Fatalf("ajouter %s : %d %s", name, got.Code, got.Body.String())
	}
	decodeAPI(t, got, &created)
	return created
}

func (b moveBench) projectID(t *testing.T, name string) string {
	t.Helper()
	var projects projectsResponse
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/directory/projects", nil), &projects)
	for _, project := range projects.Projects {
		if project.Name == name {
			return project.ID
		}
	}
	t.Fatalf("pas de projet %s", name)
	return ""
}

// R-C2-10 par l'API : un environnement ajouté n'est jamais le principal ; le
// principal ne se retire pas (409, clé de la règle) ; un environnement dont un
// service a quitté « declared » non plus, avec la liste dans le plan, et rien
// n'est écrit ; un environnement non déployé part, et sa déclaration avec lui.
func TestR_C2_10_TheRoutesAddAndRemoveAnEnvironment(t *testing.T) {
	b := newMoveBench(t)
	project := b.projectID(t, "blog")
	staging := b.addEnvironment(t, project, "staging")
	if staging.Main || staging.Name != "staging" {
		t.Fatalf("environnement ajouté : %+v", staging)
	}
	for _, key := range []string{"environment.main_kept", "environment.has_started_services", "environment.name_taken"} {
		requireKeyInEveryCatalog(t, b.testServer, key)
	}

	main := callAPI(b.Server, http.MethodDelete, "/api/environments/"+b.environmentID, nil)
	if main.Code != http.StatusConflict || errorCode(t, main) != "environment.main_kept" {
		t.Fatalf("retirer le principal : %d %s", main.Code, main.Body.String())
	}
	taken := callAPI(b.Server, http.MethodPost, "/api/directory/projects/"+project+"/environments", environmentRequest{Name: "staging"})
	if errorCode(t, taken) != "environment.name_taken" {
		t.Fatalf("nom pris : %d %s", taken.Code, taken.Body.String())
	}
	invalid := callAPI(b.Server, http.MethodPost, "/api/directory/projects/"+project+"/environments", environmentRequest{Name: "pre-prod"})
	if invalid.Code != http.StatusUnprocessableEntity || errorCode(t, invalid) != "project.environment_name_invalid" {
		t.Fatalf("nom refusé : %d %s", invalid.Code, invalid.Body.String())
	}
	if got := callAPI(b.Server, http.MethodPost, "/api/directory/projects/prj_0000000000000000/environments", environmentRequest{Name: "staging"}); got.Code != http.StatusNotFound {
		t.Fatalf("projet inconnu : %d", got.Code)
	}

	b.environmentIn(t, staging.ID)
	if _, err := b.db.SetDeclaredServiceLife(context.Background(), b.serviceID, directory.LifeRunning); err != nil {
		t.Fatal(err)
	}
	var plan deletionPlanJSON
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/environments/"+staging.ID+"/delete-plan", nil), &plan)
	if !plan.Blocked || len(plan.Blockers) == 0 || plan.Blockers[0].Kind != "started_services" || plan.Blockers[0].Objects[0].ID != b.serviceID {
		t.Fatalf("plan : %+v", plan)
	}
	started := callAPI(b.Server, http.MethodDelete, "/api/environments/"+staging.ID, nil)
	if started.Code != http.StatusConflict || errorCode(t, started) != "environment.has_started_services" {
		t.Fatalf("retirer un environnement déployé : %d %s", started.Code, started.Body.String())
	}
	if got := callAPI(b.Server, http.MethodGet, "/api/directory/services/"+b.serviceID, nil); got.Code != http.StatusOK {
		t.Fatalf("le refus a écrit : %d", got.Code)
	}

	second := b.addEnvironment(t, project, "preprod")
	var empty deletionPlanJSON
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/environments/"+second.ID+"/delete-plan", nil), &empty)
	if empty.Blocked {
		t.Fatalf("plan d'un environnement vide : %+v", empty)
	}
	if got := callAPI(b.Server, http.MethodDelete, "/api/environments/"+second.ID, nil); got.Code >= 300 {
		t.Fatalf("retirer un environnement vide : %d %s", got.Code, got.Body.String())
	}
	if got := callAPI(b.Server, http.MethodDelete, "/api/environments/"+second.ID, nil); got.Code != http.StatusNotFound {
		t.Fatalf("retirer deux fois : %d", got.Code)
	}
}

// Un environnement non déployé part avec sa déclaration gérée.
func TestR_C2_10_AnUndeployedEnvironmentTakesItsDeclarationsWithIt(t *testing.T) {
	b := newMoveBench(t)
	staging := b.addEnvironment(t, b.projectID(t, "blog"), "staging")
	b.environmentIn(t, staging.ID)
	if got := callAPI(b.Server, http.MethodDelete, "/api/environments/"+staging.ID, nil); got.Code >= 300 {
		t.Fatalf("retirer : %d %s", got.Code, got.Body.String())
	}
	if got := callAPI(b.Server, http.MethodGet, "/api/directory/services/"+b.serviceID, nil); got.Code != http.StatusNotFound {
		t.Fatalf("la déclaration est restée : %d", got.Code)
	}
}

// Les verbes d'environnement : tout jeton limité est refusé (un environnement
// n'est porté par aucune machine) ; un jeton sans limite ajoute, et sa demande
// de retrait nomme l'environnement sans rien retirer ; un environnement du
// socle n'est à aucun jeton.
func TestEnvironmentVerbs_LimitedRefusedAndDeleteAsks(t *testing.T) {
	b := newMoveBench(t)
	project := b.projectID(t, "blog")
	staging := b.addEnvironment(t, project, "staging")
	verbs := []string{verb.CreateEnvironment, verb.DeleteEnvironment}
	limited := b.issue(t, "limité", verbs, apitoken.Reach{OnlyMachines: true, Machines: []string{remoteID}})
	requireOutOfScope(t, "environment.create", callBearerBody(b.Server, http.MethodPost, "/api/directory/projects/"+project+"/environments", limited, `{"name":"preprod"}`))
	requireOutOfScope(t, "environment.delete", callBearerBody(b.Server, http.MethodDelete, "/api/environments/"+staging.ID, limited, ""))

	full := b.issue(t, "plein", verbs, apitoken.Reach{})
	if got := callBearerBody(b.Server, http.MethodPost, "/api/directory/projects/"+project+"/environments", full, `{"name":"preprod"}`); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"reverse_with":"environment.delete"`) {
		t.Fatalf("environment.create : %d %s", got.Code, got.Body.String())
	}
	asked := callBearerBody(b.Server, http.MethodDelete, "/api/environments/"+staging.ID, full, "")
	if asked.Code != http.StatusAccepted {
		t.Fatalf("environment.delete : %d %s, want 202", asked.Code, asked.Body.String())
	}
	var requests verbRequestsResponse
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/verb-requests", nil), &requests)
	if len(requests.Requests) != 1 || requests.Requests[0].Verb != verb.DeleteEnvironment || requests.Requests[0].Object.Name != "staging" {
		t.Fatalf("demandes : %+v", requests.Requests)
	}
	if got := callAPI(b.Server, http.MethodGet, "/api/environments/"+staging.ID, nil); got.Code != http.StatusOK {
		t.Fatalf("une demande a retiré l'environnement : %d", got.Code)
	}
	unknown := callBearerBody(b.Server, http.MethodDelete, "/api/environments/env_0000000000000000", full, "")
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("environnement inconnu : %d %s", unknown.Code, unknown.Body.String())
	}

	var base projectJSON
	decodeAPI(t, callAPI(b.Server, http.MethodPost, "/api/directory/projects", projectRequest{Name: directory.BaseProjectName}), &base)
	requireProtected(t, "environment.create dans le socle", callBearerBody(b.Server, http.MethodPost, "/api/directory/projects/"+base.ID+"/environments", full, `{"name":"preprod"}`))
	requireProtected(t, "environment.delete du socle", callBearerBody(b.Server, http.MethodDelete, "/api/environments/"+base.Environments[0].ID, full, ""))
}

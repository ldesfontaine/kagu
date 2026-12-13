package server

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// PREP T08-04 : l'assistant en quatre champs (chemin 4), D6 rubrique 5 et
// critères 2 et 3 de la rubrique 8. Les tests jouent la route proposée
// POST /api/catalog/install (PREP-T08-04.md §3) sur un modèle d'essai rangé
// par seedAssistantModel : tant que T08-02 n'a pas de table, ils sautent par
// ce pont, pas par un oubli. Ils ne nomment aucune application dans du code
// de production (R-D6-10) : « wordpress » est une ligne de test.

// assistantBench : la machine distante a ses droits (docker.deploy), un
// projet « cloud » avec son service déjà rangé ; chaque test compte les
// différences.
func newAssistantBench(t *testing.T) *testServer {
	t.Helper()
	server := newTestServer(t)
	deploySetupSession(t, server, "observe,docker.deploy,docker.update")
	return server
}

// --- R-D6-7 : le projet, l'environnement, le dossier, le nom ---

// R-D6-7 (critère 3) : « acme » tapé dans « Projet » crée ce projet ; son
// seul environnement, le principal, est « production » quand on n'y touche
// pas. Le dossier est <projet>/<service>-<environnement>.
func TestR_D6_7_ATypedProjectNameCreatesThatProjectWithProductionAsItsMainEnvironment(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	before := ts.directoryCounts(t)

	installed := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme"})

	after := ts.directoryCounts(t)
	if after.projects != before.projects+1 || after.environments != before.environments+1 || after.services != before.services+1 {
		t.Fatalf("counts %+v -> %+v: want one project, one environment, one service more", before, after)
	}
	project, found := ts.projectNamed(t, "acme")
	if !found {
		t.Fatal("the project acme was not created")
	}
	main, _ := project.Main()
	if main.Name != "production" || len(project.Environments) != 1 {
		t.Errorf("environments %+v: want production alone, as the main one", project.Environments)
	}
	if !installed.Project.Created || !installed.Environment.Created || !installed.Environment.Main {
		t.Errorf("reply %+v: the project and its main environment are said created", installed)
	}
	service := ts.declaredService(t, installed.Service.ID)
	if service.EnvironmentID != main.ID || service.ProjectName != "acme" || service.Name != "wordpress" {
		t.Errorf("service %+v: want wordpress in acme/production", service)
	}
	if folder, placed := service.PlannedFolder(); !placed || folder != "acme/wordpress-production" || installed.Folder != folder {
		t.Errorf("folder %q (planned %q), reply %q: want acme/wordpress-production", service.Folder, folder, installed.Folder)
	}
}

// R-D6-6 : sans toucher aux champs, le projet porte le nom du modèle et
// l'environnement est « production ».
func TestR_D6_7_WithoutTouchingTheFieldsTheProjectIsNamedLikeTheModel(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())

	installed := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID})

	if installed.Project.Name != "wordpress" || installed.Environment.Name != "production" || !installed.Environment.Main {
		t.Fatalf("reply %+v: want project wordpress, environment production", installed)
	}
}

// R-D6-7 : un projet qui existe, choisi : aucun projet créé, le service entre
// dans son environnement principal.
func TestR_D6_7_AnExistingProjectIsChosenAndNoProjectIsCreated(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	existing, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "client-b"})
	if err != nil {
		t.Fatal(err)
	}
	before := ts.directoryCounts(t)

	installed := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "client-b"})

	after := ts.directoryCounts(t)
	if after.projects != before.projects || after.environments != before.environments || after.services != before.services+1 {
		t.Fatalf("counts %+v -> %+v: want the service alone", before, after)
	}
	if installed.Project.Created || installed.Environment.Created || installed.Project.ID != existing.ID {
		t.Errorf("reply %+v: the project and its environment already existed", installed)
	}
	if service := ts.declaredService(t, installed.Service.ID); service.EnvironmentID != existing.Environments[0].ID {
		t.Errorf("environment %q, want the main one of client-b %q", service.EnvironmentID, existing.Environments[0].ID)
	}
}

// R-D6-7 (critère 3) : « preprod » tapé dans « Environnement » d'un projet
// qui existe crée cet environnement (un de plus, non principal) ; le dossier
// est <projet>/<service>-preprod ; aucun projet n'est créé.
func TestR_D6_7_ANewEnvironmentNameInAnExistingProjectCreatesThatEnvironment(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	if _, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "acme"}); err != nil {
		t.Fatal(err)
	}
	before := ts.directoryCounts(t)

	installed := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme", Environment: "preprod"})

	after := ts.directoryCounts(t)
	if after.projects != before.projects || after.environments != before.environments+1 || after.services != before.services+1 {
		t.Fatalf("counts %+v -> %+v: want one environment and one service more", before, after)
	}
	if installed.Environment.Name != "preprod" || installed.Environment.Main || !installed.Environment.Created || installed.Project.Created {
		t.Errorf("reply %+v: preprod is created, not principal, in a project that already was", installed)
	}
	service := ts.declaredService(t, installed.Service.ID)
	if folder, _ := service.PlannedFolder(); folder != "acme/wordpress-preprod" || installed.Folder != "acme/wordpress-preprod" {
		t.Errorf("folder %q, reply %q: want acme/wordpress-preprod", folder, installed.Folder)
	}
	project, _ := ts.projectNamed(t, "acme")
	if main, _ := project.Main(); main.Name != "production" {
		t.Errorf("the main environment moved to %q", main.Name)
	}
}

// R-D6-7 : hors de l'environnement principal, l'adresse proposée prend
// -<environnement> et demande d'office à ne pas être indexée ; le formulaire
// le montre (« Ne pas indexer » cochée) : c'est le serveur qui le dit, le
// front ne le déduit pas (une règle, un côté).
func TestR_D6_7_APreprodAddressTakesTheEnvironmentAndAsksNotToBeIndexed(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	ts.setBaseDomain(t, remoteID, "apps.exemple.fr")
	if _, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "acme"}); err != nil {
		t.Fatal(err)
	}

	form := ts.assistantForm(t, "wordpress", url.Values{"machine": {remoteID}, "project": {"acme"}, "environment": {"preprod"}})
	if !strings.Contains(form.Address.Value, "-preprod") || !form.Address.NoIndex {
		t.Errorf("form address %+v: want a -preprod address that asks not to be indexed", form.Address)
	}
	production := ts.assistantForm(t, "wordpress", url.Values{"machine": {remoteID}, "project": {"acme"}, "environment": {"production"}})
	if strings.Contains(production.Address.Value, "-production") || production.Address.NoIndex {
		t.Errorf("production address %+v: the main environment adds nothing and stays indexable", production.Address)
	}

	installed := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme", Environment: "preprod"})
	if installed.Address != form.Address.Value || !installed.NoIndex {
		t.Errorf("install %q no_index=%v, the form said %+v: one rule, one side", installed.Address, installed.NoIndex, form.Address)
	}
}

// R-D6-7 : un projet neuf avec un nom d'environnement tapé : ce nom est celui
// de son seul environnement, le principal.
func TestR_D6_7_ANewProjectWithATypedEnvironmentMakesItsOnlyMainEnvironment(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())

	installed := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme", Environment: "preprod"})

	project, _ := ts.projectNamed(t, "acme")
	main, _ := project.Main()
	if len(project.Environments) != 1 || main.Name != "preprod" || !installed.Environment.Main {
		t.Errorf("environments %+v: want preprod alone and principal", project.Environments)
	}
}

// R-D6-7 (critère 3) : deux projets installent chacun leur WordPress sur la
// même machine sans se gêner : mêmes noms de service, dossiers distincts.
func TestR_D6_7_TwoProjectsEachHaveTheirWordpressOnOneMachine(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())

	first := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme"})
	second := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "client-b"})

	if first.Service.Name != "wordpress" || second.Service.Name != "wordpress" {
		t.Fatalf("names %q and %q: a name taken in another project is not a name taken", first.Service.Name, second.Service.Name)
	}
	if first.Folder != "acme/wordpress-production" || second.Folder != "client-b/wordpress-production" {
		t.Errorf("folders %q and %q", first.Folder, second.Folder)
	}
	a, b := ts.declaredService(t, first.Service.ID), ts.declaredService(t, second.Service.ID)
	if a.MachineID != b.MachineID || a.ComposeProject == b.ComposeProject {
		t.Errorf("compose projects %q and %q on %q and %q: two stacks, one machine", a.ComposeProject, b.ComposeProject, a.MachineID, b.MachineID)
	}
}

// D6 §5 : le nom du service est celui du modèle ; pris dans l'environnement
// sur cette machine (R-OBJ-6), il devient « -2 », puis « -3 ».
func TestR_D6_7_ASecondInstallInTheSameEnvironmentIsNamedTwo(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())

	first := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme"})
	second := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme"})
	third := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme"})

	if first.Service.Name != "wordpress" || second.Service.Name != "wordpress-2" || third.Service.Name != "wordpress-3" {
		t.Fatalf("names %q %q %q, want wordpress, wordpress-2, wordpress-3", first.Service.Name, second.Service.Name, third.Service.Name)
	}
	if second.Folder != "acme/wordpress-2-production" {
		t.Errorf("folder %q: the dash that splits service and environment is the last one", second.Folder)
	}
	if second.Project.Created || second.Environment.Created {
		t.Errorf("reply %+v: the second install writes into what the first made", second)
	}
}

// Deux installations du même modèle, au même instant : aucune ne reçoit un
// 500 pour un nom pris, et les noms sont deux (D6 §6).
func TestR_D6_7_TwoInstallsAtTheSameTimeGetTwoNames(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())

	const parallel = 6
	names := make(chan string, parallel)
	var wait sync.WaitGroup
	for range parallel {
		wait.Add(1)
		go func() {
			defer wait.Done()
			installed, code, body := ts.installAsOperator(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme"})
			if installed == nil {
				t.Errorf("install: %d %s", code, body)
				return
			}
			names <- installed.Service.Name
		}()
	}
	wait.Wait()
	close(names)
	seen := map[string]bool{}
	for name := range names {
		if seen[name] {
			t.Errorf("the name %q was given twice", name)
		}
		seen[name] = true
	}
	if len(seen) != parallel {
		t.Errorf("names %v: want %d different ones", seen, parallel)
	}
}

// R-D6-7 : un outil d'infra est rangé dans « socle », sans les deux champs.
// Une personne qui tape un projet pour lui n'obtient pas un projet « acme »
// pour un outil d'infra : il est rangé dans socle, ou refusé (P5), jamais
// ailleurs, et aucun projet n'est créé à côté.
func TestR_D6_7_AnInfraModelIsRangedInSocleAndNeverInTheTypedProject(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, infraModel())
	before := ts.directoryCounts(t)

	installed, code, body := ts.installAsOperator(t, installRequest{Model: "authelia", MachineID: remoteID, Project: "acme"})

	if installed == nil {
		if code < 400 || code >= 500 || ts.directoryCounts(t) != before {
			t.Fatalf("refusal %d %s: nothing is written, and the code is a refusal", code, body)
		}
		return
	}
	if installed.Project.Name != directory.BaseProjectName {
		t.Errorf("project %q: an infra tool lives in %s", installed.Project.Name, directory.BaseProjectName)
	}
	if _, found := ts.projectNamed(t, "acme"); found {
		t.Error("the typed project was created for an infra tool")
	}
}

// Piège du ticket (et D6 §5 « Le projet ») : une seule transaction. Une
// coupure entre le projet et le service ne laisse pas un projet vide. Un
// déclencheur SQLite fait échouer l'écriture des unités, qui vient après le
// projet, son environnement et la ligne du service : rien ne doit rester.
func TestR_D6_7_TheInstallIsOneTransactionAndAFailureLeavesNoEmptyProject(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	before := ts.directoryCounts(t)
	auditBefore := ts.latestAuditID(t)
	ts.execSQL(t, `CREATE TRIGGER assistant_fault BEFORE INSERT ON service_units BEGIN SELECT RAISE(ABORT, 'fault injected by the test'); END`)

	got := callAPI(ts.Server, http.MethodPost, assistantInstallPath, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme", Environment: "preprod"})

	if got.Code < 400 {
		t.Fatalf("the install answered %d with its units refused", got.Code)
	}
	if after := ts.directoryCounts(t); after != before {
		t.Fatalf("counts %+v -> %+v: a failed install left something (an empty project?)", before, after)
	}
	if _, found := ts.projectNamed(t, "acme"); found {
		t.Error("the project acme stayed")
	}
	for _, event := range ts.auditSince(t, auditBefore) {
		if event.Action == audit.ProjectCreate || event.Action == audit.ServiceCreate || event.Action == audit.Action("catalog.install") {
			t.Errorf("audit %q written for an install that did not happen", event.Action)
		}
	}
}

// Le modèle, la machine, les noms : ce qui ne se juge pas n'écrit rien. Un
// refus est un 4xx, jamais un 5xx, et l'annuaire ne bouge pas.
func TestR_D6_7_WhatCannotBeJudgedWritesNothing(t *testing.T) {
	ts := newAssistantBench(t)
	model := ts.seedAssistantModel(t, wordpressModel())
	before := ts.directoryCounts(t)
	cases := map[string]installRequest{
		"an unknown model":           {Model: "inconnu", MachineID: remoteID},
		"a hostile model name":       {Model: "../../etc/passwd", MachineID: remoteID},
		"an unknown machine":         {Model: "wordpress", MachineID: "m_inconnue"},
		"a model that changed":       {Model: "wordpress", MachineID: remoteID, ModelDigest: "sha256:" + hex64("9")},
		"a capital in the project":   {Model: "wordpress", MachineID: remoteID, Project: "Acme"},
		"a space in the project":     {Model: "wordpress", MachineID: remoteID, Project: "a b"},
		"a path in the project":      {Model: "wordpress", MachineID: remoteID, Project: "../acme"},
		"a project too long":         {Model: "wordpress", MachineID: remoteID, Project: strings.Repeat("a", 25)},
		"a dash in the environment":  {Model: "wordpress", MachineID: remoteID, Project: "acme", Environment: "pre-prod"},
		"a capital in the env":       {Model: "wordpress", MachineID: remoteID, Project: "acme", Environment: "Preprod"},
		"an underscore in the name":  {Model: "wordpress", MachineID: remoteID, Name: "word_press"},
		"a path in the name":         {Model: "wordpress", MachineID: remoteID, Name: "../x"},
		"a name that makes no dir":   {Model: "wordpress", MachineID: remoteID, Project: "acme", Name: strings.Repeat("n", 80)},
		"a model digest of nothing":  {Model: "wordpress", MachineID: remoteID, ModelDigest: "latest"},
		"a secret nobody declared":   {Model: "wordpress", MachineID: remoteID, Secrets: map[string]string{"NOT_DECLARED": "x"}},
		"a value for a drawn secret": {Model: "wordpress", MachineID: remoteID, Secrets: map[string]string{"MARIADB_PASSWORD": "chosen-by-hand"}},
	}
	for label, request := range cases {
		if request.ModelDigest == "" && label != "an unknown model" {
			request.ModelDigest = model.Digest
		}
		got := callAPI(ts.Server, http.MethodPost, assistantInstallPath, request)
		if got.Code < 400 || got.Code >= 500 {
			t.Errorf("%s: %d %s, want a 4xx refusal", label, got.Code, got.Body.String())
		}
		if after := ts.directoryCounts(t); after != before {
			t.Errorf("%s: counts %+v -> %+v, nothing may be written", label, before, after)
		}
	}
}

// Un champ de plus dans le corps : refusé (le corps est strict, comme celui
// de toute déclaration), et rien n'est écrit.
func TestR_D6_7_AnUnknownFieldInTheBodyIsRefused(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	before := ts.directoryCounts(t)

	for _, body := range []string{
		`{"model":"wordpress","machine_id":"` + remoteID + `","privileged":true}`,
		`{"model":"wordpress","machine_id":"` + remoteID + `","folder":"/etc"}`,
		`{"model":"wordpress","machine_id":"` + remoteID + `","units":[{"name":"x","image":"evil"}]}`,
		`not json`,
	} {
		got := callRawOperator(ts, http.MethodPost, assistantInstallPath, body)
		if got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", body, got.Code, got.Body.String())
		}
	}
	if after := ts.directoryCounts(t); after != before {
		t.Fatalf("counts %+v -> %+v", before, after)
	}
}

// execSQL écrit dans la base du banc par une seconde connexion, comme
// testkit.DumpDatabase la lit : pour poser un déclencheur d'essai.
func (ts *testServer) execSQL(t *testing.T, statement string) {
	t.Helper()
	path := filepath.Join(ts.state.Name(), brand.DatabaseFile)
	writer, err := sql.Open("sqlite", "file:"+path+"?"+url.Values{"_pragma": {"busy_timeout(5000)"}}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Exec(statement); err != nil {
		t.Fatal(err)
	}
}

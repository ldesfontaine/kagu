package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T08-10 : le modèle officiel de WordPress, lu tel qu'il est au dépôt
// (catalog/wordpress), installé par l'assistant de T08-04 et rendu comme un
// déploiement le rend. Aucun test ne réécrit le modèle : il se lit et se juge.

const (
	wordpressDir       = "catalog/wordpress"
	wordpressAdminName = "WORDPRESS_ADMIN_PASSWORD"
	// wordpressAdminWitness est un mot de passe témoin, qu'aucune autre donnée
	// du test ne porte.
	wordpressAdminWitness = "TEMOIN-t0810-le-mot-de-passe-part-et-s-oublie" // gitleaks:allow
)

var pinnedWordpressDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func readWordpressModel(t *testing.T) manifest.Model {
	t.Helper()
	model, problems, err := manifest.ReadModel(filepath.Join(moduleRoot(), wordpressDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) > 0 {
		t.Fatalf("the reader refuses the WordPress model: %+v", problems)
	}
	return model
}

// seedOfficialWordpress range le modèle du dépôt, octet pour octet, dans
// catalog_models.
func (ts *testServer) seedOfficialWordpress(t *testing.T) manifest.Model {
	t.Helper()
	model := readWordpressModel(t)
	file, err := os.ReadFile(filepath.Join(moduleRoot(), wordpressDir, manifest.ModelFile))
	if err != nil {
		t.Fatal(err)
	}
	ts.seedAssistantModel(t, assistantModel{
		Name: model.Name, Version: model.Version, Title: model.Title,
		Category: string(model.Category), Nature: string(model.Nature), File: string(file),
	})
	return model
}

// wordpressSecrets : le seul mot de passe qu'on tape (R-D6-14 a).
func wordpressSecrets() map[string]string {
	return map[string]string{wordpressAdminName: wordpressAdminWitness}
}

// Test du modèle, lecture : le lecteur l'accepte sans un refus ; il dit ce que
// D6 §5 écrit (web, deux unités dont une base reconnue) ; son icône est celle
// que R-D6-15 admet et sa ligne est dans NOTICE.md.
func TestCatalogWordpress_IsReadWithoutRefusal(t *testing.T) {
	model := readWordpressModel(t)
	if model.Name != "wordpress" || model.Category != directory.CategoryWeb || model.Nature != directory.NatureApplication {
		t.Errorf("header %q %q %q: want wordpress, web, application", model.Name, model.Category, model.Nature)
	}
	if model.FirstAccountOpen {
		t.Error("the model offers the first account to whoever opens its address (R-D6-14 b): it must be born installed")
	}
	units := model.Service.Units
	if len(units) != 2 || units[0].Name != "db" || units[1].Name != "wordpress" {
		t.Fatalf("units %+v: want db and wordpress", units)
	}
	if engine := agentwire.DatabaseEngine(units[0].Image); engine != "mariadb" {
		t.Errorf("the db unit is recognised as %q, want mariadb", engine)
	}
	if engine := agentwire.DatabaseEngine(units[1].Image); engine != "" {
		t.Errorf("the application unit is recognised as the database %q", engine)
	}
}

func TestCatalogWordpress_TheIconIsTheOfficialOneAndItsSourceIsNoted(t *testing.T) {
	icon, err := os.ReadFile(filepath.Join(moduleRoot(), wordpressDir, "icon.png"))
	if err != nil {
		t.Fatal(err)
	}
	if len(icon) > 64<<10 || http.DetectContentType(icon) != "image/png" {
		t.Errorf("icon: %d bytes, %s: want a PNG of 64 KiB at most (R-D6-15)", len(icon), http.DetectContentType(icon))
	}
	notice, err := os.ReadFile(filepath.Join(moduleRoot(), "catalog", "NOTICE.md"))
	if err != nil {
		t.Fatal(err)
	}
	var line string
	for _, candidate := range strings.Split(string(notice), "\n") {
		if strings.HasPrefix(candidate, "| WordPress ") {
			line = candidate
		}
	}
	if !strings.Contains(line, "https://") || !strings.Contains(line, "wordpress") {
		t.Errorf("NOTICE.md line %q: want the model, an https source and the charter", line)
	}
}

// R-D6-5 : chaque image est épinglée par version et par empreinte ; aucune
// n'est « latest », ni au modèle, ni dans le compose rendu.
func TestR_D6_5_EveryImageOfTheWordpressModelIsPinnedByVersionAndDigest(t *testing.T) {
	model := readWordpressModel(t)
	for _, unit := range model.Service.Units {
		if unit.Version == "" || strings.EqualFold(unit.Version, "latest") {
			t.Errorf("unit %s: version %q is not a pinned version", unit.Name, unit.Version)
		}
		if !pinnedWordpressDigest.MatchString(unit.Digest) {
			t.Errorf("unit %s: digest %q is not a sha256 digest", unit.Name, unit.Digest)
		}
	}

	ts := newAssistantBench(t)
	ts.seedOfficialWordpress(t)
	installed := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Secrets: wordpressSecrets()})
	compose, _, err := deploy.Render(ts.declaredService(t, installed.Service.ID), "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(compose), "latest") {
		t.Errorf("the rendered compose names latest:\n%s", compose)
	}
	for _, unit := range model.Service.Units {
		if want := unit.Image + ":" + unit.Version + "@" + unit.Digest; !strings.Contains(string(compose), want) {
			t.Errorf("the rendered compose does not pin %s:\n%s", want, compose)
		}
	}
}

// R-D3-3 : une seule variable tirée, avec son alias ; l'ordre de déploiement
// demande à l'agent de la tirer sous les deux noms (l'agent l'écrit sous les
// deux : TestR_D3_3_TheWordpressSecretIsDrawnOnceUnderBothNames, dans agent).
func TestR_D3_3_TheWordpressModelAsksOneSecretUnderTwoNames(t *testing.T) {
	model := readWordpressModel(t)
	var generated []directory.Variable
	for _, variable := range model.Service.Variables {
		if variable.Birth == directory.BirthGenerated {
			generated = append(generated, variable)
		}
	}
	if len(generated) != 1 || generated[0].Name != "WORDPRESS_DB_PASSWORD" || !slices.Equal(generated[0].Aliases, []string{"MARIADB_PASSWORD"}) {
		t.Fatalf("generated variables %+v: want WORDPRESS_DB_PASSWORD alone, with the alias MARIADB_PASSWORD", generated)
	}
	for _, name := range []string{"WORDPRESS_DB_PASSWORD", "MARIADB_PASSWORD"} {
		for _, unit := range model.Service.Units {
			if _, clash := unit.Env[name]; clash {
				t.Errorf("unit %s writes %s in env: the secret is in the .env only (R-D3-6)", unit.Name, name)
			}
		}
	}

	ts := newAssistantBench(t)
	ts.seedOfficialWordpress(t)
	installed := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Secrets: wordpressSecrets()})
	sent := callAPI(ts.Server, http.MethodPost, "/api/directory/services/"+installed.Service.ID+"/actions/deploy", map[string]any{
		"variables": map[string]string{wordpressAdminName: wordpressAdminWitness},
	})
	if sent.Code != http.StatusCreated {
		t.Fatalf("deploy: %d %s", sent.Code, sent.Body.String())
	}
	var run actionRunJSON
	decodeAPI(t, sent, &run)
	runs := callAPI(ts.Server, http.MethodGet, "/api/actions", nil)
	for _, body := range []string{sent.Body.String(), runs.Body.String()} {
		if strings.Contains(body, wordpressAdminWitness) {
			t.Fatalf("the admin password leaves with the order's description: %s", body)
		}
	}
	var params struct {
		EnvChange *agentwire.EnvChange `json:"env_change"`
	}
	if err := json.Unmarshal(run.Params, &params); err != nil || params.EnvChange == nil {
		t.Fatalf("params %s: %v", run.Params, err)
	}
	want := []agentwire.GeneratedVariable{{Name: "WORDPRESS_DB_PASSWORD", Aliases: []string{"MARIADB_PASSWORD"}, Generator: "password", Length: 32}}
	if !slices.EqualFunc(params.EnvChange.Generate, want, func(a, b agentwire.GeneratedVariable) bool {
		return a.Name == b.Name && slices.Equal(a.Aliases, b.Aliases) && a.Generator == b.Generator && a.Length == b.Length
	}) {
		t.Errorf("env_change.generate = %+v, want %+v", params.EnvChange.Generate, want)
	}
}

// R-D6-14 (a), R-D2-15 : WordPress naît installé, par la commande de premier
// démarrage : ni un pre_deploy (il tourne avant « up », la base n'est pas là),
// ni une unité qui s'arrête (relancée sans fin).
func TestR_D6_14_WordpressIsInstalledByTheFirstStartCommand(t *testing.T) {
	model := readWordpressModel(t)
	first := model.Service.FirstStart
	if first == nil || first.Unit != "wordpress" || len(first.Command) == 0 {
		t.Fatalf("first_start %+v: want a command in the wordpress unit", first)
	}
	for _, unit := range model.Service.Units {
		if len(unit.PreDeploy) > 0 {
			t.Errorf("unit %s has a pre_deploy: the database is not there before « up »", unit.Name)
		}
	}
	if len(model.Service.Units) != 2 {
		t.Errorf("%d units: an installing unit that stops would be restarted for ever", len(model.Service.Units))
	}
	// Le mot de passe d'administration est le seul secret saisi, obligatoire ;
	// il ne figure dans aucun argument de la commande.
	var typed []directory.Variable
	for _, variable := range model.Service.Variables {
		if variable.Birth == directory.BirthTyped {
			typed = append(typed, variable)
		}
	}
	if len(typed) != 1 || typed[0].Name != wordpressAdminName || !typed[0].Required {
		t.Fatalf("typed variables %+v: want %s alone, required", typed, wordpressAdminName)
	}
	if strings.Contains(strings.Join(first.Command, " "), wordpressAdminName) {
		t.Errorf("the command line names the password: %v", first.Command)
	}
}

// R-D6-14 (a), négatif : sans mot de passe d'administration, ou avec un blanc,
// rien n'est installé ; la valeur saisie n'est dans aucune réponse.
func TestR_D6_14_WordpressIsNotInstalledWithoutItsAdminPassword(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedOfficialWordpress(t)
	before := ts.directoryCounts(t)
	for name, secrets := range map[string]map[string]string{
		"absent": nil,
		"vide":   {wordpressAdminName: ""},
		"blanc":  {wordpressAdminName: "   "},
		"autre":  {"WORDPRESS_DB_PASSWORD": wordpressAdminWitness},
	} {
		got := callAPI(ts.Server, http.MethodPost, assistantInstallPath, installRequest{Model: "wordpress", MachineID: remoteID, Secrets: secrets})
		if got.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s, want 422", name, got.Code, got.Body.String())
		}
		if strings.Contains(got.Body.String(), wordpressAdminWitness) {
			t.Errorf("%s: the refusal echoes the value: %s", name, got.Body.String())
		}
	}
	if after := ts.directoryCounts(t); after != before {
		t.Errorf("counts %+v -> %+v: a refused install writes nothing", before, after)
	}
}

// Critère 3 de la rubrique 8 : le modèle sert à jouer le cas pour de vrai,
// WordPress dans « acme » en « preprod », puis un autre projet à côté, sur la
// même machine : deux piles, deux dossiers, aucun nom partagé.
func TestCatalogWordpress_AcmePreprodAndAnotherProjectSitSideBySide(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedOfficialWordpress(t)
	ts.setBaseDomain(t, remoteID, "apps.exemple.fr")
	// « preprod » n'est pas l'environnement principal : le projet existe déjà.
	if _, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "acme"}); err != nil {
		t.Fatal(err)
	}

	first := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme", Environment: "preprod", Secrets: wordpressSecrets()})
	second := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "client-b", Secrets: wordpressSecrets()})

	if first.Folder != "acme/wordpress-preprod" || second.Folder != "client-b/wordpress-production" {
		t.Errorf("folders %q and %q", first.Folder, second.Folder)
	}
	a, b := ts.declaredService(t, first.Service.ID), ts.declaredService(t, second.Service.ID)
	if a.ComposeProject == b.ComposeProject || a.Name != "wordpress" || b.Name != "wordpress" {
		t.Errorf("compose projects %q and %q, names %q and %q: two stacks, one name", a.ComposeProject, b.ComposeProject, a.Name, b.Name)
	}
	if a.FirstStart == nil || b.FirstStart == nil {
		t.Errorf("first_start %+v and %+v: both are installed by their own command", a.FirstStart, b.FirstStart)
	}
	if !first.NoIndex || second.NoIndex {
		t.Errorf("no_index %v and %v: only the preprod asks not to be indexed (R-D5-20)", first.NoIndex, second.NoIndex)
	}
}

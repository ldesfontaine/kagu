package manifest

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// Les tests de T08-01 (PREP-T08-01.md §5) : lire un modèle comme un fragment
// d'apply. Ils n'emploient que des clés d'unité que le lecteur d'apply sait
// lire aujourd'hui ; `env`, `expose`, `health`, `data` (T06-08, T06-10) et
// `variables`, `addresses` (D3, D5) s'y ajouteront avec leurs tickets (P5).

const digestWitness = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// modelWitness est le modèle témoin : tout ce que les tests refusent en est
// une variante d'une ligne.
const modelWitness = `model: 1
name: demo
version: 2
title: Demo
summary: Un modèle d'essai.
category: security
nature: application
needs: { memory: 128M, disk: 1G }
service:
  units:
    - name: app
      image: docker.io/example/demo
      version: "1.32.7"
      digest: ` + digestWitness + `
      ports: ["8080:80"]
      updates: watch
`

// appliedByHand est le même service, écrit à la main dans un fichier d'apply
// v2, tel que `apply --model … --machine app-1 --name wiki` doit le déclarer
// (P3 : origin et compose_project sont posés par la déclaration).
const appliedByHand = `version: 2
machines:
  - name: app-1
projects:
  - name: demo
    environments:
      - name: production
        services:
          - machine: app-1
            name: wiki
            nature: application
            category: security
            origin: compose
            compose_project: wiki
            units:
              - name: app
                image: docker.io/example/demo
                version: "1.32.7"
                digest: ` + digestWitness + `
                ports: ["8080:80"]
                updates: watch
`

// readModel lit le dossier d'un modèle ; un dossier illisible est une
// faute du test.
func readModel(t *testing.T, dir string) (Model, []Problem) {
	t.Helper()
	model, problems, err := ReadModel(dir)
	if err != nil {
		t.Fatal(err)
	}
	return model, problems
}

// declareModel rend le fichier d'apply que `apply --model` envoie.
func declareModel(t *testing.T, dir, machine, name, project, environment string) (File, []Problem) {
	t.Helper()
	model, problems := readModel(t, dir)
	if len(problems) > 0 {
		return File{}, problems
	}
	return model.Declare(machine, name, project, environment), nil
}

func writeModel(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "model.yml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// lineOf rend la ligne (à partir de 1) de la première ligne qui contient
// marker : le test cite la ligne qu'il a écrite, pas un numéro à la main.
func lineOf(t *testing.T, content, marker string) int {
	t.Helper()
	for index, line := range strings.Split(content, "\n") {
		if strings.Contains(line, marker) {
			return index + 1
		}
	}
	t.Fatalf("pas de ligne %q dans le modèle", marker)
	return 0
}

// refusedAt dit qu'un refus cite l'une des lignes.
func refusedAt(problems []Problem, lines ...int) bool {
	for _, problem := range problems {
		for _, line := range lines {
			if problem.Line == line && problem.Key != "" {
				return true
			}
		}
	}
	return false
}

func currentWithAppOne() Current {
	return Current{Machines: map[string]string{"m1": "app-1"}, LocalMachineID: "m1"}
}

// --- R-D6-1 : un modèle est un fragment d'apply, pas un format à part ---

// Garde verte : le fichier écrit à la main est accepté tel quel. Sans elle,
// le test suivant pourrait « réussir » sur deux refus identiques.
func TestR_D6_1_TheHandWrittenWitnessIsApplicable(t *testing.T) {
	file, problems := Parse([]byte(appliedByHand))
	if len(problems) > 0 {
		t.Fatalf("lecture : %+v", problems)
	}
	plan := BuildPlan(file, problems, currentWithAppOne(), false)
	if !plan.Applicable() {
		t.Fatalf("plan refusé : %+v", plan.Problems)
	}
}

func TestR_D6_1_TheModelBlockAndTheSameServiceInAnApplyFileGiveTheSameDeclaration(t *testing.T) {
	dir := writeModel(t, modelWitness)
	fromModel, problems := declareModel(t, dir, "app-1", "wiki", "demo", "production")
	if len(problems) > 0 {
		t.Fatalf("le modèle témoin est refusé : %+v", problems)
	}
	byHand, problems := Parse([]byte(appliedByHand))
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	planOfModel := BuildPlan(fromModel, nil, currentWithAppOne(), false)
	planByHand := BuildPlan(byHand, nil, currentWithAppOne(), false)
	if !planOfModel.Applicable() {
		t.Fatalf("plan du modèle refusé : %+v", planOfModel.Problems)
	}
	if !reflect.DeepEqual(planOfModel.Changes, planByHand.Changes) {
		t.Errorf("changements différents\nmodèle : %+v\nà la main : %+v", planOfModel.Changes, planByHand.Changes)
	}
	if planOfModel.Hash != planByHand.Hash {
		t.Errorf("empreintes de plan différentes : %s et %s", planOfModel.Hash, planByHand.Hash)
	}
}

// Le bloc service est celui d'apply : ce que l'assistant remplit ne s'écrit
// pas dans le modèle.
func TestR_D6_1_TheServiceBlockRefusesWhatTheAssistantFills(t *testing.T) {
	for _, key := range []string{"machine: app-1", "name: wiki", "environment: production", "id: svc_0123456789abcdef"} {
		t.Run(strings.Split(key, ":")[0], func(t *testing.T) {
			content := strings.Replace(modelWitness, "service:\n", "service:\n  "+key+"\n", 1)
			_, problems := readModel(t, writeModel(t, content))
			if !refusedAt(problems, lineOf(t, content, "  "+key)) {
				t.Errorf("« %s » dans le bloc service doit être refusé à sa ligne : %+v", key, problems)
			}
		})
	}
}

// Pas de compose.yml fourni : un fichier de ce nom à côté du modèle n'est
// jamais lu, il ne change rien à ce qui est déclaré.
func TestR_D6_1_ABesideComposeFileIsNeverRead(t *testing.T) {
	alone := writeModel(t, modelWitness)
	beside := writeModel(t, modelWitness)
	hostile := "services:\n  app:\n    image: evil\n    privileged: true\n"
	for _, name := range []string{"compose.yml", "docker-compose.yml"} {
		if err := os.WriteFile(filepath.Join(beside, name), []byte(hostile), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	first, problems := declareModel(t, alone, "app-1", "wiki", "demo", "production")
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	second, problems := declareModel(t, beside, "app-1", "wiki", "demo", "production")
	if len(problems) > 0 {
		t.Fatalf("un compose.yml voisin ne doit pas refuser le modèle : %+v", problems)
	}
	if !reflect.DeepEqual(stripLines(first), stripLines(second)) {
		t.Errorf("le compose.yml voisin change la déclaration")
	}
}

// stripLines met à zéro les lignes : deux fichiers de même sens, écrits
// différemment, se comparent par leur contenu.
func stripLines(file File) File {
	file.Machines = append([]Machine(nil), file.Machines...)
	for index := range file.Machines {
		file.Machines[index].Line = 0
	}
	projects := make([]Project, len(file.Projects))
	for pi, project := range file.Projects {
		project.Line = 0
		environments := make([]Environment, len(project.Environments))
		for ei, environment := range project.Environments {
			environment.Line = 0
			services := make([]Service, len(environment.Services))
			for si, service := range environment.Services {
				service.Line = 0
				units := make([]Unit, len(service.Units))
				for ui, unit := range service.Units {
					unit.Line = 0
					units[ui] = unit
				}
				service.Units = units
				services[si] = service
			}
			environment.Services = services
			environments[ei] = environment
		}
		project.Environments = environments
		projects[pi] = project
	}
	file.Projects = projects
	return file
}

// --- R-D6-5 : clé inconnue, `latest`, image sans empreinte : refusés, à leur ligne ---

func TestR_D6_5_TheWitnessIsRead(t *testing.T) {
	model, problems := readModel(t, writeModel(t, modelWitness))
	if len(problems) > 0 {
		t.Fatalf("%+v", problems)
	}
	if model.Name != "demo" || model.Version != 2 || model.Category != directory.CategorySecurity || model.Nature != directory.NatureApplication {
		t.Errorf("en-tête mal lu : %+v", model)
	}
	if len(model.Service.Units) != 1 || model.Service.Units[0].Digest != digestWitness {
		t.Errorf("unité mal lue : %+v", model.Service.Units)
	}
}

func TestR_D6_5_AnUnknownKeyIsRefusedWithItsLine(t *testing.T) {
	cases := map[string]struct{ old, new, marker string }{
		"header":  {"nature: application\n", "nature: application\nlicence: AGPL\n", "licence:"},
		"service": {"service:\n", "service:\n  restart: always\n", "restart:"},
		"unit":    {"      updates: watch\n", "      updates: watch\n      user: root\n", "user:"},
		"needs":   {"{ memory: 128M, disk: 1G }", "{ memory: 128M, disk: 1G, gpu: 1 }", "gpu"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			content := strings.Replace(modelWitness, c.old, c.new, 1)
			model, problems := readModel(t, writeModel(t, content))
			if !refusedAt(problems, lineOf(t, content, c.marker)) {
				t.Errorf("refus attendu à la ligne %d : %+v", lineOf(t, content, c.marker), problems)
			}
			if !reflect.DeepEqual(model, Model{}) {
				t.Errorf("un modèle refusé ne rend rien : %+v", model)
			}
		})
	}
}

func TestR_D6_5_ADuplicateKeyIsRefusedWithItsLine(t *testing.T) {
	content := strings.Replace(modelWitness, "title: Demo\n", "title: Demo\ntitle: Autre\n", 1)
	_, problems := readModel(t, writeModel(t, content))
	if !refusedAt(problems, lineOf(t, content, "title: Autre")) {
		t.Errorf("%+v", problems)
	}
}

func TestR_D6_5_LatestIsRefusedWithItsLine(t *testing.T) {
	for _, version := range []string{"latest", "LATEST", "Latest"} {
		t.Run(version, func(t *testing.T) {
			content := strings.Replace(modelWitness, `version: "1.32.7"`, `version: `+version, 1)
			_, problems := readModel(t, writeModel(t, content))
			// La ligne de la clé ou celle de l'unité : les deux citent la faute.
			if !refusedAt(problems, lineOf(t, content, "version: "+version), lineOf(t, content, "- name: app")) {
				t.Errorf("%+v", problems)
			}
		})
	}
}

// Une unité sans version ne dit pas quelle image tourne : refusée aussi.
func TestR_D6_5_AnImageWithoutVersionIsRefused(t *testing.T) {
	content := strings.Replace(modelWitness, "      version: \"1.32.7\"\n", "", 1)
	_, problems := readModel(t, writeModel(t, content))
	if !refusedAt(problems, lineOf(t, content, "- name: app")) {
		t.Errorf("%+v", problems)
	}
}

func TestR_D6_5_AnImageWithoutDigestIsRefusedWithItsLine(t *testing.T) {
	cases := map[string]string{
		"absent":    strings.Replace(modelWitness, "      digest: "+digestWitness+"\n", "", 1),
		"empty":     strings.Replace(modelWitness, "digest: "+digestWitness, `digest: ""`, 1),
		"malformed": strings.Replace(modelWitness, digestWitness, "sha256:abc", 1),
		"other":     strings.Replace(modelWitness, "sha256:"+strings.Repeat("0123456789abcdef", 4), "md5:"+strings.Repeat("0123456789abcdef", 2), 1),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			_, problems := readModel(t, writeModel(t, content))
			lines := []int{lineOf(t, content, "- name: app")}
			if strings.Contains(content, "digest") {
				lines = append(lines, lineOf(t, content, "digest"))
			}
			if !refusedAt(problems, lines...) {
				t.Errorf("%+v", problems)
			}
		})
	}
}

// Piège de la fiche : l'empreinte reste facultative pour un service écrit à
// la main (validate.go : « Digest != "" && … »). Garde verte tant que T08-01
// ne durcit que le lecteur de modèle.
func TestR_D6_5_TheDigestStaysOptionalInAnApplyFile(t *testing.T) {
	text := strings.Replace(appliedByHand, "                digest: "+digestWitness+"\n", "", 1)
	file, problems := Parse([]byte(text))
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	if plan := BuildPlan(file, nil, currentWithAppOne(), false); !plan.Applicable() {
		t.Errorf("un service écrit à la main sans empreinte reste accepté : %+v", plan.Problems)
	}
}

// Un fichier d'apply avec `latest` reste refusé comme avant, par le plan.
func TestR_D6_5_LatestStaysRefusedByThePlanOfAnApplyFile(t *testing.T) {
	text := strings.Replace(appliedByHand, `version: "1.32.7"`, "version: latest", 1)
	file, problems := Parse([]byte(text))
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	if plan := BuildPlan(file, nil, currentWithAppOne(), false); plan.Applicable() {
		t.Errorf("latest doit rester refusé")
	}
}

func TestR_D6_5_TheFormatVersionAndTheRequiredHeaderAreChecked(t *testing.T) {
	t.Run("format", func(t *testing.T) {
		content := strings.Replace(modelWitness, "model: 1", "model: 2", 1)
		_, problems := readModel(t, writeModel(t, content))
		if !refusedAt(problems, lineOf(t, content, "model: 2")) {
			t.Errorf("%+v", problems)
		}
	})
	for _, key := range []string{"model", "name", "version", "title", "summary", "category", "nature", "service"} {
		t.Run("missing "+key, func(t *testing.T) {
			var kept []string
			skipping := false
			for _, line := range strings.Split(modelWitness, "\n") {
				if strings.HasPrefix(line, key+":") {
					skipping = key == "service"
					continue
				}
				if skipping && strings.HasPrefix(line, " ") {
					continue
				}
				skipping = false
				kept = append(kept, line)
			}
			_, problems := readModel(t, writeModel(t, strings.Join(kept, "\n")))
			if len(problems) == 0 {
				t.Errorf("un modèle sans « %s » doit être refusé", key)
			}
		})
	}
}

// --- R-D6-3 : ce que le vocabulaire d'apply ne sait pas rendre n'entre pas ---

func TestR_D6_3_WhatNeedsTheHostIsRefusedWithItsLine(t *testing.T) {
	cases := []struct{ name, where, line string }{
		{"privileged", "      updates: watch\n", "      privileged: true\n"},
		{"network_mode", "      updates: watch\n", "      network_mode: host\n"},
		{"cap_add", "      updates: watch\n", "      cap_add: [NET_ADMIN]\n"},
		{"devices", "      updates: watch\n", "      devices: [\"/dev/dri\"]\n"},
		{"pid", "      updates: watch\n", "      pid: host\n"},
		{"ipc", "      updates: watch\n", "      ipc: host\n"},
		{"security_opt", "      updates: watch\n", "      security_opt: [\"seccomp=unconfined\"]\n"},
		{"build", "      updates: watch\n", "      build: .\n"},
		{"docker socket", "      updates: watch\n", "      volumes: [\"/var/run/docker.sock:/var/run/docker.sock\"]\n"},
		{"docker socket, run path", "      updates: watch\n", "      volumes: [\"/run/docker.sock:/s\"]\n"},
		{"mount outside the folder", "      updates: watch\n", "      volumes: [\"/etc:/etc:ro\"]\n"},
		{"mount above the folder", "      updates: watch\n", "      volumes: [\"../autre:/data\"]\n"},
		{"mounts key", "      updates: watch\n", "      mounts: [{ source: /srv, target: /srv }]\n"},
		{"privileged on the service", "service:\n", "  privileged: true\n"},
		{"network_mode on the service", "service:\n", "  network_mode: host\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			content := strings.Replace(modelWitness, c.where, c.where+c.line, 1)
			_, problems := readModel(t, writeModel(t, content))
			if !refusedAt(problems, lineOf(t, content, strings.TrimSpace(c.line)[:strings.Index(strings.TrimSpace(c.line), ":")])) {
				t.Errorf("refus attendu à la ligne de « %s » : %+v", strings.TrimSpace(c.line), problems)
			}
		})
	}
}

// Les ports : le réseau de l'hôte ne passe pas non plus par une publication
// qui n'est pas celle du vocabulaire (forme `hôte:conteneur`).
func TestR_D6_3_APortOutsideTheVocabularyIsRefused(t *testing.T) {
	for _, port := range []string{"host", "0:0", "80:80:80", "8080:80/icmp"} {
		t.Run(port, func(t *testing.T) {
			content := strings.Replace(modelWitness, `ports: ["8080:80"]`, `ports: ["`+port+`"]`, 1)
			_, problems := readModel(t, writeModel(t, content))
			if len(problems) == 0 {
				t.Errorf("le port %q doit être refusé", port)
			}
		})
	}
}

// --- R-D6-10 : aucun code, aucun branchement dans un modèle ---

func TestR_D6_10_AModelCarriesNoCodeAndNoBranching(t *testing.T) {
	for _, key := range []string{"hooks: {}", "script: [\"echo\"]", "when: always", "if: ${address}", "pre_deploy: [\"x\"]", "first_start: [\"x\"]", "include: other.yml"} {
		t.Run(strings.Split(key, ":")[0], func(t *testing.T) {
			content := strings.Replace(modelWitness, "service:\n", "service:\n  "+key+"\n", 1)
			_, problems := readModel(t, writeModel(t, content))
			if !refusedAt(problems, lineOf(t, content, "  "+key)) {
				t.Errorf("%+v", problems)
			}
		})
	}
}

// Ni ancre, ni alias, ni étiquette : ce qui fait lire autre chose que ce qui
// est écrit (le lecteur d'apply les refuse déjà ; le modèle passe par lui).
func TestR_D6_10_AnAnchorOrACustomTagInAModelIsRefused(t *testing.T) {
	anchored := strings.Replace(modelWitness, "title: Demo\n", "title: &t Demo\nsummary2: *t\n", 1)
	if _, problems := readModel(t, writeModel(t, anchored)); len(problems) == 0 {
		t.Error("une ancre doit être refusée")
	}
	tagged := strings.Replace(modelWitness, "title: Demo\n", "title: !exec Demo\n", 1)
	if _, problems := readModel(t, writeModel(t, tagged)); len(problems) == 0 {
		t.Error("une étiquette personnalisée doit être refusée")
	}
}

// --- R-D6-12 : la catégorie d'un modèle est directory.Category ---

func TestR_D6_12_EveryCategoryOfTheServiceIsReadInAModel(t *testing.T) {
	for _, category := range directory.Categories() {
		t.Run(string(category), func(t *testing.T) {
			content := strings.Replace(modelWitness, "category: security", "category: "+string(category), 1)
			model, problems := readModel(t, writeModel(t, content))
			if len(problems) > 0 {
				t.Fatalf("%+v", problems)
			}
			if model.Category != category {
				t.Errorf("catégorie lue %q, attendue %q", model.Category, category)
			}
		})
	}
}

func TestR_D6_12_FilesAndToolsAreReadAndGamesIsRefusedWithItsLine(t *testing.T) {
	for _, category := range []string{"files", "tools"} {
		content := strings.Replace(modelWitness, "category: security", "category: "+category, 1)
		model, problems := readModel(t, writeModel(t, content))
		if len(problems) > 0 || string(model.Category) != category {
			t.Errorf("%s : %+v %+v", category, model.Category, problems)
		}
	}
	content := strings.Replace(modelWitness, "category: security", "category: games", 1)
	_, problems := readModel(t, writeModel(t, content))
	if !refusedAt(problems, lineOf(t, content, "category: games")) {
		t.Errorf("games doit être refusé à sa ligne : %+v", problems)
	}
}

// Installer pose la catégorie du modèle comme celle du service : la tuile la
// lit par ShownCategory, sans traduction.
func TestR_D6_12_TheDeclaredServiceCarriesTheCategoryOfTheModel(t *testing.T) {
	content := strings.Replace(modelWitness, "category: security", "category: files", 1)
	file, problems := declareModel(t, writeModel(t, content), "app-1", "wiki", "demo", "production")
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	if len(file.Projects) != 1 || len(file.Projects[0].Environments) != 1 {
		t.Fatalf("un projet et un environnement attendus : %+v", file.Projects)
	}
	services := file.Projects[0].Environments[0].Services
	if len(services) != 1 || services[0].Category != directory.Category("files") {
		t.Fatalf("services déclarés : %+v", services)
	}
	shown := directory.Service{Category: services[0].Category, Units: []directory.Unit{{Image: "docker.io/example/demo"}}}.ShownCategory()
	if shown != directory.Category("files") {
		t.Errorf("ShownCategory = %q", shown)
	}
}

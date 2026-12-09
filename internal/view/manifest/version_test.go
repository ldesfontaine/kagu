package manifest_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
	"github.com/ldesfontaine/kagu/internal/view/status"
)

// versionOne est un export pris sur dev avant T05-10 (e0e836b5), de la base
// du banc : le banc, lui, est cette base migrée (chaque service dans le
// principal de son projet).
func versionOne(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "export_v1.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// publishedComponentNames publie « docs », sans composant saisi, et rend une
// fonction qui lit les noms de ses composants.
func (b *bench) publishedComponentNames(t *testing.T) func() []string {
	t.Helper()
	ctx := context.Background()
	_, err := b.directory.UpdateProject(ctx, "prj_00000000000000a1", directory.ProjectDefinition{
		Name: "docs", Title: "Documentation", Publication: directory.PublicationDefinition{Slug: "docs"},
	})
	if err != nil {
		t.Fatal(err)
	}
	statuses := status.New(b.db, b.db, b.machines, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return func() []string {
		t.Helper()
		components, err := statuses.Components(ctx, "prj_00000000000000a1")
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, component := range components {
			names = append(names, component.Name)
		}
		return names
	}
}

func TestR_C1_9_AVersionOneFileIsStillReadAndExportWritesTwo(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	componentNames := b.publishedComponentNames(t)
	before := componentNames()
	if !slices.Equal(before, []string{"Wiki"}) {
		t.Fatalf("setup: components %v", before)
	}

	// Le fichier version 1 s'applique sans écart sur la base d'où il vient.
	old := versionOne(t)
	if !strings.Contains(old, "version: 1\n") || !strings.Contains(old, "    projects: [docs]\n") {
		t.Fatalf("the fixture is not a version 1 export:\n%s", old)
	}
	plan := b.plan(t, old, false)
	if len(plan.Problems) > 0 || len(plan.Changes) > 0 || len(plan.Unmanaged) > 0 {
		t.Fatalf("a version 1 file must apply without a change: problems %+v changes %v unmanaged %+v", plan.Problems, changeLabels(plan), plan.Unmanaged)
	}
	if _, _, err := b.tryApply(old, false); !errors.Is(err, manifest.ErrNothingToApply) {
		t.Fatalf("apply of the version 1 file: %v", err)
	}

	// L'export n'écrit plus que la version 2, et réappliqué ne change rien.
	exported := string(b.export(t))
	goldentest.Compare(t, filepath.Join("testdata", "export.golden.yaml"), exported)
	if !strings.Contains(exported, "\nversion: 2\n") || strings.Contains(exported, "version: 1") || strings.Contains(exported, "projects: [") {
		t.Fatalf("the export must be version 2 only:\n%s", exported)
	}
	if _, _, err := b.tryApply(exported, false); !errors.Is(err, manifest.ErrNothingToApply) {
		t.Fatalf("apply of the export: %v", err)
	}

	// La page publiée garde ses noms de composants.
	if after := componentNames(); !slices.Equal(after, before) {
		t.Fatalf("components %v, want %v", after, before)
	}
}

// beforeEnvironments est une base de v1.0.0 (avant la 061) montée jusqu'au
// schéma du jour : testdata/before_environments.sql, sur les deux machines
// du banc.
func beforeEnvironments(t *testing.T) *bench {
	t.Helper()
	seed, err := os.ReadFile(filepath.Join("testdata", "before_environments.sql"))
	if err != nil {
		t.Fatal(err)
	}
	machines := "INSERT INTO machines (id, name, created_at) VALUES ('" + machine.LocalID + "', 'kagu', 1), ('" + remoteID + "', 'app-1', 1);\n"
	return newBenchOn(storetest.OpenBefore(t, 61, machines+string(seed)))
}

// E05-02 : le fichier exporté par v1.0.0, relu après la migration, ne bouge
// rien de ce qu'elle a tranché ; proxy (pas 5, « socle »), cron (pas 5, à
// choisir) et solo (pas 3, son projet) sont dits déjà tranchés. E05-03 :
// sans cette trace, plusieurs projets restent refusés.
func TestR_C1_9_AFileFromBeforeTheMigrationKeepsWhatItSettled(t *testing.T) {
	b := beforeEnvironments(t)
	statuses := status.New(b.db, b.db, b.machines, slog.New(slog.NewTextHandler(io.Discard, nil)))
	componentNames := func() []string {
		t.Helper()
		components, err := statuses.Components(context.Background(), "prj_00000000000000a1")
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, component := range components {
			names = append(names, component.Name)
		}
		return names
	}
	// Les composants que v1.0.0 montrait pour blog, figés par la migration.
	if names := componentNames(); !slices.Equal(names, []string{"Le blog", "proxy"}) {
		t.Fatalf("setup: components %v", names)
	}
	placed := map[string]string{}
	for _, id := range []string{"svc_00000000000000b3", "svc_00000000000000b4", "svc_00000000000000b5"} {
		placed[id] = b.serviceByID(t, id).EnvironmentID
	}

	data, err := os.ReadFile(filepath.Join("testdata", "export_v1_migration.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	old := string(data)
	plan := b.plan(t, old, false)
	if len(plan.Problems) > 0 || len(plan.Changes) > 0 {
		t.Fatalf("the file from before must apply without a change: problems %+v changes %v", plan.Problems, changeLabels(plan))
	}
	settled := []string{}
	for _, ref := range plan.Settled {
		settled = append(settled, ref.Name)
	}
	if !slices.Equal(settled, []string{"app-1/cron", "socle/production/proxy", "solo/production/solo"}) {
		t.Fatalf("settled %v", settled)
	}
	if _, _, err := b.tryApply(old, false); !errors.Is(err, manifest.ErrNothingToApply) {
		t.Fatalf("apply of the file from before: %v", err)
	}
	for id, environmentID := range placed {
		if got := b.serviceByID(t, id).EnvironmentID; got != environmentID {
			t.Errorf("%s moved from %q to %q", id, environmentID, got)
		}
	}
	if environmentID := placed["svc_00000000000000b5"]; environmentID == "" || placed["svc_00000000000000b3"] == "" || placed["svc_00000000000000b4"] != "" {
		t.Fatalf("setup: the migration placed %v", placed)
	}

	exported := string(b.export(t))
	if _, _, err := b.tryApply(exported, false); !errors.Is(err, manifest.ErrNothingToApply) {
		t.Fatalf("apply of the export: %v", err)
	}
	if names := componentNames(); !slices.Equal(names, []string{"Le blog", "proxy"}) {
		t.Fatalf("components %v", names)
	}

	// Sans trace de la migration, ou avec d'autres projets qu'elle a notés.
	refused := map[string]string{
		"solo, deployed, in two projects": "    name: solo\n    nature: application\n    origin: container\n",
		"proxy, other former projects":    "    projects: [blog, docs, outils]\n",
	}
	for name, line := range refused {
		t.Run(name, func(t *testing.T) {
			replacement := "    projects: [blog, docs]\n"
			if strings.Contains(line, "solo") {
				replacement = line + "    projects: [blog, outils]\n"
			}
			b.requireRefused(t, replaceOnce(t, old, line, replacement), false, manifest.KeyServiceProjectsMany)
		})
	}
}

// La table de C1 §5 : ce qu'un service en version 1 dit de ses projets.
func TestPlan_VersionOneProjectsOfAService(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	if _, err := b.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "ops"}); err != nil {
		t.Fatal(err)
	}
	old := versionOne(t)
	cases := map[string]struct {
		projects string
		key      string
		changes  []string
	}{
		"already in one of them stays": {"[docs, infra]", "", nil},
		"one name is its main":         {"[docs]", "", []string{"update service/docs/production/proxy"}},
		"none is not placed":           {"[]", "", []string{"update service/app-1/proxy"}},
		"several, in none of them":     {"[docs, ops]", manifest.KeyServiceProjectsMany, nil},
		"an unknown one":               {"[nowhere]", manifest.KeyProjectUnknown, nil},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			data := replaceOnce(t, old, "    projects: [infra]\n", "    projects: "+test.projects+"\n")
			if test.key != "" {
				b.requireRefused(t, data, false, test.key)
				return
			}
			plan := b.plan(t, data, false)
			if len(plan.Problems) > 0 || !slices.Equal(changeLabels(plan), test.changes) {
				t.Fatalf("problems %+v changes %v, want %v", plan.Problems, changeLabels(plan), test.changes)
			}
		})
	}
}

// En version 1, « machine/nom » vise le service de ce nom sur la machine,
// rangé ou non, s'il est seul.
func TestPlan_VersionOneReferenceToTwoServicesIsAmbiguous(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	_, err := b.directory.CreateService(context.Background(), directory.ServiceDefinition{
		MachineID: remoteID, Name: "wiki", Nature: directory.NatureApplication, Origin: directory.OriginContainer,
		EnvironmentID: "env_00000000000000a2",
		Units:         []directory.UnitDefinition{{Name: "web", Image: "nginx", Version: "1.27", ContainerName: "wiki-infra"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	b.requireRefused(t, versionOne(t), false, manifest.KeyReferenceAmbiguous)

	// La version 2 les départage par leur place.
	plan := b.plan(t, string(b.export(t)), false)
	if len(plan.Problems) > 0 || len(plan.Changes) > 0 {
		t.Fatalf("problems %+v changes %v", plan.Problems, changeLabels(plan))
	}
}

// Déplacer un bloc garde son id : le service est rangé ailleurs, pas recréé,
// et la sonde qui le vise par sa nouvelle place reste la même.
func TestApply_MovingABlockKeepsTheService(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	data := string(b.export(t))
	start := strings.Index(data, "          - id: svc_00000000000000b1\n")
	end := strings.Index(data, "  - id: prj_00000000000000a2\n")
	block := data[start:end]
	data = data[:start] + "          []\n" + data[end:]
	data = replaceOnce(t, data, "        name: production\n        services:\n          - id: svc_00000000000000b2\n",
		"        name: production\n        services:\n"+block+"          - id: svc_00000000000000b2\n")
	data = replaceOnce(t, data, "        services:\n          []\n", "        services: []\n")
	data = replaceOnce(t, data, "service: docs/production/wiki\n", "service: infra/production/wiki\n")

	plan := b.plan(t, data, false)
	if len(plan.Problems) > 0 || !slices.Equal(changeLabels(plan), []string{"update service/infra/production/wiki"}) {
		t.Fatalf("problems %+v changes %v", plan.Problems, changeLabels(plan))
	}
	moved := plan.Changes[0].Fields
	if len(moved) != 1 || moved[0] != (manifest.FieldChange{Field: "environment", Before: "docs/production", After: "infra/production"}) {
		t.Fatalf("fields %+v", moved)
	}
	b.apply(t, data, false)
	service := b.serviceByID(t, "svc_00000000000000b1")
	if service.EnvironmentID != "env_00000000000000a2" || len(service.Units) != 2 || service.Units[0].ID != "unit_00000000000000a2" {
		t.Fatalf("service %+v", service)
	}
	if got := b.probeByID(t, "00000000000000c1"); got.ServiceID != "svc_00000000000000b1" {
		t.Fatalf("probe %+v", got)
	}
	if again := b.plan(t, string(b.export(t)), false); len(again.Changes) > 0 || len(again.Problems) > 0 {
		t.Fatalf("not converged: %v %+v", changeLabels(again), again.Problems)
	}
}

// Deux services du même nom dans un environnement, sur deux machines : la
// référence sans « @machine » est ambiguë, et l'export l'écrit avec.
func TestPlan_AReferenceNamesTheMachineWhenTheNameRepeats(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	data := replaceOnce(t, string(b.export(t)), "  - id: prj_00000000000000a2\n", `          - machine: kagu
            name: wiki
            nature: application
            origin: container
            units:
              - name: web
                image: nginx
                version: "1.27"
                container_name: wiki-kagu
  - id: prj_00000000000000a2
`)
	b.requireRefused(t, data, false, manifest.KeyReferenceAmbiguous)

	data = replaceOnce(t, data, "service: docs/production/wiki\n", "service: docs/production/wiki@app-1\n")
	plan := b.plan(t, data, false)
	if len(plan.Problems) > 0 || !slices.Equal(changeLabels(plan), []string{"create service/docs/production/wiki@kagu"}) {
		t.Fatalf("problems %+v changes %v", plan.Problems, changeLabels(plan))
	}
	b.apply(t, data, false)
	exported := string(b.export(t))
	if !strings.Contains(exported, "    service: docs/production/wiki@app-1\n") {
		t.Fatalf("the export must name the machine:\n%s", exported)
	}
	if again := b.plan(t, exported, false); len(again.Changes) > 0 || len(again.Problems) > 0 {
		t.Fatalf("not converged: %v %+v", changeLabels(again), again.Problems)
	}
}

func TestPlan_ABrokenReferenceIsRefused(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	data := string(b.export(t))
	for _, reference := range []string{
		"docs/production/wiki@", "docs/production/wiki@app-1@kagu", "@app-1", "docs//wiki", "docs/production/wiki/x",
		"app-1/wiki@app-1", "wiki", "docs/production/wiki@app-1/x",
	} {
		t.Run(reference, func(t *testing.T) {
			changed := replaceOnce(t, data, "service: docs/production/wiki\n", "service: \""+reference+"\"\n")
			b.requireRefused(t, changed, false, manifest.KeyReferenceBroken)
		})
	}
	// « machine/nom » ne vise qu'un non rangé en version 2.
	changed := replaceOnce(t, data, "service: docs/production/wiki\n", "service: app-1/wiki\n")
	b.requireRefused(t, changed, false, manifest.KeyServiceUnknown)
	changed = replaceOnce(t, data, "service: docs/production/wiki\n", "service: app-1/backup\n")
	if plan := b.plan(t, changed, false); len(plan.Problems) > 0 || len(plan.Changes) != 1 {
		t.Fatalf("an unplaced service is machine/name: %+v %v", plan.Problems, changeLabels(plan))
	}
}

// Aucun geste ne crée ni ne renomme un environnement : le fichier non plus,
// sauf le principal d'un projet neuf (R-C1-1).
func TestPlan_EnvironmentsAreCitedNotCreated(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	data := string(b.export(t))
	cases := map[string]string{
		"added": replaceOnce(t, data, "  - id: prj_00000000000000a2\n",
			"      - name: staging\n        services: []\n  - id: prj_00000000000000a2\n"),
		"renamed": replaceOnce(t, data, "      - id: env_00000000000000a1\n        name: production\n",
			"      - id: env_00000000000000a1\n        name: prod\n"),
		"second of a new project": replaceOnce(t, data, "\nservices:\n",
			"\n  - name: ops\n    environments:\n      - name: prod\n        services: []\n      - name: staging\n        services: []\nservices:\n"),
	}
	for name, changed := range cases {
		t.Run(name, func(t *testing.T) {
			b.requireRefused(t, changed, false, manifest.KeyEnvironmentFixed)
		})
	}

	// Le premier environnement d'un projet neuf est son principal, et ses
	// services y entrent.
	created := replaceOnce(t, data, "\nservices:\n", `
  - name: ops
    environments:
      - name: prod
        services:
          - machine: app-1
            name: ops-tool
            nature: application
            origin: container
            units:
              - name: ops-tool
                image: example/ops
                version: "1.0"
                container_name: ops-tool
services:
`)
	b.apply(t, created, false)
	projects, err := b.db.ListProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, project := range projects {
		if project.Name != "ops" {
			continue
		}
		main, _ := project.Main()
		if len(project.Environments) != 1 || main.Name != "prod" || len(main.ServiceIDs) != 1 {
			t.Fatalf("project %+v", project)
		}
	}
}

// R-C1-3 : un non rangé ne porte pas le nom d'un service rangé de sa
// machine ; deux rangés du même nom, dans deux environnements, si.
func TestPlan_AnUnplacedServiceDoesNotTakeTheNameOfAPlacedOne(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	data := string(b.export(t))
	unplaced := replaceOnce(t, data, "\nservices:\n", `
services:
  - machine: app-1
    name: wiki
    nature: application
    origin: container
    units:
      - name: web
        image: nginx
        version: "1.27"
        container_name: wiki-unplaced
`)
	b.requireRefused(t, unplaced, false, "directory.name_taken")

	placed := replaceOnce(t, data, "        services:\n          - id: svc_00000000000000b2\n", `        services:
          - machine: app-1
            name: wiki
            nature: application
            origin: container
            units:
              - name: web
                image: nginx
                version: "1.27"
                container_name: wiki-infra
          - id: svc_00000000000000b2
`)
	if plan := b.plan(t, placed, false); len(plan.Problems) > 0 || len(plan.Changes) != 1 {
		t.Fatalf("problems %+v changes %v", plan.Problems, changeLabels(plan))
	}
	b.apply(t, placed, false)
}

func TestParse_EachVersionKeepsItsOwnKeys(t *testing.T) {
	cases := map[string]string{
		"projects of a service in version 2": "version: 2\nservices:\n  - machine: m\n    name: s\n    projects: [a]\n",
		"environments in version 1":          "version: 1\nprojects:\n  - name: a\n    environments: []\n",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			_, problems := manifest.Parse([]byte(text))
			if len(problems) != 1 || problems[0].Key != manifest.KeyUnknownKey {
				t.Fatalf("problems %+v", problems)
			}
		})
	}
	file, problems := manifest.Parse([]byte("version: 1\nservices:\n  - machine: m\n    name: s\n    projects: [a]\n"))
	if len(problems) > 0 || file.Version != manifest.VersionOne || !slices.Equal(file.Services[0].Projects, []string{"a"}) {
		t.Fatalf("version 1: %+v %+v", file, problems)
	}
}

// succeededDeploy prend le service en main, comme son premier déploiement :
// c'est son mode qui dit « déployé » (R-C1-2).
func (b *bench) succeededDeploy(t *testing.T, serviceID string) {
	t.Helper()
	if err := b.db.ManageDeclaredService(context.Background(), serviceID, "docs/wiki-production", "docs_wiki-production", testNow); err != nil {
		t.Fatal(err)
	}
}

// R-C1-2 dans le plan (ARB-10) : un fichier qui laisse sans environnement un
// service déployé est refusé avant toute écriture ; jamais déployé, le
// service sort de son projet.
func TestR_C1_2_APlanDoesNotLeaveADeployedServiceUnplaced(t *testing.T) {
	for _, deployed := range []bool{true, false} {
		b := newBench(t)
		b.seed(t, false)
		if deployed {
			b.succeededDeploy(t, "svc_00000000000000b1")
		}
		old := replaceOnce(t, versionOne(t), "    projects: [docs]\n", "")
		if deployed {
			plan := b.requireRefused(t, old, false, manifest.KeyManagedUnplaced)
			for _, problem := range plan.Problems {
				if problem.Key == manifest.KeyManagedUnplaced && (problem.Line == 0 || problem.Value != "app-1/wiki") {
					t.Errorf("the refusal must point at the entry: %+v", problem)
				}
			}
			// En version 2, le même bloc posé à la racine des non rangés.
			exported := string(b.export(t))
			start := strings.Index(exported, "          - id: svc_00000000000000b1\n")
			end := strings.Index(exported, "  - id: prj_00000000000000a2\n")
			block := strings.ReplaceAll(exported[start:end], "\n        ", "\n")[8:]
			v2 := exported[:start] + "          []\n" + exported[end:]
			v2 = replaceOnce(t, v2, "\nservices:\n", "\nservices:\n"+block)
			b.requireRefused(t, v2, false, manifest.KeyManagedUnplaced)
			continue
		}
		plan := b.plan(t, old, false)
		if len(plan.Problems) > 0 || !slices.Equal(changeLabels(plan), []string{"update service/app-1/wiki"}) {
			t.Fatalf("never deployed: problems %+v changes %v", plan.Problems, changeLabels(plan))
		}
		b.apply(t, old, false)
		if service := b.serviceByID(t, "svc_00000000000000b1"); service.EnvironmentID != "" {
			t.Fatalf("never deployed, the service leaves its project: %+v", service)
		}
	}
}

// R-C1-9 : un export d'avant ce ticket écrit « data_path » ; en version 1 il
// se lit comme le dossier que la migration 072 en a fait, nommé
// directory.DataPathMount. Le fichier de version 2 le refuse toujours.
func TestR_C1_9_AVersionOneDataPathIsReadAsTheFirstFolder(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	old := replaceOnce(t, versionOne(t), "        version: \"2.4.1\"\n", "        version: \"2.4.1\"\n        data_path: /var/www/html\n")
	applied, _ := b.apply(t, old, false)
	if applied.State != manifest.ApplyApplied {
		t.Fatalf("apply: %+v", applied)
	}
	for _, unit := range b.serviceByID(t, wikiID).Units {
		if unit.Name == "app" && directory.DataMountsSummary(unit.DataMounts) != directory.DataPathMount+":/var/www/html" {
			t.Fatalf("data_path read as %q", directory.DataMountsSummary(unit.DataMounts))
		}
	}

	two := strings.Replace(string(b.export(t)), "                data:\n", "                data_path: /x\n                data:\n", 1)
	if plan := b.plan(t, two, false); !slices.Contains(problemKeys(plan), manifest.KeyUnknownKey) {
		t.Fatalf("data_path in a version 2 file: %v", problemKeys(plan))
	}
}

// R-OBJ-12 (Q-T09-12-1) : un fichier qui change la machine d'un service est
// refusé avant toute écriture ; « Remplacer par cette machine » seul le déplace.
func TestR_OBJ_12_APlanDoesNotMoveAService(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	exported := string(b.export(t))
	moved := replaceOnce(t, exported, "          - id: svc_00000000000000b1\n            machine: app-1\n",
		"          - id: svc_00000000000000b1\n            machine: kagu\n")
	plan := b.requireRefused(t, moved, false, "directory.machine_fixed")
	for _, problem := range plan.Problems {
		if problem.Key == "directory.machine_fixed" && problem.Line == 0 {
			t.Errorf("the refusal must point at the entry: %+v", problem)
		}
	}
}

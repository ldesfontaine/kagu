package manifest_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T06-36 (ARB-48) : env, expose, depends_on et health sont des clés de l'unité
// dans le fichier d'apply, sous les noms de D1 §5. health : test (liste), puis
// interval, timeout, start_period en secondes entières, retries (les noms de
// Compose ; les mêmes que la forme JSON d'agentwire.ComposeHealth).

const wikiID = "svc_00000000000000b1"

// withFields déclare, sur wiki, les quatre champs : app attend db, db a un
// contrôle de santé. Trois valeurs de env qui se liraient autrement sans
// guillemets (un entier, un booléen, rien).
func (b *bench) withFields(t *testing.T) directory.ServiceDefinition {
	t.Helper()
	definition := b.serviceByID(t, wikiID).Definition()
	for index := range definition.Units {
		switch definition.Units[index].Name {
		case "app":
			definition.Units[index].Env = map[string]string{"APP_URL": "https://${address}/", "PORT": "8080", "DEBUG": "true", "EMPTY": ""}
			definition.Units[index].Expose = []string{"9000", "9001/udp"}
			definition.Units[index].DependsOn = []string{"db"}
		case "db":
			definition.Units[index].Health = &agentwire.ComposeHealth{Test: []string{"pg_isready", "-U", "postgres"}, IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 3, StartPeriodSeconds: 10}
		}
	}
	if _, err := b.directory.UpdateService(context.Background(), wikiID, definition); err != nil {
		t.Fatal(err)
	}
	return b.serviceByID(t, wikiID).Definition()
}

// wikiUnits lit, dans l'export, les unités de wiki telles que le fichier les
// écrit : sans passer par les types du paquet, donc par les seules clés.
func wikiUnits(t *testing.T, exported string) map[string]map[string]any {
	t.Helper()
	var read struct {
		Projects []struct {
			Environments []struct {
				Services []struct {
					Name  string           `yaml:"name"`
					Units []map[string]any `yaml:"units"`
				} `yaml:"services"`
			} `yaml:"environments"`
		} `yaml:"projects"`
	}
	if err := yaml.Unmarshal([]byte(exported), &read); err != nil {
		t.Fatal(err)
	}
	for _, project := range read.Projects {
		for _, environment := range project.Environments {
			for _, service := range environment.Services {
				if service.Name != "wiki" {
					continue
				}
				units := map[string]map[string]any{}
				for _, unit := range service.Units {
					units[unit["name"].(string)] = unit
				}
				return units
			}
		}
	}
	t.Fatalf("no wiki in\n%s", exported)
	return nil
}

// R-C1-9 : l'export écrit les quatre clés sous leurs noms, la version reste
// 2, et relu il ne change rien. Les valeurs qui se liraient autrement
// (« 8080 », « true », rien) restent du texte.
func TestR_C1_9_TheFourKeysAreExportedAndReadBackWithoutAChange(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	b.withFields(t)
	exported := string(b.export(t))

	if !strings.Contains(exported, "\nversion: 2\n") {
		t.Fatalf("the file version moved:\n%s", exported)
	}
	units := wikiUnits(t, exported)
	app, db := units["app"], units["db"]
	env, _ := app["env"].(map[string]any)
	for key, want := range map[string]string{"APP_URL": "https://${address}/", "PORT": "8080", "DEBUG": "true", "EMPTY": ""} {
		if got, isText := env[key].(string); !isText || got != want {
			t.Errorf("env %s = %#v, want the text %q:\n%s", key, env[key], want, exported)
		}
	}
	if !slices.Equal(anyTexts(app["expose"]), []string{"9000", "9001/udp"}) || !slices.Equal(anyTexts(app["depends_on"]), []string{"db"}) {
		t.Errorf("expose %#v, depends_on %#v", app["expose"], app["depends_on"])
	}
	health, _ := db["health"].(map[string]any)
	if len(health) != 5 || !slices.Equal(anyTexts(health["test"]), []string{"pg_isready", "-U", "postgres"}) ||
		health["interval"] != 30 || health["timeout"] != 5 || health["retries"] != 3 || health["start_period"] != 10 {
		t.Errorf("health %#v, want test, interval, timeout, retries, start_period as D1 §5", health)
	}

	before := b.snapshot(t)
	plan := b.plan(t, exported, false)
	if len(plan.Problems) > 0 || len(plan.Changes) > 0 || len(plan.Unmanaged) > 0 {
		t.Fatalf("the export must read back as a no-op:\nproblems %+v\nchanges %v\nunmanaged %+v", plan.Problems, changeLabels(plan), plan.Unmanaged)
	}
	if _, _, err := b.tryApply(exported, false); !errors.Is(err, manifest.ErrNothingToApply) {
		t.Fatalf("apply of the export: %v", err)
	}
	if calls := b.writes.written(); len(calls) > 0 {
		t.Fatalf("a no-op wrote: %v", calls)
	}
	if !reflect.DeepEqual(before, b.snapshot(t)) {
		t.Fatal("the directory moved")
	}

	// export → Parse → Encode rend le même fichier.
	file, problems := manifest.Parse([]byte(exported))
	if len(problems) > 0 {
		t.Fatalf("the export does not parse: %+v", problems)
	}
	again, err := manifest.Encode(file, testAnnotations)
	if err != nil || string(again) != exported {
		t.Fatalf("export, parse, encode differ (%v):\n%s\n----\n%s", err, exported, again)
	}
}

func anyTexts(value any) []string {
	items, _ := value.([]any)
	texts := make([]string, 0, len(items))
	for _, item := range items {
		text, _ := item.(string)
		texts = append(texts, text)
	}
	return texts
}

// L'export d'un annuaire qui n'a aucun des quatre champs ne les écrit pas :
// les fichiers d'avant (R-C1-9) et le doré de l'export restent ce qu'ils sont.
func TestR_C1_9_AnExportWithoutTheFieldsWritesNoneOfTheKeys(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	exported := string(b.export(t))
	for _, key := range []string{"env:", "expose:", "depends_on:", "health:"} {
		if strings.Contains(exported, key) {
			t.Errorf("%q written for units that do not have it:\n%s", key, exported)
		}
	}
}

// Le fichier est le même quel que soit l'ordre où la base a reçu les clés.
func TestExport_TheFourKeysAreDeterministic(t *testing.T) {
	first, second := newBench(t), newBench(t)
	first.seed(t, false)
	second.seed(t, true)
	first.withFields(t)
	second.withFields(t)
	if string(first.export(t)) != string(second.export(t)) {
		t.Fatalf("the insertion order changes the file:\n%s\n----\n%s", first.export(t), second.export(t))
	}
	if env, _ := wikiUnits(t, string(first.export(t)))["app"]["env"].(map[string]any); len(env) != 4 {
		t.Fatalf("env %#v", env)
	}
}

// Appliquer le fichier écrit les quatre champs ; le fichier relu ensuite ne
// change plus rien. Le témoin : le même fichier sans les clés s'applique sans
// problème, donc seul ce qui est ajouté peut être refusé.
func TestApply_TheFileWritesTheFourFields(t *testing.T) {
	b, exported := seeded(t)
	if plan := b.plan(t, exported, false); len(plan.Problems) > 0 || len(plan.Changes) > 0 {
		t.Fatalf("the control file is not a no-op: %+v %v", plan.Problems, changeLabels(plan))
	}
	edited := exported
	edited = replaceOnce(t, edited, "                version: \"2.4.1\"\n",
		"                version: \"2.4.1\"\n"+
			"                env:\n                  APP_URL: \"https://${address}/\"\n                  PORT: \"8080\"\n"+
			"                expose: [\"9000\"]\n                depends_on: [db]\n")
	edited = replaceOnce(t, edited, "                updates: hold\n",
		"                health:\n                  test: [pg_isready, -U, postgres]\n                  interval: 30\n                  timeout: 5\n                  retries: 3\n                  start_period: 10\n"+
			"                updates: hold\n")

	plan := b.plan(t, edited, false)
	if len(plan.Problems) > 0 {
		t.Fatalf("problems %+v", plan.Problems)
	}
	fields := map[string]bool{}
	for _, change := range plan.Changes {
		for _, field := range change.Fields {
			fields[field.Field] = true
		}
	}
	for _, want := range []string{"units[app].env", "units[app].expose", "units[app].depends_on", "units[db].health"} {
		if !fields[want] {
			t.Errorf("the plan does not name %s: %v", want, changeLabels(plan))
		}
	}
	b.apply(t, edited, false)

	wiki := b.serviceByID(t, wikiID).Definition()
	for _, unit := range wiki.Units {
		switch unit.Name {
		case "app":
			if unit.Env["APP_URL"] != "https://${address}/" || unit.Env["PORT"] != "8080" || !slices.Equal(unit.Expose, []string{"9000"}) || !slices.Equal(unit.DependsOn, []string{"db"}) {
				t.Errorf("app %+v", unit)
			}
		case "db":
			if unit.Health == nil || !slices.Equal(unit.Health.Test, []string{"pg_isready", "-U", "postgres"}) || unit.Health.IntervalSeconds != 30 ||
				unit.Health.TimeoutSeconds != 5 || unit.Health.Retries != 3 || unit.Health.StartPeriodSeconds != 10 {
				t.Errorf("db %+v", unit)
			}
		}
	}
	// L'unité garde son identité : appliquer ne la recrée pas.
	for _, unit := range wiki.Units {
		if unit.ID == "" {
			t.Errorf("unit %s lost its id", unit.Name)
		}
	}
	reread := string(b.export(t))
	if again := b.plan(t, reread, false); len(again.Problems) > 0 || len(again.Changes) > 0 {
		t.Fatalf("the export after the apply is not a no-op: %+v %v", again.Problems, changeLabels(again))
	}
	if _, _, err := b.tryApply(edited, false); !errors.Is(err, manifest.ErrNothingToApply) {
		t.Fatalf("the same file again: %v", err)
	}
}

// Une différence d'un seul des quatre champs est un changement : un plan qui
// ne voit pas une valeur de variable changée la perdrait sans le dire.
func TestPlan_AChangeOfOneFieldAloneIsAChange(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	b.withFields(t)
	exported := string(b.export(t))
	edits := map[string][2]string{
		"units[app].env":        {"PORT: \"8080\"", "PORT: \"8081\""},
		"units[app].expose":     {"\"9000\"", "\"9002\""},
		"units[app].depends_on": {"depends_on: [db]", "depends_on: []"},
		"units[db].health":      {"retries: 3", "retries: 4"},
	}
	for field, edit := range edits {
		if strings.Count(exported, edit[0]) != 1 {
			t.Fatalf("%s: %q must appear once in the export:\n%s", field, edit[0], exported)
		}
		plan := b.plan(t, strings.Replace(exported, edit[0], edit[1], 1), false)
		named := false
		for _, change := range plan.Changes {
			for _, changed := range change.Fields {
				named = named || changed.Field == field
			}
		}
		if len(plan.Problems) > 0 || !named {
			t.Errorf("%s: problems %+v, changes %v", field, plan.Problems, changeLabels(plan))
		}
	}
}

// R-D1-3 : le fichier ne fait pas passer ce que le rendu refuserait. Chaque
// cas a la clé de l'annuaire ; rien n'est écrit. Le cycle est jugé par
// agentwire, comme à la déclaration.
func TestPlan_AFileThatTheRenderWouldRefuseIsRefused(t *testing.T) {
	b, exported := seeded(t)
	app := "                version: \"2.4.1\"\n"
	db := "                updates: hold\n"
	cases := []struct {
		name string
		text string
		key  string
	}{
		{"CMD-SHELL", replaceOnce(t, exported, db, "                health:\n                  test: [CMD-SHELL, pg_isready]\n                  interval: 30\n                  timeout: 5\n                  retries: 3\n                  start_period: 0\n"+db), "directory.health_invalid"},
		{"health hors borne", replaceOnce(t, exported, db, "                health:\n                  test: [pg_isready]\n                  interval: 1\n                  timeout: 5\n                  retries: 3\n                  start_period: 0\n"+db), "directory.health_invalid"},
		{"$ d'une autre variable", replaceOnce(t, exported, app, app+"                env:\n                  PASSWORD: \"${DB_PASSWORD}\"\n"), "directory.env_invalid"},
		{"port avec hôte", replaceOnce(t, exported, app, app+"                expose: [\"8080:80\"]\n"), "directory.expose_invalid"},
		{"unité absente", replaceOnce(t, exported, app, app+"                depends_on: [cache]\n"), "directory.depends_on_invalid"},
		{"soi-même", replaceOnce(t, exported, app, app+"                depends_on: [app]\n"), "directory.depends_on_invalid"},
		{"cycle app → db → app", replaceOnce(t, replaceOnce(t, exported, app, app+"                depends_on: [db]\n"), db, "                depends_on: [app]\n"+db), "directory.depends_on_invalid"},
	}
	for _, c := range cases {
		b.requireRefused(t, c.text, false, c.key)
	}
}

// Le fichier d'un humain : une clé qu'on ne connaît pas dans health ou une
// clé de variable répétée (la seconde valeur écraserait la première sans que
// l'opérateur le voie) n'est pas lue.
func TestParse_HostileSpellingsOfTheFourKeysAreProblems(t *testing.T) {
	_, exported := seeded(t)
	app := "                version: \"2.4.1\"\n"
	db := "                updates: hold\n"
	// Témoin : la même forme, bien écrite, se lit sans problème ; les refus
	// ci-dessous ne viennent donc pas d'une clé que le fichier ignore encore.
	valid := replaceOnce(t, replaceOnce(t, exported, app, app+"                env:\n                  A: \"1\"\n                expose: [\"9000\"]\n                depends_on: [db]\n"),
		db, "                health:\n                  test: [pg_isready]\n                  interval: 30\n                  timeout: 5\n                  retries: 3\n                  start_period: 0\n"+db)
	if _, problems := manifest.Parse([]byte(valid)); len(problems) > 0 {
		t.Fatalf("the control file is refused: %+v", problems)
	}
	cases := map[string]string{
		"clé inconnue dans health": replaceOnce(t, exported, db, "                health:\n                  test: [pg_isready]\n                  shell: true\n"+db),
		"health en texte":          replaceOnce(t, exported, db, "                health: pg_isready\n"+db),
		"intervalle en texte":      replaceOnce(t, exported, db, "                health:\n                  test: [pg_isready]\n                  interval: vite\n"+db),
		"env en liste":             replaceOnce(t, exported, app, app+"                env: [A=1]\n"),
		"variable répétée":         replaceOnce(t, exported, app, app+"                env:\n                  A: \"1\"\n                  A: \"2\"\n"),
		"expose en texte":          replaceOnce(t, exported, app, app+"                expose: 9000\n"),
		"depends_on en carte":      replaceOnce(t, exported, app, app+"                depends_on:\n                  db: {condition: service_started}\n"),
	}
	for name, text := range cases {
		if _, problems := manifest.Parse([]byte(text)); len(problems) == 0 {
			t.Errorf("%s: the file reads without a problem", name)
		}
	}
}

// Une unité binaire ne rend aucun compose : lui donner l'un des quatre champs
// est refusé avec la clé de l'annuaire, pas ignoré.
func TestPlan_ABinaryUnitCarriesNoneOfTheFourFields(t *testing.T) {
	b, exported := seeded(t)
	restic := "        version: \"0.17.1\"\n"
	b.requireRefused(t, replaceOnce(t, exported, restic, restic+"        env:\n          A: \"1\"\n"), false, "directory.env_invalid")
}

// Un test de santé est une commande que le conteneur exécute : le plan le
// signale tant qu'il s'ajoute ou change, et se tait quand le fichier ne le
// touche pas (R-C1-11).
func TestR_C1_11_AHealthTestIsSignalledOnlyWhenTheFileAddsOrChangesIt(t *testing.T) {
	b, exported := seeded(t)
	if plan := b.plan(t, exported, false); len(plan.Warnings) != 0 {
		t.Fatalf("a file without a health test signalled %+v", plan.Warnings)
	}
	block := func(command string) string {
		return "                health:\n                  test: [" + command + "]\n                  interval: 30\n                  timeout: 5\n                  retries: 3\n                  start_period: 0\n"
	}
	added := replaceOnce(t, exported, "                updates: hold\n", block("pg_isready")+"                updates: hold\n")
	plan := b.plan(t, added, false)
	if len(plan.Warnings) != 1 || plan.Warnings[0].Key != manifest.KeyWarnCommand || plan.Warnings[0].Value != "db : pg_isready" {
		t.Fatalf("adding a health test signalled %+v", plan.Warnings)
	}
	b.apply(t, added, false)
	if plan := b.plan(t, string(b.export(t)), false); len(plan.Warnings) != 0 || len(plan.Changes) != 0 {
		t.Fatalf("the applied file signalled %+v %v", plan.Warnings, changeLabels(plan))
	}
}

// R-D1-4 (ARB-52) : une unité à deux dossiers, avec commande, entrypoint et
// limite de mémoire, sort de l'export sans le dir, se relit sans changement,
// et un apply d'un autre champ garde les deux dossiers, leurs dir et la
// commande : le fichier n'efface aucun champ de l'unité.
func TestR_D1_4_TheFileKeepsEveryFolderAndTheCommand(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	definition := b.serviceByID(t, wikiID).Definition()
	for index := range definition.Units {
		if definition.Units[index].Name == "app" {
			definition.Units[index].DataMounts = []directory.DataMount{{Name: "data", Path: "/var/www/html"}, {Name: "uploads", Path: "/srv/uploads"}}
			definition.Units[index].Command = []string{"node", "server.js"}
			definition.Units[index].Entrypoint = []string{"/sbin/tini", "--"}
			definition.Units[index].MemoryLimitMB = 512
		}
	}
	if _, err := b.directory.UpdateService(context.Background(), wikiID, definition); err != nil {
		t.Fatal(err)
	}
	appOf := func() directory.Unit {
		for _, unit := range b.serviceByID(t, wikiID).Units {
			if unit.Name == "app" {
				return unit
			}
		}
		t.Fatal("no app")
		return directory.Unit{}
	}
	kept := appOf()
	if len(kept.DataMounts) != 2 || kept.DataMounts[1].Dir == "" {
		t.Fatalf("the directory does not hold two folders: %+v", kept.DataMounts)
	}

	exported := string(b.export(t))
	if strings.Contains(exported, "dir:") {
		t.Fatalf("the export writes a dir:\n%s", exported)
	}
	if plan := b.plan(t, exported, false); len(plan.Problems) > 0 || len(plan.Changes) > 0 {
		t.Fatalf("the export must read back as a no-op: %+v %v", plan.Problems, changeLabels(plan))
	}
	if _, _, err := b.tryApply(exported, false); !errors.Is(err, manifest.ErrNothingToApply) {
		t.Fatalf("apply of the export: %v", err)
	}

	changed := replaceOnce(t, exported, `version: "2.4.1"`, `version: "2.4.2"`)
	if applied, _ := b.apply(t, changed, false); applied.State != manifest.ApplyApplied {
		t.Fatalf("apply: %+v", applied)
	}
	after := appOf()
	if after.Version != "2.4.2" || !reflect.DeepEqual(after.DataMounts, kept.DataMounts) || !slices.Equal(after.Command, kept.Command) ||
		!slices.Equal(after.Entrypoint, kept.Entrypoint) || after.MemoryLimitMB != 512 {
		t.Fatalf("an apply of another field changed the unit:\nbefore %+v\nafter %+v", kept, after)
	}
}

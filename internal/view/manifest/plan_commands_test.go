package manifest_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// T06-20 : le fichier d'apply lit pre_deploy (par unité, une liste de
// commandes), first_start (sur le service : une unité, une commande) et
// migrates_on_start (par unité).

// Les ancres du service wiki dans l'export du banc.
const (
	wikiServiceAnchor = "            compose_project: wiki\n"
	wikiAppAnchor     = "                ports: [\"8080:3000/tcp\", \"80\"]\n"
)

func withWikiPreDeploy(t *testing.T, exported, command string) string {
	t.Helper()
	return replaceOnce(t, exported, wikiAppAnchor, wikiAppAnchor+"                pre_deploy: [["+command+"]]\n")
}

func withWikiFirstStart(t *testing.T, exported, command string) string {
	t.Helper()
	return replaceOnce(t, exported, wikiServiceAnchor, wikiServiceAnchor+"            first_start: {unit: app, command: ["+command+"]}\n")
}

// readsCommands exige que la lecture prenne le fichier sans refus.
func readsCommands(t *testing.T, text string) {
	t.Helper()
	if _, problems := manifest.Parse([]byte(text)); len(problems) != 0 {
		t.Fatalf("the file is refused: %+v", problems)
	}
}

func commandSignals(plan manifest.Plan) []string {
	var found []string
	for _, line := range warningLines(plan) {
		if strings.HasPrefix(line, manifest.KeyWarnCommand+" ") {
			found = append(found, line)
		}
	}
	return found
}

// R-C1-11 (ARB-19, W-M8) : une commande d'avant ou de premier démarrage
// ajoutée ou changée sonne manifest.warn_command en tête du plan, sur le
// service qui la porte ; rejouée telle quelle, elle ne sonne plus. Le signal
// est gardé avec le passage (le détail le relit).
func TestR_C1_11_PreDeployAndFirstStartRaiseTheCommandSignal(t *testing.T) {
	cases := map[string]struct {
		added, changed func(t *testing.T, exported string) string
	}{
		"pre_deploy": {
			added:   func(t *testing.T, e string) string { return withWikiPreDeploy(t, e, `"node", "migrate.js"`) },
			changed: func(t *testing.T, e string) string { return withWikiPreDeploy(t, e, `"sh", "-c", "env"`) },
		},
		"first_start": {
			added:   func(t *testing.T, e string) string { return withWikiFirstStart(t, e, `"wiki", "install"`) },
			changed: func(t *testing.T, e string) string { return withWikiFirstStart(t, e, `"sh", "-c", "env"`) },
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b, exported := seeded(t)
			added := c.added(t, exported)
			readsCommands(t, added)

			plan := b.plan(t, added, false)
			signals := commandSignals(plan)
			if len(signals) == 0 || !strings.Contains(signals[0], "wiki") {
				t.Fatalf("no command signal on wiki: %v", warningLines(plan))
			}
			applied, _ := b.apply(t, added, false)
			kept, err := b.manifest.GetApply(t.Context(), applied.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(kept.Warnings, func(warning manifest.Warning) bool { return warning.Key == manifest.KeyWarnCommand }) {
				t.Fatalf("the command signal is not kept with the apply: %+v", kept.Warnings)
			}

			if again := commandSignals(b.plan(t, added, false)); len(again) != 0 {
				t.Fatalf("an unchanged command rang again: %v", again)
			}
			if changed := commandSignals(b.plan(t, c.changed(t, exported), false)); len(changed) == 0 {
				t.Fatal("a changed command raised no signal")
			}
		})
	}
}

// L'export rend ce que l'apply a écrit : les trois champs reviennent tels
// quels, et un aller-retour ne crie pas.
func TestManifest_CommandsSurviveARoundTrip(t *testing.T) {
	b, exported := seeded(t)
	text := withWikiFirstStart(t, withWikiPreDeploy(t, exported, `"node", "migrate.js"`), `"wiki", "install"`)
	text = replaceOnce(t, text, wikiAppAnchor, wikiAppAnchor+"                migrates_on_start: true\n")
	readsCommands(t, text)
	b.apply(t, text, false)

	again := string(b.export(t))
	for _, want := range []string{"pre_deploy:", "migrate.js", "first_start:", "install", "migrates_on_start: true"} {
		if !strings.Contains(again, want) {
			t.Errorf("export lacks %q", want)
		}
	}
	if plan := b.plan(t, again, false); len(plan.Warnings) != 0 || len(plan.Changes) != 0 {
		t.Fatalf("a round trip changes %v and warns %v", changeLabels(plan), warningLines(plan))
	}
}

// Une valeur mal formée est un refus de lecture, à sa ligne : rien ne
// s'écrit.
func TestManifest_MalformedCommandsAreReadProblems(t *testing.T) {
	cases := map[string]struct {
		anchor, line, key string
	}{
		"pre_deploy not a list":     {wikiAppAnchor, "                pre_deploy: \"php\"\n", manifest.KeyTypeInvalid},
		"pre_deploy flat":           {wikiAppAnchor, "                pre_deploy: [php, occ]\n", manifest.KeyTypeInvalid},
		"migrates_on_start a text":  {wikiAppAnchor, "                migrates_on_start: \"yes\"\n", manifest.KeyTypeInvalid},
		"first_start without unit":  {wikiServiceAnchor, "            first_start: {command: [wiki, install]}\n", manifest.KeyTypeInvalid},
		"first_start unknown key":   {wikiServiceAnchor, "            first_start: {unit: app, command: [wiki], shell: true}\n", manifest.KeyUnknownKey},
		"first_start not a mapping": {wikiServiceAnchor, "            first_start: [app, wiki]\n", manifest.KeyTypeInvalid},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b, exported := seeded(t)
			text := replaceOnce(t, exported, c.anchor, c.anchor+c.line)
			b.requireRefused(t, text, false, c.key)
		})
	}
}

// Les bornes se jugent dans l'annuaire, comme pour les autres champs : une
// commande qui vise une unité absente est refusée par le plan, sous la clé
// du domaine.
func TestManifest_CommandsOutOfBoundsAreRefusedByTheDirectory(t *testing.T) {
	b, exported := seeded(t)
	text := withWikiFirstStart(t, exported, `"wiki", "install"`)
	text = replaceOnce(t, text, "{unit: app,", "{unit: nobody,")
	b.requireRefused(t, text, false, "directory.first_start_invalid")
}

package manifest_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// T06-24 : « variables » est une clé du service dans le fichier (D3 :
// name, birth, generator, length, aliases, required, help). Le fichier ne
// porte que des noms : ni valeur, ni source.

// wikiVariables : une tirée avec un alias, une saisie avec une aide.
var wikiVariables = []directory.Variable{
	{Name: "SMTP_PASSWORD", Required: true, Birth: directory.BirthTyped, Help: "Le mot de passe du relais", Source: directory.SourceModel},
	{Name: "DB_PASSWORD", Required: true, Birth: directory.BirthGenerated, Generator: directory.GeneratorPassword, Length: 32, Aliases: []string{"POSTGRES_PASSWORD"}},
}

// wikiVariablesBlock est ce que l'export écrit pour wikiVariables, par nom.
const wikiVariablesBlock = "            variables:\n" +
	"              - name: DB_PASSWORD\n" +
	"                birth: generated\n" +
	"                generator: password\n" +
	"                length: 32\n" +
	"                aliases: [POSTGRES_PASSWORD]\n" +
	"                required: true\n" +
	"              - name: SMTP_PASSWORD\n" +
	"                birth: typed\n" +
	"                required: true\n" +
	"                help: Le mot de passe du relais\n"

// wikiUnitsLine précède les unités de wiki : les variables s'écrivent avant.
const wikiUnitsLine = "            public_url: https://wiki.example.org\n            units:\n"

func (b *bench) withVariables(t *testing.T) {
	t.Helper()
	definition := b.serviceByID(t, wikiID).Definition()
	definition.Variables = wikiVariables
	if _, err := b.directory.UpdateService(context.Background(), wikiID, definition); err != nil {
		t.Fatal(err)
	}
}

func declaredNames(t *testing.T, b *bench) []string {
	t.Helper()
	names := []string{}
	for _, variable := range b.serviceByID(t, wikiID).Definition().Variables {
		names = append(names, variable.Name)
	}
	return names
}

// variablesChange rend le changement du champ « variables » du plan.
func variablesChange(plan manifest.Plan) (manifest.FieldChange, bool) {
	for _, change := range plan.Changes {
		for _, field := range change.Fields {
			if field.Field == "variables" {
				return field, true
			}
		}
	}
	return manifest.FieldChange{}, false
}

// L'export écrit les variables sous le service, sans source ; relu, il ne
// change rien et n'écrit rien.
func TestExport_VariablesAreWrittenAndReadBackWithoutAChange(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	b.withVariables(t)
	exported := string(b.export(t))

	if !strings.Contains(exported, wikiVariablesBlock+"            units:\n") {
		t.Fatalf("the variables are not written as D3 says:\n%s", exported)
	}
	if strings.Contains(exported, "source:") {
		t.Fatalf("the export writes a source:\n%s", exported)
	}

	before := b.snapshot(t)
	plan := b.plan(t, exported, false)
	if len(plan.Problems) > 0 || len(plan.Changes) > 0 || len(plan.Unmanaged) > 0 {
		t.Fatalf("the export must read back as a no-op:\nproblems %+v\nchanges %v", plan.Problems, changeLabels(plan))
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

	file, problems := manifest.Parse([]byte(exported))
	if len(problems) > 0 {
		t.Fatalf("the export does not parse: %+v", problems)
	}
	again, err := manifest.Encode(file, testAnnotations)
	if err != nil || string(again) != exported {
		t.Fatalf("export, parse, encode differ (%v):\n%s\n----\n%s", err, exported, again)
	}
}

// Un service sans variable n'écrit pas la clé : le doré de l'export reste
// ce qu'il est.
func TestExport_AServiceWithoutVariablesWritesNoKey(t *testing.T) {
	_, exported := seeded(t)
	if strings.Contains(exported, "variables:") {
		t.Fatalf("variables written for services that have none:\n%s", exported)
	}
}

// Ajouter une variable au fichier, puis en retirer une : le plan le dit
// par le champ « variables », l'annuaire la garde ou la perd.
func TestApply_TheFileAddsAndRemovesAVariable(t *testing.T) {
	b, exported := seeded(t)
	added := replaceOnce(t, exported, wikiUnitsLine,
		"            public_url: https://wiki.example.org\n"+
			"            variables:\n"+
			"              - name: SMTP_PASSWORD\n"+
			"                required: true\n"+
			"            units:\n")

	plan := b.plan(t, added, false)
	field, named := variablesChange(plan)
	if len(plan.Problems) > 0 || !named || field.Before != "" || field.After != "SMTP_PASSWORD (typed, required)" {
		t.Fatalf("problems %+v, variables %+v, changes %v", plan.Problems, field, changeLabels(plan))
	}
	b.apply(t, added, false)
	variables := b.serviceByID(t, wikiID).Definition().Variables
	if len(variables) != 1 || variables[0].Name != "SMTP_PASSWORD" || !variables[0].Required ||
		variables[0].Birth != directory.BirthTyped || variables[0].Source != directory.SourceOperator {
		t.Fatalf("variables %+v", variables)
	}

	b.withVariables(t)
	removed := cut(t, string(b.export(t)), "              - name: SMTP_PASSWORD\n", "            units:\n")
	plan = b.plan(t, removed, false)
	field, named = variablesChange(plan)
	if len(plan.Problems) > 0 || !named || !strings.Contains(field.Before, "SMTP_PASSWORD") || strings.Contains(field.After, "SMTP_PASSWORD") {
		t.Fatalf("problems %+v, variables %+v", plan.Problems, field)
	}
	b.apply(t, removed, false)
	if names := declaredNames(t, b); !reflect.DeepEqual(names, []string{"DB_PASSWORD"}) {
		t.Fatalf("declared %v, want DB_PASSWORD only", names)
	}
}

// Le fichier fait foi, comme pour env ou depends_on d'une unité : un
// service écrit sans « variables » n'en a plus.
func TestApply_AFileWithoutVariablesRemovesThem(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	b.withVariables(t)
	without := cut(t, string(b.export(t)), "            variables:\n", "            units:\n")

	plan := b.plan(t, without, false)
	field, named := variablesChange(plan)
	if len(plan.Problems) > 0 || !named || field.Before == "" || field.After != "" {
		t.Fatalf("problems %+v, variables %+v", plan.Problems, field)
	}
	b.apply(t, without, false)
	if names := declaredNames(t, b); len(names) != 0 {
		t.Fatalf("declared %v after a file without variables", names)
	}
}

// R-SEC-1 : une valeur n'a pas de place dans le fichier. « value » est une
// clé inconnue ; la valeur ne ressort dans aucun refus et rien n'est écrit.
// Les autres écritures fausses d'une variable sont refusées de même.
func TestParse_AVariableValueIsRefusedAndWrittenNowhere(t *testing.T) {
	b, exported := seeded(t)
	const secret = "s3cr3t-jamais-ecrit"
	variable := func(lines string) string {
		return replaceOnce(t, exported, wikiUnitsLine,
			"            public_url: https://wiki.example.org\n"+
				"            variables:\n"+
				"              - name: SMTP_PASSWORD\n"+lines+
				"            units:\n")
	}
	// Témoin : la même variable, sans la clé fautive, se lit.
	if _, problems := manifest.Parse([]byte(variable(""))); len(problems) > 0 {
		t.Fatalf("the control file is refused: %+v", problems)
	}

	withValue := variable("                value: " + secret + "\n")
	plan := b.requireRefused(t, withValue, false, manifest.KeyUnknownKey)
	shown, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(shown), secret) {
		t.Fatalf("the plan repeats the value: %s", shown)
	}
	if strings.Contains(string(b.export(t)), secret) {
		t.Fatal("the value reached the directory")
	}

	cases := map[string]string{
		"source":                variable("                source: model\n"),
		"required en texte":     variable("                required: \"yes\"\n"),
		"length en texte":       variable("                length: long\n"),
		"aliases en texte":      variable("                aliases: DB_PASS\n"),
		"variables en carte":    replaceOnce(t, exported, wikiUnitsLine, "            public_url: https://wiki.example.org\n            variables: {SMTP_PASSWORD: x}\n            units:\n"),
		"clé répétée":           variable("                help: un\n                help: deux\n"),
		"variable sans bloc":    replaceOnce(t, exported, wikiUnitsLine, "            public_url: https://wiki.example.org\n            variables: [SMTP_PASSWORD]\n            units:\n"),
		"required en majuscule": variable("                required: True\n"),
	}
	for name, text := range cases {
		if _, problems := manifest.Parse([]byte(text)); len(problems) == 0 {
			t.Errorf("%s: the file reads without a problem", name)
		}
	}
}

// Le fichier ne fait pas passer ce que la déclaration refuserait : la clé
// est celle de l'annuaire, et rien n'est écrit.
func TestPlan_AVariableTheDirectoryRefusesIsRefused(t *testing.T) {
	b, exported := seeded(t)
	short := replaceOnce(t, exported, wikiUnitsLine,
		"            public_url: https://wiki.example.org\n"+
			"            variables:\n"+
			"              - name: DB_PASSWORD\n"+
			"                birth: generated\n"+
			"                generator: hex\n"+
			"                length: 8\n"+
			"            units:\n")
	b.requireRefused(t, short, false, "directory.variables_invalid")

	app := "                version: \"2.4.1\"\n"
	clash := replaceOnce(t, short, "                length: 8\n", "                length: 32\n")
	clash = replaceOnce(t, clash, app, app+"                env:\n                  DB_PASSWORD: \"x\"\n")
	b.requireRefused(t, clash, false, "directory.variable_name_clash")
}

// L'export n'écrit pas la source : l'appliquer ne réécrit pas celle d'un nom
// gardé, et un nom neuf du fichier reste de l'opérateur.
func TestApply_AKeptVariableKeepsItsRecordedSource(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	b.withVariables(t)
	exported := string(b.export(t))
	changed := replaceOnce(t, exported, "                help: Le mot de passe du relais\n",
		"                help: Un autre mot de passe\n"+
			"              - name: API_TOKEN\n")

	b.apply(t, changed, false)

	sources := map[string]directory.VariableSource{}
	for _, variable := range b.serviceByID(t, wikiID).Definition().Variables {
		sources[variable.Name] = variable.Source
	}
	if sources["SMTP_PASSWORD"] != directory.SourceModel {
		t.Fatalf("the kept name lost its source: %v", sources)
	}
	if sources["API_TOKEN"] != directory.SourceOperator {
		t.Fatalf("a new name is not the operator's: %v", sources)
	}
}

// Un alias ajouté, changé ou retiré dans le fichier se lit dans le plan, sous
// « variables.aliases » : l'agent écrira le secret tiré sous un autre nom
// (R-D3-3), l'opérateur doit le voir avant d'appliquer (ARB-115).
func TestApply_AnAliasChangeShowsInThePlan(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	b.withVariables(t)
	exported := string(b.export(t))
	const alias = "aliases: [POSTGRES_PASSWORD]"
	if strings.Count(exported, alias) != 1 {
		t.Fatalf("the alias must appear once in the export:\n%s", exported)
	}
	for name, replacement := range map[string]string{
		"changé": "aliases: [PG_PASSWORD]", "ajouté": "aliases: [POSTGRES_PASSWORD, PG_PASSWORD]", "retiré": "aliases: []",
	} {
		plan := b.plan(t, strings.Replace(exported, alias, replacement, 1), false)
		named := false
		for _, change := range plan.Changes {
			for _, field := range change.Fields {
				named = named || field.Field == "variables.aliases"
			}
		}
		if len(plan.Problems) > 0 || !named {
			t.Errorf("alias %s: problems %+v, changes %v", name, plan.Problems, changeLabels(plan))
		}
	}
}

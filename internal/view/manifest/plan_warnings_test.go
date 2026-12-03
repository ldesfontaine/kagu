package manifest_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// Les cas de W-M8 dont le champ existe à l'étape 5 (QA-27), ajoutés à
// l'export : un service d'un dépôt nouveau dont l'adresse prend le nom de
// l'interface, une sonde vers l'API Docker de la boucle locale, un service du
// socle. pre_deploy (D2) et un fichier qui cite {{kagu:DB_PASSWORD}} (D4)
// n'ont pas encore de champ : la lecture les refuse (voir
// TestR_C1_11_FieldsNotReadYetAreRefusedNotSilent).
const (
	socleProject = `  - name: socle
    environments:
      - name: production
        services:
          - machine: app-1
            name: sso
            nature: infra
            origin: container
            units:
              - name: sso
                image: docker.io/library/traefik
                version: "3.1.2"
                container_name: sso
`
	shopService = `  - machine: app-1
    name: shop
    nature: application
    origin: container
    public_url: https://kagu.exemple.fr/join
    units:
      - name: shop
        image: registry.example.net/shop/app
        version: "1.0"
        container_name: shop
`
	dockerProbe = `  - name: docker-api
    runner: kagu
    kind: tcp
    target: 127.0.0.1:2375
    interval: 1m
    timeout: 10s
    failure_threshold: 3
    recovery_threshold: 2
`
)

// withSignals ajoute à l'export les cas de W-M8.
func withSignals(t *testing.T, exported string) string {
	t.Helper()
	text := replaceOnce(t, exported, "\nservices:\n", "\n"+socleProject+"services:\n"+shopService)
	return replaceOnce(t, text, "\nheartbeats:\n", "\n"+dockerProbe+"heartbeats:\n")
}

func warningLines(plan manifest.Plan) []string {
	lines := []string{}
	for _, warning := range plan.Warnings {
		lines = append(lines, warning.Key+" "+string(warning.Kind)+"/"+warning.Name+" "+warning.Value)
	}
	return lines
}

func TestR_C1_11_SixSignalsComeFirstBeforeTheDiff(t *testing.T) {
	b, exported := seeded(t)
	plan := b.plan(t, withSignals(t, exported), false)
	if !plan.Applicable() {
		t.Fatalf("problems: %+v", plan.Problems)
	}
	want := []string{
		"manifest.warn_new_registry service/app-1/shop registry.example.net/shop/app",
		"manifest.warn_probe_private probe/docker-api 127.0.0.1:2375",
		"manifest.warn_socle service/socle/production/sso socle",
	}
	if got := warningLines(plan); !reflect.DeepEqual(got, want) {
		t.Fatalf("warnings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// Chaque signal nomme un objet que le diff écrit.
	for _, warning := range plan.Warnings {
		if !slices.ContainsFunc(plan.Changes, func(change manifest.Change) bool {
			return change.Kind == warning.Kind && change.Name == warning.Name
		}) {
			t.Errorf("%s names %s/%s, absent from the changes %v", warning.Key, warning.Kind, warning.Name, changeLabels(plan))
		}
	}
}

// Le fichier sans les cas, face à la même base : aucun signal. Un aller-retour
// de l'export ne crie pas.
func TestR_C1_11_AnUntouchedDirectoryRaisesNoSignal(t *testing.T) {
	b, exported := seeded(t)
	if plan := b.plan(t, exported, false); len(plan.Warnings) != 0 {
		t.Fatalf("warnings on a round trip: %v", warningLines(plan))
	}
}

// Les champs que les commandes et les fichiers déclarés ajouteront ne
// passent pas sans signal : tant que leur signal n'est pas né, la lecture
// les refuse et rien ne s'écrit.
func TestR_C1_11_FieldsNotReadYetAreRefusedNotSilent(t *testing.T) {
	b, exported := seeded(t)
	for _, field := range []string{
		`pre_deploy: [["node", "migrate.js"]]`,
		"files: [{name: config.yml, path: /app/config.yml, content: \"password: '{{kagu:DB_PASSWORD}}'\"}]",
	} {
		text := replaceOnce(t, exported, "                container_name: traefik\n", "                container_name: traefik\n                "+field+"\n")
		b.requireRefused(t, text, false, manifest.KeyUnknownKey)
	}
}

// Le piège du ticket : « nouveau » se juge contre l'annuaire en base. Un
// dépôt que rien ne déploie est nouveau même cité deux fois par le fichier ;
// un dépôt qui tourne déjà ne l'est pas, même pour un service neuf. Le
// registre compte : le même nom ailleurs que sur le Hub est un autre dépôt.
func TestR_C1_11_NewRegistryIsJudgedAgainstTheDirectoryNotTheFile(t *testing.T) {
	b, exported := seeded(t)
	service := func(name, image string) string {
		return "  - machine: app-1\n    name: " + name + "\n    nature: application\n    origin: container\n    units:\n      - name: " + name +
			"\n        image: " + image + "\n        version: \"1\"\n        container_name: " + name + "\n"
	}
	text := replaceOnce(t, exported, "\nservices:\n", "\nservices:\n"+
		service("one", "registry.example.net/shop/app")+
		service("two", "registry.example.net/shop/app")+
		service("known", "postgres")+
		service("lookalike", "ghcr.io/attacker/postgres"))
	plan := b.plan(t, text, false)
	if !plan.Applicable() {
		t.Fatalf("problems: %+v", plan.Problems)
	}
	want := []string{
		"manifest.warn_new_registry service/app-1/one registry.example.net/shop/app",
		"manifest.warn_new_registry service/app-1/two registry.example.net/shop/app",
		"manifest.warn_new_registry service/app-1/lookalike ghcr.io/attacker/postgres",
	}
	if got := warningLines(plan); !reflect.DeepEqual(got, want) {
		t.Fatalf("warnings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Le réseau local se juge par egress.Private, comme à la composition ; une
// cible publique ne crie pas, ni une sonde dont la cible ne change pas.
func TestR_C1_11_ProbeToALocalAddressIsSignalled(t *testing.T) {
	b, exported := seeded(t)
	probe := func(name, kind, target string) string {
		return "  - name: " + name + "\n    kind: " + kind + "\n    target: \"" + target + "\"\n    interval: 1m\n    timeout: 10s\n"
	}
	text := replaceOnce(t, exported, "\nheartbeats:\n", "\n"+
		probe("lan", "tcp", "10.0.0.5:22")+
		probe("tailnet", "http", "http://100.64.1.2/")+
		probe("loopback-name", "http", "http://localhost:8080/health")+
		probe("loopback-v6", "tcp", "[::1]:6379")+
		probe("public", "http", "https://93.184.216.34/")+
		"heartbeats:\n")
	text = replaceOnce(t, text, "    expected_body: accepted\n", "    expected_body: accepted, still\n")
	plan := b.plan(t, text, false)
	if !plan.Applicable() {
		t.Fatalf("problems: %+v", plan.Problems)
	}
	want := []string{
		"manifest.warn_probe_private probe/lan 10.0.0.5:22",
		"manifest.warn_probe_private probe/tailnet 100.64.1.2:80",
		"manifest.warn_probe_private probe/loopback-name localhost:8080",
		"manifest.warn_probe_private probe/loopback-v6 [::1]:6379",
	}
	if got := warningLines(plan); !reflect.DeepEqual(got, want) {
		t.Fatalf("warnings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Un service qui sort du socle, ou que --prune y supprime, se signale aussi :
// le socle se lit dans la base autant que dans le fichier.
func TestR_C1_11_LeavingOrLosingTheSocleIsSignalled(t *testing.T) {
	b, exported := seeded(t)
	b.apply(t, withSignals(t, exported), false)
	current := string(b.export(t))
	moved := replaceOnce(t, current, "            name: sso\n", "            name: sso\n            title: Porte\n")
	if got := warningLines(b.plan(t, moved, false)); len(got) != 1 || !strings.HasPrefix(got[0], "manifest.warn_socle service/socle/production/sso") {
		t.Fatalf("edit in the socle: %v", got)
	}
	start := strings.LastIndex(current[:strings.Index(current, "    name: socle\n")], "  - id: ")
	end := strings.Index(current[start:], "\nservices:\n") + start + 1
	pruned := current[:start] + current[end:]
	got := warningLines(b.plan(t, pruned, true))
	if len(got) != 1 || !strings.HasPrefix(got[0], "manifest.warn_socle service/socle/production/sso") {
		t.Fatalf("prune of the socle: %v", got)
	}

	// FIX-ARB29-SOCLE : la base le tient dans « socle », le fichier le range
	// dans un autre projet (même identifiant, autre nom) ; seul le juge de la
	// base (directory.EnvironmentOfTheBase) le reconnaît encore.
	elsewhere := replaceOnce(t, moved, "    name: socle\n", "    name: partage\n")
	got = warningLines(b.plan(t, elsewhere, false))
	if len(got) != 1 || !strings.HasPrefix(got[0], "manifest.warn_socle service/partage/production/sso") {
		t.Fatalf("edit of a service the file moved out of the socle: %v", got)
	}
}

// Le garde-fou du cas ci-dessus : renommer seul le projet, sans toucher à ses
// services, ne dit rien du socle ; et un service d'un autre projet ne s'y
// confond pas (R-C1-11 : « tout service du projet socle », pas tout projet
// renommé).
func TestR_C1_11_RenamedSocleWithoutServiceChangeRaisesNoSocleSignal(t *testing.T) {
	b, exported := seeded(t)
	b.apply(t, withSignals(t, exported), false)
	current := string(b.export(t))
	renamed := replaceOnce(t, current, "    name: socle\n", "    name: partage\n")
	for _, line := range warningLines(b.plan(t, renamed, false)) {
		if strings.HasPrefix(line, "manifest.warn_socle") {
			t.Fatalf("a project rename alone signalled the socle: %s", line)
		}
	}
	other := replaceOnce(t, current, "            name: wiki\n", "            name: wiki\n            title: Autre\n")
	for _, line := range warningLines(b.plan(t, other, false)) {
		if strings.HasPrefix(line, "manifest.warn_socle") {
			t.Fatalf("an edit outside the socle signalled it: %s", line)
		}
	}
}

// Le second piège : les signaux sont dans l'empreinte. La même liste de
// changements avec d'autres signaux est un autre plan : l'opérateur n'a pas
// confirmé ce qu'il n'a pas lu, et rien ne s'écrit.
func TestR_C1_11_SignalsAreInThePlanHash(t *testing.T) {
	b, exported := seeded(t)
	text := withSignals(t, exported)
	before := b.plan(t, text, false)
	// Un service de l'annuaire que le fichier ne cite pas prend le dépôt de « shop » :
	// il n'est plus nouveau, son signal tombe, la liste des changements ne bouge pas.
	known := directory.ServiceDefinition{
		MachineID: remoteID, Name: "known", Nature: directory.NatureApplication, Origin: directory.OriginContainer,
		Units: []directory.UnitDefinition{{Name: "known", ContainerName: "known", Image: "registry.example.net/shop/app", Version: "1.0"}},
	}
	if _, err := b.directory.CreateService(context.Background(), known); err != nil {
		t.Fatal(err)
	}
	after := b.plan(t, text, false)
	if !reflect.DeepEqual(before.Changes, after.Changes) || len(after.Warnings) != len(before.Warnings)-1 {
		t.Fatalf("a known registry must drop one signal and no change: %v → %v", warningLines(before), warningLines(after))
	}
	if before.Hash == after.Hash {
		t.Fatal("a new signal kept the plan hash")
	}
	_, _, err := b.manifest.Apply(context.Background(), manifest.Request{File: []byte(text), FileName: "kagu.yaml", PlanHash: before.Hash}, testActor)
	if err != manifest.ErrPlanChanged {
		t.Fatalf("apply of a plan confirmed without its signal: %v", err)
	}
	if calls := b.writes.written(); len(calls) > 0 {
		t.Fatalf("wrote %v", calls)
	}
}

// R-C1-11 : les signaux se gardent avec le plan du passage, que le détail
// montre en tête.
func TestR_C1_11_SignalsAreKeptWithTheApply(t *testing.T) {
	b, exported := seeded(t)
	applied, plan := b.apply(t, withSignals(t, exported), false)
	found, err := b.manifest.GetApply(context.Background(), applied.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(found.Warnings, plan.Warnings) || len(found.Warnings) != 3 {
		t.Fatalf("kept warnings %+v, want %+v", found.Warnings, plan.Warnings)
	}
}

// QA-27 : chaque signal né lit un champ que la lecture connaît ; chaque
// signal à venir attend un champ qu'elle refuse encore. Le jour où D1, D2 ou
// D4 fait lire son champ, ce test rougit tant que le signal n'est pas né.
func TestR_C1_11_SignalsFollowTheFieldsTheFileReads(t *testing.T) {
	born := map[string][]string{
		manifest.KeyWarnNewRegistry:   {"unit.image"},
		manifest.KeyWarnRegistryLocal: {"unit.image"},
		manifest.KeyWarnCommand:       {"unit.command", "unit.entrypoint", "unit.health"},
		manifest.KeyWarnProbePrivate:  {"probe.target"},
		manifest.KeyWarnSocle:         {"project.name"},
	}
	pending := map[string][]string{
		// Né avec command et entrypoint (T06-10) et health (T06-36) ; D2 y ajoute ses champs.
		"manifest.warn_command": {"unit.pre_deploy", "unit.first_start"},
		// D4.
		"manifest.warn_file_secret": {"unit.files"},
		// D5 : l'adresse hors du domaine de base de sa machine, rien d'autre : le nom
		// de l'interface et l'hôte d'un autre service sont des refus (R-ADR-8,
		// address.host_reserved, address.host_taken), pas un signal. Le champ
		// `addresses` du fichier (ARB-33) et le domaine de base (T07-06) la
		// font naître ; une public_url y est lue, jamais appliquée, et ne se
		// signale pas.
		"manifest.warn_address": {"service.addresses"},
	}
	keys := make([]string, 0, len(born))
	for key := range born {
		keys = append(keys, key)
	}
	if slices.Sort(keys); !slices.Equal(keys, slices.Sorted(slices.Values(manifest.WarningKeys()))) {
		t.Fatalf("born signals %v, want the plan's %v", keys, manifest.WarningKeys())
	}
	for key, fields := range born {
		for _, field := range fields {
			if !fieldIsRead(t, field) {
				t.Errorf("%s reads %s, which the file no longer reads", key, field)
			}
		}
	}
	for key, fields := range pending {
		for _, field := range fields {
			if fieldIsRead(t, field) {
				t.Errorf("the file now reads %s: %s must be born in plan_warnings.go", field, key)
			}
		}
	}
}

// fieldIsRead dit si la lecture connaît le champ « bloc.clé » : un fichier
// qui le donne ne reçoit pas « clé inconnue ».
func fieldIsRead(t *testing.T, field string) bool {
	t.Helper()
	block, key, _ := strings.Cut(field, ".")
	entries := map[string]string{
		"project": "projects:\n  - name: p\n    " + key + ": x\n",
		"service": "services:\n  - name: s\n    " + key + ": x\n",
		"unit":    "services:\n  - name: s\n    units:\n      - name: u\n        " + key + ": x\n",
		"probe":   "probes:\n  - name: p\n    " + key + ": x\n",
	}
	entry, known := entries[block]
	if !known {
		t.Fatalf("no entry for the block of %s", field)
	}
	_, problems := manifest.Parse([]byte("version: 2\n" + entry))
	return !slices.ContainsFunc(problems, func(problem manifest.Problem) bool {
		return problem.Key == manifest.KeyUnknownKey || problem.Key == manifest.KeySectionUnsupported
	})
}

// R-D1-16 : le plan d'un fichier signale une image dont le registre est
// local, que la déclaration refuserait à un jeton. Un registre public ne se
// signale pas, et une image qui reste ne se rejuge pas.
func TestR_D1_16_APlanNamesALocalRegistry(t *testing.T) {
	b, exported := seeded(t)
	service := func(name, image string) string {
		return "  - machine: app-1\n    name: " + name + "\n    nature: application\n    origin: container\n    units:\n      - name: " + name +
			"\n        image: " + image + "\n        version: \"1\"\n        container_name: " + name + "\n"
	}
	registryLocal := func(plan manifest.Plan) []string {
		lines := []string{}
		for _, line := range warningLines(plan) {
			if strings.HasPrefix(line, manifest.KeyWarnRegistryLocal) {
				lines = append(lines, line)
			}
		}
		return lines
	}
	text := replaceOnce(t, exported, "\nservices:\n", "\nservices:\n"+
		service("lan", "127.0.0.1:5000/shop/app")+
		service("hub", "ghcr.io/shop/app"))
	plan := b.plan(t, text, false)
	if !plan.Applicable() {
		t.Fatalf("problems: %+v", plan.Problems)
	}
	want := []string{"manifest.warn_registry_local service/app-1/lan 127.0.0.1:5000"}
	if got := registryLocal(plan); !reflect.DeepEqual(got, want) {
		t.Fatalf("registry warnings %v, want %v", got, want)
	}
	if _, _, err := b.tryApply(text, false); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if got := registryLocal(b.plan(t, text, false)); len(got) != 0 {
		t.Fatalf("an image that stays is judged again: %v", got)
	}
}

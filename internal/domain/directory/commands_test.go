package directory_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les commandes d'une déclaration : pre_deploy par unité (4 commandes au
// plus, 16 arguments de 256 octets), first_start sur le service (une unité,
// une commande en liste), migrates_on_start par unité.

func sixteenArguments() []string {
	arguments := make([]string, 16)
	for index := range arguments {
		arguments[index] = strings.Repeat("a", 256)
	}
	return arguments
}

// withCommands rend la déclaration avec cette commande de premier démarrage
// et ces réglages d'unités (par nom).
func withCommands(definition directory.ServiceDefinition, first *agentwire.UnitCommand, units map[string]func(*directory.UnitDefinition)) directory.ServiceDefinition {
	definition.FirstStart = first
	for index := range definition.Units {
		if change, found := units[definition.Units[index].Name]; found {
			change(&definition.Units[index])
		}
	}
	return definition
}

func preDeploy(commands ...[]string) func(*directory.UnitDefinition) {
	return func(unit *directory.UnitDefinition) { unit.PreDeploy = commands }
}

func migratesOnStart(unit *directory.UnitDefinition) { unit.MigratesOnStart = true }

// Juste aux bornes, la déclaration s'écrit et se relit telle quelle.
func TestCommands_AtTheBoundsAreKeptAsDeclared(t *testing.T) {
	b := newBench(t)
	full := sixteenArguments()
	definition := withCommands(composeDefinition(remoteID), &agentwire.UnitCommand{Unit: "app", Command: full},
		map[string]func(*directory.UnitDefinition){"app": func(unit *directory.UnitDefinition) {
			preDeploy(full, full, full, full)(unit)
			migratesOnStart(unit)
		}})
	created := mustCreate(t, b, definition)
	read, err := b.db.GetDeclaredService(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(read.FirstStart, definition.FirstStart) {
		t.Errorf("first_start read back %+v", read.FirstStart)
	}
	app := read.Definition().Units[0]
	if !reflect.DeepEqual(app.PreDeploy, [][]string{full, full, full, full}) || !app.MigratesOnStart {
		t.Errorf("app read back with %d commands, migrates_on_start %v", len(app.PreDeploy), app.MigratesOnStart)
	}
	if read.Definition().Units[1].MigratesOnStart || read.Definition().Units[1].PreDeploy != nil {
		t.Error("db gained commands")
	}
	if read.FirstStartDone {
		t.Error("first_start_done set by a declaration")
	}
}

// Sécurité : hors des bornes, ou une unité qui n'est pas du service, ou un
// octet nul (exec le couperait), la déclaration est refusée et rien ne
// s'écrit. Le même juge vaut pour la création et la modification.
func TestCommands_OutOfBoundsAreRefused(t *testing.T) {
	seventeen := append(sixteenArguments(), "x")
	cases := map[string]struct {
		first *agentwire.UnitCommand
		units map[string]func(*directory.UnitDefinition)
		want  error
	}{
		"five commands":            {units: map[string]func(*directory.UnitDefinition){"app": preDeploy([]string{"1"}, []string{"2"}, []string{"3"}, []string{"4"}, []string{"5"})}, want: directory.ErrPreDeployInvalid},
		"seventeen arguments":      {units: map[string]func(*directory.UnitDefinition){"app": preDeploy(seventeen)}, want: directory.ErrPreDeployInvalid},
		"an argument of 257 bytes": {units: map[string]func(*directory.UnitDefinition){"app": preDeploy([]string{strings.Repeat("a", 257)})}, want: directory.ErrPreDeployInvalid},
		"an empty command":         {units: map[string]func(*directory.UnitDefinition){"app": preDeploy([]string{})}, want: directory.ErrPreDeployInvalid},
		"an empty argument":        {units: map[string]func(*directory.UnitDefinition){"app": preDeploy([]string{"php", ""})}, want: directory.ErrPreDeployInvalid},
		"a nul byte":               {units: map[string]func(*directory.UnitDefinition){"app": preDeploy([]string{"a\x00b"})}, want: directory.ErrPreDeployInvalid},
		"a new line":               {units: map[string]func(*directory.UnitDefinition){"app": preDeploy([]string{"a\nb"})}, want: directory.ErrPreDeployInvalid},
		"first_start of no unit":   {first: &agentwire.UnitCommand{Unit: "cache", Command: []string{"true"}}, want: directory.ErrFirstStartInvalid},
		"first_start empty":        {first: &agentwire.UnitCommand{Unit: "app", Command: []string{}}, want: directory.ErrFirstStartInvalid},
		"first_start too long":     {first: &agentwire.UnitCommand{Unit: "app", Command: seventeen}, want: directory.ErrFirstStartInvalid},
		"first_start nul byte":     {first: &agentwire.UnitCommand{Unit: "app", Command: []string{"a\x00b"}}, want: directory.ErrFirstStartInvalid},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			definition := withCommands(composeDefinition(remoteID), c.first, c.units)
			if _, err := b.directory.CreateService(context.Background(), definition); !errors.Is(err, c.want) {
				t.Fatalf("created: %v, want %v", err, c.want)
			}
			found, err := b.db.ListDeclaredServices(context.Background(), directory.Filter{})
			if err != nil || len(found) != 0 {
				t.Fatalf("services %d, %v", len(found), err)
			}
			existing := mustCreate(t, b, composeDefinition(remoteID))
			if _, err := b.directory.UpdateService(context.Background(), existing.ID, definition); !errors.Is(err, c.want) {
				t.Fatalf("updated: %v, want %v", err, c.want)
			}
		})
	}
}

// Une commande ne vit que dans un service Compose, celui que Kagu déploie.
func TestCommands_OnlyForAComposeService(t *testing.T) {
	definition := directory.ServiceDefinition{
		MachineID: remoteID, Name: "whoami", Nature: directory.NatureApplication, Origin: directory.OriginContainer,
		Units: []directory.UnitDefinition{{Name: "whoami", Image: "traefik/whoami", ContainerName: "whoami", MigratesOnStart: true}},
	}
	if err := definition.Complete().Validate(); !errors.Is(err, directory.ErrPreDeployInvalid) {
		t.Fatalf("migrates_on_start on a single container: %v", err)
	}
	definition.Units[0].MigratesOnStart = false
	definition.FirstStart = &agentwire.UnitCommand{Unit: "whoami", Command: []string{"true"}}
	if err := definition.Complete().Validate(); !errors.Is(err, directory.ErrFirstStartInvalid) {
		t.Fatalf("first_start on a single container: %v", err)
	}
}

// R-D1-15 (T06-15) : par jeton, pre_deploy, first_start et migrates_on_start
// changent ce que le service exécute : jamais sûrs.
func TestR_D1_15_CommandsAreNeverSafeByToken(t *testing.T) {
	for name, change := range map[string]struct {
		first *agentwire.UnitCommand
		units map[string]func(*directory.UnitDefinition)
	}{
		"pre_deploy":        {units: map[string]func(*directory.UnitDefinition){"app": preDeploy([]string{"sh", "-c", "env"})}},
		"first_start":       {first: &agentwire.UnitCommand{Unit: "app", Command: []string{"true"}}},
		"migrates_on_start": {units: map[string]func(*directory.UnitDefinition){"app": migratesOnStart}},
	} {
		t.Run(name, func(t *testing.T) {
			after := withCommands(declared(), change.first, change.units)
			safe, redefines := directory.Classify(declared(), after)
			if len(safe) != 0 || len(redefines) == 0 {
				t.Fatalf("safe %v, redefines %v", fieldNames(safe), fieldNames(redefines))
			}
		})
	}
}

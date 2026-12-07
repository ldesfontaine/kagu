package server

import (
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T06-15 : ce que le corps de l'API ne porte pas encore. Chaque pont pose un
// champ de la déclaration ; le réécrire quand le corps le porte (poser le
// champ, retirer le t.Skip), sans toucher aux tests qui l'appellent.
// declaredServiceRequestOf (api_directory_gaps.go) doit alors porter le
// champ jusqu'au corps. Reste en saut : join_proxy.

// withFirstUnit rend une copie de la déclaration dont la première unité est
// éditée ; la déclaration reçue et ses tranches ne bougent pas.
func withFirstUnit(definition directory.ServiceDefinition, edit func(*directory.UnitDefinition)) directory.ServiceDefinition {
	definition.Units = slices.Clone(definition.Units)
	edit(&definition.Units[0])
	return definition
}

func declareWithCommand(t *testing.T, definition directory.ServiceDefinition, command []string) directory.ServiceDefinition {
	t.Helper()
	return withFirstUnit(definition, func(unit *directory.UnitDefinition) { unit.Command = command })
}

func declareWithHealthTest(t *testing.T, definition directory.ServiceDefinition, test []string) directory.ServiceDefinition {
	t.Helper()
	return withFirstUnit(definition, func(unit *directory.UnitDefinition) {
		// Bornes valides : seul le test change, sinon la déclaration serait
		// refusée en 422 avant d'être jugée.
		health := agentwire.ComposeHealth{IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 3}
		if unit.Health != nil {
			health = *unit.Health
		}
		health.Test = test
		unit.Health = &health
	})
}

func declareWithEnvValue(t *testing.T, definition directory.ServiceDefinition, name, value string) directory.ServiceDefinition {
	t.Helper()
	return withFirstUnit(definition, func(unit *directory.UnitDefinition) {
		unit.Env = maps.Clone(unit.Env)
		if unit.Env == nil {
			unit.Env = map[string]string{}
		}
		unit.Env[name] = value
	})
}

func declareWithJoinProxy(t *testing.T, definition directory.ServiceDefinition) directory.ServiceDefinition {
	t.Helper()
	t.Skip("PREP T06-15 : en attente du code (UnitDefinition.JoinProxy vient de T06-11)")
	return definition
}

func declareWithFile(t *testing.T, definition directory.ServiceDefinition, path, content string) directory.ServiceDefinition {
	t.Helper()
	return withFirstUnit(definition, func(unit *directory.UnitDefinition) {
		unit.Files = append(slices.Clone(unit.Files), directory.FileDefinition{Name: filepath.Base(path), Path: path, Content: content})
	})
}

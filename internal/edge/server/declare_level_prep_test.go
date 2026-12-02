package server

import (
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// T06-15 : ce que le corps de l'API ne porte pas encore. Chaque pont pose un
// champ de la déclaration ; le réécrire quand le corps le porte (poser le
// champ, retirer le t.Skip), sans toucher aux tests qui l'appellent.
// declaredServiceRequestOf (api_directory_gaps.go) doit alors porter le
// champ jusqu'au corps.

func declareWithCommand(t *testing.T, definition directory.ServiceDefinition, command []string) directory.ServiceDefinition {
	t.Helper()
	_ = command
	t.Skip("PREP T06-15 : en attente du code (UnitDefinition.Command vient de T06-10)")
	return definition
}

func declareWithHealthTest(t *testing.T, definition directory.ServiceDefinition, test []string) directory.ServiceDefinition {
	t.Helper()
	_ = test
	t.Skip("T06-15 : le corps de l'API (unitRequest) ne porte pas encore health")
	return definition
}

func declareWithEnvValue(t *testing.T, definition directory.ServiceDefinition, name, value string) directory.ServiceDefinition {
	t.Helper()
	_, _ = name, value
	t.Skip("T06-15 : le corps de l'API (unitRequest) ne porte pas encore env")
	return definition
}

func declareWithJoinProxy(t *testing.T, definition directory.ServiceDefinition) directory.ServiceDefinition {
	t.Helper()
	t.Skip("PREP T06-15 : en attente du code (UnitDefinition.JoinProxy vient de T06-11)")
	return definition
}

func declareWithFile(t *testing.T, definition directory.ServiceDefinition, path, content string) directory.ServiceDefinition {
	t.Helper()
	_, _ = path, content
	t.Skip("PREP T06-15 : en attente du code (les fichiers déclarés viennent de T06-31)")
	return definition
}

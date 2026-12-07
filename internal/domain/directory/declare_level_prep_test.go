package directory

import (
	"path/filepath"
	"slices"
	"testing"
)

// T06-15 : les champs que T06-10, T06-11, T06-24 et T06-31 ajoutent à la
// déclaration n'existent pas encore. Chaque pont pose le champ quand il
// existe : le réécrire alors (affecter le champ, retirer le t.Skip), sans
// toucher aux tests qui l'appellent.

func levelCommand(t *testing.T, unit UnitDefinition, command []string) UnitDefinition {
	t.Helper()
	_ = command
	t.Skip("PREP T06-15 : en attente du code (UnitDefinition.Command vient de T06-10)")
	return unit
}

func levelEntrypoint(t *testing.T, unit UnitDefinition, entrypoint []string) UnitDefinition {
	t.Helper()
	_ = entrypoint
	t.Skip("PREP T06-15 : en attente du code (UnitDefinition.Entrypoint vient de T06-10)")
	return unit
}

func levelJoinProxy(t *testing.T, unit UnitDefinition) UnitDefinition {
	t.Helper()
	t.Skip("PREP T06-15 : en attente du code (UnitDefinition.JoinProxy vient de T06-11)")
	return unit
}

// levelDeclaredFile ajoute un fichier déclaré (D4) au chemin donné, avec ce
// contenu.
func levelDeclaredFile(t *testing.T, unit UnitDefinition, path, content string) UnitDefinition {
	t.Helper()
	unit.Files = append(slices.Clone(unit.Files), FileDefinition{Name: filepath.Base(path), Path: path, Content: content})
	return unit
}

// levelVariableNames pose les noms de variables déclarés du service (D3),
// sans valeur.
func levelVariableNames(t *testing.T, definition ServiceDefinition, names []string) ServiceDefinition {
	t.Helper()
	_ = names
	t.Skip("PREP T06-15 : en attente du code (les noms de variables viennent de T06-24, P4 de sa préparation)")
	return definition
}

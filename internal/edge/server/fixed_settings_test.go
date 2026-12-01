package server

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// R-MODE-2 (D1 R-D1-13) : les quatre réglages fixes ne se déclarent pas. Un
// champ déclarable se retire ; aucun type par lequel une unité se déclare,
// de l'annuaire au fichier d'apply, ne porte l'un d'eux, ni par son nom Go
// ni par ses étiquettes json, yaml ou toml. PREP T06-09 : vert dès
// aujourd'hui (garde) ; il doit le rester quand les champs entrent dans
// composeService, qui n'est pas un type de déclaration.
func TestR_MODE_2_AFixedSettingIsNeverDeclared(t *testing.T) {
	declarations := []reflect.Type{
		reflect.TypeFor[agentwire.ComposeUnit](),
		reflect.TypeFor[directory.Unit](),
		reflect.TypeFor[directory.UnitDefinition](),
		reflect.TypeFor[manifest.Unit](),
	}
	for _, declaration := range declarations {
		t.Run(declaration.String(), func(t *testing.T) {
			for _, found := range declaredFixedSettings(declaration, map[reflect.Type]bool{}) {
				t.Error(found)
			}
		})
	}
}

// Le témoin : le garde voit un champ qui déclarerait un réglage, par son nom
// comme par son étiquette ; sans lui, un garde qui ne cherche rien serait vert.
func TestR_MODE_2_TheGuardSeesADeclaredFixedSetting(t *testing.T) {
	type hostile struct {
		CapDrop []string
		Tagged  int `json:"pids_limit"`
		Nested  *struct {
			Logging string `yaml:"logging"`
		}
		Fine string
	}
	if found := declaredFixedSettings(reflect.TypeFor[hostile](), map[reflect.Type]bool{}); len(found) != 3 {
		t.Fatalf("found %v", found)
	}
}

// Les noms que la fiche donne aux quatre réglages et à ce qu'ils règlent,
// sans séparateur ni casse.
var fixedSettingNames = []string{"capdrop", "capadd", "capabilit", "securityopt", "privilege", "nonewprivileges", "pidslimit", "pidlimit", "logging", "logdriver", "logopt", "maxsize", "maxfile"}

func declaredFixedSettings(declared reflect.Type, seen map[reflect.Type]bool) (found []string) {
	for declared.Kind() == reflect.Pointer || declared.Kind() == reflect.Slice || declared.Kind() == reflect.Map {
		declared = declared.Elem()
	}
	if declared.Kind() != reflect.Struct || seen[declared] {
		return nil
	}
	seen[declared] = true
	for index := range declared.NumField() {
		field := declared.Field(index)
		names := []string{field.Name, field.Tag.Get("json"), field.Tag.Get("yaml"), field.Tag.Get("toml")}
	names:
		for _, name := range names {
			flat := strings.ToLower(strings.NewReplacer("_", "", "-", "", ",omitempty", "").Replace(name))
			for _, fixed := range fixedSettingNames {
				if strings.Contains(flat, strings.ToLower(fixed)) {
					found = append(found, fmt.Sprintf("%s.%s (%q) declares a fixed setting", declared, field.Name, name))
					break names
				}
			}
		}
		found = append(found, declaredFixedSettings(field.Type, seen)...)
	}
	return found
}

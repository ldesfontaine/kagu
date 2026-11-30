package manifest_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory/directorytest"
)

// nameCaseFile écrit un fichier où le service existant et le voulu sont
// déclarés côte à côte, chacun dans son rangement.
func nameCaseFile(c directorytest.NameCase) string {
	wantedMachine := "app-1"
	if !c.SameMachine {
		wantedMachine = "kagu"
	}
	entries := map[string][]string{}
	entries[c.Existing] = append(entries[c.Existing], nameCaseService("app-1", 1))
	entries[c.Wanted] = append(entries[c.Wanted], nameCaseService(wantedMachine, 2))

	var text strings.Builder
	text.WriteString("version: 2\nmachines:\n  - name: app-1\n  - name: kagu\nprojects:\n")
	for _, environment := range []string{directorytest.EnvA, directorytest.EnvB} {
		fmt.Fprintf(&text, "  - name: project-%s\n    environments:\n      - name: production\n        services:\n", strings.ToLower(environment))
		text.WriteString(indented(entries[environment], "          "))
	}
	text.WriteString("services:\n")
	text.WriteString(indented(entries[directorytest.Unplaced], "  "))
	return text.String()
}

func indented(entries []string, indent string) string {
	return strings.ReplaceAll(strings.Join(entries, ""), "@", indent)
}

// nameCaseService : un service wiki ; @ marque l'indentation que lui donne
// son rangement.
func nameCaseService(machine string, index int) string {
	return fmt.Sprintf(`@- machine: %s
@  name: wiki
@  nature: application
@  origin: container
@  units:
@    - name: web
@      image: nginx
@      version: "1.27"
@      container_name: wiki-%d
`, machine, index)
}

// R-C1-3 : la table de cas est jouée contre le plan d'apply.
func TestR_C1_3_TheNameTableHoldsInThePlan(t *testing.T) {
	for _, c := range directorytest.NameCases {
		t.Run(c.Name, func(t *testing.T) {
			b := newBench(t)
			text := nameCaseFile(c)
			if c.Clash {
				// Deux du même rangement, le fichier le refuse avant le plan
				// des noms ; l'autre paire, c'est refuseUnplacedBesidePlaced.
				key := "directory.name_taken"
				if c.Existing == c.Wanted {
					key = "manifest.name_duplicate"
				}
				b.requireRefused(t, text, false, key)
				return
			}
			if plan := b.plan(t, text, false); len(plan.Problems) > 0 {
				t.Fatalf("problems %v\n%s", problemKeys(plan), text)
			}
		})
	}
}

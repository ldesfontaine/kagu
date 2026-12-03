package agentwire

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// cycleJudge : le nom de la fonction de compose.go qui dit si les
// dépendances d'un service forment une boucle (T06-36). C'est elle, et elle
// seule, que l'annuaire et le rendu appellent. Une fonction booléenne dont
// la valeur vraie dit « sans cycle » ; si le code la nomme autrement, ce nom
// est la seule ligne à changer ici (PREP-T06-36.md, étape 1).
const cycleJudge = "IsComposeDependsOnAcyclic"

// Les trois tests qui doivent rougir quand la fonction ne juge plus rien :
// un par côté, dans trois paquets.
var cycleTests = map[string]string{
	"./internal/wire/agentwire/":   "TestR_D1_3_ADependsOnCycleIsRefusedAtTheRender",
	"./internal/domain/directory/": "TestR_D1_3_ADependsOnCycleIsRefusedAtTheDeclaration",
	"./internal/domain/deploy/":    "TestR_D1_3_ADependsOnCycleIsRefusedAtTheServerRender",
}

// Mutation de R-D1-3 (ARB-48) : la fonction du cycle rend toujours « sans
// cycle » (rouge attendu des deux côtés), et sans mutation les mêmes tests
// passent (vert). Prouve qu'il n'y a qu'un juge : si l'annuaire ou le rendu
// en avait un second, il resterait vert sous la mutation. La mutation passe
// par go test -overlay : aucun fichier du dépôt ne change.
func TestR_D1_3_MutationTheCycleJudgeIsTheOnlyOne(t *testing.T) {
	if testing.Short() {
		t.Skip("compile trois paquets : hors -short")
	}
	source, err := os.ReadFile("compose.go")
	if err != nil {
		t.Fatal(err)
	}
	signature := regexp.MustCompile(`(?m)^func ` + cycleJudge + `\(.*\) bool \{\n`)
	if !signature.Match(source) {
		t.Skip("PREP T06-36 : en attente du code (" + cycleJudge + " n'existe pas dans compose.go)")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go n'est pas dans le PATH")
	}
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	scratch := t.TempDir()
	mutant := filepath.Join(scratch, "compose.go")
	mutated := signature.ReplaceAllFunc(source, func(head []byte) []byte { return append(bytes.Clone(head), "\treturn true\n"...) })
	if err := os.WriteFile(mutant, mutated, 0o600); err != nil {
		t.Fatal(err)
	}
	overlay := filepath.Join(scratch, "overlay.json")
	replace, err := json.Marshal(map[string]map[string]string{"Replace": {filepath.Join(root, "internal", "wire", "agentwire", "compose.go"): mutant}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(overlay, replace, 0o600); err != nil {
		t.Fatal(err)
	}

	run := func(flags ...string) map[string]string {
		results := map[string]string{}
		for packagePath, name := range cycleTests {
			arguments := append([]string{"test", "-count=1"}, flags...)
			arguments = append(arguments, "-run", "^"+name+"$", packagePath)
			command := exec.Command("go", arguments...) // #nosec G204 -- arguments fixes, go du PATH.
			command.Dir = root
			var output bytes.Buffer
			command.Stdout, command.Stderr = &output, &output
			err := command.Run()
			switch {
			case err == nil && strings.Contains(output.String(), "no tests to run"):
				results[name] = "absent"
			case err == nil:
				results[name] = "green"
			case strings.Contains(output.String(), "--- FAIL: "+name):
				results[name] = "red"
			default:
				results[name] = "broken: " + output.String()
			}
		}
		return results
	}
	for name, got := range run() {
		if got != "green" {
			t.Errorf("without the mutation, %s is %s, want green", name, got)
		}
	}
	for name, got := range run("-overlay=" + overlay) {
		if got != "red" {
			t.Errorf("with the cycle judge always saying « no cycle », %s is %s, want red", name, got)
		}
	}
}

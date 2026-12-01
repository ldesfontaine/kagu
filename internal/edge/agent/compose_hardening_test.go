package agent

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// PREP T06-09 : R-D1-13 côté agent. Les remplacements et le bloc fixe sont
// ceux d'agentwire (testdata/compose/hardening/) : un seul fichier attendu,
// deux lecteurs. Rouge tant que les dorés n'ont pas les quatre lignes.
func readHardeningBlock(t *testing.T) string {
	t.Helper()
	block, err := os.ReadFile(filepath.Join(composeGoldenDir, "hardening", "block.yml")) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	return string(block)
}

// R-D1-13 : un fichier signé par la vraie clé, sans l'une des quatre lignes
// ou avec une autre valeur, est refusé par l'agent (bad_order) : rien n'est
// écrit. Le doré, signé par le même banc, passe.
func TestR_D1_13_EveryUnitCarriesTheFourFixedSettings(t *testing.T) {
	block := readHardeningBlock(t)
	golden, order := readGolden(t, "nextcloud"), readGoldenOrders(t)["nextcloud"]
	if !strings.Contains(golden, block) {
		t.Fatal("the golden file has no fixed block yet: the refusals below would prove nothing")
	}
	content, err := os.ReadFile(filepath.Join(composeGoldenDir, "hardening", "variants.json"))
	if err != nil {
		t.Fatal(err)
	}
	var variants []forbiddenVariant
	if err := json.Unmarshal(content, &variants); err != nil || len(variants) == 0 {
		t.Fatalf("variants %d: %v", len(variants), err)
	}
	// Un fichier d'avant T06-09 : le bloc ôté de chaque unité.
	variants = append(variants, forbiddenVariant{Name: "no-fixed-line-at-all"})
	f := newDockerFlow(t, "docker.deploy")
	seq := int64(0)
	for _, variant := range variants {
		t.Run(variant.Name, func(t *testing.T) {
			compose := strings.ReplaceAll(golden, block, "")
			if variant.Find != "" {
				if !strings.Contains(golden, variant.Find) {
					t.Fatalf("%q is no longer in the golden file", variant.Find)
				}
				compose = strings.Replace(golden, variant.Find, variant.Replace, 1)
			}
			if compose == golden {
				t.Fatal("the variant changes nothing")
			}
			seq++
			body := longOrder(seq, agentwire.KindDockerDeploy, goldenParams(order, compose))
			f.runner.receive(f.signed(t, body))
			results := f.until(t, body.RunID)
			if len(results) != 1 || results[0].State != agentwire.ActionFailed || results[0].Reason != agentwire.ReasonBadOrder {
				t.Fatalf("results %+v", results)
			}
			if _, err := os.Lstat(f.root); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("a refused order touched the root: %v", err)
			}
		})
	}
	seq++
	body := longOrder(seq, agentwire.KindDockerDeploy, goldenParams(order, golden))
	f.runner.receive(f.signed(t, body))
	if results := f.until(t, body.RunID); results[len(results)-1].State != agentwire.ActionSucceeded {
		t.Fatalf("the golden file, signed by the same bench: %+v", results)
	}
	if written, err := os.ReadFile(f.path("nextcloud", "compose.yml")); err != nil || string(written) != golden {
		t.Fatalf("written compose.yml differs from the golden file (%v)", err)
	}
}

package agentwire

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Les fichiers hostiles de R-D1-3 sont des remplacements appliqués au doré
// nextcloud.yml au moment du test : ils suivent le doré quand T06-09 lui
// ajoute ses lignes fixes, au lieu de rester refusés pour une autre raison.
// internal/edge/agent lit le même fichier et signe chaque variante.
const forbiddenVariantsFile = "testdata/compose/forbidden/variants.json"

type forbiddenVariant struct {
	Name    string `json:"name"`
	Find    string `json:"find"`
	Replace string `json:"replace"`
}

func readForbiddenVariants(t *testing.T) []forbiddenVariant {
	t.Helper()
	content, err := os.ReadFile(forbiddenVariantsFile)
	if err != nil {
		t.Fatal(err)
	}
	var variants []forbiddenVariant
	if err := json.Unmarshal(content, &variants); err != nil {
		t.Fatal(err)
	}
	return variants
}

// apply rend le doré avec le remplacement ; un remplacement qui ne trouve
// plus sa ligne échoue au lieu de rendre le doré intact.
func (v forbiddenVariant) apply(t *testing.T, golden string) string {
	t.Helper()
	if !strings.Contains(golden, v.Find) {
		t.Fatalf("%s: %q is no longer in the golden file", v.Name, v.Find)
	}
	variant := strings.Replace(golden, v.Find, v.Replace, 1)
	if variant == golden {
		t.Fatalf("%s: the variant changes nothing", v.Name)
	}
	return variant
}

// R-D1-3 : le vocabulaire est fermé. Chaque clé interdite, chaque montage
// hors de data/, chaque « $ » (même ceux que le serveur remplace dans la
// déclaration : le fichier rendu n'en porte aucun) et la forme CMD-SHELL
// font refuser le fichier. Un cas par clé.
func TestR_D1_3_EachForbiddenKeyIsRefused(t *testing.T) {
	cases := readGoldenCases(t)
	nextcloud := cases["nextcloud"]
	golden, err := os.ReadFile(filepath.Join(composeGoldenDir, "nextcloud.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckCompose(string(golden), nextcloud.Project, nextcloud.ServiceID, nextcloud.DataDirs, nil); err != nil {
		t.Fatalf("the golden file itself is refused: %v", err)
	}
	for _, variant := range readForbiddenVariants(t) {
		t.Run(variant.Name, func(t *testing.T) {
			compose := variant.apply(t, string(golden))
			if err := CheckCompose(compose, nextcloud.Project, nextcloud.ServiceID, nextcloud.DataDirs, nil); !errors.Is(err, ErrComposeNotOurs) {
				t.Fatalf("accepted (%v):\n%s", err, compose)
			}
		})
	}
}

// Chaque clé que la fiche nomme (D1 R-D1-3) a au moins sa variante : la
// liste ne rétrécit pas en silence.
func TestR_D1_3_EachForbiddenKeyHasItsVariant(t *testing.T) {
	names := map[string]bool{}
	for _, variant := range readForbiddenVariants(t) {
		if names[variant.Name] {
			t.Errorf("%s: twice", variant.Name)
		}
		names[variant.Name] = true
	}
	for _, prefix := range []string{
		"privileged", "network_mode", "cap_add", "devices", "pid", "ipc", "security_opt", "build",
		"docker-socket", "mount-", "dollar-", "dollar-address-left", "dollar-proxy-subnet-left", "healthcheck-cmd-shell",
	} {
		found := false
		for name := range names {
			found = found || strings.HasPrefix(name, prefix)
		}
		if !found {
			t.Errorf("no variant for %s", prefix)
		}
	}
}

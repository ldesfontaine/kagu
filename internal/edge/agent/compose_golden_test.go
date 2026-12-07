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

// Les fichiers dorés et les variantes hostiles sont ceux d'agentwire : le
// binaire de l'agent lit les mêmes octets que le serveur rend (R-D1-5).
var composeGoldenDir = filepath.Join("..", "..", "wire", "agentwire", "testdata", "compose")

// goldenOrder : ce que l'ordre porte d'un cas, à côté du fichier. Les unités
// du .json ne servent pas ici : l'agent les relit dans le fichier.
type goldenOrder struct {
	Project   string   `json:"project"`
	ServiceID string   `json:"service_id"`
	DataDirs  []string `json:"data_dirs"`
}

func readGoldenOrders(t *testing.T) map[string]goldenOrder {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(composeGoldenDir, "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no golden case in %s: %v", composeGoldenDir, err)
	}
	orders := make(map[string]goldenOrder, len(paths))
	for _, path := range paths {
		content, err := os.ReadFile(path) // #nosec G304 -- un fichier de testdata.
		if err != nil {
			t.Fatal(err)
		}
		var read goldenOrder
		if err := json.Unmarshal(content, &read); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		orders[strings.TrimSuffix(filepath.Base(path), ".json")] = read
	}
	return orders
}

func readGolden(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(composeGoldenDir, name+".yml")) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// goldenParams : l'ordre d'un cas. Son dossier est à un étage, celui du
// projet Compose : le projet s'en déduit (R-D1-7).
func goldenParams(order goldenOrder, compose string) agentwire.DockerParams {
	return agentwire.DockerParams{ServiceID: order.ServiceID, Project: order.Project, Folder: order.Project, Compose: compose, DataDirs: order.DataDirs}
}

// R-D1-5, côté agent : chaque doré d'aujourd'hui est un ordre que l'agent
// accepte, et le fichier qu'il écrit est le doré, octet pour octet.
func TestR_D1_5_AUnitWithoutNewFieldRendersTodaysBytes(t *testing.T) {
	for name, order := range readGoldenOrders(t) {
		t.Run(name, func(t *testing.T) {
			compose := readGolden(t, name)
			if err := agentwire.CheckCompose(compose, order.Project, order.ServiceID, order.DataDirs, nil); err != nil {
				t.Fatalf("the agent refuses today's file: %v", err)
			}
			judged, err := decodeOrder(longOrder(1, agentwire.KindDockerDeploy, goldenParams(order, compose)))
			if err != nil {
				t.Fatal(err)
			}
			if _, refused := readDockerOrder(judged, "/srv/workspace", false); refused != nil {
				t.Fatalf("refused %+v", refused)
			}
		})
	}
	f := newDockerFlow(t, "docker.deploy")
	compose := readGolden(t, "nextcloud")
	body := longOrder(1, agentwire.KindDockerDeploy, goldenParams(readGoldenOrders(t)["nextcloud"], compose))
	f.runner.receive(f.signed(t, body))
	results := f.until(t, body.RunID)
	if last := results[len(results)-1]; last.State != agentwire.ActionSucceeded {
		t.Fatalf("results %+v", results)
	}
	if written, err := os.ReadFile(f.path("nextcloud", "compose.yml")); err != nil || string(written) != compose {
		t.Fatalf("written compose.yml differs from the golden file (%v):\n%s", err, written)
	}
}

type forbiddenVariant struct {
	Name    string `json:"name"`
	Find    string `json:"find"`
	Replace string `json:"replace"`
}

// R-D1-3 : un fichier signé par la vraie clé, avec une clé interdite, un
// montage hors de data/, un « $ » ou CMD-SHELL, est refusé par l'agent
// (bad_order) avant d'être accepté : rien n'est écrit. Un cas par clé. Le
// doré, signé par le même banc, passe : le refus vient bien de la clé.
func TestR_D1_3_EachForbiddenKeyIsRefused(t *testing.T) {
	content, err := os.ReadFile(filepath.Join(composeGoldenDir, "forbidden", "variants.json"))
	if err != nil {
		t.Fatal(err)
	}
	var variants []forbiddenVariant
	if err := json.Unmarshal(content, &variants); err != nil || len(variants) == 0 {
		t.Fatalf("variants %d: %v", len(variants), err)
	}
	golden, order := readGolden(t, "nextcloud"), readGoldenOrders(t)["nextcloud"]
	f := newDockerFlow(t, "docker.deploy")
	seq := int64(0)
	for _, variant := range variants {
		t.Run(variant.Name, func(t *testing.T) {
			if !strings.Contains(golden, variant.Find) {
				t.Fatalf("%q is no longer in the golden file", variant.Find)
			}
			seq++
			body := longOrder(seq, agentwire.KindDockerDeploy, goldenParams(order, strings.Replace(golden, variant.Find, variant.Replace, 1)))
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
}

package server

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// R-G2-5 : le front ne tient aucune liste de gestes. Ce que le serveur sait
// des gestes se lit de GET /api/gestures ; une liste codée de verbes ou de
// lectures dans web/src se périme au premier geste ajouté.

var (
	// Un tableau ou une table littérale, sans niveau dedans : la plus petite
	// qui enferme les identifiants.
	frontLiteralPattern = regexp.MustCompile(`\[[^\[\]]*\]|\{[^{}]*\}`)
	// Une clé de catalogue passée à t(…) n'est pas un geste, même si elle en
	// porte le nom.
	frontCatalogKeyPattern = regexp.MustCompile(`\bt\(\s*"[^"]*"`)
	frontStringPattern     = regexp.MustCompile(`"([a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)+)"`)
)

// gestureListsIn rend les identifiants du registre que le texte d'un fichier
// du front range dans un même tableau ou une même table : au moins deux, c'est
// une liste.
func gestureListsIn(source string, ids []string) []string {
	source = frontCatalogKeyPattern.ReplaceAllString(source, "t(")
	var found []string
	for _, literal := range frontLiteralPattern.FindAllString(source, -1) {
		var inside []string
		for _, match := range frontStringPattern.FindAllStringSubmatch(literal, -1) {
			if slices.Contains(ids, match[1]) && !slices.Contains(inside, match[1]) {
				inside = append(inside, match[1])
			}
		}
		if len(inside) >= 2 {
			found = append(found, strings.Join(inside, ", "))
		}
	}
	return found
}

// registryGestureIDs rend les identifiants du registre, sauf ceux qui sont
// aussi un genre d'ordre (agent.update) : la liste des genres d'ordre qu'un
// run porte dans sa réponse est une autre chose qu'une liste de gestes.
func registryGestureIDs() []string {
	var ids []string
	for _, registered := range verb.Default.All() {
		ids = append(ids, registered.ID)
	}
	for _, reading := range verb.Default.Readings() {
		ids = append(ids, reading.ID)
	}
	return slices.DeleteFunc(ids, func(id string) bool {
		return slices.Contains(agentwire.OrderKinds(), agentwire.Kind(id))
	})
}

func TestR_G2_5_TheFrontHoldsNoListOfGesturesOrVerbs(t *testing.T) {
	ids := registryGestureIDs()
	scanned := 0
	err := filepath.WalkDir("../../../web/src", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx") || strings.Contains(path, ".test.") {
			return nil
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		for _, list := range gestureListsIn(string(source), ids) {
			t.Errorf("%s : une liste de gestes codée (%s) ; la lire de GET /api/gestures", path, list)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 50 {
		t.Errorf("%d fichiers lus dans web/src : chemin illisible ?", scanned)
	}
}

// La garde voit une liste, et ne se trompe ni sur un identifiant seul ni sur
// une clé de catalogue.
func TestR_G2_5_TheFrontGuardSeesAListAndOnlyAList(t *testing.T) {
	ids := []string{"machine.delete", "service.revert", "machine.list"}
	cases := map[string]struct {
		source string
		lists  int
	}{
		"un tableau de verbes":      {`const offered = ["machine.delete", "service.revert"];`, 1},
		"une table de verbes":       {`const phrases = { "machine.delete": "a", "machine.list": "b" };`, 1},
		"un verbe seul":             {`if (request.verb === "service.revert") { run(); }`, 0},
		"deux verbes en deux blocs": {`if (a === "machine.delete") { x(); } if (a === "service.revert") { y(); }`, 0},
		"des clés de catalogue":     {`[t("machine.delete"), t("service.revert")]`, 0},
		"un identifiant inconnu":    {`["machine.stop", "machine.pause"]`, 0},
	}
	for name, tc := range cases {
		if got := gestureListsIn(tc.source, ids); len(got) != tc.lists {
			t.Errorf("%s : %v", name, got)
		}
	}
}

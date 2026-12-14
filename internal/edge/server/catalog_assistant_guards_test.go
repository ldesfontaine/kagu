package server

import (
	"bytes"
	"go/ast"
	"go/token"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// PREP T08-04 : les gardes « une logique, une définition » du ticket. Elles
// lisent le source et le dossier catalog/ ; celles qui n'ont rien à lire
// (aucun modèle officiel avant T08-06) sautent, les autres sont rouges tant
// que le code manque.

// catalogRoot : le dossier des modèles officiels, à la racine du module.
func catalogRoot() string { return filepath.Join(moduleRoot(), "catalog") }

// officialModels rend les dossiers de modèle (un model.yml dedans).
func officialModels(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(catalogRoot())
	if err != nil {
		return nil
	}
	var models []string
	for _, entry := range entries {
		if entry.IsDir() {
			if _, err := os.Stat(filepath.Join(catalogRoot(), entry.Name(), "model.yml")); err == nil {
				models = append(models, entry.Name())
			}
		}
	}
	return models
}

// R-D6-15 : la politique de l'icône est écrite une fois (le literal se lit
// `rg -n "sandbox" internal web/src --glob '!*.test.*'` : 0 aujourd'hui). Une
// copie dans un second fichier est une seconde définition ; une absence, une
// icône servie sous la CSP de l'interface.
func TestOneDefinition_TheIconPolicyIsWrittenOnceInTheServer(t *testing.T) {
	var found []string
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		ast.Inspect(file, func(node ast.Node) bool {
			literal, isLiteral := node.(*ast.BasicLit)
			if !isLiteral || literal.Kind != token.STRING {
				return true
			}
			if text, err := strconv.Unquote(literal.Value); err == nil && strings.Contains(text, "sandbox") {
				found = append(found, path)
			}
			return true
		})
	})
	if len(found) != 1 || !strings.Contains(filepath.ToSlash(found[0]), "internal/edge/server/") {
		t.Fatalf("the icon policy is written in %v: want once, in internal/edge/server", found)
	}
}

// Le front n'affiche une icône que par <img> : ni <object>, <embed>, <iframe>,
// ni innerHTML, ni dangerouslySetInnerHTML pour une image du catalogue (un SVG
// n'y exécute rien ; ailleurs, si). Garde de source ; saute tant que le front
// du catalogue n'existe pas (web/src/**/Model*.tsx, Catalog*.tsx).
func TestR_D6_15_TheFrontShowsAnIconOnlyThroughAnImgTag(t *testing.T) {
	root := filepath.Join(moduleRoot(), "web", "src")
	var checked int
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".tsx") || strings.HasSuffix(path, ".test.tsx") {
			return err
		}
		base := filepath.Base(path)
		if !strings.HasPrefix(base, "Catalog") && !strings.HasPrefix(base, "Model") && !strings.HasPrefix(base, "Install") {
			return nil
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checked++
		for _, forbidden := range []string{"<object", "<embed", "<iframe", "dangerouslySetInnerHTML", ".innerHTML", "<svg"} {
			if bytes.Contains(text, []byte(forbidden)) {
				t.Errorf("%s writes %q: an icon of the catalog is an <img>", path, forbidden)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Skip("PREP T08-04 : en attente du code (le front du catalogue, T08-03 et T08-04)")
	}
}

// R-D6-15 : catalog/NOTICE.md existe et note, pour chaque icône officielle,
// la source et la charte ou la licence qui en permet l'usage ; l'icône tient
// ses bornes (64 Kio, 64 px au moins, aperçu 512 Kio au plus).
func TestR_D6_15_EveryOfficialIconHasItsSourceInTheNoticeAndKeepsItsBounds(t *testing.T) {
	notice, err := os.ReadFile(filepath.Join(catalogRoot(), "NOTICE.md"))
	if err != nil {
		t.Fatalf("catalog/NOTICE.md: %v (R-D6-15: the source and the licence of each icon are noted there)", err)
	}
	for _, name := range officialModels(t) {
		for _, file := range []string{"icon.svg", "icon.png"} {
			path := filepath.Join(catalogRoot(), name, file)
			content, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			if len(content) > 64<<10 {
				t.Errorf("%s: %d bytes, 64 KiB at most", path, len(content))
			}
			if !bytes.Contains(notice, []byte(name)) || !regexp.MustCompile(`https://\S+`).Match(notice) {
				t.Errorf("%s has no line in NOTICE.md naming %s and its https source", path, name)
			}
			if file == "icon.png" {
				config, err := png.DecodeConfig(bytes.NewReader(content))
				if err != nil || config.Width < 64 || config.Height < 64 {
					t.Errorf("%s: %+v %v, 64 px at least", path, config, err)
				}
			}
		}
		if cover, err := os.Stat(filepath.Join(catalogRoot(), name, "cover.png")); err == nil && cover.Size() > 512<<10 {
			t.Errorf("%s cover: %d bytes, 512 KiB at most", name, cover.Size())
		}
	}
}

// R-D6-14 : aucun modèle officiel ne laisse le premier compte au premier
// venu : chacun naît installé, avec un secret saisi requis (la clé
// first_account est absente), ou dit que l'écran de fin et la tuile avertissent
// (first_account: open, la seule valeur que le lecteur connaît). Saute tant
// qu'aucun modèle officiel n'existe.
func TestR_D6_14_EveryOfficialModelSaysHowItsFirstAccountIsClosed(t *testing.T) {
	models := officialModels(t)
	if len(models) == 0 {
		t.Skip("aucun modèle officiel au dépôt")
	}
	for _, name := range models {
		model, problems, err := manifest.ReadModel(filepath.Join(catalogRoot(), name))
		if err != nil || len(problems) > 0 {
			t.Fatalf("catalog/%s is not read: %+v, %v", name, problems, err)
		}
		if model.FirstAccountOpen {
			continue
		}
		asksAPassword := slices.ContainsFunc(model.Service.Variables, func(variable directory.Variable) bool {
			return variable.Birth == directory.BirthTyped && variable.Required
		})
		if !asksAPassword {
			t.Errorf("catalog/%s is born installed without a required typed secret, and does not say first_account: open", name)
		}
	}
}

// Piège du ticket (D6 §5 « Le projet ») : projet, service et variables ne
// s'écrivent pas pas à pas comme l'apply. Dans le serveur, une fonction dont
// le nom dit l'installation d'un modèle n'appelle pas deux écritures de
// l'annuaire : elle en appelle une, qui est la transaction. Heuristique sur
// les noms d'appels ; saute tant que le handler n'existe pas.
func TestR_D6_7_TheInstallHandlerCallsOneWriteOfTheDirectory(t *testing.T) {
	writes := []string{"CreateProject", "CreateService", "CreateEnvironment", "MoveService", "ManageService", "UpdateService"}
	var inspected int
	forEachGoFile(t, ".", false, func(path string, fileSet *token.FileSet, file *ast.File) {
		if !strings.Contains(filepath.Base(path), "catalog") {
			return
		}
		for _, declaration := range file.Decls {
			function, isFunction := declaration.(*ast.FuncDecl)
			if !isFunction || function.Body == nil || !strings.Contains(strings.ToLower(function.Name.Name), "install") {
				continue
			}
			inspected++
			var called []string
			ast.Inspect(function.Body, func(node ast.Node) bool {
				if call, isCall := node.(*ast.CallExpr); isCall {
					if selector, isSelector := call.Fun.(*ast.SelectorExpr); isSelector && slices.Contains(writes, selector.Sel.Name) {
						called = append(called, selector.Sel.Name)
					}
				}
				return true
			})
			if len(called) > 1 {
				t.Errorf("%s calls %v: one transaction in the store, not one write per object", function.Name.Name, called)
			}
		}
	})
	if inspected == 0 {
		t.Skip("PREP T08-04 : en attente du code (le handler de catalog.install)")
	}
}

// D6 §5 : « s'il est pris, `-2` ». La recherche du premier nom libre existe
// déjà (migration_environments.go : la boucle `nom-<n>` avec
// isServiceNameTaken) ; l'assistant, qui la veut aussi pour montrer le nom
// dans le formulaire, l'appelle au lieu de la réécrire. Une deuxième boucle
// dans le store (ou ailleurs) serait une deuxième définition. Verte
// aujourd'hui : elle tient le codage.
func TestOneDefinition_TheFirstFreeServiceNameIsSearchedOnce(t *testing.T) {
	loops := regexp.MustCompile(`"-"\s*\+\s*strconv\.Itoa\(`)
	var found []string
	forEachGoFile(t, filepath.Join(moduleRoot(), "internal"), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		// Un nom de service se numérote dans le store ou le domaine.
		if slash := filepath.ToSlash(path); !strings.Contains(slash, "/edge/store/") && !strings.Contains(slash, "/domain/") {
			return
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// backups.go numérote des copies de montée : autre chose qu'un nom de service.
		if loops.Match(content) && !strings.HasSuffix(filepath.ToSlash(path), "edge/store/backups.go") {
			found = append(found, filepath.ToSlash(path))
		}
	})
	if len(found) > 1 {
		t.Fatalf("a name numbered by « -<n> » is written in %v: one function finds the first free service name", found)
	}
}

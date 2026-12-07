package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Gardes de T08-01 (PREP-T08-01.md §5). Elles lisent le source, comme les
// TestOneDefinition_* ; une exception se déclare ici, avec sa raison.

// applicationNames sont les dix modèles de D6 §5 ; Traefik y est parce que
// c'est l'application du modèle `proxy` que D5 livre. Le catalogue ne branche
// jamais sur elle : sa langue de route s'écrit à un seul endroit, proxyroute
// (R-D6-10, Q-T08-01-2, ARB-99).
var applicationNames = []string{
	"vaultwarden", "forgejo", "nextcloud", "matomo", "wordpress",
	"bentopdf", "n8n", "authelia", "immich", "traefik",
}

var applicationName = regexp.MustCompile(`(?i)(^|[^a-z0-9])(` + strings.Join(applicationNames, "|") + `)([^a-z0-9]|$)`)

// Le Go hors test peut nommer une application à deux endroits : la table
// d'images (T06-02), qui dit la catégorie d'une image qu'elle reconnaît, et
// proxyroute, qui écrit la route d'un proxy reconnu. Aucun ne branche sur un
// modèle. Le prix : des noms d'application au code, que la règle « aucun nom
// d'application dans le Go » ne tolère qu'ici.
var applicationNameExceptions = map[string]string{
	filepath.Join("internal", "kit", "shape", "image.go"):            "table image → catégorie et proxy (X-27, T07-10) : reconnaître une image ou une unité n'est pas lire un modèle",
	filepath.Join("internal", "fact", "proxyroute", "proxyroute.go"): "langue des proxys en place (R-ADR-6, ARB-99) : écrire la route d'un proxy reconnu n'est pas lire un modèle",
}

// namedApplicationsIn rend les noms d'application que le source Go écrit
// comme identifiant ou comme texte. Les commentaires ne comptent pas : ils
// citent Traefik ou Authelia comme exemple de ce que la machine rencontre,
// sans que le code en dépende (écart E5 du PREP).
func namedApplicationsIn(file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		var text string
		switch value := node.(type) {
		case *ast.Ident:
			// Un identifiant colle le nom à d'autres mots : recherche en sous-chaîne.
			lower := strings.ToLower(value.Name)
			for _, name := range applicationNames {
				if strings.Contains(lower, name) {
					found = append(found, name)
				}
			}
			return true
		case *ast.BasicLit:
			if value.Kind != token.STRING {
				return true
			}
			unquoted, err := strconv.Unquote(value.Value)
			if err != nil {
				return true
			}
			text = unquoted
		default:
			return true
		}
		if match := applicationName.FindStringSubmatch(text); match != nil {
			found = append(found, strings.ToLower(match[2]))
		}
		return true
	})
	return found
}

func namedApplications(t *testing.T, source string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "x.go", source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	return namedApplicationsIn(file)
}

func TestR_D6_10_NoGoFileIsNamedAfterAnApplication(t *testing.T) {
	root := moduleRoot()
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			if applicationName.MatchString(entry.Name()) {
				t.Errorf("%s porte le nom d'une application (R-D6-10)", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestR_D6_10_NoApplicationNameInTheGoOutsideTests(t *testing.T) {
	root := moduleRoot()
	used := map[string]bool{}
	for _, top := range []string{"internal", "cmd"} {
		forEachGoFile(t, filepath.Join(root, top), false, func(path string, fileSet *token.FileSet, file *ast.File) {
			relative, err := filepath.Rel(root, path)
			if err != nil {
				t.Fatal(err)
			}
			source := map[string]bool{}
			for _, name := range namedApplicationsIn(file) {
				source[name] = true
			}
			if len(source) == 0 {
				return
			}
			if _, allowed := applicationNameExceptions[relative]; allowed {
				used[relative] = true
				return
			}
			names := make([]string, 0, len(source))
			for name := range source {
				names = append(names, name)
			}
			slices.Sort(names)
			t.Errorf("%s nomme %v : le Go ne connaît aucune application (R-D6-10)", relative, names)
		})
	}
	for relative, reason := range applicationNameExceptions {
		if !used[relative] {
			t.Errorf("l'exception %s (%s) ne sert plus : la retirer", relative, reason)
		}
	}
}

func TestR_D6_10_TheApplicationNameGuardSeesEachFault(t *testing.T) {
	cases := map[string]string{
		"ident":   "package p\nvar nextcloudImage = 1\n",
		"string":  "package p\nvar image = \"docker.io/vaultwarden/server\"\n",
		"branch":  "package p\nfunc f(n string) bool { return n == \"forgejo\" }\n",
		"upper":   "package p\nvar x = \"WordPress\"\n",
		"n8n":     "package p\nvar x = \"n8n\"\n",
		"digit":   "package p\nvar ImmichRoot = 1\n",
		"slashed": "package p\nvar x = \"ghcr.io/goauthentik/server\"\n",
	}
	want := map[string]int{"slashed": 0}
	for name, source := range cases {
		got := len(namedApplications(t, source))
		if wanted, listed := want[name]; listed && got != wanted {
			t.Errorf("%s : %d nom(s), attendu %d", name, got, wanted)
		} else if !listed && got == 0 {
			t.Errorf("%s : la garde ne voit pas la faute", name)
		}
	}
	// Un commentaire et un mot qui en contient un autre ne comptent pas.
	for _, source := range []string{
		"package p\n// Derrière Traefik, comme Authelia.\nvar x = 1\n",
		"package p\nvar x = \"agenda8n9\"\nvar y = \"mn8nx\"\n",
	} {
		if found := namedApplications(t, source); len(found) > 0 {
			t.Errorf("faux positif : %v sur %q", found, source)
		}
	}
}

// R-D6-12 : aucune seconde liste « catégorie ». Une liste littérale qui
// reprend trois valeurs de `directory.Categories()` ou plus, hors de l'annuaire
// et de la table d'images, est une copie.
var modelCategoryNames = []string{"web", "sso", "database", "security", "monitoring", "application", "files", "tools"}

var secondListExceptions = map[string]string{
	filepath.Join("internal", "domain", "directory", "category.go"): "la liste",
	filepath.Join("internal", "kit", "shape", "image.go"):           "les constantes de la table d'images (T06-02)",
}

func categoryListsIn(file *ast.File) int {
	lists := 0
	ast.Inspect(file, func(node ast.Node) bool {
		literal, ok := node.(*ast.CompositeLit)
		if !ok {
			return true
		}
		distinct := map[string]bool{}
		for _, element := range literal.Elts {
			basic, ok := element.(*ast.BasicLit)
			if !ok || basic.Kind != token.STRING {
				continue
			}
			if text, err := strconv.Unquote(basic.Value); err == nil && slices.Contains(modelCategoryNames, text) {
				distinct[text] = true
			}
		}
		if len(distinct) >= 3 {
			lists++
		}
		return true
	})
	return lists
}

func TestR_D6_12_NoSecondListOfCategories(t *testing.T) {
	root := moduleRoot()
	for _, top := range []string{"internal", "cmd"} {
		forEachGoFile(t, filepath.Join(root, top), false, func(path string, fileSet *token.FileSet, file *ast.File) {
			relative, err := filepath.Rel(root, path)
			if err != nil {
				t.Fatal(err)
			}
			if _, allowed := secondListExceptions[relative]; allowed {
				return
			}
			if categoryListsIn(file) > 0 {
				t.Errorf("%s : une liste de catégories à côté de directory.Categories() (R-D6-12)", relative)
			}
		})
	}
}

func TestR_D6_12_TheSecondListGuardSeesEachFault(t *testing.T) {
	parse := func(source string) *ast.File {
		file, err := parser.ParseFile(token.NewFileSet(), "x.go", source, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	if categoryListsIn(parse("package p\nvar c = []string{\"files\", \"web\", \"tools\", \"security\"}\n")) != 1 {
		t.Error("la liste du catalogue n'est pas vue")
	}
	if categoryListsIn(parse("package p\nvar c = []string{\"web\", \"sso\"}\n")) != 0 {
		t.Error("deux valeurs ne font pas une liste")
	}
}

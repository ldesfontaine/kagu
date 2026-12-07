package server

import (
	"bytes"
	"go/ast"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// Les gardes de T08-02 sur les fichiers de la version (PREP-T08-02.md §5) :
// le piège du ticket est de défaire la recompilation sans npm de TU-02 en
// élargissant SHA256SUMS. Ces gardes lisent le Makefile et release.yml (le
// workflow ne se rejoue pas en test) ; le test dynamique rejoue la recette de
// l'archive deux fois.

const catalogFile = "catalog.tar.gz"

func readRepoFile(t *testing.T, elements ...string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(append([]string{moduleRoot()}, elements...)...)) // #nosec G304 -- un fichier du dépôt.
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// makeTarget rend la ligne d'en-tête et la recette (lignes à tabulation) d'une cible.
func makeTarget(t *testing.T, makefile, target string) (header, recipe string) {
	t.Helper()
	lines := strings.Split(makefile, "\n")
	for index, line := range lines {
		if !strings.HasPrefix(line, target+":") {
			continue
		}
		var body []string
		for _, next := range lines[index+1:] {
			if !strings.HasPrefix(next, "\t") {
				break
			}
			body = append(body, next)
		}
		return line, strings.Join(body, "\n")
	}
	t.Fatalf("pas de cible %s au Makefile", target)
	return "", ""
}

// workflowJob rend le texte d'un job de release.yml (de « <nom>: » au job suivant).
func workflowJob(t *testing.T, workflow, name string) string {
	t.Helper()
	jobs := regexp.MustCompile(`(?m)^  ([a-z-]+):$`).FindAllStringSubmatchIndex(workflow, -1)
	for index, match := range jobs {
		if workflow[match[2]:match[3]] != name {
			continue
		}
		end := len(workflow)
		if index+1 < len(jobs) {
			end = jobs[index+1][0]
		}
		return workflow[match[0]:end]
	}
	t.Fatalf("pas de job %s dans release.yml", name)
	return ""
}

// Le catalogue se fait dans `make release-binaries`, sans Node : c'est la
// cible que rebuild rejoue sur web/dist déjà posé.
func TestR_D6_4_TheCatalogIsBuiltByReleaseBinariesWithoutNode(t *testing.T) {
	makefile := readRepoFile(t, "Makefile")
	header, recipe := makeTarget(t, makefile, "release-binaries")
	if strings.Contains(header, "front") || strings.Contains(header, "node") {
		t.Fatalf("release-binaries depends on the front: %q", header)
	}
	if !strings.Contains(header+recipe, "release-catalog") && !strings.Contains(recipe, catalogFile) {
		t.Fatal("release-binaries does not build the catalog")
	}
	_, catalogRecipe := makeTarget(t, makefile, "release-catalog")
	for _, forbidden := range []string{"npm", "node", "npx"} {
		if regexp.MustCompile(`\b` + forbidden + `\b`).MatchString(catalogRecipe) {
			t.Errorf("the catalog recipe calls %s: the rebuild job has no npm", forbidden)
		}
	}
	// Le catalogue est dans SHA256SUMS, donc dans ce que la signature couvre.
	if !regexp.MustCompile(`sha256sum[^\n]*` + regexp.QuoteMeta(catalogFile)).MatchString(recipe + catalogRecipe) {
		t.Error("SHA256SUMS is not made with the catalog on its command line")
	}
}

// Une archive stable, comme le paquet du front (release.yml:86-94), et un gzip sans date.
func TestR_D6_4_TheCatalogArchiveIsStable(t *testing.T) {
	_, recipe := makeTarget(t, readRepoFile(t, "Makefile"), "release-catalog")
	for _, flag := range []string{"--sort=name", "--mtime=@0", "--owner=0", "--group=0", "--numeric-owner"} {
		if !strings.Contains(recipe, flag) {
			t.Errorf("the catalog recipe lacks %s", flag)
		}
	}
	if !regexp.MustCompile(`gzip\s+(-[a-z]*n|--no-name)`).MatchString(recipe) {
		t.Error("the catalog is compressed without « gzip -n » : le nom et la date du fichier entrent dans l'en-tête gzip")
	}
	if !strings.Contains(recipe, "LC_ALL=C") {
		t.Error("l'ordre du tri dépend de la langue de la machine : LC_ALL=C")
	}
}

// Les trois listes exactes de release.yml : rebuild compare, sign contrôle le
// dossier et les sommes, publish dépose.
func TestR_D6_4_TheWorkflowListsTheCatalogWhereItListsTheBinaries(t *testing.T) {
	workflow := readRepoFile(t, ".github", "workflows", "release.yml")
	if !strings.Contains(workflow, catalogFile) {
		t.Skip("attend le geste de Lucas sur .github (#1168) : release.yml ne nomme pas encore catalog.tar.gz ; le patch est posté sur ce ticket")
	}
	rebuild := workflowJob(t, workflow, "rebuild")
	if !regexp.MustCompile(`for fichier in [^;\n]*` + regexp.QuoteMeta(catalogFile)).MatchString(rebuild) {
		t.Error("rebuild ne compare pas le catalogue octet par octet (la boucle de cmp)")
	}
	sign := workflowJob(t, workflow, "sign")
	// LC_ALL=C : les majuscules d'abord, puis « catalog… », puis « kagu… ».
	for _, list := range []string{
		`"SHA256SUMS catalog.tar.gz kagu-linux-amd64 kagu-linux-arm64 "`,
		`"catalog.tar.gz kagu-linux-amd64 kagu-linux-arm64 "`,
	} {
		if !strings.Contains(sign, list) {
			t.Errorf("sign ne porte pas la liste exacte %s", list)
		}
	}
	publish := workflowJob(t, workflow, "publish")
	if !strings.Contains(publish, "dist-release/"+catalogFile) {
		t.Error("publish ne dépose pas le catalogue dans sa liste exacte")
	}
	if regexp.MustCompile(`fichiers=\([^)]*\*`).MatchString(publish) {
		t.Error("publish dépose un motif : la liste reste exacte")
	}
}

// Une logique, une définition : le nom du catalogue s'écrit une fois dans le
// Go de production (brand), comme le préfixe des binaires.
func TestR_D6_4_TheCatalogFileNameIsWrittenOnceInTheGo(t *testing.T) {
	var where []string
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		ast.Inspect(file, func(node ast.Node) bool {
			if literal, ok := node.(*ast.BasicLit); ok && literal.Kind == token.STRING && strings.Contains(literal.Value, catalogFile) {
				where = append(where, fileSet.Position(literal.Pos()).String())
			}
			return true
		})
	})
	if len(where) != 1 || !strings.Contains(filepath.ToSlash(where[0]), "internal/kit/brand/") {
		t.Fatalf("%q written %d times (want once, in internal/kit/brand): %v", catalogFile, len(where), where)
	}
}

// buildCatalog rejoue la recette de l'archive sur catalogDir et rend l'archive.
func buildCatalog(t *testing.T, catalogDir string) []byte {
	t.Helper()
	out := t.TempDir()
	command := exec.Command("make", "-s", "-C", moduleRoot(), "release-catalog", "CATALOG_DIR="+catalogDir, "RELEASE_DIR="+out) // #nosec G204 -- la cible du dépôt.
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("make release-catalog: %v\n%s", err, stderr.String())
	}
	archive, err := os.ReadFile(filepath.Join(out, catalogFile)) // #nosec G304 -- un fichier du test.
	if err != nil {
		t.Fatal(err)
	}
	return archive
}

func writeCatalogTree(t *testing.T, root string, alphaBody string) {
	t.Helper()
	for name, content := range map[string]string{
		"alpha/model.yml": alphaBody, "beta/model.yml": "model: 1\n", "beta/icon.svg": "<svg/>", "beta/sub/x": "x",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil { // #nosec G306 -- un dossier du test.
			t.Fatal(err)
		}
	}
}

// « En CI, rebuild refait catalog.tar.gz à l'octet près » : deux clones aux
// dates et aux chemins différents donnent les mêmes octets.
func TestR_D6_4_TheCatalogArchiveIsByteForByteReproducible(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("no make on this machine")
	}
	first, second := t.TempDir(), filepath.Join(t.TempDir(), "another", "clone")
	if err := os.MkdirAll(second, 0o755); err != nil {
		t.Fatal(err)
	}
	writeCatalogTree(t, first, "model: 1\nname: alpha\n")
	writeCatalogTree(t, second, "model: 1\nname: alpha\n")
	longAgo := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	_ = filepath.WalkDir(second, func(path string, entry os.DirEntry, err error) error {
		if err == nil {
			_ = os.Chtimes(path, longAgo, longAgo) // un autre clone, d'autres dates
		}
		return nil
	})
	a, b := buildCatalog(t, first), buildCatalog(t, second)
	if !bytes.Equal(a, b) {
		t.Fatal("two builds of the same catalog differ: the rebuild job would refuse the release")
	}
	// Un gzip sans date : MTIME (octets 4 à 7 de l'en-tête) à zéro, et pas de nom (FLG.FNAME).
	if len(a) < 10 || !bytes.Equal(a[4:8], []byte{0, 0, 0, 0}) || a[3]&0x08 != 0 {
		t.Fatalf("the gzip header carries a date or a name: % x", a[:10])
	}
	// Ce n'est pas une archive vide qui est stable : un octet du modèle change l'archive.
	other := t.TempDir()
	writeCatalogTree(t, other, "model: 1\nname: alpha2\n")
	if bytes.Equal(a, buildCatalog(t, other)) {
		t.Fatal("the archive does not depend on the models it holds")
	}
}

// Les entrées se nomment `<modèle>/…` : ni « ./ », ni chemin absolu, ni « .. »
// (le lecteur d'archive refuse ces formes, P2 : la recette ne les produit donc pas).
func TestR_D6_4_TheCatalogArchiveNamesItsEntriesWithoutDotSlash(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("no make on this machine")
	}
	root := t.TempDir()
	writeCatalogTree(t, root, "model: 1\n")
	archivePath := filepath.Join(t.TempDir(), catalogFile)
	if err := os.WriteFile(archivePath, buildCatalog(t, root), 0o600); err != nil {
		t.Fatal(err)
	}
	listing, err := exec.Command("tar", "-tzf", archivePath).Output() // #nosec G204 -- une archive du test.
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Fields(string(listing))
	if len(names) == 0 {
		t.Fatal("the archive is empty")
	}
	for _, name := range names {
		if strings.HasPrefix(name, "./") || strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
			t.Errorf("entry %q", name)
		}
	}
	for _, want := range []string{"alpha/model.yml", "beta/model.yml"} {
		found := false
		for _, name := range names {
			found = found || name == want
		}
		if !found {
			t.Errorf("%s is not in the archive: %v", want, names)
		}
	}
	for _, name := range names {
		if name == "beta/icon.svg" || strings.HasPrefix(name, "beta/sub") {
			t.Errorf("%s must stay out of the archive: %v", name, names)
		}
	}
}

// Ce que la recette range, le lecteur de production l'accepte : deux modèles,
// aucun refus.
func TestR_D6_4_TheRecipeProducesWhatTheReaderAccepts(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("no make on this machine")
	}
	root := t.TempDir()
	writeCatalogTree(t, root, syncModel("alpha", "1", "1.0.0"))
	betaPath := filepath.Join(root, "beta", "model.yml")
	if err := os.WriteFile(betaPath, []byte(syncModel("beta", "1", "1.0.0")), 0o644); err != nil { // #nosec G306 -- un dossier du test.
		t.Fatal(err)
	}
	read, err := catalog.ReadArchive(buildCatalog(t, root), manifest.CatalogRules())
	if err != nil {
		t.Fatalf("the reader refuses the recipe's archive: %v", err)
	}
	if len(read.Models) != 2 || len(read.Refusals) != 0 {
		t.Fatalf("models %d (want 2: alpha, beta), refusals %v", len(read.Models), read.Refusals)
	}
}

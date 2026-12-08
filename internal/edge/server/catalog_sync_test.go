package server

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/release/releasetest"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// Les tests de T08-02 sur la relecture de la bibliothèque par serve
// (PREP-T08-02.md §5, Q-T08-02-1 (a)) : ce que `catalog_models` reçoit d'une
// version, et ce qu'elle ne reçoit jamais.

const syncDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func syncModel(name, version, imageVersion string) string {
	return `model: 1
name: ` + name + `
version: ` + version + `
title: ` + strings.ToUpper(name[:1]) + name[1:] + `
summary: Un modèle d'essai.
category: security
nature: application
needs: { memory: 128M, disk: 1G }
service:
  units:
    - name: app
      image: docker.io/example/` + name + `
      version: "` + imageVersion + `"
      digest: ` + syncDigest + `
      updates: watch
`
}

// syncBench est une bibliothèque vide, sa clé, et une base neuve.
type syncBench struct {
	library *release.Library
	private release.PrivateKey
	state   *os.Root
	// stateDir : le dossier de l'état, pour modifier un fichier de la bibliothèque.
	stateDir string
}

func newSyncBench(t *testing.T) *syncBench {
	t.Helper()
	public, private, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	state := testkit.EmptyRoot(t)
	return &syncBench{library: release.NewLibrary(state, release.Keys{Current: public}), private: private, state: state, stateDir: state.Name()}
}

// importRelease signe et importe une version qui porte (ou non) un catalogue.
func (b *syncBench) importRelease(t *testing.T, version string, catalog []byte) {
	t.Helper()
	files := releasetest.Binaries(version, "amd64")
	if catalog != nil {
		files["catalog.tar.gz"] = catalog
	}
	if _, _, err := b.library.Import(releasetest.Write(t, b.private, version, files)); err != nil {
		t.Fatalf("import %s: %v", version, err)
	}
}

func rowNames(rows []catalogRow) []string {
	var names []string
	for _, row := range rows {
		names = append(names, row.Name)
	}
	return names
}

// Le test qui ferme R-D6-4 : une version valide -> catalog_models rempli, source « release ».
func TestR_D6_4_AValidReleaseFillsCatalogModelsWithSourceRelease(t *testing.T) {
	db := openCatalogDB(t)
	bench := newSyncBench(t)
	bench.importRelease(t, "v0.0.2", releasetest.CatalogArchive(t, map[string]string{
		"alpha": syncModel("alpha", "2", "1.0.0"), "beta": syncModel("beta", "1", "3.1.4"),
	}))
	report, err := syncCatalog(t, db, bench.library)
	if err != nil || len(report.Refusals) != 0 {
		t.Fatalf("sync: %+v %v", report, err)
	}
	rows := catalogRows(t, db)
	if !slices.Equal(rowNames(rows), []string{"alpha", "beta"}) {
		t.Fatalf("rows %v", rows)
	}
	digest := regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	for _, row := range rows {
		if row.Source != "release" || row.SourceRef != "v0.0.2" || !digest.MatchString(row.Digest) ||
			row.Category != "security" || row.Nature != "application" || row.Fragment == "" {
			t.Errorf("row %+v", row)
		}
	}
	if rows[0].Version != 2 || rows[1].Version != 1 {
		t.Fatalf("the version of a row is the model's own: %+v", rows)
	}
}

// Relire deux fois ne change rien : serve relit à chaque import et au démarrage.
func TestR_D6_4_ReadingTheLibraryTwiceChangesNothing(t *testing.T) {
	db := openCatalogDB(t)
	bench := newSyncBench(t)
	bench.importRelease(t, "v0.0.2", releasetest.CatalogArchive(t, map[string]string{"alpha": syncModel("alpha", "2", "1.0.0")}))
	if _, err := syncCatalog(t, db, bench.library); err != nil {
		t.Fatal(err)
	}
	first := catalogRows(t, db)
	if _, err := syncCatalog(t, db, bench.library); err != nil {
		t.Fatal(err)
	}
	if second := catalogRows(t, db); !slices.Equal(first, second) {
		t.Fatalf("rows changed by a second reading: %+v -> %+v", first, second)
	}
}

// Critère D6 §6 : une archive sans catalogue laisse le catalogue précédent.
func TestR_D6_4_AReleaseWithoutCatalogLeavesThePreviousOne(t *testing.T) {
	db := openCatalogDB(t)
	bench := newSyncBench(t)
	bench.importRelease(t, "v0.0.2", releasetest.CatalogArchive(t, map[string]string{"alpha": syncModel("alpha", "2", "1.0.0")}))
	bench.importRelease(t, "v0.0.3", nil)
	report, err := syncCatalog(t, db, bench.library)
	if err != nil || len(report.Refusals) != 0 {
		t.Fatalf("sync: %+v %v", report, err)
	}
	if rows := catalogRows(t, db); !slices.Equal(rowNames(rows), []string{"alpha"}) || rows[0].SourceRef != "v0.0.2" {
		t.Fatalf("the previous catalog was lost: %+v", rows)
	}
}

// Critère D6 §6 : un modèle invalide est refusé avec sa ligne, les autres entrent.
func TestR_D6_4_AnInvalidModelIsRefusedWithItsLineTheOthersEnter(t *testing.T) {
	db := openCatalogDB(t)
	bench := newSyncBench(t)
	broken := syncModel("beta", "1", "latest")
	bench.importRelease(t, "v0.0.2", releasetest.CatalogArchive(t, map[string]string{
		"alpha": syncModel("alpha", "2", "1.0.0"), "beta": broken, "gamma": syncModel("gamma", "1", "2.0.0"),
	}))
	report, err := syncCatalog(t, db, bench.library)
	if err != nil {
		t.Fatal(err)
	}
	if rows := catalogRows(t, db); !slices.Equal(rowNames(rows), []string{"alpha", "gamma"}) {
		t.Fatalf("rows %v", rowNames(rows))
	}
	if len(report.Refusals) != 1 || report.Refusals[0].Model != "beta" || report.Refusals[0].Release != "v0.0.2" || report.Refusals[0].Line == 0 {
		t.Fatalf("refusals %+v: the refused model must say its release, its name and its line", report.Refusals)
	}
}

// Un octet de différence dans la bibliothèque, après l'import : la relecture
// revérifie la signature et la somme (Library.Read) et n'en tire rien.
func TestR_D6_4_ACatalogChangedInTheLibraryFillsNothing(t *testing.T) {
	db := openCatalogDB(t)
	bench := newSyncBench(t)
	bench.importRelease(t, "v0.0.2", releasetest.CatalogArchive(t, map[string]string{"alpha": syncModel("alpha", "2", "1.0.0")}))
	altered := releasetest.CatalogArchive(t, map[string]string{"alpha": syncModel("alpha", "2", "9.9.9")})
	if err := os.WriteFile(filepath.Join(bench.stateDir, "releases", "v0.0.2", "catalog.tar.gz"), altered, 0o640); err != nil {
		t.Fatal(err)
	}
	_, _ = syncCatalog(t, db, bench.library)
	if rows := catalogRows(t, db); len(rows) != 0 {
		t.Fatalf("a catalog that no longer matches its signed sum filled rows: %+v", rows)
	}
}

// Deux versions : les lignes d'avant restent (une montée de modèle se calcule
// sur « la dernière version de catalog_models »), la nouvelle s'ajoute.
func TestR_D6_4_ANewerReleaseAddsToTheOlderRows(t *testing.T) {
	db := openCatalogDB(t)
	bench := newSyncBench(t)
	bench.importRelease(t, "v0.0.2", releasetest.CatalogArchive(t, map[string]string{"alpha": syncModel("alpha", "1", "1.0.0")}))
	bench.importRelease(t, "v0.0.3", releasetest.CatalogArchive(t, map[string]string{
		"alpha": syncModel("alpha", "2", "1.1.0"), "beta": syncModel("beta", "1", "3.1.4"),
	}))
	if _, err := syncCatalog(t, db, bench.library); err != nil {
		t.Fatal(err)
	}
	rows := catalogRows(t, db)
	if len(rows) != 3 || rows[0].Name != "alpha" || rows[0].Version != 1 || rows[1].Name != "alpha" || rows[1].Version != 2 || rows[2].Name != "beta" {
		t.Fatalf("rows %+v", rows)
	}
}

// R-D6-4 (ARB-103) : un officiel qui arrive après un import du même nom entre
// toujours. Il remplace l'import de même version ; les autres versions
// importées restent en base, écartées, et le journal nomme chacune.
func TestR_D6_4_AnOfficialArrivingAfterAnImportOfTheSameNameIsNeverRefused(t *testing.T) {
	db := openCatalogDB(t)
	importedRow(t, db, "alpha", 2, "mon-archive.tar.gz")
	importedRow(t, db, "alpha", 3, "mon-archive.tar.gz")
	importedRow(t, db, "beta", 1, "mon-archive.tar.gz")
	bench := newSyncBench(t)
	bench.importRelease(t, "v0.0.2", releasetest.CatalogArchive(t, map[string]string{"alpha": syncModel("alpha", "2", "1.0.0")}))

	var journal bytes.Buffer
	service := catalog.New(bench.library, db.DB, manifest.CatalogRules(), slog.New(slog.NewTextHandler(&journal, nil)))
	alerts := alert.New(db.DB, slog.New(slog.DiscardHandler))
	service.SetAlerter(alerts)
	report, err := service.Sync(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Refusals) != 0 {
		t.Fatalf("the official was refused: %+v", report.Refusals)
	}
	rows := catalogRows(t, db)
	if len(rows) != 3 || rows[0].Source != "release" || rows[0].Version != 2 || rows[1].Source != "import" || rows[1].Version != 3 || rows[2].Name != "beta" {
		t.Fatalf("rows %+v: alpha 2 official, alpha 3 and beta 1 kept as imported", rows)
	}
	want := []catalog.SetAside{
		{Model: catalog.ModelRef{Name: "alpha", Version: 2}, Replaced: true},
		{Model: catalog.ModelRef{Name: "alpha", Version: 3}},
	}
	if !slices.Equal(report.SetAside, want) {
		t.Fatalf("set aside %+v, want %+v", report.SetAside, want)
	}
	for _, line := range []string{"model=alpha version=2 replaced=true", "model=alpha version=3 replaced=false"} {
		if !strings.Contains(journal.String(), line) {
			t.Fatalf("the journal does not say %q:\n%s", line, journal.String())
		}
	}
	if strings.Contains(journal.String(), "model=beta") {
		t.Fatalf("beta is not set aside:\n%s", journal.String())
	}
	// La ligne « à traiter » : une alerte ouverte par nom écarté, aucune pour
	// beta, et une relecture n'en ouvre pas une seconde.
	if _, err := service.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	open, err := alerts.List(context.Background(), alert.StatusOpen)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 1 || open[0].Kind != alert.KindCatalogImportSetAside || open[0].Object.Name != "alpha" || open[0].Details.Target != "alpha" {
		t.Fatalf("open alerts %+v, want one catalog_import_set_aside for alpha", open)
	}
}

// R-D6-4 : la ligne importée que l'officiel remplace n'est la cible d'aucune
// clé étrangère. Le jour où une table la référence (un service installé
// depuis le catalogue, T08-04), ce test rougit : le remplacement devra dire
// ce que devient ce qui la cite.
func TestR_D6_4_NothingReferencesAReplacedImportedRow(t *testing.T) {
	db := openCatalogDB(t)
	tables, err := db.raw.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for tables.Next() {
		var name string
		if err := tables.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := errors.Join(tables.Err(), tables.Close()); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		var referencing int
		if err := db.raw.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_list(?) WHERE "table" = 'catalog_models'`, name).Scan(&referencing); err != nil {
			t.Fatal(err)
		}
		if referencing != 0 {
			t.Errorf("table %s references catalog_models: replacing an imported row must say what becomes of it", name)
		}
	}
}

// R-D6-4 : une version importée écartée ne se liste ni ne s'installe. Aucune
// lecture du catalogue ne propose encore de modèle (T08-03, T08-04) ; ce
// garde tient la porte : seul le magasin du catalogue lit catalog_models, par
// ces fonctions-là. Une lecture nouvelle le fait rougir, et doit écarter le
// masque par « NOT (importSetAside) » avant d'y être ajoutée.
func TestR_D6_4_NoCatalogReadOffersAnImportSetAside(t *testing.T) {
	known := []string{"catalog.go:AddImportedModel", "catalog.go:AddReleaseModel", "catalog.go:ImportsSetAside", "catalog.go:importSetAside", "catalog.go:judgeImported", "catalog.go:newestCatalogModels"}
	var readers []string
	forEachGoFile(t, moduleRoot(), false, func(path string, _ *token.FileSet, file *ast.File) {
		readers = append(readers, catalogReadersIn(path, file)...)
	})
	slices.Sort(readers)
	if !slices.Equal(readers, known) {
		t.Fatalf("functions and constants that cite catalog_models: %v, want %v", readers, known)
	}
}

// La garde voit une requête posée en constante de paquet, lue par une
// fonction sans littéral dans son corps.
func TestR_D6_4_TheCatalogReadGuardSeesPackageLevelSQL(t *testing.T) {
	const faulty = `package store

const listModels = "SELECT name FROM catalog_models"

func (db *DB) ListModels() {}
`
	file, err := parser.ParseFile(token.NewFileSet(), "x.go", faulty, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if readers := catalogReadersIn("x.go", file); !slices.Equal(readers, []string{"x.go:listModels"}) {
		t.Fatalf("readers %v, want [x.go:listModels]", readers)
	}
}

// catalogReadersIn nomme les fonctions et les valeurs de paquet du fichier
// dont une chaîne cite catalog_models.
func catalogReadersIn(path string, file *ast.File) []string {
	var readers []string
	for _, declaration := range file.Decls {
		switch declared := declaration.(type) {
		case *ast.FuncDecl:
			if declared.Body != nil && citesCatalogModels(declared.Body) {
				readers = append(readers, filepath.Base(path)+":"+declared.Name.Name)
			}
		case *ast.GenDecl:
			for _, spec := range declared.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for index, expression := range value.Values {
					if index < len(value.Names) && citesCatalogModels(expression) {
						readers = append(readers, filepath.Base(path)+":"+value.Names[index].Name)
					}
				}
			}
		}
	}
	return readers
}

// citesCatalogModels : une chaîne du nœud, concaténation comprise, cite
// catalog_models.
func citesCatalogModels(node ast.Node) bool {
	cites := false
	ast.Inspect(node, func(child ast.Node) bool {
		literal, ok := child.(*ast.BasicLit)
		if ok && literal.Kind == token.STRING && strings.Contains(literal.Value, "catalog_models") {
			cites = true
		}
		return !cites
	})
	return cites
}

// Un officiel qui se redit d'une livraison à l'autre avec un autre contenu
// reste refusé : seule la ligne importée cède.
func TestR_D6_4_AnOfficialDoesNotReplaceAnotherOfficial(t *testing.T) {
	db := openCatalogDB(t)
	bench := newSyncBench(t)
	bench.importRelease(t, "v0.0.2", releasetest.CatalogArchive(t, map[string]string{"alpha": syncModel("alpha", "2", "1.0.0")}))
	bench.importRelease(t, "v0.0.3", releasetest.CatalogArchive(t, map[string]string{"alpha": syncModel("alpha", "2", "6.6.6")}))
	report, err := syncCatalog(t, db, bench.library)
	if err != nil || len(report.Refusals) != 1 || len(report.SetAside) != 0 {
		t.Fatalf("report %+v, err %v", report, err)
	}
}

// Une version du modèle déjà là d'une livraison, redite par une autre livraison
// avec un autre contenu (même nom, même version, autre empreinte) : la ligne
// d'avant reste et le refus est dit (P6). Une version d'un modèle ne se réécrit pas.
func TestR_D6_4_AModelVersionIsNotRewrittenByALaterRelease(t *testing.T) {
	db := openCatalogDB(t)
	bench := newSyncBench(t)
	bench.importRelease(t, "v0.0.2", releasetest.CatalogArchive(t, map[string]string{"alpha": syncModel("alpha", "2", "1.0.0")}))
	if _, err := syncCatalog(t, db, bench.library); err != nil {
		t.Fatal(err)
	}
	first := catalogRows(t, db)
	bench.importRelease(t, "v0.0.3", releasetest.CatalogArchive(t, map[string]string{"alpha": syncModel("alpha", "2", "6.6.6")}))
	report, err := syncCatalog(t, db, bench.library)
	if err != nil {
		t.Fatal(err)
	}
	if after := catalogRows(t, db); !slices.Equal(first, after) {
		t.Fatalf("a model version was rewritten: %+v -> %+v", first, after)
	}
	if len(report.Refusals) != 1 || report.Refusals[0].Model != "alpha" {
		t.Fatalf("the rewrite is not said: %+v", report.Refusals)
	}
}

// Q-T08-02-1 (a) : après POST /control/admin/releases/import, serve remplit
// catalog_models de lui-même ; sans lui, la version entrée n'apporterait
// ses modèles qu'au prochain démarrage.
func TestR_D6_4_TheImportRouteFillsCatalogModels(t *testing.T) {
	ts := newTestServer(t)
	public, private, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	ts.trustReleasesSignedBy(t, public)
	ts.catalogSync = catalog.New(ts.releases, ts.db, manifest.CatalogRules(), slog.New(slog.DiscardHandler))
	raw, err := sql.Open("sqlite", filepath.Join(ts.state.Name(), brand.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	db := &catalogDB{DB: ts.db, raw: raw}
	if rows := catalogRows(t, db); len(rows) != 0 {
		t.Fatalf("rows before the import: %v", rows)
	}

	files := releasetest.Binaries("v0.0.2", "amd64")
	files["catalog.tar.gz"] = releasetest.CatalogArchive(t, map[string]string{
		"alpha": syncModel("alpha", "1", "1.0.0"), "beta": syncModel("beta", "1", "3.1.4"),
	})
	folder := releasetest.Write(t, private, "v0.0.2", files)
	got := callControl(ts, http.MethodPost, "/control/admin/releases/import", importBody(t, folder), rootUID)
	if got.Code != http.StatusOK {
		t.Fatalf("import: %d %s", got.Code, got.Body.String())
	}
	rows := catalogRows(t, db)
	if !slices.Equal(rowNames(rows), []string{"alpha", "beta"}) {
		t.Fatalf("rows after the import: %v", rows)
	}
	for _, row := range rows {
		if row.Source != "release" || row.SourceRef != "v0.0.2" {
			t.Errorf("row %+v", row)
		}
	}
}

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les cas des fichiers déclarés sont ceux du rendu (agentwire, testdata
// partagée) : l'agent rejuge ce que le serveur rend.
const confCasesDir = "../../wire/agentwire/testdata/compose/files"

// Le marqueur du dossier des routes de D5, que l'agent ne touche jamais.
var confRoutesMark = "." + brand.ID + "-routes"

type confCase struct {
	Project   string     `json:"project"`
	ServiceID string     `json:"service_id"`
	Units     []confUnit `json:"units"`
}

type confUnit struct {
	Name     string     `json:"name"`
	Image    string     `json:"image"`
	Ports    []string   `json:"ports"`
	DataPath string     `json:"data_path"`
	ConfDir  string     `json:"conf_dir"`
	Files    []confFile `json:"files"`
}

type confFile struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

func readConfCase(t *testing.T, name string) confCase {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(confCasesDir, name+".json")) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	var read confCase
	if err := decoder.Decode(&read); err != nil {
		t.Fatal(err)
	}
	return read
}

func (c confCase) orderFiles() []agentwire.OrderFile {
	var files []agentwire.OrderFile
	for _, unit := range c.Units {
		for _, file := range unit.Files {
			files = append(files, agentwire.OrderFile{Unit: unit.Name, Name: file.Name, SHA256: testkit.SHA256Hex([]byte(file.Content)), Content: []byte(file.Content), Refs: []string{}})
		}
	}
	return files
}

// confParams : les paramètres que le serveur signerait pour ce cas, le
// dossier étant le projet (un étage).
func confParams(t *testing.T, c confCase) agentwire.DockerParams {
	t.Helper()
	params := agentwire.DockerParams{ServiceID: c.ServiceID, Project: c.Project, Folder: c.Project, Compose: renderConfCase(t, c)}
	params.Files = c.orderFiles()
	return params
}

func (b *dockerBench) confJob(t *testing.T, c confCase, update bool) dockerJob {
	t.Helper()
	return dockerJob{params: confParams(t, c), update: update, root: b.root, trail: &deployTrail{}}
}

func (b *dockerBench) deployConf(t *testing.T, c confCase, update bool) {
	t.Helper()
	if _, _, err := b.tools.deployService(context.Background(), b.confJob(t, c, update)); err != nil {
		t.Fatalf("deploy %s (update %v): %v", c.Project, update, err)
	}
}

func readConfText(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(name) // #nosec G304 -- un fichier du banc.
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func writeConfText(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// readConfOrder juge les paramètres comme l'agent les reçoit, signés.
func readConfOrder(t *testing.T, params agentwire.DockerParams, update bool) *agentwire.ActionResult {
	t.Helper()
	kind := agentwire.KindDockerDeploy
	if update {
		kind = agentwire.KindDockerUpdate
	}
	_, refused := readDockerOrder(judgedOf(t, agentwire.OrderBody{RunID: "run_1", Kind: kind, Params: confParamsJSON(t, params)}), "/srv/workspace", update)
	return refused
}

// R-D4-2 : l'agent écrit conf/<unité>/<nom> avant up, d'un coup ; le rendu le
// monte en lecture seule. Il ne retire de conf/ que ce qu'il y a écrit. Le
// test qui ferme T06-31 côté agent.
func TestR_D4_2_TheAgentWritesConfAndMountsItReadOnly(t *testing.T) {
	t.Run("conf/ is written before up, 0750 and 0644", func(t *testing.T) {
		b := newDockerBench(t)
		c := readConfCase(t, "per-file")
		b.deployConf(t, c, false)
		for _, dir := range []string{"conf", "conf/web"} {
			if got := mode(t, b.path("site", filepath.FromSlash(dir))); got != confDirMode {
				t.Errorf("%s mode %v, want %v", dir, got, confDirMode)
			}
		}
		for _, file := range c.Units[0].Files {
			name := b.path("site", "conf", "web", file.Name)
			if got := readConfText(t, name); got != file.Content {
				t.Errorf("%s holds %q", file.Name, got)
			}
			if got := mode(t, name); got != confFileMode {
				t.Errorf("%s mode %v", file.Name, got)
			}
		}
		if info, err := os.Lstat(b.path("site", filepath.FromSlash(confFileList))); err != nil || !info.Mode().IsRegular() {
			t.Fatalf("%s: %v", confFileList, err)
		}
		if _, err := os.Stat(b.path("site", "conf", "db")); !os.IsNotExist(err) {
			t.Errorf("a unit without file has conf/db: %v", err)
		}
		entries, err := os.ReadDir(b.path("site", "conf", "web"))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.Contains(entry.Name(), ".tmp-") {
				t.Errorf("a temporary file is left: %s", entry.Name())
			}
		}
		if len(b.compose.upDirs) != 1 {
			t.Fatalf("up ran %d times", len(b.compose.upDirs))
		}
		if !strings.Contains(readConfText(t, b.path("site", "compose.yml")), "./conf/web/nginx.conf:/etc/nginx/nginx.conf:ro") {
			t.Fatal("the written compose.yml does not mount the file read-only")
		}
	})

	t.Run("a changed content replaces the file, a dropped one goes, a foreign one stays", func(t *testing.T) {
		b := newDockerBench(t)
		c := readConfCase(t, "per-file")
		b.deployConf(t, c, false)
		foreign := map[string]string{
			b.path("site", "conf", "web", "local.conf"): "écrit à la main\n",
			b.path("site", "conf", "notes.txt"):         "une note\n",
		}
		for name, content := range foreign {
			writeConfText(t, name, content)
		}
		changed := readConfCase(t, "per-file")
		changed.Units[0].Files[0].Content = strings.Replace(changed.Units[0].Files[0].Content, "version 1", "version 2", 1)
		changed.Units[0].Files = changed.Units[0].Files[:1]
		b.deployConf(t, changed, true)
		if got := readConfText(t, b.path("site", "conf", "web", "nginx.conf")); got != changed.Units[0].Files[0].Content {
			t.Errorf("nginx.conf holds %q", got)
		}
		if _, err := os.Lstat(b.path("site", "conf", "web", "mime.types")); !os.IsNotExist(err) {
			t.Errorf("a file the declaration dropped is still there: %v", err)
		}
		for name, content := range foreign {
			if got := readConfText(t, name); got != content {
				t.Errorf("%s was touched: %q", name, got)
			}
		}
	})

	t.Run("with conf_dir, a file the agent did not write survives", func(t *testing.T) {
		b := newDockerBench(t)
		c := readConfCase(t, "conf-dir")
		b.deployConf(t, c, false)
		if got := readConfText(t, b.path("proxy", "conf", "proxy", "routes", "interface.yml")); got != c.Units[0].Files[1].Content {
			t.Fatalf("routes/interface.yml holds %q", got)
		}
		if got := mode(t, b.path("proxy", "conf", "proxy", "routes")); got != confDirMode {
			t.Errorf("routes mode %v", got)
		}
		route := b.path("proxy", "conf", "proxy", "routes", "svc-0123456789abcdef.yml")
		marker := b.path("proxy", "conf", "proxy", "routes", confRoutesMark)
		writeConfText(t, route, "http: {routers: {svc: {}}}\n")
		writeConfText(t, marker, "")
		changed := readConfCase(t, "conf-dir")
		changed.Units[0].Files[0].Content += "log:\n  level: INFO\n"
		changed.Units[0].Files = changed.Units[0].Files[:1]
		b.deployConf(t, changed, true)
		if got := readConfText(t, route); got != "http: {routers: {svc: {}}}\n" {
			t.Errorf("the route of another service was touched: %q", got)
		}
		if _, err := os.Lstat(marker); err != nil {
			t.Errorf("the routes marker went: %v", err)
		}
		if _, err := os.Lstat(b.path("proxy", "conf", "proxy", "routes", "interface.yml")); !os.IsNotExist(err) {
			t.Errorf("a declared file the proxy dropped is still there: %v", err)
		}
	})

	t.Run("a mount without :ro is a bad order", func(t *testing.T) {
		c := readConfCase(t, "per-file")
		params := confParams(t, c)
		params.Compose = strings.Replace(params.Compose, "/etc/nginx/nginx.conf:ro", "/etc/nginx/nginx.conf", 1)
		if refused := readConfOrder(t, params, true); refused == nil || refused.Reason != agentwire.ReasonBadOrder {
			t.Fatalf("result %+v", refused)
		}
	})

	t.Run("a file off the order's list is a bad order", func(t *testing.T) {
		c := readConfCase(t, "per-file")
		params := confParams(t, c)
		params.Files = c.orderFiles()[:1]
		if refused := readConfOrder(t, params, true); refused == nil || refused.Reason != agentwire.ReasonBadOrder {
			t.Fatalf("result %+v", refused)
		}
	})

	t.Run("a listed file the compose does not mount is a bad order", func(t *testing.T) {
		c := readConfCase(t, "per-file")
		params := confParams(t, c)
		extra := agentwire.OrderFile{Unit: "web", Name: "extra.conf", SHA256: testkit.SHA256Hex([]byte("x")), Content: []byte("x"), Refs: []string{}}
		params.Files = append(c.orderFiles(), extra)
		if refused := readConfOrder(t, params, true); refused == nil || refused.Reason != agentwire.ReasonBadOrder {
			t.Fatalf("result %+v", refused)
		}
	})

	t.Run("the rendered order is accepted", func(t *testing.T) {
		for _, name := range []string{"per-file", "conf-dir"} {
			c := readConfCase(t, name)
			for _, update := range []bool{false, true} {
				if refused := readConfOrder(t, confParams(t, c), update); refused != nil {
					t.Errorf("%s (update %v): %+v", name, update, refused)
				}
			}
		}
	})
}

// R-D4-3 côté agent : un contenu dont l'empreinte n'est pas celle de l'ordre,
// ou hors bornes, est un ordre mal formé, refusé avant toute écriture.
func TestR_D4_3_TheAgentRefusesAFileOutOfBounds(t *testing.T) {
	c := readConfCase(t, "per-file")
	good := confParams(t, c)
	files := c.orderFiles()
	variants := map[string]func([]agentwire.OrderFile){
		"a content that is not the digest": func(files []agentwire.OrderFile) { files[0].Content = append(slices.Clone(files[0].Content), ' ') },
		"a nul character": func(files []agentwire.OrderFile) {
			files[0].Content = []byte("a\x00")
			files[0].SHA256 = testkit.SHA256Hex(files[0].Content)
		},
		"65 KiB": func(files []agentwire.OrderFile) {
			files[0].Content = bytes.Repeat([]byte("a"), 65<<10)
			files[0].SHA256 = testkit.SHA256Hex(files[0].Content)
		},
		"a name that climbs": func(files []agentwire.OrderFile) { files[0].Name = "../nginx.conf" },
	}
	for name, change := range variants {
		forged := slices.Clone(files)
		change(forged)
		params := good
		params.Files = forged
		if refused := readConfOrder(t, params, true); refused == nil || refused.Reason != agentwire.ReasonBadOrder {
			t.Errorf("%s: %+v", name, refused)
		}
	}
}

// Sécurité : un lien symbolique à la place de conf/, de conf/<unité>/ ou d'un
// fichier ne fait jamais écrire hors du dossier du service. Comme les
// dossiers de données (judgeDirEntry), un dossier lien refuse l'ordre.
func TestConfFiles_ALinkNeverLeadsOutOfTheServiceFolder(t *testing.T) {
	for _, place := range []string{"conf", "conf/web", "conf/web/nginx.conf"} {
		t.Run(place, func(t *testing.T) {
			b := newDockerBench(t)
			c := readConfCase(t, "per-file")
			b.deployConf(t, c, false)
			outside := cleanTempDir(t)
			target := filepath.Join(outside, "target")
			writeConfText(t, filepath.Join(target, "nginx.conf"), "hors du service\n")
			writeConfText(t, filepath.Join(target, "web", "nginx.conf"), "hors du service\n")
			if strings.HasSuffix(place, ".conf") {
				target = filepath.Join(target, "nginx.conf")
			}
			inside := b.path("site", filepath.FromSlash(place))
			if err := os.RemoveAll(inside); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, inside); err != nil {
				t.Fatal(err)
			}
			changed := readConfCase(t, "per-file")
			changed.Units[0].Files[0].Content = "écrit par l'ordre\n"
			_, _, err := b.tools.deployService(context.Background(), b.confJob(t, changed, true))
			if !strings.HasSuffix(place, ".conf") {
				if err == nil || deployReasonOf(t, err) != agentwire.ReasonPathOutsideRight {
					t.Fatalf("a link in place of %s: %v", place, err)
				}
			}
			for _, name := range []string{filepath.Join(outside, "target", "nginx.conf"), filepath.Join(outside, "target", "web", "nginx.conf")} {
				if got := readConfText(t, name); got != "hors du service\n" {
					t.Fatalf("%s was written through the link: %q", name, got)
				}
			}
		})
	}
}

// Sécurité : la liste conf/.kagu-files ne fait retirer que des fichiers sous
// conf/<unité>/. Une liste forgée qui nomme le compose, l'.env, un dossier
// de données ou un chemin absolu ne fait rien retirer d'autre.
func TestConfFiles_TheListNeverRemovesOutsideConf(t *testing.T) {
	b := newDockerBench(t)
	c := readConfCase(t, "per-file")
	job := b.confJob(t, c, false)
	setEnv(&job, map[string]string{"CLE": "valeur"}) // gitleaks:allow
	if _, _, err := b.tools.deployService(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(cleanTempDir(t), "keep")
	writeConfText(t, outside, "garder\n")
	keep := map[string]string{
		b.path("site", ".env"):                  "CLE='valeur'\n", // gitleaks:allow
		b.path("site", "data-keep"):             "garder\n",
		b.path("site", "conf", "web", "a.conf"): "garder\n",
		outside:                                 "garder\n",
	}
	for name, content := range keep {
		if name != b.path("site", ".env") {
			writeConfText(t, name, content)
		}
	}
	forged := forgedFileList([]string{"web/../../.env", "../.env", "../data-keep", "web/a.conf/..", outside, "web/../../../" + filepath.Base(filepath.Dir(outside)) + "/keep"})
	if err := os.WriteFile(b.path("site", filepath.FromSlash(confFileList)), forged, 0o600); err != nil {
		t.Fatal(err)
	}
	b.deployConf(t, c, true)
	for name, content := range keep {
		if got := readConfText(t, name); got != content {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// D4 §6 : un fichier qui ne peut pas s'écrire refuse le déploiement avant
// toute écriture : l'ancien compose.yml et l'ancien conf/ restent, up ne
// tourne pas.
func TestConfFiles_AnUnwritableFileLeavesTheOldConf(t *testing.T) {
	b := newDockerBench(t)
	c := readConfCase(t, "per-file")
	b.deployConf(t, c, false)
	before := readConfText(t, b.path("site", "compose.yml"))
	oldContent := c.Units[0].Files[0].Content
	mime := b.path("site", "conf", "web", "mime.types")
	if err := os.Remove(mime); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(mime, 0o750); err != nil {
		t.Fatal(err)
	}
	changed := readConfCase(t, "per-file")
	changed.Units[0].Files[0].Content = "écrit par l'ordre\n"
	if _, _, err := b.tools.deployService(context.Background(), b.confJob(t, changed, true)); err == nil {
		t.Fatal("a folder in place of a declared file was overwritten")
	}
	if got := readConfText(t, b.path("site", "conf", "web", "nginx.conf")); got != oldContent {
		t.Errorf("nginx.conf was written before the refusal: %q", got)
	}
	if got := readConfText(t, b.path("site", "compose.yml")); got != before {
		t.Error("compose.yml was written before the refusal")
	}
	if len(b.compose.upDirs) != 1 {
		t.Errorf("up ran %d times", len(b.compose.upDirs))
	}
}

// D4 §5 : le rapport de déploiement porte l'empreinte du contenu déclaré de
// chaque fichier écrit, jamais le contenu.
func TestR_D4_2_TheReportCarriesTheDeclaredDigestOfEachFile(t *testing.T) {
	b := newDockerBench(t)
	c := readConfCase(t, "per-file")
	job := b.confJob(t, c, false)
	output, _, err := b.tools.deployService(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}
	result := dockerResultOf("run_1", output, *job.trail, nil)
	want := map[string]string{}
	for _, file := range c.orderFiles() {
		want[file.Unit+"/"+file.Name] = file.SHA256
	}
	if result.Deploy == nil {
		t.Fatal("the result has no deploy section")
	}
	got := result.Deploy.Files
	if len(got) != len(want) {
		t.Fatalf("digests %v, want %v", got, want)
	}
	for key, digest := range want {
		if got[key] != digest {
			t.Errorf("%s: %q, want %q", key, got[key], digest)
		}
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range c.orderFiles() {
		if bytes.Contains(encoded, []byte("listen 80")) || bytes.Contains(encoded, file.Content) {
			t.Fatalf("the result carries a content: %s", encoded)
		}
	}
}

// renderConfCase rend le compose.yml d'un cas avec ses fichiers, comme le
// serveur (agentwire.RenderCompose).
func renderConfCase(t *testing.T, c confCase) string {
	t.Helper()
	units := make([]agentwire.ComposeUnit, 0, len(c.Units))
	for _, unit := range c.Units {
		composed := agentwire.ComposeUnit{Name: unit.Name, Image: unit.Image, Ports: unit.Ports, ConfDir: unit.ConfDir}
		for _, file := range unit.Files {
			composed.Files = append(composed.Files, agentwire.ComposeFile{Name: file.Name, Path: file.Path, SHA256: testkit.SHA256Hex([]byte(file.Content))})
		}
		units = append(units, composed)
	}
	compose, _, err := agentwire.RenderCompose(c.Project, c.ServiceID, units)
	if err != nil {
		t.Fatal(err)
	}
	return string(compose)
}

// confParamsJSON écrit les paramètres comme le serveur les signe (le JSON
// canonique de DockerParams, files compris).
func confParamsJSON(t *testing.T, params agentwire.DockerParams) json.RawMessage {
	t.Helper()
	encoded, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

// forgedFileList écrit une liste conf/.<produit>-files qui nomme ces entrées,
// dans le format que l'agent tient (JSON).
func forgedFileList(entries []string) []byte {
	encoded, _ := json.Marshal(entries)
	return encoded
}

// E08-01 (FIX-1.0-CATALOGUE) : le conteneur d'un modèle (Apache de WordPress)
// n'est ni le compte de l'agent ni son groupe : conf/<unité>/, qu'il reçoit
// monté, doit se traverser de tous. Le mode est écrit en dur, pas lu de la
// constante : un retour à 0750 fait rougir le test.
func TestR_D4_2_ConfDirsAreTraversableByAContainerAccount(t *testing.T) {
	const traversable os.FileMode = 0o755
	t.Run("a new service gets 0755 dirs", func(t *testing.T) {
		b := newDockerBench(t)
		b.deployConf(t, readConfCase(t, "per-file"), false)
		for _, dir := range []string{"conf", "conf/web"} {
			if got := mode(t, b.path("site", filepath.FromSlash(dir))); got != traversable {
				t.Errorf("%s mode %v, want %v", dir, got, traversable)
			}
		}
	})
	t.Run("a dir left in 0750 by an earlier version is opened again", func(t *testing.T) {
		b := newDockerBench(t)
		b.deployConf(t, readConfCase(t, "per-file"), false)
		for _, dir := range []string{"conf", "conf/web"} {
			if err := os.Chmod(b.path("site", filepath.FromSlash(dir)), 0o750); err != nil {
				t.Fatal(err)
			}
		}
		b.deployConf(t, readConfCase(t, "per-file"), true)
		for _, dir := range []string{"conf", "conf/web"} {
			if got := mode(t, b.path("site", filepath.FromSlash(dir))); got != traversable {
				t.Errorf("%s mode %v after the redeploy, want %v", dir, got, traversable)
			}
		}
	})
}

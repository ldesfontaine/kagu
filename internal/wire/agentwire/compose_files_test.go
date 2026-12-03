package agentwire

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

// Les dorés des fichiers déclarés (R-D4-2) : testdata/compose/files/<cas>.json
// dit les valeurs, <cas>.yml les octets que RenderCompose en écrit (-update,
// puis relus ligne à ligne). Le serveur
// (internal/domain/deploy) et l'agent (internal/edge/agent) lisent les mêmes
// fichiers : un rendu, deux côtés.
const filesGoldenDir = "testdata/compose/files"

// confLabel : le label qui fait recréer le conteneur quand un contenu change.
const confLabel = brand.LabelPrefix + "conf"

type filesCase struct {
	Project   string      `json:"project"`
	ServiceID string      `json:"service_id"`
	Units     []filesUnit `json:"units"`
}

type filesUnit struct {
	Name     string         `json:"name"`
	Image    string         `json:"image"`
	Ports    []string       `json:"ports"`
	DataPath string         `json:"data_path"`
	ConfDir  string         `json:"conf_dir"`
	Files    []filesContent `json:"files"`
}

type filesContent struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

func readFilesCase(t *testing.T, name string) filesCase {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(filesGoldenDir, name+".json")) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	var read filesCase
	if err := decoder.Decode(&read); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return read
}

func (c filesCase) composeUnits(t *testing.T) []ComposeUnit {
	t.Helper()
	units := make([]ComposeUnit, 0, len(c.Units))
	for _, unit := range c.Units {
		rendered := ComposeUnit{Name: unit.Name, Image: unit.Image, Ports: unit.Ports}
		if unit.DataPath != "" {
			rendered = unitWithDataPath(rendered, unit.DataPath)
		}
		if len(unit.Files) > 0 {
			files := make([]ComposeFile, 0, len(unit.Files))
			for _, file := range unit.Files {
				files = append(files, ComposeFile{Name: file.Name, Path: file.Path, SHA256: testkit.SHA256Hex([]byte(file.Content))})
			}
			rendered.Files, rendered.ConfDir = files, unit.ConfDir
		}
		units = append(units, rendered)
	}
	return units
}

// orderFiles : la liste que l'ordre porte, dans l'ordre de déclaration.
func (c filesCase) orderFiles() []OrderFile {
	var files []OrderFile
	for _, unit := range c.Units {
		for _, file := range unit.Files {
			files = append(files, OrderFile{Unit: unit.Name, Name: file.Name, SHA256: testkit.SHA256Hex([]byte(file.Content)), Content: []byte(file.Content), Refs: []string{}})
		}
	}
	return files
}

func (c filesCase) dataDirs() []string {
	var dirs []string
	for _, unit := range c.Units {
		if unit.DataPath != "" {
			dirs = append(dirs, unit.Name)
		}
	}
	return dirs
}

// renderFilesCase rend un cas, le compare à son doré et vérifie que l'agent
// relit le fichier tel quel avec la liste de l'ordre.
func renderFilesCase(t *testing.T, c filesCase, golden string) []byte {
	t.Helper()
	compose, _, err := RenderCompose(c.Project, c.ServiceID, c.composeUnits(t))
	if err != nil {
		t.Fatal(err)
	}
	if golden != "" {
		goldentest.Compare(t, filepath.Join(filesGoldenDir, golden+".yml"), string(compose))
	}
	if err := CheckCompose(string(compose), c.Project, c.ServiceID, c.dataDirs(), c.orderFiles()); err != nil {
		t.Fatalf("the agent refuses the rendered file: %v", err)
	}
	return compose
}

type renderedService struct {
	Volumes []string          `yaml:"volumes"`
	Labels  map[string]string `yaml:"labels"`
}

func servicesOf(t *testing.T, compose []byte) map[string]renderedService {
	t.Helper()
	var read struct {
		Services map[string]renderedService `yaml:"services"`
	}
	if err := yaml.Unmarshal(compose, &read); err != nil {
		t.Fatal(err)
	}
	return read.Services
}

// R-D4-2 : chaque fichier d'une unité est monté seul, en lecture seule, depuis
// conf/<unité>/<nom> ; l'unité porte le label <préfixe>.conf, une unité sans
// fichier ne le porte pas.
func TestR_D4_2_EachFileIsMountedReadOnly(t *testing.T) {
	c := readFilesCase(t, "per-file")
	services := servicesOf(t, renderFilesCase(t, c, "per-file"))
	want := []string{"./conf/web/nginx.conf:/etc/nginx/nginx.conf:ro", "./conf/web/mime.types:/etc/nginx/mime.types:ro"}
	if got := services["web"].Volumes; !slices.Equal(got, want) {
		t.Fatalf("web volumes %v, want %v", got, want)
	}
	if services["web"].Labels[confLabel] == "" {
		t.Fatalf("web has no %s label: %v", confLabel, services["web"].Labels)
	}
	if _, found := services["db"].Labels[confLabel]; found || len(services["db"].Volumes) != 0 {
		t.Fatalf("db has no file: %+v", services["db"])
	}
}

// R-D4-2 : avec conf_dir, un seul montage du dossier conf/<unité>, en lecture
// seule ; les noms à un étage de dossier (routes/…) n'y font pas de ligne.
func TestR_D4_2_AConfDirIsOneReadOnlyMount(t *testing.T) {
	c := readFilesCase(t, "conf-dir")
	services := servicesOf(t, renderFilesCase(t, c, "conf-dir"))
	if got, want := services["proxy"].Volumes, []string{"./conf/proxy:/etc/traefik:ro"}; !slices.Equal(got, want) {
		t.Fatalf("proxy volumes %v, want %v", got, want)
	}
	if services["proxy"].Labels[confLabel] == "" {
		t.Fatalf("proxy has no %s label", confLabel)
	}
}

// Le dossier de données vient avant les fichiers (ordre proposé, P6) ; les
// deux se rendent ensemble et se relisent.
func TestR_D4_2_DataThenConfMounts(t *testing.T) {
	c := readFilesCase(t, "per-file")
	c.Units[0].DataPath = "/usr/share/nginx/html"
	services := servicesOf(t, renderFilesCase(t, c, ""))
	want := []string{"./data/web:/usr/share/nginx/html", "./conf/web/nginx.conf:/etc/nginx/nginx.conf:ro", "./conf/web/mime.types:/etc/nginx/mime.types:ro"}
	if got := services["web"].Volumes; !slices.Equal(got, want) {
		t.Fatalf("web volumes %v, want %v", got, want)
	}
}

// Le piège du ticket : un fichier monté seul garde l'ancien inode. Changer le
// seul contenu doit changer le compose.yml, et seulement la ligne du label :
// up recrée alors le conteneur, et rien d'autre ne bouge.
func TestR_D4_2_ChangingOnlyAContentChangesOnlyTheLabel(t *testing.T) {
	c := readFilesCase(t, "per-file")
	before := renderFilesCase(t, c, "")
	again := renderFilesCase(t, readFilesCase(t, "per-file"), "")
	if !bytes.Equal(before, again) {
		t.Fatal("same files, another compose file")
	}
	c.Units[0].Files[0].Content = strings.Replace(c.Units[0].Files[0].Content, "version 1", "version 2", 1)
	after := renderFilesCase(t, c, "")
	beforeLines, afterLines := strings.Split(string(before), "\n"), strings.Split(string(after), "\n")
	if len(beforeLines) != len(afterLines) {
		t.Fatalf("a content changed the shape of the file:\n%s\n---\n%s", before, after)
	}
	var changed []string
	for index := range beforeLines {
		if beforeLines[index] != afterLines[index] {
			changed = append(changed, afterLines[index])
		}
	}
	if len(changed) != 1 || !strings.Contains(changed[0], confLabel+":") {
		t.Fatalf("lines changed %q, want only the %s label", changed, confLabel)
	}
	// Le label suit aussi le nom : un fichier renommé est un autre fichier.
	renamed := readFilesCase(t, "per-file")
	renamed.Units[0].Files[1].Name = "types.conf"
	if servicesOf(t, renderFilesCase(t, renamed, ""))["web"].Labels[confLabel] == servicesOf(t, before)["web"].Labels[confLabel] {
		t.Fatal("a renamed file keeps the label")
	}
}

// Le label passe le juge des labels de l'agent (dockerwatch.ownLabels) :
// court, sans caractère de contrôle, jamais vide. Il ne dit aucun contenu.
func TestR_D4_2_TheConfLabelIsAShortDigest(t *testing.T) {
	c := readFilesCase(t, "per-file")
	value := servicesOf(t, renderFilesCase(t, c, ""))["web"].Labels[confLabel]
	if value == "" || len(value) > 255 || untrusted.HasControl(value) {
		t.Fatalf("label %q", value)
	}
	for _, unit := range c.Units {
		for _, file := range unit.Files {
			if strings.Contains(value, file.Content) || strings.Contains(value, file.Name) {
				t.Fatalf("the label %q says what a file holds", value)
			}
		}
	}
}

// R-D4-2 côté agent : les montages conf/ sont exactement ceux de la liste de
// l'ordre, en lecture seule. Chaque variante d'un fichier rendu est refusée.
func TestR_D4_2_TheAgentRefusesConfMountsOutsideTheList(t *testing.T) {
	c := readFilesCase(t, "per-file")
	compose := string(renderFilesCase(t, c, ""))
	files := c.orderFiles()
	nginxLine := "./conf/web/nginx.conf:/etc/nginx/nginx.conf:ro"
	if !strings.Contains(compose, nginxLine) {
		t.Fatalf("the rendered file lacks %s:\n%s", nginxLine, compose)
	}
	forged := map[string]string{
		"without :ro":           strings.Replace(compose, nginxLine, "./conf/web/nginx.conf:/etc/nginx/nginx.conf", 1),
		"read-write":            strings.Replace(compose, nginxLine, "./conf/web/nginx.conf:/etc/nginx/nginx.conf:rw", 1),
		"another option":        strings.Replace(compose, nginxLine, "./conf/web/nginx.conf:/etc/nginx/nginx.conf:ro,z", 1),
		"climbs out of conf":    strings.Replace(compose, nginxLine, "./conf/web/../../.env:/etc/nginx/nginx.conf:ro", 1),
		"another unit's folder": strings.Replace(compose, nginxLine, "./conf/db/nginx.conf:/etc/nginx/nginx.conf:ro", 1),
		"a file off the list":   strings.Replace(compose, nginxLine, "./conf/web/extra.conf:/etc/nginx/nginx.conf:ro", 1),
		"the whole conf root":   strings.Replace(compose, nginxLine, "./conf:/etc/nginx:ro", 1),
		"the host's /etc":       strings.Replace(compose, nginxLine, "/etc:/etc/nginx:ro", 1),
		"mounted on /":          strings.Replace(compose, nginxLine, "./conf/web/nginx.conf:/:ro", 1),
		"a listed file missing": strings.Replace(compose, "      - "+nginxLine+"\n", "", 1),
	}
	for name, text := range forged {
		if text == compose {
			t.Fatalf("%s: the variant changed nothing", name)
		}
		if err := CheckCompose(text, c.Project, c.ServiceID, nil, files); !errors.Is(err, ErrComposeNotOurs) {
			t.Errorf("%s: %v", name, err)
		}
	}

	lists := map[string][]OrderFile{
		"a file the compose does not mount":  append(slices.Clone(files), OrderFile{Unit: "web", Name: "extra.conf", SHA256: testkit.SHA256Hex([]byte("x")), Content: []byte("x"), Refs: []string{}}),
		"a file of a unit that is not there": append(slices.Clone(files), OrderFile{Unit: "ghost", Name: "a.conf", SHA256: testkit.SHA256Hex([]byte("x")), Content: []byte("x"), Refs: []string{}}),
		"a file moved to another unit":       {{Unit: "db", Name: files[0].Name, SHA256: files[0].SHA256, Content: files[0].Content, Refs: []string{}}, files[1]},
		"another content than the label":     {{Unit: "web", Name: files[0].Name, SHA256: testkit.SHA256Hex([]byte("other")), Content: []byte("other"), Refs: []string{}}, files[1]},
		"no list at all":                     nil,
	}
	for name, list := range lists {
		if err := CheckCompose(compose, c.Project, c.ServiceID, nil, list); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Un ordre d'avant T06-31, sans fichier, reste accepté tel quel : le
// compose.yml d'un service sans fichier ne change pas d'un octet.
func TestR_D4_2_AServiceWithoutFilesRendersAsBefore(t *testing.T) {
	units := []ComposeUnit{
		unitWithDataPath(ComposeUnit{Name: "app", Image: "nextcloud:29.0.4", Ports: []string{"8080:80"}}, "/var/www/html"),
		{Name: "db", Image: "postgres:16.4"},
	}
	compose, dataDirs, err := RenderCompose("nextcloud", "svc_1", units)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(compose), "conf") {
		t.Fatalf("a service without files mounts conf/:\n%s", compose)
	}
	if err := CheckCompose(string(compose), "nextcloud", "svc_1", dataDirs, nil); err != nil {
		t.Fatal(err)
	}
}

// Un montage conf/ que l'ordre ne liste pas est refusé, en lecture seule ou
// non.
func TestCheckCompose_AConfMountWithoutListIsRefused(t *testing.T) {
	compose, dataDirs, err := RenderCompose("nextcloud", "svc_1", []ComposeUnit{
		unitWithDataPath(ComposeUnit{Name: "app", Image: "nextcloud:29.0.4"}, "/var/www/html"),
	})
	if err != nil {
		t.Fatal(err)
	}
	dataLine := "      - ./data/app:/var/www/html\n"
	for name, extra := range map[string]string{
		"read-only file": "      - ./conf/app/config.php:/var/www/html/config/config.php:ro\n",
		"read-only dir":  "      - ./conf/app:/var/www/html/config:ro\n",
		"writable file":  "      - ./conf/app/config.php:/var/www/html/config/config.php\n",
	} {
		forged := strings.Replace(string(compose), dataLine, dataLine+extra, 1)
		if forged == string(compose) {
			t.Fatalf("%s: the variant changed nothing:\n%s", name, compose)
		}
		if err := CheckCompose(forged, "nextcloud", "svc_1", dataDirs, nil); !errors.Is(err, ErrComposeNotOurs) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// R-D4-3 côté agent : la liste de l'ordre tient ses bornes, chaque empreinte
// est recalculée. 64 Kio par fichier, 16 fichiers et 256 Kio par service,
// UTF-8 sans caractère nul ; un nom au motif de D4 §5, jamais « .. ».
func TestR_D4_3_TheOrderFilesHoldTheirBounds(t *testing.T) {
	file := func(unit, name, content string) OrderFile {
		return OrderFile{Unit: unit, Name: name, SHA256: testkit.SHA256Hex([]byte(content)), Content: []byte(content), Refs: []string{}}
	}
	many := func(count, size int) []OrderFile {
		files := make([]OrderFile, 0, count)
		for index := range count {
			files = append(files, file("web", "f"+strings.Repeat("x", index)+".conf", strings.Repeat("a", size)))
		}
		return files
	}
	full := many(4, 64<<10)
	accepted := map[string][]OrderFile{
		"one file":                     {file("web", "nginx.conf", "events {}\n")},
		"an empty file":                {file("web", "empty.conf", "")},
		"64 KiB exactly":               {file("web", "big.conf", strings.Repeat("a", 64<<10))},
		"16 files":                     many(16, 10),
		"256 KiB exactly":              full,
		"a name of 63 characters":      {file("web", strings.Repeat("a", 59)+".yml", "a")},
		"a name with a folder":         {file("proxy", "routes/interface.yml", "http: {}\n")},
		"utf-8 beyond ascii":           {file("web", "index.conf", "réglage = « oui »\n")},
		"a dollar stays text":          {file("web", "nginx.conf", "proxy_set_header Host $host;\n")},
		"two units with the same name": {file("web", "app.conf", "a"), file("db", "app.conf", "b")},
	}
	for name, files := range accepted {
		if err := CheckFiles(files); err != nil {
			t.Errorf("%s: refused: %v", name, err)
		}
	}

	wrongDigest := file("web", "nginx.conf", "events {}\n")
	wrongDigest.SHA256 = testkit.SHA256Hex([]byte("events {}"))
	upperDigest := file("web", "nginx.conf", "events {}\n")
	upperDigest.SHA256 = strings.ToUpper(upperDigest.SHA256)
	prefixedDigest := file("web", "nginx.conf", "events {}\n")
	prefixedDigest.SHA256 = "sha256:" + prefixedDigest.SHA256
	refused := map[string][]OrderFile{
		"64 KiB and one byte":   {file("web", "big.conf", strings.Repeat("a", 64<<10+1))},
		"65 KiB":                {file("web", "big.conf", strings.Repeat("a", 65<<10))},
		"17 files":              many(17, 10),
		"256 KiB and one byte":  append(full, file("web", "one.conf", "a")),
		"a nul character":       {file("web", "nginx.conf", "events {}\x00\n")},
		"not utf-8":             {file("web", "nginx.conf", "events {}\xff\n")},
		"a digest of another":   {wrongDigest},
		"an uppercase digest":   {upperDigest},
		"a prefixed digest":     {prefixedDigest},
		"an empty name":         {file("web", "", "a")},
		"a name that climbs":    {file("web", "../compose.yml", "a")},
		"a name with dot dot":   {file("web", "a..b", "a")},
		"the agent's own list":  {file("web", "."+brand.ID+"-files", "a")},
		"the routes marker":     {file("proxy", "routes/."+brand.ID+"-routes", "a")},
		"a hidden name":         {file("web", ".htpasswd", "a")},
		"two folder levels":     {file("proxy", "routes/a/b.yml", "a")},
		"an absolute name":      {file("web", "/etc/passwd", "a")},
		"a name with a colon":   {file("web", "a:b.conf", "a")},
		"a name too long":       {file("web", strings.Repeat("a", 64), "a")},
		"the same file twice":   {file("web", "nginx.conf", "a"), file("web", "nginx.conf", "b")},
		"a unit that is no dir": {file("../web", "nginx.conf", "a")},
	}
	for name, files := range refused {
		if err := CheckFiles(files); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Taille de l'ordre (D4 §5, P5) : un contenu part en base64, sa place dans
// l'ordre ne dépend pas de ses caractères (en texte JSON, un caractère de
// contrôle en prendrait six). 256 Kio des pires caractères, un compose.yml à
// sa borne dont chaque octet passe en deux (guillemets échappés) et le plus
// gros secret scellé tiennent dans un événement, l'enveloppe passée en
// base64. Un compose.yml fait presque tout de « < » (six octets en JSON) ne
// tiendrait pas avec 256 Kio de fichiers : le serveur ne l'envoie pas
// (writeAgentEvent).
func TestR_D4_3_TheBiggestOrderFitsInAnEvent(t *testing.T) {
	worstText := strings.Repeat("\x01", 64<<10)
	files := make([]OrderFile, 0, 4)
	for index := range 4 {
		files = append(files, OrderFile{Unit: "web", Name: "f" + strings.Repeat("x", index), SHA256: testkit.SHA256Hex([]byte(worstText)), Content: []byte(worstText), Refs: []string{}})
	}
	if err := CheckFiles(files); err != nil {
		t.Fatalf("256 KiB of control characters: %v", err)
	}
	encoded, err := json.Marshal(files)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > MaxConfBytes*4/3+4<<10 {
		t.Fatalf("256 KiB of files take %d bytes in an order", len(encoded))
	}
	sealedSecret := (MaxSecretBytes + 64) * 4 / 3
	envelope := (len(encoded)+MaxComposeBytes*2+sealedSecret)*4/3 + 4<<10
	if envelope > MaxEventBytes {
		t.Fatalf("the biggest order is %d bytes, an event %d", envelope, MaxEventBytes)
	}
}

// R-D4-2 au rendu : un nom à dossier seulement avec conf_dir ; un chemin dans
// le conteneur pour chaque fichier monté seul, aucun avec conf_dir ; deux
// fichiers d'une unité jamais sur le même chemin ; conf_dir au motif d'un
// chemin du conteneur, jamais « / ». Chaque refus arrive avant l'écriture.
func TestRenderCompose_ConfFilesHoldTheirForm(t *testing.T) {
	digest := testkit.SHA256Hex([]byte("a"))
	unit := ComposeUnit{Name: "web", Image: "nginx:1.27.2"}
	render := func(confDir string, files ...ComposeFile) error {
		_, _, err := RenderCompose("site", "svc_1", []ComposeUnit{withConfFiles(unit, confDir, files...)})
		return err
	}
	accepted := map[string]func() error{
		"one file": func() error {
			return render("", ComposeFile{Name: "nginx.conf", Path: "/etc/nginx/nginx.conf", SHA256: digest})
		},
		"a dir of files": func() error { return render("/etc/traefik", ComposeFile{Name: "routes/a.yml", SHA256: digest}) },
		"sixteen files":  func() error { return render("/etc/x", sixteenFiles(digest)...) },
		"a path with a dot": func() error {
			return render("", ComposeFile{Name: "a.conf", Path: "/etc/a.d/a.conf", SHA256: digest})
		},
	}
	for name, try := range accepted {
		if err := try(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	refused := map[string]func() error{
		"a folder without conf_dir": func() error {
			return render("", ComposeFile{Name: "routes/a.yml", Path: "/etc/a.yml", SHA256: digest})
		},
		"no path without conf_dir": func() error { return render("", ComposeFile{Name: "a.conf", SHA256: digest}) },
		"a path with conf_dir": func() error {
			return render("/etc/x", ComposeFile{Name: "a.conf", Path: "/etc/x/a.conf", SHA256: digest})
		},
		"a relative path": func() error { return render("", ComposeFile{Name: "a.conf", Path: "etc/a.conf", SHA256: digest}) },
		"the root":        func() error { return render("", ComposeFile{Name: "a.conf", Path: "/", SHA256: digest}) },
		"a path with a colon": func() error {
			return render("", ComposeFile{Name: "a.conf", Path: "/etc/a.conf:rw", SHA256: digest})
		},
		"a path that climbs": func() error {
			return render("", ComposeFile{Name: "a.conf", Path: "/etc/../a.conf", SHA256: digest})
		},
		"a path with a dollar":  func() error { return render("", ComposeFile{Name: "a.conf", Path: "/etc/$HOME", SHA256: digest}) },
		"conf_dir on the root":  func() error { return render("/", ComposeFile{Name: "a.conf", SHA256: digest}) },
		"conf_dir relative":     func() error { return render("etc/x", ComposeFile{Name: "a.conf", SHA256: digest}) },
		"conf_dir with a colon": func() error { return render("/etc/x:rw", ComposeFile{Name: "a.conf", SHA256: digest}) },
		"conf_dir without file": func() error { return render("/etc/x") },
		"two files on one path": func() error {
			return render("", ComposeFile{Name: "a.conf", Path: "/etc/a", SHA256: digest}, ComposeFile{Name: "b.conf", Path: "/etc/a", SHA256: digest})
		},
		"the same name twice": func() error {
			return render("/etc/x", ComposeFile{Name: "a.conf", SHA256: digest}, ComposeFile{Name: "a.conf", SHA256: digest})
		},
		"a file and a folder of it": func() error {
			return render("/etc/x", ComposeFile{Name: "routes", SHA256: digest}, ComposeFile{Name: "routes/a.yml", SHA256: digest})
		},
		"a digest that is no digest": func() error { return render("", ComposeFile{Name: "a.conf", Path: "/etc/a", SHA256: "abc"}) },
		"seventeen files": func() error {
			return render("/etc/x", append(sixteenFiles(digest), ComposeFile{Name: "z.conf", SHA256: digest})...)
		},
		"a name that climbs":   func() error { return render("/etc/x", ComposeFile{Name: "../a.conf", SHA256: digest}) },
		"a name with a dollar": func() error { return render("", ComposeFile{Name: "$a.conf", Path: "/etc/a", SHA256: digest}) },
		"the agent's list in conf/": func() error {
			return render("/etc/x", ComposeFile{Name: "." + brand.ID + "-files", SHA256: digest})
		},
		"a file on the data mount": func() error { return renderOnData(unit, digest) },
	}
	for name, try := range refused {
		if err := try(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func sixteenFiles(digest string) []ComposeFile {
	files := make([]ComposeFile, 0, 16)
	for index := range 16 {
		files = append(files, ComposeFile{Name: "f" + strings.Repeat("x", index) + ".conf", SHA256: digest})
	}
	return files
}

// renderOnData : un fichier monté sur le chemin même du dossier de données ;
// Compose le refuserait au up, après l'écriture (P7).
func renderOnData(unit ComposeUnit, digest string) error {
	withData := withConfFiles(unitWithDataPath(unit, "/etc/nginx"), "", ComposeFile{Name: "a.conf", Path: "/etc/nginx", SHA256: digest})
	_, _, err := RenderCompose("site", "svc_1", []ComposeUnit{withData})
	return err
}

// withConfFiles pose les fichiers d'une unité et, facultatif, le dossier où
// monter conf/<unité> entier.
func withConfFiles(unit ComposeUnit, confDir string, files ...ComposeFile) ComposeUnit {
	unit.Files, unit.ConfDir = files, confDir
	return unit
}

// unitWithDataPath pose le premier dossier de données de l'unité, à son nom.
func unitWithDataPath(unit ComposeUnit, path string) ComposeUnit {
	unit.DataMounts = append(unit.DataMounts, ComposeMount{Dir: unit.Name, Path: path})
	return unit
}

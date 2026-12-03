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

	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
)

// Les dorés des dossiers de données (R-VIE-7, R-D1-4) :
// testdata/compose/mounts/<cas>.json dit les valeurs, <cas>.yml les octets
// que RenderCompose en écrit. today-one.yml est le rendu de one.json par le
// code d'avant T06-10 (03c89a32, un DataPath par unité) : il ne se réécrit
// jamais. Le test de
// l'agent (internal/edge/agent) lit les mêmes fichiers.
const mountsGoldenDir = "testdata/compose/mounts"

type mountsCase struct {
	Project   string       `json:"project"`
	ServiceID string       `json:"service_id"`
	Units     []mountsUnit `json:"units"`
	DataDirs  []string     `json:"data_dirs"`
}

type mountsUnit struct {
	Name       string         `json:"name"`
	Image      string         `json:"image"`
	Ports      []string       `json:"ports"`
	DataMounts []ComposeMount `json:"data_mounts"`
}

func (c mountsCase) composeUnits(t *testing.T) []ComposeUnit {
	t.Helper()
	units := make([]ComposeUnit, 0, len(c.Units))
	for _, unit := range c.Units {
		units = append(units, ComposeUnit{Name: unit.Name, Image: unit.Image, Ports: unit.Ports, DataMounts: unit.DataMounts})
	}
	return units
}

func readMountsCase(t *testing.T, name string) mountsCase {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(mountsGoldenDir, name+".json")) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	var read mountsCase
	if err := decoder.Decode(&read); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return read
}

// volumesOf relit les montages de chaque unité d'un fichier rendu.
func volumesOf(t *testing.T, compose []byte) map[string][]string {
	t.Helper()
	var read struct {
		Services map[string]struct {
			Volumes []string `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(compose, &read); err != nil {
		t.Fatal(err)
	}
	volumes := map[string][]string{}
	for name, service := range read.Services {
		volumes[name] = service.Volumes
	}
	return volumes
}

// wantVolumes : chaque montage d'un cas, ./data/<dir>:<chemin>, dans l'ordre
// déclaré. Le dir est celui du .json, jamais recalculé.
func (c mountsCase) wantVolumes() map[string][]string {
	volumes := map[string][]string{}
	for _, unit := range c.Units {
		for _, mount := range unit.DataMounts {
			volumes[unit.Name] = append(volumes[unit.Name], "./data/"+mount.Dir+":"+mount.Path)
		}
	}
	return volumes
}

// renderMountsCase rend un cas, le compare à son doré et vérifie que l'agent
// relit le fichier tel quel.
func renderMountsCase(t *testing.T, name string) (mountsCase, []byte) {
	t.Helper()
	c := readMountsCase(t, name)
	compose, dataDirs, err := RenderCompose(c.Project, c.ServiceID, c.composeUnits(t))
	if err != nil {
		t.Fatal(err)
	}
	goldentest.Compare(t, filepath.Join(mountsGoldenDir, name+".yml"), string(compose))
	if !slices.Equal(dataDirs, c.DataDirs) {
		t.Fatalf("data dirs %v, want %v", dataDirs, c.DataDirs)
	}
	if got, want := volumesOf(t, compose), c.wantVolumes(); !mapsOfListsEqual(got, want) {
		t.Fatalf("volumes %v, want %v", got, want)
	}
	if err := CheckCompose(string(compose), c.Project, c.ServiceID, c.DataDirs, nil); err != nil {
		t.Fatalf("the agent refuses the rendered file: %v", err)
	}
	return c, compose
}

func mapsOfListsEqual(a, b map[string][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, values := range a {
		if !slices.Equal(values, b[key]) {
			return false
		}
	}
	return true
}

// Le doré d'aujourd'hui porte ce que one.json décrit : il est la mesure
// de R-VIE-7, il doit donc être juste. Vert avant le code.
func TestR_VIE_7_TodaysGoldenIsOneMountPerUnit(t *testing.T) {
	today, err := os.ReadFile(filepath.Join(mountsGoldenDir, "today-one.yml"))
	if err != nil {
		t.Fatal(err)
	}
	want := readMountsCase(t, "one").wantVolumes()
	if got := volumesOf(t, today); !mapsOfListsEqual(got, want) {
		t.Fatalf("today's volumes %v, want %v", got, want)
	}
	if err := CheckCompose(string(today), "wiki", "svc_1", []string{"app", "db"}, nil); err != nil {
		t.Fatalf("today's golden is not what dev renders: %v", err)
	}
}

// R-VIE-7 : le premier dossier d'une unité est ./data/<unité>, la forme
// rendue aujourd'hui, pour toujours. Un second se pose à côté, en
// ./data/<unité>.<nom> ; le premier ne bouge pas, ni celui des autres
// unités. Repris de poc/go/compose_unit_test.go:122, en doré.
func TestR_VIE_7_FirstDataFolderNeverMoves(t *testing.T) {
	today, err := os.ReadFile(filepath.Join(mountsGoldenDir, "today-one.yml"))
	if err != nil {
		t.Fatal(err)
	}
	todayVolumes := volumesOf(t, today)

	_, one := renderMountsCase(t, "one")
	if got := volumesOf(t, one); !mapsOfListsEqual(got, todayVolumes) {
		t.Fatalf("one mount per unit moved a folder:\n%v\ntoday:\n%v", got, todayVolumes)
	}

	_, two := renderMountsCase(t, "two")
	got := volumesOf(t, two)
	if got["app"][0] != todayVolumes["app"][0] || !slices.Equal(got["db"], todayVolumes["db"]) {
		t.Fatalf("adding a folder moved one:\n%v\ntoday:\n%v", got, todayVolumes)
	}
	if got["app"][1] != "./data/app.cache:/cache" {
		t.Fatalf("the second folder is not beside the first: %v", got["app"])
	}
}

// R-VIE-7, R-D1-4 : retirer un dossier ne déplace pas les autres. Le dir
// est lu tel quel : après le retrait du premier, ./data/app.cache reste
// ./data/app.cache, il ne devient pas ./data/app.
func TestR_VIE_7_ARemovedFolderMovesNoOther(t *testing.T) {
	for _, name := range []string{"middle-removed", "first-removed"} {
		t.Run(name, func(t *testing.T) {
			renderMountsCase(t, name)
		})
	}
}

// R-D1-4 : un dossier de plus est un dossier de data/, à côté des autres,
// jamais dedans ni ailleurs. Deux montages qui tomberaient sur le même
// dossier (le second d'app et l'unité « app.cache » d'un service d'avant)
// sont refusés au rendu, avant l'agent.
func TestR_D1_4_ASecondFolderSitsBesideNeverInside(t *testing.T) {
	app := ComposeUnit{Name: "app", Image: "ghcr.io/example/wiki:2.4.1"}
	for _, dir := range []string{
		"app/cache", "../app", "..", ".", "", "/srv", "app cache", "app:ro", "app\nprivileged: true",
		"app${X}", ".app", "-app", strings.Repeat("a", 64),
	} {
		units := []ComposeUnit{withDataMounts(t, app, ComposeMount{Dir: "app", Path: "/data"}, ComposeMount{Dir: dir, Path: "/cache"})}
		if compose, _, err := RenderCompose("wiki", "svc_1", units); !errors.Is(err, ErrComposeDataDir) {
			t.Errorf("dir %q: %v\n%s", dir, err, compose)
		}
	}
	clashes := map[string][]ComposeUnit{
		"deux fois le même dossier dans une unité": {
			withDataMounts(t, app, ComposeMount{Dir: "app", Path: "/data"}, ComposeMount{Dir: "app", Path: "/cache"}),
		},
		"le second d'app sur l'unité app.cache": {
			withDataMounts(t, app, ComposeMount{Dir: "app", Path: "/data"}, ComposeMount{Dir: "app.cache", Path: "/cache"}),
			withDataMounts(t, ComposeUnit{Name: "app.cache", Image: "redis:7.4"}, ComposeMount{Dir: "app.cache", Path: "/data"}),
		},
		"le dossier du nom d'une autre unité sans dossier": {
			withDataMounts(t, app, ComposeMount{Dir: "app", Path: "/data"}, ComposeMount{Dir: "db", Path: "/cache"}),
			{Name: "db", Image: "postgres:16.4"},
		},
		"le dossier d'une autre unité": {
			withDataMounts(t, app, ComposeMount{Dir: "app", Path: "/data"}, ComposeMount{Dir: "db", Path: "/cache"}),
			withDataMounts(t, ComposeUnit{Name: "db", Image: "postgres:16.4"}, ComposeMount{Dir: "db", Path: "/var/lib/postgresql/data"}),
		},
	}
	for name, units := range clashes {
		if compose, _, err := RenderCompose("wiki", "svc_1", units); !errors.Is(err, ErrComposeDataDir) {
			t.Errorf("%s: %v\n%s", name, err, compose)
		}
	}
	// Deux dossiers sur le même chemin du conteneur : Compose refuserait au
	// up, après l'écriture (PREP-T06-10.md, P4).
	same := withDataMounts(t, app, ComposeMount{Dir: "app", Path: "/data"}, ComposeMount{Dir: "app.cache", Path: "/data"})
	if _, _, err := RenderCompose("wiki", "svc_1", []ComposeUnit{same}); !errors.Is(err, ErrComposeDataPath) {
		t.Errorf("two folders on one path: %v", err)
	}
}

// Huit dossiers par unité (D1 §5) ; chaque chemin garde ses bornes
// d'aujourd'hui.
func TestRenderCompose_DataMountsHoldTheirBounds(t *testing.T) {
	app := ComposeUnit{Name: "app", Image: "ghcr.io/example/wiki:2.4.1"}
	mounts := []ComposeMount{{Dir: "app", Path: "/m0"}}
	for index := 1; index < 9; index++ {
		mounts = append(mounts, ComposeMount{Dir: "app.m" + string(rune('0'+index)), Path: "/m" + string(rune('0'+index))})
	}
	if _, _, err := RenderCompose("wiki", "svc_1", []ComposeUnit{withDataMounts(t, app, mounts[:8]...)}); err != nil {
		t.Errorf("eight folders: %v", err)
	}
	if _, _, err := RenderCompose("wiki", "svc_1", []ComposeUnit{withDataMounts(t, app, mounts...)}); !errors.Is(err, ErrComposeDataDir) {
		t.Errorf("nine folders: %v", err)
	}
	for _, target := range []string{"/", "/..", "/var/../etc", "/var/", "var", "/a:ro", "/data\nprivileged: true", "/data${X}", ""} {
		units := []ComposeUnit{withDataMounts(t, app, ComposeMount{Dir: "app", Path: "/data"}, ComposeMount{Dir: "app.cache", Path: target})}
		if _, _, err := RenderCompose("wiki", "svc_1", units); !errors.Is(err, ErrComposeDataPath) {
			t.Errorf("path %q: %v", target, err)
		}
	}
}

// L'agent relit chaque dossier dans le fichier : un montage déplacé dans un
// autre, hors de data/, en option, ou que l'ordre n'annonce pas, et le
// fichier n'est plus celui que le serveur rend.
func TestCheckCompose_RefusesAForgedSecondFolder(t *testing.T) {
	c, rendered := renderMountsCase(t, "two")
	compose := string(rendered)
	variants := map[string]string{
		"dedans":            strings.Replace(compose, "./data/app.cache:/cache", "./data/app/cache:/cache", 1),
		"remontant":         strings.Replace(compose, "./data/app.cache:/cache", "./data/../app.cache:/cache", 1),
		"hors de data":      strings.Replace(compose, "./data/app.cache:/cache", "./app.cache:/cache", 1),
		"en option":         strings.Replace(compose, "./data/app.cache:/cache", "./data/app.cache:/cache:rw", 1),
		"sur une autre":     strings.Replace(compose, "./data/app.cache:/cache", "./data/db:/cache", 1),
		"troisième montage": strings.Replace(compose, "      - ./data/app.cache:/cache\n", "      - ./data/app.cache:/cache\n      - /etc:/etc\n", 1),
		"socket docker":     strings.Replace(compose, "./data/app.cache:/cache", "/var/run/docker.sock:/cache", 1),
	}
	for name, variant := range variants {
		if variant == compose {
			t.Fatalf("%s: the variant changes nothing", name)
		}
		if err := CheckCompose(variant, c.Project, c.ServiceID, c.DataDirs, nil); !errors.Is(err, ErrComposeNotOurs) {
			t.Errorf("%s: accepted (%v)\n%s", name, err, variant)
		}
	}
	// Les dossiers que l'ordre annonce sont ceux du fichier, dans l'ordre.
	for _, dirs := range [][]string{{"app", "db"}, {"app", "app/cache", "db"}, {"app.cache", "app", "db"}, {"app", "app.cache", "db", "app.logs"}} {
		if err := CheckCompose(compose, c.Project, c.ServiceID, dirs, nil); err == nil {
			t.Errorf("data dirs %v accepted", dirs)
		}
	}
}

// command et entrypoint s'écrivent en liste, chaque argument du texte :
// « 8080 », « true » ou « 1:30 » restent des chaînes à la relecture.
func TestRenderCompose_CommandAndEntrypointAreLists(t *testing.T) {
	command := []string{"node", "server.js", "--port", "8080", "true", "1:30", "--name=x y"}
	entrypoint := []string{"/sbin/tini", "--"}
	unit := withCommandLine(t, ComposeUnit{Name: "app", Image: "ghcr.io/example/wiki:2.4.1"}, command, entrypoint)
	compose, _, err := RenderCompose("wiki", "svc_1", []ComposeUnit{unit})
	if err != nil {
		t.Fatal(err)
	}
	var read struct {
		Services map[string]struct {
			Command    []any `yaml:"command"`
			Entrypoint []any `yaml:"entrypoint"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(compose, &read); err != nil {
		t.Fatal(err)
	}
	for name, pair := range map[string][2][]any{
		"command":    {read.Services["app"].Command, anyList(command)},
		"entrypoint": {read.Services["app"].Entrypoint, anyList(entrypoint)},
	} {
		if !slices.Equal(pair[0], pair[1]) {
			t.Errorf("%s reread as %#v, want %#v", name, pair[0], pair[1])
		}
	}
	if err := CheckCompose(string(compose), "wiki", "svc_1", nil, nil); err != nil {
		t.Fatalf("the agent refuses the rendered file: %v", err)
	}
	// Une unité sans commande n'écrit aucune des deux clés.
	plain, _, err := RenderCompose("wiki", "svc_1", []ComposeUnit{{Name: "app", Image: "ghcr.io/example/wiki:2.4.1"}})
	if err != nil || bytes.Contains(plain, []byte("command:")) || bytes.Contains(plain, []byte("entrypoint:")) {
		t.Fatalf("a unit without command: %v\n%s", err, plain)
	}
}

func anyList(values []string) []any {
	list := make([]any, 0, len(values))
	for _, value := range values {
		list = append(list, value)
	}
	return list
}

// 16 arguments de 256 octets au plus, sans retour à la ligne (D1 §5) ; ni
// vide, ni octet nul, ni « $ » que Compose interpolerait. entrypoint suit
// command.
func TestRenderCompose_CommandAndEntrypointHoldTheirBounds(t *testing.T) {
	many := func(count int) []string {
		return slices.Repeat([]string{"a"}, count)
	}
	cases := []struct {
		name      string
		arguments []string
		ok        bool
	}{
		{"16 arguments", many(16), true},
		{"17 arguments", many(17), false},
		{"256 octets", []string{strings.Repeat("a", 256)}, true},
		{"257 octets", []string{strings.Repeat("a", 257)}, false},
		{"retour à la ligne", []string{"a\nb"}, false},
		{"retour chariot", []string{"a\rb"}, false},
		{"octet nul", []string{"a\x00b"}, false},
		{"vide", []string{""}, false},
		{"interpolation", []string{"echo", "$HOME"}, false},
		{"interpolation entre accolades", []string{"${DB_PASSWORD}"}, false},
	}
	for _, c := range cases {
		for _, field := range []string{"command", "entrypoint"} {
			unit := ComposeUnit{Name: "app", Image: "ghcr.io/example/wiki:2.4.1"}
			if field == "command" {
				unit = withCommandLine(t, unit, c.arguments, nil)
			} else {
				unit = withCommandLine(t, unit, nil, c.arguments)
			}
			compose, _, err := RenderCompose("wiki", "svc_1", []ComposeUnit{unit})
			if c.ok && err != nil {
				t.Errorf("%s %s: %v", field, c.name, err)
			}
			if !c.ok && !errors.Is(err, ErrComposeCommand) {
				t.Errorf("%s %s: got %v\n%s", field, c.name, err, compose)
			}
		}
	}
	// Les valeurs hostiles d'aujourd'hui restent du texte dans une liste :
	// celles qui n'ont ni retour ni « $ » passent, sans ajouter de clé.
	for _, value := range hostileValues {
		unit := withCommandLine(t, ComposeUnit{Name: "app", Image: "ghcr.io/example/wiki:2.4.1"}, []string{value}, nil)
		compose, _, err := RenderCompose("wiki", "svc_1", []ComposeUnit{unit})
		if err != nil {
			if !errors.Is(err, ErrComposeCommand) {
				t.Errorf("%q: %v", value, err)
			}
			continue
		}
		if err := CheckCompose(string(compose), "wiki", "svc_1", nil, nil); err != nil {
			t.Errorf("%q: the agent refuses what the server renders: %v", value, err)
		}
		for _, key := range []string{"privileged", "network_mode", "pid"} {
			if strings.Contains(string(compose), "\n    "+key+":") {
				t.Errorf("%q added the key %s:\n%s", value, key, compose)
			}
		}
	}
}

// mem_limit : 16 Mio à 1 Tio (1 048 576 Mio), jugé ici, des deux côtés ; la
// borne de la machine se juge au serveur. 0 : aucune ligne.
func TestRenderCompose_MemoryLimitHoldsItsBounds(t *testing.T) {
	cases := []struct {
		megabytes int
		want      any
		ok        bool
	}{
		{0, nil, true},
		{16, "16m", true},
		{512, "512m", true},
		{1 << 20, "1048576m", true},
		{15, nil, false},
		{-1, nil, false},
		{1<<20 + 1, nil, false},
	}
	for _, c := range cases {
		unit := withMemoryLimit(t, ComposeUnit{Name: "app", Image: "ghcr.io/example/wiki:2.4.1"}, c.megabytes)
		compose, _, err := RenderCompose("wiki", "svc_1", []ComposeUnit{unit})
		if !c.ok {
			if !errors.Is(err, ErrComposeMemoryLimit) {
				t.Errorf("%d MiB: got %v\n%s", c.megabytes, err, compose)
			}
			continue
		}
		if err != nil {
			t.Errorf("%d MiB: %v", c.megabytes, err)
			continue
		}
		var read struct {
			Services map[string]map[string]any `yaml:"services"`
		}
		if err := yaml.Unmarshal(compose, &read); err != nil {
			t.Fatal(err)
		}
		if got := read.Services["app"]["mem_limit"]; got != c.want {
			t.Errorf("%d MiB: mem_limit %#v, want %#v", c.megabytes, got, c.want)
		}
		if err := CheckCompose(string(compose), "wiki", "svc_1", nil, nil); err != nil {
			t.Errorf("%d MiB: the agent refuses the rendered file: %v", c.megabytes, err)
		}
	}
	// Une limite écrite à la main dans le fichier signé ne passe pas.
	unit := withMemoryLimit(t, ComposeUnit{Name: "app", Image: "ghcr.io/example/wiki:2.4.1"}, 512)
	rendered, _, err := RenderCompose("wiki", "svc_1", []ComposeUnit{unit})
	if err != nil {
		t.Fatal(err)
	}
	for _, forged := range []string{"2g", "0", "8m", "2000000m", "-1"} {
		variant := strings.Replace(string(rendered), "512m", forged, 1)
		if err := CheckCompose(variant, "wiki", "svc_1", nil, nil); err == nil {
			t.Errorf("mem_limit %s accepted", forged)
		}
	}
}

// Un port publié sur la boucle locale : 127.0.0.1:hôte:port, rendu et relu.
// La forme vit dans shape (TestPort_LoopbackBinding) ; ici, le passage par
// le fichier.
func TestRenderCompose_ALoopbackPortIsRenderedAndReread(t *testing.T) {
	unit := ComposeUnit{Name: "db", Image: "postgres:16.4", Ports: []string{"127.0.0.1:5432:5432", "127.0.0.1:5353:53/udp"}}
	compose, _, err := RenderCompose("wiki", "svc_1", []ComposeUnit{unit})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), `- "127.0.0.1:5432:5432"`) {
		t.Fatalf("the loopback port is not quoted text:\n%s", compose)
	}
	if err := CheckCompose(string(compose), "wiki", "svc_1", nil, nil); err != nil {
		t.Fatalf("the agent refuses the rendered file: %v", err)
	}
	for _, forged := range []string{"0.0.0.0:5432:5432", "198.51.100.4:5432:5432", "127.0.0.2:5432:5432"} {
		variant := strings.Replace(string(compose), "127.0.0.1:5432:5432", forged, 1)
		if err := CheckCompose(variant, "wiki", "svc_1", nil, nil); err == nil {
			t.Errorf("port %s accepted", forged)
		}
	}
}

func withDataMounts(t *testing.T, unit ComposeUnit, mounts ...ComposeMount) ComposeUnit {
	t.Helper()
	unit.DataMounts = mounts
	return unit
}

func withCommandLine(t *testing.T, unit ComposeUnit, command, entrypoint []string) ComposeUnit {
	t.Helper()
	unit.Command, unit.Entrypoint = command, entrypoint
	return unit
}

func withMemoryLimit(t *testing.T, unit ComposeUnit, megabytes int) ComposeUnit {
	t.Helper()
	unit.MemoryLimitMB = megabytes
	return unit
}

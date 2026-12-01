package agentwire

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// PREP T06-09 : les tests de R-D1-13 sont écrits avant le code. Tant que
// composeService n'a pas ses quatre champs fixes, ils sont rouges, et aucun
// ne saute : le banc de preuve est testdata/compose/hardening/.
//
//   - block.yml : les dix lignes que le rendu ajoute à chaque unité, juste
//     après « restart: » (position proposée, voir PREP-T06-09.md P1) ;
//   - variants.json : des remplacements appliqués au doré nextcloud.yml, lus
//     aussi par le test de l'agent (internal/edge/agent).
const hardeningDir = "testdata/compose/hardening"

const afterRestart = "    restart: unless-stopped\n"

func readHardeningBlock(t *testing.T) string {
	t.Helper()
	block, err := os.ReadFile(filepath.Join(hardeningDir, "block.yml")) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	return string(block)
}

func readHardeningVariants(t *testing.T) []forbiddenVariant {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(hardeningDir, "variants.json")) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	var variants []forbiddenVariant
	if err := json.Unmarshal(content, &variants); err != nil || len(variants) == 0 {
		t.Fatalf("variants %d: %v", len(variants), err)
	}
	return variants
}

// fixedSettings : ce que Compose lit des quatre lignes, hors du texte.
type fixedSettings struct {
	CapDrop     []string `yaml:"cap_drop"`
	SecurityOpt []string `yaml:"security_opt"`
	PidsLimit   *int     `yaml:"pids_limit"`
	Logging     *struct {
		Driver  string            `yaml:"driver"`
		Options map[string]string `yaml:"options"`
	} `yaml:"logging"`
}

func assertFixedSettings(t *testing.T, label string, service fixedSettings) {
	t.Helper()
	if len(service.CapDrop) != 1 || service.CapDrop[0] != "NET_RAW" {
		t.Errorf("%s: cap_drop %v, want [NET_RAW] (jamais ALL)", label, service.CapDrop)
	}
	if len(service.SecurityOpt) != 1 || service.SecurityOpt[0] != "no-new-privileges:true" {
		t.Errorf("%s: security_opt %v", label, service.SecurityOpt)
	}
	if service.PidsLimit == nil || *service.PidsLimit != 1024 {
		t.Errorf("%s: pids_limit %v", label, service.PidsLimit)
	}
	logging := service.Logging
	if logging == nil || logging.Driver != "local" || len(logging.Options) != 2 ||
		logging.Options["max-size"] != "10m" || logging.Options["max-file"] != "3" {
		t.Errorf("%s: logging %+v", label, logging)
	}
}

// R-D1-13 : toute unité est rendue avec les quatre réglages, qu'elle déclare
// ou non quelque chose d'autre (ports, dossier, variables, santé, attente).
func TestR_D1_13_EveryUnitCarriesTheFourFixedSettings(t *testing.T) {
	block := readHardeningBlock(t)
	renders := map[string][]ComposeUnit{"app-db": appWithDatabase(t)}
	for name, c := range readGoldenCases(t) {
		renders[name] = c.composeUnits()
	}
	for name, units := range renders {
		t.Run(name, func(t *testing.T) {
			compose, _, err := RenderCompose("blog", "svc_1", units)
			if err != nil {
				t.Fatal(err)
			}
			var read struct {
				Services map[string]fixedSettings `yaml:"services"`
			}
			if err := yaml.Unmarshal(compose, &read); err != nil {
				t.Fatal(err)
			}
			if len(read.Services) != len(units) {
				t.Fatalf("services %d, units %d", len(read.Services), len(units))
			}
			for unit, settings := range read.Services {
				assertFixedSettings(t, unit, settings)
			}
			// Le texte : le bloc, une fois par unité, à sa place.
			if got := strings.Count(string(compose), afterRestart+block); got != len(units) {
				t.Errorf("the fixed block follows restart %d times, want %d:\n%s", got, len(units), compose)
			}
			if err := CheckCompose(string(compose), "blog", "svc_1", dataDirsOf(units)); err != nil {
				t.Errorf("the agent refuses the file it renders itself: %v", err)
			}
		})
	}
}

func dataDirsOf(units []ComposeUnit) []string {
	var dirs []string
	for _, unit := range units {
		if unit.DataPath != "" {
			dirs = append(dirs, unit.Name)
		}
	}
	return dirs
}

// today : le sha256 de chaque doré tel qu'il était avant T06-09 (dev, après
// T06-08 pour fields/app-db.yml). Un doré réécrit par -update, moins les
// dix lignes de chaque unité, doit retomber exactement dessus : les dorés
// gagnent ces lignes, et rien d'autre.
var goldensBeforeT0609 = map[string]string{
	"nextcloud.yml":     "8a0c48fae7afe69c025af468858e878392dd5a7b9281d4de85d321a4af7880c4",
	"registry-port.yml": "2aba8a4d3454666436d94bfab401f12c69234898a9e477637917998f5b81f6e3",
	"single.yml":        "3f25b50eef8ae194cdefbf156a4704c2f0abb5d9ccd425d8837f46544b401d1c",
	"fields/app-db.yml": "37a91bb0ebc0c9913419513fd252094ce190dd4c42182a1fb4c9cc5afa42d968",
}

func TestR_D1_13_TheGoldensGainTheFourLinesAndNothingElse(t *testing.T) {
	block := readHardeningBlock(t)
	for name, before := range goldensBeforeT0609 {
		t.Run(name, func(t *testing.T) {
			golden, err := os.ReadFile(filepath.Join(composeGoldenDir, name)) // #nosec G304 -- un fichier de testdata.
			if err != nil {
				t.Fatal(err)
			}
			units := strings.Count(string(golden), "\n    image: ")
			if got := strings.Count(string(golden), afterRestart+block); got != units || units == 0 {
				t.Fatalf("%s carries the fixed block %d times for %d units (relancer -update, différence relue)", name, got, units)
			}
			stripped := strings.ReplaceAll(string(golden), block, "")
			sum := sha256.Sum256([]byte(stripped))
			if got := hex.EncodeToString(sum[:]); got != before {
				t.Fatalf("%s without its fixed lines is not what it was (sha256 %s): -update a changé autre chose", name, got)
			}
		})
	}
}

// R-D1-13, côté agent d'agentwire : un fichier qui n'a pas l'une des lignes,
// ou une autre valeur, n'est pas celui que RenderCompose écrirait.
func TestR_D1_13_AFileWithoutOrWithOtherSettingsIsRefused(t *testing.T) {
	cases := readGoldenCases(t)
	nextcloud := cases["nextcloud"]
	golden, err := os.ReadFile(filepath.Join(composeGoldenDir, "nextcloud.yml"))
	if err != nil {
		t.Fatal(err)
	}
	block := readHardeningBlock(t)
	if !strings.Contains(string(golden), block) {
		t.Fatal("the golden file has no fixed block yet: the refusals below would prove nothing")
	}
	if err := CheckCompose(string(golden), nextcloud.Project, nextcloud.ServiceID, nextcloud.DataDirs); err != nil {
		t.Fatalf("the control, the golden file itself, is refused: %v", err)
	}
	for _, variant := range readHardeningVariants(t) {
		t.Run(variant.Name, func(t *testing.T) {
			compose := variant.apply(t, string(golden))
			if err := CheckCompose(compose, nextcloud.Project, nextcloud.ServiceID, nextcloud.DataDirs); !errors.Is(err, ErrComposeNotOurs) {
				t.Fatalf("accepted (%v):\n%s", err, compose)
			}
		})
	}
	t.Run("a file written before T06-09", func(t *testing.T) {
		old := strings.ReplaceAll(string(golden), block, "")
		if err := CheckCompose(old, nextcloud.Project, nextcloud.ServiceID, nextcloud.DataDirs); !errors.Is(err, ErrComposeNotOurs) {
			t.Fatalf("accepted (%v)", err)
		}
	})
}

// Chaque réglage a au moins une variante « manque » et une « autre valeur » :
// la liste ne rétrécit pas en silence.
func TestR_D1_13_EachFixedSettingHasItsVariants(t *testing.T) {
	names := map[string]bool{}
	for _, variant := range readHardeningVariants(t) {
		names[variant.Name] = true
	}
	for _, setting := range []string{"cap_drop", "security_opt", "pids_limit", "logging"} {
		for _, kind := range []string{"-missing", "-another"} {
			found := false
			for name := range names {
				found = found || strings.HasPrefix(name, setting+kind)
			}
			if !found {
				t.Errorf("no variant %s%s*", setting, kind)
			}
		}
	}
	if !names["cap_drop-all"] {
		t.Error("cap_drop: [ALL] must stay refused: the images that change user would not start")
	}
}

package agentwire

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
)

// Les fichiers dorés du rendu d'aujourd'hui (R-D1-5) : testdata/compose/<cas>.json
// dit les valeurs, <cas>.yml les octets que RenderCompose en écrit. Ils sont
// lus aussi par le test de l'agent (internal/edge/agent) et par celui du
// serveur (internal/domain/deploy) : un seul fichier attendu, trois lecteurs.
const composeGoldenDir = "testdata/compose"

// goldenCase est la forme d'un <cas>.json. todayUnit ne connaît que les
// champs d'avant T06-08 : un cas qui en porterait un nouveau ne se lit pas,
// et ne peut donc pas devenir un « octet d'aujourd'hui ».
type goldenCase struct {
	Project   string      `json:"project"`
	ServiceID string      `json:"service_id"`
	Units     []todayUnit `json:"units"`
	DataDirs  []string    `json:"data_dirs"`
}

type todayUnit struct {
	Name     string   `json:"name"`
	Image    string   `json:"image"`
	Ports    []string `json:"ports"`
	DataPath string   `json:"data_path"`
}

func (c goldenCase) composeUnits() []ComposeUnit {
	units := make([]ComposeUnit, 0, len(c.Units))
	for _, unit := range c.Units {
		units = append(units, ComposeUnit{Name: unit.Name, Image: unit.Image, Ports: unit.Ports, DataMounts: todayMount(unit.Name, unit.DataPath)})
	}
	return units
}

// todayMount : le dossier d'une unité d'avant T06-10, ./data/<unité> ;
// aucun pour un chemin vide.
func todayMount(unit, target string) []ComposeMount {
	if target == "" {
		return nil
	}
	return []ComposeMount{{Dir: unit, Path: target}}
}

// readStrictJSON lit un fichier de testdata dans le type voulu ; un champ
// inconnu est une faute, pour qu'un cas ne porte jamais un champ muet.
func readStrictJSON[T any](t *testing.T, path string) T {
	t.Helper()
	content, err := os.ReadFile(path) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	var read T
	if err := decoder.Decode(&read); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return read
}

// readGoldenCases lit chaque <cas>.json du dossier, par nom.
func readGoldenCases(t *testing.T) map[string]goldenCase {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(composeGoldenDir, "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no golden case in %s: %v", composeGoldenDir, err)
	}
	cases := make(map[string]goldenCase, len(paths))
	for _, path := range paths {
		read := readStrictJSON[goldenCase](t, path)
		cases[strings.TrimSuffix(filepath.Base(path), ".json")] = read
	}
	return cases
}

// R-D1-5 : une unité sans champ nouveau rend les octets d'aujourd'hui. Les
// dorés ont été écrits par ce test sur dev (8a5a9dca), avant tout champ
// nouveau ; -update ne se relance que pour T06-09 (les quatre lignes fixes
// de R-D1-13), jamais pour faire passer un champ de T06-08.
func TestR_D1_5_AUnitWithoutNewFieldRendersTodaysBytes(t *testing.T) {
	for name, c := range readGoldenCases(t) {
		t.Run(name, func(t *testing.T) {
			compose, dataDirs, err := RenderCompose(c.Project, c.ServiceID, c.composeUnits())
			if err != nil {
				t.Fatal(err)
			}
			goldentest.Compare(t, filepath.Join(composeGoldenDir, name+".yml"), string(compose))
			if !slices.Equal(dataDirs, c.DataDirs) {
				t.Fatalf("data dirs %v, want %v", dataDirs, c.DataDirs)
			}
			// L'agent relit le doré et le rend à nouveau : il l'accepte tel quel.
			if err := CheckCompose(string(compose), c.Project, c.ServiceID, c.DataDirs, nil); err != nil {
				t.Fatalf("the agent refuses today's file: %v", err)
			}
		})
	}
}

// Les clés que T06-08 ajoute ne paraissent dans aucun doré d'aujourd'hui :
// un doré réécrit après l'ajout d'un champ ne prouverait plus rien.
func TestR_D1_5_TodaysGoldensCarryNoNewKey(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(composeGoldenDir, "*.yml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no golden file in %s: %v", composeGoldenDir, err)
	}
	for _, path := range paths {
		content, err := os.ReadFile(path) // #nosec G304 -- un fichier de testdata.
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"environment:", "expose:", "depends_on:", "healthcheck:", "$"} {
			if strings.Contains(string(content), key) {
				t.Errorf("%s carries %q", path, key)
			}
		}
	}
}

// Chaque doré a ses valeurs, et chaque cas son doré.
func TestR_D1_5_EachGoldenHasItsCase(t *testing.T) {
	cases := readGoldenCases(t)
	paths, _ := filepath.Glob(filepath.Join(composeGoldenDir, "*.yml"))
	for _, path := range paths {
		if _, found := cases[strings.TrimSuffix(filepath.Base(path), ".yml")]; !found {
			t.Errorf("%s has no .json", path)
		}
	}
	for name := range cases {
		if _, err := os.Stat(filepath.Join(composeGoldenDir, name+".yml")); errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s.json has no .yml (relancer avec -update, sur le code d'avant T06-08)", name)
		}
	}
}

// R-D1-2 : l'agent relit les valeurs, rend à nouveau et compare octet pour
// octet. Une espace en fin de ligne, une indentation, une fin de ligne CRLF,
// une marque d'ordre d'octets ou le dernier retour ôté ne changent rien de
// ce que YAML lit, et font pourtant refuser le fichier.
func TestR_D1_2_TheAgentRendersAgainAndComparesByteForByte(t *testing.T) {
	for name, c := range readGoldenCases(t) {
		golden, err := os.ReadFile(filepath.Join(composeGoldenDir, name+".yml"))
		if err != nil {
			t.Fatal(err)
		}
		compose := string(golden)
		variants := map[string]string{
			"CRLF":                strings.ReplaceAll(compose, "\n", "\r\n"),
			"BOM":                 "\ufeff" + compose,
			"sans dernier retour": strings.TrimSuffix(compose, "\n"),
			"retour en plus":      compose + "\n",
			"document ouvert":     "---\n" + compose,
		}
		lines := strings.SplitAfter(strings.TrimSuffix(compose, "\n"), "\n")
		for index := range lines {
			for mutation, change := range map[string]func(string) string{
				"espace finale": func(line string) string { return strings.TrimSuffix(line, "\n") + " \n" },
				"indentation":   func(line string) string { return "  " + line },
				"commentaire":   func(line string) string { return strings.TrimSuffix(line, "\n") + " # x\n" },
			} {
				mutated := slices.Clone(lines)
				mutated[index] = change(mutated[index])
				variants[mutation+" ligne "+strconv.Itoa(index+1)] = strings.Join(mutated, "") + "\n"
			}
		}
		for variantName, variant := range variants {
			if variant == compose {
				continue
			}
			if err := CheckCompose(variant, c.Project, c.ServiceID, c.DataDirs, nil); !errors.Is(err, ErrComposeNotOurs) {
				t.Errorf("%s, %s: accepted (%v)\n%s", name, variantName, err, variant)
			}
		}
	}
}

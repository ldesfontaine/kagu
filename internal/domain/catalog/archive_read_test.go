package catalog

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

// archiveRefusal est un modèle refusé de l'archive : son dossier, la ligne de
// son model.yml que le refus cite, la clé du refus.
type archiveRefusal struct {
	Model string
	Line  int
	Key   string
}

// archiveRead est ce que les tests lisent d'une archive.
type archiveRead struct {
	// Accepted : les noms (dossiers) des modèles lus, dans l'ordre.
	Accepted []string
	// Refused : les modèles refusés, chacun avec sa ligne.
	Refused []archiveRefusal
}

// modelLimit est la borne d'un model.yml, celle de manifest.MaxFileBytes.
const modelLimit = 256 << 10

// stubParse lit juste assez d'un modèle pour ces tests : son nom, et le refus
// d'une version d'image « latest » à sa ligne. La lecture réelle d'un modèle
// est celle de view/manifest (essayée par les tests de serve) ; ce paquet n'en
// dépend pas.
func stubParse(data []byte) (Model, []Refusal) {
	var model Model
	for index, line := range strings.Split(string(data), "\n") {
		if name, found := strings.CutPrefix(line, "name: "); found {
			model.Name = name
		}
		if strings.Contains(line, "version: latest") {
			return Model{}, []Refusal{{Line: index + 1, Key: "manifest.type_invalid"}}
		}
		if version, found := strings.CutPrefix(line, "version: "); found {
			model.Version, _ = strconv.Atoi(version)
		}
	}
	return model, nil
}

// readArchiveOf lit une archive de catalogue ; err est le refus de l'archive entière.
func readArchiveOf(t *testing.T, archive []byte) (read archiveRead, err error) {
	t.Helper()
	result, err := ReadArchive(archive, Rules{Parse: stubParse, MaxModelBytes: modelLimit})
	if err != nil {
		if !errors.Is(err, ErrArchiveRefused) {
			t.Fatalf("a refusal of the whole archive does not say so: %v", err)
		}
		return archiveRead{}, err
	}
	for _, model := range result.Models {
		read.Accepted = append(read.Accepted, model.Name)
	}
	for _, refusal := range result.Refusals {
		read.Refused = append(read.Refused, archiveRefusal{Model: refusal.Model, Line: refusal.Line, Key: refusal.Key})
	}
	return read, nil
}

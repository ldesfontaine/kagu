// Package catalog lit les modèles que l'archive signée d'une version porte
// (catalog.tar.gz) et les range dans le catalogue de serve (R-D6-4).
package catalog

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

const (
	// Les bornes d'une archive : elle est signée, mais le lecteur ne s'y fie
	// ni pour les chemins ni pour les tailles.
	maxEntries      = 2000
	maxExpandedSize = 64 << 20
	// ModelFile est le seul fichier d'un dossier de modèle que l'archive porte.
	ModelFile = "model.yml"
)

// Les clés des refus d'un dossier de l'archive qui ne tiennent pas à une ligne
// du modèle.
const (
	KeyModelMissing      = "catalog.model_missing"
	KeyModelNameDiffers  = "catalog.model_name_differs"
	KeyModelVersionTaken = "catalog.model_version_taken"
)

// ErrArchiveRefused : l'archive est illisible ou hostile ; rien n'en est lu.
var ErrArchiveRefused = errors.New("catalog: archive refused")

// Model est ce que le catalogue garde d'un modèle lu. Digest et Fragment sont
// posés par ReadArchive depuis le fichier tel qu'il est écrit.
type Model struct {
	Name        string
	Version     int
	Title       string
	Summary     string
	Category    string
	Nature      string
	NeedsMemory string
	NeedsDisk   string
	// Source est d'où le modèle vient (SourceRelease, SourceImport) ; seule la
	// lecture du catalogue en base la pose.
	Source string
	// Digest est « sha256: » et l'empreinte de model.yml.
	Digest string
	// Fragment est model.yml tel qu'écrit : la déclaration d'un service en
	// est relue par la lecture de modèle, jamais copiée ici.
	Fragment string
}

// Refusal est un modèle refusé : son dossier, la ligne de model.yml que le
// refus cite (0 si aucune), sa clé. Release est la version qui le portait.
type Refusal struct {
	Release string
	Model   string
	Line    int
	Key     string
}

// Parser lit le texte d'un model.yml ; il rend les refus du modèle, tous,
// et un modèle vide (la lecture de modèle de internal/view/manifest).
type Parser func(data []byte) (Model, []Refusal)

// Rules dit comment lire l'archive : le lecteur d'un modèle et la taille
// qu'un model.yml ne dépasse pas.
type Rules struct {
	Parse         Parser
	MaxModelBytes int64
}

// Archive est ce que l'archive porte : les modèles lus, dans l'ordre de
// l'archive, et ceux qui sont refusés.
type Archive struct {
	Models   []Model
	Refusals []Refusal
}

type modelFolder struct {
	name string
	file []byte
}

// ReadArchive lit catalog.tar.gz en mémoire, sans rien écrire : seuls un
// dossier `<nom>/` et son `model.yml` sont admis. Une entrée qui n'est pas
// cela, un chemin hors forme, un doublon, une taille ou un nombre d'entrées
// hors borne, ou un flux abîmé refusent l'archive entière. Un modèle que la
// lecture refuse n'est refusé que lui : les autres entrent.
func ReadArchive(archive []byte, rules Rules) (Archive, error) {
	folders, err := readFolders(archive, rules.MaxModelBytes)
	if err != nil {
		return Archive{}, fmt.Errorf("%w: %v", ErrArchiveRefused, err)
	}
	var read Archive
	for _, one := range folders {
		model, refusals := readFolder(one, rules)
		read.Refusals = append(read.Refusals, refusals...)
		if len(refusals) == 0 {
			read.Models = append(read.Models, model)
		}
	}
	return read, nil
}

func readFolder(one *modelFolder, rules Rules) (Model, []Refusal) {
	if one.file == nil {
		return Model{}, []Refusal{{Model: one.name, Key: KeyModelMissing}}
	}
	model, refusals := rules.Parse(one.file)
	for index := range refusals {
		refusals[index].Model = one.name
	}
	if len(refusals) > 0 {
		return Model{}, refusals
	}
	if model.Name != one.name {
		return Model{}, []Refusal{{Model: one.name, Key: KeyModelNameDiffers}}
	}
	digest := sha256.Sum256(one.file)
	model.Digest = "sha256:" + hex.EncodeToString(digest[:])
	model.Fragment = string(one.file)
	return model, nil
}

// readFolders parcourt l'archive et rend les dossiers de modèle dans l'ordre
// où elle les nomme.
func readFolders(archive []byte, maxModelBytes int64) ([]*modelFolder, error) {
	unzipped, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	defer unzipped.Close()
	bounded := &io.LimitedReader{R: unzipped, N: maxExpandedSize + 1}
	unpacker := tar.NewReader(bounded)
	var folders []*modelFolder
	byName := map[string]*modelFolder{}
	seen := map[string]bool{}
	for entries := 0; ; entries++ {
		header, err := unpacker.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("tar: %w", err)
		}
		if entries >= maxEntries {
			return nil, fmt.Errorf("more than %d entries", maxEntries)
		}
		name, isFile, err := entryName(header)
		if err != nil {
			return nil, err
		}
		if seen[header.Name] {
			return nil, fmt.Errorf("%q: listed twice", header.Name)
		}
		seen[header.Name] = true
		one := byName[name]
		if one == nil {
			one = &modelFolder{name: name}
			byName[name] = one
			folders = append(folders, one)
		}
		if !isFile {
			continue
		}
		if header.Size < 0 || header.Size > maxModelBytes {
			return nil, fmt.Errorf("%q: too large", header.Name)
		}
		one.file = make([]byte, header.Size)
		if _, err := io.ReadFull(unpacker, one.file); err != nil {
			return nil, fmt.Errorf("read %q: %w", header.Name, err)
		}
	}
	// Lire jusqu'au bout : la somme de fin de gzip n'est vérifiée qu'alors.
	if _, err := io.Copy(io.Discard, bounded); err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	if bounded.N <= 0 {
		return nil, fmt.Errorf("more than %d bytes once expanded", maxExpandedSize)
	}
	return folders, nil
}

// entryName rend le dossier de modèle qu'une entrée nomme, et si c'est son
// model.yml. Ce qui n'est ni l'un ni l'autre est refusé : un fichier
// ordinaire ou un dossier, rien d'autre, jamais un lien ni un chemin qui sort.
func entryName(header *tar.Header) (name string, isFile bool, err error) {
	switch header.Typeflag {
	case tar.TypeDir:
		name = strings.TrimSuffix(header.Name, "/")
		if !shape.FolderName(name) {
			return "", false, fmt.Errorf("%q: not a model folder", header.Name)
		}
		return name, false, nil
	case tar.TypeReg:
		name, file, found := strings.Cut(header.Name, "/")
		if !found || !shape.FolderName(name) || file != ModelFile {
			return "", false, fmt.Errorf("%q: not <model>/%s", header.Name, ModelFile)
		}
		return name, true, nil
	}
	return "", false, fmt.Errorf("%q: entry type %q is not a file or a folder", header.Name, header.Typeflag)
}

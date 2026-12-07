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

	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

const (
	// Les bornes d'une archive : elle est signée, mais le lecteur ne s'y fie
	// ni pour les chemins ni pour les tailles.
	maxEntries      = 2000
	maxExpandedSize = 64 << 20
	// ModelFile est le fichier d'un dossier de modèle que toute archive porte.
	ModelFile = "model.yml"
)

// Les images qu'un dossier de modèle importé peut porter (R-D6-15) : un PNG
// seul. Le SVG d'un tiers est un document qui peut porter un script, et il
// serait servi depuis l'adresse de l'interface : il n'est lu que pour être
// refusé.
const (
	IconFile    = "icon.png"
	IconSVGFile = "icon.svg"
	CoverFile   = "cover"
	// ImagePNG est le type exact sous lequel une image importée est rangée,
	// puis servie.
	ImagePNG      = "image/png"
	MaxIconBytes  = 64 << 10
	MaxCoverBytes = 512 << 10
)

// pngSignature ouvre tout fichier PNG ; une image qui ne l'a pas n'en est pas
// une, quel que soit son nom.
var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// Les clés des refus d'un dossier de l'archive qui ne tiennent pas à une ligne
// du modèle.
const (
	KeyModelMissing      = "catalog.model_missing"
	KeyModelNameDiffers  = "catalog.model_name_differs"
	KeyModelVersionTaken = "catalog.model_version_taken"
	// Les refus d'une image d'un modèle importé.
	KeyIconSVG       = "catalog.icon_svg"
	KeyIconTooLarge  = "catalog.icon_too_large"
	KeyCoverTooLarge = "catalog.cover_too_large"
	KeyImageNotPNG   = "catalog.image_not_png"
)

// ErrArchiveRefused : l'archive est illisible ou hostile ; rien n'en est lu.
var ErrArchiveRefused = refusal.Invalid("catalog.archive_refused", "catalog: archive refused")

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
	// Digest est « sha256: » et l'empreinte de model.yml.
	Digest string
	// Fragment est model.yml tel qu'écrit : la déclaration d'un service en
	// est relue par la lecture de modèle, jamais copiée ici.
	Fragment string
	// Icon et Cover sont des PNG (ImagePNG), nuls sans image ; seule la
	// lecture d'un import (ReadImport) en pose.
	Icon  []byte
	Cover []byte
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

// modelFolder est ce que l'archive porte d'un dossier de modèle. Une image
// trop grosse n'est pas lue : seul le fait qu'elle l'est reste.
type modelFolder struct {
	name          string
	file          []byte
	icon          []byte
	cover         []byte
	hasSVG        bool
	iconTooLarge  bool
	coverTooLarge bool
}

// ReadArchive lit catalog.tar.gz en mémoire, sans rien écrire : seuls un
// dossier `<nom>/` et son `model.yml` sont admis. Une entrée qui n'est pas
// cela, un chemin hors forme, un doublon, une taille ou un nombre d'entrées
// hors borne, ou un flux abîmé refusent l'archive entière. Un modèle que la
// lecture refuse n'est refusé que lui : les autres entrent.
func ReadArchive(archive []byte, rules Rules) (Archive, error) {
	return readArchive(archive, rules, false)
}

// ReadImport lit l'archive qu'une personne apporte (R-D6-4) : celle de
// ReadArchive, et les images d'un dossier, que le lecteur d'une version
// n'admet pas encore. Une image qui n'est pas un PNG de la borne, un SVG
// d'abord, refuse le modèle qui la porte (R-D6-15), pas l'archive.
func ReadImport(archive []byte, rules Rules) (Archive, error) {
	return readArchive(archive, rules, true)
}

func readArchive(archive []byte, rules Rules, withImages bool) (Archive, error) {
	folders, err := readFolders(archive, rules.MaxModelBytes, withImages)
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
	refusals = append(refusals, judgeImages(one)...)
	if len(refusals) > 0 {
		return Model{}, refusals
	}
	if model.Name != one.name {
		return Model{}, []Refusal{{Model: one.name, Key: KeyModelNameDiffers}}
	}
	model.Digest = DigestOf(one.file)
	model.Fragment = string(one.file)
	model.Icon, model.Cover = one.icon, one.cover
	return model, nil
}

// DigestOf est l'empreinte d'un contenu, « sha256: » et l'hexadécimal : celle
// d'un model.yml, celle d'une archive que la personne a vue.
func DigestOf(content []byte) string {
	digest := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(digest[:])
}

// judgeImages refuse le modèle dont une image n'est pas un PNG de la borne.
func judgeImages(one *modelFolder) []Refusal {
	var refusals []Refusal
	refuse := func(key string) {
		refusals = append(refusals, Refusal{Model: one.name, Key: key})
	}
	if one.hasSVG {
		refuse(KeyIconSVG)
	}
	if one.iconTooLarge {
		refuse(KeyIconTooLarge)
	}
	if one.coverTooLarge {
		refuse(KeyCoverTooLarge)
	}
	for _, image := range [][]byte{one.icon, one.cover} {
		if image != nil && !bytes.HasPrefix(image, pngSignature) {
			refuse(KeyImageNotPNG)
		}
	}
	return refusals
}

// readFolders parcourt l'archive et rend les dossiers de modèle dans l'ordre
// où elle les nomme.
func readFolders(archive []byte, maxModelBytes int64, withImages bool) ([]*modelFolder, error) {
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
		name, fileName, err := entryName(header, withImages)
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
		if fileName == "" {
			continue
		}
		if err := readEntry(one, fileName, header, unpacker, maxModelBytes); err != nil {
			return nil, err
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

// readEntry range le contenu d'un fichier du dossier. Un SVG n'est pas lu et
// une image trop grosse non plus : le modèle sera refusé, les lire n'y
// changerait rien.
func readEntry(one *modelFolder, fileName string, header *tar.Header, from io.Reader, maxModelBytes int64) (err error) {
	switch fileName {
	case ModelFile:
		one.file, err = readFile(header, from, maxModelBytes)
	case IconSVGFile:
		one.hasSVG = true
	case IconFile:
		one.icon, one.iconTooLarge, err = readImage(header, from, MaxIconBytes)
	case CoverFile:
		one.cover, one.coverTooLarge, err = readImage(header, from, MaxCoverBytes)
	}
	return err
}

func readImage(header *tar.Header, from io.Reader, limit int64) (content []byte, tooLarge bool, err error) {
	if header.Size > limit {
		return nil, true, nil
	}
	content, err = readFile(header, from, limit)
	return content, false, err
}

func readFile(header *tar.Header, from io.Reader, limit int64) ([]byte, error) {
	if header.Size < 0 || header.Size > limit {
		return nil, fmt.Errorf("%q: too large", header.Name)
	}
	content := make([]byte, header.Size)
	if _, err := io.ReadFull(from, content); err != nil {
		return nil, fmt.Errorf("read %q: %w", header.Name, err)
	}
	return content, nil
}

// entryName rend le dossier de modèle qu'une entrée nomme, et le fichier
// qu'elle est (vide pour un dossier). Ce qui n'est ni l'un ni l'autre est
// refusé : un fichier ordinaire ou un dossier, rien d'autre, jamais un lien
// ni un chemin qui sort. Les images ne sont admises que pour un import.
func entryName(header *tar.Header, withImages bool) (name, fileName string, err error) {
	switch header.Typeflag {
	case tar.TypeDir:
		name = strings.TrimSuffix(header.Name, "/")
		if !shape.FolderName(name) {
			return "", "", fmt.Errorf("%q: not a model folder", header.Name)
		}
		return name, "", nil
	case tar.TypeReg:
		name, fileName, found := strings.Cut(header.Name, "/")
		if !found || !shape.FolderName(name) || !admittedFile(fileName, withImages) {
			return "", "", fmt.Errorf("%q: not <model>/%s", header.Name, ModelFile)
		}
		return name, fileName, nil
	}
	return "", "", fmt.Errorf("%q: entry type %q is not a file or a folder", header.Name, header.Typeflag)
}

func admittedFile(fileName string, withImages bool) bool {
	if fileName == ModelFile {
		return true
	}
	return withImages && (fileName == IconFile || fileName == IconSVGFile || fileName == CoverFile)
}

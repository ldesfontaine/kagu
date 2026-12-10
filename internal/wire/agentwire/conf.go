package agentwire

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Les fichiers déclarés d'un service (D4) : l'agent les écrit sous
// conf/<unité>/ avant up, le rendu les monte en lecture seule. Leurs bornes
// et leur forme vivent ici, lues par l'annuaire, le serveur et l'agent.

// Les bornes de R-D4-3 : 64 Kio par fichier, 16 fichiers et 256 Kio par
// service.
const (
	MaxConfFileBytes = 64 << 10
	MaxConfFiles     = 16
	MaxConfBytes     = 256 << 10
)

// ComposeFile est un fichier tel que le rendu le monte : Path est vide quand
// l'unité monte conf/<unité> entier (ComposeUnit.ConfDir) ; SHA256 est
// l'empreinte du contenu déclaré, que lit le label <préfixe>.conf.
type ComposeFile struct {
	Name   string
	Path   string
	SHA256 string
}

// OrderFile est un fichier tel que docker.deploy et docker.update le portent.
// Content s'encode en base64 : sa taille dans l'ordre ne dépend pas des
// caractères qu'il porte, et l'ordre tient dans un événement (P5).
type OrderFile struct {
	Unit    string `json:"unit"`
	Name    string `json:"name"`
	SHA256  string `json:"sha256"`
	Content []byte `json:"content"`
	// Refs : les noms que le contenu cite (FileRefs) ; l'agent exige qu'ils
	// soient exactement ceux de son contenu (isOrderFile).
	Refs []string `json:"refs"`
}

// Les refus des fichiers : le serveur les traduit en refus de l'annuaire,
// l'agent en ordre mal formé.
var (
	ErrComposeConfFile = errors.New("declared file is not a short name, a clean path and a digest, or is mounted twice")
	ErrComposeConfDir  = errors.New("conf dir is not a clean absolute path with files, or lands on another mount")
	ErrConfFiles       = errors.New("declared files are out of their bounds, or a content is not its digest")
)

// ConfDirName : le dossier des fichiers déclarés, dans le dossier du service.
const ConfDirName = "conf"

const (
	composeConfPrefix = "./" + ConfDirName + "/"
	readOnlySuffix    = ":ro"
	// Un nom à dossier (routes/a.yml) a deux étages au plus.
	confNameSeparator = "/"
	// LabelConf : le label qui porte l'empreinte des fichiers d'une unité ;
	// up recrée le conteneur quand elle change.
	labelConf = brand.LabelPrefix + container.LabelConf
)

// fileRefPattern : {{<produit>:NOM}}, NOM au motif d'une variable. Rien
// d'autre ne cite : ni $host, ni ${VAR}, ni une forme approchée.
var fileRefPattern = regexp.MustCompile(`\{\{` + brand.ID + `:(` + envKeyText + `)\}\}`)

// FileRef : la référence d'un contenu déclaré à la variable name, la forme
// que fileRefPattern lit.
func FileRef(name string) string {
	return "{{" + brand.ID + ":" + name + "}}"
}

// IsConfFileName : un nom de fichier déclaré, un ou deux étages au motif d'un
// nom d'unité ; jamais « .. », jamais un nom caché (la liste de l'agent).
func IsConfFileName(name string) bool {
	segments := strings.Split(name, confNameSeparator)
	if len(segments) > 2 || strings.Contains(name, "..") {
		return false
	}
	for _, segment := range segments {
		if !shape.UnitName(segment) {
			return false
		}
	}
	return true
}

// IsTextWithoutNul : du texte UTF-8 sans caractère nul ; la forme d'un .env,
// d'un compose.yml ou d'un fichier déclaré.
func IsTextWithoutNul(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// IsConfFileText : un contenu de fichier déclaré, texte de 64 Kio au plus.
func IsConfFileText(content string) bool {
	return len(content) <= MaxConfFileBytes && IsTextWithoutNul(content)
}

// FileKey : « <unité>/<nom> », un fichier d'un service ; la clé du rapport
// de déploiement.
func FileKey(unit, name string) string {
	return unit + confNameSeparator + name
}

// IsFileKey : une clé de FileKey, une unité puis un nom de fichier.
func IsFileKey(key string) bool {
	unit, name, cut := strings.Cut(key, confNameSeparator)
	return cut && IsDataDirName(unit) && IsConfFileName(name)
}

// FileDigest : l'empreinte d'un contenu déclaré, celle que l'annuaire garde,
// que l'ordre porte et que l'agent recalcule.
func FileDigest(content []byte) string {
	return agentpolicy.Digest(content)
}

// FileRefs rend les noms qu'un contenu cite par {{<produit>:NOM}}, chacun une
// fois, triés.
func FileRefs(content string) []string {
	refs := []string{}
	for _, match := range fileRefPattern.FindAllStringSubmatch(content, -1) {
		if !slices.Contains(refs, match[1]) {
			refs = append(refs, match[1])
		}
	}
	slices.Sort(refs)
	return refs
}

// FillFileRefs remplace chaque référence d'un contenu par la valeur de son
// nom, en un passage : une valeur n'est jamais relue. Un nom cité que values
// n'a pas est rendu dans missing, et rien n'est rempli (filled vide) : une
// référence n'est jamais remplie de vide.
func FillFileRefs(content string, values map[string]string) (filled, missing string) {
	var absent string
	filled = fileRefPattern.ReplaceAllStringFunc(content, func(reference string) string {
		name := fileRefPattern.FindStringSubmatch(reference)[1]
		value, found := values[name]
		if !found && absent == "" {
			absent = name
		}
		return value
	})
	if absent != "" {
		return "", absent
	}
	return filled, ""
}

// ConfDigest : la valeur du label <préfixe>.conf, l'empreinte des noms et des
// contenus des fichiers d'une unité dans leur ordre. Un contenu changé change
// le compose.yml : up recrée le conteneur, qui sinon garderait l'ancien
// inode d'un fichier monté seul.
func ConfDigest(files []ComposeFile) string {
	var listed strings.Builder
	for _, file := range files {
		listed.WriteString(file.Name + "\x00" + file.SHA256 + "\n")
	}
	return shape.DigestOf([]byte(listed.String()))
}

// CheckFiles juge la liste d'un ordre (R-D4-3) : 16 fichiers et 256 Kio au
// plus, chacun d'une unité, d'un nom, d'un texte de 64 Kio au plus dont
// l'empreinte est recalculée, une fois. Les noms cités sont des noms de
// variable.
func CheckFiles(files []OrderFile) error {
	if len(files) > MaxConfFiles {
		return ErrConfFiles
	}
	total := 0
	seen := make(map[string]bool, len(files))
	for _, file := range files {
		key := FileKey(file.Unit, file.Name)
		total += len(file.Content)
		if seen[key] || total > MaxConfBytes || !isOrderFile(file) {
			return ErrConfFiles
		}
		seen[key] = true
	}
	return nil
}

func isOrderFile(file OrderFile) bool {
	if !IsDataDirName(file.Unit) || !IsConfFileName(file.Name) || !IsConfFileText(string(file.Content)) {
		return false
	}
	if file.SHA256 != FileDigest(file.Content) {
		return false
	}
	return slices.Equal(file.Refs, FileRefs(string(file.Content)))
}

// CheckUnitFiles juge les fichiers d'une unité avant leur rendu : 16 au
// plus ; chacun monté seul sur son chemin, ou, avec confDir, tous sous
// conf/<unité> monté là, un nom pouvant alors avoir un dossier. Aucun
// chemin ne tombe sur ou sous un autre montage (taken, les chemins des
// données) : Docker y poserait un fichier vide, écrit par personne.
func CheckUnitFiles(files []ComposeFile, confDir string, taken []string) error {
	if len(files) == 0 {
		if confDir != "" {
			return ErrComposeConfDir
		}
		return nil
	}
	if len(files) > MaxConfFiles {
		return ErrComposeConfFile
	}
	if confDir != "" && (!IsComposeDataPath(confDir) || overlapsAny(confDir, taken)) {
		return ErrComposeConfDir
	}
	targets := slices.Clone(taken)
	names := make([]string, 0, len(files))
	for _, file := range files {
		if !isMountableFile(file, confDir != "", names) || (confDir == "" && overlapsAny(file.Path, targets)) {
			return ErrComposeConfFile
		}
		names = append(names, file.Name)
		targets = append(targets, file.Path)
	}
	return nil
}

// addConfFiles écrit les montages des fichiers d'une unité, après ceux de
// ses données (taken), et le label de leur empreinte.
func (entry *composeService) addConfFiles(unit ComposeUnit, taken []string) error {
	if err := CheckUnitFiles(unit.Files, unit.ConfDir, taken); err != nil || len(unit.Files) == 0 {
		return err
	}
	if unit.ConfDir != "" {
		entry.Volumes = append(entry.Volumes, composeConfPrefix+unit.Name+":"+unit.ConfDir+readOnlySuffix)
	}
	for _, file := range unit.Files {
		if unit.ConfDir == "" {
			entry.Volumes = append(entry.Volumes, composeConfPrefix+FileKey(unit.Name, file.Name)+":"+file.Path+readOnlySuffix)
		}
	}
	entry.Labels[labelConf] = ConfDigest(unit.Files)
	return nil
}

// isMountableFile juge un fichier d'une unité : son nom (à dossier seulement
// sous ConfDir), jamais pris ni dossier d'un autre ; un chemin seulement
// sans ConfDir ; une empreinte.
func isMountableFile(file ComposeFile, inConfDir bool, names []string) bool {
	if !IsConfFileName(file.Name) || !agentpolicy.IsDigest(file.SHA256) {
		return false
	}
	if !inConfDir && (strings.Contains(file.Name, confNameSeparator) || !IsComposeDataPath(file.Path)) {
		return false
	}
	if inConfDir && file.Path != "" {
		return false
	}
	for _, name := range names {
		if overlaps(name, file.Name) {
			return false
		}
	}
	return true
}

// overlaps : a et b sont le même chemin, ou l'un est sous l'autre.
func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func overlapsAny(target string, taken []string) bool {
	return slices.ContainsFunc(taken, func(other string) bool { return overlaps(target, other) })
}

// readConfMount relit un montage ./conf/<unité>[/<nom>]:<chemin>:ro de
// l'unité nommée. Le nom et le chemin se rejugent au rendu ; l'empreinte
// vient de la liste de l'ordre (fillConfDigests).
func (unit *ComposeUnit) readConfMount(volume string) bool {
	rest, isConf := strings.CutPrefix(volume, composeConfPrefix)
	rest, readOnly := strings.CutSuffix(rest, readOnlySuffix)
	source, target, cut := strings.Cut(rest, ":")
	if !isConf || !readOnly || !cut || target == "" {
		return false
	}
	owner, name, hasName := strings.Cut(source, confNameSeparator)
	switch {
	case owner != unit.Name:
		return false
	case !hasName:
		if unit.ConfDir != "" || len(unit.Files) > 0 {
			return false
		}
		unit.ConfDir = target
	default:
		unit.Files = append(unit.Files, ComposeFile{Name: name, Path: target})
	}
	return true
}

// fillConfDigests donne aux fichiers relus leur empreinte, prise dans la
// liste de l'ordre ; sous ConfDir, les fichiers de l'unité sont ceux de la
// liste, dans son ordre. Faux si un fichier monté n'y est pas, ou si la
// liste nomme un fichier qu'aucun montage ne porte : les montages conf/ sont
// exactement ceux de la liste.
func fillConfDigests(units []ComposeUnit, files []OrderFile) bool {
	listed := make(map[string]string, len(files))
	for _, file := range files {
		key := FileKey(file.Unit, file.Name)
		if _, twice := listed[key]; twice {
			return false
		}
		listed[key] = file.SHA256
	}
	used := 0
	for index := range units {
		unit := &units[index]
		if unit.ConfDir != "" {
			for _, file := range files {
				if file.Unit == unit.Name {
					unit.Files = append(unit.Files, ComposeFile{Name: file.Name, SHA256: file.SHA256})
				}
			}
		}
		for fileIndex := range unit.Files {
			digest, found := listed[FileKey(unit.Name, unit.Files[fileIndex].Name)]
			if !found {
				return false
			}
			unit.Files[fileIndex].SHA256 = digest
			used++
		}
	}
	return used == len(files)
}

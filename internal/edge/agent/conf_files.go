package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les fichiers déclarés (D4) : l'agent les écrit sous conf/<unité>/, dans le
// dossier du service, avant up ; le compose.yml les monte en lecture seule.
// conf/ est couvert par docker.deploy et docker.update, aucun droit de plus.
// L'agent ne retire de conf/ que ce que sa liste dit qu'il y a écrit : un
// fichier posé à la main, les routes d'un autre service, rien d'autre ne
// part.
const (
	// confDirMode : conf/ et ses dossiers, au compte de l'agent ; un dossier
	// se traverse et un fichier se lit de tous (0755, 0644) : le compte du
	// conteneur n'est ni celui de l'agent ni de son groupe, et le dossier
	// monté garde ce mode. Le dossier du service (0700) ferme la machine.
	confDirMode  = 0o755
	confFileMode = 0o644
	// confListMode : la liste n'est lue que de l'agent.
	confListMode = 0o600
	// La liste ne nomme que des fichiers de l'ordre : 16 noms bornés.
	maxConfListBytes = 16 << 10
)

// confFileList : la liste de ce que l'agent a écrit sous conf/, des clés
// agentwire.FileKey en JSON. Un nom caché : aucun fichier déclaré ne la porte.
var confFileList = path.Join(agentwire.ConfDirName, "."+brand.ID+"-files")

// confPathOf : le fichier d'une clé, sous conf/.
func confPathOf(key string) string {
	return path.Join(agentwire.ConfDirName, key)
}

// confDirsOf rend les dossiers qu'écrire les fichiers demande, chacun avant
// ceux qu'il porte : conf/, conf/<unité>/, puis un dossier d'un nom à
// dossier (conf/<unité>/routes/).
func confDirsOf(files []agentwire.OrderFile) []string {
	dirs := []string{agentwire.ConfDirName}
	for _, file := range files {
		for _, dir := range []string{confPathOf(file.Unit), path.Dir(confPathOf(agentwire.FileKey(file.Unit, file.Name)))} {
			if !slices.Contains(dirs, dir) {
				dirs = append(dirs, dir)
			}
		}
	}
	return dirs
}

// judgeConfFiles lit, avant toute écriture, ce qu'écrire les fichiers
// toucherait : un lien à la place d'un dossier ou d'un fichier refuse l'ordre
// (path_outside_right), un fichier à la place d'un dossier ou un dossier à la
// place d'un fichier aussi (path_unwritable). Rien n'est encore écrit :
// l'ancien conf/ et l'ancien compose.yml restent.
func judgeConfFiles(dir *os.Root, job dockerJob) error {
	if len(job.params.Files) == 0 {
		return nil
	}
	for _, name := range confDirsOf(job.params.Files) {
		if _, err := judgeDirEntry(dir, name); err != nil {
			return err
		}
	}
	for _, file := range job.params.Files {
		if err := judgeConfFile(dir, confPathOf(agentwire.FileKey(file.Unit, file.Name))); err != nil {
			return err
		}
	}
	return nil
}

// judgeConfFile : absent, ou un fichier ordinaire.
func judgeConfFile(dir *os.Root, name string) error {
	info, err := dir.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return failWith(agentwire.ReasonPathUnwritable, err)
	case info.Mode()&fs.ModeSymlink != 0:
		return failWith(agentwire.ReasonPathOutsideRight, fmt.Errorf("%s is a symbolic link", name))
	case !info.Mode().IsRegular():
		return failWith(agentwire.ReasonPathUnwritable, fmt.Errorf("%s is not a regular file", name))
	}
	return nil
}

// writeConfFiles écrit les fichiers de l'ordre, chacun à côté puis renommé
// (0644), dans des dossiers en 0755 ; retire ceux que la liste d'avant nomme
// et que l'ordre ne porte plus ; puis écrit la nouvelle liste. Rend
// l'empreinte du contenu déclaré de chaque fichier écrit, par clé.
func writeConfFiles(dir *os.Root, files []agentwire.OrderFile) (map[string]string, error) {
	written := listedConfFiles(dir)
	if len(files) == 0 && len(written) == 0 {
		return nil, nil
	}
	for _, name := range confDirsOf(files) {
		if err := ensureConfDir(dir, name); err != nil {
			return nil, err
		}
	}
	digests := make(map[string]string, len(files))
	for _, file := range files {
		key := agentwire.FileKey(file.Unit, file.Name)
		if err := fsx.WriteAtomic(dir, confPathOf(key), file.Content, confFileMode); err != nil {
			return nil, failWith(agentwire.ReasonPathUnwritable, err)
		}
		digests[key] = file.SHA256
	}
	for _, key := range written {
		if _, kept := digests[key]; !kept {
			removeConfFile(dir, key)
		}
	}
	list, err := json.Marshal(slices.Sorted(maps.Keys(digests)))
	if err != nil {
		return nil, fmt.Errorf("encode conf list: %w", err)
	}
	if err := fsx.WriteAtomic(dir, confFileList, list, confListMode); err != nil {
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	return digests, nil
}

// ensureConfDir crée un dossier de conf/ en confDirMode, et remet à ce mode
// celui qu'une version d'avant a laissé en 0750 : le conteneur ne le
// traverserait pas. ensureDir a déjà refusé un lien à sa place. Le chmod ne
// fait pas échouer l'ordre : un dossier d'un autre compte reste tel quel.
func ensureConfDir(dir *os.Root, name string) error {
	if err := ensureDir(dir, name, confDirMode); err != nil {
		return err
	}
	_ = dir.Chmod(name, confDirMode)
	return nil
}

// listedConfFiles relit la liste de ce que l'agent a écrit ; seules les clés
// d'un fichier déclaré (agentwire.IsFileKey : ni « .. », ni chemin absolu,
// ni nom caché) en sortent. Une liste absente, illisible ou forgée ne fait
// rien retirer.
func listedConfFiles(dir *os.Root) []string {
	info, err := dir.Lstat(confFileList)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxConfListBytes {
		return nil
	}
	content, err := dir.ReadFile(confFileList)
	if err != nil {
		return nil
	}
	var listed []string
	if json.Unmarshal(content, &listed) != nil {
		return nil
	}
	return slices.DeleteFunc(listed, func(key string) bool { return !agentwire.IsFileKey(key) })
}

// removeConfFile retire un fichier que l'agent a écrit, s'il est encore un
// fichier ordinaire sous des dossiers qui n'ont pas été remplacés par un
// lien ; sinon rien ne part. Un échec ne fait pas échouer l'ordre : le
// fichier n'est plus monté.
func removeConfFile(dir *os.Root, key string) {
	name := confPathOf(key)
	unit, _, _ := strings.Cut(key, "/")
	for _, parent := range []string{agentwire.ConfDirName, confPathOf(unit), path.Dir(name)} {
		if exists, err := judgeDirEntry(dir, parent); !exists || err != nil {
			return
		}
	}
	if info, err := dir.Lstat(name); err == nil && info.Mode().IsRegular() {
		_ = dir.Remove(name)
	}
}

// previousConfDir garde, le temps d'une montée, les fichiers déclarés d'avant
// (mêmes clés que sous conf/).
const previousConfDir = "conf.previous"

// keepConfFiles copie sous conf.previous/ les fichiers que la liste nomme et
// qui existent, et rend leurs clés (le marqueur les garde : c'est la liste
// d'avant, remise au retour). Un lien n'est jamais suivi : le fichier listé qui
// en est un refuse l'armement (path_outside_right), un dossier à sa place
// aussi (path_unwritable), comme l'écriture d'un déploiement (judgeConfFile) ;
// un fichier absent n'est pas gardé.
func keepConfFiles(dir *os.Root) ([]string, error) {
	// Ce que garde une montée plus ancienne ne revient jamais, et ne grossit pas.
	if err := dir.RemoveAll(previousConfDir); err != nil {
		return nil, err
	}
	var kept []string
	for _, key := range listedConfFiles(dir) {
		if !confParentsAreDirs(dir, key) {
			continue
		}
		if err := judgeConfFile(dir, confPathOf(key)); err != nil {
			return nil, err
		}
		if _, err := dir.Lstat(confPathOf(key)); err != nil {
			continue
		}
		if err := ensureDir(dir, previousConfDir, confDirMode); err != nil {
			return nil, err
		}
		if err := ensureDir(dir, path.Dir(path.Join(previousConfDir, key)), confDirMode); err != nil {
			return nil, err
		}
		if err := copyRegular(dir, confPathOf(key), path.Join(previousConfDir, key), confFileMode, agentwire.MaxConfFileBytes); err != nil {
			return nil, err
		}
		kept = append(kept, key)
	}
	return kept, nil
}

// confParentsAreDirs : conf/, conf/<unité>/ et le dossier du fichier existent
// et ne sont pas des liens.
func confParentsAreDirs(dir *os.Root, key string) bool {
	unit, _, _ := strings.Cut(key, "/")
	for _, parent := range []string{agentwire.ConfDirName, confPathOf(unit), path.Dir(confPathOf(key))} {
		if exists, err := judgeDirEntry(dir, parent); !exists || err != nil {
			return false
		}
	}
	return true
}

// restoreConfFiles remet les fichiers déclarés d'avant la montée : ceux que
// la montée a écrits en plus partent, ceux gardés reviennent (retirés ou
// changés), puis la liste d'avant est réécrite. Un lien à la place d'un
// fichier ou d'un dossier refuse la remise de ce fichier, jamais ne le suit.
func restoreConfFiles(dir *os.Root, kept []string) error {
	current := listedConfFiles(dir)
	if len(kept) == 0 && len(current) == 0 {
		return nil
	}
	for _, key := range current {
		if !slices.Contains(kept, key) {
			removeConfFile(dir, key)
		}
	}
	var errs []error
	restored := []string{}
	for _, key := range kept {
		if err := putBackConfFile(dir, key); err != nil {
			errs = append(errs, err)
			continue
		}
		restored = append(restored, key)
	}
	list, err := json.Marshal(restored)
	if err != nil {
		return fmt.Errorf("encode conf list: %w", err)
	}
	if err := fsx.WriteAtomic(dir, confFileList, list, confListMode); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func putBackConfFile(dir *os.Root, key string) error {
	for _, name := range []string{agentwire.ConfDirName, confPathOf(strings.SplitN(key, "/", 2)[0]), path.Dir(confPathOf(key))} {
		if err := ensureDir(dir, name, confDirMode); err != nil {
			return err
		}
	}
	if err := judgeConfFile(dir, confPathOf(key)); err != nil {
		return err
	}
	return copyRegular(dir, path.Join(previousConfDir, key), confPathOf(key), confFileMode, agentwire.MaxConfFileBytes)
}

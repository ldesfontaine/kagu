package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

// Les versions qui ont échoué sur cette machine (R-B2-14) : le retour arrière
// les note, upgrade sans --to ne les reprend jamais seul. La note vit à côté
// de state.json mais dans son propre fichier : state.json est remis à zéro à
// chaque montée, la note doit survivre à une relance qui s'arrête avant toute
// étape et à un redémarrage. Elle n'est pas lue sur echec-<v>.db, que
// l'opérateur peut déplacer.

// failedVersions est failed.json : le moment de l'échec, par version.
type failedVersions struct {
	Versions map[string]time.Time `json:"versions"`
}

// upgradeFatalLineLimit borne, en octets, la ligne fatale citée sur la ligne
// « Serveur répond » : avec son texte, elle tient dans une coche.
const upgradeFatalLineLimit = 120

// readFailedVersions lit la note ; sans fichier, rien n'a échoué.
func readFailedVersions(path string) (failedVersions, error) {
	return readStateFile[failedVersions](path)
}

// Above rend la note sans les versions qui ne sont pas plus hautes que
// running : une version plus haute installée la fait tomber.
func (f failedVersions) Above(running release.Version) failedVersions {
	kept := failedVersions{Versions: map[string]time.Time{}}
	for name, at := range f.Versions {
		failed, err := release.ParseVersion(name)
		if err == nil && failed.Compare(running) > 0 {
			kept.Versions[name] = at
		}
	}
	return kept
}

// Failure dit si version a échoué ici, et quand.
func (f failedVersions) Failure(version release.Version) (at time.Time, failed bool) {
	at, failed = f.Versions[version.String()]
	return at, failed
}

// noteFailedVersion écrit l'échec de target dans la note, sous le verrou de
// la montée, en retirant ce que running a dépassé. Une note illisible est
// remplacée par une note neuve : le retour arrière ne dépend pas d'elle.
func (r *upgradeRun) noteFailedVersion() error {
	running, err := release.ParseVersion(r.state.Running)
	if err != nil {
		return err
	}
	failed, err := readFailedVersions(r.paths.failedFile)
	if err != nil {
		failed = failedVersions{}
	}
	failed = failed.Above(running)
	failed.Versions[r.state.Target] = time.Now().UTC()
	return r.writeFailedVersions(failed)
}

// forgetFailedVersions réécrit la note sans les versions que installed
// atteint ou dépasse, pour qu'une réinstallation plus ancienne ne la fasse pas
// revenir. Au mieux : la lecture ignore déjà ces versions (Above), une note
// illisible ou un disque plein ne bloquent pas la fin de la montée.
func (r *upgradeRun) forgetFailedVersions(installed release.Version) {
	failed, err := readFailedVersions(r.paths.failedFile)
	if err != nil {
		return
	}
	kept := failed.Above(installed)
	if len(kept.Versions) == len(failed.Versions) {
		return
	}
	_ = r.writeFailedVersions(kept)
}

// writeFailedVersions écrit la note d'un coup, en 0600.
func (r *upgradeRun) writeFailedVersions(failed failedVersions) error {
	dir, err := openUpgradeDir(filepath.Dir(r.paths.failedFile))
	if err != nil {
		return err
	}
	defer dir.Close()
	content, err := json.MarshalIndent(failed, "", "  ")
	if err != nil {
		return err
	}
	return fsx.WriteAtomic(dir, filepath.Base(r.paths.failedFile), append(content, '\n'), upgradeStateMode)
}

// readFailedAbove lit la note de la machine, sans ce que running a dépassé.
func (r *upgradeRun) readFailedAbove(running release.Version) (failedVersions, error) {
	failed, err := readFailedVersions(r.paths.failedFile)
	return failed.Above(running), err
}

// passOver retient la version notée qu'upgrade vient de passer : si rien ne
// reste à monter, le texte la nomme.
func (r *upgradeRun) passOver(version release.Version, at time.Time) {
	if r.passedOver.version.Compare(version) < 0 {
		r.passedOver.version, r.passedOver.at = version, at
	}
}

// passedOverVersion est la plus haute version notée que la recherche a
// passée, sans --to.
type passedOverVersion struct {
	version release.Version
	at      time.Time
}

// nothingLeftText dit, quand une version notée a été passée et qu'il ne reste
// rien à monter, laquelle et comment la rejouer ; vide sinon.
func (r *upgradeRun) nothingLeftText() string {
	if r.passedOver.at.IsZero() {
		return ""
	}
	name := r.passedOver.version.String()
	return r.text.Format("upgrade.found_failed_none", name, failedAt(r.passedOver.at), name)
}

// replayedText dit qu'une version notée est rejouée parce que --to la nomme.
func (r *upgradeRun) replayedText(version release.Version, at time.Time) string {
	return r.text.Format("upgrade.replayed_failed", version.String(), failedAt(at))
}

// failedAt est le moment d'un échec, à l'heure de la machine.
func failedAt(at time.Time) string {
	return at.Local().Format("2006-01-02 15:04")
}

// lastFatalLine rend la dernière ligne fatale du journal de la version
// fautive depuis since (« kagu : <erreur> », la ligne que main écrit en
// sortant), nettoyée et bornée : le journal est un texte venu d'ailleurs.
// Vide si le journal ne se lit pas ou n'en a pas.
func (r *upgradeRun) lastFatalLine(since time.Time) string {
	journal, err := r.system.Journal(brand.ServerUnit, since)
	if err != nil {
		return ""
	}
	lines := strings.Split(journal, "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		cause, fatal := strings.CutPrefix(strings.TrimSpace(lines[index]), brand.Command+" : ")
		if !fatal {
			continue
		}
		clean, _ := untrusted.Strip(cause)
		return untrusted.Bound(clean, upgradeFatalLineLimit)
	}
	return ""
}

// Journal : le journal de l'unité depuis since, le message seul, une ligne
// par entrée.
func (hostUpgradeSystem) Journal(unit string, since time.Time) (string, error) {
	command := exec.Command("journalctl", "--unit", unit, "--since", fmt.Sprintf("@%d", since.Unix()), // #nosec G204 -- l'unité de brand et un instant.
		"--output", "cat", "--no-pager", "--lines", "200")
	output, err := command.Output()
	return string(output), err
}

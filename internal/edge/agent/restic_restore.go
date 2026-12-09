package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La restauration chez la source, sous le droit files.write, ouverte une fois
// (R-A1-10) : un lien posé après l'acceptation est refusé, et ni restic ni le
// déplacement ne sortent du droit. Le mot de passe du dépôt est celui du
// fichier du lien (0600), que la source détient déjà : l'ordre n'en porte
// aucun. restic restaure dans un dossier temporaire créé à côté de la
// destination (même disque) ; il reçoit ce dossier ouvert (descripteur 3) et
// y écrit par /proc/self/fd/3 : le chemin du dossier n'est plus relu.
//
// Trois façons, jamais par-dessus sans que le serveur l'ait demandé :
//   - à côté (ordre classique) : <chemin>.restaure-<horodatage>, sans rien
//     supprimer de ce qui existait ; le dossier temporaire est la seule chose
//     effacée, et c'est lui qui l'a créé ;
//   - en place (un service, R-E3-9) : le dossier du service est remplacé et les
//     exports de ses bases déposés dedans. Le serveur a arrêté le service et
//     pris l'instantané de sûreté avant d'envoyer l'ordre ; la destination
//     vient du service, jamais d'un chemin de l'ordre ;
//   - à l'essai (R-E3-20) : la copie est faite à côté, contrôlée, effacée ;
//   - à la place d'une machine perdue (R-E3-11) : le dossier du service, absent
//     de cette machine, est posé ; présent, l'ordre est refusé sans rien écrire.
const (
	resticRestoreTimeout = 55 * time.Minute
	restoreTempPrefix    = ".restaure-tmp-"
	restoreOldPrefix     = ".restaure-old-"
	restoreTempMode      = 0o700
	// restic remplace une cible qui est un lien : /proc/self/fd/3 en est un,
	// il écrit donc dans un sous-dossier qu'il crée.
	restoreInheritedTarget = "/proc/self/fd/3/restic"
	restoreTargetBelowTemp = "restic"
	// La taille de ce que restic stats écrit, et la fin d'un export lue pour
	// savoir s'il est complet.
	maxStatsOutput  = 1 << 20
	exportTailBytes = 4096
)

type resticRestoreJob struct {
	params  agentwire.ResticRestoreParams
	binary  string
	granted string
	// destination : la copie à côté (ordre classique) ; le dossier du service
	// (ordre d'un service).
	destination string
}

// acceptResticRestore juge l'ordre vite, avant de rien écrire : sa forme, le
// droit (jugé plus haut), restic présent, le lien provisionné, la destination
// couverte par files.write (liens résolus). Un refus ne touche à rien.
func (r *orderRunner) acceptResticRestore(order judgedOrder) (agentwire.ActionResult, func(ctx context.Context)) {
	job, refused := judgeRestore(order, r.rights(), r.servicesRoot(), r.checks, r.restic.source.isProvisioned)
	if refused != nil {
		r.journal.notAccepted(order, refused.Reason)
		return *refused, nil
	}
	return accepted(order), func(ctx context.Context) {
		output, err := r.restic.source.restore(ctx, job)
		r.results.push(r.finishRestic(order, output, err))
	}
}

func judgeRestore(order judgedOrder, capabilities []agentpolicy.Capability, root string, checks hostChecks, isProvisioned func(string) bool) (resticRestoreJob, *agentwire.ActionResult) {
	refused := func(state agentwire.ActionState, reason string) *agentwire.ActionResult {
		return &agentwire.ActionResult{RunID: order.RunID, State: state, Reason: reason}
	}
	params, ok := order.Params.(agentwire.ResticRestoreParams)
	if !ok || params.Validate() != nil || order.Secret != nil {
		return resticRestoreJob{}, refused(agentwire.ActionFailed, agentwire.ReasonBadOrder)
	}
	binary, err := checks.findRestic()
	if err != nil {
		return resticRestoreJob{}, refused(agentwire.ActionRefused, agentwire.ReasonResticMissing)
	}
	if !isProvisioned(params.Target) {
		return resticRestoreJob{}, refused(agentwire.ActionRefused, agentwire.ReasonResticNotProvisioned)
	}
	destination := agentwire.RestoreDestination(params.Path, params.Stamp)
	replacing := params.Mode == agentwire.RestoreModeReplace
	if params.Service != "" {
		folder, reason := serviceDirectory(root, params.Service)
		if replacing {
			folder, reason = absentServiceDirectory(root, params.Service)
		}
		if reason != "" {
			return resticRestoreJob{}, refused(agentwire.ActionRefused, reason)
		}
		destination = folder
	}
	reason := restoreDestinationReason(capabilities, destination, params.Service != "")
	if replacing {
		reason = replaceDestinationReason(capabilities, destination)
	}
	if reason != "" {
		return resticRestoreJob{}, refused(agentwire.ActionRefused, reason)
	}
	if params.Mode == agentwire.RestoreModeInPlace {
		if reason := mountedReason(checks, destination); reason != "" {
			return resticRestoreJob{}, refused(agentwire.ActionRefused, reason)
		}
	}
	granted, _ := agentpolicy.CoveringPath(capabilities, agentpolicy.CapabilityFilesWrite, filepath.Dir(destination))
	return resticRestoreJob{params: params, binary: binary, granted: granted, destination: destination}, nil
}

// restoreDestinationReason : vide si files.write couvre l'endroit où l'on
// écrit et que son dossier résolu (liens suivis) l'est encore. À côté, rien ne
// doit exister à la destination ; pour un service, c'est son dossier, qui
// existe : on écrit dans son parent.
func restoreDestinationReason(capabilities []agentpolicy.Capability, destination string, isService bool) string {
	written := destination
	if isService {
		written = filepath.Dir(destination)
	}
	if !agentpolicy.CoversPath(capabilities, agentpolicy.CapabilityFilesWrite, written) {
		return agentwire.ReasonPathOutsideRight
	}
	if isService {
		parent, err := filepath.EvalSymlinks(written)
		if err != nil {
			return agentwire.ReasonPathUnwritable
		}
		if !agentpolicy.CoversPath(capabilities, agentpolicy.CapabilityFilesWrite, parent) {
			return agentwire.ReasonPathOutsideRight
		}
		return ""
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(destination))
	if err != nil {
		return agentwire.ReasonPathUnwritable
	}
	resolved := filepath.Join(parent, filepath.Base(destination))
	if !agentpolicy.CoversPath(capabilities, agentpolicy.CapabilityFilesWrite, resolved) {
		return agentwire.ReasonPathOutsideRight
	}
	if _, err := os.Lstat(resolved); err == nil {
		return agentwire.ReasonPathExists
	} else if !errors.Is(err, fs.ErrNotExist) {
		return agentwire.ReasonPathUnwritable
	}
	return ""
}

// replaceDestinationReason : vide si files.write couvre le dossier du projet du
// service. Il peut manquer encore : il se crée sous le droit, un lien refusé à
// chaque étage (openDestination) ; les étages présents sont déjà jugés.
func replaceDestinationReason(capabilities []agentpolicy.Capability, destination string) string {
	if !agentpolicy.CoversPath(capabilities, agentpolicy.CapabilityFilesWrite, filepath.Dir(destination)) {
		return agentwire.ReasonPathOutsideRight
	}
	return ""
}

// mountedReason refuse de remplacer un dossier qui est, ou contient, un point
// de montage : l'ancien dossier serait effacé à travers le montage (l'autre
// disque vidé), et au démarrage suivant le montage recouvrirait la copie. Le
// dossier est résolu avant la lecture de la table, qui ne connaît que les
// chemins réels. Une table illisible refuse aussi : sans elle, rien ne dit que
// le dossier est sûr. L'essai restaure à côté et ne passe pas ici.
func mountedReason(checks hostChecks, destination string) string {
	resolved, err := filepath.EvalSymlinks(destination)
	if err != nil {
		return agentwire.ReasonPathUnwritable
	}
	points, err := checks.mountPointsAtOrBelow(resolved)
	if err != nil {
		return agentwire.ReasonPathUnwritable
	}
	if len(points) > 0 {
		return agentwire.ReasonPathMounted
	}
	return ""
}

// restoreSession est le dépôt ouvert pour restaurer : restic, ses mots de passe
// (à masquer dans toute sortie) et le chemin choisi, une fois pour l'ordre.
type restoreSession struct {
	source     *resticSource
	binary     string
	repository restic.Repository
	secrets    []string
}

// restore mène l'ordre : le dépôt, le dossier de destination ouvert sous le
// droit, puis la copie à côté ou les parties du service. Les mots de passe
// sont masqués dans toute sortie.
func (s *resticSource) restore(ctx context.Context, job resticRestoreJob) ([]agentwire.OutputLine, error) {
	ctx, cancel := context.WithTimeout(ctx, resticRestoreTimeout)
	defer cancel()
	target := job.params.Target
	if id, isExternal := agentwire.ExternalDestinationOf(target); isExternal {
		if !s.claimExternal(id) {
			return nil, refuseWith(agentwire.ReasonBusy, errors.New("the repository is busy"))
		}
		defer s.releaseExternal(id)
	}
	files, secrets, err := s.prepareRepository(target)
	if err != nil {
		if isUntouched(err) {
			return nil, err
		}
		return nil, refuseWith(agentwire.ReasonPathUnwritable, err)
	}
	parent, err := openDestination(job.granted, filepath.Dir(job.destination), job.params.Mode == agentwire.RestoreModeReplace)
	if err != nil {
		return nil, err
	}
	defer parent.Close()

	choice := s.choosePathOf(ctx, target, false)
	s.logger.Info("restic path chosen", "target", target, "path", choice.Path, "reason", choice.Reason, "purpose", "restore")
	repository, release, err := s.repositoryFor(choice, target, files)
	if err != nil {
		return nil, failWith(agentwire.ReasonResticFailed, err)
	}
	defer release()
	session := restoreSession{source: s, binary: job.binary, repository: repository, secrets: secrets}
	if len(job.params.Parts) > 0 {
		return session.restoreParts(ctx, job, parent)
	}
	return session.restoreBeside(ctx, job, parent)
}

// restoreBeside met la copie d'un chemin à côté de l'original.
func (rs restoreSession) restoreBeside(ctx context.Context, job resticRestoreJob, parent *os.Root) ([]agentwire.OutputLine, error) {
	restored, cleanup, lines, err := rs.fetch(ctx, parent, job.params.Snapshot, job.params.Path)
	defer cleanup()
	if err != nil {
		return lines, err
	}
	// Dernier jugement avant d'écrire : rien n'existe à la destination.
	name := filepath.Base(job.destination)
	if _, err := parent.Lstat(name); err == nil {
		return lines, refuseWith(agentwire.ReasonPathExists, errors.New("the destination appeared"))
	}
	if err := parent.Rename(restored, name); err != nil {
		return lines, failWith(agentwire.ReasonPathUnwritable, err)
	}
	return append(lines, stdout("restored "+job.destination)), nil
}

// restoreParts restaure les parties d'un service l'une après l'autre ; la
// première qui échoue arrête l'ordre (le serveur arrête alors sa chaîne).
func (rs restoreSession) restoreParts(ctx context.Context, job resticRestoreJob, parent *os.Root) ([]agentwire.OutputLine, error) {
	var output []agentwire.OutputLine
	for index, part := range job.params.Parts {
		// Rien n'est encore écrit tant qu'on est à l'essai ou à la première partie.
		untouched := job.params.Trial || index == 0
		lines, err := rs.restorePart(ctx, job, parent, part, untouched)
		output = append(output, lines...)
		if err != nil {
			return output, err
		}
	}
	return output, nil
}

func (rs restoreSession) restorePart(ctx context.Context, job resticRestoreJob, parent *os.Root, part agentwire.RestorePart, untouched bool) ([]agentwire.OutputLine, error) {
	include := part.Path
	if part.Kind == agentwire.ResticPartFolder {
		include = job.destination
	}
	if err := rs.ensureRoom(ctx, filepath.Dir(job.destination), part.Snapshot, untouched); err != nil {
		return nil, err
	}
	restored, cleanup, lines, err := rs.fetch(ctx, parent, part.Snapshot, include)
	defer cleanup()
	if err != nil {
		return lines, err
	}
	if job.params.Trial {
		found, err := examine(parent, restored, part)
		return append(lines, found...), err
	}
	placed, err := place(parent, restored, job.destination, part, job.params.Mode)
	return append(lines, placed...), err
}

// ensureRoom refuse, avant d'écrire, ce que le disque ne peut pas recevoir : la
// taille de restauration de l'instantané (restic stats) contre la place libre
// sous le dossier qui le recevra (R-E3-20).
func (rs restoreSession) ensureRoom(ctx context.Context, below, snapshot string, untouched bool) error {
	command, err := restic.RestoreSizeSnapshot(rs.binary, rs.repository, snapshot)
	if err != nil {
		return failWith(agentwire.ReasonBadOrder, err)
	}
	var output limitedBuffer
	output.limit = maxStatsOutput
	code, runErr := rs.source.runner.run(ctx, command, &output, io.Discard)
	if runErr != nil || code != 0 || output.overflowed {
		return failWith(agentwire.ReasonResticFailed, fmt.Errorf("restic stats exited with code %d: %v", code, runErr))
	}
	size, err := restic.RestoreSize(output.Bytes())
	if err != nil {
		return failWith(agentwire.ReasonResticFailed, err)
	}
	free, err := fsx.FreeBytesUnder(below)
	if err != nil {
		return failWith(agentwire.ReasonPathUnwritable, err)
	}
	if size > free {
		cause := fmt.Errorf("%d bytes to restore, %d free under %s", size, free, below)
		if untouched {
			return refuseWith(agentwire.ReasonDiskFull, cause)
		}
		return failWith(agentwire.ReasonDiskFull, cause)
	}
	return nil
}

// fetch fait restaurer par restic le chemin d'un instantané dans un dossier
// temporaire voisin, et rend où le résultat est (relatif au dossier ouvert).
// cleanup efface le dossier temporaire et se rend toujours : l'appelant le
// diffère.
func (rs restoreSession) fetch(ctx context.Context, parent *os.Root, snapshot, include string) (string, func(), []agentwire.OutputLine, error) {
	tempName, temp, err := makeRestoreTemp(parent)
	if err != nil {
		return "", func() {}, nil, refuseWith(agentwire.ReasonPathUnwritable, err)
	}
	cleanup := func() {
		_ = temp.Close()
		_ = parent.RemoveAll(tempName)
	}
	command, err := restic.RestoreSnapshot(rs.binary, rs.repository, snapshot, restoreInheritedTarget, include)
	if err != nil {
		return "", cleanup, nil, failWith(agentwire.ReasonBadOrder, err)
	}
	command.Inherited = []*os.File{temp}
	tail := newLineTail(resticTailLines)
	code, runErr := rs.source.runner.run(ctx, command, io.Discard, tail.writer("stderr"))
	tail.flush()
	lines := redactLines(tail.lines(), rs.secrets, redactedSecret)
	if runErr != nil || code != 0 {
		return "", cleanup, lines, failWith(agentwire.ReasonRestoreFailed, fmt.Errorf("restic restore exited with code %d: %v", code, runErr))
	}
	restored := path.Join(tempName, restoreTargetBelowTemp, strings.TrimPrefix(include, "/"))
	if _, err := parent.Lstat(restored); err != nil {
		return "", cleanup, lines, failWith(agentwire.ReasonPathNotInSnapshot, errors.New("the path is not in the snapshot"))
	}
	return restored, cleanup, lines, nil
}

// place met la partie restaurée à sa place. Le dossier du service remplace
// l'ancien (déplacé d'abord, effacé seulement quand le nouveau est en place :
// l'instantané de sûreté du serveur couvre le reste) ; l'export d'une base est
// déposé dans ce dossier.
func place(parent *os.Root, restored, folder string, part agentwire.RestorePart, mode string) ([]agentwire.OutputLine, error) {
	name := filepath.Base(folder)
	info, err := parent.Lstat(name)
	if mode == agentwire.RestoreModeReplace && part.Kind == agentwire.ResticPartFolder {
		return placeAbsent(parent, restored, name, err)
	}
	if err != nil || !info.IsDir() {
		return nil, failWith(agentwire.ReasonServiceDirMissing, errors.New("the service folder is not a folder"))
	}
	if part.Kind == agentwire.ResticPartDatabase {
		file := path.Join(name, path.Base(part.Path))
		if err := parent.Rename(restored, file); err != nil {
			return nil, failWith(agentwire.ReasonPathUnwritable, err)
		}
		return []agentwire.OutputLine{stdout("restored database " + part.Name)}, nil
	}
	suffix, err := ident.New()
	if err != nil {
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	old := restoreOldPrefix + suffix
	if err := parent.Rename(name, old); err != nil {
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	if err := parent.Rename(restored, name); err != nil {
		// Le nouveau n'est pas venu : l'ancien reprend sa place.
		if back := parent.Rename(old, name); back != nil {
			return nil, failWith(agentwire.ReasonPathUnwritable, errors.Join(err, back))
		}
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	_ = parent.RemoveAll(old)
	return []agentwire.OutputLine{stdout("restored folder " + name)}, nil
}

// placeAbsent pose le dossier d'un service venu d'une machine perdue : rien ne
// doit être là (lstat de name en échec « absent ») ; sinon refusé, sans rien
// écrire, c'est la première partie.
func placeAbsent(parent *os.Root, restored, name string, lstat error) ([]agentwire.OutputLine, error) {
	if lstat == nil {
		return nil, refuseWith(agentwire.ReasonPathExists, errors.New("the service folder is already on this machine"))
	}
	if !errors.Is(lstat, fs.ErrNotExist) {
		return nil, refuseWith(agentwire.ReasonPathUnwritable, lstat)
	}
	if err := parent.Rename(restored, name); err != nil {
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	return []agentwire.OutputLine{stdout("restored folder " + name)}, nil
}

// examine dit ce que l'essai a retrouvé d'une partie restaurée : un dossier
// (fichiers et octets), un volume (octets), un export de base (octets et s'il
// est complet). Un export coupé fait échouer l'essai : c'est ce qu'il cherche.
func examine(parent *os.Root, restored string, part agentwire.RestorePart) ([]agentwire.OutputLine, error) {
	if part.Kind == agentwire.ResticPartFolder {
		files, size, err := measureFolder(parent, restored)
		if err != nil {
			return nil, failWith(agentwire.ReasonRestoreFailed, err)
		}
		return []agentwire.OutputLine{stdout(fmt.Sprintf("trial folder files=%d bytes=%d", files, size))}, nil
	}
	info, err := parent.Stat(restored)
	if err != nil {
		return nil, failWith(agentwire.ReasonRestoreFailed, err)
	}
	if part.Kind == agentwire.ResticPartVolume {
		return []agentwire.OutputLine{stdout(fmt.Sprintf("trial volume %s bytes=%d", part.Name, info.Size()))}, nil
	}
	verdict, err := exportVerdict(parent, restored, part.Path, info.Size())
	if err != nil {
		return nil, failWith(agentwire.ReasonRestoreFailed, err)
	}
	line := stdout(fmt.Sprintf("trial database %s bytes=%d complete=%s", part.Name, info.Size(), verdict))
	if verdict == exportIncomplete {
		return []agentwire.OutputLine{line}, failWith(agentwire.ReasonDumpFailed, errors.New("the export does not end with the line its tool writes"))
	}
	return []agentwire.OutputLine{line}, nil
}

// Ce que l'essai dit d'un export : fini, coupé, ou sans texte à lire (une
// archive de mongodump n'a pas de dernière ligne).
const (
	exportComplete   = "yes"
	exportIncomplete = "no"
	exportUnchecked  = "unchecked"
)

func exportVerdict(parent *os.Root, restored, exportPath string, size int64) (string, error) {
	if strings.HasSuffix(exportPath, ".archive") {
		return exportUnchecked, nil
	}
	if size == 0 {
		return exportIncomplete, nil
	}
	file, err := parent.Open(restored)
	if err != nil {
		return "", err
	}
	defer file.Close()
	tail := make([]byte, min(size, exportTailBytes))
	if _, err := file.ReadAt(tail, size-int64(len(tail))); err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if restic.IsExportComplete(string(tail)) {
		return exportComplete, nil
	}
	return exportIncomplete, nil
}

// measureFolder compte les fichiers et les octets d'un dossier restauré, sans
// suivre un lien.
func measureFolder(parent *os.Root, restored string) (files int, size int64, err error) {
	err = fs.WalkDir(parent.FS(), restored, func(_ string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || !entry.Type().IsRegular() {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		files++
		size += info.Size()
		return nil
	})
	return files, size, err
}

// makeRestoreTemp crée le dossier temporaire sous la racine ouverte (os.Root
// n'a pas de MkdirTemp) et l'ouvre : c'est ce descripteur que restic reçoit.
func makeRestoreTemp(parent *os.Root) (string, *os.File, error) {
	suffix, err := ident.New()
	if err != nil {
		return "", nil, err
	}
	name := restoreTempPrefix + suffix
	if err := parent.Mkdir(name, restoreTempMode); err != nil {
		return "", nil, err
	}
	temp, err := parent.Open(name)
	if err != nil {
		_ = parent.Remove(name)
		return "", nil, err
	}
	return name, temp, nil
}

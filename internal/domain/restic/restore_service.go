package restic

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

var (
	ErrRestoreNotService   = refusal.Invalid("restic.restore_not_service", "only the backup of a service restores in place or on trial")
	ErrRestoreNameMismatch = refusal.Invalid("restic.restore_name_mismatch", "restoring in place asks for the exact name of the service")
	ErrRestoreNotDeployed  = refusal.Conflict("restic.restore_not_deployed", "the service is not deployed on the machine: there is no folder to restore into")
	// Un passage sans identifiant de partie ne se restaure pas : « le dernier »
	// instantané serait celui de sûreté, pris juste avant.
	ErrRestoreNoSnapshot = refusal.Conflict("restic.restore_no_snapshot", "the last successful pass did not report the snapshot of each part: run a backup, then try again")
	ErrRestoreNoChain    = errors.New("restic restore in place: no chain configured")
	// Aucun passage réussi du service n'a fini avant la date demandée : il n'y a rien d'« avant » à retrouver.
	ErrRestoreNoPoint = refusal.Conflict("restic.restore_no_point", "no successful backup of this service finished before that moment")
)

// Lives est ce que la chaîne demande au service déployé : s'arrêter et repartir
// (le composant deploy, T06-12) ; dire s'il est sain (T09-16) ; être redéployé,
// sans variable posée (variables nil : celui que la restauration a posé reste) ni
// sauvegarde d'avant, à la place d'une machine perdue (R-E3-11) ; et dire
// d'avance si la machine qui prend la place pourra le redéployer (la règle du
// droit reste à deploy).
type Lives interface {
	Stop(ctx context.Context, serviceID string) (action.Run, error)
	Start(ctx context.Context, serviceID string) (action.Run, error)
	Health(ctx context.Context, serviceID string) (action.Run, error)
	Redeploy(ctx context.Context, serviceID string, variables map[string]string, label string, withoutBackup bool) (action.Run, error)
	JudgeRedeployOn(ctx context.Context, serviceID string, target machine.Status) error
}

// SetLives branche les gestes du service déployé que la restauration en place
// mène (arrêter, relancer) ; l'enchaînement vient de SetChain. Sans eux, la
// restauration en place ne peut pas partir.
func (s *Service) SetLives(lives Lives) { s.lives = lives }

// Le sujet d'une restauration en place dans gesture_steps : « restore:<sauvegarde>:
// <identifiant frais> ». Un sujet vit une seule exécution : l'enchaînement
// rappelé sous un sujet fini n'envoie rien.
const restoreSubjectPrefix = "restore:"

// RestoreInPlace restaure le dernier passage réussi d'un service par-dessus ce
// qui est sur sa machine (R-E3-9, niveau 3 : le nom du service tapé). Dans
// l'ordre de R-VIE-10 pour la restauration seule : arrêter le service,
// l'instantané de sûreté de l'état présent, restaurer, relancer, juger sa
// santé. Chaque maillon est une étape cochée ; un maillon en échec arrête la
// chaîne et l'instantané de sûreté est gardé. Le service reste arrêté si le
// maillon échoué précède « Service relancé », tel quel (relancé, malsain) si
// c'est la santé. Rend le sujet des étapes ; la chaîne se mène derrière la
// requête.
func (s *Service) RestoreInPlace(ctx context.Context, sourceID, id, typedName string) (string, error) {
	current, service, err := s.restorableService(ctx, sourceID, id, true)
	if err != nil {
		return "", err
	}
	if typedName != service.Name {
		return "", ErrRestoreNameMismatch
	}
	if s.chain == nil || s.lives == nil {
		return "", ErrRestoreNoChain
	}
	pass, err := s.lastPassOf(ctx, current)
	if err != nil {
		return "", err
	}
	params, err := s.restoreParams(ctx, current, service, agentwire.RestoreModeInPlace, pass)
	if err != nil {
		return "", err
	}
	stop, err := stopLink(service)
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("encode restore: %w", err)
	}
	if !s.claimRepo(current.repo()) {
		return "", ErrBackupRunning
	}
	subject, err := s.freshRestoreSubject(current)
	if err != nil {
		s.releaseRepo(current.repo())
		return "", err
	}
	s.auditRestore(ctx, current, params, "", subject)
	links := s.restoreLinks(current, service, encoded, stop)
	followCtx := audit.WithActor(s.lifetime, audit.ActorFrom(ctx))
	s.background.Add(1)
	go func() {
		defer s.background.Done()
		defer s.releaseRepo(current.repo())
		if err := s.chain.Chain(followCtx, subject, links); err != nil {
			s.logger.Warn("restore in place stopped", "backup_id", current.ID, "subject", subject, "error", err)
		} else {
			s.logger.Info("restore in place done", "backup_id", current.ID, "subject", subject)
		}
		s.changed()
	}()
	return subject, nil
}

// RestoreTrial restaure à côté le dernier passage réussi d'un service, dit ce
// qui a été retrouvé (dossiers, tailles, et si chaque export de base est
// complet), puis efface la copie (R-E3-20). Il ne touche ni au service ni à ses
// données ; la source le refuse, avec la raison, si la place libre ne suffit pas.
func (s *Service) RestoreTrial(ctx context.Context, sourceID, id string) (action.Run, error) {
	current, service, err := s.restorableService(ctx, sourceID, id, false)
	if err != nil {
		return action.Run{}, err
	}
	pass, err := s.lastPassOf(ctx, current)
	if err != nil {
		return action.Run{}, err
	}
	params, err := s.restoreParams(ctx, current, service, agentwire.RestoreModeBeside, pass)
	if err != nil {
		return action.Run{}, err
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		return action.Run{}, fmt.Errorf("encode restore: %w", err)
	}
	// Un seul passage restic à la fois par dépôt (R-E3-8).
	if !s.claimRepo(current.repo()) {
		return action.Run{}, ErrBackupRunning
	}
	run, err := s.send(ctx, current.SourceMachineID, agentwire.KindResticRestore, encoded, ErrSourceRestoreRightMissing)
	if err != nil {
		s.releaseRepo(current.repo())
		return action.Run{}, err
	}
	s.auditRestore(ctx, current, params, run.ID, "")
	s.background.Add(1)
	go func() {
		defer s.background.Done()
		defer s.releaseRepo(current.repo())
		if _, err := s.sender.Wait(s.lifetime, run.ID); err != nil && s.lifetime.Err() == nil {
			s.logger.Warn("restore trial not followed", "backup_id", current.ID, "run_id", run.ID, "error", err)
		}
	}()
	return run, nil
}

// RestoreSteps rend les étapes cochées d'une restauration en place de cette
// sauvegarde, seule ou dans un retour aux données d'avant (PrepareRestoreInPlace) ;
// ErrBackupNotFound pour un sujet qui n'est pas le sien.
func (s *Service) RestoreSteps(ctx context.Context, sourceID, id, subject string) ([]action.LinkStep, error) {
	if _, err := s.OwnedBackup(ctx, sourceID, id); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(subject, restoreSubjectPrefix+id+":") {
		return nil, ErrBackupNotFound
	}
	steps, err := s.store.ChainSteps(ctx, subject)
	if err != nil {
		return nil, fmt.Errorf("read restore steps: %w", err)
	}
	return steps, nil
}

// Ce que l'écran dit d'une restauration en place arrêtée (seule, ou dans un
// retour aux données d'avant), selon le maillon qui a échoué : une clé de
// catalogue. Le service reste tel que ce maillon l'a laissé.
const (
	RestoreNoteNothingChanged = "backup.restore_in_place_nothing_changed"
	RestoreNoteStopped        = "backup.restore_in_place_stopped"
	RestoreNoteSafetyKept     = "backup.restore_in_place_safety_kept"
	RestoreNoteUnhealthy      = "backup.restore_in_place_unhealthy"
	RestoreNoteVersionFailed  = "backup.restore_in_place_version_failed"
)

// RestoreNoteOf rend la clé de la phrase que l'écran dit quand la chaîne s'est
// arrêtée ; vide tant qu'elle va ou qu'elle est finie. Une santé mauvaise :
// le service est reparti mais n'est pas sain, laissé tel quel, l'instantané
// de sûreté gardé.
func RestoreNoteOf(steps []action.LinkStep) string {
	failed := slices.IndexFunc(steps, func(link action.LinkStep) bool { return link.State == step.StateFailed })
	if failed < 0 {
		return ""
	}
	switch steps[failed].Key {
	case step.RestoreStop:
		return RestoreNoteNothingChanged
	case step.RestoreSafety:
		return RestoreNoteStopped
	case step.RestoreHealth:
		return RestoreNoteUnhealthy
	case step.DeployFiles:
		// La version a échoué : le service est tel que le filet de toute montée
		// l'a laissé, pas forcément arrêté.
		return RestoreNoteVersionFailed
	}
	return RestoreNoteSafetyKept
}

// RestoreFinished dit si la chaîne n'ira pas plus loin : un maillon a échoué,
// ou le dernier est fait. L'écran cesse alors de relire ses étapes.
func RestoreFinished(steps []action.LinkStep) bool {
	if slices.ContainsFunc(steps, func(link action.LinkStep) bool { return link.State == step.StateFailed }) {
		return true
	}
	return len(steps) > 0 && steps[len(steps)-1].Key == step.RestoreHealth && steps[len(steps)-1].State == step.StateDone
}

// restorableService rend la sauvegarde d'un service de cette source, le
// service, et juge que la source tient restic.restore (judgeRestorable).
func (s *Service) restorableService(ctx context.Context, sourceID, id string, inPlace bool) (Backup, ServiceRef, error) {
	current, err := s.OwnedBackup(ctx, sourceID, id)
	if err != nil {
		return Backup{}, ServiceRef{}, err
	}
	service, err := s.judgeRestorable(ctx, current, inPlace)
	if err != nil {
		return Backup{}, ServiceRef{}, err
	}
	return current, service, nil
}

// judgeRestorable rend le service d'une sauvegarde de portée service, et juge
// que sa source tient restic.restore ; pour la restauration en place
// (inPlace), que son agent sait aussi juger la santé du service.
func (s *Service) judgeRestorable(ctx context.Context, current Backup, inPlace bool) (ServiceRef, error) {
	if current.Scope != agentwire.ResticScopeService {
		return ServiceRef{}, ErrRestoreNotService
	}
	service, err := s.store.ResticService(ctx, current.ServiceID)
	if errors.Is(err, ErrServiceNotFound) {
		return ServiceRef{}, ErrServiceUnknown
	}
	if err != nil {
		return ServiceRef{}, fmt.Errorf("get declared service: %w", err)
	}
	source, err := s.machines.Get(ctx, current.SourceMachineID)
	if err != nil {
		return ServiceRef{}, fmt.Errorf("get source machine: %w", err)
	}
	if _, err := judgeRestoreRight(source, action.OrderEnd(s.now())); err != nil {
		return ServiceRef{}, err
	}
	// R-B2-8 : jugé avant la chaîne, pas au maillon qui l'emploie — le service serait déjà arrêté.
	if !source.Agent.OrderKinds.Announces(string(agentwire.KindResticRestore), agentwire.ResticRestoreRevision) {
		return ServiceRef{}, action.ErrAgentOutdated
	}
	// Pas d'arrêt du service pour découvrir au dernier maillon que l'agent ne juge pas sa santé.
	if inPlace && !source.Agent.OrderKinds.Announces(string(agentwire.KindDockerHealth), 1) {
		return ServiceRef{}, action.ErrAgentOutdated
	}
	return service, nil
}

// lastPassOf rend le dernier passage réussi d'une sauvegarde, restaurable
// (lastRestorablePass).
func (s *Service) lastPassOf(ctx context.Context, current Backup) (RunRecord, error) {
	history, err := s.store.ListRecentResticRuns(ctx, recentRuns)
	if err != nil {
		return RunRecord{}, fmt.Errorf("list restic runs: %w", err)
	}
	return lastRestorablePass(history[current.ID])
}

// restoreParams compose l'ordre d'un service : chaque partie d'un passage
// réussi (lastRestorablePass), par l'identifiant complet de son instantané.
func (s *Service) restoreParams(ctx context.Context, current Backup, service ServiceRef, mode string, pass RunRecord) (agentwire.ResticRestoreParams, error) {
	target, err := repoTarget(current)
	if err != nil {
		return agentwire.ResticRestoreParams{}, err
	}
	if !isServiceFolder(service.Project) {
		return agentwire.ResticRestoreParams{}, ErrRestoreNotDeployed
	}
	parts, err := s.restorableParts(ctx, service, mode, pass)
	if err != nil {
		return agentwire.ResticRestoreParams{}, err
	}
	params := agentwire.ResticRestoreParams{Target: target, Mode: mode, Trial: mode == agentwire.RestoreModeBeside, Service: service.Project, Parts: parts}
	if params.Validate() != nil {
		return agentwire.ResticRestoreParams{}, ErrRestoreRequest
	}
	return params, nil
}

// restorableParts lit, dans un passage réussi, ce qui se restaure : le
// dossier, puis les exports des bases (qu'on dépose en place) et, à l'essai,
// les volumes. Une partie réussie sans identifiant (un passage d'avant ce
// champ) refuse tout : on ne restaure pas à moitié.
func (s *Service) restorableParts(ctx context.Context, service ServiceRef, mode string, record RunRecord) ([]agentwire.RestorePart, error) {
	content, err := s.serviceContent(ctx, service)
	if err != nil {
		return nil, err
	}
	var parts []agentwire.RestorePart
	for _, kind := range []string{agentwire.ResticPartFolder, agentwire.ResticPartDatabase, agentwire.ResticPartVolume} {
		for _, done := range record.Parts {
			if done.Kind != kind || done.State != agentwire.ResticPartOK {
				continue
			}
			part, wanted := restorePartOf(done, content, mode)
			if !wanted {
				continue
			}
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 || parts[0].Kind != agentwire.ResticPartFolder {
		return nil, ErrRestoreNoSnapshot
	}
	return parts, nil
}

// lastRestorablePass rend le dernier passage réussi (le plus récent d'abord) à
// condition que chacune de ses parties réussies dise son instantané, et que le
// dossier en soit : un passage d'avant ce champ ne se restaure pas à moitié, et
// « le dernier » instantané serait celui de sûreté, pris juste avant.
func lastRestorablePass(records []RunRecord) (RunRecord, error) {
	last := slices.IndexFunc(records, func(record RunRecord) bool { return record.State == StateSucceeded })
	if last < 0 {
		return RunRecord{}, ErrRestoreNoSnapshot
	}
	hasFolder := false
	for _, done := range records[last].Parts {
		if done.State != agentwire.ResticPartOK {
			continue
		}
		if done.SnapshotID == "" {
			return RunRecord{}, ErrRestoreNoSnapshot
		}
		hasFolder = hasFolder || done.Kind == agentwire.ResticPartFolder
	}
	if !hasFolder {
		return RunRecord{}, ErrRestoreNoSnapshot
	}
	return records[last], nil
}

// restoreBlockers dit ce qui ferme, pour ce service, l'essai et la
// restauration en place : la clé du refus, vide si rien. C'est ce que l'écran
// affiche à la place du geste grisé ; le serveur refuse de même, par les mêmes
// juges.
func restoreBlockers(records []RunRecord, service ServiceRef) (trial, inPlace string) {
	if _, err := lastRestorablePass(records); err != nil {
		key, _ := refusal.KeyOf(err)
		return key, key
	}
	if _, err := stopLink(service); err != nil {
		inPlace, _ = refusal.KeyOf(err)
	}
	return "", inPlace
}

// restorePartOf nomme la partie à restaurer : l'export d'une base porte le
// nom que son moteur lui donne dans l'instantané. Un volume ne se restaure pas
// en place ; une base dont le conteneur n'est plus là n'a plus de moteur connu.
func restorePartOf(done PartResult, content ServiceContent, mode string) (agentwire.RestorePart, bool) {
	part := agentwire.RestorePart{Kind: done.Kind, Name: done.Name, Snapshot: done.SnapshotID}
	switch done.Kind {
	case agentwire.ResticPartFolder:
		return part, true
	case agentwire.ResticPartVolume:
		part.Path = "/" + VolumeFileName(done.Name)
		return part, mode == agentwire.RestoreModeBeside
	}
	index := slices.IndexFunc(content.Databases, func(database Database) bool { return database.Container == done.Name })
	if index < 0 {
		return part, false
	}
	part.Path = "/" + DatabaseFileName(done.Name, content.Databases[index].Engine)
	return part, true
}

// stopLink rend le maillon qui arrête le service, nil s'il l'est déjà ; un
// service qui n'est pas déployé n'a rien où restaurer.
func stopLink(service ServiceRef) (*directory.Life, error) {
	life := directory.Life(service.Life)
	switch life {
	case directory.LifeRunning, directory.LifeFailed, directory.LifeRolledBack, directory.LifeAwaitingDecision:
		return &life, nil
	case directory.LifeStopped:
		return nil, nil
	}
	return nil, ErrRestoreNotDeployed
}

// restoreLinks : arrêter (si le service tourne), l'instantané de sûreté,
// restaurer, relancer, juger la santé (le juge de la fenêtre d'une montée,
// côté agent : docker.health). L'instantané est pris service arrêté, sans l'export des
// bases (un export se fait dans un conteneur qui tourne) : leurs fichiers de
// données sont dans le dossier du service.
func (s *Service) restoreLinks(current Backup, service ServiceRef, restoreParams json.RawMessage, stop *directory.Life) []action.Link {
	var links []action.Link
	if stop != nil {
		links = append(links, action.Link{
			Key: step.RestoreStop, Judge: succeeded,
			Send: func(ctx context.Context) (action.Run, error) { return s.lives.Stop(ctx, service.ID) },
		})
	}
	return append(links,
		s.safetyLink(current),
		s.dataLink(current, restoreParams),
		action.Link{
			Key: step.RestoreStart, Judge: succeeded,
			Send: func(ctx context.Context) (action.Run, error) { return s.lives.Start(ctx, service.ID) },
		},
		action.Link{
			Key: step.RestoreHealth, Judge: succeeded,
			Send: func(ctx context.Context) (action.Run, error) { return s.lives.Health(ctx, service.ID) },
		},
	)
}

// safetyLink : l'instantané de sûreté de l'état présent, sans l'export des
// bases ; un ordre que le serveur finit lui-même (expiré, non remis) se note
// sur la sauvegarde.
func (s *Service) safetyLink(current Backup) action.Link {
	return action.Link{
		Key: step.RestoreSafety,
		Send: func(ctx context.Context) (action.Run, error) {
			return s.startContent(ctx, current, true, current.ServiceID)
		},
		Judge: func(run action.Run) error {
			if isServerFinished(run) {
				s.noteServerFinished(s.lifetime, current, run, run)
			}
			return succeeded(run)
		},
	}
}

// dataLink : l'ordre qui remet les données d'un passage par-dessus le dossier.
func (s *Service) dataLink(current Backup, params json.RawMessage) action.Link {
	return action.Link{
		Key: step.RestoreData, Judge: succeeded,
		Send: func(ctx context.Context) (action.Run, error) {
			return s.sendForService(ctx, current.ServiceID, current.SourceMachineID, agentwire.KindResticRestore, params, ErrSourceRestoreRightMissing)
		},
	}
}

// succeeded juge l'issue d'un maillon : l'ordre a réussi, sinon la chaîne s'arrête.
func succeeded(run action.Run) error {
	if run.State == action.StateSucceeded {
		return nil
	}
	return fmt.Errorf("%w: %s %s", action.ErrLinkFailed, run.State, run.Reason)
}

func (s *Service) freshRestoreSubject(current Backup) (string, error) {
	return freshSubject(restoreSubjectPrefix + current.ID)
}

// auditRestore garde qui, quoi, quel mode et les instantanés exacts restaurés.
func (s *Service) auditRestore(ctx context.Context, current Backup, params agentwire.ResticRestoreParams, runID, subject string) {
	snapshots := make([]string, 0, len(params.Parts))
	for _, part := range params.Parts {
		snapshots = append(snapshots, part.Kind+":"+part.Snapshot)
	}
	mode := params.Mode
	if params.Trial {
		mode = "trial"
	}
	details := audit.Details{
		"source_machine_id": current.SourceMachineID, "service_id": current.ServiceID,
		"mode": mode, "snapshots": strings.Join(snapshots, ","),
	}
	if runID != "" {
		details["run_id"] = runID
	}
	if subject != "" {
		details["subject"] = subject
	}
	s.auditor.Record(ctx, audit.Event{Action: audit.ResticBackupRestore, ObjectID: current.ID, ObjectName: current.Name, Details: details})
}

// RestorePoint est la sauvegarde où un retour aux données d'avant reprend
// (R-VIE-10) : la ligne du plan qui l'a faite, et son passage.
type RestorePoint struct {
	Backup Backup
	Pass   RunRecord
}

// RestoreQuery demande la sauvegarde d'avant un déploiement : l'instant de sa
// demande et, si elle est connue, le run de sa sauvegarde d'avant.
type RestoreQuery struct {
	Before      time.Time
	BackupRunID string
}

// RestoreOutcome est la réponse à une RestoreQuery : le point, ou le refus
// qui dit pourquoi il n'y en a pas.
type RestoreOutcome struct {
	Point RestorePoint
	Err   error
}

// RestorePointBefore rend la sauvegarde d'un service où reprendre les données
// d'avant un déploiement : RestorePointsBefore pour une seule demande.
func (s *Service) RestorePointBefore(ctx context.Context, serviceID string, before time.Time, backupRunID string) (RestorePoint, error) {
	outcomes, err := s.RestorePointsBefore(ctx, serviceID, []RestoreQuery{{Before: before, BackupRunID: backupRunID}})
	if err != nil {
		return RestorePoint{}, err
	}
	return outcomes[0].Point, outcomes[0].Err
}

// RestorePointsBefore rend, pour chaque demande, la sauvegarde d'un service où
// reprendre les données d'avant un déploiement (R-SAUV-7), parmi toutes les
// lignes du service : le passage de la sauvegarde d'avant ce déploiement quand
// son run est connu (BackupRunID, le premier maillon de sa chaîne, T09-11),
// sinon le dernier passage réussi qui a fini au plus tard à cet instant (la
// demande du déploiement). Un passage qui ne se restaure pas
// (lastRestorablePass) refuse avec sa raison plutôt que de céder la place à
// un plus ancien : il ferait perdre plus de données sans le dire.
// ErrRestoreNoPoint si aucun passage n'a fini avant. Les sauvegardes et leur
// historique sont lus une fois pour toutes les demandes ; une erreur de
// lecture est celle de l'appel, un refus est celui d'une demande.
func (s *Service) RestorePointsBefore(ctx context.Context, serviceID string, queries []RestoreQuery) ([]RestoreOutcome, error) {
	backups, err := s.store.ListResticBackups(ctx)
	if err != nil {
		return nil, fmt.Errorf("list restic backups: %w", err)
	}
	history, err := s.store.ListRecentResticRuns(ctx, RunsKept)
	if err != nil {
		return nil, fmt.Errorf("list restic runs: %w", err)
	}
	outcomes := make([]RestoreOutcome, 0, len(queries))
	for _, query := range queries {
		point, err := restorePointIn(backups, history, serviceID, query)
		outcomes = append(outcomes, RestoreOutcome{Point: point, Err: err})
	}
	return outcomes, nil
}

// restorePointIn juge une demande sur les sauvegardes et l'historique déjà lus.
func restorePointIn(backups []Backup, history map[string][]RunRecord, serviceID string, query RestoreQuery) (RestorePoint, error) {
	var found RestorePoint
	var refused error
	for _, backup := range backups {
		if backup.ServiceID != serviceID || backup.Scope != agentwire.ResticScopeService {
			continue
		}
		// Le passage de la sauvegarde d'avant : celui-là, et lui seul. Il ne
		// dépend pas de l'horloge de l'agent qui a daté sa fin.
		if at := slices.IndexFunc(history[backup.ID], func(record RunRecord) bool { return query.BackupRunID != "" && record.RunID == query.BackupRunID }); at >= 0 {
			pass, err := lastRestorablePass(history[backup.ID][at : at+1])
			return RestorePoint{Backup: backup, Pass: pass}, err
		}
		earlier := slices.DeleteFunc(slices.Clone(history[backup.ID]), func(record RunRecord) bool {
			return record.FinishedAt.After(query.Before) || record.State != StateSucceeded
		})
		if len(earlier) == 0 {
			continue
		}
		pass, err := lastRestorablePass(earlier)
		if err != nil {
			refused = cmp.Or(refused, err)
			continue
		}
		if found.Backup.ID == "" || pass.FinishedAt.After(found.Pass.FinishedAt) {
			found = RestorePoint{Backup: backup, Pass: pass}
		}
	}
	if found.Backup.ID != "" {
		return found, nil
	}
	return RestorePoint{}, cmp.Or(refused, error(ErrRestoreNoPoint))
}

// InPlaceRestore est ce qu'une chaîne emprunte à la restauration en place :
// l'instantané de sûreté, puis les données. Release rend le dépôt, une fois
// la chaîne finie, quelle qu'en soit l'issue.
type InPlaceRestore struct {
	// Subject : le sujet de la chaîne, celui d'une restauration en place de
	// cette sauvegarde ; ses étapes se lisent par RestoreSteps.
	Subject string
	Safety  action.Link
	Data    action.Link
	Release func()
}

// PrepareRestoreInPlace juge qu'un passage se restaure en place (la source
// tient restic.restore et la santé, le service est déployé), réserve le dépôt
// (R-E3-8), tire le sujet de la chaîne, garde sous lui l'audit des instantanés
// restaurés, et rend les deux maillons. Tout se juge avant le premier maillon
// de l'appelant : un refus ne laisse pas un service arrêté (R-B2-8).
func (s *Service) PrepareRestoreInPlace(ctx context.Context, point RestorePoint) (InPlaceRestore, error) {
	service, err := s.judgeRestorable(ctx, point.Backup, true)
	if err != nil {
		return InPlaceRestore{}, err
	}
	params, err := s.restoreParams(ctx, point.Backup, service, agentwire.RestoreModeInPlace, point.Pass)
	if err != nil {
		return InPlaceRestore{}, err
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		return InPlaceRestore{}, fmt.Errorf("encode restore: %w", err)
	}
	subject, err := s.freshRestoreSubject(point.Backup)
	if err != nil {
		return InPlaceRestore{}, err
	}
	if !s.claimRepo(point.Backup.repo()) {
		return InPlaceRestore{}, ErrBackupRunning
	}
	s.auditRestore(ctx, point.Backup, params, "", subject)
	return InPlaceRestore{
		Subject: subject,
		Safety:  s.safetyLink(point.Backup),
		Data:    s.dataLink(point.Backup, encoded),
		Release: func() { s.releaseRepo(point.Backup.repo()) },
	}, nil
}

package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les refus d'une montée de version avec filet.
var (
	ErrRollbackUnavailable = refusal.Conflict("deploy.rollback_unavailable", "the agent cannot return to the previous version of a service by itself: update it first")
)

// UpdateState dit ce qu'une montée de version est devenue.
type UpdateState string

const (
	// L'agent juge encore la santé de la nouvelle version.
	UpdatePending UpdateState = "pending"
	// La nouvelle version tient.
	UpdateConfirmed UpdateState = "confirmed"
	// L'agent est revenu seul à la version d'avant, et elle va bien.
	UpdateRolledBack UpdateState = "rolled_back"
	// L'agent n'a pas pu revenir, ou la version d'avant ne va pas non plus.
	UpdateFailed UpdateState = "failed"
	// L'agent a refusé avant d'écrire : rien n'a bougé sur la machine.
	UpdateRefused UpdateState = "refused"
)

// ServiceUpdate est une montée de version telle que service_updates la garde
// (migration 039). La table n'est plus écrite (R-D2-8) : elle reste lisible une
// version, puis part avec un ticket à part ; la montée se lit dans les
// versions (VersionChangeOf).
type ServiceUpdate struct {
	RunID       string
	ServiceID   string
	MachineID   string
	UnitID      string
	UnitName    string
	FromVersion string
	ToVersion   string
	State       UpdateState
	Reason      string
	RequestedAt time.Time
	SettledAt   time.Time
}

// SettleUpdate clôt le redéploiement dont ce run est l'ordre, selon ce que
// l'agent a rapporté. Revenu à la version d'avant, ou revenu sans succès : la
// transaction du run a déjà clos la version tentée en échec et remis la
// déclaration entière à l'instantané de la version active (R-D2-4) ; il reste
// à le dire. Puis la montée de version, si la version du run en est une
// (VersionChangeOf) : refusée avant d'écrire, ou revenue sur un service sans
// version active (rien n'a été remis), l'annuaire reprend la version d'unité
// d'avant. Faux pour un run qui n'est pas une montée finie.
func (s *Service) SettleUpdate(ctx context.Context, run action.Run) (action.UpdateEnd, bool, error) {
	state, restores, isFinal := updateStateOf(run)
	if !isFinal {
		return action.UpdateEnd{}, false, nil
	}
	if WentBack(run) {
		restored, err := s.announceRestoredDeclaration(ctx, run)
		if err != nil {
			s.logger.Error("announce the restored declaration", "run_id", run.ID, "service_id", run.ServiceID, "error", err)
		}
		restores = err == nil && !restored
	}
	if restores {
		s.putImagesBack(ctx, run)
	}
	change, found, err := s.versionChangeOfRun(ctx, run)
	if err != nil || !found {
		return action.UpdateEnd{}, false, err
	}
	end := s.updateEnd(ctx, run.ServiceID, change)
	end.Confirmed, end.Failed = state == UpdateConfirmed, state == UpdateFailed
	end.Reverted = state == UpdateRolledBack || state == UpdateFailed
	return end, true, nil
}

// SettleLateUpdate clôt la montée dont le rapport arrive après la coupure du
// run : sa version est déjà en échec (timeout, ou expirée), la raison que
// l'agent rapporte s'y note une fois (Releases.NoteLateReport), un rapport
// rejoué ne refait rien. Contrairement à SettleUpdate, il ne remet pas la
// version d'avant dans l'annuaire : l'ordre est clos depuis longtemps, le
// serveur ne sait plus si la déclaration a été retouchée entre-temps (D2 §6).
func (s *Service) SettleLateUpdate(ctx context.Context, run action.Run, reason string) (action.UpdateEnd, bool, error) {
	if s.releases == nil {
		return action.UpdateEnd{}, false, nil
	}
	noted, err := s.releases.NoteLateReport(ctx, run.ID, reason)
	if err != nil || !noted {
		return action.UpdateEnd{}, false, err
	}
	change, found, err := s.versionChangeOfRun(ctx, run)
	if err != nil || !found {
		return action.UpdateEnd{}, false, err
	}
	end := s.updateEnd(ctx, run.ServiceID, change)
	end.Failed, end.Reverted, end.Late = reason == agentwire.ReasonRollbackFailed, true, true
	return end, true, nil
}

// putImagesBack remet toutes les images que la version de ce run a changées
// (ImagesBefore), pas seulement celle d'une montée à une seule unité. Une unité
// retirée entre-temps n'a rien à reprendre ; une lecture ratée se dit au journal.
func (s *Service) putImagesBack(ctx context.Context, run action.Run) {
	if s.releases == nil {
		return
	}
	releases, err := s.releases.ListServiceReleases(ctx, run.ServiceID)
	if err != nil {
		s.logger.Error("read releases to put the images back", "run_id", run.ID, "service_id", run.ServiceID, "error", err)
		return
	}
	index := slices.IndexFunc(releases, func(release Release) bool { return release.RunID == run.ID })
	if index < 0 {
		return
	}
	images, err := ImagesBefore(releases, releases[index])
	if err != nil {
		s.logger.Error("read the images to put back", "run_id", run.ID, "service_id", run.ServiceID, "error", err)
		return
	}
	for _, image := range images {
		if err := s.declarations.SetUnitImage(ctx, image.UnitID, image.Version, image.Digest); err != nil {
			s.logger.Warn("put the unit image back", "unit_id", image.UnitID, "version", image.Version, "error", err)
		}
	}
}

// versionChangeOfRun lit la version de ce run et celle qui tournait avant
// elle, et rend la montée qu'elle porte ; faux si le run n'a pas de version
// (purgée, ou sans lecteur de versions) ou si elle n'est pas une montée.
func (s *Service) versionChangeOfRun(ctx context.Context, run action.Run) (VersionChange, bool, error) {
	if s.releases == nil {
		return VersionChange{}, false, nil
	}
	releases, err := s.releases.ListServiceReleases(ctx, run.ServiceID)
	if err != nil {
		return VersionChange{}, false, fmt.Errorf("read releases: %w", err)
	}
	index := slices.IndexFunc(releases, func(release Release) bool { return release.RunID == run.ID })
	if index < 0 {
		return VersionChange{}, false, nil
	}
	return changeOfRelease(releases, releases[index])
}

// updateEnd remplit ce qu'action lit d'une montée : le service, son nom, et
// les versions d'avant et d'après.
func (s *Service) updateEnd(ctx context.Context, serviceID string, change VersionChange) action.UpdateEnd {
	end := action.UpdateEnd{ServiceID: serviceID, UnitName: change.UnitName, FromVersion: change.FromVersion, ToVersion: change.ToVersion}
	if service, err := s.services.GetDeclaredService(ctx, serviceID); err == nil {
		end.ServiceName = service.Name
	}
	return end
}

// updateStateOf traduit un run docker.update fini en état de montée ; restores dit
// si la version d'unité d'avant revient dans l'annuaire : un refus avant
// écriture. Un retour reprend l'instantané actif, ou, sans version active,
// la version d'unité (SettleUpdate). Faux pour un run qui
// n'a pas fini, ou qui n'est pas docker.update. Le run se lit par ReleaseStateOf,
// seule table run -> version ; une montée distingue en plus l'agent revenu.
func updateStateOf(run action.Run) (state UpdateState, restores, isFinal bool) {
	if run.Kind != agentwire.KindDockerUpdate {
		return "", false, false
	}
	release, settles := ReleaseStateOf(run)
	switch {
	case !settles:
		return "", false, false
	case release == ReleaseActive:
		return UpdateConfirmed, false, true
	case release == ReleaseRefused:
		return UpdateRefused, true, true
	case run.Reason == agentwire.ReasonRolledBackVersion:
		return UpdateRolledBack, false, true
	case run.Reason == agentwire.ReasonRollbackFailed:
		return UpdateFailed, false, true
	}
	return "", false, false
}

// RollBack demande à l'agent de revenir tout de suite à la version d'avant
// d'un service dont la montée est dans sa fenêtre de santé : le veto du
// serveur, quand une sonde liée au service échoue pendant la fenêtre. L'agent
// refuse (no_pending_update) hors fenêtre.
func (s *Service) RollBack(ctx context.Context, serviceID string) (action.Run, error) {
	return s.rollBackFor(ctx, serviceID, nil)
}

// rollBackFor est RollBack, l'audit de l'ordre portant en plus ces détails
// (la cause d'un veto).
func (s *Service) rollBackFor(ctx context.Context, serviceID string, details audit.Details) (action.Run, error) {
	service, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return action.Run{}, err
	}
	params, err := jsonOf(agentwire.DockerRollbackParams{Project: service.ComposeProject})
	if err != nil {
		return action.Run{}, err
	}
	return s.sender.SendForService(ctx, action.ServiceOrder{
		MachineID: service.MachineID, ServiceID: serviceID, Kind: agentwire.KindDockerRollback, Params: params, AuditDetails: details,
	})
}

// ProbeFailed est le veto du serveur (R-VIE-3) : une sonde liée à un service
// vient de passer « Hors ligne ». Si le dernier ordre du service est un
// docker.update encore ouvert, avec son filet, et qu'aucun veto n'est parti
// pour sa fenêtre, RollBack l'envoie. Sinon rien : une sonde libre, une
// fenêtre close, un premier déploiement. L'ordre part sous l'acteur
// « probes » ; une erreur se dit au journal, l'essai de la sonde est écrit.
func (s *Service) ProbeFailed(ctx context.Context, failed probe.Probe) {
	if failed.ServiceID == "" {
		return
	}
	// Deux sondes du même service peuvent tomber dans deux rapports à la
	// fois : un seul veto par fenêtre.
	s.vetoing.Lock()
	defer s.vetoing.Unlock()
	update, inWindow, err := s.openWindow(ctx, failed.ServiceID)
	if err != nil || !inWindow {
		s.logOnVetoError(err, failed)
		return
	}
	veto, hasVeto, err := s.runs.LastServiceRun(ctx, failed.ServiceID, []agentwire.Kind{agentwire.KindDockerRollback})
	if err != nil || (hasVeto && vetoOfWindow(update, veto)) {
		s.logOnVetoError(err, failed)
		return
	}
	moved, err := s.releaseMovesTarget(ctx, update, failed)
	if err != nil {
		s.logOnVetoError(err, failed)
	}
	if moved && s.probes != nil {
		s.pauseMovedProbe(ctx, failed, update)
		return
	}
	cause := audit.Details{"probe_id": failed.ID, "probe_machine_id": failed.MachineID}
	run, err := s.rollBackFor(audit.WithActor(ctx, audit.Rule("probes")), failed.ServiceID, cause)
	if err != nil {
		s.logOnVetoError(err, failed)
		return
	}
	s.logger.Info("probe veto sent", "probe_id", failed.ID, "service_id", failed.ServiceID, "run_id", run.ID, "update_run_id", update.ID)
}

// releaseMovesTarget dit si la version de la fenêtre change la cible de la
// sonde : elle vise un port que la version active publie et que la nouvelle ne
// publie plus. Sa panne vient alors de la version, pas du service (ARB-85).
// Faux sans version active (un premier déploiement) ou si la cible ne se lit pas.
func (s *Service) releaseMovesTarget(ctx context.Context, update action.Run, failed probe.Probe) (bool, error) {
	address, err := probe.ParseTarget(failed.Kind, failed.Target)
	if err != nil {
		return false, nil
	}
	port, err := strconv.Atoi(address.Port)
	if err != nil {
		return false, nil
	}
	releases, err := s.releases.ListServiceReleases(ctx, failed.ServiceID)
	if err != nil {
		return false, err
	}
	var active, pending *Release
	for index := range releases {
		switch {
		case releases[index].RunID == update.ID:
			pending = &releases[index]
		case releases[index].State == ReleaseActive:
			active = &releases[index]
		}
	}
	if active == nil || pending == nil {
		return false, nil
	}
	before, err := DefinitionOf(active.Snapshot)
	if err != nil {
		return false, err
	}
	after, err := DefinitionOf(pending.Snapshot)
	if err != nil {
		return false, err
	}
	return slices.Contains(before.DeclaredHostPorts(), port) && !slices.Contains(after.DeclaredHostPorts(), port), nil
}

// pauseMovedProbe met la sonde en pause sous l'acteur « probes » ; une erreur
// se dit au journal.
func (s *Service) pauseMovedProbe(ctx context.Context, failed probe.Probe, update action.Run) {
	if err := s.probes.PauseForTargetChange(audit.WithActor(ctx, audit.Rule("probes")), failed.ID); err != nil {
		s.logOnVetoError(err, failed)
		return
	}
	s.logger.Info("probe paused, the release changes its target", "probe_id", failed.ID, "service_id", failed.ServiceID, "update_run_id", update.ID)
}

// openWindow rend le docker.update du service dont l'agent juge peut-être
// encore la santé : le dernier ordre qui écrit son dossier, pas fini, parti
// avec un filet.
func (s *Service) openWindow(ctx context.Context, serviceID string) (action.Run, bool, error) {
	last, found, err := s.runs.LastServiceRun(ctx, serviceID, DeploymentKinds())
	if err != nil || !found || last.Kind != agentwire.KindDockerUpdate || last.State.IsFinished() {
		return action.Run{}, false, err
	}
	var params agentwire.DockerParams
	if err := json.Unmarshal(last.Params, &params); err != nil {
		return action.Run{}, false, fmt.Errorf("decode update params: %w", err)
	}
	return last, params.Rollback != nil, nil
}

func (s *Service) logOnVetoError(err error, failed probe.Probe) {
	if err != nil {
		s.logger.Warn("probe veto", "probe_id", failed.ID, "service_id", failed.ServiceID, "error", err)
	}
}

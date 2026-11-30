package restic

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// BrowseWait : combien de temps l'écran attend la cible. Une cible qui ne
// répond pas dans ce délai est dite injoignable ; l'ordre, lui, expire seul.
const BrowseWait = 45 * time.Second

var (
	// La cible n'a pas restic.browse : l'écran propose de la ré-enrôler.
	ErrTargetBrowseRightMissing = refusal.Conflict("restic.target_browse_right_missing", "the agent of the target may not browse repositories: re-enroll it with restic.browse")
	ErrTargetBrowseUnavailable  = refusal.Conflict("restic.target_browse_unavailable", "the agent of the target holds restic.browse but cannot exercise it on this machine")
	ErrBrowseRequest            = refusal.Invalid("restic.browse_request", "the snapshot or the folder is outside its form")
	ErrBrowseRepoEmpty          = refusal.Conflict("restic.browse_repo_empty", "the repository has no snapshot yet")
	ErrBrowseTimeout            = refusal.Conflict("restic.browse_timeout", "the target did not answer in time")
	ErrBrowseFailed             = refusal.Conflict("restic.browse_failed", "the target could not read the repository")
)

// BrowseRequest : ce qu'on lit. Snapshot vide, la liste des instantanés ; sinon
// le contenu du dossier Path de cet instantané.
type BrowseRequest struct {
	Snapshot string
	Path     string
}

// browseSlot attend le résultat d'un ordre de parcours.
type browseSlot struct {
	machineID string
	done      chan struct{}
	once      sync.Once
	result    agentwire.ActionResult
}

// sendBrowse envoie l'ordre et ouvre son créneau sans qu'un résultat puisse
// passer entre les deux : le verrou est tenu du départ de l'ordre à
// l'enregistrement du créneau, et deliverBrowse le prend avant de chercher. Une
// cible qui répond plus vite que la fin de l'envoi attend donc ce verrou.
func (s *Service) sendBrowse(ctx context.Context, machineID string, params []byte, secret agentwire.ResticBrowseSecret) (action.Run, *browseSlot, error) {
	s.browseMu.Lock()
	defer s.browseMu.Unlock()
	run, err := s.sendSecret(ctx, machineID, agentwire.KindResticBrowse, params, secret, ErrTargetBrowseRightMissing)
	if err != nil {
		return action.Run{}, nil, err
	}
	if s.browses == nil {
		s.browses = map[string]*browseSlot{}
	}
	slot := &browseSlot{machineID: machineID, done: make(chan struct{})}
	s.browses[run.ID] = slot
	return run, slot, nil
}

func (s *Service) dropBrowseSlot(runID string) {
	s.browseMu.Lock()
	delete(s.browses, runID)
	s.browseMu.Unlock()
}

// deliverBrowse donne un résultat fini à l'écran qui l'attend. Rend vrai si le
// résultat est celui d'un parcours. Seule la machine à qui l'ordre est parti
// peut le livrer : celui d'une autre est jeté et compté (R-E3-16), et ne tombe
// pas non plus dans les autres suivis. Les noms ne sont gardés nulle part : ni
// base, ni journal, seulement ce créneau, le temps de la requête.
func (s *Service) deliverBrowse(machineID string, result agentwire.ActionResult) bool {
	s.browseMu.Lock()
	slot, found := s.browses[result.RunID]
	s.browseMu.Unlock()
	if !found {
		return false
	}
	if slot.machineID != machineID {
		s.logger.Warn("restic browse result from another machine dropped", "run_id", result.RunID, "reporter", machineID, "target", slot.machineID)
		return true
	}
	if agentState(result.State) != StateRunning {
		slot.once.Do(func() {
			slot.result = result
			close(slot.done)
		})
	}
	return true
}

// Browse fait lire à la cible le dépôt de la sauvegarde, pour l'explorateur.
// La requête attend la réponse de la cible : rien n'est gardé, le rapport est
// rejugé contre ses bornes. Lire ne demande pas le dépôt : une sauvegarde ou une
// rétention en cours n'empêche pas de parcourir.
func (s *Service) Browse(ctx context.Context, sourceID, id string, request BrowseRequest) (agentwire.ResticBrowseReport, error) {
	current, err := s.OwnedBackup(ctx, sourceID, id)
	if err != nil {
		return agentwire.ResticBrowseReport{}, err
	}
	user, err := agentwire.ResticUserFor(current.SourceMachineID)
	if err != nil {
		return agentwire.ResticBrowseReport{}, ErrSourceUnknown
	}
	params := agentwire.ResticBrowseParams{User: user, Snapshot: request.Snapshot, Path: request.Path}
	if params.Validate() != nil {
		return agentwire.ResticBrowseReport{}, ErrBrowseRequest
	}
	link, err := s.store.GetResticLink(ctx, current.SourceMachineID, current.TargetMachineID)
	if err != nil {
		return agentwire.ResticBrowseReport{}, fmt.Errorf("get restic link: %w", err)
	}
	if link.Secrets.isLost() {
		return agentwire.ResticBrowseReport{}, ErrLinkSecretLost
	}
	target, err := s.machines.Get(ctx, link.TargetMachineID)
	if err != nil {
		return agentwire.ResticBrowseReport{}, fmt.Errorf("get target machine: %w", err)
	}
	if err := judgeBrowseRight(target, action.OrderEnd(s.now())); err != nil {
		return agentwire.ResticBrowseReport{}, err
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		return agentwire.ResticBrowseReport{}, fmt.Errorf("encode browse: %w", err)
	}
	run, slot, err := s.sendBrowse(ctx, link.TargetMachineID, encoded, agentwire.ResticBrowseSecret{RepoPassword: link.Secrets.Repo})
	if err != nil {
		return agentwire.ResticBrowseReport{}, err
	}
	defer s.dropBrowseSlot(run.ID)
	s.auditBrowse(ctx, current, request, run)
	return s.awaitBrowse(ctx, run, slot)
}

func (s *Service) auditBrowse(ctx context.Context, current Backup, request BrowseRequest, run action.Run) {
	details := audit.Details{"run_id": run.ID, "target_machine_id": current.TargetMachineID}
	if request.Snapshot != "" {
		details["snapshot"] = request.Snapshot
		details["path"] = request.Path
	}
	s.auditor.Record(ctx, audit.Event{
		Action: audit.ResticBackupBrowse, ObjectID: current.ID, ObjectName: current.Name, Details: details,
	})
}

func (s *Service) awaitBrowse(ctx context.Context, run action.Run, slot *browseSlot) (agentwire.ResticBrowseReport, error) {
	waitCtx, cancel := context.WithTimeout(ctx, BrowseWait)
	defer cancel()
	finished := make(chan action.Run, 1)
	go func() {
		if done, err := s.sender.Wait(waitCtx, run.ID); err == nil {
			finished <- done
		}
	}()
	for {
		select {
		case <-slot.done:
			return browseOutcome(slot.result, slot.machineID)
		case done := <-finished:
			// Fini sans résultat à lire : refusé, expiré, non livré. Un succès
			// laisse le résultat arriver.
			if done.State != action.StateSucceeded {
				return agentwire.ResticBrowseReport{}, browseRefusal(runReason(done.State, done.Reason), slot.machineID)
			}
		case <-waitCtx.Done():
			return agentwire.ResticBrowseReport{}, ErrBrowseTimeout
		}
	}
}

func browseOutcome(result agentwire.ActionResult, machineID string) (agentwire.ResticBrowseReport, error) {
	if agentState(result.State) != StateSucceeded {
		return agentwire.ResticBrowseReport{}, browseRefusal(agentReason(result.Reason), machineID)
	}
	if result.Browse == nil {
		return agentwire.ResticBrowseReport{}, ErrBrowseFailed
	}
	report := withoutRefusedNames(*result.Browse)
	if report.Validate() != nil {
		return agentwire.ResticBrowseReport{}, ErrBrowseFailed
	}
	return report, nil
}

// withoutRefusedNames retire les entrées dont le nom est refusé et les compte :
// un seul nom mauvais ne fait pas échouer tout le parcours. La liste d'origine
// n'est pas touchée.
func withoutRefusedNames(report agentwire.ResticBrowseReport) agentwire.ResticBrowseReport {
	kept := make([]agentwire.BrowseEntry, 0, len(report.Entries))
	for _, entry := range report.Entries {
		if agentwire.IsBrowseName(entry.Name) {
			kept = append(kept, entry)
		}
	}
	report.Rejected = len(report.Entries) - len(kept)
	if len(kept) == 0 {
		kept = nil
	}
	report.Entries = kept
	return report
}

// browseRefusal dit le refus de la cible machineID pour la raison de l'ordre.
func browseRefusal(reason, machineID string) error {
	switch reason {
	case agentwire.ReasonRepoEmpty:
		return ErrBrowseRepoEmpty
	case agentwire.RightMissing(agentpolicy.CapabilityResticBrowse), agentwire.RightMissing(agentpolicy.CapabilityResticTarget):
		right, _ := agentwire.RightOfReason(reason)
		return refusal.Missing(ErrTargetBrowseRightMissing, right, machineID)
	case action.ReasonTimeout, action.ReasonUndelivered, agentwire.ReasonExpired:
		return ErrBrowseTimeout
	}
	return ErrBrowseFailed
}

// judgeBrowseRight : la cible tient restic.browse jusqu'à at et sait
// l'exercer.
func judgeBrowseRight(target machine.Status, at time.Time) error {
	switch target.Agent.Fit(agentpolicy.CapabilityResticBrowse, "", at).State {
	case agentpolicy.FitOK, agentpolicy.FitUnknown:
		return nil
	case agentpolicy.FitUnavailable:
		return ErrTargetBrowseUnavailable
	}
	return refusal.Missing(ErrTargetBrowseRightMissing, agentpolicy.CapabilityResticBrowse, target.ID)
}

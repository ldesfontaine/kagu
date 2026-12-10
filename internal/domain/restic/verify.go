package restic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const (
	// Une vérification réussie tient une semaine : la nuit suivante n'en
	// relance pas. Une vérification ratée est rejouée dès la nuit d'après.
	verifyEvery      = 7 * 24 * time.Hour
	verifyRetryAfter = 20 * time.Hour
	// Un test de restauration plus vieux que ceci est périmé (alerte).
	VerifyStaleAfter = 14 * 24 * time.Hour
)

var (
	// La cible n'a pas restic.verify : l'écran propose de la ré-enrôler.
	ErrTargetVerifyRightMissing = refusal.Conflict("restic.target_verify_right_missing", "the agent of the target may not verify repositories: re-enroll it with restic.verify")
	ErrTargetVerifyUnavailable  = refusal.Conflict("restic.target_verify_unavailable", "the agent of the target holds restic.verify but cannot exercise it on this machine")
)

// verifyDue : jamais vérifié, ou la dernière réussite a plus d'une semaine, ou
// le dernier essai a échoué depuis plus de vingt heures.
func verifyDue(now time.Time, verify VerifyOutcome) bool {
	age := now.Sub(verify.At)
	switch {
	case verify.At.IsZero():
		return true
	case verify.State == StateSent:
		// Un ordre jamais conclu (serveur arrêté pendant l'attente) est rejoué.
		return age > runWaitLimit
	case verify.State == StateSucceeded:
		return age > verifyEvery
	}
	return age > verifyRetryAfter
}

// VerifyNow vérifie le dépôt de la sauvegarde tout de suite et rend l'ordre ;
// la cible rapporte ses comptes par son signal. Un dépôt qui reçoit déjà une
// sauvegarde, une rétention ou une vérification refuse.
func (s *Service) VerifyNow(ctx context.Context, sourceID, id string) (action.Run, error) {
	current, err := s.OwnedBackup(ctx, sourceID, id)
	if err != nil {
		return action.Run{}, err
	}
	if current.DestinationID != "" {
		return s.verifyExternalNow(ctx, current)
	}
	if !s.claimRepo(current.repo()) {
		return action.Run{}, ErrBackupRunning
	}
	link, run, err := s.startVerify(ctx, current.repo())
	if err != nil {
		s.releaseRepo(current.repo())
		return action.Run{}, err
	}
	s.auditVerify(ctx, current, run)
	followCtx := audit.WithActor(s.lifetime, audit.ActorFrom(ctx))
	s.background.Add(1)
	go func() {
		defer s.background.Done()
		defer s.releaseRepo(current.repo())
		s.followVerify(followCtx, link.TargetMachineID, run, s.linkVerifyOwner)
	}()
	return run, nil
}

func (s *Service) auditVerify(ctx context.Context, current Backup, run action.Run) {
	s.auditor.Record(ctx, audit.Event{
		Action: audit.ResticBackupVerify, ObjectID: current.ID, ObjectName: current.Name, Details: backupRunDetails(current, run),
	})
}

// verifyAfterNight vérifie, un dépôt après l'autre, ceux dont la vérification
// est due. Une cible sans le droit est passée : l'alerte « test de
// restauration périmé » dit pourquoi et le geste à faire.
func (s *Service) verifyAfterNight(ctx context.Context) {
	s.verifyExternalAfterNight(ctx)
	links, err := s.store.ListResticLinks(ctx)
	if err != nil {
		s.logger.Error("list restic links", "error", err)
		return
	}
	for _, link := range links {
		if ctx.Err() != nil {
			return
		}
		if !verifyDue(s.now(), link.Verify) || !s.claimRepo(link.repo()) {
			continue
		}
		s.verifyClaimed(ctx, link)
		s.releaseRepo(link.repo())
	}
}

func (s *Service) verifyClaimed(ctx context.Context, link Link) {
	link, run, err := s.startVerify(ctx, link.repo())
	if err != nil {
		s.logVerifyNotSent(err, "source", link.SourceMachineID, "target", link.TargetMachineID)
		return
	}
	s.followVerify(ctx, link.TargetMachineID, run, s.linkVerifyOwner)
}

// logVerifyNotSent journalise une vérification qui n'est pas partie : un refus
// du domaine est un fait (le droit manque, le dépôt est pris), le reste un
// avertissement.
func (s *Service) logVerifyNotSent(err error, attrs ...any) {
	if refused, ok := refusal.KeyOf(err); ok && !errors.Is(err, ErrBackupRunning) {
		s.logger.Info("restic verification skipped", append(attrs, "reason", refused)...)
		return
	}
	s.logger.Warn("restic verification not sent", append(attrs, "error", err)...)
}

// startVerify envoie restic.verify à la cible, avec le mot de passe du dépôt
// dans le secret de l'ordre, et note la tentative. Le dépôt est réservé par
// l'appelant.
func (s *Service) startVerify(ctx context.Context, key repoKey) (Link, action.Run, error) {
	link, err := s.store.GetResticLink(ctx, key.source, key.target)
	if err != nil {
		return Link{}, action.Run{}, fmt.Errorf("get restic link: %w", err)
	}
	if link.Secrets.isLost() {
		return link, action.Run{}, ErrLinkSecretLost
	}
	target, err := s.machines.Get(ctx, link.TargetMachineID)
	if err != nil {
		return link, action.Run{}, fmt.Errorf("get target machine: %w", err)
	}
	if err := judgeVerifyRight(target, action.OrderEnd(s.now())); err != nil {
		return link, action.Run{}, err
	}
	user, err := agentwire.ResticUserFor(link.SourceMachineID)
	if err != nil {
		return link, action.Run{}, ErrSourceUnknown
	}
	params, err := json.Marshal(agentwire.ResticVerifyParams{User: user})
	if err != nil {
		return link, action.Run{}, fmt.Errorf("encode verify: %w", err)
	}
	order, err := secretOrder(link.TargetMachineID, agentwire.KindResticVerify, params, agentwire.ResticVerifySecret{RepoPassword: link.Secrets.Repo})
	if err != nil {
		return link, action.Run{}, err
	}
	sent := link.Verify
	run, err := s.sendNoted(ctx, order, ErrTargetVerifyRightMissing, orderNote{
		sent: func(ctx context.Context, run action.Run) error {
			sent = VerifyOutcome{RunID: run.ID, State: StateSent, At: s.now(), SuccessAt: link.Verify.SuccessAt}
			return s.store.NoteResticVerify(ctx, link.ID, sent)
		},
		lost: func(ctx context.Context, run action.Run) {
			s.noteVerifyUnanswered(ctx, link.TargetMachineID, run, s.linkVerifyOwner)
		},
	})
	if err != nil {
		return link, action.Run{}, err
	}
	link.Verify = sent
	s.logger.Info("restic verification sent", "run_id", run.ID, "source", link.SourceMachineID, "target", link.TargetMachineID)
	s.changed()
	return link, run, nil
}

// judgeVerifyRight : la cible tient restic.verify jusqu'à at et sait
// l'exercer.
func judgeVerifyRight(target machine.Status, at time.Time) error {
	switch target.Agent.Fit(agentpolicy.CapabilityResticVerify, "", at).State {
	case agentpolicy.FitOK, agentpolicy.FitUnknown:
		return nil
	case agentpolicy.FitUnavailable:
		return ErrTargetVerifyUnavailable
	}
	return refusal.Missing(ErrTargetVerifyRightMissing, agentpolicy.CapabilityResticVerify, target.ID)
}

// verifyOwner retrouve, par le run d'une vérification, le dépôt qu'elle
// vérifie : sa dernière vérification, et de quoi la remplacer. La cible et la
// destination externe ne diffèrent que par là : le suivi d'un ordre est le même.
type verifyOwner func(ctx context.Context, machineID, runID string) (previous VerifyOutcome, note func(VerifyOutcome), err error)

func (s *Service) linkVerifyOwner(ctx context.Context, machineID, runID string) (VerifyOutcome, func(VerifyOutcome), error) {
	link, err := s.store.FindResticLinkByVerifyRun(ctx, machineID, runID)
	if err != nil {
		return VerifyOutcome{}, nil, err
	}
	return link.Verify, func(outcome VerifyOutcome) { s.noteVerify(ctx, link, outcome) }, nil
}

func (s *Service) externalVerifyOwner(ctx context.Context, machineID, runID string) (VerifyOutcome, func(VerifyOutcome), error) {
	source, err := s.store.FindExternalSourceByVerifyRun(ctx, machineID, runID)
	if err != nil {
		return VerifyOutcome{}, nil, err
	}
	return source.Verify, func(outcome VerifyOutcome) { s.noteExternalVerify(ctx, source, outcome) }, nil
}

// followVerify attend la fin de l'ordre, reçu par machineID. Les comptes
// arrivent par le signal de cette machine (RecordResults) ; un ordre fini sans
// réponse de l'agent (expiré, non livré, délai dépassé) se note ici.
func (s *Service) followVerify(ctx context.Context, machineID string, run action.Run, owner verifyOwner) {
	waitCtx, cancel := context.WithTimeout(ctx, runWaitLimit)
	defer cancel()
	finished, err := s.sender.Wait(waitCtx, run.ID)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("restic verification not followed", "run_id", run.ID, "error", err)
		}
		return
	}
	if isServerFinished(finished) {
		s.noteVerifyUnanswered(ctx, machineID, finished, owner)
	}
}

// noteVerifyUnanswered note l'échec d'une vérification que le serveur a finie
// sans réponse de l'agent (expirée, non livrée, délai dépassé).
func (s *Service) noteVerifyUnanswered(ctx context.Context, machineID string, finished action.Run, owner verifyOwner) {
	previous, note, err := owner(ctx, machineID, finished.ID)
	if err != nil || previous.State != StateSent {
		return
	}
	note(VerifyOutcome{
		RunID: finished.ID, State: StateFailed, Reason: runReason(finished.State, finished.Reason), At: s.now(), SuccessAt: previous.SuccessAt,
	})
}

// recordVerifyResult garde ce que la machine a rapporté d'une vérification.
// Les comptes sont rejugés contre leurs bornes ; hors bornes, ils sont jetés
// et l'ordre compte pour un échec inconnu. Rend vrai si le résultat était
// celui d'une vérification de ce dépôt.
func (s *Service) recordVerifyResult(ctx context.Context, machineID string, result agentwire.ActionResult, owner verifyOwner) bool {
	previous, note, err := owner(ctx, machineID, result.RunID)
	if err != nil {
		return false
	}
	if agentState(result.State) == StateRunning || previous.State != StateSent {
		return true
	}
	note(verifyOutcomeOf(result, previous, s.now()))
	return true
}

// verifyOutcomeOf lit ce que l'agent a rapporté d'une vérification : l'état,
// la raison, et les comptes, rejugés contre leurs bornes. Hors bornes, ils
// sont jetés et l'ordre compte pour un échec inconnu. previous garde la
// dernière réussite, que l'essai ne perd pas.
func verifyOutcomeOf(result agentwire.ActionResult, previous VerifyOutcome, at time.Time) VerifyOutcome {
	state := agentState(result.State)
	outcome := VerifyOutcome{RunID: result.RunID, State: state, Reason: agentReason(result.Reason), At: at, SuccessAt: previous.SuccessAt}
	if state != StateSucceeded {
		return outcome
	}
	if result.Verify == nil || result.Verify.Validate() != nil {
		outcome.State, outcome.Reason = StateFailed, reasonUnknown
		return outcome
	}
	outcome.Snapshots, outcome.Files, outcome.Bytes = result.Verify.Snapshots, result.Verify.Files, result.Verify.Bytes
	return outcome
}

func (s *Service) noteVerify(ctx context.Context, link Link, outcome VerifyOutcome) {
	if outcome.State != StateSucceeded {
		s.logger.Warn("restic verification failed", "source", link.SourceMachineID, "target", link.TargetMachineID, "reason", outcome.Reason)
	}
	if err := s.store.NoteResticVerify(ctx, link.ID, outcome); err != nil {
		s.logger.Error("note restic verification", "link_id", link.ID, "error", err)
		return
	}
	s.changed()
	// L'alerte « test de restauration périmé » suit tout de suite.
	s.Supervise(ctx)
}

// La vérification d'un dépôt externe (R-E3-19) : il n'y a pas de machine cible,
// c'est la SOURCE qui vérifie son propre dépôt (restic check, puis relecture
// d'un échantillon du dernier instantané), avec ses identifiants à elle, au
// droit restic.produce. Même cadence, même alerte, même ligne sur la page.

// verifyExternalNow vérifie le dépôt d'une destination tout de suite, pour la
// sauvegarde donnée ; l'agent rapporte ses comptes par son signal.
func (s *Service) verifyExternalNow(ctx context.Context, current Backup) (action.Run, error) {
	if !s.claimRepo(current.repo()) {
		return action.Run{}, ErrBackupRunning
	}
	source, run, err := s.startExternalVerify(ctx, current.repo())
	if err != nil {
		s.releaseRepo(current.repo())
		return action.Run{}, err
	}
	s.auditVerify(ctx, current, run)
	followCtx := audit.WithActor(s.lifetime, audit.ActorFrom(ctx))
	s.background.Add(1)
	go func() {
		defer s.background.Done()
		defer s.releaseRepo(current.repo())
		s.followVerify(followCtx, source.MachineID, run, s.externalVerifyOwner)
	}()
	return run, nil
}

// verifyExternalAfterNight vérifie, un dépôt après l'autre, ceux dont la
// vérification est due.
func (s *Service) verifyExternalAfterNight(ctx context.Context) {
	sources, err := s.store.ListExternalSources(ctx)
	if err != nil {
		s.logger.Error("list external sources", "error", err)
		return
	}
	for _, source := range sources {
		if ctx.Err() != nil {
			return
		}
		if source.ProvisionedAt.IsZero() || !verifyDue(s.now(), source.Verify) || !s.claimRepo(source.repo()) {
			continue
		}
		s.verifyExternalClaimed(ctx, source)
		s.releaseRepo(source.repo())
	}
}

func (s *Service) verifyExternalClaimed(ctx context.Context, listed ExternalSource) {
	source, run, err := s.startExternalVerify(ctx, listed.repo())
	if err != nil {
		s.logVerifyNotSent(err, "destination_id", listed.DestinationID, "source", listed.MachineID)
		return
	}
	s.followVerify(ctx, source.MachineID, run, s.externalVerifyOwner)
}

// startExternalVerify envoie restic.verify à la source, sans secret : elle a
// ses identifiants et le mot de passe de son dépôt. Le dépôt est réservé par
// l'appelant.
func (s *Service) startExternalVerify(ctx context.Context, key repoKey) (ExternalSource, action.Run, error) {
	source, err := s.store.GetExternalSource(ctx, key.destination, key.source)
	if err != nil {
		return ExternalSource{}, action.Run{}, fmt.Errorf("get external source: %w", err)
	}
	if source.ProvisionedAt.IsZero() {
		return source, action.Run{}, ErrDestinationNotTested
	}
	if err := s.judgeDestinationOpen(ctx, source.DestinationID); err != nil {
		return source, action.Run{}, err
	}
	status, err := s.machines.Get(ctx, source.MachineID)
	if err != nil {
		return source, action.Run{}, fmt.Errorf("get source machine: %w", err)
	}
	if err := judgeRepositoryRight(status, action.OrderEnd(s.now())); err != nil {
		return source, action.Run{}, err
	}
	params, err := json.Marshal(agentwire.ResticVerifyParams{Repo: agentwire.ExternalRepoFor(source.DestinationID)})
	if err != nil {
		return source, action.Run{}, fmt.Errorf("encode verify: %w", err)
	}
	order := action.ServiceOrder{MachineID: source.MachineID, Kind: agentwire.KindResticVerify, Params: params}
	sent := source.Verify
	run, err := s.sendNoted(ctx, order, ErrSourceRightMissing, orderNote{
		sent: func(ctx context.Context, run action.Run) error {
			sent = VerifyOutcome{RunID: run.ID, State: StateSent, At: s.now(), SuccessAt: source.Verify.SuccessAt}
			return s.store.NoteExternalVerify(ctx, source.DestinationID, source.MachineID, sent)
		},
		lost: func(ctx context.Context, run action.Run) {
			s.noteVerifyUnanswered(ctx, source.MachineID, run, s.externalVerifyOwner)
		},
	})
	if err != nil {
		return source, action.Run{}, err
	}
	source.Verify = sent
	s.logger.Info("external verification sent", "run_id", run.ID, "destination_id", source.DestinationID, "source", source.MachineID)
	s.changed()
	return source, run, nil
}

func (s *Service) noteExternalVerify(ctx context.Context, source ExternalSource, outcome VerifyOutcome) {
	if outcome.State != StateSucceeded {
		s.logger.Warn("external verification failed", "destination_id", source.DestinationID, "source", source.MachineID, "reason", outcome.Reason)
	}
	if err := s.store.NoteExternalVerify(ctx, source.DestinationID, source.MachineID, outcome); err != nil {
		s.logger.Error("note external verification", "destination_id", source.DestinationID, "error", err)
		return
	}
	s.changed()
	s.Supervise(ctx)
}

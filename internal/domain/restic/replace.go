package restic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// « Remplacer par cette machine » (R-E3-11, R-OBJ-12), niveau 3 : les services
// d'une machine perdue passent sur celle qui prend sa place, dans le même
// dossier. Pour chacun, dans cet ordre : le dépôt de la machine perdue ouvert à
// la nouvelle (ses identifiants, que la base garde scellés), data/ et .env
// restaurés depuis lui, puis docker.update sans .env envoyé : aucun secret
// n'est tiré, aucun n'est envoyé (R-SEC-5, data/ est plein). La machine Kagu
// restaurée par setup --restore garde son identifiant : elle se remplace
// elle-même, rien ne change de machine, seul son agent est neuf.

var (
	ErrReplaceNameMismatch = refusal.Invalid("restic.replace_name_mismatch", "replacing a machine asks for the exact name of the machine that is lost")
	ErrReplaceLostOnline   = refusal.Conflict("restic.replace_lost_online", "the machine still answers: only a machine that no longer answers is replaced")
	// La machine Kagu ne se remplace que par setup --restore, sur la machine
	// neuve : la base, les clés et l'identifiant « local » y viennent avec elle.
	ErrReplaceLocalMachine = refusal.Conflict("restic.replace_local_machine", "the machine that runs the server is replaced by setup --restore on the new machine, never by another machine")
	ErrReplaceNoChain      = errors.New("restic replace machine: no chain configured")
)

// Replacer passe les services d'une machine perdue sur celle qui prend sa
// place : l'annuaire, seul à changer leur machine (R-OBJ-12).
type Replacer interface {
	ReplaceMachine(ctx context.Context, lostID, byID string) ([]directory.Service, error)
	SetServiceLife(ctx context.Context, id string, life directory.Life) error
}

// SetReplacer branche l'annuaire ; sans lui, « Remplacer par cette machine » ne
// part pas.
func (s *Service) SetReplacer(replacer Replacer) { s.replacer = replacer }

// Le sujet d'un service remplacé dans gesture_steps : « replace:<service>:
// <identifiant frais> ». Comme pour restore:, un sujet vit une exécution.
const replaceSubjectPrefix = "replace:"

// Replacement dit ce que le geste a lancé : pour chaque service restauré, le
// sujet de ses étapes ; les services passés sans sauvegarde à restaurer, par
// leur nom (ils se déploient à la main).
type Replacement struct {
	Subjects    map[string]string
	NotRestored []string
}

// replacedService : un service de la machine perdue, sa dernière sauvegarde
// externe restaurable et l'ordre qui la restaure, composé avant le changement
// de machine (les conteneurs relevés disent encore ses bases).
type replacedService struct {
	backup  Backup
	service ServiceRef
	params  json.RawMessage
}

// ReplaceMachine joue « Remplacer par cette machine » : by prend la place de
// lost, dont le nom est tapé. Tout se juge avant la première écriture ; puis
// l'annuaire passe les services sur by, et chaque service restaurable suit sa
// chaîne derrière la requête, un service après l'autre.
func (s *Service) ReplaceMachine(ctx context.Context, lostID, byID, typedName string) (Replacement, error) {
	if s.chain == nil || s.lives == nil || s.replacer == nil {
		return Replacement{}, ErrReplaceNoChain
	}
	by, err := s.judgeReplacement(ctx, lostID, byID, typedName)
	if err != nil {
		return Replacement{}, err
	}
	replaced, err := s.replacedServices(ctx, lostID)
	if err != nil {
		return Replacement{}, err
	}
	if err := s.judgeChain(ctx, by, replaced); err != nil {
		return Replacement{}, err
	}
	services, err := s.replacer.ReplaceMachine(ctx, lostID, byID)
	if err != nil {
		return Replacement{}, err
	}
	result := Replacement{Subjects: map[string]string{}}
	var chains []func(context.Context)
	for _, service := range services {
		index := slices.IndexFunc(replaced, func(candidate replacedService) bool { return candidate.service.ID == service.ID })
		if index < 0 {
			result.NotRestored = append(result.NotRestored, service.Name)
			continue
		}
		subject, err := freshSubject(replaceSubjectPrefix + service.ID)
		if err != nil {
			return Replacement{}, err
		}
		result.Subjects[service.ID] = subject
		chains = append(chains, s.replaceChain(subject, byID, replaced[index]))
	}
	followCtx := audit.WithActor(s.lifetime, audit.ActorFrom(ctx))
	s.background.Add(1)
	go func() {
		defer s.background.Done()
		for _, chain := range chains {
			chain(followCtx)
		}
		s.changed()
	}()
	return result, nil
}

// judgeReplacement refuse avant toute écriture : le nom tapé, la machine perdue
// muette (sauf la machine Kagu, qui se remplace elle-même), celle qui prend la
// place en ligne. Rend celle-ci ; judgeChain juge ce qu'elle devra faire.
func (s *Service) judgeReplacement(ctx context.Context, lostID, byID, typedName string) (machine.Status, error) {
	lost, err := s.machines.Get(ctx, lostID)
	if err != nil {
		return machine.Status{}, err
	}
	if typedName != lost.Name {
		return machine.Status{}, ErrReplaceNameMismatch
	}
	if (lostID == machine.LocalID) != (byID == machine.LocalID) {
		return machine.Status{}, ErrReplaceLocalMachine
	}
	if lostID != byID && lost.PresenceState() != machine.PresenceOffline {
		return machine.Status{}, ErrReplaceLostOnline
	}
	by, err := s.machines.Get(ctx, byID)
	if err != nil {
		return machine.Status{}, err
	}
	if !by.Online {
		return machine.Status{}, machine.ErrOffline
	}
	return by, nil
}

// judgeChain refuse d'avance, avant que rien ne change de machine, ce qu'un
// maillon de la chaîne refuserait (R-B2-8, décision du 8 décembre) : by ouvre
// le dépôt (restic.produce, restic.external.provision du jour), restaure
// (restic.restore, mode « replace »), puis redéploie chaque service restauré
// (le juge de deploy).
func (s *Service) judgeChain(ctx context.Context, by machine.Status, replaced []replacedService) error {
	at := action.OrderEnd(s.now())
	if err := judgeRepositoryRight(by, at); err != nil {
		return err
	}
	if !by.Agent.OrderKinds.Announces(string(agentwire.KindResticExternalProvision), agentwire.ResticExternalRevision) {
		return action.ErrAgentOutdated
	}
	if _, err := judgeRestoreRight(by, at); err != nil {
		return err
	}
	if !by.Agent.OrderKinds.Announces(string(agentwire.KindResticRestore), agentwire.ResticRestoreReplaceRevision) {
		return action.ErrAgentOutdated
	}
	for _, service := range replaced {
		if err := s.lives.JudgeRedeployOn(ctx, service.service.ID, by); err != nil {
			return err
		}
	}
	return nil
}

// replacedServices rend, pour chaque service de lost qui a un dossier, sa
// sauvegarde externe au dernier passage restaurable le plus récent, et l'ordre
// qui la restaure. Un service sans elle n'en a pas : il passe sans données.
func (s *Service) replacedServices(ctx context.Context, lostID string) ([]replacedService, error) {
	backups, err := s.store.ListResticBackups(ctx)
	if err != nil {
		return nil, fmt.Errorf("list restic backups: %w", err)
	}
	history, err := s.store.ListRecentResticRuns(ctx, recentRuns)
	if err != nil {
		return nil, fmt.Errorf("list restic runs: %w", err)
	}
	var replaced []replacedService
	for _, current := range backups {
		if current.SourceMachineID != lostID || current.Scope != agentwire.ResticScopeService || current.DestinationID == "" {
			continue
		}
		pass, err := lastRestorablePass(history[current.ID])
		if err != nil {
			continue
		}
		index := slices.IndexFunc(replaced, func(kept replacedService) bool { return kept.service.ID == current.ServiceID })
		if index >= 0 && !isLater(pass, history[replaced[index].backup.ID]) {
			continue
		}
		service, err := s.store.ResticService(ctx, current.ServiceID)
		if err != nil {
			return nil, fmt.Errorf("get declared service: %w", err)
		}
		params, err := s.restoreParams(ctx, current, service, agentwire.RestoreModeReplace, pass)
		if errors.Is(err, ErrRestoreNotDeployed) || errors.Is(err, ErrRestoreNoSnapshot) {
			continue
		}
		if err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("encode restore: %w", err)
		}
		entry := replacedService{backup: current, service: service, params: encoded}
		if index >= 0 {
			replaced[index] = entry
			continue
		}
		replaced = append(replaced, entry)
	}
	return replaced, nil
}

// isLater dit si pass est plus récent que le dernier passage restaurable de
// l'autre sauvegarde du même service (deux destinations).
func isLater(pass RunRecord, other []RunRecord) bool {
	kept, err := lastRestorablePass(other)
	return err != nil || pass.FinishedAt.After(kept.FinishedAt)
}

// replaceChain rend la chaîne d'un service : le dépôt ouvert à by, la
// restauration, le redéploiement. Un maillon en échec l'arrête ; le service
// reste sur by, sans rien d'écrasé (le mode « replace » ne pose qu'un dossier
// absent). La vie du service, copiée de la machine perdue, dit « running » : un
// service que la chaîne n'a pas remis en marche passe en échec (R-OBJ-12).
func (s *Service) replaceChain(subject, byID string, replaced replacedService) func(context.Context) {
	links := []action.Link{
		{
			Key: step.ReplaceRepository, Judge: succeeded,
			Send: func(ctx context.Context) (action.Run, error) {
				destination, err := s.store.GetExternalDestination(ctx, replaced.backup.DestinationID)
				if err != nil {
					return action.Run{}, err
				}
				return s.sendProvision(ctx, destination, ExternalSource{DestinationID: destination.ID, MachineID: byID})
			},
		},
		{
			Key: step.ReplaceData, Judge: succeeded,
			Send: func(ctx context.Context) (action.Run, error) {
				return s.sendForService(ctx, replaced.service.ID, byID, agentwire.KindResticRestore, replaced.params, ErrSourceRestoreRightMissing)
			},
		},
		{
			Key: step.ReplaceDeploy, Judge: succeeded,
			Send: func(ctx context.Context) (action.Run, error) {
				return s.lives.Redeploy(ctx, replaced.service.ID, nil, "", true)
			},
		},
	}
	return func(ctx context.Context) {
		key := repoKey{source: byID, destination: replaced.backup.DestinationID}
		if !s.claimRepo(key) {
			s.logger.Warn("replace machine: repository busy", "service_id", replaced.service.ID, "subject", subject)
			s.failReplaced(ctx, replaced.service.ID)
			return
		}
		defer s.releaseRepo(key)
		if err := s.chain.Chain(ctx, subject, links); err != nil {
			s.logger.Warn("replace machine: service stopped", "service_id", replaced.service.ID, "subject", subject, "error", err)
			s.failReplaced(ctx, replaced.service.ID)
			return
		}
		s.logger.Info("replace machine: service restored", "service_id", replaced.service.ID, "subject", subject)
	}
}

// failReplaced met en échec un service que la chaîne a laissé « running » : il
// ne tourne nulle part. Une vie que le redéploiement a déjà posée (retour fait,
// décision attendue) reste. Écrit même si serve s'arrête : l'état est vrai.
func (s *Service) failReplaced(ctx context.Context, serviceID string) {
	ctx = context.WithoutCancel(ctx)
	service, err := s.store.ResticService(ctx, serviceID)
	if err != nil || service.Life != string(directory.LifeRunning) {
		if err != nil {
			s.logger.Warn("replace machine: read service life", "service_id", serviceID, "error", err)
		}
		return
	}
	if err := s.replacer.SetServiceLife(ctx, serviceID, directory.LifeFailed); err != nil {
		s.logger.Warn("replace machine: set service life", "service_id", serviceID, "error", err)
	}
}

// freshSubject rend « <préfixe>:<identifiant frais> ».
func freshSubject(prefix string) (string, error) {
	fresh, err := ident.New()
	if err != nil {
		return "", fmt.Errorf("draw chain subject: %w", err)
	}
	return prefix + ":" + fresh, nil
}

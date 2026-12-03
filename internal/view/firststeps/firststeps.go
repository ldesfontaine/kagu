// Package firststeps est « Premiers pas » de l'accueil (06 §4.3) : les
// premiers gestes d'une installation, et s'ils sont faits. Il ne garde rien :
// List lit, au moment de la lecture, ce que chaque composant sait déjà. C'est
// le seul lieu qui en juge ; l'écran affiche les lignes telles quelles.
package firststeps

import (
	"context"
	"errors"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/fact/auth"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// Step est une ligne de « Premiers pas » ; son libellé est « home.step_<step> ».
type Step string

const (
	StepFollowed   Step = "followed"
	StepBaseDomain Step = "base_domain"
	StepBackup     Step = "backup"
	StepDeploy     Step = "deploy"
	StepTOTP       Step = "totp"
)

// Steps rend les lignes dans leur ordre d'affichage : le garde des catalogues
// (composed_keys_test.go) les lit pour juger leurs libellés.
func Steps() []Step {
	return []Step{StepFollowed, StepBaseDomain, StepBackup, StepDeploy, StepTOTP}
}

// Les écrans où se fait le geste de chaque ligne.
const (
	followedScreen = "/machines"
	// La fiche de la machine Kagu, où se pose le domaine de base.
	baseDomainScreen = "/machines/" + machine.LocalID
	backupScreen     = "/sauvegardes/destinations/nouvelle"
	deployScreen     = "/services/annuaire/nouveau"
	totpScreen       = "/parametres#acces"
)

// Line : la ligne, si elle est faite, et l'écran de son geste.
type Line struct {
	Step   Step
	Done   bool
	Screen string
}

// Ce que List lit, chacun chez son composant ou dans la base.
type (
	Machines interface {
		Get(ctx context.Context, id string) (machine.Status, error)
		List(ctx context.Context) ([]machine.Status, error)
	}
	Targets interface {
		Overview(ctx context.Context) (restic.Overview, error)
	}
	Deployments interface {
		DeployedServiceIDs(ctx context.Context) (map[string]bool, error)
	}
	Access interface {
		State(ctx context.Context) (auth.State, error)
		TOTPActive(ctx context.Context) (bool, error)
	}
)

type Sources struct {
	Machines    Machines
	Targets     Targets
	Deployments Deployments
	Access      Access
}

// List rend les lignes dans l'ordre de Steps, sans celle du code en SSO : le
// code se règle chez le SSO. Quand toutes sont faites, la liste est vide et la
// carte disparaît.
func List(ctx context.Context, sources Sources) ([]Line, error) {
	followed, err := isFollowed(ctx, sources.Machines)
	if err != nil {
		return nil, err
	}
	named, err := hasBaseDomain(ctx, sources.Machines)
	if err != nil {
		return nil, err
	}
	backedUp, err := sendsBackupsElsewhere(ctx, sources.Targets)
	if err != nil {
		return nil, err
	}
	deployed, err := sources.Deployments.DeployedServiceIDs(ctx)
	if err != nil {
		return nil, err
	}
	lines := []Line{
		{Step: StepFollowed, Done: followed, Screen: followedScreen},
		{Step: StepBaseDomain, Done: named, Screen: baseDomainScreen},
		{Step: StepBackup, Done: backedUp, Screen: backupScreen},
		{Step: StepDeploy, Done: len(deployed) > 0, Screen: deployScreen},
	}
	state, err := sources.Access.State(ctx)
	if err != nil {
		return nil, err
	}
	if state.Mode != auth.ModeForward {
		protected, err := sources.Access.TOTPActive(ctx)
		if err != nil {
			return nil, err
		}
		lines = append(lines, Line{Step: StepTOTP, Done: protected, Screen: totpScreen})
	}
	for _, line := range lines {
		if !line.Done {
			return lines, nil
		}
	}
	return nil, nil
}

// isFollowed dit si la machine Kagu a un agent actif.
func isFollowed(ctx context.Context, machines Machines) (bool, error) {
	local, err := machines.Get(ctx, machine.LocalID)
	if errors.Is(err, machine.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return local.Agent.IsActive(), nil
}

// hasBaseDomain dit si une machine au moins a un domaine de base : une
// machine est le cas courant, et la ligne faite se grise (06 §4.3).
func hasBaseDomain(ctx context.Context, machines Machines) (bool, error) {
	all, err := machines.List(ctx)
	if err != nil {
		return false, err
	}
	for _, found := range all {
		if found.BaseDomain != "" {
			return true, nil
		}
	}
	return false, nil
}

// sendsBackupsElsewhere dit si les sauvegardes ont où aller hors de leur
// machine : une cible restic ou une destination de Kagu. Un stockage de
// Proxmox, relevé sur l'hôte même, ne compte pas.
func sendsBackupsElsewhere(ctx context.Context, targets Targets) (bool, error) {
	overview, err := targets.Overview(ctx)
	if err != nil {
		return false, err
	}
	for _, target := range overview.Targets {
		if target.Kind == restic.TargetKindRestic || target.Kind == restic.TargetKindDestination {
			return true, nil
		}
	}
	return false, nil
}

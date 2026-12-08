package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// EnvNamesWait : combien de temps la page « Prendre en main » attend les noms
// du .env. Au-delà, elle s'ouvre avec « noms non lus » ; l'ordre expire seul.
const EnvNamesWait = 20 * time.Second

// Adoption est la page « Prendre en main » : la proposition de l'annuaire, et
// les noms du .env que l'agent a lus à l'ouverture (EnvNamesRead faux quand
// ils ne sont pas venus : la page le dit et laisse confirmer).
type Adoption struct {
	directory.Adoption
	EnvNames     []string
	EnvNamesRead bool
}

// ProposeAdoption ouvre la page « Prendre en main » : la proposition, puis
// une lecture des noms du .env par docker.env_names, sous le droit de
// docker.deploy (ARB-77, P1). Un geste, jamais une lecture de l'écran : la
// route qui l'appelle est une écriture du registre.
func (s *Service) ProposeAdoption(ctx context.Context, serviceID string) (Adoption, error) {
	service, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return Adoption{}, err
	}
	target, err := s.machines.Get(ctx, service.MachineID)
	if err != nil {
		return Adoption{}, fmt.Errorf("get machine: %w", err)
	}
	proposal, err := s.declarations.Adoption(ctx, serviceID, rootOf(target))
	if err != nil {
		return Adoption{}, err
	}
	adoption := Adoption{Adoption: proposal}
	if proposal.ContainerID == "" || len(proposal.Refusals) > 0 {
		return adoption, nil
	}
	adoption.EnvNames, adoption.EnvNamesRead = s.readEnvNames(ctx, service.MachineID, proposal.ContainerID)
	return adoption, nil
}

// readEnvNames fait lire à l'agent les noms du .env du dossier Compose d'un
// conteneur. Rien n'est gardé : les noms vont à la page. Faux quand ils ne
// viennent pas (agent trop ancien, droit absent, machine muette, .env
// absent ou refusé).
func (s *Service) readEnvNames(ctx context.Context, machineID, containerID string) ([]string, bool) {
	params, err := json.Marshal(agentwire.DockerEnvNamesParams{ContainerID: containerID})
	if err != nil {
		return nil, false
	}
	result, err := s.sender.SendAndAwait(ctx, action.ServiceOrder{MachineID: machineID, Kind: agentwire.KindDockerEnvNames, Params: params}, EnvNamesWait)
	if err != nil {
		s.logger.Info("env names not read", "machine_id", machineID, "error", err)
		return nil, false
	}
	if result.State != action.StateSucceeded {
		s.logger.Info("env names not read", "machine_id", machineID, "state", string(result.State), "reason", result.Reason)
		return nil, false
	}
	names := result.EnvNames
	if names == nil {
		names = []string{}
	}
	return names, true
}

// Adopt fait « Confirmer » (D1 §3) : l'agent doit savoir préparer, puis
// l'annuaire range et prend en main d'un geste, puis le dossier se prépare
// (Prepare). Rien ne s'écrit pour un agent qui ne préparerait pas.
func (s *Service) Adopt(ctx context.Context, serviceID string, to directory.Destination) (directory.Service, action.Run, error) {
	service, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return directory.Service{}, action.Run{}, err
	}
	target, err := s.machines.Get(ctx, service.MachineID)
	if err != nil {
		return directory.Service{}, action.Run{}, fmt.Errorf("get machine: %w", err)
	}
	if err := judgePrepareAgent(target, action.OrderEnd(s.now())); err != nil {
		return directory.Service{}, action.Run{}, err
	}
	adopted, err := s.declarations.AdoptService(ctx, serviceID, to, rootOf(target))
	if err != nil {
		return directory.Service{}, action.Run{}, err
	}
	run, err := s.Prepare(ctx, serviceID)
	return adopted, run, err
}

// judgePrepareAgent : l'agent est actif, en ligne, tient docker.deploy et
// annonce les deux genres au numéro courant (ARB-104 : refusé avant l'envoi,
// jamais par l'agent).
func judgePrepareAgent(target machine.Status, at time.Time) error {
	switch {
	case !target.Agent.IsActive():
		return machine.ErrNoAgent
	case target.Agent.Fit(agentpolicy.CapabilityDockerDeploy, "", at).State == agentpolicy.FitMissing:
		return refusal.Missing(ErrRightMissing, agentpolicy.CapabilityDockerDeploy, target.ID)
	case !agentwire.AnnouncesCurrentDockerOrders(target.Agent.OrderKinds):
		return ErrAgentTooOld
	case !target.Online:
		return action.ErrMachineOffline
	}
	return nil
}

// Prepare écrit le dossier d'un service pris en main sans rien lancer :
// docker.deploy avec prepare, sans secret (le .env se pose à la main) et sans
// version (rien ne tourne encore). L'ancien service tourne pendant ce temps.
func (s *Service) Prepare(ctx context.Context, serviceID string) (action.Run, error) {
	plan, err := s.Plan(ctx, serviceID)
	if err != nil {
		return action.Run{}, err
	}
	if plan.Service.Mode != directory.ModeManaged || plan.Service.Life != directory.LifeDeclared {
		return action.Run{}, ErrPrepareRefused
	}
	if len(plan.SharedWith) > 0 {
		return action.Run{}, directory.ErrProjectShared
	}
	if plan.Right == agentpolicy.FitMissing {
		return action.Run{}, refusal.Missing(ErrRightMissing, plan.NeededRight, plan.Service.MachineID)
	}
	if !plan.KnowsDockerOrders {
		return action.Run{}, ErrAgentTooOld
	}
	if err := s.holdProxySubnet(ctx, plan.Service); err != nil {
		return action.Run{}, err
	}
	params, err := jsonOf(agentwire.DockerParams{
		ServiceID: serviceID, Project: plan.Service.ComposeProject, Folder: plan.Folder, Compose: plan.Compose,
		DataDirs: plan.DataDirs, Prepare: true, ProxySubnet: proxySubnetOf(plan.Service),
	})
	if err != nil {
		return action.Run{}, err
	}
	run, err := s.sender.SendForService(ctx, action.ServiceOrder{
		MachineID: plan.Service.MachineID, ServiceID: serviceID, Kind: agentwire.KindDockerDeploy, Params: params,
	})
	if err != nil {
		return action.Run{}, err
	}
	s.logger.Info("service folder prepared", "service_id", serviceID, "run_id", run.ID)
	return run, nil
}

// checkFormerStopped refuse le premier démarrage d'un service dont un
// conteneur rattaché tourne sous un autre projet Compose que celui de son
// dossier (R-D1-1, ARB-18) : l'ancien service lancé à la main, que la prise
// en main garde rattaché (ARB-77, P10). Il se lit au dernier relevé.
func (s *Service) checkFormerStopped(ctx context.Context, service directory.Service) error {
	containers, err := s.services.ListContainers(ctx, service.MachineID)
	if err != nil {
		return fmt.Errorf("list containers: %w", err)
	}
	for _, item := range containers {
		if item.IsArchived() || item.DeclaredServiceID != service.ID || item.Group == service.ComposeProject {
			continue
		}
		switch item.State {
		case container.StateRunning, container.StateRestarting, container.StatePaused:
			return ErrForeignProjectRunning
		}
	}
	return nil
}

// isPrepare : un docker.deploy qui préparait le dossier (prepare).
func isPrepare(run action.Run) bool {
	if run.Kind != agentwire.KindDockerDeploy {
		return false
	}
	var params agentwire.DockerParams
	return json.Unmarshal(run.Params, &params) == nil && params.Prepare
}

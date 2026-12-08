package agentwire

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/fact/update"
)

// Kind nomme ce que le serveur demande à un agent : une liste fermée. Les
// genres d'observation lisent la machine et voyagent en clair sur le flux,
// sous leur propre nom d'événement ; les ordres agissent et voyagent dans
// l'enveloppe signée (EventOrder). Les noms d'observation sont figés par les
// agents installés.
type Kind string

const (
	KindLogs     Kind = "logs"
	KindLogsStop Kind = "logs_stop"
	KindProbes   Kind = "probes"
	KindImages   Kind = "image_checks"
	// Il ne change rien sur la machine et prouve le chemin d'un ordre de bout
	// en bout (signature, journal, réponse).
	KindAgentPing Kind = "agent.ping"
	// Le premier geste (décision 14) : l'agent télécharge sa nouvelle version
	// depuis le serveur (AgentUpdateParams), la vérifie, bascule son lien
	// current et demande à être relancé.
	KindAgentUpdate Kind = "agent.update"
	// Le retour arrière à la main : l'agent rebascule current sur previous,
	// l'éprouve et se relance. Sans paramètre ; même droit que agent.update.
	KindAgentRollback Kind = "agent.rollback"
	// Écrit sous son chemin les fichiers d'un colis que l'agent télécharge.
	KindBackupReceive Kind = "backup.receive"
	// Garde les N sauvegardes les plus récentes du chemin, efface les autres.
	KindBackupPrune Kind = "backup.prune"
	// L'agent produit une archive avec un producteur (BackupProduceParams), la
	// chiffre pour la clé publique du trousseau et la téléverse au serveur.
	KindBackupProduce Kind = "backup.produce"
	// Écrit le compose.yml d'un service et lance docker compose up : le
	// premier déploiement (le dossier du service n'existe pas), puis les
	// suivants (il existe).
	KindDockerDeploy Kind = "docker.deploy"
	KindDockerUpdate Kind = "docker.update"
	// Lit les noms des variables du .env posé à côté du Compose d'un conteneur
	// observé, jamais leurs valeurs : à la demande, pour la prise en main
	// (DockerEnvNamesParams, ARB-77 ; le tiret du nom proposé n'entre pas dans la forme d'un genre).
	KindDockerEnvNames Kind = "docker.env_names"
	// Demande à l'agent de revenir tout de suite à la version d'avant d'un
	// service dont la montée est dans sa fenêtre de santé (le veto du serveur).
	// Refusé hors fenêtre.
	KindDockerRollback Kind = "docker.rollback"
	// Les gestes sur le dossier d'un service déployé (ServiceParams) :
	// compose stop, compose start, compose down sans -v (les données
	// restent), et l'effacement du dossier d'un service retiré.
	KindDockerStop   Kind = "docker.stop"
	KindDockerStart  Kind = "docker.start"
	KindDockerRemove Kind = "docker.remove"
	KindDockerPurge  Kind = "docker.purge"
	// Juge la santé d'un service relancé (ServiceParams) : la règle de la
	// fenêtre d'une montée, sans rien changer au service. Ne renvoie qu'un
	// verdict : service_unhealthy, ou rien.
	KindDockerHealth Kind = "docker.health"
	// Les gestes réversibles sur un invité Proxmox (ProxmoxGuestParams), faits
	// par l'agent de l'hôte avec son jeton local : démarrer, arrêter par ACPI,
	// prendre un instantané, supprimer un instantané créé par ce produit. Ni
	// arrêt forcé, ni redémarrage, ni retour en arrière, ni suppression d'invité.
	KindProxmoxStart          Kind = "proxmox.vm.start"
	KindProxmoxShutdown       Kind = "proxmox.vm.shutdown"
	KindProxmoxSnapshot       Kind = "proxmox.vm.snapshot"
	KindProxmoxSnapshotDelete Kind = "proxmox.vm.snapshot_delete"
	// Une requête de restic relayée par le serveur à l'agent de la cible
	// (ResticRelayRequest) : non signée, comme une observation, parce que la
	// cible la rejuge (restic.Allow) et que rest-server, en écriture seule,
	// décide en dernier. Elle ne passe que chez un agent qui porte
	// restic.target.
	KindResticRelay Kind = "restic_relay"
)

// OrderKinds rend les genres d'ordres, signés et journalisés : ceux du
// registre (registry.go), dans son ordre.
func OrderKinds() []Kind {
	kinds := make([]Kind, 0, len(registry))
	for _, spec := range registry {
		kinds = append(kinds, spec.Kind)
	}
	return kinds
}

func (k Kind) IsOrder() bool {
	return slices.Contains(OrderKinds(), k)
}

// EventOrder est le nom d'événement de l'enveloppe signée d'un ordre.
const EventOrder = "order"

// Command est ce que le serveur pousse par le flux : un genre de la liste
// et son contenu typé. Un seul champ est rempli, celui du genre.
type Command struct {
	Kind   Kind
	Logs   *container.LogRequest
	Probes *probe.Assignment
	Images *update.Assignment
	Order  *SignedOrder
	Relay  *ResticRelayRequest
}

func LogsCommand(request container.LogRequest) Command {
	return Command{Kind: KindLogs, Logs: &request}
}

func StopLogsCommand(requestID string) Command {
	return Command{Kind: KindLogsStop, Logs: &container.LogRequest{ID: requestID}}
}

func ProbesCommand(assignment probe.Assignment) Command {
	return Command{Kind: KindProbes, Probes: &assignment}
}

func ImagesCommand(assignment update.Assignment) Command {
	return Command{Kind: KindImages, Images: &assignment}
}

// ResticRelayCommand porte une requête relayée à l'agent de la cible.
func ResticRelayCommand(request ResticRelayRequest) Command {
	return Command{Kind: KindResticRelay, Relay: &request}
}

// OrderCommand porte un ordre signé ; son genre est celui du corps signé.
func OrderCommand(kind Kind, order SignedOrder) Command {
	return Command{Kind: kind, Order: &order}
}

var (
	ErrUnknownCommand = errors.New("unknown command")
	ErrEmptyCommand   = errors.New("command without its content")
)

// Encode rend le nom d'événement et le contenu JSON, sur une ligne.
func (c Command) Encode() (event string, data []byte, err error) {
	var content any
	event = string(c.Kind)
	switch {
	case c.Kind.IsOrder():
		event, content = EventOrder, c.Order
		if c.Order == nil {
			return "", nil, fmt.Errorf("%s: %w", c.Kind, ErrEmptyCommand)
		}
	case c.Kind == KindLogs, c.Kind == KindLogsStop:
		content = c.Logs
		if c.Logs == nil {
			return "", nil, fmt.Errorf("%s: %w", c.Kind, ErrEmptyCommand)
		}
	case c.Kind == KindProbes:
		content = c.Probes
		if c.Probes == nil {
			return "", nil, fmt.Errorf("%s: %w", c.Kind, ErrEmptyCommand)
		}
	case c.Kind == KindImages:
		content = c.Images
		if c.Images == nil {
			return "", nil, fmt.Errorf("%s: %w", c.Kind, ErrEmptyCommand)
		}
	case c.Kind == KindResticRelay:
		content = c.Relay
		if c.Relay == nil {
			return "", nil, fmt.Errorf("%s: %w", c.Kind, ErrEmptyCommand)
		}
		// Le serveur ne pousse pas ce que l'agent jetterait.
		if err := c.Relay.Validate(); err != nil {
			return "", nil, fmt.Errorf("%s: %w", c.Kind, err)
		}
	default:
		return "", nil, fmt.Errorf("%q: %w", c.Kind, ErrUnknownCommand)
	}
	data, err = json.Marshal(content)
	return event, data, err
}

// DecodeObservation lit une commande d'observation reçue par le flux. Un
// ordre ne passe pas par ici : son genre ne se lit qu'une fois la signature
// vérifiée (DecodeSignedOrder).
func DecodeObservation(event string, data []byte) (Command, error) {
	command := Command{Kind: Kind(event)}
	var err error
	switch command.Kind {
	case KindLogs, KindLogsStop:
		command.Logs = &container.LogRequest{}
		err = json.Unmarshal(data, command.Logs)
	case KindProbes:
		command.Probes = &probe.Assignment{}
		err = json.Unmarshal(data, command.Probes)
	case KindImages:
		command.Images = &update.Assignment{}
		err = json.Unmarshal(data, command.Images)
	case KindResticRelay:
		command.Relay = &ResticRelayRequest{}
		err = json.Unmarshal(data, command.Relay)
		// Les bornes se rejugent à l'arrivée : l'agent ne relaie rien d'hors forme.
		if err == nil {
			err = command.Relay.Validate()
		}
	default:
		return Command{}, fmt.Errorf("%q: %w", event, ErrUnknownCommand)
	}
	if err != nil {
		return Command{}, fmt.Errorf("decode %s: %w", event, err)
	}
	return command, nil
}

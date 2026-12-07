package agentwire

import (
	"errors"
	"slices"
)

// UnitCommand est une commande lancée dans une unité du service, par
// « docker compose run --rm <unité> <arguments> » : une liste d'arguments,
// jamais une ligne de shell (R-D2-6, R-D2-15).
type UnitCommand struct {
	Unit    string   `json:"unit"`
	Command []string `json:"command"`
}

// MaxPreDeployCommands : les commandes d'avant d'une unité (D2 §5). Une
// commande a les bornes d'une commande d'unité (maxComposeArguments
// arguments de MaxComposeText octets).
const MaxPreDeployCommands = 4

// ErrCommandsInvalid : les commandes d'un ordre sortent de leurs bornes, ou
// visent une unité qui n'est pas du compose.
var ErrCommandsInvalid = errors.New("pre_deploy, migrates_on_start or first_start out of bounds")

// IsUnitCommand : de 1 à 16 arguments, chacun non vide, de 256 octets au
// plus, sans caractère de contrôle. Un « $ » passe : la commande n'est pas
// lue par Compose, et un shell lancé dans le conteneur y lit son
// environnement (R-D2-15).
func IsUnitCommand(command []string) bool {
	if len(command) == 0 || len(command) > maxComposeArguments {
		return false
	}
	for _, argument := range command {
		if argument == "" || !isArgumentText(argument) {
			return false
		}
	}
	return true
}

// CheckOrderCommands juge les commandes d'un ordre de déploiement contre les
// unités de son compose : chaque unité nommée en est une, quatre commandes
// d'avant au plus par unité, chaque commande dans ses bornes, une unité
// nommée une fois dans migrates_on_start. Le serveur les a jugées à la
// déclaration ; l'agent les rejuge à la réception.
func CheckOrderCommands(params DockerParams) error {
	if len(params.PreDeploy) == 0 && len(params.MigratesOnStart) == 0 && params.FirstStart == nil {
		return nil
	}
	services, err := readComposeServices(params.Compose)
	if err != nil {
		return err
	}
	units, err := composeUnitsOf(services)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(units))
	for _, unit := range units {
		names = append(names, unit.Name)
	}
	perUnit := map[string]int{}
	for _, command := range params.PreDeploy {
		perUnit[command.Unit]++
		if !slices.Contains(names, command.Unit) || perUnit[command.Unit] > MaxPreDeployCommands || !IsUnitCommand(command.Command) {
			return ErrCommandsInvalid
		}
	}
	for index, unit := range params.MigratesOnStart {
		if !slices.Contains(names, unit) || slices.Contains(params.MigratesOnStart[:index], unit) {
			return ErrCommandsInvalid
		}
	}
	if first := params.FirstStart; first != nil && (!slices.Contains(names, first.Unit) || !IsUnitCommand(first.Command)) {
		return ErrCommandsInvalid
	}
	return nil
}

// KeepsOnFailure dit qu'une santé mauvaise ne fait pas revenir l'agent :
// l'ordre lance des commandes d'avant, ou une unité migre sa base au
// démarrage (R-D2-5, R-VIE-4) : la base a pu changer, une personne tranche.
// Ou il porte la commande de premier démarrage : le service n'a encore
// jamais tenu, il n'y a pas de version saine où revenir.
func (p DockerParams) KeepsOnFailure() bool {
	return len(p.PreDeploy) > 0 || len(p.MigratesOnStart) > 0 || p.FirstStart != nil
}

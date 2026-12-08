package directory

import (
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// validateCommands juge les commandes d'avant et migrates_on_start d'une
// unité (D2 §5) : un service Compose seulement, quatre commandes au plus,
// chacune dans les bornes que l'agent rejuge.
func (u UnitDefinition) validateCommands(origin Origin) error {
	if len(u.PreDeploy) == 0 && !u.MigratesOnStart {
		return nil
	}
	if origin != OriginCompose || len(u.PreDeploy) > agentwire.MaxPreDeployCommands {
		return ErrPreDeployInvalid
	}
	for _, command := range u.PreDeploy {
		if !agentwire.IsUnitCommand(command) {
			return ErrPreDeployInvalid
		}
	}
	return nil
}

// validateFirstStart juge la commande de premier démarrage (R-D2-15) : une
// unité du service, une commande dans ses bornes, un service Compose.
func (d ServiceDefinition) validateFirstStart(units []string) error {
	first := d.FirstStart
	if first == nil {
		return nil
	}
	if d.Origin != OriginCompose || !slices.Contains(units, first.Unit) || !agentwire.IsUnitCommand(first.Command) {
		return ErrFirstStartInvalid
	}
	return nil
}

// completeFirstStart retire les espaces autour du nom de l'unité ; les
// arguments restent tels quels.
func completeFirstStart(first *agentwire.UnitCommand) *agentwire.UnitCommand {
	if first == nil {
		return nil
	}
	return &agentwire.UnitCommand{Unit: strings.TrimSpace(first.Unit), Command: slices.Clone(first.Command)}
}

// cloneCommands copie des commandes : rien n'est partagé avec l'original.
func cloneCommands(commands [][]string) [][]string {
	if commands == nil {
		return nil
	}
	copied := make([][]string, 0, len(commands))
	for _, command := range commands {
		copied = append(copied, slices.Clone(command))
	}
	return copied
}

func cloneUnitCommand(command *agentwire.UnitCommand) *agentwire.UnitCommand {
	if command == nil {
		return nil
	}
	return &agentwire.UnitCommand{Unit: command.Unit, Command: slices.Clone(command.Command)}
}

// CommandsSummary dit des commandes en une valeur, une par ligne ; les
// arguments séparés d'une espace.
func CommandsSummary(commands [][]string) string {
	lines := make([]string, 0, len(commands))
	for _, command := range commands {
		lines = append(lines, strings.Join(command, " "))
	}
	return strings.Join(lines, "\n")
}

// FirstStartSummary dit la commande de premier démarrage : « unité:
// arguments », vide s'il n'y en a pas.
func FirstStartSummary(first *agentwire.UnitCommand) string {
	if first == nil {
		return ""
	}
	return first.Unit + ": " + strings.Join(first.Command, " ")
}

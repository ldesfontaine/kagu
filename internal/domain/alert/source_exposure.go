package alert

import (
	"context"
	"strings"
)

// Ce que l'exposition d'une machine constate (E2) : des ports qui écoutent
// sans explication, des clés SSH que personne n'a reconnues. Une alerte par
// machine et par type ; elle se ferme quand le constat tombe.

// maxListed borne ce que le texte d'une alerte énumère : la liste complète est
// sur l'onglet Exposition de la machine.
const maxListed = 5

// PortsUnexplained ouvre l'alerte des ports non expliqués d'une machine, ou la
// met à jour quand la liste change. Attention : le port peut être voulu.
func (e *Engine) PortsUnexplained(ctx context.Context, machineID, machineName string, ports []string) {
	e.Open(ctx, Fact{
		Kind: KindPortUnexplained, Severity: SeverityAttention,
		Object:    Object{Kind: ObjectMachine, ID: machineID, Name: machineName},
		MachineID: machineID,
		Details:   Details{Count: len(ports), Target: listed(ports)},
	})
}

// PortsExplained referme l'alerte : plus aucun port n'est inexpliqué.
func (e *Engine) PortsExplained(ctx context.Context, machineID string) {
	e.Resolve(ctx, KindPortUnexplained, Object{Kind: ObjectMachine, ID: machineID})
}

// SSHKeysUnknown ouvre l'alerte des clés non reconnues d'une machine : danger,
// parce qu'une clé ajoutée sans être déclarée réveille comme une machine
// perdue (Q-T10-10-1). Le coût : un faux positif réveille.
func (e *Engine) SSHKeysUnknown(ctx context.Context, machineID, machineName string, fingerprints []string) {
	e.Open(ctx, Fact{
		Kind: KindSSHKeyUnknown, Severity: SeverityDanger,
		Object:    Object{Kind: ObjectMachine, ID: machineID, Name: machineName},
		MachineID: machineID,
		Details:   Details{Count: len(fingerprints), Target: listed(fingerprints)},
	})
}

// SSHKeysRecognized referme l'alerte : toutes les clés de la machine sont
// reconnues.
func (e *Engine) SSHKeysRecognized(ctx context.Context, machineID string) {
	e.Resolve(ctx, KindSSHKeyUnknown, Object{Kind: ObjectMachine, ID: machineID})
}

func listed(items []string) string {
	if len(items) <= maxListed {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:maxListed], ", ") + ", …"
}

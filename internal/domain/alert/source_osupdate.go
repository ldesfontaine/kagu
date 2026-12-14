package alert

import (
	"context"
	"time"
)

// Ce que l'entretien d'une machine constate (E1) : une mise à jour de
// sécurité, ou un redémarrage, qui attend depuis trop longtemps. Une alerte
// par machine et par type ; elle se ferme au relevé qui ne voit plus l'attente.

// SecurityPending ouvre l'alerte, ou la met à jour quand le compte change.
// Attention : la machine tourne, rien ne casse ; c'est un retard, pas une panne.
func (e *Engine) SecurityPending(ctx context.Context, machineID, machineName string, count int, since time.Time) {
	e.Open(ctx, Fact{
		Kind: KindOSSecurityPending, Severity: SeverityAttention,
		Object:    Object{Kind: ObjectMachine, ID: machineID, Name: machineName},
		MachineID: machineID,
		Details:   Details{Count: count, Since: since},
	})
}

// SecurityCleared referme l'alerte : le relevé ne voit plus de sécurité en attente.
func (e *Engine) SecurityCleared(ctx context.Context, machineID string) {
	e.Resolve(ctx, KindOSSecurityPending, Object{Kind: ObjectMachine, ID: machineID})
}

// RebootPending ouvre l'alerte d'un redémarrage qui attend.
func (e *Engine) RebootPending(ctx context.Context, machineID, machineName string, since time.Time) {
	e.Open(ctx, Fact{
		Kind: KindOSRebootPending, Severity: SeverityAttention,
		Object:    Object{Kind: ObjectMachine, ID: machineID, Name: machineName},
		MachineID: machineID,
		Details:   Details{Since: since},
	})
}

// RebootCleared referme l'alerte : le noyau qui tourne est le bon.
func (e *Engine) RebootCleared(ctx context.Context, machineID string) {
	e.Resolve(ctx, KindOSRebootPending, Object{Kind: ObjectMachine, ID: machineID})
}

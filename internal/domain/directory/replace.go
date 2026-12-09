package directory

import (
	"context"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// ErrReplaceByTaken : la machine qui prend la place en a déjà, des services ou
// un dépôt chez une destination externe. Elle reprend ceux de la machine perdue
// tels quels, dépôts compris : un dépôt par machine et par destination (R-E3-1).
var ErrReplaceByTaken = refusal.Conflict("directory.replace_by_taken", "the machine that takes the place already has services or an external backup: replace by a machine without them")

// ReplaceMachine passe les services de lost sur by : même identifiant, mêmes
// versions, même dossier (R-OBJ-12, R-OBJ-7, R-E3-11). C'est la seule écriture
// qui change la machine d'un service ; ses sauvegardes externes la suivent dans
// la même transaction. lost et by égaux (la machine Kagu restaurée, qui garde
// son identifiant) ne déplacent rien. Rend les services de by. Ce qui se
// restaure et se redéploie ensuite est l'affaire de l'appelant (restic).
func (d *Directory) ReplaceMachine(ctx context.Context, lostID, byID string) ([]Service, error) {
	moved := 0
	if lostID != byID {
		count, err := d.store.ReplaceMachine(ctx, lostID, byID, d.now())
		if err != nil {
			return nil, err
		}
		moved = count
		d.settle(ctx, lostID, byID)
		d.changed()
	}
	services, err := d.store.ListDeclaredServices(ctx, Filter{MachineID: byID})
	if err != nil {
		return nil, fmt.Errorf("list services of the machine: %w", err)
	}
	d.logger.Info("machine replaced", "lost", lostID, "by", byID, "services_moved", moved)
	d.auditor.Record(ctx, audit.Event{Action: audit.MachineReplace, ObjectID: lostID, Details: audit.Details{
		"by_machine_id": byID, "services_moved": fmt.Sprint(moved),
	}})
	return services, nil
}

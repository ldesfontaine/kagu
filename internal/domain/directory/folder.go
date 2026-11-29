package directory

import (
	"context"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// PlannedFolder rend le dossier du service sur sa machine, relatif à la
// racine : le sien s'il en a un (figé, R-OBJ-7) ; sinon celui que la prise
// en main lui donnera, <projet>/<service>-<environnement> (R-D1-7). Faux pour
// un service non rangé : sans projet, pas de dossier (R-D1-9).
func (s Service) PlannedFolder() (string, bool) {
	if s.HasFolder() {
		return s.Folder, true
	}
	if s.EnvironmentID == "" {
		return "", false
	}
	return agentwire.ServiceFolder(s.ProjectName, s.Name, s.EnvironmentName), true
}

// ManageService prend le service en main avant son premier déploiement : son
// dossier se fige et son projet Compose devient celui qui s'en déduit
// (R-D1-7) ; il passe en « managed », « declared » (R-D1-1). Un service déjà
// géré ou libre est rendu tel quel. Un nom qui ne fait pas un dossier (un
// ancien nom avec « _ ») est refusé : il se renomme d'abord.
func (d *Directory) ManageService(ctx context.Context, id string) (Service, error) {
	service, err := d.store.GetDeclaredService(ctx, id)
	if err != nil {
		return Service{}, err
	}
	if service.HasFolder() {
		return service, nil
	}
	folder, placed := service.PlannedFolder()
	if !placed {
		return Service{}, ErrManagedUnplaced
	}
	if !agentwire.IsServiceFolder(folder) {
		return Service{}, ErrNameInvalid
	}
	if err := d.store.ManageDeclaredService(ctx, id, folder, agentwire.ComposeProjectOf(folder), d.now()); err != nil {
		return Service{}, err
	}
	// L'audit est celui de l'ordre de déploiement qui suit (action.order).
	d.logger.Info("declared service managed", "service_id", id, "folder", folder)
	d.settle(ctx, service.MachineID)
	d.changed()
	return d.store.GetDeclaredService(ctx, id)
}

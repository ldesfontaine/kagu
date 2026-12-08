package directory

import (
	"context"
	"fmt"
	"time"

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

// ManageTrigger est le geste qui déclenche la prise en main (R-D1-1, ARB-18) :
// le premier « Déployer », puis « Prendre en main › Confirmer » (T06-14).
type ManageTrigger string

const (
	ManagedByDeploy   ManageTrigger = "deploy"
	ManagedByAdoption ManageTrigger = "adopt"
)

// Manage est ce que le store écrit d'une prise en main : le dossier figé, le
// projet Compose qui s'en déduit, et le dossier Compose d'avant quand il est
// connu (la prise en main d'un service lancé à la main, ARB-77 P10).
type Manage struct {
	ServiceID        string
	Folder           string
	ComposeProject   string
	FormerComposeDir string
	At               time.Time
}

// ManageService prend le service en main, la seule définition (R-D1-1) : son
// dossier se fige et son projet Compose devient celui qui s'en déduit
// (R-D1-7) ; il passe en « managed », « declared ». Un service déjà géré ou
// libre est rendu tel quel, sans audit. Un nom qui ne fait pas un dossier (un
// ancien nom avec « _ ») est refusé : il se renomme d'abord.
func (d *Directory) ManageService(ctx context.Context, id string, trigger ManageTrigger) (Service, error) {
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
	managed, err := d.store.GetDeclaredService(ctx, id)
	if err != nil {
		return Service{}, err
	}
	// Une écriture irréversible (R-OBJ-7), faite avant que l'ordre existe :
	// sa ligne à elle, même si l'envoi échoue ensuite (ARB-18).
	d.logger.Info("declared service managed", "service_id", id, "folder", folder, "trigger", string(trigger))
	d.auditor.Record(ctx, manageEvent(managed, trigger))
	d.settle(ctx, service.MachineID)
	d.changed()
	return managed, nil
}

// SetServiceLife pose la vie d'un service géré ou libre, depuis le résultat
// d'un ordre qui écrit son dossier (R-D1-1). Un service observé, ou parti,
// n'est pas touché. Un état de la machine, pas un geste : pas d'audit.
func (d *Directory) SetServiceLife(ctx context.Context, id string, life Life) error {
	changed, err := d.store.SetDeclaredServiceLife(ctx, id, life)
	if err != nil || !changed {
		return err
	}
	d.logger.Info("declared service life", "service_id", id, "life", string(life))
	d.changed()
	return nil
}

// HoldProxySubnet garde la /28 que le déploiement a tirée pour le réseau du
// service avec le proxy (R-D5-15), avant que l'ordre parte : le fichier
// rendu la cite (${proxy_subnet}), l'agent crée le réseau sur elle. Un état
// tiré par le serveur, pas un geste : pas d'audit.
func (d *Directory) HoldProxySubnet(ctx context.Context, id, subnet string) error {
	if !agentwire.IsProxySubnet(subnet) {
		return fmt.Errorf("hold proxy subnet: %q is not a /28 of a service network", subnet)
	}
	if err := d.store.HoldDeclaredServiceProxySubnet(ctx, id, subnet); err != nil {
		return err
	}
	d.logger.Info("proxy subnet held", "service_id", id, "proxy_subnet", subnet)
	return nil
}

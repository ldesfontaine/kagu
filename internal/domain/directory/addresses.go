package directory

import (
	"context"
	"errors"
	"time"
)

// AddressCheckPeriod : le verdict de chaque adresse se refait à ce rythme, en
// plus de chaque déploiement réussi et de « Vérifier ».
const AddressCheckPeriod = 30 * time.Minute

// addressCheckTimeout borne un verdict d'après un déploiement : trois lignes,
// dont deux attendent le réseau.
const addressCheckTimeout = 2 * time.Minute

// AddressJudge relève une adresse ; AddressChecker en est l'unique moteur.
type AddressJudge interface {
	Judge(ctx context.Context, address Address, machineAddresses []string) Verdict
}

// SetAddressJudge branche le moteur du verdict ; sans lui, une adresse reste
// sans relevé.
func (d *Directory) SetAddressJudge(judge AddressJudge) {
	d.judge = judge
}

// CheckAddresses refait le verdict de chaque adresse d'un service et le garde ;
// ErrNotFound si le service n'existe pas. C'est une lecture : rien n'est écrit
// sur une machine, et le dernier relevé écrase le précédent.
func (d *Directory) CheckAddresses(ctx context.Context, serviceID string) ([]Address, error) {
	service, err := d.store.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return nil, err
	}
	addresses, err := d.store.ListAddresses(ctx, serviceID)
	if err != nil {
		return nil, err
	}
	return d.judgeAddresses(ctx, service, addresses)
}

func (d *Directory) judgeAddresses(ctx context.Context, service Service, addresses []Address) ([]Address, error) {
	if d.judge == nil || len(addresses) == 0 {
		return addresses, nil
	}
	machineAddresses, err := d.machineAddresses(ctx, service.MachineID)
	if err != nil {
		return nil, err
	}
	for index := range addresses {
		verdict := d.judge.Judge(ctx, addresses[index], machineAddresses)
		if err := d.store.SaveAddressVerdict(ctx, addresses[index].ID, verdict); err != nil {
			return nil, err
		}
		addresses[index].Verdict = &verdict
	}
	d.changed()
	return addresses, nil
}

func (d *Directory) machineAddresses(ctx context.Context, machineID string) ([]string, error) {
	address, err := d.store.MachineAddress(ctx, machineID)
	if err != nil || address == "" {
		return nil, err
	}
	return []string{address}, nil
}

// SetSpawner donne à l'annuaire qui lance le verdict d'après un déploiement :
// serve le fait tourner comme une de ses boucles, avec son contexte, qu'il
// attend avant de fermer la base. Sans lui, un déploiement réussi ne relance
// rien.
func (d *Directory) SetSpawner(spawn func(work func(ctx context.Context))) {
	d.spawn = spawn
}

// ServiceDeployed refait le verdict des adresses d'un service dont le
// déploiement vient de réussir, sans retenir l'appelant : le rapport de
// l'agent n'attend pas le réseau. Le travail porte le contexte de serve : à
// l'arrêt il s'interrompt et n'écrit rien.
func (d *Directory) ServiceDeployed(serviceID string) {
	if d.spawn == nil {
		return
	}
	d.spawn(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, addressCheckTimeout)
		defer cancel()
		if ctx.Err() != nil {
			return
		}
		if _, err := d.CheckAddresses(ctx, serviceID); err != nil && !errors.Is(err, ErrNotFound) {
			d.logger.Warn("check addresses after deploy", "service_id", serviceID, "error", err)
		}
	})
}

// WatchAddresses refait le verdict de toutes les adresses au démarrage puis
// toutes les AddressCheckPeriod, jusqu'à l'annulation du contexte. Le verdict
// d'une adresse qui échoue ne retient ni les autres ni le tour suivant.
func (d *Directory) WatchAddresses(ctx context.Context) {
	for {
		d.checkAllAddresses(ctx)
		if !d.pause(ctx, AddressCheckPeriod) {
			return
		}
	}
}

func (d *Directory) checkAllAddresses(ctx context.Context) {
	services, err := d.store.ListDeclaredServices(ctx, Filter{})
	if err != nil {
		d.logger.Warn("list services to check addresses", "error", err)
		return
	}
	for _, service := range services {
		if ctx.Err() != nil {
			return
		}
		if _, err := d.CheckAddresses(ctx, service.ID); err != nil && !errors.Is(err, ErrNotFound) {
			d.logger.Warn("check addresses", "service_id", service.ID, "error", err)
		}
	}
}

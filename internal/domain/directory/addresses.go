package directory

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// ErrInterfaceHostMissing : public_url ne nomme pas d'hôte à juger.
var ErrInterfaceHostMissing = refusal.Conflict("directory.interface_host_missing", "public_url names no host to check")

// AddressCheckPeriod : le verdict de chaque adresse se refait à ce rythme, en
// plus de chaque déploiement réussi et de « Vérifier ».
const AddressCheckPeriod = 30 * time.Minute

// addressCheckTimeout borne un verdict d'après un déploiement : trois lignes,
// dont deux attendent le réseau.
const addressCheckTimeout = 2 * time.Minute

// AddressJudge relève une adresse ; AddressChecker en est l'unique moteur.
type AddressJudge interface {
	Judge(ctx context.Context, address Address, machine MachineReach) Verdict
	JudgeName(ctx context.Context, host string, machine MachineReach) VerdictLine
	CheckBaseDomain(ctx context.Context, machine MachineReach) BaseDomainVerdict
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
	machine, err := d.store.MachineReach(ctx, service.MachineID)
	if err != nil {
		return nil, err
	}
	machine.SSOHosts, err = d.ssoHostsOf(ctx, service.MachineID)
	if err != nil {
		return nil, err
	}
	inMain, err := d.InMainEnvironment(ctx, service)
	if err != nil {
		return nil, err
	}
	for index := range addresses {
		addresses[index].InMain = inMain
		verdict := d.judge.Judge(ctx, addresses[index], machine)
		if err := d.store.SaveAddressVerdict(ctx, addresses[index].ID, verdict); err != nil {
			return nil, err
		}
		addresses[index].Verdict = &verdict
	}
	d.changed()
	return addresses, nil
}

// ssoHostsOf rend les hôtes des adresses des services de la machine qui
// fournissent sso : les seuls où une adresse SSO peut renvoyer ses visiteurs.
func (d *Directory) ssoHostsOf(ctx context.Context, machineID string) ([]string, error) {
	services, err := d.store.ListDeclaredServices(ctx, Filter{MachineID: machineID})
	if err != nil {
		return nil, err
	}
	var hosts []string
	for _, service := range services {
		if !slices.Contains(service.Provides, CapabilitySSO) {
			continue
		}
		addresses, err := d.store.ListAddresses(ctx, service.ID)
		if err != nil {
			return nil, err
		}
		for _, address := range addresses {
			hosts = append(hosts, address.Host)
		}
	}
	return hosts, nil
}

// JudgeInterface relève l'adresse de l'interface (l'hôte de public_url) sur
// la machine qui la sert : la ligne « Nom » seule quand nameOnly, les trois
// sinon. Rien n'est gardé : l'interface n'est pas une adresse en base. Sans
// moteur, le relevé n'est pas fait (idle).
func (d *Directory) JudgeInterface(ctx context.Context, machineID string, nameOnly bool) (Verdict, error) {
	if d.interfaceHost == "" {
		return Verdict{}, ErrInterfaceHostMissing
	}
	idle := VerdictLine{Tone: ToneIdle}
	verdict := Verdict{Name: idle, Certificate: CertificateLine{VerdictLine: idle}, Answer: AnswerLine{VerdictLine: idle}}
	if d.judge == nil {
		return verdict, nil
	}
	machine, err := d.store.MachineReach(ctx, machineID)
	if err != nil {
		return Verdict{}, err
	}
	if nameOnly {
		verdict.Name = d.judge.JudgeName(ctx, d.interfaceHost, machine)
		return verdict, nil
	}
	return d.judge.Judge(ctx, Address{Host: d.interfaceHost, Path: DefaultAddressPath}, machine), nil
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

package directory

import (
	"context"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/ldesfontaine/kagu/internal/fact/auth"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/htpasswd"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/registry"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Ce qu'une adresse demande devant son service (D5 R-D5-20, R-D5-21,
// R-ADR-10) : ne pas être indexée, passer par le SSO de la machine, ou un
// mot de passe. « Ne pas indexer » n'est pas protéger : l'adresse reste
// ouverte à qui la connaît.

var (
	ErrAddressSSOUnavailable     = refusal.Conflict("address.sso_unavailable", "no SSO that can guard an address runs on the machine of the service")
	ErrAddressSSOGuardsItself    = refusal.Conflict("address.sso_guards_itself", "an address of the service that provides the SSO cannot be guarded by it: its sign-in page would lock itself")
	ErrAddressPasswordWithSSO    = refusal.Conflict("address.password_with_sso", "the machine of the service has a SSO: protect the address by the SSO, not by a password")
	ErrAddressBasicUserInvalid   = refusal.Invalid("address.basic_user_invalid", "the user name holds lowercase letters, digits and dashes, and starts with a letter or a digit")
	ErrAddressPasswordInvalid    = refusal.Invalid("address.password_invalid", "the password holds 12 characters or more, 72 bytes at most, on one line")
	ErrAddressPasswordMissing    = refusal.Invalid("address.password_missing", "a new user name of an address routed by the proxy of the machine needs its password")
	ErrAddressPasswordNotWritten = refusal.Invalid("address.password_not_written", "the address is held by a proxy already in place: no password is sent, the users file is created by hand")
)

// AddressProtection est ce qu'on demande devant une adresse : le SSO de la
// machine, ou un utilisateur et son mot de passe (BasicUser vide : aucun).
type AddressProtection struct {
	SSO       bool
	BasicUser string
}

// ProtectionOffer dit ce que la fiche offre sur les adresses d'un service :
// le SSO quand la machine en a un que Kagu sait mettre devant une adresse,
// le mot de passe sinon (R-D5-21 : avec un SSO, le SSO le remplace).
type ProtectionOffer struct {
	SSO      bool
	Password bool
}

// SSOGuard est le SSO d'une machine que Kagu met devant une adresse : son
// produit (shape.SSO*) et le conteneur que le proxy joint.
type SSOGuard struct {
	Product   string
	Container string
}

// SSOOf rend le SSO d'une machine, d'après ses services : un seul service
// qui fournit sso, et une seule de ses unités reconnue à son image comme un
// SSO dont Kagu sait écrire la vérification. Sinon, nil.
func SSOOf(machineServices []Service) *SSOGuard {
	var found []SSOGuard
	for _, service := range machineServices {
		if !slices.Contains(service.Provides, CapabilitySSO) {
			continue
		}
		for _, unit := range service.Units {
			if product := ssoOfUnit(unit); product != "" {
				container, _ := containerOf(service, unit.Name)
				found = append(found, SSOGuard{Product: product, Container: container})
			}
		}
	}
	if len(found) != 1 {
		return nil
	}
	return &found[0]
}

func ssoOfUnit(unit Unit) string {
	reference, err := registry.Parse(unit.Image)
	if err != nil {
		return ""
	}
	facts, _ := shape.FactsOfImage(reference.Repository, reference.ShortName())
	return facts.SSO
}

// ProtectionOfferOf rend ce que la fiche offre, d'après les services de la
// machine.
func ProtectionOfferOf(machineServices []Service) ProtectionOffer {
	hasSSO := SSOOf(machineServices) != nil
	return ProtectionOffer{SSO: hasSSO, Password: !hasSSO}
}

// RouteSSOOf rend le SSO que l'ordre porte pour une adresse qui le demande.
func (g SSOGuard) RouteSSOOf() *agentwire.RouteSSO {
	return &agentwire.RouteSSO{Product: g.Product, Container: g.Container}
}

// InMainEnvironment dit si le service est dans l'environnement principal de
// son projet ; un service rangé nulle part y est compté : il n'est la
// préproduction de rien.
func (d *Directory) InMainEnvironment(ctx context.Context, service Service) (bool, error) {
	if service.EnvironmentID == "" {
		return true, nil
	}
	project, err := d.store.GetProject(ctx, service.ProjectID)
	if err != nil {
		return false, err
	}
	_, environment, err := EnvironmentOf([]Project{project}, service.EnvironmentID)
	if err != nil {
		return false, err
	}
	return environment.Main, nil
}

// NoIndexAtBirth est la case « Ne pas indexer » d'une adresse qui naît
// (R-D5-20) : cochée hors de l'environnement principal, décochée pour lui.
// Copier, promouvoir ou ranger ailleurs ne la recalcule jamais.
func NoIndexAtBirth(inMain bool) bool {
	return !inMain
}

// SetAddressNoIndex coche ou décoche « Ne pas indexer » (service.address.update,
// niveau 1) et rend l'adresse d'avant le geste : l'audit garde l'ancienne
// valeur, le verbe s'inverse lui-même. Rien n'est écrit sur une machine :
// la route suit au prochain déploiement, le verdict le dit d'ici là.
func (d *Directory) SetAddressNoIndex(ctx context.Context, serviceID, addressID string, noIndex bool) (Address, error) {
	service, before, err := d.serviceAddress(ctx, serviceID, addressID)
	if err != nil {
		return Address{}, err
	}
	after := before
	after.NoIndex = noIndex
	if err := d.store.UpdateAddressProtection(ctx, after); err != nil {
		return Address{}, err
	}
	event := addressEvent(audit.ServiceAddressUpdate, service, after)
	event.Details["noindex"] = strconv.FormatBool(noIndex)
	event.Details["previous_noindex"] = strconv.FormatBool(before.NoIndex)
	d.auditor.Record(ctx, event)
	d.changed()
	return before, nil
}

// JudgeAddressProtection juge, sans rien écrire, ce que ProtectAddress
// écrirait, et rend le service et l'adresse d'avant. Un envoi qui doit partir
// avant l'écriture (deploy.ProtectAddress) juge ici, puis écrit après.
func (d *Directory) JudgeAddressProtection(ctx context.Context, serviceID, addressID string, protection AddressProtection, password string) (Service, Address, error) {
	service, before, err := d.serviceAddress(ctx, serviceID, addressID)
	if err != nil {
		return Service{}, Address{}, err
	}
	machineServices, err := d.store.ListDeclaredServices(ctx, Filter{MachineID: service.MachineID})
	if err != nil {
		return Service{}, Address{}, err
	}
	if err := JudgeProtection(service, before, protection, password, ProtectionOfferOf(machineServices)); err != nil {
		return Service{}, Address{}, err
	}
	return service, before, nil
}

// ProtectAddress pose le SSO ou l'utilisateur d'une adresse (niveau 3 : la
// personne connectée, aucun jeton). password n'est que jugé, jamais écrit ni
// audité : pour une adresse que Kagu route, l'appelant l'envoie dans le
// secret de l'ordre (R-D5-21). Il rend l'adresse écrite.
func (d *Directory) ProtectAddress(ctx context.Context, serviceID, addressID string, protection AddressProtection, password string) (Address, error) {
	service, before, err := d.JudgeAddressProtection(ctx, serviceID, addressID, protection, password)
	if err != nil {
		return Address{}, err
	}
	after := before
	after.SSO, after.BasicUser = protection.SSO, protection.BasicUser
	if err := d.store.UpdateAddressProtection(ctx, after); err != nil {
		return Address{}, err
	}
	event := addressEvent(audit.ServiceAddressProtect, service, after)
	event.Details["sso"] = strconv.FormatBool(after.SSO)
	event.Details["basic_user"] = after.BasicUser
	event.Details["password_sent"] = strconv.FormatBool(password != "")
	d.auditor.Record(ctx, event)
	d.changed()
	return after, nil
}

// JudgeProtection est le juge unique de ce qu'on demande devant une adresse
// du service donné.
// Le SSO et le mot de passe ne vont pas ensemble ; chacun n'est admis que
// si la fiche l'offre (un mot de passe déjà posé peut toujours se retirer).
// Un mot de passe ne part que vers une adresse que Kagu route ; un nouvel
// utilisateur d'une telle adresse l'exige.
func JudgeProtection(service Service, address Address, protection AddressProtection, password string, offer ProtectionOffer) error {
	switch {
	case protection.SSO && protection.BasicUser != "":
		return ErrAddressPasswordWithSSO
	case protection.SSO && !offer.SSO:
		return ErrAddressSSOUnavailable
	case protection.SSO && slices.Contains(service.Provides, CapabilitySSO):
		return ErrAddressSSOGuardsItself
	case protection.BasicUser != "" && !offer.Password:
		return ErrAddressPasswordWithSSO
	case protection.BasicUser != "" && !htpasswd.IsUser(protection.BasicUser):
		return ErrAddressBasicUserInvalid
	case password != "" && protection.BasicUser == "":
		return ErrAddressBasicUserInvalid
	case password != "" && address.Kind != AddressRouted:
		return ErrAddressPasswordNotWritten
	case password != "" && !isAddressPassword(password):
		return ErrAddressPasswordInvalid
	case password == "" && address.Kind == AddressRouted && protection.BasicUser != "" && protection.BasicUser != address.BasicUser:
		return ErrAddressPasswordMissing
	}
	return nil
}

// isAddressPassword : la longueur d'un mot de passe de personne
// (auth.MinPasswordLength), et la forme que l'agent admet.
func isAddressPassword(password string) bool {
	return utf8.RuneCountInString(password) >= auth.MinPasswordLength && agentwire.IsBasicPassword(password)
}

// serviceAddress lit le service et une de ses adresses ; ErrAddressNotFound
// si elle n'est pas la sienne.
func (d *Directory) serviceAddress(ctx context.Context, serviceID, addressID string) (Service, Address, error) {
	service, err := d.store.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return Service{}, Address{}, err
	}
	addresses, err := d.store.ListAddresses(ctx, serviceID)
	if err != nil {
		return Service{}, Address{}, err
	}
	for _, address := range addresses {
		if address.ID == addressID {
			return service, address, nil
		}
	}
	return Service{}, Address{}, ErrAddressNotFound
}

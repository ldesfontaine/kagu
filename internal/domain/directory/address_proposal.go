package directory

import (
	"context"
	"strings"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// ProposeAddress rend l'adresse proposée d'un service sous le domaine de base
// de sa machine (R-D5-6) : <service>.<base> dans l'environnement principal,
// <service>-<env>.<base> dans un autre, et <projet>-<service> à la place de
// <service> quand le projet porte un autre nom (R-D1-7). Un service non rangé
// est proposé comme dans le principal. Faux sans domaine de base ou pour un
// nom de service invalide. Rien n'est comparé : un hôte déjà pris se refuse à
// l'écriture (address.host_taken).
func ProposeAddress(baseDomain, service, project, environment string, main bool) (string, bool) {
	if baseDomain == "" || shape.ServiceName(service) != nil {
		return "", false
	}
	// Les bornes des noms courts tiennent le label sous 63 caractères ;
	// Suffixed le garde quand même (une étiquette DNS, comme un nom de machine).
	label := service
	if project != "" && project != service {
		label = shape.Suffixed(project, service, shape.MaxMachineName)
	}
	if environment != "" && !main {
		label = shape.Suffixed(label, environment, shape.MaxMachineName)
	}
	host := label + "." + baseDomain
	if !machine.IsHostname(host) {
		return "", false
	}
	return host, true
}

// CopiedHost rend l'hôte que prend l'adresse d'un service copié (R-C2-4) :
// le premier label de l'hôte de la source, suffixé de l'environnement, sous le
// domaine de base de la machine choisie. Faux sans domaine de base ou pour un
// hôte qui n'a pas de forme de nom. Jamais l'hôte de la source : le suffixe
// s'ajoute toujours.
func CopiedHost(sourceHost, environment, baseDomain string) (string, bool) {
	label, _, _ := strings.Cut(sourceHost, ".")
	if baseDomain == "" || label == "" {
		return "", false
	}
	host := shape.Suffixed(label, environment, shape.MaxMachineName) + "." + baseDomain
	if !machine.IsHostname(host) {
		return "", false
	}
	return host, true
}

// ProposedAddress rend l'adresse proposée d'un service déclaré ; vide quand
// sa machine n'a pas de domaine de base.
func (d *Directory) ProposedAddress(ctx context.Context, service Service) (string, error) {
	return d.ProposeAddressFor(ctx, service.MachineID, service.ProjectID, service.EnvironmentID, service.Name)
}

// ProposeAddressFor rend l'adresse qu'un service de ce nom recevrait sur
// cette machine, dans cet environnement de ce projet (vides : non rangé) ;
// vide sans domaine de base. machine.ErrNotFound pour une machine inconnue,
// ErrProjectNotFound ou ErrEnvironmentNotFound pour un rangement inconnu.
func (d *Directory) ProposeAddressFor(ctx context.Context, machineID, projectID, environmentID, name string) (string, error) {
	reach, err := d.store.MachineReach(ctx, machineID)
	if err != nil {
		return "", err
	}
	project, environment, main := "", "", false
	if environmentID != "" {
		owner, err := d.store.GetProject(ctx, projectID)
		if err != nil {
			return "", err
		}
		_, found, err := EnvironmentOf([]Project{owner}, environmentID)
		if err != nil {
			return "", err
		}
		project, environment, main = owner.Name, found.Name, found.Main
	}
	host, _ := ProposeAddress(reach.BaseDomain, name, project, environment, main)
	return host, nil
}

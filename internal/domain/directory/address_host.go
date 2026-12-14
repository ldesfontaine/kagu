package directory

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/egress"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Les refus d'une adresse (R-D5-16, R-ADR-8). L'hôte de l'interface et l'hôte
// d'un autre service se refusent à une personne comme à un jeton, et à
// l'application d'un fichier : un seul juge, JudgeAddress.
var (
	ErrAddressHostInvalid  = refusal.Invalid("address.host_invalid", "address host must be an ASCII domain name or an IP address, written without scheme, path or credentials; an accented name is written in its xn-- form")
	ErrAddressPathInvalid  = refusal.Invalid("address.path_invalid", "address path must start with a slash and hold no space, query or fragment")
	ErrAddressHostReserved = refusal.Conflict("address.host_reserved", "address host is the host of the interface, whatever the path")
	ErrAddressHostTaken    = refusal.Conflict("address.host_taken", "address host belongs to another service")
	ErrAddressTaken        = refusal.Conflict("address.taken", "address already exists")
	// La plage réservée de la machine n'a pas de /28 libre pour le réseau
	// d'un service avec le proxy (R-D5-15), ou n'est pas réglée : rien ne
	// part.
	ErrProxyRangeFull  = refusal.Conflict("address.proxy_range_full", "the services range of the machine has no free /28 for the network of this service with the proxy, or is not set")
	ErrAddressNotFound = fmt.Errorf("address not found: %w", ErrNotFound)
)

// MaxAddressPathLength borne le chemin d'une adresse.
const MaxAddressPathLength = 200

// AddressRequest est ce qu'on demande d'ajouter : un hôte et un chemin, tels
// que la personne ou le jeton les a écrits.
type AddressRequest struct {
	Host string
	Path string
}

// SetInterfaceURL dit à l'annuaire l'adresse publique de l'interface : son
// hôte est réservé (R-ADR-8). Sans adresse publique, rien n'est réservé.
func (d *Directory) SetInterfaceURL(publicURL string) {
	d.interfaceHost, _, _ = AddressOfURL(publicURL)
}

// InterfaceHost rend l'hôte canonique de l'interface ; vide sans adresse
// publique.
func (d *Directory) InterfaceHost() string {
	return d.interfaceHost
}

// JudgeAddress est le juge unique d'une adresse demandée : la forme de l'hôte
// et du chemin, puis l'hôte de l'interface, quel que soit le chemin. Il rend
// la demande sous sa forme canonique. Que l'hôte soit tenu par un autre
// service, la base seule le juge à l'écriture (address_hosts) ; CheckAddress
// le lit d'avance, pour qu'un refus ne se dépose pas en demande.
func (d *Directory) JudgeAddress(request AddressRequest) (AddressRequest, error) {
	host := shape.CanonicalHost(request.Host)
	if host == "" {
		return AddressRequest{}, ErrAddressHostInvalid
	}
	if host == d.interfaceHost {
		return AddressRequest{}, ErrAddressHostReserved
	}
	// Une adresse de service n'a pas de port : c'est celui du service.
	if egress.HasPort(request.Host) {
		return AddressRequest{}, ErrAddressHostInvalid
	}
	path := request.Path
	if path == "" {
		path = DefaultAddressPath
	}
	if !validAddressPath(path) {
		return AddressRequest{}, ErrAddressPathInvalid
	}
	return AddressRequest{Host: host, Path: path}, nil
}

func validAddressPath(path string) bool {
	if len(path) > MaxAddressPathLength || !strings.HasPrefix(path, "/") {
		return false
	}
	for _, character := range path {
		if character <= ' ' || character >= 0x7f || character == '?' || character == '#' {
			return false
		}
	}
	return true
}

// CheckAddress juge une demande d'ajout sans rien écrire : le service existe,
// JudgeAddress, et l'hôte n'est pas tenu par un autre service. Le jeton qui
// demande est jugé ainsi avant que sa demande ne soit déposée.
func (d *Directory) CheckAddress(ctx context.Context, serviceID string, request AddressRequest) (AddressRequest, error) {
	if _, err := d.store.GetDeclaredService(ctx, serviceID); err != nil {
		return AddressRequest{}, err
	}
	judged, err := d.JudgeAddress(request)
	if err != nil {
		return AddressRequest{}, err
	}
	holder, err := d.store.AddressHostHolder(ctx, judged.Host)
	if err != nil {
		return AddressRequest{}, err
	}
	if err := hostTakenBy(holder, serviceID); err != nil {
		return AddressRequest{}, err
	}
	return judged, nil
}

// hostTakenBy est la règle « un hôte, un service » : l'hôte que tient un
// autre que owner est refusé. holder vide : personne ne le tient.
func hostTakenBy(holder, owner string) error {
	if holder != "" && holder != owner {
		return ErrAddressHostTaken
	}
	return nil
}

// JudgeClaim juge une adresse qu'un service demande, sans base : JudgeAddress,
// puis hostTakenBy contre les hôtes tenus (hôte canonique -> identifiant du
// service). C'est le juge d'un fichier, dont les services ne sont pas tous
// écrits : owner peut être l'identifiant d'un service que le plan crée. Il
// rend la demande canonique et ne note rien ; l'appelant range l'hôte dans
// held quand il garde la demande.
func (d *Directory) JudgeClaim(held map[string]string, owner string, request AddressRequest) (AddressRequest, error) {
	judged, err := d.JudgeAddress(request)
	if err != nil {
		return AddressRequest{}, err
	}
	if err := hostTakenBy(held[judged.Host], owner); err != nil {
		return AddressRequest{}, err
	}
	return judged, nil
}

// AddressUnderBaseDomain dit si l'hôte est sous le domaine de base de la
// machine du service (R-D5-16) : un hôte sous ce domaine tombe dans
// l'enregistrement générique que la personne a posé, un autre non. Le domaine
// lui-même et un nom qui ne le prolonge pas par un label entier n'y sont pas
// (evilapps.example.org n'est pas sous apps.example.org) ; sans domaine de
// base, aucun hôte ne l'est. host est la forme de JudgeAddress.
func (d *Directory) AddressUnderBaseDomain(ctx context.Context, serviceID, host string) (bool, error) {
	service, err := d.store.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return false, err
	}
	return d.HostUnderBaseDomainOf(ctx, service.MachineID, host)
}

// HostIsProtected dit si une adresse du service sur cet hôte porte le SSO ou
// un mot de passe (R-D5-21) : la protection est posée par adresse, mais
// l'hôte entier en hérite pour un jeton (R-D5-16, ARB-ETAPE-T07), car un
// chemin plus long, nu, passerait devant un chemin protégé. Elle rend la
// première protection trouvée, pour que la demande la nomme. host est la
// forme de JudgeAddress ; un hôte sans adresse n'est pas protégé.
func (d *Directory) HostIsProtected(ctx context.Context, serviceID, host string) (bool, AddressProtection, error) {
	if _, err := d.store.GetDeclaredService(ctx, serviceID); err != nil {
		return false, AddressProtection{}, err
	}
	addresses, err := d.store.ListAddresses(ctx, serviceID)
	if err != nil {
		return false, AddressProtection{}, err
	}
	for _, address := range addresses {
		if address.Host == host && (address.SSO || address.BasicUser != "") {
			return true, AddressProtection{SSO: address.SSO, BasicUser: address.BasicUser}, nil
		}
	}
	return false, AddressProtection{}, nil
}

// AddressOf rend une adresse du service ; ErrAddressNotFound si elle n'est
// pas la sienne.
func (d *Directory) AddressOf(ctx context.Context, serviceID, addressID string) (Address, error) {
	_, address, err := d.serviceAddress(ctx, serviceID, addressID)
	return address, err
}

// HostUnderBaseDomainOf est le même jugement pour une machine, quand le
// service n'existe pas encore : celui d'un service que le plan d'un fichier
// crée.
func (d *Directory) HostUnderBaseDomainOf(ctx context.Context, machineID, host string) (bool, error) {
	reach, err := d.store.MachineReach(ctx, machineID)
	if err != nil {
		return false, err
	}
	return shape.IsBelow(host, reach.BaseDomain), nil
}

// AddAddress ajoute une adresse à un service. Avant T07-07, Kagu n'écrit
// aucune route : l'adresse est « checked ». L'hôte pris par un autre service
// se refuse par la clé primaire d'address_hosts, jamais par une lecture
// avant : deux ajouts du même nom n'ont qu'un gagnant. Elle naît avec la
// case « Ne pas indexer » de son environnement (NoIndexAtBirth).
func (d *Directory) AddAddress(ctx context.Context, serviceID string, request AddressRequest) (Address, error) {
	service, err := d.store.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return Address{}, err
	}
	judged, err := d.JudgeAddress(request)
	if err != nil {
		return Address{}, err
	}
	inMain, err := d.InMainEnvironment(ctx, service)
	if err != nil {
		return Address{}, err
	}
	address, err := d.newCheckedAddress(serviceID, judged, NoIndexAtBirth(inMain))
	if err != nil {
		return Address{}, err
	}
	if err := d.store.InsertAddress(ctx, address); err != nil {
		return Address{}, err
	}
	d.auditor.Record(ctx, addressEvent(audit.ServiceAddressAdd, service, address))
	d.changed()
	return address, nil
}

// newCheckedAddress est l'adresse d'un service, vérifiée seulement, telle que
// JudgeAddress l'a mise en forme.
func (d *Directory) newCheckedAddress(serviceID string, judged AddressRequest, noIndex bool) (Address, error) {
	suffix, err := ident.New()
	if err != nil {
		return Address{}, err
	}
	return Address{
		ID: AddressPrefix + suffix, ServiceID: serviceID, Host: judged.Host, Path: judged.Path,
		Kind: AddressChecked, NoIndex: noIndex, CreatedAt: d.now(),
	}, nil
}

// RemoveAddress retire une adresse d'un service ; ErrAddressNotFound si elle
// n'est pas la sienne. L'hôte se libère avec sa dernière adresse.
func (d *Directory) RemoveAddress(ctx context.Context, serviceID, addressID string) error {
	service, found, err := d.serviceAddress(ctx, serviceID, addressID)
	if err != nil {
		return err
	}
	if err := d.store.DeleteAddress(ctx, found); err != nil {
		return err
	}
	d.auditor.Record(ctx, addressEvent(audit.ServiceAddressRemove, service, found))
	d.changed()
	return nil
}

func addressEvent(action audit.Action, service Service, address Address) audit.Event {
	return audit.Event{
		Action: action, ObjectID: service.ID, ObjectName: service.Name,
		Details: audit.Details{
			"address_id": address.ID, "host": address.Host, "path": address.Path, "kind": string(address.Kind),
			"noindex": strconv.FormatBool(address.NoIndex),
		},
	}
}

// AddressOnInterface est une adresse qui porte l'hôte de l'interface : née
// avant que l'hôte soit réservé (la migration des public_url l'a créée), elle
// reste en base jusqu'au geste d'une personne et se montre « à traiter ».
type AddressOnInterface struct {
	AddressID   string
	ServiceID   string
	ServiceName string
	Host        string
	Path        string
	Since       time.Time
}

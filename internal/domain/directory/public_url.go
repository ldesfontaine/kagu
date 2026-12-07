package directory

import (
	"context"
	"slices"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// ErrPublicURLNotWritten : public_url n'est plus écrite (D5, ARB-33) ; l'adresse
// d'un service est une Adresse (service.address.add, le champ addresses du
// fichier). Reçue par l'API, un jeton ou un fichier, elle est refusée plutôt
// que lue et perdue sans bruit.
var ErrPublicURLNotWritten = refusal.Invalid("directory.public_url_not_written", "public_url is no longer written: give the service an address")

// CheckPublicURLNotWritten juge la public_url qu'une requête ou un fichier
// porte. Vide, ou égale à celle que la base garde (un export renvoyé tel quel,
// un service d'avant les adresses), elle ne dit rien de neuf ; toute autre
// valeur est refusée. kept est vide pour un service qui n'existe pas encore.
func CheckPublicURLNotWritten(sent, kept string) error {
	if sent == "" || sent == kept {
		return nil
	}
	return ErrPublicURLNotWritten
}

// ErrPublicURLSettled : la public_url du service est vide ou une de ses
// adresses la reprend déjà ; rien à régler (ListUnmigratedAddresses ne le
// cite pas).
var ErrPublicURLSettled = refusal.Conflict("directory.public_url_settled", "the service has no public_url left to settle: it is empty or one of its addresses already holds it")

// PublicURLSettlement dit ce que le geste fera de la public_url héritée d'un
// service que la liste « à traiter » cite (address_unmigrated).
type PublicURLSettlement string

const (
	// SettlementNone : rien à régler.
	SettlementNone PublicURLSettlement = ""
	// SettlementTake : la public_url devient une adresse du service, puis
	// s'efface. Possible quand son hôte se lit et que personne d'autre ne le
	// tient.
	SettlementTake PublicURLSettlement = "take"
	// SettlementClear : la public_url s'efface seule (illisible, hôte tenu par
	// un autre ou réservé à l'interface).
	SettlementClear PublicURLSettlement = "clear"
)

// SettlementOfPublicURL dit ce que SettlePublicURL fera du service, sans rien
// écrire : l'API le rend pour que l'écran nomme le geste sans le recalculer.
func (d *Directory) SettlementOfPublicURL(ctx context.Context, serviceID string) (PublicURLSettlement, error) {
	settlement, _, _, err := d.planSettlement(ctx, serviceID)
	return settlement, err
}

// planSettlement juge un service : la liste « à traiter » dit s'il y a
// quelque chose à régler (une seule définition de « non repris »), puis le
// juge d'adresse, CheckAddress, dit si la public_url peut devenir son adresse.
func (d *Directory) planSettlement(ctx context.Context, serviceID string) (PublicURLSettlement, Service, AddressRequest, error) {
	service, err := d.store.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return SettlementNone, Service{}, AddressRequest{}, err
	}
	unmigrated, err := d.store.ListUnmigratedAddresses(ctx)
	if err != nil {
		return SettlementNone, Service{}, AddressRequest{}, err
	}
	if !slices.ContainsFunc(unmigrated, func(listed UnmigratedAddress) bool { return listed.ServiceID == serviceID }) {
		return SettlementNone, service, AddressRequest{}, nil
	}
	host, path, readable := AddressOfURL(service.PublicURL)
	if !readable {
		return SettlementClear, service, AddressRequest{}, nil
	}
	judged, err := d.CheckAddress(ctx, serviceID, AddressRequest{Host: host, Path: path})
	if _, refused := refusal.KeyOf(err); refused {
		return SettlementClear, service, AddressRequest{}, nil
	}
	if err != nil {
		return SettlementNone, Service{}, AddressRequest{}, err
	}
	return SettlementTake, service, judged, nil
}

// SettlePublicURL éteint la ligne « à traiter » d'une public_url héritée
// (ARB-84) : elle devient l'adresse du service quand elle le peut, puis
// s'efface. C'est un geste de personne seule (niveau 3) : il efface une
// valeur que rien ne garde ailleurs. ErrPublicURLSettled s'il n'y a rien à
// régler.
func (d *Directory) SettlePublicURL(ctx context.Context, serviceID string) (PublicURLSettlement, error) {
	settlement, service, claim, err := d.planSettlement(ctx, serviceID)
	if err != nil {
		return SettlementNone, err
	}
	if settlement == SettlementNone {
		return SettlementNone, ErrPublicURLSettled
	}
	if settlement == SettlementTake {
		if _, err := d.AddAddress(ctx, serviceID, claim); err != nil {
			return SettlementNone, err
		}
	}
	if err := d.store.ClearPublicURL(ctx, serviceID, d.now()); err != nil {
		return SettlementNone, err
	}
	// Jamais la valeur brute : une public_url peut porter des identifiants.
	details := audit.Details{"outcome": string(settlement)}
	if host, path, readable := AddressOfURL(service.PublicURL); readable {
		details["host"], details["path"] = host, path
	}
	d.auditor.Record(ctx, audit.Event{Action: audit.ServicePublicURLSettle, ObjectID: service.ID, ObjectName: service.Name, Details: details})
	d.changed()
	return settlement, nil
}

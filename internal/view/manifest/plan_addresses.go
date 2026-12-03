package manifest

import (
	"context"
	"slices"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// addressStep est ce que le plan fait des adresses d'un service. Le fichier
// qui porte « addresses » dit toutes les adresses du service ; sans la clé,
// elles restent telles quelles (Given faux).
type addressStep struct {
	Given bool
	// Wanted : les adresses d'après, sous leur forme canonique.
	Wanted []directory.AddressRequest
	// Before : celles que le plan a vues, avec leur identifiant.
	Before []directory.Address
	// Added : ce que l'écriture ajoute, pour le signal hors domaine de base.
	Added []directory.AddressRequest
}

// changes dit que l'écriture ajoute ou retire une adresse.
func (a addressStep) changes() bool {
	return a.Given && (len(a.Added) > 0 || len(a.removed()) > 0)
}

// removed rend les adresses vues que le fichier ne redit pas.
func (a addressStep) removed() []directory.Address {
	var removed []directory.Address
	for _, address := range a.Before {
		if !slices.ContainsFunc(a.Wanted, func(wanted directory.AddressRequest) bool { return sameAddress(wanted, address) }) {
			removed = append(removed, address)
		}
	}
	return removed
}

func sameAddress(wanted directory.AddressRequest, address directory.Address) bool {
	return wanted.Host == address.Host && wanted.Path == address.Path
}

// field est le champ « addresses » du plan : les adresses d'avant et d'après,
// « hôte/chemin », dans l'ordre de la base.
func (a addressStep) field() FieldChange {
	before := make([]string, 0, len(a.Before))
	for _, address := range a.Before {
		before = append(before, address.Host+address.Path)
	}
	after := make([]string, 0, len(a.Wanted))
	for _, wanted := range a.Wanted {
		after = append(after, wanted.Host+wanted.Path)
	}
	slices.Sort(after)
	return FieldChange{Field: "addresses", Before: joinLabels(before), After: joinLabels(after)}
}

// holdAddresses range l'hôte de chaque adresse de la base avec son service :
// ce que les services du fichier ne peuvent pas prendre. Un hôte qu'un
// service du fichier lâche ne passe pas à un autre dans le même fichier : le
// plan juge contre la base (coût : deux passages pour un déménagement).
func (b *builder) holdAddresses() {
	b.addressHolders = map[string]string{}
	for serviceID, addresses := range b.current.Addresses {
		for _, address := range addresses {
			b.addressHolders[address.Host] = serviceID
		}
	}
}

// planAddresses juge les adresses d'une entrée par le juge de l'annuaire
// (JudgeClaim) ; owner est le service, réel ou en attente. ok est faux quand
// un refus est noté. Un service dont le fichier ne dit pas « addresses »
// garde les siennes.
func (b *builder) planAddresses(entry fileService, owner, label string) (step addressStep, ok bool) {
	step = addressStep{Given: entry.AddressesGiven, Before: b.current.Addresses[owner]}
	if !entry.AddressesGiven {
		return step, true
	}
	ok = true
	for _, address := range entry.Addresses {
		judged, err := b.current.JudgeClaim(b.addressHolders, owner, directory.AddressRequest{Host: address.Host, Path: address.Path})
		if err != nil {
			b.refuseError(err, address.Line, label)
			ok = false
			continue
		}
		if slices.Contains(step.Wanted, judged) {
			b.refuseError(directory.ErrAddressTaken, address.Line, label)
			ok = false
			continue
		}
		b.addressHolders[judged.Host] = owner
		step.Wanted = append(step.Wanted, judged)
		if !slices.ContainsFunc(step.Before, func(seen directory.Address) bool { return sameAddress(judged, seen) }) {
			step.Added = append(step.Added, judged)
		}
	}
	return step, ok
}

// checkPublicURL refuse la public_url d'un fichier : elle n'est plus écrite
// (D5), sauf celle que la base garde déjà, qu'un export renvoie telle quelle.
func (b *builder) checkPublicURL(entry fileService, kept, label string) bool {
	if err := directory.CheckPublicURLNotWritten(entry.PublicURL, kept); err != nil {
		b.refuseError(err, entry.Line, label)
		return false
	}
	return true
}

// addressWarnings signale chaque adresse que le plan ajoute hors du domaine de
// base de la machine du service : l'enregistrement générique ne la couvre pas
// (R-D5-16). Le nom de l'interface et l'hôte d'un autre service ne sont pas
// des signaux : le plan les refuse.
func (b *builder) addressWarnings(steps []step) []Warning {
	if b.current.UnderBaseDomain == nil {
		return nil
	}
	var found []Warning
	for _, next := range writtenServices(steps) {
		for _, added := range next.service.Addresses.Added {
			if !b.current.UnderBaseDomain(next.service.Wanted.MachineID, added.Host) {
				found = append(found, warningOn(next.change, KeyWarnAddress, added.Host))
			}
		}
	}
	return found
}

// underBaseDomain est le juge de l'annuaire ; une machine qu'il ne lit pas
// n'a pas de domaine de base, donc l'hôte est dit hors domaine : le signal
// s'allume plutôt que de se taire.
func (m *Manifest) underBaseDomain(ctx context.Context, machineID, host string) bool {
	under, err := m.deps.Directory.HostUnderBaseDomainOf(ctx, machineID, host)
	if err != nil {
		m.logger.Warn("read base domain of a machine", "machine_id", machineID, "error", err)
		return false
	}
	return under
}

// syncAddresses écrit les adresses d'un service par les gestes du domaine :
// d'abord celles que le fichier retire (elles libèrent leur hôte), puis celles
// qu'il ajoute.
func (e *execution) syncAddresses(ctx context.Context, serviceID string, addresses addressStep) error {
	if !addresses.Given {
		return nil
	}
	directoryService := e.manifest.deps.Directory
	for _, removed := range addresses.removed() {
		if err := directoryService.RemoveAddress(ctx, serviceID, removed.ID); err != nil {
			return err
		}
	}
	for _, added := range addresses.Added {
		if _, err := directoryService.AddAddress(ctx, serviceID, added); err != nil {
			return err
		}
	}
	return nil
}

// guardAddresses relit les adresses juste avant de les écrire : si elles ne
// sont plus celles que le plan a vues, rien ne s'écrit.
func (e *execution) guardAddresses(ctx context.Context, serviceID string, seen addressStep) error {
	if !seen.Given {
		return nil
	}
	found, err := e.manifest.deps.Reader.ListAddresses(ctx, serviceID)
	if err != nil {
		return err
	}
	if len(found) != len(seen.Before) {
		return errObjectMoved
	}
	for index, address := range found {
		if address.ID != seen.Before[index].ID {
			return errObjectMoved
		}
	}
	return nil
}

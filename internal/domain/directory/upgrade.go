package directory

import (
	"context"
	"slices"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/update"
	"github.com/ldesfontaine/kagu/internal/kit/registry"
)

// IsWatched : l'opérateur suit les mises à jour de l'unité. Hors « watch »
// (hold, ignore), l'unité n'a ni offre de version ni montée de modèle : c'est
// la seule règle, celle d'OfferedVersion et de la mise à jour d'un modèle.
func (u Unit) IsWatched() bool {
	return u.UpdatePolicy == container.PolicyWatch
}

// OfferedVersion rend le tag plus récent que le dernier constat de l'agent
// propose à cette unité, et l'empreinte que le registre lui donnait (vide si
// l'agent ne l'a pas lue), ou false s'il n'en propose pas. Le constat est celui
// du conteneur rattaché le plus récemment vérifié : un constat « à jour »
// tout frais l'emporte sur un ancien qui offrait. Une unité qui n'est pas
// suivie (hold, ignore) n'a pas d'offre : ses mises à jour ne se montrent pas.
// Une empreinte changée sous le même tag n'est pas une version, elle n'offre
// rien. Seuls comptent les conteneurs qui tournent l'image déclarée, et un tag
// qui n'a pas la forme d'une version (CheckVersion) n'est jamais offert.
func (d *Directory) OfferedVersion(ctx context.Context, unitID string) (version, digest string, offered bool, err error) {
	unit, err := d.store.GetUnit(ctx, unitID)
	if err != nil {
		return "", "", false, err
	}
	if unit.Kind != UnitContainer {
		return "", "", false, ErrUnitNotContainer
	}
	if !unit.IsWatched() {
		return "", "", false, nil
	}
	owner, err := d.store.GetDeclaredService(ctx, unit.ServiceID)
	if err != nil {
		return "", "", false, err
	}
	declared, err := registry.Parse(unit.Image)
	if err != nil {
		return "", "", false, nil
	}
	containers, checks, err := d.observed(ctx, owner.MachineID)
	if err != nil {
		return "", "", false, err
	}
	var latest update.Check
	found := false
	for _, item := range containers {
		if item.IsArchived() || item.UnitID != unitID || !sameRepository(item.Image, declared) {
			continue
		}
		check, ok := update.CheckFor(checks, item)
		if ok && (!found || check.CheckedAt.After(latest.CheckedAt)) {
			latest, found = check, true
		}
	}
	// Le tag vient du registre, par l'agent : il n'est offert que s'il a la
	// forme d'une version que l'annuaire accepterait.
	if !found || CheckVersion(latest.NewerTag) != nil {
		return "", "", false, nil
	}
	return latest.NewerTag, latest.NewerDigest, true, nil
}

// sameRepository : le conteneur tourne l'image que l'unité déclare (même
// registre, même dépôt). Le tag plus récent d'une autre image, rattachée par
// erreur, ne se pose pas sur celle de l'unité.
func sameRepository(image string, declared registry.Reference) bool {
	observed, err := registry.Parse(image)
	return err == nil && observed.Registry == declared.Registry && observed.Repository == declared.Repository
}

// SetUnitImage change la version déclarée d'une unité conteneur, et son
// empreinte avec elle (vide : l'unité n'est plus épinglée). Elle ne tire ni ne
// redémarre rien : l'appelant redéploie ensuite. Le rapprochement est refait,
// comme après toute écriture de l'annuaire.
func (d *Directory) SetUnitImage(ctx context.Context, unitID, version, digest string) error {
	unit, err := d.store.GetUnit(ctx, unitID)
	if err != nil {
		return err
	}
	if unit.Kind != UnitContainer {
		return ErrUnitNotContainer
	}
	if err := CheckImage(version, digest); err != nil {
		return err
	}
	owner, err := d.store.GetDeclaredService(ctx, unit.ServiceID)
	if err != nil {
		return err
	}
	if err := d.store.SetUnitImage(ctx, container.UnitImage{UnitID: unitID, Version: version, Digest: digest}, d.now()); err != nil {
		return err
	}
	d.noteImage(ctx, unit, owner, Unit{Version: version, Digest: digest}, ViaUpgrade)
	d.settle(ctx, owner.MachineID)
	d.changed()
	return nil
}

// AnnounceImages dit les images que l'ordre d'un déploiement a écrites avec
// son run (InsertServiceRun) : une ligne d'audit par unité dont la version ou
// l'empreinte a changé depuis before, la machine prévenue, le direct aussi.
// via nomme le geste qui a demandé l'ordre.
func (d *Directory) AnnounceImages(ctx context.Context, serviceID string, before Service, via ImageVia) error {
	after, err := d.store.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return err
	}
	for _, unit := range after.Units {
		index := slices.IndexFunc(before.Units, func(old Unit) bool { return old.ID == unit.ID })
		if index >= 0 && (before.Units[index].Version != unit.Version || before.Units[index].Digest != unit.Digest) {
			d.noteImage(ctx, before.Units[index], after, unit, via)
		}
	}
	d.settle(ctx, after.MachineID)
	d.changed()
	return nil
}

// noteImage dit l'image changée d'une unité au journal et à l'audit.
func (d *Directory) noteImage(ctx context.Context, before Unit, owner Service, after Unit, via ImageVia) {
	d.logger.Info("unit image set", "service_id", owner.ID, "unit_id", before.ID, "from", before.Version, "to", after.Version)
	d.auditor.Record(ctx, unitVersionEvent(before, owner, after, via))
}

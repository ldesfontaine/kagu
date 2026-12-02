package verb

import (
	"slices"
	"testing"
)

// Les verbes d'adresse au registre (A4 §5 : service.address.add et
// service.address.remove, cible service) ; leurs routes sont celles que
// internal/edge/server/api_address_hosts_test.go appelle.

func TestR_D5_16_TheAddressVerbsAreRegisteredOnTheService(t *testing.T) {
	add, found := Default.Lookup("service.address.add")
	if !found {
		t.Fatal("service.address.add n'est pas au registre")
	}
	if !add.Token || add.Target != TargetService || !slices.Equal(add.Params, []string{"id"}) {
		t.Errorf("service.address.add : Token %v, cible %q, segments %v ; un jeton l'appelle, sur un service nommé par {id}", add.Token, add.Target, add.Params)
	}
	if add.Route != "POST /api/directory/services/{id}/addresses" {
		t.Errorf("service.address.add : route %q", add.Route)
	}
	// Hors du domaine de base de la machine, par jeton, c'est une demande
	// (R-D5-16) ; T07-06 pose le domaine et le rend borné, d'ici là tout ajout
	// par jeton est de niveau 2, d'office (ARB-49, B).
	if !add.AsksConfirmation() || add.Bounded {
		t.Errorf("service.address.add : niveau %d, Bounded %v ; un ajout par jeton est de niveau 2 d'office", add.Level, add.Bounded)
	}

	remove, found := Default.Lookup("service.address.remove")
	if !found {
		t.Fatal("service.address.remove n'est pas au registre")
	}
	if !remove.Token || remove.Level != 1 || remove.Target != TargetService || remove.Reverse != "service.address.add" {
		t.Errorf("service.address.remove : niveau %d, cible %q, inverse %q ; niveau 1, sur un service, qui se défait par service.address.add", remove.Level, remove.Target, remove.Reverse)
	}
	if remove.Route != "DELETE /api/directory/services/{id}/addresses/{address}" {
		t.Errorf("service.address.remove : route %q", remove.Route)
	}
}

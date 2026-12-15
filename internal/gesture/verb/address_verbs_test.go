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
	// Sous le domaine de base de la machine, par jeton, c'est un niveau 1 ;
	// ailleurs, le serveur en fait une demande (R-D5-16, borné).
	if add.Level != 1 || !add.Bounded || add.Reverse != "service.address.remove" {
		t.Errorf("service.address.add : niveau %d, Bounded %v, inverse %q ; borné, de niveau 1, il se défait par le retrait", add.Level, add.Bounded, add.Reverse)
	}

	remove, found := Default.Lookup("service.address.remove")
	if !found {
		t.Fatal("service.address.remove n'est pas au registre")
	}
	if !remove.Token || remove.Level != 1 || remove.Target != TargetService || remove.Reverse != "service.address.add" {
		t.Errorf("service.address.remove : niveau %d, cible %q, inverse %q ; niveau 1, sur un service, qui se défait par service.address.add", remove.Level, remove.Target, remove.Reverse)
	}
	// Retirer une adresse protégée par jeton dépose une demande (R-D5-21) :
	// sans Bounded, le serveur l'exécuterait.
	if !remove.Bounded {
		t.Error("service.address.remove : Bounded faux ; borné comme l'ajout, un jeton qui retire une adresse protégée dépose une demande")
	}
	if remove.Route != "DELETE /api/directory/services/{id}/addresses/{address}" {
		t.Errorf("service.address.remove : route %q", remove.Route)
	}
}

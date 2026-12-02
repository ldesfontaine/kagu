package manifest_test

import "testing"

// apply refuse ce que le serveur refuse (R-ADR-8, R-D5-16 : « au serveur et
// dans apply ») : l'adresse sur l'hôte de l'interface ou sur celui d'un autre
// service est un refus du plan, de clé address.host_reserved ou
// address.host_taken, par le juge unique de internal/domain/directory
// (JudgeAddress, CheckAddress). Le fichier ne porte pas encore d'addresses
// (ARB-33) : une public_url y est lue et jamais appliquée. Ces tests se
// posent avec le champ, par le ticket de T07-13 (#1081) ; le juge, lui, est
// tenu côté serveur (api_address_hosts_test.go).
const addressesNotInTheFile = "le fichier ne porte pas d'addresses (ARB-33) : ce test vit avec #1081 (T07-13)"

func TestR_ADR_8_ApplyRefusesAnAddressOnTheInterfaceHostInEveryForm(t *testing.T) {
	t.Skip(addressesNotInTheFile)
}

func TestR_ADR_8_ApplyRefusesTheInterfaceHostInItsPunycodeForm(t *testing.T) {
	t.Skip(addressesNotInTheFile)
}

func TestR_ADR_8_ApplyRefusesAnAddressOnAnotherServicesHost(t *testing.T) {
	t.Skip(addressesNotInTheFile)
}

func TestR_ADR_8_ApplyRefusesTwoNewServicesOnTheSameHost(t *testing.T) {
	t.Skip(addressesNotInTheFile)
}

func TestR_ADR_8_ApplyKeepsAServiceOnItsOwnHost(t *testing.T) {
	t.Skip(addressesNotInTheFile)
}

func TestR_ADR_8_ARefusedAddressWritesNothingOfTheFile(t *testing.T) {
	t.Skip(addressesNotInTheFile)
}

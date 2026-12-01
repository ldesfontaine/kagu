package machine

import (
	"net"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

var (
	ErrBaseDomainInvalid = refusal.Invalid("machine.base_domain_invalid", "the base domain must be a lowercase ASCII domain name, without scheme, port, path or wildcard")
	ErrPublicNameInvalid = refusal.Invalid("machine.public_name_invalid", "the public name must be a lowercase ASCII domain name, without scheme, port, path or wildcard")
	// ErrBaseDomainTaken : un domaine de base n'appartient qu'à une machine
	// (R-D5-23) ; l'index de la base le juge.
	ErrBaseDomainTaken = refusal.Conflict("machine.base_domain_taken", "another machine already has this base domain")
	// ErrGenericNeedsInterface : un nom sous un DNS générique public est
	// l'adresse d'office (D9), un geste de niveau 3 que ces verbes ne font pas.
	ErrGenericNeedsInterface = refusal.Invalid("base_domain.generic_needs_interface", "a name under a generic DNS provider is set in the interface, as the default address")
)

// genericProviders : les DNS génériques publics de l'adresse d'office, liste
// fermée (D9 R-D9-3).
var genericProviders = []string{"sslip.io", "nip.io"}

// ParseBaseDomain rend le domaine de base, ou vide pour le retirer.
func ParseBaseDomain(raw string) (string, error) {
	return parseDomainName(raw, ErrBaseDomainInvalid)
}

// ParsePublicName rend le nom public, ou vide pour le retirer. Un nom sous un
// DNS générique est refusé comme un domaine de base : chaque CNAME vers lui
// dépendrait de ce tiers (ARB-49).
func ParsePublicName(raw string) (string, error) {
	return parseDomainName(raw, ErrPublicNameInvalid)
}

// parseDomainName n'admet qu'un nom déjà sous sa forme canonique : la forme
// d'un hôte (minuscules, point final) sera shape.CanonicalHost (T07-05) ;
// jusque-là, une autre écriture est refusée, jamais devinée. Un nom non ASCII
// se saisit en xn--.
func parseDomainName(raw string, invalid error) (string, error) {
	if raw == "" {
		return "", nil
	}
	if !IsHostname(raw) || raw != strings.ToLower(raw) || !strings.Contains(raw, ".") || net.ParseIP(raw) != nil {
		return "", invalid
	}
	if underGenericProvider(raw) {
		return "", ErrGenericNeedsInterface
	}
	return raw, nil
}

// underGenericProvider juge par labels entiers : mysslip.io n'est pas sous
// sslip.io.
func underGenericProvider(name string) bool {
	for _, provider := range genericProviders {
		if name == provider || strings.HasSuffix(name, "."+provider) {
			return true
		}
	}
	return false
}

package machine

import (
	"net"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

var (
	ErrBaseDomainInvalid = refusal.Invalid("machine.base_domain_invalid", "the base domain must be a lowercase ASCII domain name, without scheme, port, path or wildcard")
	ErrPublicNameInvalid = refusal.Invalid("machine.public_name_invalid", "the public name must be a lowercase ASCII domain name, without scheme, port, path or wildcard")
	// ErrInterfaceDomainInvalid : le domaine de l'interface que setup reçoit
	// (--domain) n'est pas un nom de domaine.
	ErrInterfaceDomainInvalid = refusal.Invalid("machine.interface_domain_invalid", "the interface domain must be an ASCII domain name, without scheme, port, path or wildcard")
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

// ParseInterfaceDomain rend le domaine de l'interface que setup pose
// (--domain), ou vide sans domaine. Un nom sous un DNS générique est refusé
// (R-B1-17) : l'adresse d'office n'est pas un domaine à soi, et les passkeys
// liées à l'interface suivraient un nom qui dépend d'un tiers.
func ParseInterfaceDomain(raw string) (string, error) {
	return parseDomainName(raw, ErrInterfaceDomainInvalid)
}

// parseDomainName met le nom sous la forme d'un hôte, shape.CanonicalHost :
// « Apps.Example.ORG. » et « apps.example.org » sont le même domaine. Ni port,
// ni crochets, ni adresse IP, ni nom d'un seul label. Un nom non ASCII se
// saisit en xn--.
func parseDomainName(raw string, invalid error) (string, error) {
	if raw == "" {
		return "", nil
	}
	host := shape.CanonicalHost(raw)
	if host == "" || strings.ContainsAny(raw, ":[]") || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return "", invalid
	}
	if underGenericProvider(host) {
		return "", ErrGenericNeedsInterface
	}
	return host, nil
}

// underGenericProvider : le fournisseur lui-même, ou un nom sous lui.
func underGenericProvider(name string) bool {
	for _, provider := range genericProviders {
		if name == provider || shape.IsBelow(name, provider) {
			return true
		}
	}
	return false
}

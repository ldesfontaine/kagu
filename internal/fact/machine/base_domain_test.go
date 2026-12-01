package machine

import (
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// T07-06 : la forme d'un domaine de base et d'un nom public (D5 R-D5-6,
// R-D5-22, R-D5-23). Un seul juge des labels : IsHostname (hostname.go:16) ;
// ni le serveur ni l'écran ne recopient la liste des fournisseurs.

const (
	keyBaseDomainInvalid     = "machine.base_domain_invalid"
	keyPublicNameInvalid     = "machine.public_name_invalid"
	keyGenericNeedsInterface = "base_domain.generic_needs_interface" // D9, niveau 3
)

// canonicalHostPending : la forme canonique d'un hôte (minuscules, point
// final retiré) est shape.CanonicalHost de T07-05, absente de dev (ARB-49,
// point 6). Jusque-là une autre écriture est refusée, jamais devinée.
const canonicalHostPending = "T07-06 : shape.CanonicalHost (T07-05) absente de dev, ARB-49 point 6 : une écriture non canonique est refusée en attendant"

func refusalKey(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		return ""
	}
	key, ok := refusal.KeyOf(err)
	if !ok {
		t.Fatalf("un refus sans clé : %v", err)
	}
	return key
}

func TestR_D5_6_ABaseDomainIsOptional(t *testing.T) {
	for raw, want := range map[string]string{
		"apps.exemple.fr":     "apps.exemple.fr",
		"exemple.fr":          "exemple.fr", // un domaine nu sert de base : *.exemple.fr
		"apps-eu.example.org": "apps-eu.example.org",
		"":                    "", // vide : la machine n'en a plus
	} {
		got, err := ParseBaseDomain(raw)
		if err != nil || got != want {
			t.Errorf("%q : %q %v, attendu %q", raw, got, err, want)
		}
	}
}

func TestR_D5_6_ABaseDomainIsNormalized(t *testing.T) {
	t.Skip(canonicalHostPending)
	for raw, want := range map[string]string{
		"Apps.Exemple.FR":   "apps.exemple.fr",
		"apps.exemple.fr.":  "apps.exemple.fr",
		"VPS-1.Exemple.fr.": "vps-1.exemple.fr",
	} {
		got, err := ParseBaseDomain(raw)
		if err != nil || got != want {
			t.Errorf("%q : %q %v, attendu %q", raw, got, err, want)
		}
		if got, err = ParsePublicName(raw); err != nil || got != want {
			t.Errorf("nom public %q : %q %v, attendu %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"APPS.SSLIP.IO", "apps.nip.io."} {
		_, err := ParseBaseDomain(raw)
		if key := refusalKey(t, err); key != keyGenericNeedsInterface {
			t.Errorf("%q : clé %q, attendu %q", raw, key, keyGenericNeedsInterface)
		}
	}
}

// En attendant la forme canonique, une autre écriture est refusée : elle
// n'écrit rien et ne contourne pas l'unicité (échec fermé).
func TestR_D5_23_ANonCanonicalSpellingIsRefusedUntilTheCanonicalForm(t *testing.T) {
	for _, raw := range []string{"Apps.Exemple.FR", "apps.exemple.fr.", "APPS.SSLIP.IO", "apps.nip.io.", "wiki.exemplé.fr"} {
		if got, err := ParseBaseDomain(raw); err == nil {
			t.Errorf("%q accepté : %q", raw, got)
		}
		if got, err := ParsePublicName(raw); err == nil {
			t.Errorf("nom public %q accepté : %q", raw, got)
		}
	}
}

// Négatifs : tout ce qui n'est pas un nom d'hôte posé par la personne. Le
// domaine de base se retrouve dans chaque adresse proposée et dans le nom tiré
// au hasard que le serveur résout : une forme laxiste ferait résoudre au
// serveur un nom de l'attaquant (R-D5-11 couvre le dial, pas la résolution).
func TestR_D5_6_ABaseDomainThatIsNotAHostnameIsRefused(t *testing.T) {
	cases := []string{
		"*.apps.exemple.fr",       // le générique se pose chez le registraire, jamais ici
		"https://apps.exemple.fr", // une URL
		"apps.exemple.fr/wiki",    // un chemin
		"apps.exemple.fr:8443",    // un port
		"user@apps.exemple.fr",
		"apps exemple.fr",
		"apps..exemple.fr",
		".apps.exemple.fr",
		"-apps.exemple.fr",
		"apps_x.exemple.fr", // pas de tiret bas dans un nom d'hôte
		"exemple",           // un seul label : pas un domaine
		"localhost",
		"203.0.113.7", // une adresse IP n'a pas d'enregistrement générique
		"[2001:db8::1]",
		"2001:db8::1",
		"apps.exemple.fr\n",
		"apps.exemple.fr\x00.evil.test",
		"apps.exemple.fr\u202e",                 // bidi
		strings.Repeat("a", 64) + ".exemple.fr", // label de 64
		strings.Repeat("a.", 130) + "fr",        // plus de 253 octets
	}
	for _, raw := range cases {
		got, err := ParseBaseDomain(raw)
		if err == nil {
			t.Errorf("%q a été accepté : %q", raw, got)
			continue
		}
		if key := refusalKey(t, err); key != keyBaseDomainInvalid {
			t.Errorf("%q : clé %q, attendu %q", raw, key, keyBaseDomainInvalid)
		}
	}
}

// Piège de la fiche : un domaine sous sslip.io ou nip.io est D9 (l'adresse
// d'office), un geste de niveau 3 que `machine.base_domain.set` ne fait pas.
// La garde porte sur le suffixe de label, pas sur une sous-chaîne.
func TestR_D5_6_AGenericDNSProviderIsRefusedAsABaseDomain(t *testing.T) {
	for _, raw := range []string{
		"sslip.io", "nip.io",
		"203-0-113-7.sslip.io", "wiki.203.0.113.7.nip.io",
	} {
		_, err := ParseBaseDomain(raw)
		if key := refusalKey(t, err); key != keyGenericNeedsInterface {
			t.Errorf("%q : clé %q, attendu %q", raw, key, keyGenericNeedsInterface)
		}
	}
	// Ni faux positif : un nom qui contient ou finit par le texte sans être
	// sous le fournisseur reste un domaine de base ordinaire.
	for _, raw := range []string{"mysslip.io", "sslip.io.exemple.fr", "nip.io.example.org", "snip.io", "apps.nip-io.example.org"} {
		if got, err := ParseBaseDomain(raw); err != nil {
			t.Errorf("%q refusé à tort : %v (%q)", raw, err, got)
		}
	}
}

func TestR_D5_22_APublicNameIsAHostnameThatIsNotAnAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"vps-1.exemple.fr": "vps-1.exemple.fr",
		"":                 "",
	} {
		got, err := ParsePublicName(raw)
		if err != nil || got != want {
			t.Errorf("%q : %q %v, attendu %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{
		"203.0.113.7", // un CNAME ne vise pas une adresse
		"*.exemple.fr",
		"https://vps-1.exemple.fr",
		"vps-1", // un nom court n'est pas joignable de l'extérieur
		"vps-1.exemple.fr:22",
		"vps 1.exemple.fr",
		strings.Repeat("a", 64) + ".exemple.fr",
	} {
		_, err := ParsePublicName(raw)
		if key := refusalKey(t, err); key != keyPublicNameInvalid {
			t.Errorf("%q : clé %q, attendu %q", raw, key, keyPublicNameInvalid)
		}
	}
}

// Le nom public sert de cible de CNAME à des adresses de tiers : un nom public
// sous sslip.io ou nip.io ferait pointer un domaine de la personne vers un
// DNS qu'un tiers fabrique. Refusé comme un domaine de base (D9, niveau 3).
func TestR_D5_22_APublicNameUnderAGenericProviderIsRefused(t *testing.T) {
	_, err := ParsePublicName("203-0-113-7.sslip.io")
	if key := refusalKey(t, err); key != keyGenericNeedsInterface {
		t.Errorf("clé %q, attendu %q (ARB-49, point 4)", key, keyGenericNeedsInterface)
	}
}

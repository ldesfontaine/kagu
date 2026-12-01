package directory

import (
	"net/url"
	"strings"
	"time"
)

// AddressPrefix préfixe l'identifiant d'une adresse de service.
const AddressPrefix = "adr_"

// AddressKind dit qui tient la route d'une adresse : Kagu l'écrit (routed) ou
// la tient un autre, que Kagu vérifie seulement (checked).
type AddressKind string

const (
	AddressRouted  AddressKind = "routed"
	AddressChecked AddressKind = "checked"
)

// DefaultAddressPath est le chemin d'une adresse sans chemin.
const DefaultAddressPath = "/"

// Address est une adresse d'un service : un hôte et un chemin, uniques sur
// toute l'installation (R-D5-2, la contrainte de la base en est le juge).
// UnitName et Port disent la cible interne ; vides tant que Kagu ne route pas.
type Address struct {
	ID        string
	ServiceID string
	Host      string
	Path      string
	UnitName  string
	Port      int
	Kind      AddressKind
	CreatedAt time.Time
	// Verdict : le dernier relevé ; nil tant que l'adresse n'a pas été vérifiée.
	Verdict *Verdict
}

// AddressOfURL lit l'hôte et le chemin d'une public_url : l'hôte en minuscules
// sans son port (le port d'une URL n'est pas le port interne du service), le
// chemin tel quel, « / » s'il manque ; ni requête ni fragment. ok est faux
// pour une adresse qui n'est pas http ou https, sans hôte, ou trop longue.
func AddressOfURL(publicURL string) (host, path string, ok bool) {
	if publicURL == "" || len(publicURL) > MaxPublicURLLength {
		return "", "", false
	}
	parsed, err := url.Parse(publicURL)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", "", false
	}
	path = parsed.EscapedPath()
	if path == "" {
		path = DefaultAddressPath
	}
	return strings.ToLower(parsed.Hostname()), path, true
}

// AddressFault est une adresse dont le dernier relevé a une ligne rouge : une
// ligne de la liste « à traiter » (genre address_bad).
type AddressFault struct {
	AddressID   string
	ServiceID   string
	ServiceName string
	Host        string
	Path        string
	CheckedAt   time.Time
}

// UnmigratedAddress est un service dont la public_url n'a pas pris d'adresse :
// un autre service tient déjà cet hôte et ce chemin. Un fait dérivé, que rien
// ne garde ; Since est le jour de la migration des adresses.
type UnmigratedAddress struct {
	ServiceID   string
	ServiceName string
	Since       time.Time
}

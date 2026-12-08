package directory

import (
	"net/url"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/shape"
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
	// Ce que l'adresse demande devant son service (R-D5-20, R-D5-21) : le
	// SSO de la machine, ne pas être indexée, un utilisateur (vide : pas de
	// mot de passe ; le mot de passe n'est jamais en base).
	SSO       bool
	NoIndex   bool
	BasicUser string
	// InMain : le service est dans l'environnement principal
	// (InMainEnvironment) ; posé par l'annuaire avant le verdict, jamais
	// écrit en base.
	InMain    bool
	CreatedAt time.Time
	// Verdict : le dernier relevé ; nil tant que l'adresse n'a pas été vérifiée.
	Verdict *Verdict
}

// AddressOfURL lit l'hôte et le chemin d'une public_url : l'hôte sous sa forme
// canonique (shape.CanonicalHost), sans son port (le port d'une URL n'est pas
// le port interne du service), le chemin tel quel, « / » s'il manque ; ni
// requête ni fragment. ok est faux pour une adresse qui n'est pas http ou
// https, dont l'hôte n'est pas un nom ASCII, ou trop longue.
func AddressOfURL(publicURL string) (host, path string, ok bool) {
	if publicURL == "" || len(publicURL) > MaxPublicURLLength {
		return "", "", false
	}
	parsed, err := url.Parse(publicURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", "", false
	}
	host = shape.CanonicalHost(parsed.Hostname())
	if host == "" {
		return "", "", false
	}
	path = parsed.EscapedPath()
	if path == "" {
		path = DefaultAddressPath
	}
	return host, path, true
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
// un autre service tient cet hôte et ce chemin, ou l'hôte n'a pas de forme
// canonique (il s'écrit en xn--). Un fait dérivé, que rien
// ne garde ; Since est le jour de la migration des adresses.
type UnmigratedAddress struct {
	ServiceID   string
	ServiceName string
	Since       time.Time
}

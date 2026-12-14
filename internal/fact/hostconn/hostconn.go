package hostconn

import (
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Les bornes d'un rapport : l'agent les applique en lisant, le serveur les
// vérifie en recevant (un pair peut mentir).
const (
	MaxConnections = 512
	MaxNameSize    = 40
)

// ErrReportInvalid : le rapport sort de ce qu'un agent peut avoir relevé. Il
// est refusé en entier.
var ErrReportInvalid = errors.New("host connections report out of range")

// Origin dit qui joint le port. Trois mots, une liste fermée.
type Origin string

const (
	// OriginAccount : un compte de l'hôte (127.0.0.1 ou une adresse de la
	// machine) ; Name est son nom.
	OriginAccount Origin = "account"
	// OriginAddress : une machine du réseau local (adresse privée, lien local,
	// 100.64.0.0/10) ; Name est son adresse.
	OriginAddress Origin = "address"
	// OriginInternet : toute adresse publique, sans l'adresse : celle d'un
	// visiteur ne quitte pas la machine.
	OriginInternet Origin = "internet"
)

// Reason dit pourquoi la table n'a pas pu être lue.
type Reason string

// ReasonUnreadable : /proc/net/tcp manque (une machine qui n'est pas Linux) ou
// ne se lit pas.
const ReasonUnreadable Reason = "unreadable"

func Reasons() []Reason {
	return []Reason{ReasonUnreadable}
}

// Reach dit jusqu'où un port en écoute est offert. Trois mots, une liste
// fermée : ni l'adresse ni le processus ne quittent la machine.
type Reach string

const (
	// ReachLoopback : 127.0.0.0/8 ou ::1, la machine seule.
	ReachLoopback Reach = "loopback"
	// ReachAny : 0.0.0.0 ou ::, toutes les adresses de la machine.
	ReachAny Reach = "any"
	// ReachAddress : une adresse précise de la machine.
	ReachAddress Reach = "address"
)

func Reaches() []Reach {
	return []Reach{ReachLoopback, ReachAny, ReachAddress}
}

// Covers dit si une publication de portée r offre aussi ce qu'une écoute de
// portée other offre. L'ordre est fermé : loopback < address < any. Une portée
// inconnue ne couvre rien et n'est couverte par rien.
func (r Reach) Covers(other Reach) bool {
	order := []Reach{ReachLoopback, ReachAddress, ReachAny}
	mine, theirs := slices.Index(order, r), slices.Index(order, other)
	return mine >= 0 && theirs >= 0 && mine >= theirs
}

// Protocol dit de quelle table vient un port. Deux mots, une liste fermée.
type Protocol string

const (
	ProtocolTCP Protocol = "tcp"
	ProtocolUDP Protocol = "udp"
)

func Protocols() []Protocol {
	return []Protocol{ProtocolTCP, ProtocolUDP}
}

// Listener : un port en écoute sur l'hôte (TCP à l'écoute, UDP lié sans pair).
// Une ligne par port, protocole, portée et compte, quel que soit le nombre
// d'adresses.
type Listener struct {
	Port  int   `json:"port"`
	Reach Reach `json:"reach"`
	// Protocol : absent chez un agent d'avant, qui ne relevait que TCP.
	Protocol Protocol `json:"protocol,omitempty"`
	// Account : le compte propriétaire de la socket, jamais le processus.
	Account string `json:"account,omitempty"`
}

// Over rend le protocole de la ligne : un agent d'avant, sans protocole, ne
// relevait que TCP.
func (l Listener) Over() Protocol {
	if l.Protocol == "" {
		return ProtocolTCP
	}
	return l.Protocol
}

// OverTCP dit si la ligne est un port TCP : un agent d'avant, sans protocole,
// ne relevait que TCP.
func (l Listener) OverTCP() bool {
	return l.Over() == ProtocolTCP
}

func (l Listener) valid() bool {
	return l.Port >= 1 && l.Port <= 65535 && slices.Contains(Reaches(), l.Reach) &&
		(l.Protocol == "" || slices.Contains(Protocols(), l.Protocol)) &&
		(l.Account == "" || IsAccountName(l.Account))
}

// Connection : quelqu'un joint ce port de l'hôte. Une ligne par port et par
// source, quel que soit le nombre de connexions.
type Connection struct {
	Port   int    `json:"port"`
	Origin Origin `json:"origin"`
	Name   string `json:"name,omitempty"`
}

// Report est le relevé d'une machine, remplacé à chaque fois. Available dit
// que la table a pu être lue ; sinon Reason le dit et Connections est vide.
type Report struct {
	Available bool   `json:"available"`
	Reason    Reason `json:"reason,omitempty"`
	// Truncated : plus de MaxConnections lignes, les suivantes (dans l'ordre
	// des ports) n'y sont pas.
	Truncated   bool         `json:"truncated,omitempty"`
	Connections []Connection `json:"connections"`
	// Listening : les ports TCP en écoute (état 0A) et les ports UDP liés sans
	// pair, chacun avec son compte. Absente, l'agent ne sait
	// pas (agent d'avant, table illisible) ; vide, rien n'écoute : seul le
	// second cas autorise d'installer un proxy (R-D5-13), d'où le pointeur.
	Listening *[]Listener `json:"listening,omitempty"`
	// ReadAt : l'instant où l'agent a lu la table. Un rapport redit (reconnexion)
	// le porte encore ; le serveur ne le compte pas deux fois (R-E2-3). Absent
	// chez un agent d'avant : chaque rapport compte.
	ReadAt time.Time `json:"read_at,omitzero"`
}

// accountPattern est celui d'un nom de compte Unix portable (useradd), sans
// espace ni caractère de contrôle.
var accountPattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}\$?$`)

// IsAccountName dit si un nom est celui d'un compte relevable.
func IsAccountName(name string) bool {
	return accountPattern.MatchString(name)
}

// IsLocal dit si l'adresse est celle de la machine elle-même, hors les
// adresses de ses interfaces que seul l'agent connaît.
func IsLocal(address netip.Addr) bool {
	return address.IsLoopback() || address.IsUnspecified()
}

var sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")

// IsLAN dit si l'adresse est celle du réseau de l'opérateur et non d'Internet :
// privée, lien local, ou l'espace partagé (100.64.0.0/10) que les réseaux
// superposés (Tailscale) utilisent.
func IsLAN(address netip.Addr) bool {
	return address.IsPrivate() || address.IsLinkLocalUnicast() || sharedAddressSpace.Contains(address)
}

// Validate refuse en bloc un rapport hors de ce qu'un agent peut avoir relevé.
func (r Report) Validate() error {
	if !r.Available {
		if !slices.Contains(Reasons(), r.Reason) || len(r.Connections) > 0 || r.Truncated || r.Listening != nil {
			return ErrReportInvalid
		}
		return nil
	}
	if r.Reason != "" || len(r.Connections) > MaxConnections {
		return ErrReportInvalid
	}
	seen := make(map[Connection]bool, len(r.Connections))
	for _, connection := range r.Connections {
		if seen[connection] || !connection.valid() {
			return ErrReportInvalid
		}
		seen[connection] = true
	}
	return r.validateListening()
}

func (r Report) validateListening() error {
	if r.Listening == nil {
		return nil
	}
	if len(*r.Listening) > MaxConnections {
		return ErrReportInvalid
	}
	seen := make(map[Listener]bool, len(*r.Listening))
	for _, listener := range *r.Listening {
		if seen[listener] || !listener.valid() {
			return ErrReportInvalid
		}
		seen[listener] = true
	}
	return nil
}

func (c Connection) valid() bool {
	if c.Port < 1 || c.Port > 65535 || len(c.Name) > MaxNameSize {
		return false
	}
	switch c.Origin {
	case OriginAccount:
		return IsAccountName(c.Name)
	case OriginAddress:
		address, err := netip.ParseAddr(c.Name)
		// Une adresse écrite autrement que l'agent l'écrit (zone, forme mappée,
		// majuscules) n'est pas la sienne.
		return err == nil && address.Zone() == "" && address.String() == c.Name && !address.Is4In6() && !IsLocal(address) && IsLAN(address)
	case OriginInternet:
		return c.Name == ""
	default:
		return false
	}
}

// SortListeners range les lignes par port, portée, protocole, puis compte.
func SortListeners(listeners []Listener) {
	slices.SortFunc(listeners, func(a, b Listener) int {
		if a.Port != b.Port {
			return a.Port - b.Port
		}
		if a.Reach != b.Reach {
			return strings.Compare(string(a.Reach), string(b.Reach))
		}
		if a.Protocol != b.Protocol {
			return strings.Compare(string(a.Protocol), string(b.Protocol))
		}
		return strings.Compare(a.Account, b.Account)
	})
}

// Sort range les lignes par port, puis par source : le même état donne le
// même rapport, que l'agent compare à celui d'avant pour savoir s'il a changé.
func Sort(connections []Connection) {
	slices.SortFunc(connections, func(a, b Connection) int {
		if a.Port != b.Port {
			return a.Port - b.Port
		}
		if a.Origin != b.Origin {
			return strings.Compare(string(a.Origin), string(b.Origin))
		}
		return strings.Compare(a.Name, b.Name)
	})
}

// Held : un port à l'écoute tel que la base le garde, avec le nombre de
// relevés de suite qui l'ont porté (R-E2-3). L'adresse d'écoute n'y est pas.
type Held struct {
	Listener
	FirstSeen   time.Time
	SeenCount   int
	CollectedAt time.Time
}

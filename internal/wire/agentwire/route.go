package agentwire

import (
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/ldesfontaine/kagu/internal/fact/proxyroute"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// La route d'un service (R-D5-5, R-D5-12) : conf/proxy/routes/svc-<id>.yml,
// un routeur par adresse. Le serveur la rend depuis les adresses typées de
// l'ordre ; l'agent la rend à nouveau et compare les octets, comme pour le
// compose.yml. Le texte se compose dans proxyroute, seul lieu d'une route.

// RouteAddress est une adresse routed dans l'ordre : un hôte, un chemin,
// l'unité visée et son port interne (R-D5-2), et ce qu'elle demande devant
// le service (R-D5-20, R-D5-21) : ne pas être indexée, passer par le SSO de
// la machine, un mot de passe pour BasicUser. Jamais de texte libre, jamais
// de secret : le mot de passe part dans le secret de l'ordre
// (DockerSecret.Passwords).
type RouteAddress struct {
	Host      string    `json:"host"`
	Path      string    `json:"path"`
	Unit      string    `json:"unit"`
	Port      int       `json:"port"`
	NoIndex   bool      `json:"noindex,omitempty"`
	SSO       *RouteSSO `json:"sso,omitempty"`
	BasicUser string    `json:"basic_user,omitempty"`
}

// RouteSSO est le SSO qui garde une adresse : son produit, d'une liste
// fermée (shape.SSO*), et le conteneur que le proxy joint ; le port et le
// chemin de vérification sont ceux du produit (proxyroute.ForwardAuthOf).
type RouteSSO struct {
	Product   string `json:"product"`
	Container string `json:"container"`
}

// MaxRouteAddresses borne les adresses d'un ordre ; MaxRouteBytes, la route
// rendue, qui tient aussi dans le marqueur de la montée.
const (
	MaxRouteAddresses = 32
	MaxRouteBytes     = 16 << 10
)

// Le dossier des routes du proxy, sous conf/<unité du proxy>/ : Traefik le
// lit (le modèle du proxy, providers.file.directory). L'agent le crée
// et le marque au déploiement du proxy ; il n'écrit dans aucun autre.
const (
	RoutesDirName   = "routes"
	routeFilePrefix = "svc-"
	routeFileSuffix = ".yml"
	routerSeparator = "-"
)

var (
	// RoutesMarker : le marqueur du dossier routes/ que l'agent a créé.
	RoutesMarker = "." + brand.ID + "-routes"
	// FixedRouteName : la route fixe vers l'interface (R-D5-16), dont
	// l'agent lit l'hôte réservé.
	FixedRouteName = brand.ID + routeFileSuffix
)

// La route fixe vers l'interface (R-ADR-5, R-D5-9) : un fichier déclaré du
// proxy de la machine Kagu, que le serveur rend depuis public_url. Le proxy
// joint serve par host-gateway (proxySeatHost).
var (
	// FixedRouteFile : la route fixe parmi les fichiers déclarés du proxy,
	// dans le dossier routes/ de son conf_dir.
	FixedRouteFile = path.Join(RoutesDirName, FixedRouteName)
	// ForwardSecretKey : la variable de l'.env du proxy qui porte le secret
	// du mode SSO ; la route fixe la cite, l'agent la remplit (R-D5-9).
	ForwardSecretKey = strings.ToUpper(brand.ID) + "_FORWARD_SECRET"
)

// FixedRouteSSO : le SSO devant l'interface : l'adresse de son forwardAuth,
// et les chemins qui ont leur propre preuve et ne passent pas par lui.
type FixedRouteSSO struct {
	ForwardAuth string
	OpenPaths   []string
}

// RenderFixedRoute rend la route fixe vers serve, qui écoute servePort sur
// docker0 (R-B1-8). Avec un SSO, l'en-tête du secret cite ForwardSecretKey :
// aucun secret n'est écrit dans la route (R-D5-9).
func RenderFixedRoute(hosts []string, servePort int, sso *FixedRouteSSO) (string, error) {
	route := proxyroute.FixedRoute{
		Name: brand.ID, Hosts: hosts, Target: "http://" + ProxySeatHostName + ":" + strconv.Itoa(servePort),
	}
	if sso != nil {
		route.SSO = &proxyroute.FixedSSO{
			ForwardAuth: sso.ForwardAuth, SecretHeader: brand.ProxySecretHeader,
			SecretValue: FileRef(ForwardSecretKey), OpenPaths: sso.OpenPaths,
		}
	}
	rendered, err := proxyroute.FixedRoutesFileOf(route)
	if err != nil || len(rendered) > MaxRouteBytes {
		return "", ErrRouteInvalid
	}
	return rendered, nil
}

var (
	// ErrRouteInvalid : une adresse que la route ne peut pas porter.
	ErrRouteInvalid = errors.New("route address cannot be written in a route file")
	// ErrRouteNotOurs : la route reçue n'est pas celle que RenderRoute écrit
	// de ces adresses, ou elle vise une unité absente du compose.
	ErrRouteNotOurs = errors.New("route file is not the one the server renders")
)

// RouteFileName : le fichier de route d'un service.
func RouteFileName(serviceID string) string {
	return routeFilePrefix + serviceID + routeFileSuffix
}

// UsersFileName : le fichier d'utilisateurs d'un service (R-D5-21), à côté
// de sa route ; l'agent seul l'écrit, en 0600, et seulement l'empreinte de
// chaque mot de passe.
func UsersFileName(serviceID string) string {
	return routeFilePrefix + serviceID + proxyroute.UsersFileSuffix
}

// RenderRoute rend la route d'un service ; "" sans adresse, rien à écrire.
// Chaque valeur est jugée avant d'être écrite (proxyroute) : ni règle, ni
// gabarit « {{ », ni priorité ne s'y glissent. Un routeur porte l'identifiant
// du service et son rang : deux services ne partagent aucun nom.
func RenderRoute(serviceID string, addresses []RouteAddress) (string, error) {
	if len(addresses) == 0 {
		return "", nil
	}
	if !IsServiceID(serviceID) || len(addresses) > MaxRouteAddresses {
		return "", ErrRouteInvalid
	}
	routes := make([]proxyroute.Route, 0, len(addresses))
	for index, address := range addresses {
		// Le couple (hôte, chemin) est unique (R-D5-2).
		if !shape.UnitName(address.Unit) || slices.ContainsFunc(addresses[:index], address.samePlace) {
			return "", ErrRouteInvalid
		}
		route := proxyroute.Route{
			Name: serviceID + routerSeparator + strconv.Itoa(index+1),
			Host: address.Host, Path: address.Path, Container: address.Unit, Port: address.Port,
			NoIndex: address.NoIndex, BasicUser: address.BasicUser,
		}
		if address.BasicUser != "" {
			route.UsersFile = proxyroute.RoutesDirInProxy + "/" + UsersFileName(serviceID)
		}
		if address.SSO != nil {
			forwardAuth, known := proxyroute.ForwardAuthOf(address.SSO.Product, address.SSO.Container)
			if !known {
				return "", ErrRouteInvalid
			}
			route.ForwardAuth = &forwardAuth
		}
		routes = append(routes, route)
	}
	route, err := proxyroute.RoutesFileOf(routes)
	if err != nil || len(route) > MaxRouteBytes {
		return "", ErrRouteInvalid
	}
	return route, nil
}

func (a RouteAddress) samePlace(other RouteAddress) bool {
	return a.Host == other.Host && a.Path == other.Path
}

// BasicUsersOf rend les utilisateurs que les adresses demandent, sans
// doublon, dans l'ordre : ceux du fichier d'utilisateurs du service.
func BasicUsersOf(addresses []RouteAddress) []string {
	var users []string
	for _, address := range addresses {
		if address.BasicUser != "" && !slices.Contains(users, address.BasicUser) {
			users = append(users, address.BasicUser)
		}
	}
	return users
}

// MaxBasicPasswordBytes : bcrypt ne lit pas au-delà de 72 octets ; un mot
// de passe plus long serait tronqué sans le dire, il est refusé.
const MaxBasicPasswordBytes = 72

// ErrPasswordsNotOurs : les mots de passe du secret ne sont pas ceux des
// utilisateurs de l'ordre, ou l'un n'a pas la forme d'un mot de passe.
var ErrPasswordsNotOurs = errors.New("order passwords do not match the basic users of its addresses")

// AddressPassword est le mot de passe d'un utilisateur d'adresse, dans le
// secret de l'ordre seulement.
type AddressPassword struct {
	User     string `json:"user"`
	Password string `json:"password"` // #nosec G117 -- le secret signé de l'ordre, jamais gardé.
}

// CheckPasswords juge les mots de passe d'un ordre : au moins un, chacun
// pour un utilisateur d'une adresse de l'ordre, une seule fois, d'un texte
// sans NUL ni retour à la ligne, de MaxBasicPasswordBytes octets au plus.
func CheckPasswords(passwords []AddressPassword, addresses []RouteAddress) error {
	if len(passwords) == 0 {
		return ErrPasswordsNotOurs
	}
	users := BasicUsersOf(addresses)
	for index, sent := range passwords {
		twice := slices.ContainsFunc(passwords[:index], func(other AddressPassword) bool { return other.User == sent.User })
		if twice || !slices.Contains(users, sent.User) || !IsBasicPassword(sent.Password) {
			return ErrPasswordsNotOurs
		}
	}
	return nil
}

// IsBasicPassword : la forme d'un mot de passe d'adresse, telle que le
// serveur et l'agent la jugent.
func IsBasicPassword(password string) bool {
	return password != "" && len(password) <= MaxBasicPasswordBytes && IsTextWithoutNul(password) && !strings.ContainsAny(password, "\r\n")
}

// CheckRoute relit une route reçue : la rend à nouveau de ses adresses et
// compare les octets (patron de CheckCompose). Pas d'adresse et pas de
// route : l'ordre ordinaire.
func CheckRoute(route, serviceID string, addresses []RouteAddress) error {
	if len(route) > MaxRouteBytes {
		return ErrRouteNotOurs
	}
	rendered, err := RenderRoute(serviceID, addresses)
	if err != nil || rendered != route {
		return ErrRouteNotOurs
	}
	return nil
}

// CheckOrderRoute juge la route d'un ordre de déploiement : CheckRoute, puis
// chaque adresse vise une unité de son compose.
func CheckOrderRoute(params DockerParams) error {
	if err := CheckRoute(params.Route, params.ServiceID, params.Addresses); err != nil {
		return err
	}
	if len(params.Addresses) == 0 {
		return nil
	}
	names, err := composeUnitNames(params.Compose)
	if err != nil {
		return err
	}
	for _, address := range params.Addresses {
		if !slices.Contains(names, address.Unit) {
			return ErrRouteNotOurs
		}
	}
	return nil
}

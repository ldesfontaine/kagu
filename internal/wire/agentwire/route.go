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
// l'unité visée et son port interne (R-D5-2). Jamais de texte libre.
type RouteAddress struct {
	Host string `json:"host"`
	Path string `json:"path"`
	Unit string `json:"unit"`
	Port int    `json:"port"`
}

// MaxRouteAddresses borne les adresses d'un ordre ; MaxRouteBytes, la route
// rendue, qui tient aussi dans le marqueur de la montée.
const (
	MaxRouteAddresses = 32
	MaxRouteBytes     = 16 << 10
)

// Le dossier des routes du proxy, sous conf/<unité du proxy>/ : Traefik le
// lit (le modèle du proxy, directory: /etc/traefik/routes). L'agent le crée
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
		routes = append(routes, proxyroute.Route{
			Name: serviceID + routerSeparator + strconv.Itoa(index+1),
			Host: address.Host, Path: address.Path, Container: address.Unit, Port: address.Port,
		})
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

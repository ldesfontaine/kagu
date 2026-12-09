package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La route d'un service (R-D5-4, R-D5-12, R-D5-16) : svc-<id>.yml, dans le
// dossier routes/ du proxy de la machine. L'agent ne l'écrit que dans le
// dossier qu'il a créé et marqué au déploiement du proxy, et qu'il a noté
// avec la place du proxy ; jamais au bout d'un lien. Il l'écrit après la
// santé bonne, la retire quand l'ordre n'a plus d'adresse ou que le service
// est retiré, et ne touche à aucun autre fichier du dossier.

// routesDirOfProxy : routes/ sous le dossier du proxy, conf/<unité>/routes.
var routesDirOfProxy = path.Join(agentwire.ConfDirName, agentwire.ProxySeatUnit, agentwire.RoutesDirName)

// fixedRouteHost : l'hôte d'une règle Host(`…`) de la route fixe.
var fixedRouteHost = regexp.MustCompile("Host\\(`([^`]*)`\\)")

// errNoRoutesDir : la machine n'a pas de dossier routes/ que l'agent a créé
// (pas de proxy, ou un proxy déployé avant T07-07) ; aucune route ne s'écrit.
var errNoRoutesDir = errors.New("no routes folder of a proxy deployed by the agent")

// ensureRoutesDir crée routes/ et son marqueur au déploiement du proxy. Un
// routes/ déjà là sans marqueur n'est pas à l'agent : il le laisse tel quel,
// et n'y écrira rien.
func ensureRoutesDir(dir *os.Root) error {
	for _, name := range []string{agentwire.ConfDirName, path.Dir(routesDirOfProxy)} {
		if err := ensureDir(dir, name, confDirMode); err != nil {
			return err
		}
	}
	exists, err := judgeDirEntry(dir, routesDirOfProxy)
	if exists || err != nil {
		return err
	}
	if err := ensureDir(dir, routesDirOfProxy, confDirMode); err != nil {
		return err
	}
	if err := fsx.WriteAtomic(dir, path.Join(routesDirOfProxy, agentwire.RoutesMarker), nil, confFileMode); err != nil {
		return failWith(agentwire.ReasonPathUnwritable, err)
	}
	return nil
}

// openRoutes ouvre le dossier routes/ du proxy noté avec sa place, étage par
// étage sans suivre de lien, et vérifie son marqueur : un fichier ordinaire.
// Rend aussi la place notée. errNoRoutesDir s'il n'y en a pas.
func (t dockerTools) openRoutes(root string) (*os.Root, proxySeat, error) {
	seat, held, err := t.loadProxySeat()
	if err != nil {
		return nil, proxySeat{}, err
	}
	if !held || seat.Folder == "" || !agentwire.IsServiceFolder(seat.Folder) {
		return nil, proxySeat{}, errNoRoutesDir
	}
	base, err := os.OpenRoot(root)
	if err != nil {
		return nil, proxySeat{}, err
	}
	defer base.Close()
	routes, err := serviceDir(base, path.Join(seat.Folder, routesDirOfProxy), openStages)
	if err != nil {
		return nil, proxySeat{}, err
	}
	if routes == nil {
		return nil, proxySeat{}, errNoRoutesDir
	}
	if info, err := routes.Lstat(agentwire.RoutesMarker); err != nil || !info.Mode().IsRegular() {
		_ = routes.Close()
		return nil, proxySeat{}, fmt.Errorf("%w: %s is not marked", errNoRoutesDir, routesDirOfProxy)
	}
	return routes, seat, nil
}

// reservedHosts lit les hôtes de la route fixe de l'interface (R-D5-16).
// Absente, rien n'est réservé : l'interface n'est pas derrière ce proxy. Là
// mais illisible, ou sans hôte : l'agent ne sait pas ce qu'il protège, il
// refuse (échec fermé).
func reservedHosts(routes *os.Root) ([]string, error) {
	info, err := routes.Lstat(agentwire.FixedRouteName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", agentwire.FixedRouteName)
	}
	file, err := routes.Open(agentwire.FixedRouteName)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	content, err := fsx.ReadLimited(file, agentwire.MaxRouteBytes)
	if err != nil {
		return nil, err
	}
	var fixed struct {
		HTTP struct {
			Routers map[string]struct {
				Rule string `yaml:"rule"`
			} `yaml:"routers"`
		} `yaml:"http"`
	}
	if err := yaml.Unmarshal(content, &fixed); err != nil {
		return nil, fmt.Errorf("read %s: %w", agentwire.FixedRouteName, err)
	}
	var hosts []string
	for _, router := range fixed.HTTP.Routers {
		for _, match := range fixedRouteHost.FindAllStringSubmatch(router.Rule, -1) {
			host := shape.CanonicalHost(match[1])
			if host == "" {
				return nil, fmt.Errorf("%s names a host that is not one: %q", agentwire.FixedRouteName, match[1])
			}
			hosts = append(hosts, host)
		}
	}
	if len(hosts) == 0 {
		return nil, fmt.Errorf("%s names no host", agentwire.FixedRouteName)
	}
	return hosts, nil
}

// errRouteHostReserved : une adresse porte l'hôte de la route fixe.
var errRouteHostReserved = errors.New("an address carries the host of the interface")

// judgeRouteHosts refuse une adresse sur un hôte de la route fixe.
func judgeRouteHosts(routes *os.Root, addresses []agentwire.RouteAddress) error {
	if len(addresses) == 0 {
		return nil
	}
	hosts, err := reservedHosts(routes)
	if err != nil {
		return err
	}
	for _, address := range addresses {
		if slices.Contains(hosts, address.Host) {
			return errRouteHostReserved
		}
	}
	return nil
}

// refuseReservedHost juge, avant toute écriture, les adresses d'un ordre
// contre la route fixe (R-D5-16) : route_host_reserved, quoi que dise
// l'ordre, même signé. Sans dossier routes/, rien ne s'écrira : le jugement
// se refait à l'écriture.
func (t dockerTools) refuseReservedHost(job dockerJob) error {
	if len(job.params.Addresses) == 0 {
		return nil
	}
	routes, _, err := t.openRoutes(job.root)
	if err != nil {
		return nil
	}
	defer routes.Close()
	if err := judgeRouteHosts(routes, job.params.Addresses); errors.Is(err, errRouteHostReserved) {
		return refuseWith(agentwire.ReasonRouteHostReserved, err)
	}
	return nil
}

// settleRoute pose la route du service une fois sa santé bonne, ou la
// retire quand l'ordre n'en porte pas (route vide) ; le proxy suit la route
// sur le réseau du service (settleProxyLink). Le service tourne déjà : une
// route qui ne s'écrit pas se dit dans la sortie, sans faire échouer
// l'ordre ; le verdict de l'adresse le montrera.
func (t dockerTools) settleRoute(ctx context.Context, root, serviceID string, addresses []agentwire.RouteAddress, route string) []agentwire.OutputLine {
	if !agentwire.IsServiceID(serviceID) {
		return nil
	}
	name := agentwire.RouteFileName(serviceID)
	routes, seat, err := t.openRoutes(root)
	if err != nil {
		if route == "" {
			return nil
		}
		return []agentwire.OutputLine{stdout("route not written: " + err.Error())}
	}
	defer routes.Close()
	if route == "" {
		return append(removeRoute(routes, name), t.settleProxyLink(ctx, routes, seat, serviceID, false)...)
	}
	if err := judgeRouteHosts(routes, addresses); err != nil {
		return []agentwire.OutputLine{stdout("route not written: " + err.Error())}
	}
	if err := fsx.WriteAtomic(routes, name, []byte(route), confFileMode); err != nil {
		return []agentwire.OutputLine{stdout("route not written: " + err.Error())}
	}
	return append([]agentwire.OutputLine{stdout("route written " + name)}, t.settleProxyLink(ctx, routes, seat, serviceID, true)...)
}

// removeRoute retire la route du service, lien compris, jamais un dossier.
func removeRoute(routes *os.Root, name string) []agentwire.OutputLine {
	info, err := routes.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || info.IsDir() {
		return []agentwire.OutputLine{stdout("route not removed: " + name + " is not a file")}
	}
	if err := routes.Remove(name); err != nil {
		return []agentwire.OutputLine{stdout("route not removed: " + err.Error())}
	}
	if err := fsx.SyncDir(routes, "."); err != nil {
		return []agentwire.OutputLine{stdout("route removed " + name + ", folder not synced")}
	}
	return []agentwire.OutputLine{stdout("route removed " + name)}
}

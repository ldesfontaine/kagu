package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le réseau d'un service exposé avec le proxy (R-D5-15, R-ADR-9) :
// kagu-proxy-<id>, interne (pas de passerelle : le proxy garde une seule
// route par défaut, par kagu-proxy), sur la /28 que l'ordre porte. L'agent le
// crée avant up ; il y relie le proxy quand il écrit la route, après la
// santé, l'en délie quand la route part, et le retire avec le service. Les
// réseaux où le proxy est relié se notent dans le marqueur de routes/, une
// ligne chacun : au redéploiement du proxy, l'agent les relie de nouveau.

const (
	// proxyNetworkLabel porte l'identifiant du service : un réseau du même
	// nom sans lui n'est pas à l'agent.
	proxyNetworkLabel = "proxy-network"
	// Les labels que Compose pose sur un conteneur : le proxy est l'unité
	// « proxy » du projet de la place.
	composeProjectLabel = "com.docker.compose.project"
	composeServiceLabel = "com.docker.compose.service"
	// maxLinkedBytes borne la lecture du marqueur : une ligne par service.
	maxLinkedBytes = 64 << 10
)

// CreateServiceNetwork crée le réseau du service avec le proxy, interne, sur
// subnet, s'il n'est pas déjà là sous son label. Un réseau du même nom qui
// n'est pas à l'agent fait échouer la création ; une plage déjà prise par un
// autre réseau de la machine aussi (Docker la refuse).
func (c execCompose) CreateServiceNetwork(ctx context.Context, serviceID, subnet string) ([]agentwire.OutputLine, error) {
	// bounded: l'identifiant est jugé (IsServiceID), la plage aussi
	// (agentwire.CheckOrderProxySubnet) ; le reste est constant.
	network, label := agentwire.ProxyNetworkOf(serviceID), serviceNetworkLabel(serviceID)
	found, err := c.hasOwnNetwork(ctx, network, label)
	if err != nil || found {
		return nil, err
	}
	arguments := []string{"network", "create", "--driver", "bridge", "--internal", "--subnet", subnet, "--label", label, network}
	return c.run(ctx, "docker network create "+network, arguments)
}

// RemoveServiceNetwork retire le réseau du service avec le proxy, s'il est
// celui que l'agent a créé.
func (c execCompose) RemoveServiceNetwork(ctx context.Context, serviceID string) ([]agentwire.OutputLine, error) {
	return c.removeOwnNetwork(ctx, agentwire.ProxyNetworkOf(serviceID), serviceNetworkLabel(serviceID))
}

func serviceNetworkLabel(serviceID string) string {
	return brand.LabelPrefix + proxyNetworkLabel + "=" + serviceID
}

// LinkProxy relie le conteneur du proxy au réseau, s'il ne l'est pas déjà.
// Arrêté, il l'est aussi : Docker le branche à son départ.
func (c execCompose) LinkProxy(ctx context.Context, network, proxyProject string) ([]agentwire.OutputLine, error) {
	id, linked, err := c.proxyOn(ctx, network, proxyProject)
	if err != nil || id == "" || linked {
		return nil, err
	}
	return c.run(ctx, "docker network connect "+network, []string{"network", "connect", network, id})
}

// UnlinkProxy délie le conteneur du proxy du réseau, s'il y est.
func (c execCompose) UnlinkProxy(ctx context.Context, network, proxyProject string) ([]agentwire.OutputLine, error) {
	id, linked, err := c.proxyOn(ctx, network, proxyProject)
	if err != nil || !linked {
		return nil, err
	}
	return c.run(ctx, "docker network disconnect "+network, []string{"network", "disconnect", network, id})
}

// proxyOn rend le conteneur du proxy (vide s'il n'y en a pas) et dit s'il est
// sur le réseau.
func (c execCompose) proxyOn(ctx context.Context, network, proxyProject string) (id string, linked bool, err error) {
	// bounded: le projet vient de la note de la place, le réseau de
	// ProxyNetworkOf sur un identifiant jugé.
	proxy := []string{"--filter", "label=" + composeProjectLabel + "=" + proxyProject, "--filter", "label=" + composeServiceLabel + "=" + agentwire.ProxySeatUnit}
	found, err := c.run(ctx, "docker ps "+proxyProject, append([]string{"ps", "--all", "--quiet"}, proxy...))
	if err != nil {
		return "", false, err
	}
	id = firstStdout(found)
	if id == "" || !isContainerRef(id) {
		return "", false, nil
	}
	on, err := c.run(ctx, "docker ps "+network, []string{"ps", "--all", "--quiet", "--filter", "network=" + network, "--filter", "id=" + id})
	return id, hasStdout(on), err
}

func firstStdout(lines []agentwire.OutputLine) string {
	for _, line := range lines {
		if line.Stream == "stdout" && line.Line != "" {
			return strings.TrimSpace(line.Line)
		}
	}
	return ""
}

// isContainerRef : un identifiant de conteneur, court ou complet.
func isContainerRef(id string) bool {
	return len(id) >= 12 && len(id) <= 64 && strings.Trim(id, "0123456789abcdef") == ""
}

// settleProxyLink relie le proxy au réseau du service quand sa route vient
// d'être écrite (linked), l'en délie quand elle part. Le proxy lui-même, à
// son redéploiement, est relié de nouveau à chaque réseau noté. Comme la
// route, un lien qui ne se fait pas se dit dans la sortie sans faire échouer
// l'ordre.
func (t dockerTools) settleProxyLink(ctx context.Context, routes *os.Root, seat proxySeat, serviceID string, linked bool) []agentwire.OutputLine {
	project := agentwire.ComposeProjectOf(seat.Folder)
	if serviceID == seat.ServiceID {
		return t.relinkProxy(ctx, routes, project)
	}
	network := agentwire.ProxyNetworkOf(serviceID)
	networks, err := readLinkedNetworks(routes)
	if err != nil {
		return []agentwire.OutputLine{stdout("proxy not linked: " + err.Error())}
	}
	noted := slices.Contains(networks, network)
	if linked {
		if !noted {
			// Noté d'abord : un proxy relié l'est toujours dans la note.
			if err := writeLinkedNetworks(routes, append(networks, network)); err != nil {
				return []agentwire.OutputLine{stdout("proxy not linked: " + err.Error())}
			}
		}
		if _, err := t.compose.LinkProxy(ctx, network, project); err != nil {
			return []agentwire.OutputLine{stdout("proxy not linked: " + err.Error())}
		}
		return []agentwire.OutputLine{stdout("proxy linked " + network)}
	}
	if !noted {
		return nil
	}
	if _, err := t.compose.UnlinkProxy(ctx, network, project); err != nil {
		return []agentwire.OutputLine{stdout("proxy not unlinked: " + err.Error())}
	}
	kept := slices.DeleteFunc(networks, func(name string) bool { return name == network })
	if err := writeLinkedNetworks(routes, kept); err != nil {
		return []agentwire.OutputLine{stdout("proxy unlinked " + network + ", note not written")}
	}
	return []agentwire.OutputLine{stdout("proxy unlinked " + network)}
}

// relinkProxy relie le proxy redéployé à chaque réseau noté : son conteneur
// neuf n'est que sur kagu-proxy.
func (t dockerTools) relinkProxy(ctx context.Context, routes *os.Root, project string) []agentwire.OutputLine {
	networks, err := readLinkedNetworks(routes)
	if err != nil {
		return []agentwire.OutputLine{stdout("proxy not relinked: " + err.Error())}
	}
	var output []agentwire.OutputLine
	for _, network := range networks {
		if _, err := t.compose.LinkProxy(ctx, network, project); err != nil {
			output = append(output, stdout("proxy not linked "+network+": "+err.Error()))
			continue
		}
		output = append(output, stdout("proxy linked "+network))
	}
	return output
}

// readLinkedNetworks lit le marqueur de routes/ : une ligne par réseau où le
// proxy est relié. Une ligne qui n'est pas le nom d'un réseau de service est
// ignorée : la note ne fait pas relier le proxy ailleurs.
func readLinkedNetworks(routes *os.Root) ([]string, error) {
	file, err := routes.Open(agentwire.RoutesMarker)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	content, err := fsx.ReadLimited(file, maxLinkedBytes)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", agentwire.RoutesMarker, err)
	}
	var networks []string
	for line := range strings.Lines(string(content)) {
		network := strings.TrimSpace(line)
		serviceID, isService := strings.CutPrefix(network, brand.ProxyNetwork+"-")
		if isService && agentwire.IsServiceID(serviceID) && !slices.Contains(networks, network) {
			networks = append(networks, network)
		}
	}
	return networks, nil
}

// writeLinkedNetworks réécrit le marqueur, trié.
func writeLinkedNetworks(routes *os.Root, networks []string) error {
	sorted := slices.Sorted(slices.Values(networks))
	content := strings.Join(sorted, "\n")
	if content != "" {
		content += "\n"
	}
	if err := fsx.WriteAtomic(routes, agentwire.RoutesMarker, []byte(content), confFileMode); err != nil {
		return failWith(agentwire.ReasonPathUnwritable, err)
	}
	return nil
}

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La place du proxy sur kagu-proxy (R-D5-15, R-D5-18). Le fichier de l'ordre
// la réclame (la carte kagu-proxy), il ne l'accorde pas : l'agent juge sur ce
// qu'il tient lui-même, le réseau qu'il a créé, l'adresse qu'il a réservée et
// le service pour lequel il l'a créé.

const (
	proxySeatName  = "proxy-seat.json"
	maxSeatBytes   = 4 << 10
	seatFileMode   = 0o600
	proxySeatLabel = "proxy-seat"
)

// proxySeat est ce que l'agent note quand il crée kagu-proxy.
type proxySeat struct {
	ServiceID string `json:"service_id"`
	Network   string `json:"network"`
	Address   string `json:"address"`
	// Folder : le dossier du proxy, où l'agent a créé routes/ (R-D5-12).
	// Absent d'une note d'avant T07-07 : noté au déploiement suivant.
	Folder string `json:"folder,omitempty"`
}

// claimsProxySeat dit si l'ordre réclame la place du proxy, et si sa forme la
// permet : une seule unité, « proxy », d'un service rangé sous le dossier du
// socle. Un service ordinaire (svc_blog/app) qui la réclame est refusé.
func claimsProxySeat(params agentwire.DockerParams) (claims, allowed bool) {
	claimants, err := agentwire.ProxySeatUnits(params.Compose)
	if err != nil {
		return false, false
	}
	if len(claimants) == 0 {
		return false, true
	}
	project, nested := agentwire.ProjectFolderOf(params.Folder)
	onTheBase := nested && directory.NamesTheBase(project)
	return true, onTheBase && slices.Equal(claimants, []string{agentwire.ProxySeatUnit})
}

// loadProxySeat rend la place tenue ; held faux si l'agent n'a encore rien
// créé.
func (t dockerTools) loadProxySeat() (seat proxySeat, held bool, err error) {
	if t.stateDir == nil {
		return proxySeat{}, false, errors.New("no state folder to note the proxy seat")
	}
	content, err := fsx.ReadPrivate(t.stateDir, proxySeatName, maxSeatBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return proxySeat{}, false, nil
	}
	if err != nil {
		return proxySeat{}, false, fmt.Errorf("read proxy seat: %w", err)
	}
	if err := json.Unmarshal(content, &seat); err != nil {
		return proxySeat{}, false, fmt.Errorf("read proxy seat: %w", err)
	}
	return seat, true, nil
}

// seatIsFree dit si l'agent accorde la place à ce service : il ne la tient
// pour personne, ou il la tient pour lui, à l'adresse qu'il a réservée. Une
// note illisible refuse : l'agent ne devine pas.
func (t dockerTools) seatIsFree(serviceID string) bool {
	seat, held, err := t.loadProxySeat()
	if err != nil {
		return false
	}
	return !held || (seat.ServiceID == serviceID && seat.Network == brand.ProxyNetwork && seat.Address == agentwire.ProxySeatAddress)
}

// holdProxySeat crée kagu-proxy, avec sa plage et son ip_range, au premier
// déploiement du proxy, puis le note avec le service pour lequel il l'a créé
// et son dossier. La note passe d'abord : un réseau déjà là sans note n'est
// pas à lui, la création échoue et la note est retirée. Une place déjà tenue
// garde son réseau ; seul son dossier se note s'il manque.
func (t dockerTools) holdProxySeat(ctx context.Context, serviceID, folder string) ([]agentwire.OutputLine, error) {
	// Rejugée à l'écriture : deux ordres acceptés place libre ne se déploient pas tous deux.
	if !t.seatIsFree(serviceID) {
		return nil, refuseWith(agentwire.ReasonBadOrder, errors.New("proxy seat is held for another service"))
	}
	seat, held, err := t.loadProxySeat()
	if err != nil {
		return nil, refuseWith(agentwire.ReasonBadOrder, err)
	}
	if held && seat.Folder == folder {
		return nil, nil
	}
	seat = proxySeat{ServiceID: serviceID, Network: brand.ProxyNetwork, Address: agentwire.ProxySeatAddress, Folder: folder}
	if err := t.saveProxySeat(seat); err != nil {
		return nil, err
	}
	if held {
		return nil, nil
	}
	lines, err := t.compose.CreateProxyNetwork(ctx)
	if err != nil {
		if removeErr := t.stateDir.Remove(proxySeatName); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
		return lines, refuseWith(agentwire.ReasonComposeFailed, err)
	}
	return lines, nil
}

func (t dockerTools) saveProxySeat(seat proxySeat) error {
	content, err := json.Marshal(seat)
	if err != nil {
		return fmt.Errorf("encode proxy seat: %w", err)
	}
	if err := fsx.WriteAtomic(t.stateDir, proxySeatName, content, seatFileMode); err != nil {
		return failWith(agentwire.ReasonPathUnwritable, err)
	}
	return nil
}

// releaseProxySeat rend la place quand le service purgé est celui pour lequel
// l'agent l'a notée (R-D5-15) : kagu-proxy part d'abord, la note ensuite. Un
// réseau qui ne part pas laisse la note : la place reste tenue, la purge
// échoue et se rejoue. Une note d'un autre service ne bouge pas ; une note
// illisible non plus (l'agent ne devine pas, la place reste fermée).
func (t dockerTools) releaseProxySeat(ctx context.Context, serviceID string) ([]agentwire.OutputLine, error) {
	seat, held, err := t.loadProxySeat()
	if err != nil {
		return []agentwire.OutputLine{stdout("proxy seat note unreadable, left as it is")}, nil
	}
	if !held || seat.ServiceID != serviceID {
		return nil, nil
	}
	lines, err := t.compose.RemoveProxyNetwork(ctx)
	if err != nil {
		return lines, failWith(agentwire.ReasonComposeFailed, err)
	}
	if err := t.stateDir.Remove(proxySeatName); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return lines, failWith(agentwire.ReasonPathUnwritable, err)
	}
	return lines, nil
}

// CreateProxyNetwork lance la création de kagu-proxy : pont, plage fixe,
// passerelle en .1, plage dynamique qui n'atteint pas l'adresse du proxy.
func (c execCompose) CreateProxyNetwork(ctx context.Context) ([]agentwire.OutputLine, error) {
	// bounded: tout est constant côté agent ; aucun argument ne vient de l'ordre.
	arguments := []string{"network", "create", "--driver", "bridge",
		"--subnet", agentwire.ProxySeatSubnet, "--gateway", agentwire.ProxySeatGateway, "--ip-range", agentwire.ProxySeatRange,
		"--label", brand.LabelPrefix + proxySeatLabel + "=true", brand.ProxyNetwork}
	return c.run(ctx, "docker network create "+brand.ProxyNetwork, arguments)
}

// RemoveProxyNetwork retire kagu-proxy s'il porte le label que l'agent pose à
// sa création : un réseau du même nom créé par un autre n'est pas à lui.
func (c execCompose) RemoveProxyNetwork(ctx context.Context) ([]agentwire.OutputLine, error) {
	// bounded: nom et label sont des constantes de l'agent ; aucun argument ne
	// vient de l'ordre.
	return c.removeOwnNetwork(ctx, brand.ProxyNetwork, brand.LabelPrefix+proxySeatLabel+"=true")
}

// removeOwnNetwork retire le réseau name s'il porte label, celui que l'agent
// a posé à sa création.
func (c execCompose) removeOwnNetwork(ctx context.Context, name, label string) ([]agentwire.OutputLine, error) {
	found, err := c.hasOwnNetwork(ctx, name, label)
	if err != nil || !found {
		return nil, err
	}
	return c.run(ctx, "docker network rm "+name, []string{"network", "rm", name})
}

// hasOwnNetwork dit si le réseau name existe et porte label.
func (c execCompose) hasOwnNetwork(ctx context.Context, name, label string) (bool, error) {
	found, err := c.run(ctx, "docker network ls "+name, []string{"network", "ls", "--quiet",
		"--filter", "name=^" + name + "$", "--filter", "label=" + label})
	return hasStdout(found), err
}

// hasStdout dit si une sortie porte une ligne non vide sur stdout.
func hasStdout(lines []agentwire.OutputLine) bool {
	return slices.ContainsFunc(lines, func(line agentwire.OutputLine) bool { return line.Stream == "stdout" && line.Line != "" })
}

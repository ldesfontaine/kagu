package directory

import (
	"context"
	"slices"
)

// firstProposedPort est le premier port proposé : 8080 est celui de serve, il
// n'est jamais proposé (R-D1-11).
const firstProposedPort = 8081

// ProposedHostPort rend le premier port de l'hôte libre à partir de 8081, ou 0
// si plus aucun ne l'est jusqu'à 65535.
func ProposedHostPort(taken []int) int {
	for port := firstProposedPort; port <= 65535; port++ {
		if !slices.Contains(taken, port) {
			return port
		}
	}
	return 0
}

// ProposedHostPortOn propose le port à publier sur une machine. « Pris » = déclaré
// par un service de la machine ou publié par un conteneur relevé, déclaré ou
// non (QA-34) ; un port tenu hors Docker ne se voit pas avant T07-01.
func (d *Directory) ProposedHostPortOn(ctx context.Context, machineID string) (int, error) {
	declared, err := d.store.ListDeclaredServices(ctx, Filter{MachineID: machineID})
	if err != nil {
		return 0, err
	}
	taken, err := d.takenHostPorts(ctx, machineID, declared)
	if err != nil {
		return 0, err
	}
	return ProposedHostPort(taken), nil
}

// takenHostPorts rend les ports de l'hôte pris sur la machine : ceux que les
// services déclarés publient (declared, ceux de la machine) et ceux que ses
// conteneurs relevés publient. La copie d'un environnement le lit aussi
// (R-C2-5) : un seul sens de « pris ».
func (d *Directory) takenHostPorts(ctx context.Context, machineID string, declared []Service) ([]int, error) {
	var taken []int
	for _, service := range declared {
		taken = append(taken, service.Definition().DeclaredHostPorts()...)
	}
	if d.containers == nil {
		return taken, nil
	}
	living, err := d.containers.List(ctx, machineID)
	if err != nil {
		return nil, err
	}
	for _, item := range living {
		if item.IsArchived() {
			continue
		}
		taken = append(taken, publishedTCPHostPorts(item)...)
	}
	return taken, nil
}

// ProxyServes dit si un service de la machine fournit le proxy : sans lui, un
// service n'est joignable que par son port publié (R-ADR-3).
func (d *Directory) ProxyServes(ctx context.Context, machineID string) (bool, error) {
	declared, err := d.store.ListDeclaredServices(ctx, Filter{MachineID: machineID})
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(declared, func(service Service) bool {
		return service.Definition().ProvidesTheProxy()
	}), nil
}

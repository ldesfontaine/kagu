package directory

import (
	"context"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

// Les bancs des tests de T07-06 : ils appellent les fonctions canoniques
// (ProposeAddress, la ligne « Nom », AddressChecker.CheckBaseDomain) dans un
// DNS fait de tables.

// proposalCase est ce que la proposition lit : le domaine de base de la machine
// du service, le nom du service, le nom du projet et de l'environnement où il
// est rangé, et si cet environnement est le principal (main = 1).
// Project et Environment sont vides pour un service non rangé.
type proposalCase struct {
	Base        string
	Service     string
	Project     string
	Environment string
	Main        bool
}

func proposeAddressForTest(t *testing.T, in proposalCase) (host string, ok bool) {
	t.Helper()
	return ProposeAddress(in.Base, in.Service, in.Project, in.Environment, in.Main)
}

// zoneApexes : les noms qui portent des NS dans le DNS du banc. apps.client.example.org
// est un sous-domaine délégué : il n'admet pas de CNAME non plus.
var zoneApexes = []string{"client.example.org", "client.shop.example.org", "apps.client.example.org", "example.org"}

// tableResolver est un DNS de tables : Wildcard répond pour tout nom sous Base
// (l'enregistrement générique), Failure fait échouer chaque résolution ;
// chaque nom résolu est noté.
type tableResolver struct {
	Base     string
	Wildcard []string
	Failure  error
	Lookups  *[]string
}

func (r tableResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	if r.Lookups != nil {
		*r.Lookups = append(*r.Lookups, host)
	}
	if r.Failure != nil {
		return nil, r.Failure
	}
	if r.Base == "" || !strings.HasSuffix(host, "."+r.Base) || len(r.Wildcard) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	var resolved []net.IPAddr
	for _, address := range r.Wildcard {
		resolved = append(resolved, net.IPAddr{IP: net.ParseIP(address)})
	}
	return resolved, nil
}

func (r tableResolver) LookupNS(_ context.Context, host string) ([]*net.NS, error) {
	if r.Lookups != nil {
		*r.Lookups = append(*r.Lookups, "NS "+host)
	}
	if slices.Contains(zoneApexes, host) {
		return []*net.NS{{Host: "ns1.registrar.example."}}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

// nameCase est ce que la phrase de la ligne « Nom » lit en plus du verdict de
// T07-04 : le nom public de la machine (vide : aucun) et l'adresse que serve
// lui voit (machines.address, avec ou sans port).
type nameCase struct {
	Host           string
	PublicName     string
	MachineAddress string
}

// nameSentenceForTest rend la clé de catalogue et les arguments de la phrase
// « ce qu'il reste à faire » d'un nom qui ne résout pas.
func nameSentenceForTest(t *testing.T, in nameCase) (key string, args map[string]string) {
	t.Helper()
	checker := AddressChecker{resolver: tableResolver{}, now: time.Now}
	line := checker.judgeName(context.Background(), in.Host, nil, publicAddresses([]string{in.MachineAddress}), in.PublicName)
	if line.Todo == nil {
		return "", nil
	}
	return line.Todo.Key, line.Todo.Args
}

// baseDomainCheck est ce que la vérification de l'enregistrement générique
// lit : le domaine de base, ce que serve voit de la machine, son nom public, et
// le DNS : Wildcard donne les adresses que rend n'importe quel nom sous le
// domaine de base (l'enregistrement générique) ; nul : aucun ne résout.
type baseDomainCheck struct {
	Base            string
	MachineAddress  string
	PublicName      string
	Wildcard        []string
	ResolverFailure error
}

// baseDomainResult est le relevé : valide ou non, le ton (ok, warn, danger),
// la phrase, et chaque nom que le serveur a résolu, dans l'ordre.
type baseDomainResult struct {
	Valid   bool
	Tone    string
	TodoKey string
	TodoArg map[string]string
	Lookups []string
}

// checkBaseDomainForTest joue la vérification contre un DNS fait de la table.
func checkBaseDomainForTest(t *testing.T, in baseDomainCheck) baseDomainResult {
	t.Helper()
	var lookups []string
	checker := AddressChecker{
		resolver: tableResolver{Base: in.Base, Wildcard: in.Wildcard, Failure: in.ResolverFailure, Lookups: &lookups},
		now:      time.Now,
	}
	verdict := checker.CheckBaseDomain(context.Background(), MachineReach{Addresses: []string{in.MachineAddress}, BaseDomain: in.Base, PublicName: in.PublicName})
	result := baseDomainResult{Valid: verdict.Valid(), Tone: string(verdict.Tone), Lookups: lookups}
	if verdict.Todo != nil {
		result.TodoKey, result.TodoArg = verdict.Todo.Key, verdict.Todo.Args
	}
	return result
}

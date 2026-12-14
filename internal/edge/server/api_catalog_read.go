package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/resource"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// codeModelNotFound : aucun modèle de ce nom au catalogue.
const codeModelNotFound = "catalog.model_not_found"

// catalogCardJSON est la carte d'un modèle : ce que la grille montre et que la
// fiche reprend.
type catalogCardJSON struct {
	Name     string `json:"name"`
	Version  int    `json:"version"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Category string `json:"category"`
	Nature   string `json:"nature"`
	// Source : « release » (officiel) ou « import ».
	Source string `json:"source"`
	// Icon : l'adresse de l'icône sur l'interface, vide sans icône : la tuile
	// garde l'initiale (R-D6-15).
	Icon string `json:"icon"`
}

func catalogCardOf(model catalog.Model) catalogCardJSON {
	card := catalogCardJSON{
		Name: model.Name, Version: model.Version, Title: model.Title, Summary: model.Summary,
		Category: model.Category, Nature: model.Nature, Source: model.Source,
	}
	if model.HasIcon {
		card.Icon = "/api/catalog/" + model.Name + "/icon"
	}
	return card
}

type catalogListJSON struct {
	// Categories : les choix du filtre, dans l'ordre où ils s'affichent.
	Categories []string          `json:"categories"`
	Models     []catalogCardJSON `json:"models"`
}

// listCatalog rend une carte par modèle, la plus haute version de chaque nom.
// Une lecture : elle n'écrit rien.
func (s *Server) listCatalog(w http.ResponseWriter, r *http.Request) {
	models, err := s.reader.ListCatalogModels(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	list := catalogListJSON{Categories: httpx.ConvertAll(catalog.ShownCategories(), func(category directory.Category) string { return string(category) })}
	list.Models = httpx.ConvertAll(models, catalogCardOf)
	s.writeAPI(w, http.StatusOK, list)
}

type catalogUnitJSON struct {
	Name    string `json:"name"`
	Image   string `json:"image"`
	Version string `json:"version"`
}

type catalogPortJSON struct {
	Published int `json:"published"`
	Target    int `json:"target"`
}

type catalogMemoryJSON struct {
	Needed     int64  `json:"needed"`
	LowestFree *int64 `json:"lowest_free"`
	Level      string `json:"level"`
}

type catalogDiskJSON struct {
	Needed  int64  `json:"needed"`
	Free    *int64 `json:"free"`
	Blocked bool   `json:"blocked"`
	Reason  string `json:"reason"`
}

type catalogAddressJSON struct {
	Kind string `json:"kind"`
	URL  string `json:"url"`
	Port int    `json:"port"`
}

type catalogBackupJSON struct {
	State string `json:"state"`
}

// catalogAddsJSON est « Ce que ça ajoute » : memory, disk et address ne sont
// là qu'avec une machine.
type catalogAddsJSON struct {
	Units   []catalogUnitJSON   `json:"units"`
	Memory  *catalogMemoryJSON  `json:"memory,omitempty"`
	Disk    *catalogDiskJSON    `json:"disk,omitempty"`
	Folders []string            `json:"folders"`
	Ports   []catalogPortJSON   `json:"ports"`
	Address *catalogAddressJSON `json:"address,omitempty"`
	Backup  catalogBackupJSON   `json:"backup"`
	// Variables : tirées et à saisir ; vides tant que le modèle n'en déclare pas.
	Variables catalogVariablesJSON `json:"variables"`
	// Refusal : la clé du refus du plan d'apply, vide sinon.
	Refusal string `json:"refusal"`
}

type catalogVariablesJSON struct {
	Drawn []string `json:"drawn"`
	Asked []string `json:"asked"`
}

type catalogDetailJSON struct {
	catalogCardJSON
	Adds catalogAddsJSON `json:"adds"`
}

func catalogAddsFrom(adds manifest.Adds) catalogAddsJSON {
	shown := catalogAddsJSON{
		Units:   httpx.ConvertAll(adds.Units, func(unit manifest.AddedUnit) catalogUnitJSON { return catalogUnitJSON(unit) }),
		Folders: append([]string{}, adds.Folders...),
		Ports: httpx.ConvertAll(adds.Ports, func(port directory.PublishedPort) catalogPortJSON {
			return catalogPortJSON{Published: port.Host, Target: port.Target}
		}),
		Backup:  catalogBackupJSON{State: string(adds.Backup)},
		Refusal: adds.Refusal,
		Variables: catalogVariablesJSON{
			Drawn: append([]string{}, adds.Variables.Drawn...),
			Asked: append([]string{}, adds.Variables.Asked...),
		},
	}
	if adds.Memory != nil {
		shown.Memory = &catalogMemoryJSON{Needed: adds.Memory.Needed, LowestFree: adds.Memory.LowestFree, Level: string(adds.Memory.Level)}
	}
	if adds.Disk != nil {
		shown.Disk = &catalogDiskJSON{Needed: adds.Disk.Needed, Free: adds.Disk.Free, Blocked: adds.Disk.Blocked, Reason: adds.Disk.Reason}
	}
	if adds.Address != nil {
		shown.Address = &catalogAddressJSON{Kind: string(adds.Address.Kind), URL: adds.Address.Host, Port: adds.Address.Port}
	}
	return shown
}

// getCatalogModel rend la fiche d'un modèle et, avec ?machine=, ce qu'il
// ajouterait à cette machine. Une lecture : le plan d'apply est demandé, rien
// n'est écrit.
func (s *Server) getCatalogModel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	row, err := s.reader.GetCatalogModel(ctx, r.PathValue("name"))
	if errors.Is(err, catalog.ErrNotFound) {
		s.apiRefuse(w, http.StatusNotFound, codeModelNotFound)
		return
	}
	if s.failed(w, r, err, nil) {
		return
	}
	adds, err := s.catalogAddsOf(ctx, row, r.URL.Query().Get("machine"))
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, catalogDetailJSON{catalogCardJSON: catalogCardOf(row), Adds: adds})
}

// catalogAddsOf rend « Ce que ça ajoute » d'un modèle sur la machine (la
// machine Kagu quand elle est vide) : la fiche et la demande d'un jeton le
// lisent ici, calculé à l'instant de la lecture. Rien n'est écrit.
func (s *Server) catalogAddsOf(ctx context.Context, row catalog.Model, machineID string) (catalogAddsJSON, error) {
	var facts *manifest.MachineFacts
	if machineID != "" {
		found, err := s.machines.Get(ctx, machineID)
		if err != nil {
			return catalogAddsJSON{}, err
		}
		read, err := s.machineFactsFor(ctx, machineID, found.BaseDomain)
		if err != nil {
			return catalogAddsJSON{}, err
		}
		facts = &read
	}
	destinations, err := s.reader.CountExternalDestinations(ctx)
	if err != nil {
		return catalogAddsJSON{}, err
	}
	adds, err := s.manifest.WhatItAdds(ctx, row, machineID, facts, destinations)
	if err != nil {
		return catalogAddsJSON{}, err
	}
	return catalogAddsFrom(adds), nil
}

// machineFactsFor lit ce que la machine dit d'elle : sa dernière mesure si
// elle est fraîche, son plus bas libre sur 24 h, et par où un service y serait
// joignable. Rien n'est écrit.
func (s *Server) machineFactsFor(ctx context.Context, machineID, baseDomain string) (manifest.MachineFacts, error) {
	var facts manifest.MachineFacts
	current, err := s.resources.Current(ctx, machineID)
	if err != nil {
		return facts, err
	}
	facts.Fresh = current.Available
	if current.Available {
		free := current.Sample.FreeDiskBytes()
		facts.FreeDisk = &free
		lowest, err := s.resources.LowestFreeMemory(ctx, machineID)
		if err != nil && !errors.Is(err, resource.ErrNoSample) {
			return facts, err
		}
		if err == nil {
			facts.LowestFree = &lowest
		}
	}
	if facts.ProxyServes, err = s.directory.ProxyServes(ctx, machineID); err != nil {
		return facts, err
	}
	facts.ProposedPort, err = s.directory.ProposedHostPortOn(ctx, machineID)
	if err != nil {
		return facts, err
	}
	facts.BaseDomain = baseDomain
	return facts, nil
}

// openFirstAccounts dit, par nom de modèle, ceux dont l'application n'est pas
// née installée (R-D6-14 b) : le catalogue en dit l'en-tête. Seuls les
// services installés d'un modèle sont lus ; un modèle que le catalogue ne
// connaît plus n'avertit pas.
func (s *Server) openFirstAccounts(ctx context.Context, services []directory.Service) (map[string]bool, error) {
	warned := map[string]bool{}
	asked := map[string]bool{}
	for _, service := range services {
		name := service.Model.Name
		if name == "" || asked[name] {
			continue
		}
		asked[name] = true
		row, err := s.reader.GetCatalogModel(ctx, name)
		if errors.Is(err, catalog.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		model, problems := manifest.ParseModel([]byte(row.Fragment))
		warned[name] = len(problems) == 0 && model.FirstAccountOpen
	}
	return warned, nil
}

package server

import (
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

// La page « Prendre en main » (D1 §3) : ce que l'écran lit, sans rien juger.
// Les refus viennent clé par clé, le chemin fautif à côté ; les commandes sont
// écrites par le serveur, l'écran les copie.
type adoptionJSON struct {
	ServiceID    string               `json:"service_id"`
	Adopted      bool                 `json:"adopted"`
	ComposeDir   string               `json:"compose_dir"`
	Units        []adoptedUnitJSON    `json:"units"`
	Mounts       []adoptedMountJSON   `json:"mounts"`
	Refusals     []adoptRefusalJSON   `json:"refusals"`
	EnvNames     []string             `json:"env_names"`
	EnvNamesRead bool                 `json:"env_names_read"`
	Commands     adoptionCommandsJSON `json:"commands"`
}

type adoptedUnitJSON struct {
	Name    string   `json:"name"`
	Image   string   `json:"image"`
	Version string   `json:"version"`
	Ports   []string `json:"ports"`
}

type adoptedMountJSON struct {
	Unit   string `json:"unit"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Dir    string `json:"dir"`
	Source string `json:"source"`
	Volume bool   `json:"volume"`
}

// subject : le montage ou le chemin relevé sur la machine, du texte venu
// d'ailleurs, borné et nettoyé.
type adoptRefusalJSON struct {
	Key     string `json:"key"`
	Subject string `json:"subject"`
}

type adoptionCommandsJSON struct {
	Stop   string   `json:"stop"`
	Copies []string `json:"copies"`
	Env    string   `json:"env"`
}

// maxRefusalSubject borne ce que l'écran montre d'un chemin fautif.
const maxRefusalSubject = 512

// cleanAdoptText : un texte relevé sur la machine (chemin, label Compose),
// nettoyé puis borné avant l'écran.
func cleanAdoptText(text string) string {
	cleaned, _ := untrusted.Strip(text)
	return untrusted.Bound(cleaned, maxRefusalSubject)
}

func adoptionToJSON(adoption deploy.Adoption) adoptionJSON {
	service := adoption.Service
	written := adoptionJSON{
		ServiceID: service.ID, ComposeDir: cleanAdoptText(adoption.ComposeDir), EnvNames: orEmpty(adoption.EnvNames), EnvNamesRead: adoption.EnvNamesRead,
		Adopted: directory.IsAdopted(service),
		Units: httpx.ConvertAll(adoption.Definition.Units, func(unit directory.UnitDefinition) adoptedUnitJSON {
			return adoptedUnitJSON{Name: unit.Name, Image: unit.Image, Version: unit.Version, Ports: orEmpty(unit.Ports)}
		}),
		Mounts: httpx.ConvertAll(adoption.Mounts, func(mount directory.AdoptedMount) adoptedMountJSON {
			return adoptedMountJSON{Unit: mount.Unit, Name: mount.Name, Path: mount.Path, Dir: mount.Dir, Source: mount.Source, Volume: mount.Volume}
		}),
		Refusals: httpx.ConvertAll(adoption.Refusals, func(refused directory.AdoptRefusal) adoptRefusalJSON {
			subject, _ := untrusted.Strip(refused.Subject)
			return adoptRefusalJSON{Key: refused.Key, Subject: untrusted.Bound(subject, maxRefusalSubject)}
		}),
		Commands: adoptionCommandsJSON{Stop: adoption.Commands.Stop, Copies: orEmpty(adoption.Commands.Copies), Env: adoption.Commands.Env},
	}
	return written
}

// proposeAdoption ouvre la page « Prendre en main » : la proposition, et les
// noms du .env que l'agent lit à cette ouverture (une écriture du registre,
// jamais un GET, ARB-77 P1). La requête attend l'agent, borné.
func (s *Server) proposeAdoption(w http.ResponseWriter, r *http.Request) {
	var request struct{}
	if !s.readAPI(w, r, &request) {
		return
	}
	adoption, err := s.deploy.ProposeAdoption(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, adoptionToJSON(adoption))
}

// adoptedJSON : le service pris en main, et l'ordre qui prépare son dossier.
type adoptedJSON struct {
	Service declaredServiceJSON `json:"service"`
	Run     actionRunJSON       `json:"run"`
}

// adoptService fait « Confirmer » : ranger, prendre en main, préparer.
func (s *Server) adoptService(w http.ResponseWriter, r *http.Request) {
	var request moveRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	to := directory.Destination{ProjectName: request.ProjectName}
	if request.EnvironmentID != nil {
		to.EnvironmentID = *request.EnvironmentID
	}
	adopted, run, err := s.deploy.Adopt(r.Context(), r.PathValue("id"), to)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	observed, err := s.observedServices(r.Context(), []directory.Service{adopted})
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusCreated, adoptedJSON{Service: observed[0], Run: actionRunToJSON(run)})
}

// unadoptService fait « Rendre la main » : la déclaration seule change.
func (s *Server) unadoptService(w http.ResponseWriter, r *http.Request) {
	var request struct{}
	if !s.readAPI(w, r, &request) {
		return
	}
	service, err := s.directory.UnadoptService(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	observed, err := s.observedServices(r.Context(), []directory.Service{service})
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, observed[0])
}

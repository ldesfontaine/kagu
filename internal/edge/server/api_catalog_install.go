package server

import (
	"context"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/proxymodel"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// proxyInstallJSON : ce que la fiche d'une machine dit de « Installer le
// proxy » ; reason est vide quand il est offert. EnvironmentID est
// l'environnement de « socle » où le geste range le modèle, vide quand il n'y
// en a pas : le geste est alors refusé (catalog.environment_not_base).
type proxyInstallJSON struct {
	Offered       bool   `json:"offered"`
	Reason        string `json:"reason"`
	EnvironmentID string `json:"environment_id"`
}

// proxyVerdictOf juge l'offre du proxy sur une machine : les services qu'elle
// porte et le dernier relevé de ses ports. La fiche et le geste le lisent tous
// deux ici, pour que l'écran n'offre que ce que le serveur accepterait.
func (s *Server) proxyVerdictOf(ctx context.Context, machineID string) (proxymodel.Verdict, error) {
	services, err := s.reader.ListDeclaredServices(ctx, directory.Filter{MachineID: machineID})
	if err != nil {
		return proxymodel.Verdict{}, err
	}
	var listening []hostconn.Listener
	known := false
	if s.listening != nil {
		listening, known = s.listening.Listening(machineID)
	}
	return proxymodel.Judge(services, listening, known), nil
}

func (s *Server) proxyInstallOf(ctx context.Context, machineID string) (proxyInstallJSON, error) {
	verdict, err := s.proxyVerdictOf(ctx, machineID)
	if err != nil {
		return proxyInstallJSON{}, err
	}
	projects, err := s.reader.ListProjects(ctx)
	if err != nil {
		return proxyInstallJSON{}, err
	}
	return proxyInstallJSON{Offered: verdict.Offered, Reason: string(verdict.Reason), EnvironmentID: directory.BaseEnvironmentID(projects)}, nil
}

type catalogInstallRequest struct {
	Model         string `json:"model"`
	MachineID     string `json:"machine_id"`
	EnvironmentID string `json:"environment_id"`
}

// installCatalogModel est catalog.install : il déclare le modèle du proxy dans
// un environnement de « socle », sur une machine dont les ports 80 et 443 sont
// libres, sans rien déployer. Il n'est pas une route de jeton (R-GESTE-6).
func (s *Server) installCatalogModel(w http.ResponseWriter, r *http.Request) {
	var request catalogInstallRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	if request.Model != proxymodel.Name {
		s.failed(w, r, proxymodel.ErrModelUnknown, nil)
		return
	}
	found, err := s.machines.Get(r.Context(), request.MachineID)
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	projects, err := s.reader.ListProjects(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	if !directory.EnvironmentOfTheBase(projects, request.EnvironmentID) {
		s.failed(w, r, proxymodel.ErrNotTheBase, nil)
		return
	}
	definition, err := manifest.ModelDefinition(proxymodel.Model(), found.ID, request.EnvironmentID)
	if s.failed(w, r, err, nil) {
		return
	}
	// Le verdict se rejuge sous le verrou de l'annuaire : deux gestes
	// simultanés ne voient pas tous deux la machine sans proxy (R-D5-1).
	admit := func(ctx context.Context) error {
		verdict, err := s.proxyVerdictOf(ctx, found.ID)
		if err != nil {
			return err
		}
		return verdict.Refusal()
	}
	created, err := s.directory.InstallService(r.Context(), definition, proxymodel.Name, admit)
	if s.failed(w, r, err, nil) {
		return
	}
	observed, err := s.observedServices(r.Context(), []directory.Service{created})
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusCreated, observed[0])
}

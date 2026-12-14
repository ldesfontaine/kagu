package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/domain/deploy"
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

// catalogInstallRequest est le corps de catalog.install. Tous les champs sont
// facultatifs sauf model : un champ vide veut dire « sans y toucher » (projet
// au nom du modèle, environnement principal ou « production », nom du modèle,
// adresse proposée). environment_id ne sert qu'au proxy, dans « socle ».
type catalogInstallRequest struct {
	Model         string            `json:"model"`
	ModelDigest   string            `json:"model_digest"`
	MachineID     string            `json:"machine_id"`
	EnvironmentID string            `json:"environment_id"`
	Project       string            `json:"project"`
	Environment   string            `json:"environment"`
	Address       string            `json:"address"`
	Name          string            `json:"name"`
	Secrets       map[string]string `json:"secrets"`
}

// installedJSON est ce que l'installation a écrit : l'écran de fin n'en
// recalcule rien, et le projet s'ouvre sur son service (R-OBJ-10).
type installedJSON struct {
	Service     installedServiceJSON     `json:"service"`
	Project     installedProjectJSON     `json:"project"`
	Environment installedEnvironmentJSON `json:"environment"`
	Folder      string                   `json:"folder"`
	Address     string                   `json:"address"`
	NoIndex     bool                     `json:"no_index"`
}

type installedServiceJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type installedProjectJSON struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Created bool   `json:"created"`
}

type installedEnvironmentJSON struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Main    bool   `json:"main"`
	Created bool   `json:"created"`
}

func installedOf(installed directory.Installed) installedJSON {
	service := installed.Service
	folder, _ := service.PlannedFolder()
	return installedJSON{
		Service:     installedServiceJSON{ID: service.ID, Name: service.Name},
		Project:     installedProjectJSON{ID: service.ProjectID, Name: service.ProjectName, Created: installed.ProjectCreated},
		Environment: installedEnvironmentJSON{ID: service.EnvironmentID, Name: service.EnvironmentName, Main: installed.Place.Main, Created: installed.EnvironmentCreated},
		Folder:      folder, Address: installed.Address, NoIndex: installed.NoIndex,
	}
}

// installPlan est ce que catalog.install écrirait, jugé sans rien écrire : la
// personne qui installe, le jeton qui demande et la confirmation de sa demande
// passent tous par installPlanOf (une règle, un côté).
type installPlan struct {
	model      catalog.Model
	definition directory.ServiceDefinition
	place      directory.Placement
	secrets    catalog.Secrets
}

// installPlanOf juge la demande contre le catalogue, les machines et
// l'annuaire. byToken ferme ce qu'un jeton ne fait jamais : porter un secret,
// installer un modèle qui en exige un, créer un projet (R-D6-11, R-SEC-4).
func (s *Server) installPlanOf(ctx context.Context, request catalogInstallRequest, byToken bool) (installPlan, error) {
	model, err := s.reader.GetCatalogModel(ctx, request.Model)
	if err != nil {
		return installPlan{}, err
	}
	if request.ModelDigest != "" && request.ModelDigest != model.Digest {
		return installPlan{}, catalog.ErrModelChanged
	}
	machineID := request.MachineID
	if machineID == "" {
		machineID = machine.LocalID
	}
	target, err := s.machines.Get(ctx, machineID)
	if err != nil {
		return installPlan{}, err
	}
	if err := deploy.JudgeInstallOn(target, s.now()); err != nil {
		return installPlan{}, err
	}
	definition, err := manifest.InstallDefinition(model, target.ID)
	if err != nil {
		return installPlan{}, err
	}
	if request.Name != "" {
		if err := directory.CheckServiceName(request.Name, ""); err != nil {
			return installPlan{}, err
		}
		definition.Name, definition.ComposeProject = request.Name, request.Name
	}
	secrets := catalog.SecretsOf(definition.Variables)
	if byToken && (len(request.Secrets) > 0 || secrets.AsksATypedSecret()) {
		return installPlan{}, catalog.ErrSecretByToken
	}
	if err := secrets.Judge(request.Secrets); err != nil {
		return installPlan{}, err
	}
	projects, err := s.reader.ListProjects(ctx)
	if err != nil {
		return installPlan{}, err
	}
	place := model.PlaceFor(projects, request.Project, request.Environment)
	if byToken && place.NewProject() {
		return installPlan{}, directory.ErrProjectNotFound
	}
	if err := place.Check(); err != nil {
		return installPlan{}, err
	}
	return installPlan{model: model, definition: definition, place: place, secrets: secrets}, nil
}

// installCatalogModel est catalog.install : il déclare un modèle du catalogue
// sans le déployer (R-D6-2), et le modèle du proxy, livré avec le binaire,
// dans « socle ». Une personne l'appelle ; un jeton dépose une demande
// (boundedInstall) que la confirmation rejoue ici, sous le jeton.
func (s *Server) installCatalogModel(w http.ResponseWriter, r *http.Request) {
	var request catalogInstallRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	if request.Model == proxymodel.Name {
		s.installProxy(w, r, request)
		return
	}
	_, byToken := apiTokenFrom(r.Context())
	plan, err := s.installPlanOf(r.Context(), request, byToken)
	if errors.Is(err, catalog.ErrNotFound) {
		s.apiRefuse(w, http.StatusNotFound, codeModelNotFound)
		return
	}
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	installed, err := s.directory.InstallService(r.Context(), directory.Installation{
		Definition: plan.definition, Model: plan.model.Ref(), Place: plan.place,
		Address: request.Address, ProposeAddress: true,
	})
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusCreated, installedOf(installed))
}

// installProxy déclare le modèle du proxy dans un environnement de « socle »,
// sur une machine dont les ports 80 et 443 sont libres, sans rien déployer.
func (s *Server) installProxy(w http.ResponseWriter, r *http.Request, request catalogInstallRequest) {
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
	definition, err := manifest.ModelDefinition(proxymodel.Model(), found.ID, "")
	if s.failed(w, r, err, nil) {
		return
	}
	place, err := directory.PlacementOfEnvironment(projects, request.EnvironmentID)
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
	installed, err := s.directory.InstallService(r.Context(), directory.Installation{
		Definition: definition, Model: proxymodel.Ref(), Place: place, Admit: admit,
	})
	if s.failed(w, r, err, nil) {
		return
	}
	observed, err := s.observedServices(r.Context(), []directory.Service{installed.Service})
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusCreated, observed[0])
}

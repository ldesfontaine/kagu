package server

import (
	"errors"
	"net/http"
	"slices"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// assistantFieldJSON est un champ à choix de l'assistant : sa valeur
// préremplie, si elle existe déjà, et ce qu'on peut choisir. Fixed : le champ
// n'est pas offert, le modèle est rangé d'office (R-D6-7).
type assistantFieldJSON struct {
	Value   string   `json:"value"`
	Exists  bool     `json:"exists"`
	Choices []string `json:"choices"`
	Fixed   bool     `json:"fixed"`
}

type assistantAddressJSON struct {
	Value   string `json:"value"`
	NoIndex bool   `json:"no_index"`
	// Required : le modèle cite l'adresse du service dans son env ; sans
	// adresse, le déploiement est refusé (deploy.env_marker_unknown).
	Required bool `json:"required"`
}

type assistantTypedJSON struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
	// Open : le champ est ouvert d'office ; un secret facultatif reste replié.
	Open bool `json:"open"`
}

type assistantSecretsJSON struct {
	Drawn []string             `json:"drawn"`
	Typed []assistantTypedJSON `json:"typed"`
}

// assistantMachineJSON est une machine où le modèle peut se déclarer ; Usable
// faux : elle est grisée avec sa raison (la clé du refus) et, pour un droit
// absent, de quoi le lever.
type assistantMachineJSON struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Usable bool     `json:"usable"`
	Reason string   `json:"reason"`
	Fix    *fixJSON `json:"fix"`
}

type assistantMoreJSON struct {
	ServiceName   string                 `json:"service_name"`
	ChooseMachine bool                   `json:"choose_machine"`
	Machine       string                 `json:"machine"`
	Machines      []assistantMachineJSON `json:"machines"`
}

// assistantFormJSON est la page de l'assistant : les quatre champs préremplis
// et ce qui est replié sous « Plus de réglages » (R-D6-6). Le serveur dit
// tout, l'écran ne recalcule rien.
type assistantFormJSON struct {
	// ModelDigest : l'empreinte vue, que l'installation renvoie.
	ModelDigest string               `json:"model_digest"`
	Project     assistantFieldJSON   `json:"project"`
	Environment assistantFieldJSON   `json:"environment"`
	Address     assistantAddressJSON `json:"address"`
	Secrets     assistantSecretsJSON `json:"secrets"`
	More        assistantMoreJSON    `json:"more"`
	Folder      string               `json:"folder"`
}

// getCatalogAssistant rend la page de l'assistant d'un modèle, pour le projet,
// l'environnement et la machine que la personne a choisis ou laissés. Une
// lecture : rien n'est écrit. Les noms se jugent comme l'installation les
// jugera (PlaceFor, PreviewInstall).
func (s *Server) getCatalogAssistant(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	model, err := s.reader.GetCatalogModel(ctx, r.PathValue("name"))
	if errors.Is(err, catalog.ErrNotFound) {
		s.apiRefuse(w, http.StatusNotFound, codeModelNotFound)
		return
	}
	if s.failed(w, r, err, nil) {
		return
	}
	definition, err := manifest.InstallDefinition(model, "")
	if s.failed(w, r, err, nil) {
		return
	}
	projects, err := s.reader.ListProjects(ctx)
	if s.failed(w, r, err, nil) {
		return
	}
	machines, err := s.assistantMachines(r)
	if s.failed(w, r, err, nil) {
		return
	}
	query := r.URL.Query()
	chosen := chosenMachine(machines, query.Get("machine"))
	place := model.PlaceFor(projects, query.Get("project"), query.Get("environment"))
	preview := directory.Preview{Name: model.Name}
	if chosen != "" {
		preview, err = s.directory.PreviewInstall(ctx, chosen, model.Name, place)
		if s.failed(w, r, err, machine.ErrNotFound) {
			return
		}
	}
	form := assistantFormJSON{
		ModelDigest: model.Digest,
		Project:     assistantProject(model, projects, place),
		Environment: assistantEnvironment(model, projects, place),
		Address:     assistantAddressJSON{Value: preview.Address, NoIndex: preview.NoIndex, Required: definition.CitesAddress()},
		Secrets:     assistantSecretsOf(catalog.SecretsOf(definition.Variables)),
		More:        assistantMoreJSON{ServiceName: preview.Name, ChooseMachine: len(machines) > 1, Machine: chosen, Machines: machines},
		Folder:      preview.Folder,
	}
	s.writeAPI(w, http.StatusOK, form)
}

// assistantMachines liste les machines qui ont un agent actif, chacune avec le
// jugement du déploiement (deploy.JudgeInstallOn) : l'assistant grise ce que
// l'installation refuserait.
func (s *Server) assistantMachines(r *http.Request) ([]assistantMachineJSON, error) {
	all, err := s.machines.List(r.Context())
	if err != nil {
		return nil, err
	}
	listed := []assistantMachineJSON{}
	for _, status := range all {
		if state := status.PresenceState(); state != machine.PresenceOnline && state != machine.PresenceOffline {
			continue
		}
		listed = append(listed, assistantMachineOf(status, deploy.JudgeInstallOn(status, s.now())))
	}
	return listed, nil
}

func assistantMachineOf(status machine.Status, verdict error) assistantMachineJSON {
	found := assistantMachineJSON{ID: status.ID, Name: status.Name, Usable: verdict == nil}
	if key, refused := refusal.KeyOf(verdict); refused {
		found.Reason, found.Fix = key, fixOf(verdict)
	}
	return found
}

// chosenMachine rend la machine demandée si elle est offerte, sinon la
// première qui sert ; vide quand aucune machine ne peut porter le service.
func chosenMachine(machines []assistantMachineJSON, wanted string) string {
	if slices.ContainsFunc(machines, func(offered assistantMachineJSON) bool { return offered.ID == wanted }) {
		return wanted
	}
	index := slices.IndexFunc(machines, func(offered assistantMachineJSON) bool { return offered.Usable })
	if index < 0 {
		return ""
	}
	return machines[index].ID
}

func assistantProject(model catalog.Model, projects []directory.Project, place directory.Placement) assistantFieldJSON {
	field := assistantFieldJSON{Value: place.ProjectName, Exists: !place.NewProject(), Fixed: model.IsInfra(), Choices: []string{}}
	for _, project := range projects {
		if !project.IsTheBase() {
			field.Choices = append(field.Choices, project.Name)
		}
	}
	return field
}

func assistantEnvironment(model catalog.Model, projects []directory.Project, place directory.Placement) assistantFieldJSON {
	field := assistantFieldJSON{Value: place.EnvironmentName, Exists: !place.NewProject() && !place.NewEnvironment(), Fixed: model.IsInfra(), Choices: []string{}}
	if index := slices.IndexFunc(projects, func(project directory.Project) bool { return project.ID == place.ProjectID }); index >= 0 {
		for _, environment := range projects[index].Environments {
			field.Choices = append(field.Choices, environment.Name)
		}
	}
	return field
}

func assistantSecretsOf(secrets catalog.Secrets) assistantSecretsJSON {
	shown := assistantSecretsJSON{Drawn: append([]string{}, secrets.Drawn...), Typed: []assistantTypedJSON{}}
	for _, variable := range secrets.Typed {
		shown.Typed = append(shown.Typed, assistantTypedJSON{Name: variable.Name, Required: variable.Required, Open: variable.Required})
	}
	return shown
}

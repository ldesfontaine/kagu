package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Un service déclaré tel que le front le lit : des faits, les listes
// fermées en mots ; les libellés se traduisent dans le navigateur.
type declaredServiceJSON struct {
	ID          string `json:"id"`
	MachineID   string `json:"machine_id"`
	MachineName string `json:"machine_name"`
	Name        string `json:"name"`
	Title       string `json:"title"`
	Nature      string `json:"nature"`
	// category : la correction de l'opérateur, vide si elle se déduit ;
	// category_deduced : ce que l'image en dit, toujours posée ;
	// category_shown : celle que l'écran affiche (ShownCategory).
	Category        string     `json:"category"`
	CategoryDeduced string     `json:"category_deduced"`
	CategoryShown   string     `json:"category_shown"`
	Origin          string     `json:"origin"`
	ComposeProject  string     `json:"compose_project"`
	PublicURL       string     `json:"public_url"`
	DeclaredBy      string     `json:"declared_by"`
	Provides        []string   `json:"provides"`
	Units           []unitJSON `json:"units"`
	// environment_id vide : le service n'est rangé nulle part ; project_id
	// est le projet de son environnement.
	EnvironmentID string `json:"environment_id"`
	ProjectID     string `json:"project_id"`
	// variables : les variables secrètes déclarées, que l'édition renvoie ;
	// leur état se lit par …/variables.
	Variables []variableJSON `json:"variables"`
	// state : l'état que sa puce montre (directory.ServiceState) ; vide quand
	// rien ne le dit (machine muette, aucun conteneur qui compte).
	State string `json:"state"`
	// mark : la marque de la carte (R-MODE-7, G-18) : « unmanaged » (lancé à
	// la main : « Prendre en main »), « free », ou vide (directory.MarkOf).
	Mark string `json:"mark"`
	// adopting : pris en main, pas encore démarré (directory.IsAdopted) ; la
	// fiche garde alors le chemin vers « Prendre en main ».
	Adopting bool `json:"adopting"`
	// model : le modèle du catalogue d'où le service vient (R-D6-2), null
	// pour un service écrit à la main. first_account : l'avertissement de
	// R-D6-14 (b), null quand l'application naît installée.
	Model        *serviceModelJSON `json:"model"`
	FirstAccount *firstAccountJSON `json:"first_account"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

// variableJSON : une variable secrète déclarée, dans la lecture d'un service
// et dans le corps d'une déclaration. Aucun champ pour une valeur : un corps
// qui en porte une est refusé en entier (DisallowUnknownFields).
type variableJSON struct {
	Name      string   `json:"name"`
	Required  bool     `json:"required"`
	Birth     string   `json:"birth"`
	Generator string   `json:"generator,omitempty"`
	Length    int      `json:"length,omitempty"`
	Aliases   []string `json:"aliases,omitempty"`
	Source    string   `json:"source,omitempty"`
	Help      string   `json:"help,omitempty"`
}

func variableToJSON(variable directory.Variable) variableJSON {
	return variableJSON{
		Name: variable.Name, Required: variable.Required, Birth: string(variable.Birth), Generator: string(variable.Generator),
		Length: variable.Length, Aliases: variable.Aliases, Source: string(variable.Source), Help: variable.Help,
	}
}

func variableOf(request variableJSON) directory.Variable {
	return directory.Variable{
		Name: request.Name, Required: request.Required, Birth: directory.Birth(request.Birth), Generator: directory.Generator(request.Generator),
		Length: request.Length, Aliases: request.Aliases, Source: directory.VariableSource(request.Source), Help: request.Help,
	}
}

type dataMountJSON struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  string `json:"dir"`
}

type unitJSON struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Kind          string   `json:"kind"`
	Image         string   `json:"image"`
	Version       string   `json:"version"`
	Digest        string   `json:"digest"`
	ContainerName string   `json:"container_name"`
	SystemdUnit   string   `json:"systemd_unit"`
	Ports         []string `json:"ports"`
	// Les dossiers de données ; le dir est celui que l'annuaire a figé.
	DataMounts []dataMountJSON `json:"data_mounts"`
	// Ce que l'opérateur veut des mises à jour de l'image : watch, hold,
	// ignore.
	UpdatePolicy string `json:"update_policy"`
	// Le vocabulaire Compose d'une unité gérée ; health nul : aucun contrôle,
	// memory_limit_mb 0 : aucune limite.
	Command       []string                 `json:"command"`
	Entrypoint    []string                 `json:"entrypoint"`
	MemoryLimitMB int                      `json:"memory_limit_mb"`
	Env           map[string]string        `json:"env"`
	EnvHelp       map[string]string        `json:"env_help"`
	Expose        []string                 `json:"expose"`
	DependsOn     []string                 `json:"depends_on"`
	Health        *agentwire.ComposeHealth `json:"health"`
	// Ce que le relevé des unités systemd dit d'une unité binaire ; nul pour
	// une unité conteneur.
	Observed *observedUnitJSON `json:"observed"`
}

// La fiche d'un service déclaré dit en plus ce qui le lie : tant que des
// sondes ou des composants de statut le visent, il ne se supprime pas.
//
// Les adresses et leur verdict sont ici et nulle part ailleurs : la liste,
// ouverte aux jetons, ne les porte pas (ARB-28).
type declaredServiceDetailJSON struct {
	declaredServiceJSON
	Links     linksJSON     `json:"links"`
	Addresses []addressJSON `json:"addresses"`
	// address_protection : ce que la fiche offre devant ses adresses, le SSO
	// ou le mot de passe (R-D5-21).
	AddressProtection protectionOfferJSON `json:"address_protection"`
	// proposed_address : l'adresse que le domaine de base de sa machine lui
	// propose (R-D5-6) ; vide sans domaine de base.
	ProposedAddress string `json:"proposed_address"`
	// public_url_settlement : ce que le geste « Régler l'adresse héritée » fera
	// de la public_url (take, clear) ; vide quand la ligne « à traiter » ne
	// cite pas le service.
	PublicURLSettlement string `json:"public_url_settlement"`
}

type linksJSON struct {
	Probes     []linkedObjectJSON `json:"probes"`
	Components []linkedObjectJSON `json:"components"`
}

type linkedObjectJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Un projet ; publication nul : il n'a pas de page publique. Le titre de la
// page est le sien. service_ids : ceux de tous ses environnements, le
// principal (toujours le premier) d'abord.
type projectJSON struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Title        string            `json:"title"`
	ServiceIDs   []string          `json:"service_ids"`
	Environments []environmentJSON `json:"environments"`
	Publication  *publicationJSON  `json:"publication"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

type environmentJSON struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Main       bool     `json:"main"`
	ServiceIDs []string `json:"service_ids"`
}

// La page publique d'un projet, à /statut/<slug>. La langue est résolue :
// vide en base, c'est celle de l'interface.
type publicationJSON struct {
	Slug         string    `json:"slug"`
	Announcement string    `json:"announcement"`
	Language     string    `json:"language"`
	PublicURL    string    `json:"public_url"`
	PublishedAt  time.Time `json:"published_at"`
}

type declaredServicesResponse struct {
	Services []declaredServiceJSON `json:"services"`
}

// projectsResponse : main_environment_name est le nom que prend le
// principal d'un projet neuf quand rien n'est tapé (R-C1-1) ; le formulaire
// le propose sans l'écrire lui-même.
type projectsResponse struct {
	Projects            []projectJSON `json:"projects"`
	MainEnvironmentName string        `json:"main_environment_name"`
}

// La liste Projets (R-C1-10) : base range le projet en dernier, sous
// « Socle » ; unfiled compte les services non rangés et les propositions
// (R-OBJ-3). Le serveur juge ce qui se montre, l'écran ne le déduit pas.
type shownProjectJSON struct {
	projectJSON
	Base bool `json:"base"`
}

type shownProjectsResponse struct {
	Projects []shownProjectJSON `json:"projects"`
	Unfiled  int                `json:"unfiled"`
}

// Un environnement lu seul, avec le projet qui le porte.
type environmentDetailJSON struct {
	environmentJSON
	ProjectID   string `json:"project_id"`
	ProjectName string `json:"project_name"`
}

// Le corps d'une création ou d'une édition : ce que l'opérateur dit, sans
// ce que le serveur pose (identifiant, provenance, dates). Une unité qui
// garde son identifiant reste la même.
type declaredServiceRequest struct {
	MachineID string `json:"machine_id"`
	Name      string `json:"name"`
	Title     string `json:"title"`
	Nature    string `json:"nature"`
	// Vide : la catégorie se déduit de l'image.
	Category       string `json:"category"`
	Origin         string `json:"origin"`
	ComposeProject string `json:"compose_project"`
	// Refusée si elle n'est pas vide ni celle que la base garde : l'adresse
	// d'un service est une Adresse (directory.CheckPublicURLNotWritten).
	PublicURL string        `json:"public_url"`
	Provides  []string      `json:"provides"`
	Units     []unitRequest `json:"units"`
	// Vide : rangé nulle part.
	EnvironmentID string `json:"environment_id"`
	// Absentes : aucune variable secrète ; une édition les remplace toutes.
	// secret_variables, pas variables : un jeton qui envoie variables reçoit
	// 403 (R-D3-4) et aucun verbe ne porte ce champ (R-SEC-4).
	Variables []variableJSON `json:"secret_variables,omitempty"`
	// NewEnvironment : l'environnement du projet, créé avec le service s'il
	// n'y est pas ; NewProject : le projet et son principal, créés avec lui.
	// Un seul des trois : environment_id, new_environment, new_project.
	NewEnvironment *newEnvironmentRequest `json:"new_environment,omitempty"`
	NewProject     *newProjectRequest     `json:"new_project,omitempty"`
	// LocalRegistry : la personne a confirmé une image d'un registre de sa
	// machine ou de son réseau (R-D1-16). Hors du corps d'un jeton.
	LocalRegistry bool `json:"local_registry,omitempty"`
}

type newEnvironmentRequest struct {
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
}

type newProjectRequest struct {
	Name        string `json:"name"`
	Environment string `json:"environment"`
}

type unitRequest struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Image         string   `json:"image"`
	Version       string   `json:"version"`
	Digest        string   `json:"digest"`
	ContainerName string   `json:"container_name"`
	SystemdUnit   string   `json:"systemd_unit"`
	Ports         []string `json:"ports"`
	// Vide : aucun dossier de données.
	DataMounts []dataMountRequest `json:"data_mounts"`
	// Absente : watch.
	UpdatePolicy string `json:"update_policy,omitempty"`
	// Absents : rien (D1 §5).
	Command       []string                 `json:"command,omitempty"`
	Entrypoint    []string                 `json:"entrypoint,omitempty"`
	MemoryLimitMB int                      `json:"memory_limit_mb,omitempty"`
	Env           map[string]string        `json:"env,omitempty"`
	EnvHelp       map[string]string        `json:"env_help,omitempty"`
	Expose        []string                 `json:"expose,omitempty"`
	DependsOn     []string                 `json:"depends_on,omitempty"`
	Health        *agentwire.ComposeHealth `json:"health,omitempty"`
	// Contrairement aux champs ci-dessus, une clé absente garde ce que
	// l'unité gardée avait (directory.KeepingFilesOf) ; présente, elle
	// remplace, liste vide comprise. Le sha256 n'est pas lu : le serveur le
	// recalcule.
	Files   *[]fileRequest `json:"files,omitempty"`
	ConfDir string         `json:"conf_dir,omitempty"`
}

type fileRequest struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Content string `json:"content"`
	// ReadSHA256 : l'empreinte du contenu que l'éditeur a lu, vide pour un
	// fichier qu'il n'a pas lu ; absente, rien n'est jugé (R-D4-7).
	ReadSHA256 *string `json:"read_sha256,omitempty"`
}

// dataMountRequest : le dir est reçu pour qu'un corps lu de la fiche se
// renvoie tel quel, mais jamais pris : l'annuaire le fige (frozenDataMounts).
type dataMountRequest struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  string `json:"dir,omitempty"`
}

type unitPolicyRequest struct {
	Policy string `json:"policy"`
}

// publication nul : le projet n'est pas publié. environment : le nom de
// l'environnement principal, lu à la création seulement ; vide, « production ».
type projectRequest struct {
	Name        string              `json:"name"`
	Title       string              `json:"title"`
	Environment string              `json:"environment"`
	Publication *publicationRequest `json:"publication"`
}

type publicationRequest struct {
	Slug         string `json:"slug"`
	Announcement string `json:"announcement"`
	Language     string `json:"language"`
}

// serviceModelJSON dit d'où vient un service installé : « nextcloud@4 », et
// l'empreinte du modèle vue à l'installation.
type serviceModelJSON struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
	Digest  string `json:"digest"`
}

// firstAccountJSON : l'application n'est pas née installée, le premier venu
// peut y créer le compte (R-D6-14 b) ; l'écran de fin et la tuile le disent.
type firstAccountJSON struct {
	Warning bool `json:"warning"`
}

func modelOf(found directory.Service) *serviceModelJSON {
	if !found.Model.IsSet() {
		return nil
	}
	return &serviceModelJSON{Name: found.Model.Name, Version: found.Model.Version, Digest: found.Model.Digest}
}

func declaredServiceToJSON(found directory.Service) declaredServiceJSON {
	provides := httpx.ConvertAll(found.Provides, func(capability directory.Capability) string { return string(capability) })
	units := httpx.ConvertAll(found.Units, unitToJSON)
	return declaredServiceJSON{
		ID:              found.ID,
		MachineID:       found.MachineID,
		MachineName:     found.MachineName,
		Name:            found.Name,
		Title:           found.Title,
		Nature:          string(found.Nature),
		Category:        string(found.Category),
		CategoryDeduced: string(found.DeducedCategory()),
		CategoryShown:   string(found.ShownCategory()),
		Origin:          string(found.Origin),
		ComposeProject:  found.ComposeProject,
		PublicURL:       found.PublicURL,
		DeclaredBy:      string(found.DeclaredBy),
		Provides:        provides,
		Units:           units,
		EnvironmentID:   found.EnvironmentID,
		ProjectID:       found.ProjectID,
		Variables:       httpx.ConvertAll(directory.DeclaredVariables(found.Variables), variableToJSON),
		Adopting:        directory.IsAdopted(found),
		Model:           modelOf(found),
		CreatedAt:       found.CreatedAt.UTC(),
		UpdatedAt:       found.UpdatedAt.UTC(),
	}
}

// observedServices écrit les services pour le front, chacun avec son état et
// chaque unité binaire avec ce que le relevé de sa machine en dit : un seul
// relevé lu pour toute la liste.
func (s *Server) observedServices(ctx context.Context, services []directory.Service) ([]declaredServiceJSON, error) {
	observed, err := s.directory.ObservedUnits(ctx, services)
	if err != nil {
		return nil, err
	}
	busy, err := s.reader.ServicesWithOpenRun(ctx)
	if err != nil {
		return nil, err
	}
	shown, err := s.shownStates(ctx, services, busy)
	if err != nil {
		return nil, err
	}
	written := httpx.ConvertAll(services, declaredServiceToJSON)
	warned, err := s.openFirstAccounts(ctx, services)
	if err != nil {
		return nil, err
	}
	for index := range written {
		if warned[services[index].Model.Name] {
			written[index].FirstAccount = &firstAccountJSON{Warning: true}
		}
		state := shown[written[index].ID]
		if state.Known {
			written[index].State = string(state.State)
		}
		written[index].Mark = string(state.Mark)
		for position := range written[index].Units {
			if observation, ok := observed[written[index].Units[position].ID]; ok {
				written[index].Units[position].Observed = observedUnitOf(observation)
			}
		}
	}
	return written, nil
}

// shownStates lit l'état des services donnés : leurs conteneurs et leurs
// machines, chacun chez son composant ; busy est le verrou, lu par l'appelant.
func (s *Server) shownStates(ctx context.Context, services []directory.Service, busy map[string]bool) (map[string]directory.Shown, error) {
	containers, err := s.containers.List(ctx, "")
	if err != nil {
		return nil, err
	}
	machines, err := s.machines.List(ctx)
	if err != nil {
		return nil, err
	}
	return directory.ShownStates(services, containers, machines, s.now(), busy), nil
}

func unitToJSON(unit directory.Unit) unitJSON {
	return unitJSON{
		ID:            unit.ID,
		Name:          unit.Name,
		Kind:          string(unit.Kind),
		Image:         unit.Image,
		Version:       unit.Version,
		Digest:        unit.Digest,
		ContainerName: unit.ContainerName,
		SystemdUnit:   unit.SystemdUnit,
		Ports:         orEmpty(unit.Ports),
		DataMounts:    httpx.ConvertAll(unit.DataMounts, dataMountToJSON),
		Command:       orEmpty(unit.Command),
		Entrypoint:    orEmpty(unit.Entrypoint),
		MemoryLimitMB: unit.MemoryLimitMB,
		UpdatePolicy:  string(unit.UpdatePolicy),
		Env:           orEmptyMap(unit.Env),
		EnvHelp:       orEmptyMap(unit.EnvHelp),
		Expose:        orEmpty(unit.Expose),
		DependsOn:     orEmpty(unit.DependsOn),
		Health:        unit.Health.Clone(),
	}
}

func dataMountToJSON(mount directory.DataMount) dataMountJSON {
	return dataMountJSON{Name: mount.Name, Path: mount.Path, Dir: mount.Dir}
}

// dataMountsOf pose le nom du premier dossier quand l'écran n'en envoie pas :
// il n'en choisit pas (directory.DataPathMount) ; le dir n'est jamais pris.
func dataMountsOf(requests []dataMountRequest) []directory.DataMount {
	mounts := httpx.ConvertAll(requests, func(request dataMountRequest) directory.DataMount {
		return directory.DataMount{Name: request.Name, Path: request.Path}
	})
	if len(mounts) > 0 && mounts[0].Name == "" {
		mounts[0].Name = directory.DataPathMount
	}
	return mounts
}

func linksToJSON(links directory.Links) linksJSON {
	return linksJSON{Probes: linkedObjectsToJSON(links.Probes), Components: linkedObjectsToJSON(links.Components)}
}

func linkedObjectsToJSON(objects []directory.LinkedObject) []linkedObjectJSON {
	return httpx.ConvertAll(objects, func(object directory.LinkedObject) linkedObjectJSON {
		return linkedObjectJSON{ID: object.ID, Name: object.Name}
	})
}

func (s *Server) projectToJSON(r *http.Request, interfaceLanguage lang.Code, found directory.Project) projectJSON {
	response := projectJSON{
		ID:           found.ID,
		Name:         found.Name,
		Title:        found.Title,
		ServiceIDs:   found.ServiceIDs(),
		Environments: httpx.ConvertAll(found.Environments, environmentToJSON),
		CreatedAt:    found.CreatedAt.UTC(),
		UpdatedAt:    found.UpdatedAt.UTC(),
	}
	publication := found.Publication
	if !publication.IsPublished() {
		return response
	}
	language := publication.Language
	if language == "" {
		language = interfaceLanguage
	}
	response.Publication = &publicationJSON{
		Slug: publication.Slug, Announcement: publication.Announcement, Language: string(language),
		PublicURL: s.statusPublicURL(r, publication.Slug), PublishedAt: publication.PublishedAt.UTC(),
	}
	return response
}

func environmentToJSON(environment directory.Environment) environmentJSON {
	return environmentJSON{ID: environment.ID, Name: environment.Name, Main: environment.Main, ServiceIDs: orEmpty(environment.ServiceIDs)}
}

// projectsToJSON résout la langue de l'interface une fois pour la liste.
func (s *Server) projectsToJSON(r *http.Request, found []directory.Project) ([]projectJSON, error) {
	current, err := s.reader.LoadSettings(r.Context())
	if err != nil {
		return nil, err
	}
	projects := make([]projectJSON, 0, len(found))
	for _, project := range found {
		projects = append(projects, s.projectToJSON(r, current.InterfaceLanguage(), project))
	}
	return projects, nil
}

func projectDefinitionOf(request projectRequest) directory.ProjectDefinition {
	definition := directory.ProjectDefinition{Name: request.Name, Title: request.Title, Environment: request.Environment}
	if request.Publication != nil {
		definition.Publication = directory.PublicationDefinition{
			Slug: request.Publication.Slug, Announcement: request.Publication.Announcement,
			Language: lang.Code(request.Publication.Language),
		}
	}
	return definition
}

// publicURLRefusal juge la public_url du corps contre celle que la base garde
// (before nil : une création) : la règle est celle du domaine, pour une
// personne, un jeton et une demande rejouée.
func publicURLRefusal(request declaredServiceRequest, before *directory.Service) error {
	kept := ""
	if before != nil {
		kept = before.PublicURL
	}
	return directory.CheckPublicURLNotWritten(request.PublicURL, kept)
}

func declaredServiceDefinition(request declaredServiceRequest) directory.ServiceDefinition {
	provides := httpx.ConvertAll(request.Provides, func(capability string) directory.Capability { return directory.Capability(capability) })
	units := make([]directory.UnitDefinition, 0, len(request.Units))
	for _, unit := range request.Units {
		units = append(units, directory.UnitDefinition{
			ID:            unit.ID,
			Name:          unit.Name,
			Image:         unit.Image,
			Version:       unit.Version,
			Digest:        unit.Digest,
			ContainerName: unit.ContainerName,
			SystemdUnit:   unit.SystemdUnit,
			Ports:         unit.Ports,
			DataMounts:    dataMountsOf(unit.DataMounts),
			Command:       unit.Command,
			Entrypoint:    unit.Entrypoint,
			MemoryLimitMB: unit.MemoryLimitMB,
			UpdatePolicy:  container.UpdatePolicy(unit.UpdatePolicy),
			Env:           unit.Env,
			EnvHelp:       unit.EnvHelp,
			Expose:        unit.Expose,
			DependsOn:     unit.DependsOn,
			Health:        unit.Health,
			Files:         declaredFilesOf(unit.Files),
			ConfDir:       unit.ConfDir,
		})
	}
	return directory.ServiceDefinition{
		MachineID:      request.MachineID,
		Name:           request.Name,
		Title:          request.Title,
		Nature:         directory.Nature(request.Nature),
		Category:       directory.Category(request.Category),
		Origin:         directory.Origin(request.Origin),
		ComposeProject: request.ComposeProject,
		Provides:       provides,
		Units:          units,
		EnvironmentID:  request.EnvironmentID,
		Variables:      httpx.ConvertAll(request.Variables, variableOf),
	}
}

// declaredFilesOf : nil pour une clé absente, une liste vide pour [].
func declaredFilesOf(requests *[]fileRequest) []directory.FileDefinition {
	if requests == nil {
		return nil
	}
	files := make([]directory.FileDefinition, 0, len(*requests))
	for _, request := range *requests {
		files = append(files, directory.FileDefinition{Name: request.Name, Path: request.Path, Content: request.Content, ReadSHA256: request.ReadSHA256})
	}
	return files
}

type proposedPortResponse struct {
	HostPort int  `json:"host_port"`
	ViaProxy bool `json:"via_proxy"`
}

// getProposedPort rend le port à publier proposé sur une machine ; rien n'est
// écrit, la déclaration reste createDeclaredService.
func (s *Server) getProposedPort(w http.ResponseWriter, r *http.Request) {
	machineID := r.URL.Query().Get("machine")
	if _, err := s.machines.Get(r.Context(), machineID); s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	port, err := s.directory.ProposedHostPortOn(r.Context(), machineID)
	if s.failed(w, r, err, nil) {
		return
	}
	viaProxy, err := s.directory.ProxyServes(r.Context(), machineID)
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, proposedPortResponse{HostPort: port, ViaProxy: viaProxy})
}

func (s *Server) listDeclaredServices(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	filter := directory.Filter{
		MachineID: query.Get("machine"), ProjectID: query.Get("project"),
		EnvironmentID: query.Get("environment"), Unplaced: query.Get("unplaced") == "1",
	}
	found, err := s.reader.ListDeclaredServices(r.Context(), filter)
	if s.failed(w, r, err, nil) {
		return
	}
	services, err := s.observedServices(r.Context(), found)
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, declaredServicesResponse{Services: services})
}

func (s *Server) getDeclaredService(w http.ResponseWriter, r *http.Request) {
	found, err := s.reader.GetDeclaredService(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	links, err := s.reader.ListServiceLinks(r.Context(), found.ID)
	if s.failed(w, r, err, nil) {
		return
	}
	addresses, err := s.reader.ListAddresses(r.Context(), found.ID)
	if s.failed(w, r, err, nil) {
		return
	}
	observed, err := s.observedServices(r.Context(), []directory.Service{found})
	if s.failed(w, r, err, nil) {
		return
	}
	proposed, err := s.directory.ProposedAddress(r.Context(), found)
	if s.failed(w, r, err, nil) {
		return
	}
	settlement, err := s.directory.SettlementOfPublicURL(r.Context(), found.ID)
	if s.failed(w, r, err, nil) {
		return
	}
	shownAddresses, offer, err := s.addressesWithRoutes(r.Context(), found, addresses)
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, declaredServiceDetailJSON{
		declaredServiceJSON: observed[0], Links: linksToJSON(links), Addresses: shownAddresses,
		AddressProtection: offer, ProposedAddress: proposed, PublicURLSettlement: string(settlement),
	})
}

// createDeclared déclare le service, avec le projet ou l'environnement que la
// requête demande de créer du même geste ; une requête n'en demande qu'un.
func (s *Server) createDeclared(ctx context.Context, request declaredServiceRequest, definition directory.ServiceDefinition) (directory.Service, error) {
	switch {
	case request.NewEnvironment != nil && request.NewProject != nil:
		return directory.Service{}, directory.ErrEnvironmentInvalid
	case request.NewEnvironment != nil:
		target := directory.NewEnvironment{ProjectID: request.NewEnvironment.ProjectID, Name: request.NewEnvironment.Name}
		return s.directory.CreateServiceInNewEnvironment(ctx, definition, target)
	case request.NewProject != nil:
		target := directory.ProjectDefinition{Name: request.NewProject.Name, Environment: request.NewProject.Environment}
		return s.directory.CreateServiceInNewProject(ctx, definition, target)
	}
	return s.directory.CreateService(ctx, definition)
}

// L'opérateur déclare le service, ses unités et ce qu'il fournit ; le
// composant valide et répond par la clé du refus.
func (s *Server) createDeclaredService(w http.ResponseWriter, r *http.Request) {
	var request declaredServiceRequest
	if !s.readAPIWithin(w, r, &request, maxManifestRequest) {
		return
	}
	if s.failed(w, r, publicURLRefusal(request, nil), nil) {
		return
	}
	definition := declaredServiceDefinition(request)
	if s.failed(w, r, s.checkRegistries(r, nil, definition, request.LocalRegistry), nil) {
		return
	}
	created, err := s.createDeclared(r.Context(), request, definition)
	if s.failed(w, r, err, directory.ErrProjectNotFound) {
		return
	}
	observed, err := s.observedServices(r.Context(), []directory.Service{created})
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusCreated, observed[0])
}

// L'édition remplace la définition entière : les unités dont le corps
// redonne l'identifiant restent, celles qu'il omet sont supprimées.
func (s *Server) updateDeclaredService(w http.ResponseWriter, r *http.Request) {
	var request declaredServiceRequest
	if !s.readAPIWithin(w, r, &request, maxManifestRequest) {
		return
	}
	before, found, err := s.declaredBefore(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, nil) {
		return
	}
	if !found {
		s.apiNotFound(w)
		return
	}
	if s.failed(w, r, publicURLRefusal(request, before), nil) {
		return
	}
	definition := keepingApplyFields(before, declaredServiceDefinition(request))
	if s.failed(w, r, s.checkRegistries(r, before, definition, request.LocalRegistry), nil) {
		return
	}
	updated, err := s.directory.UpdateService(r.Context(), r.PathValue("id"), definition)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	observed, err := s.observedServices(r.Context(), []directory.Service{updated})
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, observed[0])
}

// Supprimer un service que des sondes ou des composants de statut visent
// encore est refusé, avec le plan : l'opérateur les détache d'abord.
// Avec ?ignore=true, les conteneurs que le service laisse sont dits voulus :
// « Supprimer et ignorer », un geste. Sans, ils reviennent en proposition.
func (s *Server) deleteDeclaredService(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if r.URL.Query().Get("ignore") == "true" {
		s.finishAPIAction(w, r, s.directory.DeleteServiceAndIgnore(r.Context(), id), directory.ErrNotFound)
		return
	}
	s.finishAPIAction(w, r, s.directory.DeleteService(r.Context(), id), directory.ErrNotFound)
}

// La politique de mise à jour se règle sur l'unité : ses conteneurs, ceux
// qui seront recréés aussi, la suivent.
func (s *Server) setUnitUpdatePolicy(w http.ResponseWriter, r *http.Request) {
	var request unitPolicyRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	_, err := s.directory.SetUnitUpdatePolicy(r.Context(), r.PathValue("id"), container.UpdatePolicy(request.Policy))
	if errors.Is(err, directory.ErrUnitNotFound) {
		s.apiRefuse(w, http.StatusNotFound, "directory.unit_not_found")
		return
	}
	if s.failed(w, r, err, nil) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	found, err := s.reader.ListProjects(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	projects, err := s.projectsToJSON(r, found)
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, projectsResponse{Projects: projects, MainEnvironmentName: directory.MainEnvironmentName})
}

// listShownProjects rend la liste Projets : ce que l'écran montre, dans
// l'ordre où il le montre.
func (s *Server) listShownProjects(w http.ResponseWriter, r *http.Request) {
	// Les propositions ne se lisent qu'ici : les compteurs du menu n'ont pas
	// besoin des conteneurs et ne doivent pas tomber avec eux.
	proposals, err := s.directory.Proposals(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	shown, err := s.shownProjects(r.Context(), proposals)
	if s.failed(w, r, err, nil) {
		return
	}
	converted, err := s.projectsToJSON(r, httpx.ConvertAll(shown.Projects, func(project directory.ShownProject) directory.Project { return project.Project }))
	if s.failed(w, r, err, nil) {
		return
	}
	response := shownProjectsResponse{Projects: make([]shownProjectJSON, 0, len(converted)), Unfiled: shown.Unfiled}
	for index, project := range converted {
		response.Projects = append(response.Projects, shownProjectJSON{projectJSON: project, Base: shown.Projects[index].Base})
	}
	s.writeAPI(w, http.StatusOK, response)
}

// shownProjects lit tous les projets et tous les services, et rend ce que la
// liste Projets montre : la même lecture pour la liste et son compteur. Les
// propositions ne changent que les non rangés : le compteur passe nil.
func (s *Server) shownProjects(ctx context.Context, proposals []directory.Proposal) (directory.ProjectList, error) {
	projects, err := s.reader.ListProjects(ctx)
	if err != nil {
		return directory.ProjectList{}, err
	}
	services, err := s.reader.ListDeclaredServices(ctx, directory.Filter{})
	if err != nil {
		return directory.ProjectList{}, err
	}
	return directory.ListShown(projects, services, proposals), nil
}

func (s *Server) getEnvironment(w http.ResponseWriter, r *http.Request) {
	projects, err := s.reader.ListProjects(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	project, environment, err := directory.EnvironmentOf(projects, r.PathValue("id"))
	if s.failed(w, r, err, directory.ErrEnvironmentNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, environmentDetailJSON{environmentJSON: environmentToJSON(environment), ProjectID: project.ID, ProjectName: project.Name})
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	found, err := s.reader.GetProject(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, directory.ErrProjectNotFound) {
		return
	}
	s.writeProject(w, r, http.StatusOK, found)
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var request projectRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	created, err := s.directory.CreateProject(r.Context(), projectDefinitionOf(request))
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeProject(w, r, http.StatusCreated, created)
}

// updateProject réécrit le projet et sa publication : c'est le seul chemin qui
// publie, modifie la page ou la retire.
func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	var request projectRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	updated, err := s.directory.UpdateProject(r.Context(), r.PathValue("id"), projectDefinitionOf(request))
	if s.failed(w, r, err, directory.ErrProjectNotFound) {
		return
	}
	s.writeProject(w, r, http.StatusOK, updated)
}

func (s *Server) writeProject(w http.ResponseWriter, r *http.Request, code int, found directory.Project) {
	projects, err := s.projectsToJSON(r, []directory.Project{found})
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, code, projects[0])
}

// Supprimer un projet défait le groupe : ses services restent déclarés.
func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	s.finishAPIAction(w, r, s.directory.DeleteProject(r.Context(), r.PathValue("id")), directory.ErrProjectNotFound)
}

type environmentRequest struct {
	Name string `json:"name"`
}

// Ajouter un environnement vide : jamais le principal, que seule la création
// du projet pose.
func (s *Server) createEnvironment(w http.ResponseWriter, r *http.Request) {
	var request environmentRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	created, err := s.directory.CreateEnvironment(r.Context(), r.PathValue("id"), request.Name)
	if s.failed(w, r, err, directory.ErrProjectNotFound) {
		return
	}
	s.writeAPI(w, http.StatusCreated, environmentToJSON(created))
}

// Retirer un environnement emporte les déclarations de ses services, tant
// qu'aucun n'a quitté « declared » ; le principal ne se retire pas.
func (s *Server) deleteEnvironment(w http.ResponseWriter, r *http.Request) {
	s.finishAPIAction(w, r, s.directory.DeleteEnvironment(r.Context(), r.PathValue("id")), directory.ErrEnvironmentNotFound)
}

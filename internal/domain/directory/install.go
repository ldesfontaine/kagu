package directory

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Placement dit où un service installé entre : le projet et l'environnement,
// existants ou à créer avec lui (R-D6-7). Il est pur : le formulaire de
// l'assistant et l'installation le calculent par PlaceIn, sur la même liste
// de projets.
type Placement struct {
	ProjectName string
	// ProjectID est vide quand le projet est à créer.
	ProjectID       string
	EnvironmentName string
	// EnvironmentID est vide quand l'environnement est à créer.
	EnvironmentID string
	// Main : l'environnement est (ou sera) le principal de son projet.
	Main bool
}

// NewProject : le projet est créé avec le service.
func (p Placement) NewProject() bool {
	return p.ProjectID == ""
}

// NewEnvironment : l'environnement est créé avec le service, dans un projet
// qui existe ; un projet neuf a le sien, le principal.
func (p Placement) NewEnvironment() bool {
	return p.EnvironmentID == "" && !p.NewProject()
}

// PlaceIn range un service dans le projet et l'environnement nommés. Un
// projet qui existe garde son principal si l'environnement n'est pas nommé ;
// un projet neuf a pour principal l'environnement nommé, « production » par
// défaut (R-C1-1).
func PlaceIn(projects []Project, projectName, environmentName string) Placement {
	placement := Placement{ProjectName: strings.TrimSpace(projectName), EnvironmentName: strings.TrimSpace(environmentName)}
	index := slices.IndexFunc(projects, func(project Project) bool { return project.Name == placement.ProjectName })
	if index < 0 {
		if placement.EnvironmentName == "" {
			placement.EnvironmentName = MainEnvironmentName
		}
		placement.Main = true
		return placement
	}
	project := projects[index]
	placement.ProjectID = project.ID
	if placement.EnvironmentName == "" {
		main, _ := project.Main()
		placement.EnvironmentID, placement.EnvironmentName, placement.Main = main.ID, main.Name, true
		return placement
	}
	if found := slices.IndexFunc(project.Environments, func(environment Environment) bool { return environment.Name == placement.EnvironmentName }); found >= 0 {
		placement.EnvironmentID, placement.Main = project.Environments[found].ID, project.Environments[found].Main
	}
	return placement
}

// PlacementOfEnvironment est le rangement dans un environnement qui existe,
// nommé par son identifiant.
func PlacementOfEnvironment(projects []Project, environmentID string) (Placement, error) {
	project, environment, err := EnvironmentOf(projects, environmentID)
	if err != nil {
		return Placement{}, err
	}
	return Placement{
		ProjectName: project.Name, ProjectID: project.ID,
		EnvironmentName: environment.Name, EnvironmentID: environment.ID, Main: environment.Main,
	}, nil
}

// Check juge les noms que le rangement crée : ceux d'un projet ou d'un
// environnement neuf (R-C1-13). Un nom qui existe a déjà été jugé.
func (p Placement) Check() error {
	if p.NewProject() {
		if err := CheckProjectName(p.ProjectName, ""); err != nil {
			return err
		}
	}
	if p.NewProject() || p.NewEnvironment() {
		return CheckEnvironmentName(p.EnvironmentName)
	}
	return nil
}

// NoIndexByDefault : hors de l'environnement principal, l'adresse demande
// d'office à ne pas être indexée (R-D5-20, R-D6-7).
func (p Placement) NoIndexByDefault() bool {
	return !p.Main
}

// Preview est ce que l'installation d'un service de ce nom, sur cette
// machine, écrirait pour le nom, l'adresse et le dossier ; le formulaire le
// montre, l'installation le reprend. Rien n'est écrit.
type Preview struct {
	// Name : le nom libre, base-2, base-3… s'il est pris (R-OBJ-6).
	Name string
	// Address : l'adresse proposée ; vide sans domaine de base.
	Address string
	NoIndex bool
	Folder  string
}

// PreviewInstall rend le nom, l'adresse et le dossier d'un service de ce nom
// rangé là.
func (d *Directory) PreviewInstall(ctx context.Context, machineID, name string, place Placement) (Preview, error) {
	free, err := FirstFreeName(name, func(candidate string) (bool, error) {
		// Un environnement qui n'existe pas encore n'a aucun service.
		if place.EnvironmentID == "" {
			return false, nil
		}
		return d.store.IsServiceNameTaken(ctx, machineID, place.EnvironmentID, candidate)
	})
	if err != nil {
		return Preview{}, err
	}
	reach, err := d.store.MachineReach(ctx, machineID)
	if err != nil {
		return Preview{}, err
	}
	address, _ := ProposeAddress(reach.BaseDomain, free, place.ProjectName, place.EnvironmentName, place.Main)
	return Preview{
		Name: free, Address: address, NoIndex: address != "" && place.NoIndexByDefault(),
		Folder: agentwire.ServiceFolder(place.ProjectName, free, place.EnvironmentName),
	}, nil
}

// Installation est ce qu'un modèle du catalogue déclare (catalog.install) :
// le service, d'où il vient et où il entre. Definition ne nomme aucun
// environnement : Place le fait.
type Installation struct {
	Definition ServiceDefinition
	Model      ModelRef
	Place      Placement
	// Address : l'hôte demandé ; vide, celui qui se propose si
	// ProposeAddress, sinon aucune adresse.
	Address        string
	ProposeAddress bool
	// Admit juge l'installation sur ce que la base tient, sous le verrou des
	// installations : son refus n'écrit rien (le proxy, R-D5-1).
	Admit func(ctx context.Context) error
}

// Installed est ce que l'installation a écrit.
type Installed struct {
	Service Service
	// Place : le rangement, avec les identifiants de ce qui vient d'être créé.
	Place              Placement
	ProjectCreated     bool
	EnvironmentCreated bool
	Address            string
	NoIndex            bool
}

// InstallService déclare le service d'un modèle, sans rien déployer : le
// projet s'il est neuf, l'environnement qu'il lui faut, le service, ses
// unités, les noms de ses variables et son adresse, dans une seule
// transaction (R-D6-2) ; une coupure ne laisse pas de projet vide. L'audit
// s'écrit après. Les installations passent l'une après l'autre : le premier
// nom libre se cherche et s'écrit sans qu'une autre le prenne.
func (d *Directory) InstallService(ctx context.Context, in Installation) (Installed, error) {
	d.installing.Lock()
	defer d.installing.Unlock()
	if in.Admit != nil {
		if err := in.Admit(ctx); err != nil {
			return Installed{}, err
		}
	}
	if in.Definition.EnvironmentID != "" || !in.Model.IsSet() {
		return Installed{}, ErrEnvironmentInvalid
	}
	// Un rangement qui crée se juge à nouveau sous le verrou : une installation
	// parallèle a pu créer le projet ou l'environnement entre-temps.
	if in.Place.NewProject() || in.Place.NewEnvironment() {
		projects, err := d.store.ListProjects(ctx)
		if err != nil {
			return Installed{}, err
		}
		in.Place = PlaceIn(projects, in.Place.ProjectName, in.Place.EnvironmentName)
	}
	if err := in.Place.Check(); err != nil {
		return Installed{}, err
	}
	creation, place, err := d.creationOf(in.Place)
	if err != nil {
		return Installed{}, err
	}
	creation.Model = in.Model
	definition := in.Definition
	definition.EnvironmentID = place.EnvironmentID
	preview, err := d.PreviewInstall(ctx, definition.MachineID, definition.Name, place)
	if err != nil {
		return Installed{}, err
	}
	if err := CheckServiceName(preview.Name, ""); err != nil {
		return Installed{}, err
	}
	// Le projet Compose se déduit du dossier, comme au premier déploiement :
	// deux projets ont chacun leur service du même nom sur une machine.
	if definition.ComposeProject == definition.Name {
		definition.ComposeProject = agentwire.ComposeProjectOf(preview.Folder)
	}
	definition.Name = preview.Name
	host := in.Address
	if host == "" && in.ProposeAddress {
		host = preview.Address
	}
	if host != "" {
		judged, err := d.JudgeAddress(AddressRequest{Host: host})
		if err != nil {
			return Installed{}, err
		}
		address, err := d.newCheckedAddress("", judged, place.NoIndexByDefault())
		if err != nil {
			return Installed{}, err
		}
		creation.Address = &address
	}
	created, err := d.createService(ctx, definition, creation)
	if err != nil {
		return Installed{}, err
	}
	if creation.Project != nil {
		d.auditor.Record(ctx, projectEvent(audit.ProjectCreate, *creation.Project))
	}
	event := serviceEvent(audit.ServiceInstall, created)
	event.Details["model"] = fmt.Sprintf("%s@%d", in.Model.Name, in.Model.Version)
	d.auditor.Record(ctx, event)
	installed := Installed{
		Service: created, Place: place, ProjectCreated: creation.Project != nil, EnvironmentCreated: creation.Environment != nil || creation.Project != nil,
	}
	if creation.Address != nil {
		installed.Address = creation.Address.Host
		installed.NoIndex = place.NoIndexByDefault()
	}
	return installed, nil
}

// creationOf rend ce que le rangement crée avec le service, et le rangement
// complété des identifiants neufs.
func (d *Directory) creationOf(place Placement) (Creation, Placement, error) {
	switch {
	case place.NewProject():
		project, err := d.newProject(ProjectDefinition{Name: place.ProjectName, Environment: place.EnvironmentName})
		if err != nil {
			return Creation{}, Placement{}, err
		}
		main, _ := project.Main()
		place.ProjectID, place.EnvironmentID = project.ID, main.ID
		return Creation{Project: &project}, place, nil
	case place.NewEnvironment():
		environment, err := d.newEnvironment(place.ProjectID, place.EnvironmentName)
		if err != nil {
			return Creation{}, Placement{}, err
		}
		place.EnvironmentID = environment.ID
		return Creation{Environment: &environment}, place, nil
	}
	return Creation{}, place, nil
}

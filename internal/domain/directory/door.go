package directory

import (
	"slices"

	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// HoldsTheDoor dit si le service tient la porte de l'interface (R-A4-14,
// R-GESTE-6) : rangé dans un environnement du projet « socle », ou qui
// fournit le proxy ou le SSO, où qu'il soit rangé. En SSO, le serveur croit
// l'en-tête d'identité que le proxy lui passe ; en natif, le proxy voit
// passer mot de passe, code et cookie. projects est la liste de tous les
// projets, avec leurs environnements.
func (d ServiceDefinition) HoldsTheDoor(projects []Project) bool {
	d = d.Complete()
	if d.ProvidesTheProxy() || slices.Contains(d.Provides, CapabilitySSO) {
		return true
	}
	return EnvironmentOfTheBase(projects, d.EnvironmentID)
}

// ProvidesTheProxy dit si le service est un proxy : la garde des jetons et
// la liste des projets (« socle » qui ne contient que le proxy) le jugent
// par cette seule définition.
func (d ServiceDefinition) ProvidesTheProxy() bool {
	return slices.Contains(d.Provides, CapabilityProxy)
}

// SeatsTheProxy dit si le service tient la place du proxy de sa machine : il
// fournit le proxy et il est rangé dans le projet « socle » (R-D5-1, R-D5-15).
// Le rendu ne pose l'adresse fixe que sur l'unité d'un tel service.
func (s Service) SeatsTheProxy() bool {
	return ServiceDefinition{Provides: s.Provides}.ProvidesTheProxy() && NamesTheBase(s.ProjectName)
}

// IsTheBase dit si le projet est le socle, celui dont les services tiennent
// la porte : aucun jeton ne le vise (R-GESTE-6).
func (p Project) IsTheBase() bool {
	return NamesTheBase(p.Name)
}

// NamesTheBase dit si un nom de projet, tel que l'annuaire l'écrirait
// (ProjectDefinition.Complete), est celui du socle : créer ou renommer un
// projet sous ce nom en ferait le socle.
func NamesTheBase(name string) bool {
	return ProjectDefinition{Name: name}.Complete().Name == BaseProjectName
}

// EnvironmentOfTheBase dit si l'environnement est rangé dans le socle ; un
// environnement vide n'est rangé nulle part. projects est la liste de tous
// les projets, avec leurs environnements.
func EnvironmentOfTheBase(projects []Project, environmentID string) bool {
	if environmentID == "" {
		return false
	}
	return slices.ContainsFunc(projects, func(project Project) bool {
		return project.IsTheBase() && slices.ContainsFunc(project.Environments, func(environment Environment) bool {
			return environment.ID == environmentID
		})
	})
}

// EnvironmentHoldsTheDoor dit si l'environnement tient la porte (R-A4-14,
// R-C2-11) : rangé dans le socle, ou un de ses services déclarés la tient
// (proxy ou SSO rangé hors du socle). projects est la liste de tous les
// projets, services les services déclarés de cet environnement.
func EnvironmentHoldsTheDoor(projects []Project, services []Service, environmentID string) bool {
	if EnvironmentOfTheBase(projects, environmentID) {
		return true
	}
	return slices.ContainsFunc(services, func(service Service) bool {
		return service.Definition().HoldsTheDoor(projects)
	})
}

// BaseEnvironmentID rend le premier environnement du socle, vide quand le
// socle n'existe pas ou n'en a aucun : c'est là que « Installer le proxy »
// range le modèle, l'écran ne le cherche pas. projects est la liste de tous
// les projets, avec leurs environnements.
func BaseEnvironmentID(projects []Project) string {
	for _, project := range projects {
		if project.IsTheBase() && len(project.Environments) > 0 {
			return project.Environments[0].ID
		}
	}
	return ""
}

// AgentReference est ce qu'on colle à un agent IA pour lui désigner le service :
// « nom (identifiant) ». Un nom qui n'est pas un nom court (un service pris en
// main, nommé par ce que la machine dit) n'y entre pas : l'identifiant seul le
// remplace, l'agent ne lit jamais là un texte venu d'ailleurs.
func (s Service) AgentReference() string {
	if shape.ServiceName(s.Name) != nil {
		return s.ID
	}
	return s.Name + " (" + s.ID + ")"
}

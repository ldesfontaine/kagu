package directory

import "slices"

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
	if d.EnvironmentID == "" {
		return false
	}
	return slices.ContainsFunc(projects, func(project Project) bool {
		return project.Name == BaseProjectName && slices.ContainsFunc(project.Environments, func(environment Environment) bool {
			return environment.ID == d.EnvironmentID
		})
	})
}

// ProvidesTheProxy dit si le service est un proxy : la garde des jetons et
// la liste des projets (« socle » qui ne contient que le proxy) le jugent
// par cette seule définition.
func (d ServiceDefinition) ProvidesTheProxy() bool {
	return slices.Contains(d.Provides, CapabilityProxy)
}

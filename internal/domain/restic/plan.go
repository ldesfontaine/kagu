package restic

import (
	"slices"
)

// Le plan d'office d'une destination (R-SAUV-1, R-E3-2, R-E3-18) : tout
// service géré qui a des données, moins ceux d'un environnement dont la case
// est décochée, moins les exclusions de cette destination. Il se calcule, il
// ne se stocke pas : un service déclaré plus tard y entre sans geste. La
// nuit, la page Sauvegardes et les pastilles lisent cette seule fonction.

// Ce que la pastille d'un service dit de sa sauvegarde ; vide : rien à dire.
const (
	CoverageNone     = ""
	CoverageNoBackup = "no_backup"
	CoverageEnvOff   = "env_off"
)

// hasData : un dossier Compose, un volume nommé ou une base (deriveContent) ;
// ce que la sauvegarde d'un service prendrait.
func hasData(service ServiceRef, docker ServiceDocker) bool {
	content, _ := deriveContent(service, docker)
	return !content.IsEmpty()
}

// Ce que le plan dit d'un service : sauvegardé d'office, sorti du plan par
// l'opérateur, ou sorti avec son environnement (un choix, sans alerte).
const (
	PlanPlanned  = "planned"
	PlanExcluded = "excluded"
	PlanEnvOff   = "env_off"
)

// planStateOf est la seule définition du plan : l'état du service dans le plan
// d'une destination, et faux s'il n'est pas de ceux qu'un plan d'office
// sauvegarderait (non géré, ou sans données).
func planStateOf(service ServiceRef, docker ServiceDocker, excluded map[string]bool) (string, bool) {
	switch {
	case !service.Managed || !hasData(service, docker):
		return "", false
	case excluded[service.ID]:
		return PlanExcluded, true
	case !service.EnvironmentBackup:
		return PlanEnvOff, true
	}
	return PlanPlanned, true
}

// PlanOf rend les services que le plan d'office sauvegarde, dans l'ordre de
// la liste donnée. excluded est l'ensemble des services sortis du plan de la
// destination.
func PlanOf(services []ServiceRef, docker map[string]ServiceDocker, excluded map[string]bool) []ServiceRef {
	planned := []ServiceRef{}
	for _, service := range services {
		if state, isCandidate := planStateOf(service, docker[service.ID], excluded); isCandidate && state == PlanPlanned {
			planned = append(planned, service)
		}
	}
	return planned
}

// CoverageOf dit ce que la pastille d'un service géré qui a des données
// annonce : « env_off » quand son environnement est sorti des sauvegardes (un
// choix, jamais une alerte), « no_backup » quand aucune sauvegarde n'a réussi
// (pas de destination, sorti du plan, ou jamais réussie, R-E3-10). hasSuccess
// dit si une sauvegarde de ce service a déjà réussi.
func CoverageOf(service ServiceRef, docker ServiceDocker, hasSuccess bool) string {
	switch {
	case !service.Managed || !hasData(service, docker):
		return CoverageNone
	case !service.EnvironmentBackup:
		return CoverageEnvOff
	case !hasSuccess:
		return CoverageNoBackup
	}
	return CoverageNone
}

// excludedBy range les exclusions par destination.
func excludedBy(exclusions []Exclusion) map[string]map[string]bool {
	byDestination := map[string]map[string]bool{}
	for _, exclusion := range exclusions {
		if byDestination[exclusion.DestinationID] == nil {
			byDestination[exclusion.DestinationID] = map[string]bool{}
		}
		byDestination[exclusion.DestinationID][exclusion.ServiceID] = true
	}
	return byDestination
}

// hasExternalSource dit si la machine a son dépôt chez la destination.
func hasExternalSource(sources []ExternalSource, destinationID, machineID string) bool {
	return slices.ContainsFunc(sources, func(source ExternalSource) bool {
		return source.DestinationID == destinationID && source.MachineID == machineID
	})
}

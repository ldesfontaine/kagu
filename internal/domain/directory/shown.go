package directory

import "errors"

// ErrEnvironmentNotFound : aucun projet n'a cet environnement.
var ErrEnvironmentNotFound = errors.New("environment not found")

// ShownProject est un projet tel que la liste Projets le montre. Base : il
// se range en dernier, sous « Socle ».
type ShownProject struct {
	Project
	Base bool
}

// ProjectList est la liste Projets (R-C1-10) : les projets montrés, ceux du
// socle en dernier, et le nombre de services non rangés, réunis dans une
// tuile en tête (R-OBJ-3). Seen : les piles que les machines font tourner
// sans que rien ne les déclare (les propositions) ; la tuile les compte avec
// les services déclarés non rangés, pour que ranger tienne en deux gestes.
type ProjectList struct {
	Projects []ShownProject
	Unfiled  int
	Seen     int
}

// UnfiledTotal est le chiffre de la tuile des non rangés : les déclarés et
// les seulement vus.
func (list ProjectList) UnfiledTotal() int {
	return list.Unfiled + list.Seen
}

// ListShown compose la liste Projets à partir de tous les projets et de tous
// les services. « socle » n'y est pas tant qu'il ne contient que le proxy :
// le proxy se voit sur la fiche de la machine (R-OBJ-10). Se range en
// dernier « socle » lui-même et tout projet dont chaque service a la nature
// infra (C1 §5).
func ListShown(projects []Project, services []Service) ProjectList {
	byID := make(map[string]Service, len(services))
	list := ProjectList{Projects: []ShownProject{}}
	for _, service := range services {
		byID[service.ID] = service
		if service.EnvironmentID == "" {
			list.Unfiled++
		}
	}
	var base []ShownProject
	for _, project := range projects {
		members := membersOf(project, byID)
		switch {
		case project.Name == BaseProjectName && containsOnlyTheProxy(members):
		case project.Name == BaseProjectName || allInfra(members):
			base = append(base, ShownProject{Project: project, Base: true})
		default:
			list.Projects = append(list.Projects, ShownProject{Project: project})
		}
	}
	list.Projects = append(list.Projects, base...)
	return list
}

// EnvironmentOf rend l'environnement et son projet.
func EnvironmentOf(projects []Project, id string) (Project, Environment, error) {
	for _, project := range projects {
		for _, environment := range project.Environments {
			if environment.ID == id {
				return project, environment, nil
			}
		}
	}
	return Project{}, Environment{}, ErrEnvironmentNotFound
}

func membersOf(project Project, byID map[string]Service) []Service {
	members := []Service{}
	for _, id := range project.ServiceIDs() {
		if service, ok := byID[id]; ok {
			members = append(members, service)
		}
	}
	return members
}

func containsOnlyTheProxy(members []Service) bool {
	if len(members) == 0 {
		return false
	}
	for _, member := range members {
		if !member.Definition().ProvidesTheProxy() {
			return false
		}
	}
	return true
}

func allInfra(members []Service) bool {
	if len(members) == 0 {
		return false
	}
	for _, member := range members {
		if member.Nature != NatureInfra {
			return false
		}
	}
	return true
}

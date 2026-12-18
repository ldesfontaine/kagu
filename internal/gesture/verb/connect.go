package verb

import "slices"

// agentConnection sont les verbes que « Brancher un agent IA » coche d'avance
// (R-G2-10) : ceux de niveau 1 qui visent un service. Une liste nommée et non
// une règle sur la cible : un verbe de service ajouté plus tard n'entre pas
// dans le jeton par défaut sans qu'une personne l'y mette.
var agentConnection = []string{StartService, StopService, DeployService, RevertService, DeclareService, DeclareLink, RemoveLink}

// AgentConnectionVerbs rend les verbes cochés d'avance pour un agent IA, puis
// la case « lire les journaux » (R-A4-2) : ce que le jeton porte dans Verbs.
func (r *Registry) AgentConnectionVerbs() []string {
	checked := slices.Clone(agentConnection)
	for _, box := range r.Boxes() {
		checked = append(checked, box.ID)
	}
	return checked
}

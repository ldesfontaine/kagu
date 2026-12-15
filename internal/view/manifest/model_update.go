package manifest

import (
	"fmt"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// ImageMove est une unité dont le modèle plus récent change l'image : même
// dépôt, autre version ou autre empreinte. C'est tout ce que la mise à jour
// d'un modèle applique (R-D6-8).
type ImageMove struct {
	UnitID      string
	Unit        string
	FromVersion string
	ToVersion   string
	ToDigest    string
}

// ModelUpdate est ce que la dernière version du modèle d'un service changerait,
// jugé sans rien écrire. Images est ce qu'on déploie par DeployImages ; Skipped
// nomme les unités dont l'image bougerait mais qui ne sont pas suivies (hold,
// ignore) : on n'y touche pas. Before et After sont le reste, en YAML, à
// reporter à la main ; vides quand il n'y a pas de reste.
type ModelUpdate struct {
	Name    string
	From    int
	To      int
	Images  []ImageMove
	Skipped []string
	Before  string
	After   string
}

// Empty : rien à montrer ni à appliquer ; la tuile ne se montre pas.
func (u ModelUpdate) Empty() bool {
	return len(u.Images) == 0 && len(u.Skipped) == 0 && u.Before == u.After
}

// PlanModelUpdate compare le service installé à la ligne la plus récente de son
// modèle. Le nom du service, sa machine, son titre, son rangement et la
// politique de mise à jour de chaque unité sont ceux de la personne : ils ne
// comptent jamais dans la différence. Une unité qui change d'image sans passer
// par un autre dépôt est un ImageMove (ou Skipped si elle n'est pas suivie) ;
// tout le reste, y compris l'image d'une unité sautée, tombe dans le diff.
func PlanModelUpdate(newest catalog.Model, current directory.Service) (ModelUpdate, error) {
	after, err := InstallDefinition(newest, current.MachineID)
	if err != nil {
		return ModelUpdate{}, err
	}
	after = after.Complete()
	before := current.Definition()
	after.Name, after.ComposeProject, after.Title = before.Name, before.ComposeProject, before.Title
	after.EnvironmentID = before.EnvironmentID

	plan := ModelUpdate{Name: newest.Name, From: current.Model.Version, To: newest.Version}
	installed := map[string]directory.Unit{}
	for _, unit := range current.Units {
		installed[unit.Name] = unit
	}
	for index := range after.Units {
		unit := &after.Units[index]
		held, found := installed[unit.Name]
		if !found {
			continue
		}
		unit.ID, unit.UpdatePolicy = held.ID, held.UpdatePolicy
		if !movesImage(held, *unit) {
			continue
		}
		if !held.IsWatched() {
			plan.Skipped = append(plan.Skipped, held.Name)
			continue
		}
		plan.Images = append(plan.Images, ImageMove{
			UnitID: held.ID, Unit: held.Name, FromVersion: held.Version, ToVersion: unit.Version, ToDigest: unit.Digest,
		})
		// L'image se déploie : elle ne fait pas partie de ce qui reste à reporter.
		unit.Version, unit.Digest = held.Version, held.Digest
	}
	if plan.Before, err = encodeDefinition(before, current.MachineName); err != nil {
		return ModelUpdate{}, err
	}
	if plan.After, err = encodeDefinition(after, current.MachineName); err != nil {
		return ModelUpdate{}, err
	}
	return plan, nil
}

// movesImage : le modèle garde le dépôt de l'unité et change sa version ou son
// empreinte, ce que DeployImages sait écrire. Un autre dépôt, ou une unité sans
// image (un binaire), reste au diff.
func movesImage(held directory.Unit, next directory.UnitDefinition) bool {
	return held.Kind == directory.UnitContainer && held.Image == next.Image &&
		(held.Version != next.Version || held.Digest != next.Digest)
}

// encodeDefinition écrit un service comme le fichier d'apply, sous un seul
// service : les deux côtés du diff passent par le même écrivain.
func encodeDefinition(definition directory.ServiceDefinition, machine string) (string, error) {
	service := proposedService(definition, machine)
	service.Proposed = false
	service.Category = definition.Category
	service.Provides = definition.Provides
	service.Variables = definition.Variables
	data, err := Encode(File{Version: Version, Services: []Service{service}}, Annotations{})
	if err != nil {
		return "", fmt.Errorf("encode model update: %w", err)
	}
	return string(data), nil
}

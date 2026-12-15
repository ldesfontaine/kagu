package catalog

import (
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// ErrNothingToUpdate : le service ne vient d'aucun modèle, ou le catalogue n'a
// rien de plus récent que sa version, ou la montée ne porte aucune image à
// déployer (R-D6-8).
var ErrNothingToUpdate = refusal.Conflict("catalog.model_update_nothing", "the model has no image to deploy for this service")

// Supersedes dit que cette ligne du catalogue est plus récente que celle dont
// le service installé vient. « Mise à jour du modèle disponible » se calcule
// ainsi, sans table de propositions (D6 §5).
func (m Model) Supersedes(installed directory.ModelRef) bool {
	return installed.Name == m.Name && installed.Version >= 1 && m.Version > installed.Version
}

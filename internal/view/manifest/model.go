package manifest

import (
	"errors"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// ErrModelInvalid : le modèle livré avec le binaire ne se lit pas comme un
// fichier d'apply, ou ne déclare pas un service seul. C'est un défaut du
// binaire, pas une entrée à refuser.
var ErrModelInvalid = errors.New("catalog model is not a single service the apply reader accepts")

// ModelDefinition lit un modèle du catalogue par le lecteur d'apply et rend la
// déclaration de son service, sur la machine et dans l'environnement donnés :
// le modèle nomme une machine pour se lire, c'est l'installation qui choisit
// laquelle (R-D5-14).
func ModelDefinition(model []byte, machineID, environmentID string) (directory.ServiceDefinition, error) {
	file, problems := Parse(model)
	if len(problems) > 0 {
		return directory.ServiceDefinition{}, fmt.Errorf("%w: %s", ErrModelInvalid, problems[0].Key)
	}
	entries := fileServices(file)
	if len(entries) != 1 {
		return directory.ServiceDefinition{}, fmt.Errorf("%w: %d services", ErrModelInvalid, len(entries))
	}
	return definitionOf(entries[0].Service, machineID, environmentID), nil
}

// InstallDefinition lit un modèle du catalogue (sa ligne en base) et rend la
// déclaration de son service sur la machine : sous le nom du modèle, sans
// environnement (l'installation le range), ses variables déclarées par le
// modèle. Le service est celui d'un fichier d'apply, rien de plus (R-D6-2).
func InstallDefinition(row catalog.Model, machineID string) (directory.ServiceDefinition, error) {
	model, problems := ParseModel([]byte(row.Fragment))
	if len(problems) > 0 {
		return directory.ServiceDefinition{}, fmt.Errorf("%w: %s", ErrModelInvalid, problems[0].Key)
	}
	definition := definitionOf(model.declaredService(machineID, model.Name), machineID, "")
	for index := range definition.Variables {
		definition.Variables[index].Source = directory.SourceModel
	}
	return definition, nil
}

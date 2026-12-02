package deploy

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Render écrit le compose.yml d'un service déclaré, et rend les noms des
// unités qui montent un dossier de données : l'agent crée data/<nom> pour
// chacune. Le fichier ne dit que ce que l'annuaire sait (l'image épinglée,
// les ports, un dossier de données, les variables, les ports internes, les
// unités attendues, le contrôle de santé, le rattachement) : ni réseau, ni
// privilège, ni build. L'écriture est celle d'agentwire.RenderCompose, que
// l'agent refait pour vérifier le fichier avant de l'écrire ; chaque valeur
// y est rejugée, même si l'annuaire l'a déjà fait. Même annuaire, même
// fichier, octet pour octet. address est l'hôte de la première adresse du
// service, vide s'il n'en a pas : c'est la valeur de ${address}.
func Render(service directory.Service, address string) (compose []byte, dataDirs []string, err error) {
	if err := check(service); err != nil {
		return nil, nil, err
	}
	units := make([]agentwire.ComposeUnit, 0, len(service.Units))
	for _, unit := range service.Units {
		env, err := renderedEnv(unit.Env, address)
		if err != nil {
			return nil, nil, err
		}
		units = append(units, agentwire.ComposeUnit{
			Name: unit.Name, Image: imageOf(unit), Ports: unit.Ports, DataPath: unit.DataPath,
			Env: env, Expose: unit.Expose, DependsOn: unit.DependsOn, Health: unit.Health,
		})
	}
	compose, dataDirs, err = agentwire.RenderCompose(service.ComposeProject, service.ID, units)
	if err != nil {
		return nil, nil, refusalOf(err)
	}
	return compose, dataDirs, nil
}

// refusalOf dit, avec la clé de l'annuaire, quelle valeur ne s'écrit pas
// dans le fichier : l'opérateur la corrige dans la fiche du service.
func refusalOf(err error) error {
	switch {
	case errors.Is(err, agentwire.ErrComposeProject):
		return directory.ErrComposeProjectInvalid
	case errors.Is(err, agentwire.ErrComposeUnits):
		return directory.ErrUnitsInvalid
	case errors.Is(err, agentwire.ErrComposeUnitName):
		return directory.ErrUnitNameInvalid
	case errors.Is(err, agentwire.ErrComposeImage):
		return directory.ErrImageInvalid
	case errors.Is(err, agentwire.ErrComposePort):
		return directory.ErrPortsInvalid
	case errors.Is(err, agentwire.ErrComposeDataPath):
		return directory.ErrDataPathInvalid
	case errors.Is(err, agentwire.ErrComposeEnv):
		return directory.ErrEnvInvalid
	case errors.Is(err, agentwire.ErrComposeExpose):
		return directory.ErrExposeInvalid
	case errors.Is(err, agentwire.ErrComposeDependsOn):
		return directory.ErrDependsOnInvalid
	case errors.Is(err, agentwire.ErrComposeHealth):
		return directory.ErrHealthInvalid
	case errors.Is(err, agentwire.ErrComposeTooLarge):
		return ErrComposeTooLarge
	}
	return fmt.Errorf("render compose file: %w", err)
}

// renderedEnv rend les variables telles que le fichier les porte : le
// serveur remplace ${address} par l'hôte de la première adresse du service
// (D1 §5, D5), ici et nulle part ailleurs : l'agent refuse tout « $ ». Une
// valeur dont le marqueur n'a pas de valeur (pas d'adresse ; le réseau avec
// le proxy n'existe pas encore) est refusée, jamais écrite avec le marqueur
// ou sans lui. Tout autre « $ » est refusé par RenderCompose.
func renderedEnv(env map[string]string, address string) (map[string]string, error) {
	if len(env) == 0 {
		return env, nil
	}
	rendered := make(map[string]string, len(env))
	for key, value := range env {
		if strings.Contains(value, directory.MarkerProxySubnet) {
			return nil, ErrEnvMarkerUnknown
		}
		if strings.Contains(value, directory.MarkerAddress) {
			if address == "" {
				return nil, ErrEnvMarkerUnknown
			}
			value = strings.ReplaceAll(value, directory.MarkerAddress, address)
		}
		rendered[key] = value
	}
	return rendered, nil
}

// imageOf écrit la référence épinglée : image:version, puis @sha256:… quand
// l'empreinte est déclarée.
func imageOf(unit directory.Unit) string {
	reference := unit.Image + ":" + unit.Version
	if unit.Digest != "" {
		reference += "@" + unit.Digest
	}
	return reference
}

// check dit si le service se déploie : ce que l'annuaire doit porter pour que
// le fichier soit complet. Chaque refus a sa clé, que la fiche traduit.
func check(service directory.Service) error {
	switch {
	case service.Origin != directory.OriginCompose:
		return ErrOriginNotCompose
	case service.ComposeProject == "":
		return ErrProjectMissing
	case len(service.Units) == 0:
		return ErrNoUnits
	}
	for _, unit := range service.Units {
		if unit.Kind != directory.UnitContainer {
			return ErrUnitNotContainer
		}
		// latest est déjà refusé à la déclaration ; ici, c'est l'absence.
		if strings.TrimSpace(unit.Version) == "" {
			return ErrVersionUnpinned
		}
	}
	return nil
}

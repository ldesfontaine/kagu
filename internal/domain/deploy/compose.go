package deploy

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Render écrit le compose.yml d'un service déclaré, et rend ses dossiers de
// données : l'agent crée data/<dir> pour chacun, le Dir que l'annuaire a
// figé (R-VIE-7). Le fichier ne dit que ce que l'annuaire sait (l'image
// épinglée, la commande, les ports, les dossiers de données, les fichiers
// déclarés et leur empreinte, les variables,
// les ports internes, les unités attendues, le contrôle de santé, la limite
// de mémoire, le rattachement, le réseau du service avec le proxy) : ni
// autre réseau, ni privilège, ni build. L'écriture est celle d'agentwire.RenderCompose, que
// l'agent refait pour vérifier le fichier avant de l'écrire ; chaque valeur
// y est rejugée, même si l'annuaire l'a déjà fait. Même annuaire, même
// fichier, octet pour octet. address est l'hôte de la première adresse du
// service, vide s'il n'en a pas : c'est la valeur de ${address} ; celle de
// ${proxy_subnet} est la /28 du service (proxySubnetOf). L'adresse
// fixe, kagu-proxy et host-gateway ne se posent que sur l'unité « proxy » du
// service du socle qui fournit le proxy (R-D5-15) : la forme vient d'ici,
// jamais d'une clé de l'apply.
func Render(service directory.Service, address string) (compose []byte, dataDirs []string, err error) {
	if err := check(service); err != nil {
		return nil, nil, err
	}
	units := make([]agentwire.ComposeUnit, 0, len(service.Units))
	seatsTheProxy := service.SeatsTheProxy()
	subnet := proxySubnetOf(service)
	for _, unit := range service.Units {
		env, err := renderedEnv(unit.Env, address, subnet)
		if err != nil {
			return nil, nil, err
		}
		units = append(units, agentwire.ComposeUnit{
			Name: unit.Name, Image: imageOf(unit), Ports: unit.Ports, DataMounts: composeMountsOf(unit.DataMounts),
			Command: unit.Command, Entrypoint: unit.Entrypoint, MemoryLimitMB: unit.MemoryLimitMB,
			Env: env, Expose: unit.Expose, DependsOn: unit.DependsOn, Health: unit.Health,
			JoinProxy: unit.JoinProxy, ProxySeat: seatsTheProxy && unit.Name == agentwire.ProxySeatUnit, Files: composeFilesOf(unit.Files), ConfDir: unit.ConfDir,
		})
	}
	compose, dataDirs, err = agentwire.RenderCompose(service.ComposeProject, service.ID, units)
	if err != nil {
		return nil, nil, refusalOf(err)
	}
	return compose, dataDirs, nil
}

// composeMountsOf rend les dossiers tels que le fichier les monte : le Dir
// est lu, jamais recalculé.
func composeMountsOf(mounts []directory.DataMount) []agentwire.ComposeMount {
	var composed []agentwire.ComposeMount
	for _, mount := range mounts {
		composed = append(composed, agentwire.ComposeMount{Dir: mount.Dir, Path: mount.Path})
	}
	return composed
}

// composeFilesOf rend les fichiers déclarés tels que le fichier les monte :
// nom, chemin et empreinte, jamais le contenu.
func composeFilesOf(files []directory.File) []agentwire.ComposeFile {
	var composed []agentwire.ComposeFile
	for _, file := range files {
		composed = append(composed, agentwire.ComposeFile{Name: file.Name, Path: file.Path, SHA256: file.SHA256})
	}
	return composed
}

// orderFilesOf rend les fichiers déclarés du service tels que l'ordre les
// porte, contenus compris : l'agent les écrit sous conf/<unité>/. Un contenu
// n'a pas de secret (R-D4-5) : il va dans les paramètres du run.
func orderFilesOf(service directory.Service) []agentwire.OrderFile {
	var files []agentwire.OrderFile
	for _, unit := range service.Units {
		for _, file := range unit.Files {
			files = append(files, agentwire.OrderFile{
				Unit: unit.Name, Name: file.Name, SHA256: file.SHA256, Content: []byte(file.Content), Refs: file.Refs,
			})
		}
	}
	return files
}

// refusalOf dit, avec la clé de l'annuaire, quelle valeur ne s'écrit pas
// dans le fichier : l'opérateur la corrige dans la fiche du service.
func refusalOf(err error) error {
	switch {
	case errors.Is(err, agentwire.ErrComposeProject):
		return directory.ErrComposeProjectInvalid
	case errors.Is(err, agentwire.ErrComposeUnits), errors.Is(err, agentwire.ErrComposeProxySeat):
		return directory.ErrUnitsInvalid
	case errors.Is(err, agentwire.ErrComposeUnitName):
		return directory.ErrUnitNameInvalid
	case errors.Is(err, agentwire.ErrComposeImage):
		return directory.ErrImageInvalid
	case errors.Is(err, agentwire.ErrComposePort):
		return directory.ErrPortsInvalid
	case errors.Is(err, agentwire.ErrComposeDataPath):
		return directory.ErrDataPathInvalid
	case errors.Is(err, agentwire.ErrComposeDataDir):
		return directory.ErrDataDirClash
	case errors.Is(err, agentwire.ErrComposeCommand):
		return directory.ErrCommandInvalid
	case errors.Is(err, agentwire.ErrComposeMemoryLimit):
		return directory.ErrMemoryLimitInvalid
	case errors.Is(err, agentwire.ErrComposeEnv):
		return directory.ErrEnvInvalid
	case errors.Is(err, agentwire.ErrComposeExpose):
		return directory.ErrExposeInvalid
	case errors.Is(err, agentwire.ErrComposeDependsOn):
		return directory.ErrDependsOnInvalid
	case errors.Is(err, agentwire.ErrComposeHealth):
		return directory.ErrHealthInvalid
	case errors.Is(err, agentwire.ErrComposeConfFile):
		return directory.ErrFileInvalid
	case errors.Is(err, agentwire.ErrComposeConfDir):
		return directory.ErrConfDirInvalid
	case errors.Is(err, agentwire.ErrComposeTooLarge):
		return ErrComposeTooLarge
	}
	return fmt.Errorf("render compose file: %w", err)
}

// renderedEnv rend les variables telles que le fichier les porte : le
// serveur remplace ${address} par l'hôte de la première adresse du service et
// ${proxy_subnet} par la /28 de son réseau avec le proxy (D1 §5, D5), ici et
// nulle part ailleurs : l'agent refuse tout « $ ». Une valeur dont le
// marqueur n'a pas de valeur (pas d'adresse ; aucune unité ne rejoint le
// réseau du proxy) est refusée, jamais écrite avec le marqueur ou sans lui.
// Tout autre « $ » est refusé par RenderCompose.
func renderedEnv(env map[string]string, address, proxySubnet string) (map[string]string, error) {
	if len(env) == 0 {
		return env, nil
	}
	markers := map[string]string{directory.MarkerAddress: address, directory.MarkerProxySubnet: proxySubnet}
	rendered := make(map[string]string, len(env))
	for key, value := range env {
		for marker, replacement := range markers {
			if !strings.Contains(value, marker) {
				continue
			}
			if replacement == "" {
				return nil, ErrEnvMarkerUnknown
			}
			value = strings.ReplaceAll(value, marker, replacement)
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

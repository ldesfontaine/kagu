package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// acceptDockerEnvNames juge l'ordre (le conteneur, rien d'autre), puis
// l'accepte : la lecture est le travail du worker. L'ordre ne nomme aucun
// chemin : le dossier vient du label de Compose, que l'agent relit lui-même
// chez Docker et juge (S-2, ARB-77).
func (r *orderRunner) acceptDockerEnvNames(order judgedOrder) (agentwire.ActionResult, func(ctx context.Context)) {
	params, ok := order.Params.(agentwire.DockerEnvNamesParams)
	if !ok || !agentwire.IsContainerID(params.ContainerID) {
		r.journal.notAccepted(order, agentwire.ReasonBadOrder)
		return agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionRefused, Reason: agentwire.ReasonBadOrder}, nil
	}
	return accepted(order), func(ctx context.Context) {
		names, err := r.docker.envNamesOfContainer(ctx, params.ContainerID)
		r.finishLong(order, nil, err)
		result := resultOf(order.RunID, nil, err)
		result.EnvNames = names
		r.results.push(result)
	}
}

// envNamesOfContainer lit les noms du .env du dossier Compose d'un conteneur.
// Le dossier est jugé comme tout chemin relevé qui entre dans une commande
// (shape.CleanDataPath) avant d'être ouvert.
func (t dockerTools) envNamesOfContainer(ctx context.Context, containerID string) ([]string, error) {
	inspected, err := t.engine.Inspect(ctx, containerID)
	if err != nil {
		return nil, failWith(agentwire.ReasonEnvUnread, fmt.Errorf("inspect container: %w", err))
	}
	composeDir := inspected.Config.Labels[dockerapi.LabelComposeWorkingDir]
	if composeDir == "" {
		return nil, failWith(agentwire.ReasonEnvUnread, errors.New("the container has no compose folder"))
	}
	names := composeEnvNames(composeDir)
	if names == nil {
		return nil, failWith(agentwire.ReasonEnvUnread, errors.New("the .env of the compose folder is not read"))
	}
	return names, nil
}

// composeEnvNames lit <composeDir>/.env et rend ses noms triés, jamais une
// valeur (envEntries, envNamesFrom : la lecture du rapport de déploiement).
// nil si le dossier n'est pas un chemin simple et propre, si .env n'est pas
// un fichier ordinaire de taille raisonnable (un lien n'est pas suivi, un tube
// nommé ne bloque pas), ou si dotenv le refuse. Un .env lu sans nom rend une
// liste vide.
func composeEnvNames(composeDir string) []string {
	if !shape.CleanDataPath(composeDir) {
		return nil
	}
	dir, err := os.OpenRoot(composeDir)
	if err != nil {
		return nil
	}
	defer dir.Close()
	content, err := readRegularFile(dir, envFileName, maxEnvReadBytes)
	if err != nil {
		return nil
	}
	entries, err := envEntries(string(content))
	if err != nil {
		return nil
	}
	names := envNamesFrom(entries)
	if names == nil {
		names = []string{}
	}
	return names
}

// readRegularFile lit un fichier ordinaire de dir, limit octets au plus,
// jugé sur le descripteur ouvert : un lien n'est pas suivi (O_NOFOLLOW), un
// tube nommé s'ouvre sans attendre d'écrivain (O_NONBLOCK) puis est refusé.
func readRegularFile(dir *os.Root, name string, limit int64) ([]byte, error) {
	file, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%s is not a regular file of at most %d bytes", name, limit)
	}
	return fsx.ReadLimited(file, limit)
}

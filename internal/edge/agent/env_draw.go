package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"

	"github.com/ldesfontaine/kagu/internal/kit/secretdraw"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// judgeSecrets juge, avant toute écriture, les secrets que l'ordre fait tirer
// (R-D3-3, R-D3-5) et les ajoute à job.set : le .env de la machine est lu une
// fois, la fusion (mergeEnvFile) les écrit avec les valeurs saisies. dir est
// nil pour un service neuf, dont le .env n'existe pas et dont data/ est vide.
// Un .env illisible n'est jamais un .env où le nom manque : l'ordre s'arrête.
// Le refus secret_would_orphan_data dit le nom dans sa sortie.
func judgeSecrets(dir *os.Root, job *dockerJob, dataFull bool) ([]agentwire.OutputLine, error) {
	if job.params.EnvChange == nil || len(job.params.EnvChange.Generate) == 0 {
		return nil, nil
	}
	env, err := readMachineEnv(dir)
	if err != nil {
		return nil, refuseWith(agentwire.ReasonEnvUnread, err)
	}
	lines, drawn, orphan, err := drawMissing(env, job.set, job.params.EnvChange.Generate, dataFull)
	if err != nil {
		return nil, refuseWith(agentwire.ReasonPathUnwritable, err)
	}
	if orphan != "" {
		return []agentwire.OutputLine{stdout(agentwire.ReasonSecretWouldOrphanData + " " + orphan)},
			refuseWith(agentwire.ReasonSecretWouldOrphanData, fmt.Errorf("%s would not match the data already on the machine", orphan))
	}
	if len(lines) > 0 {
		merged := maps.Clone(job.set)
		if merged == nil {
			merged = map[string]string{}
		}
		maps.Copy(merged, lines)
		job.set = merged
		job.drawn = slices.Sorted(slices.Values(drawn))
	}
	return nil, nil
}

// readMachineEnv lit les noms et les valeurs de l'.env de la machine comme
// Compose les lit ; rien s'il n'y en a pas (dir nil, ou fichier absent).
func readMachineEnv(dir *os.Root) (map[string]string, error) {
	if dir == nil {
		return nil, nil
	}
	content, err := readRegularFile(dir, envFileName, maxEnvReadBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return envEntries(string(content))
}

// drawMissing rend les lignes que le tirage ajoute à l'.env : pour chaque
// secret, son nom et ses alias qui manquent, sous une même valeur. La valeur
// est celle que l'ordre pose pour l'un d'eux (set), sinon celle que l'un d'eux
// a déjà dans l'.env, sinon un tirage. Jamais plus : un nom présent n'est ni
// remplacé ni retiré (R-SEC-5).
//
// Quand un dossier de data/ n'est pas vide (dataFull), la base garde la valeur
// qu'elle a reçue : tirer un nom qui manque, poser une autre valeur ou remplacer
// un nom présent la laisserait sans son mot de passe. orphan est alors le nom
// du secret. Seule la recopie d'une valeur déjà dans l'.env est permise : un
// alias ajouté à un secret posé reçoit la valeur présente (R-D3-5).
func drawMissing(env, set map[string]string, generate []agentwire.GeneratedVariable, dataFull bool) (lines map[string]string, drawn []string, orphan string, err error) {
	lines = map[string]string{}
	for _, variable := range generate {
		names := variable.Names()
		var missing []string
		replaced := false
		for _, name := range names {
			_, inEnv := env[name]
			_, inSet := set[name]
			replaced = replaced || (inEnv && inSet)
			if !inEnv && !inSet {
				missing = append(missing, name)
			}
		}
		if len(missing) == 0 && !(dataFull && replaced) {
			continue
		}
		value, typed := firstValue(set, names)
		found := typed
		if dataFull && (replaced || found) {
			return nil, nil, variable.Name, nil
		}
		if !found {
			value, found = firstValue(env, names)
		}
		if dataFull && !found {
			return nil, nil, variable.Name, nil
		}
		if !found {
			if value, err = secretdraw.Draw(variable.Generator, variable.Length); err != nil {
				return nil, nil, "", err
			}
		}
		for _, name := range missing {
			lines[name] = value
			if !typed {
				drawn = append(drawn, name)
			}
		}
	}
	return lines, drawn, "", nil
}

// firstValue rend la valeur du premier de names que values porte.
func firstValue(values map[string]string, names []string) (string, bool) {
	for _, name := range names {
		if value, found := values[name]; found {
			return value, true
		}
	}
	return "", false
}

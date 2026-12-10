package agent

import (
	"fmt"
	"maps"
	"os"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les références d'un fichier déclaré (D4 §5, R-D4-5) : {{<produit>:NOM}} est
// remplacé, à l'écriture, par la valeur de NOM dans l'.env de la machine. Le
// fichier rempli ne quitte pas la machine : l'ordre porte le contenu déclaré,
// le rapport son empreinte.

// judgeFileRefs juge, avant toute écriture, que chaque nom cité par un
// fichier de l'ordre sera dans l'.env fusionné : celui de la machine, puis les
// valeurs que l'ordre pose (job.set, tirage compris, déjà jugé par
// judgeSecrets). dir est nil pour un service neuf. Un nom qui manque refuse
// l'ordre (variable_missing) et se dit dans la sortie ; un .env illisible
// n'est jamais un .env où le nom manque (env_unread).
func judgeFileRefs(dir *os.Root, job dockerJob) ([]agentwire.OutputLine, error) {
	if !citesAName(job.params.Files) {
		return nil, nil
	}
	env, err := readMachineEnv(dir)
	if err != nil {
		return nil, refuseWith(agentwire.ReasonEnvUnread, err)
	}
	merged := maps.Clone(env)
	if merged == nil {
		merged = map[string]string{}
	}
	maps.Copy(merged, job.set)
	for _, file := range job.params.Files {
		filled, missing := agentwire.FillFileRefs(string(file.Content), merged)
		if missing != "" {
			return []agentwire.OutputLine{stdout(agentwire.ReasonVariableMissing + " " + missing)},
				refuseWith(agentwire.ReasonVariableMissing, fmt.Errorf("%s is not in the .env", missing))
		}
		// Le fichier rempli est celui que l'armement du retour garde : il tient
		// la même borne que le déclaré (R-D4-3).
		if !agentwire.IsConfFileText(filled) {
			key := agentwire.FileKey(file.Unit, file.Name)
			return []agentwire.OutputLine{stdout(agentwire.ReasonFileFilledTooLarge + " " + key)},
				refuseWith(agentwire.ReasonFileFilledTooLarge, fmt.Errorf("%s filled is out of the bounds of a declared file", key))
		}
	}
	return nil, nil
}

// filledFiles rend les fichiers de l'ordre avec leurs références remplies par
// l'.env que l'écriture vient de poser, relu comme Compose le lit. L'empreinte
// reste celle du contenu déclaré : celle du fichier rempli dirait quelque
// chose du secret.
func filledFiles(dir *os.Root, files []agentwire.OrderFile) ([]agentwire.OrderFile, error) {
	if !citesAName(files) {
		return files, nil
	}
	values, err := readMachineEnv(dir)
	if err != nil {
		return nil, failWith(agentwire.ReasonEnvUnread, err)
	}
	filledList := make([]agentwire.OrderFile, 0, len(files))
	for _, file := range files {
		filled, missing := agentwire.FillFileRefs(string(file.Content), values)
		if missing != "" {
			return nil, failWith(agentwire.ReasonVariableMissing, fmt.Errorf("%s is not in the .env", missing))
		}
		file.Content = []byte(filled)
		filledList = append(filledList, file)
	}
	return filledList, nil
}

func citesAName(files []agentwire.OrderFile) bool {
	for _, file := range files {
		if len(file.Refs) > 0 {
			return true
		}
	}
	return false
}

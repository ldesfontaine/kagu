package main

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// modelSource est ce que la ligne de commande dit de l'origine du fichier :
// un fichier nommé, ou un modèle avec la machine et le nom de son service.
type modelSource struct {
	dir     string
	machine string
	name    string
}

// check refuse les mélanges : un fichier ou un modèle, jamais les deux, et
// --machine et --name ne servent qu'avec --model.
func (s modelSource) check(files int) error {
	if s.dir == "" {
		if s.machine != "" || s.name != "" {
			return &refusal{message: "--machine et --name vont avec --model"}
		}
		if files != 1 {
			return &refusal{message: "un seul fichier à appliquer, après les options"}
		}
		return nil
	}
	if files != 0 {
		return &refusal{message: "un fichier ou --model, pas les deux"}
	}
	if s.machine == "" || s.name == "" {
		return &refusal{message: "--model demande --machine et --name"}
	}
	return nil
}

// read rend le fichier d'apply à envoyer et le nom sous lequel le montrer. Un
// modèle refusé ne part pas : ses refus sont écrits, avec leur ligne.
func (s modelSource) read(path string, catalogs lang.Catalogs, out io.Writer) ([]byte, string, error) {
	if s.dir == "" {
		data, err := readManifestFile(path)
		return data, filepath.Base(path), err
	}
	model, problems, err := manifest.ReadModel(s.dir)
	if err != nil {
		return nil, "", err
	}
	fileName := filepath.Join(filepath.Base(s.dir), manifest.ModelFile)
	if len(problems) > 0 {
		catalog := catalogs.For(lang.Default)
		for _, problem := range problems {
			fmt.Fprintf(out, "  %s\n", problemText(catalog, problem))
		}
		return nil, "", &refusal{message: fmt.Sprintf("%d refus dans %s : rien n'a été envoyé", len(problems), fileName)}
	}
	project, environment := model.Placement()
	data, err := manifest.Encode(model.Declare(s.machine, s.name, project, environment), manifest.Annotations{})
	if err != nil {
		return nil, "", err
	}
	return data, fileName, nil
}
